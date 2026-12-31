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

// The work on one run, until it waits, ends or fails. One goroutine has it: it
// asks each of the run's lines what comes next, and writes that before it is
// done. Calls and reads go on beside it (lanes.go), one of a line, and it writes
// what came of them. So the log has one order. A write that failed, or that
// nobody knows the end of, ends the work, once what is under way is over: the run
// is taken up again from its log.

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
		if h.nudged {
			// What it waits for came after its last look.
			h.nudged = false
			l.hand(h)
		}
		l.mu.Unlock()
		// It may wait for a place, or have given its own back.
		l.Wake()
		return
	}
	l.mu.Lock()
	delete(l.runs, h)
	l.mu.Unlock()
	switch {
	case err == nil, errors.Is(err, store.ErrHoldLost):
	case errors.Is(err, store.ErrAnswered), errors.Is(err, store.ErrInnerEnded):
		// An answer, or the end of an inner run, came as its step was to end
		// otherwise, as late: the run is taken up again, and its log gets that
		// first.
		l.letGo([]store.HeldRun{h.HeldRun}, false)
	default:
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
		h.run.Values, h.fresh = l.values(h), true
	}
	ctx, cancel := context.WithCancel(l.calls)
	h.ctx = ctx
	h.light, h.cut = context.WithCancel(l.stopped)
	defer func() {
		cancel()
		h.cut()
		l.leave(h)
		h.asks.Store(false)
	}()
	s := &h.run.State
	for {
		// What came back is written first, and nothing long of it is held then.
		for more := true; more; {
			var c came
			if c, more = h.mail.next(); more {
				if err := l.takes(h, c); err != nil {
					return false, err
				}
			}
			if !more || h.full() {
				if _, err := l.flush(h); err != nil {
					return false, err
				}
				l.quiet(h, false)
			}
		}
		switch stopped := l.stopped.Err() != nil; {
		case s.Ended != "":
			return false, nil
		case stopped && h.under == 0:
			return true, nil
		case stopped:
			l.halt(h)
			l.idle(h, time.Time{})
			continue
		case h.under > 0 && !h.free() && (h.under == h.sent() || !h.heeds.Load()):
			// No line is asked now, and a word about the run changes nothing for
			// calls. One that got its turn to be asked with it may have nothing to do
			// any more, as another failed meanwhile, and what is under way may wait
			// for that turn.
			l.quiet(h, true)
			l.idle(h, time.Time{})
			continue
		}
		// Before each step and each call: may it go on?
		if err := l.point("look"); err != nil {
			return false, sorted(err)
		}
		h.heeds.Store(false)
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
		if word.Over != "" || word.Paused {
			h.cut()
		}
		switch {
		case (word.Over != "" || word.Paused) && h.sent() > 0:
			// Nothing begins, and what came of a call is written first.
			l.halt(h)
			l.idle(h, time.Time{})
			continue
		case word.Over != "":
			// What was answered before is in the log before the end.
			said, err := l.unwritten(h, word)
			if err != nil {
				return false, err
			}
			return false, l.write(h, append(said, End("stopped", word.Over, word.By))...)
		case word.Paused && !s.Paused:
			return true, l.write(h, Paused())
		case word.Paused:
			return true, nil
		case s.Paused:
			if err := l.write(h, Resumed()); err != nil {
				return false, err
			}
			for _, ln := range h.lanes {
				ln.again = time.Time{}
			}
			continue
		}
		if h.light.Err() != nil {
			// It goes on after all, before its calls were over.
			h.light, h.cut = context.WithCancel(l.stopped)
		}
		// An answer is written before the run is asked what comes next.
		if said, err := l.unwritten(h, word); err != nil {
			return false, err
		} else if len(said) > 0 {
			if err := l.write(h, said...); err != nil {
				return false, err
			}
			continue
		}
		if err := l.inners(h, word); err != nil {
			return false, err
		}
		h.asks.Store(false)
		h.next = time.Time{}
		if err := l.facts(h); err != nil {
			return false, err
		}
		if h.broke {
			continue // what was said is looked at first
		}
		for _, key := range s.keys() {
			if h.full() {
				break // the others in the next round
			}
			if ln := l.lane(h, key); !ln.job && s.line(key) != nil && s.Ended == "" {
				if err := l.ask(h, key, ln, now); err != nil {
					return false, err
				}
			}
		}
		wrote, err := l.flush(h)
		if err != nil {
			return false, err
		}
		l.quiet(h, true)
		switch wants := h.wants(); {
		case wrote:
			continue
		case s.Ended != "":
			return false, nil
		case h.under == 0 && !wants:
			h.due = h.next
			return true, nil
		case h.asks.Load():
			if got, err := l.place(h); err != nil {
				return false, err
			} else if got {
				continue
			}
			h.until(now.Add(l.pace.look))
		}
		l.idle(h, h.next)
	}
}

