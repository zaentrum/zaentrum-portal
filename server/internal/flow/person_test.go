package flow

import (
	"reflect"
	"slices"
	"strings"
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
		if got := Strays(d, inst.Commands, nil, "c", value); got != stays {
			t.Errorf("%s as a command's input stays here: %v, want %v", value, got, stays)
		}
	}
	// A script names nothing, and is handed who answered.
	if handed := asks("s", "  - id: s\n    kind: script\n    code: x\n"); SaysWho(d, nil) || !SaysWho(handed, nil) {
		t.Errorf("a step without who says it: %v, a script behind the ask: %v", SaysWho(d, nil), SaysWho(handed, nil))
	}
}

// What a run has from an older one is held to what that one's flow says of it:
// who answered there, and the data of a command that this flow doesn't have.
func TestKeptValuesHoldWhatTheyHeld(t *testing.T) {
	commands := map[string]Command{"other do": {Data: []string{"title"}}, "private read": {Data: []string{"person"}}, "open read": {Data: []string{"title"}}}
	line := func(steps ...string) string {
		out := "flow: 1\ntitle: x\nstarts:\n  - id: h\n    kind: hand\n    next: q\nsteps:\n"
		for _, s := range steps {
			out += s
		}
		return out
	}
	read := func(src string) Definition {
		t.Helper()
		d, _, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	const ask = "  - id: q\n    kind: ask\n    show:\n      n: x\n    yes: s\n"
	const script = "  - id: s\n    kind: script\n    code: x\n    next: p\n"
	const private = "  - id: p\n    kind: action\n    command: private read\n    next: o\n"
	const open = "  - id: o\n    kind: action\n    command: open read\n    next: e\n"
	const each = "  - id: e\n    kind: each\n    in: \"{s.list}\"\n    first: x\n    gives: \"{p.id}\"\n    steps:\n      - id: x\n        kind: end\n"
	was := read(line(ask, script, private, open, each))
	kept := Keeps(was, commands, nil, []string{"q", "s", "p", "o", "e", "nobody"})
	want := Kept{"q": {Person: true}, "s": {Person: true}, "p": {Services: []string{"private"}}, "e": {Person: true, Services: []string{"private"}},
		"nobody": {Person: true}, KeptRun: {Person: true}}
	if !reflect.DeepEqual(kept, want) {
		t.Errorf("kept is\n%+v\nwant\n%+v", kept, want)
	}

	// None of it is where it was by this flow: s asks nobody, p is of another
	// command, and t is new.
	const does = "  - id: d\n    kind: action\n    command: other do\n"
	now := read(line("  - id: q\n    kind: wait\n    for: 1h\n    next: s\n", script, strings.Replace(private, "private", "open", 1),
		open, strings.Replace(each, "\n    first", "\n    next: t\n    first", 1), "  - id: t\n    kind: script\n    calls: [other do]\n    code: x\n    next: d\n", does))
	for value, stays := range map[string]bool{"{s.who}": true, "{p.id}": true, "{o.id}": false, "{e.results}": true, "{t.x}": true, "{q.at}": true, "x": false} {
		if got := Strays(now, commands, kept, "d", value); got != stays {
			t.Errorf("%s as a command's input stays here: %v, want %v", value, got, stays)
		}
		if value != "x" && Strays(now, commands, nil, "d", value) {
			t.Errorf("%s stays by this flow alone", value)
		}
	}
	if !StraysToCall(now, commands, kept, "t", "other do") || StraysToCall(now, commands, nil, "t", "other do") {
		t.Error("a script may call with what is kept")
	}
	// Data goes back to its own service, a name to none.
	private1 := read(strings.Replace(line("  - id: q\n    kind: wait\n    for: 1h\n    next: s\n", script, private, does), "other do", "private do", 1))
	for value, stays := range map[string]bool{"{p.id}": false, "{s.who}": true} {
		if got := Strays(private1, commands, kept, "d", value); got != stays {
			t.Errorf("%s to its own service stays: %v, want %v", value, got, stays)
		}
	}
	// It is handed on over any number of runs, also by a flow that has the step no
	// more, and what started the run is held to it as well.
	if two := Keeps(read(line("  - id: q\n    kind: wait\n    for: 1h\n")), commands, kept, []string{"s", "p"}); !two["s"].Person || !slices.Equal(two["p"].Services, []string{"private"}) || !two[KeptRun].Person {
		t.Errorf("the run after it has %+v", two)
	}
	// Also a step of this flow that is given such a value and keeps its own answer.
	if two := Keeps(now, commands, kept, []string{"t", "o"}); !slices.Equal(two["t"].Services, []string{"private"}) || !two["t"].Person || len(two["o"].Services) != 0 {
		t.Errorf("a step after it has %+v", two)
	}
	begun := Kept{KeptStart: {Person: true}}
	if !Strays(now, commands, begun, "d", "{start.x}") || Strays(now, commands, begun, "d", "{setting.x}") || !Keeps(now, commands, begun, nil)[KeptStart].Person {
		t.Error("what started the run isn't held to what it was")
	}
	if !SaysWho(now, kept) || SaysWho(now, nil) || SaysWho(now, Kept{"p": {Services: []string{"private"}}}) {
		t.Error("whether a pass may read of it")
	}
}
