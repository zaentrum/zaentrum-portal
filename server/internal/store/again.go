package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ─── Runs that go on where another failed ────────────────────────────────────
//
// The columns of migration 034. Such a run has everything it needs of the older
// one in its own log. The long texts are copied in the database and never come
// here, and nothing is written of the older run.

// ErrRunAgain is a second run again of one run.
var ErrRunAgain = errors.New("the run was run again")

// ErrTextGone is a text of the older run that is cut or not there any more.
var ErrTextGone = errors.New("a text of the run is gone")

// AgainOf says which run another goes on for, by which step; Run is "" for one
// that began by itself.
type AgainOf struct{ Run, Step string }

// RanAgain is the run that went on for another.
type RanAgain struct {
	ID, State, By string
	At            time.Time
}

const ranAgain = `SELECT id, state, started_by, began_at FROM automation_runs WHERE again_of = $1 AND again_of <> '' AND state <> 'stopped'`

// RanAgain is the run that goes on for that one, or went on for it to its end;
// ok is false where there is none.
func (s *Store) RanAgain(ctx context.Context, id string) (r RanAgain, ok bool, err error) {
	return scanAgain(s.pool.QueryRow(ctx, ranAgain, id))
}

// RanAgain is the same, as this look or this change sees it.
func (t *AutomationTx) RanAgain(id string) (RanAgain, bool, error) {
	return scanAgain(t.tx.QueryRow(t.ctx, ranAgain, id))
}

func scanAgain(row pgx.Row) (r RanAgain, ok bool, err error) {
	err = row.Scan(&r.ID, &r.State, &r.By, &r.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

// TextCopy is one text of an older run, by its entry and its part, and the entry
// of the newer one it goes to.
type TextCopy struct {
	From int
	Part string
	To   int
}

func copyLists(copies []TextCopy) (from []int, parts []string, to []int) {
	from, parts, to = make([]int, len(copies)), make([]string, len(copies)), make([]int, len(copies))
	for i, c := range copies {
		from[i], parts[i], to[i] = c.From, c.Part, c.To
	}
	return from, parts, to
}

// TextSizes are how long those texts of a run are, in their order: ErrTextGone
// where one is cut or gone.
func (s *Store) TextSizes(ctx context.Context, id string, copies []TextCopy) ([]int64, error) {
	from, parts, _ := copyLists(copies)
	rows, err := s.pool.Query(ctx, `SELECT coalesce(t.size, -1) FROM unnest($2::int[], $3::text[]) WITH ORDINALITY AS w (number, part, at)
		LEFT JOIN automation_run_texts t ON t.run = $1 AND t.number = w.number AND t.part = w.part AND NOT t.cut ORDER BY w.at`, id, from, parts)
	if err != nil {
		return nil, err
	}
	sizes, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	for _, size := range sizes {
		if size < 0 {
			return nil, ErrTextGone
		}
	}
	return sizes, nil
}

// AddAgain begins a run that goes on for old, with its first entries and those
// texts of old. ErrRunAgain is one that comes second, ErrTextGone one for which
// a text went meanwhile. The long part is done here, and nobody else waits for
// it: what is locked is the new run, which nobody sees yet, and the old one,
// which has ended, against being cleared away. So whatever the change looks at
// besides is looked at after this.
func (t *AutomationTx) AddAgain(n NewAutomationRun, old string, entries []RunEntry, row RunRow, copies []TextCopy) error {
	var there bool
	err := t.tx.QueryRow(t.ctx, `SELECT NOT swept AND state = 'failed' FROM automation_runs WHERE id = $1 FOR SHARE`, old).Scan(&there)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !there {
		return ErrTextGone
	}
	if err != nil {
		return err
	}
	if err := t.AddRun(n, entries, row); err != nil {
		var said *pgconn.PgError
		if errors.As(err, &said) && said.ConstraintName == "automation_runs_again" {
			return ErrRunAgain
		}
		return err
	}
	from, parts, to := copyLists(copies)
	tag, err := t.tx.Exec(t.ctx, `INSERT INTO automation_run_texts (run, number, part, size, body)
		SELECT $1, w.number, t.part, t.size, t.body FROM unnest($3::int[], $4::text[], $5::int[]) AS w (old, part, number)
		JOIN automation_run_texts t ON t.run = $2 AND t.number = w.old AND t.part = w.part AND NOT t.cut`, n.ID, old, from, parts, to)
	if err == nil && tag.RowsAffected() != int64(len(copies)) {
		return ErrTextGone
	}
	return err
}

// ApprovalHolds says that an approval of the automation is there and not
// withdrawn: a run that began with it goes on.
func (t *AutomationTx) ApprovalHolds(name string, id int64) (holds bool, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT EXISTS (SELECT 1 FROM automation_approvals WHERE id = $1 AND name = $2 AND withdrawn_at IS NULL)`, id, name).Scan(&holds)
	return holds, err
}

// CallsWithin gives the entries of the calls that those runs made, and the ones
// inside them, to fn, one run after another: the calls, their tries and what
// came back.
func (s *Store) CallsWithin(ctx context.Context, runs []string, fn func(run, automation string, e RunEntry) error) error {
	if len(runs) == 0 {
		return nil
	}
	return s.callsOf(ctx, `SELECT unnest($1::text[])`, runs, fn)
}

// CallsOfStopped gives those of the runs again of a run that were stopped:
// whoever runs it again makes them once more.
func (s *Store) CallsOfStopped(ctx context.Context, id string, fn func(run, automation string, e RunEntry) error) error {
	return s.callsOf(ctx, `SELECT id FROM automation_runs WHERE again_of = $1 AND again_of <> '' AND state = 'stopped'`, id, fn)
}

func (s *Store) callsOf(ctx context.Context, roots string, arg any, fn func(run, automation string, e RunEntry) error) error {
	rows, err := s.pool.Query(ctx, `WITH RECURSIVE below (id) AS (
			`+roots+`
			UNION
			SELECT r.id FROM below b JOIN automation_runs r ON r.outer_run = b.id WHERE r.outer_run <> ''
		)
		SELECT r.id, r.automation, l.number, l.at, l.kind, l.entry FROM below b JOIN automation_runs r ON r.id = b.id
		JOIN automation_run_log l ON l.run = r.id AND l.kind IN ('call', 'again', 'answer') ORDER BY r.number, l.number`, arg)
	if err != nil {
		return err
	}
	var run, automation string
	var e RunEntry
	_, err = pgx.ForEachRow(rows, []any{&run, &automation, &e.Number, &e.At, &e.Kind, &e.Entry}, func() error { return fn(run, automation, e) })
	return err
}
