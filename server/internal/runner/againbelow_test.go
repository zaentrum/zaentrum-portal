package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What became of the runs inside a run that is run again: another took their
// place, they went on between the look and the press, or their log is gone.

// leads approves an inner automation that fails at b as long as bad says so, and
// one that runs it at f after a call of its own, waits then, and calls once more
// at d. Of the outer one's calls outside says which is refused.
func (b *lab) leads(steps string) (outer Asked, bad, outside *atomic.Value) {
	b.t.Helper()
	bad, outside = &atomic.Value{}, &atomic.Value{}
	bad.Store("b:1")
	outside.Store("")
	b.svc.send = func(_ context.Context, c Calling) *Outcome {
		if c.Automation == "own.inner" && c.Step == bad.Load().(string) || c.Automation == "own.outer" && c.Step == outside.Load().(string) {
			return &Outcome{Kind: Refused, Code: "not-now"}
		}
		return nil
	}
	approved(b.t, b.st, "own.inner", innerText("", steps, "runs:\n  at-once: 5\n"))
	outer = approved(b.t, b.st, "own.outer", flowText("  - id: a\n    kind: action\n    command: catalog do\n    next: f\n"+runsStep("f", "own.inner", "next: w", "failed: w")+
		"  - id: w\n    kind: wait\n    for: 1h\n    next: d\n  - id: d\n    kind: action\n    command: catalog do\n", "runs:\n  at-once: 5\n"))
	outer.Settings = b.settings()
	return outer, bad, outside
}

// waitsAtW waits until a run stands between f and d.
func (b *lab) waitsAtW(id string) {
	b.t.Helper()
	b.is("it waits after its inner one", `SELECT waits_for = 'clock' AND step = 'w:1' FROM automation_runs WHERE id = $1`, id)
}

func (b *lab) pressed(p *RunAgain) string {
	b.t.Helper()
	id, err := b.presses(p)
	if err != nil {
		b.t.Fatalf("%v: %s", err, b.log(p.Old.ID))
	}
	return id
}

// A run again was stopped after its inner run failed, and the next one did all of
// it anew: what stands in the stopped one isn't run again beside that.
func TestNoInnerRunOfAStoppedOneBesideTheNewerOne(t *testing.T) {
	b := newLab(t)
	outer, bad, outside := b.leads(threeInner)
	outside.Store("d:1")
	b.start(b.st, nil)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	first := b.innerOf(id)[0].ID
	one := b.again(id, "a", false)
	b.waitsAtW(one)
	b.stops(one)
	left := b.innerOf(one)[0].ID
	press := b.planned(left, "", false) // as long as none took its place
	bad.Store("")
	outside.Store("")
	p := b.planned(id, "a", false)
	names := map[string]string{id: "outer", first: "first", one: "one", left: "left"}
	b.tells(p, names, "first a:1 true, left a:1 true, one a:1 true, outer a:1 true")
	two := b.pressed(p)
	b.waitsAtW(two)
	refused := func(by string) {
		t.Helper()
		for _, in := range []string{first, left} {
			_, err := b.plans(in, "", false)
			if no := b.refuses("run-again", err); no.By.ID != by {
				t.Errorf("%s: %+v, want %s", names[in], no, by)
			}
		}
		_, err := b.presses(press)
		b.refuses("run-again", err)
	}
	refused(two)
	b.comes(two, "done")
	refused(b.innerOf(two)[0].ID)
	b.did("/a:1/1:6 /b:1/1:1 /c:1/1:1 /d:1/1:1")
}

// stops stops a run, in which what ended stays as it did.
func (b *lab) stops(id string) {
	b.t.Helper()
	if _, err := b.st.StopRun(context.Background(), id, "second"); err != nil {
		b.t.Fatal(err)
	}
	b.settles(id)
}

