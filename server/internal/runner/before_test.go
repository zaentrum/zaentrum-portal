package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What the runner wrote before it had frames is in testdata/before-frames.json,
// made by the code of that time (PORTAL_WRITE_BEFORE=1 writes it; the code of
// today must never). A run of then goes on, and a flow without a frame has the
// entries it had then, byte for byte.

const beforeFile = "testdata/before-frames.json"

// beforeRun is a run that had not ended: its log with the texts.
type beforeRun struct {
	Name string        `json:"name"`
	Code string        `json:"code"`
	At   time.Time     `json:"at"`
	Log  []beforeEntry `json:"log"`
}

type beforeEntry struct {
	Number int               `json:"number"`
	At     time.Time         `json:"at"`
	Kind   string            `json:"kind"`
	Entry  string            `json:"entry"`
	Texts  map[string]string `json:"texts,omitempty"`
}

type beforeFrames struct {
	Runs []beforeRun `json:"runs"`
	// Random are the sums of the logs of the random flows, by their seeds.
	Random []string `json:"random"`
}

const beforeCode = "  - id: a\n    kind: action\n    command: catalog do\n    with:\n      x: \"{setting.n}\"\n    next: w\n" +
	"  - id: w\n    kind: wait\n    for: 2m\n    next: c\n" +
	"  - id: c\n    kind: choose\n    value: \"{a.n}\"\n    cases:\n      - name: again\n        is: [1]\n        next: a\n    otherwise: u\n" +
	"  - id: u\n    kind: action\n    command: catalog list\n    with:\n      y: \"{a.n}\"\n    until-done: true\n"

// beforeRuns are the three: in a wait, in a call without an answer after a loop
// back, and in the wait for the end of an action.
func beforeRuns(t *testing.T) []beforeRun {
	out := []beforeRun{}
	code := flowText(beforeCode)
	keep := func(name string, g *rig) {
		run := beforeRun{Name: name, Code: code, At: g.now}
		for _, x := range g.log {
			run.Log = append(run.Log, beforeEntry{x.Number, x.At, x.Kind, x.Entry, x.Texts})
		}
		out = append(out, run)
	}
	g := newRig(t, parsed(t, code), nil, M{"n": 5})
	g.call(Outcome{Kind: Answered, Answer: `{"n":1}`})
	if a := g.on(); a.Do != Wait {
		t.Fatalf("%+v", a)
	}
	keep("wait", g)
	g.now = g.now.Add(2 * time.Minute)
	a := g.on()
	e, _ := g.run.Ready(a.Key, `{"count":1}`, `{"with":`+a.With+`}`)
	g.write(e)
	keep("call", g)
	g.came(Outcome{Kind: Answered, Answer: `{"n":2}`})
	g.now = g.on().Until
	g.call(Outcome{Kind: Answered, Answer: `{"n":7}`})
	g.on()
	g.write(g.run.Following(time.Hour, g.now))
	keep("follow", g)
	return out
}

// randomLog is the sum of the log of a random flow with random ends of its
// calls, pauses and restarts.
func randomLog(t *testing.T, seed uint64) string {
	r := rand.New(rand.NewPCG(seed, 15))
	g := newRig(t, randomFlow(r), M{"n": 9}, M{"n": 20, "limit": "4m"})
	s := &service{t: t, r: r}
	for len(g.log) < 60 {
		g.now = g.now.Add(time.Duration(r.IntN(3000)) * time.Millisecond)
		if r.IntN(8) == 0 {
			g.run = g.again()
		}
		if r.IntN(25) == 0 && !g.run.State.Paused && g.run.State.Ended == "" && (g.run.State.Cur == nil || !g.run.State.Cur.Flying) {
			g.write(Paused())
		}
		a := g.next()
		if a.Do == Nothing {
			break
		}
		switch a.Do {
		case Write:
			g.write(a.Entries...)
		case AskPlace:
			g.write(Entry{Kind: kindPlace})
		case Wait:
			if g.run.State.Paused {
				g.now = g.now.Add(time.Duration(r.IntN(72)) * time.Hour)
				g.write(Resumed())
			} else {
				g.now = a.Until.Add(time.Duration(r.IntN(2)) * time.Minute)
			}
		case Follow:
			if !a.Begun {
				g.write(g.run.Following(time.Hour, g.now))
				continue
			}
			entries, err := g.run.Followed(s.outcome(false), g.load)
			if err != nil {
				t.Fatal(err)
			}
			g.write(entries...)
		case Call, Again:
			if a.Do == Call {
				if o := s.outcome(true); r.IntN(4) == 0 && o.Kind != Answered {
					o.Sent = g.now
					g.now = g.now.Add(time.Second)
					g.came(o)
					continue
				}
				e, _ := g.run.Ready(a.Key, "{}", fmt.Sprintf(`{"with":%s,"at":%d}`, a.With, len(g.log)))
				g.write(e)
			} else {
				g.write(a.Entries...)
			}
			switch r.IntN(6) {
			case 0:
				g.run = g.again()
			case 1:
				g.came([]Outcome{{Kind: Held}, {Kind: Silent}, {Kind: Never, Reason: commandChanged}}[r.IntN(3)])
			default:
				g.came(s.outcome(false))
			}
		}
	}
	sum := sha256.New()
	for _, x := range g.log {
		fmt.Fprintf(sum, "%d %s %s %s\n", x.Number, x.At.Format(time.RFC3339Nano), x.Kind, x.Entry)
		for _, part := range slices.Sorted(maps.Keys(x.Texts)) {
			fmt.Fprintf(sum, "%s %s\n", part, x.Texts[part])
		}
	}
	return hex.EncodeToString(sum.Sum(nil)[:8])
}

