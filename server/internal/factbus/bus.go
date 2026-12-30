// Package factbus reads the facts of the platform's bus for the runner of the
// automations (section The runner of the specification, R.C49).
//
// All portal-apis are one consumer group, so that each fact is read by one of
// them. A fact is written first, and its offset committed then. The group
// reads the topics of the facts that are named now and are there; a topic that
// isn't holds up no other, and is not created. Where none is named, nothing is
// connected to.
package factbus

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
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
	Group   string // of the consumers, one for all portal-apis
	// Names are the facts that are named now.
	Names func(ctx context.Context) ([]string, error)
	// Write writes facts in one change, and answers how many are new.
	Write func(ctx context.Context, facts []store.Fact) (int, error)
	// Wrote is told where new facts were written.
	Wrote func()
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
	return &Bus{cfg: cfg, away: []string{}}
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
				there, away, err := b.topics(ctx, names)
				named, asked = names, time.Now()
				if err != nil {
					// Who reads goes on trying by itself.
					if ctx.Err() == nil {
						b.missing(names)
					}
					return
				}
				b.missing(away)
				// The group is joined anew only where what it reads changes.
				if cur != nil && slices.Equal(cur.topics, there) {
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

// topics asks the bus which topics of the names it has. It asks for all of
// them, which creates none.
func (b *Bus) topics(ctx context.Context, names []string) (there, away []string, err error) {
	if len(b.cfg.Brokers) == 0 {
		return nil, names, nil
	}
	client := &kafka.Client{Addr: kafka.TCP(b.cfg.Brokers...), Timeout: 10 * time.Second}
	transport := &kafka.Transport{TLS: b.cfg.TLS, Dial: b.cfg.Dial}
	defer transport.CloseIdleConnections()
	client.Transport = transport
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	md, err := client.Metadata(ctx, &kafka.MetadataRequest{})
	if err != nil {
		return nil, nil, err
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
	return there, away, nil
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
	go func() {
		defer close(r.done)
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

// portion reads some messages, writes the facts among them, and then commits
// their offsets. What is not written is not committed.
func (b *Bus) portion(ctx context.Context, reader *kafka.Reader) {
	first, err := reader.FetchMessage(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("automations: the facts could not be read, and are asked for again: %v", err)
			b.pause(ctx)
		}
		return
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
			break
		}
		if ctx.Err() != nil {
			return
		}
		log.Printf("automations: %d facts could not be written, and are written again: %v", len(facts), err)
		if !b.pause(ctx) {
			return
		}
	}
	commit, done := context.WithTimeout(ctx, within)
	defer done()
	if err := reader.CommitMessages(commit, messages...); err != nil && ctx.Err() == nil {
		// They are read again some time, and written once all the same.
		log.Printf("automations: the offsets of %d facts could not be committed: %v", len(messages), err)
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
