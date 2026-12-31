package runner

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The calls that a run again makes once more (section Running it again from a
// step). A step that begins anew tells every call it made that changes
// something: the answered ones as answered, the others as unknown. So does an
// inner run that begins anew, with every run that went on for it and all inside
// those, to the last; and a run again that was stopped. A call that is sent again
// as it was, with its key, is none of these: the service does it once.
//
// What isn't done again now is handed on in the new run's log, for whoever runs
// that one again from further up; and so is what was told, for as long as the
// step has not come to do it.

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

// Before is a run inside a step of an older run.
type Before struct {
	Path string  `json:"path"`
	Run  string  `json:"run"`
	In   placeIn `json:"in"`
}

// older is what the older runs did, as a run again has it: the calls it doesn't
// make again, the ones that were told, and the runs inside.
type older struct {
	Made   []Made   `json:"made,omitempty"`
	Told   []Made   `json:"told,omitempty"`
	Within []Before `json:"within,omitempty"`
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
	case kindAgain:
		if c != nil && !held {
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
	p.told = b.Told
	return nil
}

// ─── what is told ────────────────────────────────────────────────────────────

// repeats finds the calls that are made once more though they were done or may
// have been. inner are those of the inner runs that go on themselves, and comes
// says which steps of the top level it may still come to.
func (a *RunAgain) repeats(ctx context.Context, st *store.Store, p *past, inner []Repeated, comes func(id string) bool) error {
	for _, c := range p.calls.all {
		at := p.placed(c.In)
		c.tells = at == anew || at == goesInside && p.once[c.where()] && p.lastCall[c.where()] == c
	}
	roots := []store.Placed{}
	for _, w := range p.inners {
		if root := (store.Placed{ID: w.Run, Place: w.Path}); p.placed(w.In) == anew && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	if err := a.below(ctx, st, p, roots, func(c *made, _ bool, place string) {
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
	stopped := []store.Placed{}
	for _, id := range ids {
		stopped = append(stopped, store.Placed{ID: id})
	}
	if err := a.below(ctx, st, p, stopped, func(c *made, itself bool, place string) {
		// What it sent again as it was is the older one's, and what it did of a step
		// that one had done is no matter now.
		if itself && !c.own && p.placed(p.in(place)) != stays {
			c.tells, c.Where = true, place
		}
	}); err != nil {
		return err
	}
	for _, m := range p.told {
		in := p.in(m.where())
		at := p.placed(in)
		_, id := p.run.Flow.place(m.where())
		_, top := p.run.Flow.place(in[0].Path)
		// Of a script and of an inner run that didn't come to their end nobody knows
		// how far they came with what was told.
		kind := p.run.Flow.Kind(id)
		st, last := p.seen[m.where()], p.lastCall[m.where()]
		if st != nil && !st.over.IsZero() && st.exit.Reason == "" || kind == "action" && last != nil && last.may() {
			continue // it was done once more, and that is told in its place
		}
		if at == toCome && (in[0].Entry > 0 || comes(top)) || at == anew || at == goesInside && (kind == "script" || kind == "flow") {
			if c := p.calls.has(m); !c.own {
				c.tells, c.Where = true, m.where()
			}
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
// the older one. While one of the runs goes on nobody knows what it will have
// done, and of one whose log is gone nobody does.
func (a *RunAgain) below(ctx context.Context, st *store.Store, p *past, roots []store.Placed, fn func(c *made, itself bool, place string)) error {
	runs, err := st.RunsBelow(ctx, roots)
	if err != nil {
		return err
	}
	if err := goesOnStill(runs); err != nil {
		return err
	}
	places := map[string]string{}
	ids := []string{}
	for _, r := range runs {
		if r.Swept {
			return &NoAgain{Code: "log-gone"}
		}
		if _, ok := places[r.ID]; !ok {
			places[r.ID] = r.Place
			ids = append(ids, r.ID)
		}
	}
	for _, r := range roots {
		if _, ok := places[r.ID]; !ok {
			return &NoAgain{Code: "log-gone"}
		}
	}
	a.because = append(a.because, roots...)
	return st.CallsOf(ctx, ids, func(run, automation string, x store.RunEntry) error {
		e, err := shownOf(x)
		if err != nil {
			return err
		}
		held := x.Kind == kindHeld
		if c := p.calls.takes(run, automation, e, held); c != nil {
			place := places[run]
			if place == "" {
				place = e.Path
			}
			fn(c, !held, place)
		}
		return nil
	})
}

// goesOnStill is why nothing is run again while one of these runs goes on.
func goesOnStill(runs []store.BelowRun) error {
	for _, r := range runs {
		if r.GoesOn {
			return &NoAgain{Code: "run-again", By: r.RanAgain}
		}
	}
	return nil
}

// handsOn is what the new run's log has of the older ones; now says where
// something of the older log stands in the new one.
func (a *RunAgain) handsOn(p *past, now func(placeIn) placeIn) string {
	b := older{Told: a.told}
	for _, c := range p.calls.all {
		if c.own && !c.tells && c.may() && p.placed(c.In) != anew {
			m := c.Made
			m.In = now(m.In)
			b.Made = append(b.Made, m)
		}
	}
	for _, w := range p.inners {
		if p.placed(w.In) != anew {
			b.Within = append(b.Within, Before{w.Path, w.Run, now(w.In)})
		}
	}
	return written(b)
}
