package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The call of a declared command (chapter 23, sections The runner and What an
// automation acts as).

// tookCall is one request a service took.
type tookCall struct {
	method, target, body, key string
	claims                    pass.AutomationClaims
	token                     string
}

// callEnv is an environment whose portal-api signs passes and calls services
// that check them.
type callEnv struct {
	*autoEnv
	keyFile string
	mu      sync.Mutex
	took    []tookCall
	// say answers a call the check took, by its path and body.
	say func(w http.ResponseWriter, c tookCall)
}

func newCallEnv(t *testing.T) *callEnv {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	e := &callEnv{autoEnv: newAutoEnv(t), keyFile: filepath.Join(t.TempDir(), "pass.pem")}
	if err := os.WriteFile(e.keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	e.catalog.call, e.addon.call = e.service("catalog"), e.service("example")
	e.catalog.serve(callCatalog())
	e.restart()
	return e
}

// restart makes a portal-api on the environment's database with the pass's
// key, as a second replica is made.
func (e *callEnv) restart() {
	e.t.Helper()
	e.start()
	e.api.cfg.AutomationsEnabled = true
	e.api.cfg.PublicURL = "https://media.example"
	e.api.pass = pass.NewKeeper(e.keyFile, e.st)
	if err := e.api.pass.Load(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// service takes a call as a service does: it checks the pass against the
// published keys and the request it got.
func (e *callEnv) service(aud string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		keys, err := e.api.pass.Set(context.Background())
		if err != nil {
			e.t.Error(err)
		}
		claims, err := pass.CheckAutomation(token, keys, aud, pass.RequestHash(r.Method, r.RequestURI, body), time.Now())
		if err != nil {
			e.t.Errorf("%s %s: %v", r.Method, r.RequestURI, err)
			http.Error(w, `{"code":"refused"}`, http.StatusUnauthorized)
			return
		}
		c := tookCall{method: r.Method, target: r.RequestURI, body: string(body), key: r.Header.Get("Idempotency-Key"),
			claims: claims, token: token}
		e.mu.Lock()
		e.took = append(e.took, c)
		say := e.say
		e.mu.Unlock()
		if say != nil {
			say(w, c)
			return
		}
		if strings.Contains(c.body, `"query"`) {
			_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

func (e *callEnv) calls() []tookCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.took)
}

func (e *callEnv) saying(say func(w http.ResponseWriter, c tookCall)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.say = say
}

// saidJSON answers with status and body.
func saidJSON(status int, body string) func(http.ResponseWriter, tookCall) {
	return func(w http.ResponseWriter, _ tookCall) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// input is one input of a command's body.
func input(name, typ string, more jsonMap) jsonMap {
	return merged(jsonMap{"name": name, "in": "body", "type": typ, "summary": name}, more)
}

func merged(a, b jsonMap) jsonMap {
	out := jsonMap{}
	for _, m := range []jsonMap{a, b} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// gql is a command of the catalog: a GraphQL operation with variables of its
// inputs, open as its fields say.
func gql(name, operation, document string, variables jsonMap, fields, more jsonMap) jsonMap {
	c := jsonMap{"name": name, "summary": name, "method": "POST", "path": "/query",
		"body": jsonMap{"query": operation + " " + document, "variables": variables, "result": "done"}}
	for _, m := range []jsonMap{fields, more} {
		for k, v := range m {
			c[k] = v
		}
	}
	return c
}

var (
	ruleWords = jsonMap{"not-packaged": "NOT_PACKAGED", "over-size-cap": "OVER_SIZE_CAP"}
	idInput   = input("id", "string", jsonMap{"required": true})
)

// callCatalog is a catalog with commands of every shape a call has.
func callCatalog(more ...jsonMap) jsonMap {
	commands := []jsonMap{
		gql("hold", "mutation", "Hold($id: ID!) { done: holdOriginal(id: $id, hold: true) { hold } }",
			jsonMap{"id": "{id}"}, openChange("title"), jsonMap{"params": []jsonMap{idInput}}),
		gql("unhold", "mutation", "Hold($id: ID!) { done: holdOriginal(id: $id, hold: false) { hold } }",
			jsonMap{"id": "{id}"}, merged(openChange("title"), jsonMap{"letsGo": true}), jsonMap{"params": []jsonMap{idInput}}),
		gql("find", "query", "Find($search: String, $kind: Kind, $rules: [Rule!], $limit: Int, $offset: Int, $deep: Boolean) { done: find { total } }",
			jsonMap{"search": "{search}", "kind": "{kind}", "rules": "{rule}", "limit": "{limit}", "offset": "{offset}", "deep": "{deep}"},
			openRead("title"), jsonMap{
				"params": []jsonMap{input("search", "string", nil),
					input("kind", "string", jsonMap{"values": jsonMap{"movie": "MOVIE", "episode": "EPISODE"}}),
					input("rule", "list", jsonMap{"values": ruleWords}), input("limit", "int", nil), input("offset", "int", nil),
					input("deep", "bool", nil)},
				"page": jsonMap{"size": "limit", "offset": "offset", "default": 25},
			}),
		gql("queue", "mutation", "Queue($search: String, $titles: Int!, $fingerprint: String!) { done: queue { message } }",
			jsonMap{"search": "{search}", "titles": "{plan.queueable.titles}", "fingerprint": "{plan.queueable.fingerprint}"},
			openChange("title"), jsonMap{
				"params": []jsonMap{input("search", "string", nil)},
				"confirm": jsonMap{
					"plan": jsonMap{"body": jsonMap{"query": "query Queueable($search: String) { done: compliance { queueable { titles fingerprint } } }",
						"variables": jsonMap{"search": "{search}"}, "result": "done"}},
					"stop": jsonMap{"path": "queueable.titles", "is": 0},
				},
			}),
		gql("slow", "query", "Slow { done: slow }", jsonMap{}, openRead(), jsonMap{"timeout": 1}),
		gql("link", "query", "Link { done: link { url token } }", jsonMap{},
			merged(openRead(), jsonMap{"secrets": []string{"token", "list.key"}}), nil),
		gql("rotate", "mutation", "Rotate($count: Int!) { done: rotate { token message } }", jsonMap{"count": "{plan.count}"},
			merged(openChange(), jsonMap{"secrets": []string{"token"}}), jsonMap{"confirm": jsonMap{
				"plan": jsonMap{"body": jsonMap{"query": "query Rotated { done: rotated { token count } }", "result": "done"}}}}),
		{"name": "read", "summary": "read", "method": "GET", "path": "/things/{id}?from={id}",
			"params": []jsonMap{{"name": "id", "type": "string", "required": true},
				{"name": "tag", "in": "query", "type": "list"}},
			"automation": true, "data": []string{}},
	}
	return catalogDescriptor(append(commands, more...)...)
}

// runOf is a run of the automation own.mine, approved by publishing a flow
// that names commands, each with what its step gives it.
func (e *callEnv) approved(commands ...string) automationRun {
	e.t.Helper()
	e.published("mine", commands...)
	return automationRun{Automation: "own.mine", Version: 1, Approval: e.standing("own.mine"),
		Run: "6f0c2a", Step: "s0:1", Call: 1}
}

// standing is the id of the newest approval of the automation that holds, as a
// run keeps it when it begins.
func (e *callEnv) standing(name string) (id int64) {
	e.t.Helper()
	err := e.st.Pool().QueryRow(context.Background(), `SELECT id FROM automation_approvals
		WHERE name = $1 AND withdrawn_at IS NULL ORDER BY id DESC LIMIT 1`, name).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

// published publishes own.<key>, a flow of one step for each command.
func (e *callEnv) published(key string, commands ...string) {
	e.t.Helper()
	var b strings.Builder
	b.WriteString("flow: 1\ntitle: " + key + "\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: s0\n\nsteps:\n")
	for i, command := range commands {
		b.WriteString("  - id: s" + numeral(float64(i)) + "\n    kind: action\n    command: " + command + "\n")
		if with := stepInputs[command]; with != "" {
			b.WriteString("    with:\n" + with)
		}
		if i+1 < len(commands) {
			b.WriteString("    next: s" + numeral(float64(i+1)) + "\n")
		}
	}
	e.draft(key, b.String())
	if version := e.publish("own." + key); version["state"] == nil {
		e.t.Fatalf("publishing: %v", version)
	}
}

// stepInputs are what a flow's step gives the commands that need something.
var stepInputs = map[string]string{
	"catalog hold": "      id: x\n", "catalog unhold": "      id: x\n", "catalog read": "      id: x\n",
	"portal automations pause": "      name: own.other\n", "portal automations resume": "      name: own.other\n",
}

// call prepares and sends a command, as a runner would.
func (e *callEnv) call(run automationRun, command string, inputs map[string]any) callEnd {
	e.t.Helper()
	ctx := context.Background()
	prepared, end := e.api.prepareCall(ctx, run, command, inputs, e.api.automationMayCall)
	if end != nil {
		return end
	}
	// Written down and read again, as a runner writes it before it sends.
	written, err := json.Marshal(prepared)
	if err != nil {
		e.t.Fatal(err)
	}
	var read preparedCall
	if err := json.Unmarshal(written, &read); err != nil {
		e.t.Fatal(err)
	}
	if !reflect.DeepEqual(read.Request, prepared.Request) {
		e.t.Fatalf("read again the request is %+v, not %+v", read.Request, prepared.Request)
	}
	return e.api.sendCall(ctx, read.Request, run, e.api.automationMayCall)
}

func answeredAs(t *testing.T, end callEnd, want string) {
	t.Helper()
	got, ok := end.(callAnswered)
	if !ok || got.TooLarge {
		t.Fatalf("ended %#v, want an answer", end)
	}
	if string(got.Answer) != want {
		t.Errorf("answered %s, want %s", got.Answer, want)
	}
}

func TestACommandIsCalledWithAPassOfItsOwn(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	answeredAs(t, e.call(run, "catalog hold", map[string]any{"id": "01"}), `{"hold":true}`)
	calls := e.calls()
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	c := calls[0]
	if c.method != "POST" || c.target != "/query" || c.key != "6f0c2a/s0:1/1" ||
		c.body != `{"query":"mutation Hold($id: ID!) { done: holdOriginal(id: $id, hold: true) { hold } }","variables":{"id":"01"}}` {
		t.Errorf("sent %+v", c)
	}
	got := c.claims
	got.Iat, got.Exp, got.Request = 0, 0, ""
	want := pass.AutomationClaims{Iss: "https://media.example/api/portal", Aud: "catalog", Sub: "own.mine",
		Run: "6f0c2a", Step: "s0:1", Call: 1, Command: "catalog hold"}
	if got != want {
		t.Errorf("claims %+v, want %+v", got, want)
	}
}

// A command added to a descriptor is called without a change to portal-api,
// and one taken away is refused (R.C31, R.C47).
func TestACommandAddedIsCalledAndOneTakenAwayIsRefused(t *testing.T) {
	e := newCallEnv(t)
	e.catalog.serve(callCatalog(gql("new thing", "query", "New { done: thing }", jsonMap{}, openRead(), nil)))
	run := e.approved("catalog new thing")
	e.saying(saidJSON(200, `{"data":{"done":7}}`))
	answeredAs(t, e.call(run, "catalog new thing", nil), `7`)
	e.catalog.serve(callCatalog())
	if end := e.call(run, "catalog new thing", nil); end != (callBlocked{"refused"}) {
		t.Errorf("a command that is gone: %#v", end)
	}
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d calls", n)
	}
}

// A request's pass is good for that request alone: each other is refused by
// the check on the other side.
func TestAPassIsForOneRequest(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold", "catalog unhold")
	e.call(run, "catalog hold", map[string]any{"id": "01"})
	e.call(run, "catalog unhold", map[string]any{"id": "01"})
	calls := e.calls()
	if len(calls) != 2 || calls[0].target != calls[1].target {
		t.Fatalf("calls %+v", calls)
	}
	hold, unhold := calls[0], calls[1]
	keys, err := e.api.pass.Set(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	request := pass.RequestHash(hold.method, hold.target, []byte(hold.body))
	if _, err := pass.CheckAutomation(hold.token, keys, "catalog", request, time.Now()); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		aud, request string
		at           time.Time
	}{
		"another body":                    {"catalog", pass.RequestHash(hold.method, hold.target, []byte(strings.Replace(hold.body, "01", "02", 1))), time.Now()},
		"another path":                    {"catalog", pass.RequestHash(hold.method, "/api/manage/query", []byte(hold.body)), time.Now()},
		"another command of the one path": {"catalog", pass.RequestHash(unhold.method, unhold.target, []byte(unhold.body)), time.Now()},
		"another service":                 {"portal", request, time.Now()},
		"a minute later":                  {"catalog", request, time.Now().Add(66 * time.Second)},
	} {
		if _, err := pass.CheckAutomation(hold.token, keys, c.aud, c.request, c.at); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	person, err := e.api.pass.Sign(pass.For("https://media.example/api/portal", "catalog", "a1", pass.RoleAdmin, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pass.CheckAutomation(person, keys, "catalog", request, time.Now()); err == nil {
		t.Error("an addons' pass is taken")
	}
}

// What the values of a step are held to before anything is sent.
func TestValuesAreHeldToTheDeclarationBeforeAnythingIsSent(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog find", "catalog hold", "catalog read")
	for name, c := range map[string]struct {
		command string
		inputs  map[string]any
		want    string
	}{
		"an input it doesn't declare":   {"catalog hold", map[string]any{"id": "1", "force": true}, "not-declared"},
		"a required one left out":       {"catalog hold", nil, "value-missing"},
		"null":                          {"catalog hold", map[string]any{"id": nil}, "value-missing"},
		"empty text":                    {"catalog hold", map[string]any{"id": ""}, "value-missing"},
		"an empty list":                 {"catalog find", map[string]any{"rule": []any{}}, "value-missing"},
		"a list with nothing in it":     {"catalog find", map[string]any{"rule": []any{""}}, "value-missing"},
		"an optional one that is empty": {"catalog find", map[string]any{"search": ""}, "value-missing"},
		"a number where a text goes":    {"catalog hold", map[string]any{"id": 1.0}, "not-declared"},
		"a text where a number goes":    {"catalog find", map[string]any{"limit": "10"}, "not-declared"},
		"half a number":                 {"catalog find", map[string]any{"limit": 1.5}, "not-declared"},
		"a text where a switch goes":    {"catalog find", map[string]any{"deep": "true"}, "not-declared"},
		"a word it doesn't take":        {"catalog find", map[string]any{"kind": "series"}, "not-declared"},
		"what a word is sent as":        {"catalog find", map[string]any{"kind": "MOVIE"}, "not-declared"},
		"a text where a list goes":      {"catalog find", map[string]any{"rule": "over-size-cap"}, "not-declared"},
		"a slash in a path":             {"catalog read", map[string]any{"id": "a/b"}, "not-declared"},
		"a dot as a path":               {"catalog read", map[string]any{"id": "."}, "not-declared"},
		"dots in a path":                {"catalog read", map[string]any{"id": ".."}, "not-declared"},
		"an escape in a path":           {"catalog read", map[string]any{"id": "%2e%2e"}, "not-declared"},
	} {
		if end := e.call(run, c.command, c.inputs); end != (callRefused{Code: c.want}) {
			t.Errorf("%s: ended %#v, want %s", name, end, c.want)
		}
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls were made", n)
	}
}

// The request is filled from the declaration alone, as zae fills it.
func TestTheRequestIsFilledFromTheDeclaration(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog find", "catalog read", "catalog queue")
	ctx := context.Background()
	prepare := func(command string, inputs map[string]any) *preparedCall {
		t.Helper()
		prepared, end := e.api.prepareCall(ctx, run, command, inputs, e.api.automationMayCall)
		if end != nil {
			t.Fatalf("%s: %#v", command, end)
		}
		return prepared
	}
	find := prepare("catalog find", map[string]any{"kind": "movie", "rule": []any{"over-size-cap", "not-packaged"}, "deep": false}).Request
	const document = `{"query":"query Find($search: String, $kind: Kind, $rules: [Rule!], $limit: Int, $offset: Int, $deep: Boolean) { done: find { total } }",`
	if want := document + `"variables":{"deep":false,"kind":"MOVIE","limit":25,"rules":["OVER_SIZE_CAP","NOT_PACKAGED"]}}`; find.Body != want {
		t.Errorf("find sends %s, want %s", find.Body, want)
	}
	if find.Key != "" || find.Method != "POST" || find.Target != "/query" || find.Timeout != 60 || find.Service != "catalog" {
		t.Errorf("find is %+v", find)
	}
	read := prepare("catalog read", map[string]any{"id": "a b&c", "tag": []any{"x", "y z"}}).Request
	if read.Method != "GET" || read.Target != "/things/a%20b&c?from=a+b%26c&tag=x&tag=y+z" || read.Body != "" {
		t.Errorf("read is %+v", read)
	}
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if strings.Contains(c.body, "Queueable") {
			saidJSON(200, `{"data":{"done":{"queueable":{"titles":3,"fingerprint":"f0"}}}}`)(w, c)
			return
		}
		saidJSON(200, `{"data":{"done":{"message":"queued 3"}}}`)(w, c)
	})
	queue := prepare("catalog queue", map[string]any{"search": "the"})
	if want := `"variables":{"fingerprint":"f0","search":"the","titles":3}}`; !strings.HasSuffix(queue.Request.Body, want) {
		t.Errorf("queue sends %s, want …%s", queue.Request.Body, want)
	}
	if string(queue.Plan) != `{"queueable":{"titles":3,"fingerprint":"f0"}}` {
		t.Errorf("the plan answered %s", queue.Plan)
	}
	plan := e.calls()[0]
	if plan.claims.Command != "catalog queue" || plan.key != "" || !strings.HasPrefix(plan.body, `{"query":"query Queueable`) {
		t.Errorf("the plan was asked as %+v", plan)
	}
	// A plan that ends the command: nothing more is sent.
	e.saying(saidJSON(200, `{"data":{"done":{"queueable":{"titles":0,"fingerprint":"f0"}}}}`))
	if end := e.call(run, "catalog queue", nil); end != (callRefused{Code: "refused"}) {
		t.Errorf("a plan that stops: %#v", end)
	}
	// And one that says nothing of what goes into the call.
	e.saying(saidJSON(200, `{"data":{"done":{"queueable":{"titles":3}}}}`))
	if end := e.call(run, "catalog queue", nil); end != (callRefused{Code: "value-missing"}) {
		t.Errorf("a plan without a value: %#v", end)
	}
	if n := len(e.calls()); n != 3 {
		t.Errorf("%d calls", n)
	}
}

// Every way a call can end is one of the three.
func TestHowACallEnds(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold", "catalog slow")
	release := make(chan struct{})
	defer close(release)
	hijacked := func(write func(c net.Conn)) func(http.ResponseWriter, tookCall) {
		return func(w http.ResponseWriter, _ tookCall) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			write(conn)
			_ = conn.Close()
		}
	}
	answered := func(answer string) callEnd { return callAnswered{Answer: json.RawMessage(answer)} }
	noAnswer := callEnd(callNoAnswer{})
	for name, c := range map[string]struct {
		say  func(http.ResponseWriter, tookCall)
		want callEnd
	}{
		"a connection cut before an answer": {hijacked(func(net.Conn) {}), noAnswer},
		"a connection cut mid-answer": {hijacked(func(c net.Conn) {
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n{\"data\":{\"done\":")
		}), noAnswer},
		"500":                   {saidJSON(500, `{"code":"key-broken-off"}`), noAnswer},
		"502 from a proxy":      {saidJSON(502, `<html>bad gateway</html>`), noAnswer},
		"503":                   {saidJSON(503, `{"code":"unavailable"}`), noAnswer},
		"408":                   {saidJSON(408, ``), noAnswer},
		"409 key-running":       {saidJSON(409, `{"code":"key-running"}`), noAnswer},
		"a redirect":            {func(w http.ResponseWriter, _ tookCall) { w.Header().Set("Location", "/elsewhere"); w.WriteHeader(302) }, noAnswer},
		"HTML with 200":         {saidJSON(200, `<!doctype html><p>sign in</p>`), noAnswer},
		"JSON of no GraphQL":    {saidJSON(200, `{"ok":true}`), noAnswer},
		"no such result":        {saidJSON(200, `{"data":{"other":1}}`), noAnswer},
		"two answers":           {saidJSON(200, `{"data":{"done":1}}{"data":{"done":2}}`), noAnswer},
		"a GraphQL key-running": {saidJSON(200, `{"data":null,"errors":[{"message":"the first still runs","extensions":{"code":"key-running"}}]}`), noAnswer},
		"a GraphQL error with a code": {saidJSON(200, `{"data":{"done":null},"errors":[{"message":"no","extensions":{"code":"selection-changed"}}]}`),
			callRefused{Code: "selection-changed", Said: "no"}},
		"a GraphQL error without one": {saidJSON(200, `{"errors":[{"message":"no such title"}]}`), callRefused{Code: "refused", Said: "no such title"}},
		"409 key-used":                {saidJSON(409, `{"error":"the key was used","code":"key-used"}`), callRefused{Code: "key-used", Said: "the key was used"}},
		"400 with a sentence":         {saidJSON(400, `{"error":"no such title"}`), callRefused{Code: "refused", Said: "no such title"}},
		"403":                         {saidJSON(403, `{"error":"refused"}`), callRefused{Code: "refused", Said: "refused"}},
		"404 of a router":             {saidJSON(404, "404 page not found\n"), callRefused{Code: "refused", Said: "404 page not found"}},
		"an answer":                   {saidJSON(200, `{"data":{"done":{"hold":true}}}`), answered(`{"hold":true}`)},
		"an answer of null":           {saidJSON(200, `{"data":{"done":null}}`), answered(`null`)},
		"past what is read":           {saidJSON(200, `{"data":{"done":"`+strings.Repeat("a", mostAnswer)+`"}}`), callAnswered{TooLarge: true}},
	} {
		e.saying(c.say)
		if end := e.call(run, "catalog hold", map[string]any{"id": "01"}); !reflect.DeepEqual(end, c.want) {
			t.Errorf("%s: ended %#v, want %#v", name, shortEnd(end), shortEnd(c.want))
		}
	}
	e.saying(func(http.ResponseWriter, tookCall) { <-release })
	started := time.Now()
	if end := e.call(run, "catalog slow", nil); end != noAnswer || time.Since(started) > 10*time.Second {
		t.Errorf("silence: %#v after %s", end, time.Since(started))
	}
}

// shortEnd is an end with a long answer cut.
func shortEnd(end callEnd) callEnd {
	if a, ok := end.(callAnswered); ok && len(a.Answer) > 80 {
		return callAnswered{Answer: a.Answer[:80], TooLarge: a.TooLarge}
	}
	return end
}

// A secret is in nothing that is given back, in no log line and in no error.
func TestASecretIsNowhereInWhatACallGivesBack(t *testing.T) {
	const secret = "s3cr3t-value"
	e := newCallEnv(t)
	run := e.approved("catalog link", "catalog rotate")
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	e.saying(saidJSON(200, `{"data":{"done":{"url":"/a","token":"`+secret+`","list":[{"key":"`+secret+`","n":1}],"count":2}}}`))
	answeredAs(t, e.call(run, "catalog link", nil), `{"url":"/a","list":[{"n":1}],"count":2}`)
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if strings.Contains(c.body, "query Rotated") {
			saidJSON(200, `{"data":{"done":{"token":"`+secret+`","count":2}}}`)(w, c)
			return
		}
		saidJSON(200, `{"data":{"done":{"token":"`+secret+`","message":"rotated"}}}`)(w, c)
	})
	prepared, end := e.api.prepareCall(context.Background(), run, "catalog rotate", nil, e.api.automationMayCall)
	if end != nil {
		t.Fatalf("%#v", end)
	}
	written, _ := json.Marshal(prepared)
	if strings.Contains(string(written), secret) {
		t.Errorf("the request holds the secret: %s", written)
	}
	sent := e.api.sendCall(context.Background(), prepared.Request, run, e.api.automationMayCall)
	if a, ok := sent.(callAnswered); !ok || strings.Contains(string(a.Answer), secret) {
		t.Errorf("the answer: %#v", sent)
	}
	// Nothing of a refusal is quoted for a command with secrets, whatever form
	// it has: one may stand under a name that no pattern knows.
	for _, c := range []struct {
		status int
		body   string
	}{
		{400, `{"error":"token=` + secret + ` is old","code":"refused"}`},
		{400, `{"error":"the key ` + secret + ` is old"}`},
		{200, `{"errors":[{"message":"the key ` + secret + ` is old"}]}`},
		{400, `{"key":"` + secret + `"}`},
		{400, `[{"key":"` + secret + `"}]`},
		{400, `{"key":"` + secret},
		{403, "the key " + secret + " is old"},
	} {
		e.saying(saidJSON(c.status, c.body))
		if end := e.call(run, "catalog link", nil); end != (callRefused{Code: "refused"}) {
			t.Errorf("%s: %#v", c.body, end)
		}
	}
	// Nor is the answer to its plan.
	e.saying(saidJSON(400, `{"key":"`+secret+`"}`))
	if _, end := e.api.prepareCall(context.Background(), run, "catalog rotate", nil, e.api.automationMayCall); end != (callRefused{Code: "refused"}) {
		t.Errorf("the plan: %#v", end)
	}
	if strings.Contains(logged.String(), secret) {
		t.Errorf("the log holds the secret: %s", logged.String())
	}
}

// A refusal carries the service's own sentence for the run log: as text, with
// no credential and no control character in it, and not past 4 KiB.
func TestARefusalCarriesTheServicesSentence(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog read", "catalog hold")
	long := "a" + strings.Repeat("é", 3000)
	const jwt = "eyJhbGciOiJFUzI1NiJ9.eyJzdWIiOiJhIn0.c2lnbmF0dXJl"
	for name, c := range map[string]struct {
		command string
		status  int
		body    string
		said    string
	}{
		"from REST":        {"catalog read", 409, `{"error":"the title is on hold"}`, "the title is on hold"},
		"from GraphQL":     {"catalog hold", 200, `{"data":null,"errors":[{"message":"the title is on hold"},{"message":"and another"}]}`, "the title is on hold"},
		"GraphQL with 400": {"catalog hold", 400, `{"errors":[{"message":"no such field"}]}`, "no such field"},
		"a router's 404":   {"catalog read", 404, "404 page not found\n", "404 page not found"},
		"a page of text":   {"catalog read", 403, "<h1>Forbidden</h1>", "<h1>Forbidden</h1>"},
		"JSON of neither":  {"catalog read", 400, `{"message":"no"}`, `{"message":"no"}`},
		"nothing":          {"catalog read", 403, "", ""},
		"no text":          {"catalog read", 400, "\x1f\x8b\x08\x00\x00\x00", ""},
		"not UTF-8":        {"catalog read", 400, "caf\xe9", ""},
		"past 4 KiB":       {"catalog read", 400, `{"error":"` + long + `"}`, "a" + strings.Repeat("é", 2047)},
		"a long text":      {"catalog read", 400, long + strings.Repeat("é", 40000), "a" + strings.Repeat("é", 2047)},
		"with a token":     {"catalog read", 400, `{"error":"the pass ` + jwt + ` has expired"}`, "the pass ***REDACTED-JWT*** has expired"},
		// The credential is found before the sentence is cut.
		"a token at the edge": {"catalog read", 400, strings.Repeat("a", mostSaid-20) + " " + jwt, strings.Repeat("a", mostSaid-20) + " ***REDACTED-JWT***"},
		"a control character": {"catalog read", 400, `{"error":"no\u0007 such\n\ttitle\u001b[0m\u0000"}`, "no such  title[0m"},
	} {
		e.saying(saidJSON(c.status, c.body))
		inputs := map[string]any{"id": "01"}
		end := e.call(run, c.command, inputs)
		if want := (callRefused{Code: "refused", Said: c.said}); end != want {
			t.Errorf("%s: ended %.200q, want %.200q", name, fmt.Sprintf("%#v", end), fmt.Sprintf("%#v", want))
		}
	}
}

// The same request goes again with its key, from another portal-api too, and
// for a later run with again.
func TestTheSameRequestGoesAgain(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	prepared, end := e.api.prepareCall(context.Background(), run, "catalog hold", map[string]any{"id": "01"}, e.api.automationMayCall)
	if end != nil {
		t.Fatalf("%#v", end)
	}
	answeredAs(t, e.api.sendCall(context.Background(), prepared.Request, run, e.api.automationMayCall), `{"hold":true}`)
	e.restart()
	again := run
	again.Again = "7b1d"
	answeredAs(t, e.api.sendCall(context.Background(), prepared.Request, again, e.api.automationMayCall), `{"hold":true}`)
	calls := e.calls()
	if len(calls) != 2 || calls[0].body != calls[1].body || calls[0].key != calls[1].key || calls[1].claims.Again != "7b1d" || calls[1].claims.Run != run.Run {
		t.Errorf("calls %+v", calls)
	}
	other := run
	other.Call = 2
	end = e.api.sendCall(context.Background(), prepared.Request, other, e.api.automationMayCall)
	if _, ok := end.(callNotMade); !ok {
		t.Errorf("another call's key: %#v", end)
	}
	if n := len(e.calls()); n != 2 {
		t.Errorf("%d calls", n)
	}
}

// An addon is called at its own address, not through the app proxy.
func TestAnAddonIsCalledAtItsOwnAddress(t *testing.T) {
	e := newCallEnv(t)
	e.install()
	run := e.approved("example sweep", "example items")
	answeredAs(t, e.call(run, "example sweep", nil), `{"ok":true}`)
	c := e.calls()[0]
	if c.method != "POST" || c.target != "/sweep" || c.claims.Aud != "example" || c.claims.Command != "example sweep" || c.key == "" {
		t.Errorf("sent %+v", c)
	}
}

// A plan or a wait that changes something closes its command, which is never
// called.
func TestACommandWhosePlanOrWaitChangesIsNeverCalled(t *testing.T) {
	e := newCallEnv(t)
	planned := gql("planned", "mutation", "Planned { done: planned }", jsonMap{}, openChange(), jsonMap{
		"confirm": jsonMap{"plan": jsonMap{"method": "DELETE", "path": "/all"}}})
	waited := gql("waited", "mutation", "Waited { done: waited }", jsonMap{}, openChange(), jsonMap{
		"wait": jsonMap{"read": jsonMap{"method": "DELETE", "path": "/all"}, "until": jsonMap{"path": "left", "is": []any{0}}}})
	e.catalog.serve(callCatalog(planned, waited))
	run := e.approved("catalog hold")
	yes := func(context.Context, automationRun, automationWorld, string) callEnd { return nil }
	world := e.api.callWorld(context.Background())
	for _, command := range []string{"catalog planned", "catalog waited"} {
		if why := world.commands[command].Closed; why != closedNotARead {
			t.Errorf("%s is closed as %q", command, why)
		}
		if end := e.call(run, command, nil); end != (callBlocked{"refused"}) {
			t.Errorf("%s: %#v", command, end)
		}
		if _, end := e.api.prepareCall(context.Background(), run, command, nil, yes); end != (callBlocked{"refused"}) {
			t.Errorf("%s with a check that says yes: %#v", command, end)
		}
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls", n)
	}
}

// changedRow is one row of the table in When a command changes: a change of a
// declaration, and whether it keeps a pass from being signed.
type changedRow struct {
	command string
	change  func(c jsonMap)
	blocked bool
}

// A changed declaration signs nothing.
func TestAChangedDeclarationSignsNothing(t *testing.T) {
	e := newCallEnv(t)
	e.install()
	run := e.approved("catalog find", "example sweep")
	catalog := func(change func(c jsonMap)) {
		d := callCatalog()
		for _, c := range d["commands"].([]jsonMap) {
			if c["name"] == "find" {
				change(c)
			}
		}
		e.catalog.serve(d)
	}
	addon := func(change func(c jsonMap)) {
		d := exampleDescriptor()
		change(d["commands"].([]jsonMap)[1])
		e.addon.serve(d)
	}
	for name, row := range map[string]changedRow{
		"the platform's changes something now": {"catalog find", func(c jsonMap) {
			c["body"] = jsonMap{"query": "mutation Find { done: find }", "result": "done"}
			c["key"] = true
		}, true},
		"the platform's answers other data":    {"catalog find", func(c jsonMap) { c["data"] = []string{"title", "person"} }, true},
		"the platform's says no data":          {"catalog find", func(c jsonMap) { delete(c, "data") }, true},
		"the platform's lets something go":     {"catalog find", func(c jsonMap) { c["letsGo"] = true }, true},
		"the platform's document changes":      {"catalog find", func(c jsonMap) { c["body"] = jsonMap{"query": "query Found { done: found }", "result": "done"} }, false},
		"the platform's path changes":          {"catalog find", func(c jsonMap) { c["path"] = "/other/query" }, false},
		"the platform's is closed":             {"catalog find", func(c jsonMap) { c["automation"] = false }, true},
		"an addon's changes something no more": {"example sweep", func(c jsonMap) { c["method"] = "GET" }, true},
		"an addon's answers other data":        {"example sweep", func(c jsonMap) { c["data"] = []string{"log"} }, true},
		"an addon's lets something go":         {"example sweep", func(c jsonMap) { c["letsGo"] = true }, true},
		"an addon's method changes":            {"example sweep", func(c jsonMap) { c["method"] = "PUT" }, true},
		"an addon's path changes":              {"example sweep", func(c jsonMap) { c["path"] = "/sweeps" }, true},
		"an addon's document changes":          {"example sweep", func(c jsonMap) { c["body"] = jsonMap{"all": true} }, true},
	} {
		e.catalog.serve(callCatalog())
		e.addon.serve(exampleDescriptor())
		if row.command == "catalog find" {
			catalog(row.change)
		} else {
			addon(row.change)
		}
		before := len(e.calls())
		e.saying(saidJSON(200, `{"data":{"done":1}}`))
		end := e.call(run, row.command, nil)
		_, blocked := end.(callBlocked)
		if blocked != row.blocked || blocked && len(e.calls()) != before {
			t.Errorf("%s: ended %#v after %d calls", name, end, len(e.calls())-before)
		}
	}
}

// Of an addon's command that lets something go, what goes into the call and
// what its plan does are held too; of every other one they may change with an
// update of the addon.
func TestWhatGoesIntoACallThatLetsGoIsHeld(t *testing.T) {
	sweep := func(letsGo bool, change func(c jsonMap, inputs []jsonMap, confirm jsonMap)) jsonMap {
		d := exampleDescriptor()
		c := d["commands"].([]jsonMap)[1]
		inputs := []jsonMap{{"name": "every", "in": "body", "type": "bool", "summary": "every", "default": false},
			{"name": "of", "in": "query"}}
		confirm := jsonMap{"plan": jsonMap{"path": "/plan", "output": jsonMap{"columns": 1}},
			"stop": jsonMap{"path": "count", "is": 0}, "done": jsonMap{"path": "count", "is": 5},
			"bind": jsonMap{"plan": "id", "query": "batch"}}
		c["letsGo"], c["params"], c["confirm"] = letsGo, inputs, confirm
		if change != nil {
			change(c, inputs, confirm)
		}
		return d
	}
	var e *callEnv
	for _, letsGo := range []bool{true, false} {
		e = newCallEnv(t)
		e.install()
		e.saying(saidJSON(200, `{"count":3,"id":"b7"}`))
		e.addon.serve(sweep(letsGo, nil))
		run := e.approved("example sweep")
		answeredAs(t, e.call(run, "example sweep", nil), `{"count":3,"id":"b7"}`)
		for name, row := range map[string]struct {
			held   bool
			change func(c jsonMap, inputs []jsonMap, confirm jsonMap)
		}{
			"an input's name":     {true, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[1]["name"] = "from" }},
			"where it goes":       {true, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[1]["in"] = "body" }},
			"its type":            {true, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[1]["type"] = "int" }},
			"that it is required": {true, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[1]["required"] = true }},
			"its values":          {true, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[1]["values"] = []string{"a"} }},
			"its default":         {true, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[0]["default"] = true }},
			"its clear word":      {true, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[1]["clear"] = "none" }},
			"one input less":      {true, func(c jsonMap, in []jsonMap, _ jsonMap) { c["params"] = in[:1] }},
			"the plan":            {true, func(_ jsonMap, _ []jsonMap, f jsonMap) { f["plan"].(jsonMap)["path"] = "/plan?all=1" }},
			"what stops it":       {true, func(_ jsonMap, _ []jsonMap, f jsonMap) { f["stop"].(jsonMap)["is"] = 3 }},
			"what says it's done": {true, func(_ jsonMap, _ []jsonMap, f jsonMap) { f["done"].(jsonMap)["is"] = 6 }},
			"what it binds":       {true, func(_ jsonMap, _ []jsonMap, f jsonMap) { f["bind"].(jsonMap)["query"] = "all" }},
			"no confirm":          {true, func(c jsonMap, _ []jsonMap, _ jsonMap) { delete(c, "confirm") }},
			"its summary":         {false, func(_ jsonMap, in []jsonMap, _ jsonMap) { in[0]["summary"] = "everything" }},
			"the inputs' order":   {false, func(c jsonMap, in []jsonMap, _ jsonMap) { c["params"] = []jsonMap{in[1], in[0]} }},
			"how the plan shows":  {false, func(_ jsonMap, _ []jsonMap, f jsonMap) { f["plan"].(jsonMap)["as"] = "items" }},
			"what the plan shows": {false, func(_ jsonMap, _ []jsonMap, f jsonMap) { delete(f["plan"].(jsonMap), "output") }},
			"its secrets":         {false, func(c jsonMap, _ []jsonMap, _ jsonMap) { c["secrets"] = []string{"token"} }},
		} {
			e.addon.serve(sweep(letsGo, row.change))
			before := len(e.calls())
			end := e.call(run, "example sweep", nil)
			blocked := end == callEnd(callBlocked{"command-changed"})
			if blocked != (row.held && letsGo) || blocked && len(e.calls()) != before {
				t.Errorf("%s, letsGo %v: ended %#v after %d calls", name, letsGo, end, len(e.calls())-before)
			}
		}
	}
	// Of a command with no input and no plan nothing is added.
	var declared string
	e = newCallEnv(t)
	e.install()
	bare := exampleDescriptor()
	bare["commands"].([]jsonMap)[1]["letsGo"] = true
	e.addon.serve(bare)
	e.approved("example sweep")
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT declared FROM automation_approvals ORDER BY id DESC LIMIT 1`).Scan(&declared); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(declared, "inputs") || strings.Contains(declared, `"plan"`) {
		t.Errorf("kept %s", declared)
	}
}

// Whose the service is: another app that serves the same service's commands
// under another key is not the one approved.
func TestAnotherServicesKeySignsNothing(t *testing.T) {
	e := newCallEnv(t)
	e.install()
	run := e.approved("example sweep")
	ctx := context.Background()
	if _, err := e.st.Pool().Exec(ctx, `UPDATE automation_approvals SET declared = replace(declared, '"service":"example"', '"service":"another"')`); err != nil {
		t.Fatal(err)
	}
	if end := e.call(run, "example sweep", nil); end != (callBlocked{"command-changed"}) {
		t.Errorf("%#v", end)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls", n)
	}
}

// Nothing is signed where the runner is off, the automation is paused or not
// installed, or its approval withdrawn, or its service's descriptor unread.
func TestWhereTheCheckSaysNoNothingIsSigned(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold", "catalog queue")
	ctx := context.Background()
	prepared, end := e.api.prepareCall(ctx, run, "catalog hold", map[string]any{"id": "01"}, e.api.automationMayCall)
	if end != nil {
		t.Fatalf("%#v", end)
	}
	nothing := func(name string, want callEnd) {
		t.Helper()
		before := len(e.calls())
		// Each of the two ways a pass is signed: the call's, and the plan's.
		if end := e.api.sendCall(ctx, prepared.Request, run, e.api.automationMayCall); end != want {
			t.Errorf("%s: sending ended %#v, want %#v", name, end, want)
		}
		if _, end := e.api.prepareCall(ctx, run, "catalog queue", nil, e.api.automationMayCall); end != want {
			t.Errorf("%s: the plan ended %#v, want %#v", name, end, want)
		}
		if n := len(e.calls()) - before; n != 0 {
			t.Errorf("%s: %d calls", name, n)
		}
	}
	e.api.cfg.AutomationsEnabled = false
	nothing("switched off", callBlocked{"stopped"})
	e.api.cfg.AutomationsEnabled = true

	e.must(200, "POST", "/automations/own.mine/pause", nil)
	nothing("paused", callBlocked{"paused"})
	e.must(200, "POST", "/automations/own.mine/resume", nil)

	e.pause(store.AutomationPause{Name: "own.mine", Kind: "automation", ByName: "zaentrum.other", At: e.clock()})
	nothing("paused by an automation", callBlocked{"paused"})
	e.must(200, "POST", "/automations/own.mine/resume", nil)

	e.catalog.set(true)
	nothing("the catalog down", callUnread{"catalog"})
	e.catalog.set(false)

	e.must(200, "POST", "/automations/own.mine/withdraw", nil)
	nothing("withdrawn", callBlocked{"stopped"})
	e.approve("own.mine", 1)
	// A run that began with the withdrawn approval stays stopped.
	nothing("approved again after a withdrawal", callBlocked{"stopped"})
	run.Approval = e.standing("own.mine")

	other := run
	other.Version = 2
	if end := e.api.sendCall(ctx, prepared.Request, other, e.api.automationMayCall); end != (callBlocked{"stopped"}) {
		t.Errorf("a version that was never approved: %#v", end)
	}
	if end := e.call(run, "catalog find", nil); end != (callBlocked{"refused"}) {
		t.Errorf("a command the version doesn't name: %#v", end)
	}

	if rec := e.do(adminOne, "DELETE", "/automations/own.mine", nil); rec.Code != 204 {
		t.Fatalf("removing = %d %s", rec.Code, rec.Body)
	}
	nothing("removed", callBlocked{"stopped"})
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls", n)
	}
}

// The check is asked right before the pass is signed: what changes between a
// plan and its call keeps the call from being sent.
func TestTheCheckIsAskedRightBeforeEachPass(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog queue")
	e.saying(saidJSON(200, `{"data":{"done":{"queueable":{"titles":3,"fingerprint":"f0"}}}}`))
	asked := 0
	// The first asking is the preparing's own; the second is the plan's pass.
	no := func(context.Context, automationRun, automationWorld, string) callEnd {
		if asked++; asked > 1 {
			return callBlocked{"paused"}
		}
		return nil
	}
	if _, end := e.api.prepareCall(context.Background(), run, "catalog queue", nil, no); end != (callBlocked{"paused"}) || len(e.calls()) != 0 {
		t.Errorf("the plan: %#v after %d calls", end, len(e.calls()))
	}
}

// Without a key or a public address that is one, no pass is signed.
func TestNoPassWithoutAKeyOrAnAddress(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog hold")
	e.api.cfg.PublicURL = "media"
	if end, ok := e.call(run, "catalog hold", map[string]any{"id": "1"}).(callNotMade); !ok || end.Err != errNoIssuer {
		t.Errorf("%#v", end)
	}
	e.api.cfg.PublicURL = ""
	e.api.pass = pass.NewKeeper("", e.st)
	if end, ok := e.call(run, "catalog hold", map[string]any{"id": "1"}).(callNotMade); !ok || end.Err != pass.ErrNoKey {
		t.Errorf("%#v", end)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls", n)
	}
}

// With the switch off the platform does what it does today: publishing and
// approving an automation call no command.
func TestWithTheSwitchOffNoCommandIsCalled(t *testing.T) {
	e := newCallEnv(t)
	e.api.cfg.AutomationsEnabled = false
	run := e.approved("catalog hold")
	e.must(200, "GET", "/automations/own.mine", nil)
	if end := e.call(run, "catalog hold", map[string]any{"id": "01"}); end != (callBlocked{"stopped"}) {
		t.Errorf("%#v", end)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls", n)
	}
}
