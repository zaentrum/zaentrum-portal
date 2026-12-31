package script

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The language's side of a script, in the test's own process: what it may say,
// what it is given, and where each limit begins.

func ran(t *testing.T, job Job) Result {
	t.Helper()
	r := run(job)
	// What it says is what portal-api takes.
	message, err := encode(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(message) > mostResult {
		t.Errorf("a result of %d bytes", len(message))
	}
	if _, err := resultOf(message, job); err != nil {
		t.Errorf("portal-api doesn't take %.200s: %v", message, err)
	}
	return r
}

// body is a script whose run is these lines.
func body(lines ...string) string {
	return "def run(input):\n  " + strings.Join(lines, "\n  ") + "\n"
}

func TestWhatAScriptAnswers(t *testing.T) {
	for _, c := range []struct{ name, code, input, answer string }{
		{"a map", body(`return {"b": 1, "a": [True, None, "x", 1.5, 2.0]}`), ``, `{"b":1,"a":[true,null,"x",1.5,2]}`},
		{"no input", body(`return {"is": input == None}`), ``, `{"is":true}`},
		{"its input", body(`return {"n": input["list"][1]["n"] + 1}`), `{"list":[0,{"n":41}]}`, `{"n":42}`},
		{"the order of a map", body(`return {"names": list(input.keys())}`), `{"z":1,"a":2,"m":3}`, `{"names":["z","a","m"]}`},
		{"a large number", body(`return {"n": input["n"] + 1}`), `{"n":9007199254740993}`, `{"n":9007199254740994}`},
		{"a set", body(`return {"n": len(set([1, 1, 2]))}`), ``, `{"n":2}`},
		{"while", body(`n = 0`, `while n < 5:`, `  n += 1`, `return {"n": n}`), ``, `{"n":5}`},
		{"a tuple", body(`return {"t": (1, 2)}`), ``, `{"t":[1,2]}`},
		{"signs", body(`return {"s": "<&>é\n"}`), ``, `{"s":"<&>é\n"}`},
		{"a function of its own", "def f(x):\n  return x * 2\ndef run(input):\n  return {\"n\": f(4)}\n", ``, `{"n":8}`},
		{"a value that is run", "run = lambda input: {}\n", ``, `{}`},
	} {
		if r := ran(t, Job{Code: c.code, Input: json.RawMessage(c.input)}); r.Reason != "" || string(r.Answer) != c.answer {
			t.Errorf("%s: %+v, answer %s", c.name, r, r.Answer)
		}
	}
}

func TestWhatEndsAScript(t *testing.T) {
	calls := []string{"sample.read"}
	for _, c := range []struct {
		name, code, reason, details string
		line                        int
	}{
		{"no code", ``, ScriptError, "undefined: run", 0},
		{"no run", "x = 1\n", ScriptError, "undefined: run", 0},
		{"a run that is none", "run = 1\n", ScriptError, "undefined: run", 0},
		{"another form", "def run(input):\n  return {\n", ScriptError, "", 3},
		{"an unknown name", body(`x = 1`, `return missing`), ScriptError, "undefined: missing", 3},
		{"print", body(`print("x")`, `return {}`), ScriptError, "undefined: print", 2},
		{"load", "x = 1\nload(\"other\", \"y\")\n" + body(`return {}`), ScriptError, "undefined: load", 2},
		{"load inside", body(`load("other", "y")`, `return {}`), ScriptError, "", 2},
		{"itself", "def f(n):\n  return f(n)\n" + body(`return f(1)`), ScriptError, "function f called recursively", 2},
		{"fail", body(`x = 1`, `fail("no", "titles")`), ScriptError, "fail: no titles", 3},
		{"an error in a function", "def f(x):\n  return x[0]\n" + body(`return f([])`), ScriptError, "index 0 out of range: empty list", 2},
		{"an error on the top", "x = 1 // 0\n" + body(`return {}`), ScriptError, "floored division by zero", 1},
		{"no answer", body(`x = 1`), NotDeclared, "answer: NoneType", 0},
		{"a list", body(`return []`), NotDeclared, "answer: list", 0},
		{"a function in it", body(`return {"f": run}`), NotDeclared, "answer: function", 0},
		{"a set in it", body(`return {"s": set([1])}`), NotDeclared, "answer: set", 0},
		{"bytes in it", body(`return {"s": b"x"}`), NotDeclared, "answer: bytes", 0},
		{"a number for a name", body(`return {1: 1}`), NotDeclared, "answer: a name of the type int", 0},
		{"no number", body(`return {"n": float("nan")}`), NotDeclared, "answer: no number", 0},
		{"a text that isn't one", body(`return {"s": "é"[:1]}`), NotDeclared, "answer: a text that isn't one", 0},
		{"another command", body(`x = 1`, `return call("sample.write", {})`), NotDeclared, "command: sample.write", 3},
		{"another command planned", body(`return plan("sample.write")`), NotDeclared, "command: sample.write", 2},
		{"a map as an input", body(`return call("sample.read", {"a": {"b": 1}})`), NotDeclared, "input: a", 2},
		{"a list in a list", body(`return call("sample.read", {"a": [[1]]})`), NotDeclared, "input: a", 2},
		{"a number as a name", body(`return call("sample.read", {1: 1})`), NotDeclared, "input: int", 2},
		{"none as an input", body(`return call("sample.read", {"a": None})`), ValueMissing, "input: a", 2},
		{"an empty text", body(`return call("sample.read", {"a": ["x", ""]})`), ValueMissing, "input: a", 2},
		{"an empty list", body(`return call("sample.read", {"a": []})`), ValueMissing, "input: a", 2},
		{"another parameter", body(`return call("sample.read", other = 1)`), ScriptError, `call: unexpected keyword argument "other"`, 2},
		{"no command", body(`return call()`), ScriptError, "call: missing argument for command", 2},
	} {
		r := ran(t, Job{Code: c.code, Calls: calls})
		if r.Reason != c.reason || r.Answer != nil || r.Ask != nil || r.Details == "" || c.details != "" && r.Details != c.details {
			t.Errorf("%s: %+v", c.name, r)
		}
		if r.Line != c.line {
			t.Errorf("%s: line %d, not %d", c.name, r.Line, c.line)
		}
	}
}

// A code that is only read never runs, and its first error has a line.
func TestACodeIsRead(t *testing.T) {
	for _, c := range []struct {
		name, code, details string
		line                int
	}{
		{"good", body(`return {}`), "", 0},
		{"one that would fail", "x = 1 // 0\n" + body(`return call("x", {})`), "", 0},
		{"one that would not end", "def f():\n  while True:\n    pass\nf()\n" + body(`return {}`), "", 0},
		{"a value that is run", "run = 1\n", "", 0},
		{"no run", "x = 1\n", "undefined: run", 0},
		{"another form", "def run(input)\n  return {}\n", "got newline, want ':'", 1},
		{"an unknown name", body(`return missing`), "undefined: missing", 2},
		{"load", "load(\"a\", \"b\")\n" + body(`return {}`), "undefined: load", 1},
	} {
		r := ran(t, Job{Code: c.code, Check: true})
		reason := ScriptError
		if c.details == "" {
			reason = ""
		}
		if r.Reason != reason || r.Details != c.details || r.Line != c.line || r.Steps != 0 {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

// Each limit, the last that is let through and the first that isn't.
func TestTheLimitsOfTheLanguage(t *testing.T) {
	text := func(n int) string { return strings.Repeat("x", n) }
	// inside is a JSON text of n bytes: {"s":"x…"}.
	inside := func(n int) json.RawMessage { return json.RawMessage(`{"s":"` + text(n-8) + `"}`) }
	nested := func(n int) string { // n levels with the answer's own map
		return body(`v = 1`, fmt.Sprintf(`for i in range(%d):`, n-1), `  v = [v]`, `return {"v": v}`)
	}
	asked := func(sizes ...int) (out []Asked) {
		for range sizes {
			out = append(out, Asked{Ask: Ask{Kind: Plan, Command: "a", With: json.RawMessage(`{}`)}, Answer: inside(sizes[len(out)])})
		}
		return out
	}
	asks := func(n int) Job {
		return Job{Code: body(fmt.Sprintf(`for i in range(%d):`, n), `  plan("a")`, `return {}`), Calls: []string{"a"}, Asked: asked(slices.Repeat([]int{8}, min(n, mostAsks))...)}
	}
	code := func(n int) Job {
		c := body(`return {}`) + "#"
		return Job{Code: c + text(n-len(c))}
	}
	gives := func(n int) Job { return Job{Code: body(fmt.Sprintf(`return {"s": "x" * %d}`, n-8))} }
	with := func(n int) Job {
		return Job{Code: body(fmt.Sprintf(`return call("a", {"s": "x" * %d})`, n-8)), Calls: []string{"a"}}
	}
	ok := body(`return {}`)
	for _, c := range []struct {
		name        string
		last, first Job
		details     string
	}{
		{"code", code(mostCode), code(mostCode + 1), "code: 65537 of 65536"},
		{"input", Job{Code: ok, Input: inside(mostInput)}, Job{Code: ok, Input: inside(mostInput + 1)}, "input: 262145 of 262144"},
		{"one answer", Job{Loose: true, Code: ok, Asked: asked(mostAnswer)}, Job{Code: ok, Asked: asked(8, mostAnswer+1)}, "answer 2: 262145 of 262144"},
		{"all answers", Job{Loose: true, Code: ok, Asked: asked(slices.Repeat([]int{mostAnswer}, 4)...)}, Job{Code: ok, Asked: asked(mostAnswer, mostAnswer, mostAnswer, mostAnswer, 8)}, "answers: 1048584 of 1048576"},
		{"asks", asks(mostAsks), asks(mostAsks + 1), "asks: 20"},
		{"what it returns", gives(mostGiven), gives(mostGiven + 1), "answer: more than 65536"},
		{"inputs", with(mostGiven), with(mostGiven + 1), "input: more than 65536"},
	} {
		if r := ran(t, c.last); r.Reason != "" {
			t.Errorf("%s: the last one: %+v", c.name, r)
		}
		if r := ran(t, c.first); r.Reason != OverLimit || r.Details != c.details {
			t.Errorf("%s: the first one: %+v", c.name, r)
		}
	}
	if r := ran(t, Job{Code: nested(mostDeep)}); r.Reason != "" {
		t.Errorf("%d levels: %+v", mostDeep, r)
	}
	if r := ran(t, Job{Code: nested(mostDeep + 1)}); r.Reason != NotDeclared || r.Details != "answer: deeper than 20" {
		t.Errorf("%d levels: %+v", mostDeep+1, r)
	}
	// A number of more digits than an answer has room for is not written first.
	if r := ran(t, Job{Code: body(`n = 3`, `for i in range(19):`, `  n *= n`, `return {"n": n}`)}); r.Reason != OverLimit || r.Details != "answer: more than 65536" {
		t.Errorf("a long number: %+v", r)
	}
}

// The steps of a loop are counted, the last one that fits is let through and the
// next isn't, with the line it stood at.
func TestTheLimitOfSteps(t *testing.T) {
	loops := func(n uint64) Result {
		return ran(t, Job{Code: body(fmt.Sprintf(`for i in range(%d):`, n), `  pass`, `return {}`)})
	}
	one, two := loops(1000).Steps, loops(2000).Steps
	each := (two - one) / 1000
	if each == 0 {
		t.Fatalf("a loop has no steps: %d, %d", one, two)
	}
	n := 1000 + (mostSteps-one)/each
	if r := loops(n); r.Reason != "" || r.Steps > mostSteps || r.Steps+each <= mostSteps {
		t.Errorf("%d loops: %+v", n, r)
	}
	if r := loops(n + 1); r.Reason != OverLimit || r.Details != "steps: 1000000" || r.Steps != mostSteps || r.Line < 2 || r.Line > 4 {
		t.Errorf("%d loops: %+v", n+1, r)
	}
	if r := ran(t, Job{Code: "def f():\n  while True:\n    pass\nf()\n"}); r.Reason != OverLimit || r.Line < 1 || r.Line > 3 {
		t.Errorf("without an end on the top: %+v", r)
	}
}

// A script is started again for each thing it asks for, and gets what it asked
// before; the same input gives the same asks and the same answer.
func TestAScriptAsks(t *testing.T) {
	job := Job{
		Code: body(
			`found = plan("sample.read", {"n": 2, "a": ["x", True]})`,
			`names = []`,
			`for t in found["titles"]:`,
			`  names.append(call("sample.write", {"title": t})["name"])`,
			`return {"names": names, "n": input["n"]}`),
		Input: json.RawMessage(`{"n":7}`), Calls: []string{"sample.read", "sample.write"},
	}
	answers := []string{`{"titles":["t1","t2"]}`, `{"name":"one"}`, `{"name":"two"}`}
	asks := []string{`plan sample.read {"a":["x",true],"n":2}`, `call sample.write {"title":"t1"}`, `call sample.write {"title":"t2"}`}
	for i := range answers {
		for range 2 {
			r := ran(t, job)
			if r.Ask == nil || r.Ask.Kind+" "+r.Ask.Command+" "+string(r.Ask.With) != asks[i] {
				t.Fatalf("ask %d: %+v", i+1, r)
			}
		}
		job.Asked = append(job.Asked, Asked{Ask: *run(job).Ask, Answer: json.RawMessage(answers[i])})
	}
	for range 2 {
		if r := ran(t, job); string(r.Answer) != `{"names":["one","two"],"n":7}` {
			t.Fatalf("%+v", r)
		}
	}

	// It asks for something else this time.
	other := job
	other.Asked = slices.Clone(job.Asked)
	other.Asked[1].With = json.RawMessage(`{"title":"t9"}`)
	if r := ran(t, other); r.Reason != ScriptError || r.Details != "ask 2: different" || r.Line != 5 {
		t.Errorf("another input: %+v", r)
	}
	// One that asks for less than it did isn't the one it was either, unless it
	// is only tried.
	for n, lines := range [][]string{{`return {}`}, {`x = call("a", {"title": "t1"})`, `return {}`}} {
		less := Job{Code: body(lines...), Calls: []string{"a"}, Asked: []Asked{
			{Ask: Ask{Kind: Call, Command: "a", With: json.RawMessage(`{"title":"t1"}`)}, Answer: json.RawMessage(`{}`)},
			{Ask: Ask{Kind: Call, Command: "a", With: json.RawMessage(`{"title":"t2"}`)}, Answer: json.RawMessage(`{}`)},
		}}
		if r := ran(t, less); r.Reason != ScriptError || r.Details != fmt.Sprintf("asks: %d of 2", n) || r.Answer != nil {
			t.Errorf("%d of 2 asks: %+v", n, r)
		}
		if less.Loose = true; string(ran(t, less).Answer) != `{}` {
			t.Errorf("%d of 2 asks, tried: %+v", n, ran(t, less))
		}
		// What it ends by itself keeps its own reason.
		less.Loose, less.Code = false, body(append(lines[:n:n], `fail("x")`)...)
		if r := ran(t, less); r.Reason != ScriptError || r.Details != "fail: x" {
			t.Errorf("failed after %d of 2 asks: %+v", n, r)
		}
	}
	other.Asked[1] = job.Asked[1]
	other.Asked[1].Kind = Plan
	if r := ran(t, other); r.Reason != ScriptError || r.Details != "ask 2: different" {
		t.Errorf("a plan where a call was: %+v", r)
	}

	// Another code is tried with what an earlier run got, in whatever order.
	loose := job
	loose.Loose = true
	loose.Code = body(
		`two = call("sample.write", {"title": "t2"})["name"]`,
		`one = call("sample.write", {"title": "t1"})["name"]`,
		`return {"names": [two, one]}`)
	if r := ran(t, loose); string(r.Answer) != `{"names":["two","one"]}` {
		t.Errorf("in another order: %+v", r)
	}
	// Each answer is given once.
	loose.Code = body(`call("sample.write", {"title": "t2"})`, `call("sample.write", {"title": "t2"})`, `return {}`)
	if r := ran(t, loose); r.Ask == nil || string(r.Ask.With) != `{"title":"t2"}` {
		t.Errorf("the same twice: %+v", r)
	}
	// What it can't be given is no input of the script.
	if r := ran(t, Job{Code: body(`return {}`), Input: json.RawMessage(`{"n":1e999}`)}); r.Reason != ScriptError || r.Details != "input: a number too large" {
		t.Errorf("a number too large: %+v", r)
	}
}

// A message of the script's own is cut, and is a text whatever it was made of.
func TestAMessageIsCut(t *testing.T) {
	r := ran(t, Job{Code: body(`fail("é" * 5000)`)})
	if r.Reason != ScriptError || len(r.Details) > mostDetails || len(r.Details) < mostDetails-2 {
		t.Errorf("%d bytes, %+v", len(r.Details), r.Reason)
	}
	if r := ran(t, Job{Code: body(`fail("a\x00" + "é"[:1])`)}); r.Details != "fail: a\ufffd\ufffd" {
		t.Errorf("%q", r.Details)
	}
}
