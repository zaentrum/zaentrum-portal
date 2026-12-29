package runner

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// A second reading of the specification: plain carries a flow out with variables
// of its own and no log. The engine, made anew from its log again and again, has
// to make the same calls at the same times and come to the same end. Both ask
// the same dice what comes of a try, whoever asks first.

type dice uint64

func (d dice) roll(what string, n int) int {
	h := fnv.New64a()
	fmt.Fprint(h, uint64(d), "|", what)
	return int((h.Sum64() >> 7) % uint64(n))
}

// fate is what comes of one try of a step.
type fate struct {
	what   string
	held   int           // how often the check before it says no
	takes  time.Duration // until something came back
	answer string        // the n of its answer, "" where it has none
}

func (d dice) fate(path string, try int, open bool) fate {
	k := fmt.Sprint(path, "#", try)
	kinds := []string{"answered", "answered", "answered", "refused", "changed", "none", "none", "none", "silent", "large"}
	if !open {
		kinds = append(kinds, "plan refused", "plan none")
	}
	return fate{
		what:   kinds[d.roll(k+"what", len(kinds))],
		held:   max(0, d.roll(k+"held", 6)-3),
		takes:  time.Duration(d.roll(k+"takes", 40)) * time.Second,
		answer: []string{fmt.Sprint(d.roll(k+"n", 12)), "null", fmt.Sprint(d.roll(k+"n", 1000)), "", "[]"}[d.roll(k+"answer", 5)],
	}
}

// plainFlow is a random flow of what plain has a reading of.
func plainFlow(r *rand.Rand) flow.Definition {
	n := 2 + r.IntN(5)
	id := func() string { return fmt.Sprintf("s%d", r.IntN(n)) }
	one := func(of ...any) any { return of[r.IntN(len(of))] }
	steps := []any{}
	for i := range n {
		s := flow.M{"id": fmt.Sprintf("s%d", i)}
		exit := func(name string, among int) {
			if r.IntN(among) > 0 {
				s[name] = id()
			}
		}
		switch k := r.IntN(8); {
		case k < 5:
			s["kind"], s["command"] = "action", "catalog do"
			if r.IntN(2) == 0 {
				s["with"] = flow.M{"x": one("{"+id()+".n}", "v {"+id()+".n}", "{"+id()+".reason}", 3.0)}
			}
			if r.IntN(3) == 0 {
				s["limit"] = one("50s", "4m", "3d")
			}
			if r.IntN(2) == 0 {
				s["retry"] = flow.M{"times": float64(1 + r.IntN(6)), "wait": one("1m", "1d"), "longest": one("3m", "2d")}
			}
			if r.IntN(4) == 0 {
				s["until-done"] = true
			}
			exit("next", 6)
			exit("failed", 3)
			exit("late", 3)
		case k < 7:
			s["kind"], s["value"] = "choose", "{"+id()+".n}"
			s["cases"] = []any{flow.M{"name": "big", "least": 5.0, "next": id()}, flow.M{"name": "none", "set": false, "next": id()}}
			exit("otherwise", 4)
		default:
			s["kind"], s["for"] = "wait", "1m"
			exit("next", 6)
		}
		steps = append(steps, s)
	}
	return flow.M{"flow": 1.0, "title": "x", "steps": steps, "starts": []any{flow.M{"id": "by-hand", "kind": "hand", "next": "s0"}}}
}

type sent struct {
	key, with string
	at        time.Duration // since the run began
}

