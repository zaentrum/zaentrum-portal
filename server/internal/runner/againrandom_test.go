package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Random automations with frames in frames, loops, scripts and automations inside,
// whose calls are refused, never seen, or done with every answer lost, and which
// are run again until they are through: from where they failed or from a step
// before, by their own version or by one that was changed meanwhile. Between, the
// runs inside are run again by themselves, again and again, also those of the runs
// before and also while a press is under way; some of the runs again are stopped,
// at once or halfway; and the logs of the runs that ended first are cleared away.
// In the end they did what one does that nothing happens to, each once: but for
// what was told before, and that exactly where no log went.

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
		kind := m.r.IntN(12)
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
		case (kind == 6 || kind > 9) && len(m.inner) > 0:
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

// mostVersions is how often such an automation is changed.
const mostVersions = 12

var (
	inputs    = regexp.MustCompile(`(?m)^( +)with:\n( +)x: `)
	scripts   = regexp.MustCompile(`code: "calls (\d)[^"]*"`)
	mended    = regexp.MustCompile(`(?m)^ +m: "\d+"\n`)
	ofVersion = regexp.MustCompile(`"m":"\d+",`)
)

// changed is the code as another version: some of its actions are given something
// more, which no service minds, and some of its scripts are written otherwise. By
// it a step isn't the same one, and does the same.
func changed(r *rand.Rand, code string, version int) string {
	code = inputs.ReplaceAllStringFunc(mended.ReplaceAllString(code, ""), func(s string) string {
		if r.IntN(2) == 0 {
			return s
		}
		in := inputs.FindStringSubmatch(s)
		return fmt.Sprintf("%swith:\n%sm: \"%d\"\n%sx: ", in[1], in[2], version, in[2])
	})
	return scripts.ReplaceAllStringFunc(code, func(s string) string {
		if r.IntN(2) == 0 {
			return s
		}
		return fmt.Sprintf(`code: "calls %s v%d"`, scripts.FindStringSubmatch(s)[1], version)
	})
}

// failedInside are the runs inside one, however deep, that failed.
func (b *lab) failedInside(id string) (ids []string) {
	b.t.Helper()
	var all string
	scan(b.t, b.st, &all, `WITH RECURSIVE below (id) AS (SELECT $1::text UNION SELECT r.id FROM below b JOIN automation_runs r ON r.outer_run = b.id AND r.outer_run <> '')
		SELECT coalesce(string_agg(r.id, ' ' ORDER BY r.number), '') FROM below b JOIN automation_runs r ON r.id = b.id WHERE r.id <> $1 AND r.state = 'failed'`, id)
	return strings.Fields(all)
}

