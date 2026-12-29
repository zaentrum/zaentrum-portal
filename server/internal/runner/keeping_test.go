package runner

import (
	"context"
	"fmt"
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
