package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A step that waits for a fact.

const ready = "catalog.title.ready"

// waitFor is a wait for the fact, with its where, and next behind it.
func waitFor(id, where, next string, more ...string) string {
	s := fmt.Sprintf("  - id: %s\n    kind: wait\n    fact: %s\n", id, ready)
	if where != "" {
		s += "    where:\n      " + where + "\n"
	}
	for _, m := range more {
		s += "    " + m + "\n"
	}
	if next != "" {
		s += "    next: " + next + "\n"
	}
	return s
}

// readyFact is a fact of the awaited name with that n.
func readyFact(n int) store.Fact { return fact(ready, "", "", fmt.Sprintf(`{"n":%d}`, n)) }

// awaits waits until the run waits for a fact at that step.
func (b *lab) awaits(id, step string) {
	b.t.Helper()
	b.is("it waits at "+step, `SELECT waits_for = 'fact' AND step LIKE $2 FROM automation_runs WHERE id = $1`, id, "%"+step+":%")
}

// mets are the events that met the waits of a run, in the order they did.
func (b *lab) mets(id string) string {
	b.t.Helper()
	var out string
	scan(b.t, b.st, &out, `SELECT coalesce(string_agg((entry::json->'fact'->>'eventId'), ' ' ORDER BY number), '')
		FROM automation_run_log WHERE run = $1 AND kind = 'met'`, id)
	return out
}

func TestAWaitIsMet(t *testing.T) {
	b := newLab(t)
	const tell = "  - id: t\n    kind: tell\n    title: came\n    show:\n      n: \"{w.n}\"\n"
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: tell\n    title: begins\n    show:\n      n: x\n    next: w\n"+
		waitFor("w", "n: 1", "v")+waitFor("v", "n: [1, 2]", "t")+tell))
	before := readyFact(1)
	b.publish(before)
	b.later(time.Second)
	b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.awaits(id, "w")
	var until time.Duration
	scan(t, b.st, &until, `SELECT until - began_at FROM automation_runs WHERE id = $1`, id)
	if until < 30*24*time.Hour || until > 30*24*time.Hour+time.Minute {
		t.Errorf("it waits %s", until)
	}
	other, first, second := readyFact(3), readyFact(1), readyFact(1)
	b.publish(other)
	b.publish(first, readyFact(3))
	// The one that met the first wait meets no second.
	b.awaits(id, "v")
	b.publish(second)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s: %s", got, b.log(id))
	}
	if got := b.mets(id); got != first.Event+" "+second.Event {
		t.Errorf("met by %s, want %s and %s (not %s)", got, first.Event, second.Event, before.Event)
	}
	held(t, b.st, id)
}

// A wait that begins beside one that has waited longer is met by a fact that
// came before either saw it last: it reads from its own time.
func TestANewWaitReadsFromItsOwnTime(t *testing.T) {
	b := newLab(t)
	branches := "  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: o\n        steps:\n" +
		deeper(waitFor("o", "n: 9", "")) + "      - name: two\n        first: w\n        steps:\n" +
		deeper(waitFor("w", "n: 2", "v")+waitFor("v", "n: 3", ""))
	a := approved(t, b.st, "own.a", flowText(branches))
	b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.is("both wait", `SELECT count(*) = 2 FROM automation_run_log WHERE run = $1 AND kind = 'await'`, id)
	later, sooner := readyFact(3), readyFact(2)
	b.publish(later, sooner)
	b.is("two is met", `SELECT count(*) = 2 FROM automation_run_log WHERE run = $1 AND kind = 'met'`, id)
	last := readyFact(9)
	b.publish(last)
	if got := b.ends(id); got != "done" || b.mets(id) != sooner.Event+" "+later.Event+" "+last.Event {
		t.Errorf("%s by %q: %s", got, b.mets(id), b.log(id))
	}
}

