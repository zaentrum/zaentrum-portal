package flow

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The examples of RFC 8785: numbers, texts and the order of names.
func TestCanonicalJSON(t *testing.T) {
	for in, want := range map[string]string{
		`{"numbers":[333333333.33333329,1E30,4.50,2e-3,0.000000000000000000000000001],"string":"\u20ac$\u000F\u000aA'\u0042\u0022\u005c\\\"\/","literals":[null,true,false]}`:                                        `{"literals":[null,true,false],"numbers":[333333333.3333333,1e+30,4.5,0.002,1e-27],"string":"€$\u000f\nA'B\"\\\\\"/"}`,
		`{"\u20ac":"Euro Sign","\r":"Carriage Return","\ufb33":"Hebrew Letter Dalet With Dagesh","1":"One","\ud83d\ude00":"Emoji: Grinning Face","\u0080":"Control","\u00f6":"Latin Small Letter O With Diaeresis"}`: "{\"\\r\":\"Carriage Return\",\"1\":\"One\",\"\u0080\":\"Control\",\"ö\":\"Latin Small Letter O With Diaeresis\",\"€\":\"Euro Sign\",\"😀\":\"Emoji: Grinning Face\",\"\ufb33\":\"Hebrew Letter Dalet With Dagesh\"}",
		`[0,-0,1,-1.5,100,1e20,1e21,123456789012345678901,0.000001,0.0000001,-1.25e-7,9007199254740991]`:                                                                                                             `[0,0,1,-1.5,100,100000000000000000000,1e+21,123456789012345680000,0.000001,1e-7,-1.25e-7,9007199254740991]`,
		`{"b":{},"a":[],"c":"\b\f\t<>&"}`: `{"a":[],"b":{},"c":"\b\f\t<>&"}`,
	} {
		var v any
		if err := json.Unmarshal([]byte(in), &v); err != nil {
			t.Fatal(err)
		}
		if got := string(canonical(nil, v)); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", in, got, want)
		}
	}
}

// The hash is of the canonical JSON of the meaning, and stays what it is: an
// approval is kept by it.
func TestHashStays(t *testing.T) {
	d, _, err := Parse("flow: 1\ntitle: a name\nsteps:\n  - id: a\n    kind: end\n    title: a card\n    outcome: done\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(canonical(nil, meaning(d))), `{"flow":1,"steps":[{"id":"a","kind":"end","outcome":"done"}]}`; got != want {
		t.Errorf("meaning %s, want %s", got, want)
	}
	// sha256 of that text.
	if got, want := Hash(d), "cf77850d0d1b81f28061297ef788c054887e58e4eb390c06c9e637e3db228bb9"; got != want {
		t.Errorf("Hash = %q, want %q", got, want)
	}
}

// full is a definition with every field of the table, whatever its kind takes:
// the reader takes any field in an entry of its type.
func full() Definition {
	step := func(id, kind string) M { return M{"id": id, "kind": kind, "title": "card " + id} }
	each := M{
		"id": "a", "kind": "each", "title": "a card", "command": "catalog retry", "flow": "own.a",
		"with":       M{"title": "x", "code": []any{"y"}, "n": 1.0},
		"until-done": true, "value": "{start.n}",
		"cases": []any{
			M{"name": "one", "is": []any{1.0}, "not": []any{2.0}, "least": 1.0, "most": 2.0, "set": true, "next": "b"},
			M{"name": "two"},
		},
		"in": "{start.list}", "at-once": 2.0, "most": 10.0, "on-failure": "go-on", "gives": "{item}", "for": "1m", "until": "22:00",
		"fact": "catalog.step.ended", "where": M{"title": "x"}, "show": M{"title": "x"}, "calls": []any{"catalog failed", "portal storage"},
		"code": "def run(input):\n    return 1\n", "question": "which",
		"answer":  []any{M{"name": "keep", "type": "choice", "values": []any{"a", "b"}, "least": 1.0, "most": 2.0}, M{"name": "n", "type": "number"}},
		"adapter": "one", "outcome": "done", "reason": "refused",
		"progress": M{"done": "{a.done}", "of": "{a.total}"},
		"retry":    M{"times": 2.0, "wait": "1m", "longest": "1h"},
		"limit":    "1h", "first": "b",
		"steps": []any{step("b", "end"), step("c", "end")},
		"branches": []any{
			M{"name": "left", "first": "d", "steps": []any{step("d", "end")}},
			M{"name": "right", "first": "e", "steps": []any{step("e", "tell")}},
		},
		"next": "f", "yes": "f", "no": "f", "otherwise": "f", "late": "f", "failed": "f",
	}
	input := func(name string) M {
		return M{"name": name, "label": "a label", "labels": M{"de": "x"}, "type": "choice", "default": "a", "least": 1.0, "most": 2.0, "values": []any{"a", "b"}}
	}
	return Definition{
		"flow": 1.0, "title": "a name", "titles": M{"de": "ein Name"}, "fills": true, "campaign": true, "runs": M{"at-once": 1.0},
		"parameters": []any{input("p"), input("q")},
		"starts": []any{
			M{"id": "go", "kind": "hand", "title": "a card", "cron": "0 3 * * *", "fact": "catalog.step.ended", "where": M{"title": "x"},
				"point": "catalog.before-encode", "of": []any{"own.a"}, "takes": []any{input("t")}, "next": "a"},
			M{"id": "too", "kind": "hand", "next": "f"},
		},
		"steps":  []any{each, step("f", "ask"), step("g", "tell")},
		"layout": M{"go": []any{0.0, 0.0}},
	}
}