// Where the run again didn't come so far, the inner run goes on by itself, of the
// failed one and of a stopped one: and the next one is told what it did.
func TestAgainTellsWhatWasDoneBeforeItCameThere(t *testing.T) {
	for _, what := range []string{"of the failed one", "of a stopped one"} {
		t.Run(what, func(t *testing.T) {
			b := newLab(t)
			outer, bad, outside := b.leads(threeInner)
			outside.Store("d:1")
			b.start(b.st, nil)
			id := begin(t, b.st, outer)
			b.comes(id, "failed refused")
			in := b.innerOf(id)[0].ID
			if what == "of a stopped one" {
				one := b.again(id, "a", false)
				b.waitsAtW(one)
				b.stops(one)
				in = b.innerOf(one)[0].ID
			}
			outside.Store("a:1")
			two := b.again(id, "a", false)
			b.comes(two, "failed refused")
			three := b.again(two, "", false)
			b.comes(three, "failed refused")
			bad.Store("")
			before := b.planned(three, "", false)
			alone := b.again(in, "", false)
			b.comes(alone, "done")
			p := b.planned(three, "", false)
			names := map[string]string{alone: "alone"}
			if got := toldBy(p, names); !strings.Contains(got, "alone b:1 true") || !strings.Contains(got, "alone c:1 true") || len(p.Repeated) != len(before.Repeated)+2 {
				t.Errorf("told %q", got)
			}
			// Whoever looked before is told nothing of it.
			_, err := b.presses(before)
			b.refuses("changed", err)
			outside.Store("")
			four := b.pressed(p)
			b.comes(four, "done")
		})
	}
}

// What was told and lay on no way of the next run is told to the one after that,
// which comes there; and so is what a stopped one did of the steps that run keeps.
func TestAgainTellsWhatAnotherWayLeftOut(t *testing.T) {
	b := newLab(t)
	var bad, turn atomic.Value
	bad.Store("c:1")
	turn.Store("b")
	b.svc.say = func(c Calling) Outcome {
		if c.Step == bad.Load().(string) {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":"` + turn.Load().(string) + `"}`}
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(`  - id: a
    kind: action
    command: catalog do
    next: o
  - id: o
    kind: choose
    value: "{a.n}"
    cases:
      - name: on
        is: ["b"]
        next: b
    otherwise: c
  - id: b
    kind: action
    command: catalog do
    next: c
  - id: c
    kind: action
    command: catalog do
    next: w
  - id: w
    kind: wait
    for: 1h
    next: d
  - id: d
    kind: action
    command: catalog do
`))
	a.Settings = b.settings()
	one := begin(t, b.st, a)
	b.comes(one, "failed refused")
	names := map[string]string{one: "one"}
	turn.Store("c")
	two := b.again(one, "a", false)
	b.comes(two, "failed refused")
	names[two] = "two"
	b.tells(b.planned(two, "", false), names, "") // b lies on no way from c
	three := b.again(two, "", false)
	b.comes(three, "failed refused")
	b.tells(b.planned(three, "", false), names, "")
	turn.Store("b")
	b.tells(b.planned(three, "a", false), names, "one b:1 true, two a:1 true")

	// One did a and c and was stopped, and the next goes on at c, by what the
	// older one had.
	bad.Store("d:1")
	one = begin(t, b.st, a)
	b.comes(one, "failed refused")
	stopped := b.again(one, "a", false)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, stopped)
	b.stops(stopped)
	names = map[string]string{one: "one", stopped: "stopped"}
	p := b.planned(one, "", false)
	b.tells(p, names, "")
	two = b.pressed(p)
	b.comes(two, "failed refused")
	b.tells(b.planned(two, "a", false), names, "one a:1 true, one b:1 true, one c:1 true, stopped a:1 true, stopped b:1 true, stopped c:1 true")
}

