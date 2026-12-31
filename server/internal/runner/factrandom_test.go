package runner

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Random lives of automations that facts start, held to a small model of the
// rules: facts in any order, twice, late, old and of equal times, pauses,
// approvals and withdrawals, the switch and restarts, starts with and without
// where.

// emptied begins what empties the tables between two cases: the database keeps
// a log and a version from every change, but not under this role.
const emptied = `SET LOCAL session_replication_role = replica;
	TRUNCATE automation_runs, automation_run_log, automation_run_texts, automation_facts`

// modelAutomation is what the model keeps of one.
type modelAutomation struct {
	name     string
	starts   []factStart
	approved bool
	paused   bool
	floor    int64
	since    time.Time
	place    int64
	placed   bool
	gaps     []store.FactGap
	open     map[string]bool // the abouts with a run that goes on
	started  map[string]int  // by about, within the day
	told     map[string]bool // the limit was said
	runs     []string        // event and start, in order
}

type modelFact struct {
	store.StoredFact
	kind string
}

type model struct {
	facts []modelFact
	seen  map[string]bool
	next  int64
	after int64 // the switch
	since time.Time
	off   bool
	autos []*modelAutomation
}

// meetsModel is where as the specification says it, for the values the test
// uses: a text, and a list of texts.
func meetsModel(kind string, where flow.M) bool {
	want, ok := where["kind"]
	if !ok {
		return true
	}
	if list, ok := want.([]any); ok {
		return slices.ContainsFunc(list, func(x any) bool { return x == kind })
	}
	return want == kind
}

// earlier and inGap are the rules of time and of pauses as the specification
// says them, written here again: the model asks nothing of the runner's own. A
// time that was told in whole seconds is held against ours cut to the second.
func earlier(f store.StoredFact, t time.Time) bool {
	if f.Coarse {
		t = t.Truncate(time.Second)
	}
	return f.Occurred.Before(t)
}

// inGap says that a fact came, or happened, while the automation was paused.
func inGap(f store.StoredFact, gaps []store.FactGap) bool {
	for _, g := range gaps {
		came := f.Number > g.After && (g.Upto == nil || f.Number <= *g.Upto)
		happened := !earlier(f, g.From) && (g.Till == nil || earlier(f, *g.Till))
		if came || happened {
			return true
		}
	}
	return false
}

// deal is what the runner does with everything that is there. since is when it
// took the switch, where that was set.
func (m *model) deal(now, since time.Time) {
	if m.off {
		m.off, m.after, m.since = false, m.next, since
	}
	for _, a := range m.autos {
		if !a.approved || a.paused {
			continue
		}
		last := a.place
		for _, f := range m.facts {
			if f.Number <= a.place {
				continue
			}
			i := slices.IndexFunc(a.starts, func(s factStart) bool { return s.fact == f.Name })
			if i < 0 {
				continue // not one of its names
			}
			last = f.Number
			if f.Number <= a.floor || earlier(f.StoredFact, a.since) || f.Number <= m.after || earlier(f.StoredFact, m.since) ||
				inGap(f.StoredFact, a.gaps) || earlier(f.StoredFact, now.Add(-7*24*time.Hour)) {
				continue
			}
			i = slices.IndexFunc(a.starts, func(s factStart) bool { return s.fact == f.Name && meetsModel(f.kind, s.where) })
			if i < 0 || f.Subject != "" && a.open[f.Subject] {
				continue
			}
			most := 100 // a day of facts about neither
			if f.Subject != "" {
				most = 20
			}
			over := a.started[f.Subject] >= most
			if over && a.told[f.Subject] {
				continue
			}
			state := ""
			if over {
				a.told[f.Subject], state = true, " over"
			} else {
				a.started[f.Subject]++
				if f.Subject != "" {
					a.open[f.Subject] = true
				}
			}
			a.runs = append(a.runs, f.Event+" "+a.starts[i].start+state)
		}
		a.place = last
	}
}

