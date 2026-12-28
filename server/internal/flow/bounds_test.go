package flow

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// Every sign that is not seen is written as an escape, which the reader and a
// YAML reader take back; a script that has one has a problem.
func TestSignsThatAreNotSeen(t *testing.T) {
	signs := []rune{}
	for _, r := range hiddenSigns {
		signs = append(signs, r[0], r[1])
	}
	for _, sign := range signs {
		title := "a" + string(sign) + "b"
		d := Definition{"flow": 1.0, "title": title, "steps": []any{
			M{"id": "a", "kind": "script", "code": "x = 1\n" + title + "\n"},
		}}
		text := Write(d)
		if strings.ContainsRune(text, sign) {
			t.Errorf("%U is written as it is:\n%q", sign, text)
		}
		back, _, err := Parse(text)
		if err != nil || !same(back, d) {
			t.Errorf("%U: %v", sign, err)
		}
		var read M
		if err := yaml.Unmarshal([]byte(text), &read); err != nil || read["title"] != title {
			t.Errorf("%U: a YAML reader: %q %v", sign, read["title"], err)
		}
		found := false
		for _, p := range Check(d, nil) {
			found = found || p == (Problem{"steps/a/code", "hidden-sign"})
		}
		if !found {
			t.Errorf("%U: no problem in a script", sign)
		}
	}
	// A tab, a line's end, a space that is one and an emoji are seen.
	for _, fine := range []string{"a\tb\nc", "a\u00a0b\nc", "a😀\ufe0f\nc"} {
		d := Definition{"flow": 1.0, "title": "x", "steps": []any{M{"id": "a", "kind": "script", "code": fine}}}
		if !strings.Contains(Write(d), "code: |") {
			t.Errorf("%q is not written as lines:\n%s", fine, Write(d))
		}
		for _, p := range Check(d, nil) {
			if p.Code == "hidden-sign" {
				t.Errorf("%q: %v", fine, p)
			}
		}
	}
}

// A script is 64 KiB at most.
func TestAScriptTooLarge(t *testing.T) {
	for n, want := range map[int]bool{65536: false, 65537: true} {
		d := Definition{"flow": 1.0, "title": "x", "steps": []any{M{"id": "a", "kind": "script", "code": strings.Repeat("x", n)}}}
		found := false
		for _, p := range Check(d, nil) {
			found = found || p == (Problem{"steps/a/code", "range"})
		}
		if found != want {
			t.Errorf("%d bytes: %v", n, Check(d, nil))
		}
	}
}

// What the checking of a flow costs grows with its size, so the size is looked
// at first: a flow past it has that one problem.
func TestAFlowPastItsSizeIsLookedAtNoFurther(t *testing.T) {
	steps := []any{}
	for i := range 4000 {
		steps = append(steps, M{"id": fmt.Sprintf("s%d", i), "kind": "script", "calls": []any{"portal people"}, "code": "x",
			"next": fmt.Sprintf("s%d", i+1)})
	}
	d := Definition{"flow": 1.0, "title": "", "steps": steps}
	inst := shared(t).Installation
	got := Check(d, &inst)
	if len(got) != 1 || got[0] != (Problem{"steps", "too-large"}) {
		t.Errorf("got %d: %v", len(got), got[:min(len(got), 5)])
	}
}

// Many values in one question, read by many inputs, cost each step one reading.
func TestValuesAreFollowedOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString("flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: hand\n    next: a\nsteps:\n")
	b.WriteString("  - id: a\n    kind: action\n    command: portal people\n    next: m\n")
	b.WriteString("  - id: m\n    kind: model\n    question: \"" + strings.Repeat("{a}", 20000) + "\"\n    next: r0\n")
	for i := range 190 {
		fmt.Fprintf(&b, "  - id: r%d\n    kind: action\n    command: catalog titles\n    with:\n", i)
		for _, name := range []string{"empty", "list", "no", "none", "space"} {
			fmt.Fprintf(&b, "      %q: \"{m.x}\"\n", name)
		}
		fmt.Fprintf(&b, "    next: r%d\n", i+1)
	}
	b.WriteString("  - id: r190\n    kind: end\n    outcome: done\n")
	d, _, err := Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	inst := shared(t).Installation
	begun := time.Now()
	found := 0
	for _, p := range Check(d, &inst) {
		if p.Code == "other-service" {
			found++
		}
	}
	// Read for each input again, this takes many seconds.
	if took := time.Since(begun); took > 3*time.Second {
		t.Errorf("checked in %v", took)
	}
	if found != 950 {
		t.Errorf("%d of 950 inputs hold a person's data", found)
	}
}

// Values may name each other in a circle.
func TestValuesInACircle(t *testing.T) {
	d, _, err := Parse("flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: hand\n    next: a\nsteps:\n" +
		"  - id: a\n    kind: action\n    command: portal people\n    next: m\n" +
		"  - id: m\n    kind: model\n    question: \"{a.items} {n}\"\n    next: n\n" +
		"  - id: n\n    kind: model\n    question: \"{m}\"\n    next: r\n" +
		"  - id: r\n    kind: action\n    command: catalog retry\n    with:\n      id: \"{n}\"\n      step: \"{m}\"\n    next: m\n")
	if err != nil {
		t.Fatal(err)
	}
	inst := shared(t).Installation
	got := []string{}
	for _, p := range Check(d, &inst) {
		if p.Code == "other-service" {
			got = append(got, p.Path)
		}
	}
	if strings.Join(got, " ") != "steps/r/with/id steps/r/with/step" {
		t.Errorf("got %v", got)
	}
}

// A definition as JSON that no code could hold is refused before any of it is
// written.
func TestDecodeRefusesWhatIsTooLargeToWrite(t *testing.T) {
	nested := `{"id":"e"}`
	for i := range 200 {
		nested = fmt.Sprintf(`{"id":"f%d","steps":[%s]}`, i, nested)
	}
	deep := `{"flow":1,"title":"x","steps":[` + nested + `]}`
	many := `{"flow":1,"title":"x","steps":[{"id":"a","show":{"v":[` + strings.Repeat(`1,`, mostValues) + `1]}}]}`
	for name, data := range map[string]string{"deep": deep, "many": many} {
		begun := time.Now()
		d, err := Decode([]byte(data))
		if d != nil || !errors.Is(err, ErrNoForm) {
			t.Errorf("%s: %v", name, err)
		}
		if took := time.Since(begun); took > 3*time.Second {
			t.Errorf("%s: refused after %v", name, took)
		}
	}
	// Four frames deep, as far as a flow that can be published goes, is taken.
	in := `{"id":"e","kind":"end"}`
	for i := range mostDeep {
		in = fmt.Sprintf(`{"id":"f%d","kind":"parallel","branches":[{"name":"one","steps":[%s]}]}`, i, in)
	}
	if _, err := Decode([]byte(`{"flow":1,"title":"x","steps":[` + in + `]}`)); err != nil {
		t.Errorf("four deep: %v", err)
	}
}
