package flow

import (
	"slices"
	"testing"
)

// Who answered an ask is a person's name, whatever it goes through: what a model
// is sent of it is said, and no command is given it.
func TestWhoAnsweredIsAPerson(t *testing.T) {
	inst := &Installation{Commands: map[string]Command{"other do": {Data: []string{}}}}
	asks := func(next, steps string) Definition {
		t.Helper()
		d, problem, err := Parse("flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: hand\n    next: a\nsteps:\n" +
			"  - id: a\n    kind: ask\n    show:\n      n: x\n    yes: " + next + "\n" + steps)
		if err != nil {
			t.Fatal(problem, err)
		}
		return d
	}
	model := func(value string) string {
		return "  - id: m\n    kind: model\n    question: \"is " + value + " right\"\n    answer:\n      - name: pick\n        type: choice\n        values: [one, two]\n"
	}
	const script = "  - id: s\n    kind: script\n    code: x\n    next: m\n"
	for _, c := range []struct {
		name, first, steps string
		sends              []string
	}{
		{"by", "m", model("{a.by}"), []string{"person"}},
		{"all of the answer", "m", model("{a}"), []string{"person"}},
		{"when", "m", model("{a.at}"), []string{}},
		{"through a script", "s", script + model("{s.x}"), []string{"person"}},
	} {
		if got := MayDo(asks(c.first, c.steps), inst).Sends; !slices.Equal(got, c.sends) {
			t.Errorf("%s: a model is sent %v, want %v", c.name, got, c.sends)
		}
	}

	// Behind it a script that calls would hand it on: it is given all there is.
	src := hand + "  - id: a\n    kind: ask\n    show:\n      n: x\n    yes: b\n"
	for i, value := range []string{"{a.by}", "{a}", "{a.at}"} {
		src += "  - id: " + string("bcd"[i]) + "\n    kind: action\n    command: other do\n    with:\n      who: \"" + value + "\"\n    next: " + string("cds"[i]) + "\n"
	}
	src += "  - id: s\n    kind: script\n    calls: [other do]\n    code: x\n    next: t\n  - id: t\n    kind: tell\n    show:\n      by: \"{a.by}\"\n"
	want := []Problem{{"steps/b/with/who", "other-service"}, {"steps/c/with/who", "other-service"}, {"steps/s/calls", "other-service"}}
	if got := problems(t, src, inst, "other-service"); !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}

	d := asks("c", "  - id: c\n    kind: action\n    command: other do\n    with:\n      who: x\n")
	for value, stays := range map[string]bool{"{a.by}": true, "for {a}": true, "{a.at}": false, "x": false} {
		if got := Strays(d, inst.Commands, "c", value); got != stays {
			t.Errorf("%s as a command's input stays here: %v, want %v", value, got, stays)
		}
	}
	// A script names nothing, and is handed who answered.
	if handed := asks("s", "  - id: s\n    kind: script\n    code: x\n"); SaysWho(d) || !SaysWho(handed) {
		t.Errorf("a step without who says it: %v, a script behind the ask: %v", SaysWho(d), SaysWho(handed))
	}
}
