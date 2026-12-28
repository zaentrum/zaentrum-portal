package flow

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Where the shared texts stand: a copy of zaentrum/schemas, automations/v1.
var sharedDir = "testdata/shared"

type texts struct {
	Codes struct {
		Fault   []string `json:"fault"`
		Problem []string `json:"problem"`
		Hint    []string `json:"hint"`
	} `json:"codes"`
	Installation Installation `json:"installation"`
	Read         []struct {
		Name    string          `json:"name"`
		Typed   string          `json:"typed"`
		Written string          `json:"written"`
		As      json.RawMessage `json:"as"`
	} `json:"read"`
	Refused []struct {
		Name  string `json:"name"`
		Line  int    `json:"line"`
		Code  string `json:"code"`
		Typed string `json:"typed"`
	} `json:"refused"`
	Problems []struct {
		Name     string   `json:"name"`
		Typed    string   `json:"typed"`
		NotYet   NotYet   `json:"notYet"`
		Problems [][3]any `json:"problems"`
	} `json:"problems"`
}

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func shared(t testing.TB) texts {
	t.Helper()
	var s texts
	if err := json.Unmarshal(readFile(t, filepath.Join(sharedDir, "texts.json")), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Read) == 0 || len(s.Refused) == 0 || len(s.Problems) == 0 || len(s.Installation.Commands) == 0 {
		t.Fatal("the shared texts are empty")
	}
	return s
}

// The copies are the ones of the commit testdata/pinned names: a file changed,
// added or left out here differs from its hash.
func TestTheCopiesAreThePinnedOnes(t *testing.T) {
	lines := strings.Split(strings.TrimSpace(string(readFile(t, "testdata/pinned"))), "\n")
	from := strings.Fields(lines[0])
	if len(from) != 3 || from[0] != "zaentrum/schemas" || len(from[1]) != 40 || from[2] != "automations/v1" {
		t.Fatalf("the first line names no commit of zaentrum/schemas: %q", lines[0])
	}
	pinned := map[string]string{}
	for _, l := range lines[1:] {
		sum, path, _ := strings.Cut(l, " ")
		pinned[path] = sum
	}
	there := []string{"shape.json", "signs.json"}
	err := filepath.WalkDir("testdata/shared", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			there = append(there, filepath.ToSlash(path))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range there {
		sum := sha256.Sum256(readFile(t, path))
		if got := hex.EncodeToString(sum[:]); got != pinned[path] {
			t.Errorf("%s differs from the copy of %s: its hash is %s, pinned %q", path, from[1], got, pinned[path])
		}
	}
	if len(pinned) != len(there) {
		t.Errorf("%d files are pinned and %d are here", len(pinned), len(there))
	}
}

func asJSON(t testing.TB, data []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return string(canonical(nil, v))
}

func same(a, b Definition) bool { return reflect.DeepEqual(a, b) }

func TestSharedRead(t *testing.T) {
	for _, c := range shared(t).Read {
		t.Run(c.Name, func(t *testing.T) {
			d, _, err := Parse(c.Typed)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := string(canonical(nil, d)), asJSON(t, c.As); got != want {
				t.Errorf("read as\n%s\nwant\n%s", got, want)
			}
			if got := Write(d); got != c.Written {
				t.Errorf("written\n%q\nwant\n%q", got, c.Written)
			}
			again, _, err := Parse(c.Written)
			if err != nil {
				t.Fatal(err)
			}
			if !same(again, d) || Write(again) != c.Written {
				t.Errorf("the written text does not read back as it was")
			}
		})
	}
}

func TestSharedRefused(t *testing.T) {
	for _, c := range shared(t).Refused {
		t.Run(c.Name, func(t *testing.T) {
			_, _, err := Parse(c.Typed)
			var f Fault
			if !errors.As(err, &f) || f.Line != c.Line || f.Code != c.Code {
				t.Errorf("got %v, want line %d: %s", err, c.Line, c.Code)
			}
		})
	}
}

func TestSharedProblems(t *testing.T) {
	s := shared(t)
	for _, c := range s.Problems {
		t.Run(c.Name, func(t *testing.T) {
			d, lines, err := Parse(c.Typed)
			if err != nil {
				t.Fatal(err)
			}
			inst := s.Installation
			inst.NotYet = c.NotYet
			got := [][3]any{}
			for _, f := range Locate(Check(d, &inst), lines) {
				got = append(got, [3]any{float64(f.Line), f.Path, f.Code})
			}
			if !reflect.DeepEqual(got, c.Problems) {
				t.Errorf("got\n%v\nwant\n%v", got, c.Problems)
			}
		})
	}
}

func TestSharedHints(t *testing.T) {
	codes := shared(t).Codes
	for _, c := range codes.Problem {
		if Hint(c) != slices.Contains(codes.Hint, c) {
			t.Errorf("Hint(%q) = %v", c, Hint(c))
		}
	}
}

func examples(t testing.TB) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range []string{"campaign", "floor", "nightly"} {
		out[name] = string(readFile(t, filepath.Join(sharedDir, "examples", name+".yaml")))
	}
	return out
}

func TestSharedExamples(t *testing.T) {
	for name, src := range examples(t) {
		t.Run(name, func(t *testing.T) {
			d, _, err := Parse(src)
			if err != nil {
				t.Fatal(err)
			}
			if got := Write(d); got != src {
				t.Errorf("written otherwise:\n%s", got)
			}
			if p := Check(d, nil); len(p) > 0 {
				t.Errorf("problems: %v", p)
			}
			// As JSON and back, as a route or a database has it.
			data, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			read, err := Decode(data)
			if err != nil || !same(read, d) {
				t.Errorf("Decode: %v", err)
			}
			if bytes.Contains(data, []byte(`"notes"`)) != strings.Contains(src, "#") {
				t.Errorf("the remarks and the text disagree")
			}
		})
	}
}

func TestLocateNamesTheStep(t *testing.T) {
	for path, step := range map[string]string{
		"starts/go/cron":                        "",
		"steps":                                 "",
		"steps/a/limit":                         "a",
		"steps/a/steps/b/with/steps":            "b",
		"steps/a/branches/one/steps/c/show/x":   "c",
		"steps/a/branches/one/first":            "a",
		"steps/a/with/steps/x":                  "a",
		"steps/a/steps/b/steps/d/next":          "d",
		"steps/branches/branches/x/steps/e/yes": "e",
	} {
		if got := stepOf(path); got != step {
			t.Errorf("stepOf(%q) = %q, want %q", path, got, step)
		}
	}
}