func (l *Loop) open(id string) (r *Run, err error) {
	err = l.db(func(ctx context.Context) (err error) {
		r, err = Open(ctx, l.Store, id, l.Zone)
		return err
	})
	return r, err
}

// quiet has the lines of which nothing is under way hold nothing long; those that
// just got their turn for it keep that until they were asked, unless all is set,
// as it is before each wait: nothing is held through one but by what is under way.
func (l *Loop) quiet(h *holding, all bool) {
	for _, ln := range h.lanes {
		if !ln.job && (all || !ln.keeps) {
			l.short(ln)
		}
	}
}

// halt has the lines of which nothing is under way hold nothing at all, and wait
// for no call: nothing begins now.
func (l *Loop) halt(h *holding) {
	for _, ln := range h.lanes {
		if ln.job {
			continue
		}
		if l.noCall(ln); ln.slot {
			ln.slot, ln.gives = false, false
			l.slots.give(h)
		}
	}
	l.quiet(h, true)
}

// free says that a line may have something to do now, though calls and reads of
// others are under way.
func (h *holding) free() bool {
	s := &h.run.State
	for _, key := range s.keys() {
		if ln := h.lanes[key]; ln != nil && ln.job {
			continue
		}
		if li := s.line(key); li.Cur == nil || li.Cur.Frame == nil || h.run.busy(li) {
			return true
		}
	}
	return false
}

// calls says that a line made a call of which nothing is written yet.
func (h *holding) calls(key string) bool {
	li := h.run.State.line(key)
	return li != nil && li.Cur != nil && li.Cur.Flying
}

// sent is how many calls are under way, or wait for the turn to be written.
func (h *holding) sent() (n int) {
	for key, ln := range h.lanes {
		if ln.job && h.calls(key) {
			n++
		}
	}
	return n
}

// wants says that a line waits for a call to be over, before its own.
func (h *holding) wants() bool {
	for _, ln := range h.lanes {
		if ln.want != nil {
			return true
		}
	}
	return false
}

// until has the run looked at by then.
func (h *holding) until(at time.Time) {
	if !at.IsZero() && (h.next.IsZero() || at.Before(h.next)) {
		h.next = at
	}
}

// ─── writing ─────────────────────────────────────────────────────────────────

// full says that what is staged is written before anything more is: its texts are
// long together.
func (h *holding) full() bool { return h.size > Long }

// stage takes entries as the log will have them. They are written together with
// the others of this round (flush), until that is full, and nothing is done for
// them before.
func (l *Loop) stage(h *holding, now time.Time, entries ...Entry) error {
	if len(entries) == 0 {
		return nil
	}
	if now.Before(h.run.State.At) {
		now = h.run.State.At
	}
	stored, _, err := h.run.add(entries, now)
	h.staged = append(h.staged, stored...)
	for _, e := range entries {
		h.size += e.Size
	}
	return own(err)
}

