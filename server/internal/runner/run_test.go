package runner

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// These tests run against a database of their own beside the one
// PORTAL_TEST_DATABASE_URL names, as the automations' tests do.

var runnerDatabase sync.Once

func runnerStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	dsn := os.Getenv("PORTAL_TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("PORTAL_TEST_DATABASE_URL is not set in CI — the runner's tests would skip")
		}
		t.Skip("PORTAL_TEST_DATABASE_URL not set — skipping Postgres tests")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/") + "_runner"
	runnerDatabase.Do(func() {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for _, q := range []string{`DROP DATABASE IF EXISTS `, `CREATE DATABASE `} {
			if _, err := conn.Exec(ctx, q+pgx.Identifier{name}.Sanitize()); err != nil {
				t.Fatal(err)
			}
		}
	})
	u.Path = "/" + name
	st, err := store.New(ctx, u.String(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	exec(t, st, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	// The first start writes the database's numbers, as portal-api does.
	if _, met, err := Meet(ctx, st); err != nil || met {
		t.Fatalf("the first start: %v %v", met, err)
	}
	return st
}

func exec(t *testing.T, st *store.Store, q string, args ...any) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func scan(t *testing.T, st *store.Store, into any, q string, args ...any) {
	t.Helper()
	if err := st.Pool().QueryRow(context.Background(), q, args...).Scan(into); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

const sampleDeclared = `{"catalog do":{"data":[]},"catalog list":{"data":["title"]},"example items":{"data":["title"]},"example mute":{"data":null},"example people":{"data":["person"]}}`

// approved makes an automation with one approved version of the code.
func approved(t *testing.T, st *store.Store, name, code string) Asked {
	t.Helper()
	a := Asked{Automation: name, Version: 1, Code: code, Declared: sampleDeclared, Def: parsed(t, code), Start: "by-hand", By: "first"}
	if err := st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		if err := tx.Ensure(name, "own", "sample", rigTime); err != nil {
			return err
		}
		if _, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: code, Hash: "h", CreatedAt: rigTime}); err != nil {
			return err
		}
		if err := tx.Approve(store.AutomationApproval{Name: name, Number: 1, Declared: sampleDeclared, DeclaredHash: "d", By: "first", At: rigTime}); err != nil {
			return err
		}
		id, approval, err := tx.StandingApproval(name)
		if err == nil && (id == 0 || approval.Declared != sampleDeclared) {
			t.Errorf("the standing approval is %d %+v", id, approval)
		}
		a.Approval = id
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

func begin(t *testing.T, st *store.Store, a Asked) string {
	t.Helper()
	var id string
	if err := st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) (err error) {
		id, _, err = Begin(tx, a)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// held to its log: what stands beside a run is what its log, read anew, says.
func held(t *testing.T, st *store.Store, id string) *Run {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, st, id, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	row, _, _, err := st.AutomationRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []**time.Time{&row.Until, &row.AskedAt, &row.EndedAt} {
		if *at != nil {
			utc := clock(**at)
			*at = &utc
		}
	}
	if says := r.State.Row(); !reflect.DeepEqual(says, row.RunRow) {
		t.Fatalf("beside the log stands\n%+v\nand it says\n%+v", row.RunRow, says)
	}
	return r
}

func place(t *testing.T, st *store.Store, by string, mine ...store.HeldRun) (store.HeldRun, bool) {
	t.Helper()
	run, _, ok, err := st.TakePlace(context.Background(), by, mine)
	if err != nil {
		t.Fatal(err)
	}
	return run, ok
}

// Random flows carried out in the database: after each write what stands beside
// the log, and the state the runner has, are what the log says.
func TestRandomRunsInTheDatabase(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	for seed := range 60 {
		r := rand.New(rand.NewPCG(uint64(seed), 77))
		a := approved(t, st, fmt.Sprintf("own.r%d", seed), flow.Write(randomFlow(r)))
		a.Input, a.Settings = M{"n": 9}, M{"n": 20, "limit": "4m"}
		id := begin(t, st, a)
		held(t, st, id)
		hold, ok := place(t, st, "one")
		if !ok || hold.ID != id || hold.Hold != 1 {
			t.Fatalf("%d: a place for %+v %v, want %s", seed, hold, ok, id)
		}
		run, now := held(t, st, id), time.Now()
		s := &service{t: t, r: r}
		write := func(entries ...Entry) {
			t.Helper()
			if err := run.Write(ctx, st, hold, entries); err != nil {
				t.Fatal(err)
			}
			if is := held(t, st, id); !reflect.DeepEqual(is.State, run.State) {
				t.Fatalf("%d: the log says\n%+v\nand the runner had\n%+v", seed, is.State, run.State)
			}
		}
		for run.State.Last < 40 {
			a, err := run.Next(now, run.Texts(ctx, st))
			if err != nil {
				t.Fatal(err)
			}
			switch a.Do {
			case Write:
				write(a.Entries...)
			case AskPlace:
				got, entry, ok, err := st.TakePlace(ctx, "one", []store.HeldRun{hold})
				if err != nil || !ok || got.ID != id || got.Hold != hold.Hold {
					t.Fatalf("%d: a place for %+v %v %v", seed, got, ok, err)
				}
				if err := run.take(entry); err != nil {
					t.Fatal(err)
				}
				if is := held(t, st, id); !reflect.DeepEqual(is.State, run.State) {
					t.Fatalf("%d: with a place the log says\n%+v\nand the runner had\n%+v", seed, is.State, run.State)
				}
			case Wait:
				now = a.Until
			case Follow:
				if !a.Begun {
					write(run.Following(time.Hour, now))
					continue
				}
				entries, err := run.Followed(s.outcome(false), run.Texts(ctx, st))
				if err != nil {
					t.Fatal(err)
				}
				write(entries...)
			case Call, Again:
				entries := a.Entries
				if a.Do == Call {
					e, _ := run.Ready(a.Key, `{"a":1}`, a.With)
					entries = []Entry{e}
				}
				write(entries...)
				entries, err := run.Came(s.outcome(false), now, run.Texts(ctx, st))
				if err != nil {
					t.Fatal(err)
				}
				write(entries...)
			}
			if a.Do == Nothing {
				break
			}
		}
		if run.State.Ended == "" {
			write(End("stopped", "by-admin", "first"))
		}
	}
	// The same code and declarations are kept once.
	a := approved(t, st, "own.same", flowText(oneAction))
	var before, after int
	scan(t, st, &before, `SELECT count(*) FROM automation_run_flows`)
	begin(t, st, a)
	begin(t, st, a)
	if scan(t, st, &after, `SELECT count(*) FROM automation_run_flows`); after != before+1 {
		t.Errorf("%d flows are kept, then %d", before, after)
	}
}

// Whatever names an older hold is refused, and leaves nothing.
func TestHolds(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	id := begin(t, st, approved(t, st, "own.a", flowText(oneAction)))
	if _, ok, err := st.TakeUp(ctx, "two", nil); ok || err != nil {
		t.Fatalf("a run that waits for its first place is taken up: %v", err)
	}
	first, _ := place(t, st, "one")
	if _, ok, _ := st.TakeUp(ctx, "two", nil); ok {
		t.Fatal("a run that is held is taken up")
	}
	kept, err := st.KeepRuns(ctx, []store.HeldRun{first, {ID: "none", Hold: 1}})
	if err != nil || !kept[id] || len(kept) != 1 {
		t.Fatalf("kept %v %v", kept, err)
	}
	run := held(t, st, id)
	exec(t, st, `UPDATE automation_runs SET held_at = clock_timestamp() - interval '59 seconds'`)
	if _, ok, _ := st.TakeUp(ctx, "two", nil); ok {
		t.Fatal("taken up after 59 seconds")
	}
	exec(t, st, `UPDATE automation_runs SET held_at = clock_timestamp() - interval '61 seconds'`)
	second, ok, err := st.TakeUp(ctx, "two", nil)
	if err != nil || !ok || second.ID != id || second.Hold != first.Hold+1 {
		t.Fatalf("%+v %v %v", second, ok, err)
	}

	// The one that stood still wakes up.
	if err := run.Write(ctx, st, first, []Entry{Paused()}); !errors.Is(err, store.ErrHoldLost) {
		t.Errorf("a write under the older hold: %v", err)
	}
	if kept, _ := st.KeepRuns(ctx, []store.HeldRun{first}); len(kept) != 0 {
		t.Error("the older hold is kept")
	}
	if err := st.LetRunsGo(ctx, []store.HeldRun{first}, true); err != nil {
		t.Fatal(err)
	}
	if words, _, _ := st.RunWords(ctx, []store.HeldRun{first}); len(words) != 0 {
		t.Error("the older hold is told of the run")
	}
	if _, ok, _ := st.TakeUp(ctx, "three", nil); ok {
		t.Error("the older hold let the run go")
	}
	if got := held(t, st, id).State.Last; got != 2 {
		t.Errorf("%d entries", got)
	}

	// Let go with a fault: counted, until an entry is written.
	for want := 1; want <= 3; want++ {
		if err := st.LetRunsGo(ctx, []store.HeldRun{second}, true); err != nil {
			t.Fatal(err)
		}
		if second, ok, _ = st.TakeUp(ctx, "two", nil); !ok || second.Faults != want {
			t.Fatalf("%+v %v, want %d faults", second, ok, want)
		}
	}
	run = held(t, st, id)
	if err := run.Write(ctx, st, second, []Entry{Paused()}); err != nil {
		t.Fatal(err)
	}
	if err := st.LetRunsGo(ctx, []store.HeldRun{second}, false); err != nil {
		t.Fatal(err)
	}
	if second, _, _ = st.TakeUp(ctx, "two", nil); second.Faults != 0 {
		t.Errorf("%d faults after an entry", second.Faults)
	}

	// A log that is further than the runner knows is not written to.
	behind := held(t, st, id)
	if err := run.Write(ctx, st, second, []Entry{Resumed()}); err != nil {
		t.Fatal(err)
	}
	if err := behind.Write(ctx, st, second, []Entry{Resumed()}); err == nil {
		t.Error("written past what the runner knows")
	}
	if err := run.Write(ctx, st, second, []Entry{End("stopped", "by-admin", "first")}); err != nil {
		t.Fatal(err)
	}
	if err := run.Write(ctx, st, second, []Entry{Paused()}); !errors.Is(err, store.ErrHoldLost) {
		t.Errorf("a write after the end: %v", err)
	}
	if kept, err := st.KeepRuns(ctx, []store.HeldRun{second}); len(kept) != 0 || err != nil {
		t.Errorf("a run that ended is kept: %v %v", kept, err)
	}
	held(t, st, id)
}

// A hold that was let go is never told again, though who tells it knows its
// number: neither after it, nor where the two meet at the run's row.
func TestAHoldThatWasLetGoStaysSo(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	id := begin(t, st, approved(t, st, "own.a", flowText(oneAction)))
	hold, _ := place(t, st, "one")
	free := func(what string, kept map[string]bool, err error) {
		t.Helper()
		if err != nil || len(kept) != 0 {
			t.Errorf("%s: told again: %v %v", what, kept, err)
		}
		next, ok, err := st.TakeUp(ctx, "two", nil)
		if err != nil || !ok || next.ID != id || next.Hold != hold.Hold+1 {
			t.Fatalf("%s: not taken up at once: %+v %v %v", what, next, ok, err)
		}
		hold = next
	}
	if err := st.LetRunsGo(ctx, []store.HeldRun{hold}, true); err != nil {
		t.Fatal(err)
	}
	kept, err := st.KeepRuns(ctx, []store.HeldRun{hold})
	free("after it", kept, err)

	// It is let go, and not yet committed, as the hold is told.
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE automation_runs SET held_at = NULL, held_by = '' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		kept, err = st.KeepRuns(ctx, []store.HeldRun{hold})
		done <- err
	}()
	becomes(t, st, "it waits for the row", `SELECT count(*) = 1 FROM pg_locks WHERE NOT granted AND locktype = 'transactionid'`)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	err = <-done
	free("at the same time", kept, err)
}

func TestTheLogStays(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	id := begin(t, st, approved(t, st, "own.a", flowText(oneAction)))
	for _, q := range []string{`UPDATE automation_run_log SET entry = '{}'`, `DELETE FROM automation_run_log`, `TRUNCATE automation_run_log CASCADE`,
		`TRUNCATE automation_runs CASCADE`} {
		if _, err := st.Pool().Exec(ctx, q); err == nil {
			t.Errorf("%s: done", q)
		}
	}
	// The run stays when its automation is removed, and goes with all it has.
	if err := st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error { return tx.Delete("own.a") }); err != nil {
		t.Fatal(err)
	}
	held(t, st, id)
	exec(t, st, `DELETE FROM automation_runs`)
	for _, table := range []string{"automation_run_log", "automation_run_texts"} {
		var n int
		if scan(t, st, &n, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s keeps %d", table, n)
		}
	}
}

// Two portal-apis at the places: never more than 10, never more of one
// automation than it allows, and who asked first comes first.
func TestPlaces(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	order, of := []string{}, map[string]string{}
	most := map[string]int{"own.one": 1, "own.three": 3, "own.ten": 10}
	for name, n := range most {
		a := approved(t, st, name, flowText(oneAction, fmt.Sprintf("runs:\n  at-once: %d\n", n)))
		for range 15 {
			id := begin(t, st, a)
			of[id] = name
			order = append(order, id)
		}
	}
	var mu sync.Mutex
	taken, full := []string{}, 0
	var wg sync.WaitGroup
	for _, by := range []string{"one", "two"} {
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				mine := []store.HeldRun{}
				for range 5000 {
					run, _, ok, err := st.TakePlace(ctx, by, nil)
					if err != nil {
						t.Error(err)
						return
					}
					// It ends one of its runs only where there is no place left.
					if !ok && len(mine) > 0 {
						r, err := Open(ctx, st, mine[0].ID, time.UTC)
						if err != nil {
							t.Error(err)
							return
						}
						if err := r.Write(ctx, st, mine[0], []Entry{End("done", "", "")}); err != nil {
							t.Error(err)
						}
						mine = mine[1:]
						continue
					}
					mu.Lock()
					if ok {
						mine, taken = append(mine, run), append(taken, run.ID)
					}
					over := !ok && len(taken) == len(order)
					mu.Unlock()
					if over {
						return
					}
					var all int
					var past bool
					if err := st.Pool().QueryRow(ctx, `SELECT coalesce(sum(n), 0), coalesce(bool_or(n > at_once), false) FROM (
						SELECT count(*) AS n, at_once FROM automation_runs WHERE place GROUP BY automation, at_once) x`).Scan(&all, &past); err != nil {
						t.Error(err)
						return
					}
					if all > store.Places || past {
						t.Errorf("%d go on at once, more than their automation allows: %v", all, past)
						return
					}
					mu.Lock()
					full = max(full, all)
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	if len(taken) != len(order) || full != store.Places {
		t.Fatalf("%d of %d had a place, %d at once", len(taken), len(order), full)
	}
	// Those of one automation that go one at a time go in their order.
	ones := func(ids []string) []string {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return of[id] != "own.one" })
	}
	if !slices.Equal(ones(taken), ones(order)) {
		t.Error("another order than they came in")
	}
}

// becomes returns once the database says q.
func becomes(t *testing.T, st *store.Store, what, q string) {
	t.Helper()
	for began := time.Now(); ; time.Sleep(time.Millisecond) {
		var ok bool
		if scan(t, st, &ok, q); ok {
			return
		}
		if time.Since(began) > 10*time.Second {
			t.Fatalf("not so after 10 seconds: %s", what)
		}
	}
}

// What takes several runs locks them by id: it waits for the first one and has
// none of the others yet, whatever order it was given and they were written in.
func TestRunsAreLockedInOneOrder(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	a := approved(t, st, "own.a", flowText(oneAction, "runs:\n  at-once: 1000\n"))
	var mine []store.HeldRun
	for _, c := range []struct {
		name string
		do   func() error
	}{
		{"EndRuns", func() error { _, err := EndAll(ctx, st, "switched-off"); return err }},
		{"KeepRuns", func() error { _, err := st.KeepRuns(ctx, mine); return err }},
		{"LetRunsGo", func() error { return st.LetRunsGo(ctx, mine, false) }},
	} {
		// The first by id is neither the first that was written nor the first named.
		exec(t, st, `DELETE FROM automation_runs`)
		ids := []string{}
		for len(ids) < 4 || slices.Min(ids) == ids[0] {
			ids = append(ids, begin(t, st, a))
		}
		first := slices.Min(ids)
		mine = nil
		for _, id := range ids {
			if id != first {
				mine = append(mine, store.HeldRun{ID: id})
			}
		}
		mine = append(mine, store.HeldRun{ID: first})
		row, err := st.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := row.Exec(ctx, `SELECT 1 FROM automation_runs WHERE id = $1 FOR UPDATE`, first); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- c.do() }()
		becomes(t, st, c.name+" waits for the first", `SELECT count(*) = 1 FROM pg_locks WHERE NOT granted AND locktype = 'transactionid'`)
		var free int
		scan(t, st, &free, `SELECT count(*) FROM (SELECT 1 FROM automation_runs WHERE ended_at IS NULL FOR UPDATE SKIP LOCKED) x`)
		if err := errors.Join(row.Rollback(ctx), <-done); err != nil {
			t.Error(c.name, err)
		}
		if free != len(ids)-1 {
			t.Errorf("%s waits for the first of %d and has %d of the others", c.name, len(ids), len(ids)-1-free)
		}
	}
}

