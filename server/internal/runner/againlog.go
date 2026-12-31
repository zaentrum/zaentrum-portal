package runner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What a run again is told before it begins, and what it is given: the entries
// of its log, and which long texts of the older one they take. Those are copied
// in the database (store.AddAgain) and are never read here.

// Target is the version of an automation that is approved now.
type Target struct {
	Version        int
	Approval       int64
	Code, Declared string
	Def            flow.Definition
	Settings       map[string]any
}

// Standing is that of the automation of a name, NoAgain where there is none.
func Standing(ctx context.Context, st *store.Store, settings func(d flow.Definition, kept string) map[string]any, name string) (t *Target, err error) {
	err = st.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil {
			return &NoAgain{Code: "removed"}
		}
		if err != nil {
			return err
		}
		approval, p, err := tx.StandingApproval(name)
		if err != nil {
			return err
		}
		if approval == 0 {
			return &NoAgain{Code: notApproved}
		}
		v, err := tx.Version(name, p.Number)
		if err != nil {
			return err
		}
		d, _, err := flow.Parse(v.Code)
		if err != nil {
			return &NoAgain{Code: "fault"}
		}
		t = &Target{Version: p.Number, Approval: approval, Code: v.Code, Declared: p.Declared, Def: d, Settings: settings(d, row.Parameters)}
		return nil
	})
	return t, err
}

// AgainFrom says which run is run again, from which step, "" for the one it
// failed at, and by which version: Now gives the one an automation has now, and
// without it each run goes on by its own.
type AgainFrom struct {
	Run, Step string
	Now       func(ctx context.Context, automation string) (*Target, error)
}

// RunAgain is a run that is to go on for an older one, before it begins.
type RunAgain struct {
	Old store.AutomationRun
	// Version is the number it goes on by, Approval that one's.
	Version  int
	Approval int64
	Def      flow.Definition
	Declared string
	// Step and Path are where it goes on, and Steps the ones of the top level it
	// may go on from, in the order they began last.
	Step, Path string
	Steps      []string
	// Inside is where in the frame at Path it goes on, a step for each item and
	// each branch.
	Inside []string
	// Repeated are the calls it makes once more that may have been done, and
	// Missing the values its steps name that aren't there.
	Repeated []Repeated
	Missing  []string
	// Told names all of that: what is told and what is done are one.
	Told string

	now      bool
	flow     *Flow
	code     string
	settings map[string]any
	fact     *FactRef
	entries  []Entry
	copies   []store.TextCopy
	sizes    [2]int64 // of the input and the settings
}

// mostAgain is how long after its end a run is run again.
const mostAgain = 7 * 24 * time.Hour

// mostInside is how many of those places are named.
const mostInside = 100

// PlanAgain finds how a run goes on that failed. It reads the older log without
// its texts, and writes nothing.
func PlanAgain(ctx context.Context, st *store.Store, from AgainFrom) (*RunAgain, error) {
	return planAgain(ctx, st, from, 1)
}

