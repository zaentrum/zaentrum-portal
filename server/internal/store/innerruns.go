package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ─── Runs inside others, and runs a failure starts ───────────────────────────
//
// The columns and the table of migration 033. An inner run is made in the change
// that writes the entry which names it into the outer run's log, so there is
// neither without the other. How it ended goes the same way back: the entry that
// says it marks the inner run as told, and until then RunWords says that there
// is one to tell.

// ErrInnerEnded is an entry that would stop an inner run, or say that it goes
// on, where that one has ended. Nothing of it is written.
var ErrInnerEnded = errors.New("the inner run has ended")

// InnerOf says inside which run another is, by which of its steps and in which
// try of that; OuterRun is "" for one inside none. Depth is how many runs there
// are from the outermost to this one, both counted.
type InnerOf struct {
	OuterRun, OuterPath string
	OuterTry, Depth     int
}

// stopInner stops the runs that where names and that have not ended, and those
// inside them, all the way down.
func stopInner(ctx context.Context, tx pgx.Tx, where, id string) error {
	_, err := tx.Exec(ctx, `
		WITH RECURSIVE below AS (
			SELECT id FROM automation_runs WHERE `+where+` AND ended_at IS NULL
			UNION
			SELECT r.id FROM below b JOIN automation_runs r ON r.outer_run = b.id WHERE r.outer_run <> '' AND r.ended_at IS NULL
		)
		INSERT INTO automation_run_stops (run, by_name, at, reason) SELECT id, '', clock_timestamp(), 'outer-ended' FROM below
		ON CONFLICT DO NOTHING`, id)
	return err
}

