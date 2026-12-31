package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A run that a failure starts (R.C50).

// byFailure is an automation that starts by the failures of those it names, or of
// any; it calls a command with what it is given.
func byFailure(of ...string) string {
	list := ""
	if len(of) > 0 {
		list = "    of: [" + strings.Join(of, ", ") + "]\n"
	}
	return "flow: 1\ntitle: sample\nruns:\n  at-once: 20\n\nstarts:\n  - id: fell\n    kind: failed\n" + list +
		"    next: a\n\nsteps:\n  - id: a\n    kind: action\n    command: catalog do\n    with:\n      is: \"{start.automation} {start.reason} {start.step}\"\n"
}

// fails has every call of those automations refused.
func (b *lab) fails(names ...string) {
	b.svc.say = func(c Calling) Outcome {
		for _, name := range names {
			if c.Automation == name {
				return Outcome{Kind: Refused, Code: "not-now"}
			}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
}

// begunBy are the runs of an automation, each with what it was given of the
// failed run, or where it was passed the limit.
func (b *lab) begunBy(name string) (n, limited int) {
	b.t.Helper()
	scan(b.t, b.st, &n, `SELECT count(*) FROM automation_runs WHERE automation = $1 AND NOT limited`, name)
	scan(b.t, b.st, &limited, `SELECT count(*) FROM automation_runs WHERE automation = $1 AND limited`, name)
	return n, limited
}

// settled waits until each failure was given to the automation, and every run
// ended.
func (b *lab) settled(name string, given int) {
	b.t.Helper()
	b.is(name+" is given the failures", `SELECT count(*) = $2 FROM automation_failed_starts WHERE automation = $1`, name, given)
	b.is("all ended", `SELECT count(*) = 0 FROM automation_runs WHERE ended_at IS NULL`)
}

func TestAFailureStartsOneRun(t *testing.T) {
	b := newLab(t)
	b.fails("own.fails")
	fails := approved(t, b.st, "own.fails", flowText(oneAction))
	fine := approved(t, b.st, "own.fine", flowText(oneAction))
	waits := approved(t, b.st, "own.waits", flowText("  - id: a\n    kind: wait\n    for: 1d\n"))
	other := approved(t, b.st, "own.other", flowText("  - id: a\n    kind: end\n    outcome: failed\n    reason: no-room\n"))
	// Before the approval: none.
	one := b.start(b.st, nil)
	if got := b.ends(begin(t, b.st, fails)); got != "failed refused" {
		t.Fatal(got)
	}
	approved(t, b.st, "own.some", byFailure("own.fails", "own.never"))
	approved(t, b.st, "own.every", byFailure())
	two := b.start(labStore(t, ""), nil)
	id := begin(t, b.st, fails)
	b.ends(id)
	b.ends(begin(t, b.st, fine))
	stopped := begin(t, b.st, waits)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, stopped)
	if _, err := b.st.StopRun(context.Background(), stopped, "first"); err != nil {
		t.Fatal(err)
	}
	b.ends(stopped)
	b.ends(begin(t, b.st, other))
	b.settled("own.every", 2)
	b.settled("own.some", 1)
	one.stop()
	two.stop()
	b.looked(b.start(b.st, nil)) // and once more, after a restart
	for name, want := range map[string]int{"own.some": 1, "own.every": 2} {
		if n, limited := b.begunBy(name); n != want || limited != 0 {
			t.Errorf("%s: %d runs, %d past the limit, want %d", name, n, limited, want)
		}
	}
	var run string
	scan(t, b.st, &run, `SELECT id FROM automation_runs WHERE automation = 'own.some'`)
	r := held(t, b.st, run)
	var given string
	scan(t, b.st, &given, `SELECT body FROM automation_run_texts WHERE run = $1 AND part = 'input'`, run)
	var is map[string]string
	if err := json.Unmarshal([]byte(given), &is); err != nil {
		t.Fatal(err)
	}
	ended := is["ended"]
	delete(is, "ended")
	if fmt.Sprint(is) != fmt.Sprintf("map[automation:own.fails reason:refused run:%s step:a]", id) {
		t.Errorf("it is given %s", given)
	}
	if _, err := time.Parse(time.RFC3339, ended); err != nil {
		t.Error(err)
	}
	row, _, _, _ := b.st.AutomationRun(context.Background(), run)
	if row.StartedBy != "" || row.Start != "fell" || !row.ByFailure || row.OuterRun != "" {
		t.Errorf("%+v", row)
	}
	if log := b.log(run); !strings.Contains(log, `given={"is":"own.fails refused a"}`) || r.State.Ended != "done" {
		t.Errorf("%s", log)
	}
}

// No failure calls itself: neither a run a failure began nor one inside it starts
// any. A run inside another does, also where the outer one goes on from it.
func TestNoFailureOfAFailure(t *testing.T) {
	b := newLab(t)
	b.fails("own.fails", "own.first", "own.second", "own.within")
	l := b.start(b.st, nil)
	fails := approved(t, b.st, "own.fails", flowText(oneAction))
	approved(t, b.st, "own.within", innerText("", oneAction))
	approved(t, b.st, "own.first", byFailure())
	approved(t, b.st, "own.second", byFailure())
	approved(t, b.st, "own.third", strings.Replace(byFailure(), "kind: action\n    command: catalog do\n    with:\n      is: \"{start.automation} {start.reason} {start.step}\"\n", "kind: flow\n    flow: own.within\n", 1))
	b.ends(begin(t, b.st, fails))
	for _, name := range []string{"own.first", "own.second", "own.third"} {
		b.settled(name, 1)
	}
	b.looked(l)
	var runs, by int
	scan(t, b.st, &runs, `SELECT count(*) FROM automation_runs`)
	if scan(t, b.st, &by, `SELECT count(*) FROM automation_runs WHERE by_failure AND state = 'failed'`); runs != 5 || by != 4 {
		t.Errorf("%d runs, %d of them by the failure: %s", runs, by, b.log(""))
	}

	outer := approved(t, b.st, "own.outer", flowText(runsStep("a", "own.within", "failed: b")+"  - id: b\n    kind: tell\n    show:\n      x: y\n"))
	if got := b.ends(begin(t, b.st, outer)); got != "done" {
		t.Fatal(got)
	}
	b.settled("own.first", 2)
	b.settled("own.second", 2)
}

// In a pause none starts, and what failed in it starts none after; nor does what
// failed while the runner was off.
func TestFailuresInAPause(t *testing.T) {
	b := newLab(t)
	b.fails("own.fails")
	one := b.start(b.st, nil)
	fails := approved(t, b.st, "own.fails", flowText(oneAction))
	approved(t, b.st, "own.some", byFailure())
	pauses(t, b.st, "own.some")
	b.ends(begin(t, b.st, fails))
	b.later(time.Minute)
	exec(t, b.st, `DELETE FROM automation_pauses`)
	b.ends(begin(t, b.st, fails))
	b.settled("own.some", 1)
	one.stop()

	id := begin(t, b.st, fails)
	b.later(time.Minute)
	if _, err := EndAll(context.Background(), b.st, "switched-off"); err != nil {
		t.Fatal(err)
	}
	exec(t, b.st, `UPDATE automation_runs SET state = 'failed', reason = 'refused' WHERE id = $1`, id)
	b.later(time.Minute)
	l := b.start(b.st, nil)
	b.is("it is on", `SELECT NOT off FROM automation_fact_switch`)
	b.ends(begin(t, b.st, fails))
	b.settled("own.some", 2)
	b.looked(l)
	if n, _ := b.begunBy("own.some"); n != 2 {
		t.Errorf("%d runs", n)
	}
}

// Where as many runs of it wait as may, a failure waits for room, and is given
// once there is some.
func TestAFailureWaitsForRoom(t *testing.T) {
	b := newLab(t)
	b.fails("own.fails")
	fails := approved(t, b.st, "own.fails", flowText(oneAction))
	b.full(approved(t, b.st, "own.some", byFailure()))
	l := b.start(b.st, nil)
	b.ends(begin(t, b.st, fails))
	b.looked(l)
	var given, runs int
	scan(t, b.st, &given, `SELECT count(*) FROM automation_failed_starts`)
	if scan(t, b.st, &runs, `SELECT count(*) FROM automation_runs WHERE automation = 'own.some' AND id NOT LIKE 'full%'`); given != 0 || runs != 0 {
		t.Errorf("%d failures are given, %d runs begun", given, runs)
	}
	b.room()
	b.settled("own.some", 1)
	if n, limited := b.begunBy("own.some"); n != 1 || limited != 0 {
		t.Errorf("%d runs, %d past the limit", n, limited)
	}
}

// A hundred in a day begin a run each, one more is written as past the limit, and
// the others not at all.
func TestAHundredFailuresADay(t *testing.T) {
	b := newLab(t)
	b.fails("own.fails")
	fails := approved(t, b.st, "own.fails", flowText(oneAction, "runs:\n  at-once: 20\n"))
	approved(t, b.st, "own.some", byFailure())
	b.start(b.st, nil)
	b.start(labStore(t, ""), nil)
	many := func(n int) {
		for range n {
			begin(t, b.st, fails)
		}
	}
	many(110)
	b.settled("own.some", 110)
	if n, limited := b.begunBy("own.some"); n != 100 || limited != 1 {
		t.Errorf("%d runs, %d past the limit", n, limited)
	}
	var reason string
	if scan(t, b.st, &reason, `SELECT state || ' ' || reason FROM automation_runs WHERE limited`); reason != "failed over-limit" {
		t.Error(reason)
	}
	b.later(25 * time.Hour)
	many(1)
	b.settled("own.some", 111)
	if n, limited := b.begunBy("own.some"); n != 101 || limited != 1 {
		t.Errorf("a day after: %d runs, %d past the limit", n, limited)
	}
}

// While a scan runs the automation is approved again, withdrawn, paused, or gone
// from, in two portal-apis: each failure starts one run or none, never two.
func TestAnApprovalWhileTheFailuresAreDealt(t *testing.T) {
	for _, point := range []string{"deal", "failure", "dealt"} {
		for name, meanwhile := range map[string]string{
			"approved again": `WITH gone AS (UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = 'own.some' AND withdrawn_at IS NULL RETURNING number, declared, declared_hash)
				SELECT 1 FROM gone`,
			// The version that is approved now starts by no failure.
			"another version": `UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = 'own.some'`,
			"withdrawn":       `UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = 'own.some'`,
			"paused":          `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.some', 'admin', clock_timestamp())`,
		} {
			t.Run(point+" "+name, func(t *testing.T) {
				b := newLab(t)
				b.fails("own.fails")
				fails := approved(t, b.st, "own.fails", flowText(oneAction, "runs:\n  at-once: 20\n"))
				some := approved(t, b.st, "own.some", byFailure())
				var once sync.Once
				done := make(chan bool)
				began := make(chan bool, 1)
				change := func() {
					began <- true
					defer close(done)
					ctx := context.Background()
					if err := b.st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
						// It waits for the automation's row, as each change does.
						if _, err := tx.Get("own.some"); err != nil {
							return err
						}
						return nil
					}); err != nil {
						t.Error(err)
					}
					if _, err := b.st.Pool().Exec(ctx, meanwhile); err != nil {
						t.Error(err)
					}
					number := map[string]int{"approved again": 1, "another version": 2}[name]
					if number > 0 {
						if err := b.st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
							if _, err := tx.AddVersion(store.AutomationVersion{Name: "own.some", Code: flowText(oneAction), Hash: "i", CreatedAt: rigTime}); err != nil {
								return err
							}
							return tx.Approve(store.AutomationApproval{Name: "own.some", Number: number, Declared: some.Declared, DeclaredHash: "d", By: "first", At: rigTime})
						}); err != nil {
							t.Error(err)
						}
					}
				}
				at := func(p string) error {
					var dealt bool
					if p != point {
						return nil
					}
					if err := b.st.Pool().QueryRow(context.Background(), `SELECT count(*) > 0 FROM automation_runs WHERE state = 'failed'`).Scan(&dealt); err != nil || !dealt {
						return err
					}
					once.Do(func() {
						go change()
						<-began
						if point != "failure" {
							<-done // no row is held here
						}
					})
					return nil
				}
				loops := []running{b.start(b.st, at), b.start(labStore(t, ""), at)}
				for range 5 {
					begin(t, b.st, fails)
				}
				b.is("they failed", `SELECT count(*) = 5 FROM automation_runs WHERE automation = 'own.fails' AND state = 'failed'`)
				<-done
				for _, l := range loops {
					b.looked(l)
				}
				var twice, runs, given int
				scan(t, b.st, &twice, `SELECT count(*) FROM (SELECT body::json->>'run' FROM automation_run_texts JOIN automation_runs r ON r.id = run
					WHERE part = 'input' AND automation = 'own.some' GROUP BY 1 HAVING count(*) > 1) x`)
				scan(t, b.st, &runs, `SELECT count(*) FROM automation_runs WHERE automation = 'own.some'`)
				scan(t, b.st, &given, `SELECT count(*) FROM automation_failed_starts WHERE started <> ''`)
				if twice != 0 || runs != given || runs > 5 {
					t.Errorf("%d failures twice, %d runs for %d failures", twice, runs, given)
				}
				var other int
				if scan(t, b.st, &other, `SELECT count(*) FROM automation_runs WHERE automation = 'own.some' AND version = 2`); other != 0 {
					t.Errorf("%d runs of a version that starts by no failure", other)
				}
			})
		}
	}
}

