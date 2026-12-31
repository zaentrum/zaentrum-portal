package store

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// What a run's drawing is made from: of each step the run came to, what only the
// whole log says, and the entries of the last time it began. The log is read
// through in the database, and only those entries come out of it.
//
// A drawing has the steps of one item of a frame. So it is read level by level:
// a level is what the paths of its steps begin with, "" for the run's own, and
// batch:1[17]/ for those of the 17th item.
//
// An entry is text, and no question here casts it: what a service answered
// stands in entries as it came, in a step's progress, and jsonb does not take
// every value JSON has (U+0000, a number past numeric). What a question needs of
// an entry is read from its text, as the runner writes it. The log of a run is
// read through for one page, so what is read of each entry has no pattern to
// match where the text can be cut without one.

// pathOf is the path of a step or an item, which its entry begins with, and null
// for an entry that has none. A path has no quote and no backslash.
const pathOf = `CASE WHEN starts_with(entry, '{"path":"') THEN split_part(substr(entry, 10), '"', 1) END`

// levelOf is the level an entry's path is of. The end of an item is of the level
// its frame's step is of. The index of migration 030 is on this expression.
const levelOf = `CASE WHEN strpos(` + pathOf + `, '/') = 0 THEN '' ELSE regexp_replace(` + pathOf + `, '[^/]*$', '') END`

// exitOf is the exit of an entry of the kind exit, as it is written: a JSON
// string, as a case may have any name. Nothing before it in the entry holds a
// value, so the first one is the exit; where the entry has a backslash, the
// name may hold a quote.
const exitOf = `CASE WHEN strpos(entry, '\') = 0 THEN '"' || split_part(split_part(entry, '"exit":"', 2), '"', 1) || '"'
	ELSE substring(entry from '"exit":("(?:[^"\\]|\\.)*")') END`

// RunMark is one step of a level: how often it began there, the exits it took at
// any time, each once in the order first taken, and the last time it began.
type RunMark struct {
	Level, Step string
	Times       int
	Exits       []string
	Path        string
	Number      int // of the entry it began with
}

// RunMarks are the marks of those levels of a run, in the order their steps
// first began, and the entries of each one's last time, in the log's order,
// without their texts, with the ends of the items and branches they stand in.
//
// The log is grouped in one pass and joined to nothing: a plan the database
// makes without knowing the table can't read it once for each of its entries.
func (t *AutomationTx) RunMarks(id string, levels []string) ([]RunMark, []RunEntry, error) {
	// OFFSET 0 keeps the database from reading a path once for each use of it.
	rows, err := t.tx.Query(t.ctx, `
		SELECT level, step, sum(begun)::int, coalesce(array_agg(exit ORDER BY seen) FILTER (WHERE exit IS NOT NULL), '{}'),
			max(last), coalesce(max(exited), 0)
		FROM (
			SELECT level, step, exit, count(*) FILTER (WHERE `+stepBegan+`) AS begun, min(number) AS seen,
				min(number) FILTER (WHERE `+stepBegan+`) AS first, max(number) FILTER (WHERE `+stepBegan+`) AS last,
				max(number) FILTER (WHERE kind = 'exit' OR kind = 'kept' AND exit IS NOT NULL) AS exited
			FROM (
				SELECT number, kind, level, split_part(substr(path, length(level) + 1), ':', 1) AS step,
					CASE WHEN kind = 'exit' OR kind = 'kept' AND strpos(entry, '"over":') > 0 THEN `+exitOf+` END AS exit
				FROM (
					SELECT number, kind, entry, path, CASE WHEN strpos(path, '/') = 0 THEN '' ELSE regexp_replace(path, '[^/]*$', '') END AS level
					FROM (
						SELECT number, kind, entry, `+pathOf+` AS path FROM automation_run_log
						WHERE run = $1 AND kind IN ('step', 'exit', 'kept') AND `+levelOf+` = ANY($2)
						OFFSET 0
					) l
					OFFSET 0
				) p
			) e
			GROUP BY level, step, exit
		) x
		GROUP BY level, step
		ORDER BY min(first)`, id, levels)
	if err != nil {
		return nil, nil, err
	}
	var marks []RunMark
	// The entry each one's last time began with, and the last it can have: its
	// exit, where that is past it.
	var from, until []int
	var m RunMark
	var exits []string
	var last, over int
	_, err = pgx.ForEachRow(rows, []any{&m.Level, &m.Step, &m.Times, &exits, &last, &over}, func() error {
		m.Number, m.Exits = last, []string{}
		for _, x := range exits {
			var name string
			if err := json.Unmarshal([]byte(x), &name); err != nil {
				return err
			}
			m.Exits = append(m.Exits, name)
		}
		if over < last {
			over = math.MaxInt32
		}
		marks, from, until = append(marks, m), append(from, last), append(until, over)
		return nil
	})
	if err != nil || len(marks) == 0 {
		return nil, nil, err
	}
	paths, err := t.pathsOf(id, from)
	if err != nil {
		return nil, nil, err
	}
	for i := range marks {
		marks[i].Path = paths[marks[i].Number]
	}
	entries, err := t.runVisits(id, marks, until)
	return marks, entries, err
}

