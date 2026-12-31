package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What a run again tells before it begins: the calls it makes once more, wherever
// they were made, and the values that aren't there.

// toldBy are the calls told, by the names of their runs.
func toldBy(p *RunAgain, names map[string]string) string {
	out := []string{}
	for _, r := range p.Repeated {
		is := fmt.Sprint(r.Known)
		if r.Cleared {
			is = "cleared"
		}
		out = append(out, fmt.Sprintf("%s %s %s", names[r.Run], r.Path, is))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func (b *lab) tells(p *RunAgain, names map[string]string, want string) {
	b.t.Helper()
	if got := toldBy(p, names); got != want {
		b.t.Errorf("told %q, want %q", got, want)
	}
}

// misses are the values told as missing: the automation, the step and the name.
func (b *lab) misses(p *RunAgain, want ...string) {
	b.t.Helper()
	got := []string{}
	for _, m := range p.Missing {
		got = append(got, m.Automation+" "+m.Step+" "+m.Value)
	}
	if !slices.Equal(got, want) {
		b.t.Errorf("missing %q, want %q", got, want)
	}
}

// stopped stops a run and waits for the end of all in it.
func (b *lab) stopped(id string) {
	b.t.Helper()
	if _, err := b.st.StopRun(context.Background(), id, "second"); err != nil {
		b.t.Fatal(err)
	}
	b.settles(id)
	b.is("it is stopped", `SELECT bool_and(state = 'stopped') FROM automation_runs WHERE id = $1 OR outer_run = $1`, id)
}

// settles waits until a run and all inside it have ended, as their logs have it:
// one that ends another writes that before the other ends.
func (b *lab) settles(id string) {
	b.t.Helper()
	b.is("all of it has ended", `WITH RECURSIVE below (id) AS (SELECT $1::text
			UNION SELECT r.id FROM below b JOIN automation_runs r ON r.outer_run = b.id AND r.outer_run <> '')
		SELECT bool_and(EXISTS (SELECT 1 FROM automation_run_log l WHERE l.run = b.id AND l.kind = 'end')) FROM below b`, id)
}

const threeInner = "  - id: a\n    kind: action\n    command: catalog do\n    next: b\n  - id: b\n    kind: action\n    command: catalog do\n    next: c\n  - id: c\n    kind: action\n    command: catalog do\n"

// waitsAfterB has the inner run wait between b and c.
var waitsAfterB = strings.Replace(threeInner, "    next: c\n", "    next: w\n  - id: w\n    kind: wait\n    for: 9d\n    next: c\n", 1)

// around approves an inner automation of those steps, and one that runs it at f
// after a call of its own.
func (b *lab) around(steps string, lines ...string) (outer, inner Asked) {
	b.t.Helper()
	inner = approved(b.t, b.st, "own.inner", innerText("", steps, "runs:\n  at-once: 5\n"))
	outer = approved(b.t, b.st, "own.outer", flowText("  - id: a\n    kind: action\n    command: catalog do\n    next: f\n"+runsStep("f", "own.inner", lines...)))
	outer.Settings, inner.Settings = b.settings(), b.settings()
	return outer, inner
}

// at has the inner run's call at a step refused, or never seen.
func (b *lab) at(step *atomic.Value, comes Outcome) {
	step.Store("")
	b.svc.send = func(_ context.Context, c Calling) *Outcome {
		if c.Automation == "own.inner" && c.Step == step.Load().(string) {
			return &comes
		}
		return nil
	}
}

// The inner run was run again by itself, and that one again. While the last one
// goes on the outer one isn't run again, from no step; then it goes on from that
// one, and the call nobody knows of keeps its first key.
func TestAgainBehindTheLastInnerRun(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: NoAnswer})
	bad.Store("b:1")
	b.start(b.st, nil)
	outer, _ := b.around(threeInner)
	id := begin(t, b.st, outer)
	b.comes(id, "failed no-answer")
	in := b.innerOf(id)[0].ID
	one := b.again(in, "", false)
	b.comes(one, "failed no-answer")
	before := b.planned(id, "a", false)
	two := b.again(one, "", false)
	b.is("it goes on", `SELECT ended_at IS NULL FROM automation_runs WHERE id = $1`, two)
	for _, step := range []string{"", "f", "a"} {
		for _, now := range []bool{false, true} {
			_, err := b.plans(id, step, now)
			if no := b.refuses("run-again", err); no.By.ID != two {
				t.Errorf("from %q: %+v", step, no)
			}
		}
	}
	// Who looked before it began is refused at the press.
	_, err := b.presses(before)
	if no := b.refuses("run-again", err); no.By.ID != two {
		t.Errorf("%+v", no)
	}
	b.comes(two, "failed no-answer")
	bad.Store("")
	p := b.planned(id, "", false)
	b.tells(p, nil, "")
	next, err := b.presses(p)
	if err != nil {
		t.Fatal(err)
	}
	b.comes(next, "done")
	b.did("/a:1/1:2 /b:1/1:1 /c:1/1:1")
	var keys string
	if scan(t, b.st, &keys, `SELECT string_agg(DISTINCT entry::json->>'key', ' ') FROM automation_run_log WHERE entry::json->>'path' = 'b:1' AND entry::json->>'key' <> ''`); keys != in+"/b:1/1" {
		t.Errorf("b has the keys %s", keys)
	}
}

