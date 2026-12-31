package store

import (
	"context"
	"errors"
	"math"
	"slices"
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
	// The fact that began it, "" where none did, and what it is about.
	About, FactName, FactEvent string
	FactAt                     *time.Time
	// OuterAutomation is of the run it is inside; FailedRun the one whose failure
	// began it, and FailedAutomation that one's: "" of one that is gone.
	OuterAutomation, FailedRun, FailedAutomation string
	// AgainOf is the run it goes on for, by which step, and AgainAutomation that
	// one's, "" where it is gone; WentOn is the one that goes on for this.
	AgainOf         AgainOf
	AgainAutomation string
	WentOn          RanAgain
	// Holds is what the values it has from that one may hold, as the entry of its
	// start says it, "" for nothing.
	Holds string
}

const shownRunCols = `r.id, r.automation, r.version, r.approval, r.start, r.started_by, r.began_at, r.state, r.reason, r.waits_for,
	r.until, r.step, r.progress, r.begun, r.place, r.asked_at, r.ended_at, r.outer_run, r.outer_path, r.outer_try, r.depth, r.by_failure, r.flow, coalesce(x.by_name, ''), x.at,
	r.about, r.fact_name, r.fact_event, r.fact_at, coalesce(o.automation, ''), coalesce(s.run, ''), coalesce(b.automation, ''),
	r.again_of, r.again_step, coalesce(a.automation, ''), coalesce(w.id, ''), coalesce(w.state, ''), coalesce(w.started_by, ''), coalesce(w.began_at, 'epoch'),
	CASE WHEN r.again_of <> '' THEN coalesce((SELECT l.entry::json->>'holds' FROM automation_run_log l WHERE l.run = r.id AND l.number = 1), '') ELSE '' END`

// shownRuns: another run that is on its way out (swept) has no page, so it is
// named without its automation and no page leads to it.
const shownRuns = ` FROM automation_runs r LEFT JOIN automation_run_stops x ON x.run = r.id
	LEFT JOIN automation_runs o ON o.id = r.outer_run AND r.outer_run <> '' AND NOT o.swept
	LEFT JOIN automation_runs a ON a.id = r.again_of AND r.again_of <> '' AND NOT a.swept
	LEFT JOIN automation_runs w ON w.again_of = r.id AND w.again_of <> '' AND w.state <> 'stopped'
	LEFT JOIN automation_failed_starts s ON s.started = r.id AND s.started <> '' LEFT JOIN automation_runs b ON b.id = s.run AND NOT b.swept`

