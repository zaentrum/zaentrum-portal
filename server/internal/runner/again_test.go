package runner

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A run that goes on where another failed (R.C50), against the lab's database and
// services that keep their keys.

// settings are the parameters as they stand now.
func (b *lab) settings() M {
	is := M{"n": 5, "list": b.list}
	if more := b.more.Load(); more != 0 {
		is["more"] = more
	}
	return is
}

// plans is what is told before a run is run again: by the version now, or by its
// own.
func (b *lab) plans(id, step string, now bool) (*RunAgain, error) {
	b.t.Helper()
	from := AgainFrom{Run: id, Step: step}
	if now {
		from.Now = func(ctx context.Context, name string) (*Target, error) {
			return Standing(ctx, b.st, func(flow.Definition, string) map[string]any { return b.settings() }, name)
		}
	}
	return PlanAgain(context.Background(), b.st, from)
}

func (b *lab) planned(id, step string, now bool) *RunAgain {
	b.t.Helper()
	p, err := b.plans(id, step, now)
	if err != nil {
		b.t.Fatalf("%v: %s", err, b.log(id))
	}
	return p
}

// presses begins what was planned.
func (b *lab) presses(p *RunAgain) (id string, err error) {
	b.t.Helper()
	err = b.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) (err error) {
		if id, err = p.Write(tx, "second", nil); err != nil {
			return err
		}
		return p.May(tx)
	})
	return id, err
}

func (b *lab) again(id, step string, now bool) string {
	b.t.Helper()
	next, err := b.presses(b.planned(id, step, now))
	if err != nil {
		b.t.Fatalf("%v: %s", err, b.log(id))
	}
	return next
}

// refuses holds the reason a run isn't run again to code.
func (b *lab) refuses(code string, err error) *NoAgain {
	b.t.Helper()
	var no *NoAgain
	if !errors.As(err, &no) || no.Code != code {
		b.t.Errorf("%v, want %s", err, code)
		return &NoAgain{}
	}
	return no
}

// whole is all there is of a run in the database.
func (b *lab) whole(id string) (s string) {
	b.t.Helper()
	scan(b.t, b.st, &s, `SELECT row_to_json(r)::text || (SELECT string_agg(row_to_json(l)::text, '' ORDER BY number) FROM automation_run_log l WHERE run = r.id)
		|| coalesce((SELECT string_agg(row_to_json(t)::text, '' ORDER BY number, part) FROM automation_run_texts t WHERE run = r.id), '') FROM automation_runs r WHERE id = $1`, id)
	return s
}

// ends is held to want.
func (b *lab) comes(id, want string) {
	b.t.Helper()
	if got := b.ends(id); got != want {
		b.t.Fatalf("%s, want %s:\n%s", got, want, b.log(""))
	}
	held(b.t, b.st, id)
}

// done holds what the services did to want.
func (b *lab) did(want string) {
	b.t.Helper()
	if got := fmt.Sprint(b.svc.took()); got != "map["+want+"]" {
		b.t.Errorf("done %s, want %s\n%s", got, want, b.log(""))
	}
}

// sets changes what the services say, while a loop runs.
func (b *lab) sets(fn func(s *services)) {
	b.svc.mu.Lock()
	defer b.svc.mu.Unlock()
	fn(b.svc)
}

const threeActions = `  - id: a
    kind: action
    command: catalog do
    with:
      x: "{setting.n}"
    next: b
  - id: b
    kind: action
    command: catalog do
    with:
      y: "{a.n}"
    next: c
  - id: c
    kind: action
    command: catalog do
    with:
      z: "{a.n} {b.n}"
`