// What each of those did is told, once, where the inner run begins anew.
func TestAgainTellsWhatEveryInnerRunDid(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
	bad.Store("b:1")
	b.start(b.st, nil)
	outer, _ := b.around(threeInner)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	in := b.innerOf(id)[0].ID
	bad.Store("c:1")
	one := b.again(in, "", false)
	b.comes(one, "failed refused")
	names := map[string]string{id: "outer", in: "in", one: "one"}
	b.tells(b.planned(id, "", false), names, "")
	b.tells(b.planned(id, "f", false), names, "")
	b.tells(b.planned(id, "a", false), names, "in a:1 true, one b:1 true, outer a:1 true")
	bad.Store("")
	two := b.again(one, "", false)
	b.comes(two, "done")
	names[two] = "two"
	b.tells(b.planned(id, "", false), names, "in a:1 true, one b:1 true, two c:1 true")
	b.comes(b.again(id, "", false), "done")
	b.did("/a:1/1:3 /b:1/1:2 /c:1/1:2")
}

// By itself an inner run isn't run again once another one took its place: that
// one leads on. Where none did it is, also after the outer one was run again.
func TestNoInnerRunAgainBesideTheNewerOne(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
	b.start(b.st, nil)
	outer, _ := b.around(waitsAfterB)
	fails := func() (id, in string) {
		t.Helper()
		bad.Store("b:1")
		id = begin(t, b.st, outer)
		b.comes(id, "failed refused")
		return id, b.innerOf(id)[0].ID
	}
	refused := func(what, in, by string) {
		t.Helper()
		_, err := b.plans(in, "", false)
		if no := b.refuses("run-again", err); no.By.ID != by {
			t.Errorf("%s: %+v, want %s", what, no, by)
		}
	}

	// It has begun the inner one anew, and goes on.
	id, in := fails()
	press := b.planned(in, "", false)
	bad.Store("")
	next := b.again(id, "a", false)
	b.is("it waits inside", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock'`, next)
	refused("it goes on", in, next)
	_, err := b.presses(press)
	b.refuses("run-again", err)
	// Stopped, it did what it did.
	b.stopped(next)
	refused("it is stopped", in, b.innerOf(next)[0].ID)

	// It failed inside once more: the newest is the one to run again.
	id, in = fails()
	next = b.again(id, "a", false)
	b.comes(next, "failed refused")
	newest := b.innerOf(next)[0].ID
	refused("it failed", in, newest)
	b.planned(newest, "", false)
	// And the one after that, which goes on where that was.
	last := b.again(next, "a", false)
	b.comes(last, "failed refused")
	refused("the first of three", in, b.innerOf(last)[0].ID)
	refused("the second of three", newest, b.innerOf(last)[0].ID)

	// It ended before it came there.
	id, in = fails()
	b.svc.send = func(_ context.Context, c Calling) *Outcome {
		if c.Automation == "own.outer" {
			return &Outcome{Kind: Refused, Code: "not-now"}
		}
		return nil
	}
	next = b.again(id, "a", false)
	b.comes(next, "failed refused")
	b.planned(in, "", false)
	// It is found from the one that was run again by itself, too.
	b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
	bad.Store("b:1")
	alone := b.again(in, "", false)
	b.comes(alone, "failed refused")
	last = b.again(next, "a", false)
	b.comes(last, "failed refused")
	refused("the one by itself", alone, b.innerOf(last)[0].ID)
}

// The same one deeper, and by a step that tries again itself.
func TestNoInnerRunAgainBesideTheNewerOneAround(t *testing.T) {
	b := newLab(t)
	b.svc.say = func(Calling) Outcome { return Outcome{Kind: Refused, Code: "not-now"} }
	b.start(b.st, nil)
	approved(t, b.st, "own.deep", innerText("", oneAction, "runs:\n  at-once: 5\n"))
	approved(t, b.st, "own.inner", innerText("", runsStep("a", "own.deep"), "runs:\n  at-once: 5\n"))
	outer := approved(t, b.st, "own.outer", flowText("  - id: a\n    kind: tell\n    title: said\n    show:\n      n: \"1\"\n    next: f\n"+runsStep("f", "own.inner")))
	outer.Settings = b.settings()
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	deep := b.innerOf(b.innerOf(id)[0].ID)[0].ID
	b.planned(deep, "", false)
	next := b.again(id, "a", false)
	b.comes(next, "failed refused")
	_, err := b.plans(deep, "", false)
	if no := b.refuses("run-again", err); no.By.ID != b.innerOf(next)[0].ID {
		t.Errorf("%+v", no)
	}
	b.planned(b.innerOf(b.innerOf(next)[0].ID)[0].ID, "", false)

	// Its step tried twice: the second is the one that goes on, and both are told
	// where all of it begins anew.
	b.sets(func(s *services) {
		s.say = nil
		s.lost = func(c Calling, _ int) bool { return c.Automation == "own.deep" }
	})
	outer = approved(t, b.st, "own.twice", flowText("  - id: a\n    kind: tell\n    title: said\n    show:\n      n: \"1\"\n    next: f\n"+runsStep("f", "own.deep", "retry:", "  times: 1", "  wait: 1m")))
	outer.Settings = b.settings()
	id = begin(t, b.st, outer)
	b.comes(id, "failed no-answer")
	in := b.innerOf(id)
	if len(in) != 2 {
		t.Fatalf("%d inner runs", len(in))
	}
	_, err = b.plans(in[0].ID, "", false)
	if no := b.refuses("run-again", err); no.By.ID != in[1].ID {
		t.Errorf("%+v", no)
	}
	b.planned(in[1].ID, "", false)
	names := map[string]string{in[0].ID: "first", in[1].ID: "second"}
	b.tells(b.planned(id, "", false), names, "")
	b.tells(b.planned(id, "a", false), names, "first a:1 false, second a:1 false")
}

// A script that had three of its calls answered begins anew by a mended version,
// or as a parameter it may read is another: all three are told.
func TestAgainTellsTheCallsOfAScript(t *testing.T) {
	for _, what := range []string{"the code is mended", "a parameter is another"} {
		t.Run(what, func(t *testing.T) {
			b := newLab(t)
			b.scripts.others = true
			five := func(p *play, _ M) M {
				n := any("0")
				for range 5 {
					n = p.call("catalog do", M{"n": n})["n"]
				}
				return M{"n": n}
			}
			b.scripts.of["five"], b.scripts.of["mended"] = five, five
			var good atomic.Bool
			b.svc.say = func(x Calling) Outcome {
				if !good.Load() && x.Call == 4 {
					return Outcome{Kind: Refused, Code: "not-now"}
				}
				return Outcome{Kind: Answered, Answer: `{"n":"1"}`}
			}
			b.start(b.st, nil)
			code := flowText("  - id: a\n    kind: script\n    calls: [catalog do]\n    code: \"five\"\n")
			a := approved(t, b.st, "own.a", code)
			a.Settings = b.settings()
			id := begin(t, b.st, a)
			b.comes(id, "failed refused")
			good.Store(true)
			if strings.Contains(what, "code") {
				newer(t, b.st, a, strings.Replace(code, "five", "mended", 1))
			} else {
				b.more.Store(1)
			}
			b.tells(b.planned(id, "", false), nil, "")
			p := b.planned(id, "", true)
			b.tells(p, map[string]string{id: "it"}, "it a:1 true, it a:1 true, it a:1 true")
			for i, r := range p.Repeated {
				if r.Command != "catalog do" || r.Key != fmt.Sprintf("%s/a:1/%d", id, i+1) || r.At.IsZero() {
					t.Errorf("%+v", r)
				}
			}
			next, err := b.presses(p)
			if err != nil {
				t.Fatal(err)
			}
			b.comes(next, "done")
		})
	}
}

// The call it asked for last never went out: the one before it is answered and
// kept, and not told.
func TestAgainTellsNoCallAScriptKeeps(t *testing.T) {
	b := newLab(t)
	b.scripts.others = true
	b.scripts.of["two"] = func(p *play, _ M) M {
		return M{"n": p.call("catalog do", M{"n": p.call("catalog do", M{"n": "0"})["n"]})["n"]}
	}
	var good atomic.Bool
	b.svc.before = func(_ context.Context, c Calling, plan bool) *Outcome {
		if plan && c.Call == 2 && !good.Load() {
			return &Outcome{Kind: Refused, Code: "not-now"}
		}
		return nil
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: script\n    calls: [catalog do]\n    code: \"two\"\n"))
	id := begin(t, b.st, a)
	b.comes(id, "failed refused")
	b.did("/a:1/1:1")
	good.Store(true)
	p := b.planned(id, "", false)
	b.tells(p, nil, "")
	next, err := b.presses(p)
	if err != nil {
		t.Fatal(err)
	}
	b.comes(next, "done")
	b.did("/a:1/1:1 /a:1/2:1")
}

