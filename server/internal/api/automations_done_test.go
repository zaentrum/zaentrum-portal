package api

import (
	"testing"
)

// clearing is a command of the catalog whose plan says whether there is
// anything to clear (confirm.done).
func clearing() jsonMap {
	return gql("clear", "mutation", "Clear { done: clear { cleared } }", jsonMap{}, openChange(), jsonMap{
		"confirm": jsonMap{
			"plan": jsonMap{"body": jsonMap{"query": "query Held { done: held { set } }", "result": "done"}},
			"done": jsonMap{"path": "set", "is": []any{false}},
		}})
}

// portal#135: where a command's plan says there is nothing to do, the call of
// an automation succeeds and nothing but the plan is sent; where it doesn't say
// so, the command is sent.
func TestACallWithNothingToDoSendsNothing(t *testing.T) {
	e := newCallEnv(t)
	e.catalog.serve(callCatalog(clearing()))
	run := e.approved("catalog clear")
	for _, row := range []struct {
		plan  string
		calls int
		ends  callEnd
	}{
		{`{"set": false}`, 1, callAnswered{}},
		{`{"set": true}`, 2, nil},
		{`{"set": null}`, 2, nil},
		{`{}`, 2, nil},
		// A plan that gives nothing to go by is no plan that says so.
		{`[]`, 1, callRefused{Code: codeRefused}},
	} {
		e.saying(saidJSON(200, `{"data":{"done":`+row.plan+`}}`))
		before := len(e.calls())
		end := e.call(run, "catalog clear", nil)
		if got := len(e.calls()) - before; got != row.calls {
			t.Errorf("%s: %d calls, want %d", row.plan, got, row.calls)
		}
		if row.ends == nil {
			answeredAs(t, end, row.plan)
			continue
		}
		got, answered := end.(callAnswered)
		if _, want := row.ends.(callAnswered); want {
			// As a service's answer without a body reads.
			if !answered || string(got.Answer) != "null" || got.TooLarge {
				t.Errorf("%s: ended %#v, want an answer of nothing", row.plan, end)
			}
		} else if end != row.ends {
			t.Errorf("%s: ended %#v, want %#v", row.plan, end, row.ends)
		}
	}
}

// portal#135: a run goes on past a step with nothing to do, as past one that
// was done.
func TestARunSucceedsWhereThereIsNothingToDo(t *testing.T) {
	e := newCallEnv(t)
	e.catalog.serve(callCatalog(clearing()))
	e.saying(saidJSON(200, `{"data":{"done":{"set":false}}}`))
	e.approved("catalog clear", "catalog hold")
	e.running()
	if got := e.ended(e.beginRun("own.mine")); got != "done" {
		t.Errorf("the run ended %q", got)
	}
	var changed int
	for _, c := range e.calls() {
		if c.key != "" {
			changed++
		}
	}
	if changed != 1 {
		t.Errorf("%d changing calls, want that of the second step alone: %+v", changed, e.calls())
	}
}

// portal#135: a value that isn't there never says there is nothing to do,
// whatever word the values hold: the command is sent.
func TestAMissingValueIsNeverDone(t *testing.T) {
	e := newCallEnv(t)
	c := clearing()
	c["confirm"].(jsonMap)["done"] = jsonMap{"path": "set", "is": []any{"null"}}
	e.catalog.serve(callCatalog(c))
	run := e.approved("catalog clear")
	e.saying(saidJSON(200, `{"data":{"done":{}}}`))
	before := len(e.calls())
	answeredAs(t, e.call(run, "catalog clear", nil), `{}`)
	if got := len(e.calls()) - before; got != 2 {
		t.Errorf("%d calls, want the plan and the command", got)
	}
}

// portal#135: a script's call of a command with nothing to do sends nothing
// either: it goes by the plan the script saw, answers None, and the script
// goes on.
func TestAScriptsCallWithNothingToDoSendsNothing(t *testing.T) {
	e := newCallEnv(t)
	e.scripted()
	e.catalog.serve(callCatalog(clearing()))
	e.saying(saidJSON(200, `{"data":{"done":{"set":false}}}`))
	e.publishedCode("mine", handFlow("mine", scriptOf(`def run(input):
  seen = plan("catalog clear", {})["set"]
  return {"set": seen, "said": call("catalog clear", {})}
`, "catalog clear")))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s: %v", got, e.must(200, "GET", "/automation-runs/"+id, nil)["steps"])
	}
	if calls := e.calls(); len(calls) != 1 || calls[0].key != "" {
		t.Errorf("%d calls, want the plan alone: %+v", len(calls), calls)
	}
}
