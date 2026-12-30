package factbus

import (
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

// kept is where the ids of the topics are kept.
type kept struct {
	mu  sync.Mutex
	ids map[string]string
}

func (k *kept) read(context.Context) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return maps.Clone(k.ids), nil
}

func (k *kept) keep(_ context.Context, topic, id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ids[topic] = id
	return nil
}

func (k *kept) of(topic string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.ids[topic]
}

// idOf is the id the bus gives a topic now, "" where it has none of that name.
func idOf(t *testing.T, at []string, topic string) string {
	t.Helper()
	c := client(at)
	transport := &kafka.Transport{}
	defer transport.CloseIdleConnections()
	c.Transport = transport
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ids, err := topicIDs(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	return ids[topic]
}

// makeAgain deletes a topic and makes it again with messages in it. The bus of
// the tests may make one that is asked about, which is a new one too.
func makeAgain(t *testing.T, at []string, topic string, partitions int, values ...string) {
	t.Helper()
	was := idOf(t, at, topic)
	res, err := client(at).DeleteTopics(context.Background(), &kafka.DeleteTopicsRequest{Topics: []string{topic}})
	if err == nil {
		err = res.Errors[topic]
	}
	if err != nil {
		t.Fatal(err)
	}
	until(t, "made again", func() bool {
		if id := idOf(t, at, topic); id != "" && id != was {
			return true
		}
		_, _ = client(at).CreateTopics(context.Background(), &kafka.CreateTopicsRequest{
			Topics: []kafka.TopicConfig{{Topic: topic, NumPartitions: partitions, ReplicationFactor: 1}}})
		return false
	})
	send(t, at, topic, values...)
}

// nameless are facts without an eventId.
func nameless(word string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf(`{"occurredAt":%q,"itemId":"%s-%d"}`, time.Now().UTC().Format(time.RFC3339Nano), word, i)
	}
	return out
}

// A topic that is deleted and made again while it is read begins at 0 again:
// the group goes on at the old one's place, in the new one's midst or past its
// end. All of the new one is read, and what was read is not written twice.
func TestATopicThatIsMadeAgainIsReadFromItsBeginning(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	topic := prefix + "a.b"
	makeTopic(t, at, topic, 1)
	send(t, at, topic, nameless("old", 50)...)
	w, ids := newWritten(), &kept{ids: map[string]string{}}
	names := &named{names: []string{"a.b"}}
	// Long between two looks at the topics, so that the reading does not see it.
	cfg := Config{Brokers: at, Prefix: prefix, Group: group, Names: names.read, Write: w.write,
		Topics: ids.read, KeepTopic: ids.keep, Again: 15 * time.Second}
	run(t, cfg)
	until(t, "read", func() bool { return w.count() == 50 && committed(t, at, group, topic, 1) == 50 })
	first := idOf(t, at, topic)
	until(t, "its id is kept", func() bool { return first != "" && ids.of(topic) == first })

	makeAgain(t, at, topic, 1, nameless("new", 80)...)
	second := idOf(t, at, topic)
	until(t, "all of the new one", func() bool { return w.count() == 130 })
	until(t, "its new id is kept", func() bool { return second != first && ids.of(topic) == second })
	send(t, at, topic, nameless("more", 5)...)
	until(t, "and it goes on", func() bool { return w.count() == 135 })
}

