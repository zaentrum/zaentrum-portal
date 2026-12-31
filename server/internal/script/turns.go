package script

import (
	"context"
	"slices"
	"sync"
)

// turns gives the one place of the scripts. The runs take turns: whoever had it
// comes after all the others that wait, however many scripts of its own wait, and
// those keep their order. A code that is only read goes before the runs, but not
// twice in a row before one that waits.
type turns struct {
	mu    sync.Mutex
	taken bool
	// readings and runs are who waits.
	readings []*waiter
	runs     []*queue
	// now is the run that has the place, with what waits of it, nil for a reading.
	now *queue
	// read says that a reading had it last.
	read bool
}

// queue is what waits of one run.
type queue struct {
	run   string
	waits []*waiter
}

type waiter struct{ ready chan struct{} }

// take waits for the place. run says whose turn it is, "" for one that is by
// itself; reading is of a code that is only read. leave gives the place back.
func (t *turns) take(ctx context.Context, run string, reading bool) (leave func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w := &waiter{make(chan struct{})}
	t.mu.Lock()
	switch {
	case reading:
		t.readings = append(t.readings, w)
	default:
		q := t.queueOf(run)
		q.waits = append(q.waits, w)
	}
	if !t.taken {
		t.next()
	}
	t.mu.Unlock()
	select {
	case <-w.ready:
		return t.leave, nil
	case <-ctx.Done():
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	select {
	case <-w.ready: // it got it at the same time
		t.over()
	default:
		t.drop(w)
	}
	return nil, ctx.Err()
}

// queueOf is where a script of the run waits.
func (t *turns) queueOf(run string) *queue {
	if run != "" {
		if t.now != nil && t.now.run == run {
			return t.now // it comes after the others once this one is over
		}
		for _, q := range t.runs {
			if q.run == run {
				return q
			}
		}
	}
	q := &queue{run: run}
	t.runs = append(t.runs, q)
	return q
}

func (t *turns) leave() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.over()
}

func (t *turns) over() {
	if t.now != nil && len(t.now.waits) > 0 {
		t.runs = append(t.runs, t.now)
	}
	t.now = nil
	t.next()
}

// next gives the place to whoever's turn it is.
func (t *turns) next() {
	var w *waiter
	switch {
	case len(t.readings) > 0 && (!t.read || len(t.runs) == 0):
		w, t.readings, t.read = t.readings[0], t.readings[1:], true
	case len(t.runs) > 0:
		t.now, t.runs, t.read = t.runs[0], t.runs[1:], false
		w, t.now.waits = t.now.waits[0], t.now.waits[1:]
	default:
		t.taken = false
		return
	}
	t.taken = true
	close(w.ready)
}

// drop forgets one that waits no more.
func (t *turns) drop(w *waiter) {
	is := func(x *waiter) bool { return x == w }
	t.readings = slices.DeleteFunc(t.readings, is)
	if t.now != nil {
		t.now.waits = slices.DeleteFunc(t.now.waits, is)
	}
	t.runs = slices.DeleteFunc(t.runs, func(q *queue) bool {
		q.waits = slices.DeleteFunc(q.waits, is)
		return len(q.waits) == 0
	})
}
