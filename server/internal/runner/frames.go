package runner

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// The frames of a flow (section The flow, R.C48): an each does its steps for
// every item of a list, a parallel its branches side by side. Each item and each
// branch that goes on is a Line of the run, as the run's own steps are one.
//
// A line is known by its key: "" for the run's own, the path of an item,
// batch:1[17], and of a branch the frame's path with its number, both:1#2. A
// step's path and its id say which line it is of, so a log needs no more.
//
// After the first failure in a frame that stops, nothing in it begins and no
// call is sent that was not: that follows from the log, as the failure is in it.
// A line has failed with the exit that names no step, or with its end where an
// end in it says so.

// mostLines is how many lines a run has beside its own before a frame begins an
// item or a branch only where none of its own goes on.
const mostLines = 200

// Line is one line of steps: which one goes on, which comes next, and what those
// before left.
type Line struct {
	Next string   `json:"next,omitzero"` // the step that begins next
	Cur  *Current `json:"cur,omitzero"`  // the step that goes on
	Exit Exit     `json:"-"`             // of the step that ended last
	Left bool     `json:"-"`             // of a test: it ended there, as nothing was called

	// Waits is what it waits for, forClock or forAction, and Till until when.
	Waits string    `json:"-"`
	Till  time.Time `json:"-"`

	Visits   map[string]int    `json:"visits,omitzero"`  // how often each step began
	Answers  map[string]int    `json:"answers,omitzero"` // the entry of each step's answer
	Reasons  map[string]string `json:"reasons,omitzero"` // why each step that didn't end well didn't
	Straight int               `json:"-"`                // steps since it last waited

	// For the waits for a fact: Prior is when the last step that acts (Flow.acts)
	// before the one that goes on began, and Last the same with that one itself.
	// Before is when the step that goes on, a wait, began the time before, and
	// Waited when each wait began last. Met are the numbers of the facts that met
	// a wait of the line, the first Had of them of the line around it.
	Prior  time.Time            `json:"prior,omitzero"`
	Last   time.Time            `json:"last,omitzero"`
	Before time.Time            `json:"before,omitzero"`
	Waited map[string]time.Time `json:"waited,omitzero"`
	Met    []int64              `json:"met,omitzero"`
	Had    int                  `json:"had,omitzero"`

	// Of an item or a branch: the line around it, the frame's id and the entry
	// it began with, and which one of it this is, from 1.
	Up     string `json:"up,omitzero"`
	Frame  string `json:"frame,omitzero"`
	Entry  int    `json:"entry,omitzero"`
	N      int    `json:"n,omitzero"`
	Prefix string `json:"prefix,omitzero"` // of its steps' paths
}

// Frame is a frame that goes on: the step of the line around it.
type Frame struct {
	// How many there are, are done, and at once.
	Of     int `json:"of"`
	Do     int `json:"do"`
	AtOnce int `json:"atOnce"`
	Begun  int `json:"begun,omitzero"`
	Going  int `json:"-"`
	Done   int `json:"done,omitzero"`
	Failed int `json:"-"`
	// Fell: one failed, the first with the reason First. It may not have ended
	// yet, and is not in Failed then.
	Fell  bool   `json:"-"`
	First string `json:"-"`

	// Of an each: what its results are made of, in the order the items ended,
	// and how long they come to.
	Items []Item `json:"items,omitzero"`
	Size  int64  `json:"size,omitzero"`
	// Large: they can't be kept.
	Large bool `json:"large,omitzero"`

	// What its lines leave the line around it for its waits: the facts that met
	// theirs, and when each began last.
	Met    []int64              `json:"met,omitzero"`
	Waited map[string]time.Time `json:"waited,omitzero"`

	// Of a parallel: what the steps of its branches left, for the line around
	// it once it has ended.
	Answers map[string]int    `json:"answers,omitzero"`
	Reasons map[string]string `json:"reasons,omitzero"`

	// Later are those that began in an older run and go on in this one, before
	// any other begins: each stands where it goes on.
	Later []*Line `json:"later,omitzero"`
}

