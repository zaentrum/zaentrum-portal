package runner

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
)

// An answer may be 8 MiB, and is there more than once while it is read, judged
// and written. So one line of one run at a time works with something long: a
// call's answer, a plan's, a read's, or a text of the log. The turn is the
// line's, however many long texts its step needs, and goes along in the context
// its services get.

// Long is what passes this many bytes.
const Long = 256 << 10

// turn is a run's, taken once at most, and then given back.
type turn struct {
	long chan struct{} // the one there is, of all runs
	// known ends the waiting of whoever else asks for the same one: it is had, or
	// over without that.
	known chan struct{}

	mu     sync.Mutex
	mine   bool
	over   bool
	limits map[*limit]bool
}

// limit is a time that doesn't pass while the turn is waited for.
type limit struct {
	timer *time.Timer
	end   time.Time
}

type turnKey struct{}

var errTurnOver = errors.New("the run's turn is over")

func newTurn(long chan struct{}) *turn {
	return &turn{long: long, known: make(chan struct{}), limits: map[*limit]bool{}}
}

func (t *turn) in(ctx context.Context) context.Context {
	return context.WithValue(ctx, turnKey{}, t)
}

// WithTurn is a context as a run's services get it, of one that shares long, a
// channel for one, with others; done gives its turn back.
func WithTurn(ctx context.Context, long chan struct{}) (_ context.Context, done func()) {
	t := newTurn(long)
	return t.in(ctx), t.done
}

func turnOf(ctx context.Context) *turn {
	t, _ := ctx.Value(turnKey{}).(*turn)
	return t
}

// TakeTurn waits until the run may work with something long, or for the end of
// ctx. One that has its turn keeps it, also where another asked for it at the same
// time, and a context of no run asks for none. Nobody waits for it at the
// database's gate.
func TakeTurn(ctx context.Context) error {
	t := turnOf(ctx)
	if t == nil {
		return nil
	}
	if done, err := t.has(); done || err != nil {
		return err
	}
	select {
	case t.long <- struct{}{}:
		return t.got()
	default:
	}
	defer t.wait()()
	select {
	case t.long <- struct{}{}:
		return t.got()
	case <-t.known:
		_, err := t.has()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// try takes the turn where nobody has it, and is false where another has.
func (t *turn) try() bool {
	if done, err := t.has(); done || err != nil {
		return done
	}
	select {
	case t.long <- struct{}{}:
		return t.got() == nil
	default:
		return false
	}
}

func (t *turn) has() (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return false, errTurnOver
	}
	return t.mine, nil
}

// got keeps the turn, unless the run went on meanwhile without whoever asked.
func (t *turn) got() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over || t.mine {
		<-t.long
		if t.over {
			return errTurnOver
		}
		return nil
	}
	t.mine = true
	close(t.known)
	return nil
}

// wait has the limits stand still until the answer is called.
func (t *turn) wait() func() {
	began := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	for l := range t.limits {
		l.timer.Stop()
	}
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		for l := range t.limits {
			l.end = l.end.Add(time.Since(began))
			l.timer.Reset(time.Until(l.end))
		}
	}
}

// done gives the turn back. What was long is dropped by then, and collected before
// the next one works with something long: a text is there several times while it
// is read and written, and left to itself the collector lets that double.
func (t *turn) done() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return
	}
	if t.over = true; t.mine {
		t.mine = false
		runtime.GC()
		<-t.long
	} else {
		close(t.known)
	}
}

// limited says when it ends, as far as is known now.
type limited struct {
	context.Context
	t *turn
	l *limit
}

func (c limited) Deadline() (time.Time, bool) {
	c.t.mu.Lock()
	defer c.t.mu.Unlock()
	return c.l.end, true
}

// Within is a context that ends after d, in which the time the run waits for
// its turn doesn't count: a call ends as it would have with a short answer.
func Within(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	t := turnOf(ctx)
	if t == nil {
		return context.WithTimeout(ctx, d)
	}
	ctx, cancel := context.WithCancel(ctx)
	l := &limit{timer: time.AfterFunc(d, cancel), end: time.Now().Add(d)}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.limits[l] = true
	return limited{ctx, t, l}, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		delete(t.limits, l)
		l.timer.Stop()
		cancel()
	}
}