// entry finds the first entry of a type in a definition, with its path.
func entry(typ string, d Definition) (M, string) {
	var found M
	var at string
	var walk func(t string, o M, path string)
	walk = func(t string, o M, path string) {
		if t == typ && found == nil {
			found, at = o, path
		}
		for _, f := range shape[t] {
			v, ok := o[f.name]
			if !ok {
				continue
			}
			of, name, _ := listOf(f.how)
			switch what, _, _ := strings.Cut(f.how, ":"); what {
			case "object":
				walk(of, v.(M), join(path, f.name))
			case "list":
				for _, e := range v.([]any) {
					walk(of, e.(M), join(path, f.name)+"/"+e.(M)[name].(string))
				}
			}
		}
	}
	walk("flow", d, "")
	return found, at
}

// other is a value that differs from v and is of its form.
func other(v any) any {
	switch x := v.(type) {
	case bool:
		return !x
	case float64:
		return x + 1
	case string:
		return x + "x"
	case []any:
		if len(x) > 0 {
			if _, ok := x[0].(M); ok {
				return x[:len(x)-1]
			}
		}
		return append(slices.Clone(x), "z")
	}
	m := without(v.(M))
	m["zz"] = "z"
	return m
}

// The closed list of what the hash leaves out (section Approving one), by the
// type of the entry and the field; a step's title only where it is neither ask
// nor tell.
var leftOut = map[string]bool{"flow.title": true, "flow.titles": true, "flow.layout": true, "start.title": true, "step.title": true}

// Each field of the table moves the hash and makes a line under its path, or is
// on the closed list.
func TestEveryFieldMovesTheHashAndMakesALine(t *testing.T) {
	if _, _, err := Parse(Write(full())); err != nil {
		t.Fatalf("the full definition is not of the form: %v", err)
	}
	held := 0
	for typ, fields := range shape {
		for _, f := range fields {
			old, next := full(), full()
			e, path := entry(typ, next)
			if e == nil {
				t.Fatalf("the full definition has no %s", typ)
			}
			v, ok := e[f.name]
			if !ok {
				t.Fatalf("the full definition has no field %s of %s", f.name, typ)
			}
			switch {
			case typ == "runs" || typ == "retry" || typ == "progress" || (f.name != "id" && f.name != "name"):
				switch {
				case typ == "runs":
					e[f.name] = 7.0
				case f.name == "layout":
					e[f.name] = M{"go": []any{5.0, 5.0}}
				case f.how == "object:runs" || f.how == "object:retry" || f.how == "object:progress":
					m := without(v.(M))
					delete(m, sorted(m)[0])
					e[f.name] = m
				default:
					e[f.name] = other(v)
				}
			default:
				e[f.name] = str(v) + "x" // a new name: another entry
				path = path[:strings.LastIndex(path, "/")]
			}
			held++
			out := leftOut[typ+"."+f.name]
			moved := Hash(old) != Hash(next)
			lines := Changes(old, next)
			if moved == out {
				t.Errorf("%s.%s: the hash moved: %v, left out: %v", typ, f.name, moved, out)
			}
			if (len(lines) > 0) != moved {
				t.Errorf("%s.%s: the hash moved: %v, lines: %v", typ, f.name, moved, lines)
			}
			want := join(path, f.name)
			if f.name == "id" || f.name == "name" {
				want = path
			}
			for _, c := range lines {
				if c.Path != want && !strings.HasPrefix(c.Path, want+"/") {
					t.Errorf("%s.%s: a line at %q, not under %q", typ, f.name, c.Path, want)
				}
			}
		}
	}
	rows := 0
	for _, fields := range shape {
		rows += len(fields)
	}
	if held != rows || held < 90 {
		t.Errorf("%d fields held of %d", held, rows)
	}
}