func TestAWaitAndAStartingFact(t *testing.T) {
	b := newLab(t)
	code := "flow: 1\ntitle: x\n\nstarts:\n  - id: go\n    kind: fact\n    fact: " + ready + "\n    next: w\n\nsteps:\n" +
		waitFor("w", "n: \"{start.n}\"", "")
	approved(t, b.st, "own.a", code)
	b.start(b.st, nil)
	first, second := readyFact(4), readyFact(4)
	b.publish(first)
	var id string
	b.is("it began", `SELECT count(*) = 1 FROM automation_runs`)
	scan(t, b.st, &id, `SELECT id FROM automation_runs`)
	b.awaits(id, "w")
	b.publish(readyFact(5), second)
	b.is("it ended", `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
	if got := b.mets(id); got != second.Event {
		t.Errorf("met by %s, want %s, not the one that began it, %s", got, second.Event, first.Event)
	}
}

func TestAWaitIsLateAndAValueMissing(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", "", "limit: 1h", "late: l")+
		"  - id: l\n    kind: tell\n    title: late\n    show:\n      n: x\n"))
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.awaits(id, "a")
	l.stop()
	// Before the deadline, looked at after it.
	met := readyFact(1)
	b.publish(met)
	b.later(2 * time.Hour)
	l = b.start(b.st, nil)
	if got := b.ends(id); got != "done" || b.mets(id) != met.Event {
		t.Fatalf("%s by %q: %s", got, b.mets(id), b.log(id))
	}
	// After the deadline.
	id = begin(t, b.st, a)
	b.awaits(id, "a")
	l.stop()
	b.later(2 * time.Hour)
	b.publish(readyFact(1))
	b.start(b.st, nil)
	if got := b.ends(id); got != "done" || b.mets(id) != "" {
		t.Fatalf("%s by %q: %s", got, b.mets(id), b.log(id))
	}
	if log := b.log(id); !strings.Contains(log, "late no-answer l") {
		t.Errorf("the log is\n%s", log)
	}

	// A value of where that isn't there fails before it waits.
	missing := approved(t, b.st, "own.b", flowText(waitFor("a", "n: \"{setting.none}\"", "")))
	id = begin(t, b.st, missing)
	if got := b.ends(id); got != "failed value-missing" {
		t.Errorf("%s: %s", got, b.log(id))
	}
}

func TestWaitsInItemsAndBranches(t *testing.T) {
	b := newLab(t)
	each := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 20\n    first: w\n    gives: \"{w.n}\"\n    steps:\n" +
		indent(waitFor("w", "n: \"{item}\"", ""))
	a := approved(t, b.st, "own.a", flowText(each))
	list := []any{}
	for n := range 50 {
		list = append(list, float64(n))
	}
	a.Input = M{"list": list}
	b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.is("all wait", `SELECT count(*) = 20 FROM automation_run_log WHERE run = $1 AND kind = 'await'`, id)
	facts := []store.Fact{}
	for n := 49; n >= 0; n-- {
		facts = append(facts, readyFact(n))
	}
	b.publish(facts...)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s: %s", got, b.log(id))
	}
	var n int
	if scan(t, b.st, &n, `SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'met'`, id); n != 50 {
		t.Errorf("%d waits were met", n)
	}
	held(t, b.st, id)

	branches := "  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: w\n        steps:\n" +
		deeper(waitFor("w", "n: 1", "")) + "      - name: two\n        first: v\n        steps:\n" + deeper(waitFor("v", "n: 1", ""))
	a = approved(t, b.st, "own.b", flowText(branches))
	id = begin(t, b.st, a)
	b.is("both wait", `SELECT count(*) = 2 FROM automation_run_log WHERE run = $1 AND kind = 'await'`, id)
	one := readyFact(1)
	b.publish(one)
	if got := b.ends(id); got != "done" || b.mets(id) != one.Event+" "+one.Event {
		t.Errorf("%s by %q: each line is met by its own: %s", got, b.mets(id), b.log(id))
	}
}

func TestAPauseKeepsWhatCame(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	a := approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", "")))
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.awaits(id, "a")
	exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, by_name, paused_at) VALUES ('own.a', 'admin', 'first', clock_timestamp())`)
	l.Heed()
	b.is("it pauses", `SELECT state = 'paused' FROM automation_runs WHERE id = $1`, id)
	during := readyFact(1)
	b.publish(during)
	var last int
	scan(t, b.st, &last, `SELECT last_entry FROM automation_runs WHERE id = $1`, id)
	if _, err := b.st.LastFacts(ctx, []string{ready}); err != nil {
		t.Fatal(err)
	}
	exec(t, b.st, `DELETE FROM automation_pauses WHERE name = 'own.a'`)
	l.Heed()
	if got := b.ends(id); got != "done" || b.mets(id) != during.Event {
		t.Errorf("%s by %q: %s", got, b.mets(id), b.log(id))
	}
}

// An older portal-api, which sets no zaentrum.runner, counts no fault against a
// run that may wait for a fact, and can't end it as one it failed on.
func TestWhatAnOlderInstanceCannotDo(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", ""))))
	faults := func() (n int) {
		scan(t, b.st, &n, `SELECT faults FROM automation_runs WHERE id = $1`, id)
		return n
	}
	// As it lets go of a run it failed on: the hold stays until it runs out, or
	// it would take the run again at once.
	exec(t, b.st, `UPDATE automation_runs SET held_at = NULL, held_by = '', faults = faults + 1 WHERE id = $1`, id)
	var held bool
	scan(t, b.st, &held, `SELECT held_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
	if n := faults(); n != 0 || !held {
		t.Errorf("an older one counted %d faults, and holds it still: %v", n, held)
	}
	const end = `INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		VALUES ($1, 100, clock_timestamp(), 'end', 0, '{"state":"failed","reason":"runner-stopped"}')`
	if _, err := b.st.Pool().Exec(ctx, end, id); err == nil {
		t.Error("an older one ended it as one it failed on")
	}
	// Its switch ends it as before.
	tx, err := b.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, strings.Replace(end, `"runner-stopped"`, `"switched-off"`, 1), id); err != nil {
		t.Error(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.st.LetRunsGo(ctx, []store.HeldRun{{ID: id}}, true); err != nil {
		t.Fatal(err)
	}
	if n := faults(); n != 1 {
		t.Errorf("this one counted %d faults, want 1", n)
	}
	// A run that waits for nothing outside is counted as before.
	other := begin(t, b.st, approved(t, b.st, "own.b", flowText("  - id: a\n    kind: tell\n    title: x\n    show:\n      n: x\n")))
	exec(t, b.st, `UPDATE automation_runs SET faults = faults + 1 WHERE id = $1`, other)
	var n int
	if scan(t, b.st, &n, `SELECT faults FROM automation_runs WHERE id = $1`, other); n != 1 {
		t.Errorf("a run of no wait counted %d faults", n)
	}
}

func indent(steps string) string { return indented(steps, "    ") }
func deeper(steps string) string { return indented(steps, "        ") }

func indented(steps, by string) string {
	lines := strings.SplitAfter(steps, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = by + l
		}
	}
	return strings.Join(lines, "")
}
