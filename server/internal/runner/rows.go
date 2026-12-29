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
// call are one row, with the last one's word.

// The states of a row, the words of a run's.
const (
	rowRunning = "running"
	rowWaiting = "waiting"
	rowDone    = "done"
	rowFailed  = "failed"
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

// Row is one step at one time, or the plan of its call.
type Row struct {
	Path, Step, Kind, Command, Title string
	Visit                            int

	State string
	Began time.Time
	Ended *time.Time
	// Until is when a row that waits goes on, or is late.
	Until *time.Time

	Exit, Reason, Field, Code, Details string

	// Number and Key are the call's.
	Number int
	Key    string
	Tries  []Try

	Given, Request, Answer, Followed *TextAt
	// Page is the counts of the call's answer, of a command with pages.
	Page *Paged

	// refused: the call's last try did nothing, and the next is another call.
	refused bool
}

// visit is the rows of one time a step began, as far as they are read.
type visit struct {
	rows []*Row
	call *Row // the step's row, with the call that goes on
	plan *Row // the plan of the call that comes
}

// planned is the row of the plan of the call that comes, before the step's own
// row in time.
func (v *visit) planned(number int, began time.Time) *Row {
	if v.plan == nil {
		v.plan = &Row{Path: v.call.Path, Step: v.call.Step, Visit: v.call.Visit, Kind: KindPlan, Command: v.call.Command,
			Title: v.call.Title, Began: began, State: rowRunning, Number: number}
		v.rows = slices.Insert(v.rows, len(v.rows)-1, v.plan)
	}
	return v.plan
}

// next is the step's row of a new call, where the one before did nothing.
func (v *visit) next(at time.Time) {
	if !v.call.refused {
		return
	}
	was := v.call
	if was.State, was.Until = rowFailed, nil; len(was.Tries) > 0 {
		was.Ended = was.Tries[len(was.Tries)-1].Ended
	}
	v.call = &Row{Path: was.Path, Step: was.Step, Visit: was.Visit, Kind: was.Kind, Command: was.Command, Title: was.Title,
		Began: at, State: rowRunning, Given: was.Given}
	v.rows = append(v.rows, v.call)
}

// Rows are the rows of a part of a run's log, newest first. The part begins
// where a step does. f is the run's flow, run its row, and has says which texts
// the log holds.
func Rows(entries []store.RunEntry, f *Flow, run store.RunRow, has func(TextAt) bool) ([]Row, error) {
	all := []*visit{}
	var v *visit
	text := func(entry int, part string) *TextAt {
		if at := (TextAt{entry, part}); has(at) {
			return &at
		}
		return nil
	}
	for _, x := range entries {
		e, err := entryOf(x)
		if err != nil {
			return nil, err
		}
		if e.Kind == kindStep {
			step := f.steps[e.Step]
			kind, _ := step["kind"].(string)
			command, _ := step["command"].(string)
			title, _ := step["title"].(string)
			n, _ := strconv.Atoi(e.Path[strings.LastIndexByte(e.Path, ':')+1:])
			row := &Row{Path: e.Path, Step: e.Step, Visit: n, Kind: kind, Command: command, Title: title, Began: e.At,
				State: rowRunning, Given: text(e.Number, partGiven), Until: e.Until}
			if e.Until != nil {
				row.State = rowWaiting
			}
			v = &visit{rows: []*Row{row}, call: row}
			all = append(all, v)
			continue
		}
		if e.Kind == kindEnd {
			if v != nil {
				v.end(e)
			}
			continue
		}
		if v == nil {
			continue // what stands before the first step
		}
		at := e.At
		switch e.Kind {
		case kindPlan:
			v.next(at)
			sent := at
			if e.Sent != nil {
				sent = *e.Sent
			}
			p := v.planned(v.call.Number+1, sent)
			p.Tries = append(p.Tries, Try{At: sent, Ended: &at, Came: e.Came, Code: e.Code, Details: e.Details})
			p.State, p.Code, p.Details, p.Ended, p.Until = rowFailed, e.Code, e.Details, &at, e.Until
			if e.Until != nil {
				p.State, p.Ended = rowWaiting, nil
			}
		case kindCall:
			v.next(at)
			if answer := text(e.Number, partPlan); answer != nil {
				p := v.planned(e.Call, at)
				p.Tries = append(p.Tries, Try{At: at, Ended: &at, Came: cameAnswered})
				p.State, p.Number, p.Answer, p.Ended, p.Until, p.Code, p.Details = rowDone, e.Call, answer, &at, nil, "", ""
			} else if v.plan != nil {
				// A command without a plan: what didn't come before the call
				// was part of the call.
				v.call.Tries = append(v.call.Tries, v.plan.Tries...)
				v.rows = slices.DeleteFunc(v.rows, func(r *Row) bool { return r == v.plan })
			}
			v.plan = nil
			c := v.call
			c.Number, c.Key, c.Request, c.State, c.Until = e.Call, e.Key, text(e.Number, partRequest), rowRunning, nil
			c.Tries = append(c.Tries, Try{At: at})
		case kindAgain:
			c := v.call
			c.State, c.Until = rowRunning, nil
			c.Tries = append(c.Tries, Try{At: at})
		case kindAnswer:
			c := v.call
			if n := len(c.Tries); n > 0 {
				t := &c.Tries[n-1]
				t.Ended, t.Came, t.Code, t.Details = &at, e.Came, e.Code, e.Details
			}
			c.Code, c.Details, c.Until = e.Code, e.Details, e.Until
			c.refused = e.Came == cameRefused || e.Came == cameTooLarge
			if e.Came == cameAnswered {
				c.Answer, c.Page = text(e.Number, partAnswer), e.Page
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
		case kindExit:
			c := v.call
			c.Exit, c.Reason, c.Field, c.Ended, c.Until = e.Exit, e.Reason, e.Field, &at, nil
			if e.Code != "" || e.Details != "" {
				c.Code, c.Details = e.Code, e.Details
			}
			c.State = rowDone
			if e.Exit == "failed" || e.Exit == "late" {
				c.State = rowFailed
			}
			// What else is open of the step ends with it: a plan that waited
			// for its next try.
			for _, r := range v.rows {
				if r.Ended == nil && r != c {
					r.State, r.Reason, r.Ended, r.Until = c.State, e.Reason, &at, nil
				}
			}
		case kindPlace, kindPaused, kindResumed, kindStart, kindItem:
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
