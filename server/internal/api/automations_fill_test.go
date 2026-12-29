package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// What the answer of a command is taken for, beyond the ways of
// TestHowACallEnds.
func TestHowACallOfAnyFormEnds(t *testing.T) {
	e := newCallEnv(t)
	bare := merged(jsonMap{"name": "bare", "summary": "bare", "method": "POST", "path": "/query",
		"body": jsonMap{"query": "query Bare { done }"}}, openRead())
	whole := gql("whole", "query", "Whole { done: whole }", jsonMap{},
		merged(openRead(), jsonMap{"secrets": []string{""}}), nil)
	e.catalog.serve(callCatalog(bare, whole))
	run := e.approved("catalog bare", "catalog whole", "catalog read", "catalog hold", "catalog find")
	read := map[string]any{"id": "01"}
	for _, c := range []struct {
		name, command string
		inputs        map[string]any
		say           func(http.ResponseWriter, tookCall)
		want          callEnd
	}{
		{"no data and no errors", "catalog bare", nil, saidJSON(200, `{}`), callNoAnswer{}},
		{"a secret answer", "catalog whole", nil, saidJSON(200, `{"data":{"done":"s3cr3t"}}`), callAnswered{Answer: json.RawMessage("null")}},
		{"a body that breaks off", "catalog read", read, func(w http.ResponseWriter, _ tookCall) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 50\r\n\r\n{\"a\":1}")
			_ = conn.Close()
		}, callNoAnswer{}},
		{"a code of no code's form", "catalog hold", read,
			saidJSON(200, `{"errors":[{"message":"no","extensions":{"code":"NOT A CODE"}}]}`), callRefused{Code: "refused", Said: "no"}},
		{"a code at error", "catalog read", read, saidJSON(400, `{"error":"selection-changed"}`),
			callRefused{Code: "selection-changed", Said: "selection-changed"}},
		{"a number past exactness", "catalog find", map[string]any{"limit": float64(1 << 60)}, nil, callRefused{Code: "not-declared"}},
	} {
		e.saying(c.say)
		if end := e.call(run, c.command, c.inputs); !reflect.DeepEqual(end, c.want) {
			t.Errorf("%s: ended %#v, want %#v", c.name, shortEnd(end), c.want)
		}
	}
}

func TestACommandsTimeoutIsBounded(t *testing.T) {
	for declared, want := range map[string]time.Duration{``: time.Minute, `null`: time.Minute, `0`: time.Minute,
		`90`: 90 * time.Second, `"90s"`: 90 * time.Second, `600`: 10 * time.Minute, `601`: 10 * time.Minute,
		`"11m"`: 10 * time.Minute, `1e300`: 10 * time.Minute, `"soon"`: time.Minute} {
		if got := callTimeout(json.RawMessage(declared)); got != want {
			t.Errorf("%s: %s, want %s", declared, got, want)
		}
	}
}

// An addon under a path of its own is called there.
func TestAnAddonIsCalledUnderItsAddressPath(t *testing.T) {
	e := newCallEnv(t)
	e.install()
	raw, err := json.Marshal(exampleDescriptor())
	if err != nil {
		t.Fatal(err)
	}
	e.addon.file("/under"+wellKnownCapabilityV2, string(raw))
	if _, err := e.st.Pool().Exec(context.Background(), `UPDATE apps SET proxy_url = proxy_url || '/under' WHERE key = 'example'`); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	run := e.approved("example sweep")
	answeredAs(t, e.call(run, "example sweep", nil), `{"ok":true}`)
	if target := e.last().target; target != "/under/sweep" {
		t.Errorf("sent to %s", target)
	}
}

// What a command's plan and inputs give goes into the call as zae sends it.
func TestTheRequestOfAnAddonIsFilledFromItsPlan(t *testing.T) {
	e := newCallEnv(t)
	e.install()
	e.addon.serve(sweeping(jsonMap{
		"params": []jsonMap{{"name": "every", "in": "body", "type": "bool", "default": false},
			{"name": "of", "in": "body", "type": "string", "clear": "none"}},
		"confirm": jsonMap{"plan": jsonMap{"path": "/plan"}, "stop": jsonMap{"path": "count", "is": 0, "with": "every"},
			"bind": jsonMap{"plan": "id", "query": "batch"}},
	}))
	run := e.approved("example sweep")
	for _, c := range []struct {
		inputs       map[string]any
		plan         string
		target, body string
		code         string
	}{
		{nil, `{"count":0,"id":"b7"}`, "/sweep?batch=b7", `{"every":false}`, ""},
		{map[string]any{"of": "none"}, `{"count":0,"id":7}`, "/sweep?batch=7", `{"every":false,"of":null}`, ""},
		{map[string]any{"every": true}, `{"count":0,"id":"b7"}`, "", "", "refused"},
		{nil, `{"count":1,"id":"a b"}`, "", "", "value-missing"},
		{nil, `{"count":1}`, "", "", "value-missing"},
	} {
		e.saying(planned(200, c.plan))
		before := len(e.calls())
		end := e.call(run, "example sweep", c.inputs)
		if c.code != "" {
			if end != callEnd(callRefused{Code: c.code}) || len(e.calls())-before != 1 {
				t.Errorf("%v %s: ended %#v after %d calls", c.inputs, c.plan, end, len(e.calls())-before)
			}
			continue
		}
		if sent := e.last(); sent.target != c.target || sent.body != c.body {
			t.Errorf("%v %s: ended %#v, sent %s %s", c.inputs, c.plan, end, sent.target, sent.body)
		}
	}
}

// A plan is read without the inputs of a page, which the call has as declared;
// one past what is read ends the command.
func TestAPlanIsReadWithoutThePage(t *testing.T) {
	e := newCallEnv(t)
	paged := gql("paged", "mutation", "Paged($limit: Int) { done: paged }", jsonMap{"limit": "{limit}"}, openChange(), jsonMap{
		"params": []jsonMap{input("limit", "int", nil)},
		"page":   jsonMap{"size": "limit", "default": 7},
		"confirm": jsonMap{"plan": jsonMap{"body": jsonMap{"query": "query Pages($limit: Int) { done: pages }",
			"variables": jsonMap{"limit": "{limit}"}, "result": "done"}}},
	})
	e.catalog.serve(callCatalog(paged))
	run := e.approved("catalog paged")
	e.saying(saidJSON(200, `{"data":{"done":1}}`))
	answeredAs(t, e.call(run, "catalog paged", nil), `1`)
	calls := e.calls()
	if len(calls) != 2 || strings.Contains(calls[0].body, `"limit":`) || !strings.Contains(calls[1].body, `"limit":7`) {
		t.Errorf("calls %+v", calls)
	}
	e.saying(saidJSON(200, `{"data":{"done":"`+strings.Repeat("a", mostAnswer)+`"}}`))
	if _, end := e.api.prepareCall(context.Background(), run, "catalog paged", nil, e.api.automationMayCall); end != callEnd(callRefused{Code: "answer-too-large"}) {
		t.Errorf("a plan too large: %#v", shortEnd(end))
	}
}
