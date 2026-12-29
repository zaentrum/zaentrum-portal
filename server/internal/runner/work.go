package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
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
	if h.Faults >= mostFaults {
		return false, l.giveUp(h)
	}
	if h.run == nil {
		if h.run, err = l.open(h.ID); err != nil {
			return false, err
		}
	}
	for l.stopped.Err() == nil {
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
		a, err := h.run.Next(now, l.texts(h.run))
		if err != nil {
			return false, err
		}
		if a.Do != Follow {
			h.following, h.with, h.answer, h.lastRead = false, "", "", ""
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

func (l *Loop) texts(r *Run) Load {
	return func(entry int, part string) (text string, err error) {
		err = l.db(func(ctx context.Context) (err error) {
			text, err = l.Store.RunText(ctx, r.ID, entry, part)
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
		l.ended(h.ID, h.run.Automation, s.Ended, s.Reason)
	}
	return nil
}

func (l *Loop) ended(id, automation, state, reason string) {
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
		l.ended(h.ID, "an automation", "failed", runnerStopped)
	}
	return err
}

// ─── calling ─────────────────────────────────────────────────────────────────

func (h *holding) calling(a Action) Calling {
	return Calling{Automation: h.run.Automation, Version: h.run.Version, Approval: h.run.Approval, Run: h.ID, Step: a.Path, Call: a.Number, Hold: h.Hold, Command: a.Command}
}

// until is the time a call has: to the end of the step's limit, and for as long
// as the process lasts.
func (l *Loop) until(late time.Time) (context.Context, context.CancelFunc) {
	if late.IsZero() {
		return context.WithCancel(l.calls)
	}
	return context.WithTimeout(l.calls, late.Sub(l.now()))
}

// call makes a new call: prepared, written, sent, and what came back written.
func (l *Loop) call(h *holding, a Action) (waits bool, err error) {
	ctx, cancel := l.until(a.Late)
	defer cancel()
	c, asked := h.calling(a), l.now()
	var p Prepared
	var o Outcome
	ok := true
	if a.UntilDone {
		// One that can't be waited for is not called.
		_, o, ok = l.Services.Limit(ctx, c)
	}
	if ok {
		p, o, ok = l.Services.Prepare(ctx, c, a.With)
	}
	if err := l.point("prepared"); err != nil {
		return false, sorted(err)
	}
	if !ok {
		o.Plan, o.Sent = true, asked
		return l.came(h, o)
	}
	if l.stopped.Err() != nil {
		return true, nil
	}
	e, fits := h.run.Ready(p.Key, p.Plan, p.Request)
	if err := l.write(h, e); err != nil || !fits {
		return false, err
	}
	return l.send(h, a, p.Request)
}

// send sends a request that is in the log.
func (l *Loop) send(h *holding, a Action, request string) (waits bool, err error) {
	if err := l.point("send"); err != nil {
		return false, sorted(err)
	}
	ctx, cancel := l.until(a.Late)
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
	entries, err := h.run.Came(o, now, l.texts(h.run))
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
	c := h.calling(a)
	if !a.Begun {
		ctx, cancel := l.until(a.Late)
		defer cancel()
		limit, o, ok := l.Services.Limit(ctx, c)
		switch {
		case ok:
		case o.Kind == Never:
			entries, err := h.run.Followed(o, l.texts(h.run))
			if err != nil {
				return false, err
			}
			return false, l.write(h, entries...)
		default:
			limit = MostFollow // it can't be read now, and is read by and by
		}
		return false, l.write(h, h.run.Following(limit, l.now()))
	}
	if !h.following {
		s := &h.run.State
		load := l.texts(h.run)
		h.with = "{}"
		if with, _ := h.run.Flow.steps[s.Cur.Step]["with"].(flow.M); len(with) > 0 {
			if h.with, err = load(s.Cur.Entry, partGiven); err != nil {
				return false, err
			}
		}
		if h.answer, err = load(s.Answers[s.Cur.Step], partAnswer); err != nil {
			return false, err
		}
		h.following = true
	}
	select {
	case l.looks <- struct{}{}:
	case <-l.stopped.Done():
		return true, nil
	}
	o, more := func() (Outcome, bool) {
		defer func() { <-l.looks }()
		end := time.Time{}
		if now.Before(a.Until) {
			end = a.Until
		}
		ctx, cancel := l.until(end)
		defer cancel()
		return l.Services.Look(ctx, c, h.with, h.answer)
	}()
	if o.Answer != "" {
		h.lastRead = o.Answer
	}
	if more || o.Kind == NoAnswer || o.Kind == Silent || o.Kind == Held {
		if l.stopped.Err() != nil {
			return true, nil
		}
		if now = l.now(); now.Before(a.Until) {
			h.due = now.Add(l.pace.read)
			if a.Until.Before(h.due) {
				h.due = a.Until
			}
			return true, nil
		}
		o = Outcome{Kind: NoAnswer, Answer: h.lastRead}
	}
	entries, err := h.run.Followed(o, l.texts(h.run))
	if err != nil {
		return false, err
	}
	return false, l.write(h, entries...)
}

// MostFollow is the longest the end of an action is waited for, and how long
// where its command doesn't say.
const MostFollow = time.Hour
