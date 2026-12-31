package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A step that waits for a fact (section The flow). It is met by the first fact
// by number that has what its where asks for, happened since the last action
// before it in its line began, met no wait of the line before and, where the step
// was there already in a round before, happened since it began then. The run holds
// no place meanwhile, and one look reads the facts for all its lines that wait.

// factWait is what a step waits for, as its entry was given it.
type factWait struct {
	Fact  string `json:"fact"`
	Where M      `json:"where,omitempty"`
}

// waiting reads what the step waits for, and since when a fact counts.
func (r *Run) waitsFor(step flow.M, v *values, given M) error {
	name, _ := step["fact"].(string)
	given["fact"] = name
	where, _ := step["where"].(flow.M)
	if len(where) == 0 {
		return nil
	}
	filled := M{}
	for _, path := range sortedKeys(where) {
		field := "where/" + path
		var is any
		var err error
		if list, ok := where[path].([]any); ok {
			all := make([]any, len(list))
			for i, x := range list {
				if all[i], err = v.needed(field, x); err != nil {
					return err
				}
			}
			is = all
		} else if is, err = v.needed(field, where[path]); err != nil {
			return err
		}
		one := []any{is}
		if list, ok := is.([]any); ok {
			one = list
		}
		if len(one) == 0 {
			return &fault{"value-missing", field}
		}
		for _, x := range one {
			switch x.(type) {
			case M, []any:
				return &fault{"not-declared", field}
			case nil:
				return &fault{"value-missing", field}
			}
		}
		filled[path] = is
	}
	given["where"] = filled
	return nil
}

