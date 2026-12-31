package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The tests of flows (migration 035). A test has the log of a run and is none:
// nothing here writes a run's table, and nothing that reads runs reads these.

const (
	// mostTests is how many tests go on at once, over every portal-api.
	mostTests = 3
	// testDead is how long a portal-api may say nothing of a test it has: then it
	// is gone, and the test over. It says something every few seconds.
	testDead = `interval '60 seconds'`
	// testsKept is how long a test is there after its end.
	testsKept = `interval '1 day'`
	// testsLock is the advisory lock tests begin under, one after another.
	testsLock int64 = 0x7a61656e74657374 // "zaentest"
)

// deadEnd is the last entry of a test whose portal-api is gone, as the runner
// writes an end.
const deadEnd = `{"reason":"runner-stopped","state":"failed"}`

// ErrTestsFull is why no test begins: as many go on as may.
var ErrTestsFull = errors.New("as many tests go on as may")

// TestGoesOnError is why an admin begins no other test: that one goes on.
type TestGoesOnError struct{ ID string }

func (e *TestGoesOnError) Error() string { return "a test of this admin goes on: " + e.ID }

// NewTest is a test as it is begun.
type NewTest struct {
	ID, Automation string
	Version        int // 0: the draft, of that Revision
	Revision       int64
	Code, Declared string
	Start, FromRun string
	BySub, ByName  string
	HeldBy         string
	Lasts          time.Duration
	// First makes its first entry, for the time it begins at.
	First func(at time.Time) RunEntry
}

// endsTests ends the tests that where holds of, as state and reason, with the
// entry $1: in one statement, so that a test has an end in its log exactly where
// its row says so.
func endsTests(state, reason, by, where string) string {
	return `WITH over AS (
		UPDATE automation_tests SET ended_at = clock_timestamp(), last_entry = last_entry + 1, state = ` + state + `, reason = ` + reason + `, stopped_by = ` + by + `
		WHERE ended_at IS NULL AND ` + where + ` RETURNING id, last_entry, ended_at)
	INSERT INTO automation_test_log (run, number, at, kind, entry) SELECT id, last_entry, ended_at, 'end', $1 FROM over`
}

var endDeadTests = endsTests(`'failed'`, `'runner-stopped'`, `''`, `held_at < clock_timestamp() - `+testDead)

// EndDeadTests ends the tests whose portal-api is gone.
func (s *Store) EndDeadTests(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, endDeadTests, deadEnd)
	return err
}

// EndAllTests ends every test that goes on.
func (s *Store) EndAllTests(ctx context.Context, state, reason, entry string) (int64, error) {
	tag, err := s.pool.Exec(ctx, endsTests(`$2`, `$3`, `''`, `true`), entry, state, reason)
	return tag.RowsAffected(), err
}

// EndTest ends a test, whoever has it: nothing is written to it after, and no
// pass is signed for it. ended is false where it had ended, or there is none.
func (s *Store) EndTest(ctx context.Context, id, state, reason, by, entry string) (ended bool, err error) {
	tag, err := s.pool.Exec(ctx, endsTests(`$2`, `$3`, `$4`, `id = $5`), entry, state, reason, by, id)
	return tag.RowsAffected() == 1, err
}

// BeginTest begins a test: one for each admin, and few in all, whichever
// portal-api has them.
func (s *Store) BeginTest(ctx context.Context, t NewTest) (at time.Time, err error) {
	err = s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, testsLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, endDeadTests, deadEnd); err != nil {
			return err
		}
		var going int
		var own string
		if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(max(id) FILTER (WHERE by_sub = $1), '') FROM automation_tests WHERE ended_at IS NULL`,
			t.BySub).Scan(&going, &own); err != nil {
			return err
		}
		switch {
		case own != "":
			return &TestGoesOnError{own}
		case going >= mostTests:
			return ErrTestsFull
		}
		if err := tx.QueryRow(ctx, `INSERT INTO automation_tests (id, automation, version, revision, code, declared, start, from_run, by_sub, by_name,
				began_at, until, held_by, held_at, last_entry, state)
			SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, n, n + make_interval(secs => $11), $12, n, 1, 'running' FROM (SELECT clock_timestamp() AS n) x
			RETURNING began_at`, t.ID, t.Automation, t.Version, t.Revision, t.Code, t.Declared, t.Start, t.FromRun, t.BySub, t.ByName,
			t.Lasts.Seconds(), t.HeldBy).Scan(&at); err != nil {
			return err
		}
		return addTestEntries(ctx, tx, t.ID, []RunEntry{t.First(at)})
	})
	return at, err
}

func addTestEntries(ctx context.Context, tx pgx.Tx, id string, entries []RunEntry) error {
	b := &pgx.Batch{}
	for _, e := range entries {
		b.Queue(`INSERT INTO automation_test_log (run, number, at, kind, entry) VALUES ($1, $2, $3, $4, $5)`, id, e.Number, e.At, e.Kind, e.Entry)
		for part, body := range e.Texts {
			b.Queue(`INSERT INTO automation_test_texts (run, number, part, size, body) VALUES ($1, $2, $3, $4, $5)`, id, e.Number, part, len(body), body)
		}
	}
	return tx.SendBatch(ctx, b).Close()
}

// WriteTest adds entries to a test's log with what they come to; ErrHoldLost
// where it has ended, or by does not have it, or its log ends elsewhere.
func (s *Store) WriteTest(ctx context.Context, id, by string, entries []RunEntry, row RunRow, notCalled int) error {
	return s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		state := row.State
		if row.EndedAt == nil {
			state = "running" // it waits for nothing
		}
		tag, err := tx.Exec(ctx, `UPDATE automation_tests SET held_at = clock_timestamp(), last_entry = $4, state = $5, reason = $6, step = $7, progress = $8,
				not_called = $9, ended_at = $10 WHERE id = $1 AND held_by = $2 AND ended_at IS NULL AND last_entry = $3`,
			id, by, entries[0].Number-1, entries[len(entries)-1].Number, state, row.Reason, row.Step, row.Progress, notCalled, row.EndedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrHoldLost
		}
		return addTestEntries(ctx, tx, id, entries)
	})
}

// KeepTest says that by still has the test; going is false where it is over.
func (s *Store) KeepTest(ctx context.Context, id, by string) (going bool, err error) {
	tag, err := s.pool.Exec(ctx, `UPDATE automation_tests SET held_at = clock_timestamp() WHERE id = $1 AND held_by = $2 AND ended_at IS NULL`, id, by)
	return tag.RowsAffected() == 1, err
}

// TestGoing says that a test of that automation goes on: a pass may be signed
// for it, and one that is out is taken.
func (s *Store) TestGoing(ctx context.Context, id, automation string) (going bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automation_tests WHERE id = $1 AND automation = $2 AND ended_at IS NULL
		AND until > clock_timestamp() AND held_at > clock_timestamp() - `+testDead+`)`, id, automation).Scan(&going)
	return going, err
}

