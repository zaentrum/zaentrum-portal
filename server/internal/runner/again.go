package runner

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A run that goes on where another failed (section Running it again from a
// step). It is a run of its own. What it needs of the older one is copied into
// its log, `kept` and `held`, and its entry `from` says where that one stood; so
// it reads its own log alone, and the older one is never changed.
//
// This file finds where it goes on: it reads the older log once more, and keeps
// of each line the last step that failed as it stood before its exit. What was
// done stays done. An action nobody knows the end of is sent again as it was,
// with its key; a script has the answers it got; a frame goes on in the items
// and branches that didn't come to their end; and a step that ran another
// automation runs that run again. Everything else begins anew.

// Origin is a call as the run made it that made it first: its key is of that.
type Origin struct {
	Run  string `json:"run"`
	Path string `json:"path"`
	Call int    `json:"call"`
}

func (o *Origin) key() string { return o.Run + "/" + o.Path + "/" + strconv.Itoa(o.Call) }

// InnerAgain is an inner run that failed and is run again in place of a new one:
// by the version of its automation that runs then, with Now, else by its own.
// Told is what the admin was told of it (RunAgain.Told).
type InnerAgain struct {
	Run  string `json:"run"`
	Now  bool   `json:"now,omitzero"`
	Told string `json:"told"`
}

// Repeated is a call that is made once more though it may have been done, in
// that run. Known says that its answer came.
type Repeated struct {
	Run        string    `json:"run"`
	Automation string    `json:"automation"`
	Path       string    `json:"path"`
	Command    string    `json:"command,omitempty"`
	Key        string    `json:"key,omitempty"`
	At         time.Time `json:"at"`
	Known      bool      `json:"known,omitempty"`
}

// stand is one time a step began, as far as that is needed.
type stand struct {
	id, path string
	entry    int
	began    time.Time
	before   *Line // the line as it began
	at       *Line // the line before its exit, of one that didn't end well or goes on
	exit     Exit
	over     time.Time
	trail    []Entry // its entries, of one with at

	answer int   // the entry of its answer, 0 for none
	size   int64 // of that
	call   int   // the number of its last call
	key    string
	// The inner run it began last, and how that ended.
	inner      string
	innerState string
	automation string
	version    int
}

// pastLine is a line of the older run.
type pastLine struct {
	key  string
	line *Line  // as it stands, or stood last
	done bool   // it came to a good end
	size int64  // what its end added to the results
	cur  *stand // the step that goes on
	last *stand
	// fell is the last step that failed with only steps after it that change
	// nothing, and well the last one that is no end.
	fell, well *stand
	steps      map[string]*stand // the last time each began, on the top level
}

// place in the log of something that a run again may do once more: the steps it
// is in, from the outside in, each with the entry it began with.
type placeIn []struct {
	path  string
	entry int
}

// Doubt is a call of a step that ended, of which nobody knows whether it was
// done, or which was, with Known, and whose answer is not kept.
type Doubt struct {
	Path    string    `json:"path"`
	Command string    `json:"command"`
	Key     string    `json:"key"`
	At      time.Time `json:"at"`
	Known   bool      `json:"known,omitzero"`
	in      placeIn
}

// Before is a run inside a step that ended.
type Before struct {
	Path string `json:"path"`
	Run  string `json:"run"`
	in   placeIn
}

// mark is where a line goes on: what began at the entry cut or after it begins
// once more, and the step at path goes on inside.
type mark struct {
	cut  int
	path string
}

// past is a run that failed, as it is read to go on from it.
type past struct {
	run  *Run
	now  time.Time
	flow *Flow // of the version it goes on with
	// other says that this is another version, and changed which parameters have
	// another value with it.
	other   bool
	changed map[string]bool
	// again finds how an inner run is run again, nil for one that can't be.
	again func(run string) (*InnerAgain, error)

	lines  map[string]*pastLine
	kids   map[string][]*pastLine // of each frame that goes on or failed, by its path
	seen   map[string]*stand      // each step's times, by path
	gave   map[int]*stand         // by the entry of the answer
	doubts []Doubt
	inners []Before
	// anew are the inner runs that failed, or came to no end of their own, and are
	// not gone on from: all they did is done once more.
	anew  map[string]bool
	marks map[string]mark
	// once are the steps that go on inside and make their last call anew.
	once map[string]bool
}

func newPast(r *Run) *past {
	p := &past{run: r, flow: r.Flow, lines: map[string]*pastLine{}, kids: map[string][]*pastLine{}, seen: map[string]*stand{},
		gave: map[int]*stand{}, anew: map[string]bool{}, marks: map[string]mark{}, once: map[string]bool{}}
	p.lines[""] = &pastLine{line: &r.State.Line, steps: map[string]*stand{}}
	return p
}

// clone is a line as it stands now, with the same step that goes on.
func (l *Line) clone() *Line {
	c := *l
	c.Visits, c.Answers, c.Reasons, c.Waited, c.Met = maps.Clone(l.Visits), maps.Clone(l.Answers), maps.Clone(l.Reasons), maps.Clone(l.Waited), slices.Clone(l.Met)
	return &c
}

// ─── reading ─────────────────────────────────────────────────────────────────

func (p *past) take(x store.RunEntry) error {
	e, err := entryOf(x)
	if err != nil {
		return err
	}
	r := p.run
	s := &r.State
	key, id := r.Flow.place(e.Path)
	switch e.Kind {
	case kindStep:
		var before *Line
		if l := s.line(key); l != nil {
			before = l.clone()
		} else if up, frame := p.frameOf(key); frame != nil && frame.Cur != nil && frame.Cur.Frame != nil {
			_, before = r.inner(up, frame.Cur.Frame.Begun+1)
		}
		if err := r.Apply(e); err != nil {
			return err
		}
		pl := p.lines[key]
		if pl == nil {
			pl = &pastLine{key: key, line: s.line(key)}
			p.lines[key] = pl
			_, frame := p.frameOf(key)
			p.kids[frame.Cur.Path] = append(p.kids[frame.Cur.Path], pl)
		}
		p.begins(pl, &stand{id: id, path: e.Path, entry: e.Number, began: e.At, before: before}, e)
		return nil
	case kindExit:
		pl := p.lines[key]
		if pl == nil || pl.cur == nil {
			return fmt.Errorf("entry %d ends nothing", e.Number)
		}
		st := pl.cur
		if e.Reason != "" {
			st.at = s.line(key).clone()
		}
		p.doubted(s.line(key), st, e.Reason == answerTooLarge)
		if err := r.Apply(e); err != nil {
			return err
		}
		p.answered(st, e)
		if st.exit, st.over = (Exit{e.Exit, e.Reason}), e.At; st.at == nil {
			st.trail = nil
			delete(p.kids, st.path) // all of it came to its end
		} else {
			pl.fell = st
		}
		pl.cur = nil
		return nil
	case kindItem:
		key := r.Flow.keyAt(e)
		pl := p.lines[key]
		if pl == nil {
			return fmt.Errorf("entry %d ends no line", e.Number)
		}
		_, frame := p.frameOf(key)
		p.doubted(pl.line, pl.cur, false)
		size := frame.Cur.Frame.Size
		if err := r.Apply(e); err != nil {
			return err
		}
		pl.done, pl.size = e.State == "done", frame.Cur.Frame.Size-size
		delete(p.lines, key)
		if pl.done {
			at := frame.Cur.Path
			p.kids[at] = slices.DeleteFunc(p.kids[at], func(x *pastLine) bool { return x == pl })
		}
		return nil
	case kindEnd:
		for key, pl := range p.lines {
			p.doubted(s.line(key), pl.cur, false)
		}
		return r.Apply(e)
	case kindFrom:
		if err := r.Apply(e); err != nil {
			return err
		}
		p.stood(p.lines[""], &s.Line, e)
		for _, d := range e.Stands.Doubts {
			d.in = p.in(d.Path)
			p.doubts = append(p.doubts, d)
		}
		for _, w := range e.Stands.Within {
			w.in = p.in(w.Path)
			p.inners = append(p.inners, w)
		}
		return nil
	case kindBack:
		if err := r.Apply(e); err != nil {
			return err
		}
		key := r.Flow.keyAt(e)
		_, frame := p.frameOf(key)
		for _, pl := range p.kids[frame.Cur.Path] {
			if pl.key == key {
				pl.line = s.line(key)
				p.lines[key] = pl
			}
		}
		return nil
	case kindKept, kindHeld:
		if err := r.Apply(e); err != nil {
			return err
		}
		return p.kept(x, e, id)
	}
	if err := r.Apply(e); err != nil {
		return err
	}
	if pl := p.lines[key]; pl != nil && pl.cur != nil && pl.cur.path == e.Path {
		p.notes(pl.cur, e)
		p.answered(pl.cur, e)
	}
	return nil
}

// frameOf is the line around that of a key, with its own key.
func (p *past) frameOf(key string) (string, *Line) {
	i := strings.LastIndexAny(key, "[#")
	if i < 0 {
		return "", nil
	}
	up, _ := p.run.Flow.place(key[:i])
	return up, p.run.State.line(up)
}

// begins takes that a step begins in a line.
func (p *past) begins(pl *pastLine, st *stand, e Entry) {
	st.trail = []Entry{e}
	p.seen[st.path] = st
	pl.cur, pl.last = st, st
	if pl.steps != nil {
		pl.steps[st.id] = st
	}
	p.counts(pl, st)
}

// counts takes the last step into account for where the line goes on.
func (p *past) counts(pl *pastLine, st *stand) {
	switch p.run.Flow.Kind(st.id) {
	case "end":
		return // the one before it says
	case "tell", "choose":
	default:
		pl.fell = nil
	}
	pl.well = st
}

// notes keeps what an entry says of the step it is of.
func (p *past) notes(st *stand, e Entry) {
	st.trail = append(st.trail, e)
	switch e.Kind {
	case kindCall:
		st.call, st.key = e.Call, e.Key
	case kindRuns:
		st.inner, st.innerState, st.automation, st.version = e.Inner, "", e.Automation, e.Version
		p.inners = append(p.inners, Before{Path: st.path, Run: e.Inner, in: p.in(st.path)})
	case kindRan:
		if e.Inner != "" {
			st.innerState = e.State
		}
	}
}

// answered keeps which entry has the step's answer.
func (p *past) answered(st *stand, e Entry) {
	key, _ := p.run.Flow.place(st.path)
	if l := p.run.State.line(key); l != nil && l.Answers[st.id] == e.Number && e.Size > 0 {
		st.answer, st.size = e.Number, e.Size
		p.gave[e.Number] = st
	}
}

// in is where the step at a path stands: a step nothing is known of any more
// has no entry.
func (p *past) in(path string) (out placeIn) {
	add := func(path string) {
		at := struct {
			path  string
			entry int
		}{path: path}
		if st := p.seen[path]; st != nil {
			at.entry = st.entry
		}
		out = append(out, at)
	}
	for i, r := range path {
		if r == '/' {
			frame := path[:i]
			if n := strings.LastIndexByte(frame, '['); n > strings.LastIndexByte(frame, '/') {
				frame = frame[:n]
			}
			add(frame)
		}
	}
	add(path)
	return out
}

// doubted keeps the call of a step that ends, where nobody knows whether it was
// done, and with known one that was, whose answer is not kept.
func (p *past) doubted(l *Line, st *stand, known bool) {
	if l == nil || st == nil || l.Cur == nil || l.Cur.Path != st.path {
		return
	}
	c := l.Cur
	if known = known && c.Call > 0 && !c.Doubt; !c.Doubt && !known || st.key == "" {
		return
	}
	command, _ := p.run.Flow.steps[c.Step]["command"].(string)
	if n := len(c.Wants); n > 0 {
		command = c.Wants[n-1].Command
	}
	at := c.First
	for _, e := range st.trail {
		if e.Kind == kindCall && at.IsZero() {
			at = e.At
		}
	}
	p.doubts = append(p.doubts, Doubt{Path: st.path, Command: command, Key: st.key, At: at, Known: known, in: p.in(st.path)})
}

// kept takes an entry that a run again has from the one before it.
func (p *past) kept(x store.RunEntry, e Entry, id string) error {
	was, err := shownOf(x)
	if err != nil {
		return err
	}
	switch {
	case e.Was == "":
		st := &stand{id: id, path: e.Path, entry: e.Number, began: was.At, exit: Exit{e.Exit, e.Reason}, call: e.Call, key: e.Key,
			inner: e.Inner, innerState: e.State, automation: e.Automation, version: e.Version}
		if e.Began != nil {
			st.began = clock(*e.Began)
		}
		if st.over = timeOf(e.Over); e.Size > 0 {
			st.answer, st.size = e.Number, e.Size
			p.gave[e.Number] = st
		}
		p.seen[e.Path] = st
	case e.Was == kindStep:
		p.seen[e.Path] = &stand{id: id, path: e.Path, entry: e.Number, began: was.At, trail: []Entry{was}}
	case e.Was != kindItem:
		if st := p.seen[e.Path]; st != nil {
			st.trail = append(st.trail, was)
			if p.gave[e.Number] = st; was.Kind == kindCall {
				st.call, st.key = was.Call, was.Key
			}
		}
	}
	return nil
}

// stood takes where a run again begins: a line of it, and those in its frame.
func (p *past) stood(pl *pastLine, l *Line, from Entry) {
	pl.line = l
	for id, n := range l.Visits {
		if st := p.seen[l.Prefix+id+":"+strconv.Itoa(n)]; st != nil && pl.steps != nil {
			// Its state before is what is kept without it.
			st.before = l.without(id, nil)
			pl.steps[id] = st
		}
	}
	c := l.Cur
	if c == nil {
		return
	}
	st := p.seen[c.Path]
	if st == nil {
		st = &stand{id: c.Step, path: c.Path, entry: c.Entry, began: from.At}
		p.seen[c.Path] = st
	}
	st.before, st.answer = l.without(c.Step, c), l.Answers[c.Step]
	if c.Again != nil {
		st.inner, st.innerState = c.Again.Run, "failed"
	}
	pl.cur, pl.last, pl.well = st, st, st
	if c.Frame == nil {
		return
	}
	for _, later := range c.Frame.Later {
		kid := &pastLine{key: p.run.Flow.keyOfLine(later)}
		p.stood(kid, later, from)
		p.kids[c.Path] = append(p.kids[c.Path], kid)
	}
}

// without is a line as it was before a step of it began, as far as that is
// known: c is that step where it goes on.
func (l *Line) without(id string, c *Current) *Line {
	b := l.clone()
	b.Cur, b.Next = nil, id
	if b.Visits[id]--; b.Visits[id] <= 0 {
		delete(b.Visits, id)
	}
	delete(b.Answers, id)
	delete(b.Reasons, id)
	if c != nil {
		b.Last = l.Prior
	}
	return b
}

// keyOfLine is the key of an item or a branch.
func (f *Flow) keyOfLine(l *Line) string {
	key := strings.TrimSuffix(l.Prefix, "/")
	if f.Kind(l.Frame) == "parallel" {
		key += "#" + strconv.Itoa(l.N)
	}
	return key
}

// ─── where it goes on ────────────────────────────────────────────────────────

// NoAgain is why a run is not run again.
type NoAgain struct {
	Code string
	// State is of a run that didn't fail, Step of a step that isn't there, By of
	// the one that was run again before.
	State, Step string
	By          store.RanAgain
}

func (n *NoAgain) Error() string { return "the run is not run again: " + n.Code }

// fresh is a line that goes on: its steps are counted anew, and it waits for
// nothing.
func (l *Line) fresh() *Line {
	l.Straight, l.Waits, l.Till, l.Exit = 0, "", time.Time{}, Exit{}
	return l
}

// where is the time of a step a line goes on at, nil for one that ended between
// two steps.
func (p *past) where(pl *pastLine) *stand {
	l := pl.line
	if l.Cur != nil && p.run.Flow.Kind(l.Cur.Step) != "end" {
		pl.cur.at = l.clone()
		return pl.cur
	}
	switch {
	case l.Cur == nil && l.Next != "":
		return nil
	case pl.last != nil && p.run.Flow.Kind(pl.last.id) != "end":
		return pl.last
	case pl.fell != nil:
		return pl.fell
	case pl.well != nil:
		return pl.well
	}
	return pl.last
}

// goesOn is the line as it goes on, at the step named where that is one of the
// top level.
func (p *past) goesOn(pl *pastLine, step string) (*Line, error) {
	at := p.where(pl)
	if step != "" && (at == nil || at.id != step) && !(at == nil && pl.line.Next == step) {
		// Another one: it begins anew.
		st := pl.steps[step]
		if st == nil || !p.stands(step) {
			return nil, &NoAgain{Code: "no-step", Step: step}
		}
		p.marks[pl.key] = mark{cut: st.entry}
		return st.anew(), nil
	}
	if at == nil {
		if p.marks[pl.key] = (mark{cut: math.MaxInt}); !p.stands(pl.line.Next) {
			return nil, &NoAgain{Code: "no-step", Step: pl.line.Next}
		}
		return pl.line.clone().fresh(), nil
	}
	if !p.stands(at.id) {
		return nil, &NoAgain{Code: "no-step", Step: at.id}
	}
	if at.at != nil {
		p.marks[pl.key] = mark{cut: at.entry + 1, path: at.path}
		if l, err := p.goesOnIn(at); l != nil || err != nil {
			return l, err
		}
	}
	p.marks[pl.key] = mark{cut: at.entry}
	return at.anew(), nil
}

// mayBegin are the steps of the top level that a run may go on from, beside the
// one it does: those that began, but for an end.
func (p *past) mayBegin(step string) []string {
	began := []*stand{}
	for _, st := range p.lines[""].steps {
		if p.stands(st.id) && p.run.Flow.Kind(st.id) != "end" {
			began = append(began, st)
		}
	}
	slices.SortFunc(began, func(a, b *stand) int { return a.entry - b.entry })
	ids := []string{}
	for _, st := range began {
		ids = append(ids, st.id)
	}
	if !slices.Contains(ids, step) {
		ids = append(ids, step)
	}
	return ids
}

// anew is the line as that step begins once more.
func (st *stand) anew() *Line {
	l := st.before.clone().fresh()
	l.Cur, l.Next = nil, st.id
	return l
}

// stands says that the version it goes on with has that step where the older one
// had it, of the same kind.
func (p *past) stands(id string) bool {
	return !p.other || p.flow.Kind(id) != "" && p.flow.Kind(id) == p.run.Flow.Kind(id) && p.flow.spots[id] == p.run.Flow.spots[id]
}

// answers says that what a step answered is what the version it goes on with
// expects under its id: of the same command, or the same automation.
func (p *past) answers(id string) bool {
	if !p.other {
		return true
	}
	a, b := p.run.Flow.steps[id], p.flow.steps[id]
	return p.stands(id) && a["command"] == b["command"] && a["flow"] == b["flow"]
}

// same says that a step does in the version it goes on with what it did, with
// the same inputs.
func (p *past) same(id string) bool {
	if !p.other {
		return true
	}
	a, b := p.run.Flow.steps[id], p.flow.steps[id]
	if !p.answers(id) || a["until-done"] != b["until-done"] || a["code"] != b["code"] || written(a["with"]) != written(b["with"]) || written(a["calls"]) != written(b["calls"]) {
		return false
	}
	if a["kind"] == "script" {
		return len(p.changed) == 0
	}
	with, _ := a["with"].(flow.M)
	for _, x := range with {
		text, _ := x.(string)
		pieces, _ := flow.Pieces(text)
		for _, piece := range pieces {
			if piece.Ref != nil && piece.Ref.Head == "setting" && len(piece.Ref.Path) > 0 && p.changed[piece.Ref.Path[0]] {
				return false
			}
		}
	}
	return true
}

// repeats says that the step's last call is sent once more as it was. One that
// sends nothing is made so whenever that is.
func (p *past) repeats(c *Current) bool {
	if c.Nothing {
		return c.Open && c.Request > 0
	}
	return c.Doubt && c.Request > 0 && !c.First.IsZero() && p.now.Before(c.First.Add(mostSending))
}

// goesOnIn is the line of a step that goes on inside, nil for one that begins
// anew.
func (p *past) goesOnIn(st *stand) (*Line, error) {
	c := *st.at.Cur
	c.Tries, c.Flying, c.Due, c.Said, c.before, c.Inner, c.Again = 0, false, time.Time{}, "", time.Time{}, "", nil
	if c.Limit == 0 && !c.Late.IsZero() {
		c.Limit = c.Late.Sub(st.began)
	}
	c.Late = time.Time{}
	repeat := func() bool {
		if !p.repeats(&c) {
			return false
		}
		if c.Open, c.Lost = true, !c.Nothing; c.From == nil {
			c.From = &Origin{p.run.ID, c.Path, c.Call}
		}
		return true
	}
	still := func() { // no call goes on
		c.Open, c.Lost, c.Doubt, c.Nothing, c.Request, c.From = false, false, false, false, 0, nil
		c.First, c.Sent = time.Time{}, time.Time{}
	}
	switch p.run.Flow.Kind(c.Step) {
	case "action":
		switch {
		case !p.same(c.Step):
			return nil, nil
		case c.Answered && (st.exit.Name == "" || st.exit.Name == "late"):
			// Its end is waited for once more.
		case c.Answered || !repeat():
			return nil, nil
		}
	case "script":
		if !p.same(c.Step) {
			return nil, nil
		}
		c.Wants = slices.Clone(c.Wants)
		if c.wanted() == nil {
			still()
		} else if !repeat() {
			c.Wants = c.Wants[:len(c.Wants)-1]
			p.once[c.Path] = true
			for i := range c.Wants {
				c.Wants[i].Used = slices.ContainsFunc(c.Wants, func(w Want) bool { return w.Seen > 0 && w.Seen == c.Wants[i].Answer })
			}
			still()
		}
		if len(c.Wants) == 0 {
			return nil, nil
		}
	case "flow":
		var again *InnerAgain
		if st.inner != "" && st.innerState == "failed" && p.same(c.Step) {
			var err error
			if again, err = p.again(st.inner); err != nil {
				return nil, err
			}
		}
		if again == nil {
			p.anew[st.inner] = true
			return nil, nil
		}
		still()
		c.Again = again
	case "each", "parallel":
		f, err := p.goesOnInFrame(st, c.Frame)
		if err != nil {
			return nil, err
		}
		c.Frame = f
	default:
		return nil, nil
	}
	l := st.at.clone().fresh()
	if l.Cur, l.Next = &c, ""; !c.Answered {
		delete(l.Answers, c.Step) // it has none yet
	}
	return l, nil
}

// goesOnInFrame is a frame with what is done of it, and with each item and
// branch that began and didn't come to a good end where it goes on.
func (p *past) goesOnInFrame(st *stand, was *Frame) (*Frame, error) {
	f := *was
	f.Going, f.Failed, f.Fell, f.First, f.Later = 0, 0, false, "", nil
	f.Met, f.Waited, f.Answers, f.Reasons = slices.Clone(was.Met), maps.Clone(was.Waited), maps.Clone(was.Answers), maps.Clone(was.Reasons)
	f.Items = slices.DeleteFunc(slices.Clone(was.Items), func(i Item) bool { return i.State != "done" })
	if p.other && p.flow.Kind(st.id) == "parallel" && !slices.Equal(p.flow.branches(st.id), p.run.Flow.branches(st.id)) {
		return nil, &NoAgain{Code: "no-step", Step: st.id}
	}
	kids := slices.SortedFunc(slices.Values(p.kids[st.path]), func(a, b *pastLine) int { return a.line.N - b.line.N })
	for _, kid := range kids {
		if kid.done {
			continue
		}
		f.Size -= kid.size
		if p.flow.Kind(st.id) == "parallel" {
			for id, spot := range p.run.Flow.spots {
				if spot.frame == st.id && spot.branch == kid.line.N {
					for _, x := range append([]string{id}, p.run.Flow.inside[id]...) {
						delete(f.Answers, x)
						delete(f.Reasons, x)
					}
				}
			}
		}
		l, err := p.goesOn(kid, "")
		if err != nil {
			return nil, err
		}
		f.Later = append(f.Later, l)
	}
	return &f, nil
}

// branches are the names of a parallel's branches.
func (f *Flow) branches(frame string) (names []string) {
	list, _ := f.steps[frame]["branches"].([]any)
	for n := range list {
		name, _ := f.branch(frame, n+1)["name"].(string)
		names = append(names, name)
	}
	return names
}

// repeated says that what stood there is done once more.
func (p *past) repeated(in placeIn) bool {
	if n := len(in); n > 0 && p.once[in[n-1].path] {
		return true
	}
	for _, at := range in {
		key, _ := p.run.Flow.place(at.path)
		m, ok := p.marks[key]
		if !ok {
			return false // of an item that is done
		}
		if at.entry >= m.cut {
			return true
		}
		if at.path != m.path {
			return false
		}
	}
	return false
}

// ─── in the log ──────────────────────────────────────────────────────────────

// goesOnFrom has a step that goes on have its limit from now.
func (l *Line) goesOnFrom(now time.Time) {
	if l.Waits, l.Till = "", (time.Time{}); l.Cur != nil && l.Cur.Limit > 0 {
		l.Cur.Late = now.Add(l.Cur.Limit)
	}
}

// goesBack is the entry with which an item or a branch goes on that began in the
// older run.
func (r *Run) goesBack(l *Line) Entry {
	e := Entry{Kind: kindBack, Path: strings.TrimSuffix(l.Prefix, "/")}
	if r.Flow.Kind(l.Frame) == "parallel" {
		e.Branch, _ = r.Flow.branch(l.Frame, l.N)["name"].(string)
	}
	return e
}

func (r *Run) back(e Entry) error {
	key := r.Flow.keyAt(e)
	i := strings.LastIndexAny(key, "[#")
	if i < 0 {
		return fmt.Errorf("no line %q", key)
	}
	up, _ := r.Flow.place(key[:i])
	around := r.State.line(up)
	if around == nil || around.Cur == nil || around.Cur.Frame == nil || around.Cur.Path != key[:i] {
		return fmt.Errorf("no frame goes on for the line %q", key)
	}
	f := around.Cur.Frame
	if len(f.Later) == 0 || r.Flow.keyOfLine(f.Later[0]) != key || f.Going >= f.AtOnce {
		return fmt.Errorf("the line %q is not the next one", key)
	}
	l := f.Later[0]
	f.Later = f.Later[1:]
	f.Going++
	l.goesOnFrom(e.At)
	r.lineOf(key, l)
	return nil
}
