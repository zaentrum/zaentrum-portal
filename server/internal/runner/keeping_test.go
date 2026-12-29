package runner

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What is kept of the runs after their end.

// ran begins a run of the automation whose answer is long and waits for its end,
// or, where waits is set, until it waits for the clock.
func (b *lab) ran(name, answer string, waits, fails bool) string {
	b.t.Helper()
	code := "  - id: a\n    kind: action\n    command: catalog do\n"
	switch {
	case waits:
		code += "    next: w\n  - id: w\n    kind: wait\n    for: 24h\n"
	case fails:
		code += "    next: e\n  - id: e\n    kind: end\n    outcome: failed\n    reason: refused\n"
	}
	b.svc.mu.Lock()
	b.svc.say = func(Calling) Outcome { return Outcome{Kind: Answered, Answer: answer} }
	b.svc.mu.Unlock()
	id := begin(b.t, b.st, approved(b.t, b.st, name, flowText(code)))
	if waits {
		b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
	} else {
		b.is("it ended", `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
	}
	return id
}

// answers is how long a run's answer is kept, and how long it was: "" for a run
// that has none.
func (b *lab) answers(id string) string {
	b.t.Helper()
	var is string
	scan(b.t, b.st, &is, `SELECT coalesce(string_agg(octet_length(body)::text || '/' || size::text, ' '), '')
		FROM automation_run_texts WHERE run = $1 AND part = 'answer'`, id)
	return is
}

// ended sets a run's end back.
func (b *lab) endedAgo(id string, ago time.Duration) {
	b.t.Helper()
	exec(b.t, b.st, `UPDATE automation_runs SET ended_at = clock_timestamp() - make_interval(secs => $2) WHERE id = $1`, id, ago.Seconds())
}

func (b *lab) keep(days int) store.KeptLog {
	b.t.Helper()
	done, ran, err := b.st.KeepRunLog(context.Background(), days)
	if err != nil || !ran {
		b.t.Fatal(ran, err)
	}
	return done
}

// there says which of the runs still are, with anything of theirs.
func (b *lab) there(ids ...string) string {
	b.t.Helper()
	out := []string{}
	for _, id := range ids {
		var is string
		scan(b.t, b.st, &is, `SELECT format('%s/%s/%s',
			(SELECT count(*) FROM automation_runs WHERE id = $1),
			(SELECT least(count(*), 1) FROM automation_run_log WHERE run = $1),
			(SELECT least(count(*), 1) FROM automation_run_texts WHERE run = $1))`, id)
		out = append(out, is)
	}
	return strings.Join(out, " ")
}

const day = 24 * time.Hour

// An answer is whole until its run ended, and 7 days more where it failed; then
// 64 KiB of it stay, cut at a sign's end, with its size.
func TestAnswersAreCut(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	// 50,000 signs of 2 bytes, after three of 1: a sign lies over the 64 KiB.
	long := `"ab` + strings.Repeat("é", 50000) + `"`
	whole := fmt.Sprintf("%d/%d", len(long), len(long))
	short := fmt.Sprintf("%d/%d", 65536-1, len(long))
	going, done, failed := b.ran("own.going", long, true, false), b.ran("own.done", long, false, false), b.ran("own.failed", long, false, true)
	for name, id := range map[string]string{"going": going, "done": done, "failed": failed} {
		if is := b.answers(id); is != whole {
			t.Fatalf("%s: %s", name, is)
		}
	}
	b.keep(90)
	if is := []string{b.answers(going), b.answers(done), b.answers(failed)}; fmt.Sprint(is) != fmt.Sprint([]string{whole, short, whole}) {
		t.Errorf("after the first pass: %v", is)
	}
	b.endedAgo(failed, 7*day-time.Minute)
	b.keep(90)
	if is := b.answers(failed); is != whole {
		t.Errorf("a failed one before 7 days: %s", is)
	}
	b.endedAgo(failed, 7*day+time.Minute)
	if done := b.keep(90); done.Cut != 1 {
		t.Errorf("cut %d", done.Cut)
	}
	if is := []string{b.answers(going), b.answers(failed)}; fmt.Sprint(is) != fmt.Sprint([]string{whole, short}) {
		t.Errorf("after 7 days: %v", is)
	}
	var body string
	if scan(t, b.st, &body, `SELECT body FROM automation_run_texts WHERE run = $1 AND part = 'answer'`, done); body != long[:65535] {
		t.Errorf("it kept %d bytes, ending %q", len(body), body[len(body)-4:])
	}
	// Nothing is cut a second time.
	if again := b.keep(90); again.Cut != 0 {
		t.Errorf("cut again: %d", again.Cut)
	}
}

// The cut is at a sign's end, however many bytes of it lie past the 64 KiB.
func TestAnswersAreCutAtASign(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	exec(t, st, `INSERT INTO automation_run_flows (sum, code, declared) VALUES ('s', '', '{}')`)
	// A sign of 4 bytes after 0 to 3 bytes of 1: 0 to 3 of it lie before the
	// edge; and one of 3 bytes.
	for i, text := range []string{
		strings.Repeat("𝄞", 20000), "a" + strings.Repeat("𝄞", 20000), "ab" + strings.Repeat("𝄞", 20000), "abc" + strings.Repeat("𝄞", 20000),
		strings.Repeat("€", 30000), strings.Repeat("x", 65536), strings.Repeat("x", 65537),
	} {
		id := fmt.Sprint("run", i)
		exec(t, st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at)
			VALUES ($1, 'own.a', 1, 1, 's', 1, 'by-hand', now(), 1, 'done', now())`, id)
		exec(t, st, `INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, 1, now(), 'step', 1, '{}')`, id)
		exec(t, st, `INSERT INTO automation_run_texts (run, number, part, size, body) VALUES ($1, 1, 'answer', $2, $3)`, id, len(text), text)
		if _, _, err := st.KeepRunLog(ctx, 90); err != nil {
			t.Fatal(err)
		}
		var body string
		scan(t, st, &body, `SELECT body FROM automation_run_texts WHERE run = $1`, id)
		most := min(len(text), 65536)
		for most < len(text) && !utf8.RuneStart(text[most]) {
			most--
		}
		if body != text[:most] {
			t.Errorf("%d: %d bytes of %d are kept, want %d", i, len(body), len(text), most)
		}
	}
}

