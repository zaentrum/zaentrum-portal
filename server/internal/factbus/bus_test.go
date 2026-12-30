package factbus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The reading of the facts. What needs a broker runs where its address is
// given, PORTAL_TEST_KAFKA_BROKERS; in CI it is given.

func brokers(t *testing.T) []string {
	t.Helper()
	at := os.Getenv("PORTAL_TEST_KAFKA_BROKERS")
	if at == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("PORTAL_TEST_KAFKA_BROKERS is not set in CI — the tests of the reading of the facts would skip")
		}
		t.Skip("no broker: PORTAL_TEST_KAFKA_BROKERS is not set")
	}
	return strings.Split(at, ",")
}

// own is a prefix and a group no other test has.
func own() (prefix, group string) {
	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "t" + hex.EncodeToString(b[:])
	return name + ".", name
}

// written is where the facts go: each once, by its name and event.
type written struct {
	mu     sync.Mutex
	facts  map[[2]string]store.Fact
	calls  map[[2]string]int // how often each was handed over
	refuse bool
	tries  int
	// before runs before a write, outside the lock.
	before func()
}

func newWritten() *written {
	return &written{facts: map[[2]string]store.Fact{}, calls: map[[2]string]int{}}
}

func (w *written) write(_ context.Context, facts []store.Fact) (n int, err error) {
	if w.before != nil {
		w.before()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tries++
	if w.refuse {
		return 0, errors.New("no database")
	}
	for _, f := range facts {
		key := [2]string{f.Name, f.Event}
		w.calls[key]++
		if _, there := w.facts[key]; !there {
			w.facts[key] = f
			n++
		}
	}
	return n, nil
}

func (w *written) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.facts)
}

// line is a connection to the bus that a test can take away.
type line struct {
	mu    sync.Mutex
	cut   bool
	conns []net.Conn
	dials int
}

func (l *line) dial(ctx context.Context, network, address string) (net.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dials++
	if l.cut {
		return nil, errors.New("the bus is away")
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, address)
	if err == nil {
		l.conns = append(l.conns, conn)
	}
	return conn, err
}

func (l *line) cutOff() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = true
	for _, c := range l.conns {
		_ = c.Close()
	}
	l.conns = nil
}

func (l *line) back() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = false
}

func (l *line) dialled() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dials
}

// named is a list of names a test changes.
type named struct {
	mu    sync.Mutex
	names []string
	asked int
}

func (n *named) read(context.Context) ([]string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.asked++
	return slices.Clone(n.names), nil
}

func (n *named) set(names ...string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.names = names
}

func (n *named) times() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.asked
}

// run runs a bus until the test ends, or it is stopped.
func run(t *testing.T, cfg Config) (b *Bus, stop func()) {
	t.Helper()
	if cfg.Look == 0 {
		cfg.Look = 100 * time.Millisecond
	}
	if cfg.Again == 0 {
		cfg.Again = 300 * time.Millisecond
	}
	cfg.Retry = 200 * time.Millisecond
	b = New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.Run(ctx)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(time.Minute):
				t.Error("the bus did not end")
			}
		})
	}
	t.Cleanup(stop)
	return b, stop
}

// until waits for what a test expects, a minute at most.
func until(t *testing.T, what string, is func() bool) {
	t.Helper()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for end := time.Now().Add(90 * time.Second); !is(); <-tick.C {
		if time.Now().After(end) {
			t.Fatalf("not %s", what)
		}
	}
}

func client(at []string) *kafka.Client {
	return &kafka.Client{Addr: kafka.TCP(at...), Timeout: 20 * time.Second}
}

func makeTopic(t *testing.T, at []string, topic string, partitions int) {
	t.Helper()
	res, err := client(at).CreateTopics(context.Background(), &kafka.CreateTopicsRequest{
		Topics: []kafka.TopicConfig{{Topic: topic, NumPartitions: partitions, ReplicationFactor: 1}}})
	if err == nil {
		err = res.Errors[topic]
	}
	if err != nil {
		t.Fatal(err)
	}
	until(t, "a topic "+topic, func() bool { return slices.Contains(topicsOf(t, at), topic) })
}

func topicsOf(t *testing.T, at []string) []string {
	t.Helper()
	md, err := client(at).Metadata(context.Background(), &kafka.MetadataRequest{})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, topic := range md.Topics {
		if topic.Error == nil && len(topic.Partitions) > 0 {
			out = append(out, topic.Name)
		}
	}
	return out
}

