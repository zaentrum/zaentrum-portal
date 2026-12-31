package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ─── Runs that facts start, and waits that facts meet ────────────────────────
//
// The dealer of package runner gives each automation the facts after its place,
// one after another, in the change that begins the runs: the place moves with
// the run or not at all.

// StoredFact is a fact as it is kept, with its number.
type StoredFact struct {
	Number int64
	Fact
}

const storedFactCols = `number, name, event, occurred_at, coarse, subject, run_id, body`

// into are the places its columns are read to.
func (f *StoredFact) into() []any {
	return []any{&f.Number, &f.Name, &f.Event, &f.Occurred, &f.Coarse, &f.Subject, &f.Run, &f.Body}
}

// FactPlace is where an automation stands in the facts. Every number up to
// Number was looked at.
type FactPlace struct {
	// Approval is the last one that was not carried over: none of the facts up
	// to Floor, and none from before Since, is for it.
	Floor, Number int64
	Since         time.Time
	// Held: as many of its runs wait as may, and it stands. Lost: facts got too
	// old meanwhile.
	Held, Lost bool
	// Failing is the number of a fact that could not be dealt with, Failures
	// how often in a row, and Tried when the last of these was, nil without one.
	Failing  int64
	Failures int
	Tried    *time.Time
	// Names are the facts it starts by, as it was dealt with last: the sweep
	// looks by them for what a held one loses.
	Names []string
}

// FactPlace reads and locks an automation's place. Where it has none, as its
// approval is from before the places, it gets one behind what is there.
func (t *AutomationTx) FactPlace(name string) (p FactPlace, err error) {
	read := func() error {
		return t.tx.QueryRow(t.ctx, `SELECT floor, number, since, held, lost, failing, failures, tried, names
			FROM automation_fact_places WHERE name = $1 FOR UPDATE`, name).
			Scan(&p.Floor, &p.Number, &p.Since, &p.Held, &p.Lost, &p.Failing, &p.Failures, &p.Tried, &p.Names)
	}
	if err = read(); !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}
	if _, err := t.tx.Exec(t.ctx, `SELECT pg_advisory_xact_lock($1)`, factLock); err != nil {
		return p, err
	}
	if _, err := t.tx.Exec(t.ctx, `INSERT INTO automation_fact_places (name, floor, number, since)
		SELECT $1, n, n, clock_timestamp() FROM (SELECT CASE WHEN is_called THEN last_value ELSE 0 END AS n FROM automation_fact_numbers) s
		ON CONFLICT DO NOTHING`, name); err != nil {
		return p, err
	}
	return p, read()
}

// SetFactPlace keeps it.
func (t *AutomationTx) SetFactPlace(name string, p FactPlace) error {
	if p.Names == nil {
		p.Names = []string{}
	}
	_, err := t.tx.Exec(t.ctx, `UPDATE automation_fact_places SET number = $2, held = $3, lost = $4, failing = $5, failures = $6, tried = $7, names = $8
		WHERE name = $1`, name, p.Number, p.Held, p.Lost, p.Failing, p.Failures, p.Tried, p.Names)
	return err
}

// HeldPlace is the place of an automation that stands held, with what says which
// facts are for it.
type HeldPlace struct {
	Name string
	FactPlace
	Gaps []FactGap
	Code string // of the version that is approved
}

// loseFacts marks the held places that lose a fact to the sweep, before it: one
// from before old that losing says it would have taken.
func loseFacts(ctx context.Context, conn *pgxpool.Conn, old time.Time, losing func(HeldPlace) func(StoredFact) bool) error {
	rows, err := conn.Query(ctx, `SELECT p.name, p.floor, p.number, p.since, p.names, v.code FROM automation_fact_places p
		JOIN automation_approvals a ON a.id = (SELECT max(x.id) FROM automation_approvals x WHERE x.name = p.name AND x.withdrawn_at IS NULL)
		JOIN automation_versions v ON v.name = a.name AND v.number = a.number
		WHERE p.held AND NOT p.lost AND EXISTS (SELECT 1 FROM automation_facts f
			WHERE f.name = ANY(p.names) AND f.number > p.number AND f.keep_from < $1) ORDER BY p.name`, old)
	if err != nil {
		return err
	}
	held, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (h HeldPlace, err error) {
		err = row.Scan(&h.Name, &h.Floor, &h.Number, &h.Since, &h.Names, &h.Code)
		return h, err
	})
	if err != nil {
		return err
	}
	for _, h := range held {
		rows, err := conn.Query(ctx, `SELECT after, upto, from_at, till_at FROM automation_fact_gaps WHERE name = $1`, h.Name)
		if err != nil {
			return err
		}
		if h.Gaps, err = pgx.CollectRows(rows, pgx.RowToStructByPos[FactGap]); err != nil {
			return err
		}
		is, lost := losing(h), int64(0)
		for after, more := h.Number, true; more && lost == 0; {
			rows, err := conn.Query(ctx, `SELECT `+storedFactCols+` FROM automation_facts
				WHERE name = ANY($1) AND number > $2 AND keep_from < $3 ORDER BY number LIMIT $4`, h.Names, after, old, keepRows)
			if err != nil {
				return err
			}
			more = false
			var f StoredFact
			if _, err := pgx.ForEachRow(rows, f.into(), func() error {
				more, after = true, f.Number
				if lost == 0 && is(f) {
					lost = f.Number
				}
				return nil
			}); err != nil {
				return err
			}
		}
		if lost == 0 {
			continue
		}
		if _, _, err := piece(ctx, conn, `UPDATE automation_fact_places SET lost = true WHERE name = $1 AND held AND number < $2`, h.Name, lost); err != nil {
			return err
		}
	}
	return nil
}

