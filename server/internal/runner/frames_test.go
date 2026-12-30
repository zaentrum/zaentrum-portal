package runner

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// ─── by hand ─────────────────────────────────────────────────────────────────

// all goes on with every line until each needs something from outside, and
// answers what, by the lines' keys. Places are there at once.
func (g *rig) all() map[string]Action {
	g.t.Helper()
	for range 100_000 {
		out, wrote := map[string]Action{}, false
		for _, key := range g.run.State.keys() {
			if g.run.State.line(key) == nil {
				continue // ended by what another wrote
			}
			a, err := g.run.NextOf(key, g.now, g.load)
			if err != nil {
				g.t.Fatalf("%q: %v after %s", key, err, g.lines())
			}
			switch a.Do {
			case Write:
				g.write(a.Entries...)
				wrote = true
			case AskPlace:
				g.write(Entry{Kind: kindPlace})
				wrote = true
			case Nothing:
				return nil
			case Inside:
			default:
				out[key] = a
			}
		}
		if !wrote {
			return out
		}
	}
	g.t.Fatalf("no end after %d entries", len(g.log))
	return nil
}

// of has something come of the call of a line, which has to be there.
func (g *rig) of(key string, o Outcome) Action {
	g.t.Helper()
	a, ok := g.all()[key]
	if !ok {
		g.t.Fatalf("the line %q asks for nothing after %s", key, g.lines())
	}
	l := g.run.State.line(key)
	switch a.Do {
	case Call:
		if !o.Plan {
			e, fits := g.run.ReadyOf(l, a.Key, "", `{"with":`+a.With+`}`)
			if g.write(e); !fits {
				return a
			}
		}
	case Again:
		g.write(a.Entries...)
	case Follow:
		if !a.Begun {
			g.write(g.run.FollowingOf(l, time.Hour, g.now))
		}
		entries, err := g.run.FollowedOf(l, o, g.load)
		if err != nil {
			g.t.Fatal(err)
		}
		g.write(entries...)
		return a
	default:
		g.t.Fatalf("no call of %q but %+v after %s", key, a, g.lines())
	}
	g.cameOf(key, o)
	return a
}

func (g *rig) cameOf(key string, o Outcome) {
	g.t.Helper()
	entries, err := g.run.CameOf(g.run.State.line(key), o, g.now, g.load)
	if err != nil {
		g.t.Fatal(err)
	}
	if len(entries) > 0 {
		g.write(entries...)
	}
}

// sends writes the call of a line, and nothing of any other.
func (g *rig) sends(key string) {
	g.t.Helper()
	a, err := g.run.NextOf(key, g.now, g.load)
	if err != nil || a.Do != Call {
		g.t.Fatalf("%q has no call but %+v, %v, after %s", key, a, err, g.lines())
	}
	e, _ := g.run.ReadyOf(g.run.State.line(key), a.Key, "", "{}")
	g.write(e)
}

// goes writes what a line does next, and nothing of any other.
func (g *rig) goes(key string) {
	g.t.Helper()
	a, err := g.run.NextOf(key, g.now, g.load)
	if err != nil || a.Do != Write {
		g.t.Fatalf("%q writes nothing but %+v, %v, after %s", key, a, err, g.lines())
	}
	g.write(a.Entries...)
}