// pathsOf are the paths of those entries, by their numbers.
func (t *AutomationTx) pathsOf(id string, numbers []int) (map[int]string, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT number, `+pathOf+` FROM automation_run_log WHERE run = $1 AND number = ANY($2)`, id, numbers)
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	var number int
	var path string
	_, err = pgx.ForEachRow(rows, []any{&number, &path}, func() error {
		out[number] = path
		return nil
	})
	return out, err
}

// runVisits are the entries of the marks' last times, as runPaths answers those
// of a page: each between the entry it began with and until, so that no more is
// read than one time of a step spans.
func (t *AutomationTx) runVisits(id string, marks []RunMark, until []int) ([]RunEntry, error) {
	at, paths, from := make([]string, len(marks)), make([]string, len(marks)), make([]int, len(marks))
	for i, m := range marks {
		at[i], paths[i], from[i] = m.Level, m.Path, m.Number
	}
	lines, first := linesAbout(paths), from[0]
	for _, n := range from {
		first = min(first, n)
	}
	rows, err := t.tx.Query(t.ctx, `SELECT l.number, l.at, l.kind, l.entry
		FROM unnest($5::text[], $6::text[], $7::int[], $8::int[]) AS p (at_level, at_path, first, until)
		JOIN automation_run_log l ON l.run = $1 AND l.number BETWEEN p.first AND p.until AND `+levelOf+` = p.at_level
			AND `+pathOf+` = p.at_path AND l.kind <> 'item'
		UNION ALL `+linesAndEnd+`
		ORDER BY number`, id, first, levels(lines), lines, at, paths, from, until)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanEntry)
}

// linesAndEnd are, of a run $1 from the entry $2 on, the ends of the items and
// branches $4, of the levels $3, and the run's own end.
const linesAndEnd = `SELECT number, at, kind, entry FROM automation_run_log
		WHERE run = $1 AND number >= $2 AND ` + levelOf + ` = ANY($3) AND ` + pathOf + ` = ANY($4) AND kind = 'item'
	UNION ALL SELECT number, at, kind, entry FROM automation_run_log
		WHERE run = $1 AND number = (SELECT max(number) FROM automation_run_log WHERE run = $1) AND number >= $2 AND kind = 'end'`

// Ended are the items of a frame, or its branches, that have ended.
type Ended struct {
	Done, Failed, All int
	// Fell is the first item that failed, 0 where none did.
	Fell int
}

// itemNumber is the number an item's path ends with.
var itemNumber = regexp.MustCompile(`\[(\d+)\]$`)

// RunEnded are those of the frame whose step has that path, on that level. The
// state of one is read here: the progress before it in its entry holds what a
// service answered, which may look like a state.
func (t *AutomationTx) RunEnded(id, level, path string) (e Ended, err error) {
	rows, err := t.tx.Query(t.ctx, `SELECT `+pathOf+`, entry FROM automation_run_log WHERE run = $1 AND kind = 'item' AND `+levelOf+` = $2
		AND (`+pathOf+` = $3 OR starts_with(`+pathOf+`, $3 || '[')) ORDER BY number`, id, level, path)
	if err != nil {
		return e, err
	}
	var at, entry string
	_, err = pgx.ForEachRow(rows, []any{&at, &entry}, func() error {
		var is struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal([]byte(entry), &is); err != nil {
			return err
		}
		e.All++
		switch is.State {
		case "done":
			e.Done++
		case "failed":
			e.Failed++
			if n := itemNumber.FindStringSubmatch(at); n != nil && e.Fell == 0 {
				e.Fell, _ = strconv.Atoi(n[1])
			}
		}
		return nil
	})
	return e, err
}

// RunBegun is the last item that began of the frame whose step has that path, 0
// for none. Items begin in their order, so it is none before from, and none
// after to.
func (t *AutomationTx) RunBegun(id, path string, from, to int) (n int, err error) {
	levels := []string{}
	for n := max(from, 1); n <= to; n++ {
		levels = append(levels, path+"["+strconv.Itoa(n)+"]/")
	}
	err = t.tx.QueryRow(t.ctx, `SELECT coalesce(max(substring(`+pathOf+` FROM char_length($3) + 2 FOR
			strpos(substring(`+pathOf+` FROM char_length($3) + 2), ']') - 1)::int), 0)
		FROM automation_run_log WHERE run = $1 AND `+stepBegan+` AND `+levelOf+` = ANY($2)`, id, levels, path).Scan(&n)
	return n, err
}
