package runner

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The calls that a run again makes once more (section Running it again from a
// step). A step that begins anew tells every call it made that changes
// something: the answered ones as answered, the others as unknown. So does an
// inner run that begins anew, with every run that went on for it and all inside
// those, to the last; and a run again that was stopped. A call that is sent again
// as it was, with its key, is none of these: the service does it once. Of an
// inner run whose log is gone nobody knows the calls: that is told in their place.
//
// What isn't done again now is handed on in the new run's log, for whoever runs
// that one again from further up; and so is what was told, for as long as the
// step has not come to do it, with the runs inside that may go on until then.

// Made is a call as the logs have it. Where is the path of the step it stands at
// in the run that is run again, "" where Path says so already, and In where that
// is.
type Made struct {
	Repeated
	Where string  `json:"where,omitempty"`
	In    placeIn `json:"in,omitempty"`
}

func (m Made) where() string {
	if m.Where != "" {
		return m.Where
	}
	return m.Path
}

// Before is a run inside a step of an older run, of that automation, and when it
// began.
type Before struct {
	Path       string    `json:"path"`
	Run        string    `json:"run"`
	Automation string    `json:"automation,omitempty"`
	At         time.Time `json:"at"`
	In         placeIn   `json:"in,omitempty"`

	told bool // what it did itself was told, and is handed on so
}

// older is what the older runs did, as a run again has it: the calls it doesn't
// make again, the ones that were told, and the runs inside. Left are those whose
// calls are among the told ones: until the step begins another in their place
// they may be run again by themselves.
type older struct {
	Made   []Made   `json:"made,omitempty"`
	Told   []Made   `json:"told,omitempty"`
	Within []Before `json:"within,omitempty"`
	Left   []Before `json:"left,omitempty"`
}

// made is a call as it is read.
type made struct {
	Made
	own        bool // of the run that is run again, or of those before it
	tells      bool
	sent, came int
	lost       bool
}

// may says that the call may have been done, or was.
func (c *made) may() bool { return c.Known || c.lost || c.sent > c.came }

// ledger is the calls of several runs, each once by its key, in the order they
// are read.
type ledger struct {
	all []*made
	at  map[string]*made // by the run, the path and the number it has there
	by  map[string]*made // by its key
}

func newLedger() *ledger { return &ledger{at: map[string]*made{}, by: map[string]*made{}} }

// takes takes one entry of a call, and gives the call at its first one, nil where
// it is of none that changes something. An entry a run has from an older one is
// what it was there, and held says so.
func (l *ledger) takes(run, automation string, e Entry, held bool) *made {
	at := run + "/" + e.Path + "/" + strconv.Itoa(e.Call)
	c := l.at[at]
	switch e.Kind {
	case kindCall:
		if e.Nothing || e.Key == "" {
			return nil
		}
		if c = l.by[e.Key]; c == nil {
			c = &made{Made: Made{Repeated: Repeated{Run: run, Automation: automation, Path: e.Path, Key: e.Key, At: e.At}}, sent: 1}
			if i, j := strings.IndexByte(e.Key, '/'), strings.LastIndexByte(e.Key, '/'); held && i > 0 && j > i {
				c.Run, c.Path = e.Key[:i], e.Key[i+1:j] // whose it was at first
			}
			l.by[e.Key], l.all = c, append(l.all, c)
		}
		l.at[at] = c
		return c
	case kindAgain: // no run has one from an older one
		if c != nil {
			c.sent++
		}
	case kindAnswer:
		if c == nil {
			return nil
		}
		c.came++
		switch e.Came {
		case cameNothing:
			c.lost = true
		case cameAnswered, cameTooLarge:
			c.Known = true
		case cameRefused:
			if saidBy(e.Code) == selectionChanged {
				c.lost = false // it was never begun
			}
		}
	}
	return nil
}

// cleared takes a run whose log is gone.
func (l *ledger) cleared(w Before) *made {
	return l.has(Made{Repeated: Repeated{Run: w.Run, Automation: w.Automation, Path: w.Path, Key: w.Run, At: w.At, Cleared: true}})
}

// has takes a call as an older log hands it on.
func (l *ledger) has(m Made) *made {
	c := l.by[m.Key]
	if c == nil {
		c = &made{Made: m, lost: !m.Known}
		l.by[m.Key], l.all = c, append(l.all, c)
	}
	c.Known = c.Known || m.Known
	return c
}

// ─── where it stands ─────────────────────────────────────────────────────────

// standing is what becomes of a step of the older run in the new one.
type standing int

const (
	toCome     standing = iota // the older one never began it
	anew                       // it is done once more
	stays                      // it is done, and kept
	goesInside                 // it goes on inside
)

func (p *past) placed(in placeIn) standing {
	for _, at := range in {
		if at.Entry == 0 {
			return toCome
		}
		key, _ := p.run.Flow.place(at.Path)
		m, ok := p.marks[key]
		switch {
		case !ok:
			return stays // of an item that is done
		case at.Entry >= m.cut:
			return anew
		case at.Path != m.path:
			return stays
		}
	}
	return goesInside
}

// did takes an entry of a call of the run's own log.
func (p *past) did(e Entry, held bool) {
	if e.Kind == kindWants {
		p.asked[e.Path] = e.Command
		delete(p.lastCall, e.Path) // that one is answered, and kept
	}
	c := p.calls.takes(p.run.ID, p.run.Automation, e, held)
	if c == nil {
		return
	}
	if p.lastCall[e.Path] = c; c.own {
		return
	}
	if c.own, c.In = true, p.in(e.Path); c.Path != e.Path {
		c.Where = e.Path
	}
	_, id := p.run.Flow.place(e.Path)
	if c.Command, _ = p.run.Flow.steps[id]["command"].(string); c.Command == "" {
		c.Command = p.asked[e.Path]
	}
}

// readsOlder reads what the log has of the runs before this one.
func (p *past) readsOlder(ctx context.Context, st *store.Store) error {
	if p.from == 0 {
		return nil
	}
	if _, err := st.TextSizes(ctx, p.run.ID, []store.TextCopy{{From: p.from, Part: partOlder}}); err != nil {
		return err
	}
	text, err := st.RunText(ctx, p.run.ID, p.from, partOlder)
	if err != nil {
		return err
	}
	var b older
	if err := json.Unmarshal([]byte(text), &b); err != nil {
		return store.ErrTextGone
	}
	for _, m := range b.Made {
		if c := p.calls.has(m); !c.own {
			c.own, c.In = true, m.In
		}
	}
	p.inners = append(b.Within, p.inners...)
	p.told, p.left = b.Told, b.Left
	return nil
}

// ─── what is told ────────────────────────────────────────────────────────────

// comesTo says of a step whose calls were told already that it does them once
// more now, or not on its way, though a run after this one may.
func (p *past) comesTo(path string, comes func(id string) bool) (now, later bool) {
	in := p.in(path)
	_, id := p.run.Flow.place(path)
	_, top := p.run.Flow.place(in[0].Path)
	switch p.placed(in) {
	case anew:
		return true, false
	case toCome:
		now = in[0].Entry > 0 || comes(top)
		return now, !now
	case goesInside:
		// Of a script and of an inner run that didn't come to their end nobody knows
		// how far they came with what was told.
		kind := p.run.Flow.Kind(id)
		return kind == "script" || kind == "flow", false
	}
	return false, false
}

// repeats finds the calls that are made once more though they were done or may
// have been. inner are those of the inner runs that go on themselves, and comes
// says which steps of the top level it may still come to.
func (a *RunAgain) repeats(ctx context.Context, st *store.Store, p *past, inner []Repeated, comes func(id string) bool) error {
	for _, c := range p.calls.all {
		at := p.placed(c.In)
		c.tells = at == anew || at == goesInside && p.once[c.where()] && p.lastCall[c.where()] == c
	}
	begins := []Before{}
	add := func(w Before) {
		w.In = nil
		if !slices.ContainsFunc(begins, func(x Before) bool { return x.Run == w.Run && x.Path == w.Path }) {
			begins = append(begins, w)
		}
	}
	for _, w := range p.inners {
		if p.placed(w.In) == anew {
			add(w)
		}
	}
	for _, w := range p.left {
		if st := p.seen[w.Path]; st != nil && st.inner != "" {
			continue // another took its place, and it can't go on
		}
		now, later := p.comesTo(w.Path, comes)
		if w.told = true; now {
			add(w)
		} else if later {
			a.left = append(a.left, w)
		}
	}
	a.left = append(a.left, begins...)
	if _, err := a.below(ctx, st, p, begins, func(c *made, _ bool, place string) {
		if c.tells = true; !c.own {
			c.Where = place
		}
	}); err != nil {
		return err
	}
	ids, err := st.StoppedAgain(ctx, a.Old.ID)
	if err != nil {
		return err
	}
	stopped := []Before{}
	for _, id := range ids {
		stopped = append(stopped, Before{Run: id})
	}
	runs, err := a.below(ctx, st, p, stopped, func(c *made, itself bool, place string) {
		// What it sent again as it was is the older one's.
		if !itself || c.own {
			return
		}
		if in := p.in(place); p.placed(in) == stays {
			c.own, c.In = true, in // which is kept as the older one had it
		} else {
			c.tells = true
		}
		c.Where = place
	})
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r.Place == "" || r.State != "failed" {
			continue // none goes on by itself
		}
		w := Before{Path: r.Place, Run: r.ID, Automation: r.Automation, At: r.At}
		if in := p.in(w.Path); p.placed(in) == stays {
			w.In = in
			p.inners = append(p.inners, w)
		} else {
			a.left = append(a.left, w)
		}
	}
	later := []Made{}
	for _, m := range p.told {
		path := m.where()
		_, id := p.run.Flow.place(path)
		st, last := p.seen[path], p.lastCall[path]
		if st != nil && !st.over.IsZero() && st.exit.Reason == "" || p.run.Flow.Kind(id) == "action" && last != nil && last.may() {
			continue // it was done once more, and that is told in its place
		}
		switch now, after := p.comesTo(path, comes); {
		case now:
			if c := p.calls.has(m); !c.own {
				c.tells, c.Where = true, path
			}
		case after:
			later = append(later, m)
		}
	}
	a.Repeated, a.told = []Repeated{}, nil
	by := map[string]int{}
	for _, c := range p.calls.all {
		if c.tells && c.may() {
			by[c.Key] = len(a.Repeated)
			told := c.Made
			told.In = nil
			a.Repeated, a.told = append(a.Repeated, c.Repeated), append(a.told, told)
		}
	}
	for _, m := range later {
		if _, ok := by[m.Key]; !ok {
			a.told = append(a.told, m)
		}
	}
	for _, r := range inner {
		i, ok := by[r.Key]
		if !ok {
			by[r.Key] = len(a.Repeated)
			a.Repeated = append(a.Repeated, r)
			continue
		}
		a.Repeated[i].Known = a.Repeated[i].Known || r.Known
	}
	return nil
}

