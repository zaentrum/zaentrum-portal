package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Runs that a fact starts (sections The runner, and Automations from a
// terminal). Each automation has a place in the facts' numbers, and it moves in
// the change that begins the runs: so one fact starts one run of it, or none.

const (
	// factsAtOnce and begunAtOnce are how many facts one change of an automation
	// looks at, and how many runs it begins.
	factsAtOnce = 200
	begunAtOnce = 20
	// mostOfTitle is how often a day a title or an extra starts one automation,
	// mostOfNeither how often facts about neither do.
	mostOfTitle   = 20
	mostOfNeither = 100
)

// ByFact is the kind of a start a fact makes.
const ByFact = "fact"

// Cause is the fact that begins a run.
type Cause struct {
	Name, Event string
	Number      int64
	Occurred    time.Time
	// Body is the run's input; About the title or the extra, "" where it is about
	// neither.
	Body, About string
	// Fails is why the run is written as failed at once, "" where it is begun.
	Fails string
}

// factStart is a start of a version that a fact makes.
type factStart struct {
	start, fact string
	where       flow.M
}

// factStarts are those of a definition, in the order it has them.
func factStarts(d flow.Definition) (out []factStart) {
	for _, s := range Starts(d, ByFact) {
		id, _ := s["id"].(string)
		name, _ := s["fact"].(string)
		where, _ := s["where"].(flow.M)
		if name != "" {
			out = append(out, factStart{id, name, where})
		}
	}
	return out
}

// meets says that a fact's body has what where asks for, at each of its paths: a
// value of the same type that is the same, and where either is a list, one entry
// of it. A field that isn't there meets nothing.
func meets(body any, where flow.M) bool {
	for path, want := range where {
		is := body
		for _, name := range strings.Split(path, ".") {
			m, ok := is.(map[string]any)
			if !ok {
				return false
			}
			is = m[name]
		}
		if !oneOf(is, want) {
			return false
		}
	}
	return true
}

func oneOf(is, want any) bool {
	have, wanted := []any{is}, []any{want}
	if list, ok := is.([]any); ok {
		have = list
	}
	if list, ok := want.([]any); ok {
		wanted = list
	}
	for _, h := range have {
		for _, w := range wanted {
			if h != nil && w != nil && equal(h, w) {
				return true
			}
		}
	}
	return false
}

// before says that a fact happened before a time of ours. One whose time was
// told in whole seconds is held against ours cut to the second.
func before(f store.StoredFact, t time.Time) bool {
	if f.Coarse {
		t = t.Truncate(time.Second)
	}
	return f.Occurred.Before(t)
}

// paused says that a fact came, or happened, while its automation was paused.
func paused(f store.StoredFact, gaps []store.FactGap) bool {
	return slices.ContainsFunc(gaps, func(g store.FactGap) bool {
		if f.Number > g.After && (g.Upto == nil || f.Number <= *g.Upto) {
			return true
		}
		return !before(f, g.From) && (g.Till == nil || before(f, *g.Till))
	})
}

// begunRun is a run a change began, to be said in the process's log after it.
type begunRun struct {
	asked Asked
	id    string
}

// dealing is one change of one automation.
type dealing struct {
	l       *Loop
	tx      *store.AutomationTx
	v       store.StandingVersion
	a       *approval
	asked   Asked // without the fact and the start
	waiting int   // runs that wait for their first place
	now     *declaredNow
	changed []string // of its commands, once asked is true
	compare bool
	began   []begunRun
}

// declaredNow is what the services declare now, read once for one look and never
// while a change holds an automation's row: a change that needs it and finds it
// unread is given up, and made again after the reading.
type declaredNow struct {
	read func() func(string, flow.Definition) []string
	said func(string, flow.Definition) []string
}

// errUnread is a change that needs what the services declare.
var errUnread = errors.New("what the services declare is not read yet")

// declaredOtherwise are the commands of the automation that are declared
// otherwise than when it was approved.
func (d *dealing) declaredOtherwise() ([]string, error) {
	if d.now.said == nil {
		return nil, ownFault{errUnread}
	}
	if !d.compare {
		d.compare, d.changed = true, d.now.said(d.a.declared, d.a.def)
	}
	return d.changed, nil
}

// meetsStart is the start of the definition a fact meets, the first one, -1
// where it meets none.
func meetsStart(starts []factStart, f store.StoredFact) (int, error) {
	var body any
	if err := decodeInto(f.Body, &body); err != nil {
		return -1, ownFault{err}
	}
	return slices.IndexFunc(starts, func(s factStart) bool { return s.fact == f.Name && meets(body, s.where) }), nil
}

// loses says that a fact which gets too old before its automation, which stands
// held, comes to it would have started something.
func loses(starts []factStart, place store.FactPlace, gaps []store.FactGap, f store.StoredFact) bool {
	if f.Number <= place.Number || before(f, place.Since) || paused(f, gaps) {
		return false
	}
	i, err := meetsStart(starts, f)
	return err == nil && i >= 0
}

// Keep makes one pass over the run log and the facts (store.KeepRunLog).
func Keep(ctx context.Context, st *store.Store, keptDays int) (store.KeptLog, bool, error) {
	return st.KeepRunLog(ctx, keptDays, func(h store.HeldPlace) func(store.StoredFact) bool {
		d, _, err := flow.Parse(h.Code)
		if err != nil {
			return func(store.StoredFact) bool { return false }
		}
		starts := factStarts(d)
		return func(f store.StoredFact) bool { return loses(starts, h.FactPlace, h.Gaps, f) }
	})
}

// dealFacts deals, and has the loop look again at once where there is more.
func (l *Loop) dealFacts() error {
	more, err := l.deal()
	if more {
		l.Came()
	}
	return err
}

// deal gives the automations that start by facts those after their places. more
// says that there is more to do at once.
func (l *Loop) deal() (more bool, err error) {
	// The mark of the switch is taken at the first look with the runner on,
	// whether or not anything starts by a fact then: what is approved later is
	// given every fact from its approval on.
	if err := l.db(l.Store.TakeFactSwitch); err != nil {
		return false, err
	}
	automations, names := []string{}, []string{}
	standing := map[string]store.StandingVersion{}
	for _, v := range l.standing {
		a, err := l.read(v)
		if isAway(err) {
			return false, err
		}
		if a == nil || len(a.facts) == 0 || v.Paused {
			continue
		}
		// A fact that could not be dealt with is tried again at the loop's next
		// full look, not at once because others came.
		if a.failing && l.between {
			continue
		}
		standing[v.Name] = v
		for _, s := range a.facts {
			automations, names = append(automations, v.Name), append(names, s.fact)
		}
	}
	if len(automations) == 0 {
		return false, nil
	}
	var due []string
	if err := l.db(func(ctx context.Context) (err error) {
		due, err = l.Store.FactDue(ctx, automations, names)
		return err
	}); err != nil {
		return false, err
	}
	slices.Sort(due)
	declared := &declaredNow{read: func() func(string, flow.Definition) []string {
		ctx, cancel := context.WithTimeout(l.stopped, readingNow)
		defer cancel()
		return l.Changed(ctx)
	}}
	for _, name := range due {
		if l.stopped.Err() != nil {
			break
		}
		v := standing[name]
		again, err := l.dealOne(v, l.known[v.Approval], declared)
		if errors.Is(err, errUnread) {
			declared.said = declared.read()
			again, err = l.dealOne(v, l.known[v.Approval], declared)
		}
		switch {
		case isAway(err):
			return false, err
		case err != nil && !errors.Is(err, errAgain) && !errors.Is(err, store.ErrRestored):
			log.Printf("automations: %s, version %d, could not be given its facts: %v", v.Name, v.Number, err)
		}
		more = more || again
	}
	return more, nil
}

// dealOne is one change of one automation: the facts after its place, as far as
// one change takes them, the runs they begin, and the place behind them.
func (l *Loop) dealOne(v store.StandingVersion, a *approval, declared *declaredNow) (more bool, err error) {
	if err := l.point("deal"); err != nil {
		return false, sorted(err)
	}
	var d *dealing
	failing := false
	names := []string{}
	for _, s := range a.facts {
		if !slices.Contains(names, s.fact) {
			names = append(names, s.fact)
		}
	}
	err = l.db(func(ctx context.Context) error {
		d, more, failing = nil, false, false
		return l.Store.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
			row, err := tx.Get(v.Name)
			if errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil {
				return nil
			}
			if err != nil {
				return err
			}
			approval, p, err := tx.StandingApproval(v.Name)
			if err != nil {
				return err
			}
			if approval != v.Approval {
				return ownFault{errAgain}
			}
			if home, err := tx.AtHome(); err != nil || !home {
				return errors.Join(err, store.ErrRestored)
			}
			place, err := tx.FactPlace(v.Name)
			if err != nil {
				return err
			}
			place.Names = names
			pauses, err := tx.Pauses(v.Name)
			if err != nil {
				return err
			}
			if len(pauses) > 0 {
				// It stands where it is: what came before the pause is for it once
				// it goes on, and what came in it is passed over then, by the gaps.
				return nil
			}
			facts, err := tx.FactsAfter(names, place.Number, factsAtOnce)
			if err != nil {
				return err
			}
			on, err := tx.FactSwitch()
			if err != nil {
				return err
			}
			gaps, err := tx.FactGaps(v.Name)
			if err != nil {
				return err
			}
			now, err := tx.Now()
			if err != nil {
				return err
			}
			version, err := tx.Version(v.Name, p.Number)
			if err != nil {
				return err
			}
			d = &dealing{l: l, tx: tx, v: v, a: a, asked: Asked{Automation: v.Name, Approval: approval, Version: p.Number, Code: version.Code,
				Declared: p.Declared, Def: a.def, Settings: l.Settings(a.def, row.Parameters)}, now: declared}
			if d.waiting, err = tx.RunsNotBegun(v.Name); err != nil {
				return err
			}
			held, size := place.Held, 0
			place.Held = false
			var lost *store.StoredFact
			for i := range facts {
				f := facts[i]
				size += len(f.Body)
				switch {
				case f.Number <= place.Floor || before(f, place.Since) || f.Number <= on.After || before(f, on.Since) || paused(f, gaps):
					place.Number = f.Number
					continue
				case before(f, now.Add(-store.FactDays*24*time.Hour)):
					if held && loses(a.facts, place, gaps, f) {
						place.Lost, lost = true, &facts[i]
					}
					place.Number = f.Number
					continue
				}
				full, err := d.try(f)
				if isAway(sorted(err)) || errors.Is(err, errUnread) {
					return err
				}
				if err != nil {
					log.Printf("automations: %s: fact %d could not be dealt with: %v", v.Name, f.Number, err)
					if place.Failing != f.Number {
						place.Failing, place.Failures, place.Tried = f.Number, 0, nil
					}
					// A look may come right after another, as a run is stopped or
					// another process looks: those are one try.
					if place.Tried == nil || now.Sub(*place.Tried) >= l.pace.look {
						place.Failures++
						place.Tried = &now
					}
					if place.Failures >= mostFaults {
						if err := d.failed(f, runnerStopped); err != nil {
							log.Printf("automations: %s: fact %d is passed over: %v", v.Name, f.Number, err)
						}
						place.Number, place.Failing, place.Failures = f.Number, 0, 0
					}
					break
				}
				if full {
					place.Held = true
					break
				}
				place.Number, place.Failing, place.Failures = f.Number, 0, 0
				if len(d.began) >= begunAtOnce {
					more = true
					break
				}
			}
			if place.Lost && !place.Held {
				f := store.StoredFact{Fact: store.Fact{Name: a.facts[0].fact, Occurred: now}}
				if lost != nil {
					f = *lost
				}
				if err := d.failed(f, overLimit); err != nil {
					return err
				}
				place.Lost = false
			}
			failing = place.Failing != 0
			more = more || !place.Held && !failing && (len(facts) >= factsAtOnce || size >= 1<<19)
			return tx.SetFactPlace(v.Name, place)
		})
	})
	if err != nil {
		return false, err
	}
	a.failing = failing
	if err := l.point("dealt"); err != nil {
		return false, sorted(err)
	}
	if d != nil {
		for _, b := range d.began {
			Began(b.asked, b.id, b.asked.Fact.Fails != "")
		}
	}
	return more, nil
}

