// Package factbus reads the facts of the platform's bus for the runner of the
// automations (section The runner of the specification, R.C49).
//
// All portal-apis are one consumer group, so that each fact is read by one of
// them. A fact is written first, and its offset committed then. The group
// reads the topics of the facts that are named now and are there; a topic that
// isn't holds up no other, and is not created. Where none is named, nothing is
// connected to.
//
// A topic that was deleted and made again begins anew, and what the group knows
// of it is of the one before. It is told by the id the bus gives a topic, and
// read from its beginning then, beside the group.
package factbus

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/segmentio/kafka-go"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Config is what a bus is read with.
type Config struct {
	// Brokers empty: every name is away.
	Brokers []string
	TLS     *tls.Config
	// Dial makes a connection to the bus, nil for the usual way. A test takes
	// the bus away with it.
	Dial   func(ctx context.Context, network, address string) (net.Conn, error)
	Prefix string // of the topics
	Group  string // of the consumers, one for all portal-apis
	// Names are the facts that are named now.
	Names func(ctx context.Context) ([]string, error)
	// Write writes facts in one change, and answers how many are new.
	Write func(ctx context.Context, facts []store.Fact) (int, error)
	// Wrote is told where new facts were written.
	Wrote func()
	// Topics are the ids the topics had when they were read last, by topic, and
	// KeepTopic keeps one; nil where they are known for as long as the bus is
	// read alone.
	Topics    func(ctx context.Context) (map[string]string, error)
	KeepTopic func(ctx context.Context, topic, id string) error
	// Look is how often the names are asked, Again how often the bus is asked
	// which topics it has, and Retry how long after a failure the next try is.
	Look, Again, Retry time.Duration
}

// What is read at once: facts, and bytes of their bodies.
const (
	mostAtOnce = 200
	mostBytes  = 1 << 20
	// held is how many messages wait in the process.
	held = 32
	// gather is how long more facts are waited for before those there are are
	// written.
	gather = 20 * time.Millisecond
	// within bounds a write of facts and a commit of offsets.
	within = 30 * time.Second
)

// Bus reads the facts.
type Bus struct {
	cfg Config

	mu   sync.Mutex
	away []string
	// reads are the topics that are read now.
	reads []string
	// left counts the messages that were no fact since the log last said so.
	left     int
	leftSaid time.Time
	// behind are the topics that were made again and aren't read from their
	// beginning to where the group reads yet, each with its id.
	behind map[string]string

	// ids are the topics' ids as they are known, nil until they were asked
	// for. Run alone uses it.
	ids map[string]string
}

// New is a bus that is not read yet.
func New(cfg Config) *Bus {
	if cfg.Look <= 0 {
		cfg.Look = 5 * time.Second
	}
	if cfg.Again <= 0 {
		cfg.Again = time.Minute
	}
	if cfg.Retry <= 0 {
		cfg.Retry = 2 * time.Second
	}
	return &Bus{cfg: cfg, away: []string{}, behind: map[string]string{}}
}

// Away are the facts that are named and whose topic is not there, by name.
func (b *Bus) Away() []string {
	if b == nil {
		return []string{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.away)
}

// Reads are the topics that are read now.
func (b *Bus) Reads() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.reads)
}

// reading is one consumer of the group, with what it reads.
type reading struct {
	topics []string
	stop   context.CancelFunc
	done   chan struct{}
}

