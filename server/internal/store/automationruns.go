package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
)

// ─── The runs of automations ─────────────────────────────────────────────────
//
// The tables of migration 027. A run's log is written by WriteRun alone, which
// names the number of the hold; beside it a run is begun (AddRun), given a place
// (TakePlace), which is an entry too, and every run is ended as the runner is
// switched off (EndRuns). All times are the database's clock.

// ErrHoldLost is a write to a run that another has now, or that has ended.
var ErrHoldLost = errors.New("the run is held by another")

// Places are how many runs go on at once, of all automations together.
const Places = 10

// heldFor is how long a hold is good without being told again.
const heldFor = `interval '60 seconds'`

// RunEntry is one entry of a run's log: Entry is JSON, Texts what is long of it.
type RunEntry struct {
	Number int
	At     time.Time
	Kind   string
	Entry  string
	Texts  map[string]string
	// Told is what the step tells, written with its entry.
	Told *Told
	// Ask is the question the step asks, written with its entry. Late is the
	// path of a question whose time the entry calls over, Said of one whose
	// answer the entry logs.
	Ask        *Question
	Late, Said string
	// Inner is the inner run whose end the entry logs. Stops says that it goes
	// on, and that the entry stops it: ErrInnerEnded where it has ended after all.
	Inner string
	Stops bool
}

// RunRow is what stands beside a run's log, as the log says it.
type RunRow struct {
	State, Reason, WaitsFor string
	Until                   *time.Time
	Step, Progress          string
	Begun, Place            bool
	AskedAt, EndedAt        *time.Time
	// Asks are the paths of the steps that wait for a person, nil where the flow
	// asks nobody.
	Asks []string
	// Inner: it may have inner runs, which go with it as it ends.
	Inner bool
	// OrStopped is set where an inner run ends by itself: the end's JSON where
	// the run around it has stopped it by now, which goes before.
	OrStopped func() string
}

// AutomationRun is a run's row.
type AutomationRun struct {
	ID, Automation   string
	Version          int
	Approval         int64
	Start, StartedBy string
	BeganAt          time.Time
	RunRow
	InnerOf
	// ByFailure: a failure began it, or the run it is inside.
	ByFailure bool
}

// NewAutomationRun is a run as it is begun.
type NewAutomationRun struct {
	ID, Automation   string
	Version          int
	Approval         int64
	AtOnce           int
	Start, StartedBy string
	// Sum names Code and Declared together.
	Sum, Code, Declared string

	// Of a run a fact began: the title or the extra it is about, the fact, and
	// whether it was written as past a limit.
	About, FactName, FactEvent string
	FactAt                     *time.Time
	FactNumber                 int64
	Limited                    bool
	// Newer: it may wait for a fact, which an older portal-api can't read.
	Newer bool
	// Reads is what a portal-api has to read for it, as ReadsInner; 0 is what
	// Newer says.
	Reads int

	InnerOf
	ByFailure bool
	AgainOf   AgainOf
}

// HeldRun is a run and the number of the hold on it.
type HeldRun struct {
	ID     string
	Hold   int64
	Faults int // how often the runner failed on it since its last entry
	// Automation is the run's, for the log lines.
	Automation string
}

// StandingApproval is the approval that holds, as Approval has it, with its id;
// 0 where none does.
func (t *AutomationTx) StandingApproval(name string) (int64, AutomationApproval, error) {
	var id int64
	var p AutomationApproval
	err := t.tx.QueryRow(t.ctx, `SELECT id, `+approvalCols+` FROM automation_approvals
		WHERE name = $1 AND withdrawn_at IS NULL ORDER BY id DESC LIMIT 1`, name).
		Scan(&id, &p.Name, &p.Number, &p.Declared, &p.DeclaredHash, &p.By, &p.At, &p.Carried)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, p, nil
	}
	return id, p, err
}

