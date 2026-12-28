package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Random flows of the form, valid or not, from fixed seeds: there and back, read
// by an ordinary YAML reader, and their texts spoilt.

var words = []string{"on", "No", "null", "~", "a: b", "a #b", "#x", " lead", "tail ", `"`, "'it's'", "it's", "{x.y}", "[1]", "- a", "-", "?", "&a", "*a",
	"*/5 * * * *", "5 4 * * *", "1e3", "0x10", "010", "1_000", "12:30", "2026-12-28", ".5", "5.", "1.50", "", " ", "\t", "a\tb", "naïve", "重新", "😀", "\u200b", "\u202e",
	"\u0007", "\ufeff", "|", ">", "%", "@", "`", "a,b", "x\ny", "x\ny\n", "\n", "\n\n", "x\n\n\n", " x\n  y\n", "\n x", "x\n \ny", "x\r\ny", "# no\n# remark\n",
	"true", `back\slash`, "a:b", "http://x/y", "yes", "=", "<<", "---", "...", "--- a", "x: |", "\u0085", "\u2028", "\tx\ny", "\ufffe", "a\x7fb", "x\n\ty", "two\nlines",
	"a\u00adb", "\u061c", "a\u2060\nb", "\u3164", "a\U000e0041b", "it's, ok", `all, "x # y`, `a ["x # y`, "False", "Null", "a/b~c"}

var references = []string{"{s1.a}", "{s2.a.b}", "{s3.results}", "{s4.item}", "{s5.reason} %", "{item.id}", "{index}", "{setting.batch}", "{setting.none}",
	"{start.itemId}", "{run.id}", "{{x}}", "{", "{s1.a} {s2.b}", "{now}"}

var remarkTexts = []string{"x", "a # b", `"open`, "it's", "- id: y", "", "重新", "key: value", "  deep", "|", "# double"}

type gen struct {
	r *rand.Rand
	n int
}

func newGen(seed uint64) *gen { return &gen{r: rand.New(rand.NewPCG(seed, 20261228))} }

func (g *gen) rnd(n int) int { return g.r.IntN(n) }

func pick[T any](g *gen, a ...T) T { return a[g.rnd(len(a))] }

func (g *gen) value() any {
	if g.rnd(2) == 0 {
		return pick(g, words...)
	}
	return pick[any](g, true, false, nil, 0.0, -1.0, 7.0, 1.5, -0.25, 9007199254740991.0, 0.000001, "plain words", "a")
}

func (g *gen) reference() any { return pick(g, references...) }

func (g *gen) id() string { g.n++; return fmt.Sprintf("s%d", g.n-1) }

func (g *gen) some() string { return fmt.Sprintf("s%d", g.rnd(20)) }

func (g *gen) maybe(o M, key string, one int, f func() any) {
	if g.rnd(one) == 0 {
		o[key] = f()
	}
}

func (g *gen) values(n int) []any {
	out := []any{}
	for range g.rnd(n) {
		out = append(out, g.value())
	}
	return out
}

func (g *gen) entries() any {
	out := M{}
	for range g.rnd(4) {
		key := pick(g, words...)
		if g.rnd(2) == 0 {
			key = pick(g, "a", "b", "Z", "é", "a.b", "10", "9", "title", "code", "id", "name")
		}
		switch g.rnd(5) {
		case 0:
			out[key] = g.values(4)
		case 1:
			out[key] = g.reference()
		default:
			out[key] = g.value()
		}
	}
	return out
}