// oldGaps are the pauses no fact that is kept can come from.
const oldGaps = `DELETE FROM automation_fact_gaps WHERE till_at < clock_timestamp() - ` + factsOld

// The facts are asked for name by name, and so that the index of name and number
// alone answers: told that a name is one value, or that any of several will do,
// the database may walk the facts of every name, all that are kept, to find that
// there is none of this one.

// lastOfName is the last fact of the name n, in a LATERAL.
const lastOfName = `(SELECT number FROM automation_facts WHERE name >= n AND name <= n ORDER BY name DESC, number DESC LIMIT 1) l`

// topOf is the highest number there is of the names $1, 0 where there is none.
const topOf = `SELECT coalesce(max(l.number), 0) AS n FROM unnest($1::text[]) AS n, LATERAL ` + lastOfName

// eachName is each of the names $1 once.
const eachName = `(SELECT DISTINCT n FROM unnest($1::text[]) AS n) w`

// factsOf are the first facts after the number after of each of the names $1
// that hold what more says, at most $3 of each.
func factsOf(after, more string) string {
	return eachName + `, LATERAL (SELECT * FROM automation_facts
		WHERE (name, number) > (w.n, ` + after + `) AND name <= w.n` + more + ` ORDER BY name, number LIMIT $3) f`
}

// FactsAfter are the facts of those names after a number, the first ones by
// number: no more than most.
func (t *AutomationTx) FactsAfter(names []string, after int64, most int) ([]StoredFact, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT `+storedFactCols+` FROM (
			SELECT f.*, sum(octet_length(f.body)) OVER (ORDER BY f.number) - octet_length(f.body) AS before FROM (
				SELECT f.* FROM `+factsOf("$2", "")+` ORDER BY f.number LIMIT $3) f
		) g WHERE before < $4 ORDER BY number`, names, after, most, mostFactBytes)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (f StoredFact, err error) {
		err = row.Scan(f.into()...)
		return f, err
	})
}

// mostFactBytes is how much of the facts' bodies one read brings.
const mostFactBytes = 1 << 20

// FactGap is a time an automation was paused in: a fact with a number after
// After and up to Upto, and one that happened from From until Till, starts
// nothing. Upto and Till are nil while it lasts.
type FactGap struct {
	After int64
	Upto  *int64
	From  time.Time
	Till  *time.Time
}

// FactGaps are those of an automation.
func (t *AutomationTx) FactGaps(name string) ([]FactGap, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT after, upto, from_at, till_at FROM automation_fact_gaps WHERE name = $1`, name)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[FactGap])
}

// FactSwitch is where the runner was switched on: none of the facts up to
// After, and none from before Since, starts anything. Off says that it was
// switched off since, and nobody took the mark yet.
type FactSwitch struct {
	Off   bool
	After int64
	Since time.Time
}

// FactSwitch reads it.
func (t *AutomationTx) FactSwitch() (s FactSwitch, err error) {
	var since *time.Time
	if err = t.tx.QueryRow(t.ctx, `SELECT off, after, since FROM automation_fact_switch`).Scan(&s.Off, &s.After, &since); err == nil && since != nil {
		s.Since = *since
	}
	return s, err
}

// TakeFactSwitch takes the mark of a switch off: the runner is on.
func (s *Store) TakeFactSwitch(ctx context.Context) error {
	var off bool
	if err := s.pool.QueryRow(ctx, `SELECT off FROM automation_fact_switch`).Scan(&off); err != nil || !off {
		return err
	}
	return s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, factLock); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE automation_fact_switch SET off = false, since = clock_timestamp(),
			after = (SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM automation_fact_numbers) WHERE off`)
		return err
	})
}

// RunAutomation is the automation whose run has that id, "" where none has.
func (t *AutomationTx) RunAutomation(id string) (name string, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT automation FROM automation_runs WHERE id = $1`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return name, err
}

