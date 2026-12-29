package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What tells a restore, and what is done about one. A restore is played as it
// leaves the database: the numbers it brought are of another one. The
// pipeline's real dumps and restores are not part of these tests.

// putBack has the numbers say another database, as a set that was restored does.
func (b *lab) putBack() {
	b.t.Helper()
	exec(b.t, b.st, `UPDATE automation_home SET database_oid = '1'`)
}

func (b *lab) meet() bool {
	b.t.Helper()
	_, met, err := Meet(context.Background(), b.st)
	if err != nil {
		b.t.Fatal(err)
	}
	return met
}

// remade has a table made anew with what it held, as a restore of a set leaves
// it: under its name, with another number.
func (b *lab) remade(table string) {
	b.t.Helper()
	exec(b.t, b.st, `ALTER TABLE `+table+` RENAME TO remade_before;
		CREATE TABLE `+table+` (LIKE remade_before INCLUDING ALL);
		INSERT INTO `+table+` OVERRIDING SYSTEM VALUE SELECT * FROM remade_before;
		DROP TABLE remade_before CASCADE`)
}

// outside is a connection beside the store's, for a test that holds rows.
func (b *lab) outside() *pgx.Conn {
	b.t.Helper()
	conn, err := pgx.ConnectConfig(context.Background(), b.st.Pool().Config().ConnConfig)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// waiting returns once so many wait for a lock.
func (b *lab) waiting(on *pgx.Conn, many int) {
	b.t.Helper()
	for began, waiting := time.Now(), 0; waiting < many; time.Sleep(5 * time.Millisecond) {
		if err := on.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			b.t.Fatal(err)
		}
		if time.Since(began) > 10*time.Second {
			b.t.Fatal("they never waited")
		}
	}
}

// pauses are the pauses, each automation's by whom.
func (b *lab) pauses() string {
	b.t.Helper()
	var is string
	scan(b.t, b.st, &is, `SELECT coalesce(string_agg(name || ':' || by_kind, ' ' ORDER BY name, by_kind), '') FROM automation_pauses`)
	return is
}

