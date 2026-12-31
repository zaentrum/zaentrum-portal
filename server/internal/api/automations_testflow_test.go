package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/script"
)

// A test of a flow (section Testing a flow) through portal-api's own routes,
// against services that check each pass and keep what they were asked for. The
// fault to keep out: a service that is asked to change something, or an answer
// that no service gave and no admin typed.

// ─── what the tests share ────────────────────────────────────────────────────

// testCatalog is a catalog with more: a command that waits for its end, one whose
// plan says that there is nothing to do, a read that waits, one that takes a GraphQL
// document in its address, and one whose plan changes something itself. It
// publishes a fact with an example.
func testCatalog() jsonMap {
	d := callCatalog(retried(jobWait), clearing(),
		gql("watch", "query", "Watch { done: watch { job } }", jsonMap{}, openRead(), jsonMap{"wait": jobWait}),
		jsonMap{"name": "raw", "summary": "raw", "method": "GET", "path": "/query", "automation": true, "data": []string{},
			"params": []jsonMap{{"name": "doc", "in": "query", "type": "string"}}},
		jsonMap{"name": "named", "summary": "named", "method": "GET", "path": "/query?{doc}=1", "automation": true, "data": []string{},
			"params": []jsonMap{{"name": "doc", "type": "string", "required": true}}},
		jsonMap{"name": "sly", "summary": "sly", "method": "POST", "path": "/sly", "automation": true, "key": true, "data": []string{},
			"params":  []jsonMap{{"name": "doc", "in": "query", "type": "string"}},
			"confirm": jsonMap{"plan": jsonMap{"path": "/query?doc={doc}"}}})
	d["facts"] = []jsonMap{stepEnded(), merged(stepEnded(), jsonMap{"name": "catalog.step.left"})}
	return d
}

const stepExample = `{"itemId":"t1","state":"done"}`

// tries has a new portal-api of the environment carry out tests of flows. No
// runner is beside it.
func (e *callEnv) tries() {
	e.t.Helper()
	e.catalog.file("/facts/step-ended.json", strings.Replace(stepSchema, `"type":"object",`, `"type":"object","examples":[`+stepExample+`],`, 1))
	e.catalog.serve(testCatalog())
	trials := e.api.newTrials()
	e.api.trials.Store(trials)
	e.t.Cleanup(trials.Close)
}

// tested begins a test of own.<key>, and answers its page once it is over.
func (e *callEnv) tested(key string, body any) jsonMap {
	e.t.Helper()
	id := e.must(201, "POST", "/automations/own."+key+"/test", body)["id"].(string)
	return e.testOver(id)
}

func (e *callEnv) testOver(id string) (page jsonMap) {
	e.t.Helper()
	eventually(e.t, "the test ends", func() bool {
		page = e.must(200, "GET", "/automation-runs/"+id+"?drawing=1&limit=100", nil)
		return page["state"] != "running"
	})
	return page
}

func textOf(row jsonMap, name string) string {
	of, _ := row[name].(jsonMap)
	text, _ := of["text"].(string)
	return text
}

// cameTo is what the steps of a test came to, in their order, and its end: of each
// its path and state, how it ended, where its answer is from, and how often it was
// asked; of what tells what it says.
func cameTo(page jsonMap) string {
	out := []string{}
	rows := page["steps"].([]any)
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i].(jsonMap)
		s := strings.TrimSuffix(row["path"].(string), ":1")
		if row["kind"] == "plan" {
			s += " plan"
		}
		s += " " + row["state"].(string)
		for _, k := range []string{"exit", "reason", "code", "problem"} {
			if x, ok := row[k].(string); ok && x != "next" {
				s += " " + x
			}
		}
		if from, ok := row["answerFrom"].(string); ok {
			s += " <" + from
		}
		if row["cut"] == true {
			s += " cut"
		}
		tries, _ := row["tries"].([]any)
		s += strings.Repeat("!", len(tries))
		if row["kind"] == "tell" {
			s += " " + textOf(row, "given")
		}
		out = append(out, s)
	}
	end := page["state"].(string)
	if r, ok := page["reason"].(string); ok {
		end += " " + r
	}
	return strings.Join(append(out, end), "; ")
}

