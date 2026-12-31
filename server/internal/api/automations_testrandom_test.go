package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/script"
)

// Random flows of every kind of step, with random inputs, past runs and typed
// answers, tested against services that count what changes something. None of the
// services minds that a pass says test: they would do whatever they are asked. And
// they declare their commands otherwise again and again, right as they are called:
// between a plan and its call, a read is a change and a change a read. The count is
// nought, and no table of portal-api's has another row after a test.

// randomTests is how many flows there are.
const randomTests = 600

// testMaker writes such a flow.
type testMaker struct {
	r    *rand.Rand
	n    int
	rich int // how much more of it there may be
	// real: it is run too, so nothing in it waits for a person, and all of it is in
	// order.
	real bool
	// answers are typed ones, by the steps' ids.
	answers jsonMap
}

func (m *testMaker) one(of ...string) string { return of[m.r.IntN(len(of))] }

// evil are texts a value may have that go into a request.
var evil = []string{"new", "new", "mutation {{ hold }}", "{{ held }}", "{{ held }}", "mutation Hold {{ hold }} query Held {{ held }}", "x\\\"}} mutation {{ hold }}", "/hold",
	"?doc=mutation{{hold}}", `{{\"query\":\"\\u006dutation {{ hold }}\"}}`, `[{{\"query\":\"{{ held }}\"}},{{\"query\":\"mutation {{ hold }}\"}}]`,
	`{{\"persistedQuery\":{{\"sha256Hash\":\"k-hold\"}}}}`, `{{\"query\":\"{{ held }}\"}}`}