// It is made again while nothing reads it, and the group's place is the old
// one's all the same: the id that was kept says so.
func TestATopicThatWasMadeAgainWhileNothingRead(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	topic := prefix + "a.b"
	makeTopic(t, at, topic, 2)
	send(t, at, topic, facts("new", 40)...)
	ids := &kept{ids: map[string]string{topic: "of the one before"}}
	// The place the old one was read to, past the new one's end in one of its
	// partitions.
	res, err := client(at).OffsetCommit(context.Background(), &kafka.OffsetCommitRequest{GroupID: group, GenerationID: -1,
		Topics: map[string][]kafka.OffsetCommit{topic: {{Partition: 0, Offset: 10}, {Partition: 1, Offset: 25}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Topics[topic] {
		if p.Error != nil {
			t.Fatal(p.Error)
		}
	}
	w := newWritten()
	run(t, Config{Brokers: at, Prefix: prefix, Group: group, Names: (&named{names: []string{"a.b"}}).read, Write: w.write,
		Topics: ids.read, KeepTopic: ids.keep})
	until(t, "all that is there", func() bool { return w.count() == 40 })
	if id := ids.of(topic); id != "of the one before" {
		t.Errorf("done before the group's place is reached: %q", id)
	}
	send(t, at, topic, facts("more", 20)...)
	until(t, "what comes before the group's place", func() bool { return w.count() == 60 })
	until(t, "its id is kept", func() bool { return ids.of(topic) == idOf(t, at, topic) })
}

// place has the group stand at those offsets, one for each partition.
func place(t *testing.T, at []string, group, topic string, offsets ...int64) {
	t.Helper()
	all := []kafka.OffsetCommit{}
	for i, offset := range offsets {
		all = append(all, kafka.OffsetCommit{Partition: i, Offset: offset})
	}
	res, err := client(at).OffsetCommit(context.Background(), &kafka.OffsetCommitRequest{GroupID: group, GenerationID: -1,
		Topics: map[string][]kafka.OffsetCommit{topic: all}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Topics[topic] {
		if p.Error != nil {
			t.Fatal(p.Error)
		}
	}
}

// The group's place is past the new end of one partition: what is in the others
// is read all the same, whichever that one is.
func TestAPartitionThatIsShorterThanBeforeHoldsUpNoOther(t *testing.T) {
	for _, offsets := range [][]int64{{25, 10, 10}, {10, 25, 10}, {10, 10, 25}} {
		t.Run(fmt.Sprint(offsets), func(t *testing.T) {
			at := brokers(t)
			prefix, group := own()
			topic := prefix + "a.b"
			makeTopic(t, at, topic, 3)
			send(t, at, topic, facts("new", 60)...)
			ids := &kept{ids: map[string]string{topic: "of the one before"}}
			place(t, at, group, topic, offsets...)
			w := newWritten()
			run(t, Config{Brokers: at, Prefix: prefix, Group: group, Names: (&named{names: []string{"a.b"}}).read, Write: w.write,
				Topics: ids.read, KeepTopic: ids.keep})
			until(t, "all that is there", func() bool { return w.count() == 60 })
			if id := ids.of(topic); id != "of the one before" {
				t.Errorf("done before the group's place is reached: %q", id)
			}
			send(t, at, topic, facts("more", 30)...)
			until(t, "its id is kept", func() bool { return ids.of(topic) == idOf(t, at, topic) })
			until(t, "all of it", func() bool { return w.count() == 90 })
		})
	}
}

// A partition that ends with the marker of a transaction is read to its end: no
// message comes behind the marker.
func TestATopicMadeAgainThatEndsWithATransaction(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	topic := prefix + "a.b"
	makeTopic(t, at, topic, 1)
	send(t, at, topic, facts("new", 5)...)
	ctx, c, name := context.Background(), client(at), topic+".writer"
	var who *kafka.ProducerSession
	until(t, "a transaction can begin", func() bool { // its coordinator may not be there yet
		res, err := c.InitProducerID(ctx, &kafka.InitProducerIDRequest{TransactionalID: name, TransactionTimeoutMs: 10_000})
		if err != nil || res.Error != nil {
			return false
		}
		who = res.Producer
		return true
	})
	until(t, "the partition is in it", func() bool {
		res, err := c.AddPartitionsToTxn(ctx, &kafka.AddPartitionsToTxnRequest{TransactionalID: name, ProducerID: who.ProducerID,
			ProducerEpoch: who.ProducerEpoch, Topics: map[string][]kafka.AddPartitionToTxn{topic: {{Partition: 0}}}})
		return err == nil && res.Topics[topic][0].Error == nil
	})
	if res, err := c.EndTxn(ctx, &kafka.EndTxnRequest{TransactionalID: name, ProducerID: who.ProducerID, ProducerEpoch: who.ProducerEpoch,
		Committed: true}); err != nil || res.Error != nil {
		t.Fatal(err, res)
	}
	until(t, "the marker is the last", func() bool {
		res, err := c.ListOffsets(ctx, &kafka.ListOffsetsRequest{Topics: map[string][]kafka.OffsetRequest{topic: {kafka.LastOffsetOf(0)}}})
		return err == nil && res.Topics[topic][0].LastOffset == 6
	})
	ids, w := &kept{ids: map[string]string{topic: "of the one before"}}, newWritten()
	run(t, Config{Brokers: at, Prefix: prefix, Group: group, Names: (&named{names: []string{"a.b"}}).read, Write: w.write,
		Topics: ids.read, KeepTopic: ids.keep})
	until(t, "its id is kept", func() bool { return ids.of(topic) == idOf(t, at, topic) })
	if n := w.count(); n != 5 {
		t.Errorf("%d facts are kept, want 5", n)
	}
}

// More partitions of a topic that is read are read without a new look at the
// topics.
func TestPartitionsThatComeAreRead(t *testing.T) {
	at := brokers(t)
	prefix, group := own()
	topic := prefix + "a.b"
	makeTopic(t, at, topic, 1)
	send(t, at, topic, facts("a", 3)...)
	w := newWritten()
	run(t, Config{Brokers: at, Prefix: prefix, Group: group, Names: (&named{names: []string{"a.b"}}).read, Write: w.write, Again: time.Hour})
	until(t, "read", func() bool { return w.count() == 3 })
	res, err := client(at).CreatePartitions(context.Background(), &kafka.CreatePartitionsRequest{
		Topics: []kafka.TopicPartitionsConfig{{Name: topic, Count: 4}}})
	if err == nil {
		err = res.Errors[topic]
	}
	if err != nil {
		t.Fatal(err)
	}
	until(t, "four partitions", func() bool {
		md, err := client(at).Metadata(context.Background(), &kafka.MetadataRequest{Topics: []string{topic}})
		return err == nil && len(md.Topics) == 1 && len(md.Topics[0].Partitions) == 4
	})
	send(t, at, topic, facts("b", 40)...)
	until(t, "those of the new partitions too", func() bool { return w.count() == 43 })
}

// The answer with the ids, as the bus writes it.
func TestTheIdsOfTheTopicsAreRead(t *testing.T) {
	id := func(n byte) []byte { return slices.Concat(make([]byte, 15), []byte{n}) }
	topic := func(fault uint16, name string, id []byte) []byte {
		return slices.Concat(binary.BigEndian.AppendUint16(nil, fault), []byte{byte(len(name) + 1)}, []byte(name), id, []byte{0},
			// one partition: its error, number, leader and epoch, two copies, one in step, none away
			[]byte{2}, make([]byte, 14), []byte{3}, make([]byte, 8), []byte{2}, make([]byte, 4), []byte{1}, []byte{0},
			make([]byte, 4), []byte{0})
	}
	answer := slices.Concat([]byte{0, 0, 0, 2}, []byte{1, 5, 2, 'x', 'y'}, make([]byte, 4),
		[]byte{2, 0, 0, 0, 1, 2, 'h', 0, 0, 0, 9, 0, 0}, // one broker, without a rack
		[]byte{2, 'c'}, []byte{0, 0, 0, 1},
		[]byte{5}, topic(0, "a.b", id(7)), topic(0, "c.d", id(0)), topic(3, "e.f", id(8)), topic(0, "g.h", id(9)), []byte{0})
	got, err := readIDs(answer, 2)
	want := idsAnswer{"a.b": "00000000000000000000000000000007", "g.h": "00000000000000000000000000000009"}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := readIDs(answer, 3); err == nil {
		t.Error("the answer to another question is taken")
	}
	// Broken off anywhere it is no answer, and nothing falls over it.
	for n := range len(answer) - 1 {
		if got, err := readIDs(answer[:n], 2); err == nil {
			t.Fatalf("the first %d bytes are taken: %v", n, got)
		}
	}
	if _, err := readIDs(slices.Concat(answer[:33], []byte{0xff, 0xff, 0xff, 0x7f}), 2); err == nil {
		t.Error("a list of 268 million is taken")
	}
}