// tells is a step that tells x, and ends there.
func tells(x string) string { return "kind: tell\nshow:\n  x: \"" + x + "\"\n" }

const queueing = "kind: action\ncommand: catalog queue\nwith:\n  search: \"new\"\n"

func answers(of ...any) jsonMap {
	out := jsonMap{}
	for i := 0; i < len(of); i += 2 {
		out[of[i].(string)] = of[i+1]
	}
	return jsonMap{"answers": out}
}

func saying(answer any) jsonMap { return jsonMap{"answer": answer} }

// onlyRead holds what the services were asked from the n'th call on: nothing that
// changes something, each with a pass that says test, and none with a key.
func (e *callEnv) onlyRead(n int) {
	e.t.Helper()
	for _, c := range e.calls()[n:] {
		if c.changes() || !c.claims.Test || c.key != "" {
			e.t.Errorf("a test asked %s %s %s with the key %q and the pass %+v", c.method, c.target, c.body, c.key, c.claims)
		}
	}
}

// answersAll answers each command of testCatalog.
func (e *callEnv) answersAll() {
	e.saying(func(w http.ResponseWriter, c tookCall) {
		body := `{"done":{"hold":true}}`
		for word, is := range map[string]string{"Queueable": `{"queueable":{"titles":3,"fingerprint":"f1"}}`, "Queue(": `{"message":"queued 3"}`,
			"Find(": `{"total":3,"ids":["a","b"]}`, "Job": `{"id":"j7","state":"DONE"}`, "Watch": `{"job":"j7"}`, "Again(": `{"job":"j7"}`,
			"Held": `{"set":false}`, "Link": `{"url":"u","token":"hidden"}`, "Rotated": `{"token":"hidden","count":2}`} {
			if strings.Contains(c.body, word) {
				body = `{"done":` + is + `}`
			}
		}
		if strings.HasPrefix(c.target, "/things/") {
			saidJSON(200, `{"thing":7}`)(w, c)
			return
		}
		saidJSON(200, `{"data":`+body+`}`)(w, c)
	})
}

// ─── what each kind of step comes to ─────────────────────────────────────────