// The step that failed is an action nobody knows the end of. Whatever the
// service made of it, the run again has it done once: it sends the same words
// with the same key, and so does the one after that.
func TestAgainOnceWhateverTheServiceKnows(t *testing.T) {
	for _, c := range []struct {
		name string
		// service answers a call of b:1 while the older run goes on.
		service func(b *lab) *Outcome
	}{
		{"it did it, and the answer was lost", nil},
		{"it never saw it", func(*lab) *Outcome { return &Outcome{Kind: NoAnswer} }},
		{"it is still at it", func(b *lab) *Outcome { return &Outcome{Kind: NoAnswer} }},
	} {
		for _, twice := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, twice %v", c.name, twice), func(t *testing.T) {
				b := newLab(t)
				var fails, busy atomic.Bool
				fails.Store(true)
				busy.Store(strings.Contains(c.name, "still"))
				b.svc.say = func(c Calling) Outcome { return Outcome{Kind: Answered, Answer: fmt.Sprintf(`{"n":%q}`, c.Step)} }
				b.svc.send = func(ctx context.Context, x Calling) *Outcome {
					switch {
					case x.Step != "b:1":
						return nil
					case c.service != nil && fails.Load():
						return c.service(b)
					case busy.Swap(false):
						// It has the key, and says so.
						return &Outcome{Kind: Refused, Code: "busy"}
					}
					return nil
				}
				b.svc.lost = func(x Calling, _ int) bool { return x.Step == "b:1" && fails.Load() }
				b.start(b.st, nil)
				a := approved(t, b.st, "own.a", flowText(strings.Replace(threeActions, "      y: \"{a.n}\"\n", "      y: \"{a.n}\"\n    retry:\n      times: 2\n      wait: 1m\n", 1)))
				a.Settings = b.settings()
				id := begin(t, b.st, a)
				b.comes(id, "failed no-answer")
				was := b.whole(id)
				key := id + "/b:1/1"
				last := id
				if twice {
					p := b.planned(id, "", false)
					if p.Step != "b" || p.Path != "b:1" || len(p.Repeated) != 0 {
						t.Errorf("%+v", p)
					}
					last = b.again(id, "", false)
					b.comes(last, "failed no-answer")
				}
				fails.Store(false)
				next := b.again(last, "", false)
				if busy.Load() {
					// A refusal after a lost answer says nothing of it: the step fails,
					// and goes on with the same key once more.
					b.comes(next, "failed no-answer")
					next = b.again(next, "", false)
				}
				b.comes(next, "done")
				b.did("/a:1/1:1 /b:1/1:1 /c:1/1:1")
				if b.whole(id) != was {
					t.Error("the older run is changed")
				}
				var n int
				if scan(t, b.st, &n, `SELECT count(*) FROM automation_run_log WHERE entry::json->>'path' = 'b:1' AND entry::json->>'key' <> $1`, key); n != 0 {
					t.Errorf("%d calls of b have a key of their own:\n%s", n, b.log(""))
				}
				if got := b.svc.request(next, "c:1", 1); got != `{"with":{"z":"a:1 b:1"}}` {
					t.Errorf("c is given %s", got)
				}
			})
		}
	}
}

// request is how a call was sent.
func (s *services) request(run, step string, call int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[fmt.Sprintf("%s/%s/%d", run, step, call)]
}

