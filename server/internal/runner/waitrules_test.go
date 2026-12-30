package runner

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The rules of the waits one by one: since when a fact counts, and what a look
// reads.

const doing = "  - id: %s\n    kind: action\n    command: catalog do\n    with:\n      x: 1\n    next: %s\n"

// A wait counts facts since the last action before it began, over what stands
// between and changes nothing, and since the last wait where that came after.
func TestSinceWhenAWaitCounts(t *testing.T) {
	b := newLab(t)
	during := store.Fact{}
	b.svc.say = func(Calling) Outcome {
		during = readyFact(1)
		b.publish(during)
		return Outcome{Kind: Answered, Answer: `{"count":2}`}
	}
	choose := "  - id: c\n    kind: choose\n    value: \"{a.count}\"\n    cases:\n      - name: some\n        is: [2]\n        next: w\n"
	tell := "  - id: t\n    kind: tell\n    title: x\n    show:\n      n: x\n    next: w\n"
	b.start(b.st, nil)
	for _, c := range []struct{ name, flow string }{
		{"own.next", fmt.Sprintf(doing, "a", "w") + waitFor("w", "n: 1", "")},
		{"own.choose", fmt.Sprintf(doing, "a", "c") + choose + waitFor("w", "n: 1", "")},
		{"own.tell", fmt.Sprintf(doing, "a", "t") + tell + waitFor("w", "n: 1", "")},
		{"own.frame", fmt.Sprintf(doing, "a", "e") + "  - id: e\n    kind: each\n    in: \"{start.list}\"\n    first: w\n    steps:\n" + indent(waitFor("w", "n: 1", ""))},
		{"own.inside", "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    first: d\n    next: w\n    steps:\n" +
			indent(strings.Replace(fmt.Sprintf(doing, "d", "w"), "    next: w\n", "", 1)) + waitFor("w", "n: 1", "")},
	} {
		a := approved(t, b.st, c.name, flowText(c.flow))
		a.Input = M{"list": []any{float64(1)}}
		id := begin(t, b.st, a)
		if got := b.ends(id); got != "done" || b.mets(id) != during.Event {
			t.Errorf("%s: %s, met by %q, want %q: %s", c.name, got, b.mets(id), during.Event, b.log(id))
		}
	}

	// A wait, a choice, a wait: the second counts since the first began, and
	// takes none that met that one.
	id := begin(t, b.st, approved(t, b.st, "own.waits", flowText(waitFor("a", "n: 5", "c")+
		strings.NewReplacer("{a.count}", "{a.n}", "is: [2]", "is: [5]").Replace(choose)+waitFor("w", "n: [5, 6]", ""))))
	b.awaits(id, "a")
	six, five := readyFact(6), readyFact(5)
	b.publish(six)
	b.later(time.Second)
	b.publish(five)
	b.is("the first is met", `SELECT EXISTS (SELECT 1 FROM automation_run_log WHERE run = $1 AND kind = 'met')`, id)
	if got := b.ends(id); got != "done" || b.mets(id) != five.Event+" "+six.Event {
		t.Errorf("%s, met by %q, want %q: %s", got, b.mets(id), five.Event+" "+six.Event, b.log(id))
	}
}

// A second fact from before the action of this round is of the round before.
func TestAFactFromBeforeThisRoundsAction(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(waitFor("a", "", "d")+fmt.Sprintf(doing, "d", "a"))))
	b.awaits(id, "a")
	l.stop() // both are there before it looks
	one, two := readyFact(1), readyFact(2)
	b.publish(one, two)
	b.later(2 * time.Minute)
	b.start(b.st, nil)
	b.is("the second round waits", `SELECT step = 'a:2' AND waits_for = 'fact' FROM automation_runs WHERE id = $1`, id)
	three := readyFact(3)
	b.publish(three)
	b.is("the third round waits", `SELECT step = 'a:3' AND waits_for = 'fact' FROM automation_runs WHERE id = $1`, id)
	if got := b.mets(id); got != one.Event+" "+three.Event {
		t.Errorf("met by %q, want %q and %q", got, one.Event, three.Event)
	}
}