func scanShown(row pgx.Row) (ShownRun, error) {
	var s ShownRun
	run, err := scanRun(row, &s.Flow, &s.StoppedBy, &s.StoppedAt, &s.About, &s.FactName, &s.FactEvent, &s.FactAt,
		&s.OuterAutomation, &s.FailedRun, &s.FailedAutomation, &s.AgainOf.Run, &s.AgainOf.Step, &s.AgainAutomation,
		&s.WentOn.ID, &s.WentOn.State, &s.WentOn.By, &s.WentOn.At, &s.Holds)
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

// ShownSteps is a part of a run's log, in the log's order and without texts.
type ShownSteps struct {
	Entries []RunEntry
	// Around are the entries with which the frames began that the steps stand in.
	Around []RunEntry
	// Total is how often a step began in the run.
	Total int
}

// RunSteps are the entries of a page of a run's log, by the times a step began,
// newest first. While a frame goes on the entries of its steps stand between one
// another's, so those of such a page are found by their paths; of any other they
// are the ones from the entry the last of the page began with to the one before
// the step that began after the first of it.
func (t *AutomationTx) RunSteps(id string, limit, offset int) (out ShownSteps, err error) {
	if out.Total, err = t.stepsBegun(id); err != nil {
		return out, err
	}
	// With the step before the page, where there is one: the page ends there.
	before := min(offset, 1)
	// The inner query passes over the steps before the page without reading them.
	rows, err := t.tx.Query(t.ctx, `SELECT number, coalesce(`+pathOf+`, '') AS path, `+isFrame+` AS frame
		FROM (SELECT number, entry FROM automation_run_log WHERE run = $1 AND `+stepBegan+` ORDER BY number DESC LIMIT $2 OFFSET $3) l
		ORDER BY number DESC`, id, limit+before, offset-before)
	if err != nil {
		return out, err
	}
	began, err := pgx.CollectRows(rows, pgx.RowToStructByPos[beganAt])
	if err != nil || len(began) <= before {
		return out, err
	}
	until := math.MaxInt32
	if before == 1 {
		until = began[0].Number
	}
	err = t.stepsOf(id, began[before:], until, &out)
	return out, err
}

// RunStep are the entries of the one time a step began at path, as RunSteps
// answers them: none where the run has no such path.
func (t *AutomationTx) RunStep(id, path string) (out ShownSteps, err error) {
	if out.Total, err = t.stepsBegun(id); err != nil {
		return out, err
	}
	// The database takes no other text, and no path is one.
	if !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return out, nil
	}
	began := beganAt{Path: path}
	err = t.tx.QueryRow(t.ctx, `SELECT number, `+isFrame+` FROM automation_run_log
		WHERE run = $1 AND `+stepBegan+` AND `+levelOf+` = $2 AND `+pathOf+` = $3 ORDER BY number LIMIT 1`,
		id, level(path), path).Scan(&began.Number, &began.Frame)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	var until int
	if err := t.tx.QueryRow(t.ctx, `SELECT coalesce(min(number), $3) FROM automation_run_log
		WHERE run = $1 AND `+stepBegan+` AND number > $2`, id, began.Number, math.MaxInt32).Scan(&until); err != nil {
		return out, err
	}
	err = t.stepsOf(id, []beganAt{began}, until, &out)
	return out, err
}

// LastPath is the path of the last time the step of that id began, "" where it
// never did.
func (t *AutomationTx) LastPath(id, step string) (path string, err error) {
	if !utf8.ValidString(step) || strings.ContainsRune(step, 0) {
		return "", nil
	}
	err = t.tx.QueryRow(t.ctx, `SELECT coalesce((SELECT `+pathOf+` FROM automation_run_log WHERE run = $1 AND `+stepBegan+`
		AND split_part(regexp_replace(`+pathOf+`, '^.*/', ''), ':', 1) = $2 ORDER BY number DESC LIMIT 1), '')`, id, step).Scan(&path)
	return path, err
}

// isFrame says of a step's entry that it is that of an each or a parallel: a
// step's entry holds no value, so nothing else in it reads like this.
const isFrame = `strpos(entry, '"atOnce":') > 0`

// beganAt is one time a step began. Frame says that it is an each or a parallel.
type beganAt struct {
	Number int
	Path   string
	Frame  bool
}

func (t *AutomationTx) stepsBegun(id string) (n int, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT count(*) FROM automation_run_log WHERE run = $1 AND `+stepBegan+``, id).Scan(&n)
	return n, err
}

// stepsOf reads the entries of steps that began one after another, the newest
// first, the next one after them with the entry until.
func (t *AutomationTx) stepsOf(id string, began []beganAt, until int, out *ShownSteps) (err error) {
	from := began[len(began)-1].Number
	paths, frames := []string{}, []string{}
	for _, b := range began {
		if paths = append(paths, b.Path); b.Frame || strings.Contains(b.Path, "/") {
			frames = append(frames, framesOf(b.Path)...)
			until = 0
		}
	}
	if until > 0 {
		out.Entries, err = t.runPart(id, from, until)
		return err
	}
	if out.Entries, err = t.runPaths(id, paths, from); err != nil || len(frames) == 0 {
		return err
	}
	out.Around, err = t.framesBegun(id, frames)
	return err
}

// FramesAround are the entries with which the frames began that the steps at
// those paths stand in: none for steps that stand in none.
func (t *AutomationTx) FramesAround(id string, paths []string) ([]RunEntry, error) {
	frames := []string{}
	for _, p := range paths {
		frames = append(frames, framesOf(p)...)
	}
	if len(frames) == 0 {
		return nil, nil
	}
	return t.framesBegun(id, frames)
}

// framesBegun are the entries with which the steps at those paths of frames
// began.
func (t *AutomationTx) framesBegun(id string, frames []string) ([]RunEntry, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT number, at, kind, entry FROM automation_run_log
		WHERE run = $1 AND `+stepBegan+` AND `+levelOf+` = ANY($2) AND `+pathOf+` = ANY($3) ORDER BY number`,
		id, levels(frames), frames)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanEntry)
}