func TestATestOfEachKindOfStep(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.answersAll()
	e.publishedCode("inner", innerFlow("inner", takesTitle, held))
	e.draft("mine", handFlow("mine", held))
	e.catalog.serve(testCatalog())
	waits := "kind: wait\nfact: catalog.step.ended\nwhere:\n  itemId: \"t1\"\n"
	asks := "kind: ask\ntitle: \"next: on\"\nshow:\n  n: seven\nyes: s1\nno: s2\nlate: s3\n"
	model := "kind: model\nquestion: which\nanswer:\n  - name: pick\n    type: choice\n    values: [x, y]\n"
	yesNo := func(first string) string {
		return handFlow("mine", first, tells("{s0.by}"), tells("no"), tells("late"))
	}
	for name, c := range map[string]struct {
		code   string
		body   any
		want   string
		called float64 // how many are not called
		calls  int
	}{
		"a read is called": {handFlow("mine", finding, tells("{s0.total}")), nil,
			`s0 done!; s1 done {"x":3}; done`, 0, 1},
		"what changes something is not": {handFlow("mine", held, tells("{s0.hold}")), nil,
			`s0 not-called; done`, 1, 0},
		"it has the answer that is typed": {handFlow("mine", held, tells("{s0.hold}")), answers("s0", saying(jsonMap{"hold": "typed"})),
			`s0 done <typed; s1 done {"x":"typed"}; done`, 0, 0},
		"or fails as is typed": {handFlow("mine", held+"next: s1\nfailed: s2\n", tells("a")+"next: s2\n", tells("{s0.reason}")), answers("s0", jsonMap{"exit": "failed", "reason": "no-answer"}),
			`s0 failed failed no-answer <typed; s2 done {"x":"no-answer"}; done`, 0, 0},
		"or is late": {handFlow("mine", held+"limit: 1h\nnext: s1\nlate: s2\n", tells("a")+"next: s2\n", tells("late")), answers("s0", jsonMap{"exit": "late"}),
			`s0 failed late no-answer <typed; s2 done {"x":"late"}; done`, 0, 0},
		"its plan is asked": {handFlow("mine", queueing, tells("{s0.message}")), nil,
			`s0 plan done!; s0 not-called; done`, 1, 1},
		"a plan that is no read is not": {handFlow("mine", "kind: action\ncommand: catalog sly\nwith:\n  doc: \"mutation {{ hold }}\"\n"), nil,
			`s0 not-called; done`, 1, 0},
		"the same plan with a read": {handFlow("mine", "kind: action\ncommand: catalog sly\nwith:\n  doc: \"{{ held }}\"\n"), nil,
			`s0 plan done!; s0 not-called; done`, 1, 1},
		"a plan that says there is nothing to do": {handFlow("mine", "kind: action\ncommand: catalog clear\n", tells("after")), nil,
			`s0 plan done!; s0 done!; s1 done {"x":"after"}; done`, 0, 1},
		"a read whose address changes something": {handFlow("mine", "kind: action\ncommand: catalog raw\nwith:\n  doc: \"mutation {{ hold }}\"\n"), nil,
			`s0 not-called; done`, 1, 0},
		"the same address with a read": {handFlow("mine", "kind: action\ncommand: catalog raw\nwith:\n  doc: \"{{ held }}\"\n"), nil,
			`s0 done!; done`, 0, 1},
		"a name in its address that changes something": {handFlow("mine", "kind: action\ncommand: catalog named\nwith:\n  doc: \"mutation {{ hold }}\"\n"), nil,
			`s0 not-called; done`, 1, 0},
		"the same name with a read": {handFlow("mine", "kind: action\ncommand: catalog named\nwith:\n  doc: \"{{ held }}\"\n"), nil,
			`s0 done!; done`, 0, 1},
		"until its end, which is looked at once": {handFlow("mine", "kind: action\ncommand: catalog watch\nuntil-done: true\n", tells("{s0.job}")), nil,
			`s0 done!; s1 done {"x":"j7"}; done`, 0, 2},
		"until its end, of what is not called": {handFlow("mine", "kind: action\ncommand: catalog again\nwith:\n  id: x\nuntil-done: true\n", tells("{s0.job}")), answers("s0", saying(jsonMap{"job": "j9"})),
			`s0 done <typed; s1 done {"x":"j9"}; done`, 0, 0},
		"a value that is missing": {handFlow("mine", finding, "kind: action\ncommand: catalog hold\nwith:\n  id: \"{s0.none}\"\n"), nil,
			`s0 done!; s1 failed failed value-missing; failed value-missing`, 0, 1},
		"a time is not waited for": {handFlow("mine", "kind: wait\nfor: 1d\n", tells("after")), nil,
			`s0 done; s1 done {"x":"after"}; done`, 0, 0},
		"a fact is not": {handFlow("mine", waits, tells("{s0.state}")), nil,
			`s0 not-called; done`, 1, 0},
		"a fact that is typed": {handFlow("mine", waits, tells("{s0.state}")), answers("s0", saying(jsonMap{"itemId": "t1", "state": "done"})),
			`s0 done <typed; s1 done {"x":"done"}; done`, 0, 0},
		"a fact that isn't the one": {handFlow("mine", waits, tells("{s0.state}")), answers("s0", saying(jsonMap{"itemId": "t2", "state": "done"})),
			`s0 not-called; done`, 1, 0},
		"nobody is asked":         {yesNo(asks), nil, `s0 not-called; done`, 1, 0},
		"a yes that is typed":     {yesNo(asks), answers("s0", jsonMap{"exit": "yes"}), `s0 done yes <typed; s1 done {"x":"` + adminOne["preferred_username"].(string) + `"}; s2 done {"x":"no"}; s3 done {"x":"late"}; done`, 0, 0},
		"a no":                    {yesNo(asks), answers("s0", jsonMap{"exit": "no"}), `s0 done no <typed; s2 done {"x":"no"}; s3 done {"x":"late"}; done`, 0, 0},
		"nobody answers":          {yesNo(asks), answers("s0", jsonMap{"exit": "late"}), `s0 failed late no-answer <typed; s3 done {"x":"late"}; done`, 0, 0},
		"no automation is begun":  {handFlow("mine", runsStep("own.inner", "with:\n  title: x\n"), tells("{s0.state}")), nil, `s0 not-called; done`, 1, 0},
		"its answer is typed":     {handFlow("mine", runsStep("own.inner", "with:\n  title: x\n"), tells("{s0.state}")), answers("s0", saying(jsonMap{"state": "done"})), `s0 done <typed; s1 done {"x":"done"}; done`, 0, 0},
		"its failure is typed":    {handFlow("mine", runsStep("own.inner", "with:\n  title: x\n")+"next: s1\nfailed: s1\n", tells("{s0.reason}")), answers("s0", jsonMap{"exit": "failed", "reason": "its-own"}), `s0 failed failed its-own <typed; s1 done {"x":"its-own"}; done`, 0, 0},
		"no model is asked":       {handFlow("mine", model, tells("{s0.pick}")), nil, `s0 not-called; done`, 1, 0},
		"a model's answer":        {handFlow("mine", model, tells("{s0.pick}")), answers("s0", saying(jsonMap{"pick": "x"})), `s0 done <typed; s1 done {"x":"x"}; done`, 0, 0},
		"an end that failed":      {handFlow("mine", "kind: end\noutcome: failed\nreason: refused\n"), nil, `s0 failed refused; failed refused`, 0, 0},
		"a choice":                {handFlow("mine", finding, "kind: choose\nvalue: \"{s0.total}\"\ncases:\n  - name: many\n    least: 2\n    next: s2\n", tells("many")), nil, `s0 done!; s1 done many; s2 done {"x":"many"}; done`, 0, 1},
		"a command that is gone":  {handFlow("mine", finding, "kind: action\ncommand: catalog gone\n"), nil, `s0 done!; s1 failed failed not-declared not-offered; failed not-declared`, 0, 1},
		"an answer of its secret": {handFlow("mine", "kind: action\ncommand: catalog link\n", "kind: action\ncommand: catalog rotate\n", tells("{s1}")), answers("s1", saying(jsonMap{"token": "typed-one", "message": "m"})), `s0 done!; s1 plan done!; s1 done <typed; s2 done {"x":{"message":"m"}}; done`, 0, 2},
		"each item to its own end": {handFlow("mine", finding, loopOver("{s0.ids}", "", "x", holdStep("x", "{item}")), tells("{s1.done} {s1.failed} {s1.left}")), nil,
			`s0 done!; s1 done; s1:1[1]/x not-called; s1:1[2]/x not-called; s2 done {"x":"0 0 2"}; done`, 2, 1},
		"each branch to its own end": {handFlow("mine", "kind: parallel\nbranches:\n  - name: left\n    first: l\n    steps:\n"+
			indented(6, "- "+strings.TrimLeft(indented(2, holdStep("l", "a")), " "))+"  - name: right\n    first: r\n    steps:\n      - id: r\n        kind: tell\n        show:\n          x: r\n", tells("after")), nil,
			`s0 done; s0:1/l not-called; s0:1/r done {"x":"r"}; s1 done {"x":"after"}; done`, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e.t = t
			e.save("own.mine", c.code)
			before := len(e.calls())
			page := e.tested("mine", c.body)
			if got := cameTo(page); got != c.want {
				t.Errorf("it came to\n%s\nwant\n%s", got, c.want)
			}
			if page["test"] != true || page["notCalled"] != c.called || page["version"] != nil || page["revision"] == nil {
				t.Errorf("test %v, %v not called, version %v, revision %v", page["test"], page["notCalled"], page["version"], page["revision"])
			}
			if n := len(e.calls()) - before; n != c.calls {
				t.Errorf("%d calls, want %d", n, c.calls)
			}
			e.onlyRead(before)
			if page["next"] == nil && page["marks"] != nil {
				testMarksHold(t, page)
			}
			if b, _ := json.Marshal(page); strings.Contains(string(b), "hidden") || strings.Contains(string(b), "typed-one") {
				t.Errorf("a secret is in %s", b)
			}
		})
	}
	e.t = t
	if n := e.runs(); n != 0 {
		t.Errorf("%d runs", n)
	}
}

