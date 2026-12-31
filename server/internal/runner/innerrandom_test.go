package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Random trees of automations inside each other, with retries, limits and frames,
// by two portal-apis that stop, die and lose what they wrote at any point. What
// comes of a tree nobody touches is held to a model that keeps nothing but its
// own time; one that is stopped, paused or withdrawn from is held to what must be
// so in any case: every effect once, every step that runs an automation ends, and
// no run is left without an end.

// treeStep is one step of a line: fails is a call that is refused, inner the
// automations of a flow (one), an each (one, twice) or a parallel.
type treeStep struct {
	id, kind string
	fails    bool
	inner    []*treeAuto
	times    int
	limit    time.Duration
	handles  bool // where it failed or is late the line goes on
}

type treeAuto struct {
	name  string
	steps []treeStep
}

const treeWait = 72 * time.Hour

func (a *treeAuto) text(atOnce int) string {
	steps := ""
	for i, s := range a.steps {
		next := ""
		if i+1 < len(a.steps) {
			next = a.steps[i+1].id
		}
		ways := func(all ...string) (out string) {
			for _, w := range all {
				if next != "" {
					out += "    " + w + ": " + next + "\n"
				}
			}
			return out
		}
		run := func(id string, of *treeAuto) string {
			t := "  - id: " + id + "\n    kind: flow\n    flow: " + of.name + "\n"
			if s.times > 0 {
				t += fmt.Sprintf("    retry:\n      times: %d\n      wait: 1m\n", s.times)
			}
			if s.limit > 0 {
				t += fmt.Sprintf("    limit: %dh\n", int(s.limit/time.Hour))
			}
			return t
		}
		way := ways("next")
		if s.handles && next != "" {
			way = ways("next", "failed")
			if s.kind == "flow" {
				way = ways("next", "failed", "late")
			}
		}
		if s.handles && next == "" {
			way = "" // it is the last one: the run fails with it
		}
		switch s.kind {
		case "action":
			if steps += "  - id: " + s.id + "\n    kind: action\n    command: catalog do\n"; !s.fails {
				steps += "    retry:\n      times: 9\n      wait: 1m\n      longest: 1m\n" // it may die at each
			}
			steps += way
		case "wait":
			steps += "  - id: " + s.id + "\n    kind: wait\n    for: 72h\n" + way
		case "flow":
			steps += run(s.id, s.inner[0]) + way
		case "each":
			steps += "  - id: " + s.id + "\n    kind: each\n    in: \"{setting.list}\"\n    at-once: 2\n    on-failure: go-on\n    first: " + s.id + "x\n    steps:\n" +
				indented(run(s.id+"x", s.inner[0]), "    ") + way
		case "parallel":
			steps += "  - id: " + s.id + "\n    kind: parallel\n    on-failure: go-on\n    branches:\n"
			for n, in := range s.inner {
				id := s.id + string(rune('p'+n))
				steps += "      - name: " + id + "\n        first: " + id + "\n        steps:\n" + deeper(run(id, in))
			}
			steps += way
		}
	}
	first := a.steps[0].id
	return "flow: 1\ntitle: sample\nruns:\n  at-once: " + strconv.Itoa(atOnce) + "\n\nstarts:\n  - id: given\n    kind: flow\n    next: " + first +
		"\n  - id: by-hand\n    kind: hand\n    next: " + first + "\n\nsteps:\n" + steps
}

// treeModel is what comes of a tree nobody touches.
type treeModel struct {
	effects map[string]int // by automation and step
	runs    int
}

// run is the state of a run of a at this depth that begins at t, and when it ends:
// "cut" where that is past the deadline.
func (m *treeModel) run(a *treeAuto, depth int, t, deadline time.Duration) (state string, end time.Duration) {
	m.runs++
	for i, s := range a.steps {
		good := true
		switch s.kind {
		case "action":
			if good = !s.fails; good {
				m.effects[a.name+" "+s.id]++
			}
		case "wait":
			t += treeWait
		case "flow":
			good, t = m.step(s, s.inner[0], depth, t, deadline)
		default:
			inner := s.inner
			if s.kind == "each" {
				inner = []*treeAuto{inner[0], inner[0]}
			}
			end := t
			for _, in := range inner {
				ok, at := m.step(s, in, depth, t, deadline)
				good, end = good && ok, max(end, at)
			}
			t = end
		}
		if t > deadline {
			return "cut", deadline
		}
		if !good && (!s.handles || i+1 == len(a.steps)) {
			return "failed", t
		}
	}
	return "done", t
}

