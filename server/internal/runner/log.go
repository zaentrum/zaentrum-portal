package runner

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The run log (the section of that name). A run's state is its log: entries are
// only added, and State is what they come to, one after another.

// The kinds of entry.
const (
	kindStart    = "start"    // what started it, with its input and the parameters
	kindPlace    = "place"    // it has one of the places
	kindStep     = "step"     // a step begins, with what it was given
	kindPlan     = "plan"     // a plan that didn't come: nothing was sent; or one a script asked for
	kindCall     = "call"     // a call's number, plan and request, before it is sent
	kindAgain    = "again"    // the same request, before it is sent again
	kindAnswer   = "answer"   // what came back
	kindFollow   = "follow"   // what the call began is waited for
	kindFollowed = "followed" // how that ended, with the last answer
	kindDue      = "due"      // a pause between two tries is over
	kindExit     = "exit"     // a step ended, by which exit
	kindItem     = "item"     // an item or a branch of a frame ended
	kindPaused   = "paused"
	kindResumed  = "resumed"
	kindEnd      = "end"
	kindAwait    = "await"    // the step waits for a fact
	kindMet      = "met"      // one met it
	kindAsk      = "ask"      // the admins are asked, and the step waits for one
	kindAnswered = "answered" // one said yes or no
	kindWants    = "wants"    // a script asks for a plan or a call, with its inputs
	kindGave     = "gave"     // what a script gave
	kindRuns     = "runs"     // another automation's run began inside the step, and is waited for
	kindRan      = "ran"      // how that ended, or why there is none
	// Of a run that goes on where another failed (again.go).
	kindKept = "kept" // one time a step began in the older run, as it stood there
	kindHeld = "held" // another entry of the older run that is needed on
	kindFrom = "from" // where the older run stands, and this one goes on
	kindBack = "back" // an item or a branch that failed there goes on
	// Of a test (trial.go): the answer of what was not called.
	kindTaken = "taken"
)

// The parts of an entry that are long, each a text of its own.
const (
	partInput    = "input"
	partSettings = "settings"
	partGiven    = "given"
	partPlan     = "plan"
	partRequest  = "request"
	partAnswer   = "answer"
	partItem     = "item/" // of a frame's step, with the item's number
	partValue    = "value" // of an item's end: what gives says
	partOlder    = "older" // of where a run again goes on: what the older ones did
)

// What an answer entry says came back.
const (
	cameAnswered = "answered"
	cameRefused  = "refused"
	cameNothing  = "no-answer"
	cameTooLarge = "answer-too-large"
	// Nothing was sent: the service's declaration couldn't be read, which is a
	// try; or the check before the pass said no, which is none.
	cameSilent = "silent"
	cameHeld   = "held"
)