// Item is one that ended. Entry has its value, 0 where there is none.
type Item struct {
	N      int    `json:"n"`
	Entry  int    `json:"entry,omitzero"`
	State  string `json:"state"`
	Reason string `json:"reason,omitzero"`
}

// stateLeft is an item or a branch that was ended before it was through.
const stateLeft = "left"

// spot is where a step stands: in which frame, "" for none, and in which of its
// branches, from 1.
type spot struct {
	frame  string
	branch int
}

// lay reads the steps of a level and of every frame in it.
func (f *Flow) lay(steps any, at spot) (ids []string) {
	list, _ := steps.([]any)
	for _, x := range list {
		m, ok := x.(flow.M)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		f.steps[id], f.spots[id] = m, at
		inner := f.lay(m["steps"], spot{frame: id})
		branches, _ := m["branches"].([]any)
		for i, b := range branches {
			if b, ok := b.(flow.M); ok {
				inner = append(inner, f.lay(b["steps"], spot{id, i + 1})...)
			}
		}
		f.inside[id] = inner
		ids = append(append(ids, id), inner...)
	}
	return ids
}

func isFrame(step flow.M) bool { return step["kind"] == "each" || step["kind"] == "parallel" }

func (f *Flow) branch(frame string, n int) flow.M {
	branches, _ := f.steps[frame]["branches"].([]any)
	if n < 1 || n > len(branches) {
		return nil
	}
	b, _ := branches[n-1].(flow.M)
	return b
}

// halts says that a frame begins nothing more once one in it failed.
func (f *Flow) halts(frame string) bool { return f.steps[frame]["on-failure"] != "go-on" }

// ─── lines ───────────────────────────────────────────────────────────────────

// line is the line of a key, nil where it doesn't go on.
func (s *State) line(key string) *Line {
	if key == "" {
		return &s.Line
	}
	return s.Lines[key]
}

// keys are the lines that go on, the run's own first and the others in the order
// they began.
func (s *State) keys() []string { return append([]string{""}, s.Open...) }

// place is the line a step's path is of, and the step's id.
func (f *Flow) place(path string) (key, id string) {
	i := strings.LastIndexByte(path, '/')
	id, _, _ = strings.Cut(path[i+1:], ":")
	if i < 0 {
		return "", id
	}
	key = path[:i]
	if n := f.spots[id].branch; n > 0 {
		key += "#" + strconv.Itoa(n)
	}
	return key, id
}

// inner is the line of a frame's item or branch of that number, and its key.
func (r *Run) inner(up string, n int) (string, *Line) {
	around := r.State.line(up)
	c := around.Cur
	// What counts for its first step is what came before the frame.
	l := &Line{Up: up, Frame: c.Step, Entry: c.Entry, N: n, Last: around.Prior, Waited: maps.Clone(around.Waited),
		Met: slices.Clone(around.Met), Had: len(around.Met)}
	if r.Flow.steps[c.Step]["kind"] == "parallel" {
		l.Prefix = c.Path + "/"
		l.Next, _ = r.Flow.branch(c.Step, n)["first"].(string)
		return c.Path + "#" + strconv.Itoa(n), l
	}
	key := c.Path + "[" + strconv.Itoa(n) + "]"
	l.Prefix = key + "/"
	l.Next, _ = r.Flow.steps[c.Step]["first"].(string)
	return key, l
}

// opened is the line of a key that is not there yet, as its first step begins:
// the next one of a frame that goes on.
func (r *Run) opened(key string) (*Line, error) {
	i := strings.LastIndexAny(key, "[#")
	if i < 0 {
		return nil, fmt.Errorf("no line %q", key)
	}
	up, _ := r.Flow.place(key[:i])
	around := r.State.line(up)
	if around == nil || around.Cur == nil || around.Cur.Frame == nil || around.Cur.Path != key[:i] {
		return nil, fmt.Errorf("no frame goes on for the line %q", key)
	}
	f := around.Cur.Frame
	is, l := r.inner(up, f.Begun+1)
	if is != key || f.Begun >= f.Do || f.Going >= f.AtOnce {
		return nil, fmt.Errorf("the line %q is not the next one", key)
	}
	f.Begun++
	f.Going++
	r.lineOf(key, l)
	return l, nil
}