// A run that began counts for its automation also while it waits and has given
// its place back.
func TestAtOnceCountsThoseThatWait(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	a := approved(t, st, "own.a", flowText("  - id: a\n    kind: wait\n    for: 1h\n"))
	begin(t, st, a)
	second := begin(t, st, a)
	hold, _ := place(t, st, "one")
	run := held(t, st, hold.ID)
	x, err := run.Next(time.Now(), run.Texts(ctx, st))
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Write(ctx, st, hold, x.Entries); err != nil || run.State.Place || run.State.For != forClock {
		t.Fatalf("%+v %v", run.State, err)
	}
	if got, ok := place(t, st, "one"); ok {
		t.Errorf("%+v has a place beside the one that waits", got)
	}
	if err := run.Write(ctx, st, hold, []Entry{End("done", "", "")}); err != nil {
		t.Fatal(err)
	}
	if got, ok := place(t, st, "one"); !ok || got.ID != second {
		t.Errorf("%+v %v, want %s", got, ok, second)
	}
}

// Two that count at the same moment, the first held between its count and what
// it writes: one place is left, and one of them has it. Without the lock both do:
// the first has counted the places before the second took the last one.
func TestTwoCountAtTheSameMoment(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	a := approved(t, st, "own.a", flowText(oneAction, "runs:\n  at-once: 20\n"))
	for range store.Places - 1 {
		begin(t, st, a)
		place(t, st, "one")
	}
	first := begin(t, st, a)
	begin(t, st, a)
	// The row of the run that is next is held: whoever chose it stands there.
	row, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = row.Rollback(ctx) }()
	if _, err := row.Exec(ctx, `SELECT 1 FROM automation_runs WHERE id = $1 FOR NO KEY UPDATE`, first); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	take := func(by string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, _, err := st.TakePlace(ctx, by, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	take("one")
	becomes(t, st, "the first stands at the row", `SELECT count(*) = 1 FROM pg_locks WHERE NOT granted AND locktype = 'transactionid'`)
	// That run is stopped meanwhile, so the second chooses the one after it.
	// Written as StopRun does, which would wait for the row.
	exec(t, st, `INSERT INTO automation_run_stops (run, by_name, at) VALUES ($1, 'x', now())`, first)
	take("two")
	becomes(t, st, "the second stands at the lock or is through", `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted AND locktype = 'advisory')
		OR (SELECT count(*) FROM automation_runs WHERE place) = 10`)
	if err := row.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	var n int
	if scan(t, st, &n, `SELECT count(*) FROM automation_runs WHERE place`); n != store.Places {
		t.Errorf("%d places", n)
	}
}

// A run that waited asks anew, a place is not taken past one that another
// portal-api holds, and what is paused, stopped or over takes none.
func TestWhoHasAPlace(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	waits := "  - id: a\n    kind: wait\n    for: 1m\n"
	a := approved(t, st, "own.a", flowText(waits, "runs:\n  at-once: 10\n"))
	mine, runs := []store.HeldRun{}, []*Run{}
	for range store.Places {
		id := begin(t, st, a)
		run, ok := place(t, st, "one")
		if !ok || run.ID != id {
			t.Fatalf("%+v %v", run, ok)
		}
		mine, runs = append(mine, run), append(runs, held(t, st, id))
	}
	b := approved(t, st, "own.b", flowText(waits, "runs:\n  at-once: 10\n"))
	later := begin(t, st, b)
	if run, ok := place(t, st, "two", mine...); ok {
		t.Fatalf("an eleventh: %+v", run)
	}
	on := func(i int, now time.Time) {
		t.Helper()
		x, err := runs[i].Next(now, runs[i].Texts(ctx, st))
		if err != nil || x.Do != Write {
			t.Fatalf("%+v %v", x, err)
		}
		if err := runs[i].Write(ctx, st, mine[i], x.Entries); err != nil {
			t.Fatal(err)
		}
	}
	on(0, time.Now()) // it waits, and its place is free
	on(0, time.Now().Add(time.Hour))
	if row := runs[0].State.Row(); row.WaitsFor != "place" || !row.Begun {
		t.Fatalf("%+v", row)
	}
	// The other asked first.
	run, ok := place(t, st, "one", mine[0])
	if !ok || run.ID != later {
		t.Fatalf("%+v %v, want %s", run, ok, later)
	}
	on(1, time.Now())
	third := begin(t, st, b)
	if run, ok := place(t, st, "two"); ok {
		t.Fatalf("%+v passes the one that asked first and is held by another", run)
	}
	if run, ok := place(t, st, "one", store.HeldRun{ID: mine[0].ID, Hold: mine[0].Hold - 1}); ok {
		t.Fatalf("a place under an older hold: %+v", run)
	}
	if run, ok := place(t, st, "one", mine[0]); !ok || run != mine[0] {
		t.Fatalf("%+v %v", run, ok)
	}
	on(2, time.Now())
	for name, q := range map[string][2]string{
		"paused":    {`INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.b', 'admin', now())`, `DELETE FROM automation_pauses`},
		"stopped":   {`INSERT INTO automation_run_stops (run, by_name, at) SELECT id, 'x', now() FROM automation_runs WHERE NOT begun`, `DELETE FROM automation_run_stops`},
		"removed":   {`UPDATE automations SET removed_at = now() WHERE name = 'own.b'`, `UPDATE automations SET removed_at = NULL`},
		"withdrawn": {`UPDATE automation_approvals SET withdrawn_at = now() WHERE name = 'own.b'`, `UPDATE automation_approvals SET withdrawn_at = NULL`},
	} {
		exec(t, st, q[0])
		if run, ok := place(t, st, "one"); ok {
			t.Fatalf("one that is %s has a place: %+v", name, run)
		}
		exec(t, st, q[1])
	}
	if run, ok := place(t, st, "one"); !ok || run.ID != third {
		t.Fatalf("%+v %v", run, ok)
	}
}

func TestWhyARunIsOver(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	word := func(run store.HeldRun) store.RunWord {
		t.Helper()
		words, now, err := st.RunWords(ctx, []store.HeldRun{run})
		if err != nil || time.Since(now).Abs() > time.Minute {
			t.Fatalf("%v at %s", err, now)
		}
		return words[run.ID]
	}
	for _, c := range []struct {
		name string
		do   func(tx *store.AutomationTx) error
		want store.RunWord
	}{
		{"own.none", func(*store.AutomationTx) error { return nil }, store.RunWord{}},
		{"own.newer", func(tx *store.AutomationTx) error {
			if _, err := tx.AddVersion(store.AutomationVersion{Name: "own.newer", Code: "x", Hash: "x", CreatedAt: rigTime}); err != nil {
				return err
			}
			return tx.Approve(store.AutomationApproval{Name: "own.newer", Number: 2, Declared: "{}", At: rigTime})
		}, store.RunWord{}},
		{"own.paused", func(tx *store.AutomationTx) error {
			return tx.Pause(store.AutomationPause{Name: "own.paused", Kind: "admin", At: rigTime})
		}, store.RunWord{Paused: true}},
		{"own.withdrawn", func(tx *store.AutomationTx) error { return tx.Withdraw("own.withdrawn", "x", rigTime) }, store.RunWord{Over: "withdrawn"}},
		{"own.removed", func(tx *store.AutomationTx) error { return tx.Remove("own.removed", rigTime) }, store.RunWord{Over: "removed"}},
		{"own.deleted", func(tx *store.AutomationTx) error { return tx.Delete("own.deleted") }, store.RunWord{Over: "removed"}},
	} {
		a := approved(t, st, c.name, flowText(oneAction))
		begin(t, st, a)
		run, _ := place(t, st, "one")
		if err := st.ChangeAutomations(ctx, c.do); err != nil {
			t.Fatal(err)
		}
		if got := word(run); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if c.name == "own.withdrawn" || c.name == "own.deleted" {
			// Approved again at once, or made anew under its name: still over.
			if c.name == "own.deleted" {
				approved(t, st, c.name, flowText(oneAction))
			} else if err := st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
				return tx.Approve(store.AutomationApproval{Name: c.name, Number: 1, Declared: "{}", At: rigTime})
			}); err != nil {
				t.Fatal(err)
			}
			if got := word(run); got != c.want {
				t.Errorf("%s and there again: %+v, want %+v", c.name, got, c.want)
			}
		}
		if on, err := st.StopRun(ctx, run.ID, "second"); !on || err != nil {
			t.Fatal(on, err)
		}
		if _, err := st.StopRun(ctx, run.ID, "third"); err != nil {
			t.Fatal(err)
		}
		if got := word(run); got.Over != "by-admin" || got.By != "second" {
			t.Errorf("%s stopped: %+v", c.name, got)
		}
		if err := held(t, st, run.ID).Write(ctx, st, run, []Entry{End("stopped", "by-admin", "second")}); err != nil {
			t.Fatal(err)
		}
		if on, err := st.StopRun(ctx, run.ID, "fourth"); on || err != nil {
			t.Errorf("one that ended is stopped: %v %v", on, err)
		}
	}
	if _, err := st.StopRun(ctx, "none", "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no run is stopped: %v", err)
	}
	// One that has not begun is taken up only to end it.
	id := begin(t, st, approved(t, st, "own.waits", flowText(oneAction)))
	if _, ok, _ := st.TakeUp(ctx, "one", nil); ok {
		t.Error("taken up without a reason")
	}
	if _, err := st.StopRun(ctx, id, "second"); err != nil {
		t.Fatal(err)
	}
	if run, ok, _ := st.TakeUp(ctx, "one", nil); !ok || run.ID != id || word(run).Over != "by-admin" {
		t.Errorf("%+v %v", run, ok)
	}
}