// Run reads until ctx ends.
func (b *Bus) Run(ctx context.Context) {
	var cur *reading
	end := func() {
		if cur != nil {
			cur.stop()
			<-cur.done
			cur = nil
			b.set(nil)
		}
	}
	defer end()
	var named []string
	var asked time.Time
	tick := time.NewTicker(b.cfg.Look)
	defer tick.Stop()
	for {
		b.guard(func() {
			names, err := b.cfg.Names(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("automations: the facts that are named could not be read: %v", err)
				}
				return
			}
			slices.Sort(names)
			names = slices.Compact(names)
			switch {
			case len(names) == 0:
				end()
				named, asked = nil, time.Time{}
				b.missing(nil)
			case !slices.Equal(names, named) || time.Since(asked) >= b.cfg.Again:
				there, away, ids, err := b.topics(ctx, names)
				named, asked = names, time.Now()
				if err != nil {
					// Who reads goes on trying by itself.
					if ctx.Err() == nil {
						b.missing(names)
					}
					return
				}
				b.missing(away)
				// The group is joined anew only where what it reads changes: a
				// topic made again is another one.
				remade := b.remade(ctx, there, ids)
				if cur != nil && slices.Equal(cur.topics, there) && !remade {
					return
				}
				end()
				if len(there) > 0 {
					cur = b.read(ctx, there)
					b.set(there)
				}
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (b *Bus) set(topics []string) {
	b.mu.Lock()
	b.reads = slices.Clone(topics)
	b.mu.Unlock()
}

// missing keeps which names are away, and says in the log which went missing
// and which came, once each.
func (b *Bus) missing(away []string) {
	b.mu.Lock()
	before := b.away
	b.away = append([]string{}, away...)
	b.mu.Unlock()
	for _, name := range away {
		if !slices.Contains(before, name) {
			log.Printf("automations: the fact %s is away: its topic %q is not there", name, b.cfg.Prefix+name)
		}
	}
	for _, name := range before {
		if !slices.Contains(away, name) {
			log.Printf("automations: the fact %s is away no more", name)
		}
	}
}

// remade holds the ids of the topics against those they had, and says whether
// one was made again. Those are read from their beginning with the next reading.
func (b *Bus) remade(ctx context.Context, there []string, ids map[string]string) bool {
	if b.ids == nil {
		known := map[string]string{}
		if b.cfg.Topics != nil {
			var err error
			if known, err = b.cfg.Topics(ctx); err != nil {
				if ctx.Err() == nil {
					log.Printf("automations: the ids of the topics could not be read, and are asked for again: %v", err)
				}
				return false
			}
		}
		b.ids = maps.Clone(known)
		if b.ids == nil {
			b.ids = map[string]string{}
		}
	}
	again := false
	for _, topic := range there {
		id, was := ids[topic], b.ids[topic]
		switch {
		case id == "" || id == was:
		case was == "":
			if err := b.keepTopic(ctx, topic, id); err != nil {
				if ctx.Err() == nil {
					log.Printf("automations: the id of the topic %q could not be kept, and is kept later: %v", topic, err)
				}
				continue
			}
			b.ids[topic] = id
		default:
			log.Printf("automations: the topic %q was made again, and is read from its beginning", topic)
			b.ids[topic] = id
			b.mu.Lock()
			b.behind[topic] = id
			b.mu.Unlock()
			again = true
		}
	}
	return again
}

func (b *Bus) keepTopic(ctx context.Context, topic, id string) error {
	if b.cfg.KeepTopic == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	return b.cfg.KeepTopic(ctx, topic, id)
}

// client asks the bus single questions; done closes its connections.
func (b *Bus) client() (client *kafka.Client, done func()) {
	transport := &kafka.Transport{TLS: b.cfg.TLS, Dial: b.cfg.Dial}
	return &kafka.Client{Addr: kafka.TCP(b.cfg.Brokers...), Timeout: 10 * time.Second, Transport: transport}, transport.CloseIdleConnections
}

// topics asks the bus which topics of the names it has, and their ids. It asks
// for all of them, which creates none.
func (b *Bus) topics(ctx context.Context, names []string) (there, away []string, ids map[string]string, err error) {
	if len(b.cfg.Brokers) == 0 {
		return nil, names, nil, nil
	}
	client, done := b.client()
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	md, err := client.Metadata(ctx, &kafka.MetadataRequest{})
	if err != nil {
		return nil, nil, nil, err
	}
	if ids, err = topicIDs(ctx, client); err != nil {
		return nil, nil, nil, err
	}
	has := map[string]bool{}
	for _, t := range md.Topics {
		if t.Error == nil && len(t.Partitions) > 0 {
			has[t.Name] = true
		}
	}
	there, away = []string{}, []string{}
	for _, name := range names {
		if has[b.cfg.Prefix+name] {
			there = append(there, b.cfg.Prefix+name)
		} else {
			away = append(away, name)
		}
	}
	return there, away, ids, nil
}

// read joins the group and reads those topics, until it is stopped.
func (b *Bus) read(ctx context.Context, topics []string) *reading {
	ctx, cancel := context.WithCancel(ctx)
	r := &reading{topics: topics, stop: cancel, done: make(chan struct{})}
	dialer := &kafka.Dialer{Timeout: 10 * time.Second, DualStack: true, TLS: b.cfg.TLS, DialFunc: b.cfg.Dial}
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     b.cfg.Brokers,
		GroupID:     b.cfg.Group,
		GroupTopics: topics,
		Dialer:      dialer,
		// A topic the group never read is read from its beginning.
		StartOffset:           kafka.FirstOffset,
		QueueCapacity:         held,
		MinBytes:              1,
		MaxBytes:              mostBytes,
		MaxWait:               time.Second,
		WatchPartitionChanges: true,
		// Offsets are committed when they are told to be, and not by time.
		CommitInterval: 0,
	})
	log.Printf("automations: reading the facts of %d topics in the group %q", len(topics), b.cfg.Group)
	var parts sync.WaitGroup
	b.mu.Lock()
	for _, topic := range topics {
		if id, is := b.behind[topic]; is {
			parts.Add(1)
			go func() {
				defer parts.Done()
				b.fromTheBeginning(ctx, dialer, topic, id)
			}()
		}
	}
	b.mu.Unlock()
	parts.Add(1)
	go func() {
		parts.Wait()
		close(r.done)
	}()
	go func() {
		defer parts.Done()
		defer func() {
			if err := reader.Close(); err != nil && ctx.Err() == nil {
				log.Printf("automations: the reading of the facts did not end well: %v", err)
			}
		}()
		for ctx.Err() == nil {
			b.guard(func() { b.portion(ctx, reader) })
		}
	}()
	return r
}

// fromTheBeginning reads a topic that was made again up to where the group
// reads it, until it is done or ctx ends. The group knows of the topic before
// alone, or of what was read in the new one at the old one's place. A fact that
// is there already is not written twice.
func (b *Bus) fromTheBeginning(ctx context.Context, dialer *kafka.Dialer, topic, id string) {
	for ctx.Err() == nil {
		var err error
		b.guard(func() {
			err = errors.New("it stopped on a fault")
			if err = b.besideTheGroup(ctx, dialer, topic); err == nil {
				err = b.keepTopic(ctx, topic, id)
			}
		})
		if err == nil {
			b.mu.Lock()
			if b.behind[topic] == id {
				delete(b.behind, topic)
			}
			b.mu.Unlock()
			return
		}
		if ctx.Err() == nil {
			log.Printf("automations: the topic %q could not be read from its beginning, and is read again: %v", topic, err)
			b.pause(ctx)
		}
	}
}

// besideTheGroup reads each partition of a topic from its first message to its
// last, and at least to the offset the group has committed. They are read side by
// side: one that the group's offset is past the end of is waited for until as
// much has come, and that holds up none of the others.
func (b *Bus) besideTheGroup(ctx context.Context, dialer *kafka.Dialer, topic string) error {
	client, done := b.client()
	defer done()
	md, err := client.Metadata(ctx, &kafka.MetadataRequest{Topics: []string{topic}})
	if err != nil {
		return err
	}
	var partitions []int
	var ends []kafka.OffsetRequest
	for _, t := range md.Topics {
		if t.Name != topic {
			continue
		}
		if t.Error != nil {
			return t.Error
		}
		for _, p := range t.Partitions {
			partitions = append(partitions, p.ID)
			ends = append(ends, kafka.FirstOffsetOf(p.ID), kafka.LastOffsetOf(p.ID))
		}
	}
	offsets, err := client.ListOffsets(ctx, &kafka.ListOffsetsRequest{Topics: map[string][]kafka.OffsetRequest{topic: ends}})
	if err != nil {
		return err
	}
	group, err := client.OffsetFetch(ctx, &kafka.OffsetFetchRequest{GroupID: b.cfg.Group, Topics: map[string][]int{topic: partitions}})
	if err == nil {
		err = group.Error
	}
	if err != nil {
		return err
	}
	committed := map[int]int64{}
	for _, p := range group.Topics[topic] {
		if p.Error != nil {
			return p.Error
		}
		committed[p.Partition] = p.CommittedOffset
	}
	for _, p := range offsets.Topics[topic] {
		if p.Error != nil {
			return p.Error
		}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var all sync.WaitGroup
	for _, p := range offsets.Topics[topic] {
		end := max(p.LastOffset, committed[p.Partition])
		if p.FirstOffset >= end {
			continue
		}
		all.Add(1)
		go func() {
			defer all.Done()
			err := errors.New("it stopped on a fault")
			b.guard(func() { err = b.partition(ctx, dialer, topic, p.Partition, p.FirstOffset, end) })
			if err != nil {
				cancel(err) // all of them are read again
			}
		}()
	}
	all.Wait()
	return context.Cause(ctx)
}

// partition reads one partition from an offset to before another, and writes
// its facts. The marker that ends a transaction has an offset too, and comes as a
// message that is no fact: a partition that ends with one is read to its end.
func (b *Bus) partition(ctx context.Context, dialer *kafka.Dialer, topic string, number int, from, to int64) error {
	reader := kafka.NewReader(kafka.ReaderConfig{Brokers: b.cfg.Brokers, Topic: topic, Partition: number, Dialer: dialer,
		QueueCapacity: held, MinBytes: 1, MaxBytes: mostBytes, MaxWait: time.Second})
	defer reader.Close()
	if err := reader.SetOffset(from); err != nil {
		return err
	}
	for from < to {
		messages, err := gathered(ctx, reader)
		if err != nil {
			return err
		}
		if !b.write(ctx, messages) {
			return ctx.Err()
		}
		from = messages[len(messages)-1].Offset + 1
	}
	return nil
}

// gathered are some messages, one at least.
func gathered(ctx context.Context, reader *kafka.Reader) ([]kafka.Message, error) {
	first, err := reader.FetchMessage(ctx)
	if err != nil {
		return nil, err
	}
	messages, size := []kafka.Message{first}, len(first.Value)
	more, cancel := context.WithTimeout(ctx, gather)
	for len(messages) < mostAtOnce && size < mostBytes {
		m, err := reader.FetchMessage(more)
		if err != nil {
			break
		}
		messages, size = append(messages, m), size+len(m.Value)
	}
	cancel()
	return messages, nil
}

// portion reads some messages, writes the facts among them, and then commits
// their offsets. What is not written is not committed.
func (b *Bus) portion(ctx context.Context, reader *kafka.Reader) {
	messages, err := gathered(ctx, reader)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("automations: the facts could not be read, and are asked for again: %v", err)
			b.pause(ctx)
		}
		return
	}
	if !b.write(ctx, messages) {
		return
	}
	commit, done := context.WithTimeout(ctx, within)
	defer done()
	if err := reader.CommitMessages(commit, messages...); err != nil && ctx.Err() == nil {
		// They are read again some time, and written once all the same.
		log.Printf("automations: the offsets of %d facts could not be committed: %v", len(messages), err)
	}
}

// write writes the facts among messages, again until it is done. It is false
// where ctx ended before.
func (b *Bus) write(ctx context.Context, messages []kafka.Message) bool {
	facts := make([]store.Fact, 0, len(messages))
	for _, m := range messages {
		name := m.Topic[min(len(b.cfg.Prefix), len(m.Topic)):]
		if f, ok := Read(name, m.Topic, m.Partition, m.Offset, m.Value); ok {
			facts = append(facts, f)
		} else {
			b.leftOut(m.Topic)
		}
	}
	for {
		write, cancel := context.WithTimeout(ctx, within)
		n, err := b.cfg.Write(write, facts)
		cancel()
		if err == nil {
			if n > 0 && b.cfg.Wrote != nil {
				b.cfg.Wrote()
			}
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		log.Printf("automations: %d facts could not be written, and are written again: %v", len(facts), err)
		if !b.pause(ctx) {
			return false
		}
	}
}

// pause waits before the next try, and is false where ctx ended.
func (b *Bus) pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(b.cfg.Retry):
		return true
	}
}

// leftOut counts a message that is no fact, and says so once a minute at most,
// never with what it held.
func (b *Bus) leftOut(topic string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.left++
	if time.Since(b.leftSaid) < time.Minute {
		return
	}
	log.Printf("automations: %d messages of the bus were no facts and are left out, the last of %q", b.left, topic)
	b.left, b.leftSaid = 0, time.Now()
}

// guard keeps a fault to what it happened in.
func (b *Bus) guard(fn func()) {
	defer func() {
		if fault := recover(); fault != nil {
			log.Printf("automations: the reading of the facts stopped on a fault and goes on: %q at %q", fmt.Sprint(fault), string(debug.Stack()))
			time.Sleep(b.cfg.Retry)
		}
	}()
	fn()
}