func (g *gen) step(deep int) any {
	s := M{"id": g.id(), "kind": pick(g, "action", "action", "choose", "wait", "script", "tell", "ask", "flow", "model", "answer", "end", "other")}
	g.maybe(s, "command", 3, func() any {
		return pick[any](g, "portal storage", "catalog retry all", "catalog retry", "portal people", "sample status", "Portal", g.value())
	})
	g.maybe(s, "value", 2, func() any { return pick[any](g, g.reference(), g.value()) })
	g.maybe(s, "limit", 4, func() any {
		return pick[any](g, "12h", "1 h", "0m", "{setting.batch}", "30d", "31d", "30s", "61s", 5.0)
	})
	g.maybe(s, "for", 6, func() any { return pick[any](g, "5m", "5") })
	g.maybe(s, "until", 6, func() any { return pick[any](g, "22:00", "24:00", "9:00") })
	g.maybe(s, "fact", 6, func() any { return pick[any](g, "catalog.step.ended", "Step") })
	g.maybe(s, "outcome", 4, func() any { return pick[any](g, "done", "failed", "later", 1.0) })
	g.maybe(s, "reason", 3, func() any { return pick[any](g, "refused", "no-answer", g.value()) })
	g.maybe(s, "late", 6, func() any { return g.some() })
	g.maybe(s, "yes", 6, func() any { return g.some() })
	g.maybe(s, "no", 6, func() any { return g.some() })
	g.maybe(s, "otherwise", 6, func() any { return g.some() })
	g.maybe(s, "progress", 6, func() any { return M{"done": g.reference(), "of": pick[any](g, g.value(), g.reference())} })
	g.maybe(s, "flow", 6, func() any { return pick[any](g, "own.a", "a") })
	g.maybe(s, "question", 6, func() any { return pick[any](g, g.reference(), g.value()) })
	g.maybe(s, "answer", 6, func() any {
		first := M{"name": "keep", "type": pick[any](g, "choice", "text", "x")}
		switch g.rnd(4) {
		case 1:
			first["values"] = []any{"a"}
		case 2:
			first["least"] = 1.0
		case 3:
			first["most"] = 1.5
		}
		return []any{first, M{"name": "n", "type": "number", "least": 1.0}}
	})
	g.maybe(s, "until-done", 8, g.value)
	g.maybe(s, "title", 3, g.value)
	g.maybe(s, "with", 3, g.entries)
	g.maybe(s, "code", 3, g.value)
	g.maybe(s, "calls", 3, func() any {
		return pick[any](g, g.values(3), []any{"portal storage", "catalog failed"})
	})
	g.maybe(s, "show", 3, g.entries)
	g.maybe(s, "retry", 3, func() any { return M{"times": float64(g.rnd(9)), "wait": pick[any](g, "1m", "2m", "10s")} })
	if g.rnd(40) == 0 {
		show := M{}
		for k := range 19 + g.rnd(4) {
			show[fmt.Sprintf("n%d", k)] = float64(k)
		}
		s["show"] = show
	}
	g.maybe(s, "next", 3, func() any { return g.some() })
	g.maybe(s, "failed", 3, func() any { return g.some() })
	g.maybe(s, "cases", 3, func() any {
		cases := []any{}
		for _, name := range []string{"one", "a name of more than forty letters and signs", "on", "3 x", "two\nlines", "\ttab"}[:g.rnd(7)] {
			c := M{"name": name}
			g.maybe(c, "is", 3, func() any { return []any{g.value()} })
			g.maybe(c, "next", 3, func() any { return "s1" })
			cases = append(cases, c)
		}
		return cases
	})
	switch {
	case deep > 0 && g.rnd(3) == 0:
		s["kind"] = "each"
		steps, first, last := []any{}, "s1", "s1"
		for range g.rnd(4) {
			steps = append(steps, g.step(deep-1))
		}
		if len(steps) > 0 {
			first, last = steps[0].(M)["id"].(string), steps[len(steps)-1].(M)["id"].(string)
		}
		s["steps"], s["first"] = steps, pick(g, first, "s1")
		g.maybe(s, "in", 2, g.reference)
		g.maybe(s, "gives", 2, func() any { return pick[any](g, "{"+last+".x}", g.reference()) })
		g.maybe(s, "at-once", 3, func() any { return pick[any](g, 1.0, 20.0, 21.0, 1.5, "{setting.batch}") })
		g.maybe(s, "on-failure", 3, func() any { return pick[any](g, "go-on", "stop", "yes") })
	case deep > 0 && g.rnd(3) == 0:
		s["kind"] = "parallel"
		branches := []any{}
		for _, name := range []string{"a", "b", "no"}[:g.rnd(4)] {
			b := M{"name": name}
			steps := []any{}
			for range g.rnd(3) {
				steps = append(steps, g.step(deep-1))
			}
			b["steps"] = steps
			if len(steps) > 0 {
				b["first"] = pick(g, steps[0].(M)["id"].(string), "s2")
			}
			branches = append(branches, b)
		}
		s["branches"] = branches
	}
	return s
}