// What a call began goes on, and only the look at it was refused, or the limit
// came and an input is another by now: it is begun once more, and told as done.
func TestAgainTellsWhatWasBegun(t *testing.T) {
	for _, what := range []string{"a refused read", "late, another parameter"} {
		t.Run(what, func(t *testing.T) {
			b := newLab(t)
			var good atomic.Bool
			b.svc.look = func(Calling, int) (Outcome, bool) {
				switch {
				case good.Load():
					return Outcome{Kind: Answered, Answer: `{"state":"done"}`}, false
				case what == "a refused read":
					return Outcome{Kind: Refused, Code: "forbidden"}, false
				}
				return Outcome{Kind: Answered, Answer: `{"state":"running"}`}, true
			}
			b.start(b.st, nil)
			a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: action\n    command: catalog do\n    with:\n      x: \"{setting.more}\"\n    until-done: true\n    limit: 1h\n"))
			b.more.Store(1)
			a.Settings = b.settings()
			id := begin(t, b.st, a)
			b.ends(id)
			now := what != "a refused read"
			if now {
				b.more.Store(2)
			}
			p := b.planned(id, "", now)
			good.Store(true)
			b.tells(p, map[string]string{id: "it"}, "it a:1 true")
			next, err := b.presses(p)
			if err != nil {
				t.Fatal(err)
			}
			b.comes(next, "done")
			b.did("/a:1/1:2")
		})
	}
}

