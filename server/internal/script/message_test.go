package script

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"
)

// What portal-api takes from a script's process, which may say anything.

var asksForA = Job{Calls: []string{"a"}}

func TestWhatPortalAPITakes(t *testing.T) {
	for _, c := range []struct {
		message string
		job     Job
	}{
		{`{"answer":{}}`, Job{}},
		{`{"answer":{"a":[{"b":null}]},"steps":1000000}`, Job{}},
		{`{"ask":{"kind":"plan","command":"a","with":{}}}`, asksForA},
		{`{"ask":{"kind":"call","command":"a","with":{"n":1,"l":["x",true,2]}},"steps":3}`, asksForA},
		{`{"reason":"script-error","details":"x","line":4}`, Job{}},
		{`{}`, Job{Check: true}},
	} {
		if _, err := resultOf([]byte(c.message), c.job); err != nil {
			t.Errorf("%s: %v", c.message, err)
		}
	}
	deep := func(n int) string { return `{"a":` + strings.Repeat("[", n-1) + strings.Repeat("]", n-1) + `}` }
	if _, err := resultOf([]byte(`{"answer":`+deep(mostDeep)+`}`), Job{}); err != nil {
		t.Error(err)
	}
	full := asksForA
	full.Asked = make([]Asked, mostAsks)
	for _, c := range []struct {
		name, message string
		job           Job
	}{
		{"nothing", ``, Job{}},
		{"no JSON", `{`, Job{}},
		{"no map", `[]`, Job{}},
		{"null", `null`, Job{}},
		{"none of three", `{}`, Job{}},
		{"only steps", `{"steps":1}`, Job{}},
		{"two of three", `{"answer":{},"reason":"over-limit"}`, Job{}},
		{"two of three", `{"answer":{},"ask":{"kind":"plan","command":"a","with":{}}}`, asksForA},
		{"another field", `{"answer":{},"by":"x"}`, Job{}},
		{"a field twice", `{"answer":{},"answer":{"a":1}}`, Job{}},
		{"a name twice", `{"answer":{"a":1,"a":2}}`, Job{}},
		{"two messages", `{"answer":{}}{}`, Job{}},
		{"no UTF-8", "{\"answer\":{\"a\":\"\xff\"}}", Job{}},
		{"an answer that is a list", `{"answer":[]}`, Job{}},
		{"an answer that is null", `{"answer":null}`, Job{}},
		{"an answer too deep", `{"answer":` + deep(mostDeep+1) + `}`, Job{}},
		{"an answer too long", `{"answer":{"a":"` + strings.Repeat("x", mostGiven) + `"}}`, Job{}},
		{"an answer to a code only read", `{"answer":{}}`, Job{Check: true}},
		{"an ask of a code only read", `{"ask":{"kind":"plan","command":"a","with":{}}}`, Job{Check: true, Calls: []string{"a"}}},
		{"too many steps", `{"answer":{},"steps":1000001}`, Job{}},
		{"fewer than no steps", `{"answer":{},"steps":-1}`, Job{}},
		{"a line that is none", `{"reason":"script-error","line":-1}`, Job{}},
		{"a line past every code", `{"reason":"script-error","line":65537}`, Job{}},
		{"another reason", `{"reason":"refused","details":"x"}`, Job{}},
		{"details too long", `{"reason":"script-error","details":"` + strings.Repeat("x", mostDetails+1) + `"}`, Job{}},
		{"details of an answer", `{"answer":{},"details":"x"}`, Job{}},
		{"another command", `{"ask":{"kind":"call","command":"b","with":{}}}`, asksForA},
		{"another kind", `{"ask":{"kind":"approve","command":"a","with":{}}}`, asksForA},
		{"a field of an ask", `{"ask":{"kind":"call","command":"a","with":{},"key":"x"}}`, asksForA},
		{"an ask too many", `{"ask":{"kind":"call","command":"a","with":{}}}`, full},
		{"no inputs", `{"ask":{"kind":"call","command":"a"}}`, asksForA},
		{"inputs that are a list", `{"ask":{"kind":"call","command":"a","with":[]}}`, asksForA},
		{"an empty input", `{"ask":{"kind":"call","command":"a","with":{"x":""}}}`, asksForA},
		{"an empty list", `{"ask":{"kind":"call","command":"a","with":{"x":[]}}}`, asksForA},
		{"null as an input", `{"ask":{"kind":"call","command":"a","with":{"x":null}}}`, asksForA},
		{"a map as an input", `{"ask":{"kind":"call","command":"a","with":{"x":{"y":1}}}}`, asksForA},
		{"a list in a list", `{"ask":{"kind":"call","command":"a","with":{"x":[[1]]}}}`, asksForA},
		{"inputs too long", `{"ask":{"kind":"call","command":"a","with":{"x":"` + strings.Repeat("x", mostGiven) + `"}}}`, asksForA},
	} {
		if r, err := resultOf([]byte(c.message), c.job); err == nil {
			t.Errorf("%s: taken as %+v", c.name, r)
		}
	}
}

func TestAMessageHasItsLength(t *testing.T) {
	var b bytes.Buffer
	if err := send(&b, []byte("abc"), 3); err != nil {
		t.Fatal(err)
	}
	if b.String() != "\x00\x00\x00\x03abc" {
		t.Fatalf("%q", &b)
	}
	if got, err := receive(iotest.OneByteReader(bytes.NewReader(b.Bytes())), 3); err != nil || string(got) != "abc" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := receive(bytes.NewReader(b.Bytes()), 2); err != errTooLong {
		t.Errorf("one longer than it may be: %v", err)
	}
	if err := send(io.Discard, []byte("abc"), 2); err != errTooLong {
		t.Errorf("one longer than it may be is sent: %v", err)
	}
	for _, half := range []string{"", "\x00\x00", "\x00\x00\x00\x03", "\x00\x00\x00\x03ab"} {
		if _, err := receive(strings.NewReader(half), 3); err == nil {
			t.Errorf("%q is taken", half)
		}
	}
	// What is only said takes no memory.
	if n := testing.AllocsPerRun(1, func() {
		_, _ = receive(strings.NewReader("\x00\x03\xff\xffx"), mostResult)
	}); n > 20 {
		t.Errorf("%.0f pieces of memory for one byte", n)
	}
}

