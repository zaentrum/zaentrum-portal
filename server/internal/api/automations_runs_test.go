package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The runner with the services as they are called: declared commands, passes
// that are checked, and the runner's own loop.

// beginRun begins a run of an automation that is approved, by its first start.
func (e *callEnv) beginRun(name string) string {
	e.t.Helper()
	return e.begin(name, "by-hand", "first")
}

// scheduled begins a run by a start of a schedule, as the runner does at its
// time: nobody pressed it.
func (e *callEnv) scheduled(name, start string) string {
	e.t.Helper()
	return e.begin(name, start, "")
}

func (e *callEnv) begin(name, start, by string) string {
	e.t.Helper()
	var id string
	if err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		approval, p, err := tx.StandingApproval(name)
		if err != nil {
			return err
		}
		v, err := tx.Version(name, p.Number)
		if err != nil {
			return err
		}
		d, _, err := flow.Parse(v.Code)
		if err != nil {
			return err
		}
		id, _, err = runner.Begin(tx, runner.Asked{Automation: name, Approval: approval, Version: p.Number, Code: v.Code, Declared: p.Declared,
			Def: d, Start: start, By: by, Settings: settingsOf(d, row.Parameters)})
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// running runs the runner until the test ends.
func (e *callEnv) running() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.RunRuns(ctx)
	}()
	stop = func() {
		cancel()
		<-done
	}
	e.t.Cleanup(stop)
	return stop
}

// ended waits for a run's end and answers its state and reason.
func (e *callEnv) ended(id string) string {
	e.t.Helper()
	for began := time.Now(); time.Since(began) < 30*time.Second; time.Sleep(5 * time.Millisecond) {
		run, _, _, err := e.st.AutomationRun(context.Background(), id)
		if err != nil {
			e.t.Fatal(err)
		}
		if run.EndedAt != nil {
			return strings.TrimSpace(run.State + " " + run.Reason)
		}
	}
	e.t.Fatalf("run %s has no end after 30 seconds", id)
	return ""
}

func (e *callEnv) publishedCode(key, code string) {
	e.t.Helper()
	e.draft(key, code)
	e.publish("own." + key)
}

// retried is a command of the catalog with a plan, whose wait names a value of
// the call's own answer.
func retried(wait jsonMap) jsonMap {
	more := jsonMap{"params": []jsonMap{idInput}}
	if wait != nil {
		more["wait"] = wait
	}
	return gql("again", "mutation", "Again($id: ID!) { done: again(id: $id) { job } }", jsonMap{"id": "{id}"},
		merged(openChange("title"), jsonMap{"secrets": []string{"token"}}), more)
}

var jobWait = jsonMap{
	"read":   jsonMap{"body": jsonMap{"query": "query Job { done: job { id state token } }", "result": "done"}},
	"until":  jsonMap{"path": "id", "is": []any{"{answer.job}"}},
	"failed": jsonMap{"path": "state", "is": []any{"FAILED", "ENDED"}},
	"limit":  "20m",
}