// What was done in a run is told also two runs later, and what was told once is
// told until it is done: whoever goes on from the last one learns all of it.
func TestAgainTellsWhatTheOnesBeforeDid(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	bad.Store("c:1")
	b.svc.send = func(_ context.Context, c Calling) *Outcome {
		if c.Step == bad.Load().(string) {
			return &Outcome{Kind: Refused, Code: "not-now"}
		}
		return nil
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(threeActions))
	a.Settings = b.settings()
	one := begin(t, b.st, a)
	b.comes(one, "failed refused")
	two := b.again(one, "", false)
	b.comes(two, "failed refused")
	names := map[string]string{one: "one", two: "two"}
	b.tells(b.planned(two, "", false), names, "")
	b.tells(b.planned(two, "b", false), names, "one b:1 true")
	b.tells(b.planned(two, "a", false), names, "one a:1 true, one b:1 true")
	// It fails at the first: b is told still, as it is done once more by whoever
	// comes there.
	bad.Store("a:1")
	three := b.again(two, "a", false)
	b.comes(three, "failed refused")
	names[three] = "three"
	b.tells(b.planned(three, "", false), names, "one a:1 true, one b:1 true")
	// Now a is done once more, and b not yet.
	bad.Store("b:1")
	four := b.again(three, "", false)
	b.comes(four, "failed refused")
	names[four] = "four"
	b.tells(b.planned(four, "", false), names, "one b:1 true")
	b.tells(b.planned(four, "a", false), names, "four a:1 true, one b:1 true")
	bad.Store("")
	b.comes(b.again(four, "", false), "done")
	b.did("/a:1/1:2 /b:1/1:2 /c:1/1:1")
}

