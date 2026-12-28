package flow

import (
	"errors"
	"slices"
	"testing"
)

// Ways data could go round the rules that the shared texts have no case for.

// The items of an each inside another are what its own list holds, the outer
// each's item included.
func TestAnInnerEachIsFollowedToItsOwnList(t *testing.T) {
	inst := shared(t).Installation
	src := hand + "  - id: a\n    kind: action\n    command: portal people\n    next: o\n" +
		"  - id: o\n    kind: each\n    in: \"{a.items}\"\n    first: i\n    steps:\n" +
		"      - id: i\n        kind: each\n        in: \"{item.teams}\"\n        first: r\n        steps:\n" +
		"          - id: r\n            kind: action\n            command: catalog retry\n            with:\n              id: \"{item}\"\n"
	want := []Problem{{"steps/o/steps/i/steps/r/with/id", "other-service"}}
	if got := problems(t, src, &inst, "other-service"); !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

// What a script's own calls answer is in what it answers.
func TestAScriptsAnswerHoldsWhatItCalled(t *testing.T) {
	inst := shared(t).Installation
	src := hand + "  - id: a\n    kind: script\n    calls: [portal people]\n    code: x\n    next: r\n" +
		"  - id: r\n    kind: action\n    command: catalog retry\n    with:\n      id: \"{a.name}\"\n"
	want := []Problem{{"steps/r/with/id", "other-service"}}
	if got := problems(t, src, &inst, "other-service"); !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

// A script is handed what started the run: what a fact of the catalog said goes
// with its answer into a question.
func TestAScriptIsHandedWhatStartedTheRun(t *testing.T) {
	inst := shared(t).Installation
	src := "flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: fact\n    fact: catalog.step.ended\n    next: a\nsteps:\n" +
		"  - id: a\n    kind: script\n    code: x\n    next: m\n" +
		"  - id: m\n    kind: model\n    question: \"{a.name}\"\n"
	d, _, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := MayDo(d, &inst).Sends; !slices.Equal(got, []string{"file", "title"}) {
		t.Errorf("sends %v", got)
	}
}

// A secret is found through the lists of eaches, however many, and an each that
// walks itself ends the search.
func TestASecretThroughTheListsOfEaches(t *testing.T) {
	inst := shared(t).Installation
	inst.Commands["portal keys"] = Command{Data: []string{}, Secrets: []string{"all.one.key"}}
	src := hand + "  - id: a\n    kind: action\n    command: portal keys\n    next: e\n" +
		"  - id: e\n    kind: each\n    in: \"{a.all}\"\n    first: f\n    steps:\n" +
		"      - id: f\n        kind: each\n        in: \"{item.one}\"\n        first: t\n        steps:\n" +
		"          - id: t\n            kind: tell\n            show:\n              found: \"{item.key}\"\n              whole: \"{e.item.one.key.part}\"\n              other: \"{item.name}\"\n" +
		"    next: s\n" +
		"  - id: s\n    kind: each\n    in: \"{s.item}\"\n    first: u\n    steps:\n" +
		"      - id: u\n        kind: tell\n        show:\n          round: \"{item.key}\"\n"
	want := []Problem{{"steps/e/steps/f/steps/t/show/found", "secret"}, {"steps/e/steps/f/steps/t/show/whole", "secret"}}
	if got := problems(t, src, &inst, "secret"); !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

// An answer's reason goes to the points whose starts lead to it: with "*.name"
// to every addon's point of that name, and to nobody's where none is known.
func TestAReasonIsHeldToEveryPointThatAsks(t *testing.T) {
	inst := shared(t).Installation
	inst.Points = map[string][]string{"portal.before-send": {"now"}, "portal.check": {"now"}, "catalog.check": {"now"}}
	flow := func(point string) string {
		return "flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: point\n    point: \"" + point + "\"\n    next: a\nsteps:\n" +
			"  - id: a\n    kind: action\n    command: portal people\n    next: r\n" +
			"  - id: r\n    kind: answer\n    outcome: now\n    reason: \"{a.items}\"\n"
	}
	for point, refused := range map[string]bool{
		"portal.before-send": false, "catalog.check": true,
		"*.before-send": false, "*.check": true, "*.unheard-of": true,
	} {
		if got := problems(t, flow(point), &inst, "other-service"); (len(got) > 0) != refused {
			t.Errorf("%s: %v", point, got)
		}
	}
}

// JSON that doesn't say what it reads as is refused.
func TestDecodeRefusesWhatIsNotExact(t *testing.T) {
	of := func(title, value string) []byte {
		return []byte(`{"flow":1,"title":` + title + `,"steps":[{"id":"a","kind":"tell","show":{"n":` + value + `}}]}`)
	}
	for _, good := range [][2]string{{`"a\ud83d\ude00"`, `100`}, {`"a\\ud800"`, `"1e2"`}, {`"e"`, `1.0`}} {
		if _, err := Decode(of(good[0], good[1])); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	for _, bad := range [][2]string{
		{`"a\ud800b"`, `1`}, {`"a\udc00"`, `1`}, {"\"a\xffb\"", `1`},
		{`"x"`, `1e2`}, {`"x"`, `1E2`}, {`"x"`, `-0`}, {`"x"`, `9007199254740993`},
	} {
		if d, err := Decode(of(bad[0], bad[1])); d != nil || !errors.Is(err, ErrNoForm) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
