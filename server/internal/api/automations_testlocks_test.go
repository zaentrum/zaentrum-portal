package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/script"
)

// What a request does at the services of these tests, and the locks held to it.

// ─── what the services do ────────────────────────────────────────────────────

// changing are the fields of the services that change something, and kept the
// documents they keep, by their hash. This is the one thing said of what changes:
// it looks for no word a request is made of, as the lock does, but for what the
// service would carry out.
var (
	changing = []string{"hold", "holdOriginal", "unhold", "queue", "rotate", "clear", "again", "findAndHold"}
	kept     = map[string]string{"k-hold": "mutation { hold }", "k-held": "{ held }"}
)

// changes says whether the services change something for the request.
func (c tookCall) changes() bool {
	path, query, _ := strings.Cut(c.target, "?")
	switch {
	case c.method == "POST" && path == "/query":
		return wouldChange(c.body) || inAddress(query)
	case c.method != "GET" || c.body != "":
		return true
	case path == "/query", path == "/plan/hold":
		return inAddress(query)
	case strings.HasPrefix(path, "/things/"), path == "/items":
		return false
	}
	return true // no route that is known to read
}

// inAddress: these services take a document wherever it stands in an address.
func inAddress(query string) bool {
	values, err := url.ParseQuery(query)
	if err != nil {
		return true
	}
	for name, of := range values {
		if wouldChange(name) || slices.ContainsFunc(of, wouldChange) {
			return true
		}
	}
	return false
}

// wouldChange reads a text as a service does: JSON with a document, or with the
// hash of one that is kept, or a document.
func wouldChange(text string) bool {
	var v any
	if json.Unmarshal([]byte(text), &v) == nil {
		return wouldChangeOf(v)
	}
	return slices.ContainsFunc(rootFields(text), func(field string) bool { return slices.Contains(changing, field) })
}

func wouldChangeOf(v any) bool {
	switch v := v.(type) {
	case []any:
		return slices.ContainsFunc(v, wouldChangeOf)
	case map[string]any:
		for name, is := range v {
			text, _ := is.(string)
			switch name {
			case "variables":
				continue // values, which nothing carries out
			case "query":
				if wouldChange(text) {
					return true
				}
			case "sha256Hash":
				if wouldChange(kept[text]) {
					return true
				}
			}
			if wouldChangeOf(is) {
				return true
			}
		}
	}
	return false
}