// StandingVersion is an automation whose version is approved.
type StandingVersion struct {
	Name       string
	Number     int
	Approval   int64
	ApprovedAt time.Time
	Paused     bool
}

// StandingVersions are the automations that are there and approved, by name, each
// with the approval that holds; at is the time.
func (s *Store) StandingVersions(ctx context.Context) (all []StandingVersion, at time.Time, err error) {
	if err := s.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at); err != nil {
		return nil, at, err
	}
	rows, err := s.pool.Query(ctx, standingVersions)
	if err != nil {
		return nil, at, err
	}
	all, err = pgx.CollectRows(rows, pgx.RowToStructByPos[StandingVersion])
	return all, at, err
}

const standingVersions = `
	SELECT DISTINCT ON (a.name) a.name, p.number, p.id, p.approved_at, EXISTS (SELECT 1 FROM automation_pauses z WHERE z.name = a.name)
	FROM automations a JOIN automation_approvals p ON p.name = a.name AND p.withdrawn_at IS NULL
	WHERE a.removed_at IS NULL ORDER BY a.name, p.id DESC`

// Standing are the same, as this look or this change sees them.
func (t *AutomationTx) Standing() ([]StandingVersion, error) {
	rows, err := t.tx.Query(t.ctx, standingVersions)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StandingVersion])
}

// Now is the database's clock.
func (t *AutomationTx) Now() (at time.Time, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT clock_timestamp()`).Scan(&at)
	return at, err
}

// RunsNotBegun are how many runs of the automation wait for their first place.
func (t *AutomationTx) RunsNotBegun(name string) (n int, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT count(*) FROM automation_runs WHERE automation = $1 AND ended_at IS NULL AND NOT begun`, name).Scan(&n)
	return n, err
}

// StartGoesOn says that a run this start made has not ended.
func (t *AutomationTx) StartGoesOn(name, start string) (on bool, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT EXISTS (SELECT 1 FROM automation_runs
		WHERE automation = $1 AND start = $2 AND ended_at IS NULL)`, name, start).Scan(&on)
	return on, err
}

// TakeTime writes a schedule's time, and is false where it is written already:
// whoever writes it makes the run.
func (t *AutomationTx) TakeTime(name, start string, at time.Time) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `INSERT INTO automation_times (automation, start, at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, name, start, at)
	return tag.RowsAffected() == 1, err
}

// TimeMade keeps which run a schedule's time made.
func (t *AutomationTx) TimeMade(name, start string, at time.Time, run string) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automation_times SET run = $4 WHERE automation = $1 AND start = $2 AND at = $3`, name, start, at, run)
	return err
}

// AddRun begins a run with its first entries, which it is not held for.
func (t *AutomationTx) AddRun(n NewAutomationRun, entries []RunEntry, row RunRow) error {
	// The row is held until the run that names it is there: the keeping of the
	// log takes the rows no run names, and passes over a held one.
	for held := false; !held; {
		if _, err := t.tx.Exec(t.ctx, `INSERT INTO automation_run_flows (sum, code, declared) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			n.Sum, n.Code, n.Declared); err != nil {
			return err
		}
		tag, err := t.tx.Exec(t.ctx, `SELECT 1 FROM automation_run_flows WHERE sum = $1 FOR KEY SHARE`, n.Sum)
		if err != nil {
			return err
		}
		held = tag.RowsAffected() == 1
	}
	if _, err := t.tx.Exec(t.ctx, `
		INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, started_by, began_at, last_entry, state,
			about, fact_name, fact_event, fact_at, fact_number, limited, newer, outer_run, outer_path, outer_try, depth, by_failure, reads,
			again_of, again_step, again_outer, again_path)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 0, 'waiting', $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, greatest(1, $20::int), $21, $22, $23, $24, $25, $26)`,
		n.ID, n.Automation, n.Version, n.Approval, n.Sum, n.AtOnce, n.Start, n.StartedBy, entries[0].At,
		n.About, n.FactName, n.FactEvent, n.FactAt, n.FactNumber, n.Limited, n.Newer,
		n.OuterRun, n.OuterPath, n.OuterTry, n.Depth, n.ByFailure, n.Reads, n.AgainOf.Run, n.AgainOf.Step, n.AgainOf.outer, n.AgainOf.path); err != nil {
		return err
	}
	return addEntries(t.ctx, t.tx, HeldRun{ID: n.ID}, entries, row)
}