// paths are those a remark can stand with.
func paths(d M) []string {
	out := []string{}
	var walk func(typ string, o M, path string)
	walk = func(typ string, o M, path string) {
		for _, f := range shape[typ] {
			v, ok := o[f.name]
			if !ok {
				continue
			}
			here := join(path, f.name)
			// The name of an entry of a list is where the entry begins.
			if typ == "flow" || typ == "runs" || typ == "retry" || typ == "progress" || (f.name != "id" && f.name != "name") {
				out = append(out, here)
			}
			what, _, _ := strings.Cut(f.how, ":")
			of, name, _ := listOf(f.how)
			switch what {
			case "object":
				walk(of, v.(M), here)
			case "map", "layout":
				for _, k := range sorted(v.(M)) {
					out = append(out, here+"/"+seg(k))
				}
			case "list":
				for _, e := range v.([]any) {
					p := here + "/" + seg(e.(M)[name].(string))
					out = append(out, p)
					walk(of, e.(M), p)
				}
			}
		}
	}
	walk("flow", d, "")
	return out
}

// nearby leads most exits to a step of the same level, so that values have a way.
func (g *gen) nearby(steps []any) {
	for _, x := range steps {
		s := x.(M)
		for _, e := range []string{"next", "failed", "late", "otherwise", "yes"} {
			if _, ok := s[e]; ok && g.rnd(4) > 0 {
				s[e] = steps[g.rnd(len(steps))].(M)["id"]
			}
		}
		g.nearby(items(s["steps"]))
		for _, b := range items(s["branches"]) {
			g.nearby(items(b.(M)["steps"]))
		}
	}
}

func (g *gen) flow() Definition {
	g.n = 0
	start := M{"id": g.id()}
	switch g.rnd(5) {
	case 0:
		start["kind"] = "hand"
	case 1:
		start["kind"], start["cron"] = "schedule", pick(g, "0 22 * * *", "*/5 1-6/2 1,15 * 0", "0 24 * * *", "61 * * * *", "* * *")
	case 2:
		start["kind"], start["fact"], start["where"] = "fact", "catalog.step.ended", g.entries()
	case 3:
		start["kind"], start["point"] = "point", pick(g, "catalog.before-encode", "*.before-encode", "catalog.none")
	default:
		start["kind"] = "x"
	}
	g.maybe(start, "title", 3, g.value)
	start["next"] = "s2"
	steps := []any{}
	for range g.rnd(5) {
		steps = append(steps, g.step(2))
	}
	d := M{"flow": 1.0, "title": g.value(), "starts": []any{start}, "steps": steps}
	g.maybe(d, "fills", 4, g.value)
	g.maybe(d, "runs", 4, func() any { return M{"at-once": float64(g.rnd(12))} })
	g.maybe(d, "titles", 6, func() any { return M{"de": pick[any](g, "Titel", "x")} })
	g.maybe(d, "parameters", 2, func() any {
		p := M{"name": "batch", "label": "titles", "type": pick[any](g, "int", "percent", "duration", "time", "bool", "choice", "text"),
			"default": pick[any](g, 1.0, 20.0, "5m", "22:00", true, "a", "b", g.value())}
		switch g.rnd(5) {
		case 1:
			p["least"] = 5.0
		case 2:
			p["most"] = 10.0
		case 3:
			p["least"], p["most"] = "1m", "2h"
		case 4:
			p["values"] = []any{"a", "b"}
		}
		return []any{p}
	})
	g.nearby(steps)
	if len(steps) > 0 && g.rnd(4) > 0 {
		start["next"] = steps[g.rnd(len(steps))].(M)["id"]
	}
	layout := M{}
	for k := range g.n {
		if g.rnd(5) > 0 {
			layout[fmt.Sprintf("s%d", k)] = []any{float64(g.rnd(2000) - 500), float64(g.rnd(900))}
		}
	}
	d["layout"] = layout
	// A step without an id is none: every id of the layout is one of d's.
	there := stepIDs(d)
	for k := range layout {
		if !slices.Contains(there, k) {
			delete(layout, k)
		}
	}
	all, notes := paths(d), M{}
	for range g.rnd(6) {
		note := M{}
		if g.rnd(2) == 0 {
			above := []any{}
			for range 1 + g.rnd(3) {
				above = append(above, strings.TrimRight(pick(g, remarkTexts...), " "))
			}
			note["above"] = above
		}
		if g.rnd(2) == 0 || note["above"] == nil {
			note["beside"] = strings.TrimRight(pick(g, remarkTexts...), " ")
		}
		notes[pick(g, all...)] = note
	}
	if g.rnd(4) == 0 {
		notes["end"] = M{"above": []any{pick(g, remarkTexts...)}}
	}
	if len(notes) > 0 {
		d["notes"] = notes
	}
	return d
}