// A failure that comes after another version was approved, and to a scan that read
// the approval before: it begins nothing by the one that is gone.
func TestAFailureAfterAnotherApproval(t *testing.T) {
	b := newLab(t)
	fails, some := approved(t, b.st, "own.fails", flowText(oneAction)), approved(t, b.st, "own.some", byFailure())
	was := store.StandingVersion{Name: "own.some", Number: 1, Approval: some.Approval}
	read := &approval{declared: some.Declared, def: some.Def, failures: failedStarts(some.Def)}
	exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = 'own.some'`)
	if err := b.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		if _, err := tx.AddVersion(store.AutomationVersion{Name: "own.some", Code: flowText(oneAction), Hash: "i", CreatedAt: rigTime}); err != nil {
			return err
		}
		return tx.Approve(store.AutomationApproval{Name: "own.some", Number: 2, Declared: some.Declared, DeclaredHash: "d", By: "first", At: rigTime})
	}); err != nil {
		t.Fatal(err)
	}
	begin(t, b.st, fails)
	exec(t, b.st, `UPDATE automation_runs SET state = 'failed', reason = 'refused', waits_for = '', asked_at = NULL, ended_at = clock_timestamp()`)
	l := New(Config{Store: b.st, Gate: NewGate(), Zone: time.UTC, Settings: func(flow.Definition, string) map[string]any { return nil }})
	_, err := l.failuresOf(was, read, func(string, flow.Definition) []string { return nil })
	if !errors.Is(err, errAgain) {
		t.Errorf("%v", err)
	}
	if n, limited := b.begunBy("own.some"); n+limited != 0 {
		t.Errorf("%d runs, %d past the limit", n, limited)
	}
}

// One that can't be given is tried three times, and holds up no other.
func TestAFailureThatCannotBeGiven(t *testing.T) {
	b := newLab(t)
	b.fails("own.fails")
	fails := approved(t, b.st, "own.fails", flowText(oneAction, "runs:\n  at-once: 20\n"))
	approved(t, b.st, "own.some", byFailure())
	var tries atomic.Int64
	first := begin(t, b.st, fails)
	b.start(b.st, func(p string) error {
		if p == "failure" {
			var given bool
			// The oldest is given first.
			if err := b.st.Pool().QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM automation_failed_starts WHERE run = $1)`, first).Scan(&given); err != nil {
				return err
			}
			if !given && tries.Add(1) <= 3 {
				return errors.New("a fault")
			}
		}
		return nil
	})
	b.ends(first)
	b.settled("own.some", 1)
	b.ends(begin(t, b.st, fails))
	b.settled("own.some", 2)
	if n, _ := b.begunBy("own.some"); n != 1 || tries.Load() != 3 {
		t.Errorf("%d runs, after %d tries", n, tries.Load())
	}
}