func sortedKeys(m M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// acts says that a fact counts for a wait behind this step from its beginning on:
// an action or a script that calls, which may bring the fact about, and a frame
// with one in it. All else changes nothing, a wait neither: what the action before
// it brought about still counts for the next wait, in whatever order it came.
func (f *Flow) acts(id string) bool {
	switch f.steps[id]["kind"] {
	case "action", "flow":
		return true
	case "script":
		return f.calls(id)
	}
	return slices.ContainsFunc(f.inside[id], f.acts)
}

// sinceOf is from when a fact counts for the wait that goes on in a line: since
// the last step before it that acts began, and without one since the fact that
// began the run happened, else since the run was written; and never from before
// the same step began the time before, as that is of the round before. Coarse
// facts are held against it cut to the second (before).
func (r *Run) sinceOf(l *Line) time.Time {
	since := l.Prior
	if f := r.State.Fact; since.IsZero() && f != nil && f.Occurred != nil {
		since = *f.Occurred
	} else if since.IsZero() {
		since = r.State.Began
	}
	if l.Before.After(since) {
		return l.Before
	}
	return since
}

// meetsWait says that a fact meets the wait of a line, which goes on till then.
func (r *Run) meetsWait(l *Line, w factWait, body any, f store.StoredFact) bool {
	if f.Name != w.Fact || before(f, r.sinceOf(l)) || f.Occurred.After(l.Till) || slices.Contains(l.Met, f.Number) {
		return false
	}
	if started := r.State.Fact; started != nil && f.Number <= started.Number {
		return false
	}
	return meets(body, w.Where)
}

// metBy is what is written as a fact meets a line's wait: the fact, its body as
// the step's answer, and the step's exit next.
func (r *Run) metBy(l *Line, f store.StoredFact, load Load) ([]Entry, error) {
	c := l.Cur
	step := r.Flow.steps[c.Step]
	e := Entry{Kind: kindMet, Path: c.Path, Fact: &FactRef{Name: f.Name, Event: f.Event, Number: f.Number}}
	e.keep(map[string]string{partAnswer: f.Body})
	if r.State.Kept+e.Size > mostKept {
		return []Entry{r.failed(step, c.Path, answerTooLarge, "")}, nil
	}
	v := r.values(l, load)
	v.own, v.ownText = c.Step, e.Texts[partAnswer]
	exit, err := r.ended(step, c.Path, v)
	return []Entry{e, exit}, err
}

// await is what a line that waits for a fact does now: it is met by the one the
// look found, else it is late, else it waits.
func (l *Loop) await(h *holding, key string, ln *lane, a Action, now time.Time) error {
	r := h.run
	var entries []Entry
	switch {
	case ln.hit != nil && ln.hitFor == a.Path:
		var err error
		entries, err = r.metBy(r.State.line(key), *ln.hit, l.texts(h, ln))
		if errors.Is(err, errTurn) {
			l.waitTurn(h, key, ln, nil)
			return nil
		}
		if err != nil {
			return err
		}
		ln.hit = nil
	case !now.Before(a.Until):
		entries = []Entry{r.late(r.Flow.steps[r.State.line(key).Cur.Step], a.Path)}
	default:
		h.until(a.Until)
		return nil
	}
	if err := l.stage(h, now, entries...); err != nil {
		return err
	}
	return l.ends(h, key, ln, now)
}

// lookAt is one line that waits for a fact, as far as a look goes.
type lookAt struct {
	key  string
	line *Line
	lane *lane
	wait factWait
}

// facts looks for the facts the waiting lines of a run wait for, in one query
// whatever their number: each line gets the first that meets it. It breaks off
// between two pages where something was said about the run or the process is to
// stop, and says so in h.broke: what was read stays read, and the next look goes
// on from there.
func (l *Loop) facts(h *holding) error {
	h.broke = false
	r := h.run
	var waiting []lookAt
	var begins []lookAt // those whose wait was not read yet
	for _, key := range r.State.keys() {
		line := r.State.line(key)
		if line == nil || line.Cur == nil || line.Waits != forFact || r.drops(line) {
			continue
		}
		ln := l.lane(h, key)
		if ln.job || ln.hit != nil && ln.hitFor == line.Cur.Path {
			continue
		}
		if ln.waitFor != line.Cur.Path {
			begins = append(begins, lookAt{key, line, ln, factWait{}})
		} else {
			waiting = append(waiting, lookAt{key, line, ln, ln.wait})
		}
	}
	if len(begins) > 0 {
		if err := l.waitsOf(h, begins); err != nil {
			return err
		}
		waiting = append(waiting, begins...)
	}
	if len(waiting) == 0 {
		h.awaits = nil
		return nil
	}
	// The lines that have seen none yet are read for from their times, the
	// others from what the one furthest behind has seen.
	names, after, since := []string{}, int64(math.MaxInt64), r.sinceOf(waiting[0].line)
	var fresh *time.Time
	for _, w := range waiting {
		if !slices.Contains(names, w.wait.Fact) {
			names = append(names, w.wait.Fact)
		}
		// As far back as a coarse one counts.
		s := r.sinceOf(w.line).Truncate(time.Second)
		if s.Before(since) {
			since = s
		}
		if w.lane.seen > 0 {
			after = min(after, w.lane.seen)
		} else if fresh == nil || s.Before(*fresh) {
			fresh = &s
		}
	}
	since = since.Truncate(time.Second)
	var last int64
	for left := len(waiting); left > 0; {
		var facts []store.StoredFact
		var top int64
		on, err := l.page(h, func(ctx context.Context) (err error) {
			facts, top, err = l.Store.WaitedFacts(ctx, names, after, fresh, since)
			return err
		})
		if err != nil {
			return err
		}
		if !on {
			last, h.broke = min(last, after), true
			break
		}
		fresh = nil // what follows is read after the last
		if last == 0 {
			last = top
		}
		if len(facts) == 0 {
			break
		}
		for _, f := range facts {
			if f.Number > last {
				break // written since: the next look
			}
			var body any
			if err := decodeInto(f.Body, &body); err != nil {
				continue
			}
			for i := range waiting {
				w := &waiting[i]
				if w.lane.hit == nil && f.Number > w.lane.seen && r.meetsWait(w.line, w.wait, body, f) {
					hit := f
					w.lane.hit, w.lane.hitFor = &hit, w.line.Cur.Path
					left--
				}
			}
		}
		if after = facts[len(facts)-1].Number; after >= last {
			break
		}
		if err := l.point("page"); err != nil {
			return sorted(err)
		}
		if h.heeds.Load() || l.stopped.Err() != nil {
			last, h.broke = after, true
			break
		}
	}
	h.awaits, h.seen = names, max(h.seen, last)
	for _, w := range waiting {
		w.lane.seen = max(w.lane.seen, last)
	}
	return nil
}

// page reads one page of facts, when it is this run's turn: one run at a time
// reads one, so that many runs behind many facts leave the rest of the runner a
// way to the database. on is false where the process is to stop first, or the run
// is over or paused by the time its turn comes: the turns before it may take long.
func (l *Loop) page(h *holding, read func(ctx context.Context) error) (on bool, err error) {
	select {
	case l.pages <- struct{}{}:
		defer func() { <-l.pages }()
	case <-l.stopped.Done():
	}
	if l.stopped.Err() != nil {
		return false, nil
	}
	// Something may have been said about it. That is asked here, and not left to
	// the next round: each look says so of every run that is worked on, and one
	// that gave its turn back for it would never read.
	if h.heeds.Load() {
		var words map[string]store.RunWord
		if err := l.db(func(ctx context.Context) (err error) {
			words, _, err = l.Store.RunWords(ctx, []store.HeldRun{h.HeldRun})
			return err
		}); err != nil {
			return false, err
		}
		if word, ok := words[h.ID]; !ok || word.Over != "" || word.Paused {
			return false, nil
		}
	}
	if err := l.point("reads"); err != nil {
		return false, sorted(err)
	}
	return true, l.db(read)
}

// awaited has the runs worked on for which a fact came of those they wait for:
// one statement for all of them.
func (l *Loop) awaited() error {
	names := []string{}
	l.waiting(func(h *holding) bool {
		if h.run != nil && !h.run.State.Paused {
			for _, name := range h.awaits {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
		return false
	})
	if len(names) == 0 {
		return nil
	}
	var last map[string]int64
	if err := l.db(func(ctx context.Context) (err error) {
		last, err = l.Store.LastFacts(ctx, names)
		return err
	}); err != nil {
		return err
	}
	l.begin(func(h *holding) bool {
		return h.run != nil && !h.run.State.Paused && slices.ContainsFunc(h.awaits, func(name string) bool { return last[name] > h.seen })
	})
	return nil
}

// waitsOf reads what the steps of those lines wait for from what they were given,
// in one statement: the first look after a restart is at all of a run's lines.
func (l *Loop) waitsOf(h *holding, begins []lookAt) error {
	entries := make([]int, len(begins))
	for i, b := range begins {
		entries[i] = b.line.Cur.Entry
	}
	texts := make(map[int]string, len(begins))
	if err := l.db(func(ctx context.Context) error {
		return l.Store.RunPart(ctx, h.ID, entries, partGiven, func(entry int, text string) { texts[entry] = text })
	}); err != nil {
		return err
	}
	for i := range begins {
		b := &begins[i]
		text, there := texts[b.line.Cur.Entry]
		if !there {
			return ownFault{fmt.Errorf("run %s: what entry %d was given is not there", h.ID, b.line.Cur.Entry)}
		}
		var err error
		if b.wait, err = waitOf(text); err != nil {
			return err
		}
		b.lane.wait, b.lane.waitFor, b.lane.seen, b.lane.hit = b.wait, b.line.Cur.Path, 0, nil
	}
	return nil
}

// waitOf reads what a step waits for from what it was given.
func waitOf(text string) (w factWait, err error) {
	var given struct {
		Fact  string          `json:"fact"`
		Where json.RawMessage `json:"where"`
	}
	if err := json.Unmarshal([]byte(text), &given); err != nil {
		return w, ownFault{err}
	}
	w.Fact = given.Fact
	if len(given.Where) > 0 {
		var where any
		if err := decodeInto(string(given.Where), &where); err != nil {
			return w, ownFault{err}
		}
		w.Where, _ = where.(map[string]any)
	}
	return w, nil
}