// The title of an ask and of a tell is a word an admin reads, in a frame too.
func TestATitleAnAdminReadsIsPartOfTheMeaning(t *testing.T) {
	code := "flow: 1\ntitle: x\nsteps:\n  - id: a\n    kind: %\n    title: one\n  - id: e\n    kind: each\n    steps:\n      - id: b\n        kind: %\n        title: one\n  - id: p\n    kind: parallel\n    branches:\n      - name: n\n        steps:\n          - id: c\n            kind: %\n            title: one\n"
	for kind, counts := range map[string]bool{"ask": true, "tell": true, "action": false, "end": false} {
		src := strings.ReplaceAll(code, "%", kind)
		old, _, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		for i, path := range []string{"steps/a/title", "steps/e/steps/b/title", "steps/p/branches/n/steps/c/title"} {
			parts := strings.Split(src, "title: one")
			changed := parts[0]
			for j, p := range parts[1:] {
				word := "title: one"
				if i == j {
					word = "title: two"
				}
				changed += word + p
			}
			next, _, err := Parse(changed)
			if err != nil {
				t.Fatal(err)
			}
			got := Changes(old, next)
			if moved := Hash(old) != Hash(next); moved != counts || (len(got) == 1) != counts || (counts && got[0].Path != path) {
				t.Errorf("%s at %s: moved %v, lines %v", kind, path, moved, got)
			}
		}
	}
}

// Nothing under with, show, where or code is left out, whatever it is called.
func TestNamesUnderAMapAreNeverLeftOut(t *testing.T) {
	for _, m := range []string{"with", "show", "where"} {
		for _, name := range []string{"title", "titles", "layout", "notes", "code"} {
			old := Definition{"flow": 1.0, "title": "x", "steps": []any{M{"id": "a", "kind": "action", m: M{name: "one"}}}}
			next := Definition{"flow": 1.0, "title": "x", "steps": []any{M{"id": "a", "kind": "action", m: M{name: "two"}}}}
			want := []Change{{Path: "steps/a/" + m + "/" + name, Kind: "changed", Old: "one", New: "two"}}
			if got := Changes(old, next); Hash(old) == Hash(next) || !reflect.DeepEqual(got, want) {
				t.Errorf("%s.%s: %v", m, name, got)
			}
		}
	}
}

// leaves are the paths of a value and what stands at each, by a walk that knows
// nothing of the table: what stands in a list is named by its id or its name.
func leaves(v any, path string, into map[string]string) {
	switch x := v.(type) {
	case M:
		if len(x) > 0 {
			for k, e := range x {
				leaves(e, join(path, seg(k)), into)
			}
			return
		}
	case []any:
		if len(x) > 0 {
			if _, ok := x[0].(M); ok {
				for _, e := range x {
					e := e.(M)
					name, ok := e["id"].(string)
					if !ok || strings.HasSuffix(path, "parameters") || strings.HasSuffix(path, "answer") {
						name, _ = e["name"].(string)
					}
					leaves(e, path+"/"+seg(name), into)
				}
				return
			}
		}
	}
	into[path] = string(canonical(nil, v))
}

