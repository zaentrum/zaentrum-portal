package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What goes on beside the one goroutine that has a run. That one alone reads and
// changes the run's state, and writes (work.go). Beside it are calls, reads and
// the waiting for the turn of what is long: each is of one line, a line has one
// at a time, and what comes of it goes back as something to do.

const (
	mostCalls    = 20 // under way in one run, a call with its plan as one
	mostAllCalls = 40 // and in the process
)

// lane is what a line of a run has beside the log.
type lane struct {
	turn *turn
	// keeps: it has just got its turn, and is asked with it.
	keeps bool
	// loaded is how much it loaded for the one step it is asked about.
	loaded int64
	job    bool // something of it is under way

	slot  bool  // it has one of the calls there may be
	gives bool  // and gives it back once what is staged is written
	want  *want // it waits for one

	// again is when its next call or read is, of one that was held back or that
	// waits for the end of an action.
	again time.Time
	// While the end of an action is waited for: the step's inputs, where they are
	// short, and the values of the call's answer its command's wait names. What is
	// long isn't kept between two reads.
	with     string
	answered map[string]json.RawMessage

	// While a fact is waited for: what the step of the path waitFor waits for,
	// the number the facts were read to for it, and the one that meets it, of
	// the path hitFor.
	wait    factWait
	waitFor string
	seen    int64
	hit     *store.StoredFact
	hitFor  string

	// inner is how the inner run ended that is waited for.
	inner *innerEnd
}

// mostWith is how long the inputs are that are kept between two reads.
const mostWith = 16 << 10

func (l *Loop) lane(h *holding, key string) *lane {
	if h.lanes[key] == nil {
		h.lanes[key] = &lane{turn: newTurn(l.long)}
	}
	return h.lanes[key]
}

// short gives a line's turn at what is long back: it holds nothing long now.
func (l *Loop) short(ln *lane) {
	ln.turn.done()
	ln.turn, ln.keeps = newTurn(l.long), false
}

// ─── what comes back ─────────────────────────────────────────────────────────

// came is what came back: of what was under way in a line, or, with want, that
// it may call.
type came struct {
	key  string
	want *want
	on   context.Context // where that has ended, nothing came
	do   func() error
	err  error
}

// mail is where that waits for the run's goroutine.
type mail struct {
	mu    sync.Mutex
	all   []came
	there chan struct{}
}

func (m *mail) post(c came) {
	m.mu.Lock()
	m.all = append(m.all, c)
	m.mu.Unlock()
	m.poke()
}

// poke has the run's goroutine look again.
func (m *mail) poke() {
	select {
	case m.there <- struct{}{}:
	default:
	}
}

// next takes the first of it. An error with that one leaves the others where
// they are, and the end of the work waits for them there.
func (m *mail) next() (c came, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.all) == 0 {
		return came{}, false
	}
	c, m.all = m.all[0], m.all[1:]
	return c, true
}

func (m *mail) take() []came {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.all
	m.all = nil
	return all
}