// Between the look a press makes and what it writes something went on and ended:
// nothing begins by what was read before.
func TestNoRunAgainByWhatWasReadBefore(t *testing.T) {
	for _, step := range []string{"", "f", "a"} {
		for _, what := range []string{"an inner one", "one that was stopped"} {
			t.Run(what+" from "+step, func(t *testing.T) {
				b := newLab(t)
				var bad atomic.Value
				b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
				bad.Store("b:1")
				b.start(b.st, nil)
				outer, _ := b.around(strings.Replace(waitsAfterB, "9d", "1h", 1))
				id := begin(t, b.st, outer)
				b.comes(id, "failed refused")
				p := b.planned(id, step, false)
				bad.Store("")
				if what == "an inner one" {
					b.comes(b.again(b.innerOf(id)[0].ID, "", false), "done")
				} else {
					one := b.again(id, "a", false)
					b.is("it waits inside", `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock')`, one)
					b.stops(one)
				}
				var was, is int
				const runs = `SELECT count(*) FROM automation_runs`
				scan(t, b.st, &was, runs)
				_, err := b.presses(p)
				b.refuses("changed", err)
				if scan(t, b.st, &is, runs); is != was {
					t.Errorf("%d runs, there were %d", is, was)
				}
				// Who looks again is told, and that holds.
				q := b.planned(id, step, false)
				if q.Told == p.Told || len(q.Repeated) <= len(p.Repeated) {
					t.Errorf("told %+v, before %+v", q.Repeated, p.Repeated)
				}
				b.comes(b.pressed(q), "done")
			})
		}
	}
}

// An inner run is being run again as the one around it is pressed: the press
// waits for that, and finds it.
func TestThePressWaitsForOneThatIsPressedInside(t *testing.T) {
	b := newLab(t)
	outer, bad, _ := b.leads(threeInner)
	outer.Code = strings.Replace(outer.Code, "    failed: w\n", "", 1)
	outer = newer(t, b.st, outer, outer.Code)
	b.start(b.st, nil)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	bad.Store("")
	in := b.planned(b.innerOf(id)[0].ID, "", false)
	p := b.planned(id, "a", false)
	comes := make(chan error, 1)
	var alone string
	if err := b.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) (err error) {
		if alone, err = in.Write(tx, "second", nil); err != nil {
			return err
		}
		go func() {
			_, err := b.presses(p)
			comes <- err
		}()
		b.waiting(b.outside(), 1)
		return in.May(tx)
	}); err != nil {
		t.Fatal(err)
	}
	if no := b.refuses("run-again", <-comes); no.By.ID != alone {
		t.Errorf("%+v, want %s", no, alone)
	}
	b.comes(alone, "done")
}

// An inner run that stays as it is goes on by itself: that is no matter to a run
// again from a later step.
func TestAgainBesideAnInnerRunThatStays(t *testing.T) {
	b := newLab(t)
	outer, bad, outside := b.leads(waitsAfterB)
	outside.Store("d:1")
	b.start(b.st, nil)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	bad.Store("")
	outside.Store("")
	alone := b.again(b.innerOf(id)[0].ID, "", false)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, alone)
	next := b.pressed(b.planned(id, "", false))
	b.is("it goes on beside it", `SELECT state = 'done' FROM automation_runs WHERE id = $1`, next)
	b.is("that waits still", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, alone)
	_, err := b.plans(id, "a", false)
	b.refuses("run-again", err)
}

// clears has the log of a run go as keeping has it, eight days after its end.
func (b *lab) clears(id string) {
	b.t.Helper()
	b.endedAgo(id, 8*day)
	b.keep(7)
	if got := b.there(id); got != "0/0/0" {
		b.t.Fatalf("%s is there: %s", id, got)
	}
}