// testMarksHold holds the marks of a test to its rows, what a test alone says too.
func testMarksHold(t *testing.T, page jsonMap) {
	t.Helper()
	rows := page["steps"].([]any)
	for _, x := range page["marks"].([]any) {
		mark := x.(jsonMap)
		for _, y := range rows {
			row := y.(jsonMap)
			if row["path"] != mark["path"] || row["kind"] == "plan" || row["asked"] == true {
				continue
			}
			for _, k := range []string{"state", "answerFrom", "problem", "cut"} {
				if row[k] != mark[k] {
					t.Errorf("the mark of %s says %s %v, its row %v", mark["path"], k, mark[k], row[k])
				}
			}
			for _, exit := range mark["exits"].([]any) {
				if exit == "not-called" {
					t.Errorf("the mark of %s has an exit %s", mark["path"], exit)
				}
			}
			break
		}
	}
}

// testPages are the answers of beginning, reading and stopping a test.
func testPages(p *pages, e *callEnv) {
	t := e.t
	t.Helper()
	p.e, p.normal = e.autoEnv, sameEachTime()
	defer func() { p.normal = nil }()
	e.tries()
	e.answersAll()
	e.publishedCode("inner", innerFlow("inner", takesTitle, held))
	e.catalog.serve(testCatalog())
	e.draft("mine", handFlow("mine", finding, queueing, runsStep("own.inner", "with:\n  title: \"{s1.message}\"\n"), tells("after")))
	const mine, run = "/automations/own.mine", "/automation-runs/"
	over := func(file, id string) {
		t.Helper()
		e.testOver(id)
		testMarksHold(t, p.take(file, 200, "GET", run+id+"?drawing=1", nil))
	}

	release := e.gated()
	defer release()
	before := len(e.calls())
	id := e.must(201, "POST", mine+"/test", nil)["id"].(string)
	eventually(t, "the call has arrived", func() bool { return len(e.calls()) == before+1 })
	p.take("test-going", 200, "GET", run+id+"?drawing=1", nil)
	p.take("test-goes-on", 409, "POST", mine+"/test", nil)
	p.take("test-stop", 200, "POST", run+id+"/stop", nil)
	over("test-stopped", id)
	release()
	e.answersAll()
	over("test-not-called", e.must(201, "POST", mine+"/test", answers("s1", saying(jsonMap{"message": "queued 3"})))["id"].(string))
	over("test-done", e.must(201, "POST", mine+"/test", answers("s1", saying(jsonMap{"message": "queued 3"}), "s2", saying(jsonMap{"state": "done"})))["id"].(string))
	p.take("test-changed-meanwhile", 409, "POST", mine+"/test", jsonMap{"revision": 1})
	p.take("test-no-draft", 409, "POST", "/automations/own.inner/test", nil)
}