// endedRun writes a run that ended done now, with one entry.
func endedRun(t *testing.T, st *store.Store, id string) {
	t.Helper()
	exec(t, st, `INSERT INTO automation_run_flows (sum, code, declared) VALUES ('s', '', '{}') ON CONFLICT DO NOTHING`)
	exec(t, st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at)
		VALUES ($1, 'own.a', 1, 1, 's', 1, 'by-hand', now(), 1, 'done', now())`, id)
	exec(t, st, `INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, 1, now(), 'step', 1, '{}')`, id)
}

// A run that ended done stays while a failed run of its automation is kept
// that began before it and ended after it, and goes with that one.
func TestADoneRunStaysBesideAFailedOne(t *testing.T) {
	st := runnerStore(t)
	// run is kept, began and ended so many days ago.
	run := func(id, state string, began, ended int) {
		t.Helper()
		endedRun(t, st, id)
		exec(t, st, `UPDATE automation_runs SET state = $2, began_at = now() - make_interval(days => $3),
			ended_at = now() - make_interval(days => $4) WHERE id = $1`, id, state, began, ended)
	}
	there := func() (is string) {
		t.Helper()
		if _, err := st.Pool().Exec(context.Background(), `UPDATE automation_keeping SET at = '-infinity'`); err != nil {
			t.Fatal(err)
		}
		if _, ran, err := st.KeepRunLog(context.Background(), 30); err != nil || !ran {
			t.Fatal(ran, err)
		}
		scan(t, st, &is, `SELECT coalesce(string_agg(id, ' ' ORDER BY id), '') FROM automation_runs`)
		return is
	}
	run("failed", "failed", 50, 20)
	run("done", "done", 45, 40)
	// One that began before the failed one, and one that didn't end as done,
	// stay no longer than others.
	run("before", "done", 60, 40)
	run("stopped", "stopped", 45, 40)
	if got := there(); got != "done failed" {
		t.Errorf("kept: %s", got)
	}
	exec(t, st, `UPDATE automation_runs SET ended_at = now() - interval '31 days' WHERE id = 'failed'`)
	if got := there(); got != "done" && got != "" {
		t.Errorf("once the failed one went: %s", got)
	}
	if got := there(); got != "" {
		t.Errorf("at the pass after: %s", got)
	}
}

// Every long text is cut, whatever it is of; none of a run that goes on.
func TestEveryLongTextIsCut(t *testing.T) {
	st := runnerStore(t)
	endedRun(t, st, "ended")
	endedRun(t, st, "going")
	exec(t, st, `UPDATE automation_runs SET ended_at = NULL, state = 'running' WHERE id = 'going'`)
	long := strings.Repeat("x", 70000)
	exec(t, st, `INSERT INTO automation_run_texts (run, number, part, size, body)
		SELECT r.id, 1, p, $1, $2 FROM automation_runs r, unnest(ARRAY['given', 'plan', 'request', 'answer', 'input', 'settings']) p`, len(long), long)
	if _, ran, err := st.KeepRunLog(context.Background(), 90); err != nil || !ran {
		t.Fatal(ran, err)
	}
	var is string
	scan(t, st, &is, `SELECT string_agg(run || ' ' || part || ' ' || octet_length(body), ', ' ORDER BY run, part) FROM automation_run_texts`)
	want := "ended answer 65536, ended given 65536, ended input 65536, ended plan 65536, ended request 65536, ended settings 65536, " +
		"going answer 70000, going given 70000, going input 70000, going plan 70000, going request 70000, going settings 70000"
	if is != want {
		t.Errorf("kept\n%s\nwant\n%s", is, want)
	}
}

// A notice goes 90 days after it was last told, and the time of a telling once
// it counts no more; and a pass gives its lock back.
func TestOldNoticesAndCountsGo(t *testing.T) {
	st := runnerStore(t)
	exec(t, st, `INSERT INTO automation_notices (automation, title, step, shows, path, since, at)
		SELECT 'own.a', t, 's', '[]', t, now() - ago, now() - ago FROM (VALUES
			('young', interval '89 days'), ('old', interval '91 days')) x (t, ago)`)
	exec(t, st, `INSERT INTO automation_told (automation, at)
		VALUES ('counted', now() - interval '59 minutes'), ('past', now() - interval '61 minutes')`)
	if _, ran, err := st.KeepRunLog(context.Background(), 90); err != nil || !ran {
		t.Fatal(ran, err)
	}
	var is string
	scan(t, st, &is, `SELECT format('%s, %s', (SELECT string_agg(title, ' ') FROM automation_notices),
		(SELECT string_agg(automation, ' ') FROM automation_told))`)
	if is != "young, counted" {
		t.Errorf("left: %s", is)
	}
	var held int
	scan(t, st, &held, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`)
	if held != 0 {
		t.Errorf("%d locks are held after the pass", held)
	}
}

