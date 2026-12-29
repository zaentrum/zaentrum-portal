package store

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The runs of automations as they are shown: nothing here writes, and nothing
// reads more of a log than what is asked for.

// ShownRun is a run's row with what a page says beside it: Flow names its code,
// StoppedBy is the admin who stopped it, "" where none did.
type ShownRun struct {
	AutomationRun
	Flow      string
	StoppedBy string
	StoppedAt *time.Time
}

const shownRunCols = `r.id, r.automation, r.version, r.approval, r.start, r.started_by, r.began_at, r.state, r.reason, r.waits_for,
	r.until, r.step, r.progress, r.begun, r.place, r.asked_at, r.ended_at, r.flow, coalesce(x.by_name, ''), x.at`

const shownRuns = ` FROM automation_runs r LEFT JOIN automation_run_stops x ON x.run = r.id`

func scanShown(row pgx.Row) (ShownRun, error) {
	var s ShownRun
	run, err := scanRun(row, &s.Flow, &s.StoppedBy, &s.StoppedAt)
	s.AutomationRun = run
	return s, err
}

// ShownRun is one run, ErrNotFound where there is none, or where it is on its
// way out: one that keeping has marked (swept) loses its entries piece by
// piece, and no page shows what is left of it.
func (t *AutomationTx) ShownRun(id string) (ShownRun, error) {
	return scanShown(t.tx.QueryRow(t.ctx, `SELECT `+shownRunCols+shownRuns+` WHERE r.id = $1 AND NOT r.swept`, id))
}

// ofThisOne holds a run r to the automation that stands under its name now: one
// made anew under a name has approvals of its own, and none of the runs of the
// one before.
const ofThisOne = `EXISTS (SELECT 1 FROM automation_approvals p WHERE p.id = r.approval AND p.name = r.automation)`

// ShownRuns are the runs of the automation of a name, newest first, and how
// many there are. standing holds them to the automation that is there under the
// name; without it, one that was removed, they are all that are kept.
func (t *AutomationTx) ShownRuns(name string, standing bool, limit, offset int) (runs []ShownRun, total int, err error) {
	where := ` WHERE r.automation = $1 AND NOT r.swept AND (NOT $2 OR ` + ofThisOne + `)`
	if err := t.tx.QueryRow(t.ctx, `SELECT count(*) FROM automation_runs r`+where, name, standing).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := t.tx.Query(t.ctx, `SELECT `+shownRunCols+shownRuns+where+` ORDER BY r.number DESC LIMIT $3 OFFSET $4`,
		name, standing, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	runs, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ShownRun, error) { return scanShown(row) })
	return runs, total, err
}

// LastRuns are the last run of each automation that is there, by its name, in
// one statement; name holds it to one, "" to none.
func (t *AutomationTx) LastRuns(name string) (map[string]AutomationRun, error) {
	rows, err := t.tx.Query(t.ctx, `
		SELECT a.name, l.id, l.state, l.reason, l.began_at, l.ended_at FROM automations a
		CROSS JOIN LATERAL (SELECT r.id, r.state, r.reason, r.began_at, r.ended_at FROM automation_runs r
			WHERE r.automation = a.name AND NOT r.swept AND `+ofThisOne+` ORDER BY r.number DESC LIMIT 1) l
		WHERE $1 = '' OR a.name = $1`, name)
	if err != nil {
		return nil, err
	}
	out := map[string]AutomationRun{}
	var r AutomationRun
	_, err = pgx.ForEachRow(rows, []any{&r.Automation, &r.ID, &r.State, &r.Reason, &r.BeganAt, &r.EndedAt}, func() error {
		out[r.Automation] = r
		return nil
	})
	return out, err
}

