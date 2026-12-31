package runner

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Random automations with frames in frames, loops, scripts and automations inside,
// whose calls are refused, never seen, or done with every answer lost, and which
// are run again until they are through. In the end they did what one does that
// nothing happens to, each once: but for what was told before, and that exactly.

// maker writes such an automation.
type maker struct {
	r     *rand.Rand
	n     int
	inner []string // automations it may run
	rich  int      // how much more of it there may be
}

func (m *maker) id() string {
	m.n++
	return fmt.Sprintf("s%d", m.n)
}

// line is the text of a line of steps and the id of its first. reads are the
// steps before whose answer it may name, item says that there is one.
func (m *maker) line(frames int, reads []string, item bool) (text, first string) {
	type step struct{ id, text string }
	steps := []step{}
	reads = slices.Clone(reads)
	names := func() string {
		if m.r.IntN(3) == 0 && item {
			return "{item}"
		}
		if len(reads) > 0 {
			return "{" + reads[m.r.IntN(len(reads))] + ".n}"
		}
		return "{setting.n}"
	}
	for range 1 + m.r.IntN(3) {
		id := m.id()
		kind := m.r.IntN(10)
		if m.rich <= 0 {
			kind = 0
		}
		s := "  - id: " + id + "\n"
		switch {
		case kind < 5:
			s += "    kind: action\n    command: catalog do\n    with:\n      x: \"" + names() + "\"\n"
			reads = append(reads, id)
		case kind == 5:
			m.rich--
			s += fmt.Sprintf("    kind: script\n    calls: [catalog do]\n    code: \"calls %d\"\n", 1+m.r.IntN(4))
		case kind == 6 && len(m.inner) > 0:
			m.rich--
			s += "    kind: flow\n    flow: " + m.inner[m.r.IntN(len(m.inner))] + "\n"
		case kind < 9 && frames > 0:
			m.rich--
			failure := []string{"stop", "go-on"}[m.r.IntN(2)]
			if kind == 8 {
				a, one := m.line(frames-1, reads, item)
				b, two := m.line(frames-1, reads, item)
				s += "    kind: parallel\n    on-failure: " + failure + "\n    branches:\n      - name: left\n        first: " + one + "\n        steps:\n" + deeper(a) +
					"      - name: right\n        first: " + two + "\n        steps:\n" + deeper(b)
				break
			}
			in, one := m.line(frames-1, reads, true)
			s += fmt.Sprintf("    kind: each\n    in: \"{setting.list}\"\n    at-once: %d\n    on-failure: %s\n    first: %s\n    steps:\n%s", 1+m.r.IntN(3), failure, one, indented(in, "    "))
		default:
			// Round again, once.
			do := m.id()
			s = "  - id: " + do + "\n    kind: action\n    command: catalog do\n    with:\n      x: \"" + names() + "\"\n"
			steps = append(steps, step{do, s})
			reads = append(reads, do)
			s = "  - id: " + id + "\n    kind: choose\n    value: \"{" + do + ".turn}\"\n    cases:\n      - name: again\n        is: [\"1\"]\n        next: " +
				steps[m.r.IntN(len(steps))].id + "\n"
			steps = append(steps, step{id, s + "    otherwise: "})
			continue
		}
		steps = append(steps, step{id, s})
	}
	last := m.id()
	steps = append(steps, step{last, "  - id: " + last + "\n    kind: tell\n    show:\n      x: \"" + names() + "\"\n"})
	for i, s := range steps {
		switch {
		case i+1 == len(steps):
			text += s.text
		case strings.HasSuffix(s.text, "otherwise: "):
			text += s.text + steps[i+1].id + "\n"
		default:
			text += s.text + "    next: " + steps[i+1].id + "\n"
		}
	}
	return text, steps[0].id
}

// lot is what comes of a call as one run makes it.
type lot int

const (
	fine lot = iota
	refusedCall
	unseen
	answerLost
)