// Round a loop only the last time of each step is kept, and all are told that
// begin anew.
func TestAgainTellsEveryTimeRound(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	bad.Store("d:1")
	b.svc.say = func(c Calling) Outcome {
		if c.Step == bad.Load().(string) {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		_, turn, _ := strings.Cut(c.Step, ":")
		return Outcome{Kind: Answered, Answer: `{"turn":"` + turn + `"}`}
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(`  - id: a
    kind: action
    command: catalog do
    next: b
  - id: b
    kind: action
    command: catalog do
    next: c
  - id: c
    kind: choose
    value: "{b.turn}"
    cases:
      - name: on
        is: ["1", "2"]
        next: b
    otherwise: d
  - id: d
    kind: action
    command: catalog do
`))
	a.Settings = b.settings()
	one := begin(t, b.st, a)
	b.comes(one, "failed refused")
	two := b.again(one, "", false)
	b.comes(two, "failed refused")
	names := map[string]string{one: "one", two: "two"}
	for range 2 {
		b.tells(b.planned(two, "", false), names, "")
		b.tells(b.planned(two, "b", false), names, "one b:3 true")
		b.tells(b.planned(two, "c", false), names, "")
		b.tells(b.planned(two, "a", false), names, "one a:1 true, one b:1 true, one b:2 true, one b:3 true")
		two = b.again(two, "", false)
		b.comes(two, "failed refused")
	}
	// From the last time round b is the third once more, from a all begins at one.
	bad.Store("")
	last := b.again(two, "b", false)
	b.comes(last, "done")
	b.did("/a:1/1:1 /b:1/1:1 /b:2/1:1 /b:3/1:2 /d:1/1:1")
	bad.Store("d:1")
	b.svc.reset()
	one = begin(t, b.st, a)
	b.comes(one, "failed refused")
	two = b.again(one, "", false)
	b.comes(two, "failed refused")
	bad.Store("")
	b.comes(b.again(two, "a", false), "done")
	b.did("/a:1/1:2 /b:1/1:2 /b:2/1:2 /b:3/1:2 /d:1/1:1")
}

// A run again was stopped while its inner run went on for the older one: that
// one's call is told once.
func TestAgainTellsAStoppedInnerRunOnce(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
	bad.Store("b:1")
	b.start(b.st, nil)
	outer, _ := b.around(waitsAfterB)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	bad.Store("")
	one := b.again(id, "", false)
	b.is("the inner one waits", `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock')`, one)
	b.stopped(one)
	in := b.innerOf(one)[0].ID
	b.tells(b.planned(id, "", false), map[string]string{in: "stopped"}, "stopped b:1 true")
}

// The limit of the step came as the inner run went on for the first one: all of it
// begins anew, and what the first did is told.
func TestAgainTellsTheFirstInnerRunAfterALimit(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: NoAnswer})
	bad.Store("b:1")
	b.start(b.st, nil)
	outer, _ := b.around(strings.Replace(threeInner, "    next: c\n", "    retry:\n      times: 3\n      wait: 2h\n      longest: 2h\n    next: c\n", 1), "limit: 7h")
	id := begin(t, b.st, outer)
	b.comes(id, "failed no-answer")
	in := b.innerOf(id)[0]
	if in.State != "failed" {
		t.Fatalf("the inner one is %s", in.State)
	}
	one := b.again(id, "", false)
	b.is("the inner one pauses", `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock')`, one)
	b.later(7*time.Hour + time.Minute)
	b.ends(one)
	b.settles(one)
	if within := b.innerOf(one)[0]; within.State != "stopped" {
		t.Fatalf("the second one is %s", within.State)
	}
	b.tells(b.planned(one, "", false), map[string]string{in.ID: "in"}, "in a:1 true, in b:1 false")
}

