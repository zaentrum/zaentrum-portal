package factbus

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/protocol"
	"github.com/segmentio/kafka-go/protocol/apiversions"
)

// The ids of the topics. A bus gives a topic an id of its own when it is made,
// so one that was deleted and made again has another under the same name. The
// Kafka client in use asks for no version of the metadata that tells them, so
// this one question is written and read here, over the client's connection.

const (
	// idsVersion is the first version of the metadata with ids.
	idsVersion = 10
	// mostIDs bounds the answer.
	mostIDs = 64 << 20
)

// topicIDs are the ids of the bus's topics by name, none where the bus is older
// than they are.
func topicIDs(ctx context.Context, client *kafka.Client) (map[string]string, error) {
	res, err := client.Transport.RoundTrip(ctx, client.Addr, idsQuestion{})
	if err != nil {
		return nil, err
	}
	ids, ok := res.(idsAnswer)
	if !ok {
		return nil, fmt.Errorf("the ids of the topics were answered with a %T", res)
	}
	return ids, nil
}

type idsQuestion struct{}

type idsAnswer map[string]string

func (idsQuestion) ApiKey() protocol.ApiKey { return protocol.Metadata }
func (idsAnswer) ApiKey() protocol.ApiKey   { return protocol.Metadata }

// Required and RawExchange are the client's way for a message that is written
// and read by itself.
func (idsQuestion) Required(map[protocol.ApiKey]int16) bool { return true }

func (idsQuestion) RawExchange(rw io.ReadWriter) (protocol.Message, error) {
	res, err := protocol.RoundTrip(rw, 0, 1, "", &apiversions.Request{})
	if err != nil {
		return nil, err
	}
	knows := false
	for _, k := range res.(*apiversions.Response).ApiKeys {
		knows = knows || protocol.ApiKey(k.ApiKey) == protocol.Metadata && k.MinVersion <= idsVersion && idsVersion <= k.MaxVersion
	}
	if !knows {
		return idsAnswer{}, nil
	}
	const number = 2
	ask := []byte{0, 0, 0, 0} // its length
	ask = binary.BigEndian.AppendUint16(ask, uint16(protocol.Metadata))
	ask = binary.BigEndian.AppendUint16(ask, idsVersion)
	ask = binary.BigEndian.AppendUint32(ask, number)
	ask = append(ask,
		0xff, 0xff, // no name of a client
		0,       // no tagged fields
		0,       // no list of topics: all of them
		0,       // make none
		0, 0, 0, // no rights asked for, no tagged fields
	)
	binary.BigEndian.PutUint32(ask, uint32(len(ask)-4))
	if _, err := rw.Write(ask); err != nil {
		return nil, err
	}
	var size [4]byte
	if _, err := io.ReadFull(rw, size[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > mostIDs {
		return nil, fmt.Errorf("the ids of the topics are %d bytes", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(rw, body); err != nil {
		return nil, err
	}
	return readIDs(body, number)
}

// readIDs reads the answer with that number.
func readIDs(body []byte, number uint32) (idsAnswer, error) {
	c := cursor{rest: body}
	if got := c.int32(); got != number && !c.broken {
		return nil, fmt.Errorf("the ids of the topics came under the number %d", got)
	}
	c.tags()
	c.take(4) // how long the bus holds the asker back
	for range c.count() {
		c.take(4) // a broker: its number, host, port and rack
		c.text()
		c.take(4)
		c.text()
		c.tags()
	}
	c.text()  // the cluster
	c.take(4) // who controls it
	out := idsAnswer{}
	for range c.count() {
		fault := c.take(2)
		name, id := c.text(), c.take(16)
		c.take(1) // whether it is the bus's own
		for range c.count() {
			c.take(2 + 4 + 4 + 4) // a partition: its error, number, leader and epoch
			for range 3 {         // its copies, those in step, and those away
				c.take(4 * c.count())
			}
			c.tags()
		}
		c.take(4) // the rights to it
		c.tags()
		if c.broken {
			break
		}
		if binary.BigEndian.Uint16(fault) == 0 && [16]byte(id) != [16]byte{} {
			out[name] = hex.EncodeToString(id)
		}
	}
	if c.broken {
		return nil, errors.New("the ids of the topics broke off")
	}
	return out, nil
}

// cursor reads the compact forms of the bus's protocol. Past the end it is
// broken, and counts nothing more.
type cursor struct {
	rest   []byte
	broken bool
}

func (c *cursor) take(n int) []byte {
	if c.broken || n < 0 || n > len(c.rest) {
		c.broken = true
		return nil
	}
	out := c.rest[:n]
	c.rest = c.rest[n:]
	return out
}

func (c *cursor) int32() uint32 {
	b := c.take(4)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}

func (c *cursor) varint() int {
	v, n := binary.Uvarint(c.rest)
	if c.broken || n <= 0 || v > mostIDs {
		c.broken = true
		return 0
	}
	c.rest = c.rest[n:]
	return int(v)
}

// count is how long a list or a text is, 0 for one that is null. Every entry
// takes a byte at least, so none is longer than what is left.
func (c *cursor) count() int {
	n := max(c.varint()-1, 0)
	if n > len(c.rest) {
		c.broken = true
		return 0
	}
	return n
}

func (c *cursor) text() string { return string(c.take(c.count())) }

func (c *cursor) tags() {
	for range c.varint() {
		c.varint()
		c.take(c.varint())
		if c.broken {
			return
		}
	}
}