// Whatever a process writes, portal-api takes only what it may ask or answer,
// and reads it as it reads any other text of JSON.
func FuzzResult(f *testing.F) {
	for _, seed := range []string{
		`{"answer":{"a":[1,"x",null,true,{"b":1.5e3}]},"steps":4}`,
		`{"ask":{"kind":"call","command":"a","with":{"n":1,"l":["x",true]}},"steps":3}`,
		`{"reason":"over-limit","details":"steps: 1000000","line":4}`,
		`{"answer":{},"answer":null}`, `{"Answer":{}}`, `{}`, `{"answer":{"\u0061":1,"a":2}}`, "{\"answer\":{\"a\":\"\xff\"}}",
	} {
		var b bytes.Buffer
		_ = send(&b, []byte(seed), mostResult)
		f.Add(b.Bytes(), uint8(0))
		f.Add(b.Bytes(), uint8(1))
	}
	f.Fuzz(func(t *testing.T, said []byte, kind uint8) {
		job := asksForA
		job.Check = kind%2 == 1
		job.Asked = make([]Asked, int(kind)%(mostAsks+1))
		message, err := receive(bytes.NewReader(said), mostResult)
		if err != nil {
			return
		}
		r, err := resultOf(message, job)
		if err != nil {
			return
		}
		switch {
		case r.Ask != nil:
			if job.Check || r.Answer != nil || r.Reason != "" || r.Ask.Command != "a" || r.Ask.Kind != Plan && r.Ask.Kind != Call || len(job.Asked) >= mostAsks {
				t.Fatalf("an ask it may not make: %+v", r)
			}
			var with map[string]any
			if err := json.Unmarshal(r.Ask.With, &with); err != nil || with == nil {
				t.Fatalf("inputs that are none: %s", r.Ask.With)
			}
		case r.Answer != nil:
			var answer map[string]any
			if err := json.Unmarshal(r.Answer, &answer); err != nil && !strings.Contains(err.Error(), "cannot unmarshal number") || answer == nil || len(r.Answer) > mostGiven || job.Check {
				t.Fatalf("an answer that is none: %s, %v", r.Answer, err)
			}
		case r.Reason == "" && !job.Check:
			t.Fatal("nothing is taken for something")
		}
		if !utf8.ValidString(r.Details) || len(r.Details) > mostDetails || r.Steps > mostSteps {
			t.Fatalf("%+v", r)
		}
	})
}

// The language's reader and writer of JSON give back what they were given.
func FuzzValue(f *testing.F) {
	for _, seed := range []string{`{"b":1,"a":[1.5,-0,"é\n",null,true]}`, `{"n":123456789012345678901234567890}`, `{"n":1e-7}`, `[]`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, text []byte) {
		if plain(text, mostDeep) != nil || !utf8.Valid(text) || len(text) > mostGiven/8 {
			return
		}
		v, err := valueOf(text)
		if err != nil {
			return
		}
		once, err := jsonOf(v, "x")
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		again, err := valueOf(once)
		if err != nil {
			t.Fatalf("%s: %v", once, err)
		}
		if twice, err := jsonOf(again, "x"); err != nil || !bytes.Equal(once, twice) {
			t.Fatalf("%s, then %s, %v", once, twice, err)
		}
	})
}

// What a container is held to, in both forms the kernel tells it.
func TestTheRoomOfAContainer(t *testing.T) {
	for _, c := range []struct {
		name  string
		of    string
		files map[string]string
		most  uint64
		held  bool
	}{
		{"its own", "0::/\n", map[string]string{"memory.max": "335544320\n"}, 320 << 20, true},
		{"none", "0::/\n", map[string]string{"memory.max": "max\n"}, 0, false},
		{"nothing said", "0::/\n", nil, 0, false},
		{"seen from outside", "0::/pods/one\n", map[string]string{"memory.max": "268435456\n"}, 256 << 20, true},
		{"the least around it", "0::/pods/one\n", map[string]string{"pods/one/memory.max": "max\n", "pods/memory.max": "268435456\n", "memory.max": "335544320\n"}, 256 << 20, true},
		{"the older form", "5:cpu,cpuacct:/one\n4:memory:/one\n", map[string]string{"memory/one/memory.limit_in_bytes": "335544320\n", "memory/memory.limit_in_bytes": "9223372036854771712\n"}, 320 << 20, true},
		{"no memory in it", "5:cpu:/\n", map[string]string{"memory.max": "1\n", "memory/memory.limit_in_bytes": "1\n"}, 0, false},
		{"no form at all", "x\n", map[string]string{"memory.max": "1\n"}, 0, false},
	} {
		dir := t.TempDir()
		names := []string{}
		for name := range c.files {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(c.files[name]), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		of := filepath.Join(dir, "of")
		if err := os.WriteFile(of, []byte(c.of), 0o644); err != nil {
			t.Fatal(err)
		}
		if most, held := container(groups{of: of, root: dir}); most != c.most || held != c.held {
			t.Errorf("%s: %d, %v", c.name, most, held)
		}
	}
	if _, held := container(groups{of: "/nowhere", root: "/"}); held {
		t.Error("a system without groups holds something")
	}
}
