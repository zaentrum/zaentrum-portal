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
type AgainOf struct {
	Run, Step string
	// Of an inner run that is run again by itself: the run it was inside, and the
	// path of the step there. AddAgain finds them.
	outer, path string
}

// stood is the run that one is inside, or was that it goes on for, and the path
// of the step there; both are empty for one that is inside none.
const stood = `CASE WHEN outer_run <> '' THEN outer_run ELSE again_outer END AS outer_run, CASE WHEN outer_run <> '' THEN outer_path ELSE again_path END AS outer_path`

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

// EntryParts gives those parts of one entry to fn, in one statement; one that is
// not there is left out.
func (s *Store) EntryParts(ctx context.Context, id string, number int, parts []string, fn func(part, body string)) error {
	rows, err := s.pool.Query(ctx, `SELECT part, body FROM automation_run_texts WHERE run = $1 AND number = $2 AND part = ANY($3)`, id, number, parts)
	if err != nil {
		return err
	}
	var part, body string
	_, err = pgx.ForEachRow(rows, []any{&part, &body}, func() error { fn(part, body); return nil })
	return err
}

// AddAgain begins a run that goes on for old, with its first entries and those
// texts of old. ErrRunAgain is one that comes second, ErrTextGone one for which
// a text went meanwhile. The long part is done here, and nobody else waits for
// it: what is locked is the new run, which nobody sees yet, and the old one,
// which has ended, against being cleared away. So whatever the change looks at
// besides is looked at after this. What old is about, and by which fact, the new
// one is too.
func (t *AutomationTx) AddAgain(n NewAutomationRun, old string, entries []RunEntry, row RunRow, copies []TextCopy) error {
	var there bool
	var outer, path string
	err := t.tx.QueryRow(t.ctx, `SELECT NOT swept AND state = 'failed', about, fact_name, fact_event, fact_at, fact_number, `+stood+` FROM automation_runs WHERE id = $1 FOR SHARE`, old).
		Scan(&there, &n.About, &n.FactName, &n.FactEvent, &n.FactAt, &n.FactNumber, &outer, &path)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !there {
		return ErrTextGone
	}
	if err != nil {
		return err
	}
	if n.OuterRun == "" {
		n.AgainOf.outer, n.AgainOf.path = outer, path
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

// BesideRun is a run about the title or the extra an ended one is about, of the
// same automation, that a fact began and that has not ended; ok is false where
// there is none.
func (s *Store) BesideRun(ctx context.Context, id string) (r RanAgain, ok bool, err error) {
	return scanAgain(s.pool.QueryRow(ctx, `SELECT r.id, r.state, r.started_by, r.began_at FROM automation_runs o
		JOIN automation_runs r ON r.automation = o.automation AND r.about = o.about AND r.fact_name <> ''
		WHERE o.id = $1 AND o.about <> '' AND r.id <> o.id AND r.ended_at IS NULL ORDER BY r.began_at DESC, r.id LIMIT 1`, id))
}

// Placed is a run and the path of the step it stands at: of one inside another
// the step's that began it, "" for one that stands at none.
type Placed struct{ ID, Place string }

// BelowRun is a run that was made because of another: inside it, or again for it.
type BelowRun struct {
	RanAgain
	Automation string
	Place      string // of the one it was made because of, at that one's root
	AgainOf    string
	GoesOn     bool
	Swept      bool // its log is being cleared away
}

// In these the database takes how many runs there are of each kind for far more
// than there are: OFFSET 0 keeps it at looking each up by its index.

const below = `WITH RECURSIVE below (id, place) AS (
		SELECT id, place FROM unnest($1::text[], $2::text[]) AS root (id, place)
		UNION
		SELECT r.id, CASE WHEN r.again OR b.place <> '' THEN b.place ELSE r.outer_path END FROM below b CROSS JOIN LATERAL (
			SELECT id, outer_path, false AS again FROM automation_runs WHERE outer_run = b.id AND outer_run <> ''
			UNION ALL SELECT id, again_path, false FROM automation_runs WHERE again_outer = b.id AND again_outer <> ''
			UNION ALL SELECT id, outer_path, true FROM automation_runs WHERE again_of = b.id AND again_of <> '') r
	)
	SELECT r.id, r.state, r.started_by, r.began_at, r.automation, b.place, r.again_of, r.ended_at IS NULL, r.swept
	FROM below b CROSS JOIN LATERAL (SELECT * FROM automation_runs WHERE id = b.id OFFSET 0) r ORDER BY r.number, b.place`

// RunsBelow are those runs, the ones inside them, the ones that went on for one of
// these, and so on to the end, in the order they began.
func (s *Store) RunsBelow(ctx context.Context, roots []Placed) ([]BelowRun, error) {
	return runsBelow(ctx, s.pool, roots)
}

// RunsBelow is the same, as this look or this change sees it.
func (t *AutomationTx) RunsBelow(roots []Placed) ([]BelowRun, error) {
	return runsBelow(t.ctx, t.tx, roots)
}

func runsBelow(ctx context.Context, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, roots []Placed) (out []BelowRun, err error) {
	if len(roots) == 0 {
		return nil, nil
	}
	ids, places := make([]string, len(roots)), make([]string, len(roots))
	for i, r := range roots {
		ids[i], places[i] = r.ID, r.Place
	}
	rows, err := db.Query(ctx, below, ids, places)
	if err != nil {
		return nil, err
	}
	var r BelowRun
	_, err = pgx.ForEachRow(rows, []any{&r.ID, &r.State, &r.By, &r.At, &r.Automation, &r.Place, &r.AgainOf, &r.GoesOn, &r.Swept}, func() error {
		out = append(out, r)
		return nil
	})
	return out, err
}

const newerRun = `WITH RECURSIVE mine AS (
		SELECT id, number, again_of, ` + stood + ` FROM automation_runs WHERE id = $1
		UNION SELECT r.* FROM mine m CROSS JOIN LATERAL (
			SELECT id, number, again_of, ` + stood + ` FROM automation_runs WHERE id = m.again_of OFFSET 0) r WHERE m.again_of <> ''
	), outers (id) AS (
		SELECT outer_run FROM mine WHERE outer_run <> ''
		UNION SELECT r.id FROM outers o CROSS JOIN LATERAL (
			SELECT again_of AS id FROM automation_runs WHERE id = o.id AND again_of <> ''
			UNION ALL SELECT id FROM automation_runs WHERE again_of = o.id AND again_of <> '') r
	), newer AS (
		SELECT r.*, true AS goes_on FROM outers o CROSS JOIN LATERAL (
			SELECT id, state, started_by, began_at, number FROM automation_runs WHERE id = o.id AND again_of <> '' AND ended_at IS NULL OFFSET 0) r
		UNION ALL SELECT r.*, false FROM outers o CROSS JOIN LATERAL (
			SELECT id, state, started_by, began_at, number FROM automation_runs WHERE outer_run = o.id AND outer_run <> ''
				AND outer_path IN (SELECT outer_path FROM mine WHERE outer_run <> '') OFFSET 0) r
	)
	SELECT r.id, r.state, r.started_by, r.began_at FROM newer r
	WHERE r.number > (SELECT number FROM automation_runs WHERE id = $1) ORDER BY r.goes_on DESC, r.number DESC LIMIT 1`

const outerOf = `WITH RECURSIVE mine AS (
		SELECT id, number, again_of, ` + stood + ` FROM automation_runs WHERE id = $1
		UNION SELECT r.* FROM mine m CROSS JOIN LATERAL (
			SELECT id, number, again_of, ` + stood + ` FROM automation_runs WHERE id = m.again_of OFFSET 0) r WHERE m.again_of <> ''
	)
	SELECT outer_run, EXISTS (SELECT 1 FROM automation_runs WHERE id = m.outer_run) FROM mine m WHERE outer_run <> '' ORDER BY number DESC LIMIT 1`

// NewerRun is what stands in the way of running an inner run again by itself: a
// run again of the one around it that goes on, else the newest run that its step
// began in its place. That is looked for in all that are runs again of one with
// the one around it, before it and after, the stopped ones too: outers. The same
// is asked of the one around it, as far as there is one. ErrNotFound is one
// around it whose row is gone: nobody knows what took its place.
func (s *Store) NewerRun(ctx context.Context, id string) (RanAgain, bool, error) {
	return newer(ctx, s.pool, id)
}

// NewerRun is the same, as this look or this change sees it.
func (t *AutomationTx) NewerRun(id string) (RanAgain, bool, error) { return newer(t.ctx, t.tx, id) }

func newer(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, id string) (RanAgain, bool, error) {
	for {
		if r, ok, err := scanAgain(db.QueryRow(ctx, newerRun, id)); err != nil || ok {
			return r, ok, err
		}
		var there bool
		if err := db.QueryRow(ctx, outerOf, id).Scan(&id, &there); errors.Is(err, pgx.ErrNoRows) {
			return RanAgain{}, false, nil
		} else if err != nil {
			return RanAgain{}, false, err
		} else if !there {
			return RanAgain{}, false, ErrNotFound
		}
	}
}

// HoldRuns keeps those runs from being run again until the change ends, or waits
// for the one that does so.
func (t *AutomationTx) HoldRuns(ids []string) error {
	_, err := t.tx.Exec(t.ctx, `SELECT 1 FROM automation_runs WHERE id = ANY($1) ORDER BY number FOR NO KEY UPDATE`, ids)
	return err
}

const stoppedAgain = `SELECT id FROM automation_runs WHERE again_of = $1 AND again_of <> '' AND state = 'stopped' ORDER BY number`

// StoppedAgain are the runs that went on for that one and were stopped.
func (s *Store) StoppedAgain(ctx context.Context, id string) ([]string, error) {
	rows, err := s.pool.Query(ctx, stoppedAgain, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// CallsOf gives the entries of the calls that those runs made or have from older
// ones to fn, one run after another: the calls, their tries and what came back;
// and the runs they began inside them.
func (s *Store) CallsOf(ctx context.Context, runs []string, fn func(run, automation string, e RunEntry) error) error {
	if len(runs) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.automation, l.number, l.at, l.kind, l.entry FROM automation_runs r
		JOIN automation_run_log l ON l.run = r.id AND l.kind IN ('call', 'again', 'answer', 'held', 'runs') WHERE r.id = ANY($1) ORDER BY r.number, l.number`, runs)
	if err != nil {
		return err
	}
	var run, automation string
	var e RunEntry
	_, err = pgx.ForEachRow(rows, []any{&run, &automation, &e.Number, &e.At, &e.Kind, &e.Entry}, func() error { return fn(run, automation, e) })
	return err
}