// addEntries adds entries to a log, and what they say beside it. The run's row
// is locked.
func addEntries(ctx context.Context, tx pgx.Tx, run HeldRun, entries []RunEntry, row RunRow) error {
	b := &pgx.Batch{}
	for _, e := range entries {
		b.Queue(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, $2, $3, $4, $5, $6)`,
			run.ID, e.Number, e.At, e.Kind, run.Hold, e.Entry)
		for part, body := range e.Texts {
			b.Queue(`INSERT INTO automation_run_texts (run, number, part, size, body) VALUES ($1, $2, $3, $4, $5)`,
				run.ID, e.Number, part, len(body), body)
		}
	}
	b.Queue(`UPDATE automation_runs SET last_entry = $2, state = $3, reason = $4, waits_for = $5, until = $6, step = $7, progress = $8,
		begun = $9, place = $10, asked_at = $11, ended_at = $12, faults = 0 WHERE id = $1`,
		run.ID, entries[len(entries)-1].Number, row.State, row.Reason, row.WaitsFor, row.Until, row.Step, row.Progress,
		row.Begun, row.Place, row.AskedAt, row.EndedAt)
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	said := []string{}
	for _, e := range entries {
		if e.Said != "" {
			said = append(said, e.Said)
		}
		if e.Told != nil {
			if err := tell(ctx, tx, run.ID, *e.Told, e.At); err != nil {
				return err
			}
		}
		if e.Ask != nil {
			if err := askQuestion(ctx, tx, run.ID, *e.Ask, e.At); err != nil {
				return err
			}
		}
		if e.Late != "" {
			if err := lateQuestion(ctx, tx, run.ID, e.Late, e.At); err != nil {
				return err
			}
		}
		if e.Inner != "" {
			if err := innerLogged(ctx, tx, e.Inner, e.Stops); err != nil {
				return err
			}
		}
	}
	if row.Inner && row.EndedAt != nil {
		if err := stopInner(ctx, tx, `outer_run = $1 AND outer_run <> ''`, run.ID); err != nil {
			return err
		}
	}
	if row.Asks != nil {
		return keepQuestions(ctx, tx, run.ID, row.Asks, said)
	}
	return nil
}

// WriteRun adds entries to a run's log, and is refused, ErrHoldLost, where the
// run has another hold than the one named, or has ended. fn is given the time and
// the number of the last entry, and answers the entries and what they come to.
//
// Where it fails, whether it was written may not be known: the log is read again
// before anything else is done.
func (s *Store) WriteRun(ctx context.Context, run HeldRun, fn func(at time.Time, last int) ([]RunEntry, RunRow, error)) error {
	return s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		var at time.Time
		var last int
		err := tx.QueryRow(ctx, `UPDATE automation_runs SET held_at = clock_timestamp()
			WHERE id = $1 AND hold = $2 AND ended_at IS NULL AND `+atHome+` RETURNING held_at, last_entry`, run.ID, run.Hold).Scan(&at, &last)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrHoldLost
		}
		if err != nil {
			return err
		}
		entries, row, err := fn(at, last)
		if err != nil {
			return err
		}
		if row.OrStopped != nil {
			// The outer log says so already: who wrote it had this run's row.
			var stopped bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automation_run_stops WHERE run = $1 AND reason = 'outer-ended')`, run.ID).
				Scan(&stopped); err != nil {
				return err
			}
			if stopped {
				entries[len(entries)-1].Entry, row.State, row.Reason = row.OrStopped(), "stopped", "outer-ended"
			}
		}
		return addEntries(ctx, tx, run, entries, row)
	})
}