func planAgain(ctx context.Context, st *store.Store, from AgainFrom, deep int) (*RunAgain, error) {
	old, code, declared, err := st.AutomationRun(ctx, from.Run)
	if err != nil {
		return nil, err
	}
	if old.State != "failed" {
		return nil, &NoAgain{Code: "not-failed", State: old.State}
	}
	var now time.Time
	if err := st.ReadAutomations(ctx, func(tx *store.AutomationTx) (err error) { now, err = tx.Now(); return err }); err != nil {
		return nil, err
	}
	// So long its texts are whole. An inner run ends before the one around it, and
	// is looked at by that one's time.
	if deep == 1 && old.EndedAt != nil && now.After(old.EndedAt.Add(mostAgain)) {
		return nil, &NoAgain{Code: "log-gone"}
	}
	if by, ok, err := st.RanAgain(ctx, from.Run); err != nil {
		return nil, err
	} else if ok {
		return nil, &NoAgain{Code: "run-again", By: by}
	}
	d, _, err := flow.Parse(code)
	if err != nil {
		return nil, &NoAgain{Code: "log-gone"}
	}
	r := NewRun(old.ID, NewFlow(d, approvedCommands(declared)), time.UTC)
	p := newPast(r)
	p.now = now
	a := &RunAgain{Old: old, Version: old.Version, Approval: old.Approval, Def: d, Declared: declared, code: code, flow: r.Flow}
	if from.Now != nil {
		t, err := from.Now(ctx, old.Automation)
		if err != nil {
			return nil, err
		}
		a.Version, a.Approval, a.Def, a.Declared, a.code, a.now = t.Version, t.Approval, t.Def, t.Declared, t.Code, true
		a.flow, a.settings = NewFlow(t.Def, approvedCommands(t.Declared)), orEmpty(t.Settings)
		p.flow, p.other = a.flow, true
		if p.changed, err = settingsChanged(ctx, st, old.ID, a.settings); err != nil {
			return nil, gone(err)
		}
	}
	if err := st.RunLog(ctx, old.ID, func(x store.RunEntry) error { return own(p.take(x)) }); err != nil {
		var fault ownFault
		if errors.As(err, &fault) {
			err = &NoAgain{Code: "log-gone"} // a part of it is gone, or can't be read any more
		}
		return nil, err
	}
	if r.State.Ended == "" {
		return nil, &NoAgain{Code: "log-gone"}
	}
	inside := []Repeated{}
	others := []string{} // that went on for an inner run by themselves
	p.again = func(run string) (*InnerAgain, error) {
		if deep >= MostDeep {
			return nil, nil
		}
		inner, err := planAgain(ctx, st, AgainFrom{Run: run, Now: from.Now}, deep+1)
		var no *NoAgain
		if errors.As(err, &no) || errors.Is(err, store.ErrNotFound) {
			if no != nil && no.By.ID != "" {
				if no.By.State != "done" && no.By.State != "failed" {
					return nil, no // it goes on: what it sends again would go out beside it by another key
				}
				others = append(others, no.By.ID)
			}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if from.Now == nil {
			var holds bool
			if err := st.ReadAutomations(ctx, func(tx *store.AutomationTx) (err error) {
				holds, err = tx.ApprovalHolds(inner.Old.Automation, inner.Approval)
				return err
			}); err != nil {
				return nil, err
			}
			if !holds {
				return nil, nil
			}
		}
		inside = append(inside, inner.Repeated...)
		return &InnerAgain{Run: run, Now: from.Now != nil, Told: inner.Told}, nil
	}
	l, err := p.goesOn(p.lines[""], from.Step)
	if err != nil {
		return nil, err
	}
	a.fact = r.State.Fact
	if a.Step, a.Path = l.Next, l.Prefix+l.Next+":"+strconv.Itoa(l.Visits[l.Next]+1); l.Cur != nil {
		a.Step, a.Path = l.Cur.Step, l.Cur.Path
	}
	a.Inside, a.Steps = whereInside(l, nil), p.mayBegin(a.Step)
	if err := a.repeats(ctx, st, p, others, inside); err != nil {
		return nil, err
	}
	if a.now {
		if err := a.misses(ctx, st, p, l); err != nil {
			return nil, gone(err)
		}
	}
	if err := a.gives(ctx, st, p, l); err != nil {
		return nil, gone(err)
	}
	sum := sha256.Sum256([]byte(written([]any{old.ID, a.Path, a.Inside, a.Version, a.Approval, a.Repeated, a.Missing})))
	a.Told = hex.EncodeToString(sum[:16])
	return a, nil
}

func gone(err error) error {
	if errors.Is(err, store.ErrTextGone) || errors.Is(err, store.ErrNotFound) {
		return &NoAgain{Code: "log-gone"}
	}
	return err
}

// settingsChanged are the parameters that have another value now than the run
// had, or are not there in one of the two.
func settingsChanged(ctx context.Context, st *store.Store, run string, now map[string]any) (map[string]bool, error) {
	text, err := st.RunText(ctx, run, 1, partSettings)
	if err != nil {
		return nil, err
	}
	var was, is map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &was); err != nil {
		return nil, store.ErrTextGone
	}
	if err := json.Unmarshal([]byte(written(now)), &is); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for name := range maps.All(was) {
		if string(was[name]) != string(is[name]) {
			out[name] = true
		}
	}
	for name := range is {
		if _, ok := was[name]; !ok {
			out[name] = true
		}
	}
	return out, nil
}

// whereInside are the steps the items and branches of a frame go on at.
func whereInside(l *Line, out []string) []string {
	if l.Cur == nil || l.Cur.Frame == nil {
		return out
	}
	for _, later := range l.Cur.Frame.Later {
		if len(out) == mostInside {
			break
		}
		if later.Cur != nil {
			out = append(out, later.Cur.Path)
			out = whereInside(later, out)
		} else {
			out = append(out, later.Prefix+later.Next+":"+strconv.Itoa(later.Visits[later.Next]+1))
		}
	}
	return out
}

