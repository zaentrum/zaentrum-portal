package api

import (
	"slices"

	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What a run's drawing is made from (section A run's page): asked for with a
// run's page as drawing, the flow the run runs and a mark for each step of it
// the run came to. A page holds some of a run's steps, a mark says of every one.

// The values of drawing: with the flow, and without it, what a page asks for
// again while the run goes on.
const (
	drawingWhole = "1"
	drawingMarks = "marks"
)

// markView is one step of a run on its drawing. Path, State, Began, Ended,
// Until and Reason are those of the last time it began, the others of every
// time. No text of the log is in it.
type markView struct {
	Step  string `json:"step"`
	Times int    `json:"times"`
	// Path is what step= takes.
	Path   string   `json:"path"`
	State  string   `json:"state"`
	Began  string   `json:"began"`
	Ended  string   `json:"ended,omitempty"`
	Until  string   `json:"until,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Exits  []string `json:"exits"`
}

// marksOf makes the marks of a run from what RunMarks read. The state of one is
// that of the step's own row in the list of steps, made by the same code.
func marksOf(marks []store.RunMark, entries []store.RunEntry, run store.RunRow) ([]markView, error) {
	// A step's own row is the same without the flow and without any text.
	rows, err := runner.Rows(entries, runner.NewFlow(nil, nil), run, func(runner.TextAt) bool { return false })
	if err != nil {
		return nil, err
	}
	out := []markView{}
	for _, m := range marks {
		of := func(r runner.Row) bool { return r.Step == m.Step }
		// The newest first: the step's own row, not the plan of its call,
		// where there is one.
		i := slices.IndexFunc(rows, func(r runner.Row) bool { return of(r) && r.Kind != runner.KindPlan })
		if i < 0 {
			i = slices.IndexFunc(rows, of)
		}
		row := rows[i]
		// The time began with the first of its rows: a call that was refused
		// is followed by a row of its own.
		began := row.Began
		for _, r := range rows[i:] {
			if of(r) && r.Kind != runner.KindPlan {
				began = r.Began
			}
		}
		out = append(out, markView{Step: m.Step, Times: m.Times, Path: row.Path, State: row.State, Began: stamp(began),
			Ended: stampOf(row.Ended), Until: stampOf(row.Until), Reason: row.Reason, Exits: m.Exits})
	}
	return out, nil
}
