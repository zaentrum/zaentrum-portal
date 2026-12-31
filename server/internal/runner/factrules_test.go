package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The rules of the facts one by one: what a pause, a failure, a limit and a
// restart leave a fact to do.

func (b *lab) pauseBy(name, kind, by string) {
	b.t.Helper()
	exec(b.t, b.st, `INSERT INTO automation_pauses (name, by_kind, by_name, paused_at) VALUES ($1, $2, $3, clock_timestamp())`, name, kind, by)
}

func (b *lab) resumeBy(name, kind string) {
	b.t.Helper()
	exec(b.t, b.st, `DELETE FROM automation_pauses WHERE name = $1 AND by_kind = $2`, name, kind)
}

// full has as many runs of an automation wait as may; room has them gone.
func (b *lab) full(a Asked) {
	b.t.Helper()
	exec(b.t, b.st, `INSERT INTO automation_run_flows (sum, code, declared) VALUES ('full', '', '') ON CONFLICT DO NOTHING`)
	exec(b.t, b.st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, waits_for)
		SELECT 'full' || n, $1, 1, $2, 'full', 0, 'any', clock_timestamp(), 1, 'waiting', 'place' FROM generate_series(1, $3) n`,
		a.Automation, a.Approval, mostNotBegun)
}

func (b *lab) room() {
	b.t.Helper()
	exec(b.t, b.st, `DELETE FROM automation_runs WHERE id LIKE 'full%'`)
}

const isHeld = `SELECT held FROM automation_fact_places WHERE name = 'own.a'`

// What came before a pause is for the automation once it goes on, also where
// the runner looked while it was paused; what came in the pause is not.
func TestAPauseTakesNothingThatCameBeforeIt(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	b.full(a)
	b.start(b.st, nil)
	before := []store.Fact{fact(added, "item:1", "", `{"title":"x"}`), fact(added, "item:2", "", `{"title":"x"}`)}
	b.publish(before...)
	b.is("it stands held", isHeld)
	b.later(time.Minute)
	b.pauseBy("own.a", "admin", "first")
	b.publish(fact(added, "item:3", "", `{"title":"in the pause"}`))
	// Another automation is given the same facts: the runner has looked.
	approved(t, b.st, "own.b", byFacts(onFact("any", added)))
	last := fact(added, "item:4", "", `{"title":"in the pause too"}`)
	b.publish(last)
	b.runsAre("own.b", last.Event+" done")
	b.room()
	b.later(time.Minute)
	b.resumeBy("own.a", "admin")
	after := fact(added, "item:5", "", `{"title":"after"}`)
	b.publish(after)
	b.dealt()
	b.runsAre("own.a", doneOf(append(before, after), 0, 1, 2))
}

// The same where the pause came after the loop had read what stands: the change
// sees it, starts nothing and leaves the place where it is.
func TestAPauseTheLoopHasNotReadYet(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	l := b.dealer(context.Background())
	deal := func() {
		t.Helper()
		if _, err := l.deal(); err != nil {
			t.Fatal(err)
		}
	}
	events := func() (out string) {
		t.Helper()
		scan(t, b.st, &out, `SELECT coalesce(string_agg(fact_event, ', ' ORDER BY number), '') FROM automation_runs`)
		return out
	}
	deal()
	before := fact(added, "item:1", "", `{"title":"before"}`)
	b.publish(before)
	b.later(time.Minute)
	b.pauseBy("own.a", "admin", "first")
	b.publish(fact(added, "item:2", "", `{"title":"in the pause"}`))
	deal()
	if got := events(); got != "" {
		t.Errorf("in the pause it started by %s", got)
	}
	b.later(time.Minute)
	b.resumeBy("own.a", "admin")
	deal()
	if got := events(); got != before.Event {
		t.Errorf("after the pause it started by %q, want %q", got, before.Event)
	}
}

// Two pauses, lifted one by one: it is paused until the last one is.
func TestTwoPausesLiftedOneByOne(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	b.pauseBy("own.a", "admin", "first")
	b.pauseBy("own.a", "automation", "own.z")
	b.later(time.Minute)
	b.resumeBy("own.a", "admin")
	b.publish(fact(added, "item:1", "", `{"title":"paused by one still"}`))
	b.later(time.Minute)
	b.resumeBy("own.a", "automation")
	after := fact(added, "item:2", "", `{"title":"after"}`)
	b.publish(after)
	b.start(b.st, nil)
	b.dealt()
	b.runsAre("own.a", after.Event+" done")
}

// A pause from before the database kept the times of pauses gets its own as the
// migration runs, once.
func TestAPauseFromBeforeTheMigration(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	for _, name := range []string{"own.a", "own.b"} {
		approved(t, b.st, name, byFacts(onFact("any", added)))
	}
	before := fact(added, "item:1", "", `{"title":"before the pause"}`)
	b.publish(before)
	b.later(time.Minute)
	b.pauseBy("own.a", "admin", "first")
	b.later(time.Second)
	b.pauseBy("own.a", "automation", "own.b")
	exec(t, b.st, `DELETE FROM automation_fact_gaps`) // as an update finds it
	b.later(time.Minute)
	b.publish(fact(added, "item:2", "", `{"title":"came in the pause"}`))
	happened := fact(added, "item:3", "", `{"title":"happened in the pause"}`)
	scan(t, b.st, &happened.Occurred, `SELECT clock_timestamp()`)
	early := fact(added, "item:4", "", `{"title":"told of in the pause"}`)
	early.Occurred = happened.Occurred.Add(-90 * time.Second)
	b.publish(early)
	for range 2 {
		if err := b.st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatal(err)
		}
	}
	var gaps string
	scan(t, b.st, &gaps, `SELECT string_agg(g.name || ' ' || (g.from_at = (SELECT min(paused_at) FROM automation_pauses)) || ' ' || (g.till_at IS NULL), ', ')
		FROM automation_fact_gaps g`)
	if gaps != "own.a true true" {
		t.Errorf("the times of pauses are %q", gaps)
	}
	b.later(time.Minute)
	exec(t, b.st, `DELETE FROM automation_pauses`)
	after := fact(added, "item:5", "", `{"title":"after"}`)
	b.publish(happened, after)
	b.start(b.st, nil)
	b.dealt()
	b.runsAre("own.a", doneOf([]store.Fact{before, after}, 0, 1))
}

// place is where an automation stands with a fact that fails.
func (b *lab) failures(name string) (failures int) {
	b.t.Helper()
	scan(b.t, b.st, &failures, `SELECT failures FROM automation_fact_places WHERE name = $1`, name)
	return failures
}

// A fact that could not be dealt with is given up after three tries with the
// time of a look between them: neither the many behind it, nor another
// automation's, nor full looks that come one right after another, as runs are
// stopped, make them pass at once.
func TestAFailureWaitsForTheNextFullLook(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	facts := []store.Fact{}
	for n := range factsAtOnce + 50 {
		facts = append(facts, fact(added, fmt.Sprintf("item:%d", n), "", `{"title":"x"}`))
	}
	b.publish(facts...)
	l := b.dealer(context.Background())
	bad, tries := true, 0
	l.at = func(point string) error {
		if point == "fact" {
			tries++
		}
		if point == "fact" && bad {
			return errors.New("a fault of a moment")
		}
		return nil
	}
	deal := func(more bool, failures int, what string) {
		t.Helper()
		if got, err := l.deal(); err != nil || got != more {
			t.Fatalf("%s: more %v, %v", what, got, err)
		}
		if n := b.failures("own.a"); n != failures {
			t.Fatalf("%s: %d failures in a row, want %d", what, n, failures)
		}
	}
	deal(false, 1, "the first look")
	l.between = true
	deal(false, 1, "one that others' facts bring")
	if tries != 1 {
		t.Errorf("others' facts had it tried again: %d tries", tries)
	}
	l.between = false
	for range mostFaults {
		deal(false, 1, "a full look right after another")
	}
	b.later(l.pace.look)
	deal(false, 2, "the next full look")
	deal(false, 2, "and one right after it")
	bad = false
	deal(true, 0, "the fault is over")
	l.between = true
	deal(true, 0, "and it goes on at once")
	if got := b.outcomes("own.a"); strings.Contains(got, "failed") {
		t.Errorf("a fact was given up: %s", got)
	}
}

// The failures in a row are one fact's: those of a fact that grew too old
// meanwhile are not the next one's.
func TestFailuresAreCountedByTheFact(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	l := b.dealer(context.Background())
	bad := true
	l.at = func(point string) error {
		if point == "fact" && bad {
			return errors.New("no")
		}
		return nil
	}
	deal := func() {
		t.Helper()
		if _, err := l.deal(); err != nil {
			t.Fatal(err)
		}
	}
	b.publish(fact(added, "item:1", "", `{"title":"x"}`))
	deal()
	b.later(l.pace.look)
	deal()
	b.later(8 * 24 * time.Hour)
	next := fact(added, "item:2", "", `{"title":"x"}`)
	b.publish(next)
	deal()
	if n := b.failures("own.a"); n != 1 {
		t.Errorf("the next fact has %d failures, want 1", n)
	}
	bad = false
	deal()
	if got := b.outcomes("own.a"); got != next.Event+" waiting" {
		t.Errorf("the runs are %q", got)
	}
}

// While the services are asked what they declare, an automation's row is free.
func TestNoRowIsHeldWhileTheServicesAreRead(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	for _, name := range []string{"own.a", "own.b"} {
		approved(t, b.st, name, byFacts(onFact("any", added)))
	}
	l := b.dealer(ctx)
	reads := 0
	l.Changed = func(context.Context) func(string, flow.Definition) []string {
		reads++
		if _, err := b.st.Pool().Exec(ctx, `SELECT 1 FROM automations FOR UPDATE NOWAIT`); err != nil {
			t.Errorf("an admin's change waits: %v", err)
		}
		return func(string, flow.Definition) []string { return nil }
	}
	// Nothing that starts anything: the services are not asked.
	b.publish(fact(added+".not", "item:1", "", `{"title":"x"}`))
	if _, err := l.deal(); err != nil || reads != 0 {
		t.Errorf("asked %d times for nothing: %v", reads, err)
	}
	one := fact(added, "item:1", "", `{"title":"x"}`)
	b.publish(one)
	if _, err := l.deal(); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Errorf("one look asked the services %d times", reads)
	}
	for _, name := range []string{"own.a", "own.b"} {
		if got := b.outcomes(name); got != one.Event+" waiting" {
			t.Errorf("%s ran %q", name, got)
		}
	}
}

// Commands declared otherwise than when they were approved: its facts start
// nothing, now or later.
func TestAFactStartsNothingOfWhatIsDeclaredOtherwise(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	var other atomic.Bool
	other.Store(true)
	b.changed = func(declared string, _ flow.Definition) []string {
		if declared != sampleDeclared {
			t.Errorf("held against %q", declared)
		}
		if other.Load() {
			return []string{"catalog do"}
		}
		return nil
	}
	b.start(b.st, nil)
	b.publish(fact(added, "item:1", "", `{"title":"x"}`))
	b.dealt()
	other.Store(false)
	after := fact(added, "item:2", "", `{"title":"x"}`)
	b.publish(after)
	b.dealt()
	b.runsAre("own.a", after.Event+" done")
}

// An approval that is carried over keeps the place: what came before it and was
// not looked at yet is for it. After an admin's own it is not.
func TestAnApprovalThatIsCarriedKeepsThePlace(t *testing.T) {
	for _, carried := range []bool{true, false} {
		b := newLab(t)
		approved(t, b.st, "own.a", byFacts(onFact("any", added)))
		came := fact(added, "item:1", "", `{"title":"x"}`)
		b.publish(came)
		b.later(time.Minute)
		if err := b.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
			return tx.Approve(store.AutomationApproval{Name: "own.a", Number: 1, Declared: sampleDeclared, DeclaredHash: "d", By: "first", At: rigTime, Carried: carried})
		}); err != nil {
			t.Fatal(err)
		}
		after := fact(added, "item:2", "", `{"title":"x"}`)
		b.publish(after)
		l := b.start(b.st, nil)
		b.dealt()
		want := []store.Fact{after}
		if carried {
			want = []store.Fact{came, after}
		}
		b.runsAre("own.a", doneOf(append(want, after), []int{0, 1}[:len(want)]...))
		// The next round drops the schema: no loop may still have a lock in it.
		l.stop()
	}
}

// Facts that grow too old while the automation stands held are said to be lost
// where one of them would have started something, whoever comes to them first,
// the runner or the sweep.
func TestOnlyWhatWouldHaveStartedIsLost(t *testing.T) {
	for _, c := range []struct {
		name, kind string
		sweep      bool
		paused     bool
		lost       bool
	}{
		{"looked at, one that meets no start", "episode", false, false, false},
		{"looked at, one that meets a start", "film", false, false, true},
		{"swept, one that meets no start", "episode", true, false, false},
		{"swept, one that meets a start", "film", true, false, true},
		{"swept, one that came in a pause", "film", true, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			a := approved(t, b.st, "own.a", byFacts(onFact("any", added, `kind: "film"`)))
			b.full(a)
			l := b.start(b.st, nil)
			young, old := fact(added, "item:1", "", `{"title":"x","kind":"film"}`), fact(added, "item:2", "", `{"title":"x","kind":"`+c.kind+`"}`)
			first := []store.Fact{old, young}
			if c.sweep || !c.lost {
				first = []store.Fact{young, old} // the one it stands at is before it
			}
			b.publish(first[0])
			if c.paused {
				b.pauseBy("own.a", "admin", "first")
			}
			b.publish(first[1])
			if c.paused {
				b.resumeBy("own.a", "admin")
			}
			b.is("it stands held", isHeld)
			l.stop()
			b.later(8 * 24 * time.Hour)
			exec(t, b.st, `UPDATE automation_facts SET occurred_at = clock_timestamp(), keep_from = clock_timestamp() WHERE event = $1`, young.Event)
			if c.sweep {
				if done := b.keep(90); done.Facts != 1 {
					t.Fatalf("%d facts were swept", done.Facts)
				}
			}
			exec(t, b.st, `UPDATE automation_fact_places SET held = true`)
			b.room()
			b.start(b.st, nil)
			b.is("the young one ran", `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE fact_event = $1 AND state = 'done')`, young.Event)
			b.dealt()
			var failed string
			scan(t, b.st, &failed, `SELECT coalesce(string_agg(reason, ', '), '') FROM automation_runs WHERE state = 'failed'`)
			if want := map[bool]string{true: "over-limit"}[c.lost]; failed != want {
				t.Errorf("said to be lost: %q, want %q", failed, want)
			}
		})
	}
}

// A run that failed for the runner's own fault is not the word that the limit
// was reached, and does not keep it from being said.
func TestTheLimitIsSaidAfterARunThatFailedOtherwise(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	l := b.dealer(context.Background())
	bad := true
	l.at = func(point string) error {
		if point == "fact" && bad {
			return errors.New("no")
		}
		return nil
	}
	deal := func() {
		t.Helper()
		for more := true; more; {
			var err error
			if more, err = l.deal(); err != nil {
				t.Fatal(err)
			}
		}
	}
	b.publish(fact(added, "", "", `{"title":"x"}`))
	for range mostFaults {
		deal()
		b.later(l.pace.look)
	}
	bad = false
	facts := []store.Fact{}
	for range mostOfNeither + 5 {
		facts = append(facts, fact(added, "", "", `{"title":"x"}`))
	}
	b.publish(facts...)
	deal()
	var out string
	scan(t, b.st, &out, `SELECT string_agg(x, ', ') FROM (SELECT reason || ' ' || limited || ' ' || count(*) AS x
		FROM automation_runs WHERE state = 'failed' GROUP BY reason, limited ORDER BY 1) y`)
	if out != "over-limit true 1, runner-stopped false 1" {
		t.Errorf("the runs that failed: %s", out)
	}
}
