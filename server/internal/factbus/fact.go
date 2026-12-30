package factbus

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What of a message of the bus is a fact (section The runner of the
// specification): a JSON object with the time it happened, in a text the
// database holds, of 64 KiB at most. Anything else is left out, and never
// stops the reading.

const (
	// MostBody is how long the body of a fact may be.
	MostBody = 64 << 10
	// mostWord is how long a word about a fact is kept as it is: its event and
	// what it is about. One past that is kept as its hash, which is as good a
	// name.
	mostWord = 256
)

// Read reads a message as the fact of that name, and answers false where it is
// none. A message without an eventId is named by where it stood and what it
// says: a topic that was made again counts from 0 again. So where such a topic
// is filled again with what it held and a message stands at another offset than
// before, that message is another fact, and counts twice; only an eventId tells
// that it is the same.
func Read(name, topic string, partition int, offset int64, value []byte) (store.Fact, bool) {
	var none store.Fact
	if len(value) > MostBody || !utf8.Valid(value) || bytes.IndexByte(value, 0) >= 0 {
		return none, false
	}
	// Names are exact: a map, as a struct's fields would take "EventId" too.
	var members map[string]json.RawMessage
	if json.Unmarshal(value, &members) != nil || members == nil {
		return none, false
	}
	held := true
	text := func(key string) string {
		var s string
		if json.Unmarshal(members[key], &s) != nil {
			return ""
		}
		// An escaped U+0000 is one once it is read, and no text of the
		// database's.
		held = held && strings.IndexByte(s, 0) < 0
		if len(s) > mostWord {
			sum := sha256.Sum256([]byte(s))
			return "sha256:" + hex.EncodeToString(sum[:])
		}
		return s
	}
	occurred := text("occurredAt")
	at, err := time.Parse(time.RFC3339, occurred)
	if err != nil {
		return none, false
	}
	f := store.Fact{Name: name, Event: text("eventId"), Occurred: at.UTC(), Coarse: !strings.ContainsAny(occurred, ".,"),
		Run: text("runId"), Body: string(value)}
	if f.Event == "" {
		sum := sha256.Sum256(value)
		f.Event = "@" + topic + "/" + strconv.Itoa(partition) + "/" + strconv.FormatInt(offset, 10) + "/" + hex.EncodeToString(sum[:8])
	}
	switch item, extra := text("itemId"), text("extraId"); {
	case item != "":
		f.Subject = "item:" + item
	case extra != "":
		f.Subject = "extra:" + extra
	}
	return f, held
}
