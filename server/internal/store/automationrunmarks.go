package store

import (
	"math"

	"github.com/jackc/pgx/v5"
)

// What a run's drawing is made from: of each step the run came to, what only the
// whole log says, and the entries of the last time it began. The log is read
// through in the database, and only those entries come out of it.

// RunMark is one step of a run: how often it began, the exits it took at any
// time, each once in the order first taken, and the last time it began, from
// its entry to before the one of the step that began after it.
type RunMark struct {
	Step        string
	Times       int
	Exits       []string
	From, Until int
}

// RunMarks are the marks of a run, in the order their steps first began, and
// the entries of each one's last time, in the log's order, without their texts.
func (t *AutomationTx) RunMarks(id string) ([]RunMark, []RunEntry, error) {
	// An exit is of the step that began last before it, as a page's rows have
	// it: visit counts the steps that began up to an entry.
	rows, err := t.tx.Query(t.ctx, `
		WITH read AS MATERIALIZED (
			SELECT l.number, l.kind, e.step, e.exit, count(*) FILTER (WHERE l.kind = 'step') OVER (ORDER BY l.number) AS visit
			FROM automation_run_log l CROSS JOIN LATERAL jsonb_to_record(l.entry::jsonb) AS e (step text, exit text)
			WHERE l.run = $1 AND l.kind IN ('step', 'exit')
		), visits AS (
			SELECT visit, step, number, lead(number, 1, $2::int) OVER (ORDER BY number) AS until FROM read WHERE kind = 'step'
		), steps AS (
			SELECT step, count(*) AS times, min(number) AS first, max(number) AS last FROM visits GROUP BY step
		), exits AS (
			SELECT step, array_agg(exit ORDER BY first) AS exits FROM (
				SELECT v.step, r.exit, min(r.number) AS first FROM read r JOIN visits v USING (visit)
				WHERE r.kind = 'exit' GROUP BY v.step, r.exit
			) taken GROUP BY step
		)
		SELECT s.step, s.times, coalesce(x.exits, '{}'), v.number, v.until
		FROM steps s JOIN visits v ON v.number = s.last LEFT JOIN exits x ON x.step = s.step
		ORDER BY s.first`, id, math.MaxInt32)
	if err != nil {
		return nil, nil, err
	}
	marks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RunMark])
	if err != nil || len(marks) == 0 {
		return nil, nil, err
	}
	from, until := make([]int, len(marks)), make([]int, len(marks))
	for i, m := range marks {
		from[i], until[i] = m.From, m.Until
	}
	rows, err = t.tx.Query(t.ctx, `SELECT l.number, l.at, l.kind, l.entry
		FROM unnest($2::int[], $3::int[]) AS p (first, until)
		JOIN automation_run_log l ON l.run = $1 AND l.number >= p.first AND l.number < p.until
		ORDER BY l.number`, id, from, until)
	if err != nil {
		return nil, nil, err
	}
	entries, err := pgx.CollectRows(rows, scanEntry)
	return marks, entries, err
}