// The inner run ended eight days ago, the one around it only now: what the look
// says goes on does.
func TestAgainWithAnOldInnerRun(t *testing.T) {
	b := newLab(t)
	b.list = []any{1, 2}
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
	bad.Store("b:1")
	b.start(b.st, nil)
	approved(t, b.st, "own.inner", innerText("", threeInner, "runs:\n  at-once: 5\n"))
	outer := approved(t, b.st, "own.outer", flowText("  - id: a\n    kind: each\n    in: \"{setting.list}\"\n    at-once: 2\n    on-failure: go-on\n    first: f\n    steps:\n"+
		indented(runsStep("f", "own.inner"), "    ")))
	outer.Settings = b.settings()
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	bad.Store("")
	in := b.innerOf(id)[0].ID
	b.endedAgo(in, 8*day)
	_, err := b.plans(in, "", false)
	b.refuses("log-gone", err) // by itself it is too old
	b.comes(b.again(id, "", false), "done")
	b.did("/a:1/1:2 /b:1/1:2 /c:1/1:2")
}

// ─── what is missing ─────────────────────────────────────────────────────────

// By the version now a value may not be there: in an item, in one that has not
// begun, in what an item gives, and round a loop. It is told with its step.
func TestAgainTellsWhatIsMissing(t *testing.T) {
	action := func(id, command, with, next string) string {
		s := "  - id: " + id + "\n    kind: action\n    command: " + command + "\n"
		if with != "" {
			s += "    with:\n      x: \"" + with + "\"\n"
		}
		if next != "" {
			s += "    next: " + next + "\n"
		}
		return s
	}
	each := func(gives, steps string) string {
		return "  - id: a\n    kind: each\n    in: \"{setting.list}\"\n    first: x\n    steps:\n" + indented(steps, "    ") + "    gives: \"" + gives + "\"\n"
	}
	both := func(command, with string) string {
		return "  - id: a\n    kind: parallel\n    at-once: 1\n    on-failure: go-on\n    branches:\n      - name: left\n        first: x\n        steps:\n" +
			indented(action("x", command, "", "y")+action("y", "catalog do", with, ""), "        ") +
			"      - name: right\n        first: v\n        steps:\n" + indented(action("v", "catalog do", "", ""), "        ") + "    next: z\n" + action("z", "catalog do", "{x.n} {y.n} {v.n}", "")
	}
	loop := func(command string) string {
		return action("a", command, "", "b") + action("b", "catalog do", "{a.n}", "c") +
			"  - id: c\n    kind: choose\n    value: \"{b.n}\"\n    cases:\n      - name: on\n        is: [5]\n        next: a\n    otherwise: d\n  - id: d\n    kind: end\n    outcome: done\n"
	}
	two := action("x", "catalog do", "", "y") + action("y", "catalog do", "{x.n}", "")
	keys := []any{M{"k": 1}, M{}}
	for _, c := range []struct {
		name, was, is, fails string
		list                 []any
		missing              []string
		ends                 string
	}{
		{"in an item, the step before does something else", each("1", two), each("1", action("x", "catalog list", "", "y")+action("y", "catalog do", "{x.n}", "")), "y:1", []any{1, 2},
			[]string{"y x.n"}, "failed value-missing"},
		{"in an item, a step before that never ran", each("1", two), each("1", action("x", "catalog do", "", "v")+action("v", "catalog do", "", "y")+action("y", "catalog do", "{v.n}", "")), "y:1", []any{1, 2},
			[]string{"y v.n"}, "failed value-missing"},
		{"of an item that has not begun", each("1", two), each("1", action("x", "catalog do", "{item.k}", "y")+action("y", "catalog do", "{x.n}", "")), "x:1", keys,
			[]string{"x item.k"}, "failed value-missing"},
		{"every item has it", each("1", two), each("1", action("x", "catalog do", "{item.k}", "y")+action("y", "catalog do", "{x.n}", "")), "x:1", []any{M{"k": 1}, M{"k": 2}},
			[]string{}, "done"},
		{"in what an item gives", each("{x.n}", two), each("{x.m}", two), "y:1", []any{1},
			[]string{"a x.m"}, "done"}, // it gives null there
		{"round a loop", loop("catalog do"), loop("catalog list"), "b:1", nil,
			[]string{"b a.n"}, "failed value-missing"},
		{"in a branch, and behind it", both("catalog do", "{x.n}"), both("catalog list", "{x.n}"), "y:1", nil,
			[]string{"z x.n", "y x.n"}, "failed value-missing"},
		{"what a branch comes to is no matter", both("catalog do", "{x.n}"), both("catalog do", "1"), "y:1", nil,
			[]string{}, "done"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			b.list = c.list
			var good atomic.Bool
			b.svc.say = func(x Calling) Outcome {
				if !good.Load() && strings.HasSuffix(x.Step, c.fails) {
					return Outcome{Kind: Refused, Code: "not-now"}
				}
				return Outcome{Kind: Answered, Answer: `{"n":1}`}
			}
			b.start(b.st, nil)
			a := approved(t, b.st, "own.a", flowText(c.was))
			a.Settings = b.settings()
			id := begin(t, b.st, a)
			b.comes(id, "failed refused")
			good.Store(true)
			newer(t, b.st, a, flowText(c.is))
			want := []string{}
			for _, m := range c.missing {
				want = append(want, "own.a "+m)
			}
			p := b.planned(id, "", true)
			b.misses(p, want...)
			next, err := b.presses(p)
			if err != nil {
				t.Fatal(err)
			}
			b.comes(next, c.ends)
			if c.ends == "done" {
				return
			}
			// Whoever goes on from that one by its own version lacks it still.
			b.misses(b.planned(next, "", false), want...)
		})
	}
}