// AboutGoesOn says that a run of the automation about that title or extra has
// not ended.
func (t *AutomationTx) AboutGoesOn(name, about string) (on bool, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT EXISTS (SELECT 1 FROM automation_runs
		WHERE automation = $1 AND about = $2 AND fact_name <> '' AND ended_at IS NULL)`, name, about).Scan(&on)
	return on, err
}

// StartedByFacts counts the runs of the automation that facts began about that
// title or extra, "" for those about neither, in the last day, up to most; and
// whether one was written as past the limit in that time. A run again is an
// admin's, and no more of them.
func (t *AutomationTx) StartedByFacts(name, about string, most int) (n int, over bool, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT
		(SELECT count(*) FROM (SELECT 1 FROM automation_runs WHERE automation = $1 AND about = $2 AND fact_name <> '' AND again_of = '' AND NOT limited
			AND began_at > clock_timestamp() - interval '24 hours' LIMIT $3) c),
		EXISTS (SELECT 1 FROM automation_runs WHERE automation = $1 AND about = $2 AND fact_name <> '' AND limited
			AND began_at > clock_timestamp() - interval '24 hours')`, name, about, most).Scan(&n, &over)
	return n, over, err
}

// FactDue are the automations there is something to deal with: those of the
// names beside them that have a fact after their place, no place yet, or stand
// held.
func (s *Store) FactDue(ctx context.Context, automations, facts []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT a.automation
		FROM unnest($1::text[], $2::text[]) AS a (automation, fact)
		LEFT JOIN automation_fact_places p ON p.name = a.automation
		WHERE p.name IS NULL OR p.held
			OR (SELECT f.number FROM automation_facts f WHERE f.name >= a.fact AND f.name <= a.fact
				ORDER BY f.name DESC, f.number DESC LIMIT 1) > p.number`, automations, facts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// LastFacts is the highest number of each of those names that has a fact.
func (s *Store) LastFacts(ctx context.Context, names []string) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT n, l.number FROM unnest($1::text[]) AS n, LATERAL `+lastOfName, names)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	var name string
	var last int64
	_, err = pgx.ForEachRow(rows, []any{&name, &last}, func() error { out[name] = last; return nil })
	return out, err
}

// WaitedFacts are the facts of those names that happened since then, the first
// ones by number, and the highest number there is of the names. They are read
// after the number after. Where fresh is set, something waits that has seen none
// yet: they are read from the first one that happened since fresh then, if that
// is before. It is found by its time, so that those from before are not walked,
// and only where fresh is set: a time that is NULL would have every fact of the
// names walked.
func (s *Store) WaitedFacts(ctx context.Context, names []string, after int64, fresh *time.Time, since time.Time) (facts []StoredFact, last int64, err error) {
	rows, err := s.pool.Query(ctx, `WITH top AS (`+topOf+`), start AS (SELECT CASE WHEN $6::timestamptz IS NULL THEN $2::bigint ELSE least($2::bigint,
			(SELECT min(f.number) - 1 FROM `+eachName+`, LATERAL (SELECT number FROM automation_facts
				WHERE (name, occurred_at) >= (w.n, $6::timestamptz) AND name <= w.n OFFSET 0) f)) END AS after)
		SELECT top.n, g.number, g.name, g.event, g.occurred_at, g.coarse, g.subject, g.run_id, g.body FROM top LEFT JOIN (
			SELECT f.*, sum(octet_length(f.body)) OVER (ORDER BY f.number) - octet_length(f.body) AS before FROM (
				SELECT f.* FROM `+factsOf("(SELECT after FROM start)", " AND occurred_at >= $4")+` ORDER BY f.number LIMIT $3) f
		) g ON g.before < $5 ORDER BY g.number`, names, after, mostWaitedFacts, since, mostFactBytes, fresh)
	if err != nil {
		return nil, 0, err
	}
	var f struct {
		number                          *int64
		name, event, subject, run, body *string
		occurred                        *time.Time
		coarse                          *bool
	}
	_, err = pgx.ForEachRow(rows, []any{&last, &f.number, &f.name, &f.event, &f.occurred, &f.coarse, &f.subject, &f.run, &f.body}, func() error {
		if f.number != nil {
			facts = append(facts, StoredFact{*f.number, Fact{Name: *f.name, Event: *f.event, Occurred: *f.occurred, Coarse: *f.coarse,
				Subject: *f.subject, Run: *f.run, Body: *f.body}})
		}
		return nil
	})
	return facts, last, err
}

// mostWaitedFacts is how many facts one look of a run's waits reads.
const mostWaitedFacts = 500

// Try runs fn in a part of the transaction of its own: where it fails, what it
// did is undone, and the rest of the change goes on.
func (t *AutomationTx) Try(fn func() error) error {
	part, err := t.tx.Begin(t.ctx)
	if err != nil {
		return err
	}
	outer := t.tx
	t.tx = part
	defer func() { t.tx = outer }()
	if err := fn(); err != nil {
		if back := part.Rollback(t.ctx); back != nil {
			return errors.Join(err, back)
		}
		return err
	}
	return part.Commit(t.ctx)
}