// plain is the calls a flow makes until it ends or made most, and its end.
func plain(def flow.Definition, d dice, most int) (calls []sent, end string) {
	const sixDays = 6 * 24 * time.Hour
	steps := map[string]flow.M{}
	for _, x := range def["steps"].([]any) {
		steps[x.(flow.M)["id"].(string)] = x.(flow.M)
	}
	now, id, last, straight := time.Duration(0), "s0", "", 0
	visits, answers, reasons := map[string]int{}, map[string]string{}, map[string]string{}
	long := func(x any) time.Duration {
		text := x.(string)
		var n time.Duration
		fmt.Sscanf(text, "%d", &n)
		return n * map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'd': 24 * time.Hour}[text[len(text)-1]]
	}
	there := func(n string) bool { return n != "" && n != "null" }
	// input is a value as it is sent, false where it is missing.
	input := func(x any) (string, bool) {
		text, ok := x.(string)
		if !ok {
			return fmt.Sprint(x), true
		}
		text, inText := strings.CutPrefix(text, "v ")
		of, what, _ := strings.Cut(strings.Trim(text, "{}"), ".")
		if what == "reason" {
			return `"` + reasons[of] + `"`, reasons[of] != ""
		}
		n := answers[of]
		if inText {
			return `"v ` + n + `"`, there(n)
		}
		return n, there(n) && n != "[]"
	}
	for total := 0; ; total++ {
		switch {
		case id == "" && last != "":
			return calls, "failed " + last
		case id == "":
			return calls, "done"
		case straight >= 1000 || total > 5000 || len(calls) >= most:
			return calls, "cut"
		}
		s := steps[id]
		leave := func(exit, reason string) {
			if last = reason; reason != "" {
				reasons[id] = reason
			}
			id, _ = s[exit].(string)
		}
		straight++
		visits[id]++
		if s["kind"] == "wait" {
			now, straight = now+time.Minute, 0
			leave("next", "")
			continue
		}
		if s["kind"] == "choose" {
			of, _, _ := strings.Cut(strings.Trim(s["value"].(string), "{}"), ".")
			cases, n := s["cases"].([]any), answers[of]
			var number int
			_, err := fmt.Sscan(n, &number)
			last = ""
			switch {
			case !there(n):
				id, _ = cases[1].(flow.M)["next"].(string)
			case err == nil && number >= 5:
				id, _ = cases[0].(flow.M)["next"].(string)
			default:
				id, _ = s["otherwise"].(string)
			}
			continue
		}

		path, with, ok := fmt.Sprint(id, ":", visits[id]), "{}", true
		if w, has := s["with"].(flow.M); has {
			with, ok = input(w["x"])
			with = `{"x":` + with + `}`
		}
		delete(answers, id)
		delete(reasons, id)
		if !ok {
			leave("failed", "value-missing")
			continue
		}
		limited, late := s["limit"] != nil, time.Duration(0)
		if limited {
			late = now + long(s["limit"])
		}
		over := func() bool { return limited && now >= late }
		unanswered := func() { // the step ends, and nobody knows what was done
			if over() {
				leave("late", "no-answer")
			} else {
				leave("failed", "no-answer")
			}
		}
		// Of the number: is it to be sent again, when was it sent first, and has it
		// had a try whose answer nobody knows.
		number, open, first, lost := 0, false, time.Duration(-1), false
	tries:
		for try := 1; ; try++ {
			if over() || open && first >= 0 && now >= first+sixDays {
				unanswered()
				break
			}
			f := d.fate(path, try, open)
			from, reason := now, "no-answer"
			if !strings.HasPrefix(f.what, "plan") && !open {
				number, open, first, lost = number+1, true, -1, false
			}
			switch f.what {
			case "plan refused":
				now, reason = now+f.takes, "refused"
			case "plan none":
				now += f.takes
			case "silent":
				now += f.takes
				from = now
			default:
				if first < 0 {
					first = now
				}
				calls = append(calls, sent{fmt.Sprintf("r1/%s/%d", path, number), with, now})
				now += f.takes
			}
			switch f.what {
			case "answered":
				answers[id] = f.answer
				if s["until-done"] == true {
					if over() {
						unanswered()
						break tries
					}
					now, straight = now+10*time.Minute, 0
					switch d.roll(path+"end", 3) {
					case 1:
						leave("failed", "refused")
						break tries
					case 2:
						leave("late", "no-answer")
						break tries
					}
				}
				leave("next", "")
				break tries
			case "large":
				leave("failed", "answer-too-large")
				break tries
			case "none":
				lost = true
			case "refused":
				if lost {
					// It says nothing of the try before, which may have been done.
					unanswered()
					break tries
				}
				open, reason = false, "refused"
			case "changed":
				open, reason = false, "selection-changed"
			}

			more, pause := false, time.Duration(0)
			if retry, ok := s["retry"].(flow.M); ok {
				more, pause = try <= int(retry["times"].(float64)), long(retry["wait"])
				for range try - 1 {
					pause *= 2
				}
				pause = min(pause, long(retry["longest"]))
			} else if reason == "no-answer" && try <= 2 {
				more, pause = true, []time.Duration{time.Minute, 5 * time.Minute}[try-1]
			}
			due := from + pause
			switch {
			case over() && (more || reason == "no-answer"):
				leave("late", "no-answer")
				break tries
			case !more, open && first >= 0 && due >= first+sixDays:
				leave("failed", reason)
				break tries
			case limited:
				due = min(due, late)
			}
			now = max(now, due)
		}
	}
}