// clearsUpTo has every run go that ended no later than that one, but for keep: so
// keeping has them go, the ones that ended first before the others.
func (b *lab) clearsUpTo(last, keep string) {
	b.t.Helper()
	exec(b.t, b.st, `UPDATE automation_runs SET swept = true WHERE id <> $2 AND ended_at <= (SELECT ended_at FROM automation_runs WHERE id = $1)`, last, keep)
	exec(b.t, b.st, `DELETE FROM automation_run_log WHERE run IN (SELECT id FROM automation_runs WHERE swept)`)
	exec(b.t, b.st, `DELETE FROM automation_runs WHERE swept`)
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
		does := func(p *play, _ M) M {
			x := any("0")
			for range n {
				x = p.call("catalog do", M{"x": x})["n"]
			}
			return M{"n": x}
		}
		b.scripts.of[fmt.Sprintf("calls %d", n)] = does
		for version := 2; version < mostVersions; version++ {
			b.scripts.of[fmt.Sprintf("calls %d v%d", n, version)] = does
		}
	}
	var mu sync.Mutex
	var dice *rand.Rand
	harm := 0
	lots := map[string]lot{}
	around := map[string]string{}  // where each run stands, by the runs around it
	what := map[string]string{}    // what a key does
	because := map[string]string{} // of which run each was made, "" for none
	var place func(run string) string
	place = func(run string) string {
		mu.Lock()
		at, ok := around[run]
		mu.Unlock()
		if ok || run == "" {
			return at
		}
		var outer, path, of string
		if err := b.st.Pool().QueryRow(ctx, `SELECT outer_run, outer_path, again_of FROM automation_runs WHERE id = $1`, run).Scan(&outer, &path, &of); err != nil {
			t.Error(run, err)
		}
		if outer != "" {
			of, at = outer, place(outer)+path+">"
		} else {
			at = place(of)
		}
		mu.Lock()
		defer mu.Unlock()
		around[run], because[run] = at, of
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
		request, _, script := strings.Cut(ofVersion.ReplaceAllString(request, ""), `,"seen"`)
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
	runs, told, deepest, alones, versions, stops, before, halfway, during, clears := 0, 0, 0, 0, 0, 0, 0, 0, 0, 0
	for seed := from; seed < from+rounds; seed++ {
		r := rand.New(rand.NewPCG(uint64(seed), 49))
		b.more.Store(0)
		names, all := []string{}, []Asked{}
		var root Asked
		texts := ""
		for n := range 3 {
			m := &maker{r: r, inner: names, rich: 1 + r.IntN(5)}
			steps, first := m.line(2, nil, false)
			name := fmt.Sprintf("own.g%d-%d", seed, n)
			code := strings.ReplaceAll(innerText("", steps, "runs:\n  at-once: 20\n"), "next: a\n", "next: "+first+"\n")
			root = approved(t, b.st, name, code)
			root.Settings = b.settings()
			names, all = append(names, name), append(all, root)
			texts += name + "\n" + code + "\n"
		}
		mu.Lock()
		dice, harm = r, 0
		clear(what)
		clear(lots)
		clear(around)
		clear(because)
		mu.Unlock()
		whole := begin(t, b.st, root)
		if got := b.ends(whole); got != "done" {
			t.Fatalf("seed %d: nothing happens to it: %s\n%s\n%s", seed, got, texts, b.log(whole))
		}
		want, wants := did(), b.lastStep(whole)
		mu.Lock()
		clear(what)
		harm = 5 + r.IntN(40)
		mu.Unlock()
		id := begin(t, b.st, root)
		chain, late := []string{id}, ""
		line := []string{id} // without those by themselves
		single := []string{} // those, where they failed
		saids, stopped, cleared := map[string]Repeated{}, stops, clears
		fatal := func(format string, args ...any) {
			t.Helper()
			logs := ""
			for _, id := range chain {
				logs += id + "\n" + b.log(id) + "\n\n"
			}
			t.Fatalf("seed %d: %s\nthe runs %v, told %+v\n%s\n%s", seed, fmt.Sprintf(format, args...), chain, saids, texts, logs)
		}
		notes := func(p *RunAgain) {
			t.Helper()
			if len(p.Missing) > 0 {
				fatal("missing %v", p.Missing)
			}
			for _, x := range p.Repeated {
				saids[x.Key] = x
			}
		}
		ended := func(id string) string {
			t.Helper()
			runs++
			got := b.ends(id)
			b.settles(id) // one that was stopped leaves those inside it to end
			held(t, b.st, id)
			if got != "done" && !strings.HasPrefix(got, "failed ") && !strings.HasPrefix(got, "stopped") {
				fatal("%s", got)
			}
			return got
		}
		// passed says that another one took that one's place, that it is too old, or
		// that what it would have to know of may have gone.
		passed := func(id string, err error) (is bool) {
			t.Helper()
			var no *NoAgain
			if errors.As(err, &no) && no.Code == "log-gone" {
				scan(t, b.st, &is, `SELECT ended_at < clock_timestamp() - make_interval(secs => $2) FROM automation_runs WHERE id = $1`, id, mostAgain.Seconds())
				return is || clears > cleared
			}
			return no != nil && no.Code == "run-again"
		}
		change := func() {
			t.Helper()
			if r.IntN(3) == 0 {
				b.more.Add(1)
			}
			if n := r.IntN(len(all)); all[n].Version+1 < mostVersions && r.IntN(3) == 0 {
				versions++
				all[n] = newer(t, b.st, all[n], changed(r, all[n].Code, all[n].Version+1))
				texts += fmt.Sprintf("%s, version %d\n%s\n", all[n].Automation, all[n].Version, all[n].Code)
			}
		}
		for got := ended(id); got != "done"; {
			was := b.whole(id)
			of := id
			if r.IntN(3) == 0 {
				of = line[r.IntN(len(line))] // one before it, or one that was stopped
			}
			if in := b.failedInside(of); len(in) > 0 && r.IntN(2) == 0 {
				alone := in[r.IntN(len(in))]
				for range 1 + r.IntN(3) {
					change()
					p, err := b.plans(alone, "", r.IntN(3) == 0)
					var no *NoAgain
					if passed(alone, err) {
						break
					}
					if err != nil {
						fatal("%s by itself: %v", alone, err)
					}
					notes(p)
					if alone, err = b.presses(p); err != nil {
						fatal("%v", err)
					}
					alones++
					chain = append(chain, alone)
					// While it goes on the one around it isn't run again.
					_, err = b.plans(id, "", false)
					var ends bool
					scan(t, b.st, &ends, `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, alone)
					// But for one before it whose step it doesn't come to.
					if err == nil && !ends && of == id || err != nil && (!errors.As(err, &no) || no.Code != "run-again" || no.By.ID != alone) {
						fatal("beside %s: %v", alone, err)
					}
					if ended(alone) == "done" {
						break
					}
					single = append(single, alone)
				}
			}
			change()
			if in := b.failedInside(id); len(in) > 0 && r.IntN(6) == 0 {
				var all []string
				scan(t, b.st, &all, `SELECT array_agg(id) FROM automation_runs WHERE automation = ANY($1)`, names)
				for _, run := range all {
					place(run) // while it can be found
				}
				clears++
				b.clearsUpTo(in[r.IntN(len(in))], id)
			}
			if r.IntN(6) == 0 && late != id { // twice is more than a week
				late = id
				b.later(mostSending)
			}
			now := r.IntN(3) == 0
			p, err := b.plans(id, "", now)
			if err == nil && r.IntN(5) == 0 {
				before++
				was := p
				p, err = b.plans(id, p.Steps[r.IntN(len(p.Steps))], now)
				if log := b.log(id); err == nil && len(p.Missing) > 0 && strings.Contains(log, "kept ") && strings.Contains(log, ":2 ") {
					// Of a round before the last one it is given no values.
					p = was
				}
			}
			if err != nil {
				fatal("%v", err)
			}
			mu.Lock()
			if harm -= 4; len(chain) > 12 {
				harm = 0
			}
			mu.Unlock()
			// One inside goes on and ends after that look: nothing begins by it.
			var in []string
			scan(t, b.st, &in, `SELECT coalesce(array_agg(id ORDER BY number), '{}') FROM automation_runs WHERE id = ANY($1)`, single)
			for _, id := range line {
				in = append(in, b.failedInside(id)...)
			}
			if len(in) > 0 && r.IntN(3) == 0 {
				alone := in[r.IntN(len(in))]
				q, err := b.plans(alone, "", false)
				var no *NoAgain
				if err != nil && !passed(alone, err) {
					fatal("%s by itself: %v", alone, err)
				}
				if err == nil {
					during++
					notes(q)
					if alone, err = b.presses(q); err != nil {
						fatal("%v", err)
					}
					chain = append(chain, alone)
					if ended(alone) != "done" {
						single = append(single, alone)
					}
					if _, err = b.presses(p); !errors.As(err, &no) || no.Code != "changed" {
						fatal("%s went on meanwhile: %v", alone, err)
					}
					continue
				}
			}
			notes(p)
			next, err := b.presses(p)
			if err != nil {
				fatal("%v", err)
			}
			if b.whole(id) != was {
				fatal("the older run %s is changed", id)
			}
			chain, line = append(chain, next), append(line, next)
			if n := r.IntN(12); n < 3 {
				if n > 0 {
					halfway++
					b.is("it is on its way", `SELECT last_entry >= (SELECT number FROM automation_run_log WHERE run = $1 AND kind = 'from') + $2 OR ended_at IS NOT NULL OR waits_for <> ''
						FROM automation_runs WHERE id = $1`, next, 4+r.IntN(20))
				}
				if _, err := b.st.StopRun(ctx, next, "second"); err != nil {
					fatal("%v", err)
				}
			}
			if got = ended(next); strings.HasPrefix(got, "stopped") {
				stops++
				continue // from the same one
			}
			id = next
		}
		deepest = max(deepest, len(chain))
		is := did()
		for _, does := range slices.Sorted(maps.Keys(want)) {
			// A thing that was told is done once more, by one more key.
			more := 0
			for _, key := range is[does] {
				x, ok := saids[key]
				// Or its run was told in its place, or one that was made of which it was.
				for run, _, _ := strings.Cut(key, "/"); !ok && run != ""; run = because[run] {
					x, ok = saids[run]
				}
				if ok {
					more++
					told++
					if x.Path == "" || x.At.IsZero() {
						fatal("told %+v", x)
					}
				}
			}
			// But where one was stopped before it came to that, or nobody knows any
			// more what was done.
			if n := len(is[does]); n == 0 || n > 1+more || n < 1+more && stops == stopped && clears == cleared {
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
		if two := b.lastStep(id); wants != two {
			fatal("the last step is\n%s\nwant\n%s", two, wants)
		}
	}
	t.Logf("%d rounds, %d runs, up to %d for one; %d done twice, as told; %d by themselves, %d during a press, %d stopped, %d halfway, %d times logs cleared, %d from a step before, %d changed versions",
		rounds, runs, deepest, told, alones, during, stops, halfway, clears, before, versions)
	if rounds >= 60 && (runs < 2*rounds || told == 0 || alones == 0 || during == 0 || stops == 0 || halfway == 0 || clears == 0 || before == 0 || versions == 0) {
		t.Error("too little happens to them")
	}
}