func TestARunCallsTheServices(t *testing.T) {
	e := newCallEnv(t)
	e.catalog.serve(callCatalog(retried(jobWait)))
	e.publishedCode("mine", `flow: 1
title: mine

starts:
  - id: by-hand
    kind: hand
    next: queue

steps:
  - id: queue
    kind: action
    command: catalog queue
    with:
      search: abc
    next: again
  - id: again
    kind: action
    command: catalog again
    with:
      id: "job {queue.message}"
    until-done: true
    next: last
  - id: last
    kind: action
    command: catalog hold
    with:
      id: "{again.job}"
    next: told
  - id: told
    kind: tell
    title: done
    show:
      job: "{again.job}"
      whole: "{again}"
`)
	e.saying(func(w http.ResponseWriter, c tookCall) {
		body := `{"data":{"done":{"hold":true}}}`
		switch {
		case strings.Contains(c.body, "Queueable"):
			body = `{"data":{"done":{"queueable":{"titles":12345678901234567,"fingerprint":"f1"}}}}`
		case strings.Contains(c.body, "mutation Queue"):
			body = `{"data":{"done":{"message":"m"}}}`
		case strings.Contains(c.body, "mutation Again"):
			body = `{"data":{"done":{"job":"j7","token":"hidden"}}}`
		case strings.Contains(c.body, "query Job"):
			body = `{"data":{"done":{"id":"j7","state":"DONE","token":"hidden"}}}`
		}
		saidJSON(200, body)(w, c)
	})
	e.running()
	id := e.beginRun("own.mine")
	if got := e.ended(id); got != "done" {
		t.Fatal(got)
	}
	got := []string{}
	for _, c := range e.calls() {
		if c.claims.Run != id || c.claims.Sub != "own.mine" {
			t.Errorf("a pass for %+v", c.claims)
		}
		if c.key != "" && c.key != fmt.Sprintf("%s/%s/%d", id, c.claims.Step, c.claims.Call) {
			t.Errorf("the key %s", c.key)
		}
		var body struct{ Variables json.RawMessage }
		_ = json.Unmarshal([]byte(c.body), &body)
		got = append(got, fmt.Sprintf("%s %s %d key=%v %s", c.claims.Command, c.claims.Step, c.claims.Call, c.key != "", body.Variables))
	}
	want := []string{
		`catalog queue queue:1 1 key=false {"search":"abc"}`,
		`catalog queue queue:1 1 key=true {"fingerprint":"f1","search":"abc","titles":12345678901234567}`,
		`catalog again again:1 1 key=true {"id":"job m"}`,
		`catalog again again:1 1 key=false `,
		`catalog hold last:1 1 key=true {"id":"j7"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("called\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The log has the plan, the request before it was sent, and no secret.
	texts := map[string]string{}
	rows, err := e.st.Pool().Query(context.Background(), `SELECT l.kind || ' ' || x.part || ' ' || row_number() OVER (PARTITION BY l.kind, x.part ORDER BY l.number), x.body
		FROM automation_run_log l JOIN automation_run_texts x USING (run, number) WHERE run = $1`, id)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, body string
		if err := rows.Scan(&name, &body); err != nil {
			t.Fatal(err)
		}
		texts[name] = body
		if strings.Contains(body, "hidden") {
			t.Errorf("%s holds a secret: %s", name, body)
		}
	}
	if !strings.Contains(texts["call plan 1"], "12345678901234567") || !strings.Contains(texts["call request 1"], `"key":"`+id+`/queue:1/1"`) ||
		// How the answer is read stands with the request, and it was read so.
		!strings.Contains(texts["call request 2"], `"graphql":true,"result":"done","secrets":["token"]`) || texts["answer answer 2"] != `{"job":"j7"}` ||
		texts["followed answer 1"] != `{"id":"j7","state":"DONE"}` {
		t.Errorf("%v", texts)
	}
	// Nor has what it tells: the answer as the log has it is all there is.
	var told string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT shows FROM automation_notices WHERE run = $1`, id).Scan(&told); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(told, "hidden") {
		t.Errorf("the notice holds a secret: %s", told)
	}
	if told != `[{"name":"job","value":"j7"},{"name":"whole","value":{"job":"j7"}}]` {
		t.Errorf("told %s", told)
	}
}

// How a call ends, as the runner takes it.
func TestHowACallEndsForTheRunner(t *testing.T) {
	for _, c := range []struct {
		end        callEnd
		ours, sent runner.Outcome
	}{
		{callAnswered{Answer: json.RawMessage(`{"a":1}`)}, runner.Outcome{Kind: runner.Answered, Answer: `{"a":1}`}, runner.Outcome{Kind: runner.Answered, Answer: `{"a":1}`}},
		{callAnswered{TooLarge: true}, runner.Outcome{Kind: runner.TooLarge}, runner.Outcome{Kind: runner.TooLarge}},
		{callNoAnswer{}, runner.Outcome{Kind: runner.NoAnswer}, runner.Outcome{Kind: runner.NoAnswer}},
		{callUnread{"catalog"}, runner.Outcome{Kind: runner.Silent}, runner.Outcome{Kind: runner.Silent}},
		{callNotMade{context.DeadlineExceeded}, runner.Outcome{Kind: runner.Silent}, runner.Outcome{Kind: runner.Silent}},
		{callBlocked{"paused"}, runner.Outcome{Kind: runner.Held}, runner.Outcome{Kind: runner.Held}},
		{callBlocked{"stopped"}, runner.Outcome{Kind: runner.Held}, runner.Outcome{Kind: runner.Held}},
		{callBlocked{"command-changed"}, runner.Outcome{Kind: runner.Never, Reason: "command-changed"}, runner.Outcome{Kind: runner.Never, Reason: "command-changed"}},
		{callBlocked{"refused"}, runner.Outcome{Kind: runner.Never, Reason: "refused"}, runner.Outcome{Kind: runner.Never, Reason: "refused"}},
	} {
		if got := outcomeOf(automationRun{}, c.end, true); got != c.ours {
			t.Errorf("%#v before it is sent: %+v, want %+v", c.end, got, c.ours)
		}
		if got := outcomeOf(automationRun{}, c.end, false); got != c.sent {
			t.Errorf("%#v: %+v, want %+v", c.end, got, c.sent)
		}
	}
	for code, want := range map[string]runner.Came{"value-missing": runner.Never, "not-declared": runner.Never, "answer-too-large": runner.TooLarge,
		"selection-changed": runner.Refused, "not-now": runner.Refused, "refused": runner.Refused} {
		end := callRefused{Code: code, Said: "its sentence"}
		if got := outcomeOf(automationRun{}, end, true); got.Kind != want || got.Details != end.Said && want != runner.TooLarge {
			t.Errorf("%s before it is sent: %+v", code, got)
		}
		if got := outcomeOf(automationRun{}, end, false); got.Kind != runner.Refused || got.Code != code || got.Details != end.Said {
			t.Errorf("%s of the service: %+v", code, got)
		}
	}
}