// carried is the calls the engine makes of the same flow, and its end. It is
// taken up from its log at any moment, and paused at some.
func carried(g *rig, d dice, r *rand.Rand, most int) (calls []sent, end string) {
	g.t.Helper()
	began, tries, helds := g.now, map[string]int{}, map[string]int{}
	fates := map[string]fate{}
	again := func() { g.run = g.again() }
	for len(g.log) < 200 && len(calls) < most {
		if r.IntN(3) > 0 {
			again()
		}
		if r.IntN(8) == 0 && g.run.State.Ended == "" {
			g.write(Paused())
			again()
			g.write(Resumed())
		}
		a := g.next()
		switch a.Do {
		case Nothing:
			return calls, strings.TrimSpace(g.run.State.Ended + " " + g.run.State.Reason)
		case Write:
			g.write(a.Entries...)
		case AskPlace:
			g.write(Entry{Kind: kindPlace})
		case Wait:
			g.now = a.Until
		case Follow:
			if !a.Begun {
				g.write(g.run.Following(time.Hour, g.now))
				g.now = g.now.Add(10 * time.Minute)
				continue
			}
			entries, err := g.run.Followed(Outcome{Kind: []Came{Answered, Refused, NoAnswer}[d.roll(a.Path+"end", 3)], Answer: `{"n":999}`}, g.load)
			if err != nil {
				g.t.Fatal(err)
			}
			g.write(entries...)
		case Call, Again:
			k := fmt.Sprint(a.Path, "#", tries[a.Path]+1)
			f, ok := fates[k]
			if !ok {
				f = d.fate(a.Path, tries[a.Path]+1, a.Do == Again)
				fates[k] = f
			}
			if a.Do == Call && strings.HasPrefix(f.what, "plan") {
				o := Outcome{Plan: true, Sent: g.now}
				if f.what == "plan refused" {
					o.Kind = Refused
				}
				tries[a.Path]++
				g.now = g.now.Add(f.takes)
				g.came(o)
				continue
			}
			with := a.Request
			if a.Do == Call {
				with = a.With
				e, _ := g.run.Ready(a.Key, "{}", with)
				g.write(e)
			} else {
				g.write(a.Entries...)
			}
			if helds[k] < f.held && r.IntN(2) == 0 {
				helds[k]++
				g.came(Outcome{Kind: Held})
				continue
			}
			tries[a.Path]++
			if f.what != "silent" {
				calls = append(calls, sent{a.Key, with, g.now.Sub(began)})
			}
			g.now = g.now.Add(f.takes)
			switch f.what {
			case "none":
				if r.IntN(2) == 0 {
					again() // it ended with the call on its way
				} else {
					g.came(Outcome{Kind: NoAnswer})
				}
			case "silent":
				g.came(Outcome{Kind: Silent})
			case "answered":
				o := Outcome{Kind: Answered, Answer: `{"n":` + f.answer + `}`}
				if f.answer == "" {
					o.Answer = `{"other":1}`
				}
				g.came(o)
			case "large":
				g.came(Outcome{Kind: TooLarge})
			case "refused":
				g.came(Outcome{Kind: Refused, Code: "no"})
			case "changed":
				g.came(Outcome{Kind: Refused, Code: selectionChanged})
			}
		}
	}
	return calls, "cut"
}

func TestAgainstAPlainReading(t *testing.T) {
	ends, all := map[string]int{}, 0
	for seed := range uint64(600) {
		r, d := rand.New(rand.NewPCG(seed, 4242)), dice(seed)
		def := plainFlow(r)
		want, wantEnd := plain(def, d, 30)
		g := newRig(t, def, nil, nil)
		got, end := carried(g, d, r, 30)
		if end == "cut" || wantEnd == "cut" || end == "failed over-limit" {
			// One of them stopped before the other: as far as both came.
			n := min(len(got), len(want))
			got, want, end, wantEnd = got[:n], want[:n], "cut", "cut"
		}
		ends[end]++
		all += len(got)
		if end != wantEnd || !slices.Equal(got, want) {
			t.Fatalf("seed %d\n%s\nthe engine: %s %v\nplainly:    %s %v\n%s", seed, flow.Write(def), end, got, wantEnd, want, g.lines())
		}
	}
	t.Logf("%d calls, %v", all, ends)
	if ends["done"] < 50 || ends["failed no-answer"] < 50 {
		t.Errorf("too few came to an end: %v", ends)
	}
}