// RunChanged are the exits of a run that may have found their command changed,
// by which such a run ends, in the log's order: whoever reads one holds it to
// its own reason, as the progress of a step holds what a service answered.
func (t *AutomationTx) RunChanged(id string) ([]RunEntry, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT number, at, kind, entry FROM automation_run_log
		WHERE run = $1 AND kind = 'exit' AND strpos(entry, '"exit":"failed","reason":"command-changed"') > 0 ORDER BY number`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanEntry)
}

// stepBegan says of an entry that a step began with it, in this run or in the older
// one it goes on for.
const stepBegan = `kind IN ('step', 'kept')`

// level is what a path begins with, as levelOf has it.
func level(path string) string { return path[:strings.LastIndexByte(path, '/')+1] }

func levels(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = level(p)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// framesOf are the paths of the frames' steps a path stands in, linesOf those of
// the items and, with their frame's path, the branches.
func framesOf(path string) []string {
	out := linesOf(path)
	for i, line := range out {
		if last, _, each := strings.Cut(line[len(level(line)):], "["); each {
			out[i] = level(line) + last
		}
	}
	return out
}

func linesOf(path string) (out []string) {
	for i, r := range path {
		if r == '/' {
			out = append(out, path[:i])
		}
	}
	return out
}

// linesAbout are the lines of all those paths, each once.
func linesAbout(paths []string) []string {
	lines := []string{}
	for _, p := range paths {
		lines = append(lines, linesOf(p)...)
	}
	slices.Sort(lines)
	return slices.Compact(lines)
}

// runPaths are the entries of the steps with those paths, none of which began
// before the entry from, with the ends of the items and branches they stand in
// and of the run.
func (t *AutomationTx) runPaths(id string, paths []string, from int) ([]RunEntry, error) {
	lines := linesAbout(paths)
	rows, err := t.tx.Query(t.ctx, `SELECT number, at, kind, entry FROM automation_run_log
		WHERE run = $1 AND number >= $2 AND `+levelOf+` = ANY($5) AND `+pathOf+` = ANY($6) AND kind <> 'item'
		UNION ALL `+linesAndEnd+`
		ORDER BY number`, id, from, levels(lines), lines, levels(paths), paths)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanEntry)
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
// characters, the run's input to input: a long one is not read. What no page
// shows is left: the parameters' values, the texts of a frame's items, and what
// a run again has of the calls before it.
func (t *AutomationTx) RunTexts(id string, numbers []int, most, input int) ([]ShownText, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT number, part, size, left(body, CASE WHEN part = 'input' THEN $4::int ELSE $3::int END)
		FROM automation_run_texts WHERE run = $1 AND number = ANY($2) AND part NOT IN ('settings', 'value', 'older') AND part NOT LIKE 'item/%'`, id, numbers, most, input)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ShownText])
}

// InnerNow is how an inner run stands now. One of a paused automation that has
// not begun yet is paused too: that is why it doesn't.
type InnerNow struct {
	State, Reason, WaitsFor string
	Until                   *time.Time
}

// InnerNow are those of the runs with these ids that are there.
func (t *AutomationTx) InnerNow(ids []string) (map[string]InnerNow, error) {
	out := map[string]InnerNow{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := t.tx.Query(t.ctx, `SELECT r.id, CASE WHEN r.ended_at IS NULL AND `+pausedRuns+` THEN 'paused' ELSE r.state END, r.reason, r.waits_for, r.until
		FROM automation_runs r WHERE r.id = ANY($1) AND NOT r.swept`, ids)
	if err != nil {
		return nil, err
	}
	var id string
	var n InnerNow
	_, err = pgx.ForEachRow(rows, []any{&id, &n.State, &n.Reason, &n.WaitsFor, &n.Until}, func() error { out[id] = n; return nil })
	return out, err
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