const randomFlows = 4000

// randomFlow is the i'th of them, the same on every run.
func randomFlow(i int) Definition { return newGen(uint64(i)).flow() }

// asData is a value as encoding/json has it, whoever read it.
func asData(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRandomFlowsThereAndBack(t *testing.T) {
	inst := shared(t).Installation
	codes := map[string]int{}
	for i := range randomFlows {
		d := randomFlow(i)
		text := Write(d)
		back, _, err := Parse(text)
		if err != nil {
			t.Fatalf("flow %d: %v\n%s", i, err, text)
		}
		if !same(back, d) {
			t.Fatalf("flow %d reads as\n%s\nwant\n%s\nof\n%s", i, canonical(nil, back), canonical(nil, d), text)
		}
		if again := Write(back); again != text {
			t.Fatalf("flow %d is written otherwise the second time:\n%s\nfirst\n%s", i, again, text)
		}

		var read any
		if err := yaml.Unmarshal([]byte(text), &read); err != nil {
			t.Fatalf("flow %d is no YAML: %v\n%s", i, err, text)
		}
		plain := without(d, "notes")
		if got, want := asData(t, read), asData(t, plain); !reflect.DeepEqual(got, want) {
			t.Fatalf("flow %d: a YAML reader reads\n%s\nwant\n%s\nof\n%s", i, canonical(nil, got), canonical(nil, want), text)
		}

		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if decoded, err := Decode(data); err != nil || !same(decoded, d) {
			t.Fatalf("flow %d: Decode: %v\n%s", i, err, data)
		}

		for _, p := range Check(back, &inst) {
			codes[p.Code]++
		}
		Check(back, nil)
		MayDo(back, &inst)
	}
	// The flows are no flat corpus: the check finds most of what it knows in them.
	for _, code := range []string{"missing", "form", "range", "not-here", "later", "no-item", "no-step", "no-setting", "not-offered", "not-reached", "no-such-input", "no-point", "hidden-sign", "inside", "other-service"} {
		if codes[code] == 0 {
			t.Errorf("no random flow has %s: %v", code, codes)
		}
	}
}

func TestSpoiltTextsNeverPanicAndNameALine(t *testing.T) {
	inst := shared(t).Installation
	bases := []string{examples(t)["campaign"]}
	for i := range 300 {
		bases = append(bases, Write(randomFlow(i)))
	}
	g := newGen(7)
	refused, read := 0, 0
	for i := range 6000 {
		lines := strings.Split(pick(g, bases...), "\n")
		k := g.rnd(len(lines))
		switch g.rnd(6) {
		case 0:
			lines = slices.Delete(lines, k, k+1)
		case 1:
			lines = slices.Insert(lines, k, lines[k])
		case 2:
			lines[k] = " " + lines[k]
		case 3:
			lines[k] = lines[k][min(1, len(lines[k])):]
		case 4:
			p := g.rnd(len(lines[k]) + 1)
			lines[k] = lines[k][:p] + pick(g, "#", " #", `"`, "'", ":", ": ", "[", "]", "- ", "|", "&", "\t", "{", ",", `\`, "\x00", "\xff", "\u2028") + lines[k][p:]
		default:
			lines[k] += pick(g, " # late", " |", " []", " x", ":", ` "`, " |2+")
		}
		text := strings.Join(lines, "\n")
		d, _, err := Parse(text)
		if err != nil {
			var f Fault
			if !errors.As(err, &f) || f.Line < 1 || f.Line > len(lines) || f.Code == "" {
				t.Fatalf("spoilt %d: %v names no line of %d:\n%s", i, err, len(lines), text)
			}
			refused++
			continue
		}
		read++
		again := Write(d)
		back, _, err := Parse(again)
		if err != nil || !same(back, d) {
			t.Fatalf("spoilt %d: read, written and read is not the same (%v):\n%s\nwritten\n%s", i, err, text, again)
		}
		Check(d, &inst)
		MayDo(d, &inst)
		Hash(d)
	}
	if refused < 1000 || read < 500 {
		t.Errorf("%d refused and %d read: the spoiling spoils too much or too little", refused, read)
	}
}