// flush writes what is staged, and begins what was only to begin after that.
// After an error the run is not gone on with.
func (l *Loop) flush(h *holding) (wrote bool, err error) {
	if entries := h.staged; len(entries) > 0 {
		h.staged, h.size = nil, 0
		if err := l.point("write"); err != nil {
			return false, err
		}
		if err := l.db(func(ctx context.Context) error {
			return l.Store.WriteRun(ctx, h.HeldRun, func(_ time.Time, last int) ([]store.RunEntry, store.RunRow, error) {
				if first := entries[0].Number; last != first-1 {
					return nil, store.RunRow{}, own(fmt.Errorf("run %s: its log ends at %d and not at %d", h.ID, last, first-1))
				}
				return entries, h.run.row(), nil
			})
		}); err != nil {
			return false, err
		}
		if err := sorted(l.point("written")); err != nil {
			return false, err
		}
		if s := &h.run.State; s.Ended != "" {
			ended(h.ID, h.Automation, s.Ended, s.Reason)
			l.told(h)
		}
		wrote = true
	}
	for key, ln := range h.lanes {
		if ln.gives {
			ln.gives, ln.slot = false, false
			l.slots.give(h)
		}
		if h.run.State.line(key) == nil {
			l.short(ln)
			delete(h.lanes, key)
		}
	}
	thens := h.thens
	h.thens = nil
	for _, then := range thens {
		then()
	}
	return wrote, nil
}

// write writes entries by themselves, where nothing is under way.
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
		l.told(h)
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
		// What was answered and is in no log goes before the end.
		said, err := l.unwritten(h, store.RunWord{Answered: true})
		if err != nil {
			return err
		}
		return l.write(h, append(said, End("failed", runnerStopped, ""))...)
	}
	err := l.db(func(ctx context.Context) error {
		return l.Store.WriteRun(ctx, h.HeldRun, func(now time.Time, last int) ([]store.RunEntry, store.RunRow, error) {
			e := End("failed", runnerStopped, "")
			e.Number, e.At = last+1, clock(now)
			return []store.RunEntry{e.stored()}, store.RunRow{State: "failed", Reason: runnerStopped, Begun: true, EndedAt: at(now), Inner: true}, nil
		})
	})
	if err == nil {
		ended(h.ID, h.Automation, "failed", runnerStopped)
	}
	return err
}

// place asks for the run's place itself, while a read is under way in it: the
// loop leaves a run alone that is worked on. What it is given for one that has
// not begun is handed on.
func (l *Loop) place(h *holding) (got bool, err error) {
	for l.stopped.Err() == nil {
		var run store.HeldRun
		var entry store.RunEntry
		var ok bool
		err := l.point("place")
		if err == nil {
			err = l.db(func(ctx context.Context) (err error) {
				run, entry, ok, err = l.Store.TakePlace(ctx, l.by, []store.HeldRun{h.HeldRun})
				return err
			})
		}
		if err == nil && ok {
			err = l.point("placed")
		}
		if err != nil || !ok {
			return false, sorted(err)
		}
		if run.ID == h.ID {
			return true, own(h.run.take(entry))
		}
		l.take(run)
	}
	return false, nil
}

// ─── a line ──────────────────────────────────────────────────────────────────