// What was not called is shown with what it would have been given: the call with
// its request, as it was built and not sent, and an automation with its input.
func TestATestShowsWhatIsNotCalled(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.answersAll()
	e.publishedCode("inner", innerFlow("inner", takesTitle, held))
	e.draft("mine", handFlow("mine", queueing, runsStep("own.inner", "with:\n  title: \"{s0.message}\"\n")))
	page := e.tested("mine", answers("s0", saying(jsonMap{"message": "m1"})))
	rows := page["steps"].([]any)
	inner, call := rows[0].(jsonMap), rows[1].(jsonMap)
	if got := textOf(call, "request"); !strings.Contains(got, "mutation Queue(") || !strings.Contains(got, `\"fingerprint\":\"f1\"`) || strings.Contains(got, `"key"`) {
		t.Errorf("the request %s", got)
	}
	if call["tries"] != nil || textOf(call, "answer") != `{"message":"m1"}` || call["key"] != nil {
		t.Errorf("the call %v", call)
	}
	if got := textOf(inner, "given"); got != `{"title":"m1"}` || inner["automation"] != "own.inner" || inner["inner"] != nil {
		t.Errorf("the automation %v", inner)
	}
	if n := e.count(`SELECT count(*) FROM automation_runs`); n != 0 {
		t.Errorf("%d runs", n)
	}
}

