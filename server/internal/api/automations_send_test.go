package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// hangUp takes a call and closes its connection without an answer.
func hangUp(t *testing.T) func(http.ResponseWriter, tookCall) {
	return func(w http.ResponseWriter, _ tookCall) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}
}

// prepared is a call that is ready to be sent.
func (e *callEnv) prepared(run automationRun, command string, inputs map[string]any) callRequest {
	e.t.Helper()
	out, end := e.api.prepareCall(context.Background(), run, command, inputs, e.api.automationMayCall)
	if end != nil {
		e.t.Fatalf("%s: %#v", command, end)
	}
	return out.Request
}

// last is the newest call a service took.
func (e *callEnv) last() tookCall {
	e.t.Helper()
	calls := e.calls()
	if len(calls) == 0 {
		e.t.Fatal("no call was taken")
	}
	return calls[len(calls)-1]
}

// A call goes on a connection of its own. On one that was used before, Go sends
// a request with a key a second time by itself where the connection closes
// without an answer, and the runner would see one try where there were two.
func TestACommandIsSentOnce(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	answeredAs(t, e.call(run, "catalog hold", map[string]any{"id": "01"}), `{"hold":true}`)
	e.saying(hangUp(t))
	if end := e.call(run, "catalog hold", map[string]any{"id": "01"}); end != callEnd(callNoAnswer{}) {
		t.Errorf("ended %#v", end)
	}
	if n := len(e.calls()) - 1; n != 1 {
		t.Errorf("the service got the call %d times", n)
	}
}

// The address a request goes to is built from its parts, and its target is held
// to the rule of a path: one that was written and then changed goes nowhere.
func TestATargetThatIsNoPathGoesNowhere(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	host := strings.TrimPrefix(other.URL, "http://")
	request := e.prepared(run, "catalog hold", map[string]any{"id": "01"})
	for _, target := range []string{"@" + host + "/x", "//" + host + "/x", other.URL + "/x", "", "query", "/a/../query",
		"/a/%2e%2e/query", "/query#x", "/a b", "/que%ry", "/a%0Ab", "/a%80b"} {
		changed := request
		changed.Target = target
		end := e.api.sendCall(context.Background(), changed, run, e.api.automationMayCall)
		if _, ok := end.(callNotMade); !ok {
			t.Errorf("%q: ended %#v", target, end)
		}
	}
	if elsewhere.Load() != 0 || len(e.calls()) != 0 {
		t.Errorf("%d calls elsewhere, %d at the service", elsewhere.Load(), len(e.calls()))
	}
}

// A written request is sent to the service of its command alone.
func TestARequestOfAnotherServiceIsNotSent(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	request := e.prepared(run, "catalog hold", map[string]any{"id": "01"})
	request.Service = "example"
	end := e.api.sendCall(context.Background(), request, run, e.api.automationMayCall)
	if _, ok := end.(callNotMade); !ok || len(e.calls()) != 0 {
		t.Errorf("ended %#v, %d calls", end, len(e.calls()))
	}
}

// A value in a path goes as zae sends it; one that is no part of a path stays
// refused, and so does one that walks it.
func TestAValueInAPathGoesAsZaeSendsIt(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog read")
	for value, sent := range map[string]string{"Zürich": "Z%C3%BCrich", "東京": "%E6%9D%B1%E4%BA%AC", "a b": "a%20b"} {
		end := e.call(run, "catalog read", map[string]any{"id": value})
		if _, ok := end.(callAnswered); !ok {
			t.Errorf("%q: ended %#v", value, end)
			continue
		}
		if target := e.last().target; !strings.HasPrefix(target, "/things/"+sent+"?from=") {
			t.Errorf("%q: sent to %s", value, target)
		}
	}
	before := len(e.calls())
	for value, code := range map[string]string{".;x": "refused", "..;x": "not-declared", "a/b": "not-declared",
		"a\nb": "not-declared", "a\x00": "not-declared", "a\u0085": "not-declared"} {
		if end := e.call(run, "catalog read", map[string]any{"id": value}); end != callEnd(callRefused{Code: code}) {
			t.Errorf("%q: ended %#v, want %s", value, end, code)
		}
	}
	if n := len(e.calls()) - before; n != 0 {
		t.Errorf("%d calls were made", n)
	}
}

// portal-api answers its own calls through its handler, with the deadline and
// the end of the caller's context and nothing else of it.
func TestACallOfPortalApisOwnTakesNothingOfItsCaller(t *testing.T) {
	e := newCallEnv(t)
	// Of portal-api's own command, the request alone: its check says yes here.
	own := automationCommand{Name: "portal storage", Service: portalServiceName}
	yes := func(context.Context, automationRun, automationWorld, string) callEnd { return nil }
	send := func(ctx context.Context, request callRequest) callEnd {
		return e.api.signAndSend(ctx, automationRun{Automation: "own.mine", Run: "6f0c2a", Step: "s0:1", Call: 1},
			automationWorld{}, own, request, answerForm{}, yes)
	}
	request := callRequest{Service: portalServiceName, Command: own.Name, Method: "GET", Target: "/api/portal/storage"}
	type callers struct{}
	var (
		value any
		left  time.Duration
		asked int
	)
	e.api.self = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if deadline, ok := r.Context().Deadline(); ok {
			left = time.Until(deadline)
		}
		value = r.Context().Value(callers{})
		_, _ = w.Write([]byte(`{"own":true}`))
	})
	ctx := context.WithValue(context.Background(), callers{}, "the caller's")
	// A written timeout is held to the most a call takes.
	for timeout, most := range map[int]time.Duration{30: 30 * time.Second, 3600: defaultCallTimeout, 0: defaultCallTimeout} {
		request.Timeout = timeout
		left, value = 0, nil
		answeredAs(t, send(ctx, request), `{"own":true}`)
		if left <= most-10*time.Second || left > most || value != nil {
			t.Errorf("%d: %s left, the caller's %v", timeout, left, value)
		}
	}
	if asked != 3 {
		t.Errorf("the handler was asked %d times", asked)
	}
	// The end of the caller's context reaches it.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	told := make(chan struct{})
	e.api.self = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-r.Context().Done():
			close(told)
		case <-time.After(5 * time.Second):
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	if end := send(ctx, request); end != callEnd(callNoAnswer{}) {
		t.Errorf("ended %#v", end)
	}
	select {
	case <-told:
	case <-time.After(10 * time.Second):
		t.Error("the handler was not told")
	}
}

// A written request is read as it was when it was written: a declaration that
// changed since takes no secret into what is kept.
func TestAWrittenRequestKeepsHowItsAnswerIsRead(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog link")
	request := e.prepared(run, "catalog link", nil)
	changed := callCatalog()
	for _, c := range changed["commands"].([]jsonMap) {
		if c["name"] == "link" {
			c["body"] = jsonMap{"query": "query Link { other: link { url token } }", "result": "other"}
			c["secrets"] = []string{}
		}
	}
	e.catalog.serve(changed)
	e.saying(saidJSON(200, `{"data":{"done":{"url":"/a","token":"s3cr3t"}}}`))
	answeredAs(t, e.api.sendCall(context.Background(), request, run, e.api.automationMayCall), `{"url":"/a"}`)
}