// ask has a line do what comes next in it: entries are staged, and a call or a
// read begins beside the run's goroutine once they are written.
func (l *Loop) ask(h *holding, key string, ln *lane, now time.Time) error {
	r, s := h.run, &h.run.State
	h.asked = ln
	if li := s.line(key); ln.want != nil && !r.stops(li) && r.Ending() == "" && (li.Cur == nil || li.Cur.Late.IsZero() || now.Before(li.Cur.Late)) {
		if li.Cur != nil {
			h.until(li.Cur.Late)
		}
		return nil // it waits for a call to be over
	}
	for {
		a, err := r.NextOf(key, now, l.texts(h, ln))
		if errors.Is(err, errTurn) {
			l.waitTurn(h, key, ln, nil)
			return nil
		}
		if err != nil {
			return err
		}
		if a.Do != Follow {
			ln.with, ln.answered = "", nil
		}
		if a.Do != Call && a.Do != Again {
			l.noCall(ln)
		}
		switch a.Do {
		case Write:
			// An end comes only where no call is under way; a plan and a read that
			// are end with it.
			if err := l.stage(h, now, a.Entries...); err != nil {
				return err
			}
			// An end needs no look before it, and what a frame begins at once
			// begins together, as far as one write takes it.
			li := s.line(key)
			if s.Ended != "" || li == nil || h.full() || !li.over() && (li.Cur == nil || li.Cur.Frame == nil || !r.more(li)) {
				return nil
			}
		case AskPlace:
			h.asks.Store(true)
			h.until(a.Until)
			return nil
		case Wait:
			h.until(a.Until)
			return nil
		case Await:
			return l.await(h, key, ln, a, now)
		case Person:
			return l.person(h, key, ln, a, now)
		case Call, Again:
			if now.Before(ln.again) {
				h.until(ln.again)
				return nil
			}
			if !ln.slot && !l.slots.try(h) {
				h.until(a.Late)
				if ln.want == nil {
					ln.want = l.slots.wait(h, key)
				}
				return nil
			}
			ln.slot = true
			if a.Do == Call {
				l.prepare(h, key, ln, a)
				return nil
			}
			if err := l.stage(h, now, a.Entries...); err != nil {
				return err
			}
			h.thens = append(h.thens, func() { l.send(h, key, ln, a, a.Request) })
			return nil
		case Script:
			l.script(h, key, ln)
			return nil
		case Enter:
			l.enter(h, key, ln, a)
			return nil
		case Inner:
			return l.insideOf(h, key, ln, a, now)
		case Follow:
			return l.follow(h, key, ln, a, now)
		default:
			return nil
		}
	}
}

// over says that an item or a branch has come to its end, which is not written.
func (l *Line) over() bool { return l.Frame != "" && l.Cur == nil && l.Next == "" }

// noCall has a line that makes no call now have none, nor wait for one.
func (l *Loop) noCall(ln *lane) {
	if ln.want != nil {
		l.slots.drop(ln.want)
		ln.want = nil
	}
	ln.gives = ln.slot
}

// takes does what came back is for. What a stop, a pause or the run's own end came
// before is dropped: it is no error, and nothing of it is written.
func (l *Loop) takes(h *holding, c came) error {
	ln := h.lanes[c.key]
	if c.want != nil {
		if ln == nil || ln.want != c.want {
			l.slots.give(h)
			return nil
		}
		ln.want, ln.slot = nil, true
		return nil
	}
	h.under--
	ln.job = false
	switch {
	case c.on.Err() != nil, h.run.State.Ended != "":
		return nil
	case c.err != nil:
		return c.err
	}
	h.asked = ln
	return c.do()
}

// ends writes the end of an item or a branch together with its last step's, where
// one write takes both.
func (l *Loop) ends(h *holding, key string, ln *lane, now time.Time) error {
	if li := h.run.State.line(key); li == nil || !li.over() || h.full() {
		return nil
	}
	return l.ask(h, key, ln, now)
}

// ─── calling ─────────────────────────────────────────────────────────────────

func (h *holding) calling(a Action) Calling {
	c := h.newCall(a)
	if a.From != nil {
		// The same call as before, by the names it had: the key is of them.
		c.Run, c.Step, c.Call, c.Again = a.From.Run, a.From.Path, a.From.Call, h.ID
	}
	return c
}

func (h *holding) newCall(a Action) Calling {
	return Calling{Automation: h.run.Automation, Version: h.run.Version, Approval: h.run.Approval, Run: h.ID, Step: a.Path, Call: a.Number, Hold: h.Hold, Command: a.Command,
		Script: a.Wants != "", Seen: a.Seen, Stale: a.Stale}
}