// lineOf puts a line among those that go on.
func (r *Run) lineOf(key string, l *Line) {
	s := &r.State
	if s.Lines == nil {
		s.Lines = map[string]*Line{}
	}
	s.Lines[key] = l
	s.Open = append(s.Open, key)
}

// fell says that a line failed: its frame knows from then on.
func (r *Run) fell(l *Line, reason string) {
	if l.Frame == "" {
		return
	}
	if f := r.State.line(l.Up).Cur.Frame; !f.Fell {
		f.Fell, f.First = true, reason
	}
}

// goesOnInside says that a step is a frame with a line that goes on.
func (c *Current) goesOnInside() bool { return c != nil && c.Frame != nil && c.Frame.Going > 0 }

// stops says that a line is to begin nothing more, as one failed beside it or
// beside a frame it stands in.
func (r *Run) stops(l *Line) bool {
	for l.Frame != "" {
		up := r.State.line(l.Up)
		if up.Cur.Frame.Fell && r.Flow.halts(l.Frame) {
			return true
		}
		l = up
	}
	return false
}

// drops says that what a line waits for is over, as it is to begin nothing more:
// a time, or a try of what was not sent, or was refused. What was sent and not
// answered is sent again all the same, and the end of an action waited for.
func (r *Run) drops(l *Line) bool {
	c := l.Cur
	return c != nil && c.Frame == nil && !c.Flying && !c.Answered && (!c.Open || c.First.IsZero()) && r.stops(l)
}

// more says that the frame of a line begins one more now.
func (r *Run) more(l *Line) bool {
	f := l.Cur.Frame
	return (f.Begun < f.Do || len(f.Later) > 0) && f.Going < f.AtOnce && (f.Going == 0 || len(r.State.Lines) < mostLines) &&
		!(f.Fell && r.Flow.halts(l.Cur.Step)) && !r.stops(l)
}

// busy says that a line has something to do, and waits for nothing.
func (r *Run) busy(l *Line) bool {
	if l.Cur != nil && l.Cur.Frame != nil {
		return l.Cur.Frame.Going == 0 || r.more(l)
	}
	return l.Waits == "" || r.drops(l)
}

// settle says what the run waits for: nothing or a place while one of its lines
// has something to do, else what the line waits for that goes on first.
func (r *Run) settle(now time.Time) {
	s := &r.State
	if s.Paused || s.Ended != "" {
		return
	}
	for _, key := range s.keys() {
		if r.busy(s.line(key)) {
			if s.Place {
				s.For, s.Until = "", time.Time{}
			} else if s.For != forPlace {
				s.For, s.Until, s.Asked = forPlace, time.Time{}, now
			}
			return
		}
	}
	first := s.first()
	s.Place, s.For, s.Until, s.Asked = false, first.Waits, first.Till, time.Time{}
}

// first is the line that waits and goes on before the others.
func (s *State) first() (first *Line) {
	for _, key := range s.keys() {
		if l := s.line(key); l.Waits != "" && (first == nil || sooner(l.goesOn(), first.goesOn())) {
			first = l
		}
	}
	return first
}

// sooner says that a comes before b, where no time is one that never comes.
func sooner(a, b time.Time) bool { return !a.IsZero() && (b.IsZero() || a.Before(b)) }

// goesOn is when a line that waits goes on, or is late: no time where it waits
// for another run and has no limit.
func (l *Line) goesOn() time.Time {
	if l.Cur != nil && sooner(l.Cur.Late, l.Till) {
		return l.Cur.Late
	}
	return l.Till
}