func differing(a, b Definition) []string {
	x, y := map[string]string{}, map[string]string{}
	leaves(meaning(a), "", x)
	leaves(meaning(b), "", y)
	out := []string{}
	for p, v := range x {
		if y[p] != v {
			out = append(out, p)
		}
	}
	for p := range y {
		if _, ok := x[p]; !ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// Every path the hash covers that differs is a line, and no other: between flows
// that have nothing to do with each other and between a flow and one a little
// changed. The hash moves where there is a line.
func TestEveryPathThatDiffersIsALine(t *testing.T) {
	g := newGen(11)
	moved := 0
	for i := range 1500 {
		a, b := randomFlow(i), randomFlow(i+1)
		if i%2 == 1 {
			b = randomFlow(i)
			typ := pick(g, "flow", "start", "step", "step", "step", "case", "branch")
			e, _ := entry(typ, b)
			if e == nil {
				continue
			}
			switch keys := sorted(e); g.rnd(3) {
			case 0:
				k := pick(g, keys...)
				if k != "id" && k != "name" && k != "flow" && k != "notes" {
					delete(e, k)
				}
			case 1:
				for _, k := range []string{"steps", "cases", "branches"} {
					if l := items(e[k]); len(l) > 1 {
						l = slices.Clone(l)
						l[0], l[1] = l[1], l[0]
						e[k] = l
					}
				}
			default:
				// One of its own fields is another word.
				name := pick(g, "next", "failed", "limit", "gives", "title", "first")
				if slices.ContainsFunc(shape[typ], func(f field) bool { return f.name == name }) {
					e[name] = pick(g, "s1", "s2", "1h")
				}
			}
		}
		got, order := []string{}, 0
		for _, c := range Changes(a, b) {
			if c.Kind == "order" {
				order++
				continue
			}
			got = append(got, c.Path)
		}
		slices.Sort(got)
		if want := differing(a, b); !slices.Equal(got, want) {
			t.Fatalf("flow %d: lines at\n%q\nthe two differ at\n%q\n%s\n%s", i, got, want, canonical(nil, a), canonical(nil, b))
		}
		if differs := Hash(a) != Hash(b); differs != (len(got)+order > 0) {
			t.Fatalf("flow %d: the hash moved: %v, lines: %d and %d of order", i, differs, len(got), order)
		}
		if order > 0 {
			moved++
		}
		if n := len(Changes(a, a)); n != 0 {
			t.Fatalf("flow %d differs from itself in %d lines", i, n)
		}
		if n := len(Changes(nil, a)); n == 0 {
			t.Fatalf("flow %d: nothing is new against nothing", i)
		}
	}
	if moved < 20 {
		t.Errorf("only %d of the pairs stand in another order", moved)
	}
}

// What a line says: the kinds, the values, the two orders and the lines of a
// script.
func TestChangeLines(t *testing.T) {
	read := func(src string) Definition {
		d, _, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	old := read(`flow: 1
title: x
steps:
  - id: a
    kind: each
    in: "{start.list}"
    at-once: 2
    where: {}
    code: "one\ntwo\nthree\nfour\n"
  - id: b
    kind: end
    outcome: done
  - id: c
    kind: tell
    show:
      n: null
  - id: d
    kind: end
`)
	next := read(`flow: 1
title: y
fills: true
steps:
  - id: c
    kind: tell
    show:
      n: 1
  - id: a
    kind: each
    in: "{start.other}"
    where:
      x: [1, 2]
    code: "one\n2\nthree\nfour\nfive\n"
  - id: new
    kind: end
  - id: d
    kind: end
`)
	got, err := json.Marshal(Changes(old, next))
	if err != nil {
		t.Fatal(err)
	}
	want := `[
	{"kind":"new","new":true,"path":"fills"},
	{"kind":"order","new":["c","a","new","d"],"old":["a","b","c","d"],"path":"steps"},
	{"kind":"changed","new":1,"old":null,"path":"steps/c/show/n"},
	{"kind":"changed","new":"{start.other}","old":"{start.list}","path":"steps/a/in"},
	{"kind":"gone","old":2,"path":"steps/a/at-once"},
	{"kind":"gone","old":{},"path":"steps/a/where"},
	{"kind":"new","new":[1,2],"path":"steps/a/where/x"},
	{"kind":"script","lines":[{"kind":"stayed","text":"one"},{"kind":"went","text":"two"},{"kind":"came","text":"2"},{"kind":"stayed","text":"three"},{"kind":"stayed","text":"four"},{"kind":"came","text":"five"}],"new":"one\n2\nthree\nfour\nfive\n","old":"one\ntwo\nthree\nfour\n","path":"steps/a/code"},
	{"kind":"gone","old":"b","path":"steps/b/id"},
	{"kind":"gone","old":"end","path":"steps/b/kind"},
	{"kind":"gone","old":"done","path":"steps/b/outcome"},
	{"kind":"new","new":"new","path":"steps/new/id"},
	{"kind":"new","new":"end","path":"steps/new/kind"}
	]`
	if a, b := asJSON(t, got), asJSON(t, []byte(want)); a != b {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Where a new entry stands is part of the meaning, so it is part of the lines:
// put first and put last never read the same.
func TestWhereANewEntryStandsIsALine(t *testing.T) {
	read := func(cases string) Definition {
		d, _, err := Parse("flow: 1\ntitle: x\nsteps:\n  - id: a\n    kind: choose\n    value: 1\n    cases:\n" + cases)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	const one, two, any = "      - name: one\n        is: [1]\n", "      - name: two\n        is: [2]\n", "      - name: any\n        set: true\n"
	old := read(one + two)
	lines := func(next Definition) string {
		data, err := json.Marshal(Changes(old, next))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	first, between, last := lines(read(any+one+two)), lines(read(one+any+two)), lines(read(one+two+any))
	if first == last || between == last || first == between {
		t.Errorf("the same lines:\n%s\n%s\n%s", first, between, last)
	}
	for _, c := range []struct {
		got   string
		order bool
	}{{first, true}, {between, true}, {last, false}, {lines(read(one)), false}, {lines(read(two + one)), true}} {
		if strings.Contains(c.got, `"kind":"order"`) != c.order {
			t.Errorf("an order line %v: %s", c.order, c.got)
		}
	}
}

// Two long scripts that share nothing are not compared line by line.
func TestAScriptTooLongToCompare(t *testing.T) {
	a, b := strings.Repeat("a\n", 3000), strings.Repeat("b\n", 3000)
	lines := lineDiff(strings.Split(a+"end", "\n"), strings.Split(b+"end", "\n"))
	if len(lines) != 6001 || lines[0].Kind != "went" || lines[3000].Kind != "came" || lines[6000] != (ScriptLine{"stayed", "end"}) {
		t.Errorf("%d lines", len(lines))
	}
}