// ─── what is told before ─────────────────────────────────────────────────────

// repeats finds the calls that are made once more though they may have been
// done: of the steps that are done again those nobody knows of, and all of an
// inner run that begins anew in place of one that failed, and of the runs again
// that were made by themselves: one of an inner run, and one of this that was
// stopped.
func (a *RunAgain) repeats(ctx context.Context, st *store.Store, p *past, others []string, inside []Repeated) error {
	a.Repeated = []Repeated{}
	for _, d := range p.doubts {
		if p.repeated(d.in) {
			a.Repeated = append(a.Repeated, Repeated{Run: a.Old.ID, Automation: a.Old.Automation, Path: d.Path, Command: d.Command, Key: d.Key, At: d.At, Known: d.Known})
		}
	}
	runs := []string{}
	for _, w := range p.inners {
		if p.anew[w.Run] {
			others = append(others, w.Run)
		} else if p.repeated(w.in) {
			runs = append(runs, w.Run)
		}
	}
	within := madeCalls{}
	if err := st.CallsWithin(ctx, runs, within.take); err != nil {
		return err
	}
	by := madeCalls{}
	if err := st.CallsWithin(ctx, others, by.take); err != nil {
		return err
	}
	stopped := madeCalls{}
	if err := st.CallsOfStopped(ctx, a.Old.ID, stopped.take); err != nil {
		return err
	}
	a.Repeated = slices.Concat(a.Repeated, within.left(false), by.left(true), inside, stopped.left(true))
	return nil
}

// madeCalls are calls as they are read from the logs of runs.
type madeCalls struct {
	all []*madeCall
	at  map[string]*madeCall
}

type madeCall struct {
	Repeated
	sent, came int
	lost       bool
}

func (m *madeCalls) take(run, automation string, x store.RunEntry) error {
	e, err := entryOf(x)
	if err != nil {
		return err
	}
	if m.at == nil {
		m.at = map[string]*madeCall{}
	}
	at := run + "/" + e.Path + "/" + strconv.Itoa(e.Call)
	c := m.at[at]
	switch {
	case e.Nothing: // nothing went out
	case e.Kind == kindCall:
		c = &madeCall{Repeated: Repeated{Run: run, Automation: automation, Path: e.Path, Key: e.Key, At: e.At}, sent: 1}
		m.at[at], m.all = c, append(m.all, c)
	case c == nil: // it repeats one of an older run
	case e.Kind == kindAgain:
		c.sent++
	default:
		c.came++
		c.lost = c.lost || e.Came == cameNothing
		c.Known = c.Known || e.Came == cameAnswered || e.Came == cameTooLarge
	}
	return nil
}

// left are those that may have been done; with known also the ones that were.
func (m *madeCalls) left(known bool) (out []Repeated) {
	for _, c := range m.all {
		if c.Key != "" && (c.Known && known || !c.Known && (c.lost || c.sent > c.came)) {
			out = append(out, c.Repeated)
		}
	}
	return out
}

// misses finds the values that the steps it may still come to name, and that
// come from before and aren't there.
func (a *RunAgain) misses(ctx context.Context, st *store.Store, p *past, l *Line) error {
	reads, _ := flow.From(a.Def, a.Step)
	a.Missing = []string{}
	texts := map[string]string{} // the one read last
	there := func(entry int, part string, path []string) (bool, error) {
		key := fmt.Sprint(entry, part)
		text, ok := texts[key]
		if !ok {
			var err error
			if text, err = st.RunText(ctx, a.Old.ID, entry, part); err != nil {
				return false, err
			}
			clear(texts)
			texts[key] = text
		}
		return pick(text, path) != nil, nil
	}
	slices.SortStableFunc(reads, func(x, y flow.Read) int { return slices.Compare([]string{x.Head}, []string{y.Head}) })
	for _, read := range reads {
		ok, err := true, error(nil)
		switch entry := l.Answers[read.Head]; {
		case read.Head == "setting":
			ok = len(read.Path) == 0 || a.settings[read.Path[0]] != nil
		case read.Head == "start":
			ok, err = there(1, partInput, read.Path)
		case len(read.Path) > 0 && read.Path[0] == "reason":
			// That a step failed is no value one needs.
		case entry == 0 || !p.answers(read.Head):
			ok = false
		default:
			ok, err = there(entry, partAnswer, read.Path)
		}
		if err != nil {
			return err
		}
		if name := read.Name(); !ok && !slices.Contains(a.Missing, name) {
			a.Missing = append(a.Missing, name)
		}
	}
	return nil
}