// asks are the lines that have a call to make or an end to wait for.
func (g *rig) asks() string {
	g.t.Helper()
	keys := []string{}
	for key, a := range g.all() {
		if a.Do != Wait {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return strings.Join(keys, " ")
}

// over goes on to the end of the run, where nothing is asked for any more.
func (g *rig) over() string {
	g.t.Helper()
	if left := g.all(); g.run.State.Ended == "" {
		g.t.Fatalf("no end but %+v after %s", left, g.lines())
	}
	return strings.TrimSpace(g.run.State.Ended + " " + g.run.State.Reason)
}

// last is the last entry of a kind with that path, and its text.
func (g *rig) last(kind, path, part string) (Entry, string) {
	for _, x := range slices.Backward(g.log) {
		if e, _ := entryOf(x); e.Kind == kind && e.Path == path {
			return e, x.Texts[part]
		}
	}
	return Entry{}, ""
}

// frame is how a frame ended: its exit, its reason and its answer.
func (g *rig) frame(path string) string {
	e, answer := g.last(kindExit, path, partAnswer)
	return strings.Join(strings.Fields(e.Exit+" "+e.Reason+" "+answer), " ")
}

func (g *rig) is(what, got, want string) {
	g.t.Helper()
	if got != want {
		g.t.Errorf("%s: %s, want %s, after %s", what, got, want, g.lines())
	}
}

var (
	yes     = Outcome{Kind: Answered, Answer: `{"n":1}`}
	no      = Outcome{Kind: Refused, Code: "not-now"}
	nothing = Outcome{Kind: NoAnswer}
)

// eachOf is an each over the start's list whose one step calls; more are lines of
// the each, inner of the step.
func eachOf(more, inner string) string {
	return "  - id: a\n    kind: each\n    in: \"{start.list}\"\n" + more + "    first: x\n    steps:\n" +
		"      - id: x\n        kind: action\n        command: catalog do\n        with:\n          i: \"{item}\"\n" + inner +
		"    next: z\n    failed: z\n"
}

// reads is the step after the frames: what of it stands in a value is shown.
func reads(show string) string {
	return "  - id: z\n    kind: tell\n    show:\n      " + show + "\n"
}

func rigOf(t testing.TB, steps string, input M) *rig {
	t.Helper()
	return newRig(t, parsed(t, flowText(steps)), input, M{"n": 2, "forty": 40, "half": 1.5, "word": "3"})
}

func (g *rig) shown() string {
	_, text := g.last(kindStep, "z:1", partGiven)
	return text
}

// ─── each ────────────────────────────────────────────────────────────────────

func TestAnEach(t *testing.T) {
	g := rigOf(t, eachOf("    gives: \"{x.n}\"\n    progress:\n      done: \"{a.done}\"\n      of: \"{start.many}\"\n", "")+
		reads(`all: "{a.results}"`), M{"list": []any{"p", M{"k": 1}, "r"}, "many": 3})
	// An item that is a map goes into no input, and fails without a call.
	g.is("one begins", g.asks(), "a:1[1]")
	if a := g.of("a:1[1]", yes); a.Key != "r1/a:1[1]/x:1/1" || a.With != `{"i":"p"}` {
		t.Errorf("%+v", a)
	}
	g.is("one failed", g.over(), "done")
	g.is("the frame", g.frame("a:1"), `failed not-declared {"done":1,"failed":1,"left":1,"results":[{"index":1,"state":"done","value":1},{"index":2,"state":"failed","reason":"not-declared","value":null}]}`)
	g.is("the progress", written(g.run.State.Progress), `{"done":1,"of":3}`)

	// In the items' order, whatever order they ended in.
	g = rigOf(t, eachOf("    at-once: 3\n    gives: \"{index} {item.k} {x.n}\"\n    progress:\n      done: \"{a.done} {a.left}\"\n      of: 4\n", "")+
		reads(`all: "{a.results}"`), M{"list": []any{1, 2, 3, 4}})
	g.is("three begin", g.asks(), "a:1[1] a:1[2] a:1[3]")
	g.of("a:1[3]", yes)
	g.is("the progress of one", written(g.run.State.Progress), `null`)
	g.is("the fourth begins", g.asks(), "a:1[1] a:1[2] a:1[4]")
	g.is("the progress of one", written(g.run.State.Progress), `{"done":"1 3","of":4}`)
	g.of("a:1[4]", yes)
	g.of("a:1[1]", yes)
	g.of("a:1[2]", yes)
	g.is("all", g.over(), "done")
	null := `,"state":"done","value":null}`
	g.is("the frame", g.frame("a:1"), `next {"done":4,"failed":0,"left":0,"results":[{"index":1`+null+`,{"index":2`+null+`,{"index":3`+null+`,{"index":4`+null+`]}`)
	g.is("the progress at the end", written(g.run.State.Progress), `{"done":"4 0","of":4}`)
}

// Row 6: a list that is none, and what is out of its range, begin nothing.
func TestWhatAnEachBeginsWith(t *testing.T) {
	list := M{"list": []any{1, 2, 3}, "none": []any{}, "map": M{"a": 1}, "null": nil, "text": "[1]"}
	for _, c := range []struct{ in, more, want string }{
		{"{start.none}", "", `next {"done":0,"failed":0,"left":0,"results":[]}`},
		{"{start.map}", "", "failed not-declared"},
		{"{start.text}", "", "failed not-declared"},
		{"a {start.list}", "", "failed not-declared"},
		{"{start.null}", "", "failed value-missing"},
		{"{start.gone}", "", "failed value-missing"},
		{"{start.list}", "    at-once: \"{setting.forty}\"\n", "failed over-limit"},
		{"{start.list}", "    at-once: \"{setting.half}\"\n", "failed not-declared"},
		{"{start.list}", "    at-once: \"{setting.word}\"\n", "failed not-declared"},
		{"{start.list}", "    at-once: \"{setting.gone}\"\n", "failed value-missing"},
		{"{start.list}", "    most: \"{start.none}\"\n", "failed not-declared"},
	} {
		g := rigOf(t, strings.Replace(eachOf(c.more, ""), "{start.list}", c.in, 1)+reads(`r: "{a.reason}"`), list)
		g.is(c.in+c.more+" ends", g.over(), "done")
		g.is(c.in+c.more, g.frame("a:1"), c.want)
		if n := g.count(kindCall) + g.count(kindItem); n != 0 || g.count(kindStep) != 2 {
			t.Errorf("%s%s began something: %s", c.in, c.more, g.lines())
		}
	}
	// Past most they are left, which is no failure.
	g := rigOf(t, eachOf("    most: \"{setting.n}\"\n    at-once: 20\n", "")+reads(`l: "{a.left}"`), list)
	g.is("two of three", g.asks(), "a:1[1] a:1[2]")
	g.of("a:1[1]", yes)
	g.of("a:1[2]", yes)
	g.is("the run", g.over(), "done")
	g.is("what is left", g.shown(), `{"l":1}`)
}

// Rows 8 and 9: one failed, and what the others do.
func TestOneFailed(t *testing.T) {
	list := M{"list": []any{1, 2, 3, 4}}
	then := "        next: y\n      - id: y\n        kind: action\n        command: catalog do\n"
	show := reads("d: \"{a.done}\"\n      f: \"{a.failed}\"\n      l: \"{a.left}\"\n      why: \"{a.reason}\"")
	g := rigOf(t, eachOf("    at-once: 3\n", then)+show, list)
	g.of("a:1[1]", yes)
	g.is("the first is at its second step", g.asks(), "a:1[1] a:1[2] a:1[3]")
	// The first is at its last step, and its call is under way; so are the others'.
	for _, key := range []string{"a:1[1]", "a:1[2]", "a:1[3]"} {
		g.sends(key)
	}
	g.cameOf("a:1[2]", no)
	g.goes("a:1[2]")
	g.cameOf("a:1[3]", yes) // it has a step more
	g.cameOf("a:1[1]", yes)
	g.is("the run", g.over(), "done")
	g.is("the frame", g.frame("a:1"), `failed refused {"done":1,"failed":1,"left":2,"results":[{"index":1,"state":"done","value":null},{"index":2,"state":"failed","reason":"refused","value":null}]}`)
	g.is("what the step after reads", g.shown(), `{"d":1,"f":1,"l":2,"why":"refused"}`)
	if e, _ := g.last(kindItem, "a:1[3]", ""); e.State != stateLeft {
		t.Errorf("the third ended as %q", e.State)
	}

	// go-on: the others first; the reason is of the one that failed first.
	g = rigOf(t, eachOf("    at-once: 2\n    on-failure: go-on\n", "")+show, list)
	g.of("a:1[2]", Outcome{Kind: Refused, Code: selectionChanged})
	g.of("a:1[1]", no)
	g.is("the others", g.asks(), "a:1[3] a:1[4]")
	g.of("a:1[3]", yes)
	g.of("a:1[4]", yes)
	g.is("the run", g.over(), "done")
	g.is("what the step after reads", g.shown(), `{"d":2,"f":2,"l":0,"why":"selection-changed"}`)

	// An expected failure is none.
	g = rigOf(t, eachOf("", "        failed: y\n      - id: y\n        kind: end\n        outcome: done\n")+show, M{"list": []any{1}})
	g.of("a:1[1]", no)
	g.is("an expected failure", g.over(), "done")
	g.is("what the step after reads", g.shown(), `{"d":1,"f":0,"l":0,"why":null}`)
}

// After the first failure no new call is written: one case for each way a line
// can stand beside it.
func TestBesideAFailure(t *testing.T) {
	const retry = "        retry:\n          times: 5\n          wait: 2m\n"
	const two = "  - id: a\n    kind: parallel\n    branches:\n      - name: fails\n        first: f\n        steps:\n" +
		"          - id: f\n            kind: action\n            command: catalog do\n" +
		"      - name: beside\n        first: x\n        steps:\n"
	const rest = "    failed: z\n"
	step := func(body string) string {
		return two + "      " + strings.ReplaceAll(strings.TrimSuffix("    - id: x\n    "+body, "\n"), "\n", "\n    ") + "\n" + rest + reads(`r: "{x.reason}"`)
	}
	call := "    kind: action\n        command: catalog do\n"
	after := "        failed: y\n      - id: y\n        kind: action\n        command: catalog do\n"
	refusedOnce := func(g *rig) { g.of("a:1#2", no) }
	lost := func(g *rig) { g.of("a:1#2", nothing) }
	for _, c := range []struct {
		name, body string
		before     func(g *rig)
		// then is what the line does after the failure, up to its end.
		then       func(g *rig)
		state, why string
		calls      int
	}{
		{"its call waits", call, nil, nil, stateLeft, "", 0},
		{"its plan waits", call, func(g *rig) { g.of("a:1#2", Outcome{Kind: NoAnswer, Plan: true}) }, nil, stateLeft, "", 0},
		{"after a refusal", call + retry, refusedOnce, nil, "failed", refused, 1},
		{"after a refusal and a plan that didn't come", call + retry, func(g *rig) {
			refusedOnce(g)
			g.now = g.now.Add(2 * time.Minute)
			g.of("a:1#2", Outcome{Kind: NoAnswer, Plan: true})
		}, nil, "failed", refused, 1},
		{"after a refused plan", call + retry, func(g *rig) { g.of("a:1#2", Outcome{Kind: Refused, Code: "not-now", Plan: true}) }, nil, "failed", refused, 0},
		{"after a changed selection", call + retry, func(g *rig) { g.of("a:1#2", Outcome{Kind: Refused, Code: selectionChanged}) }, nil, "failed", selectionChanged, 1},
		{"after a refusal, its exit connected", call + retry + after, refusedOnce, nil, stateLeft, "", 1},
		{"after no answer", call, lost, func(g *rig) {
			g.now = g.now.Add(time.Minute)
			if a := g.of("a:1#2", yes); a.Do != Again {
				g.t.Errorf("not the same request: %+v", a)
			}
		}, "done", "", 1},
		{"after no answer, then refused", call + retry, lost, func(g *rig) {
			g.now = g.now.Add(2 * time.Minute)
			g.of("a:1#2", no)
		}, "failed", noAnswer, 1},
		{"after no answer, then changed", call + retry, lost, func(g *rig) {
			g.now = g.now.Add(2 * time.Minute)
			g.of("a:1#2", Outcome{Kind: Refused, Code: selectionChanged})
		}, "failed", selectionChanged, 1},
		{"after no answer, for ever", call, lost, func(g *rig) {
			g.now = g.now.Add(time.Minute)
			g.of("a:1#2", nothing)
			g.now = g.now.Add(5 * time.Minute)
			g.of("a:1#2", nothing)
		}, "failed", noAnswer, 1},
		{"written and not sent", call, func(g *rig) { g.of("a:1#2", Outcome{Kind: Held}) }, nil, stateLeft, "", 1},
		{"waits for the end", call + "        until-done: true\n", yesTo("a:1#2"), func(g *rig) { g.of("a:1#2", yes) }, "done", "", 1},
		{"a wait", "    kind: wait\n        for: 5m\n", nil, nil, stateLeft, "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := rigOf(t, step(c.body), nil)
			g.all()
			if c.before != nil {
				c.before(g)
			}
			calls := g.count(kindCall)
			g.of("a:1#1", no)
			if c.then != nil {
				c.then(g)
			}
			if got := g.over(); got != "done" {
				t.Errorf("%s: %s", got, g.lines())
			}
			var end Entry
			for _, x := range g.log {
				if e, _ := entryOf(x); e.Kind == kindItem && e.Branch == "beside" {
					end = e
				}
			}
			if end.State != c.state || end.Reason != c.why {
				t.Errorf("it ended as %s %s, want %s %s: %s", end.State, end.Reason, c.state, c.why, g.lines())
			}
			if n := g.count(kindCall); n != calls+1 || n != c.calls+1 {
				t.Errorf("%d calls, %d before the failure: %s", n, calls, g.lines())
			}
		})
	}

	// With go-on nothing of this holds.
	g := rigOf(t, eachOf("    at-once: 2\n    on-failure: go-on\n", retry)+reads(`d: "{a.done}"`), M{"list": []any{1, 2}})
	g.of("a:1[1]", no)
	g.of("a:1[2]", Outcome{Kind: Never, Reason: refused})
	g.now = g.now.Add(2 * time.Minute)
	if a := g.of("a:1[1]", yes); a.Number != 2 {
		t.Errorf("no new number: %+v", a)
	}
	g.is("go-on", g.over(), "done")
	g.is("what the step after reads", g.shown(), `{"d":1}`)
}

func yesTo(key string) func(*rig) { return func(g *rig) { g.of(key, yes) } }

// An inner frame beside a failure stops too, and its item is left unless it had
// ended by itself.
func TestAnInnerFrameBesideAFailure(t *testing.T) {
	code := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 2\n    first: c\n    steps:\n" +
		"      - id: c\n        kind: choose\n        value: \"{index}\"\n        cases:\n          - name: one\n            is: [1]\n            next: f\n        otherwise: b\n" +
		"      - id: f\n        kind: action\n        command: catalog do\n" +
		"      - id: b\n        kind: each\n        in: \"{item}\"\n        at-once: 2\n        first: x\n        steps:\n" +
		"          - id: x\n            kind: action\n            command: catalog do\n    failed: z\n" + reads(`r: "{a.results}"`)
	further := strings.Replace(code, "do\n    failed: z\n", "do\n            next: y\n          - id: y\n            kind: action\n            command: catalog do\n    failed: z\n", 1)
	fail := func(items ...any) *rig {
		g := rigOf(t, code, M{"list": []any{0, items}})
		g.all()
		for _, key := range []string{"a:1[2]/b:1[1]", "a:1[2]/b:1[2]", "a:1[1]"} {
			g.sends(key)
		}
		g.cameOf("a:1[1]", no)
		g.goes("a:1[1]")
		return g
	}
	const first = `{"index":1,"state":"failed","reason":"refused","value":null}`
	// Three items, two of them under way: the third never begins.
	g := fail(1, 2, 3)
	g.cameOf("a:1[2]/b:1[1]", yes)
	g.cameOf("a:1[2]/b:1[2]", yes)
	g.is("the run", g.over(), "done")
	g.is("three", g.frame("a:1"), `failed refused {"done":0,"failed":1,"left":1,"results":[`+first+`]}`)
	if g.frame("a:1[2]/b:1") != "" || strings.Contains(g.lines(), "b:1[3]") {
		t.Errorf("the inner frame took an exit, or its third began: %s", g.lines())
	}
	// Two, and both were under way: it ended by itself.
	g = fail(1, 2)
	g.cameOf("a:1[2]/b:1[1]", yes)
	g.cameOf("a:1[2]/b:1[2]", yes)
	g.is("the run", g.over(), "done")
	g.is("two", g.frame("a:1"), `failed refused {"done":1,"failed":1,"left":0,"results":[`+first+`,{"index":2,"state":"done","value":null}]}`)
	// One of them failed: the inner frame ended by itself, by its own failure.
	g = fail(1, 2, 3)
	g.cameOf("a:1[2]/b:1[1]", Outcome{Kind: Refused, Code: selectionChanged})
	g.cameOf("a:1[2]/b:1[2]", yes)
	g.is("the run", g.over(), "done")
	g.is("the inner", g.frame("a:1[2]/b:1"), `failed selection-changed {"done":1,"failed":1,"left":1,"results":[{"index":1,"state":"failed","reason":"selection-changed","value":null},{"index":2,"state":"done","value":null}]}`)
	g.is("the outer", g.frame("a:1"), `failed refused {"done":0,"failed":2,"left":0,"results":[`+first+`,{"index":2,"state":"failed","reason":"selection-changed","value":null}]}`)
	// An item two frames within the failure begins no further step either.
	code = further
	g = fail(1, 2)
	g.cameOf("a:1[2]/b:1[1]", yes)
	g.cameOf("a:1[2]/b:1[2]", yes)
	g.is("the run", g.over(), "done")
	g.is("further", g.frame("a:1"), `failed refused {"done":0,"failed":1,"left":1,"results":[`+first+`]}`)
}

// A line has failed with its exit, not only with its end: from there no call is
// written beside it, also by whoever takes the run up there, and its reason is
// the frame's, whichever line ends first.
func TestAFailureIsTheExit(t *testing.T) {
	branches := "  - id: a\n    kind: parallel\n    branches:\n"
	for _, id := range []string{"p", "q", "r"} {
		branches += "      - name: " + id + "\n        first: " + id + "\n        steps:\n          - id: " + id + "\n            kind: action\n            command: catalog do\n"
	}
	list := M{"list": []any{1, 2, 3}}
	changed := Outcome{Kind: Refused, Code: selectionChanged}
	for name, c := range map[string]struct {
		code, key string
		stops     bool
	}{
		"each":     {eachOf("    at-once: 3\n", ""), "a:1[%d]", true},
		"go-on":    {eachOf("    at-once: 3\n    on-failure: go-on\n", ""), "a:1[%d]", false},
		"parallel": {branches + "    failed: z\n", "a:1#%d", true},
	} {
		t.Run(name, func(t *testing.T) {
			g := rigOf(t, c.code+reads(`why: "{a.reason}"`), list)
			key := func(n int) string { return fmt.Sprintf(c.key, n) }
			g.all()
			g.sends(key(1))
			g.sends(key(2))
			g.cameOf(key(2), changed) // its exit, and not its end
			for _, r := range []*Run{g.run, g.again()} {
				a, err := r.NextOf(key(3), g.now, g.load)
				if err != nil {
					t.Fatal(err)
				}
				if c.stops && (a.Do != Write || a.Entries[0].State != stateLeft) || !c.stops && a.Do != Call {
					t.Errorf("beside the exit the third does %+v", a)
				}
			}
			g.cameOf(key(1), no)
			g.goes(key(1)) // and it ends first
			g.goes(key(2))
			if e, _ := g.last(kindItem, strings.Split(key(2), "#")[0], ""); e.State != "failed" || e.Reason != selectionChanged {
				t.Errorf("the one that failed ended as %+v", e)
			}
			if !c.stops {
				g.of(key(3), yes)
			}
			g.is("the run", g.over(), "done")
			g.is("the frame's reason", g.shown(), `{"why":"selection-changed"}`)
		})
	}

	// The exit of a frame is one of the line around it; what failed in it is none.
	g := rigOf(t, "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 2\n    first: b\n    steps:\n"+
		"      - id: b\n        kind: each\n        in: \"{start.list}\"\n        first: x\n        steps:\n"+
		"          - id: x\n            kind: action\n            command: catalog do\n    failed: z\n"+reads(`why: "{a.reason}"`), M{"list": []any{1, 2}})
	g.all()
	g.sends("a:1[1]/b:1[1]")
	g.cameOf("a:1[1]/b:1[1]", no)
	does := func(want Do) {
		t.Helper()
		for _, r := range []*Run{g.run, g.again()} {
			if a, err := r.NextOf("a:1[2]/b:1[1]", g.now, g.load); err != nil || a.Do != want {
				t.Errorf("the other does %+v, %v after %s", a, err, g.lines())
			}
		}
	}
	does(Call)
	g.goes("a:1[1]/b:1[1]")
	does(Call)
	g.goes("a:1[1]") // the inner frame's exit
	does(Write)
	g.is("the run", g.over(), "done")
	g.is("the outer", g.frame("a:1"), `failed refused {"done":0,"failed":1,"left":1,"results":[{"index":1,"state":"failed","reason":"refused","value":null}]}`)
	if g.count(kindCall) != 1 {
		t.Errorf("a call after the failure: %s", g.lines())
	}
}

// An end may name any reason, that of a changed command too: no command was
// changed, and the frame fails as with any other.
func TestAnEndThatNamesAChangedCommand(t *testing.T) {
	end := "kind: end\n@outcome: failed\n@reason: command-changed\n"
	each := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    first: x\n    steps:\n      - id: x\n        " + strings.ReplaceAll(end, "@", "        ") + "    failed: z\n"
	result := func(n int) string {
		return fmt.Sprintf(`{"index":%d,"state":"failed","reason":"command-changed","value":null}`, n)
	}
	for name, c := range map[string]struct{ code, frame string }{
		"stop":  {each, `{"done":0,"failed":1,"left":1,"results":[` + result(1) + `]}`},
		"go-on": {strings.Replace(each, "    first: x\n", "    on-failure: go-on\n    first: x\n", 1), `{"done":0,"failed":2,"left":0,"results":[` + result(1) + `,` + result(2) + `]}`},
		"parallel": {"  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: x\n        steps:\n          - id: x\n            " + strings.ReplaceAll(end, "@", "            ") +
			"      - name: two\n        first: y\n        steps:\n          - id: y\n            kind: end\n            outcome: done\n    failed: z\n", `{"done":0,"failed":1,"left":1}`},
	} {
		g := rigOf(t, c.code+reads(`why: "{a.reason}"`), M{"list": []any{1, 2}})
		g.is(name+": the run", g.over(), "done")
		g.is(name+": the frame", g.frame("a:1"), "failed command-changed "+c.frame)
		g.is(name+": the step after", g.shown(), `{"why":"command-changed"}`)
	}
}

// ─── parallel ────────────────────────────────────────────────────────────────

func TestAParallel(t *testing.T) {
	branch := func(name, id string) string {
		return "      - name: " + name + "\n        first: " + id + "\n        steps:\n          - id: " + id + "\n            kind: action\n            command: catalog do\n" +
			"            next: " + id + "2\n          - id: " + id + "2\n            kind: action\n            command: catalog do\n"
	}
	code := "  - id: a\n    kind: parallel\n    branches:\n" + branch("the first / one", "p") + branch("two", "q") + "    next: z\n    failed: z\n" +
		reads("p: \"{p.n}\"\n      p2: \"{p2.n}\"\n      q: \"{q.n}\"\n      q2: \"{q2.n}\"\n      why: \"{q.reason}\"\n      l: \"{a.left}\"") +
		"    next: c\n  - id: c\n    kind: choose\n    value: \"{q.reason}\"\n    cases:\n      - name: again\n        set: true\n        next: a\n"
	g := rigOf(t, code, nil)
	g.is("both begin", g.asks(), "a:1#1 a:1#2")
	if a := g.of("a:1#1", Outcome{Kind: Answered, Answer: `{"n":11}`}); a.Key != "r1/a:1/p:1/1" {
		t.Errorf("%+v", a)
	}
	g.of("a:1#2", no)
	g.all()
	g.is("what is after a failed one", g.shown(), `{"l":1,"p":11,"p2":null,"q":null,"q2":null,"why":"refused"}`)
	g.is("the frame", g.frame("a:1"), `failed refused {"done":0,"failed":1,"left":1}`)
	// Again: nothing of the time before is there.
	g.is("again", g.asks(), "a:2#1 a:2#2")
	if s := g.run.State; len(s.Answers) != 0 || len(s.Reasons) != 0 {
		t.Errorf("of the time before: %v %v", s.Answers, s.Reasons)
	}
	for _, key := range []string{"a:2#1", "a:2#1", "a:2#2", "a:2#2"} {
		g.of(key, yes)
	}
	g.is("the run", g.over(), "done")
	g.is("the frame", g.frame("a:2"), `next {"done":2,"failed":0,"left":0}`)
	_, shown := g.last(kindStep, "z:2", partGiven)
	g.is("what is after both", shown, `{"l":0,"p":1,"p2":1,"q":1,"q2":1,"why":null}`)
}

// ─── both ────────────────────────────────────────────────────────────────────

// A loop back and an end inside an item: the visits are the item's, and an end
// ends it alone.
func TestALoopInsideAnItem(t *testing.T) {
	g := rigOf(t, eachOf("    gives: \"{x.n}\"\n    on-failure: go-on\n", "        next: c\n        failed: e\n"+
		"      - id: c\n        kind: choose\n        value: \"{x.n}\"\n        cases:\n          - name: again\n            is: [1]\n            next: x\n        otherwise: d\n"+
		"      - id: d\n        kind: end\n        outcome: done\n      - id: e\n        kind: end\n        outcome: failed\n        reason: ended-early\n")+
		reads(`r: "{a.results}"`), M{"list": []any{1, 2}})
	g.of("a:1[1]", yes)
	if a := g.of("a:1[1]", Outcome{Kind: Answered, Answer: `{"n":5}`}); a.Key != "r1/a:1[1]/x:2/1" {
		t.Errorf("%+v", a)
	}
	g.of("a:1[2]", yes)
	if a := g.of("a:1[2]", no); a.Key != "r1/a:1[2]/x:2/1" {
		t.Errorf("%+v", a)
	}
	g.is("the run", g.over(), "done")
	// The answer of the time before the failure is not the item's.
	g.is("the results", g.shown(), `{"r":[{"index":1,"state":"done","value":5},{"index":2,"reason":"ended-early","state":"failed","value":null}]}`)
}

// Values of an each inside another, and of the steps around them.
func TestValuesInFrames(t *testing.T) {
	code := "  - id: a\n    kind: action\n    command: catalog do\n    next: o\n" +
		"  - id: o\n    kind: each\n    in: \"{start.list}\"\n    first: s\n    gives: \"{i.results}\"\n    steps:\n" +
		"      - id: s\n        kind: action\n        command: catalog do\n        next: i\n" +
		"      - id: i\n        kind: each\n        in: \"{item.in}\"\n        first: x\n        gives: \"{item}{index}{o.index}\"\n        steps:\n" +
		"          - id: x\n            kind: action\n            command: catalog do\n            with:\n" +
		"              all: \"{item} {index} {i.item} {o.index} {o.item.name} {s.n} {a.n}\"\n" +
		"    next: z\n" + reads("of: \"{item}\"\n      r: \"{o.results}\"")
	g := rigOf(t, code, M{"list": []any{M{"name": "p", "in": []any{7, 8}}, M{"name": "q", "in": []any{9}}}})
	g.of("", Outcome{Kind: Answered, Answer: `{"n":"A"}`})
	want := []string{"7 1 7 1 p S1 A", "8 2 8 1 p S1 A", "9 1 9 2 q S2 A"}
	for i, key := range []string{"o:1[1]", "o:1[1]/i:1[1]", "o:1[1]/i:1[2]", "o:1[2]", "o:1[2]/i:1[1]"} {
		a := g.of(key, Outcome{Kind: Answered, Answer: fmt.Sprintf(`{"n":"S%d"}`, 1+i/3)})
		if strings.Contains(key, "/") {
			g.is(key, a.With, `{"all":"`+want[0]+`"}`)
			want = want[1:]
		}
	}
	g.is("the run", g.over(), "done")
	g.is("the results", g.shown(), `{"of":null,"r":[{"index":1,"state":"done","value":[{"index":1,"state":"done","value":"711"},{"index":2,"state":"done","value":"821"}]},`+
		`{"index":2,"state":"done","value":[{"index":1,"state":"done","value":"912"}]}]}`)
}

// item and index after a step that is no each are fields of its answer.
func TestFieldsNamedItem(t *testing.T) {
	g := rigOf(t, "  - id: a\n    kind: action\n    command: catalog do\n    next: b\n"+
		"  - id: b\n    kind: each\n    in: \"{start.list}\"\n    first: x\n    next: z\n    steps:\n      - id: x\n        kind: action\n        command: catalog do\n        with:\n          v: \"{a.item.k} {a.index} {item} {index}\"\n"+
		reads("i: \"{a.item.k}\"\n      n: \"{a.index}\""), M{"list": []any{"p"}})
	g.of("", Outcome{Kind: Answered, Answer: `{"item":{"k":5},"index":7}`})
	a := g.of("b:1[1]", yes)
	g.is("in an item", a.With, `{"v":"5 7 p 1"}`)
	g.is("the run", g.over(), "done")
	g.is("after it", g.shown(), `{"i":5,"n":7}`)
}

// What a frame's progress names beside the frame is read once: each value under
// its own name, and none that is too long to be shown is held.
func TestWhatAProgressKeeps(t *testing.T) {
	input := M{"list": []any{1, 2}, "p": 3, "q": M{"r": 4, "s": 5}, "long": strings.Repeat("x", mostDetails-1), "fits": strings.Repeat("x", mostDetails-2)}
	g := rigOf(t, eachOf("    progress:\n      done: \"{start.p} {start.q.r}\"\n      of: \"{start.q.s}\"\n", ""), input)
	g.of("a:1[1]", yes)
	g.goes("a:1[1]")
	g.is("the progress", written(g.run.State.Progress), `{"done":"3 4","of":5}`)

	g = rigOf(t, eachOf("    progress:\n      done: \"{start.fits}\"\n      of: \"{start.long}\"\n", ""), input)
	g.of("a:1[1]", yes)
	g.goes("a:1[1]")
	held := g.run.fixed["a:1"]
	if long, ok := held["start.long"]; !ok || long != nil || len(held["start.fits"]) != mostDetails {
		t.Errorf("held are %d and %d bytes", len(held["start.fits"]), len(long))
	}
	if p := g.run.State.Progress; string(p.Of) != "null" || len(p.Done) != mostDetails {
		t.Errorf("shown are %d and %d bytes", len(p.Done), len(p.Of))
	}
}

// Row 16: what stays with its service goes into no other's command, by an item,
// by an item around, by results and out of a branch.
func TestStrayValuesInFrames(t *testing.T) {
	for _, from := range []string{"example items", "example people"} {
		calls := func(id, value string) string {
			return "kind: action\n@command: catalog do\n@with:\n@  v: \"" + value + "\"\n"
		}
		each := func(inner string) string {
			return "  - id: b\n    kind: each\n    in: \"{a.list}\"\n    first: x\n    gives: \"{item.n}\"\n    steps:\n      - id: x\n        " + inner + "    next: y\n    failed: y\n"
		}
		plain := func(value string) string {
			return "  - id: y\n    " + strings.ReplaceAll(calls("y", value), "@", "    ")
		}
		in := func(depth int, s string) string { return strings.ReplaceAll(s, "@", strings.Repeat(" ", depth)) }
		for name, steps := range map[string]string{
			"an item": each(in(8, calls("x", "{item.n}"))) + plain("1"),
			"an item around": each("kind: each\n        in: \"{start.list}\"\n        first: w\n        steps:\n          - id: w\n            "+in(12, calls("w", "{b.item.n}"))) +
				plain("1"),
			"results": each("kind: end\n        outcome: done\n") + plain("{b.results}"),
			"a branch": "  - id: b\n    kind: parallel\n    branches:\n      - name: one\n        first: x\n        steps:\n          - id: x\n            kind: action\n            command: " + from +
				"\n      - name: two\n        first: w\n        steps:\n          - id: w\n            kind: end\n            outcome: done\n    next: y\n" + plain("{x.n}"),
		} {
			g := rigOf(t, "  - id: a\n    kind: action\n    command: "+from+"\n    next: b\n"+steps, M{"list": []any{1}})
			called := []string{}
			for g.run.State.Ended == "" {
				acts := g.all()
				for _, key := range slices.Sorted(maps.Keys(acts)) {
					called = append(called, acts[key].Command+" "+acts[key].With)
					g.of(key, Outcome{Kind: Answered, Answer: `{"n":"it","list":[{"n":"it"}]}`})
					break
				}
			}
			reached := slices.ContainsFunc(called, func(c string) bool { return strings.HasPrefix(c, "catalog do") && strings.Contains(c, "it") })
			// A list of maps is no input: results never are one, and fail as such.
			if want := from == "example items" && name != "results"; reached != want {
				t.Errorf("%s of %s goes into another service's command: %v, want %v: %v", name, from, reached, want, called)
			}
			if from == "example people" && !strings.Contains(g.lines(), "not-declared") {
				t.Errorf("%s: %s", name, g.lines())
			}
		}
	}
}

// What a run waits for, with several lines: nothing while one does something,
// else what the first of them waits for.
func TestWhatLinesWaitFor(t *testing.T) {
	code := "  - id: a\n    kind: parallel\n    branches:\n"
	for i, body := range []string{"kind: wait\n            for: 9m", "kind: wait\n            for: 5m", "kind: action\n            command: catalog do\n            until-done: true"} {
		code += fmt.Sprintf("      - name: b%d\n        first: s%d\n        steps:\n          - id: s%d\n            %s\n", i, i, i, body)
	}
	g := rigOf(t, code, nil)
	g.all()
	if row := g.run.State.Row(); row.State != "running" || !row.Place {
		t.Errorf("one calls: %+v", row)
	}
	a := g.all()["a:1#3"]
	l := g.run.State.line("a:1#3")
	e, _ := g.run.ReadyOf(l, a.Key, "", "{}")
	g.write(e)
	g.cameOf("a:1#3", yes)
	g.write(g.run.FollowingOf(l, 7*time.Minute, g.now))
	row := g.run.State.Row()
	if row.State != "waiting" || row.WaitsFor != forClock || !row.Until.Equal(g.now.Add(5*time.Minute)) || row.Place {
		t.Errorf("all wait: %+v", row)
	}
	g.now = g.now.Add(5 * time.Minute)
	g.all()
	if row = g.run.State.Row(); row.WaitsFor != forAction || !row.Until.Equal(g.now.Add(2*time.Minute)) || row.Place {
		t.Errorf("one goes on: %+v", row)
	}
	g.of("a:1#3", yes)
	g.all()
	if row = g.run.State.Row(); row.WaitsFor != forClock || !row.Until.Equal(g.now.Add(4*time.Minute)) {
		t.Errorf("the last: %+v", row)
	}
	g.now = g.now.Add(4 * time.Minute)
	g.is("the run", g.over(), "done")
}

// A run that asks for a place keeps since when, whatever its lines write.
func TestAskedSince(t *testing.T) {
	code := "  - id: a\n    kind: parallel\n    branches:\n"
	for i := range 2 {
		code += fmt.Sprintf("      - name: b%d\n        first: s%d\n        steps:\n          - id: s%d\n            kind: wait\n            for: %dm\n            next: t%d\n          - id: t%d\n            kind: action\n            command: catalog do\n", i, i, i, i+1, i, i)
	}
	g := rigOf(t, code, nil)
	g.all()
	g.now = g.now.Add(time.Minute)
	g.goes("a:1#1")
	asked := g.now
	g.now = g.now.Add(time.Minute)
	g.goes("a:1#2")
	if row := g.run.State.Row(); row.WaitsFor != forPlace || row.AskedAt == nil || !row.AskedAt.Equal(asked) {
		t.Errorf("it asked at %v: %+v", asked, row)
	}
}

// A line whose limit is over before its next try goes on then, also before one
// that waits for less long than that try.
func TestALimitBeforeTheNextTry(t *testing.T) {
	g := rigOf(t, "  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: x\n        steps:\n          - id: x\n            kind: wait\n            for: 5m\n"+
		"      - name: two\n        first: y\n        steps:\n          - id: y\n            kind: action\n            command: catalog do\n            limit: 3m\n            retry:\n              times: 2\n              wait: 10m\n", nil)
	g.of("a:1#2", no)
	if row := g.run.State.Row(); row.Until == nil || !row.Until.Equal(g.now.Add(3*time.Minute)) {
		t.Errorf("the run waits until %v, it is %v", row.Until, g.now)
	}
}

// The end of an action is not waited for until that is written: the time of the
// wait before is none of it.
func TestAFollowThatHasNotBegun(t *testing.T) {
	g := rigOf(t, "  - id: a\n    kind: wait\n    for: 5m\n    next: b\n  - id: b\n    kind: action\n    command: catalog do\n    until-done: true\n", nil)
	g.all()
	g.now = g.now.Add(5 * time.Minute)
	g.of("", yes)
	if a := g.all()[""]; a.Do != Follow || a.Begun || !a.Until.IsZero() {
		t.Errorf("not begun: %+v", a)
	}
	g.write(g.run.FollowingOf(&g.run.State.Line, time.Hour, g.now))
	if a := g.all()[""]; a.Do != Follow || !a.Begun || !a.Until.Equal(g.now.Add(time.Hour)) {
		t.Errorf("begun: %+v", a)
	}
}

// A time a line waits for is over once one beside it failed: the run has
// something to do then, and says so, also to whoever takes it up there. What was
// sent is waited for as before.
func TestAFailureEndsATime(t *testing.T) {
	const until, call = "kind: action\ncommand: catalog do\nuntil-done: true\n", "kind: action\ncommand: catalog do\nretry:\n  times: 5\n  wait: 30m\n  longest: 30m\n"
	step := func(by, id int, body string) string {
		in := strings.Repeat(" ", by)
		return fmt.Sprintf("%s- id: s%d\n%s  ", in, id, in) + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\n"+in+"  ") + "\n"
	}
	kinds := map[string]struct {
		body string
		came *Outcome // before the failure
		over bool
	}{
		"a wait": {"kind: wait\nfor: 1h\n", nil, true}, "refused": {call, &no, true}, "no answer": {call, &nothing, false}, "an action's end": {until, &yes, false},
	}
	for _, beside := range [][]string{{"a wait"}, {"refused"}, {"a wait", "refused"}, {"no answer"}, {"an action's end"}, {"no answer", "a wait", "an action's end"}} {
		// The first line is the one that fails: the end of its action is waited
		// for, so that all wait before.
		each := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 5\n    first: c\n    steps:\n      - id: c\n        kind: choose\n        value: \"{item}\"\n        cases:\n"
		parallel, steps, list := "  - id: a\n    kind: parallel\n    branches:\n", "", []any{}
		for i, kind := range append([]string{"an action's end"}, beside...) {
			each += fmt.Sprintf("          - name: n%d\n            is: [%d]\n            next: s%d\n", i, i+1, i)
			parallel += fmt.Sprintf("      - name: b%d\n        first: s%d\n        steps:\n%s", i, i, step(10, i, kinds[kind].body))
			steps, list = steps+step(6, i, kinds[kind].body), append(list, i+1)
		}
		for name, code := range map[string]string{"a:1[%d]": each + "        otherwise: s0\n" + steps, "a:1#%d": parallel} {
			t.Run(fmt.Sprint(name, beside), func(t *testing.T) {
				g := rigOf(t, code+"    failed: z\n"+reads(`d: "{a.done}"`), M{"list": list})
				key := func(n int) string { return fmt.Sprintf(name, n+1) }
				g.all()
				follow := func(n int) { g.write(g.run.FollowingOf(g.run.State.line(key(n)), 20*time.Minute, g.now)) }
				g.of(key(0), yes)
				follow(0)
				anyOver := false
				for i, kind := range beside {
					if k := kinds[kind]; k.came != nil {
						if g.of(key(i+1), *k.came); k.came == &yes {
							follow(i + 1)
						}
					}
					anyOver = anyOver || kinds[kind].over
				}
				if row := g.run.State.Row(); row.State != "waiting" || row.Until == nil || row.Place {
					t.Fatalf("not all wait: %+v after %s", row, g.lines())
				}
				entries, err := g.run.FollowedOf(g.run.State.line(key(0)), no, g.load)
				if err != nil {
					t.Fatal(err)
				}
				g.write(entries...)
				g.goes(key(0)) // the end of the item
				row := g.run.State.Row()
				if asks := row.WaitsFor == forPlace && row.Until == nil && row.AskedAt != nil; asks != anyOver || row.Place || !asks && row.Until == nil {
					t.Errorf("after the failure the row is %+v", row)
				}
				r := g.again()
				for i, kind := range beside {
					a, err := r.NextOf(key(i+1), g.now, g.load)
					if err != nil {
						t.Fatal(err)
					}
					if ends := a.Do == Write; ends != kinds[kind].over {
						t.Errorf("taken up there, %s does %+v", kind, a)
					}
				}
			})
		}
	}
}

// Rows 15 and the ends from inside: whatever a frame says, the run ends, once
// what is under way is written.
func TestARunEndsFromInside(t *testing.T) {
	loop := "      - id: x\n        kind: choose\n        value: 1\n        cases:\n          - name: one\n            is: [1]\n            next: x\n"
	code := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    on-failure: go-on\n    first: x\n    steps:\n" + loop + "    failed: z\n" + reads("x: 1")
	g := &rig{t: t, now: rigTime, texts: map[string]string{}}
	light := func(code string, input M) string {
		h := rigOf(t, code, input)
		g.run, g.log, g.texts = h.run, h.log, h.texts
		for g.run.State.Ended == "" {
			for _, key := range g.run.State.keys() {
				if g.run.State.line(key) == nil || g.run.State.Ended != "" {
					continue
				}
				a, err := g.run.NextOf(key, g.now, g.load)
				if err != nil {
					t.Fatal(err)
				}
				switch a.Do {
				case AskPlace:
					a.Entries = []Entry{{Kind: kindPlace}}
				case Wait:
					g.now = a.Until
				}
				stored, _, err := g.run.add(a.Entries, g.now)
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range stored {
					for part, text := range x.Texts {
						g.texts[fmt.Sprint(x.Number, "/", part)] = text
					}
				}
			}
		}
		return g.run.State.Ended + " " + g.run.State.Reason
	}
	if got := light(code, M{"list": []any{1, 2}}); got != "failed over-limit" || g.run.State.Steps != 1001 {
		t.Errorf("a loop in an item: %s after %d steps", got, g.run.State.Steps)
	}
	// Each item counts for itself, and the frame is one step of the line around
	// it: 600 in each of three items are fine.
	items := []any{}
	for range 1500 {
		items = append(items, 1)
	}
	short := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    first: x\n    steps:\n      - id: x\n        kind: end\n        outcome: done\n"
	if got := light(short, M{"list": items}); got != "done " || g.run.State.Steps != 1501 || g.run.State.Straight != 1 {
		t.Errorf("1,500 items: %s after %d steps, %d of them the run's", got, g.run.State.Steps, g.run.State.Straight)
	}
	// A wait in an item is one of the line around it, so this ends by the steps
	// in all.
	waits := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    first: x\n    steps:\n      - id: x\n        kind: wait\n        for: 1s\n    next: a\n"
	if got := light(waits, M{"list": []any{1}}); got != "failed over-limit" || g.run.State.Steps != mostSteps {
		t.Errorf("a wait inside: %s after %d steps", got, g.run.State.Steps)
	}

	// A changed command, with a call under way beside it.
	g = rigOf(t, eachOf("    at-once: 2\n    on-failure: go-on\n", "        failed: y\n      - id: y\n        kind: end\n        outcome: done\n")+reads("x: 1"), M{"list": []any{1, 2, 3}})
	a := g.all()["a:1[1]"]
	e, _ := g.run.ReadyOf(g.run.State.line("a:1[1]"), a.Key, "", "{}")
	g.write(e)
	a, _ = g.run.NextOf("a:1[2]", g.now, g.load)
	g.cameOf("a:1[2]", Outcome{Kind: Never, Reason: commandChanged, Plan: true})
	for _, key := range []string{"", "a:1[2]"} {
		if a, err := g.run.NextOf(key, g.now, g.load); err != nil || a.Do != Inside {
			t.Errorf("a call is under way: %+v %v", a, err)
		}
	}
	g.cameOf("a:1[1]", yes)
	g.is("a changed command", g.over(), "failed command-changed")
	if g.count(kindItem) != 0 || g.count(kindCall) != 1 {
		t.Errorf("something went on: %s", g.lines())
	}
}

// The numbers of steps, near their ends: a frame that would begin one more is
// past them, and a line beside a failure is not, as it begins nothing.
func TestTheNumbersOfStepsInFrames(t *testing.T) {
	g := rigOf(t, eachOf("", ""), M{"list": []any{1}})
	g.write(Entry{Kind: kindPlace})
	g.goes("") // the frame begins
	for steps, over := range map[int]bool{mostSteps - 1: false, mostSteps: true} {
		g.run.State.Steps = steps
		a, err := g.run.NextOf("", g.now, g.load)
		if err != nil || len(a.Entries) != 1 {
			t.Fatalf("%+v %v", a, err)
		}
		if e := a.Entries[0]; over != (e.Kind == kindEnd && e.Reason == overLimit) || !over && e.Path != "a:1[1]/x:1" {
			t.Errorf("after %d steps: %+v", steps, e)
		}
	}

	g = rigOf(t, eachOf("    at-once: 2\n", "        next: y\n      - id: y\n        kind: action\n        command: catalog do\n")+reads("x: 1"), M{"list": []any{1, 2}})
	g.of("a:1[1]", yes)
	for _, failed := range []bool{false, true} {
		if failed {
			g.sends("a:1[2]")
			g.cameOf("a:1[2]", no)
		}
		l := g.run.State.line("a:1[1]")
		was := l.Straight
		l.Straight = mostStraight
		a, err := g.run.NextOf("a:1[1]", g.now, g.load)
		if err != nil || a.Do != Write && failed {
			t.Fatalf("%+v %v", a, err)
		}
		// Before the failure the run ends; the other is not under way.
		if e := a.Entries[0]; failed != (e.Kind == kindItem && e.State == stateLeft) || !failed && e.Reason != overLimit {
			t.Errorf("a failure beside it %v: %+v", failed, e)
		}
		l.Straight = was
	}
}

// What an item gives and what a frame answers count to what a run keeps. The
// last bytes are left.
func TestKeptTextsInFrames(t *testing.T) {
	g := rigOf(t, eachOf("    gives: \"{x.t}\"\n", "")+reads(`r: "{a.reason}"`), M{"list": []any{1}})
	g.of("a:1[1]", Outcome{Kind: Answered, Answer: `{"t":"12345"}`})
	kept := g.run.State.Kept
	near := func(key string, left int64) Entry {
		t.Helper()
		g.run.State.Kept = mostKept - left
		defer func() { g.run.State.Kept = kept }()
		a, err := g.run.NextOf(key, g.now, g.load)
		if err != nil || len(a.Entries) != 1 {
			t.Fatalf("%+v %v", a, err)
		}
		return a.Entries[0]
	}
	if e := near("a:1[1]", 7); e.Texts[partValue] != `"12345"` || e.Came != "" {
		t.Errorf("a value that fits: %+v", e)
	}
	tooLarge := near("a:1[1]", 6)
	if tooLarge.State != "done" || tooLarge.Texts != nil || tooLarge.Size != 0 || tooLarge.Came != cameTooLarge {
		t.Errorf("a value that doesn't: %+v", tooLarge)
	}
	g.goes("a:1[1]")
	kept = g.run.State.Kept
	answer := `{"done":1,"failed":0,"left":0,"results":[{"index":1,"state":"done","value":"12345"}]}`
	if e := near("", int64(len(answer))); e.Exit != "next" || e.Texts[partAnswer] != answer {
		t.Errorf("an answer that fits: %+v", e)
	}
	if e := near("", int64(len(answer))-1); e.Reason != answerTooLarge || e.Texts != nil {
		t.Errorf("an answer that doesn't: %+v", e)
	}

	// Where one value was not kept, there are no results.
	g = rigOf(t, eachOf("    gives: \"{x.t}\"\n", "")+reads(`r: "{a.reason}"`), M{"list": []any{1}})
	g.of("a:1[1]", yes)
	g.write(tooLarge)
	g.is("the run", g.over(), "done")
	g.is("a value that was not kept", g.frame("a:1"), "failed answer-too-large")

	// The whole answer is 8 MiB at most, not its values alone.
	around := len(answer) - len("12345")
	for more, want := range map[int]string{0: "next", 1: "failed"} {
		g = rigOf(t, eachOf("    gives: \"{x.t}\"\n", "")+reads(`r: "{a.reason}"`), M{"list": []any{1}})
		g.of("a:1[1]", Outcome{Kind: Answered, Answer: `{"t":"` + strings.Repeat("x", mostAnswer-around+more) + `"}`})
		g.is("the run", g.over(), "done")
		if e, text := g.last(kindExit, "a:1", partAnswer); e.Exit != want || want == "next" && len(text) != mostAnswer || want == "failed" && (text != "" || e.Reason != answerTooLarge) {
			t.Errorf("%d past 8 MiB: %s %s with %d bytes", more, e.Exit, e.Reason, len(text))
		}
	}

	// One that is left gives nothing.
	g = rigOf(t, eachOf("    at-once: 2\n    gives: \"{index}\"\n", ""), M{"list": []any{1, 2}})
	g.of("a:1[1]", no)
	g.goes("a:1[2]")
	if e, text := g.last(kindItem, "a:1[2]", partValue); e.State != stateLeft || e.Size != 0 || text != "" {
		t.Errorf("one that is left gives %q: %+v", text, e)
	}
}

// Past what is kept there is no answer, and no value is read for it.
func TestResultsTooLarge(t *testing.T) {
	g := rigOf(t, eachOf("    gives: \"{x.t}\"\n", "")+reads(`r: "{a.reason}"`), M{"list": []any{1, 2, 3}})
	g.run.Values = func([]int, int64, func(int, string)) error {
		t.Error("the values are read")
		return nil
	}
	for i := range 3 {
		g.of(fmt.Sprintf("a:1[%d]", i+1), Outcome{Kind: Answered, Answer: `{"t":"` + strings.Repeat("x", 3<<20) + `"}`})
	}
	g.all()
	g.is("the frame", g.frame("a:1"), "failed answer-too-large")
	if _, ok := g.run.State.Answers["a"]; ok {
		t.Error("it has an answer")
	}
	g.is("the run", g.over(), "done")
	g.is("what the step after reads", g.shown(), `{"r":"answer-too-large"}`)
}

// Frames in frames: past 200 lines a frame begins one only where none of its own
// goes on.
func TestMostLines(t *testing.T) {
	code, in := "", "{start.list}"
	for deep := range 3 {
		pad := strings.Repeat("    ", deep)
		code += pad + fmt.Sprintf("  - id: %c\n    ", 'a'+deep) + pad + "kind: each\n    " + pad + "in: \"" + in + "\"\n    " + pad +
			"at-once: 20\n    " + pad + fmt.Sprintf("first: %c\n    ", 'b'+deep) + pad + "steps:\n"
	}
	code += "              - id: d\n                kind: wait\n                for: 1m\n"
	list := []any{}
	for range 20 {
		list = append(list, 1)
	}
	d := parsed(t, flowText(code))
	run := NewRun("r1", NewFlow(d, nil), time.UTC)
	texts := map[string]string{}
	load := func(entry int, part string) (string, error) { return texts[fmt.Sprint(entry, "/", part)], nil }
	now, most, waited := rigTime, 0, 0
	write := func(entries ...Entry) {
		stored, _, err := run.add(entries, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range stored {
			for part, text := range x.Texts {
				texts[fmt.Sprint(x.Number, "/", part)] = text
			}
		}
		most = max(most, len(run.State.Lines))
	}
	first := Entry{Kind: kindStart, Start: "by-hand", Next: "a"}
	first.keep(map[string]string{partInput: written(M{"list": list})})
	write(first)
	for run.State.Ended == "" {
		wrote := false
		for _, key := range run.State.keys() {
			if run.State.line(key) == nil || run.State.Ended != "" {
				continue
			}
			switch a, err := run.NextOf(key, now, load); {
			case err != nil:
				t.Fatal(err)
			case a.Do == AskPlace:
				write(Entry{Kind: kindPlace})
				wrote = true
			case a.Do == Write:
				write(a.Entries...)
				wrote = true
			}
		}
		if !wrote {
			now = now.Add(time.Minute)
			waited++
		}
	}
	// 20 items, 20 in each and one in each of these at least: the frames' first
	// ones go past the 200, and no further.
	if run.State.Ended != "done" || run.State.Steps != 1+20+400+8000 || most < mostLines || most > 2*mostLines+20 {
		t.Errorf("%s after %d steps, %d lines at once, %d waits", run.State.Ended, run.State.Steps, most, waited)
	}
}

// What can't follow in a log with frames is refused.
func TestApplyRefusesInFrames(t *testing.T) {
	g := rigOf(t, eachOf("", ""), M{"list": []any{1, 2}})
	g.all()
	for name, e := range map[string]Entry{
		"an item past at-once":    {Kind: kindStep, Path: "a:1[2]/x:1", Step: "x"},
		"an item out of turn":     {Kind: kindStep, Path: "a:1[3]/x:1", Step: "x"},
		"one that goes on":        {Kind: kindStep, Path: "a:1[1]/x:2", Step: "x"},
		"one of another visit":    {Kind: kindStep, Path: "a:2[1]/x:1", Step: "x"},
		"a step beside its frame": {Kind: kindStep, Path: "z:1", Step: "z"},
		"a call of another line":  {Kind: kindCall, Path: "a:1[2]/x:1", Call: 1},
		"an end of no line":       {Kind: kindItem, Path: "a:1[2]", State: "done"},
		"an end that is none":     {Kind: kindItem, Path: "a:1[1]", State: "gone"},
	} {
		e.Number = len(g.log) + 1
		if err := g.again().Apply(e); err == nil {
			t.Errorf("%s is taken", name)
		}
	}

	// Nothing ends around what goes on in it: no frame, and no item with one.
	g = rigOf(t, "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    first: b\n    steps:\n"+
		"      - id: b\n        kind: parallel\n        branches:\n          - name: one\n            first: x\n            steps:\n              - id: x\n                kind: action\n                command: catalog do\n", M{"list": []any{1}})
	g.all()
	for _, e := range []Entry{
		{Kind: kindExit, Path: "a:1", Exit: "next"},
		{Kind: kindExit, Path: "a:1[1]/b:1", Exit: "next"},
		{Kind: kindItem, Path: "a:1[1]", State: stateLeft},
	} {
		e.Number = len(g.log) + 1
		if err := g.again().Apply(e); err == nil || !strings.Contains(err.Error(), "goes on") {
			t.Errorf("%s of %s is taken: %v", e.Kind, e.Path, err)
		}
	}
}

// The longest path there can be, and its key, are within what portal-api and the
// services take: 500 for a pass's step, 600 for a key.
func TestTheLongestKey(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("%040d", n) }
	path := ""
	for n := range 4 {
		path += id(n) + ":99999[10000]/"
	}
	path += id(4) + ":99999"
	r := &Run{ID: strings.Repeat("f", 32)}
	if key := r.key(path, 99999); len(path) > 500 || len(key) > 600 || len(path) != 262 {
		t.Errorf("%d and %d", len(path), len(key))
	}
}

// ─── random flows ────────────────────────────────────────────────────────────

// randomFrames is a flow with frames, up to four deep.
func randomFrames(r *rand.Rand) flow.Definition {
	n := 0
	var level func(deep int, frames []string) (steps []any, first string)
	level = func(deep int, frames []string) (steps []any, first string) {
		ids := make([]string, 1+r.IntN(3))
		for i := range ids {
			n++
			ids[i] = fmt.Sprintf("s%d", n)
		}
		exit := func(s flow.M, key string, one int) {
			if r.IntN(one) == 0 {
				s[key] = ids[r.IntN(len(ids))]
			}
		}
		value := func() any {
			all := []string{"{" + ids[r.IntN(len(ids))] + ".n}", "{start.n}", "{item}", "{index}", "{" + ids[0] + ".reason}", "n"}
			if len(frames) > 0 {
				f := frames[r.IntN(len(frames))]
				all = append(all, "{"+f+".item}", "{"+f+".index}")
			}
			return all[r.IntN(len(all))]
		}
		for i, id := range ids {
			s := flow.M{"id": id}
			kind := r.IntN(10)
			if deep < 4 && (deep == 0 && i == 0 || kind < 4-deep) {
				if r.IntN(3) == 0 {
					branches := []any{}
					for b := range 2 + r.IntN(2) {
						inner, first := level(deep+1, frames)
						branches = append(branches, flow.M{"name": fmt.Sprintf("b %d", b), "first": first, "steps": inner})
					}
					s["kind"], s["branches"] = "parallel", branches
				} else {
					inner, first := level(deep+1, append(slices.Clone(frames), id))
					s["kind"], s["first"], s["steps"] = "each", first, inner
					s["in"] = []any{"{start.list}", "{start.list}", "{start.list}", "{item}", "{" + ids[r.IntN(len(ids))] + ".list}", "{start.none}"}[r.IntN(6)]
					s["at-once"] = float64(1 + r.IntN(4))
					if r.IntN(3) == 0 {
						s["most"] = float64(1 + r.IntN(4))
					}
					if r.IntN(2) == 0 {
						s["on-failure"] = "go-on"
					}
					if r.IntN(2) == 0 {
						s["gives"] = value()
					}
					if r.IntN(2) == 0 {
						s["progress"] = flow.M{"done": "{" + id + ".done}", "of": value()}
					}
				}
				exit(s, "next", 3)
				exit(s, "failed", 3)
				steps = append(steps, s)
				continue
			}
			switch kind % 6 {
			case 4:
				s["kind"], s["value"] = "choose", value()
				s["cases"] = []any{flow.M{"name": "low", "most": 2.0}, flow.M{"name": "there", "set": true, "next": ids[r.IntN(len(ids))]}}
			case 5:
				s["kind"], s["for"] = "wait", []any{"1m", "3h"}[r.IntN(2)]
				exit(s, "next", 2)
			case 3:
				s["kind"], s["outcome"] = "end", "done"
				if r.IntN(2) == 0 {
					s["outcome"], s["reason"] = "failed", "ended-early"
				}
			default:
				s["kind"], s["command"] = "action", "catalog do"
				if r.IntN(3) == 0 {
					s["with"] = flow.M{"v": value()}
				}
				if r.IntN(4) == 0 {
					s["until-done"] = true
				}
				if r.IntN(3) == 0 {
					s["limit"] = "10m"
				}
				if r.IntN(3) == 0 {
					s["retry"] = flow.M{"times": 2.0, "wait": "2m"}
				}
				exit(s, "next", 2)
				exit(s, "failed", 3)
			}
			steps = append(steps, s)
		}
		return steps, ids[0]
	}
	steps, first := level(0, nil)
	return flow.M{"flow": 1.0, "title": "x", "steps": steps, "starts": []any{flow.M{"id": "by-hand", "kind": "hand", "next": first}}}
}

var itemPart = regexp.MustCompile(`\[\d+\]$`)

// framesHold holds a log to what a frame promises: no more at once than it says,
// nothing begun and no call written after a failure that stops, the numbers its
// length, the results in order. It answers how many frames ended.
func framesHold(t *testing.T, f *Flow, log []store.RunEntry) (ended int) {
	t.Helper()
	type frame struct {
		Entry
		step        string
		begun, over map[string]bool
		fell        bool
		reason      string
		counts      map[string]int
	}
	frames := map[string]*frame{}
	for _, x := range log {
		e, err := entryOf(x)
		if err != nil {
			t.Fatal(err)
		}
		// A run's page reads a path at the beginning of its entry.
		if e.Path != "" && !strings.HasPrefix(x.Entry, `{"path":"`+e.Path+`"`) {
			t.Fatalf("entry %d, %s, does not begin with its path: %s", e.Number, e.Kind, x.Entry)
		}
		if e.Kind == kindStep || e.Kind == kindCall {
			parts := strings.Split(e.Path, "/")
			for i := 1; i < len(parts); i++ {
				path := strings.Join(parts[:i], "/")
				around := frames[itemPart.ReplaceAllString(path, "")]
				if around == nil {
					t.Fatalf("entry %d is in no frame: %s", e.Number, e.Path)
				}
				if around.fell && f.halts(around.step) {
					t.Fatalf("entry %d, %s of %s, after one failed", e.Number, e.Kind, e.Path)
				}
				key := path
				if i == len(parts)-1 {
					key, _ = f.place(e.Path)
				}
				if i == len(parts)-1 && e.Kind == kindStep {
					if around.over[key] {
						t.Fatalf("entry %d begins in %s, which ended", e.Number, key)
					}
					around.begun[key] = true
					if n := len(around.begun) - len(around.over); n > around.AtOnce {
						t.Fatalf("entry %d: %d at once in %s", e.Number, n, around.Path)
					}
				}
			}
		}
		_, id := f.place(e.Path)
		if i := strings.LastIndexByte(e.Path, '/'); i > 0 && e.Kind == kindExit && e.Reason != "" && e.Next == "" {
			if around := frames[itemPart.ReplaceAllString(e.Path[:i], "")]; !around.fell {
				around.fell, around.reason = true, e.Reason
			}
		}
		switch {
		case e.Kind == kindStep && isFrame(f.steps[id]) && e.AtOnce > 0:
			frames[e.Path] = &frame{Entry: e, step: id, begun: map[string]bool{}, over: map[string]bool{}, counts: map[string]int{}}
		case e.Kind == kindItem:
			around := frames[itemPart.ReplaceAllString(e.Path, "")]
			key := e.Path + e.Branch
			if around.over[key] {
				t.Fatalf("%s ended twice", key)
			}
			around.over[key] = true
			around.counts[e.State]++
			if e.State == "failed" && !around.fell { // by an end in it
				around.fell, around.reason = true, e.Reason
			}
		case e.Kind == kindExit && isFrame(f.steps[id]) && x.Texts != nil:
			ended++
			around := frames[e.Path]
			var a struct {
				Done, Failed, Left int
				Results            []struct {
					Index int
					State string
				}
			}
			if err := json.Unmarshal([]byte(x.Texts[partAnswer]), &a); err != nil {
				t.Fatal(err)
			}
			if a.Done+a.Failed+a.Left != around.Of || a.Done != around.counts["done"] || a.Failed != around.counts["failed"] ||
				len(around.begun) != len(around.over) || (e.Exit == "failed") != around.fell || e.Reason != around.reason {
				t.Fatalf("%s of %d ended by %s %s with %+v, its items %v", e.Path, around.Of, e.Exit, e.Reason, a, around.counts)
			}
			if f.steps[id]["kind"] == "each" && len(a.Results) != a.Done+a.Failed ||
				!slices.IsSortedFunc(a.Results, func(a, b struct {
					Index int
					State string
				}) int {
					return a.Index - b.Index
				}) {
				t.Fatalf("%s has the results %+v", e.Path, a.Results)
			}
		}
	}
	return ended
}

// 2,000 random flows with frames, with random ends in random order, restarts and
// pauses: the state of the log is the one the runner had (write holds that after
// each entry), no call is made twice, and each frame keeps its promises.
func TestTheLogSaysTheStateOfFrames(t *testing.T) {
	ended, frames, entries, deepest := map[string]int{}, 0, 0, 0
	for seed := range uint64(2000) {
		r := rand.New(rand.NewPCG(seed, 151515))
		d := randomFrames(r)
		g := newRig(t, d, M{"n": 1, "list": []any{1, []any{1, 2}, 3, "x", 5}[:1+r.IntN(5)], "none": []any{}}, nil)
		s := &service{t: t, r: r, requests: map[string]string{}, first: map[string]time.Time{}, settled: map[string]bool{}, last: map[string]int{},
			lost: map[string]bool{}, over: map[string]bool{}}
		for len(g.log) < 250 {
			g.now = g.now.Add(time.Duration(r.IntN(3000)) * time.Millisecond)
			if r.IntN(8) == 0 {
				g.run = g.again()
			}
			st := &g.run.State
			if st.Ended != "" {
				break
			}
			if st.Paused {
				g.now = g.now.Add(time.Duration(r.IntN(30)) * time.Minute)
				g.write(Resumed())
				continue
			}
			if r.IntN(60) == 0 && !st.flying() {
				g.write(Paused())
				continue
			}
			// One line, any: those of which a call is under way have it come back.
			keys := st.keys()
			key := keys[r.IntN(len(keys))]
			l := st.line(key)
			if l.Cur != nil && l.Cur.Flying && r.IntN(4) > 0 {
				a := Action{Path: l.Cur.Path, Number: l.Cur.Call, Key: g.run.key(l.Cur.Path, l.Cur.Call)}
				request, err := g.load(l.Cur.Request, partRequest)
				if err != nil {
					t.Fatal(err)
				}
				if r.IntN(6) == 0 {
					g.cameOf(key, []Outcome{{Kind: Held}, {Kind: Silent}, {Kind: NoAnswer}}[r.IntN(3)])
				} else {
					g.cameOf(key, s.call(g, a, request))
				}
				continue
			}
			a, err := g.run.NextOf(key, g.now, g.load)
			if err != nil {
				t.Fatalf("%d, %q: %v after %s", seed, key, err, g.lines())
			}
			switch a.Do {
			case Write:
				g.write(a.Entries...)
			case AskPlace:
				g.write(Entry{Kind: kindPlace})
			case Wait:
				if first := st.first(); first != nil && !st.Place && st.For != forPlace {
					g.now = first.goesOn()
				}
			case Follow:
				if !a.Begun {
					g.write(g.run.FollowingOf(l, time.Hour, g.now))
					continue
				}
				entries, err := g.run.FollowedOf(l, s.outcome(false), g.load)
				if err != nil {
					t.Fatal(err)
				}
				g.write(entries...)
			case Call:
				if o := s.outcome(true); r.IntN(5) == 0 && o.Kind != Answered {
					g.cameOf(key, o)
					continue
				}
				e, _ := g.run.ReadyOf(l, a.Key, "", fmt.Sprintf(`{"with":%s,"at":%d}`, a.With, len(g.log)))
				g.write(e)
			case Again:
				g.write(a.Entries...)
			}
		}
		frames += framesHold(t, g.run.Flow, g.log)
		ended[g.run.State.Ended]++
		entries += len(g.log)
		for _, x := range g.log {
			e, _ := entryOf(x)
			deepest = max(deepest, strings.Count(e.Path, "/"))
		}
		if t.Failed() {
			t.Fatalf("flow %d", seed)
		}
	}
	t.Logf("%d entries, %d frames ended, %d deep, runs ended %v", entries, frames, deepest, ended)
	if ended["done"] < 100 || ended["failed"] < 100 || frames < 1000 || deepest < 4 {
		t.Error("too few came to an end")
	}
}
