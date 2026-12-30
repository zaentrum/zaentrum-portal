package runner

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// How long the dealer and a look take, and what they need: run with
// PORTAL_TEST_SIZE set, against a database that loads pg_stat_statements.

func sized(t *testing.T) {
	if os.Getenv("PORTAL_TEST_SIZE") == "" {
		t.Skip("PORTAL_TEST_SIZE is not set")
	}
}

// statements are those the database ran in fn.
func (b *lab) statements(fn func()) (n int) {
	b.t.Helper()
	exec(b.t, b.st, `CREATE EXTENSION IF NOT EXISTS pg_stat_statements`)
	exec(b.t, b.st, `SELECT pg_stat_statements_reset()`)
	fn()
	scan(b.t, b.st, &n, `SELECT coalesce(sum(calls), 0) FROM pg_stat_statements
		WHERE query NOT LIKE '%pg_stat_statements%' AND query NOT ILIKE 'begin%' AND query NOT ILIKE 'commit%'
			AND query NOT ILIKE 'rollback%'`)
	return n
}

// dealer is a loop that only deals: it has read what stands.
func (b *lab) dealer(ctx context.Context) *Loop {
	b.t.Helper()
	l := New(Config{Store: b.st, Gate: NewGate(), Zone: time.UTC, Settings: func(flow.Definition, string) map[string]any { return M{} },
		Changed: func(context.Context) func(string, flow.Definition) []string {
			return func(string, flow.Definition) []string { return nil }
		}})
	l.stopped, l.calls, l.last = ctx, ctx, ctx
	standing, _, err := b.st.StandingVersions(ctx)
	if err != nil {
		b.t.Fatal(err)
	}
	l.standing = standing
	return l
}

// peak runs fn and answers the most the process held of its heap meanwhile, and
// what it has of the system, in MiB.
func peak(fn func()) (heap, sys uint64) {
	var most atomic.Uint64
	done := make(chan struct{})
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > most.Load() {
				most.Store(m.HeapAlloc)
			}
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	fn()
	close(done)
	<-ended
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return most.Load() >> 20, m.Sys >> 20
}

func median(n int, fn func()) time.Duration {
	all := make([]time.Duration, n)
	for i := range all {
		began := time.Now()
		fn()
		all[i] = time.Since(began)
	}
	slices.Sort(all)
	return all[n/2]
}

func TestSizeOfTheDealersLook(t *testing.T) {
	sized(t)
	b := newLab(t)
	ctx := context.Background()
	const automations = 200
	for n := range automations {
		approved(t, b.st, fmt.Sprintf("own.a%d", n), byFacts(onFact("any", added), onFact("ready", ready)))
	}
	exec(t, b.st, `INSERT INTO automation_facts (number, name, event, occurred_at, came_at, body, keep_from)
		SELECT nextval('automation_fact_numbers'), CASE WHEN n % 100 = 0 THEN 'catalog.title.added' ELSE 'catalog.title.changed' END,
			'big' || n, clock_timestamp(), clock_timestamp(), '{"title":"x"}', clock_timestamp() FROM generate_series(1, 500000) n`)
	exec(t, b.st, `ANALYZE`)
	l := b.dealer(ctx)
	names, facts := []string{}, []string{}
	for _, v := range l.standing {
		names, facts = append(names, v.Name, v.Name), append(facts, added, ready)
	}
	look := func() {
		if _, err := b.st.FactDue(ctx, names, facts); err != nil {
			t.Fatal(err)
		}
	}
	all := median(21, look)
	// Every automation behind all facts: nothing is due.
	exec(t, b.st, `INSERT INTO automation_fact_places (name, floor, number, since)
		SELECT name, 0, (SELECT max(number) FROM automation_facts), clock_timestamp() - interval '1 hour' FROM automations
		ON CONFLICT (name) DO UPDATE SET number = excluded.number`)
	exec(t, b.st, `ANALYZE`)
	none := median(21, look)
	deal := func() {
		if _, err := l.deal(); err != nil {
			t.Fatal(err)
		}
	}
	deal() // each version is read once
	quiet := b.statements(deal)
	t.Logf("500000 facts, %d automations: the dealer's statement takes %s with all due, %s with none; a look where nothing came is %d statements",
		automations, all, none, quiet)
	if all > 20*time.Millisecond || none > 20*time.Millisecond {
		t.Errorf("past 20ms")
	}
}