// ─── what it is given ────────────────────────────────────────────────────────

// piece is an entry it is given for one of the older run.
type piece struct {
	Entry
	parts []string
}

type giving struct {
	p      *past
	pieces map[int]*piece // by the older entry's number
	paths  map[string]bool
}

// gives makes the entries of the new log: what is kept, in the order it had, and
// where it goes on. Then the lines name the new entries.
func (a *RunAgain) gives(ctx context.Context, st *store.Store, p *past, l *Line) error {
	g := &giving{p: p, pieces: map[int]*piece{}, paths: map[string]bool{}}
	if p.other {
		g.drops(l)
	}
	if err := g.line(l); err != nil {
		return err
	}
	numbers := slices.Sorted(maps.Keys(g.pieces))
	renumbered := map[int]int{}
	a.copies = []store.TextCopy{{From: 1, Part: partInput, To: 1}}
	if !a.now {
		a.copies = append(a.copies, store.TextCopy{From: 1, Part: partSettings, To: 1})
	}
	for i, n := range numbers {
		renumbered[n] = i + 2 // after the start
		for _, part := range g.pieces[n].parts {
			a.copies = append(a.copies, store.TextCopy{From: n, Part: part, To: i + 2})
		}
	}
	sizes, err := st.TextSizes(ctx, a.Old.ID, a.copies)
	if err != nil {
		return err
	}
	together := int64(0)
	a.sizes = [2]int64{}
	for i, c := range a.copies {
		together += sizes[i]
		if c.To == 1 {
			a.sizes[min(i, 1)] = sizes[i]
			continue
		}
		g.pieces[c.From].Size += sizes[i]
	}
	if together > mostKept {
		return &NoAgain{Code: overLimit}
	}
	a.entries = make([]Entry, 0, len(numbers)+1)
	for _, n := range numbers {
		a.entries = append(a.entries, g.pieces[n].Entry)
	}
	g.names(l, renumbered)
	stands := &Stands{Line: *l, Path: p.run.State.Path, Progress: p.run.State.Progress}
	if l.Cur != nil {
		stands.Path = l.Cur.Path
	}
	goesOn := map[string]bool{}
	for _, m := range p.marks {
		goesOn[m.path] = true
	}
	for _, d := range p.doubts {
		if !p.repeated(d.in) && !goesOn[d.Path] {
			stands.Doubts = append(stands.Doubts, d)
		}
	}
	for _, w := range p.inners {
		if !p.repeated(w.in) {
			stands.Within = append(stands.Within, w)
		}
	}
	a.entries = append(a.entries, Entry{Kind: kindFrom, Step: a.Step, Stands: stands})
	return nil
}

// drops takes away what the version it goes on with doesn't know as it was.
func (g *giving) drops(l *Line) {
	maps.DeleteFunc(l.Answers, func(id string, _ int) bool { return !g.p.answers(id) })
	if l.Cur != nil && l.Cur.Frame != nil {
		f := l.Cur.Frame
		maps.DeleteFunc(f.Answers, func(id string, _ int) bool { return !g.p.answers(id) })
		for _, later := range f.Later {
			g.drops(later)
		}
	}
}

// visit keeps one time a step began that came to its end: all there is of it in
// one entry, under the number of its answer.
func (g *giving) visit(st *stand) {
	if st == nil || st.over.IsZero() || g.paths[st.path] {
		return
	}
	g.paths[st.path] = true
	e := Entry{Kind: kindKept, Path: st.path, Step: st.id, Exit: st.exit.Name, Reason: st.exit.Reason, Call: st.call, Key: st.key,
		Began: at(st.began), Over: at(st.over), Inner: st.inner, State: st.innerState, Automation: st.automation, Version: st.version}
	n, parts := st.entry, []string(nil)
	if st.answer > 0 {
		n, parts = st.answer, []string{partAnswer}
	}
	g.pieces[n] = &piece{Entry: e, parts: parts}
}

// was keeps an entry as it is.
func (g *giving) was(e Entry, parts ...string) {
	kind := kindHeld
	if e.Kind == kindStep {
		kind = kindKept
	}
	n := e.Number
	e.Was, e.Began, e.Size = e.Kind, at(e.At), 0
	e.Kind = kind
	g.pieces[n] = &piece{Entry: e, parts: parts}
}