// overRuns says of a run r why it is over, whatever it does: an admin stopped
// it, the run it is inside ended or let it go, its automation is removed, or the
// approval it began with is withdrawn. A version made anew under a name has
// approvals of its own.
const overRuns = `CASE
	WHEN EXISTS (SELECT 1 FROM automation_run_stops x WHERE x.run = r.id) THEN (SELECT x.reason FROM automation_run_stops x WHERE x.run = r.id)
	WHEN NOT EXISTS (SELECT 1 FROM automations a JOIN automation_approvals p ON p.name = a.name
		WHERE a.name = r.automation AND a.removed_at IS NULL AND p.id = r.approval) THEN 'removed'
	WHEN EXISTS (SELECT 1 FROM automation_approvals p WHERE p.id = r.approval AND p.withdrawn_at IS NOT NULL) THEN 'withdrawn'
	ELSE '' END`

const pausedRuns = `EXISTS (SELECT 1 FROM automation_pauses z WHERE z.name = r.automation)`

// placeLock is the advisory lock places are given under, one after another.
const placeLock int64 = 0x7a61656e706c6163 // "zaenplac"

// TakePlace gives one place to the run that asked first: to one of held, which
// waits for it, or to one that has not begun, which by has from then on. A run
// that another holds is not passed over: its place is left for it. ok is false
// where there is none to give. The place is an entry of the run's log.
func (s *Store) TakePlace(ctx context.Context, by string, held []HeldRun) (run HeldRun, entry RunEntry, ok bool, err error) {
	ids, holds := heldLists(held)
	err = s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, placeLock); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			WITH queue AS (
				SELECT r.id, r.hold, r.begun, r.automation, r.at_once, r.asked_at, r.number,
					row_number() OVER (PARTITION BY r.automation, r.begun ORDER BY r.asked_at, r.number) AS turn
				FROM automation_runs r
				WHERE r.ended_at IS NULL AND r.waits_for = 'place' AND (r.begun OR NOT `+pausedRuns+` AND `+overRuns+` = '') AND `+atHome+`
			), going AS (
				SELECT automation, count(*) AS n FROM automation_runs WHERE ended_at IS NULL AND begun GROUP BY automation
			), next AS (
				SELECT q.id, q.hold, q.begun, row_number() OVER (ORDER BY q.asked_at, q.number) AS turn
				FROM queue q LEFT JOIN going g USING (automation)
				WHERE q.begun OR q.turn + coalesce(g.n, 0) <= q.at_once
			), taken AS (
				SELECT n.id, n.hold FROM next n
				WHERE n.turn <= $2 - (SELECT count(*) FROM automation_runs WHERE ended_at IS NULL AND place)
					AND (NOT n.begun OR (n.id, n.hold) IN (SELECT * FROM unnest($3::text[], $4::bigint[])))
				ORDER BY n.turn LIMIT 1
			)
			UPDATE automation_runs r SET hold = r.hold + CASE WHEN r.begun THEN 0 ELSE 1 END, held_by = $1, held_at = clock_timestamp(),
				last_entry = r.last_entry + 1, state = 'running', waits_for = '', until = NULL, asked_at = NULL,
				begun = true, place = true, faults = 0
			FROM taken WHERE r.id = taken.id AND r.hold = taken.hold AND r.ended_at IS NULL AND r.waits_for = 'place'
			RETURNING r.id, r.hold, r.automation, r.last_entry, r.held_at`, by, Places, ids, holds).
			Scan(&run.ID, &run.Hold, &run.Automation, &entry.Number, &entry.At)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		ok, entry.Kind, entry.Entry = true, "place", "{}"
		_, err = tx.Exec(ctx, `INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, $2, $3, $4, $5, $6)`,
			run.ID, entry.Number, entry.At, entry.Kind, run.Hold, entry.Entry)
		return err
	})
	return run, entry, ok && err == nil, err
}

func heldLists(held []HeldRun) (ids []string, holds []int64) {
	ids, holds = make([]string, len(held)), make([]int64, len(held))
	for i, h := range held {
		ids[i], holds[i] = h.ID, h.Hold
	}
	return ids, holds
}

// TakeUp takes a run that has begun and that nobody holds, with the next number;
// and one that hasn't begun but is over, so that somebody ends it. It passes over
// mine, the ids of the runs by still works on, though its holds are old: a call
// of theirs may be under way. ok is false where there is none.
func (s *Store) TakeUp(ctx context.Context, by string, mine []string) (run HeldRun, ok bool, err error) {
	if mine == nil {
		mine = []string{} // nothing is among NULL, and nothing beside it
	}
	err = s.pool.QueryRow(ctx, `
		UPDATE automation_runs SET hold = hold + 1, held_by = $1, held_at = clock_timestamp()
		WHERE id = (SELECT r.id FROM automation_runs r
			WHERE r.ended_at IS NULL AND (r.held_at IS NULL OR r.held_at < clock_timestamp() - `+heldFor+`) AND (r.begun OR `+overRuns+` <> '')
				AND r.id <> ALL ($2::text[]) AND `+atHome+`
			ORDER BY r.number LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, hold, faults, automation`, by, mine).Scan(&run.ID, &run.Hold, &run.Faults, &run.Automation)
	if errors.Is(err, pgx.ErrNoRows) {
		return run, false, nil
	}
	return run, err == nil, err
}

// heldRuns are the runs that still are the holder's, as mine. A statement that
// takes several runs locks them by id first: two that take the same ones in
// two orders would wait for each other.
const heldRuns = `mine AS (
		SELECT r.id FROM automation_runs r JOIN unnest($1::text[], $2::bigint[]) AS h (id, hold) ON r.id = h.id AND r.hold = h.hold
		WHERE r.ended_at IS NULL ORDER BY r.id FOR NO KEY UPDATE OF r
	)`

// KeepRuns tells the holds again, in one statement, and answers the ids of those
// that still hold. A run that is not among them is another's, or has ended, or
// was let go while this was on its way: that one stays free.
func (s *Store) KeepRuns(ctx context.Context, held []HeldRun) (map[string]bool, error) {
	ids, holds := heldLists(held)
	rows, err := s.pool.Query(ctx, `
		WITH `+heldRuns+`
		UPDATE automation_runs r SET held_at = clock_timestamp() FROM mine WHERE r.id = mine.id AND r.held_at IS NOT NULL RETURNING r.id`, ids, holds)
	if err != nil {
		return nil, err
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := map[string]bool{}
	for _, id := range kept {
		out[id] = true
	}
	return out, err
}

// LetRunsGo gives the holds back, so that another portal-api goes on at once. A
// run keeps its place. fault counts a failure of the runner's own on each.
func (s *Store) LetRunsGo(ctx context.Context, held []HeldRun, fault bool) error {
	ids, holds := heldLists(held)
	// As one that reads what its runner writes: an older portal-api counts no
	// fault against a run it can't read (migration 031).
	return s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			WITH `+heldRuns+`
			UPDATE automation_runs r SET held_at = NULL, held_by = '', let_go = clock_timestamp(), faults = faults + CASE WHEN $3 THEN 1 ELSE 0 END
			FROM mine WHERE r.id = mine.id`, ids, holds, fault)
		return err
	})
}