func TestRandomFactsAgainstAModel(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	names := []string{"catalog.title.added", "catalog.title.changed", "catalog.title.gone"}
	wheres := []flow.M{nil, {"kind": "film"}, {"kind": []any{"episode", "clip"}}}
	kinds := []string{"film", "episode", "clip", "other"}
	cases := 2000
	if testing.Short() {
		cases = 200
	}
	now := func() (at time.Time) {
		scan(t, b.st, &at, `SELECT clock_timestamp()`)
		return at
	}
	// The times the database wrote itself, as it has them: a later look at the
	// clock may be past a second.
	approvedAt := func(name string) (at time.Time) {
		scan(t, b.st, &at, `SELECT since FROM automation_fact_places WHERE name = $1`, name)
		return at
	}
	switched := func() (at time.Time) {
		scan(t, b.st, &at, `SELECT coalesce(since, to_timestamp(0)) FROM automation_fact_switch`)
		return at
	}
	loop := func() *Loop {
		l := New(Config{Store: b.st, Services: ofLoop{b.svc, func(string) error { return nil }}, Gate: NewGate(), Zone: time.UTC,
			Settings: func(flow.Definition, string) map[string]any { return M{} },
			Changed: func(context.Context) func(string, flow.Definition) []string {
				return func(string, flow.Definition) []string { return nil }
			}})
		l.stopped = ctx
		return l
	}
	deal := func(l *Loop) {
		t.Helper()
		for {
			var err error
			if l.standing, _, err = b.st.StandingVersions(ctx); err != nil {
				t.Fatal(err)
			}
			more, err := l.deal()
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				return
			}
		}
	}
	runs := 0
	for seed := range cases {
		r := rand.New(rand.NewPCG(uint64(seed), 18))
		exec(t, b.st, emptied+`, automation_fact_places, automation_fact_gaps, automation_pauses, automation_approvals,
			automation_versions, automations, automation_run_stops, automation_times CASCADE;
			UPDATE automation_fact_switch SET off = false, after = 0, since = NULL`)
		var trace []string
		say := func(format string, args ...any) { trace = append(trace, fmt.Sprintf(format, args...)) }
		m := &model{seen: map[string]bool{}}
		scan(t, b.st, &m.next, `SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM automation_fact_numbers`)
		asked := []Asked{}
		for n := range 1 + r.IntN(3) {
			a := &modelAutomation{name: fmt.Sprintf("own.m%d", n), open: map[string]bool{}, started: map[string]int{}, told: map[string]bool{}}
			starts := []string{}
			for i := range 1 + r.IntN(3) {
				name, where := names[r.IntN(len(names))], wheres[r.IntN(len(wheres))]
				lines := []string{}
				if k, ok := where["kind"]; ok {
					lines = append(lines, "kind: "+written(k))
				}
				id := fmt.Sprintf("s%d", i)
				starts = append(starts, onFact(id, name, lines...))
				a.starts = append(a.starts, factStart{id, name, where})
			}
			made := approved(t, b.st, a.name, byFacts(starts...))
			a.since = approvedAt(a.name)
			a.approved, a.floor, a.place = true, m.next, m.next
			asked, m.autos = append(asked, made), append(m.autos, a)
			say("%s starts by %v", a.name, a.starts)
		}
		l := loop()
		events := []store.Fact{}
		for step := range 4 + r.IntN(16) {
			one := m.autos[r.IntN(len(m.autos))]
			switch r.IntN(10) {
			case 0, 1, 2, 3:
				// Facts: new ones, ones told twice, and late or old ones.
				batch := []store.Fact{}
				for i := range 1 + r.IntN(5) {
					var f store.Fact
					if len(events) > 0 && r.IntN(5) == 0 {
						f = events[r.IntN(len(events))]
					} else {
						kind := kinds[r.IntN(len(kinds))]
						about := []string{"", "item:1", "item:2", "extra:1"}[r.IntN(4)]
						f = store.Fact{Name: names[r.IntN(len(names))], Event: fmt.Sprintf("c%d-%d-%d", seed, step, i), Subject: about,
							Body: `{"title":"x","kind":"` + kind + `"}`, Occurred: now()}
						switch r.IntN(8) {
						case 0:
							f.Occurred = f.Occurred.Add(-time.Duration(r.IntN(3)) * time.Hour)
						case 1:
							f.Occurred = f.Occurred.Add(-8 * 24 * time.Hour)
						case 2:
							f.Occurred, f.Coarse = f.Occurred.Truncate(time.Second), true
						case 3:
							if len(events) > 0 {
								f.Occurred = events[r.IntN(len(events))].Occurred
							}
						}
						events = append(events, f)
					}
					batch = append(batch, f)
				}
				was := now()
				if _, err := b.st.AddFacts(ctx, batch); err != nil {
					t.Fatal(err)
				}
				for _, f := range batch {
					if m.seen[f.Name+" "+f.Event] || !f.Occurred.After(was.Add(-7*24*time.Hour)) {
						continue
					}
					m.seen[f.Name+" "+f.Event] = true
					var number int64
					scan(t, b.st, &number, `SELECT number FROM automation_facts WHERE name = $1 AND event = $2`, f.Name, f.Event)
					m.facts = append(m.facts, modelFact{store.StoredFact{Number: number, Fact: f}, f.Body[strings.Index(f.Body, `"kind":"`)+8 : len(f.Body)-2]})
					say("fact %d %s %s about %q coarse %v at %s: %s", number, f.Event, f.Name, f.Subject, f.Coarse, f.Occurred.Format(time.StampMicro), f.Body)
				}
				// A number given to one that is there already is lost.
				scan(t, b.st, &m.next, `SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM automation_fact_numbers`)
			case 4:
				if !one.paused {
					exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, by_name, paused_at) VALUES ($1, 'admin', 'first', clock_timestamp())`, one.name)
					one.paused = true
					gap := store.FactGap{After: m.next}
					scan(t, b.st, &gap.From, `SELECT from_at FROM automation_fact_gaps WHERE name = $1 AND till_at IS NULL`, one.name)
					one.gaps = append(one.gaps, gap)
					say("%s paused after %d", one.name, m.next)
				}
			case 5:
				if one.paused {
					exec(t, b.st, `DELETE FROM automation_pauses WHERE name = $1`, one.name)
					one.paused = false
					upto, till := m.next, time.Time{}
					scan(t, b.st, &till, `SELECT max(till_at) FROM automation_fact_gaps WHERE name = $1`, one.name)
					one.gaps[len(one.gaps)-1].Upto, one.gaps[len(one.gaps)-1].Till = &upto, &till
					say("%s resumed at %d", one.name, m.next)
				}
			case 6:
				if one.approved {
					exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = clock_timestamp(), withdrawn_by = 'first' WHERE name = $1 AND withdrawn_at IS NULL`, one.name)
					one.approved = false
					say("%s withdrawn", one.name)
				} else {
					a := asked[slices.Index(m.autos, one)]
					if err := b.st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
						return tx.Approve(store.AutomationApproval{Name: one.name, Number: 1, Declared: a.Declared, DeclaredHash: "d", By: "first", At: rigTime})
					}); err != nil {
						t.Fatal(err)
					}
					one.approved, one.since, one.floor, one.place = true, approvedAt(one.name), m.next, m.next
					say("%s approved after %d", one.name, m.next)
				}
			case 7:
				if _, err := EndAll(ctx, b.st, "switched-off"); err != nil {
					t.Fatal(err)
				}
				m.off = true
				for _, a := range m.autos {
					clear(a.open)
				}
				say("switched off")
			case 8:
				l = loop()
				say("restarted")
				if r.IntN(2) == 0 {
					var open []string
					for _, a := range m.autos {
						for about := range a.open {
							open = append(open, a.name+" "+about)
						}
					}
					slices.Sort(open)
					if len(open) > 0 {
						name, about, _ := strings.Cut(open[r.IntN(len(open))], " ")
						exec(t, b.st, `UPDATE automation_runs SET ended_at = clock_timestamp(), state = 'done' WHERE automation = $1 AND about = $2 AND ended_at IS NULL`, name, about)
						delete(m.autos[slices.IndexFunc(m.autos, func(a *modelAutomation) bool { return a.name == name })].open, about)
						say("the run of %s about %s ends", name, about)
					}
				}
			case 9:
				// A day passes.
				b.later(25 * time.Hour)
				for _, a := range m.autos {
					clear(a.started)
					clear(a.told)
				}
				say("a day passes")
			}
			if r.IntN(2) == 0 {
				deal(l)
				m.deal(now(), switched())
				say("dealt")
			}
		}
		deal(l)
		m.deal(now(), switched())
		for _, a := range m.autos {
			var got string
			scan(t, b.st, &got, `SELECT coalesce(string_agg(fact_event || ' ' || start || CASE WHEN limited THEN ' over' ELSE '' END, ', ' ORDER BY number), '')
				FROM automation_runs WHERE automation = $1`, a.name)
			if want := strings.Join(a.runs, ", "); got != want {
				t.Fatalf("seed %d, %s ran\n%s\nwant\n%s\n%s", seed, a.name, got, want, strings.Join(trace, "\n"))
			}
			runs += len(a.runs)
		}
	}
	t.Logf("%d cases, %d runs", cases, runs)
}