func TestEndRuns(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	a := approved(t, st, "own.a", flowText("  - id: a\n    kind: wait\n    for: 1m\n", "runs:\n  at-once: 3\n"))
	ids, runs := []string{}, []store.HeldRun{}
	for range 4 {
		ids = append(ids, begin(t, st, a))
	}
	for range 3 {
		run, _ := place(t, st, "one")
		runs = append(runs, run)
	}
	waits, paused := held(t, st, runs[0].ID), held(t, st, runs[1].ID)
	x, err := waits.Next(time.Now(), waits.Texts(ctx, st))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(waits.Write(ctx, st, runs[0], x.Entries), paused.Write(ctx, st, runs[1], []Entry{Paused()})); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{4, 0} {
		if n, err := EndAll(ctx, st, "switched-off"); n != want || err != nil {
			t.Fatalf("%d ended, %v", n, err)
		}
	}
	for _, id := range ids {
		if s := held(t, st, id).State; s.Ended != "stopped" || s.Reason != "switched-off" {
			t.Errorf("%+v", s)
		}
	}
	if err := waits.Write(ctx, st, runs[0], []Entry{Paused()}); !errors.Is(err, store.ErrHoldLost) {
		t.Errorf("written after it was ended: %v", err)
	}
}

// 10,000 runs of one automation wait; one more is a run that failed.
func TestTenThousandWait(t *testing.T) {
	st := runnerStore(t)
	a := approved(t, st, "own.a", flowText(oneAction))
	begin(t, st, a)
	exec(t, st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, waits_for, asked_at)
		SELECT 'x' || n, automation, version, approval, flow, at_once, start, began_at, 1, state, waits_for, asked_at
		FROM automation_runs, generate_series(1, 9998) n`)
	if s := held(t, st, begin(t, st, a)).State; s.Ended != "" || s.For != "place" {
		t.Errorf("the 10,000th: %+v", s)
	}
	if s := held(t, st, begin(t, st, a)).State; s.Ended != "failed" || s.Reason != "over-limit" || s.Steps != 0 {
		t.Errorf("one more: %+v", s)
	}
	if s := held(t, st, begin(t, st, approved(t, st, "own.b", flowText(oneAction)))).State; s.Ended != "" {
		t.Errorf("another's: %+v", s)
	}
	began := time.Now()
	if run, ok := place(t, st, "one"); !ok {
		t.Errorf("no place: %+v", run)
	}
	t.Logf("a place among 10,001 in %s", time.Since(began))

	// Beside 100,000 that ended, what nobody holds is looked for among the others.
	exec(t, st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, begun, ended_at)
		SELECT 'e' || n, automation, version, approval, flow, at_once, start, began_at, 1, 'done', true, began_at
		FROM automation_runs, generate_series(1, 100000) n WHERE id = 'x1'`)
	exec(t, st, `ANALYZE automation_runs`)
	began = time.Now()
	if run, ok, err := st.TakeUp(context.Background(), "one", nil); ok || err != nil {
		t.Errorf("%+v is taken up, %v", run, err)
	}
	t.Logf("nothing to take up, beside 100,000 that ended, in %s", time.Since(began))
}

