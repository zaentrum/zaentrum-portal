package runner

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The rows a run's page shows (the sections A run's page and The run log): a
// row is one step at one time, and a plan and its call are two. The tries of one
// call are one row, with the last one's word. A script has its own row, and one
// for each plan and each call it asked for.

// The states of a row, the words of a run's.
const (
	rowRunning = "running"
	rowWaiting = "waiting"
	rowDone    = "done"
	rowFailed  = "failed"
	rowKept    = "kept" // done in an older run
)

// KindPlan is the kind of the row of a plan.
const KindPlan = "plan"

// TextAt names one long text of a run's log.
type TextAt struct {
	Entry int
	Part  string
}

// Try is one time something was asked of a service.
type Try struct {
	At    time.Time
	Ended *time.Time
	// Came is what came back, "" where nothing has yet.
	Came, Code, Details string
}

// InItem is the item or the branch of a frame a step stands in: the frame's id,
// which one from 1, and how many there are, 0 where that isn't known.
type InItem struct {
	Frame string
	N, Of int
}

// Row is one step at one time, or the plan of its call.
type Row struct {
	Path, Step, Kind, Command, Title string
	// Automation is the one a step runs.
	Automation string
	Visit      int
	// Items are what it stands in, from the outside in.
	Items []InItem

	State string
	Began time.Time
	Ended *time.Time
	// Until is when a row that waits goes on, or is late.
	Until *time.Time

	Exit, Reason, Field, Code, Details string
	// Line is where in a script's code the reason is, 0 where that is nowhere.
	Line int
	// Asked: a script asked for it, of the step that has a row of its own.
	Asked bool
	// Kept: it began in the older run this one goes on for.
	Kept bool

	// Number and Key are the call's.
	Number int
	Key    string
	Tries  []Try

	Given, Request, Answer, Followed *TextAt
	// Page is the counts of the call's answer, of a command with pages.
	Page *Paged

	// Inner is the run of another automation it waits for, or waited for.
	Inner *InnerRun

	// Of a test: Taken is where the answer of what was not called is from, Cut
	// that the run had one of which only the beginning is kept, and Problem why the
	// step was not begun.
	Taken, Problem string
	Cut            bool

	// refused: the call's last try did nothing, and the next is another call; of
	// an inner run it ended at over. late is when the step's limit is over.
	refused    bool
	over, late *time.Time
}

// InnerRun is a run inside a step: its id, and what it runs.
type InnerRun struct {
	Run, Automation string
	Version         int
}

// visit is the rows of one time a step began, as far as they are read.
type visit struct {
	rows []*Row
	own  *Row // of a script: the step's row, call is of what it asked for last
	call *Row // the step's row, with the call that goes on
	plan *Row // the plan of the call that comes
}

// planned is the row of the plan of the call that comes, before the step's own
// row in time.
func (v *visit) planned(number int, began time.Time) *Row {
	if v.plan == nil {
		v.plan = &Row{Path: v.call.Path, Step: v.call.Step, Visit: v.call.Visit, Items: v.call.Items, Kind: KindPlan, Command: v.call.Command,
			Title: v.call.Title, Began: began, State: rowRunning, Number: number}
		v.rows = slices.Insert(v.rows, len(v.rows)-1, v.plan)
	}
	return v.plan
}

// asks is the row of what a script asks for.
func (v *visit) asks(e Entry, number int, given *TextAt) {
	kind := "action"
	if e.Wants == wantsPlan {
		kind = KindPlan
	}
	v.call = &Row{Path: v.own.Path, Step: v.own.Step, Visit: v.own.Visit, Items: v.own.Items, Kind: kind, Command: e.Command, Title: v.own.Title,
		Began: e.At, State: rowRunning, Number: number, Given: given, Asked: true}
	v.rows = append(v.rows, v.call)
}

// next is the step's row of a new call, where the one before did nothing.
func (v *visit) next(at time.Time) {
	if !v.call.refused {
		return
	}
	was := v.call
	if was.State, was.Until = rowFailed, nil; len(was.Tries) > 0 {
		was.Ended = was.Tries[len(was.Tries)-1].Ended
	} else {
		was.Ended = was.over
	}
	v.call = &Row{Path: was.Path, Step: was.Step, Visit: was.Visit, Items: was.Items, Kind: was.Kind, Command: was.Command, Title: was.Title,
		Automation: was.Automation, Began: at, State: rowRunning, Given: was.Given, late: was.late}
	v.rows = append(v.rows, v.call)
}