// flying says that a call is under way in one of the lines, or that whoever sent
// it is gone.
func (s *State) flying() bool {
	return slices.ContainsFunc(s.keys(), func(key string) bool {
		c := s.line(key).Cur
		return c != nil && c.Flying
	})
}

// Ending is why the run ends from inside, whatever its frames say: a command
// was changed, or the steps are past their number; "" while it doesn't. Nothing
// begins then, and what is under way is written before the end is.
func (r *Run) Ending() string {
	s := &r.State
	if s.Changed {
		return commandChanged
	}
	for _, key := range s.keys() {
		l := s.line(key)
		switch {
		case l.Cur != nil && l.Cur.Frame != nil:
			if s.Steps >= mostSteps && r.more(l) {
				return overLimit
			}
		case l.Cur == nil && l.Next != "" && (s.Steps >= mostSteps || l.Straight >= mostStraight) && !r.stops(l):
			return overLimit
		case l.Cur != nil && l.Cur.wanted() != nil && !l.Cur.Flying && (s.Steps > mostSteps || l.Straight > mostStraight) && !r.stops(l):
			return overLimit // what the script asks for is past the number itself
		}
	}
	return ""
}

// ─── the ends ────────────────────────────────────────────────────────────────

// ends is an item's or a branch's end: with what gives says, unless it is left,
// and the progress of its frame.
func (r *Run) ends(l *Line, state, reason string, load Load) (Entry, error) {
	up := r.State.line(l.Up)
	step := r.Flow.steps[l.Frame]
	e := Entry{Kind: kindItem, Path: strings.TrimSuffix(l.Prefix, "/"), State: state, Reason: reason}
	if step["kind"] == "parallel" {
		e.Branch, _ = r.Flow.branch(l.Frame, l.N)["name"].(string)
	}
	if gives, ok := step["gives"]; ok && state != stateLeft {
		text, err := r.values(l, load).asJSON("gives", gives)
		if err != nil && !isFault(err) {
			return e, err
		}
		if err == nil && text != "" {
			e.keep(map[string]string{partValue: text})
			if r.State.Kept+e.Size > mostKept {
				e.Texts, e.Size, e.Came = nil, 0, cameTooLarge
			}
		}
	}
	f := up.Cur.Frame
	done, failed := f.Done, f.Failed
	switch state {
	case "done":
		done++
	case "failed":
		failed++
	}
	var err error
	e.Progress, err = r.frameProgress(up, numbers(f, done, failed)+"}", load)
	return e, err
}

// numbers begin a frame's answer.
func numbers(f *Frame, done, failed int) string {
	return fmt.Sprintf(`{"done":%d,"failed":%d,"left":%d`, done, failed, f.Of-done-failed)
}

// frameProgress is the progress of a frame that answers so far what own says.
// What else it names can't change while the frame goes on, and is read once.
func (r *Run) frameProgress(l *Line, own string, load Load) (*Progress, error) {
	if r.fixed == nil {
		r.fixed = map[string]map[string]json.RawMessage{}
	}
	if r.fixed[l.Cur.Path] == nil {
		r.fixed[l.Cur.Path] = map[string]json.RawMessage{}
	}
	v := r.values(l, load)
	v.own, v.ownText, v.fixed = l.Cur.Step, own, r.fixed[l.Cur.Path]
	return r.progress(r.Flow.steps[l.Cur.Step], v)
}

// closes ends a frame in which nothing goes on and nothing begins.
func (r *Run) closes(l *Line, load Load) (Entry, error) {
	c, f := l.Cur, l.Cur.Frame
	step := r.Flow.steps[c.Step]
	text := numbers(f, f.Done, f.Failed)
	if step["kind"] == "each" {
		results, err := r.results(f, load)
		if err != nil {
			return Entry{}, err
		}
		if text += `,"results":` + results; results == "" || len(text) >= mostAnswer {
			return r.failed(step, c.Path, answerTooLarge, ""), nil
		}
	}
	text += "}"
	if r.State.Kept+int64(len(text)) > mostKept {
		return r.failed(step, c.Path, answerTooLarge, ""), nil
	}
	next, _ := step["next"].(string)
	e := Entry{Kind: kindExit, Path: c.Path, Exit: "next", Next: next}
	if f.Fell {
		e = r.failed(step, c.Path, f.First, "")
	}
	e.keep(map[string]string{partAnswer: text})
	var err error
	e.Progress, err = r.frameProgress(l, text, load)
	return e, err
}