func TestSizeOfALookAtWaits(t *testing.T) {
	sized(t)
	b := newLab(t)
	ctx := context.Background()
	inner := "  - id: b\n    kind: each\n    in: \"{start.inner}\"\n    at-once: 20\n    first: w\n    steps:\n" +
		indent(waitFor("w", "n: \"{item}\"", ""))
	outer := "  - id: a\n    kind: each\n    in: \"{start.outer}\"\n    at-once: 10\n    first: b\n    steps:\n" + indent(inner)
	text := strings.Replace(flowText(outer), "\nstarts:", "\nruns:\n  at-once: 10\n\nstarts:", 1)
	lists := M{"outer": []any{}, "inner": []any{}}
	for n := range 10 {
		lists["outer"] = append(lists["outer"].([]any), float64(n))
	}
	for n := range 20 {
		lists["inner"] = append(lists["inner"].([]any), float64(n))
	}
	// Ten runs of an automation go on at once, so ten automations. A run has
	// mostLines lines beside its own, the ten items around among them: the rest
	// wait.
	const runs, lines = 100, mostLines - 10
	ids := []string{}
	for n := range runs / 10 {
		a := approved(t, b.st, fmt.Sprintf("own.a%d", n), text)
		a.Input = lists
		for range 10 {
			ids = append(ids, begin(t, b.st, a))
		}
	}
	// Not the tests' own pace, which looks at every run a hundred times a second.
	pace := usual
	pace.look = 200 * time.Millisecond
	running := b.startAt(pace, b.st, nil)
	for began := time.Now(); ; time.Sleep(time.Second) {
		var waiting int
		scan(t, b.st, &waiting, `SELECT count(*) FROM automation_run_log WHERE kind = 'await'`)
		if waiting == runs*lines {
			break
		}
		if time.Since(began) > 10*time.Minute {
			t.Fatalf("%d lines wait", waiting)
		}
	}
	running.stop()

	l := b.dealer(ctx)
	holds := []*holding{}
	for _, id := range ids {
		r, err := Open(ctx, b.st, id, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		holds = append(holds, &holding{HeldRun: store.HeldRun{ID: id}, run: r, lanes: map[string]*lane{}})
	}
	look := func() {
		for _, h := range holds {
			if err := l.facts(h); err != nil {
				t.Fatal(err)
			}
		}
	}
	began := time.Now()
	first := b.statements(look)
	t.Logf("the first look, which reads what each line waits for: %d statements in %s", first, time.Since(began))
	// One fact that meets no line: every run reads it once.
	b.publish(readyFact(-1))
	began = time.Now()
	one := b.statements(look)
	took := time.Since(began)
	began = time.Now()
	look()
	again := time.Since(began)
	t.Logf("%d runs with %d lines: a look after one fact is %d statements in %s, the next one %s", runs, lines, one, took, again)
	if took > 200*time.Millisecond {
		t.Errorf("past 200ms")
	}
}

func TestSizeOfManyFactsAtOnce(t *testing.T) {
	sized(t)
	for _, c := range []struct {
		what, where string
	}{{"ten automations starting by them", ""}, {"ten automations, none matching", `kind: "never"`}} {
		b := newLab(t)
		ctx := context.Background()
		for n := range 10 {
			on := onFact("any", added)
			if c.where != "" {
				on = onFact("any", added, c.where)
			}
			approved(t, b.st, fmt.Sprintf("own.a%d", n), byFacts(on))
		}
		exec(t, b.st, `INSERT INTO automation_facts (number, name, event, occurred_at, came_at, subject, body, keep_from)
			SELECT nextval('automation_fact_numbers'), 'catalog.title.added', 'many' || n, clock_timestamp(), clock_timestamp(),
				'item:' || n, '{"title":"a title of some length, as the catalog has them","kind":"film","year":2001}', clock_timestamp()
			FROM generate_series(1, 20000) n`)
		exec(t, b.st, `ANALYZE`)
		l := b.dealer(ctx)
		runtime.GC()
		passes := 0
		began := time.Now()
		heap, sys := peak(func() {
			for {
				more, err := l.deal()
				if err != nil {
					t.Fatal(err)
				}
				passes++
				if !more {
					break
				}
			}
		})
		took := time.Since(began)
		var made, held int
		scan(t, b.st, &made, `SELECT count(*) FROM automation_runs`)
		scan(t, b.st, &held, `SELECT count(*) FROM automation_fact_places WHERE held`)
		quiet := b.statements(func() {
			if _, err := l.deal(); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("20000 facts, %s: %d runs written and %d held after %d passes in %s; heap %d MiB at most, %d MiB of the system; "+
			"a look where nothing more can be done is %d statements", c.what, made, held, passes, took, heap, sys, quiet)
	}
}