// Six days after it was first sent, a call is not sent again: then what was
// under way is said before, and it is a new one. It is looked at once more as it
// is sent.
func TestAgainOnTheSeventhDay(t *testing.T) {
	for _, c := range []struct {
		name          string
		press, begins time.Duration // after it was sent first
		unknown       bool
		ends          string
		keys          int
	}{
		{"just before", mostSending - 10*time.Minute, 0, false, "done", 1},
		{"just after", mostSending + time.Second, 0, true, "done", 2},
		{"pressed before, its place comes after", mostSending - 10*time.Minute, mostSending + time.Second, false, "failed no-answer", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			b.svc.lost = func(x Calling, sends int) bool { return x.Step == "b:1" && x.Again == "" && sends < 5 }
			l := b.start(b.st, nil)
			a := approved(t, b.st, "own.a", flowText(threeActions))
			a.Settings = b.settings()
			id := begin(t, b.st, a)
			b.comes(id, "failed no-answer")
			l.stop()
			var first time.Time
			scan(t, b.st, &first, `SELECT at FROM automation_run_log WHERE run = $1 AND kind = 'call' AND entry::json->>'path' = 'b:1'`, id)
			b.setClock(first.Add(c.press))
			p := b.planned(id, "", false)
			if (len(p.Repeated) == 1) != c.unknown || p.Path != "b:1" {
				t.Errorf("told %+v", p)
			}
			if c.unknown {
				if r := p.Repeated[0]; r.Run != id || r.Path != "b:1" || r.Command != "catalog do" || r.Key != id+"/b:1/1" || !r.At.Equal(first) || r.Known || r.Automation != "own.a" {
					t.Errorf("told %+v", r)
				}
			}
			next, err := b.presses(p)
			if err != nil {
				t.Fatal(err)
			}
			if c.begins > 0 {
				b.setClock(first.Add(c.begins))
			}
			b.start(b.st, nil)
			b.comes(next, c.ends)
			var keys int
			if scan(t, b.st, &keys, `SELECT count(DISTINCT entry::json->>'key') FROM automation_run_log WHERE entry::json->>'path' = 'b:1' AND entry::json->>'key' <> ''`); keys != c.keys {
				t.Errorf("%d keys for b:\n%s", keys, b.log(""))
			}
			if c.ends != "done" {
				// Whoever goes on from there is told.
				if p := b.planned(next, "", false); len(p.Repeated) != 1 || p.Repeated[0].Key != id+"/b:1/1" {
					t.Errorf("told %+v", p.Repeated)
				}
			}
		})
	}
}

// Many press at once, by the same look or each by its own: one run goes on, and
// the others learn which, of whom and since when.
func TestAgainIsPressedTwice(t *testing.T) {
	b := newLab(t)
	b.svc.lost = func(x Calling, _ int) bool { return x.Step == "b:1" && x.Again == "" }
	l := b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(threeActions))
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	b.comes(id, "failed no-answer")
	l.stop()
	p := b.planned(id, "", false)
	var wait sync.WaitGroup
	var mu sync.Mutex
	ids, second := []string{}, 0
	for range 12 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			next, err := b.presses(p)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ids = append(ids, next)
			case errors.Is(err, store.ErrRunAgain):
				second++
			default:
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	if len(ids) != 1 || second != 11 {
		t.Fatalf("%d began, %d came second", len(ids), second)
	}
	held(t, b.st, ids[0])
	_, err := b.plans(id, "", false)
	if no := b.refuses("run-again", err); no.By.ID != ids[0] || no.By.By != "second" || no.By.State != "waiting" || no.By.At.IsZero() {
		t.Errorf("%+v", no)
	}
	// By the version that runs now, or from another step, it is none either.
	_, err = b.plans(id, "a", true)
	b.refuses("run-again", err)
	// It goes on where that one is.
	b.start(b.st, nil)
	b.comes(ids[0], "done")
	b.did("/a:1/1:1 /b:1/1:1 /c:1/1:1")
	_, err = b.plans(ids[0], "", false)
	if no := b.refuses("not-failed", err); no.State != "done" {
		t.Errorf("%+v", no)
	}
	_, err = b.plans(id, "", false)
	b.refuses("run-again", err)
}