// step is a step that runs an automation, begun at t.
func (m *treeModel) step(s treeStep, in *treeAuto, depth int, t, deadline time.Duration) (good bool, end time.Duration) {
	if depth >= 5 {
		return false, t
	}
	until := deadline
	if s.limit > 0 {
		until = min(until, t+s.limit)
	}
	pause := time.Minute
	for try := 0; ; try++ {
		var state string
		if state, t = m.run(in, depth+1, t, until); state == "done" {
			return true, t
		}
		if state == "failed" && try >= s.times {
			return false, t
		}
		if state == "failed" {
			t += pause
			pause *= 2
		}
		if state == "cut" || t > until {
			if until == deadline {
				return false, deadline + 1 // what is around it is cut
			}
			return false, until
		}
	}
}

// randomTree makes automations that run those after them: most of the longest
// chains are five deep, some deeper.
func randomTree(r *rand.Rand, seed int) []*treeAuto {
	all := []*treeAuto{}
	for i := range 2 + r.IntN(5) {
		all = append(all, &treeAuto{name: fmt.Sprintf("own.t%d-%d", seed, i)})
	}
	for i := len(all) - 1; i >= 0; i-- {
		a, below := all[i], all[i+1:]
		later := func() *treeAuto { return below[min(r.IntN(len(below)), r.IntN(len(below)))] } // the near ones rather
		frames := 0
		for n := range 1 + r.IntN(3) {
			s := treeStep{id: fmt.Sprintf("s%d", n), kind: "action", handles: r.IntN(2) == 0}
			if len(below) > 0 && (n == 0 || r.IntN(2) == 0) {
				s.kind = []string{"flow", "flow", "flow", "each", "parallel"}[r.IntN(5)]
				if s.kind != "flow" {
					if frames++; frames > 1 || i > 1 {
						s.kind = "flow"
					}
				}
				s.inner = []*treeAuto{later()}
				if s.kind == "parallel" {
					s.inner = append(s.inner, later())
				}
				if r.IntN(4) == 0 {
					s.times = 1 + r.IntN(2)
				}
				if r.IntN(3) == 0 {
					// The ones inside have less, so that no two are over at once.
					s.limit = time.Duration(24-2*min(i, 7)) * time.Hour
				}
			} else if r.IntN(5) == 0 {
				s.kind = "wait"
			} else {
				s.fails = r.IntN(5) == 0
			}
			a.steps = append(a.steps, s)
		}
	}
	return all
}

// treeLoop is one portal-api of a round. It dies at the point it comes to after so
// many, and stands there; of its writes one in so many is lost, no more than most.
type treeLoop struct {
	running
	left    atomic.Int64
	dead    atomic.Bool
	release chan struct{}
	free    func()
}

func (b *lab) treeLoop(st *store.Store, dies, loses, most int) *treeLoop {
	l := &treeLoop{release: make(chan struct{})}
	l.free = sync.OnceFunc(func() { close(l.release) })
	l.left.Store(int64(dies))
	var lost atomic.Int64
	pace := quick
	pace.look = 5 * time.Millisecond
	l.running = b.startAt(pace, st, func(point string) error {
		if l.dead.Load() || l.left.Add(-1) == 0 {
			l.dead.Store(true)
			<-l.release
			return errors.New("it is gone")
		}
		if loses > 0 && slices.Contains([]string{"write", "written", "enter", "prepared", "dealt"}, point) && rand.IntN(loses) == 0 && lost.Add(1) <= int64(most) {
			return errors.New("the connection broke")
		}
		return nil
	})
	b.t.Cleanup(l.free) // before the one that waits for its end
	return l
}