// The log of an inner run went while the one around it still went on. That one is
// run again: the inner one anew, which is told as one whose calls nobody knows.
func TestAgainWithAClearedInnerRun(t *testing.T) {
	b := newLab(t)
	b.list = []any{1, 2}
	var bad atomic.Value
	b.at(&bad, Outcome{Kind: Refused, Code: "not-now"})
	bad.Store("b:1")
	b.start(b.st, nil)
	approved(t, b.st, "own.inner", innerText("", threeInner, "runs:\n  at-once: 5\n"))
	outer := approved(t, b.st, "own.outer", flowText("  - id: a\n    kind: action\n    command: catalog do\n    next: e\n  - id: e\n    kind: each\n    in: \"{setting.list}\"\n    at-once: 1\n    on-failure: go-on\n    first: f\n    steps:\n"+
		indented(runsStep("f", "own.inner"), "    ")))
	outer.Settings = b.settings()
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	in := b.innerOf(id)
	names := map[string]string{id: "outer", in[0].ID: "gone", in[1].ID: "there"}
	before := b.planned(id, "", false)
	b.tells(before, names, "")
	b.clears(in[0].ID)
	_, err := b.presses(before)
	b.refuses("changed", err)
	p := b.planned(id, "a", false)
	b.tells(p, names, "gone e:1[1]/f:1 cleared, outer a:1 true, there a:1 true")
	p = b.planned(id, "", false)
	b.tells(p, names, "gone e:1[1]/f:1 cleared")
	if r := p.Repeated[0]; r.Automation != "own.inner" || r.Known || r.At.IsZero() || r.Command != "" || !slices.Equal(p.Inside, []string{"e:1[1]/f:1", "e:1[2]/f:1"}) {
		t.Errorf("inside %v, told %+v", p.Inside, r)
	}
	if p.Told == before.Told {
		t.Error("it is told as before")
	}
	bad.Store("")
	next := b.pressed(p)
	b.comes(next, "done")
	b.did("/a:1/1:4 /b:1/1:2 /c:1/1:2")
}

// From a later step nothing of it is asked for: what its step answered is in the
// older run's own log. Whoever goes on from further up later is told.
func TestAgainAfterAClearedInnerRun(t *testing.T) {
	b := newLab(t)
	outer, bad, outside := b.leads(threeInner)
	outer = newer(t, b.st, outer, strings.TrimSuffix(outer.Code, "\n")+"\n    with:\n      x: \"{f.run} {f.state}\"\n")
	outside.Store("d:1")
	b.start(b.st, nil)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	in := b.innerOf(id)[0].ID
	b.clears(in)
	names := map[string]string{id: "outer", in: "gone"}
	for _, now := range []bool{false, true} {
		p := b.planned(id, "", now)
		b.tells(p, names, "")
		b.misses(p)
	}
	two := b.again(id, "", false)
	b.comes(two, "failed refused")
	names[two] = "two"
	b.tells(b.planned(two, "", false), names, "")
	b.tells(b.planned(two, "f", false), names, "gone f:1 cleared")
	// It fails before it comes there: it is told still, and once.
	outside.Store("a:1")
	three := b.again(two, "a", false)
	b.comes(three, "failed refused")
	for _, step := range []string{"", "a"} {
		b.tells(b.planned(three, step, false), names, "gone f:1 cleared, outer a:1 true")
	}
	outside.Store("")
	bad.Store("")
	four := b.again(three, "", false)
	b.comes(four, "done")
	if got := b.svc.request(four, "d:1", 1); got != `{"with":{"x":"`+b.innerOf(four)[0].ID+` done"}}` {
		t.Errorf("d is given %s", got)
	}
	// Its own log alone closes the way.
	exec(t, b.st, `UPDATE automation_runs SET state = 'failed', ended_at = clock_timestamp() - interval '8 days' WHERE id = $1`, four)
	_, err := b.plans(four, "a", false)
	b.refuses("log-gone", err)
}