func TestARestoreIsDealtWithOnce(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	code := flowText("  - id: a\n    kind: action\n    command: catalog do\n")
	going := approved(t, b.st, "own.going", code)
	approved(t, b.st, "own.idle", code)
	id := begin(t, b.st, going)
	// One that another paused keeps that pause beside the restore's.
	exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at) VALUES ('own.idle', 'admin', '', 'x', now())`)
	run, ok, err := b.st.TakeUp(ctx, "before", nil)
	if err != nil || ok {
		t.Fatalf("a run that has not begun is taken up: %v %v %v", run, ok, err)
	}
	placed, _, ok, err := b.st.TakePlace(ctx, "before", nil)
	if err != nil || !ok || placed.ID != id {
		t.Fatalf("no place: %v %v %v", placed, ok, err)
	}

	b.putBack()
	// Nothing begins, is taken up, is given a place or is written to.
	err = b.st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
		_, _, err := Begin(tx, going)
		return err
	})
	if !errors.Is(err, store.ErrRestored) {
		t.Errorf("a run begins in a restored database: %v", err)
	}
	exec(t, b.st, `UPDATE automation_runs SET held_at = NULL`)
	if run, ok, err := b.st.TakeUp(ctx, "after", nil); ok || err != nil {
		t.Errorf("a run is taken up in a restored database: %v %v", run, err)
	}
	err = b.st.WriteRun(ctx, placed, nil)
	if !errors.Is(err, store.ErrHoldLost) {
		t.Errorf("a run is written to in a restored database: %v", err)
	}
	exec(t, b.st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, started_by, began_at, last_entry, state, waits_for, asked_at)
		SELECT 'waiting', automation, version, approval, flow, 9, start, started_by, began_at, 1, 'waiting', 'place', began_at FROM automation_runs WHERE id = $1`, id)
	if run, _, ok, err := b.st.TakePlace(ctx, "after", nil); ok || err != nil {
		t.Errorf("a place is given in a restored database: %v %v", run, err)
	}

	// Many at once deal with it once. The automations are held until two of
	// them wait for a lock, so that they are at it together.
	holding, watching := b.outside(), b.outside()
	hold, err := holding.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `SELECT 1 FROM automations FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	var met atomic.Int32
	var all sync.WaitGroup
	for range 8 {
		all.Add(1)
		go func() {
			defer all.Done()
			if _, was, err := Meet(ctx, b.st); err != nil {
				t.Error(err)
			} else if was {
				met.Add(1)
			}
		}()
	}
	b.waiting(watching, 2)
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	all.Wait()
	if met.Load() != 1 {
		t.Errorf("the restore was dealt with %d times", met.Load())
	}
	var runs string
	scan(t, b.st, &runs, `SELECT string_agg(state || '/' || reason || '/' || (ended_at IS NOT NULL)::text || '/' || place::text, ' ' ORDER BY number) FROM automation_runs`)
	if want := "stopped/restored/true/false stopped/restored/true/false"; runs != want {
		t.Errorf("the runs are %s", runs)
	}
	if got, want := b.pauses(), "own.going:restore own.idle:admin own.idle:restore"; got != want {
		t.Errorf("the pauses are %s, want %s", got, want)
	}
	if got := held(t, b.st, id).State; got.Ended != "stopped" || got.Reason != "restored" {
		t.Errorf("by its log the run is %s, %s", got.Ended, got.Reason)
	}
	// Written anew, and a second look does nothing.
	if b.meet() {
		t.Error("the restore was met again")
	}
	if fmt.Sprint(b.pauses()) != "own.going:restore own.idle:admin own.idle:restore" {
		t.Error("a second look paused again")
	}
	begin(t, b.st, going)
}

func TestWhatIsARestoreAtTheFirstLook(t *testing.T) {
	b := newLab(t)
	// No numbers, no approval and no run: the first start.
	exec(t, b.st, `DELETE FROM automation_home`)
	exec(t, b.st, `INSERT INTO automations (name, origin, title, created_at) VALUES ('own.new', 'own', 'new', now())`)
	if b.meet() || b.pauses() != "" {
		t.Fatalf("a first start was taken for a restore: %s", b.pauses())
	}
	if b.meet() {
		t.Fatal("and the look after it")
	}
	// No numbers, but an approval: an installation from before the numbers,
	// or a set of one, so a restore.
	approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	exec(t, b.st, `DELETE FROM automation_home`)
	if !b.meet() {
		t.Fatal("an approval without numbers was taken for a first start")
	}
	if got := b.pauses(); got != "own.new:restore own.sample:restore" {
		t.Errorf("the pauses are %s", got)
	}
	// What was written is the server's number with the others.
	var written bool
	scan(t, b.st, &written, `SELECT system_id <> '' AND system_id = automation_server() FROM automation_home`)
	if !written {
		t.Error("the server's number is not written")
	}
}

// Each of the numbers alone tells a restore.
func TestEachNumberTellsARestore(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	for _, column := range []string{"database_oid", "table_oid", "runs_oid", "approvals_oid", "system_id"} {
		exec(t, b.st, `UPDATE automation_home SET `+column+` = '1'`)
		if !b.meet() {
			t.Errorf("another %s is no restore", column)
		}
	}
}

// A clean restore of a set from before the numbers leaves them as they are and
// makes the other tables anew.
func TestATableMadeAnewIsARestore(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	for _, table := range []string{"automation_approvals", "automation_runs", "automation_home"} {
		b.remade(table)
		if !b.meet() {
			t.Errorf("%s made anew is no restore", table)
		}
		if b.meet() {
			t.Errorf("%s: met again", table)
		}
	}
}

// A removed automation gets no pause.
func TestARestorePausesNoRemovedOne(t *testing.T) {
	b := newLab(t)
	code := flowText("  - id: a\n    kind: action\n    command: catalog do\n")
	approved(t, b.st, "own.sample", code)
	approved(t, b.st, "own.removed", code)
	exec(t, b.st, `UPDATE automations SET removed_at = clock_timestamp() WHERE name = 'own.removed'`)
	b.putBack()
	if !b.meet() || b.pauses() != "own.sample:restore" {
		t.Errorf("the pauses are %s", b.pauses())
	}
}

// Until a restore is dealt with, no run of before it goes on for a pass.
func TestNoRunGoesOnForAPassAfterARestore(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	id := begin(t, b.st, approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n")))
	going := func() bool {
		t.Helper()
		going, err := b.st.RunGoing(ctx, id, "own.sample")
		if err != nil {
			t.Fatal(err)
		}
		return going
	}
	if !going() {
		t.Fatal("the run does not go on")
	}
	b.putBack()
	if going() {
		t.Error("a run of before a restore goes on")
	}
}

// Dealing with a restore takes the automations before their runs, as every
// change of the two does.
func TestARestoreTakesTheAutomationsFirst(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	begin(t, b.st, approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n")))
	b.putBack()
	holding, watching := b.outside(), b.outside()
	hold, err := holding.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `SELECT 1 FROM automations FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	met := make(chan error, 1)
	go func() {
		_, _, err := Meet(ctx, b.st)
		met <- err
	}()
	b.waiting(watching, 1)
	if _, err := hold.Exec(ctx, `SELECT 1 FROM automation_runs WHERE ended_at IS NULL FOR UPDATE NOWAIT`); err != nil {
		t.Errorf("the restore holds runs before it has the automations: %v", err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-met; err != nil {
		t.Fatal(err)
	}
}

// quietLoop is a loop that nothing runs, to take a step of it alone.
func (b *lab) quietLoop() *Loop {
	return New(Config{Store: b.st, Gate: NewGate(), Zone: time.UTC,
		Settings: func(flow.Definition, string) map[string]any { return M{} },
		Changed: func(context.Context) func(string, flow.Definition) []string {
			return func(string, flow.Definition) []string { return nil }
		}})
}

// After a restore, met by the loop or by another, what it knew of the database
// is read again; a server's number that was filled in is no restore.
func TestTheLoopForgetsWhatItKnewAfterARestore(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	l := b.quietLoop()
	look := func() {
		t.Helper()
		if err := l.home(); err != nil {
			t.Fatal(err)
		}
	}
	look()
	for what, restored := range map[string]func(){
		"met by the loop": func() { b.remade("automation_home") },
		"met by another": func() {
			b.remade("automation_home")
			if !b.meet() {
				t.Fatal("no restore")
			}
		},
	} {
		idle, busy := &holding{}, &holding{busy: true}
		l.known[1], l.minute, l.runs = &approval{}, time.Now(), map[*holding]bool{idle: true, busy: true}
		restored()
		look()
		if len(l.known) != 0 || !l.minute.IsZero() || len(l.runs) != 1 || !l.runs[busy] {
			t.Errorf("%s: it knows %d approvals, the minute %v, %d runs", what, len(l.known), l.minute, len(l.runs))
		}
	}
	// The numbers as they were seen without the server's.
	l.stands = l.stands[:strings.LastIndex(l.stands, " ")+1]
	l.known[1], l.minute = &approval{}, time.Now()
	look()
	if len(l.known) != 1 || l.minute.IsZero() {
		t.Error("the server's number filled in was taken for a restore")
	}
}

// Where the look for a restore fails, the turn goes no further.
func TestALoopWaitsForTheLookForARestore(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	exec(t, b.st, `CREATE FUNCTION no_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no pause'; END $$;
		CREATE TRIGGER no_pause BEFORE INSERT ON automation_pauses EXECUTE FUNCTION no_pause()`)
	b.putBack()
	l := b.quietLoop()
	l.turn()
	if !l.minute.IsZero() {
		t.Error("the schedules were looked at though the restore was not dealt with")
	}
}

// A minute whose start a restore refused is looked at again.
func TestAMinuteARestoreRefusedIsLookedAtAgain(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.sample", "flow: 1\ntitle: sample\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: a\n"+
		"  - id: every\n    kind: schedule\n    cron: \"* * * * *\"\n    next: a\n\nsteps:\n  - id: a\n    kind: action\n    command: catalog do\n")
	b.putBack()
	l := b.quietLoop()
	if err := l.times(); err != nil || !l.minute.IsZero() {
		t.Errorf("the minute %v, %v", l.minute, err)
	}
	var runs int
	scan(t, b.st, &runs, `SELECT count(*) FROM automation_runs`)
	if runs != 0 {
		t.Errorf("%d runs began", runs)
	}
	// And the start is one of this minute once the database is at home.
	b.meet()
	exec(t, b.st, `DELETE FROM automation_pauses`)
	if err := l.times(); err != nil || l.minute.IsZero() {
		t.Errorf("after it: the minute %v, %v", l.minute, err)
	}
	scan(t, b.st, &runs, `SELECT count(*) FROM automation_runs`)
	if runs != 1 {
		t.Errorf("%d runs began", runs)
	}
}

