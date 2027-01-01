package script

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// waiting has so many wait for the place.
func waiting(t *testing.T, of *turns, n int) {
	t.Helper()
	for began := time.Now(); ; time.Sleep(time.Millisecond) {
		of.mu.Lock()
		is := len(of.readings)
		if of.now != nil {
			is += len(of.now.waits)
		}
		for _, q := range of.runs {
			is += len(q.waits)
		}
		of.mu.Unlock()
		if is == n {
			return
		}
		if time.Since(began) > 10*time.Second {
			t.Fatalf("%d wait, not %d", is, n)
		}
	}
}

// line has them come one after the other while another has the place, and says in
// which order they get it. One whose name begins with "read" is a reading, one
// with "try" is of no run, and any other is of the run its first letter names.
type line struct {
	t     *testing.T
	turns turns
	all   sync.WaitGroup
	n     int
	order []string // whoever has the place writes
}

func (l *line) comes(name string, then ...string) {
	l.t.Helper()
	run, reading := name[:1], strings.HasPrefix(name, "read")
	if reading || strings.HasPrefix(name, "try") {
		run = ""
	}
	l.all.Add(1)
	go func() {
		defer l.all.Done()
		leave, err := l.turns.take(context.Background(), run, reading)
		if err != nil {
			l.t.Error(err)
			return
		}
		l.order = append(l.order, name)
		l.n--
		for _, next := range then {
			l.comes(next)
		}
		leave()
	}()
	l.n++
	waiting(l.t, &l.turns, l.n)
}

func TestTheRunsTakeTurns(t *testing.T) {
	for _, c := range []struct {
		name, has, come, want string
	}{
		{"a run with many scripts", "a", "a1 a2 a3 b1 a4 c1 b2", "b1 c1 a1 b2 a2 a3 a4"},
		{"a try is a run of its own", "a", "a1 a2 try1 try2 b1", "try1 try2 b1 a1 a2"},
		{"a reading goes before the runs", "a", "a1 b1 read1", "read1 b1 a1"},
		{"readings don't starve the runs", "a", "a1 b1 read1 read2 read3 read4", "read1 b1 read2 a1 read3 read4"},
		{"nor after a reading", "read0", "read1 read2 a1 a2", "a1 read1 a2 read2"},
		{"readings alone", "read0", "read1 read2 read3", "read1 read2 read3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := &line{t: t}
			leave, err := l.turns.take(context.Background(), strings.TrimPrefix(c.has, "read0"), c.has == "read0")
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range strings.Fields(c.come) {
				l.comes(name)
			}
			leave()
			l.all.Wait()
			if got := strings.Join(l.order, " "); got != c.want {
				t.Errorf("%s, want %s", got, c.want)
			}
		})
	}
	// A run whose next script comes while it has the place is behind the others too.
	l := &line{t: t}
	leave, _ := l.turns.take(context.Background(), "b", false)
	l.comes("a1", "a2", "a3")
	l.comes("c1")
	l.comes("d1")
	leave()
	l.all.Wait()
	if want := []string{"a1", "c1", "d1", "a2", "a3"}; !slices.Equal(l.order, want) {
		t.Errorf("%q, want %q", l.order, want)
	}
}

// Whoever doesn't wait any more takes no turn, and leaves the others theirs.
func TestWhoWaitsNoMoreTakesNoTurn(t *testing.T) {
	l := &line{t: t}
	leave, err := l.turns.take(context.Background(), "a", false)
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan error)
	ctx, cancel := context.WithCancel(context.Background())
	for _, reading := range []bool{true, false, false} {
		run := map[bool]string{true: "", false: "b"}[reading]
		go func() {
			_, err := l.turns.take(ctx, run, reading)
			gone <- err
		}()
		l.n++
		waiting(t, &l.turns, l.n)
	}
	go func() { _, err := l.turns.take(ctx, "a", false); gone <- err }()
	l.n++
	waiting(t, &l.turns, l.n)
	l.comes("c1")
	cancel()
	for range 4 {
		if err := <-gone; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}
	l.n -= 4
	waiting(t, &l.turns, 1)
	leave()
	l.all.Wait()
	if !slices.Equal(l.order, []string{"c1"}) || l.turns.taken || len(l.turns.runs) != 0 || len(l.turns.readings) != 0 {
		t.Errorf("%q, and the place is taken: %t", l.order, l.turns.taken)
	}
	if _, err := l.turns.take(ctx, "a", false); !errors.Is(err, context.Canceled) || l.turns.taken {
		t.Errorf("one that came too late: %v", err)
	}
}

// Many at once, some of whom go at any moment: one has the place at a time, each
// that stays gets it, and in the end it is free. Whether one of them goes while it
// waits is up to the machine, so one more does: it waits before they come.
func TestTurnsAtRandom(t *testing.T) {
	var turns turns
	var has, got, left atomic.Int64
	var all sync.WaitGroup
	first, err := turns.take(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, goes := context.WithCancel(context.Background())
	gone := make(chan error)
	go func() {
		_, err := turns.take(ctx, "0", false) // the run of some of the others
		gone <- err
	}()
	waiting(t, &turns, 1)
	for i := range 60 {
		all.Add(1)
		go func() {
			defer all.Done()
			r := rand.New(rand.NewPCG(uint64(i), 1))
			for range 60 {
				ctx, cancel := context.WithCancel(context.Background())
				stays := r.IntN(3) > 0
				if !stays {
					after := time.Duration(r.IntN(300)) * time.Microsecond
					go func() { time.Sleep(after); cancel() }()
				}
				leave, err := turns.take(ctx, []string{"", fmt.Sprint(i % 7)}[r.IntN(2)], r.IntN(4) == 0)
				if err != nil {
					if left.Add(1); stays {
						t.Error(err)
					}
					cancel()
					continue
				}
				if has.Add(1) != 1 {
					t.Error("two have the place")
				}
				got.Add(1)
				has.Add(-1)
				leave()
				cancel()
			}
		}()
	}
	goes()
	if err := <-gone; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	first()
	all.Wait()
	if turns.taken || turns.now != nil || len(turns.runs) != 0 || len(turns.readings) != 0 || got.Load()+left.Load() != 3600 {
		t.Errorf("%d got it and %d went; it is taken: %t, %d runs and %d readings wait", got.Load(), left.Load(), turns.taken, len(turns.runs), len(turns.readings))
	}
}