func (g *giving) line(l *Line) error {
	c := l.Cur
	if c != nil {
		g.paths[c.Path] = true
	}
	for _, id := range slices.Sorted(maps.Keys(l.Visits)) {
		g.visit(g.p.seen[l.Prefix+id+":"+strconv.Itoa(l.Visits[id])])
	}
	if err := g.answers(l.Answers); err != nil {
		return err
	}
	if c == nil {
		return nil
	}
	st := g.p.seen[c.Path]
	if st == nil || len(st.trail) == 0 {
		return &NoAgain{Code: "log-gone"}
	}
	first := st.trail[0]
	if c.Frame == nil {
		parts := []string(nil)
		if c.Given {
			parts = []string{partGiven}
		}
		g.was(first, parts...)
		return g.calls(l, c, st)
	}
	parts := []string{}
	if g.p.run.Flow.Kind(c.Step) == "each" {
		parts = append(parts, partGiven)
		for _, later := range c.Frame.Later {
			parts = append(parts, partItem+strconv.Itoa(later.N))
		}
		for n := c.Frame.Begun + 1; n <= c.Frame.Do; n++ {
			parts = append(parts, partItem+strconv.Itoa(n))
		}
	}
	g.was(first, parts...)
	for _, i := range c.Frame.Items {
		if i.Entry > 0 {
			g.pieces[i.Entry] = &piece{parts: []string{partValue}, Entry: Entry{Kind: kindHeld, Was: kindItem, Path: c.Path + "[" + strconv.Itoa(i.N) + "]", State: i.State}}
		}
	}
	if err := g.answers(c.Frame.Answers); err != nil {
		return err
	}
	for _, later := range c.Frame.Later {
		if err := g.line(later); err != nil {
			return err
		}
	}
	return nil
}

// answers keeps the steps whose answers a line still has.
func (g *giving) answers(of map[string]int) error {
	for id, n := range of {
		st := g.p.gave[n]
		if st == nil {
			return fmt.Errorf("run %s: the answer %d of %s is of no step", g.p.run.ID, n, id)
		}
		if !g.paths[st.path] {
			g.visit(st)
		}
		if g.pieces[n] == nil {
			// Of a step that goes on after it.
			for _, e := range st.trail {
				if e.Number == n {
					g.was(e, partAnswer)
				}
			}
		}
	}
	return nil
}

// calls keeps what a step that goes on asked for and got, and the request of the
// call it sends once more.
func (g *giving) calls(l *Line, c *Current, st *stand) error {
	keep := map[int][]string{}
	for _, w := range c.Wants {
		keep[w.Entry] = []string{partGiven}
		if w.Answer > 0 {
			keep[w.Answer] = []string{partAnswer}
		}
	}
	last := 0
	for _, e := range st.trail {
		if e.Kind == kindCall {
			last = e.Number
		}
	}
	for _, e := range st.trail {
		parts, ok := keep[e.Number]
		if e.Number == c.Request && c.Open {
			parts, ok = []string{partRequest}, true
		} else if e.Kind == kindCall && (e.Number == last || len(c.Wants) > 0) && !ok {
			// Its number and its key are shown.
			parts, ok = nil, len(c.Wants) > 0 || c.Answered
		}
		if ok && g.pieces[e.Number] == nil {
			g.was(e, parts...)
		}
	}
	return nil
}

// names has the lines name the entries of the new log.
func (g *giving) names(l *Line, to map[int]int) {
	answers := func(of map[string]int) {
		for id, n := range of {
			of[id] = to[n]
		}
	}
	answers(l.Answers)
	c := l.Cur
	if c == nil {
		return
	}
	c.Entry = to[c.Entry]
	c.Request = to[c.Request]
	for i := range c.Wants {
		w := &c.Wants[i]
		w.Entry, w.Seen, w.Answer = to[w.Entry], to[w.Seen], to[w.Answer]
	}
	if f := c.Frame; f != nil {
		answers(f.Answers)
		for i := range f.Items {
			f.Items[i].Entry = to[f.Items[i].Entry]
		}
		for _, later := range f.Later {
			later.Entry = c.Entry
			g.names(later, to)
		}
	}
}

// ─── it begins ───────────────────────────────────────────────────────────────