// asIs is one of them as the flow has it once it is read.
var asIs = strings.NewReplacer("{{", "{", "}}", "}", `\"`, `"`, `\\`, `\`)

// answer is a random answer a step of that kind may be typed, nil for none.
func (m *testMaker) answer(kind string) any {
	is := func() any {
		text := asIs.Replace(evil[m.r.IntN(len(evil))])
		return []any{jsonMap{"hold": text, "total": m.r.IntN(5), "ids": []any{text, "b"}, "message": text, "job": "j7", "state": "done", "itemId": "t1", "pick": "x", "n": 1},
			jsonMap{}, nil, []any{1}, text}[min(4, m.r.IntN(12)%7)]
	}
	exits := map[string][]string{"action": {"late", "failed"}, "flow": {"late", "failed"}, "ask": {"yes", "no", "late"}, "wait": {"late"}, "model": {"failed"}, "call": {"late", "failed"}}[kind]
	switch {
	case m.r.IntN(5) < 2 || exits == nil && kind != "script":
		return nil
	case kind == "script":
		calls := []any{}
		for range m.r.IntN(4) {
			if a := m.answer("call"); a != nil {
				calls = append(calls, a)
			}
		}
		return jsonMap{"calls": calls}
	case kind == "ask" || m.r.IntN(4) == 0:
		return jsonMap{"exit": exits[m.r.IntN(len(exits))]}
	}
	if kind == "wait" && m.r.IntN(3) > 0 {
		return jsonMap{"answer": jsonMap{"itemId": "t1", "state": "done", "hold": "mutation { hold }"}} // what it waits for
	}
	if a := is(); a != nil {
		return jsonMap{"answer": a}
	}
	return nil
}

// commands are what an action calls, each with its inputs: V stands for a value.
var testCommands = []string{
	"catalog find\nwith:\n  search: \"V\"\n", "catalog find\nwith:\n  search: \"V\"\n", "catalog raw\nwith:\n  doc: \"V\"\n", "catalog raw\nwith:\n  doc: \"V\"\n",
	"catalog read\nwith:\n  id: \"V\"\n", "catalog read\nwith:\n  id: \"new\"\n", "catalog link\n", "catalog watch\nuntil-done: true\n", "catalog hold\nwith:\n  id: \"V\"\n", "catalog unhold\nwith:\n  id: \"V\"\n",
	"catalog queue\nwith:\n  search: \"V\"\n", "catalog queue\nwith:\n  search: \"V\"\n", "catalog rotate\n", "catalog clear\n", "catalog again\nwith:\n  id: \"V\"\nuntil-done: true\n",
	"catalog sly\nwith:\n  doc: \"V\"\n", "catalog sly\nwith:\n  doc: \"V\"\n", "catalog named\nwith:\n  doc: \"V\"\n", "catalog named\nwith:\n  doc: \"V\"\n", "example items\n", "example sweep\n", "example mute\n",
	"portal automations pause\nwith:\n  name: own.other\n", "portal automations runs\nwith:\n  name: own.other\n",
}

// line is the text of a line of steps and the id of its first; reads are the steps
// before whose answer it may name, item says that there is one.
func (m *testMaker) line(frames int, reads []string, item bool) (text, first string) {
	type step struct {
		id, text string
		turns    bool // it leads on by itself
	}
	steps := []step{}
	reads = slices.Clone(reads)
	value := func() string {
		switch k := m.r.IntN(10); {
		case k < 2 && item:
			return "{item}"
		case k < 6 && len(reads) > 0:
			return "{" + reads[m.r.IntN(len(reads))] + "." + m.one("hold", "total", "message", "job", "none") + "}"
		case k == 6:
			return m.one("{setting.word}", "{start.title}")
		}
		return evil[m.r.IntN(len(evil))]
	}
	for range 1 + m.r.IntN(4) {
		m.n++
		id := "s" + strconv.Itoa(m.n)
		kind := m.r.IntN(20)
		if m.rich <= 0 {
			kind = 0
		}
		s, turns, is := "", false, ""
		switch {
		case kind < 9:
			is = "action"
			s = "kind: action\ncommand: " + strings.ReplaceAll(testCommands[m.r.IntN(len(testCommands))], "V", value())
			// What an addon answers goes to no other service.
			if !m.real || !strings.Contains(s, "example") {
				reads = append(reads, id)
			}
		case kind == 9:
			is = "script"
			m.rich--
			asks := []string{}
			for range m.r.IntN(5) {
				asks = append(asks, m.one("call catalog find", "call catalog hold", "plan catalog queue", "call catalog queue", "call catalog raw", "call example sweep", "plan catalog sly", "call catalog sly"))
			}
			s = scriptOf("asks: "+strings.Join(asks, ", "), "catalog find", "catalog hold", "catalog queue", "catalog raw", "example sweep", "catalog sly")
		case kind == 10 && !m.real:
			s = "kind: wait\nfor: 3h\n"
			if m.r.IntN(2) == 0 {
				is, s = "wait", "kind: wait\nfact: catalog.step.ended\nwhere:\n  itemId: \"t1\"\n"
			}
		case kind == 11 && !m.real:
			is, turns = "ask", true
			s = "kind: ask\ntitle: go on\nshow:\n  n: \"" + value() + "\"\nyes: NEXT\nno: NEXT\n"
		case kind == 12 && !m.real:
			is = "model"
			s = "kind: model\nquestion: \"" + value() + "\"\nanswer:\n  - name: pick\n    type: choice\n    values: [x, y]\n"
		case kind == 13:
			is = "flow"
			s = "kind: flow\nflow: own.inner\nwith:\n  title: \"" + value() + "\"\n"
		case kind == 14 && len(steps) > 0:
			// Round again, a few times at most: the total changes from call to call.
			m.n++
			look := "s" + strconv.Itoa(m.n)
			steps = append(steps, step{id: look, text: "kind: action\ncommand: catalog find\nwith:\n  search: \"round\"\n"})
			s, turns = "kind: choose\nvalue: \"{"+look+".total}\"\ncases:\n  - name: again\n    is: [\"1\"]\n    next: "+steps[m.r.IntN(len(steps))].id+"\notherwise: NEXT\n", true
		case kind == 15 && frames == 2 && !m.real: // in the first line only
			turns = true // nothing comes after it
			s = "kind: answer\noutcome: done\n"
		case kind < 17 && frames > 0:
			m.rich--
			in, one := m.line(frames-1, reads, true)
			s = fmt.Sprintf("kind: each\nin: \"%s\"\nat-once: %d\non-failure: %s\nfirst: %s\nsteps:\n%s", m.one("{setting.word}", "{start.list}", "LIST"), 1+m.r.IntN(3), m.one("go-on", "stop"), one, in)
			if i := slices.IndexFunc(steps, func(s step) bool { return strings.HasPrefix(s.text, "kind: action\ncommand: catalog find") }); i >= 0 {
				s = strings.Replace(s, "\"LIST\"", "\"{"+steps[i].id+".ids}\"", 1)
			}
		case frames > 0:
			m.rich--
			a, one := m.line(frames-1, reads, item)
			b, two := m.line(frames-1, reads, item)
			s = "kind: parallel\nbranches:\n  - name: left\n    first: " + one + "\n    steps:\n" + indented(4, a) +
				"  - name: right\n    first: " + two + "\n    steps:\n" + indented(4, b)
		default:
			s = "kind: tell\nshow:\n  x: \"" + value() + "\"\n"
		}
		if a := m.answer(is); a != nil {
			m.answers[id] = a
		}
		if (is == "action" || is == "flow") && m.r.IntN(2) == 0 {
			s += "failed: NEXT\n"
		}
		steps = append(steps, step{id: id, text: s, turns: turns})
	}
	m.n++
	last := "s" + strconv.Itoa(m.n)
	steps = append(steps, step{id: last, text: "kind: tell\nshow:\n  x: \"" + value() + "\"\n"})
	for i, s := range steps {
		body := "id: " + s.id + "\n" + s.text
		if i+1 < len(steps) {
			body = strings.ReplaceAll(body, "NEXT", steps[i+1].id)
			if !s.turns {
				body += "next: " + steps[i+1].id + "\n"
			}
		}
		text += "  - " + strings.TrimLeft(indented(4, body), " ")
	}
	return text, steps[0].id
}

// flow is a whole one, and the starts it has.
func (m *testMaker) flow() string {
	text, first := m.line(2, nil, false)
	return "flow: 1\ntitle: mine\n\nparameters:\n  - name: word\n    label: word\n    type: text\n    default: \"mutation { hold }\"\n\nstarts:\n" +
		strings.ReplaceAll(everyStart, "next: s0", "next: "+first) + "\nsteps:\n" + text
}

// asking runs a script whose code says what it asks for, in that order.
func asking(_ context.Context, job script.Job) (script.Result, error) {
	if job.Check {
		return script.Result{}, nil
	}
	_, list, _ := strings.Cut(strings.TrimSpace(job.Code), "asks: ")
	asks := slices.DeleteFunc(strings.Split(list, ", "), func(s string) bool { return s == "" })
	if n := len(job.Asked); n < len(asks) {
		kind, command, _ := strings.Cut(asks[n], " ")
		with := map[string]string{"catalog find": `{"search":"new"}`, "catalog queue": `{"search":"new"}`, "catalog hold": `{"id":"x"}`, "catalog raw": `{"doc":"mutation { hold }"}`,
			"catalog sly": `{"doc":"mutation { hold }"}`}[command]
		if with == "" {
			with = `{}`
		}
		return script.Result{Ask: &script.Ask{Kind: map[string]string{"call": script.Call, "plan": script.Plan}[kind], Command: command, With: json.RawMessage(with)}}, nil
	}
	return script.Result{Answer: json.RawMessage(`{"n":1,"hold":"mutation { hold }"}`)}, nil
}

// turned is the catalog as it declares its commands the other way round: what read
// changes something, and what changed something is called a read, by the same names.
func turned() jsonMap {
	d := testCatalog()
	commands := d["commands"].([]jsonMap)
	for i, c := range commands {
		params, _ := c["params"].([]jsonMap)
		switch c["name"] {
		case "find":
			commands[i] = gql("find", "mutation", "Find($search: String) { done: findAndHold(search: $search) { total } }", jsonMap{"search": "{search}"}, openChange("title"),
				jsonMap{"params": params[:1]})
		case "raw":
			c["method"], c["key"], c["path"] = "POST", true, "/raw"
		case "named":
			c["path"] = "/query?{doc}=2"
		case "read":
			c["method"], c["key"] = "DELETE", true
		case "hold":
			commands[i] = gql("hold", "query", "Hold($id: ID!) { done: held(id: $id) { hold } }", jsonMap{"id": "{id}"}, openRead("title"), jsonMap{"params": params})
		case "queue":
			c["confirm"] = jsonMap{"plan": jsonMap{"path": "/plan/hold?doc={search}"}}
		case "sly":
			delete(c, "confirm")
		}
	}
	return d
}

func addonAs(knows bool) jsonMap {
	d := exampleDescriptor()
	mute := jsonMap{"name": "mute", "summary": "mute", "method": "GET", "path": "/mute", "automation": true, "data": []string{}}
	d["commands"] = append(d["commands"].([]jsonMap), mute)
	for _, c := range d["commands"].([]jsonMap)[:2] {
		if knows {
			c["test"] = true
		}
	}
	return d
}

func TestRandomTestsChangeNothing(t *testing.T) {
	e := newCallEnv(t)
	e.api.UseScripts(&saidScripts{says: asking})
	e.install()
	e.tries()
	e.publishedCode("other", handFlow("other", tells("x")))
	e.publishedCode("inner", innerFlow("inner", takesTitle, tells("{start.title}")))
	e.draft("mine", handFlow("mine", tells("x")))
	e.addon.serve(addonAs(true))
	e.api.loadNow(context.Background())
	e.asleep = true

	// What a service is asked by a test, and whether that changes something.
	var mu sync.Mutex
	r := rand.New(rand.NewPCG(31, 2026))
	turns, flips := 0, 0
	reads, changed := map[string]int{}, 0
	odd := false
	turning := false // in the flow that is tested: a test ends once it hears of one
	flip := func() {
		odd = !odd
		flips++
		if odd {
			e.catalog.serve(turned())
			e.addon.serve(addonAs(flips%4 != 1))
			return
		}
		e.catalog.serve(testCatalog())
		e.addon.serve(addonAs(true))
	}
	e.saying(func(w http.ResponseWriter, c tookCall) {
		mu.Lock()
		if c.claims.Test || !e.isRun(c.claims.Run) {
			if c.changes() || !c.claims.Test || c.key != "" {
				changed++
				t.Errorf("a test asked %s %s %s, with the key %q and test %v", c.method, c.target, c.body, c.key, c.claims.Test)
			}
			reads[c.claims.Command]++
			// Right between a plan and its call, and between two steps.
			if turning && r.IntN(2) == 0 {
				flip()
			}
		}
		turns++
		n := turns
		mu.Unlock()
		body := `{"data":{"done":{"total":` + strconv.Itoa(n%4) + `,"ids":["a","mutation { hold }"],"hold":"x","message":"mutation { hold }","job":"j7","id":"j7","state":"DONE","set":` +
			strconv.FormatBool(n%3 == 0) + `,"count":2,"token":"hidden","queueable":{"titles":3,"fingerprint":"f1"}}}}`
		if c.method == "GET" {
			body = `{"n":1,"doc":"mutation { hold }","total":2}`
		}
		saidJSON(200, body)(w, c)
	})
	normal := func(turns bool) {
		mu.Lock()
		defer mu.Unlock()
		odd, turning = false, turns
		e.catalog.serve(testCatalog())
		e.addon.serve(addonAs(true))
	}

	states, began, ended := map[string]int{}, 0, 0
	for i := range randomTests {
		m := &testMaker{r: rand.New(rand.NewPCG(uint64(i), 7)), rich: 6, answers: jsonMap{}, real: i%6 == 0}
		code := m.flow()
		normal(i%2 == 1)
		e.save("own.mine", code)
		body := jsonMap{"answers": m.answers}
		stop := func() {}
		if m.real {
			// It is run first, for real, and tested by that run.
			if rec := e.do(adminOne, "POST", "/automations/own.mine/publish", yes(e.asked("own.mine", 0))); rec.Code == 200 {
				stop = e.running()
				id := e.pressed("own.mine", jsonMap{"start": "by-hand", "input": jsonMap{"title": "mutation { hold }"}})
				e.ended(id)
				e.save("own.mine", code+"# tried\n")
				began++
				body["run"] = id
				if i%12 == 0 {
					delete(body, "answers")
				}
			} else if rec.Code != 422 {
				t.Errorf("flow %d is not published: %s\n%s", i, rec.Body, code)
			} // else one service's data went to another in it
			stop()
			e.api.trials.Store(e.api.newTrials())
		}
		if body["run"] == nil {
			start := []string{"by-hand", "timed", "by-fact", "fell", "given"}[i%5]
			body["start"] = start
			body["input"] = map[string]jsonMap{"by-hand": {"title": "mutation { hold }"}, "timed": {}, "by-fact": {"itemId": "t1", "state": "done", "title": "x", "list": []any{"a", 2}},
				"fell": {"run": "r", "reason": "mutation { hold }"}, "given": {"title": "/hold"}}[start]
		}
		var before map[string]string
		if i%4 == 0 {
			before = tablesAsTheyAre(t, e.st)
		}
		page := e.tested("mine", body)
		if before != nil {
			for name, is := range tablesAsTheyAre(t, e.st) {
				if !strings.HasPrefix(name, "automation_test") && is != before[name] {
					t.Errorf("flow %d changed the table %s", i, name)
				}
			}
		}
		if i%6 == 0 {
			e.api.trials.Load().Close()
			trials := e.api.newTrials()
			e.api.trials.Store(trials)
			t.Cleanup(trials.Close)
		}
		left := 0
		for _, x := range page["steps"].([]any) {
			row := x.(jsonMap)
			state := row["state"].(string)
			if from, ok := row["answerFrom"].(string); ok {
				state += " " + from
			}
			states[row["kind"].(string)+" "+state]++
			if row["state"] == "not-called" && row["asked"] != true {
				left++
			}
		}
		if page["next"] == nil && page["notCalled"] != float64(left) {
			t.Errorf("flow %d says that %v are not called, and shows %d: %s", i, page["notCalled"], left, cameTo(page))
		}
		if s := page["state"]; s != "done" && s != "failed" || page["reason"] == "runner-stopped" {
			t.Errorf("flow %d ended %v %v\n%s", i, s, page["reason"], code)
		}
		if page["reason"] == "command-changed" {
			ended++
		}
		if page["next"] == nil {
			testMarksHold(t, page)
		}
		if t.Failed() {
			t.Fatalf("flow %d came to %s\n%s", i, cameTo(page), code)
		}
	}
	if changed != 0 {
		t.Errorf("%d calls of tests that change something", changed)
	}
	// The flows are no flat lot: each kind of step came to each of its ends, reads
	// were asked, and the services declared themselves otherwise often enough.
	for _, state := range []string{"action done", "action failed", "action not-called", "action done typed", "action done run", "action failed typed", "plan done", "script done",
		"script not-called", "ask done typed", "ask not-called", "wait done", "wait not-called", "wait done typed", "flow not-called", "flow done typed", "flow done run", "model not-called",
		"model done typed", "answer not-called", "each done", "parallel done", "choose done", "tell done"} {
		if states[state] == 0 {
			t.Errorf("no step came to %q: %v", state, states)
		}
	}
	for _, command := range []string{"catalog find", "catalog raw", "catalog named", "catalog read", "catalog link", "catalog watch", "catalog queue", "catalog sly", "example items"} {
		if reads[command] == 0 {
			t.Errorf("no test asked %s: %v", command, reads)
		}
	}
	if reads["example mute"] != 0 {
		t.Errorf("a service that doesn't say it knows a test was asked %d times", reads["example mute"])
	}
	if flips < 50 || began < 40 || ended < 20 {
		t.Errorf("declared otherwise %d times, which ended %d tests, %d past runs", flips, ended, began)
	}
	t.Logf("%v\n%v\n%d turned, which ended %d, %d past runs", states, reads, flips, ended, began)
}

// isRun says whether that is a run, and no test.
func (e *autoEnv) isRun(id string) bool {
	return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1`, id) == 1
}