// Entry is one entry of a run's log.
type Entry struct {
	Number int       `json:"-"`
	At     time.Time `json:"-"` // by the database's clock
	Kind   string    `json:"-"`

	Start string `json:"start,omitempty"`

	Path string     `json:"path,omitempty"` // of the step, with its visit
	By   string     `json:"by,omitempty"`   // who started it, stopped it or answered
	Step string     `json:"step,omitempty"`
	Late *time.Time `json:"late,omitempty"` // when its limit is over

	Call int        `json:"call,omitempty"`
	Key  string     `json:"key,omitempty"`
	Sent *time.Time `json:"sent,omitempty"` // of a plan: it has no entry before
	// Wait is how long the end of what the call begins is waited for, as the
	// command said before it was sent: "20m0s". Nobody is asked for it after.
	Wait string `json:"wait,omitempty"`
	// Nothing: of a call that sends nothing, as its plan said there is nothing to
	// do. It is answered null.
	Nothing bool `json:"nothing,omitempty"`

	Came    string `json:"came,omitempty"`
	Code    string `json:"code,omitempty"`    // the service's
	Details string `json:"details,omitempty"` // its own sentence

	// Of what a script asks for: wantsPlan or wantsCall, the command, and of a
	// call the entry of the plan it goes by, 0 where the script has none for it.
	Wants   string `json:"wants,omitempty"`
	Command string `json:"command,omitempty"`
	Seen    int    `json:"seen,omitempty"`
	// Line is where in a script's code the reason is.
	Line int `json:"line,omitempty"`

	Until *time.Time `json:"until,omitempty"`

	Exit     string    `json:"exit,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Field    string    `json:"field,omitempty"` // the value the reason is about
	Next     string    `json:"next,omitempty"`
	Progress *Progress `json:"progress,omitempty"`
	// Page is what an answer of a command with pages held: its text is cut
	// after the run's end, the counts stay.
	Page *Paged `json:"page,omitempty"`
	// Fact is the fact that began the run, or that met a wait.
	Fact *FactRef `json:"fact,omitempty"`

	State string `json:"state,omitempty"`

	// Inner is a run inside this one, of that automation and version; Call is
	// which of the step's tries it is.
	Inner      string `json:"inner,omitempty"`
	Automation string `json:"automation,omitempty"`
	Version    int    `json:"version,omitempty"`
	// Outer is the run and the step's path in it that began this one.
	Outer *OuterRef `json:"outer,omitempty"`

	// Of a run again: Again is the run it is of, on its start, and Holds what the
	// values it has from there may hold. Of an entry kept from there: Was is what
	// it was, "" of one that says of a step all there is, and Began and Over are
	// its times there. Stood is the run's own line as such a step began, without the
	// answers. Stands is where the older run stood.
	Again  string     `json:"again,omitempty"`
	Holds  flow.Kept  `json:"holds,omitempty"`
	Was    string     `json:"was,omitempty"`
	Began  *time.Time `json:"began,omitempty"`
	Over   *time.Time `json:"over,omitempty"`
	Stood  *Line      `json:"stood,omitempty"`
	Stands *Stands    `json:"stands,omitempty"`

	// Of a frame's step: how many items or branches there are, how many of them
	// are done, and how many at once. Branch is the one that ended.
	Of     int    `json:"of,omitempty"`
	Do     int    `json:"do,omitempty"`
	AtOnce int    `json:"atOnce,omitempty"`
	Branch string `json:"branch,omitempty"`

	// Of a test: Unsent is of a call that is written and never sent, Taken where
	// the answer of one is from, TakenTyped or TakenRun, and NotCalled of an exit
	// where the path ends as there is none. Cut says that the run had one of which
	// only the beginning is kept, Problem why the step was not begun.
	Unsent    bool   `json:"unsent,omitempty"`
	Taken     string `json:"taken,omitempty"`
	NotCalled bool   `json:"notCalled,omitempty"`
	Cut       bool   `json:"cut,omitempty"`
	Problem   string `json:"problem,omitempty"`

	Size  int64             `json:"size,omitempty"` // of its texts together
	Texts map[string]string `json:"-"`
	// Told is what the step tells, written with the entry and not part of it.
	Told *store.Told `json:"-"`
	// Ask is what the step asks, written with the entry and not part of it;
	// IsLate says that the entry ends a question whose time is over.
	Ask    *store.Question `json:"-"`
	IsLate bool            `json:"-"`
	// Stops says that the inner run goes on, and that the entry stops it.
	Stops bool `json:"-"`
}

// OuterRef is what a log keeps of the run its own is inside.
type OuterRef struct {
	Run  string `json:"run"`
	Path string `json:"path"`
}

// FactRef is what a log keeps of a fact: its body is a text of its own, the
// run's input or the step's answer.
type FactRef struct {
	Name   string `json:"name"`
	Event  string `json:"eventId"`
	Number int64  `json:"number"`
	// Occurred is of the one that began the run.
	Occurred *time.Time `json:"occurredAt,omitempty"`
}

// Paged counts an answer of a command with pages: the entries of its list, and
// how many there are in all where the command says so.
type Paged struct {
	Entries int    `json:"entries"`
	Total   *int64 `json:"total,omitempty"`
}

// Progress is what a step's progress came to: null for a value that isn't there.
type Progress struct {
	Done json.RawMessage `json:"done"`
	Of   json.RawMessage `json:"of"`
}

// whole says that a campaign's progress is.
func (p *Progress) whole() bool {
	if p == nil {
		return true
	}
	done, _ := decode(p.Done)
	of, _ := decode(p.Of)
	n, ok := number(done)
	m, there := number(of)
	return ok && there && n.Cmp(m) >= 0
}

// keep gives the entry its texts.
func (e *Entry) keep(texts map[string]string) {
	e.Texts, e.Size = map[string]string{}, 0
	for part, text := range texts {
		text = kept(text)
		e.Texts[part] = text
		e.Size += int64(len(text))
	}
}

// kept is a text as the database takes it: UTF-8, without U+0000.
func kept(s string) string {
	if utf8.ValidString(s) && strings.IndexByte(s, 0) < 0 {
		return s
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\ufffd"), "\x00", "\ufffd")
}

// mostDetails is how much of a service's own sentence is kept, in bytes.
const mostDetails = 4 << 10

func clip(s string) string {
	if s = kept(s); len(s) > mostDetails {
		s = strings.ToValidUTF8(s[:mostDetails], "")
	}
	return s
}

// clock is a time as the database keeps it, to the microsecond.
func clock(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func at(t time.Time) *time.Time {
	t = clock(t)
	return &t
}

func (e Entry) stored() store.RunEntry {
	b, err := json.Marshal(e)
	if err != nil {
		panic(err) // its fields are JSON's
	}
	x := store.RunEntry{Number: e.Number, At: e.At, Kind: e.Kind, Entry: string(b), Texts: e.Texts, Told: e.Told, Ask: e.Ask}
	if e.IsLate {
		x.Late = e.Path
	}
	if e.Kind == kindAnswered {
		x.Said = e.Path
	}
	if e.Kind == kindRan {
		x.Inner, x.Stops = e.Inner, e.Stops
	}
	return x
}

// Stands is where a run stands that goes on where another failed, by its own
// entries: the top line, and in its frame the lines that go on.
type Stands struct {
	Line     Line      `json:"line"`
	Path     string    `json:"path"`
	Progress *Progress `json:"progress,omitempty"`
}

// shownOf is an entry as a page reads it: one kept as it was is what it was, at
// its time.
func shownOf(x store.RunEntry) (Entry, error) {
	e, err := entryOf(x)
	if e.Was != "" {
		e.Kind = e.Was
		if e.Began != nil {
			e.At = clock(*e.Began)
		}
	}
	return e, err
}

func entryOf(x store.RunEntry) (Entry, error) {
	var e Entry
	if err := json.Unmarshal([]byte(x.Entry), &e); err != nil {
		return e, fmt.Errorf("entry %d of a run's log: %w", x.Number, err)
	}
	e.Number, e.At, e.Kind = x.Number, clock(x.At), x.Kind
	return e, nil
}
