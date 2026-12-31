package runner

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// rig carries a run out by hand: its log and its clock are the test's.
type rig struct {
	t     testing.TB
	run   *Run
	now   time.Time
	log   []store.RunEntry
	texts map[string]string
	// from is where what came last began.
	from    int
	scripts *programs
}

var rigTime = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// sampleCommands are what the approval kept: catalog's say what their answers
// hold, example's mute one doesn't, and person's holds data about a person.
var sampleCommands = map[string]flow.Command{
	"catalog list": {Data: []string{"title"}}, "catalog do": {Data: []string{}},
	"example mute": {}, "example items": {Data: []string{"title"}}, "example people": {Data: []string{"person"}},
}

// flowText is a definition by its steps.
func flowText(steps string, more ...string) string {
	return "flow: 1\ntitle: sample\n" + strings.Join(more, "") + "\nstarts:\n  - id: by-hand\n    kind: hand\n    next: a\n\nsteps:\n" + steps
}

func parsed(t testing.TB, code string) flow.Definition {
	t.Helper()
	d, _, err := flow.Parse(code)
	if err != nil {
		t.Fatalf("%v in\n%s", err, code)
	}
	return d
}

func newRig(t testing.TB, d flow.Definition, input, settings M) *rig {
	t.Helper()
	g := &rig{t: t, now: rigTime, texts: map[string]string{}, run: NewRun("r1", NewFlow(d, sampleCommands), time.UTC)}
	first := Entry{Kind: kindStart, Start: "by-hand", Next: g.run.Flow.starts["by-hand"]["next"].(string)}
	first.keep(map[string]string{partInput: written(orEmpty(input)), partSettings: written(orEmpty(settings))})
	g.write(first)
	return g
}

func (g *rig) load(entry int, part string) (string, error) {
	text, ok := g.texts[fmt.Sprint(entry, "/", part)]
	if !ok {
		return "", fmt.Errorf("entry %d has no %s", entry, part)
	}
	return text, nil
}

// again is the run as its log alone has it.
func (g *rig) again() *Run {
	g.t.Helper()
	r := NewRun(g.run.ID, g.run.Flow, g.run.Zone)
	for _, x := range g.log {
		x.Texts = nil
		if err := r.take(x); err != nil {
			g.t.Fatal(err)
		}
	}
	return r
}

// write writes entries as the runner does, and holds the state to the log's.
func (g *rig) write(entries ...Entry) {
	g.t.Helper()
	stored, row, err := g.run.add(entries, g.now)
	if err != nil {
		g.t.Fatal(err)
	}
	g.from = len(g.log)
	for _, x := range stored {
		for part, text := range x.Texts {
			g.texts[fmt.Sprint(x.Number, "/", part)] = text
		}
		g.log = append(g.log, x)
	}
	is := g.again()
	if !reflect.DeepEqual(is.State, g.run.State) {
		g.t.Fatalf("after %s the log says\n%+v\nand the runner had\n%+v", g.lines(), is.State, g.run.State)
	}
	if got := is.row(); !reflect.DeepEqual(got, row) {
		g.t.Fatalf("after %s the row is %+v, the log says %+v", g.lines(), row, got)
	}
}

func (g *rig) next() Action {
	g.t.Helper()
	a, err := g.run.Next(g.now, g.load)
	if err != nil {
		g.t.Fatalf("%v after %s", err, g.lines())
	}
	return a
}

