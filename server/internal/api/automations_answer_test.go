package api

import (
	"net/http"
	"strings"
	"testing"
)

// Data beside errors: something was done, and nobody knows what.
func TestAnAnswerWithDataBesideErrorsIsNone(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	const errs = `"errors":[{"message":"no","extensions":{"code":"selection-changed"}}]`
	noAnswer, refused := callEnd(callNoAnswer{}), callEnd(callRefused{Code: "selection-changed", Said: "no"})
	for body, want := range map[string]callEnd{
		`{"data":{"done":{"hold":true}},` + errs + `}`: noAnswer,
		`{"data":{"done":false},` + errs + `}`:         noAnswer,
		`{"data":{"done":null,"b":0},` + errs + `}`:    noAnswer,
		`{"data":[],` + errs + `}`:                     noAnswer,
		`{"data":1,` + errs + `}`:                      noAnswer,
		`{"data":{"done":null},` + errs + `}`:          refused,
		`{"data":{},` + errs + `}`:                     refused,
		`{"data":null,` + errs + `}`:                   refused,
		`{` + errs + `}`:                               refused,
	} {
		for _, status := range []int{200, 400} {
			e.saying(saidJSON(status, body))
			if end := e.call(run, "catalog hold", map[string]any{"id": "01"}); end != want {
				t.Errorf("%d %s: ended %#v, want %#v", status, body, end, want)
			}
		}
	}
}

// A first call with the key still runs, whatever else the answer holds.
func TestACallThatStillRunsIsNoAnswerInAnyForm(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	for _, body := range []string{`{"errors":{"a":["b"]},"code":"key-running"}`, `{"error":{"x":1},"code":"key-running"}`,
		`{"code":7,"error":"key-running"}`} {
		e.saying(saidJSON(409, body))
		if end := e.call(run, "catalog hold", map[string]any{"id": "01"}); end != callEnd(callNoAnswer{}) {
			t.Errorf("%s: ended %#v", body, end)
		}
	}
}

// A 2xx without a body is done, with nothing said.
func TestACommandThatSaysNothingIsDone(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog read")
	for status, body := range map[int]string{200: "", 201: "  \n", 202: "null", 204: ""} {
		e.saying(saidJSON(status, body))
		answeredAs(t, e.call(run, "catalog read", map[string]any{"id": "01"}), `null`)
	}
}

// sweeping is the example addon with more declared of its command sweep.
func sweeping(more jsonMap) jsonMap {
	d := exampleDescriptor()
	c := d["commands"].([]jsonMap)[1]
	for k, v := range more {
		c[k] = v
	}
	return d
}

// planned answers an addon's plan with plan, and every other call with ok.
func planned(status int, plan string) func(http.ResponseWriter, tookCall) {
	return func(w http.ResponseWriter, c tookCall) {
		if strings.HasPrefix(c.target, "/plan") {
			saidJSON(status, plan)(w, c)
			return
		}
		saidJSON(200, `{"ok":true}`)(w, c)
	}
}

// A plan that was answered and gives nothing to go by ends the command: nothing
// is sent.
func TestACommandWhosePlanSaysNothingIsRefused(t *testing.T) {
	e := newCallEnv(t)
	e.install()
	refused := func(end callEnd, calls int, name string) {
		t.Helper()
		if end != callEnd(callRefused{Code: "refused"}) || calls != 1 {
			t.Errorf("%s: ended %#v after %d calls", name, end, calls)
		}
	}
	e.addon.serve(sweeping(jsonMap{"confirm": jsonMap{"plan": jsonMap{"path": "/plan"}}}))
	run := e.approved("example sweep", "catalog queue", "catalog rotate")
	for _, stops := range []bool{false, true} {
		confirm := jsonMap{"plan": jsonMap{"path": "/plan"}}
		if stops {
			confirm["stop"] = jsonMap{"path": "count", "is": 0}
		}
		e.addon.serve(sweeping(jsonMap{"confirm": confirm}))
		for plan, status := range map[string]int{`null`: 200, ``: 204, `  `: 200} {
			e.saying(planned(status, plan))
			before := len(e.calls())
			end := e.call(run, "example sweep", nil)
			refused(end, len(e.calls())-before, "a REST plan "+plan)
		}
		e.saying(planned(200, `[3]`))
		before := len(e.calls())
		end := e.call(run, "example sweep", nil)
		if stops {
			refused(end, len(e.calls())-before, "a plan that is a list, where the command stops by it")
		} else {
			answeredAs(t, end, `{"ok":true}`)
		}
	}
	for _, plan := range []string{`{"data":null}`, `{"data":{"done":null}}`, `{"data":{"done":[1]}}`} {
		e.saying(saidJSON(200, plan))
		before := len(e.calls())
		end := e.call(run, "catalog queue", nil)
		refused(end, len(e.calls())-before, plan)
	}
	e.saying(saidJSON(200, `{"data":{"done":null}}`))
	before := len(e.calls())
	end := e.call(run, "catalog rotate", nil)
	refused(end, len(e.calls())-before, "a GraphQL plan of null")
}