// try has a fact start what it starts, in a part of the change of its own: where
// that fails, nothing of it is written.
func (d *dealing) try(f store.StoredFact) (full bool, err error) {
	began, waiting := len(d.began), d.waiting
	err = d.tx.Try(func() (err error) {
		defer func() {
			if fault := recover(); fault != nil {
				err = ownFault{fmt.Errorf("a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))}
			}
		}()
		full, err = d.give(f)
		return err
	})
	if err != nil {
		d.began, d.waiting = d.began[:began], waiting
	}
	return full, err
}

// give is what one fact does: the first start of the definition that it meets
// begins a run, unless one of the rules says no. full: as many runs wait as
// may, and the fact is looked at again.
func (d *dealing) give(f store.StoredFact) (full bool, err error) {
	i, err := meetsStart(d.a.facts, f)
	if i < 0 || err != nil {
		return false, err
	}
	names, err := d.declaredOtherwise()
	if err != nil {
		return false, err
	}
	if err := d.l.point("fact"); err != nil {
		return false, ownFault{err}
	}
	if len(names) > 0 {
		log.Printf("automations: %s, version %d, waits for an approval and starts nothing: declared otherwise than when it was approved: %s",
			d.v.Name, d.v.Number, strings.Join(names, ", "))
		return false, nil
	}
	// A run of this automation asked for what the fact says: it starts none, or
	// the two would go round.
	if f.Run != "" {
		if name, err := d.tx.RunAutomation(f.Run); err != nil || name == d.v.Name {
			return false, err
		}
	}
	most := mostOfNeither
	if f.Subject != "" {
		most = mostOfTitle
		if on, err := d.tx.AboutGoesOn(d.v.Name, f.Subject); err != nil || on {
			return false, err
		}
	}
	if d.waiting >= mostNotBegun {
		return true, nil
	}
	n, told, err := d.tx.StartedByFacts(d.v.Name, f.Subject, most)
	if err != nil {
		return false, err
	}
	fails := ""
	if n >= most {
		if told {
			return false, nil
		}
		fails = overLimit
	}
	return false, d.begin(d.a.facts[i].start, f, fails)
}

// failed writes a fact's run as one that failed at once.
func (d *dealing) failed(f store.StoredFact, reason string) error {
	f.Body = "{}"
	start := d.a.facts[0].start
	if i := slices.IndexFunc(d.a.facts, func(s factStart) bool { return s.fact == f.Name }); i >= 0 {
		start = d.a.facts[i].start
	}
	return d.tx.Try(func() error { return d.begin(start, f, reason) })
}

func (d *dealing) begin(start string, f store.StoredFact, fails string) error {
	a := d.asked
	a.Start = start
	a.Fact = &Cause{Name: f.Name, Event: f.Event, Number: f.Number, Occurred: f.Occurred, Body: f.Body, About: f.Subject, Fails: fails}
	id, _, err := beginWhere(d.tx, a, 0)
	if err != nil {
		return err
	}
	if fails == "" {
		d.waiting++
	}
	d.began = append(d.began, begunRun{a, id})
	return nil
}

// decodeInto reads JSON with the digits of its numbers kept.
func decodeInto(text string, into *any) error {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	return dec.Decode(into)
}