// result is an entry of results up to its value.
func (i Item) result() string {
	reason := ""
	if i.Reason != "" {
		reason = `,"reason":` + written(i.Reason)
	}
	return fmt.Sprintf(`{"index":%d,"state":%q%s,"value":`, i.N, i.State, reason)
}

// results are those of an each in the order of its items, and "" where they are
// past what is kept: then no value is read.
func (r *Run) results(f *Frame, load Load) (string, error) {
	if f.Large || f.Size > mostAnswer {
		return "", nil
	}
	items := slices.SortedFunc(slices.Values(f.Items), func(a, b Item) int { return cmp.Compare(a.N, b.N) })
	entries := []int{}
	for _, i := range items {
		if i.Entry > 0 {
			entries = append(entries, i.Entry)
		}
	}
	texts := map[int]string{}
	if len(entries) > 0 {
		read := r.Values
		if read == nil {
			read = func(entries []int, _ int64, fn func(int, string)) error {
				for _, entry := range entries {
					text, err := load(entry, partValue)
					if err != nil {
						return err
					}
					fn(entry, text)
				}
				return nil
			}
		}
		if err := read(entries, f.Size, func(entry int, text string) { texts[entry] = text }); err != nil {
			return "", err
		}
	}
	var b strings.Builder
	b.Grow(int(f.Size) + 2)
	b.WriteByte('[')
	for n, i := range items {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(i.result())
		if i.Entry == 0 {
			b.WriteString("null")
		} else if text, ok := texts[i.Entry]; ok {
			b.WriteString(text)
		} else {
			return "", fmt.Errorf("run %s: entry %d has no value", r.ID, i.Entry)
		}
		b.WriteByte('}')
	}
	b.WriteByte(']')
	return b.String(), nil
}

// ─── the beginning ───────────────────────────────────────────────────────────

// opens reads what a frame is to do as it begins: its list, cut where it lies,
// each item a text of its own.
func (r *Run) opens(step flow.M, e *Entry, v *values) (map[string]string, error) {
	if step["kind"] == "parallel" {
		branches, _ := step["branches"].([]any)
		e.Of, e.Do, e.AtOnce = len(branches), len(branches), len(branches)
		return nil, nil
	}
	list, err := v.list("in", step["in"])
	if err != nil {
		return nil, err
	}
	given := M{"in": list}
	atOnce, most := 1, mostItems
	for _, x := range []struct {
		name string
		n    *int
		most int
	}{{"at-once", &atOnce, mostAtOnce}, {"most", &most, mostItems}} {
		if is, ok := step[x.name]; ok {
			if *x.n, err = v.whole(x.name, is, x.most); err != nil {
				return nil, err
			}
			given[x.name] = *x.n
		}
	}
	texts, n := map[string]string{partGiven: written(given)}, 0
	Parts(list, func(_, item []byte) {
		if n++; n <= most {
			texts[partItem+strconv.Itoa(n)] = string(item)
		}
	})
	e.Of, e.Do, e.AtOnce = n, min(n, most), atOnce
	return texts, nil
}

// What an each may be told to do.
const (
	mostAtOnce = 20
	mostItems  = 10_000
)

// ─── the log ─────────────────────────────────────────────────────────────────

// keyAt is the key of the item or the branch an entry is about.
func (f *Flow) keyAt(e Entry) string {
	if e.Branch == "" {
		return e.Path
	}
	_, frame := f.place(e.Path)
	branches, _ := f.steps[frame]["branches"].([]any)
	return e.Path + "#" + strconv.Itoa(1+slices.IndexFunc(branches, func(b any) bool { m, _ := b.(flow.M); return m["name"] == e.Branch }))
}