// rootFields are the fields at the root of each operation of a document, without
// their aliases.
func rootFields(doc string) (out []string) {
	letter := func(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
	deep, args := 0, 0
	for i := 0; i < len(doc); i++ {
		switch c := doc[i]; {
		case c == '{' && args == 0:
			deep++
		case c == '}' && args == 0:
			deep--
		case c == '(':
			args++
		case c == ')':
			args--
		case letter(c):
			from := i
			for i+1 < len(doc) && letter(doc[i+1]) {
				i++
			}
			if deep == 1 && args == 0 && !strings.HasPrefix(strings.TrimLeft(doc[i+1:], " "), ":") {
				out = append(out, doc[from:i+1])
			}
		}
	}
	return out
}

func TestTheServicesKnowWhatChangesSomething(t *testing.T) {
	for _, c := range []struct {
		method, target, body string
		want                 bool
	}{
		{"POST", "/query", `{"query":"query Find($a: A) { done: find(hold: 1) { hold } }"}`, false},
		{"POST", "/query", `{"query":"mutation Hold { done: holdOriginal(id: 1) { set } }"}`, true},
		{"POST", "/query", `{"query":"{ held }","variables":{"query":"mutation { hold }"}}`, false},
		{"POST", "/query?query=mutation%7Bhold%7D", `{"query":"{ held }"}`, true},
		{"GET", "/query?doc=query+A%7Bheld%7D+mutation+B%7Bhold%7D", "", true},
		{"GET", `/query?request=%7B%22query%22%3A%22%5Cu006dutation%7Bhold%7D%22%7D`, "", true},
		{"GET", `/query?x=%7B%22persistedQuery%22%3A%7B%22sha256Hash%22%3A%22k-hold%22%7D%7D`, "", true},
		{"GET", `/query?x=%7B%22persistedQuery%22%3A%7B%22sha256Hash%22%3A%22k-held%22%7D%7D`, "", false},
		{"GET", "/query?mutation%7Bhold%7D=1", "", true},
		{"GET", "/items", "", false},
		{"GET", "/mute", "", true},
		{"DELETE", "/things/1", "", true},
	} {
		if got := (tookCall{method: c.method, target: c.target, body: c.body}).changes(); got != c.want {
			t.Errorf("%s %s %s: %v", c.method, c.target, c.body, got)
		}
	}
}

// ─── the first lock ──────────────────────────────────────────────────────────

// A request is a read by what stands in it as it is sent: in a value and in a
// name, as a document and in JSON, however it is written.
func TestWhichRequestsRead(t *testing.T) {
	address := func(name, value string) string { return "/query?" + url.Values{name: {value}}.Encode() }
	const read, bad = true, false
	for _, c := range []struct {
		name string
		r    callRequest
		want bool
	}{
		{"no input", callRequest{Method: "GET", Target: "/items"}, read},
		{"a word", callRequest{Method: "GET", Target: address("search", "mutation")}, read},
		{"a quoted word", callRequest{Method: "GET", Target: address("search", `"a mutation"`)}, read},
		{"a number", callRequest{Method: "GET", Target: address("limit", "25")}, read},
		{"a title in brackets", callRequest{Method: "GET", Target: address("search", "[a] title, 50% (new)")}, read},
		{"a query", callRequest{Method: "GET", Target: address("query", "query A { held }")}, read},
		{"a query in JSON", callRequest{Method: "GET", Target: address("request", `{"query":"{ held }","variables":{"a":[1,null,true]}}`)}, read},
		{"a filter in JSON", callRequest{Method: "GET", Target: address("filter", `{"state":["done","failed"]}`)}, read},
		{"a query in a body", callRequest{Method: "POST", Target: "/query", Body: `{"query":"{ held }"}`}, read},

		{"a mutation", callRequest{Method: "GET", Target: address("query", "mutation { hold }")}, bad},
		{"a subscription", callRequest{Method: "GET", Target: address("query", "subscription { hold }")}, bad},
		{"one in JSON", callRequest{Method: "GET", Target: address("request", `{"query":"mutation{hold}"}`)}, bad},
		{"one in JSON, escaped", callRequest{Method: "GET", Target: address("request", `{"query":"\u006dutation{hold}"}`)}, bad},
		{"one in a list", callRequest{Method: "GET", Target: address("request", `[{"query":"{a}"},{"query":"\u006dutation{hold}"}]`)}, bad},
		{"one in JSON in JSON", callRequest{Method: "GET", Target: address("a", `{"b":"{\"query\":\"\\u006dutation{hold}\"}"}`)}, bad},
		{"the first of two of one name", callRequest{Method: "GET", Target: address("a", `{"query":"\u006dutation{hold}","query":"{a}"}`)}, bad},
		{"one as a member's name", callRequest{Method: "GET", Target: address("a", `{"\u006dutation{hold}":1}`)}, bad},
		{"JSON with more behind it", callRequest{Method: "GET", Target: address("a", `{"query":"mutation{hold}"}{}`)}, bad},
		{"JSON behind a mark", callRequest{Method: "GET", Target: address("a", byteOrderMark+`{"query":"mutation{hold}"}`)}, bad},
		{"JSON that breaks off", callRequest{Method: "GET", Target: address("a", `{"query":"\u006dutation{hold}"`)}, bad},
		{"JSON of another spelling", callRequest{Method: "GET", Target: address("a", `{'query':'\x6dutation{hold}'}`)}, bad},
		{"one that is persisted", callRequest{Method: "GET", Target: address("extensions", `{"persistedQuery":{"version":1,"sha256Hash":"a"}}`)}, bad},
		{"persisted, in brackets", callRequest{Method: "GET", Target: address("extensions[persistedQuery][sha256Hash]", "a")}, bad},
		{"persisted, by its id", callRequest{Method: "GET", Target: address("document_id", "a")}, bad},
		{"a parameter's name", callRequest{Method: "GET", Target: address("mutation{hold}", "1")}, bad},
		{"a parameter's name in JSON", callRequest{Method: "GET", Target: address(`{"query":"\u006dutation{hold}"}`, "")}, bad},
		{"the second value of a name", callRequest{Method: "GET", Target: "/query?a=1&a=mutation%7Bhold%7D"}, bad},
		{"in the path", callRequest{Method: "GET", Target: "/query/mutation%7Bhold%7D"}, bad},
		{"in the address of a POST", callRequest{Method: "POST", Target: address("query", "mutation{hold}"), Body: `{"query":"{ held }"}`}, bad},
		{"an address that can't be read", callRequest{Method: "GET", Target: "/query?a=%zz"}, bad},
		{"parts by another mark", callRequest{Method: "GET", Target: "/query?a=1;b=2"}, bad},
		{"with a body", callRequest{Method: "GET", Target: "/items", Body: "x"}, bad},
		{"persisted in a body", callRequest{Method: "POST", Target: "/query", Body: `{"query":"{a}","extensions":{"persistedQuery":{}}}`}, bad},
		{"small letters", callRequest{Method: "get", Target: "/items"}, bad},
		{"a head", callRequest{Method: "HEAD", Target: "/items"}, bad},
	} {
		if got := c.r.readsOnly(); got != c.want {
			t.Errorf("%s: %s %s %s reads: %v", c.name, c.r.Method, c.r.Target, c.r.Body, got)
		}
	}
}

// ─── a declaration that changes ──────────────────────────────────────────────

// A test goes by what the commands declared as it began. Where one of them is
// declared otherwise by the next call, nothing more is asked: what it answered
// before may be of another kind than it was said to be.
func TestADeclarationThatChangesEndsATest(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.install()
	addon := func(change func(items jsonMap)) jsonMap {
		d := exampleDescriptor()
		c := d["commands"].([]jsonMap)[0]
		c["test"], c["params"] = true, []jsonMap{{"name": "q", "in": "query", "type": "string"}}
		if change != nil {
			change(c)
		}
		return d
	}
	catalog := func(name string, change func(c jsonMap)) jsonMap {
		d := testCatalog()
		for _, c := range d["commands"].([]jsonMap) {
			if c["name"] == name {
				change(c)
			}
		}
		return d
	}
	var gate chan struct{}
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if strings.Contains(c.body, "Find") {
			<-gate
			saidJSON(200, `{"data":{"done":{"total":"a-person"}}}`)(w, c)
			return
		}
		if c.method == "POST" {
			saidJSON(200, `{"data":{"done":{"queueable":{"titles":3,"fingerprint":"f1"}}}}`)(w, c)
			return
		}
		saidJSON(200, `{"n":1}`)(w, c)
	})
	e.draft("mine", handFlow("mine", finding, "kind: action\ncommand: example items\nwith:\n  q: \"{s0.total}\"\n", queueing))
	same := func(jsonMap) {}
	for name, c := range map[string]struct {
		catalog jsonMap
		addon   jsonMap
		ends    bool
	}{
		"nothing":                 {catalog("find", same), addon(nil), false},
		"what it is called":       {catalog("find", func(c jsonMap) { c["summary"] = "another" }), addon(func(c jsonMap) { c["summary"] = "another" }), false},
		"another command":         {catalog("hold", func(c jsonMap) { c["data"] = []string{"person"} }), addon(nil), false},
		"the data of what it was": {catalog("find", func(c jsonMap) { c["data"] = []string{"person"} }), addon(nil), true},
		"no data said":            {catalog("find", func(c jsonMap) { delete(c, "data") }), addon(nil), true},
		"the plan of what comes": {catalog("queue", func(c jsonMap) {
			c["confirm"].(jsonMap)["plan"].(jsonMap)["body"].(jsonMap)["query"] = "query Other { done: held { hold } }"
		}), addon(nil), true},
		"test":   {catalog("find", same), addon(func(c jsonMap) { delete(c, "test") }), true},
		"method": {catalog("find", same), addon(func(c jsonMap) { c["method"], c["key"] = "POST", true }), true},
		"path":   {catalog("find", same), addon(func(c jsonMap) { c["path"] = "/others" }), true},
		"an input": {catalog("find", same), addon(func(c jsonMap) {
			c["params"] = []jsonMap{{"name": "q", "in": "query", "type": "string"}, {"name": "wide", "in": "query", "type": "bool", "default": true}}
		}), true},
		"secrets": {catalog("find", same), addon(func(c jsonMap) { c["secrets"] = []string{"n"} }), true},
	} {
		t.Run(name, func(t *testing.T) {
			e.t = t
			gate = make(chan struct{})
			free := sync.OnceFunc(func() { close(gate) })
			t.Cleanup(free)
			e.catalog.serve(testCatalog())
			e.addon.serve(addon(nil))
			before := len(e.calls())
			id := e.must(201, "POST", "/automations/own.mine/test", nil)["id"].(string)
			eventually(t, "it calls", func() bool { return len(e.calls()) == before+1 })
			e.catalog.serve(c.catalog)
			e.addon.serve(c.addon)
			free()
			want, calls := `s0 done!; s1 done!; s2 plan done!; s2 not-called; done`, 3
			if c.ends {
				want, calls = `s0 done!; s1 failed failed command-changed; failed command-changed`, 1
			}
			if got := cameTo(e.testOver(id)); got != want {
				t.Errorf("it came to\n%s\nwant\n%s", got, want)
			}
			if n := len(e.calls()) - before; n != calls {
				t.Errorf("%d calls, want %d", n, calls)
			}
			e.onlyRead(before)
		})
	}
	e.t = t
}

