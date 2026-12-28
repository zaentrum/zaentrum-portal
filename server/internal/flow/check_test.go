package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The rules the shared texts have no case for.

// problems reads the code, checks it and keeps the codes named.
func problems(t *testing.T, src string, inst *Installation, codes ...string) []Problem {
	t.Helper()
	d, _, err := Parse(src)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	return slices.DeleteFunc(Check(d, inst), func(p Problem) bool { return !slices.Contains(codes, p.Code) })
}

const hand = "flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: hand\n    next: a\nsteps:\n"

// What holds a person, or says nothing of what it holds, stays with its service
// through what is made of it: an each, a script and a model's answer. It goes
// into no other automation, whose answer then holds nothing of it.
func TestOtherServiceThroughWhatIsMadeOfAValue(t *testing.T) {
	inst := shared(t).Installation
	retry := func(id, from string) string {
		return "  - id: " + id + "\n    kind: action\n    command: catalog retry\n    with:\n      id: \"" + from + "\"\n"
	}
	src := hand +
		"  - id: a\n    kind: action\n    command: portal people\n    next: s\n" +
		"  - id: s\n    kind: script\n    with:\n      v: \"{a.items}\"\n    code: x\n    next: c\n" +
		"  - id: c\n    kind: script\n    calls: [sample status]\n    code: x\n    next: m\n" +
		"  - id: m\n    kind: model\n    question: \"of {a.items}\"\n    next: f\n" +
		"  - id: f\n    kind: flow\n    flow: own.b\n    with:\n      v: \"{a.items}\"\n    next: e\n" +
		"  - id: e\n    kind: each\n    in: \"{a.items}\"\n    first: in\n    gives: \"{item}\"\n    steps:\n      - id: in\n        kind: end\n    next: s2\n" +
		"  - id: s2\n    kind: script\n    with:\n      v: \"{s.out} {s2.out}\"\n    code: x\n    next: r1\n" +
		retry("r1", "{s.out}") + retry("r2", "{c.out}") + retry("r3", "{m.keep}") + retry("r4", "{f.run}") +
		retry("r5", "{e.results}") + retry("r6", "{s2.out}") + retry("r7", "{e.done}") + retry("r8", "{a.reason}") +
		retry("r9", "{m.reason} {setting.x} {run.id}")
	got := []string{}
	for _, p := range problems(t, src, &inst, "other-service") {
		got = append(got, strings.Split(p.Path, "/")[1])
	}
	// c is handed what a gave, and so may call no command of another service; f
	// gives it to another automation, which is refused whatever that one calls.
	if want := []string{"c", "f", "r1", "r2", "r3", "r5", "r6"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A script is handed what started the run, the answers of the steps before it and
// the items of the eaches it stands in, and nothing that came after it.
func TestWhatAScriptIsHanded(t *testing.T) {
	inst := shared(t).Installation
	src := hand +
		"  - id: before\n    kind: script\n    calls: [catalog failed]\n    code: x\n    next: a\n" +
		"  - id: a\n    kind: action\n    command: portal people\n    next: own\n" +
		"  - id: own\n    kind: script\n    calls: [portal people]\n    code: x\n    next: e\n" +
		"  - id: e\n    kind: each\n    in: \"{a.items}\"\n    first: in\n    steps:\n" +
		"      - id: in\n        kind: script\n        calls: [sample status]\n        code: x\n" +
		"    next: after\n" +
		"  - id: after\n    kind: script\n    calls: [portal people, sample status]\n    code: x\n"
	want := []Problem{{"steps/e/steps/in/calls", "other-service"}, {"steps/after/calls", "other-service"}}
	if got := problems(t, src, &inst, "other-service"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// What a model wrote goes into no action and no decision, through a script and
// an each too; a choice between given words does.
func TestModelText(t *testing.T) {
	inst := shared(t).Installation
	retry := func(id, from string) string {
		return "  - id: " + id + "\n    kind: action\n    command: catalog retry\n    with:\n      id: \"" + from + "\"\n"
	}
	src := hand +
		"  - id: a\n    kind: model\n    question: q\n    answer:\n      - name: why\n        type: text\n      - name: pick\n        type: choice\n        values: [x, y]\n    next: s\n" +
		"  - id: s\n    kind: script\n    code: x\n    next: e\n" +
		"  - id: e\n    kind: each\n    in: \"{s.out}\"\n    first: in\n    gives: \"{item}\"\n    steps:\n      - id: in\n        kind: end\n    next: r1\n" +
		retry("r1", "{a.why}") + retry("r2", "{a.pick}") + retry("r3", "{s.out}") + retry("r4", "{e.results}") +
		retry("r5", "{a.reason}") + retry("r6", "{e.done}")
	got := []string{}
	for _, p := range problems(t, src, &inst, "model-text") {
		got = append(got, strings.Split(p.Path, "/")[1])
	}
	if want := []string{"r1", "r3", "r4"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Which outcomes a point has, and which automations there are, are the
// installation's: without its lists nothing is said of either.
func TestOutcomesAndAutomationsOfTheInstallation(t *testing.T) {
	inst := Installation{
		Automations: map[string]Automation{},
		Points:      map[string][]string{"one.before-x": {"now"}, "two.before-x": {"later"}},
	}
	answer := func(point, outcome string) string {
		return "flow: 1\ntitle: x\nstarts:\n  - id: p\n    kind: point\n    point: \"" + point + "\"\n    next: a\nsteps:\n" +
			"  - id: a\n    kind: answer\n    outcome: " + outcome + "\n"
	}
	none := []Problem{{"steps/a/outcome", "no-outcome"}}
	for _, c := range []struct {
		point, outcome string
		want           []Problem
	}{
		{"one.before-x", "now", []Problem{}},
		{"one.before-x", "later", none},
		{"\"*.before-x\"", "now", []Problem{}},
		{"*.before-x", "later", []Problem{}},
		{"*.before-x", "never", none},
	} {
		src := answer(strings.Trim(c.point, `"`), c.outcome)
		if got := problems(t, src, &inst, "no-outcome"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s: got %v", c.point, c.outcome, got)
		}
		if got := problems(t, src, nil, "no-outcome"); len(got) != 0 {
			t.Errorf("without lists: got %v", got)
		}
	}
	src := hand + "  - id: a\n    kind: flow\n    flow: own.gone\n"
	want := []Problem{{"steps/a/flow", "no-automation"}}
	if got := problems(t, src, &inst, "no-automation"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	for _, lists := range []*Installation{nil, {}} {
		if got := problems(t, src, lists, "no-automation"); len(got) != 0 {
			t.Errorf("without the list: got %v", got)
		}
	}
}

// A secret is one however it is reached: by an each's items too.
func TestSecretThroughAnEach(t *testing.T) {
	inst := Installation{Commands: map[string]Command{"portal tokens": {Data: []string{}, Secrets: []string{"items.token"}}}}
	src := hand +
		"  - id: a\n    kind: action\n    command: portal tokens\n    next: e\n" +
		"  - id: e\n    kind: each\n    in: \"{a.items}\"\n    first: t\n    gives: \"{item.token}\"\n    steps:\n      - id: t\n        kind: tell\n        show:\n          a: \"{item.token}\"\n          b: \"{e.item.token.part}\"\n          c: \"{item.name}\"\n          d: \"{a.items}\"\n"
	want := []Problem{{"steps/e/gives", "secret"}, {"steps/e/steps/t/show/a", "secret"}, {"steps/e/steps/t/show/b", "secret"}}
	if got := problems(t, src, &inst, "secret"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// A flow has 200 steps at most, frames four deep and 256 KiB as code.
func TestTooLarge(t *testing.T) {
	steps := func(n int, show string) string {
		var b strings.Builder
		b.WriteString("flow: 1\ntitle: x\nsteps:\n")
		for i := range n {
			fmt.Fprintf(&b, "  - id: s%d\n    kind: tell\n    show:\n      v: %s\n", i, show)
		}
		return b.String()
	}
	large := []Problem{{"steps", "too-large"}}
	for _, c := range []struct {
		n    int
		show string
		want []Problem
	}{
		{200, "x", []Problem{}},
		{201, "x", large},
		{150, strings.Repeat("x", 1500), []Problem{}},
		// Code that can be read and is longer as it is written: each of these
		// signs takes six bytes there and three here.
		{150, strings.Repeat("\u202e", 500), large},
	} {
		if got := problems(t, steps(c.n, c.show), nil, "too-large"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%d steps of %d: %v", c.n, len(c.show), got)
		}
	}
	// A source past the size is refused before anything is built of it.
	code := "flow: 1\ntitle: x\n"
	for n, want := range map[int]error{mostWritten: nil, mostWritten + 1: Fault{1, "too-large"}} {
		src := code + "#" + strings.Repeat("x", n-len(code)-1)
		if _, _, err := Parse(src); err != want {
			t.Errorf("%d bytes: %v", len(src), err)
		}
	}
}

// Without the lists of an installation nothing is held to them.
func TestNothingIsHeldToAListThatIsNotKnown(t *testing.T) {
	src := "flow: 1\ntitle: x\nstarts:\n  - id: p\n    kind: point\n    point: a.b\n    next: a\nsteps:\n  - id: a\n    kind: action\n    command: a b\n    with:\n      c: 1\n    next: f\n  - id: f\n    kind: flow\n    flow: a.b\n"
	for _, inst := range []*Installation{nil, {}} {
		d, _, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := Check(d, inst); len(got) != 0 {
			t.Errorf("got %v", got)
		}
	}
}

// A line with a sign YAML does not take is refused where it stands, in a text of
// several lines too.
func TestSignsNoTextHolds(t *testing.T) {
	// U+0085 is among them: YAML takes it for the end of a line in one version.
	for _, bad := range []string{"\x00", "\x1b", "\x7f", "\u0080", "\u0085", "\u009f", "\u2028", "\ufffe", "\uffff", "\xff", "\xed\xa0\x80"} {
		for src, line := range map[string]int{
			"flow: 1\ntitle: a" + bad + "b\n":                                                    2,
			"flow: 1\ntitle: x # a" + bad + "\n":                                                 2,
			"flow: 1\ntitle: x\nsteps:\n  - id: a\n    kind: script\n    code: |\n      a" + bad: 7,
		} {
			_, _, err := Parse(src)
			var f Fault
			if !errors.As(err, &f) || f != (Fault{line, "text"}) {
				t.Errorf("%q: %v", src, err)
			}
		}
	}
	for _, good := range []string{"\u00a0", "\u200b", "\ufeff", "\ufffd", "😀"} {
		if _, _, err := Parse("flow: 1\ntitle: a" + good + "b\n"); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

// Decode takes what the form can hold and nothing else.
func TestDecodeRefusesWhatTheFormDoesNotHold(t *testing.T) {
	good := `{"flow":1,"title":"x","steps":[{"id":"a","kind":"end"}],"notes":{"steps/a":{"above":["one"],"beside":"two"},"end":{"above":["three"]}}}`
	if d, err := Decode([]byte(good)); err != nil || d["notes"] == nil {
		t.Fatalf("%v", err)
	}
	for _, bad := range []string{
		`null`, `[]`, `{`, `{}`,
		`{"flow":2,"title":"x"}`,
		`{"flow":1,"title":"x","owner":"y"}`,
		`{"flow":1,"title":["x"]}`,
		`{"flow":1,"title":{}}`,
		`{"flow":1,"title":"x","steps":{}}`,
		`{"flow":1,"title":"x","steps":[1]}`,
		`{"flow":1,"title":"x","steps":[{}]}`,
		`{"flow":1,"title":"x","steps":[{"id":1}]}`,
		`{"flow":1,"title":"x","steps":[{"id":"a"},{"id":"a"}]}`,
		`{"flow":1,"title":"x","steps":[{"id":"item"}]}`,
		`{"flow":1,"title":"x","steps":[{"id":"a","with":{"k":{"deep":1}}}]}`,
		`{"flow":1,"title":"x","steps":[{"id":"a","with":{"k":[[1]]}}]}`,
		`{"flow":1,"title":"x","steps":[{"id":"a","calls":"b"}]}`,
		`{"flow":1,"title":"x","runs":{"at-once":1e300}}`,
		`{"flow":1,"title":"x","runs":{"at-once":-0}}`,
		`{"flow":1,"title":"x","layout":{"gone":[1,2]}}`,
		`{"flow":1,"title":"x","notes":[]}`,
		`{"flow":1,"title":"x","notes":{"nowhere":{"beside":"y"}}}`,
		`{"flow":1,"title":"x","notes":{"title":{"beside":"a\nb: 1"}}}`,
		`{"flow":1,"title":"x","notes":{"title":{"beside":1}}}`,
		`{"flow":1,"title":"x","notes":{"title":{"above":["a\u0000"]}}}`,
		`{"flow":1,"title":"x","notes":{"title":{"above":"a"}}}`,
		`{"flow":1,"title":"x","notes":{"title":{"under":["a"]}}}`,
		`{"flow":1,"title":"x","notes":{"end":{"above":[1]}}}`,
	} {
		if d, err := Decode([]byte(bad)); err == nil || d != nil {
			t.Errorf("%s is taken: %v", bad, d)
		}
	}
}

func TestWhatAFlowMayDo(t *testing.T) {
	inst := shared(t).Installation
	d, _, err := Parse(`flow: 1
title: x
fills: true
starts:
  - id: p
    kind: point
    point: catalog.before-encode
    next: a
  - id: f
    kind: fact
    fact: catalog.step.ended
    next: a
steps:
  - id: a
    kind: action
    command: portal people
    next: s
  - id: s
    kind: script
    calls: [catalog retry, catalog retire due, portal people, nobody has this]
    code: x
    next: w
  - id: w
    kind: wait
    fact: catalog.title.ready
    next: e
  - id: e
    kind: each
    in: "{a.items}"
    first: m
    steps:
      - id: m
        kind: model
        question: "which of {item}"
      - id: m2
        kind: model
        question: "{p.x}"
        adapter: small
    next: t
  - id: t
    kind: flow
    flow: own.b
    next: side
  - id: side
    kind: parallel
    branches:
      - name: one
        first: act
        steps:
          - id: act
            kind: action
            command: catalog reencode
      - name: two
        first: m3
        steps:
          - id: m3
            kind: model
            question: x
            adapter: "{setting.who}"
`)
	if err != nil {
		t.Fatal(err)
	}
	want := May{
		Commands: []Called{
			{Name: "catalog reencode", Service: "catalog", Offered: true, Changes: true},
			{Name: "catalog retire due", Service: "catalog", Offered: true, Changes: true, LetsGo: true},
			{Name: "catalog retry", Service: "catalog", Offered: true, Changes: true},
			{Name: "nobody has this", Service: "nobody"},
			{Name: "portal people", Service: "portal", Offered: true},
		},
		Points:      []string{"catalog.before-encode"},
		Facts:       []string{"catalog.step.ended", "catalog.title.ready"},
		Automations: []string{"own.b"},
		Models: []Asked{
			{Step: "m", By: "default"},
			{Step: "m2", By: "named", Adapter: "small"},
			{Step: "m3", By: "value", Adapter: "{setting.who}"},
		},
		Sends: []string{"person"},
		Fills: true,
	}
	if got := MayDo(d, &inst); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	// A question about what started the run holds what a catalog fact does.
	start := items(d["steps"])[3].(M)["steps"].([]any)[1].(M)
	start["question"] = "{start.titleId}"
	if got := MayDo(d, &inst).Sends; !slices.Equal(got, []string{"file", "person", "title"}) {
		t.Errorf("sends %v", got)
	}
	data, err := json.Marshal(MayDo(Definition{"flow": 1.0, "title": "x"}, nil))
	if err != nil || string(data) != `{"commands":[],"points":[],"facts":[],"automations":[],"models":[],"sends":[],"fills":false}` {
		t.Errorf("%s %v", data, err)
	}
}
