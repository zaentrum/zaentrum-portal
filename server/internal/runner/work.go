package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The work on one run, until it waits, ends or fails. What is done is written
// before the next thing is, and a write that failed, or that nobody knows the end
// of, ends the work: the run is taken up again from its log.

// ownFault is an error that comes again when the same is done again.
type ownFault struct{ error }

func (e ownFault) Unwrap() error { return e.error }

func own(err error) error {
	if err == nil {
		return nil
	}
	return ownFault{err}
}

// workOn works on a run that is handed to it. It ends no process, whatever
// happens.
func (l *Loop) workOn(h *holding) {
	defer l.work.Done()
	waits, err := func() (waits bool, err error) {
		defer func() {
			if fault := recover(); fault != nil {
				err = ownFault{fmt.Errorf("a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))}
			}
		}()
		return l.carry(h)
	}()
	if waits && err == nil {
		l.mu.Lock()
		h.busy = false
		l.mu.Unlock()
		// It may wait for a place, or have given its own back.
		l.Wake()
		return
	}
	l.mu.Lock()
	delete(l.runs, h)
	l.mu.Unlock()
	if err != nil && !errors.Is(err, store.ErrHoldLost) {
		log.Printf("automations: the work on run %s stopped, and it is taken up again: %v", h.ID, err)
		l.letGo([]store.HeldRun{h.HeldRun}, !isAway(err))
	}
	l.Wake()
}

// carry carries a run on. waits is true where it waits for something now, and
// false where it ended or is another's.
func (l *Loop) carry(h *holding) (waits bool, err error) {
	h.due = time.Time{}
	l.short(h)
	defer func() { h.turn.done() }()
	if h.Faults >= mostFaults {
		return false, l.giveUp(h)
	}
	if h.run == nil {
		if h.run, err = l.open(h.ID); err != nil {
			return false, err
		}
	}
	for l.stopped.Err() == nil {
		// What was done last is written, and nothing long of it is held.
		l.short(h)
		// Before each step and each call: may it go on?
		if err := l.point("look"); err != nil {
			return false, sorted(err)
		}
		var words map[string]store.RunWord
		var now time.Time
		if err := l.db(func(ctx context.Context) (err error) {
			words, now, err = l.Store.RunWords(ctx, []store.HeldRun{h.HeldRun})
			return err
		}); err != nil {
			return false, err
		}
		word, ok := words[h.ID]
		if !ok {
			return false, nil
		}
		l.hear(now)
		s := &h.run.State
		switch {
		case word.Over != "":
			return false, l.write(h, End("stopped", word.Over, word.By))
		case word.Paused && !s.Paused:
			return true, l.write(h, Paused())
		case word.Paused:
			return true, nil
		case s.Paused:
			if err := l.write(h, Resumed()); err != nil {
				return false, err
			}
			continue
		}
		a, err := h.run.NextOf("", now, l.texts(h))
		if err != nil {
			return false, err
		}
		if a.Do != Follow {
			h.with, h.answered = "", nil
		}
		switch a.Do {
		case Nothing:
			return false, nil
		case Write:
			err = l.write(h, a.Entries...)
			if err == nil && s.Ended != "" {
				return false, nil
			}
		case AskPlace, Wait:
			h.due = a.Until
			return true, nil
		case Call:
			waits, err = l.call(h, a)
		case Again:
			if err = l.write(h, a.Entries...); err == nil {
				waits, err = l.send(h, a, a.Request)
			}
		case Follow:
			waits, err = l.follow(h, a, now)
		default:
			err = ownFault{fmt.Errorf("run %s: the loop carries no frame", h.ID)}
		}
		if err != nil || waits {
			return waits, err
		}
	}
	return true, nil
}

func (l *Loop) open(id string) (r *Run, err error) {
	err = l.db(func(ctx context.Context) (err error) {
		r, err = Open(ctx, l.Store, id, l.Zone)
		return err
	})
	return r, err
}

// short gives the run's turn at what is long back: it holds nothing long now.
func (l *Loop) short(h *holding) {
	if h.turn != nil {
		h.turn.done()
	}
	h.turn = newTurn(l.long)
}

// texts loads the run's texts, a long one in the run's turn.
func (l *Loop) texts(h *holding) Load {
	return func(entry int, part string) (text string, err error) {
		all := false
		if err = l.db(func(ctx context.Context) (err error) {
			text, all, err = l.Store.RunTextUpTo(ctx, h.ID, entry, part, Long)
			return err
		}); err != nil || all {
			return text, err
		}
		if err := TakeTurn(h.turn.in(l.calls)); err != nil {
			return "", away{err}
		}
		err = l.db(func(ctx context.Context) (err error) {
			text, err = l.Store.RunText(ctx, h.ID, entry, part)
			return err
		})
		return text, err
	}
}

// write writes entries to the log. After an error the run is not gone on with.
func (l *Loop) write(h *holding, entries ...Entry) error {
	err := l.point("write")
	if err == nil {
		err = l.db(func(ctx context.Context) error { return h.run.Write(ctx, l.Store, h.HeldRun, entries) })
	}
	if err == nil {
		err = sorted(l.point("written"))
	}
	if err != nil {
		return err
	}
	if s := &h.run.State; s.Ended != "" {
		ended(h.ID, h.Automation, s.Ended, s.Reason)
	}
	return nil
}

func ended(id, automation, state, reason string) {
	if reason != "" {
		state += ", " + reason
	}
	log.Printf("automations: run %s of %s ended: %s", id, automation, state)
}

// giveUp ends a run the runner failed on again and again, though its log can't
// be read.
func (l *Loop) giveUp(h *holding) error {
	func() {
		defer func() { _ = recover() }()
		h.run, _ = l.open(h.ID)
	}()
	if h.run != nil {
		return l.write(h, End("failed", runnerStopped, ""))
	}
	err := l.db(func(ctx context.Context) error {
		return l.Store.WriteRun(ctx, h.HeldRun, func(now time.Time, last int) ([]store.RunEntry, store.RunRow, error) {
			e := End("failed", runnerStopped, "")
			e.Number, e.At = last+1, clock(now)
			return []store.RunEntry{e.stored()}, store.RunRow{State: "failed", Reason: runnerStopped, Begun: true, EndedAt: at(now)}, nil
		})
	})
	if err == nil {
		ended(h.ID, h.Automation, "failed", runnerStopped)
	}
	return err
}

// ─── calling ─────────────────────────────────────────────────────────────────

func (h *holding) calling(a Action) Calling {
	return Calling{Automation: h.run.Automation, Version: h.run.Version, Approval: h.run.Approval, Run: h.ID, Step: a.Path, Call: a.Number, Hold: h.Hold, Command: a.Command}
}

// until is the time a call has: to the end of the step's limit, and for as long
// as the process lasts.
func (l *Loop) until(h *holding, late time.Time) (context.Context, context.CancelFunc) {
	ctx := h.turn.in(l.calls)
	if late.IsZero() {
		return context.WithCancel(ctx)
	}
	return Within(ctx, late.Sub(l.now()))
}

// call makes a new call: prepared, written, sent, and what came back written.
func (l *Loop) call(h *holding, a Action) (waits bool, err error) {
	p, wait, waits, err := l.prepare(h, a)
	if p == nil || err != nil {
		return waits, err
	}
	e, fits := h.run.ReadyOf(&h.run.State.Line, p.Key, p.Plan, p.Request)
	if fits && a.UntilDone {
		e.Wait = wait.String()
	}
	if err := l.write(h, e); err != nil || !fits {
		return false, err
	}
	request := p.Request
	if p, e = nil, (Entry{}); len(request) <= Long && len(a.With) <= Long {
		// A long plan is written, and no other run waits for this one's call.
		l.short(h)
	}
	return l.send(h, a, request)
}

// prepare makes a call ready, and is nil where there is none to send: what came
// of it is written then.
func (l *Loop) prepare(h *holding, a Action) (_ *Prepared, wait time.Duration, waits bool, err error) {
	ctx, cancel := l.until(h, a.Late)
	defer cancel()
	c, asked := h.calling(a), l.now()
	var p Prepared
	var o Outcome
	ok := true
	if a.UntilDone {
		// One that can't be waited for is not called.
		wait, o, ok = l.Services.Limit(ctx, c)
	}
	if ok {
		p, o, ok = l.Services.Prepare(ctx, c, a.With)
	}
	if err := l.point("prepared"); err != nil {
		return nil, 0, false, sorted(err)
	}
	if !ok {
		o.Plan, o.Sent = true, asked
		waits, err = l.came(h, o)
		return nil, 0, waits, err
	}
	if l.stopped.Err() != nil {
		return nil, 0, true, nil
	}
	return &p, wait, false, nil
}

// send sends a request that is in the log.
func (l *Loop) send(h *holding, a Action, request string) (waits bool, err error) {
	if err := l.point("send"); err != nil {
		return false, sorted(err)
	}
	ctx, cancel := l.until(h, a.Late)
	defer cancel()
	o := l.Services.Send(ctx, h.calling(a), request)
	if err := l.point("sent"); err != nil {
		return false, sorted(err)
	}
	return l.came(h, o)
}

// came writes what came of a plan or a call.
func (l *Loop) came(h *holding, o Outcome) (waits bool, err error) {
	now := l.now()
	entries, err := h.run.CameOf(&h.run.State.Line, o, now, l.texts(h))
	if err == nil && len(entries) > 0 {
		err = l.write(h, entries...)
	}
	if err == nil && o.Kind == Held {
		// What holds it is looked at again, and not at once: it may be over by
		// now, and be there again.
		h.due = now.Add(l.pace.read)
		return true, nil
	}
	return false, err
}

// follow waits for the end of what the step's call began: a read every few
// seconds, for which the run keeps no place.
func (l *Loop) follow(h *holding, a Action, now time.Time) (waits bool, err error) {
	s := &h.run.State
	if !a.Begun {
		return false, l.write(h, h.run.FollowingOf(&s.Line, s.Cur.Wait, l.now()))
	}
	again := func() {
		if h.due = now.Add(l.pace.read); now.Before(a.Until) && a.Until.Before(h.due) {
			h.due = a.Until
		}
	}
	load, with := l.texts(h), h.with
	if with == "" {
		with = "{}"
		if x, _ := h.run.Flow.steps[s.Cur.Step]["with"].(flow.M); len(x) > 0 {
			if with, err = load(s.Cur.Entry, partGiven); err != nil {
				return false, err
			}
		}
		if len(with) <= Long {
			h.with = with
		}
	}
	select {
	case l.looks <- struct{}{}:
	default:
		// The run waits for no place among the reads: a stop, a pause and its
		// limit are seen all the same.
		again()
		return true, nil
	}
	var text string
	var lost error
	o, more := func() (Outcome, bool) {
		defer func() { <-l.looks }()
		most := l.pace.one
		if now.Before(a.Until) {
			most = min(most, a.Until.Sub(now))
		}
		ctx, cancel := Within(h.turn.in(l.calls), most)
		defer cancel()
		return l.Services.Look(ctx, h.calling(a), with, func(path string) (json.RawMessage, error) {
			if is, ok := h.answered[path]; ok {
				return is, nil
			}
			if text == "" {
				if text, lost = load(s.Answers[s.Cur.Step], partAnswer); lost != nil {
					return nil, lost
				}
			}
			var names []string
			if path != "" {
				names = strings.Split(path, ".")
			}
			is := pick(text, names)
			if len(is) > Long {
				is = nil // nothing waits for a value that long
			}
			if h.answered == nil {
				h.answered = map[string]json.RawMessage{}
			}
			h.answered[path] = is
			return is, nil
		})
	}()
	if lost != nil {
		return false, lost
	}
	if more || o.Kind == NoAnswer || o.Kind == Silent || o.Kind == Held {
		if l.stopped.Err() != nil {
			return true, nil
		}
		if now = l.now(); now.Before(a.Until) {
			again()
			return true, nil
		}
		// Late: what this read brought is the last there is.
		o = Outcome{Kind: NoAnswer, Answer: o.Answer}
	}
	entries, err := h.run.FollowedOf(&s.Line, o, load)
	if err != nil {
		return false, err
	}
	return false, l.write(h, entries...)
}

// MostFollow is the longest the end of an action is waited for, and how long
// where its command doesn't say.
const MostFollow = time.Hour