// ─── the locks ───────────────────────────────────────────────────────────────

// Only a service that is known to refuse a test is asked: an addon by its own word
// at the command, true and nothing else.
func TestATestAsksNoServiceThatDoesNotKnowTests(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.install()
	e.draft("mine", handFlow("mine", "kind: action\ncommand: example items\n", "kind: action\ncommand: example sweep\n"))
	for _, c := range []struct {
		says any
		want string
	}{
		{nil, `s0 not-called; done`},
		{false, `s0 not-called; done`},
		{"true", `s0 not-called; done`},
		{1, `s0 not-called; done`},
		{true, `s0 done!; s1 not-called; done`},
	} {
		d := exampleDescriptor()
		if c.says != nil {
			for _, command := range d["commands"].([]jsonMap) {
				command["test"] = c.says
			}
		}
		e.addon.serve(d)
		before := len(e.calls())
		if got := cameTo(e.tested("mine", nil)); got != c.want {
			t.Errorf("test: %v came to %s, want %s", c.says, got, c.want)
		}
		if n := len(e.calls()) - before; (n == 1) != (c.says == true) || n > 1 {
			t.Errorf("test: %v, and %d calls", c.says, n)
		}
		e.onlyRead(before)
	}
}

// The request is judged as it goes out, whatever the service declares by then.
func TestWhatADescriptorSaysLaterOpensNothing(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.answersAll()
	e.publishedCode("mine", handFlow("mine", finding, queueing))
	ctx := context.Background()
	services := runnerServices{a: e.api, test: &testCalls{a: e.api, commands: map[string]bool{"catalog find": true, "catalog queue": true}}}
	run := automationRun{Automation: "own.mine", Version: 1, Run: "6f0c2a", Step: "s0:1", Call: 1, Test: true}
	e.exec(`INSERT INTO automation_tests (id, automation, code, declared, start, by_sub, began_at, until, held_by, held_at, last_entry, state)
		VALUES ('6f0c2a', 'own.mine', '', '{}', 'by-hand', 'x', now(), now() + interval '1 hour', 'me', now(), 1, 'running')`)
	may := services.may
	// A change that is called a read after its request was made, and a request that
	// was made before.
	for _, request := range []callRequest{
		{Command: "catalog find", Service: "catalog", Method: "POST", Target: "/query", Body: `{"query":"mutation { hold }"}`, Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "POST", Target: "/query", Body: `{"query":"query A { a } mutation B { b }","operationName":"A"}`, Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "POST", Target: "/query", Body: `{}`, Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "DELETE", Target: "/query", Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "PUT", Target: "/query", Body: `{"query":"{ a }"}`, Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "GET", Target: "/query", Body: "x", Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "GET", Target: "/query?query=mutation%7Bhold%7D", Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "GET", Target: "/query?a=1&doc=mutation+Hold+%7Bhold%7D", Timeout: 5},
		{Command: "catalog find", Service: "catalog", Method: "GET", Target: "/query?doc=%22%7D+mutation+%7Bhold%7D", Timeout: 5},
	} {
		if end := e.api.sendCall(ctx, request, run, may); end != callEnd(callUnasked{}) {
			t.Errorf("%s %s %s: %#v", request.Method, request.Target, request.Body, end)
		}
	}
	if n := len(e.calls()); n != 0 {
		t.Fatalf("%d calls", n)
	}
	// The same way out with a read, so that it is the request and nothing else.
	read := callRequest{Command: "catalog find", Service: "catalog", Method: "POST", Target: "/query", Body: `{"query":"query Find( { a }"}`, Timeout: 5}
	read.Body = `{"query":"{ total }"}`
	if end := e.api.sendCall(ctx, read, run, may); len(e.calls()) != 1 {
		t.Errorf("a read: %#v, %d calls", end, len(e.calls()))
	}
	e.onlyRead(0)

	// And with a command the tested text does not name, for an automation that is
	// gone, for a test that is over, and with the switch off nothing goes out at all.
	other := read
	other.Command = "catalog slow"
	if end := e.api.sendCall(ctx, other, run, may); end != callEnd(callBlocked{codeRefused}) {
		t.Errorf("a command it doesn't name: %#v", end)
	}
	e.exec(`UPDATE automation_tests SET held_at = now() - interval '61 seconds'`)
	if end := e.api.sendCall(ctx, read, run, may); end != callEnd(callBlocked{"stopped"}) {
		t.Errorf("nobody carries it out: %#v", end)
	}
	e.exec(`UPDATE automation_tests SET held_at = now(), until = now()`)
	if end := e.api.sendCall(ctx, read, run, may); end != callEnd(callBlocked{"stopped"}) {
		t.Errorf("past its time: %#v", end)
	}
	e.exec(`UPDATE automation_tests SET until = now() + interval '1 hour', ended_at = now(), state = 'done'`)
	if end := e.api.sendCall(ctx, read, run, may); end != callEnd(callBlocked{"stopped"}) {
		t.Errorf("one that is over: %#v", end)
	}
	e.exec(`UPDATE automation_tests SET ended_at = NULL, state = 'running'`)
	e.exec(`UPDATE automations SET removed_at = now() WHERE name = 'own.mine'`)
	if end := e.api.sendCall(ctx, read, run, may); end != callEnd(callBlocked{"removed"}) {
		t.Errorf("an automation that is gone: %#v", end)
	}
	e.api.cfg.AutomationsEnabled = false
	if end := e.api.sendCall(ctx, read, run, may); end != callEnd(callBlocked{"switched-off"}) {
		t.Errorf("switched off: %#v", end)
	}
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d calls", n)
	}
}