// A step of a pass that fails leaves the others to do theirs.
func TestKeepingGoesOnPastAStepThatFails(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	endedRun(t, st, "ended")
	long := strings.Repeat("x", 70000)
	exec(t, st, `INSERT INTO automation_run_texts (run, number, part, size, body) VALUES ('ended', 1, 'answer', $1, $2)`, len(long), long)
	oldNotice := `INSERT INTO automation_notices (automation, title, step, shows, path, since, at)
		VALUES ('own.a', 'old', 's', '[]', 't', now() - interval '91 days', now() - interval '91 days')`
	exec(t, st, oldNotice)
	exec(t, st, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$`)
	left := func() (is string) {
		t.Helper()
		scan(t, st, &is, `SELECT format('%s notices, %s bytes', (SELECT count(*) FROM automation_notices),
			(SELECT octet_length(body) FROM automation_run_texts))`)
		return is
	}
	// The texts can't be cut: the notices go all the same.
	exec(t, st, `CREATE TRIGGER refuse BEFORE UPDATE ON automation_run_texts FOR EACH ROW EXECUTE FUNCTION refuse()`)
	if _, ran, err := st.KeepRunLog(ctx, 90); err == nil || !ran {
		t.Error("the pass said nothing of it", ran, err)
	}
	if is := left(); is != "0 notices, 70000 bytes" {
		t.Errorf("with texts that can't be cut: %s", is)
	}
	// And the other way round.
	exec(t, st, `DROP TRIGGER refuse ON automation_run_texts`)
	exec(t, st, oldNotice)
	exec(t, st, `CREATE TRIGGER refuse BEFORE DELETE ON automation_notices FOR EACH ROW EXECUTE FUNCTION refuse()`)
	if _, ran, err := st.KeepRunLog(ctx, 90); err == nil || !ran {
		t.Error("the pass said nothing of it", ran, err)
	}
	if is := left(); is != "1 notices, 65536 bytes" {
		t.Errorf("with notices that can't go: %s", is)
	}
}

// Migration 027 applied again, as by a portal-api that has no more than that
// one, leaves the log as it was: what keeping marks still goes. Without the
// column of 028 a run still takes its entries with it, and a kept one's stay.
func TestMigration027PutsNoOlderBodyBack(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	older, err := os.ReadFile("../../db/migrations/027_automation_runs.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, st, string(older))
	endedRun(t, st, "old")
	exec(t, st, `UPDATE automation_runs SET ended_at = now() - interval '100 days'`)
	done, ran, err := st.KeepRunLog(ctx, 90)
	if err != nil || !ran || done.Entries != 1 || done.Runs != 1 {
		t.Fatal(ran, err, done)
	}
	exec(t, st, `ALTER TABLE automation_runs DROP COLUMN swept CASCADE`)
	endedRun(t, st, "kept")
	endedRun(t, st, "gone")
	exec(t, st, `DELETE FROM automation_runs WHERE id = 'gone'`)
	if _, err := st.Pool().Exec(ctx, `DELETE FROM automation_run_log WHERE run = 'kept'`); err == nil {
		t.Error("an entry of a kept run went")
	}
}

// A run goes so many days after its end, with all that is its own; one that
// goes on never does, and the database refuses to lose an entry of one.
func TestRunsGo(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	going, old, young := b.ran("own.going", `{"n":1}`, true, false), b.ran("own.old", `{"n":1}`, false, false), b.ran("own.young", `{"n":1}`, false, false)
	removed := b.ran("own.removed", `{"n":1}`, false, false)
	exec(t, b.st, `UPDATE automations SET removed_at = clock_timestamp() WHERE name = 'own.removed'`)
	// The run that goes on began long ago.
	exec(t, b.st, `UPDATE automation_runs SET began_at = began_at - interval '1000 days' WHERE id = $1`, going)
	b.endedAgo(old, 30*day+time.Minute)
	b.endedAgo(young, 30*day-time.Minute)
	b.endedAgo(removed, 29*day)
	exec(t, b.st, `INSERT INTO automation_run_stops (run, by_name, at) VALUES ($1, 'first', clock_timestamp())`, old)
	exec(t, b.st, `INSERT INTO automation_times (automation, start, at, run) VALUES ('own.old', 'nightly', clock_timestamp() - interval '31 days', $1),
		('own.going', 'nightly', clock_timestamp() - interval '900 days', $2), ('own.old', 'nightly', clock_timestamp() - interval '1 day', NULL)`, old, going)
	b.keep(90)
	if is := b.there(going, old, young, removed); is != "1/1/1 1/1/1 1/1/1 1/1/1" {
		t.Fatalf("kept 90 days: %s", is)
	}
	// Fewer days take effect at the next pass.
	done := b.keep(30)
	if is := b.there(going, old, young, removed); is != "1/1/1 0/0/0 1/1/1 1/1/1" || done.Runs != 1 || done.Entries == 0 {
		t.Errorf("kept 30 days: %s, %+v", is, done)
	}
	var left string
	scan(t, b.st, &left, `SELECT format('%s %s %s', (SELECT count(*) FROM automation_run_stops), (SELECT count(*) FROM automation_times),
		(SELECT count(*) FROM automation_run_flows))`)
	// The stop went with its run, and the time of 31 days ago; the flows that
	// runs run stay, one of the run that waits and one of the two that ended.
	if left != "0 2 2" {
		t.Errorf("stops, times and flows: %s", left)
	}

	// The database holds to it, whoever asks.
	for what, q := range map[string]string{
		"mark one that goes on":     `UPDATE automation_runs SET swept = true WHERE id = '` + going + `'`,
		"delete an entry of one":    `DELETE FROM automation_run_log WHERE run = '` + going + `'`,
		"delete one of a kept run":  `DELETE FROM automation_run_log WHERE run = '` + young + `'`,
		"change an entry of a kept": `UPDATE automation_run_log SET entry = '{}' WHERE run = '` + young + `'`,
	} {
		if _, err := b.st.Pool().Exec(context.Background(), q); err == nil {
			t.Errorf("the database let %s", what)
		}
	}
}

// A log longer than a piece goes a piece at a time, and a pass is made once in
// its time by one.
func TestKeepingGoesInPieces(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	exec(t, st, `INSERT INTO automation_run_flows (sum, code, declared) VALUES ('s', '', '{}')`)
	exec(t, st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at)
		SELECT 'run' || n, 'own.a', 1, 1, 's', 1, 'by-hand', now(), 1200, 'done', now() - interval '100 days' FROM generate_series(1, 3) n`)
	exec(t, st, `INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		SELECT r.id, n, now(), 'step', 1, '{}' FROM automation_runs r, generate_series(1, 1200) n`)
	done, ran, err := st.KeepRunLog(ctx, 90)
	if err != nil || !ran || done.Runs != 3 || done.Entries != 3600 {
		t.Fatal(ran, err, done)
	}
	// 1 to mark, 4 of the entries, 1 of the runs, 1 of the flows.
	if done.Pieces != 7 {
		t.Errorf("%d pieces", done.Pieces)
	}
	for i, want := range []bool{true, false} {
		if due, err := st.KeepingDue(ctx, time.Hour); err != nil || due != want {
			t.Errorf("due %d: %v %v", i, due, err)
		}
	}
	exec(t, st, `UPDATE automation_keeping SET at = at - interval '1 hour'`)
	if due, err := st.KeepingDue(ctx, time.Hour); err != nil || !due {
		t.Errorf("an hour on: %v %v", due, err)
	}
}

// Two that go through it at once: one does.
func TestOnePassAtATime(t *testing.T) {
	st, ctx := runnerStore(t), context.Background()
	conn, err := st.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(0x6b656570696e67)); err != nil {
		t.Fatal(err)
	}
	if _, ran, err := st.KeepRunLog(ctx, 90); err != nil || ran {
		t.Error("a second one ran", ran, err)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, int64(0x6b656570696e67)); err != nil {
		t.Fatal(err)
	}
	if _, ran, err := st.KeepRunLog(ctx, 90); err != nil || !ran {
		t.Error("the next one didn't", ran, err)
	}
}
