package factbus

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

func TestWhatOfAMessageIsAFact(t *testing.T) {
	at := time.Date(2030, 4, 5, 6, 7, 8, 0, time.UTC)
	long := strings.Repeat("x", 300)
	read := func(value string) (store.Fact, bool) { return Read("a.b", "p.a.b", 3, 41, []byte(value)) }
	for _, c := range []struct {
		name, value string
		want        store.Fact
	}{
		{"all said", `{"eventId":"e1","occurredAt":"2030-04-05T06:07:08Z","itemId":"i1","extraId":"x1","runId":"r1"}`,
			store.Fact{Event: "e1", Occurred: at, Coarse: true, Subject: "item:i1", Run: "r1"}},
		{"a fraction of a second", `{"eventId":"e1","occurredAt":"2030-04-05T08:07:08.25+02:00","extraId":"x1"}`,
			store.Fact{Event: "e1", Occurred: at.Add(250 * time.Millisecond), Subject: "extra:x1"}},
		{"a comma for the fraction", `{"eventId":"e1","occurredAt":"2030-04-05T06:07:08,000Z"}`,
			store.Fact{Event: "e1", Occurred: at}},
		{"no event id: where it stood", `{"occurredAt":"2030-04-05T06:07:08Z"}`,
			store.Fact{Event: "@p.a.b/3/41/", Occurred: at, Coarse: true}},
		{"names are exact", `{"EventId":"no","occurredAt":"2030-04-05T06:07:08Z","ItemID":"no"}`,
			store.Fact{Event: "@p.a.b/3/41/", Occurred: at, Coarse: true}},
		{"words that are none", `{"eventId":7,"occurredAt":"2030-04-05T06:07:08Z","itemId":{},"runId":null}`,
			store.Fact{Event: "@p.a.b/3/41/", Occurred: at, Coarse: true}},
	} {
		got, ok := read(c.value)
		if strings.HasSuffix(c.want.Event, "/") { // and what it says
			sum := sha256.Sum256([]byte(c.value))
			c.want.Event += hex.EncodeToString(sum[:8])
		}
		c.want.Name, c.want.Body = "a.b", c.value
		if !ok || got != c.want {
			t.Errorf("%s: %v %+v", c.name, ok, got)
		}
	}
	// A word past the length kept is kept as its hash, the same for the same.
	of := `{"eventId":"` + long + `","occurredAt":"2030-04-05T06:07:08Z","itemId":"` + long + `","runId":"` + long + `y"}`
	got, ok := read(of)
	if !ok || !strings.HasPrefix(got.Event, "sha256:") || len(got.Event) != 7+64 || got.Subject != "item:"+got.Event || got.Run == got.Event {
		t.Errorf("long words: %+v", got)
	}

	when := `"occurredAt":"2030-04-05T06:07:08Z"`
	fits := `{` + when + `,"x":"` + strings.Repeat("a", MostBody-len(when)-9) + `"}`
	if len(fits) != MostBody {
		t.Fatalf("%d", len(fits))
	}
	if _, ok := read(fits); !ok {
		t.Error("a body of the most is left out")
	}
	for name, value := range map[string]string{
		"one byte too long":        fits[:len(fits)-2] + `a"}`,
		"nothing":                  "",
		"no JSON":                  "hello",
		"a list":                   `[{` + when + `}]`,
		"null":                     "null",
		"half an object":           `{` + when,
		"two objects":              `{` + when + `}{}`,
		"no time":                  `{"eventId":"e"}`,
		"a time that is none":      `{"occurredAt":"yesterday"}`,
		"a time that is no text":   `{"occurredAt":1}`,
		"a byte that is no UTF-8":  "{" + when + ",\"x\":\"\xff\"}",
		"a zero byte":              "{" + when + ",\"x\":\"\x00\"}",
		"a zero character in a id": `{` + when + `,"eventId":"a\u0000"}`,
		"in what it is about":      `{` + when + `,"itemId":"\u0000"}`,
		"in a run":                 `{` + when + `,"runId":"\u0000"}`,
	} {
		if f, ok := read(value); ok {
			t.Errorf("%s is taken for a fact: %+v", name, f)
		}
	}
	// One written out in a part nothing is read of is the body's own, which is
	// kept as text.
	if _, ok := read(`{` + when + `,"x":"\u0000"}`); !ok {
		t.Error("an escaped zero in the body")
	}
}
