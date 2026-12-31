package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Running it again where another automation ran inside, by another version, and
// what a step has to go on with.

// newer approves one more version of an automation.
func newer(t *testing.T, st *store.Store, a Asked, code string) Asked {
	t.Helper()
	a.Version, a.Code, a.Def = a.Version+1, code, parsed(t, code)
	if err := st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		if _, err := tx.AddVersion(store.AutomationVersion{Name: a.Automation, Code: code, Hash: fmt.Sprint("h", a.Version), CreatedAt: rigTime}); err != nil {
			return err
		}
		if err := tx.Approve(store.AutomationApproval{Name: a.Automation, Number: a.Version, Declared: a.Declared, DeclaredHash: "d", By: "first", At: rigTime}); err != nil {
			return err
		}
		id, _, err := tx.StandingApproval(a.Automation)
		a.Approval = id
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

const innerSteps = "  - id: a\n    kind: action\n    command: catalog do\n    next: b\n  - id: b\n    kind: action\n    command: catalog do\n    with:\n      x: \"{a.n}\"\n"

// The run inside failed: it goes on too, by itself, with the keys it had.
func TestAgainInsideAnother(t *testing.T) {
	b := newLab(t)
	var good, away atomic.Bool
	b.svc.lost = func(c Calling, _ int) bool { return !good.Load() && c.Automation == "own.inner" && c.Step == "b:1" }
	b.svc.send = func(context.Context, Calling) *Outcome {
		if away.Load() {
			return &Outcome{Kind: NoAnswer}
		}
		return nil
	}
	l := b.start(b.st, nil)
	inner := approved(t, b.st, "own.inner", innerText("", innerSteps))
	outer := approved(t, b.st, "own.outer", flowText("  - id: a\n    kind: action\n    command: catalog do\n    next: f\n"+runsStep("f", "own.inner", "next: c")+
		"  - id: c\n    kind: action\n    command: catalog do\n    with:\n      run: \"{f.run}\"\n"))
	outer.Settings, inner.Settings = b.settings(), b.settings()
	fails := func() (id string, in store.AutomationRun) {
		t.Helper()
		good.Store(false)
		b.svc.reset()
		id = begin(t, b.st, outer)
		b.comes(id, "failed no-answer")
		good.Store(true)
		return id, b.innerOf(id)[0]
	}

	id, in := fails()
	p := b.planned(id, "", false)
	if p.Path != "f:1" || len(p.Repeated) != 0 {
		t.Errorf("%+v", p)
	}
	next, err := b.presses(p)
	if err != nil {
		t.Fatal(err)
	}
	b.comes(next, "done")
	all := b.innerOf(next)
	if len(all) != 1 || all[0].State != "done" || all[0].Depth != 2 || all[0].OuterPath != "f:1" {
		t.Fatalf("inside: %+v", all)
	}
	var of, by string
	scan(t, b.st, &of, `SELECT again_of FROM automation_runs WHERE id = $1`, all[0].ID)
	if scan(t, b.st, &by, `SELECT started_by FROM automation_runs WHERE id = $1`, all[0].ID); of != in.ID || by != "" {
		t.Errorf("the one inside goes on for %q, asked by %q", of, by)
	}
	b.did("/a:1/1:2 /b:1/1:1 /c:1/1:1") // a of both, once each
	if got := b.svc.request(next, "c:1", 1); got != `{"with":{"run":"`+all[0].ID+`"}}` {
		t.Errorf("c is given %s", got)
	}

	// It was run again alone. While that one goes on the call it repeats is its: the
	// one around is not run again.
	id, in = fails()
	away.Store(true)
	alone := b.again(in.ID, "", false)
	_, err = b.plans(id, "", false)
	if no := b.refuses("run-again", err); no.By.ID != alone {
		t.Errorf("%+v", no)
	}
	away.Store(false)
	b.comes(alone, "done")
	// Then it begins anew, and what is done twice is told.
	var outside string
	if scan(t, b.st, &outside, `SELECT outer_run FROM automation_runs WHERE id = $1`, alone); outside != "" {
		t.Errorf("alone it is inside %s", outside)
	}
	p = b.planned(id, "", false)
	told := []string{}
	for _, r := range p.Repeated {
		told = append(told, fmt.Sprintf("%s %s %v", map[string]string{in.ID: "in", alone: "alone"}[r.Run], r.Path, r.Known))
	}
	// The one alone sent b once more with the key of the older, and has its answer.
	if slices.Sort(told); !slices.Equal(told, []string{"in a:1 true", "in b:1 true"}) {
		t.Errorf("told %v", told)
	}
	b.comes(b.again(id, "", false), "done")

	// What was told of the one inside is another by now: the step says so.
	id, in = fails()
	p = b.planned(id, "", false)
	b.again(in.ID, "", false)
	if next, err = b.presses(p); err != nil {
		t.Fatal(err)
	}
	b.comes(next, "failed refused")
	if len(b.innerOf(next)) != 0 {
		t.Error("one began inside")
	}

	// Nor is it done where the day came on which its call is no more sent again:
	// nobody was told that it may be done twice.
	id, _ = fails()
	p = b.planned(id, "", false)
	l.stop()
	if next, err = b.presses(p); err != nil {
		t.Fatal(err)
	}
	b.later(mostSending)
	l = b.start(b.st, nil)
	b.comes(next, "failed refused")
	if len(b.innerOf(next)) != 0 {
		t.Error("one began inside that was told otherwise")
	}
	if p = b.planned(next, "", false); p.Path != "f:1" || len(p.Repeated) != 1 || p.Repeated[0].Known {
		t.Errorf("%+v", p)
	}

	// Its approval is withdrawn: by its own version nothing goes on.
	id, in = fails()
	p = b.planned(id, "", false)
	exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = 'own.inner'`)
	if next, err = b.presses(p); err != nil {
		t.Fatal(err)
	}
	b.comes(next, "failed not-approved")
	// Then the one inside is one more anew, and what it did is told.
	p = b.planned(next, "", false)
	if p.Path != "f:1" || len(p.Repeated) != 2 || p.Repeated[0].Run != in.ID || !p.Repeated[0].Known || p.Repeated[1].Known {
		t.Errorf("%+v", p)
	}
}

// Inner runs in a frame: each that failed goes on, the others stay as they are.
func TestAgainInsideAFrame(t *testing.T) {
	b := newLab(t)
	b.list = []any{1, 2, 3}
	var good atomic.Bool
	b.svc.say = func(c Calling) Outcome {
		if !good.Load() && c.Step == "b:1" && strings.HasSuffix(b.svc.request(c.Run, "a:1", 1), `"i":2}}`) {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	b.start(b.st, nil)
	takes := "    takes:\n      - name: i\n        type: int\n"
	approved(t, b.st, "own.inner", innerText(takes, strings.Replace(innerSteps, "    next: b\n", "    with:\n      i: \"{start.i}\"\n    next: b\n", 1), "runs:\n  at-once: 5\n"))
	outer := approved(t, b.st, "own.outer", flowText("  - id: a\n    kind: each\n    in: \"{setting.list}\"\n    at-once: 3\n    on-failure: go-on\n    first: f\n    steps:\n"+
		indented(runsStep("f", "own.inner", "with:", `  i: "{item}"`), "    ")))
	outer.Settings = b.settings()
	id := begin(t, b.st, outer)
	b.comes(id, "failed refused")
	good.Store(true)
	p := b.planned(id, "", false)
	if p.Path != "a:1" || !slices.Equal(p.Inside, []string{"a:1[2]/f:1"}) {
		t.Errorf("%s inside %v", p.Path, p.Inside)
	}
	next := b.again(id, "", false)
	b.comes(next, "done")
	if n := len(b.innerOf(next)); n != 1 {
		t.Errorf("%d inner runs", n)
	}
	b.did("/a:1/1:3 /b:1/1:3")
}

// By the version that runs now: a step is the same one by its id where the older
// version had it, what was answered counts only for the same command, and what is
// missing is said before.
func TestAgainByTheVersionNow(t *testing.T) {
	step := func(id, command, with, next string) string {
		s := "  - id: " + id + "\n    kind: action\n    command: " + command + "\n"
		if with != "" {
			s += "    with:\n      x: \"" + with + "\"\n"
		}
		if next != "" {
			s += "    next: " + next + "\n"
		}
		return s
	}
	old := step("a", "catalog do", "", "b") + step("b", "catalog do", "{a.n}", "c") + step("c", "catalog do", "{setting.n}", "")
	for _, c := range []struct {
		name, code string
		lost       bool // b's answer, else it is refused
		n          any  // the parameter now, 5 for the same
		no         string
		missing    []string
		repeated   int
		did        string
	}{
		{"another input", strings.Replace(old, "{a.n}", "{a.m}", 1), false, 5, "", []string{}, 0, "/a:1/1:1 /b:1/1:1 /c:1/1:1"},
		{"a value the answer has not", strings.Replace(old, "{a.n}", "{a.k}", 1), false, 5, "", []string{"own.a b a.k"}, 0, ""},
		{"a step before that never ran", step("a", "catalog do", "", "n") + step("n", "catalog do", "", "b") + step("b", "catalog do", "{n.n}", "c") + step("c", "catalog do", "{a.n}", ""), false, 5, "", []string{"own.a b n.n"}, 0, ""},
		{"the step before does something else", strings.Replace(old, "command: catalog do\n    next: b", "command: catalog list\n    next: b", 1), false, 5, "", []string{"own.a b a.n"}, 0, ""},
		{"a parameter is gone", old, false, nil, "", []string{"own.a c setting.n"}, 0, ""},
		{"the step is gone", step("a", "catalog do", "", "c") + step("c", "catalog do", "", ""), false, 5, "no-step", nil, 0, ""},
		{"the step is of another kind", step("a", "catalog do", "", "b") + "  - id: b\n    kind: wait\n    for: 1h\n    next: c\n" + step("c", "catalog do", "", ""), false, 5, "no-step", nil, 0, ""},
		{"nothing of it changed, and nobody knows", old, true, 5, "", []string{}, 0, "/a:1/1:1 /b:1/1:1 /c:1/1:1"},
		{"its input is another, and nobody knows", strings.Replace(old, "{a.n}", "{a.m}", 1), true, 5, "", []string{}, 1, "/a:1/1:1 /b:1/1:2 /c:1/1:1"},
		{"a parameter of another step is another", old, true, 7, "", []string{}, 0, "/a:1/1:1 /b:1/1:1 /c:1/1:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			var good atomic.Bool
			b.svc.say = func(x Calling) Outcome {
				if x.Step == "b:1" && !good.Load() && !c.lost {
					return Outcome{Kind: Refused, Code: "not-now"}
				}
				return Outcome{Kind: Answered, Answer: `{"n":1,"m":2}`}
			}
			b.svc.lost = func(x Calling, _ int) bool { return c.lost && !good.Load() && x.Step == "b:1" }
			b.start(b.st, nil)
			a := approved(t, b.st, "own.a", flowText(old))
			a.Settings = b.settings()
			id := begin(t, b.st, a)
			b.comes(id, map[bool]string{true: "failed no-answer", false: "failed refused"}[c.lost])
			good.Store(true)
			now := newer(t, b.st, a, flowText(c.code))
			from := AgainFrom{Run: id, Now: func(ctx context.Context, name string) (*Target, error) {
				return Standing(ctx, b.st, func(_ M, _ string) map[string]any {
					s := M{"list": b.list}
					if c.n != nil {
						s["n"] = c.n
					}
					return s
				}, name)
			}}
			p, err := PlanAgain(context.Background(), b.st, from)
			if c.no != "" {
				b.refuses(c.no, err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b.misses(p, c.missing...)
			if p.Version != 2 || p.Approval != now.Approval || len(p.Repeated) != c.repeated {
				t.Errorf("version %d, repeats %+v", p.Version, p.Repeated)
			}
			// Its own version misses nothing, and is still approved.
			if own := b.planned(id, "", false); own.Version != 1 || own.Missing != nil || own.Told == p.Told {
				t.Errorf("by its own: %+v", own)
			}
			next, err := b.presses(p)
			if err != nil {
				t.Fatal(err)
			}
			if c.did != "" {
				b.comes(next, "done")
				b.did(c.did)
			}
			row, code, _, err := b.st.AutomationRun(context.Background(), next)
			if err != nil || row.Version != 2 || row.Approval != now.Approval || code != flowText(c.code) {
				t.Errorf("%+v: %v", row, err)
			}
		})
	}
}

// What may stand between the look and the press.
func TestAgainMayNotBegin(t *testing.T) {
	b := newLab(t)
	b.svc.say = func(Calling) Outcome { return Outcome{Kind: Refused, Code: "not-now"} }
	l := b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(oneAction))
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	b.comes(id, "failed refused")
	l.stop()
	own, now := b.planned(id, "", false), b.planned(id, "", true)
	none := func(what, code string, p *RunAgain) {
		t.Helper()
		_, err := b.presses(p)
		b.refuses(code, err)
		var n int
		if scan(t, b.st, &n, `SELECT count(*) FROM automation_runs`); n != 1 {
			t.Errorf("%s: %d runs", what, n)
		}
	}
	pauses(t, b.st, "own.a")
	none("paused", "paused", own)
	exec(t, b.st, `DELETE FROM automation_pauses`)
	newer(t, b.st, a, flowText(oneAction+"    limit: 1h\n"))
	none("another version is approved", notApproved, now)
	exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE id = $1`, a.Approval)
	none("the approval is withdrawn", notApproved, own)
	exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = NULL WHERE id = $1`, a.Approval)
	exec(t, b.st, `UPDATE automations SET removed_at = clock_timestamp()`)
	none("removed", "removed", own)
	exec(t, b.st, `UPDATE automations SET removed_at = NULL`)
	exec(t, b.st, `UPDATE automation_runs SET swept = true WHERE id = $1`, id)
	if _, err := b.presses(own); err == nil {
		t.Error("the log is cleared away, and it goes on")
	}
}

// A step waits for the end of what it began, and its limit came: the run again
// waits once more, as long as a step does, and begins nothing.
func TestAgainWaitsOnceMore(t *testing.T) {
	b := newLab(t)
	var over atomic.Bool
	b.svc.look = func(Calling, int) (Outcome, bool) {
		if over.Load() {
			return Outcome{Kind: Answered, Answer: `{"n":1,"state":"done"}`}, false
		}
		return Outcome{Kind: Answered, Answer: `{"state":"running"}`}, true
	}
	l := b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: action\n    command: catalog list\n    until-done: true\n    limit: 1h\n    next: c\n  - id: c\n    kind: action\n    command: catalog do\n    with:\n      x: \"{a.n}\"\n"))
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	b.comes(id, "failed no-answer")
	b.later(156 * time.Hour) // past the 6 days
	p := b.planned(id, "", false)
	if len(p.Repeated) != 0 || p.Path != "a:1" {
		t.Errorf("%+v", p)
	}
	one := b.again(id, "", false)
	b.is("it is waited for", `SELECT waits_for = 'action' FROM automation_runs WHERE id = $1`, one)
	// Another run waits not quite so long: its end says that this hour but a minute
	// is over for the loop too. The look at what goes on came after that.
	mark := begin(t, b.st, approved(t, b.st, "own.mark", flowText("  - id: a\n    kind: wait\n    for: 58m\n")))
	b.is("the other waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, mark)
	b.later(59 * time.Minute)
	b.is("the other ended", `SELECT state = 'done' FROM automation_runs WHERE id = $1`, mark)
	b.looked(l)
	var goesOn bool
	if scan(t, b.st, &goesOn, `SELECT ended_at IS NULL FROM automation_runs WHERE id = $1`, one); !goesOn {
		t.Errorf("it waited less than an hour:\n%s", b.log(one))
	}
	b.comes(one, "failed no-answer")
	over.Store(true)
	b.comes(b.again(one, "", false), "done")
	b.did("/a:1/1:1 /c:1/1:1")

	// A week after its end no run is run again.
	over.Store(false)
	id = begin(t, b.st, a)
	b.comes(id, "failed no-answer")
	b.later(mostAgain - time.Minute)
	b.planned(id, "", false)
	b.later(2 * time.Minute)
	_, err := b.plans(id, "", false)
	b.refuses("log-gone", err)
}

// The rows of a run again: what was done before stands as kept, with its times
// and keys, and what goes on is a row as any.
func TestAgainOnItsPage(t *testing.T) {
	b := newLab(t)
	var good atomic.Bool
	b.svc.lost = func(c Calling, _ int) bool { return c.Step == "b:1" && !good.Load() }
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(threeActions))
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	b.comes(id, "failed no-answer")
	b.later(time.Hour)
	good.Store(true)
	next := b.again(id, "", false)
	b.comes(next, "done")
	was, rows := b.rowsOf(id), b.rowsOf(next)
	line := func(r Row) string { return fmt.Sprintf("%s %s kept %v key %s", r.Path, r.State, r.Kept, r.Key) }
	got := []string{}
	for _, r := range rows {
		got = append(got, line(r))
	}
	// Newest first, a's plan is not kept.
	want := []string{"c:1 done kept false key " + next + "/c:1/1", "b:1 done kept true key " + id + "/b:1/1", "a:1 kept kept true key " + id + "/a:1/1"}
	got = slices.DeleteFunc(got, func(s string) bool { return strings.HasSuffix(s, " key ") })
	if !slices.Equal(got, want) {
		t.Errorf("the rows are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	of := func(rows []Row, path string) Row {
		for _, r := range rows {
			if r.Path == path && r.Key != "" {
				return r
			}
		}
		t.Errorf("no row %s", path)
		return Row{}
	}
	if one, two := of(was, "a:1"), of(rows, "a:1"); !one.Ended.Equal(*two.Ended) || two.Answer == nil || two.Exit != one.Exit {
		t.Errorf("a was %+v and is kept as %+v", one, two)
	}
}