// innerLogged marks an inner run as one whose end the outer run's log has. With
// stops it goes on, and is stopped with the runs inside it.
func innerLogged(ctx context.Context, tx pgx.Tx, id string, stops bool) error {
	if stops {
		// The outer run's row is locked, and whoever ends every run at once locks
		// them in another order: this one doesn't wait, and is made again.
		var ended bool
		err := tx.QueryRow(ctx, `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1 FOR NO KEY UPDATE NOWAIT`, id).Scan(&ended)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && ended {
			return ErrInnerEnded
		}
		if err != nil {
			return err
		}
		if err := stopInner(ctx, tx, `id = $1`, id); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE automation_runs SET outer_knows = true WHERE id = $1`, id)
	return err
}

// HeldOuter is a run that is to begin another inside itself, as it is while its
// row is locked.
type HeldOuter struct {
	At     time.Time
	Last   int // the number of its last entry
	Word   RunWord
	Depth  int
	Failed bool // a failure began it, or the run it is inside
}

// HoldOuter locks a run under its hold, ErrHoldLost where it has another or has
// ended. What was said about it is read after that: a stop is before this or
// finds what is begun.
func (t *AutomationTx) HoldOuter(run HeldRun) (o HeldOuter, err error) {
	err = t.tx.QueryRow(t.ctx, `UPDATE automation_runs SET held_at = clock_timestamp()
		WHERE id = $1 AND hold = $2 AND ended_at IS NULL AND `+atHome+` RETURNING held_at, last_entry, depth, by_failure`, run.ID, run.Hold).
		Scan(&o.At, &o.Last, &o.Depth, &o.Failed)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrHoldLost
	}
	if err != nil {
		return o, err
	}
	err = t.tx.QueryRow(t.ctx, `SELECT `+overRuns+`, `+pausedRuns+` FROM automation_runs r WHERE r.id = $1`, run.ID).Scan(&o.Word.Over, &o.Word.Paused)
	return o, err
}

// innerLock is the advisory lock runs are begun inside others under.
const innerLock int64 = 0x7a61656e696e6e72 // "zaeninnr"

// GoesRound says that a run of the automation inner inside one of outer would
// close a circle: a run of inner, or one inside such a run, waits for one of
// outer by now. Two such automations could each have all their turns taken by
// runs that wait for the other. Until the change ends no other run is begun
// inside one.
func (t *AutomationTx) GoesRound(outer, inner string) (round bool, err error) {
	if _, err := t.tx.Exec(t.ctx, `SELECT pg_advisory_xact_lock($1)`, innerLock); err != nil {
		return false, err
	}
	err = t.tx.QueryRow(t.ctx, `
		WITH RECURSIVE waits AS (
			SELECT DISTINCT o.automation AS a, i.automation AS b FROM automation_runs i JOIN automation_runs o ON o.id = i.outer_run
			WHERE i.outer_run <> '' AND i.ended_at IS NULL AND o.ended_at IS NULL
		), reached AS (
			SELECT $2::text AS name UNION SELECT w.b FROM reached r JOIN waits w ON w.a = r.name
		)
		SELECT EXISTS (SELECT 1 FROM reached WHERE name = $1)`, outer, inner).Scan(&round)
	return round, err
}

// WriteOuter writes the entries of a run that HoldOuter locked.
func (t *AutomationTx) WriteOuter(run HeldRun, entries []RunEntry, row RunRow) error {
	return addEntries(t.ctx, t.tx, run, entries, row)
}

// RunEnd is how a run stands: State is that of one that has ended, "" of one
// that goes on.
type RunEnd struct{ State, Reason string }

// RunEnds are those of the runs with these ids; one that is not there is gone.
func (s *Store) RunEnds(ctx context.Context, ids []string) (map[string]RunEnd, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, CASE WHEN ended_at IS NULL THEN '' ELSE state END, reason FROM automation_runs WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]RunEnd{}
	var id string
	var e RunEnd
	_, err = pgx.ForEachRow(rows, []any{&id, &e.State, &e.Reason}, func() error { out[id] = e; return nil })
	return out, err
}

// ─── failures ────────────────────────────────────────────────────────────────

// FailedRun is a run that failed, as it is given to an automation that starts by
// failures.
type FailedRun struct {
	ID, Automation, Reason string
	Step                   string // the path of the step that began last
	Ended                  time.Time
}

// failuresFor are the failed runs an automation $1 has not been given: of those
// in $2, or of any other where that is empty. One a failure began is none, nor
// one inside such a run, nor one that ended before $3, in a time the automation
// was paused, or longer ago than a failure is looked at.
const failuresFor = ` FROM automation_runs r
	WHERE r.state = 'failed' AND r.ended_at > clock_timestamp() - ` + factsOld + ` AND r.ended_at >= $3
		AND NOT r.by_failure AND NOT r.swept AND r.automation <> $1 AND (cardinality($2::text[]) = 0 OR r.automation = ANY($2))
		AND NOT EXISTS (SELECT 1 FROM automation_failed_starts s WHERE s.run = r.id AND s.automation = $1)
		AND NOT EXISTS (SELECT 1 FROM automation_fact_gaps g WHERE g.name = $1 AND r.ended_at >= g.from_at AND (g.till_at IS NULL OR r.ended_at < g.till_at))`

// failuresSince is from when on failures count for an automation $1: from its
// approval, that is not carried over, and from when the runner was last switched
// on. One that has no place yet is looked at.
const failuresSince = `(SELECT greatest(p.since, (SELECT since FROM automation_fact_switch)) FROM automation_fact_places p WHERE p.name = $1)`

// FailureDue says that there is a failure to give to the automation.
func (s *Store) FailureDue(ctx context.Context, name string, of []string) (due bool, err error) {
	var since *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT `+failuresSince, name).Scan(&since); err != nil || since == nil {
		return err == nil, err
	}
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1`+failuresFor+`)`, name, of, *since).Scan(&due)
	return due, err
}

// Failures are those, the oldest first, no more than most. The automation's row
// is locked, and it has a place (FactPlace).
func (t *AutomationTx) Failures(name string, of []string, most int) ([]FailedRun, error) {
	var since time.Time
	if err := t.tx.QueryRow(t.ctx, `SELECT `+failuresSince, name).Scan(&since); err != nil {
		return nil, err
	}
	rows, err := t.tx.Query(t.ctx, `SELECT r.id, r.automation, r.reason, r.step, r.ended_at`+failuresFor+` ORDER BY r.ended_at, r.number LIMIT $4`,
		name, of, since, most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[FailedRun])
}

// FailureGiven keeps what became of a failure in the automation: the run it
// started, "" where it was passed over.
func (t *AutomationTx) FailureGiven(run, name, started string, limited bool) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO automation_failed_starts (run, automation, started, limited, at)
		VALUES ($1, $2, $3, $4, clock_timestamp())`, run, name, started, limited)
	return err
}

// StartedByFailures counts the runs of the automation that failures began in the
// last day, and says whether one was written as past the limit in that time.
func (t *AutomationTx) StartedByFailures(name string) (n int, over bool, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT count(*) FILTER (WHERE NOT limited), coalesce(bool_or(limited), false) FROM automation_failed_starts
		WHERE automation = $1 AND started <> '' AND at > clock_timestamp() - interval '24 hours'`, name).Scan(&n, &over)
	return n, over, err
}