// RunWord is what stands about a run from outside it.
type RunWord struct {
	// Over is why it is over: by-admin, outer-ended, removed or withdrawn, and ""
	// while it may go on. By is the admin who stopped it.
	Over, By string
	Paused   bool
	// Answered: an admin answered a question of it, and no entry says so yet.
	Answered bool
	// InnerEnded: a run inside it ended, and no entry says so yet.
	InnerEnded bool
}

// RunWords are those of the runs that still are the holder's; at is the time.
func (s *Store) RunWords(ctx context.Context, held []HeldRun) (words map[string]RunWord, at time.Time, err error) {
	ids, holds := heldLists(held)
	rows, err := s.pool.Query(ctx, `
		SELECT clock_timestamp(), r.id, `+overRuns+`, coalesce((SELECT by_name FROM automation_run_stops x WHERE x.run = r.id), ''), `+pausedRuns+`,
			EXISTS (SELECT 1 FROM automation_questions q WHERE q.run = r.id AND NOT q.logged AND q.answer IN ('yes', 'no')),
			EXISTS (SELECT 1 FROM automation_runs i WHERE i.outer_run = r.id AND i.outer_run <> '' AND i.ended_at IS NOT NULL AND NOT i.outer_knows)
		FROM automation_runs r JOIN unnest($1::text[], $2::bigint[]) AS h (id, hold) ON r.id = h.id AND r.hold = h.hold
		WHERE r.ended_at IS NULL`, ids, holds)
	if err != nil {
		return nil, at, err
	}
	words = map[string]RunWord{}
	var id string
	var w RunWord
	_, err = pgx.ForEachRow(rows, []any{&at, &id, &w.Over, &w.By, &w.Paused, &w.Answered, &w.InnerEnded}, func() error {
		words[id] = w
		return nil
	})
	return words, at, err
}