// within is the time a plan or a call has: to the end of the step's limit, and
// for as long as ctx lasts. For a call that is the process. A plan and a read
// change nothing, and end with the work on the run, a stop and a pause.
func (l *Loop) within(ctx context.Context, late time.Time) (context.Context, context.CancelFunc) {
	if late.IsZero() {
		return context.WithCancel(ctx)
	}
	return Within(ctx, late.Sub(l.now()))
}

// prepare makes a new call ready beside the run's goroutine.
func (l *Loop) prepare(h *holding, key string, ln *lane, a Action) {
	c, on := h.calling(a), ln.turn.in(h.light)
	l.beside(h, key, ln, on, func() (func() error, error) {
		ctx, cancel := l.within(on, a.Late)
		defer cancel()
		asked := l.now()
		var p Prepared
		var o Outcome
		var wait time.Duration
		ok := true
		switch {
		case a.Wants == wantsPlan:
			// What came of it is all there is: nothing is sent after it.
			o, ok = l.Services.Plan(ctx, c, a.With), false
		case a.UntilDone:
			// One that can't be waited for is not called.
			wait, o, ok = l.Services.Limit(ctx, c)
		}
		if ok {
			p, o, ok = l.Services.Prepare(ctx, c, a.With)
		}
		if err := l.point("prepared"); err != nil {
			return nil, sorted(err)
		}
		if !ok {
			o.Plan, o.Sent = true, asked
			return func() error { return l.came(h, key, ln, o) }, nil
		}
		return func() error { return l.prepared(h, key, ln, a, &p, wait) }, nil
	})
}

// prepared writes a call that is ready, and has it sent then. Where nothing may
// begin any more it is dropped, and the line asked again what it does.
func (l *Loop) prepared(h *holding, key string, ln *lane, a Action, p *Prepared, wait time.Duration) error {
	li := h.run.State.line(key)
	if h.run.stops(li) || h.run.Ending() != "" {
		l.noCall(ln)
		return nil
	}
	e, fits := h.run.ReadyOf(li, p.Key, p.Plan, p.Request)
	if fits {
		e.Nothing = p.Nothing
		if a.UntilDone {
			e.Wait = wait.String()
		}
	}
	now := l.now()
	if err := l.stage(h, now, e); err != nil {
		return err
	}
	if !fits {
		l.noCall(ln)
		return l.ends(h, key, ln, now)
	}
	request, long := p.Request, len(p.Request) > Long || len(a.With) > Long
	p.Plan, a.With, a.Seen = "", "", ""
	h.thens = append(h.thens, func() {
		if !long {
			// A long plan is written, and nobody waits for this one's call.
			l.short(ln)
		}
		l.send(h, key, ln, a, request)
	})
	return nil
}

// send sends a request that is in the log, beside the run's goroutine.
func (l *Loop) send(h *holding, key string, ln *lane, a Action, request string) {
	c, on := h.calling(a), ln.turn.in(l.calls)
	// Whatever comes of it counts, also where the process's end cut it.
	l.beside(h, key, ln, context.Background(), func() (func() error, error) {
		if err := l.point("send"); err != nil {
			return nil, sorted(err)
		}
		ctx, cancel := l.within(on, a.Late)
		defer cancel()
		o := l.Services.Send(ctx, c, request)
		if err := l.point("sent"); err != nil {
			return nil, sorted(err)
		}
		return func() error { return l.came(h, key, ln, o) }, nil
	})
}

// came writes what came of a plan or a call.
func (l *Loop) came(h *holding, key string, ln *lane, o Outcome) error {
	now := l.now()
	entries, err := h.run.CameOf(h.run.State.line(key), o, now, l.texts(h, ln))
	if errors.Is(err, errTurn) {
		l.waitTurn(h, key, ln, func() error { return l.came(h, key, ln, o) })
		return nil
	}
	if err != nil {
		return err
	}
	if err := l.stage(h, now, entries...); err != nil {
		return err
	}
	l.noCall(ln)
	if o.Kind == Held {
		// What holds it is looked at again, and not at once: it may be over by
		// now, and be there again.
		ln.again = now.Add(l.pace.read)
	}
	return l.ends(h, key, ln, now)
}