// The inner run lacks a value: the outer one's look says so.
func TestAgainTellsWhatIsMissingInside(t *testing.T) {
	b := newLab(t)
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
	bad.Store("b:1")
	b.start(b.st, nil)
	outer, inner := b.around(innerSteps)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	in := b.innerOf(id)[0].ID
	bad.Store("")
	was := b.planned(id, "", true)
	newer(t, b.st, inner, innerText("", strings.Replace(innerSteps, "{a.n}", "{a.k}", 1)))
	b.misses(b.planned(in, "", true), "own.inner b a.k")
	p := b.planned(id, "", true)
	b.misses(p, "own.inner b a.k")
	if p.Missing[0].Run != in || p.Told == was.Told {
		t.Errorf("%+v", p)
	}
	next, err := b.presses(p)
	if err != nil {
		t.Fatal(err)
	}
	b.comes(next, "failed value-missing")
}

// ─── what it is about ────────────────────────────────────────────────────────

// A run again is about what the older one was about: a fact about that begins
// none beside it. Where one goes on already the look says so, and the new one
// waits for its place as any.
func TestAgainIsAboutTheSame(t *testing.T) {
	b := newLab(t)
	var good atomic.Bool
	b.svc.say = func(Calling) Outcome {
		if !good.Load() {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	code := byFacts(onFact("any", added))
	code = code[:strings.Index(code, "steps:\n")] + "steps:\n  - id: a\n    kind: action\n    command: catalog do\n    next: w\n  - id: w\n    kind: wait\n    for: 1h\n"
	approved(t, b.st, "own.a", code)
	b.start(b.st, nil)
	first, second := fact(added, "item:1", "", `{"title":"x"}`), fact(added, "item:1", "", `{"title":"x"}`)
	b.publish(first)
	b.dealt()
	b.runsAre("own.a", first.Event+" failed refused")
	var id string
	scan(t, b.st, &id, `SELECT id FROM automation_runs WHERE automation = 'own.a'`)
	good.Store(true)
	p := b.planned(id, "", false)
	if p.Beside != nil {
		t.Errorf("beside it %+v", p.Beside)
	}
	next, err := b.presses(p)
	if err != nil {
		t.Fatal(err)
	}
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, next)
	var same bool
	if scan(t, b.st, &same, `SELECT (a.about, a.fact_name, a.fact_event, a.fact_at, a.fact_number) IS NOT DISTINCT FROM (b.about, b.fact_name, b.fact_event, b.fact_at, b.fact_number) AND a.about <> ''
		FROM automation_runs a, automation_runs b WHERE a.id = $1 AND b.id = $2`, id, next); !same {
		t.Errorf("it is about something else:\n%s", b.whole(next))
	}
	b.publish(second)
	b.dealt()
	var n int
	if scan(t, b.st, &n, `SELECT count(*) FROM automation_runs WHERE automation = 'own.a' AND ended_at IS NULL`); n != 1 {
		t.Errorf("%d runs about one title go on at once", n)
	}
	// It is no more of those that facts began today.
	if err := b.st.ReadAutomations(context.Background(), func(tx *store.AutomationTx) error {
		n, over, err := tx.StartedByFacts("own.a", "item:1", 100)
		if n != 1 || over {
			t.Errorf("facts began %d, past the limit %v", n, over)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	b.comes(next, "done")

	good.Store(false)
	third := fact(added, "item:1", "", `{"title":"x"}`)
	b.publish(third)
	b.dealt()
	b.is("it failed", `SELECT state = 'failed' FROM automation_runs WHERE fact_event = $1`, third.Event)
	scan(t, b.st, &id, `SELECT id FROM automation_runs WHERE fact_event = $1`, third.Event)
	good.Store(true)
	fourth := fact(added, "item:1", "", `{"title":"x"}`)
	b.publish(fourth)
	b.dealt()
	b.is("another goes on", `SELECT waits_for = 'clock' FROM automation_runs WHERE fact_event = $1`, fourth.Event)
	var beside string
	scan(t, b.st, &beside, `SELECT id FROM automation_runs WHERE fact_event = $1`, fourth.Event)
	if p = b.planned(id, "", false); p.Beside == nil || p.Beside.ID != beside || p.Beside.State != "waiting" {
		t.Errorf("beside it %+v, want %s", p.Beside, beside)
	}
	next, err = b.presses(p)
	if err != nil {
		t.Fatal(err)
	}
	b.comes(beside, "done")
	b.comes(next, "done")
	var after bool
	if scan(t, b.st, &after, `SELECT (SELECT min(at) FROM automation_run_log WHERE run = $1 AND kind = 'place') >= (SELECT ended_at FROM automation_runs WHERE id = $2)`, next, beside); !after {
		t.Error("it had its place beside the other")
	}
}

// ─── who answered ────────────────────────────────────────────────────────────

// Who answered goes into no service's command, also where the version that runs
// now doesn't ask any more and what the older script said is kept; nor by the one
// that goes on from there.
func TestAgainKeepsWhoAnsweredFromTheServices(t *testing.T) {
	b := newLab(t)
	b.scripts.of["says"] = func(_ *play, in M) M { return M{"who": fmt.Sprint(in)} }
	var good atomic.Bool
	b.svc.say = func(Calling) Outcome {
		if !good.Load() {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	b.start(b.st, nil)
	const script = "  - id: s\n    kind: script\n    code: \"says\"\n    next: d\n"
	const does = "  - id: d\n    kind: action\n    command: catalog do\n"
	was := strings.Replace(flowText("  - id: q\n    kind: ask\n    title: one asked\n    show:\n      n: \"1\"\n    yes: s\n    no: s\n"+script+does), "next: a\n", "next: q\n", 1)
	now := strings.Replace(flowText(script+does+"    with:\n      x: \"{s.who}\"\n"), "next: a\n", "next: s\n", 1)
	if flow.Strays(parsed(t, now), nil, nil, "d", "{s.who}") {
		t.Fatal("the version now says it by itself")
	}
	a := approved(t, b.st, "own.a", was)
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	b.asks(id, 1)
	b.answer(id, "", true, "a-person")
	b.comes(id, "failed refused")
	good.Store(true)
	newer(t, b.st, a, now)
	next := b.again(id, "", true)
	first := b.ends(next)
	second := b.again(next, "", false)
	if got := b.ends(second); got != first || !strings.HasPrefix(got, "failed ") {
		t.Errorf("they end %s and %s", first, got)
	}
	var sent int
	if scan(t, b.st, &sent, `SELECT count(*) FROM automation_run_texts WHERE run IN ($1, $2) AND part IN ('request', 'plan') AND body LIKE '%a-person%'`, next, second); sent != 0 {
		t.Errorf("a service is sent who answered:\n%s", b.log(""))
	}
}