// beside does something of a line beside the run's goroutine, which then does
// what that answers, unless on ended before.
func (l *Loop) beside(h *holding, key string, ln *lane, on context.Context, job func() (func() error, error)) {
	ln.job = true
	h.under++
	go func() {
		c := came{key: key, on: on}
		defer func() {
			if fault := recover(); fault != nil {
				c.do, c.err = nil, ownFault{fmt.Errorf("a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))}
			}
			h.mail.post(c)
		}()
		c.do, c.err = job()
	}()
}

// idle waits until something came back, for until where it is set, and for the
// end of the process where that has not come yet. until is by the database's
// clock, which is looked at again and again: it may be set.
func (l *Loop) idle(h *holding, until time.Time) {
	if l.waits != nil {
		l.waits(h)
	}
	stopped := l.stopped.Done()
	if l.stopped.Err() != nil {
		stopped = nil
	}
	for {
		var late <-chan time.Time
		if !until.IsZero() {
			left := until.Sub(l.now())
			if left <= 0 {
				return
			}
			late = time.After(min(left, l.pace.look))
		}
		select {
		case <-h.mail.there:
			return
		case <-stopped:
			return
		case <-late:
		}
	}
}

// leave ends the work on a run: whatever is under way is waited for, and what
// comes of it is dropped. A call that nobody wrote the end of is sent again with
// its key by whoever takes the run up. A line of which nothing is under way
// holds nothing while the others are waited for: a call of one of them may be
// waiting for just that turn.
func (l *Loop) leave(h *holding) {
	for {
		for _, c := range h.mail.take() {
			if c.want != nil {
				l.slots.give(h)
				continue
			}
			h.under--
			h.lanes[c.key].job = false
		}
		l.halt(h)
		if h.under == 0 {
			break
		}
		if l.waits != nil {
			l.waits(h)
		}
		<-h.mail.there
	}
	// No line waits for a call any more. What one was given just before is here.
	for range h.mail.take() {
		l.slots.give(h)
	}
	h.staged, h.size, h.thens = nil, 0, nil
}

// ─── the turn of a line ──────────────────────────────────────────────────────

// errTurn says that a line needs its turn at what is long, which another has.
// The run's goroutine never waits for it: whoever has it may be a line of its
// own.
var errTurn = errors.New("another has the turn")

// waitTurn waits for a line's turn beside the run's goroutine; then is what it
// is for, or nothing where the line is to be asked again. A stop doesn't end it
// where it is for the answer of a call.
func (l *Loop) waitTurn(h *holding, key string, ln *lane, then func() error) {
	on := h.light
	if h.calls(key) {
		on = h.ctx
	}
	ctx := ln.turn.in(on)
	l.beside(h, key, ln, on, func() (func() error, error) {
		if err := TakeTurn(ctx); err != nil {
			return nil, away{err}
		}
		return func() error {
			ln.keeps = true
			if then == nil {
				return nil
			}
			return then()
		}, nil
	})
}

// texts loads a run's texts for one step of a line, in the line's turn once they
// are long together. What is staged is not at the database yet.
func (l *Loop) texts(h *holding, ln *lane) Load {
	ln.loaded = 0
	return func(entry int, part string) (string, error) {
		if len(h.staged) > 0 && entry >= h.staged[0].Number {
			text := h.staged[entry-h.staged[0].Number].Texts[part]
			if ln.loaded += int64(len(text)); ln.loaded > Long && !ln.turn.try() {
				return "", errTurn
			}
			return text, nil
		}
		return l.text(h.ID, entry, part, &ln.loaded, func() error {
			if !ln.turn.try() {
				return errTurn
			}
			return nil
		})
	}
}

// textsBeside loads them beside the run's goroutine, and waits for the turn.
func (l *Loop) textsBeside(run string, ctx context.Context) Load {
	var loaded int64
	return func(entry int, part string) (string, error) {
		return l.text(run, entry, part, &loaded, func() error {
			if err := TakeTurn(ctx); err != nil {
				return away{err}
			}
			return nil
		})
	}
}

// text loads one, after others of loaded bytes in all, and asks for the turn where
// it makes them long.
func (l *Loop) text(run string, entry int, part string, loaded *int64, long func() error) (text string, err error) {
	defer func() { *loaded += int64(len(text)) }()
	all := false
	if err = l.db(func(ctx context.Context) (err error) {
		text, all, err = l.Store.RunTextUpTo(ctx, run, entry, part, Long-*loaded)
		return err
	}); err != nil || all {
		return text, err
	}
	if err := long(); err != nil {
		return "", err
	}
	err = l.db(func(ctx context.Context) (err error) {
		text, err = l.Store.RunText(ctx, run, entry, part)
		return err
	})
	return text, err
}

// values reads what the items of a frame gave, for the line that is asked.
func (l *Loop) values(h *holding) func([]int, int64, func(int, string)) error {
	return func(entries []int, size int64, fn func(int, string)) error {
		if h.asked.loaded += size; h.asked.loaded > Long && !h.asked.turn.try() {
			return errTurn
		}
		if len(h.staged) > 0 {
			first := h.staged[0].Number
			entries = slices.DeleteFunc(slices.Clone(entries), func(entry int) bool {
				if entry >= first {
					fn(entry, h.staged[entry-first].Texts[partValue])
				}
				return entry >= first
			})
		}
		return l.db(func(ctx context.Context) error { return l.Store.RunPart(ctx, h.ID, entries, partValue, fn) })
	}
}

// ─── the calls there may be ──────────────────────────────────────────────────

// slots are the calls that may be under way in the process, in the order they
// were asked for.
type slots struct {
	mu    sync.Mutex
	all   int
	of    map[*holding]int
	waits []*want
}

// want is a line that waits for one.
type want struct {
	h   *holding
	key string
}

// try gives a run one where there is one now. Nobody waits then who could have
// it: whoever waits gets the next one that is given back.
func (s *slots) try(h *holding) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.takes(h)
}

func (s *slots) takes(h *holding) bool {
	if s.all >= mostAllCalls || s.of[h] >= mostCalls {
		return false
	}
	s.all++
	s.of[h]++
	return true
}

// wait has a line wait for one: it comes with the run's mail.
func (s *slots) wait(h *holding, key string) *want {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := &want{h, key}
	s.waits = append(s.waits, w)
	s.next()
	return w
}

// give gives one back, to whoever waits longest and may have it.
func (s *slots) give(h *holding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all--
	if s.of[h]--; s.of[h] == 0 {
		delete(s.of, h)
	}
	s.next()
}

func (s *slots) next() {
	s.waits = slices.DeleteFunc(s.waits, func(w *want) bool {
		if !s.takes(w.h) {
			return false
		}
		w.h.mail.post(came{key: w.key, want: w})
		return true
	})
}

// drop has a line wait no more. One it was given meanwhile is in the mail, and
// given back from there.
func (s *slots) drop(w *want) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waits = slices.DeleteFunc(s.waits, func(x *want) bool { return x == w })
}