// Rows are the rows of a part of a run's log, newest first: of the steps that
// begin in it. What it has of others is left. f is the run's flow, run its row,
// and has says which texts the log holds. around are the entries with which the
// frames began that the steps stand in, for how many items there are, and,
// where the run ended as a command was changed, the exit that found it.
func Rows(entries []store.RunEntry, f *Flow, run store.RunRow, has func(TextAt) bool, around ...store.RunEntry) ([]Row, error) {
	of, err := framesHave(around)
	if err != nil {
		return nil, err
	}
	changed, err := f.ChangedAt(around)
	if err != nil {
		return nil, err
	}
	all := []*visit{}
	at := map[string]*visit{}
	text := func(entry int, part string) *TextAt {
		if at := (TextAt{entry, part}); has(at) {
			return &at
		}
		return nil
	}
	for _, x := range entries {
		e, err := shownOf(x)
		if err != nil {
			return nil, err
		}
		if e.Kind == kindStep || e.Kind == kindKept {
			step := f.steps[e.Step]
			kind, _ := step["kind"].(string)
			command, _ := step["command"].(string)
			title, _ := step["title"].(string)
			automation, _ := step["flow"].(string)
			n, _ := strconv.Atoi(e.Path[strings.LastIndexByte(e.Path, ':')+1:])
			row := &Row{Path: e.Path, Step: e.Step, Visit: n, Kind: kind, Command: command, Title: title, Automation: automation, Began: e.At,
				State: rowRunning, Given: text(e.Number, partGiven), Until: e.Until, Items: f.items(e.Path, of), late: e.Late}
			if e.Until != nil {
				row.State = rowWaiting
			}
			if row.Kept = e.Was != ""; e.Kind == kindKept {
				// All there is of it.
				row.Kept, row.State, row.Ended, row.Exit, row.Reason = true, rowKept, e.Over, e.Exit, e.Reason
				row.Number, row.Key, row.Given, row.Answer = e.Call, e.Key, nil, text(e.Number, partAnswer)
				if e.Began != nil {
					row.Began = *e.Began
				}
				if e.Inner != "" {
					row.Inner = &InnerRun{e.Inner, e.Automation, e.Version}
				}
				all = append(all, &visit{rows: []*Row{row}, call: row})
				continue
			}
			v := &visit{rows: []*Row{row}, call: row}
			if kind == "script" {
				v.own = row
			}
			all, at[e.Path] = append(all, v), v
			continue
		}
		if e.Kind == kindEnd || e.Kind == kindItem && e.State == stateLeft {
			for _, v := range all {
				switch {
				case e.Kind == kindEnd && e.Reason == commandChanged && beside(v.call.Path, changed):
					v.end(Entry{State: stateLeft, At: e.At})
				case e.Kind == kindEnd || f.isIn(v.call.Path, e):
					v.end(e)
				}
			}
			continue
		}
		v := at[e.Path]
		if v == nil {
			continue
		}
		when := e.At
		if v.own != nil {
			// What a script asks for is counted by its calls, and a plan has the
			// number of the call that comes.
			switch e.Kind {
			case kindWants:
				number := v.call.Number
				if v.call == v.own || v.call.Kind != KindPlan {
					number++
				}
				v.asks(e, number, text(e.Number, partGiven))
				continue
			case kindGave:
				v.own.Answer = text(e.Number, partAnswer)
				continue
			}
		}
		switch e.Kind {
		case kindPlan:
			v.next(when)
			sent := when
			if e.Sent != nil {
				sent = *e.Sent
			}
			p := v.call
			if v.own == nil {
				p = v.planned(v.call.Number+1, sent)
			}
			p.Tries = append(p.Tries, Try{At: sent, Ended: &when, Came: e.Came, Code: e.Code, Details: e.Details})
			p.State, p.Code, p.Details, p.Ended, p.Until = rowFailed, e.Code, e.Details, &when, e.Until
			switch {
			case e.Came == cameAnswered:
				p.State, p.Answer = rowDone, text(e.Number, partAnswer)
			case e.Until != nil:
				p.State, p.Ended = rowWaiting, nil
			}
		case kindCall:
			v.next(when)
			if answer := text(e.Number, partPlan); answer != nil {
				p := v.planned(e.Call, when)
				p.Tries = append(p.Tries, Try{At: when, Ended: &when, Came: cameAnswered})
				p.State, p.Number, p.Answer, p.Ended, p.Until, p.Code, p.Details = rowDone, e.Call, answer, &when, nil, "", ""
			} else if v.plan != nil {
				// A command without a plan: what didn't come before the call
				// was part of the call.
				v.call.Tries = append(v.call.Tries, v.plan.Tries...)
				v.rows = slices.DeleteFunc(v.rows, func(r *Row) bool { return r == v.plan })
			}
			v.plan = nil
			c := v.call
			c.Number, c.Key, c.Request, c.State, c.Until = e.Call, e.Key, text(e.Number, partRequest), rowRunning, nil
			if !e.Unsent {
				c.Tries = append(c.Tries, Try{At: when})
			}
		case kindTaken:
			c := v.call
			if c.Taken, c.Answer, c.Until = e.Taken, text(e.Number, partAnswer), nil; v.own != nil && e.Size > 0 {
				c.State, c.Ended = rowDone, &when
			}
		case kindAgain:
			c := v.call
			c.State, c.Until = rowRunning, nil
			c.Tries = append(c.Tries, Try{At: when})
		case kindAnswer:
			c := v.call
			if n := len(c.Tries); n > 0 {
				t := &c.Tries[n-1]
				t.Ended, t.Came, t.Code, t.Details = &when, e.Came, e.Code, e.Details
			}
			c.Code, c.Details, c.Until = e.Code, e.Details, e.Until
			c.refused = e.Came == cameRefused || e.Came == cameTooLarge
			if e.Came == cameAnswered {
				if c.Answer, c.Page = text(e.Number, partAnswer), e.Page; v.own != nil {
					c.State, c.Ended = rowDone, &when
				}
			}
			if e.Until != nil {
				c.State = rowWaiting
			}
		case kindFollow:
			v.call.State, v.call.Until = rowWaiting, e.Until
		case kindFollowed:
			c := v.call
			c.State, c.Until, c.Followed = rowRunning, nil, text(e.Number, partAnswer)
			if e.Code != "" || e.Details != "" {
				c.Code, c.Details = e.Code, e.Details
			}
		case kindDue:
		case kindRuns:
			v.next(when)
			c := v.call
			c.Number, c.State, c.Until = e.Call, rowWaiting, c.late
			c.Inner = &InnerRun{e.Inner, e.Automation, e.Version}
		case kindRan:
			// Another try is another run, with a row of its own.
			c := v.call
			c.State, c.Reason, c.Field, c.Until, c.Answer = rowRunning, e.Reason, e.Field, e.Until, text(e.Number, partAnswer)
			if c.refused, c.over = true, &when; e.Until != nil {
				c.State = rowWaiting
			}
		case kindAwait, kindAsk:
			v.call.State, v.call.Until = rowWaiting, e.Until
		case kindMet, kindAnswered:
			v.call.State, v.call.Until, v.call.Answer = rowRunning, nil, text(e.Number, partAnswer)
		case kindExit:
			c := v.call
			if v.own != nil {
				c = v.own
			}
			c.Exit, c.Reason, c.Field, c.Line, c.Ended, c.Until = e.Exit, e.Reason, e.Field, e.Line, &when, nil
			if e.Code != "" || e.Details != "" {
				c.Code, c.Details = e.Code, e.Details
			}
			if c.Kind == "each" || c.Kind == "parallel" {
				c.Answer = text(e.Number, partAnswer)
			}
			c.State = rowDone
			switch {
			case e.NotCalled:
				c.State, c.Exit = RowNotCalled, ""
			case e.Exit == "failed" || e.Exit == "late":
				c.State = rowFailed
			}
			c.Problem, c.Cut = e.Problem, e.Cut
			// What else is open of the step ends with it: a plan that waited
			// for its next try.
			for _, r := range v.rows {
				if r.Ended == nil && r != c {
					r.State, r.Reason, r.Ended, r.Until = c.State, e.Reason, &when, nil
				}
			}
		case kindPlace, kindPaused, kindResumed, kindStart, kindItem, kindFrom, kindBack:
		default:
			return nil, fmt.Errorf("entry %d of a run's log is of no kind: %q", e.Number, e.Kind)
		}
	}
	out := []Row{}
	for _, v := range all {
		for _, r := range v.rows {
			// What has no end of its own goes as the run does.
			if r.Ended == nil && run.EndedAt == nil && (run.State == "paused" || r.State == rowRunning) {
				r.State = run.State
			}
			out = append(out, *r)
		}
	}
	slices.Reverse(out)
	return out, nil
}