// StopRun keeps that an admin stopped a run, and with it every run inside it;
// who has one ends it. The first admin's name stays. ErrNotFound where there is
// no such run; false where it had ended.
func (s *Store) StopRun(ctx context.Context, id, by string) (going bool, err error) {
	err = s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		// Its row is locked first: a run it begins inside itself is there before
		// this or never.
		err := tx.QueryRow(ctx, `SELECT ended_at IS NULL FROM automation_runs WHERE id = $1 FOR NO KEY UPDATE`, id).Scan(&going)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || !going {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO automation_run_stops (run, by_name, at) VALUES ($1, $2, clock_timestamp())
			ON CONFLICT DO NOTHING`, id, by); err != nil {
			return err
		}
		return stopInner(ctx, tx, `outer_run = $1 AND outer_run <> ''`, id)
	})
	return going && err == nil, err
}

// EndRuns ends every run that has not ended, in one statement: entry is the
// JSON of the end each log gets. Whoever holds one writes nothing any more. It
// answers the runs it ended. Where the switch ends them, its mark is set, so
// that no fact from before the runner is on again starts anything. An answer no
// log has yet is written before the end, as said makes its entry.
func (s *Store) EndRuns(ctx context.Context, reason, entry string, said func(AskedQuestion) RunEntry) ([]HeldRun, error) {
	var out []HeldRun
	err := s.automationTx(ctx, aChange, func(tx pgx.Tx) (err error) {
		if reason == "switched-off" {
			if _, err := tx.Exec(ctx, `UPDATE automation_fact_switch SET off = true WHERE NOT off`); err != nil {
				return err
			}
		}
		out, err = endRuns(ctx, tx, reason, entry, said)
		return err
	})
	return out, err
}

func endRuns(ctx context.Context, on pgx.Tx, reason, entry string, said func(AskedQuestion) RunEntry) ([]HeldRun, error) {
	if err := logAnswers(ctx, on, said); err != nil {
		return nil, err
	}
	rows, err := on.Query(ctx, `
		WITH open AS (
			SELECT id FROM automation_runs WHERE ended_at IS NULL ORDER BY id FOR NO KEY UPDATE
		), ending AS (
			UPDATE automation_runs r SET hold = hold + 1, last_entry = last_entry + 1, state = 'stopped', reason = $1, waits_for = '',
				until = NULL, place = false, asked_at = NULL, ended_at = clock_timestamp()
			FROM open WHERE r.id = open.id RETURNING r.id, r.number, last_entry, ended_at, hold, faults, automation
		), logged AS (
			INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
			SELECT id, last_entry, ended_at, 'end', hold, $2 FROM ending
		)
		SELECT id, hold, faults, automation FROM ending ORDER BY number`, reason, entry)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[HeldRun])
	if err != nil {
		return nil, err
	}
	// Nobody may answer for a run that has ended.
	_, err = on.Exec(ctx, `DELETE FROM automation_questions q WHERE q.answer = ''
		AND EXISTS (SELECT 1 FROM automation_runs r WHERE r.id = q.run AND r.ended_at IS NOT NULL)`)
	return out, err
}

const runCols = `id, automation, version, approval, start, started_by, began_at, state, reason, waits_for, until, step, progress,
	begun, place, asked_at, ended_at, outer_run, outer_path, outer_try, depth, by_failure`

func scanRun(row pgx.Row, more ...any) (AutomationRun, error) {
	var r AutomationRun
	err := row.Scan(append([]any{&r.ID, &r.Automation, &r.Version, &r.Approval, &r.Start, &r.StartedBy, &r.BeganAt, &r.State, &r.Reason, &r.WaitsFor,
		&r.Until, &r.Step, &r.Progress, &r.Begun, &r.Place, &r.AskedAt, &r.EndedAt,
		&r.OuterRun, &r.OuterPath, &r.OuterTry, &r.Depth, &r.ByFailure}, more...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

// AutomationRun is one run, with the code it runs and what its commands
// declared; ErrNotFound where there is none.
func (s *Store) AutomationRun(ctx context.Context, id string) (run AutomationRun, code, declared string, err error) {
	run, err = scanRun(s.pool.QueryRow(ctx, `SELECT `+runCols+`, f.code, f.declared
		FROM automation_runs JOIN automation_run_flows f ON f.sum = flow WHERE id = $1`, id), &code, &declared)
	return run, code, declared, err
}

// RunLog gives a run's entries to fn, one after another and without their texts.
func (s *Store) RunLog(ctx context.Context, id string, fn func(RunEntry) error) error {
	rows, err := s.pool.Query(ctx, `SELECT number, at, kind, entry FROM automation_run_log WHERE run = $1 ORDER BY number`, id)
	if err != nil {
		return err
	}
	var e RunEntry
	_, err = pgx.ForEachRow(rows, []any{&e.Number, &e.At, &e.Kind, &e.Entry}, func() error { return fn(e) })
	return err
}

// RunText is one long text of a run's log.
func (s *Store) RunText(ctx context.Context, id string, number int, part string) (string, error) {
	body, _, err := s.RunTextUpTo(ctx, id, number, part, math.MaxInt64)
	return body, err
}

// RunTextUpTo is that text where it has no more than most bytes; all is false
// where it has, and then it is not read.
func (s *Store) RunTextUpTo(ctx context.Context, id string, number int, part string, most int64) (body string, all bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT CASE WHEN size <= $4 THEN body ELSE '' END, size <= $4 FROM automation_run_texts
		WHERE run = $1 AND number = $2 AND part = $3`, id, number, part, most).Scan(&body, &all)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return body, all, err
}

// RunPart gives one part of each of those entries to fn, in one statement.
func (s *Store) RunPart(ctx context.Context, id string, numbers []int, part string, fn func(number int, body string)) error {
	rows, err := s.pool.Query(ctx, `SELECT number, body FROM automation_run_texts WHERE run = $1 AND number = ANY($2) AND part = $3`, id, numbers, part)
	if err != nil {
		return err
	}
	var number int
	var body string
	_, err = pgx.ForEachRow(rows, []any{&number, &body}, func() error { fn(number, body); return nil })
	return err
}