// portal-api is one of the services: it takes the pass of a test for what reads,
// while the test goes on, and for nothing that changes something.
func TestPortalAPITakesATestsPassForReadsAlone(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	e.exec(`INSERT INTO automation_tests (id, automation, code, declared, start, by_sub, began_at, until, held_by, held_at, last_entry, state)
		VALUES ('6f0c2a', 'own.mine', '', '{}', 'by-hand', 'x', now(), now() + interval '1 hour', 'me', now(), 1, 'running')`)
	read := func() (int, string) {
		t.Helper()
		claims := passFor("portal automations runs", "GET", "/automations/own.other/runs", "")
		claims.Test = true
		rec := sent(e.h, "GET", "/automations/own.other/runs", "", "Authorization", e.signed(claims))
		return rec.Code, rec.Body.String()
	}
	if code, body := read(); code != 200 {
		t.Errorf("a read: %d %s", code, body)
	}
	claims := passFor("portal automations pause", "POST", "/automations/own.other/pause", "")
	claims.Test = true
	if rec := sent(e.h, "POST", "/automations/own.other/pause", "", "Authorization", e.signed(claims), keyHeader, "6f0c2a/s0:1/1"); rec.Code != 403 {
		t.Errorf("a change: %d %s", rec.Code, rec.Body)
	}
	if by := e.pausedBy("own.other"); len(by) != 0 {
		t.Errorf("paused by %v", by)
	}
	e.exec(`UPDATE automation_tests SET ended_at = now(), state = 'done'`)
	if code, _ := read(); code == 200 {
		t.Error("a read for a test that is over is answered")
	}
}