// modelLine is one line of a run: waits, each for a number, with actions and
// messages between them, and round again from the first where it says so.
type modelLine struct {
	prefix string // of its steps' paths
	steps  []modelStep
	again  bool
	at     int // the step it is at
	round  int
	acted  time.Time // when the last action began, zero before one
	met    []int64   // by number
	events []string
}

// modelStep is a wait for want, or another kind; last is when it began last.
type modelStep struct {
	id, kind string
	want     int
	last     time.Time
}

// Waits in branches with actions between, some of them again and again, against
// a model of which fact meets which, written after the rule: the first by number
// that has what where asks for, that happened since the last action before the
// wait on its line began, else since the run was made, that met no other wait of
// the line, and in a later round happened since this wait began last. All facts
// of a round are there before the run is looked at again.
func TestRandomWaitsAgainstAModel(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	cases := 300
	if testing.Short() {
		cases = 30
	}
	l := New(Config{Store: b.st, Services: ofLoop{b.svc, func(string) error { return nil }}, Gate: NewGate(), Zone: time.UTC,
		Settings: func(flow.Definition, string) map[string]any { return M{} },
		Changed: func(context.Context) func(string, flow.Definition) []string {
			return func(string, flow.Definition) []string { return nil }
		}})
	l.stopped, l.calls, l.last = ctx, ctx, ctx
	// look has the runs worked on until nothing more is written.
	look := func() {
		t.Helper()
		var before, after int
		for after = -1; before != after; {
			scan(t, b.st, &before, `SELECT count(*) FROM automation_run_log`)
			l.looked = time.Time{}
			l.turn()
			l.work.Wait()
			scan(t, b.st, &after, `SELECT count(*) FROM automation_run_log`)
		}
	}
	mets := 0
	for seed := range cases {
		r := rand.New(rand.NewPCG(uint64(seed), 1800))
		lines := []*modelLine{}
		chain := func(prefix, id string) string {
			m := &modelLine{prefix: prefix, again: r.IntN(3) == 0, round: 1}
			steps := ""
			long := 1 + r.IntN(4)
			waits := r.IntN(long) // one of them at least is a wait
			for i := range long {
				step := modelStep{id: fmt.Sprintf("%s%d", id, i), kind: "wait", want: r.IntN(3)}
				next := ""
				if i+1 < long {
					next = fmt.Sprintf("%s%d", id, i+1)
				} else if m.again {
					next = id + "0"
				}
				if i != waits {
					step.kind = []string{"wait", "wait", "action", "tell"}[r.IntN(4)]
				}
				switch step.kind {
				case "wait":
					steps += waitFor(step.id, fmt.Sprintf("n: %d", step.want), next)
				case "action":
					steps += "  - id: " + step.id + "\n    kind: action\n    command: catalog do\n    with:\n      x: 1\n"
				case "tell":
					steps += "  - id: " + step.id + "\n    kind: tell\n    title: x\n    show:\n      n: x\n"
				}
				if step.kind != "wait" && next != "" {
					steps += "    next: " + next + "\n"
				}
				m.steps = append(m.steps, step)
			}
			lines = append(lines, m)
			return steps
		}
		one, two := chain("a:1/", "p"), chain("a:1/", "q")
		code := flowText("  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: p0\n        steps:\n" + deeper(one) +
			"      - name: two\n        first: q0\n        steps:\n" + deeper(two))
		name := fmt.Sprintf("own.w%d", seed)
		id := begin(t, b.st, approved(t, b.st, name, code))
		look()
		var trace []string
		facts := []store.StoredFact{}
		numbers := map[int64]int{}
		for round := range 1 + r.IntN(5) {
			batch := []store.Fact{}
			ns := []int{}
			for i := range 1 + r.IntN(4) {
				n := r.IntN(3)
				f := store.Fact{Name: ready, Event: fmt.Sprintf("w%d-%d-%d", seed, round, i), Body: fmt.Sprintf(`{"n":%d}`, n)}
				scan(t, b.st, &f.Occurred, `SELECT clock_timestamp()`)
				if r.IntN(6) == 0 {
					f.Occurred = f.Occurred.Add(-time.Hour) // from before the run
				}
				batch, ns = append(batch, f), append(ns, n)
			}
			if _, err := b.st.AddFacts(ctx, batch); err != nil {
				t.Fatal(err)
			}
			for i, f := range batch {
				var number int64
				scan(t, b.st, &number, `SELECT number FROM automation_facts WHERE event = $1`, f.Event)
				facts, numbers[number] = append(facts, store.StoredFact{Number: number, Fact: f}), ns[i]
				trace = append(trace, fmt.Sprintf("round %d: fact %d %s n %d at %s", round, number, f.Event, ns[i], f.Occurred.Format(time.StampMicro)))
			}
			look()
			var made time.Time
			scan(t, b.st, &made, `SELECT began_at FROM automation_runs WHERE id = $1`, id)
			for _, m := range lines {
				for m.at < len(m.steps) {
					s := &m.steps[m.at]
					// When it began this time is the log's to say.
					var began time.Time
					path := fmt.Sprintf("%s%s:%d", m.prefix, s.id, m.round)
					if err := b.st.Pool().QueryRow(ctx, `SELECT at FROM automation_run_log WHERE run = $1 AND kind = 'step' AND entry::json->>'path' = $2`,
						id, path).Scan(&began); err != nil {
						t.Fatalf("seed %d: %s did not begin: %v\n%s\n%s", seed, path, err, strings.Join(trace, "\n"), b.log(id))
					}
					if s.kind == "action" {
						m.acted = began
					}
					if s.kind == "wait" {
						i := slices.IndexFunc(facts, func(f store.StoredFact) bool {
							sinceActed := !f.Occurred.Before(m.acted) && !f.Occurred.Before(made)
							sinceLast := m.round == 1 || !f.Occurred.Before(s.last)
							return numbers[f.Number] == s.want && sinceActed && sinceLast && !slices.Contains(m.met, f.Number)
						})
						if i < 0 {
							break
						}
						m.met, m.events = append(m.met, facts[i].Number), append(m.events, facts[i].Event)
						s.last = began
					}
					if m.at++; m.at == len(m.steps) && m.again {
						m.at, m.round = 0, m.round+1
					}
				}
			}
			for n, m := range lines {
				var got string
				scan(t, b.st, &got, `SELECT coalesce(string_agg(entry::json->'fact'->>'eventId', ' ' ORDER BY number), '')
					FROM automation_run_log WHERE run = $1 AND kind = 'met' AND starts_with(entry::json->>'path', $2)`, id, m.prefix+m.steps[0].id[:1])
				if want := strings.Join(m.events, " "); got != want {
					t.Fatalf("seed %d, line %d of %v was met by %q, want %q\n%s\n%s", seed, n, m.steps, got, want, strings.Join(trace, "\n"), b.log(id))
				}
			}
		}
		for _, m := range lines {
			mets += len(m.met)
		}
		// The next case begins with no run that goes on.
		if _, err := EndAll(ctx, b.st, "switched-off"); err != nil {
			t.Fatal(err)
		}
		held(t, b.st, id)
		look()
		exec(t, b.st, emptied+` CASCADE`)
	}
	t.Logf("%d cases, %d waits met", cases, mets)
}