func send(t *testing.T, at []string, topic string, values ...string) {
	t.Helper()
	w := &kafka.Writer{Addr: kafka.TCP(at...), Topic: topic, Balancer: &kafka.RoundRobin{},
		BatchTimeout: 10 * time.Millisecond, RequiredAcks: kafka.RequireAll}
	defer w.Close()
	messages := make([]kafka.Message, len(values))
	for i, v := range values {
		messages[i] = kafka.Message{Value: []byte(v)}
	}
	var err error
	for range 20 { // a topic just made may have no leader yet
		if err = w.WriteMessages(context.Background(), messages...); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal(err)
}

func facts(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf(`{"eventId":"%s-%d","occurredAt":%q,"itemId":"i"}`, prefix, i, time.Now().UTC().Format(time.RFC3339Nano))
	}
	return out
}

// committed is how many messages of a topic the group has read for good.
func committed(t *testing.T, at []string, group, topic string, partitions int) int64 {
	t.Helper()
	ids := make([]int, partitions)
	for i := range ids {
		ids[i] = i
	}
	res, err := client(at).OffsetFetch(context.Background(), &kafka.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: ids}})
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, p := range res.Topics[topic] {
		sum += max(p.CommittedOffset, 0)
	}
	return sum
}

func TestNothingIsConnectedToWhereNoFactIsNamed(t *testing.T) {
	l, names := &line{}, &named{}
	b, _ := run(t, Config{Brokers: []string{"127.0.0.1:1"}, Dial: l.dial, Group: "g", Names: names.read,
		Write: newWritten().write, Look: 5 * time.Millisecond, Again: 5 * time.Millisecond})
	until(t, "asked for the names", func() bool { return names.times() > 20 })
	if n := l.dialled(); n != 0 || len(b.Away()) != 0 || len(b.Reads()) != 0 {
		t.Errorf("%d dials, away %v, reading %v", n, b.Away(), b.Reads())
	}
}

func TestWithoutABusEveryNameIsAway(t *testing.T) {
	names := &named{names: []string{"c.d", "a.b", "c.d"}}
	want := []string{"a.b", "c.d"}
	none, _ := run(t, Config{Group: "g", Names: names.read, Write: newWritten().write})
	until(t, "both away without a broker", func() bool { return slices.Equal(none.Away(), want) })
	names.set()
	until(t, "none away with no name", func() bool { return len(none.Away()) == 0 })

	l := &line{}
	l.cutOff()
	silent, _ := run(t, Config{Brokers: []string{"127.0.0.1:1"}, Dial: l.dial, Group: "g",
		Names: (&named{names: want}).read, Write: newWritten().write})
	until(t, "both away where none answers", func() bool { return slices.Equal(silent.Away(), want) })
	if len(silent.Reads()) != 0 {
		t.Errorf("reading %v", silent.Reads())
	}
	var no *Bus
	if got := no.Away(); got == nil || len(got) != 0 {
		t.Errorf("of no bus: %v", got)
	}
}

// A topic that isn't there holds up no other, is not made, and is read from
// its beginning once it is.
func TestATopicThatIsNotThereAndOneThatComes(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	makeTopic(t, at, prefix+"a.b", 1)
	send(t, at, prefix+"a.b", append(facts("a", 3), "no fact", `{"eventId":"z"}`)...)
	w := newWritten()
	woken := make(chan struct{}, 100)
	b, _ := run(t, Config{Brokers: at, Prefix: prefix, Group: group, Names: (&named{names: []string{"a.b", "c.d"}}).read,
		Write: w.write, Wrote: func() { woken <- struct{}{} }})
	until(t, "the facts of the topic that is there", func() bool { return w.count() == 3 })
	until(t, "one away", func() bool { return slices.Equal(b.Away(), []string{"c.d"}) })
	if got := b.Reads(); !slices.Equal(got, []string{prefix + "a.b"}) {
		t.Errorf("reading %v", got)
	}
	select {
	case <-woken:
	case <-time.After(10 * time.Second):
		t.Error("nothing was told of the facts")
	}
	until(t, "what is no fact read for good too", func() bool { return committed(t, at, group, prefix+"a.b", 1) == 5 })
	if slices.Contains(topicsOf(t, at), prefix+"c.d") {
		t.Fatal("the topic that was missing is made")
	}
	// Two more of it, before the bus knows of it: it is read from its start.
	makeTopic(t, at, prefix+"c.d", 2)
	send(t, at, prefix+"c.d", facts("c", 4)...)
	until(t, "the facts of the topic that came", func() bool { return w.count() == 7 })
	until(t, "none away", func() bool { return len(b.Away()) == 0 })
	if got := b.Reads(); !slices.Equal(got, []string{prefix + "a.b", prefix + "c.d"}) {
		t.Errorf("reading %v", got)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, f := range w.facts {
		if f.Name != key[0] || !strings.HasPrefix(f.Event, f.Name[:1]+"-") || f.Subject != "item:i" {
			t.Errorf("%+v", f)
		}
	}
}

// Nothing is read for good that is not written.
func TestAnOffsetIsCommittedOnlyAfterTheFactIsWritten(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	makeTopic(t, at, prefix+"a.b", 1)
	send(t, at, prefix+"a.b", facts("a", 3)...)
	w := newWritten()
	w.refuse = true
	run(t, Config{Brokers: at, Prefix: prefix, Group: group, Names: (&named{names: []string{"a.b"}}).read, Write: w.write})
	until(t, "tried to write, and again", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.tries >= 3
	})
	if n := committed(t, at, group, prefix+"a.b", 1); n != 0 {
		t.Fatalf("%d read for good with nothing written", n)
	}
	w.mu.Lock()
	w.refuse = false
	w.mu.Unlock()
	until(t, "written and read for good", func() bool { return w.count() == 3 && committed(t, at, group, prefix+"a.b", 1) == 3 })
}