// RunFlow is the code a run of that sum runs.
func (t *AutomationTx) RunFlow(sum string) (code string, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT code FROM automation_run_flows WHERE sum = $1`, sum).Scan(&code)
	return code, err
}

// RunSteps are the entries of a page of a run's log, by the times a step
// began, newest first: from the entry the last of the page began with to the one
// before the step that began after the first of it. total is how often a step
// began in the run. Entries are answered in the log's order, without their texts.
func (t *AutomationTx) RunSteps(id string, limit, offset int) (entries []RunEntry, total int, err error) {
	if err := t.tx.QueryRow(t.ctx, `SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'step'`, id).Scan(&total); err != nil {
		return nil, 0, err
	}
	// With the step before the page, where there is one: the page ends there.
	before := min(offset, 1)
	rows, err := t.tx.Query(t.ctx, `SELECT number FROM automation_run_log WHERE run = $1 AND kind = 'step'
		ORDER BY number DESC LIMIT $2 OFFSET $3`, id, limit+before, offset-before)
	if err != nil {
		return nil, 0, err
	}
	began, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil || len(began) <= before {
		return nil, total, err
	}
	until := math.MaxInt32
	if before == 1 {
		until = began[0]
	}
	entries, err = t.runPart(id, began[len(began)-1], until)
	return entries, total, err
}

// RunStep are the entries of the one time a step began at path, as RunSteps
// answers them: none where the run has no such path. total is RunSteps'.
func (t *AutomationTx) RunStep(id, path string) (entries []RunEntry, total int, err error) {
	if err := t.tx.QueryRow(t.ctx, `SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'step'`, id).Scan(&total); err != nil {
		return nil, 0, err
	}
	// The database takes no other text, and no path is one.
	if !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return nil, total, nil
	}
	var from int
	err = t.tx.QueryRow(t.ctx, `SELECT number FROM automation_run_log
		WHERE run = $1 AND kind = 'step' AND entry::jsonb ->> 'path' = $2 ORDER BY number LIMIT 1`, id, path).Scan(&from)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, total, nil
	} else if err != nil {
		return nil, 0, err
	}
	var until int
	if err := t.tx.QueryRow(t.ctx, `SELECT coalesce(min(number), $3) FROM automation_run_log
		WHERE run = $1 AND kind = 'step' AND number > $2`, id, from, math.MaxInt32).Scan(&until); err != nil {
		return nil, 0, err
	}
	entries, err = t.runPart(id, from, until)
	return entries, total, err
}

// runPart are the entries of a run's log from one number to before another.
func (t *AutomationTx) runPart(id string, from, until int) ([]RunEntry, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT number, at, kind, entry FROM automation_run_log
		WHERE run = $1 AND number >= $2 AND number < $3 ORDER BY number`, id, from, until)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanEntry)
}

// scanEntry reads an entry of a log as it is shown: without its texts.
func scanEntry(row pgx.CollectableRow) (e RunEntry, err error) {
	err = row.Scan(&e.Number, &e.At, &e.Kind, &e.Entry)
	return e, err
}

// ShownText is one long text of a run's log as far as it is shown: Size is how
// many bytes it has, Text no more than what was asked for.
type ShownText struct {
	Number int
	Part   string
	Size   int64
	Text   string
}

// RunTexts are the texts of those entries, each cut in the database to most
// characters, the run's input to input: a long one is not read. The
// parameters' values, which no page shows, are left.
func (t *AutomationTx) RunTexts(id string, numbers []int, most, input int) ([]ShownText, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT number, part, size, left(body, CASE WHEN part = 'input' THEN $4::int ELSE $3::int END)
		FROM automation_run_texts WHERE run = $1 AND number = ANY($2) AND part <> 'settings'`, id, numbers, most, input)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ShownText])
}

// RunGoing says that the run is one of the automation's, has not ended and may
// go on: none that an admin stopped, whose approval is withdrawn or whose
// automation is removed, also before whoever holds it has ended it, nor one of
// before a restore, also before that is dealt with. A paused one goes on.
func (s *Store) RunGoing(ctx context.Context, id, automation string) (going bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT r.ended_at IS NULL AND (`+overRuns+`) = '' AND `+atHome+` FROM automation_runs r
		WHERE r.id = $1 AND r.automation = $2`, id, automation).Scan(&going)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return going, err
}