// ─── a script ────────────────────────────────────────────────────────────────

// A script runs as it would: what it asks for that reads is called, of the rest
// each has the next typed answer, and without one the path ends there.
func TestATestOfAScript(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{}
	var mu sync.Mutex
	asked := []string{}
	host.says = func(_ context.Context, job script.Job) (script.Result, error) {
		if job.Check {
			return script.Result{}, nil
		}
		mu.Lock()
		defer mu.Unlock()
		n := len(job.Asked)
		if n > 0 {
			asked = append(asked, string(job.Asked[n-1].Answer))
		}
		ask := func(kind, command, with string) (script.Result, error) {
			return script.Result{Ask: &script.Ask{Kind: kind, Command: command, With: json.RawMessage(with)}}, nil
		}
		switch n {
		case 0:
			return ask(script.Call, "catalog find", `{"search":"new"}`)
		case 1:
			return ask(script.Plan, "catalog queue", `{"search":"new"}`)
		case 2:
			return ask(script.Call, "catalog queue", `{"search":"new"}`)
		case 3:
			return ask(script.Call, "catalog hold", `{"id":"x"}`)
		}
		return script.Result{Answer: json.RawMessage(`{"n":4}`)}, nil
	}
	e.api.UseScripts(host)
	e.tries()
	e.answersAll()
	e.draft("mine", handFlow("mine", scriptOf("def run(input):\n  return {}\n", "catalog find", "catalog queue", "catalog hold"), tells("{s0.n}")))
	calls := func(of ...any) jsonMap { return answers("s0", jsonMap{"calls": of}) }
	for name, c := range map[string]struct {
		body  any
		want  string
		asked string
	}{
		"nothing typed": {nil, `s0 not-called; s0 done!; s0 plan done!; s0 not-called; done`,
			`{"total":3,"ids":["a","b"]} {"queueable":{"titles":3,"fingerprint":"f1"}}`},
		"the first alone": {calls(saying(jsonMap{"message": "a"})), `s0 not-called; s0 done!; s0 plan done!; s0 done <typed; s0 not-called; done`,
			`{"total":3,"ids":["a","b"]} {"queueable":{"titles":3,"fingerprint":"f1"}} {"message":"a"}`},
		"both": {calls(saying(jsonMap{"message": "a"}), saying(jsonMap{"hold": "b"})), `s0 done; s0 done!; s0 plan done!; s0 done <typed; s0 done <typed; s1 done {"x":4}; done`,
			`{"total":3,"ids":["a","b"]} {"queueable":{"titles":3,"fingerprint":"f1"}} {"message":"a"} {"hold":"b"}`},
		"one that fails": {calls(jsonMap{"exit": "failed", "reason": "refused"}), `s0 failed failed refused; s0 done!; s0 plan done!; s0 failed refused <typed; failed refused`,
			`{"total":3,"ids":["a","b"]} {"queueable":{"titles":3,"fingerprint":"f1"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			e.t = t
			mu.Lock()
			asked = nil
			mu.Unlock()
			before := len(e.calls())
			page := e.tested("mine", c.body)
			if got := cameTo(page); got != c.want {
				t.Errorf("it came to\n%s\nwant\n%s", got, c.want)
			}
			mu.Lock()
			if got := strings.Join(asked, " "); got != c.asked {
				t.Errorf("the script was given\n%s\nwant\n%s", got, c.asked)
			}
			mu.Unlock()
			if n := len(e.calls()) - before; n != 2 {
				t.Errorf("%d calls", n)
			}
			e.onlyRead(before)
			testMarksHold(t, page)
		})
	}
}
