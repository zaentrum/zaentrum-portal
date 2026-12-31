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
	// each branch. InsideTotal is how many there are, of which the first
	// mostInside are named.
	Inside      []string
	InsideTotal int
	// Repeated are the calls it makes once more that were done or may have been,
	// and Missing the values its steps name that aren't there, in it and in the
	// runs inside it.
	Repeated []Repeated
	Missing  []Missing
	// Told names all of that: what is told and what is done are one.
	Told string
	// Beside is a run about the same title or extra that goes on, nil for none.
	Beside *store.RanAgain

	told  []Made            // its own of Repeated, and what was told and isn't on its way
	left  []Before          // the runs inside whose calls are among these
	roots []store.Placed    // the older one and all runs inside those before it
	stood map[string]string // how those stood and all below them, as they were read
	holds flow.Kept         // what the values it is given may hold

	now      bool
	alone    bool // not inside another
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
	return planAgain(ctx, st, from, 1, nil)
}

// planAgain is that of a run so deep. stood is how the runs below stood where one
// around it is planned, which then is held to them; else it is so itself.
func planAgain(ctx context.Context, st *store.Store, from AgainFrom, deep int, stood map[string]string) (*RunAgain, error) {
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
	// By itself an inner run isn't run again beside one that took its place.
	if deep == 1 {
		if by, ok, err := st.NewerRun(ctx, old.ID); err != nil {
			return nil, gone(err)
		} else if ok {
			return nil, &NoAgain{Code: "run-again", By: by}
		}
	}
	d, _, err := flow.Parse(code)
	if err != nil {
		return nil, &NoAgain{Code: "log-gone"}
	}
	r := NewRun(old.ID, NewFlow(d, approvedCommands(declared)), time.UTC)
	r.Automation = old.Automation
	p := newPast(r)
	p.now = now
	a := &RunAgain{Old: old, Version: old.Version, Approval: old.Approval, Def: d, Declared: declared, code: code, flow: r.Flow, alone: deep == 1}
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
	if err := p.readsOlder(ctx, st); err != nil {
		return nil, gone(err)
	}
	if a.stood = stood; stood == nil {
		if err := a.readsBelow(ctx, st, p); err != nil {
			return nil, err
		}
	}
	inside, missing := []Repeated{}, []Missing{}
	p.again = func(run string) (*InnerAgain, error) {
		if deep >= MostDeep {
			return nil, nil
		}
		// It may have been run again by itself, and that one again: the last one has
		// the keys of what nobody knows of.
		for {
			by, ok, err := st.RanAgain(ctx, run)
			if err != nil {
				return nil, err
			}
			if !ok {
				break
			}
			if by.State != "done" && by.State != "failed" {
				return nil, &NoAgain{Code: "run-again", By: by}
			}
			run = by.ID
		}
		if a.stood[run] == cleared {
			return nil, nil
		}
		inner, err := planAgain(ctx, st, AgainFrom{Run: run, Now: from.Now}, deep+1, a.stood)
		var no *NoAgain
		if errors.As(err, &no) && no.Code == "run-again" {
			return nil, no // something goes on for it
		}
		if no != nil || errors.Is(err, store.ErrNotFound) {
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
		inside, missing = append(inside, inner.Repeated...), append(missing, inner.Missing...)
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
	a.goesInside(l)
	a.Steps = p.mayBegin(a.Step)
	step, in := l.goesOnAt()
	needs := flow.NewNeeds(a.Def)
	if err := a.repeats(ctx, st, p, inside, func(id string) bool { return needs.Reaches("", "", step, in, id) }); err != nil {
		return nil, err
	}
	if p.other {
		p.drops(l)
	}
	if a.now || p.older {
		if err := a.misses(ctx, st, p, needs, l); err != nil {
			return nil, gone(err)
		}
	}
	if len(missing) > 0 {
		a.Missing = append(a.Missing, missing...)
	}
	if err := a.gives(ctx, st, p, l); err != nil {
		return nil, gone(err)
	}
	if by, ok, err := st.BesideRun(ctx, old.ID); err != nil {
		return nil, err
	} else if ok {
		a.Beside = &by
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

// goesInside sets where inside the line's frame it goes on: the places that are
// named, and how many there are.
func (a *RunAgain) goesInside(l *Line) {
	all := whereInside(l, nil)
	a.Inside, a.InsideTotal = all[:min(len(all), mostInside)], len(all)
}

// whereInside are the steps the items and branches of a frame go on at.
func whereInside(l *Line, out []string) []string {
	if l.Cur == nil || l.Cur.Frame == nil {
		return out
	}
	for _, later := range l.Cur.Frame.Later {
		if later.Cur != nil {
			out = append(out, later.Cur.Path)
			out = whereInside(later, out)
		} else {
			out = append(out, later.Prefix+later.Next+":"+strconv.Itoa(later.Visits[later.Next]+1))
		}
	}
	return out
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
	from := Entry{Kind: kindFrom, Step: a.Step}
	from.keep(map[string]string{partOlder: a.handsOn(p, g.now(numbers))})
	together := from.Size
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
	from.Stands = stands
	a.entries = append(a.entries, from)
	if a.now || p.run.Flow.kept != nil {
		ids := []string{}
		for _, piece := range g.pieces {
			_, id := p.run.Flow.place(piece.Path)
			ids = append(ids, id)
		}
		slices.Sort(ids)
		a.holds = flow.Keeps(p.run.Flow.Def, p.run.Flow.Commands, p.run.Flow.kept, slices.Compact(ids))
	}
	return nil
}

// now says where something of the older log stands in the new one, which has
// those of its entries: a step that isn't kept stands after the last one before
// it that is.
func (g *giving) now(numbers []int) func(placeIn) placeIn {
	kept := map[string]int{}
	for i, n := range numbers {
		if x := g.pieces[n]; x.Was == "" || x.Was == kindStep {
			kept[x.Path] = i + 2
		}
	}
	return func(in placeIn) (out placeIn) {
		for _, at := range in {
			n, ok := kept[at.Path]
			if !ok {
				upto, _ := slices.BinarySearch(numbers, at.Entry+1)
				n = upto + 1
			}
			out = append(out, beganAt{at.Path, n})
		}
		return out
	}
}

// drops takes away what the version it goes on with doesn't know as it was.
func (p *past) drops(l *Line) {
	maps.DeleteFunc(l.Answers, func(id string, _ int) bool { return !p.answers(id) })
	if l.Cur != nil && l.Cur.Frame != nil {
		f := l.Cur.Frame
		maps.DeleteFunc(f.Answers, func(id string, _ int) bool { return !p.answers(id) })
		for _, later := range f.Later {
			p.drops(later)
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
	if g.p.lines[""].steps[st.id] == st && st.before != nil {
		e.Stood = st.before.clone()
		e.Stood.Answers = nil
	}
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
	first := Entry{Kind: kindStart, Start: a.Old.Start, By: by, Again: a.Old.ID, Fact: a.fact, Holds: a.holds}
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
	// As the look at the outer one did: by that one's time.
	plan, err := planAgain(ctx, l.Store, from, 2, nil)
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
	// What was read of the runs below is all there is: held, none of them is run
	// again until this change ends. The older one is held since the copy, and one
	// that goes on can't be.
	runs, err := tx.RunsBelow(a.roots)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, r := range runs {
		if !r.GoesOn && r.ID != a.Old.ID {
			ids = append(ids, r.ID)
		}
	}
	if err := tx.HoldRuns(ids); err != nil {
		return err
	}
	if runs, err = tx.RunsBelow(a.roots); err != nil {
		return err
	}
	stand := standingOf(runs, a.Old.ID)
	for _, r := range runs {
		if stand[r.ID] == goesOnNow && a.stood[r.ID] != goesOnNow {
			return &NoAgain{Code: "run-again", By: r.RanAgain}
		}
	}
	if !maps.Equal(stand, a.stood) {
		return &NoAgain{Code: "changed"}
	}
	if a.alone {
		if by, ok, err := tx.NewerRun(a.Old.ID); err != nil {
			return gone(err)
		} else if ok {
			return &NoAgain{Code: "run-again", By: by}
		}
	}
	// The run itself is among those that wait.
	waiting, err := tx.RunsNotBegun(a.Old.Automation)
	if err == nil && waiting > mostNotBegun {
		err = &NoAgain{Code: overLimit}
	}
	return err
}