// A schedule's time makes one run, whoever comes first.
func TestAScheduleTimeIsOneRow(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	a := approved(t, st, "own.a", flowText(oneAction))
	at := time.Date(2026, 3, 2, 3, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
				mine, err := tx.TakeTime(a.Automation, a.Start, at)
				if err != nil || !mine {
					return err
				}
				id, _, err := Begin(tx, a)
				if err != nil {
					return err
				}
				return tx.TimeMade(a.Automation, a.Start, at, id)
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var runs, made int
	scan(t, st, &runs, `SELECT count(*) FROM automation_runs`)
	scan(t, st, &made, `SELECT count(*) FROM automation_times t JOIN automation_runs r ON r.id = t.run`)
	if runs != 1 || made != 1 {
		t.Errorf("%d runs, %d of a time", runs, made)
	}
	for start, want := range map[string]bool{"by-hand": true, "other": false} {
		if err := st.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
			on, err := tx.StartGoesOn("own.a", start)
			if on != want {
				t.Errorf("%s goes on: %v", start, on)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// A run of 100,000 entries is taken up as a stream: what it holds in memory
// doesn't grow with them.
func TestALongLogIsTakenUp(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	turn := "  - id: a\n    kind: action\n    command: catalog do\n    with:\n      x: \"{setting.x}\"\n    next: b\n" +
		"  - id: b\n    kind: wait\n    for: 1s\n    next: a\n"
	a := approved(t, st, "own.a", flowText(turn))
	a.Settings = M{"x": strings.Repeat("x", 2000)}
	id := begin(t, st, a)
	run := held(t, st, id)
	now := time.Now()
	entries, texts := [][]any{}, [][]any{}
	loads := map[string]string{"1/settings": written(a.Settings), "1/input": "{}"}
	load := func(entry int, part string) (string, error) { return loads[fmt.Sprint(entry, "/", part)], nil }
	add := func(more ...Entry) {
		stored, _, err := run.add(more, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range stored {
			entries = append(entries, []any{id, x.Number, x.At, x.Kind, int64(1), x.Entry})
			for part, text := range x.Texts {
				texts = append(texts, []any{id, x.Number, part, int64(len(text)), text})
				if part == partGiven {
					loads[fmt.Sprint(x.Number, "/", part)] = text
				}
			}
		}
	}
	for run.State.Last < 100_000 {
		x, err := run.Next(now, load)
		if err != nil {
			t.Fatal(err)
		}
		switch x.Do {
		case Write:
			add(x.Entries...)
		case AskPlace:
			add(Entry{Kind: kindPlace})
		case Wait:
			now = x.Until
		case Call:
			e, _ := run.Ready(x.Key, "", "{}")
			add(e)
			came, err := run.Came(Outcome{Kind: Answered, Answer: `{"n":1}`}, now, load)
			if err != nil {
				t.Fatal(err)
			}
			add(came...)
			clear(loads)
			loads["1/settings"] = written(a.Settings)
		default:
			t.Fatalf("%+v", x)
		}
	}
	for table, rows := range map[string][][]any{"automation_run_log": entries, "automation_run_texts": texts} {
		if table == "automation_run_texts" {
			// After the log: a text names its entry.
			continue
		}
		if _, err := st.Pool().CopyFrom(ctx, pgx.Identifier{table}, []string{"run", "number", "at", "kind", "hold", "entry"}, pgx.CopyFromRows(rows)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Pool().CopyFrom(ctx, pgx.Identifier{"automation_run_texts"}, []string{"run", "number", "part", "size", "body"}, pgx.CopyFromRows(texts)); err != nil {
		t.Fatal(err)
	}
	entries, texts = nil, nil

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	began := time.Now()
	r, err := Open(ctx, st, id, time.UTC)
	took := time.Since(began)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if !reflect.DeepEqual(r.State, run.State) {
		t.Errorf("the log says %+v, the runner had %+v", r.State, run.State)
	}
	kept := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("%d entries in %s; %d KiB allocated on the way, %d KiB kept", r.State.Last, took, (after.TotalAlloc-before.TotalAlloc)>>10, kept>>10)
	if kept > 4<<20 {
		t.Errorf("%d KiB are kept", kept>>10)
	}
	runtime.KeepAlive(r)
}