// A run again that is stopped leaves the older one to be run again, which then
// tells what the stopped one did.
func TestAgainAfterOneWasStopped(t *testing.T) {
	b := newLab(t)
	var refusesB atomic.Bool
	refusesB.Store(true)
	b.svc.say = func(c Calling) Outcome {
		if c.Step == "b:1" && refusesB.Load() {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(strings.Replace(threeActions, "    next: c\n", "    next: w\n  - id: w\n    kind: wait\n    for: 9d\n    next: c\n", 1)))
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	b.comes(id, "failed refused")
	refusesB.Store(false)
	one := b.again(id, "", false)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, one)
	_, err := b.plans(id, "", false)
	b.refuses("run-again", err)
	if _, err := b.st.StopRun(context.Background(), one, "second"); err != nil {
		t.Fatal(err)
	}
	b.is("it is stopped", `SELECT state = 'stopped' FROM automation_runs WHERE id = $1`, one)
	_, err = b.plans(one, "", false)
	if no := b.refuses("not-failed", err); no.State != "stopped" {
		t.Errorf("%+v", no)
	}
	p := b.planned(id, "", false)
	if len(p.Repeated) != 1 || p.Repeated[0].Run != one || p.Repeated[0].Path != "b:1" || !p.Repeated[0].Known || p.Repeated[0].Key != one+"/b:1/1" {
		t.Errorf("told %+v", p.Repeated)
	}
	b.comes(b.again(id, "", false), "done")
	b.did("/a:1/1:1 /b:1/1:2 /c:1/1:1")
}

// A portal-api that knows of no run again, though of runs inside others, leaves
// one as it is, whatever its flow has.
func TestAgainBesideAnOlderInstance(t *testing.T) {
	b := newLab(t)
	b.fails("own.a")
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction)))
	b.comes(id, "failed refused")
	l.stop()
	b.sets(func(s *services) { s.say = nil })
	one := b.again(id, "", false)
	for _, says := range []string{"", `SET LOCAL zaentrum.runner_reads = 33`} {
		if n, held, ends := b.olderFails(one, says); n != 0 || !held || ends {
			t.Errorf("%q: it counts %d faults, holds it still: %v, ends it: %v", says, n, held, ends)
		}
	}
	// This one reads it, and counts its own.
	var n int
	if err := b.st.LetRunsGo(context.Background(), []store.HeldRun{{ID: one}}, true); err != nil {
		t.Fatal(err)
	}
	if scan(t, b.st, &n, `SELECT faults FROM automation_runs WHERE id = $1`, one); n != 1 {
		t.Errorf("this one counts %d faults, want 1", n)
	}
	b.start(b.st, nil)
	b.comes(one, "done")
}