func readBefore(t *testing.T) (was beforeFrames) {
	t.Helper()
	b, err := os.ReadFile(beforeFile)
	if err == nil {
		err = json.Unmarshal(b, &was)
	}
	if err != nil {
		t.Fatal(err)
	}
	return was
}

func TestWithoutAFrameAsBefore(t *testing.T) {
	is := beforeFrames{Runs: beforeRuns(t)}
	for seed := range uint64(1000) {
		is.Random = append(is.Random, randomLog(t, seed))
	}
	if os.Getenv("PORTAL_WRITE_BEFORE") != "" {
		b, err := json.MarshalIndent(is, "", " ")
		if err == nil {
			err = os.MkdirAll("testdata", 0o755)
		}
		if err == nil {
			err = os.WriteFile(beforeFile, append(b, '\n'), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	was := readBefore(t)
	if got, want := written(is.Runs), written(was.Runs); got != want {
		t.Errorf("the runs are\n%s\nand were\n%s", got, want)
	}
	if len(was.Random) != len(is.Random) {
		t.Fatalf("%d random flows, %d then", len(is.Random), len(was.Random))
	}
	for i, sum := range is.Random {
		if sum != was.Random[i] {
			t.Errorf("the random flow %d has another log than before", i)
		}
	}
}

// A run of the release before is taken up from its log and goes on to its end.
func TestARunOfBeforeGoesOn(t *testing.T) {
	const after = "; place; step c:1; exit c:1 again; step a:2; call a:2"
	for _, was := range readBefore(t).Runs {
		g := newRig(t, parsed(t, was.Code), nil, M{"n": 5})
		g.log, g.now = nil, was.At
		for _, x := range was.Log {
			g.log = append(g.log, store.RunEntry{Number: x.Number, At: x.At, Kind: x.Kind, Entry: x.Entry, Texts: x.Texts})
			for part, text := range x.Texts {
				g.texts[fmt.Sprint(x.Number, "/", part)] = text
			}
		}
		g.run = g.again()
		switch was.Name {
		case "wait":
			if a := g.on(); a.Do != Wait || !a.Until.Equal(was.At.Add(2*time.Minute)) {
				t.Errorf("in a wait: %+v", a)
			}
			g.now = g.now.Add(2 * time.Minute)
			if a := g.on(); a.Do != Call || a.Key != "r1/a:2/1" || !strings.HasSuffix(g.lines()+"; call a:2", after) {
				t.Errorf("after the wait: %+v after %s", a, g.lines())
			}
			g.call(Outcome{Kind: Answered, Answer: `{"n":2}`})
			g.now = g.on().Until
			g.call(Outcome{Kind: Answered, Answer: `{"n":7}`})
		case "call":
			g.on()
			g.now = g.now.Add(time.Minute)
			if a := g.on(); a.Do != Again || a.Key != "r1/a:2/1" || a.Request != `{"with":{"x":5}}` {
				t.Errorf("a call without an answer: %+v", a)
			}
			g.call(Outcome{Kind: Answered, Answer: `{"n":2}`})
			g.now = g.on().Until
			if a := g.call(Outcome{Kind: Answered, Answer: `{"n":7}`}); a.With != `{"y":2}` {
				t.Errorf("the last call is given %s", a.With)
			}
		}
		if a := g.on(); a.Do != Follow {
			t.Fatalf("%s: %+v after %s", was.Name, a, g.lines())
		} else if !a.Begun {
			g.write(g.run.Following(time.Hour, g.now))
		}
		entries, err := g.run.Followed(Outcome{Kind: Answered, Answer: `{"state":"done"}`}, g.load)
		if err != nil {
			t.Fatal(err)
		}
		g.write(entries...)
		if got := g.ends(); got != "done" {
			t.Errorf("%s: %s after %s", was.Name, got, g.lines())
		}
	}
}