// below reads the calls of those runs, and of all that were made because of them,
// and gives each to fn: whether that run made it itself, and the step's path in
// the older one. A run whose log is gone is given in place of its calls. While
// one of the runs goes on nobody knows what it will have done.
func (a *RunAgain) below(ctx context.Context, st *store.Store, p *past, of []Before, fn func(c *made, itself bool, place string)) ([]store.BelowRun, error) {
	roots := []store.Placed{}
	for _, w := range of {
		roots = append(roots, store.Placed{ID: w.Run, Place: w.Path})
	}
	runs, err := st.RunsBelow(ctx, roots)
	if err != nil {
		return nil, err
	}
	places := map[string]string{}
	ids := []string{}
	for _, r := range runs {
		if r.GoesOn {
			return nil, &NoAgain{Code: "run-again", By: r.RanAgain}
		}
		if _, ok := places[r.ID]; !ok && !r.Swept {
			places[r.ID] = r.Place
			ids = append(ids, r.ID)
		}
	}
	for _, w := range of {
		if _, ok := places[w.Run]; ok || w.told {
			continue
		}
		if w.Path == "" {
			return nil, &NoAgain{Code: "log-gone"} // what went on for the older one itself
		}
		fn(p.calls.cleared(w), true, w.Path)
	}
	return runs, st.CallsOf(ctx, ids, func(run, automation string, x store.RunEntry) error {
		e, err := shownOf(x)
		if err != nil {
			return err
		}
		place := places[run]
		if place == "" {
			place = e.Path
		}
		if e.Kind == kindRuns {
			if _, ok := places[e.Inner]; !ok {
				fn(p.calls.cleared(Before{Path: e.Path, Run: e.Inner, Automation: e.Automation, At: e.At}), true, place)
			}
			return nil
		}
		held := x.Kind == kindHeld
		if c := p.calls.takes(run, automation, e, held); c != nil {
			fn(c, !held, place)
		}
		return nil
	})
}