func TestRandomRunsAgain(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	rounds, from := 60, 0
	if testing.Short() {
		rounds = 15
	}
	for name, into := range map[string]*int{"AGAIN_ROUNDS": &rounds, "AGAIN_SEED": &from} {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
			*into = n
		}
	}
	t.Logf("seeds %d to %d", from, from+rounds-1)
	b.scripts.others = true
	for n := 1; n <= 4; n++ {
		b.scripts.of[fmt.Sprintf("calls %d", n)] = func(p *play, _ M) M {
			x := any("0")
			for range n {
				x = p.call("catalog do", M{"x": x})["n"]
			}
			return M{"n": x}
		}
	}
	var mu sync.Mutex
	var dice *rand.Rand
	harm := 0
	lots := map[string]lot{}
	around := map[string]string{} // where each run stands, by the runs around it
	what := map[string]string{}   // what a key does
	place := func(run string) string {
		mu.Lock()
		at, ok := around[run]
		mu.Unlock()
		if ok {
			return at
		}
		if err := b.st.Pool().QueryRow(ctx, `WITH RECURSIVE up (id, at, n) AS (SELECT $1::text, ''::text, 0
				UNION ALL SELECT r.outer_run, r.outer_path || '>' || up.at, n + 1 FROM up JOIN automation_runs r ON r.id = up.id WHERE r.outer_run <> '')
			SELECT at FROM up ORDER BY n DESC LIMIT 1`, run).Scan(&at); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		around[run] = at
		return at
	}
	of := func(c Calling) lot {
		mu.Lock()
		defer mu.Unlock()
		key := caller(c) + " " + keyOf(c)
		f, ok := lots[key]
		if !ok {
			if harm > 0 && dice.IntN(100) < harm {
				f = lot(1 + dice.IntN(3))
			}
			lots[key] = f
		}
		return f
	}
	b.svc.send = func(_ context.Context, c Calling) *Outcome {
		switch of(c) {
		case refusedCall:
			return &Outcome{Kind: Refused, Code: "busy"}
		case unseen:
			return &Outcome{Kind: NoAnswer}
		}
		return nil
	}
	b.svc.lost = func(c Calling, _ int) bool { return of(c) == answerLost }
	b.svc.say = func(c Calling) Outcome {
		request := b.svc.request(c.Run, c.Step, c.Call)
		request, _, script := strings.Cut(request, `,"seen"`)
		does := place(c.Run) + c.Automation + " " + c.Step + " " + request
		mu.Lock()
		what[keyOf(c)] = does
		mu.Unlock()
		// The same at each time: only what it is asked says what it answers.
		n := fmt.Sprintf("%s/%s", c.Automation, c.Step)
		if script {
			// Longer each time, so that no two calls of a script ask for the same.
			_, n, _ = strings.Cut(strings.TrimSuffix(request, `"}`), `"x":"`)
			n += "i"
		}
		return Outcome{Kind: Answered, Answer: written(M{"n": n, "turn": c.Step[strings.LastIndexByte(c.Step, ':')+1:]})}
	}
	// did are the keys under which each thing was done since the last look.
	did := func() map[string][]string {
		mu.Lock()
		defer mu.Unlock()
		out := map[string][]string{}
		for key, does := range what {
			out[does] = append(out[does], key)
		}
		return out
	}
	b.list = []any{"p", "q", "r"}
	b.start(b.st, nil)
	runs, told, deepest := 0, 0, 0
	for seed := from; seed < from+rounds; seed++ {
		r := rand.New(rand.NewPCG(uint64(seed), 49))
		names := []string{}
		var root Asked
		texts := ""
		for n := range 3 {
			m := &maker{r: r, inner: names, rich: 1 + r.IntN(5)}
			steps, first := m.line(2, nil, false)
			name := fmt.Sprintf("own.g%d-%d", seed, n)
			code := strings.ReplaceAll(innerText("", steps, "runs:\n  at-once: 20\n"), "next: a\n", "next: "+first+"\n")
			root = approved(t, b.st, name, code)
			root.Settings = b.settings()
			names = append(names, name)
			texts += name + "\n" + code + "\n"
		}
		mu.Lock()
		dice, harm = r, 0
		clear(what)
		clear(lots)
		clear(around)
		mu.Unlock()
		whole := begin(t, b.st, root)
		if got := b.ends(whole); got != "done" {
			t.Fatalf("seed %d: nothing happens to it: %s\n%s\n%s", seed, got, texts, b.log(whole))
		}
		want := did()
		mu.Lock()
		clear(what)
		harm = 5 + r.IntN(40)
		mu.Unlock()
		id := begin(t, b.st, root)
		chain := []string{id}
		saids := map[string]Repeated{}
		fatal := func(format string, args ...any) {
			t.Helper()
			logs := ""
			for _, id := range chain {
				logs += id + "\n" + b.log(id) + "\n\n"
			}
			t.Fatalf("seed %d: %s\nthe runs %v, told %+v\n%s\n%s", seed, fmt.Sprintf(format, args...), chain, saids, texts, logs)
		}
		for {
			runs++
			got := b.ends(id)
			if held(t, b.st, id); got == "done" {
				break
			}
			if !strings.HasPrefix(got, "failed ") {
				fatal("%s", got)
			}
			was := b.whole(id)
			if r.IntN(6) == 0 {
				b.later(mostSending)
			}
			p, err := b.plans(id, "", r.IntN(3) == 0)
			if err != nil {
				fatal("%v", err)
			}
			if len(p.Missing) > 0 {
				fatal("missing %v", p.Missing)
			}
			for _, x := range p.Repeated {
				saids[x.Key] = x
			}
			mu.Lock()
			if harm -= 4; len(chain) > 12 {
				harm = 0
			}
			mu.Unlock()
			next, err := b.presses(p)
			if err != nil {
				fatal("%v", err)
			}
			if b.whole(id) != was {
				fatal("the older run %s is changed", id)
			}
			id = next
			chain = append(chain, id)
		}
		deepest = max(deepest, len(chain))
		is := did()
		for _, does := range slices.Sorted(maps.Keys(want)) {
			// A thing that was told is done once more, by one more key.
			more := 0
			for _, key := range is[does] {
				if x, ok := saids[key]; ok {
					more++
					told++
					if x.Path == "" || x.At.IsZero() {
						fatal("told %+v", x)
					}
				}
			}
			if len(is[does]) != 1+more {
				fatal("%s is done by %v, and %d of them were told", does, is[does], more)
			}
			delete(is, does)
		}
		if len(is) > 0 {
			fatal("done besides: %v", is)
		}
		for key, x := range saids {
			if _, done := what[key]; x.Known && !done {
				fatal("%s is told as done", key)
			}
		}
		if one, two := b.lastStep(whole), b.lastStep(id); one != two {
			fatal("the last step is\n%s\nwant\n%s", two, one)
		}
	}
	t.Logf("%d rounds, %d runs, up to %d for one; %d done twice, as told", rounds, runs, deepest, told)
	if rounds >= 60 && (runs < 2*rounds || told == 0) {
		t.Error("too little happens to them")
	}
}