// The wait of a command: what ends it, what it lasts, and none.
func TestTheWaitOfACommand(t *testing.T) {
	e := newCallEnv(t)
	c := runner.Calling{Command: "catalog again", Step: "again:1", Call: 1}
	serve := func(wait jsonMap) {
		t.Helper()
		e.catalog.serve(callCatalog(retried(wait)))
	}
	serve(jobWait)
	e.publishedCode("mine", "flow: 1\ntitle: mine\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: again\n\nsteps:\n"+
		"  - id: again\n    kind: action\n    command: catalog again\n    with:\n      id: x\n    until-done: true\n")
	c.Automation, c.Version, c.Run = "own.mine", 1, e.beginRun("own.mine")
	hold, _, ok, err := e.st.TakePlace(context.Background(), "me", nil)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	row, _, _, err := e.st.AutomationRun(context.Background(), c.Run)
	if err != nil {
		t.Fatal(err)
	}
	c.Hold, c.Approval = hold.Hold, row.Approval
	s, ctx := runnerServices{a: e.api}, context.Background()
	at := func(path string) (json.RawMessage, error) {
		if path == "job" {
			return json.RawMessage(`"j7"`), nil
		}
		return nil, nil
	}

	for _, x := range []struct {
		until, failed any
		read          string
		kind          runner.Came
		more          bool
	}{
		{jobWait["until"], jobWait["failed"], `{"id":"j7","state":"DONE"}`, runner.Answered, false},
		{jobWait["until"], jobWait["failed"], `{"id":"j7","state":"FAILED"}`, runner.Refused, false},
		// Another's end is not this one's, and its failure neither.
		{jobWait["until"], jobWait["failed"], `{"id":"j6","state":"FAILED"}`, runner.Answered, true},
		// A read that says nothing yet ends nothing.
		{jobWait["until"], jobWait["failed"], `null`, runner.Answered, true},
		{jobWait["until"], jsonMap{"with": "id"}, `{"id":"j7","state":"FAILED"}`, runner.Answered, false},
		{jsonMap{"path": "left", "is": 0}, nil, `{"left":3}`, runner.Answered, true},
		{jsonMap{"path": "left", "is": 0}, nil, `{"left":0}`, runner.Answered, false},
		{jsonMap{"path": "left", "set": false}, nil, `{"left":[]}`, runner.Answered, false},
		{jsonMap{"path": "id", "not": []any{"{answer.job}"}}, nil, `{"id":"j7"}`, runner.Answered, true},
		{nil, nil, `{}`, runner.Answered, false},
	} {
		wait := jsonMap{"read": jobWait["read"]}
		if x.until != nil {
			wait["until"] = x.until
		}
		if x.failed != nil {
			wait["failed"] = x.failed
		}
		serve(wait)
		e.saying(saidJSON(200, `{"data":{"done":`+x.read+`}}`))
		o, more := s.Look(ctx, c, `{"id":"x"}`, at)
		if o.Kind != x.kind || more != x.more || o.Answer != x.read {
			t.Errorf("%v of %s: %+v, more %v", wait, x.read, o, more)
		}
	}
	e.saying(saidJSON(503, `{}`))
	if o, _ := s.Look(ctx, c, `{"id":"x"}`, at); o.Kind != runner.NoAnswer {
		t.Errorf("no answer: %+v", o)
	}
	e.saying(saidJSON(403, `{"code":"gone"}`))
	if o, more := s.Look(ctx, c, `{"id":"x"}`, at); o.Kind != runner.Refused || o.Code != "gone" || more {
		t.Errorf("a read that is refused: %+v", o)
	}
	for limit, want := range map[any]time.Duration{nil: time.Hour, "20m": 20 * time.Minute, "3h": time.Hour, 90: 90 * time.Second, "x": time.Hour} {
		wait := merged(jobWait, jsonMap{"limit": limit})
		serve(wait)
		if got, o, ok := s.Limit(ctx, c); !ok || got != want {
			t.Errorf("limit %v: %s %+v", limit, got, o)
		}
	}
	serve(nil)
	if _, o, ok := s.Limit(ctx, c); ok || o.Kind != runner.Never || o.Reason != "not-declared" {
		t.Errorf("without a wait: %+v", o)
	}

	// Another holds the run: nothing is signed, whatever it is for.
	serve(jobWait)
	before := len(e.calls())
	c.Hold--
	if o, _ := s.Look(ctx, c, `{"id":"x"}`, at); o.Kind != runner.Held {
		t.Errorf("a read under an older hold: %+v", o)
	}
	if _, o, ok := s.Prepare(ctx, c, `{"id":"x"}`); ok || o.Kind != runner.Held {
		t.Errorf("a plan under an older hold: %+v", o)
	}
	c.Hold++
	p, o, ok := s.Prepare(ctx, c, `{"id":"x"}`)
	if !ok {
		t.Fatalf("%+v", o)
	}
	c.Hold--
	if o := s.Send(ctx, c, p.Request); o.Kind != runner.Held {
		t.Errorf("a call under an older hold: %+v", o)
	}
	c.Hold++
	// Nor under another approval than the one the run began with.
	c.Approval++
	if o := s.Send(ctx, c, p.Request); o.Kind != runner.Held {
		t.Errorf("a call under another approval: %+v", o)
	}
	c.Approval--
	// The addons can't be listed: nothing is sent, and it is asked again.
	reg := e.unlisted()
	reg.addons.Store(true)
	if _, o, ok := s.Prepare(ctx, c, `{"id":"x"}`); ok || o.Kind != runner.Silent {
		t.Errorf("a plan while the addons are unlisted: %+v", o)
	}
	if o := s.Send(ctx, c, p.Request); o.Kind != runner.Silent {
		t.Errorf("a call while the addons are unlisted: %+v", o)
	}
	if o, more := s.Look(ctx, c, `{"id":"x"}`, at); o.Kind != runner.Silent || more {
		t.Errorf("a read while the addons are unlisted: %+v", o)
	}
	if n := len(e.calls()); n != before {
		t.Errorf("%d calls that may not be", n-before)
	}
}