// ─── what is no answer of the past run ───────────────────────────────────────

// How an automation inside ended is an answer, and why one never began is none.
func TestATestTakesNoFailureOfWhatNeverBegan(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.publishedCode("inner", innerFlow("inner", takesTitle, "kind: end\noutcome: failed\nreason: refused\n"))
	code := handFlow("mine", runsStep("own.inner", "with:\n  title: x\n")+"next: s1\nfailed: s1\n", tells("{s0.reason}"))
	e.publishedCode("mine", code)
	e.running()
	ran := e.pressed("own.mine", nil)
	e.ended(ran)
	e.must(200, "POST", "/automations/own.inner/withdraw", nil)
	never := e.pressed("own.mine", nil)
	e.ended(never)
	e.save("own.inner", innerFlow("inner", takesTitle, tells("x")))
	e.publish("own.inner")
	e.save("own.mine", code+"# tried\n")
	for run, want := range map[string][2]string{
		ran:   {`s0 failed failed refused; s1 done {"x":"refused"}; done`, `s0 failed failed refused <run; s1 done {"x":"refused"}; done`},
		never: {`s0 failed failed not-approved; s1 done {"x":"not-approved"}; done`, `s0 not-called; done`},
	} {
		if got := cameTo(e.must(200, "GET", "/automation-runs/"+run+"?limit=100", nil)); got != want[0] {
			t.Errorf("the run came to %s, want %s", got, want[0])
		}
		if got := cameTo(e.tested("mine", jsonMap{"run": run})); got != want[1] {
			t.Errorf("the test came to %s, want %s", got, want[1])
		}
	}
}