// end closes what is open of a step as the run ends.
func (v *visit) end(e Entry) {
	at := e.At
	for _, r := range v.rows {
		if r.Ended != nil {
			continue
		}
		r.State, r.Reason, r.Ended, r.Until = e.State, e.Reason, &at, nil
	}
}

// framesHave is how many items or branches each of the frames has, by its path,
// as the entries say with which they began.
func framesHave(around []store.RunEntry) (map[string]int, error) {
	of := map[string]int{}
	for _, x := range around {
		e, err := shownOf(x)
		if err != nil {
			return nil, err
		}
		if e.Kind == kindStep && e.Of > 0 {
			of[e.Path] = e.Of
		}
	}
	return of, nil
}

// InnerOf are the inner runs those entries name.
func InnerOf(entries []store.RunEntry) ([]string, error) {
	runs := []string{}
	for _, x := range entries {
		e, err := shownOf(x)
		if err != nil {
			return nil, err
		}
		if e.Kind == kindRuns || e.Kind == kindKept && e.Inner != "" {
			runs = append(runs, e.Inner)
		}
	}
	return runs, nil
}

// PathsOf are the paths of the steps that begin in those entries.
func PathsOf(entries []store.RunEntry) ([]string, error) {
	paths := []string{}
	for _, x := range entries {
		e, err := shownOf(x)
		if err != nil {
			return nil, err
		}
		if e.Kind == kindStep || e.Kind == kindKept {
			paths = append(paths, e.Path)
		}
	}
	return paths, nil
}

