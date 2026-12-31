package runner

import (
	"context"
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

// Runs that a failure starts (R.C50). A failed run is given once to each
// automation that starts by it: the row that says so is written in the change
// that begins the run, under the automation's row. So it starts one run or none,
// over a restart and with two portal-apis, and an approval that comes meanwhile
// is before the change or after it.
//
// What a failure began starts nothing by failing itself, nor does a run inside
// it: no failure calls itself. The limits are those of a start by a fact.

// ByFailure is the kind of a start a failure makes.
const ByFailure = "failed"

// failedStart is a start of a version that a failure makes: of the automations
// in of, or of any other where that is empty.
type failedStart struct {
	start string
	of    []string
}

func failedStarts(d flow.Definition) (out []failedStart) {
	for _, s := range Starts(d, ByFailure) {
		id, _ := s["id"].(string)
		f := failedStart{start: id}
		list, _ := s["of"].([]any)
		for _, x := range list {
			if name, ok := x.(string); ok {
				f.of = append(f.of, name)
			}
		}
		out = append(out, f)
	}
	return out
}

// startsBy is the first of the starts a failure of that automation makes, -1
// where none is.
func startsBy(starts []failedStart, automation string) int {
	return slices.IndexFunc(starts, func(s failedStart) bool { return len(s.of) == 0 || slices.Contains(s.of, automation) })
}

// all are the automations whose failures any of the starts is made by, none for
// every one.
func ofAll(starts []failedStart) []string {
	out := []string{}
	for _, s := range starts {
		if len(s.of) == 0 {
			return []string{}
		}
		out = append(out, s.of...)
	}
	return out
}

// dealFailures gives the automations that start by failures those they have not
// been given.
func (l *Loop) dealFailures() error {
	var changed func(string, flow.Definition) []string
	for _, v := range l.standing {
		a, err := l.read(v)
		if isAway(err) {
			return err
		}
		if a == nil || len(a.failures) == 0 || v.Paused || l.stopped.Err() != nil {
			continue
		}
		// One that could not be given is tried again at the next full look.
		if a.stuck && l.between {
			continue
		}
		var due bool
		if err := l.db(func(ctx context.Context) (err error) {
			due, err = l.Store.FailureDue(ctx, v.Name, ofAll(a.failures))
			return err
		}); err != nil {
			return err
		}
		if !due {
			continue
		}
		if changed == nil {
			// Never while an automation's row is held.
			ctx, cancel := context.WithTimeout(l.stopped, readingNow)
			changed = l.Changed(ctx)
			cancel()
		}
		more, err := l.failuresOf(v, a, changed)
		switch {
		case isAway(err):
			return err
		case err != nil && !errors.Is(err, errAgain) && !errors.Is(err, store.ErrRestored):
			log.Printf("automations: %s, version %d, could not be given the failures: %v", v.Name, v.Number, err)
		case more:
			l.Came()
		}
	}
	return nil
}

// failuresOf is one change of one automation: the failures it has not been given,
// as many as one change takes, and the runs they begin.
func (l *Loop) failuresOf(v store.StandingVersion, a *approval, changed func(string, flow.Definition) []string) (more bool, err error) {
	if err := l.point("deal"); err != nil {
		return false, sorted(err)
	}
	var began []begunRun
	var stuck map[string]error
	err = l.db(func(ctx context.Context) error {
		began, stuck, more = nil, map[string]error{}, false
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
			// It has a place from here on, which says since when it is approved.
			if _, err := tx.FactPlace(v.Name); err != nil {
				return err
			}
			if pauses, err := tx.Pauses(v.Name); err != nil || len(pauses) > 0 {
				return err
			}
			failed, err := tx.Failures(v.Name, ofAll(a.failures), begunAtOnce)
			if err != nil || len(failed) == 0 {
				return err
			}
			more = len(failed) == begunAtOnce
			version, err := tx.Version(v.Name, p.Number)
			if err != nil {
				return err
			}
			asked := Asked{Automation: v.Name, Approval: approval, Version: p.Number, Code: version.Code, Declared: p.Declared, Def: a.def,
				Settings: l.Settings(a.def, row.Parameters), Failure: true}
			waiting, err := tx.RunsNotBegun(v.Name)
			if err != nil {
				return err
			}
			n, told, err := tx.StartedByFailures(v.Name)
			if err != nil {
				return err
			}
			names := changed(a.declared, a.def)
			if len(names) > 0 {
				log.Printf("automations: %s, version %d, waits for an approval and starts nothing: declared otherwise than when it was approved: %s",
					v.Name, v.Number, strings.Join(names, ", "))
			}
			for _, f := range failed {
				i := startsBy(a.failures, f.Automation)
				if i < 0 || len(names) > 0 || n >= mostOfNeither && told {
					if err := tx.FailureGiven(f.ID, v.Name, "", false); err != nil {
						return err
					}
					continue
				}
				if waiting >= mostNotBegun {
					more = false // it is looked at again, as long as it is new enough
					break
				}
				one := asked
				one.Start, one.Input = a.failures[i].start, failureInput(f)
				if n >= mostOfNeither {
					one.Fails = overLimit
				}
				var id string
				err := tx.Try(func() (err error) {
					defer func() {
						if fault := recover(); fault != nil {
							err = ownFault{fmt.Errorf("a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))}
						}
					}()
					if err := l.point("failure"); err != nil {
						return ownFault{err}
					}
					if id, _, err = beginWhere(tx, one, 0); err != nil {
						return err
					}
					return tx.FailureGiven(f.ID, v.Name, id, one.Fails != "")
				})
				if isAway(sorted(err)) {
					return err
				}
				if err != nil {
					// The others go on. After so many looks it is passed over.
					stuck[f.ID] = err
					if a.failed[f.ID]+1 < mostFaults {
						continue
					}
					if err := tx.FailureGiven(f.ID, v.Name, "", false); err != nil {
						return err
					}
					continue
				}
				if began = append(began, begunRun{one, id}); one.Fails != "" {
					told = true
				} else {
					n++
					waiting++
				}
			}
			return nil
		})
	})
	if err != nil {
		return false, err
	}
	if a.stuck = len(stuck) > 0; a.failed == nil {
		a.failed = map[string]int{}
	}
	for run, err := range stuck {
		if a.failed[run]++; a.failed[run] >= mostFaults {
			delete(a.failed, run)
			log.Printf("automations: %s: the failure of run %s is passed over: %v", v.Name, run, err)
		}
	}
	if err := l.point("dealt"); err != nil {
		return false, sorted(err)
	}
	for _, b := range began {
		Began(b.asked, b.id, b.asked.Fails != "")
	}
	return more && !a.stuck, nil
}

// failureInput is what a run that a failure starts is given of it: no person,
// and nothing a service said.
func failureInput(f store.FailedRun) map[string]any {
	step := f.Step[strings.LastIndexByte(f.Step, '/')+1:]
	step, _, _ = strings.Cut(step, ":")
	return map[string]any{"run": f.ID, "automation": f.Automation, "reason": f.Reason, "step": step, "ended": f.Ended.UTC().Format(time.RFC3339)}
}