// A process that ends between the write and the commit: the next one reads the
// same again, and writes each once.
func TestAProcessThatEndsAfterTheWriteReadsTheSameAgain(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	makeTopic(t, at, prefix+"a.b", 1)
	send(t, at, prefix+"a.b", facts("a", 5)...)
	w, l := newWritten(), &line{}
	// The write is the last thing the first one does: its line goes then.
	first := func(ctx context.Context, f []store.Fact) (int, error) {
		n, err := w.write(ctx, f)
		l.cutOff()
		return n, err
	}
	names := &named{names: []string{"a.b"}}
	_, stop := run(t, Config{Brokers: at, Dial: l.dial, Prefix: prefix, Group: group, Names: names.read, Write: first})
	until(t, "written", func() bool { return w.count() > 0 })
	stop()
	if n := committed(t, at, group, prefix+"a.b", 1); n != 0 {
		t.Fatalf("%d read for good by the process that ended", n)
	}
	run(t, Config{Brokers: at, Prefix: prefix, Group: group, Names: names.read, Write: w.write})
	until(t, "all written and read for good", func() bool { return w.count() == 5 && committed(t, at, group, prefix+"a.b", 1) == 5 })
	w.mu.Lock()
	defer w.mu.Unlock()
	again := 0
	for _, n := range w.calls {
		if n > 1 {
			again++
		}
	}
	if again == 0 {
		t.Error("nothing was read again")
	}
}

// Two portal-apis are one group: partitions move between them, and each fact
// is written.
func TestTwoReadInOneGroup(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	makeTopic(t, at, prefix+"a.b", 4)
	send(t, at, prefix+"a.b", facts("one", 600)...)
	w := newWritten()
	w.before = func() { time.Sleep(20 * time.Millisecond) }
	names := &named{names: []string{"a.b"}}
	cfg := Config{Brokers: at, Prefix: prefix, Group: group, Names: names.read, Write: w.write}
	_, stopFirst := run(t, cfg)
	until(t, "the first reads", func() bool { return w.count() > 0 })
	second := cfg
	var bySecond sync.Map
	second.Write = func(ctx context.Context, f []store.Fact) (int, error) {
		for _, x := range f {
			bySecond.Store(x.Event, true)
		}
		return w.write(ctx, f)
	}
	run(t, second)
	// The second has its partitions once it reads some of what comes.
	round := 0
	until(t, "the second reads", func() bool {
		round++
		send(t, at, prefix+"a.b", facts(fmt.Sprintf("two%d", round), 8)...)
		some := false
		bySecond.Range(func(any, any) bool { some = true; return false })
		return some
	})
	stopFirst()
	send(t, at, prefix+"a.b", facts("three", 600)...)
	all := 600 + 8*round + 600
	until(t, "each written", func() bool { return w.count() == all })
	until(t, "each read for good", func() bool { return committed(t, at, group, prefix+"a.b", 4) == int64(all) })
}

// A bus that is away for a while holds nothing up, and is read on once it is
// back.
func TestABusThatIsAwayAndComesBack(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	makeTopic(t, at, prefix+"a.b", 2)
	send(t, at, prefix+"a.b", facts("a", 10)...)
	away := 5 * time.Second
	if d, err := time.ParseDuration(os.Getenv("PORTAL_TEST_KAFKA_AWAY")); err == nil {
		away = d
	}
	w, l := newWritten(), &line{}
	b, _ := run(t, Config{Brokers: at, Dial: l.dial, Prefix: prefix, Group: group, Names: (&named{names: []string{"a.b"}}).read, Write: w.write})
	until(t, "read", func() bool { return w.count() == 10 && committed(t, at, group, prefix+"a.b", 2) == 10 })
	l.cutOff()
	until(t, "away", func() bool { return slices.Equal(b.Away(), []string{"a.b"}) })
	send(t, at, prefix+"a.b", facts("b", 10)...)
	time.Sleep(away)
	if w.count() != 10 {
		t.Fatalf("%d read over a line that is cut", w.count())
	}
	l.back()
	until(t, "read on", func() bool { return w.count() == 20 && committed(t, at, group, prefix+"a.b", 2) == 20 })
	until(t, "away no more", func() bool { return len(b.Away()) == 0 })
}