// Named is what names an item's frame, its title else its id, and of a parallel
// the branch's name.
func (f *Flow) Named(i InItem) (title, branch string) {
	title, _ = f.steps[i.Frame]["title"].(string)
	if title == "" {
		title = i.Frame
	}
	if f.Kind(i.Frame) == "parallel" && i.N > 0 {
		branch, _ = f.branch(i.Frame, i.N)["name"].(string)
	}
	return title, branch
}

// ItemsOf are the items and branches the step at path stands in, from the
// outside in. around are the entries with which its frames began.
func (f *Flow) ItemsOf(path string, around []store.RunEntry) ([]InItem, error) {
	of, err := framesHave(around)
	if err != nil {
		return nil, err
	}
	return f.items(path, of), nil
}

// items are the items and branches a path stands in. of is how many there are,
// by the path of the frame.
func (f *Flow) items(path string, of map[string]int) (out []InItem) {
	parts := strings.Split(path, "/")
	for i, part := range parts[:len(parts)-1] {
		id, _, _ := strings.Cut(part, ":")
		in := InItem{Frame: id}
		frame := strings.Join(parts[:i+1], "/")
		if at := strings.LastIndexByte(part, '['); at >= 0 {
			frame = strings.TrimSuffix(frame, part[at:])
			in.N, _ = strconv.Atoi(strings.Trim(part[at:], "[]"))
		} else {
			next, _, _ := strings.Cut(parts[i+1], ":")
			in.N = f.spots[next].branch
		}
		in.Of = of[frame]
		out = append(out, in)
	}
	return out
}

// ChangedAt is the path of the step whose exit found its command changed, the
// first of those in the entries, "" where none did. A frame and a step that runs
// another automation may end with that reason too, of what is inside them.
func (f *Flow) ChangedAt(entries []store.RunEntry) (string, error) {
	for _, x := range entries {
		e, err := shownOf(x)
		if err != nil {
			return "", err
		}
		// Where the run's code can't be read any more, the first one is taken.
		if _, id := f.place(e.Path); e.Kind == kindExit && e.Reason == commandChanged && (f.Kind(id) == "" || f.changed(id, e.Reason)) {
			return e.Path, nil
		}
	}
	return "", nil
}

// beside says that a step of an item or a branch is cut off where the step at
// changed ends its run: it is not a frame that step stands in.
func beside(path, changed string) bool {
	return strings.Contains(path, "/") && !strings.HasPrefix(changed, path+"/") && !strings.HasPrefix(changed, path+"[")
}

// FrameAt is what a frame's step says as it begins: how many items or branches
// there are, how many of them are done, and how many at once. Each says that it
// is an each: it has its list to keep, a parallel nothing.
type FrameAt struct {
	Of, Do, AtOnce int
	Each           bool
}

// FrameOf reads that from the entry of a step, and is false for any other step.
func FrameOf(x store.RunEntry) (FrameAt, bool) {
	e, err := shownOf(x)
	return FrameAt{e.Of, e.Do, e.AtOnce, e.Size > 0}, err == nil && e.Kind == kindStep && e.AtOnce > 0
}

// Branch is which branch of its frame a step stands in, from 1, and 0 where it
// stands in none.
func (f *Flow) Branch(step string) int { return f.spots[step].branch }

// Kind is the kind of a step, "" where the flow has none of that id.
func (f *Flow) Kind(step string) string {
	kind, _ := f.steps[step]["kind"].(string)
	return kind
}

// isIn says that a step's path is of the item or the branch whose end e is.
func (f *Flow) isIn(path string, e Entry) bool {
	rest, in := strings.CutPrefix(path, e.Path+"/")
	if !in || e.Branch == "" {
		return in
	}
	next, _, _ := strings.Cut(rest, ":")
	at := f.spots[next]
	return at.branch > 0 && f.branch(at.frame, at.branch)["name"] == e.Branch
}