// Switched off, portal-api ends what goes on with one statement, and again what
// another began after it, also where the database didn't take it once.
func TestTheRunnerIsOff(t *testing.T) {
	e := newCallEnv(t)
	e.approved("catalog hold")
	id := e.beginRun("own.mine")
	e.api.cfg.AutomationsEnabled = false
	used := e.st.Pool().Stat().AcquireCount()
	stop := e.running()
	time.Sleep(100 * time.Millisecond)
	stop()
	// Once to look for a restore, once to end them, once to end the tests.
	if n := e.st.Pool().Stat().AcquireCount() - used; n != 3 {
		t.Errorf("the database was used %d times", n)
	}
	if got := e.ended(id); got != "stopped switched-off" {
		t.Error(got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	table := func(from, to string) {
		t.Helper()
		if _, err := e.st.Pool().Exec(context.Background(), `ALTER TABLE `+from+` RENAME TO `+to); err != nil {
			t.Fatal(err)
		}
	}
	id = e.beginRun("own.mine")
	table("automation_runs", "gone")
	go func() {
		defer close(done)
		// The first time fails; only what failed is made again this soon.
		e.api.endRuns(ctx, 50*time.Millisecond, 5*time.Millisecond)
	}()
	time.Sleep(20 * time.Millisecond)
	table("gone", "automation_runs")
	for range 2 {
		if got := e.ended(id); got != "stopped switched-off" {
			t.Error(got)
		}
		id = e.beginRun("own.mine")
	}
	cancel()
	<-done

	// The runs are ended as often as the two say, and that is once a minute.
	if endEvery != time.Minute || endAgain != 5*time.Second {
		t.Errorf("ended every %s, and again after %s", endEvery, endAgain)
	}
	defer func(every, again time.Duration) { endEvery, endAgain = every, again }(endEvery, endAgain)
	endEvery, endAgain = 50*time.Millisecond, 5*time.Millisecond
	stop = e.running()
	defer stop()
	for range 2 {
		if got := e.ended(id); got != "stopped switched-off" {
			t.Error(got)
		}
		id = e.beginRun("own.mine")
	}
	stop()
	id = e.beginRun("own.mine")
	table("automation_runs", "gone")
	endEvery = time.Hour
	stop = e.running()
	defer stop()
	time.Sleep(20 * time.Millisecond)
	table("gone", "automation_runs")
	if got := e.ended(id); got != "stopped switched-off" {
		t.Error(got)
	}
	stop()
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls", n)
	}
}