// More facts than one read brings: the one behind them is found. A wait is late
// as soon as its time is over.
func TestAWaitBehindManyFactsAndItsEnd(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", "", "limit: 1h")))
	id := begin(t, b.st, a)
	b.awaits(id, "a")
	l.stop()
	facts := []store.Fact{}
	for range 1200 {
		facts = append(facts, readyFact(0))
	}
	hit := readyFact(1)
	b.publish(append(facts, hit)...)
	b.later(2 * time.Minute)
	b.start(b.st, nil)
	if got := b.ends(id); got != "done" || b.mets(id) != hit.Event {
		t.Errorf("%s, met by %q, want %q", got, b.mets(id), hit.Event)
	}
	id = begin(t, b.st, a)
	b.awaits(id, "a")
	b.later(time.Hour + time.Second)
	b.is("it is late", `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
	if got := b.ends(id); got != "failed no-answer" {
		t.Errorf("%s: %s", got, b.log(id))
	}
}

// A list of where with a value that isn't there fails before it waits.
func TestAListOfWhereWithAValueThatIsNotThere(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", flowText(waitFor("a", "n: \"{start.list}\"", "")))
	a.Input = M{"list": []any{float64(1), nil}}
	b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.is("it ends", `SELECT ended_at IS NOT NULL OR waits_for = 'fact' FROM automation_runs WHERE id = $1`, id)
	var state string
	scan(t, b.st, &state, `SELECT state || ' ' || reason FROM automation_runs WHERE id = $1`, id)
	if state != "failed value-missing" {
		t.Errorf("%s: %s", state, b.log(id))
	}
}

// What a run keeps is bounded: a fact past that fails its wait.
func TestAFactPastWhatARunKeeps(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", ""))))
	b.awaits(id, "a")
	l.stop()
	r, err := Open(context.Background(), b.st, id, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	f := store.StoredFact{Number: 1, Fact: readyFact(1)}
	for _, c := range []struct {
		left int64
		want string
	}{{int64(len(f.Body)), kindMet}, {int64(len(f.Body)) - 1, answerTooLarge}} {
		r.State.Kept = mostKept - c.left
		entries, err := r.metBy(r.State.line(""), f, nil)
		if err != nil || entries[0].Kind != c.want && entries[0].Reason != c.want {
			t.Errorf("with %d bytes left: %+v %v, want %s", c.left, entries, err, c.want)
		}
	}
}

// A stop is seen between two pages of a look, not at its end.
func TestAStopIsSeenBetweenTwoPages(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", ""))))
	b.awaits(id, "a")
	l.stop()
	facts := []store.Fact{}
	for range 3000 {
		facts = append(facts, readyFact(0))
	}
	b.publish(facts...)
	b.later(2 * time.Minute)
	var pages atomic.Int64
	loops := make(chan *Loop, 1)
	r := b.start(b.st, func(point string) error {
		if point != "page" || pages.Add(1) > 1 {
			return nil
		}
		l := <-loops
		if _, err := b.st.StopRun(ctx, id, "first"); err != nil {
			t.Error(err)
		}
		l.Heed()
		for began := time.Now(); time.Since(began) < 20*time.Second; time.Sleep(time.Millisecond) {
			l.mu.Lock()
			said := false
			for h := range l.runs {
				said = said || h.heeds.Load()
			}
			l.mu.Unlock()
			if said {
				return nil
			}
		}
		t.Error("nobody said so to the run")
		return nil
	})
	loops <- r.Loop
	b.is("it is stopped", `SELECT state = 'stopped' FROM automation_runs WHERE id = $1`, id)
	if n := pages.Load(); n != 1 {
		t.Errorf("%d pages were read on after it was stopped", n-1)
	}
	// One that is not stopped goes on where it was, with all of them once.
	pages.Store(0)
	r.stop()
	id = begin(t, b.st, approved(t, b.st, "own.b", flowText(waitFor("a", "n: 1", ""))))
	r = b.start(b.st, nil)
	b.awaits(id, "a")
	r.stop()
	b.publish(facts[0])
	hit := readyFact(1)
	for i := range facts {
		facts[i] = readyFact(0)
	}
	b.publish(append(facts, hit)...)
	b.later(2 * time.Minute)
	r = b.start(b.st, func(point string) error {
		if point == "page" {
			pages.Add(1)
			l := <-loops
			l.mu.Lock()
			for h := range l.runs {
				h.heeds.Store(true)
			}
			l.mu.Unlock()
			loops <- l
		}
		return nil
	})
	loops <- r.Loop
	if got := b.ends(id); got != "done" || b.mets(id) != hit.Event {
		t.Errorf("%s, met by %q, want %q", got, b.mets(id), hit.Event)
	}
	if n := pages.Load(); n < 5 || n > 8 {
		t.Errorf("3001 facts in %d pages", n)
	}
}

// One run at a time reads a page of facts: while one does, the others wait for
// their turn, a run that waits for none goes on, and the process can stop.
func TestOneRunAtATimeReadsAPage(t *testing.T) {
	b := newLab(t)
	ids := []string{}
	for n := range 5 {
		ids = append(ids, begin(t, b.st, approved(t, b.st, fmt.Sprintf("own.w%d", n), flowText(waitFor("a", "n: 1", "")))))
	}
	l := b.start(b.st, nil)
	for _, id := range ids {
		b.awaits(id, "a")
	}
	l.stop()
	b.publish(readyFact(0), readyFact(1))
	b.later(2 * time.Minute)
	var reading atomic.Int64
	held := make(chan struct{})
	l = b.start(b.st, func(point string) error {
		if point == "reads" {
			reading.Add(1)
			<-held
		}
		return nil
	})
	b.is("all are taken up", `SELECT count(*) = 5 FROM automation_runs WHERE held_by = $1`, l.by)
	quick := begin(t, b.st, approved(t, b.st, "own.quick", flowText("  - id: a\n    kind: tell\n    title: x\n    show:\n      n: x\n")))
	l.Wake()
	if got := b.ends(quick); got != "done" {
		t.Errorf("a run that waits for no fact: %s", got)
	}
	if n := reading.Load(); n != 1 {
		t.Errorf("%d runs read a page at once", n)
	}
	time.AfterFunc(50*time.Millisecond, func() { close(held) })
	l.stop()
	if n := reading.Load(); n != 1 {
		t.Errorf("%d pages were read though the process stops", n)
	}
	b.later(2 * time.Minute)
	b.start(b.st, nil)
	for _, id := range ids {
		if got := b.ends(id); got != "done" {
			t.Errorf("%s: %s", id, got)
		}
	}
}

// What the lines of a run wait for is read in one statement, however many they
// are, and a page of facts reads what it brings, not all that are kept.
func TestALookReadsNoMoreThanItNeeds(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	const lines = 15
	code := "  - id: a\n    kind: parallel\n    branches:\n"
	for n := range lines {
		code += fmt.Sprintf("      - name: b%[1]d\n        first: w%[1]d\n        steps:\n", n) + deeper(waitFor(fmt.Sprintf("w%d", n), fmt.Sprintf("n: %d", n+1), ""))
	}
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(code)))
	b.is("all wait", `SELECT count(*) = $2 FROM automation_run_log WHERE run = $1 AND kind = 'step' AND entry::json->>'path' LIKE '%w%'`, id, lines)
	b.awaits(id, "")
	l.stop()

	d := b.dealer(ctx)
	r, err := Open(ctx, b.st, id, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	h := &holding{HeldRun: store.HeldRun{ID: id}, run: r}
	begins := []lookAt{}
	for _, line := range r.State.Lines {
		if line.Cur.Step != "" && strings.HasPrefix(line.Cur.Step, "w") {
			begins = append(begins, lookAt{line: line, lane: &lane{}})
		}
	}
	if len(begins) != lines {
		t.Fatalf("%d lines wait", len(begins))
	}
	before := b.st.Pool().Stat().AcquireCount()
	if err := d.waitsOf(h, begins); err != nil {
		t.Fatal(err)
	}
	if n := b.st.Pool().Stat().AcquireCount() - before; n != 1 {
		t.Errorf("what %d lines wait for is read in %d statements", lines, n)
	}

	const facts = 20_000
	exec(t, b.st, `INSERT INTO automation_facts (number, name, event, occurred_at, came_at, body, keep_from)
		SELECT nextval('automation_fact_numbers'), $1, 'many' || n, clock_timestamp(), clock_timestamp(), '{"n":0}', clock_timestamp()
		FROM generate_series(1, $2::int) n`, ready, facts)
	exec(t, b.st, `ANALYZE automation_facts`)
	// The database's own count of the rows it read, over the one connection of a
	// store, so that each is told of before the next is asked for.
	one, err := store.New(ctx, labDSN(t, "")+"&pool_max_conns=1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	walked := func() (n int64) {
		exec(t, one, `SELECT pg_stat_force_next_flush()`)
		scan(t, one, &n, `SELECT sum(coalesce(idx_tup_fetch, 0) + seq_tup_read) + (SELECT sum(idx_tup_read) FROM pg_stat_user_indexes
			WHERE relname = 'automation_facts') FROM pg_stat_user_tables WHERE relname = 'automation_facts'`)
		return n
	}
	was := walked()
	if got, _, err := one.WaitedFacts(ctx, []string{ready}, 0, nil, rigTime); err != nil || len(got) != 500 {
		t.Fatalf("%d facts: %v", len(got), err)
	}
	if n := walked() - was; n < 500 || n > facts/4 {
		t.Errorf("a page of 500 facts read %d rows of %d", n, facts)
	}
}