func TestRandomTreesOfAutomations(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	rounds, from := 300, 0
	if testing.Short() {
		rounds = 40
	}
	// More of them, or one again.
	for name, into := range map[string]*int{"TREE_ROUNDS": &rounds, "TREE_SEED": &from} {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
			*into = n
		}
	}
	t.Logf("seeds %d to %d", from, from+rounds-1)
	other := labStore(t, "")
	total, touched, deepest := 0, 0, 0
	refuses := map[string]bool{}
	b.svc.say = func(c Calling) Outcome {
		id, _, _ := strings.Cut(c.Step, ":")
		b.svc.mu.Lock()
		defer b.svc.mu.Unlock()
		if refuses[c.Automation+" "+id] {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	b.list = []any{1, 2}
	settings := M{"list": b.list}
	for seed := from; seed < from+rounds; seed++ {
		r := rand.New(rand.NewPCG(uint64(seed), 21))
		exec(t, b.st, emptied+`, automation_pauses, automation_approvals, automation_versions, automations, automation_run_stops,
			automation_failed_starts, automation_run_flows CASCADE`)
		tree := randomTree(r, seed)
		harm := seed%2 == 1 // it is stopped, paused and withdrawn from
		b.svc.mu.Lock()
		clear(refuses)
		clear(b.svc.kept)
		clear(b.svc.requests)
		clear(b.svc.done)
		for _, a := range tree {
			for _, s := range a.steps {
				if s.kind == "action" && s.fails {
					refuses[a.name+" "+s.id] = true
				}
			}
		}
		loses := r.IntN(6)
		lost := map[string]int{} // no call so often that it is given up
		b.svc.lost = func(c Calling, sends int) bool {
			if loses == 0 || sends%(loses+3) != 0 || lost[c.Run+c.Step] == 2 {
				return false
			}
			lost[c.Run+c.Step]++
			return true
		}
		b.svc.mu.Unlock()
		asked := map[string]Asked{}
		for _, a := range tree {
			atOnce := 20
			if harm {
				atOnce = 1 + r.IntN(3)
			}
			one := approved(t, b.st, a.name, a.text(atOnce))
			one.Settings = settings
			asked[a.name] = one
		}
		model := &treeModel{effects: map[string]int{}}
		roots, states := []string{}, []string{}
		for range 1 + r.IntN(2) {
			root := tree[r.IntN(min(2, len(tree)))]
			state, _ := model.run(root, 1, 0, 1<<62)
			roots, states = append(roots, begin(t, b.st, asked[root.name])), append(states, state)
		}
		trace := []string{}
		say := func(format string, args ...any) { trace = append(trace, fmt.Sprintf(format, args...)) }
		fatal := func(format string, args ...any) {
			t.Helper()
			texts := ""
			for _, a := range tree {
				texts += a.name + "\n" + a.text(0) + "\n"
			}
			var runs string
			scan(t, b.st, &runs, `SELECT string_agg(concat_ws(' ', id, automation, 'in', nullif(outer_run, ''), nullif(outer_path, ''), outer_try, state, reason, waits_for, until, begun, place, held_at), E'\n' ORDER BY number) FROM automation_runs`)
			t.Fatalf("seed %d: %s\n%s\n%s\n%s\n%s", seed, fmt.Sprintf(format, args...), strings.Join(trace, "\n"), runs, texts, b.log(""))
		}
		dies := func() int {
			if r.IntN(3) == 0 {
				return 1 + r.IntN(150)
			}
			return 0
		}
		// Three in a row end a run: then no model says how the others end.
		most := 2
		if harm {
			most = 1 << 30
		}
		loops := []*treeLoop{b.treeLoop(b.st, dies(), r.IntN(3)*7, most), b.treeLoop(other, dies(), 0, 0)}
		all := slices.Clone(loops)
		left := 3 + r.IntN(6) // so often it is touched
		for began, moves, stood := time.Now(), 0, 0; ; {
			var open, going int
			var next *time.Time
			var now time.Time
			if err := b.st.Pool().QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE waits_for NOT IN ('clock', 'flow') AND state <> 'paused'
					AND NOT (NOT begun AND (EXISTS (SELECT 1 FROM automation_pauses p WHERE p.name = automation)
						OR (SELECT count(*) FROM automation_runs o WHERE o.automation = r.automation AND o.begun AND o.ended_at IS NULL) >= at_once))
					OR state <> 'paused' AND EXISTS (SELECT 1 FROM automation_runs i WHERE i.outer_run = r.id AND i.ended_at IS NOT NULL AND NOT i.outer_knows)
					OR EXISTS (SELECT 1 FROM automation_run_stops x WHERE x.run = r.id)),
				min(until) FILTER (WHERE state <> 'paused'), clock_timestamp() FROM automation_runs r WHERE ended_at IS NULL`).Scan(&open, &going, &next, &now); err != nil {
				t.Fatal(err)
			}
			if open == 0 {
				break
			}
			if time.Since(began) > 30*time.Second {
				fatal("%d runs have no end", open)
			}
			if s := int(time.Since(began) / time.Second); s > stood {
				// What a dying one had under way may have landed after its death was seen.
				stood = s
				b.later(2 * time.Minute)
			}
			for i, l := range loops {
				if l.dead.Load() {
					say("one dies")
					b.later(2 * time.Minute)
					st := []*store.Store{b.st, other}[i]
					loops[i] = b.treeLoop(st, dies(), 0, 0)
					all = append(all, loops[i])
				}
			}
			if harm && left > 0 && r.IntN(12) == 0 {
				left--
				name := tree[r.IntN(len(tree))].name
				switch r.IntN(6) {
				case 0, 1:
					var id string
					if err := b.st.Pool().QueryRow(ctx, `SELECT id FROM automation_runs WHERE ended_at IS NULL ORDER BY md5(id || $1) LIMIT 1`, fmt.Sprint(left)).Scan(&id); err == nil && r.IntN(2) == 0 {
						_, err := b.st.StopRun(ctx, id, "second")
						say("%s is stopped: %v", id, err)
					}
				case 2, 3:
					exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ($1, 'admin', clock_timestamp()) ON CONFLICT DO NOTHING`, name)
					say("%s is paused", name)
				case 4:
					exec(t, b.st, `DELETE FROM automation_pauses`)
					say("all go on")
				case 5:
					exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = $1 AND withdrawn_at IS NULL`, name)
					say("%s is withdrawn", name)
				}
			} else if r.IntN(60) == 0 && left > 0 {
				left--
				i := r.IntN(2)
				loops[i].free()
				loops[i].stop()
				if loops[i].dead.Load() {
					b.later(2 * time.Minute) // it let nothing go
				}
				loops[i] = b.treeLoop([]*store.Store{b.st, other}[i], dies(), 0, 0)
				all = append(all, loops[i])
				say("one is started again")
			}
			switch {
			case going > 0:
			case next == nil:
				exec(t, b.st, `DELETE FROM automation_pauses`) // nothing else goes on
			case next.After(now):
				if moves++; moves > 5000 {
					fatal("the clock was moved %d times", moves)
				}
				exec(t, b.st, `UPDATE public.shifted SET by = by + greatest('0', $1 - clock_timestamp())`, *next)
			}
			time.Sleep(time.Millisecond)
		}
		for _, l := range all {
			l.free()
			l.stop()
		}

		// Whatever happened.
		rows, err := b.st.Pool().Query(ctx, `SELECT id, depth FROM automation_runs`)
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for rows.Next() {
			var id string
			var depth int
			if err := rows.Scan(&id, &depth); err != nil {
				t.Fatal(err)
			}
			ids, deepest = append(ids, id), max(deepest, depth)
		}
		for _, id := range ids {
			held(t, b.st, id)
		}
		for what, q := range map[string]string{
			"more than one inner run of a try": `SELECT count(*) FROM (SELECT 1 FROM automation_runs WHERE outer_run <> '' GROUP BY outer_run, outer_path, outer_try HAVING count(*) > 1) x`,
			"an inner run its outer one doesn't name": `SELECT count(*) FROM automation_runs i WHERE outer_run <> '' AND NOT EXISTS (SELECT 1 FROM automation_run_log l
				WHERE l.run = i.outer_run AND l.kind = 'runs' AND l.entry::json->>'inner' = i.id AND l.entry::json->>'path' = i.outer_path)`,
			"a name of an inner run that is not there": `SELECT count(*) FROM automation_run_log l WHERE l.kind = 'runs' AND NOT EXISTS (SELECT 1 FROM automation_runs i WHERE i.id = l.entry::json->>'inner')`,
			"an inner run begun after the end":         `SELECT count(*) FROM automation_runs i JOIN automation_runs o ON o.id = i.outer_run WHERE i.began_at > o.ended_at`,
			"a step without its end in a run that came to its own": `SELECT count(*) FROM automation_run_log l JOIN automation_runs o ON o.id = l.run AND o.state <> 'stopped' WHERE l.kind = 'runs'
				AND NOT EXISTS (SELECT 1 FROM automation_run_log e WHERE e.run = l.run AND e.kind = 'ran' AND e.entry::json->>'inner' = l.entry::json->>'inner')`,
			// One that is stopped as it writes its last entry has come to its end all
			// the same, as one an admin stops then has.
			"an end that is not the inner run's": `SELECT count(*) FROM automation_run_log l JOIN automation_runs i ON i.id = l.entry::json->>'inner' WHERE l.kind = 'ran'
				AND i.state <> l.entry::json->>'state' AND l.entry::json->>'reason' IS DISTINCT FROM 'outer-ended'`,
			"more than five deep": `SELECT count(*) FROM automation_runs WHERE depth > 5`,
		} {
			var n int
			if scan(t, b.st, &n, q); n != 0 {
				fatal("%d times: %s", n, what)
			}
		}
		// The run and the step of each key that was done, and how often in all.
		done, effects := map[string]int{}, map[string]int{}
		var automation string
		for key, o := range b.svc.kept {
			if o.Kind == Answered {
				step := key[:strings.LastIndexByte(key, '/')]
				if done[step]++; done[step] > 1 {
					fatal("%s is done twice", step)
				}
				run, path, _ := strings.Cut(step, "/")
				scan(t, b.st, &automation, `SELECT automation FROM automation_runs WHERE id = $1`, run)
				id, _, _ := strings.Cut(path, ":")
				effects[automation+" "+id]++
			}
		}
		if total += len(ids); harm {
			touched++
			continue
		}
		got := []string{}
		for _, id := range roots {
			got = append(got, held(t, b.st, id).State.Ended)
		}
		if !slices.Equal(got, states) || !maps.Equal(effects, model.effects) || len(ids) != model.runs {
			fatal("%v, done %v by %d runs, want %v, %v by %d", got, effects, len(ids), states, model.effects, model.runs)
		}
	}
	t.Logf("%d rounds, %d of them touched, %d runs, %d deep", rounds, touched, total, deepest)
	if deepest != 5 && rounds >= 300 {
		t.Errorf("none was five deep")
	}
}
