package api

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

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
// Until, Reason and Inner are those of the last time it began, the others of
// every time. No text of the log is in it.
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
	// Inner is the run inside a step that runs another automation, as it is now.
	Inner *innerView `json:"inner,omitempty"`
	*ofTest
	*frameCounts
}

// frameCounts is what the mark of a frame has beside it, of the last time it
// began. Left are the items that were left and those that have not begun.
// Running are the items, or the branches, that have begun a step and have not
// ended.
type frameCounts struct {
	Total   int `json:"total"`
	Done    int `json:"done"`
	Failed  int `json:"failed"`
	Left    int `json:"left"`
	Running int `json:"running"`
	// Shown is the item the marks of the steps in it are of, as those of an each
	// are of one item: the one asked for, else the first that failed, else the
	// one whose step ended the run as its command was changed, else the one that
	// began last. A parallel has none.
	Shown int `json:"shown,omitempty"`
	// untold: the log can't say how many are running, so the mark of the frame
	// has no counts while it goes on.
	untold bool
}

// itemsAsked reads item=<frame's id>:<n>, once for each frame whose steps are to
// be shown of that item.
func itemsAsked(list []string) (map[string]int, bool) {
	out := map[string]int{}
	for _, x := range list {
		frame, number, _ := strings.Cut(x, ":")
		n, err := strconv.Atoi(number)
		if _, twice := out[frame]; twice || frame == "" || err != nil || n < 1 || strconv.Itoa(n) != number {
			return nil, false
		}
		out[frame] = n
	}
	return out, true
}

// marksRead is what the marks of a run are made from.
type marksRead struct {
	marks   []store.RunMark
	entries []store.RunEntry
	frames  map[string]*frameCounts // by the frame's step
}

// branches are those of a parallel that have begun a step, by their numbers,
// and how many have ended.
type branches struct {
	counts *frameCounts
	ended  int
	begun  map[int]bool
}

// readMarks reads the marks of a run: those of its own steps, then those in each
// frame of them, and so on. asked is the item that is shown of a frame; a number
// past its list is as none. changed is the path of the step that ended the run
// as its command was changed, "" where none did.
func readMarks(tx *store.AutomationTx, id string, f *runner.Flow, asked map[string]int, changed string) (out marksRead, err error) {
	out.frames = map[string]*frameCounts{}
	parallels := map[string]*branches{} // by the level of their steps
	for levels := []string{""}; len(levels) > 0; {
		marks, entries, err := tx.RunMarks(id, levels)
		if err != nil {
			return out, err
		}
		levels = nil
		out.marks, out.entries = append(out.marks, marks...), append(out.entries, entries...)
		for _, m := range marks {
			if p := parallels[m.Level]; p != nil {
				p.begun[f.Branch(m.Step)] = true
			}
			i := slices.IndexFunc(entries, func(e store.RunEntry) bool { return e.Number == m.Number })
			at, frame := runner.FrameOf(entries[i])
			if !frame {
				continue
			}
			ended, err := tx.RunEnded(id, m.Level, m.Path)
			if err != nil {
				return out, err
			}
			c := &frameCounts{Total: at.Of, Done: ended.Done, Failed: ended.Failed}
			out.frames[m.Step] = c
			// Where the run's code can't be read any more, the log says which of
			// the two a frame is.
			if kind := f.Kind(m.Step); kind == "parallel" || kind == "" && !at.Each {
				parallels[m.Path+"/"] = &branches{counts: c, ended: ended.All, begun: map[int]bool{}}
				levels = append(levels, m.Path+"/")
				continue
			}
			begun := at.Do
			if ended.All < at.Do {
				if begun, err = tx.RunBegun(id, m.Path, ended.All, min(at.Do, ended.All+at.AtOnce)); err != nil {
					return out, err
				}
			}
			c.Running = begun - ended.All
			if c.Shown = asked[m.Step]; c.Shown == 0 || c.Shown > at.Of {
				if c.Shown = ended.Fell; c.Shown == 0 {
					if c.Shown = itemOn(changed, m.Path); c.Shown == 0 {
						c.Shown = begun
					}
				}
			}
			if c.Shown > 0 {
				levels = append(levels, m.Path+"["+strconv.Itoa(c.Shown)+"]/")
			}
		}
	}
	for _, p := range parallels {
		// Which branch a step is of, its flow says, not its path.
		switch {
		case !p.begun[0]:
			p.counts.Running = len(p.begun) - p.ended
		case p.ended < p.counts.Total:
			p.counts.untold = true
		}
	}
	// In the log's order, and the run's end, which each level came with, once.
	slices.SortFunc(out.entries, func(a, b store.RunEntry) int { return cmp.Compare(a.Number, b.Number) })
	out.entries = slices.CompactFunc(out.entries, func(a, b store.RunEntry) bool { return a.Number == b.Number })
	return out, nil
}

// itemOn is the item of the frame at frame that a path stands in, 0 for none.
func itemOn(path, frame string) int {
	rest, in := strings.CutPrefix(path, frame+"[")
	number, _, _ := strings.Cut(rest, "]")
	n, err := strconv.Atoi(number)
	if !in || err != nil {
		return 0
	}
	return n
}

// marksOf makes the marks of a run from what was read of it. The state of one is
// that of the step's own row in the list of steps, made by the same code, around
// as that takes it.
func marksOf(read marksRead, f *runner.Flow, run store.RunRow, around []store.RunEntry, inner map[string]store.InnerNow) ([]markView, error) {
	// A step's own row is the same without any text.
	rows, err := runner.Rows(read.entries, f, run, func(runner.TextAt) bool { return false }, around...)
	if err != nil {
		return nil, err
	}
	out := []markView{}
	for _, m := range read.marks {
		of := func(r runner.Row) bool { return r.Step == m.Step }
		// The newest first: the step's own row, not the plan of its call,
		// where there is one, nor what a script asked for.
		own := func(r runner.Row) bool { return of(r) && r.Kind != runner.KindPlan && !r.Asked }
		i := slices.IndexFunc(rows, own)
		if i < 0 {
			i = slices.IndexFunc(rows, of)
		}
		row := rows[i]
		// The time began with the first of its rows: a call that was refused
		// is followed by a row of its own.
		began := row.Began
		for _, r := range rows[i:] {
			if own(r) {
				began = r.Began
			}
		}
		c := read.frames[m.Step]
		if c != nil {
			if row.Ended != nil {
				c.Running, c.untold = 0, false // what its end cut off is left
			}
			if c.Left = c.Total - c.Done - c.Failed - c.Running; c.untold {
				c = nil
			}
		}
		// Where a path of a test ended is no exit; an option may have its name.
		if f.Kind(m.Step) != "choose" {
			m.Exits = slices.DeleteFunc(m.Exits, func(exit string) bool { return exit == runner.RowNotCalled })
		}
		out = append(out, markView{Step: m.Step, ofTest: testedOf(row), Times: m.Times, Path: row.Path, State: row.State, Began: stamp(began),
			Ended: stampOf(row.Ended), Until: stampOf(row.Until), Reason: row.Reason, Exits: m.Exits, Inner: innerOf(row.Inner, inner), frameCounts: c})
	}
	return out, nil
}