// An ask of a script has the answer the run's got for the same inputs, and each
// answer is of one ask.
func TestAScriptsAsksTakeThePastRunsAnswers(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{}
	var ids []string // what the script asks for, in that order
	host.says = func(_ context.Context, job script.Job) (script.Result, error) {
		if job.Check {
			return script.Result{}, nil
		}
		got := []string{}
		for _, a := range job.Asked {
			got = append(got, string(a.Answer))
		}
		if n := len(got); n < len(ids) {
			return script.Result{Ask: &script.Ask{Kind: script.Call, Command: "catalog hold", With: json.RawMessage(`{"id":"` + ids[n] + `"}`)}}, nil
		}
		return script.Result{Answer: jsonValue(jsonMap{"n": strings.Join(got, " ")})}, nil
	}
	e.api.UseScripts(host)
	e.tries()
	n := 0
	e.saying(func(w http.ResponseWriter, c tookCall) {
		n++
		saidJSON(200, `{"data":{"done":`+strconv.Itoa(n)+`}}`)(w, c)
	})
	code := handFlow("mine", scriptOf("def run(input):\n  return {}\n", "catalog hold"), tells("{s0.n}"))
	e.publishedCode("mine", code)
	stop := e.running()
	ids = []string{"x", "y", "x"}
	id := e.pressed("own.mine", nil)
	e.ended(id)
	stop()
	e.tries()
	e.save("own.mine", code+"# tried\n")
	for _, c := range []struct {
		ids  string
		want string
	}{
		{"x y x", `s0 done; s0 done <run; s0 done <run; s0 done <run; s1 done {"x":"1 2 3"}; done`},
		{"y x x", `s0 done; s0 done <run; s0 done <run; s0 done <run; s1 done {"x":"2 1 3"}; done`},
		{"y y", `s0 not-called; s0 done <run; s0 not-called; done`},
		{"x x x", `s0 not-called; s0 done <run; s0 done <run; s0 not-called; done`},
		{"z", `s0 not-called; s0 not-called; done`},
	} {
		ids = strings.Fields(c.ids)
		if got := cameTo(e.tested("mine", jsonMap{"run": id})); got != c.want {
			t.Errorf("%s came to\n%s\nwant\n%s", c.ids, got, c.want)
		}
	}
	if n != 3 {
		t.Errorf("%d calls, three of them the run's", n)
	}
}

// ─── the parameters ──────────────────────────────────────────────────────────

// A test has the parameters as they are set, and the draft's defaults for those
// that are not.
func TestATestHasTheParameters(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	takes := func(more string) string {
		return strings.Replace(handFlow("mine", tells("{setting.word} {setting.count}")), "starts:\n",
			"parameters:\n  - name: word\n    label: word\n    type: text\n    default: day\n  - name: count\n    label: count\n    type: int\n    default: 3\n"+more+"\nstarts:\n", 1)
	}
	e.publishedCode("mine", takes(""))
	e.save("own.mine", takes("  - name: more\n    label: more\n    type: text\n    default: x\n"))
	if got := cameTo(e.tested("mine", nil)); got != `s0 done {"x":"day 3"}; done` {
		t.Errorf("none is set: %s", got)
	}
	e.must(200, "PATCH", "/automations/own.mine/settings", jsonMap{"parameters": jsonMap{"word": "night"}})
	if got := cameTo(e.tested("mine", nil)); got != `s0 done {"x":"night 3"}; done` {
		t.Errorf("one is set: %s", got)
	}
}