// The one whose log is gone stands deeper: the run around it is there, and says
// which it was. One that is only marked to go is as gone.
func TestAgainWithAClearedRunDeeper(t *testing.T) {
	for _, gone := range []bool{true, false} {
		t.Run(fmt.Sprint(gone), func(t *testing.T) {
			b := newLab(t)
			b.svc.say = func(c Calling) Outcome {
				if c.Step == "b:1" {
					return Outcome{Kind: Refused, Code: "not-now"}
				}
				return Outcome{Kind: Answered, Answer: `{"n":1}`}
			}
			b.start(b.st, nil)
			approved(t, b.st, "own.deep", innerText("", innerSteps))
			approved(t, b.st, "own.inner", innerText("", "  - id: a\n    kind: action\n    command: catalog do\n    next: f\n"+runsStep("f", "own.deep")))
			outer := approved(t, b.st, "own.outer", flowText("  - id: a\n    kind: action\n    command: catalog do\n    next: f\n"+runsStep("f", "own.inner")))
			outer.Settings = b.settings()
			id := begin(t, b.st, outer)
			b.comes(id, "failed refused")
			in := b.innerOf(id)[0].ID
			deep := b.innerOf(in)[0].ID
			if gone {
				b.clears(deep)
			} else {
				exec(t, b.st, `UPDATE automation_runs SET swept = true WHERE id = $1`, deep)
			}
			names := map[string]string{id: "outer", in: "in", deep: "gone"}
			b.tells(b.planned(id, "", false), names, "gone f:1 cleared")
			b.tells(b.planned(id, "f", false), names, "gone f:1 cleared")
			b.tells(b.planned(id, "a", false), names, "gone f:1 cleared, in a:1 true, outer a:1 true")
			b.svc.reset()
			b.sets(func(s *services) { s.say = nil })
			b.comes(b.again(id, "", false), "done")
			b.did("/a:1/1:1 /b:1/1:1")
		})
	}
}

// An inner run that was run again by itself is known by the one it was inside,
// also where the first one's row went: once a newer one took its place it isn't
// run again.
func TestNoRunByItselfAfterItsFirstOneWent(t *testing.T) {
	for _, where := range []string{"in the failed one", "in a stopped one", "in a stopped one that went"} {
		t.Run(where, func(t *testing.T) {
			b := newLab(t)
			outer, bad, outside := b.leads(threeInner)
			outside.Store("d:1")
			b.start(b.st, nil)
			id := begin(t, b.st, outer)
			b.comes(id, "failed refused")
			around := id
			if where != "in the failed one" {
				around = b.again(id, "a", false)
				b.waitsAtW(around)
				b.stops(around)
			}
			in := b.innerOf(around)[0].ID
			alone := b.again(in, "", false)
			b.comes(alone, "failed refused")
			alone = b.again(alone, "", false)
			b.comes(alone, "failed refused")
			before := b.planned(alone, "", false)
			bad.Store("")
			outside.Store("")
			two := b.again(id, "a", false)
			b.comes(two, "done")
			b.clears(in)
			code := "run-again"
			if where == "in a stopped one that went" {
				b.clears(around)
				code = "log-gone" // nobody knows what took its place
			}
			_, err := b.plans(alone, "", false)
			no := b.refuses(code, err)
			if code == "run-again" && no.By.ID != b.innerOf(two)[0].ID {
				t.Errorf("%+v", no)
			}
			_, err = b.presses(before)
			b.refuses(code, err)
		})
	}
}

// Of a stopped run again the first inner run went, and what went on for that one
// is there: it is told, and none begins beside it.
func TestAgainTellsOneByItselfAfterItsFirstOneWent(t *testing.T) {
	b := newLab(t)
	outer, bad, outside := b.leads(threeInner)
	outside.Store("d:1")
	b.start(b.st, nil)
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	one := b.again(id, "a", false)
	b.waitsAtW(one)
	b.stops(one)
	in := b.innerOf(one)[0].ID
	bad.Store("c:1")
	alone := b.again(in, "", false)
	b.comes(alone, "failed refused")
	b.clears(in)
	names := map[string]string{id: "outer", b.innerOf(id)[0].ID: "first", one: "one", in: "gone", alone: "alone"}
	p := b.planned(id, "a", false)
	b.tells(p, names, "alone b:1 true, first a:1 true, gone f:1 cleared, one a:1 true, outer a:1 true")
	bad.Store("")
	last := b.again(alone, "", false)
	b.comes(last, "done")
	names[last] = "last"
	_, err := b.presses(p)
	b.refuses("changed", err)
	outside.Store("")
	p = b.planned(id, "a", false)
	b.tells(p, names, "alone b:1 true, first a:1 true, gone f:1 cleared, last c:1 true, one a:1 true, outer a:1 true")
	b.comes(b.pressed(p), "done")
	b.did("/a:1/1:6 /b:1/1:2 /c:1/1:2 /d:1/1:1")
}