// TestText is one long text of a test's log where it has no more than most bytes;
// all is false where it has, and then it is not read.
func (s *Store) TestText(ctx context.Context, id string, number int, part string, most int64) (body string, all bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT CASE WHEN size <= $4 THEN body ELSE '' END, size <= $4 FROM automation_test_texts
		WHERE run = $1 AND number = $2 AND part = $3`, id, number, part, most).Scan(&body, &all)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return body, all, err
}

// PastText is the same of a run's log, for a test: whole is false where the text
// is not there, or only its beginning is kept.
func (s *Store) PastText(ctx context.Context, run string, number int, part string, most int64) (body string, all, whole bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT CASE WHEN size <= $4 AND NOT cut THEN body ELSE '' END, size <= $4, NOT cut
		FROM automation_run_texts WHERE run = $1 AND number = $2 AND part = $3`, run, number, part, most).Scan(&body, &all, &whole)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", true, false, nil
	}
	return body, all, whole, err
}

// ShownTest is a test as its page says it: a run's row where the two are the
// same, and beside it what a test alone has.
type ShownTest struct {
	ShownRun
	Code, Declared string
	Revision       int64
	FromRun        string
	NotCalled      int
	// Dead: it goes on by its row, and its portal-api is gone.
	Dead bool
}

// ShownTest is the test of that id, ErrNotFound where there is none or its day
// is over.
func (t *AutomationTx) ShownTest(id string) (s ShownTest, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT id, automation, version, revision, code, declared, start, from_run, by_name, began_at, state, reason, step, progress,
			not_called, stopped_by, ended_at, coalesce((SELECT l.entry::json->>'holds' FROM automation_test_log l WHERE l.run = t.id AND l.number = 1), ''),
			ended_at IS NULL AND held_at < clock_timestamp() - `+testDead+`
		FROM automation_tests t WHERE id = $1 AND (ended_at IS NULL OR ended_at > clock_timestamp() - `+testsKept+`)`, id).
		Scan(&s.ID, &s.Automation, &s.Version, &s.Revision, &s.Code, &s.Declared, &s.Start, &s.FromRun, &s.StartedBy, &s.BeganAt, &s.State, &s.Reason,
			&s.Step, &s.Progress, &s.NotCalled, &s.StoppedBy, &s.EndedAt, &s.Holds, &s.Dead)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrNotFound
	}
	if s.StoppedBy != "" {
		s.StoppedAt = s.EndedAt
	}
	return s, err
}

// OfTests is the same look with the logs of the tests in place of those of the
// runs: what reads a part of a log by a run's id reads a test's by its own.
func (t *AutomationTx) OfTests() *AutomationTx {
	return &AutomationTx{tx: testLogs{t.tx}, ctx: t.ctx, lock: t.lock}
}

type testLogs struct{ pgx.Tx }

var testNames = strings.NewReplacer("automation_run_log", "automation_test_log", "automation_run_texts", "automation_test_texts")

func (t testLogs) Query(ctx context.Context, q string, args ...any) (pgx.Rows, error) {
	return t.Tx.Query(ctx, testNames.Replace(q), args...)
}

func (t testLogs) QueryRow(ctx context.Context, q string, args ...any) pgx.Row {
	return t.Tx.QueryRow(ctx, testNames.Replace(q), args...)
}

// clearTestLogs and clearTests take away a piece of $1 rows of the tests whose day
// is over: their entries with the texts, then them.
const (
	clearTestLogs = `DELETE FROM automation_test_log WHERE (run, number) IN (SELECT l.run, l.number FROM automation_tests t JOIN automation_test_log l ON l.run = t.id
		WHERE t.ended_at < clock_timestamp() - ` + testsKept + ` LIMIT $1)`
	clearTests = `DELETE FROM automation_tests WHERE id IN (SELECT id FROM automation_tests t WHERE t.ended_at < clock_timestamp() - ` + testsKept + `
		AND NOT EXISTS (SELECT 1 FROM automation_test_log l WHERE l.run = t.id) LIMIT $1)`
)