// Write begins the run in that change: it waits for its place. The texts are
// copied first, and whether it may begin is looked at by the change after that,
// so that nobody waits for the copy: until the change ends nobody sees the run.
// inside is what it is inside of, nil for nothing.
func (a *RunAgain) Write(tx *store.AutomationTx, by string, inside *Around) (id string, err error) {
	if home, err := tx.AtHome(); err != nil {
		return "", err
	} else if !home {
		return "", store.ErrRestored
	}
	now, err := tx.Now()
	if err != nil {
		return "", err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	id = hex.EncodeToString(random[:])
	first := Entry{Kind: kindStart, Start: a.Old.Start, By: by, Again: a.Old.ID, Fact: a.fact}
	n := store.NewAutomationRun{ID: id, Automation: a.Old.Automation, Version: a.Version, Approval: a.Approval, AtOnce: a.flow.AtOnce(),
		Start: a.Old.Start, StartedBy: by, Code: a.code, Declared: a.Declared, Newer: true, Reads: store.ReadsAgain, ByFailure: a.Old.ByFailure,
		AgainOf: store.AgainOf{Run: a.Old.ID, Step: a.Step}}
	if inside != nil {
		first.Outer = &OuterRef{inside.Run, inside.Path}
		n.InnerOf = store.InnerOf{OuterRun: inside.Run, OuterPath: inside.Path, OuterTry: inside.Try, Depth: inside.Depth}
		n.ByFailure = n.ByFailure || inside.ByFailure
	}
	if a.now {
		first.keep(map[string]string{partSettings: written(a.settings)})
	}
	first.Size += a.sizes[0] + a.sizes[1]
	stored, row, err := NewRun(id, a.flow, time.UTC).add(append([]Entry{first}, a.entries...), now)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(written([]string{a.code, a.Declared})))
	n.Sum = hex.EncodeToString(sum[:])
	return id, tx.AddAgain(n, a.Old.ID, stored, row, a.copies)
}

// Began says in the process's log that it began.
func (a *RunAgain) Began(id, by string) {
	if by == "" {
		by = "the run around it"
	}
	log.Printf("automations: run %s of %s, version %d, goes on for run %s at %s, asked by %s", id, a.Old.Automation, a.Version, a.Old.ID, a.Path, by)
}

// ─── inside another ──────────────────────────────────────────────────────────

// innerAgain is an inner run to be run again, as it was found right before.
type innerAgain struct {
	*RunAgain
	depth     int
	byFailure bool
}

// planInner finds how the inner run goes on that the step had, or a fault that
// says why it doesn't: what the admin was told of it holds, or it does not
// begin.
func (l *Loop) planInner(ctx context.Context, outer string, a Action, changed func(string, flow.Definition) []string) (*innerAgain, error) {
	from := AgainFrom{Run: a.Again.Run}
	if a.Again.Now {
		from.Now = func(ctx context.Context, name string) (*Target, error) {
			return Standing(ctx, l.Store, l.Settings, name)
		}
	}
	plan, err := PlanAgain(ctx, l.Store, from)
	var no *NoAgain
	switch {
	case errors.As(err, &no) && no.Code == notApproved:
		return nil, &fault{notApproved, ""}
	case errors.As(err, &no), errors.Is(err, store.ErrNotFound):
		return nil, &fault{refused, ""}
	case err != nil:
		return nil, err
	case plan.Told != a.Again.Told || plan.Old.Automation != a.Command:
		return nil, &fault{refused, ""}
	case len(changed(plan.Declared, plan.Def)) > 0:
		return nil, &fault{notApproved, ""}
	}
	row, _, _, err := l.Store.AutomationRun(ctx, outer)
	return &innerAgain{plan, row.Depth + 1, row.ByFailure}, err
}

// May says whether the run may begin that was written before in this change: by
// an approval that stands, of an automation that is there and not paused. Its
// row is locked from here on.
func (a *RunAgain) May(tx *store.AutomationTx) error {
	row, err := tx.Get(a.Old.Automation)
	if errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil {
		return &NoAgain{Code: "removed"}
	}
	if err != nil {
		return err
	}
	holds := false
	if a.now {
		approval, _, err := tx.StandingApproval(a.Old.Automation)
		if err != nil {
			return err
		}
		holds = approval == a.Approval
	} else if holds, err = tx.ApprovalHolds(a.Old.Automation, a.Approval); err != nil {
		return err
	}
	if !holds {
		return &NoAgain{Code: notApproved}
	}
	pauses, err := tx.Pauses(a.Old.Automation)
	if err != nil {
		return err
	}
	if len(pauses) > 0 {
		return &NoAgain{Code: "paused"}
	}
	// The run itself is among those that wait.
	waiting, err := tx.RunsNotBegun(a.Old.Automation)
	if err == nil && waiting > mostNotBegun {
		err = &NoAgain{Code: overLimit}
	}
	return err
}
