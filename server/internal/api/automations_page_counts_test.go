package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// A command with pages (R.C46): the palette says which list its pages are
// counted by, and a run keeps how many entries came and how many there are in
// all, as the answer comes.
func TestRC47APageIsSaidAndCounted(t *testing.T) {
	e := newCallEnv(t)
	rows := jsonMap{"items": "rows", "columns": []jsonMap{{"heading": "id", "path": "id"}}}
	command := func(name string, output, page jsonMap) jsonMap {
		c := gql(name, "query", "Paged { done: paged { total } }", jsonMap{}, openRead("title"), jsonMap{})
		if output != nil {
			c["output"] = output
		}
		// The inputs a page is asked by are of a command with pages alone.
		if page != nil {
			c["page"] = page
			c["params"] = []jsonMap{input("limit", "int", nil), input("offset", "int", nil)}
		}
		return c
	}
	counted := jsonMap{"size": "limit", "offset": "offset", "total": "total"}
	uncounted := jsonMap{"size": "limit", "offset": "offset"}
	e.catalog.serve(callCatalog(
		command("counted", jsonMap{"sections": []jsonMap{rows}}, counted),
		command("uncounted", rows, uncounted),
		command("no list", jsonMap{"fields": []jsonMap{{"label": "in all", "path": "total"}}}, counted),
		command("one page", rows, nil)))
	invalidateDiscovery()

	got := map[string]string{}
	for _, s := range e.must(200, "GET", "/automation-steps", nil)["services"].([]any) {
		for _, c := range s.(jsonMap)["commands"].([]any) {
			b, _ := json.Marshal(c.(jsonMap)["page"])
			got[c.(jsonMap)["name"].(string)] = string(b)
		}
	}
	for name, want := range map[string]string{
		"catalog counted":   `{"list":"rows","total":"total"}`,
		"catalog uncounted": `{"list":"rows"}`,
		"catalog no list":   `null`,
		"catalog one page":  `null`,
	} {
		if got[name] != want {
			t.Errorf("%s: page %s, want %s", name, got[name], want)
		}
	}

	answer := ""
	e.saying(func(w http.ResponseWriter, _ tookCall) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"done":` + answer + `}}`))
	})
	e.running()
	for i, c := range []struct{ name, command, answer, want string }{
		{"two of many", "counted", `{"rows":[{"id":1},{"id":2}],"total":1240}`, `{"entries":2,"total":1240}`},
		{"none", "counted", `{"rows":[],"total":0}`, `{"entries":0,"total":0}`},
		{"a list that is null", "counted", `{"rows":null,"total":0}`, `{"entries":0,"total":0}`},
		{"no total in the answer", "counted", `{"rows":[{"id":1}]}`, `null`},
		{"a total that is no number", "counted", `{"rows":[],"total":"many"}`, `null`},
		{"no list in the answer", "counted", `{"total":3}`, `null`},
		{"a command without a total", "uncounted", `{"rows":[{"id":1}]}`, `{"entries":1}`},
		{"a command without pages", "one page", `{"rows":[{"id":1}],"total":9}`, `null`},
	} {
		answer = c.answer
		name := "mine" + string(rune('a'+i))
		e.publishedCode(name, handFlow(name, "kind: action\ncommand: catalog "+c.command+"\n"))
		id := e.pressed("own."+name, nil)
		if ended := e.ended(id); ended != "done" {
			t.Fatalf("%s: ended %s", c.name, ended)
		}
		steps := e.must(200, "GET", "/automation-runs/"+id, nil)["steps"].([]any)
		page, _ := json.Marshal(steps[0].(jsonMap)["page"])
		if string(page) != c.want {
			t.Errorf("%s: page %s, want %s", c.name, page, c.want)
		}
	}
}