// From a step before the one that failed: all from there on is done once more,
// and what of it may have been done is told.
func TestAgainFromAStepBefore(t *testing.T) {
	b := newLab(t)
	var good atomic.Bool
	b.svc.say = func(c Calling) Outcome {
		if c.Step == "c:1" && !good.Load() {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	b.svc.lost = func(c Calling, _ int) bool { return c.Step == "b:1" && !good.Load() }
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(strings.Replace(threeActions, "    next: c\n", "    next: c\n    failed: c\n", 1)))
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	// c reads b, which has no answer.
	b.comes(id, "failed value-missing")
	good.Store(true)
	// b failed, and the line went on: c is the step it failed at.
	if p := b.planned(id, "", false); p.Path != "c:1" || len(p.Repeated) != 0 {
		t.Errorf("%+v", p)
	}
	p := b.planned(id, "a", false)
	b.tells(p, map[string]string{id: "it"}, "it a:1 true, it b:1 false")
	if p.Path != "a:1" || !slices.Equal(p.Steps, []string{"a", "b", "c"}) {
		t.Errorf("%+v", p)
	}
	_, err := b.plans(id, "nobody", false)
	if no := b.refuses("no-step", err); no.Step != "nobody" {
		t.Errorf("%+v", no)
	}
	if p := b.planned(id, "b", false); p.Path != "b:1" || len(p.Repeated) != 1 {
		t.Errorf("%+v", p)
	}
	b.comes(b.again(id, "b", false), "done")
	b.did("/a:1/1:1 /b:1/1:2 /c:1/1:1")
}

// Where a run goes on, by what it was at: what was done of a frame, of an item, of
// a loop, of a script and of an inner run stays done, and the end is that of a run
// that never failed.
func TestAgainFromWhere(t *testing.T) {
	const frame = `  - id: a
    kind: action
    command: catalog do
    next: e
  - id: e
    kind: each
    in: "{setting.list}"
    at-once: 2
    on-failure: %s
    first: x
    steps:
      - id: x
        kind: action
        command: catalog do
        with:
          v: "{item}"
        next: y
      - id: y
        kind: action
        command: catalog do
        with:
          v: "{item} {x.n}"
    gives: "{y.n}"
    next: z
  - id: z
    kind: tell
    show:
      all: "{e.results}"
`
	const loop = `  - id: a
    kind: action
    command: catalog do
    next: b
  - id: b
    kind: action
    command: catalog do
    with:
      n: "{a.n}"
    next: c
  - id: c
    kind: choose
    value: "{b.turn}"
    cases:
      - name: on
        is: ["1", "2", "3"]
        next: a
    otherwise: d
  - id: d
    kind: end
    outcome: done
`
	const branches = `  - id: a
    kind: parallel
    on-failure: go-on
    branches:
      - name: left
        first: x
        steps:
          - id: x
            kind: action
            command: catalog do
            next: y
          - id: y
            kind: action
            command: catalog do
            with:
              v: "{x.n}"
      - name: right
        first: v
        steps:
          - id: v
            kind: action
            command: catalog do
    next: z
  - id: z
    kind: action
    command: catalog do
    with:
      all: "{x.n} {y.n} {v.n}"
`
	const failing = `  - id: a
    kind: action
    command: catalog do
    next: b
    failed: t
  - id: b
    kind: action
    command: catalog do
    failed: t
    next: d
  - id: t
    kind: tell
    title: it failed
    next: f
  - id: f
    kind: end
    outcome: failed
    reason: refused
  - id: d
    kind: end
    outcome: done
`
	script := "  - id: a\n    kind: script\n    calls: [catalog do]\n    code: \"five\"\n    next: z\n  - id: z\n    kind: action\n    command: catalog do\n    with:\n      n: \"{a.n}\"\n"
	for _, c := range []struct {
		name, steps string
		at          string // the call that comes to nothing
		lost        bool
		fails       string
		path        string
		inside      []string
	}{
		{"an action refused", threeActions, "b:1/1", false, "failed refused", "b:1", nil},
		{"the first action refused", threeActions, "a:1/1", false, "failed refused", "a:1", nil},
		{"an item's second step refused", fmt.Sprintf(frame, "go-on"), "e:1[2]/y:1/1", false, "failed refused", "e:1", []string{"e:1[2]/y:1"}},
		{"an item's second step lost", fmt.Sprintf(frame, "go-on"), "e:1[2]/y:1/1", true, "failed no-answer", "e:1", []string{"e:1[2]/y:1"}},
		{"the frame stops", fmt.Sprintf(frame, "stop"), "e:1[1]/x:1/1", false, "failed refused", "e:1", nil},
		{"a branch's second step", branches, "a:1/y:1/1", true, "failed no-answer", "a:1", []string{"a:1/y:1"}},
		{"the third time round", loop, "b:3/1", true, "failed no-answer", "b:3", nil},
		{"the third time round, refused", loop, "b:3/1", false, "failed refused", "b:3", nil},
		{"the line went on to a failed end", failing, "b:1/1", false, "failed refused", "b:1", nil},
		{"a script with three of five calls", script, "a:1/4", true, "failed no-answer", "a:1", nil},
		{"a script with three of five calls, refused", script, "a:1/4", false, "failed refused", "a:1", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			b.list = []any{"p", "q", "r"}
			b.scripts.others = true
			b.scripts.of["five"] = func(p *play, _ M) M {
				n := any("0")
				for range 5 {
					n = p.call("catalog do", M{"n": n})["n"]
				}
				return M{"n": n}
			}
			var good atomic.Bool
			good.Store(true)
			b.svc.say = func(x Calling) Outcome {
				at := fmt.Sprintf("%s/%d", x.Step, x.Call)
				if !good.Load() && !c.lost && at == c.at {
					return Outcome{Kind: Refused, Code: "not-now"}
				}
				if x.Script {
					at = x.Step // which number it had says the test of its key
				}
				_, turn, _ := strings.Cut(x.Step, ":")
				return Outcome{Kind: Answered, Answer: written(M{"n": at, "turn": turn})}
			}
			b.svc.lost = func(x Calling, _ int) bool {
				return !good.Load() && c.lost && fmt.Sprintf("%s/%d", x.Step, x.Call) == c.at
			}
			b.start(b.st, nil)
			a := approved(t, b.st, "own.a", flowText(c.steps))
			a.Settings = b.settings()
			whole := begin(t, b.st, a)
			b.comes(whole, "done")
			want := b.svc.took()
			b.svc.reset()
			good.Store(false)
			id := begin(t, b.st, a)
			b.comes(id, c.fails)
			good.Store(true)
			was := b.whole(id)
			p := b.planned(id, "", false)
			if p.Path != c.path || c.inside != nil && !slices.Equal(p.Inside, c.inside) || len(p.Repeated) != 0 {
				t.Errorf("goes on at %s inside %v, repeats %+v", p.Path, p.Inside, p.Repeated)
			}
			// By the version that runs now, which is the same, it is the same.
			if now := b.planned(id, "", true); now.Path != p.Path || !slices.Equal(now.Inside, p.Inside) || len(now.Missing) != 0 || len(now.Repeated) != 0 {
				t.Errorf("by the version now: %s %v, missing %v", now.Path, now.Inside, now.Missing)
			}
			next, err := b.presses(p)
			if err != nil {
				t.Fatal(err)
			}
			b.comes(next, "done")
			if got := b.svc.took(); !sameCalls(got, want) {
				t.Errorf("done %v, want %v\n%s", got, want, b.log(""))
			}
			if one, two := b.lastStep(whole), b.lastStep(next); one != two {
				t.Errorf("the last step is\n%s\nwant\n%s", two, one)
			}
			if b.whole(id) != was {
				t.Error("the older run is changed")
			}
			// It needs the older one no more.
			b.rowsOf(next)
			if !strings.HasPrefix(c.name, "a script") {
				return
			}
			// The page Code tries it with all it was given and answered.
			if err := b.st.ReadAutomations(context.Background(), func(tx *store.AutomationTx) error {
				s, err := tx.RunStep(next, "a:1")
				if err != nil {
					return err
				}
				if was, ok, err := PastOf(s.Entries); err != nil || !ok || len(was.Asked) != 5 || was.Answer == nil || was.Reason != "" {
					t.Errorf("%+v %v %v", was, ok, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// lastStep is the last step that began in a run, with what it was given.
func (b *lab) lastStep(id string) (last string) {
	for _, line := range strings.Split(b.log(id), "\n") {
		if strings.HasPrefix(line, "step ") {
			last = line
		}
	}
	return last
}

// sameCalls compares what was done by step: a step that begins anew may count its
// calls from the start.
func sameCalls(a, b map[string]int) bool {
	of := func(m map[string]int) map[string]int {
		out := map[string]int{}
		for key, n := range m {
			out[key[:strings.LastIndexByte(key, '/')]] += n
		}
		return out
	}
	return reflect.DeepEqual(of(a), of(b))
}

// rowsOf are the rows of a run's page, by what the database gives for it.
func (b *lab) rowsOf(id string) (out []Row) {
	b.t.Helper()
	ctx := context.Background()
	run, code, declared, err := b.st.AutomationRun(ctx, id)
	if err != nil {
		b.t.Fatal(err)
	}
	d := parsed(b.t, code)
	if err := b.st.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		s, err := tx.RunSteps(id, 200, 0)
		if err != nil {
			return err
		}
		out, err = Rows(s.Entries, NewFlow(d, approvedCommands(declared)), run.RunRow, func(at TextAt) bool {
			_, err := b.st.RunText(ctx, id, at.Entry, at.Part)
			return err == nil
		}, s.Around...)
		return err
	}); err != nil {
		b.t.Fatal(err)
	}
	return out
}