// lines is the log in short.
func (g *rig) lines() string {
	out := []string{}
	for _, x := range g.log {
		e, _ := entryOf(x)
		s := x.Kind
		for _, more := range []string{e.Path, e.Came, e.Exit, e.State, e.Reason} {
			if more != "" {
				s += " " + more
			}
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// on goes on until the run needs something from outside: a call, the end of an
// action, a time, or nothing any more. Places are there at once.
func (g *rig) on() Action {
	g.t.Helper()
	for range 10_000 {
		a := g.next()
		switch a.Do {
		case Write:
			g.write(a.Entries...)
		case AskPlace:
			g.write(Entry{Kind: kindPlace})
		case Script:
			g.script()
		default:
			return a
		}
	}
	g.t.Fatalf("no end after %d entries", len(g.log))
	return Action{}
}

// call takes the next call, which has to be there, to what came of it.
func (g *rig) call(o Outcome) Action {
	g.t.Helper()
	a := g.on()
	if a.Do == Wait && !a.Until.IsZero() {
		g.now = a.Until
		a = g.on()
	}
	g.send(a, o)
	return a
}

func (g *rig) send(a Action, o Outcome) {
	g.t.Helper()
	switch a.Do {
	case Call:
		if !o.Plan {
			e, ok := g.run.Ready(a.Key, `{"count":1}`, `{"with":`+a.With+`}`)
			g.write(e)
			if !ok {
				return
			}
		}
	case Again:
		g.write(a.Entries...)
	default:
		g.t.Fatalf("no call but %+v after %s", a, g.lines())
	}
	g.came(o)
}

func (g *rig) came(o Outcome) {
	g.t.Helper()
	entries, err := g.run.Came(o, g.now, g.load)
	if err != nil {
		g.t.Fatal(err)
	}
	if len(entries) > 0 {
		g.write(entries...)
	}
}

// ends goes on to the end and answers its state and reason.
func (g *rig) ends() string {
	g.t.Helper()
	if a := g.on(); a.Do != Nothing {
		g.t.Fatalf("no end but %+v after %s", a, g.lines())
	}
	return strings.TrimSpace(g.run.State.Ended + " " + g.run.State.Reason)
}

func (g *rig) count(kind string) (n int) {
	for _, x := range g.log {
		if x.Kind == kind {
			n++
		}
	}
	return n
}

const oneAction = "  - id: a\n    kind: action\n    command: catalog do\n"

// The table What follows, row by row.
func TestWhatFollows(t *testing.T) {
	const retry = "    retry:\n      times: 3\n      wait: 2m\n      longest: 5m\n"
	ok, no, none := Outcome{Kind: Answered, Answer: `{"n":1}`}, Outcome{Kind: Refused, Code: "not-now"}, Outcome{Kind: NoAnswer}
	changed := Outcome{Kind: Refused, Code: "selection-changed"}
	plan := func(o Outcome) Outcome { o.Plan = true; return o }
	type try struct {
		o      Outcome
		after  time.Duration // since the one before
		number int
	}
	for _, c := range []struct {
		name, more string
		tries      []try
		ends       string
	}{
		{"answered", "", []try{{ok, 0, 1}}, "done"},
		{"refused", "", []try{{no, 0, 1}}, "failed refused"},
		{"selection changed", "", []try{{changed, 0, 1}}, "failed selection-changed"},
		{"no answer, then one", "", []try{{none, 0, 1}, {ok, time.Minute, 1}}, "done"},
		{"no answer", "", []try{{none, 0, 1}, {none, time.Minute, 1}, {none, 5 * time.Minute, 1}}, "failed no-answer"},
		{"no answer, then refused", "", []try{{none, 0, 1}, {no, time.Minute, 1}}, "failed no-answer"},
		{"no answer, then gone", "", []try{{none, 0, 1}, {Outcome{Kind: Never, Reason: refused}, time.Minute, 1}}, "failed no-answer"},
		{"no answer, then changed", "", []try{{none, 0, 1}, {Outcome{Kind: Never, Reason: commandChanged}, time.Minute, 1}}, "failed command-changed"},
		{"no plan", "", []try{{plan(none), 0, 1}, {plan(none), time.Minute, 1}, {plan(none), 5 * time.Minute, 1}}, "failed no-answer"},
		{"no plan, then one", "", []try{{plan(none), 0, 1}, {ok, time.Minute, 1}}, "done"},
		{"a plan refused", "", []try{{plan(no), 0, 1}}, "failed refused"},
		{"too large", retry, []try{{Outcome{Kind: TooLarge}, 0, 1}}, "failed answer-too-large"},
		{"changed", retry, []try{{Outcome{Kind: Never, Reason: commandChanged}, 0, 1}}, "failed command-changed"},
		{"retry, refused", retry, []try{{no, 0, 1}, {changed, 2 * time.Minute, 2}, {no, 4 * time.Minute, 3}, {no, 5 * time.Minute, 4}}, "failed refused"},
		{"retry, no answer", retry, []try{{none, 0, 1}, {none, 2 * time.Minute, 1}, {none, 4 * time.Minute, 1}, {none, 5 * time.Minute, 1}}, "failed no-answer"},
		// A refusal says nothing of the try before it: no new number, whatever retry says.
		{"retry, both", retry, []try{{none, 0, 1}, {no, 2 * time.Minute, 1}}, "failed no-answer"},
		{"retry, both, unread between", retry, []try{{none, 0, 1}, {Outcome{Kind: Silent}, 2 * time.Minute, 1}, {no, 4 * time.Minute, 1}}, "failed no-answer"},
		{"retry, both, of another number", retry, []try{{no, 0, 1}, {plan(none), 2 * time.Minute, 2}, {no, 4 * time.Minute, 2}, {ok, 5 * time.Minute, 3}}, "done"},
		{"retry, both, the second number", retry, []try{{no, 0, 1}, {none, 2 * time.Minute, 2}, {no, 4 * time.Minute, 2}}, "failed no-answer"},
		{"retry, no answer, then a changed selection", retry, []try{{none, 0, 1}, {changed, 2 * time.Minute, 1}, {no, 4 * time.Minute, 2}, {ok, 5 * time.Minute, 3}}, "done"},
		{"the declaration unread", "", []try{{Outcome{Kind: Silent}, 0, 1}, {Outcome{Kind: Silent}, time.Minute, 1}, {ok, 5 * time.Minute, 1}}, "done"},
		{"retry, as it is without wait", "    retry:\n      times: 2\n", []try{{no, 0, 1}, {no, time.Minute, 2}, {no, 2 * time.Minute, 3}}, "failed refused"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newRig(t, parsed(t, flowText(oneAction+c.more)), nil, nil)
			keys := map[int]string{}
			for i, x := range c.tries {
				before := g.now
				a := g.call(x.o)
				if got := g.now.Sub(before); got != x.after {
					t.Errorf("try %d after %s, want %s", i+1, got, x.after)
				}
				if want := fmt.Sprintf("r1/a:1/%d", x.number); a.Key != want || a.Number != x.number {
					t.Errorf("try %d has the key %s, want %s", i+1, a.Key, want)
				}
				if a.Do == Again && a.Request != `{"with":{}}` {
					t.Errorf("sent again as %s", a.Request)
				}
				keys[a.Number] = a.Key
			}
			if got := g.ends(); got != c.ends {
				t.Errorf("%s, want %s: %s", got, c.ends, g.lines())
			}
		})
	}
}

// A run taken up again after its request was written: nobody knows whether it
// was sent, and it is sent again as it was, a minute after.
func TestTakenUpInACall(t *testing.T) {
	g := newRig(t, parsed(t, flowText(oneAction)), nil, nil)
	a := g.on()
	e, _ := g.run.Ready(a.Key, "", "the request")
	g.write(e)
	g.run = g.again()
	g.now = g.now.Add(20 * time.Second)
	b := g.on()
	if b.Do != Wait || !b.Until.Equal(rigTime.Add(time.Minute)) {
		t.Fatalf("%+v", b)
	}
	if row := g.run.State.Row(); row.State != "waiting" || row.WaitsFor != "clock" || row.Place {
		t.Errorf("between two tries: %+v", row)
	}
	// Hours later it is not waited for again.
	g.now = g.now.Add(5 * time.Hour)
	if b = g.on(); b.Do != Again || b.Request != "the request" || b.Key != a.Key {
		t.Fatalf("%+v", b)
	}
	g.send(b, Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "done" {
		t.Error(got)
	}

	// The try whose answer was never written is one nobody knows of: a refusal
	// after it ends the step, and stands in the log.
	for _, late := range []bool{false, true} {
		g = newRig(t, parsed(t, flowText(oneAction+"    limit: 10m\n    retry:\n      times: 5\n")), nil, nil)
		a = g.on()
		e, _ = g.run.Ready(a.Key, "", "the request")
		g.write(e)
		g.run = g.again()
		if b = g.on(); b.Do != Wait {
			t.Fatalf("%+v", b)
		}
		g.now = b.Until
		b = g.on()
		g.write(b.Entries...)
		if late {
			g.now = b.Late
		}
		g.came(Outcome{Kind: Refused, Code: "busy", Details: "not now"})
		was, _ := entryOf(g.log[len(g.log)-2])
		if was.Came != cameRefused || was.Code != "busy" || was.Details != "not now" {
			t.Errorf("the log has %+v", was)
		}
		if got := g.ends(); got != "failed no-answer" || (g.run.State.Exit.Name == "late") != late {
			t.Errorf("late %v: %s by %s", late, got, g.run.State.Exit.Name)
		}
	}
}

// Six days are counted from the first time the request was sent.
func TestSixDays(t *testing.T) {
	g := newRig(t, parsed(t, flowText(oneAction+"    retry:\n      times: 10\n      wait: 1d\n      longest: 1d\n")), nil, nil)
	first := g.on()
	g.now = g.now.Add(time.Hour)
	g.send(first, Outcome{Kind: NoAnswer})
	began, sent := g.now, 1
	for {
		a := g.on()
		if a.Do == Nothing {
			break
		}
		g.now = a.Until
		g.run = g.again() // a restart changes nothing
		if a = g.on(); a.Do == Nothing {
			break
		}
		g.send(a, Outcome{Kind: NoAnswer})
		sent++
		if g.now.Sub(began) >= 6*24*time.Hour {
			t.Fatalf("sent %s after the first time", g.now.Sub(began))
		}
	}
	if sent != 6 || g.run.State.Reason != noAnswer {
		t.Errorf("sent %d times, then %s", sent, g.run.State.Reason)
	}

	// Paused for a week in between: never sent again.
	g = newRig(t, parsed(t, flowText(oneAction)), nil, nil)
	g.call(Outcome{Kind: NoAnswer})
	g.write(Paused())
	if a := g.next(); a.Do != Wait || !a.Until.IsZero() {
		t.Fatalf("paused: %+v", a)
	}
	g.now = g.now.Add(7 * 24 * time.Hour)
	g.write(Resumed())
	if got := g.ends(); got != "failed no-answer" || g.count(kindAgain) != 0 {
		t.Errorf("%s: %s", got, g.lines())
	}

	// Nothing was sent as the declaration couldn't be read: there is no first time.
	g = newRig(t, parsed(t, flowText(oneAction+"    retry:\n      times: 2\n      wait: 7d\n      longest: 7d\n")), nil, nil)
	g.call(Outcome{Kind: Silent})
	g.call(Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "done" || g.now.Sub(rigTime) != 7*24*time.Hour {
		t.Errorf("%s after %s", got, g.now.Sub(rigTime))
	}

	// The check before the pass said no, twice: nothing was sent, and nothing counts.
	g = newRig(t, parsed(t, flowText(oneAction)), nil, nil)
	g.call(Outcome{Kind: Held})
	g.now = g.now.Add(5 * time.Second)
	g.call(Outcome{Kind: Held})
	g.write(Paused())
	g.now = g.now.Add(8 * 24 * time.Hour)
	g.write(Resumed())
	if a := g.call(Outcome{Kind: Answered, Answer: "{}"}); a.Do != Again || a.Number != 1 {
		t.Errorf("%+v", a)
	}
	if got := g.ends(); got != "done" {
		t.Error(got)
	}
}

// A limit runs from when the step began, whatever the time was spent with.
func TestLimit(t *testing.T) {
	d := parsed(t, flowText(oneAction+"    limit: 3m\n    late: b\n  - id: b\n    kind: end\n    outcome: failed\n    reason: refused\n"))
	late := func(name string, g *rig) {
		t.Helper()
		if got := g.ends(); got != "failed refused" || g.run.State.Reasons["a"] != noAnswer || g.run.State.Exit.Name != "late" {
			t.Errorf("%s: %s: %s", name, got, g.lines())
		}
	}
	over := rigTime.Add(3 * time.Minute)

	g := newRig(t, d, nil, nil)
	g.call(Outcome{Kind: NoAnswer})
	g.call(Outcome{Kind: NoAnswer})
	if a := g.on(); a.Do != Wait || !a.Until.Equal(over) || !g.run.State.Row().Until.Equal(over) {
		t.Fatalf("in a pause: %+v", a)
	}
	g.now = over
	late("in a pause", g)

	g = newRig(t, d, nil, nil)
	a := g.on()
	if !a.Late.Equal(over) {
		t.Fatalf("a call ends at %s", a.Late)
	}
	g.now = over
	g.send(a, Outcome{Kind: NoAnswer, Plan: true, Sent: rigTime})
	late("in a plan", g)

	g = newRig(t, d, nil, nil)
	a = g.on()
	e, _ := g.run.Ready(a.Key, "", "x")
	g.write(e)
	g.now = over
	g.came(Outcome{Kind: NoAnswer})
	late("in a call", g)

	g = newRig(t, d, nil, nil)
	g.call(Outcome{Kind: NoAnswer})
	g.now = rigTime.Add(time.Minute)
	for a = g.next(); a.Do == Write; a = g.next() {
		g.write(a.Entries...)
	}
	if a.Do != AskPlace || !a.Until.Equal(over) {
		t.Fatalf("waiting for a place: %+v", a)
	}
	g.now = over
	late("while it waits for a place", g)

	g = newRig(t, d, nil, nil)
	g.call(Outcome{Kind: NoAnswer})
	g.write(Paused())
	g.now = over.Add(time.Hour)
	if a = g.next(); a.Do != Wait {
		t.Fatalf("paused: %+v", a)
	}
	g.write(Resumed())
	late("paused", g)

	// Thirty days are the most, also where the limit is a value.
	for limit, want := range map[string]string{"30d": "", "31d": "over-limit"} {
		g = newRig(t, parsed(t, flowText(oneAction+"    limit: \"{setting.limit}\"\n")), nil, M{"limit": limit})
		if a = g.on(); (a.Do == Call) != (want == "") || g.run.State.Reason != want {
			t.Errorf("a limit of %s: %+v %s", limit, a, g.lines())
		}
	}

	// An answer that came is one, however late it is written.
	g = newRig(t, d, nil, nil)
	a = g.on()
	e, _ = g.run.Ready(a.Key, "", "x")
	g.write(e)
	g.now = over.Add(time.Second)
	g.came(Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "done" {
		t.Error(got)
	}
}

func TestUntilDone(t *testing.T) {
	steps := oneAction + "    until-done: true\n    next: b\n  - id: b\n    kind: choose\n    value: \"{a.job}\"\n    cases:\n      - name: seven\n        is: [7]\n        next: c\n" +
		"    otherwise: d\n  - id: c\n    kind: end\n    outcome: done\n  - id: d\n    kind: end\n    outcome: failed\n    reason: script-error\n"
	began := func() *rig {
		g := newRig(t, parsed(t, flowText(steps)), nil, nil)
		g.call(Outcome{Kind: Answered, Answer: `{"job":7}`})
		a := g.on()
		if a.Do != Follow || a.Begun {
			t.Fatalf("%+v", a)
		}
		g.write(g.run.Following(time.Hour, g.now))
		if a = g.on(); a.Do != Follow || !a.Begun || !a.Until.Equal(g.now.Add(time.Hour)) {
			t.Fatalf("%+v", a)
		}
		if row := g.run.State.Row(); row.WaitsFor != "action" || row.Place || row.State != "waiting" {
			t.Fatalf("%+v", row)
		}
		if n := g.run.State.Straight; n != 0 {
			t.Errorf("%d steps without a wait, and it waits", n)
		}
		return g
	}
	for _, kind := range []Came{Held, Silent} {
		g := began()
		if entries, err := g.run.Followed(Outcome{Kind: kind}, g.load); err == nil {
			t.Errorf("outcome %d ends the wait: %+v", kind, entries)
		}
	}
	for want, o := range map[string]Outcome{
		"done":                    {Kind: Answered, Answer: `{"state":"done"}`},
		"failed refused":          {Kind: Refused, Answer: `{"state":"failed"}`},
		"failed no-answer":        {Kind: NoAnswer},
		"failed answer-too-large": {Kind: TooLarge},
	} {
		g := began()
		entries, err := g.run.Followed(o, g.load)
		if err != nil {
			t.Fatal(err)
		}
		g.write(entries...)
		if got := g.ends(); got != want {
			t.Errorf("%s, want %s: %s", got, want, g.lines())
		}
	}

	// The step's limit bounds the wait, and not the command's; where it is over
	// before the wait began, there is none.
	d := parsed(t, flowText(oneAction+"    until-done: true\n    limit: 20m\n"))
	g := newRig(t, d, nil, nil)
	g.call(Outcome{Kind: Answered, Answer: "{}"})
	g.now = g.now.Add(5 * time.Minute)
	g.write(g.run.Following(time.Hour, g.now))
	if a := g.on(); a.Do != Follow || !a.Until.Equal(rigTime.Add(20*time.Minute)) {
		t.Errorf("%+v", a)
	}
	g = newRig(t, d, nil, nil)
	a := g.on()
	e, _ := g.run.Ready(a.Key, "", "x")
	g.write(e)
	g.now = rigTime.Add(20 * time.Minute)
	g.came(Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "failed no-answer" || g.run.State.Exit.Name != "late" || g.count(kindFollow) != 0 {
		t.Errorf("%s: %s", got, g.lines())
	}
}

func TestWaits(t *testing.T) {
	steps := "  - id: a\n    kind: wait\n    %s\n    next: b\n  - id: b\n    kind: end\n    outcome: done\n"
	for _, c := range []struct {
		field, zone string
		want        time.Time
	}{
		{"for: 5m", "", rigTime.Add(5 * time.Minute)},
		{"for: \"{setting.wait}\"", "", rigTime.Add(2 * time.Hour)},
		{"for: 999999d", "", rigTime.Add(36500 * 24 * time.Hour)},
		{"until: \"22:00\"", "", rigTime.Add(13 * time.Hour)},
		{"until: \"09:00\"", "", rigTime.Add(24 * time.Hour)},
		{"until: \"{setting.at}\"", "Europe/Zurich", rigTime.Add(30 * time.Minute)},
	} {
		g := newRig(t, parsed(t, flowText(fmt.Sprintf(steps, c.field))), nil, M{"wait": "2h", "at": "10:30"})
		g.run.Zone = zoneOf(t, c.zone)
		a := g.on()
		if a.Do != Wait || !a.Until.Equal(c.want) {
			t.Fatalf("%s: %+v, want %s", c.field, a, c.want)
		}
		if row := g.run.State.Row(); row.Place || row.WaitsFor != "clock" || !row.Until.Equal(c.want) {
			t.Errorf("%s: %+v", c.field, row)
		}
		// Paused past its end, it goes on at once.
		g.write(Paused())
		g.now = c.want.Add(time.Minute)
		g.write(Resumed())
		if got := g.ends(); got != "done" {
			t.Errorf("%s: %s", c.field, got)
		}
	}
	for field, want := range map[string]string{
		"for: \"{setting.none}\"":   "failed value-missing",
		"for: \"{setting.at}\"":     "failed not-declared",
		"until: \"{setting.wait}\"": "failed not-declared",
	} {
		g := newRig(t, parsed(t, flowText(fmt.Sprintf(steps, field))), nil, M{"wait": "2h", "at": "10:30"})
		if got := g.ends(); got != want {
			t.Errorf("%s: %s, want %s", field, got, want)
		}
	}
}

func TestLimitsOfARun(t *testing.T) {
	// 1,000 steps without a wait.
	turn := "  - id: a\n    kind: choose\n    value: 1\n    cases:\n      - name: one\n        is: [1]\n        next: a\n"
	g := newRig(t, parsed(t, flowText(turn)), nil, nil)
	light := func() string { // without the comparison at every entry
		for {
			a := g.next()
			switch a.Do {
			case AskPlace:
				a.Entries = []Entry{{Kind: kindPlace}}
			case Wait:
				g.now = a.Until
				continue
			case Nothing:
				return g.run.State.Ended + " " + g.run.State.Reason
			}
			stored, _, err := g.run.add(a.Entries, g.now)
			if err != nil {
				t.Fatal(err)
			}
			g.log = append(g.log, stored...)
		}
	}
	if got := light(); got != "failed over-limit" || g.run.State.Steps != 1000 {
		t.Errorf("%s after %d steps", got, g.run.State.Steps)
	}
	// 100,000 in all, with a wait in between.
	turn = "  - id: a\n    kind: wait\n    for: 1s\n    next: a\n"
	g = newRig(t, parsed(t, flowText(turn)), nil, nil)
	if got := light(); got != "failed over-limit" || g.run.State.Steps != 100_000 {
		t.Errorf("%s after %d steps", got, g.run.State.Steps)
	}
}

func TestCampaign(t *testing.T) {
	steps := oneAction + "    progress:\n      done: \"{a.done}\"\n      of: \"{a.of}\"\n"
	for answer, want := range map[string]string{
		`{"done":5,"of":5}`: "done", `{"done":6,"of":5}`: "done", `{"done":4,"of":5}`: "failed ended-early",
		`{"of":5}`: "failed ended-early", `{"done":"5","of":5}`: "failed ended-early",
	} {
		g := newRig(t, parsed(t, flowText(steps, "campaign: true\n")), nil, nil)
		g.call(Outcome{Kind: Answered, Answer: answer})
		if got := g.ends(); got != want {
			t.Errorf("%s: %s, want %s", answer, got, want)
		}
	}
	g := newRig(t, parsed(t, flowText(oneAction, "campaign: true\n")), nil, nil)
	g.call(Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "done" {
		t.Errorf("without a progress: %s", got)
	}
}

// A changed command ends the run, whichever step its exit names.
func TestCommandChangedEndsTheRun(t *testing.T) {
	d := parsed(t, flowText(oneAction+"    failed: b\n  - id: b\n    kind: end\n    outcome: done\n"))
	for _, plan := range []bool{true, false} {
		g := newRig(t, d, nil, nil)
		g.call(Outcome{Kind: Never, Reason: commandChanged, Plan: plan})
		if got := g.ends(); got != "failed command-changed" {
			t.Errorf("plan %v: %s", plan, got)
		}
		g = newRig(t, d, nil, nil)
		g.call(Outcome{Kind: Never, Reason: refused, Plan: plan})
		if got := g.ends(); got != "done" {
			t.Errorf("one that is gone, plan %v: %s", plan, got)
		}
	}
}

// The texts of a run are 256 MiB at most: past that nothing is sent.
func TestKeptTexts(t *testing.T) {
	big := `"` + strings.Repeat("x", mostAnswer-2) + `"`
	d := parsed(t, flowText(oneAction+"    next: a\n"))
	g := newRig(t, d, nil, nil)
	g.call(Outcome{Kind: Answered, Answer: big + " "})
	if got := g.ends(); got != "failed answer-too-large" {
		t.Errorf("one past 8 MiB: %s", got)
	}
	g, answers := newRig(t, d, nil, nil), 0
	for ; g.run.State.Ended == ""; answers++ {
		g.call(Outcome{Kind: Answered, Answer: big})
		g.texts = map[string]string{}
		if g.run.State.Cur == nil && g.run.State.Next == "" {
			break
		}
	}
	if got := g.ends(); got != "failed answer-too-large" || answers != 31 || g.run.State.Kept > mostKept {
		t.Errorf("%s after %d answers, %d kept", got, answers, g.run.State.Kept)
	}

	// What a step is given and a request count too: the last bytes are left.
	g = newRig(t, parsed(t, flowText(oneAction+"    with:\n      x: 1\n")), nil, nil)
	g.write(Entry{Kind: kindPlace})
	for left, fits := range map[int64]bool{7: true, 6: false} { // {"x":1}
		g.run.State.Kept = mostKept - left
		x := g.next().Entries
		if len(x) == 1 != fits || !fits && (x[0].Texts != nil || x[1].Reason != answerTooLarge) {
			t.Errorf("%d bytes are left for inputs of 7: %+v", left, x)
		}
	}
	g = newRig(t, d, nil, nil)
	a := g.on()
	for left, fits := range map[int64]bool{10: true, 9: false} {
		g.run.State.Kept = mostKept - left
		if e, ok := g.run.Ready(a.Key, "", "0123456789"); ok != fits || !ok && e.Reason != answerTooLarge {
			t.Errorf("%d bytes are left for a request of 10: %v %+v", left, ok, e)
		}
	}
}

// ─── random flows ────────────────────────────────────────────────────────────

// randomFlow is a flow of the kinds the runner runs.
func randomFlow(r *rand.Rand) flow.Definition {
	n := 2 + r.IntN(6)
	id := func() string { return fmt.Sprintf("s%d", r.IntN(n)) }
	value := func() any {
		return []any{"{" + id() + ".n}", "{" + id() + ".list}", "{" + id() + ".reason}", "{setting.n}", "{start.n}", "{run.id}",
			"n {" + id() + ".n}", "fixed", 7.0, true}[r.IntN(10)]
	}
	steps := []any{}
	for i := range n {
		s := flow.M{"id": fmt.Sprintf("s%d", i)}
		maybe := func(key string, one int, v func() any) {
			if r.IntN(one) == 0 {
				s[key] = v()
			}
		}
		exit := func() any { return id() }
		switch r.IntN(7) {
		default:
			s["kind"], s["command"] = "action", []string{"catalog do", "catalog list", "example mute", "example items"}[r.IntN(4)]
			maybe("with", 2, func() any { return flow.M{"a": value(), "b": []any{value(), value()}} })
			maybe("until-done", 4, func() any { return true })
			maybe("limit", 3, func() any { return []any{"90s", "10m", "2d", "{setting.limit}"}[r.IntN(4)] })
			maybe("retry", 2, func() any {
				return flow.M{"times": float64(1 + r.IntN(4)), "wait": "2m", "longest": []any{"5m", "3d"}[r.IntN(2)]}
			})
			maybe("progress", 3, func() any { return flow.M{"done": "{" + s["id"].(string) + ".n}", "of": value()} })
			maybe("next", 1, exit)
			maybe("failed", 2, exit)
			maybe("late", 2, exit)
		case 4:
			s["kind"], s["value"] = "choose", value()
			s["cases"] = []any{flow.M{"name": "failed", "least": 5.0, "next": id()}, flow.M{"name": "two", "not": []any{value()}}}
			maybe("otherwise", 2, exit)
		case 5:
			s["kind"] = "wait"
			if r.IntN(2) == 0 {
				s["for"] = []any{"1m", "7d", "{setting.limit}"}[r.IntN(3)]
			} else {
				s["until"] = "02:30"
			}
			maybe("next", 1, exit)
		case 6:
			s["kind"], s["outcome"] = "end", "done"
			if r.IntN(2) == 0 {
				s["outcome"], s["reason"] = "failed", "refused"
			}
		}
		steps = append(steps, s)
	}
	return flow.M{"flow": 1.0, "title": "x", "campaign": r.IntN(3) == 0, "steps": steps,
		"starts": []any{flow.M{"id": "by-hand", "kind": "hand", "next": "s0"}}}
}

// service answers at random, and holds the runner to what a service may expect.
type service struct {
	t        testing.TB
	r        *rand.Rand
	requests map[string]string    // by key
	first    map[string]time.Time // when it came first
	settled  map[string]bool      // answered or refused, and the runner was told
	last     map[string]int       // the number of the last call of each step
	lost     map[string]bool      // nobody was told what came of a try
	over     map[string]bool      // steps that may call no more
}

func (s *service) call(g *rig, a Action, request string) Outcome {
	s.t.Helper()
	if was, ok := s.requests[a.Key]; ok && was != request {
		s.t.Fatalf("%s was sent as %s and is sent as %s", a.Key, was, request)
	}
	if s.settled[a.Key] {
		s.t.Fatalf("%s is sent again after its answer: %s", a.Key, g.lines())
	}
	if s.over[a.Path] {
		s.t.Fatalf("%s is sent after a refusal that followed a try without an answer: %s", a.Key, g.lines())
	}
	if n := s.last[a.Path]; a.Number != n {
		if a.Number != n+1 || n > 0 && !s.settled[fmt.Sprintf("r1/%s/%d", a.Path, n)] {
			s.t.Fatalf("%s follows number %d without an answer: %s", a.Key, n, g.lines())
		}
	}
	if _, ok := s.first[a.Key]; !ok {
		s.first[a.Key] = g.now
	}
	if g.now.Sub(s.first[a.Key]) >= mostSending {
		s.t.Fatalf("%s is sent %s after the first time", a.Key, g.now.Sub(s.first[a.Key]))
	}
	s.requests[a.Key], s.last[a.Path] = request, a.Number
	o := s.outcome(false)
	s.settled[a.Key] = o.Kind == Answered || o.Kind == Refused || o.Kind == TooLarge
	s.over[a.Path] = s.lost[a.Key] && o.Kind == Refused && o.Code != selectionChanged
	s.lost[a.Key] = s.lost[a.Key] || o.Kind == NoAnswer
	return o
}

func (s *service) outcome(plan bool) Outcome {
	o := Outcome{Plan: plan, Kind: []Came{Answered, Answered, Answered, Refused, Refused, NoAnswer, NoAnswer, TooLarge}[s.r.IntN(8)]}
	switch o.Kind {
	case Answered:
		o.Answer = []string{`{"n":3,"list":[1,2]}`, `{"n":12345678901234567890,"list":[]}`, `{"n":null}`, `{"n":"<&>\u0000","list":["x"]}`, `[]`}[s.r.IntN(5)]
	case Refused:
		o.Code, o.Details = []string{"selection-changed", "no"}[s.r.IntN(2)], "a \x00 \xff sentence"
	}
	return o
}

// After each entry of 2,000 random flows with random ends of their calls, with
// pauses and restarts between any two, the state the log alone gives is the one
// the runner has (write holds that); and no call is made twice.
func TestTheLogSaysTheState(t *testing.T) {
	ended, entries, restarts := map[string]int{}, 0, 0
	for seed := range 2000 {
		r := rand.New(rand.NewPCG(uint64(seed), 20261229))
		g := newRig(t, randomFlow(r), M{"n": 9}, M{"n": 20, "limit": "4m"})
		s := &service{t: t, r: r, requests: map[string]string{}, first: map[string]time.Time{}, settled: map[string]bool{}, last: map[string]int{},
			lost: map[string]bool{}, over: map[string]bool{}}
		for len(g.log) < 60 {
			g.now = g.now.Add(time.Duration(r.IntN(3000)) * time.Millisecond)
			if r.IntN(5) == 0 {
				g.run = g.again()
				restarts++
			}
			if r.IntN(25) == 0 && !g.run.State.Paused && g.run.State.Ended == "" && (g.run.State.Cur == nil || !g.run.State.Cur.Flying) {
				g.write(Paused())
			}
			a := g.next()
			if a.Do == Nothing {
				break
			}
			switch a.Do {
			case Write:
				g.write(a.Entries...)
			case AskPlace:
				g.write(Entry{Kind: kindPlace})
			case Wait:
				if g.run.State.Paused {
					g.now = g.now.Add(time.Duration(r.IntN(3*24)) * time.Hour)
					g.write(Resumed())
				} else {
					g.now = a.Until.Add(time.Duration(r.IntN(2)) * time.Minute)
				}
			case Follow:
				if !a.Begun {
					g.write(g.run.Following(time.Hour, g.now))
					continue
				}
				entries, err := g.run.Followed(s.outcome(false), g.load)
				if err != nil {
					t.Fatal(err)
				}
				g.write(entries...)
			case Call, Again:
				request := a.Request
				if a.Do == Call {
					if o := s.outcome(true); r.IntN(4) == 0 && o.Kind != Answered {
						o.Sent = g.now
						g.now = g.now.Add(time.Second)
						g.came(o)
						continue
					}
					request = fmt.Sprintf(`{"with":%s,"at":%d}`, a.With, len(g.log))
					e, _ := g.run.Ready(a.Key, "{}", request)
					g.write(e)
				} else {
					g.write(a.Entries...)
				}
				switch r.IntN(6) {
				case 0: // ended before it was sent
					g.run = g.again()
				case 1: // ended before its answer was written
					s.call(g, a, request)
					s.settled[a.Key], s.over[a.Path], s.lost[a.Key] = false, false, true
					g.run = g.again()
				case 2:
					g.came([]Outcome{{Kind: Held}, {Kind: Silent}, {Kind: Never, Reason: commandChanged}}[r.IntN(3)])
				default:
					g.came(s.call(g, a, request))
				}
			}
		}
		ended[g.run.State.Ended]++
		entries += len(g.log)
	}
	t.Logf("%d entries, %d restarts, ended %v", entries, restarts, ended)
	if ended["done"] < 100 || ended["failed"] < 100 {
		t.Errorf("too few came to an end: %v", ended)
	}
}

// Entries that can't follow are refused, and so is a log that has them.
func TestApplyRefuses(t *testing.T) {
	g := newRig(t, parsed(t, flowText(oneAction)), nil, nil)
	for name, e := range map[string]Entry{
		"a gap":              {Number: 3, Kind: kindPlace},
		"twice":              {Number: 1, Kind: kindPlace},
		"no kind":            {Number: 2, Kind: "x"},
		"an answer of none":  {Number: 2, Kind: kindAnswer, Came: cameAnswered},
		"a call of no step":  {Number: 2, Kind: kindCall},
		"an exit of no step": {Number: 2, Kind: kindExit},
	} {
		if err := g.again().Apply(e); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	g.write(End("stopped", "by-admin", "first"))
	if err := g.again().Apply(Entry{Number: 3, Kind: kindPlace}); err == nil {
		t.Error("an entry after the end is taken")
	}
	if _, err := g.run.Came(Outcome{}, g.now, g.load); err == nil {
		t.Error("an answer nobody waits for is taken")
	}
}

// ─── values ──────────────────────────────────────────────────────────────────

// given is what the step b is given after a answered; ends is how the run ended
// where b was never called.
func given(t *testing.T, a, answer, b, with string) (got, ends string) {
	t.Helper()
	d := parsed(t, flowText("  - id: a\n    kind: action\n    command: "+a+"\n    next: b\n  - id: b\n    kind: action\n    command: "+b+"\n    with:\n"+with))
	g := newRig(t, d, M{"n": 9, "empty": ""}, M{"n": json.Number("1.50"), "yes": true, "none": nil})
	g.call(Outcome{Kind: Answered, Answer: answer})
	x := g.on()
	if x.Do == Call {
		return x.With, ""
	}
	last, _ := entryOf(g.log[len(g.log)-2])
	return "", g.run.State.Reason + " " + last.Field
}

func TestInputs(t *testing.T) {
	const answer = `{"n":12345678901234567890.10,"t":"<é>","list":["x",2],"no":null,"empty":"","none":[],"map":{"k":1},"deep":{"n":1},"nulls":["x",null],"reason":"theirs"}`
	for _, c := range []struct{ x, want string }{
		{`x: "{a.n}"`, `{"x":12345678901234567890.10}`},
		{`x: "{a.n} of {a.t}"`, `{"x":"12345678901234567890.10 of <é>"}`},
		{`x: "{{{a.deep.n}}}"`, `{"x":"{1}"}`},
		{`x: "{a.list}"`, `{"x":["x",2]}`},
		{`x: "l {a.list}"`, `{"x":"l [\"x\",2]"}`},
		{`x: ["{a.t}", b, "{start.n}"]`, `{"x":["<é>","b",9]}`},
		{`x: "{setting.n}"`, `{"x":1.50}`},
		{`x: "{setting.yes}"`, `{"x":true}`},
		{`x: 20`, `{"x":20}`},
		{`x: "{run.id}"`, `{"x":"r1"}`},
		{`x: "{run.began}"`, `{"x":"2026-03-01T09:00:00Z"}`},
	} {
		if got, ends := given(t, "catalog list", answer, "catalog do", "      "+c.x+"\n"); got != c.want {
			t.Errorf("%s: %s %s, want %s", c.x, got, ends, c.want)
		}
	}
	for _, c := range []struct{ x, want string }{
		{`x: "{a.gone}"`, "value-missing with/x"},
		{`x: "{a.no}"`, "value-missing with/x"},
		{`x: "{a.empty}"`, "value-missing with/x"},
		{`x: "{a.empty}{start.empty}"`, "value-missing with/x"},
		{`x: "{a.none}"`, "value-missing with/x"},
		{`x: "a {a.no}"`, "value-missing with/x"},
		{`x: ["b", "{a.no}"]`, "value-missing with/x"},
		{`x: ["b", "{a.empty}"]`, "value-missing with/x"},
		{`x: "{a.nulls}"`, "value-missing with/x"},
		{`x: "{a.n.deep}"`, "value-missing with/x"},
		{`x: "{a.list.0}"`, "value-missing with/x"},
		{`x: "{a.reason}"`, "value-missing with/x"},
		{`x: "{b.n}"`, "value-missing with/x"},
		{`x: "{setting.none}"`, "value-missing with/x"},
		{`x: "{start.gone}"`, "value-missing with/x"},
		{`x: "{run.gone}"`, "value-missing with/x"},
		{`x: "{a.map}"`, "not-declared with/x"},
		{`x: "{a}"`, "not-declared with/x"},
		{`x: "{"`, "not-declared with/x"},
	} {
		if got, ends := given(t, "catalog list", answer, "catalog do", "      "+c.x+"\n"); ends != c.want {
			t.Errorf("%s: called with %s, %s, want %s", c.x, got, ends, c.want)
		}
	}
	// Eight answers of 1 MiB fit, and nine are past what a step is given.
	mib := `{"t":"` + strings.Repeat("x", 1<<20-2) + `"}`
	if got, _ := given(t, "catalog list", mib, "catalog do", `      x: "`+strings.Repeat("{a.t}", 7)+"\"\n"); len(got) < 7<<20-100 {
		t.Errorf("seven: %d", len(got))
	}
	if _, ends := given(t, "catalog list", mib, "catalog do", `      x: "`+strings.Repeat("{a.t}", 9)+"\"\n"); ends != "over-limit with/x" {
		t.Errorf("nine: %s", ends)
	}
}

// What stays with its service goes into no command of another: alone, within a
// text, in a list, and by whatever way.
func TestInputsOfAnotherService(t *testing.T) {
	for _, c := range []struct {
		from, to string
		stays    bool
	}{
		{"example mute", "catalog do", true}, {"example people", "catalog do", true}, {"example items", "catalog do", false},
		{"example mute", "example items", false}, {"example people", "example mute", false}, {"catalog list", "example mute", false},
		{"catalog unknown", "example mute", true}, // nothing was kept of it
	} {
		for _, x := range []string{`"{a.n}"`, `"n {a.n}"`, `[b, "{a.n}"]`, `[b, "n {a.n}"]`} {
			got, ends := given(t, c.from, `{"n":1}`, c.to, "      x: "+x+"\n")
			if want := map[bool]string{true: "not-declared with/x"}[c.stays]; ends != want {
				t.Errorf("%s to %s, %s: %s %s", c.from, c.to, x, got, ends)
			}
		}
		// Why it failed is the runner's own word.
		if _, ends := given(t, c.from, `{"n":1}`, c.to, "      x: \"{a.reason}\"\n"); ends != "value-missing with/x" {
			t.Errorf("a reason: %s", ends)
		}
	}
}

// The answer and the reason of a step are of the last time it was done.
func TestALoopReadsTheLastTime(t *testing.T) {
	d := parsed(t, flowText("  - id: a\n    kind: action\n    command: catalog do\n    next: b\n    failed: b\n"+
		"  - id: b\n    kind: action\n    command: catalog list\n    with:\n      x: \"{a.n}\"\n    next: a\n    failed: c\n"+
		"  - id: c\n    kind: action\n    command: catalog do\n    with:\n      why: \"{b.reason} {a.reason}\"\n"))
	g := newRig(t, d, nil, nil)
	g.call(Outcome{Kind: Answered, Answer: `{"n":1}`})
	if a := g.call(Outcome{Kind: Answered, Answer: `{}`}); a.With != `{"x":1}` || a.Key != "r1/b:1/1" {
		t.Errorf("%+v", a)
	}
	if a := g.call(Outcome{Kind: Refused}); a.Key != "r1/a:2/1" {
		t.Errorf("%+v", a)
	}
	// a failed the second time: what it answered the first is not its answer.
	if a := g.on(); a.With != `{"why":"value-missing refused"}` {
		t.Errorf("%+v after %s", a, g.lines())
	}
}

func TestChoose(t *testing.T) {
	for _, c := range []struct{ value, held, want string }{
		{`"{start.n}"`, "is: [9]", "yes"}, {`"{start.n}"`, "is: [1, 9]", "yes"}, {`"{start.n}"`, `is: ["9"]`, "no"},
		{`"{start.t}"`, "is: [true]", "no"}, {`"{start.t}"`, `is: ["true"]`, "yes"}, {`"{start.yes}"`, "is: [true]", "yes"},
		{`"{start.yes}"`, `is: ["true"]`, "no"}, {`"{start.n}"`, "not: [9]", "no"}, {`"{start.n}"`, "not: [8]", "yes"},
		{`"{start.n}"`, `not: ["9"]`, "yes"}, {`"{start.n}"`, `is: ["{setting.nine}"]`, "yes"}, {`"{start.n}"`, `is: ["{setting.gone}", 9]`, "yes"},
		{`"{start.n}"`, `not: ["{setting.gone}"]`, "no"}, {`"{start.n}"`, "least: 9", "yes"}, {`"{start.n}"`, "least: 9.1", "no"},
		{`"{start.n}"`, "most: 9", "yes"}, {`"{start.n}"`, "most: 8", "no"}, {`"{start.n}"`, "least: 1\n        most: 9", "yes"},
		{`"{start.n}"`, "least: 10\n        most: 19", "no"}, {`"{start.n}"`, "least: \"{setting.nine}\"", "yes"}, {`"{start.n}"`, "least: \"{setting.gone}\"", "no"},
		{`"{start.t}"`, "least: 0", "no"}, {`"{start.n}"`, "set: true", "yes"}, {`"{start.n}"`, "set: false", "no"},
		{`"{start.empty}"`, "set: true", "yes"},
		// One that isn't there: set, false, and no other.
		{`"{start.gone}"`, "set: false", "yes"}, {`"{start.gone}"`, "set: true", "no"}, {`"{start.gone}"`, "not: [9]", "no"},
		{`"{start.gone}"`, "is: [9]", "no"}, {`"{start.gone}"`, "least: 0", "no"}, {`"{start.null}"`, "set: false", "yes"}, {`"{start.null}"`, "not: [9]", "no"},
		{`"n {start.gone}"`, "not: [9]", "no"},
		// Numbers by what they are, not by how they are written.
		{`"{start.tenth}"`, "is: [0.1]", "yes"}, {`"{start.big}"`, "is: [9007199254740991]", "no"}, {`"{start.huge}"`, "least: 1", "yes"},
	} {
		d := parsed(t, flowText("  - id: a\n    kind: choose\n    value: "+c.value+"\n    cases:\n      - name: yes it is\n        "+c.held+
			"\n        next: b\n    otherwise: c\n  - id: b\n    kind: end\n    outcome: failed\n    reason: refused\n  - id: c\n    kind: end\n    outcome: done\n"))
		g := newRig(t, d, M{"n": 9, "t": "true", "yes": true, "empty": "", "null": nil, "tenth": json.Number("0.10"),
			"big": json.Number("9007199254740991.0000001"), "huge": json.Number("1e400000000")}, M{"nine": 9})
		if got := map[string]string{"failed refused": "yes", "done": "no"}[g.ends()]; got != c.want {
			t.Errorf("%s %s: %s, want %s: %s", c.value, c.held, got, c.want, g.lines())
		}
	}
}

// A kind the runner has no code for is an error of its own, never a step passed
// over.
func TestNoCodeForAKind(t *testing.T) {
	for _, step := range []string{"kind: model\n    question: which\n    answer:\n      - name: a\n        type: text\n", "kind: flow\n    flow: own.b\n"} {
		g := newRig(t, parsed(t, flowText("  - id: a\n    "+step)), nil, nil)
		g.write(Entry{Kind: kindPlace})
		if a, err := g.run.Next(g.now, g.load); err == nil {
			t.Errorf("%q: %+v", step, a)
		}
	}
}

func TestKeptTextIsTheDatabases(t *testing.T) {
	for in, want := range map[string]string{"plain": "plain", "a\x00b": "a\ufffdb", "a\xffb": "a\ufffdb"} {
		if got := kept(in); got != want {
			t.Errorf("%q kept as %q", in, got)
		}
	}
	long := clip(strings.Repeat("é", mostDetails))
	if len(long) != mostDetails || !slices.Contains([]rune(long), 'é') {
		t.Errorf("%d", len(long))
	}
}