// One whose own work is under way when the portal-api is gone: the change is
// there whole, or not at all.
func TestAFailureOverARestart(t *testing.T) {
	for _, point := range []string{"deal", "failure", "dealt"} {
		t.Run(point, func(t *testing.T) {
			b := newLab(t)
			b.fails("own.fails")
			fails := approved(t, b.st, "own.fails", flowText(oneAction))
			approved(t, b.st, "own.some", byFailure())
			var broke atomic.Bool
			one := b.start(b.st, func(p string) error {
				if p == point {
					var failed bool
					if err := b.st.Pool().QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE state = 'failed')`).Scan(&failed); err == nil && failed {
						broke.Store(true)
					}
				}
				if broke.Load() {
					return away{errors.New("the connection broke")}
				}
				return nil
			})
			// From then on it is looked at for a failure alone.
			b.is("it has its place", `SELECT EXISTS (SELECT 1 FROM automation_fact_places WHERE name = 'own.some')`)
			id := begin(t, b.st, fails)
			b.is("it failed", `SELECT state = 'failed' FROM automation_runs WHERE id = $1`, id)
			for began := time.Now(); !broke.Load(); time.Sleep(time.Millisecond) {
				if time.Since(began) > 30*time.Second {
					t.Fatal("it never came to that point")
				}
			}
			one.stop()
			b.later(2 * time.Minute)
			b.start(b.st, nil)
			b.settled("own.some", 1)
			if n, _ := b.begunBy("own.some"); n != 1 {
				t.Errorf("%d runs", n)
			}
		})
	}
}