// follow waits for the end of what the step's call began: a read every few
// seconds, for which the run keeps no place.
func (l *Loop) follow(h *holding, key string, ln *lane, a Action, now time.Time) error {
	li := h.run.State.line(key)
	if !a.Begun {
		now = l.now()
		return l.stage(h, now, h.run.FollowingOf(li, li.Cur.Wait, now))
	}
	if now.Before(ln.again) {
		h.until(ln.again)
		return nil
	}
	again := func(now time.Time) {
		if ln.again = now.Add(l.pace.read); now.Before(a.Until) && a.Until.Before(ln.again) {
			ln.again = a.Until
		}
	}
	select {
	case l.looks <- struct{}{}:
	default:
		// The run waits for no place among the reads: a stop, a pause and its
		// limit are seen all the same.
		again(now)
		h.until(ln.again)
		return nil
	}
	c, on, entry, answer := h.calling(a), ln.turn.in(h.light), li.Cur.Entry, li.Answers[li.Cur.Step]
	given, _ := h.run.Flow.steps[li.Cur.Step]["with"].(flow.M)
	l.beside(h, key, ln, on, func() (func() error, error) {
		defer func() { <-l.looks }()
		return l.look(on, h, key, ln, a, c, now, len(given) > 0, entry, answer, again)
	})
	return nil
}

// look makes one read of that wait, beside the run's goroutine. given says that
// the step has inputs, which are the texts of entry; answer is the entry of what
// the call answered.
func (l *Loop) look(on context.Context, h *holding, key string, ln *lane, a Action, c Calling, now time.Time, given bool, entry, answer int,
	again func(time.Time)) (func() error, error) {
	most := l.pace.one
	if now.Before(a.Until) {
		most = min(most, a.Until.Sub(now))
	}
	load, with := l.textsBeside(h.ID, on), ln.with
	if with == "" {
		with = "{}"
		if given {
			var err error
			if with, err = load(entry, partGiven); err != nil {
				return nil, err
			}
		}
		if len(with) <= mostWith {
			ln.with = with
		}
	}
	ctx, cancel := Within(on, most)
	defer cancel()
	var text string
	var lost error
	o, more := l.Services.Look(ctx, c, with, func(path string) (json.RawMessage, error) {
		if is, ok := ln.answered[path]; ok {
			return is, nil
		}
		if text == "" {
			if text, lost = load(answer, partAnswer); lost != nil {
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
		if ln.answered == nil {
			ln.answered = map[string]json.RawMessage{}
		}
		ln.answered[path] = is
		return is, nil
	})
	if lost != nil {
		return nil, lost
	}
	return func() error {
		if more || o.Kind == NoAnswer || o.Kind == Silent || o.Kind == Held {
			now := l.now()
			if now.Before(a.Until) {
				again(now)
				return nil
			}
			// Late: what this read brought is the last there is.
			o = Outcome{Kind: NoAnswer, Answer: o.Answer}
		}
		return l.followed(h, key, ln, o)
	}, nil
}

// followed writes how that wait ended.
func (l *Loop) followed(h *holding, key string, ln *lane, o Outcome) error {
	now := l.now()
	entries, err := h.run.FollowedOf(h.run.State.line(key), o, l.texts(h, ln))
	if errors.Is(err, errTurn) {
		l.waitTurn(h, key, ln, func() error { return l.followed(h, key, ln, o) })
		return nil
	}
	if err != nil {
		return err
	}
	if err := l.stage(h, now, entries...); err != nil {
		return err
	}
	return l.ends(h, key, ln, now)
}

// MostFollow is the longest the end of an action is waited for, and how long
// where its command doesn't say.
const MostFollow = time.Hour