// How one of these runs stands that has not ended, and one whose log goes.
const (
	goesOnNow = "goes on"
	cleared   = "cleared"
)

// standingOf is how each of these runs stands: which there are says what is known
// of their calls. A run again of the run old itself that wasn't stopped is left
// out, as it is the one that begins: there is no second.
func standingOf(runs []store.BelowRun, old string) map[string]string {
	out := map[string]string{}
	for _, r := range runs {
		switch {
		case r.AgainOf == old && r.State != "stopped":
			continue
		case r.GoesOn:
			out[r.ID] = goesOnNow
		case r.Swept:
			out[r.ID] = cleared
		default:
			out[r.ID] = r.State
		}
	}
	return out
}

// readsBelow finds all runs that were made because of this one and of those before
// it, before anything is found out of them: what changes after this is seen as
// the run is written (RunAgain.May).
func (a *RunAgain) readsBelow(ctx context.Context, st *store.Store, p *past) error {
	a.roots = []store.Placed{{ID: a.Old.ID}}
	for _, w := range slices.Concat(p.inners, p.left) {
		a.roots = append(a.roots, store.Placed{ID: w.Run, Place: w.Path})
	}
	runs, err := st.RunsBelow(ctx, a.roots)
	a.stood = standingOf(runs, a.Old.ID)
	return err
}

// handsOn is what the new run's log has of the older ones; now says where
// something of the older log stands in the new one.
func (a *RunAgain) handsOn(p *past, now func(placeIn) placeIn) string {
	b := older{Told: a.told, Left: a.left}
	for _, c := range p.calls.all {
		if c.own && !c.tells && c.may() && p.placed(c.In) != anew {
			m := c.Made
			m.In = now(m.In)
			b.Made = append(b.Made, m)
		}
	}
	for _, w := range p.inners {
		if p.placed(w.In) != anew {
			w.In = now(w.In)
			b.Within = append(b.Within, w)
		}
	}
	return written(b)
}