// endedLine takes the end of an item or a branch.
func (r *Run) endedLine(e Entry) error {
	s := &r.State
	key := r.Flow.keyAt(e)
	l := s.Lines[key]
	if key == "" || l == nil {
		return fmt.Errorf("run %s: entry %d ends a line that doesn't go on: %q", r.ID, e.Number, key)
	}
	if l.Cur.goesOnInside() {
		return fmt.Errorf("run %s: entry %d ends %q, in which something goes on", r.ID, e.Number, key)
	}
	f := s.line(l.Up).Cur.Frame
	f.Going--
	f.Met = append(f.Met, l.Met[l.Had:]...)
	if f.Waited == nil {
		f.Waited = map[string]time.Time{}
	}
	for id, at := range l.Waited {
		if at.After(f.Waited[id]) {
			f.Waited[id] = at
		}
	}
	each := r.Flow.steps[l.Frame]["kind"] == "each"
	switch e.State {
	case "done":
		f.Done++
	case "failed":
		f.Failed++
		r.fell(l, e.Reason)
	case stateLeft:
	default:
		return fmt.Errorf("run %s: entry %d ends a line as %q", r.ID, e.Number, e.State)
	}
	if each && e.State != stateLeft {
		i := Item{N: l.N, State: e.State, Reason: e.Reason}
		value := int64(len("null"))
		if e.Size > 0 {
			i.Entry, value = e.Number, e.Size
		}
		f.Items = append(f.Items, i)
		f.Size += int64(len(i.result())) + value + 2 // the brace and the comma
		f.Large = f.Large || e.Came == cameTooLarge
	}
	if !each {
		if f.Answers == nil {
			f.Answers, f.Reasons = map[string]int{}, map[string]string{}
		}
		for id, entry := range l.Answers {
			f.Answers[id] = entry
		}
		for id, reason := range l.Reasons {
			f.Reasons[id] = reason
		}
	}
	if e.Progress != nil {
		s.Progress = e.Progress
	}
	delete(s.Lines, key)
	s.Open = slices.DeleteFunc(s.Open, func(k string) bool { return k == key })
	return nil
}

// begins forgets what a step left the time before, and of a frame what the steps
// in it did.
func (l *Line) begins(f *Flow, id string) {
	for _, x := range append([]string{id}, f.inside[id]...) {
		delete(l.Answers, x)
		delete(l.Reasons, x)
	}
}

// takes has a line keep what its frame answered, what the steps of its branches
// left, and which facts met waits in it, as the frame ends.
func (l *Line) takes(e Entry) {
	f := l.Cur.Frame
	if f == nil {
		return
	}
	if e.Size > 0 {
		l.answered(l.Cur.Step, e.Number)
	}
	for id, entry := range f.Answers {
		l.answered(id, entry)
	}
	for id, reason := range f.Reasons {
		l.failed(id, reason)
	}
	// One fact may have met waits of several of its lines.
	slices.Sort(f.Met)
	l.Met = append(l.Met, slices.Compact(f.Met)...)
	for id, at := range f.Waited {
		l.waitBegan(id, at)
	}
}

func (l *Line) waitBegan(id string, at time.Time) {
	if l.Waited == nil {
		l.Waited = map[string]time.Time{}
	}
	l.Waited[id] = at
}

func (l *Line) answered(id string, entry int) {
	if l.Answers == nil {
		l.Answers = map[string]int{}
	}
	l.Answers[id] = entry
}

func (l *Line) failed(id, reason string) {
	if l.Reasons == nil {
		l.Reasons = map[string]string{}
	}
	l.Reasons[id] = reason
}

// waited has a line, and each around it, count its steps anew. A test waits for
// nothing: a loop that a run goes round once an hour would ask its services over
// and over.
func (r *Run) waited(l *Line) {
	if r.test != nil {
		return
	}
	for l.Straight = 0; l.Frame != ""; l.Straight = 0 {
		l = r.State.line(l.Up)
	}
}