// A table that is cleaned or written anew, an index built anew and a new
// connection leave the numbers as they are.
func TestWhatIsNoRestore(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	var file, after string
	scan(t, b.st, &file, `SELECT pg_relation_filenode('automation_home')::text`)
	for _, q := range []string{`VACUUM FULL automation_home`, `REINDEX TABLE automation_home`, `CLUSTER automation_home USING automation_home_pkey`,
		`VACUUM FULL automation_runs`, `VACUUM FULL automation_approvals`, `REINDEX TABLE automation_runs`,
		`ALTER TABLE automation_home ALTER COLUMN system_id TYPE varchar`, `ALTER TABLE automation_home ALTER COLUMN system_id TYPE text`,
		`ANALYZE`} {
		exec(t, b.st, q)
		if b.meet() {
			t.Errorf("%s was taken for a restore", q)
		}
	}
	scan(t, b.st, &after, `SELECT pg_relation_filenode('automation_home')::text`)
	if file == after {
		t.Fatal("the table was not written anew, so this shows nothing")
	}
	b.st = labStore(t, "")
	if b.meet() || b.pauses() != "" {
		t.Errorf("a new connection: %s", b.pauses())
	}
}

// Where the role may not read the server's number it is left out, and nothing
// stops.
func TestTheServersNumberIsLeftOut(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	exec(t, b.st, `DO $$ BEGIN CREATE ROLE zaentrum_test_lowly; EXCEPTION WHEN duplicate_object THEN NULL; END $$`)
	exec(t, b.st, `REVOKE EXECUTE ON FUNCTION pg_control_system() FROM PUBLIC;
		GRANT USAGE ON SCHEMA public TO zaentrum_test_lowly; GRANT SELECT ON automation_home TO zaentrum_test_lowly`)
	conn, err := b.st.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SET ROLE zaentrum_test_lowly`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.Exec(ctx, `RESET ROLE`) }()
	var server string
	var home bool
	if err := conn.QueryRow(ctx, `SELECT automation_server(), automation_at_home()`).Scan(&server, &home); err != nil {
		t.Fatal(err)
	}
	if server != "" || !home {
		t.Errorf("without the right to read it the server is %q, and the database at home %v", server, home)
	}
	// Written without it, it is compared without it, whatever is read later.
	exec(t, b.st, `UPDATE automation_home SET system_id = ''`)
	if b.meet() {
		t.Error("numbers written without the server's were taken for a restore")
	}
	// Read again, it is filled in.
	var filled bool
	scan(t, b.st, &filled, `SELECT system_id <> '' AND system_id = automation_server() FROM automation_home`)
	if !filled {
		t.Error("the server's number is not filled in")
	}
	// Filled in, they are the numbers of before: the loop and the alerts take
	// it for no restore. They are written as one text, the server's last.
	now, _, err := Meet(ctx, b.st)
	if err != nil {
		t.Fatal(err)
	}
	before := now[:strings.LastIndex(now, " ")+1]
	if !store.SameHome(before, now) || store.SameHome(now, before) || store.SameHome(before, "1"+now) {
		t.Errorf("before the number was filled in %q, after %q", before, now)
	}
	// Not where another number is another one: that is a restore.
	approved(t, b.st, "own.sample", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	exec(t, b.st, `UPDATE automation_home SET system_id = '', database_oid = '1'`)
	if !b.meet() {
		t.Error("another database without the server's number was no restore")
	}
}

// A restore while the runner runs: what the old runs' calls still answer is not
// written.
func TestARestoreWhileTheRunnerRuns(t *testing.T) {
	b := newLab(t)
	called, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	b.svc.send = func(ctx context.Context, c Calling) *Outcome {
		if c.Automation == "own.calls" {
			once.Do(func() { close(called) })
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return &Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	calls := approved(t, b.st, "own.calls", flowText("  - id: a\n    kind: action\n    command: catalog do\n"))
	waits := approved(t, b.st, "own.waits", flowText("  - id: a\n    kind: wait\n    for: 24h\n    next: c\n  - id: c\n    kind: action\n    command: catalog do\n"))
	waiting := begin(t, b.st, waits)
	calling := begin(t, b.st, calls)
	loop := b.startAt(pace{look: quick.look, keep: quick.keep, read: quick.read, one: quick.one, calls: quick.calls, end: quick.end}, labStore(t, ""), nil)
	<-called
	b.is("the other waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, waiting)
	b.putBack()
	b.is("both ended", `SELECT count(*) = 2 FROM automation_runs WHERE state = 'stopped' AND reason = 'restored'`)
	var last int
	scan(t, b.st, &last, `SELECT last_entry FROM automation_runs WHERE id = $1`, calling)
	close(release)
	loop.stop()
	var entries int
	var answers int
	scan(t, b.st, &entries, `SELECT count(*) FROM automation_run_log WHERE run = $1`, calling)
	scan(t, b.st, &answers, `SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'answer'`, calling)
	if entries != last || answers != 0 {
		t.Errorf("after the restore the log has %d entries and %d answers, of %d", entries, answers, last)
	}
	held(t, b.st, calling)
	held(t, b.st, waiting)
}
