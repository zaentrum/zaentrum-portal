package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
)

// A step that is a script (R.C35) at the services, its code before it is
// published, and a try of it.

// The test's own program is the script's process, as portal-api's is.
func TestMain(m *testing.M) {
	if script.Started(os.Args) {
		script.Main()
	}
	os.Exit(m.Run())
}

// scripted gives the environment's portal-api what runs scripts for real.
func (e *autoEnv) scripted() {
	e.t.Helper()
	h := script.New()
	if said := h.Look(context.Background()); said != "scripts: ready" {
		if runtime.GOOS == "linux" {
			e.t.Fatal(said)
		}
		e.t.Skip(said)
	}
	e.api.UseScripts(h)
}

// saidScripts answers every start of a script with what it is told to.
type saidScripts struct {
	mu   sync.Mutex
	says func(ctx context.Context, job script.Job) (script.Result, error)
	jobs []script.Job
	of   []string // the runs they were of, in RunMade
}

func (s *saidScripts) Run(ctx context.Context, job script.Job) (script.Result, error) {
	s.mu.Lock()
	s.jobs = append(s.jobs, job)
	says := s.says
	s.mu.Unlock()
	return says(ctx, job)
}

// started are the jobs so far.
func (s *saidScripts) started() []script.Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.jobs)
}

// to has it say something else from now on.
func (s *saidScripts) to(says func(ctx context.Context, job script.Job) (script.Result, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.says, s.jobs = says, nil
}

func (s *saidScripts) RunMade(ctx context.Context, run string, made func() (script.Job, error)) (script.Result, error) {
	s.mu.Lock()
	s.of = append(s.of, run)
	s.mu.Unlock()
	job, err := made()
	if err != nil {
		return script.Result{}, err
	}
	return s.Run(ctx, job)
}

const (
	finding = "kind: action\ncommand: catalog find\nwith:\n  search: \"new\"\n"
	// queues asks the plan of catalog queue, calls it by that, and says of both.
	queues = `def run(input):
  found = input["s0"]["total"]
  seen = plan("catalog queue", {"search": "new"})["queueable"]
  said = call("catalog queue", {"search": "new"})
  return {"found": found, "titles": seen["titles"], "said": said["message"]}
`
)

// scriptOf is a step that is a script with that code, which may ask for calls.
func scriptOf(code string, calls ...string) string {
	return "kind: script\ncalls: [" + strings.Join(calls, ", ") + "]\ncode: |\n  " + strings.ReplaceAll(strings.TrimRight(code, "\n"), "\n", "\n  ") + "\n"
}

// queueing has the catalog find three titles, plan them and queue them.
func (e *callEnv) queueing() {
	e.saying(func(w http.ResponseWriter, c tookCall) {
		w.Header().Set("Content-Type", "application/json")
		body := `{"data":{"done":{"total":3}}}`
		switch {
		case strings.Contains(c.body, "Queueable"):
			body = `{"data":{"done":{"queueable":{"titles":3,"fingerprint":"f1"}}}}`
		case strings.Contains(c.body, "Queue("):
			body = `{"data":{"done":{"message":"queued 3"}}}`
		}
		_, _ = w.Write([]byte(body))
	})
}

// The whole way: a script is given what the step before it answered, asks for a
// plan and a call, each made once and as an action's, and its answer is the
// step's. A try of it comes to the same, and calls nothing.
func TestRC35AScriptPlansAndCalls(t *testing.T) {
	e := newCallEnv(t)
	e.scripted()
	e.queueing()
	e.publishedCode("mine", handFlow("mine", finding, scriptOf(queues, "catalog queue"),
		"kind: action\ncommand: catalog hold\nwith:\n  id: \"{s1.said}\"\n"))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s: %v", got, e.must(200, "GET", "/automation-runs/"+id, nil)["steps"])
	}
	calls := e.calls()
	if len(calls) != 4 {
		t.Fatalf("%d calls: %+v", len(calls), calls)
	}
	planned, queued := calls[1], calls[2]
	if planned.key != "" || planned.claims.Command != "catalog queue" || planned.claims.Step != "s1:1" || planned.claims.Call != 1 {
		t.Errorf("the plan was asked as %+v", planned)
	}
	if queued.key != id+"/s1:1/1" || queued.claims.Call != 1 || !strings.HasSuffix(queued.body, `"variables":{"fingerprint":"f1","search":"new","titles":3}}`) {
		t.Errorf("the call was made as %+v", queued)
	}
	if !strings.Contains(calls[3].body, `"id":"queued 3"`) {
		t.Errorf("the step after it sent %s", calls[3].body)
	}
	page := e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks", nil)
	marksHold(t, "the run", page)
	got := []string{}
	for _, x := range page["steps"].([]any) {
		if row := x.(jsonMap); row["step"] == "s1" {
			line, _ := row["answerLine"].(string)
			asked, _ := row["asked"].(bool)
			got = append(got, strings.Join([]string{row["kind"].(string), row["state"].(string), map[bool]string{true: "asked", false: "own"}[asked], line}, " "))
		}
	}
	slices.Sort(got)
	if want := []string{`action done asked {"message":"queued 3"}`, `plan done asked {"queueable":{"titles":3,"fingerprint":"f1"}}`,
		`script done own {"found":3,"titles":3,"said":"queued 3"}`}; !reflect.DeepEqual(got, want) {
		t.Errorf("the step's rows\n%q\nwant\n%q", got, want)
	}

	// The same once more, by its path and by its id.
	try := func(step, text string) jsonMap {
		t.Helper()
		body := jsonMap{"run": id, "step": step}
		if text != "" {
			body["text"] = text
		}
		return e.must(200, "POST", "/automations/own.mine/try", body)
	}
	for _, step := range []string{"s1:1", "s1"} {
		out := try(step, "")
		now := out["now"].(jsonMap)
		if out["result"] != "same" || out["step"] != "s1:1" || out["run"] != id || now["steps"].(float64) < 1 ||
			!reflect.DeepEqual(now["answer"], out["past"].(jsonMap)["answer"]) || now["answer"].(jsonMap)["titles"] != 3.0 {
			t.Errorf("%s: tried %v", step, out)
		}
	}
	// Another text asks in its own order, and may leave one out.
	if out := try("s1", "def run(input):\n  return {\"said\": call(\"catalog queue\", {\"search\": \"new\"})[\"message\"]}\n"); out["result"] != "different" ||
		!reflect.DeepEqual(out["now"].(jsonMap)["answer"], jsonMap{"said": "queued 3"}) {
		t.Errorf("another text: %v", out)
	}
	// What the run has no answer to ends the try, and is not called.
	out := try("s1", "def run(input):\n  return call(\"catalog queue\", {\"search\": \"old\"})\n")
	if ask := out["now"].(jsonMap)["ask"]; out["result"] != nil || !reflect.DeepEqual(ask, jsonMap{"kind": "call", "command": "catalog queue", "with": jsonMap{"search": "old"}}) {
		t.Errorf("a new ask: %v", out)
	}
	if out := try("s1", "def run(input):\n  return {\"x\": 1 // 0}\n"); out["result"] != "different" || out["now"].(jsonMap)["reason"] != "script-error" ||
		out["now"].(jsonMap)["line"] != 2.0 {
		t.Errorf("one that fails: %v", out)
	}
	if n := len(e.calls()); n != 4 {
		t.Errorf("%d calls after the tries", n)
	}
}

// A script that fails says where, on its row and in a try.
func TestRC35AScriptThatFailsSaysWhere(t *testing.T) {
	e := newCallEnv(t)
	e.scripted()
	e.publishedCode("mine", handFlow("mine", scriptOf("def run(input):\n  if input[\"start\"] == None:\n    return {}\n  return {\"x\": input[\"gone\"]}\n")))
	e.queueing()
	e.publishedCode("asks", handFlow("asks", scriptOf("def run(input):\n  plan(\"catalog queue\", {\"search\": \"new\"})\n  return {\"x\": input[\"gone\"]}\n", "catalog queue"),
		scriptOf("def run(input):\n  return {}\n")))
	e.publishedCode("calls", handFlow("calls", scriptOf("def run(input):\n  call(\"catalog find\", {\"search\": \"new\"})\n  return {\"x\": input[\"gone\"]}\n", "catalog find")))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "failed script-error" {
		t.Fatalf("ended %s", got)
	}
	row := e.must(200, "GET", "/automation-runs/"+id, nil)["steps"].([]any)[0].(jsonMap)
	if row["kind"] != "script" || row["reason"] != "script-error" || row["line"] != 4.0 || !strings.Contains(row["details"].(string), "gone") {
		t.Errorf("its row: %v", row)
	}
	if out := e.must(200, "POST", "/automations/own.mine/try", jsonMap{"run": id, "step": "s0"}); out["result"] != "same" ||
		!reflect.DeepEqual(out["past"], jsonMap{"reason": "script-error", "details": row["details"], "line": 4.0}) {
		t.Errorf("tried %v", out)
	}
	// What it asked for before came: the step's mark is its own row's all the same.
	for _, name := range []string{"own.asks", "own.calls"} {
		id := e.pressed(name, nil)
		if got := e.ended(id); got != "failed script-error" {
			t.Fatalf("%s ended %s", name, got)
		}
		page := e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks", nil)
		marksHold(t, name, page)
		if mark := page["marks"].([]any)[0].(jsonMap); mark["state"] != "failed" || mark["reason"] != "script-error" {
			t.Errorf("%s: its mark is %v", name, mark)
		}
	}
}

// A stop, a withdrawal and a pause end the process of a script that runs: nothing
// of it is written, and after a pause it begins again.
func TestRC35WhatEndsAScriptThatRuns(t *testing.T) {
	e := newCallEnv(t)
	started, over := make(chan struct{}, 9), make(chan struct{}, 9)
	holds := func(ctx context.Context, job script.Job) (script.Result, error) {
		if job.Check {
			return script.Result{}, nil
		}
		started <- struct{}{}
		<-ctx.Done()
		over <- struct{}{}
		return script.Result{}, ctx.Err()
	}
	host := &saidScripts{says: holds}
	e.api.UseScripts(host)
	for _, key := range []string{"stop", "withdraw", "pause"} {
		e.publishedCode(key, handFlow(key, scriptOf("def run(input):\n  return {}\n")))
	}
	e.running()
	nothing := func(id string) {
		t.Helper()
		<-over
		if n := e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind IN ('gave', 'wants', 'exit')`, id); n != 0 {
			t.Errorf("%d entries of a script that was ended", n)
		}
	}
	stopped := e.pressed("own.stop", nil)
	<-started
	e.must(200, "POST", "/automation-runs/"+stopped+"/stop", nil)
	if got := e.ended(stopped); got != "stopped by-admin" {
		t.Errorf("a stop: %s", got)
	}
	nothing(stopped)

	withdrawn := e.pressed("own.withdraw", nil)
	<-started
	e.must(200, "POST", "/automations/own.withdraw/withdraw", nil)
	if got := e.ended(withdrawn); got != "stopped withdrawn" {
		t.Errorf("a withdrawal: %s", got)
	}
	nothing(withdrawn)

	paused := e.pressed("own.pause", nil)
	<-started
	e.must(200, "POST", "/automations/own.pause/pause", nil)
	nothing(paused)
	host.to(func(context.Context, script.Job) (script.Result, error) {
		return script.Result{Answer: json.RawMessage(`{"n":1}`)}, nil
	})
	eventually(t, "it is paused", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND state = 'paused'`, paused) == 1
	})
	e.must(200, "POST", "/automations/own.pause/resume", nil)
	if got := e.ended(paused); got != "done" {
		t.Errorf("after a pause: %s", got)
	}
	if n := e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'gave'`, paused); n != 1 || len(host.started()) != 1 {
		t.Errorf("after a pause %d answers of %d starts", n, len(host.started()))
	}
}

// ─── a script's plan and its call ────────────────────────────────────────────

// A command that declares a plan is called by the one the script was given: none
// is read again, and without one nothing is sent.
func TestRC35ACallGoesByThePlanTheScriptSaw(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog queue", "catalog hold", "catalog find", "catalog rotate")
	call := runner.Calling{Automation: run.Automation, Version: run.Version, Approval: run.Approval, Run: run.Run, Step: run.Step, Call: 1,
		Command: "catalog queue", Script: true}
	services := runnerServices{a: e.api}
	// The run is not held here: portal-api's own check is asked.
	ctx, may := context.Background(), e.api.automationMayCall
	prepare := func(command, seen string) (*preparedCall, callEnd) {
		t.Helper()
		inputs := map[string]any{}
		if command == "catalog hold" {
			inputs["id"] = "t1"
		}
		return e.api.prepareSeen(ctx, run, command, inputs, seen, false, may)
	}

	prepared, end := prepare("catalog queue", `{"queueable":{"titles":2,"fingerprint":"f7"}}`)
	if end != nil || prepared.Plan != nil || !strings.HasSuffix(prepared.Request.Body, `"variables":{"fingerprint":"f7","titles":2}}`) || prepared.Request.Key != run.key() {
		t.Errorf("by its plan: %+v, %#v", prepared, end)
	}
	for name, c := range map[string]struct {
		command, seen string
		want          callEnd
	}{
		"without its plan":              {"catalog queue", "", callRefused{Code: "refused", Said: "plan: not asked"}},
		"a plan that stops":             {"catalog queue", `{"queueable":{"titles":0,"fingerprint":"f7"}}`, callRefused{Code: "refused"}},
		"a plan without a value":        {"catalog queue", `{"queueable":{"titles":2}}`, callRefused{Code: "value-missing"}},
		"a plan that is no map":         {"catalog queue", `[2]`, callRefused{Code: "refused"}},
		"a plan of nothing":             {"catalog queue", `null`, callRefused{Code: "refused"}},
		"a command that is not its own": {"catalog unhold", "", callBlocked{"refused"}},
	} {
		if _, end := prepare(c.command, c.seen); end != c.want {
			t.Errorf("%s: %#v, want %#v", name, end, c.want)
		}
	}
	// One that declares no plan needs none.
	if prepared, end := prepare("catalog hold", ""); end != nil || prepared.Request.Key == "" {
		t.Errorf("a command without a plan: %+v, %#v", prepared, end)
	}
	if n := len(e.calls()); n != 0 {
		t.Fatalf("%d calls to prepare", n)
	}

	// The plan alone: read once, without its secrets.
	e.saying(saidJSON(200, `{"data":{"done":{"token":"t0k3n","count":2}}}`))
	plan, end := e.api.planAlone(ctx, run, "catalog rotate", nil, may)
	if end != nil || string(plan) != `{"count":2}` {
		t.Errorf("a plan with a secret: %s, %#v", plan, end)
	}
	if _, end := e.api.planAlone(ctx, run, "catalog hold", map[string]any{"id": "t1"}, may); end != (callRefused{Code: "not-declared", Said: "plan: not declared"}) {
		t.Errorf("the plan of a command without one: %#v", end)
	}
	if _, end := e.api.planAlone(ctx, run, "catalog unhold", map[string]any{"id": "t1"}, may); end != (callBlocked{"refused"}) {
		t.Errorf("the plan of another's command: %#v", end)
	}
	if n := len(e.calls()); n != 1 {
		t.Errorf("%d calls", n)
	}
	// One that gives nothing to go by is given to no script.
	for _, nothing := range []string{`null`, `[2]`} {
		e.saying(saidJSON(200, `{"data":{"done":`+nothing+`}}`))
		if plan, end := e.api.planAlone(ctx, run, "catalog queue", nil, may); plan != nil && end == nil || end != (callRefused{Code: "refused"}) {
			t.Errorf("a plan that is %s: %s, %#v", nothing, plan, end)
		}
	}
	// As the runner asks: a run that nobody holds is not called for.
	if o := services.Plan(ctx, call, `{}`); o.Kind != runner.Held {
		t.Errorf("the plan of a run that is over: %+v", o)
	}
	if _, o, ok := services.Prepare(ctx, call, `{}`); ok || o.Kind != runner.Held {
		t.Errorf("the call of a run that is over: %+v", o)
	}
}

// A plan that would stop the call by a secret says so in no script, so the call
// is not made.
func TestRC35ACallIsNotMadeWhereASecretWouldStopIt(t *testing.T) {
	e := newCallEnv(t)
	e.catalog.serve(callCatalog(gql("renew", "mutation", "Renew { done: renew { message } }", jsonMap{},
		merged(openChange(), jsonMap{"secrets": []string{"token"}}), jsonMap{"confirm": jsonMap{
			"plan": jsonMap{"body": jsonMap{"query": "query Token { done: renewal { token count } }", "result": "done"}},
			"stop": jsonMap{"path": "token.used", "is": true}}})))
	invalidateDiscovery()
	run := e.approved("catalog renew")
	_, end := e.api.prepareSeen(context.Background(), run, "catalog renew", nil, `{"count":1}`, false, e.api.automationMayCall)
	if end != (callRefused{Code: "refused", Said: "plan: secret"}) {
		t.Errorf("ended %#v", end)
	}
}

// ─── the code before it is published ─────────────────────────────────────────

// A code its language can't read is a problem at its line, of the draft and of
// the question, and is not published; one that can be read is.
func TestRC35ACodeThatCantBeReadIsAProblem(t *testing.T) {
	e := newCallEnv(t)
	e.scripted()
	bad := "def run(input):\n  x = 1\n  return {\"x\": x\n\ndef f(:\n"
	code := handFlow("mine", held, scriptOf(bad))
	e.draft("mine", code)
	problem := func(of jsonMap) jsonMap {
		t.Helper()
		all := of["problems"].([]any)
		if len(all) != 1 {
			t.Fatalf("problems %v", all)
		}
		return all[0].(jsonMap)
	}
	p := problem(e.must(200, "GET", "/automations/own.mine/draft", nil))
	at, _ := p["at"].(float64)
	line := 1 + strings.Count(code[:strings.Index(code, "code: |")], "\n")
	if p["code"] != "code" || p["path"] != "steps/s1/code" || p["step"] != "s1" || at < 3 || p["line"] != float64(line)+at || p["details"] == "" {
		t.Errorf("the draft's problem: %v, the code stands at %d", p, line)
	}
	q := e.asked("own.mine", 0)
	if !reflect.DeepEqual(problem(q), p) {
		t.Errorf("the question's: %v", problem(q))
	}
	values := e.refused(422, "problems", "POST", "/automations/own.mine/publish", yes(q))
	if !reflect.DeepEqual(values["problems"], []any{p}) {
		t.Errorf("published against %v", values)
	}
	// Written as one text it has no line of its own. The step names no calls here.
	quoted, _ := json.Marshal(bad)
	e.save("own.mine", handFlow("mine", held, "kind: script\ncode: "+string(quoted)+"\n"))
	if p := problem(e.must(200, "GET", "/automations/own.mine/draft", nil)); p["line"] != float64(line-1) || p["at"] != at {
		t.Errorf("in quotes: %v", p)
	}
	e.save("own.mine", handFlow("mine", held, scriptOf("def run(input):\n  return {}\n")))
	e.publish("own.mine")
	e.is("own.mine", "on", 1, 0)
}

// While it is not known whether a code can be read nothing is said of it, and it
// is not published; where no script runs here, that is none of the code's.
func TestRC35ACodeNobodyRead(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{says: func(context.Context, script.Job) (script.Result, error) {
		return script.Result{}, context.DeadlineExceeded
	}}
	e.api.UseScripts(host)
	e.draft("mine", handFlow("mine", scriptOf("def run(input):\n  return {}\n"), scriptOf("def run(input):\n  return {\"x\": 1}\n")))
	if p := e.must(200, "GET", "/automations/own.mine/draft", nil)["problems"].([]any); len(p) != 0 {
		t.Errorf("problems %v", p)
	}
	q := e.asked("own.mine", 0)
	e.refused(503, "unavailable", "POST", "/automations/own.mine/publish", yes(q))

	host.to(func(context.Context, script.Job) (script.Result, error) {
		return script.Result{Reason: script.ScriptError, Details: "lock: seccomp", Broken: true}, nil
	})
	if p := e.must(200, "GET", "/automations/own.mine/draft", nil)["problems"].([]any); len(p) != 0 {
		t.Errorf("its reading broke, and problems %v", p)
	}
	e.refused(503, "unavailable", "POST", "/automations/own.mine/publish", yes(q))

	// What was read is remembered, by the code alone; what a limit ended is not.
	host.to(func(_ context.Context, job script.Job) (script.Result, error) {
		if !job.Check || job.Input != nil || job.Calls != nil {
			t.Errorf("read with %+v", job)
		}
		if strings.Contains(job.Code, "x") {
			return script.Result{Reason: script.OverLimit, Details: "memory or depth"}, nil
		}
		return script.Result{}, nil
	})
	for range 3 {
		all := e.must(200, "GET", "/automations/own.mine/draft", nil)["problems"].([]any)
		if len(all) != 1 || all[0].(jsonMap)["details"] != "memory or depth" || all[0].(jsonMap)["at"] != nil {
			t.Fatalf("problems %v", all)
		}
	}
	if n := len(host.started()); n != 4 {
		t.Errorf("%d codes read", n)
	}

	// Where no script runs on this system at all, none is ever read.
	e.draft("other", handFlow("other", scriptOf("def run(:\n")))
	host.to(noneRuns)
	if p := e.must(200, "GET", "/automations/own.other/draft", nil)["problems"].([]any); len(p) != 0 {
		t.Errorf("no script runs, and problems %v", p)
	}
	e.publish("own.other")
	e.is("own.other", "on", 1, 0)
}

// noneRuns is what a system says on which no script runs.
func noneRuns(context.Context, script.Job) (script.Result, error) {
	return script.Result{Reason: script.ScriptError, Details: "lock: none on sample", Broken: true, None: true}, nil
}

// cantBeRead says of a code with "(:" that it can't be read, and of any other that
// it can.
func cantBeRead(_ context.Context, job script.Job) (script.Result, error) {
	if job.Check && strings.Contains(job.Code, "(:") {
		return script.Result{Reason: script.ScriptError, Details: "got ':'", Line: 1}, nil
	}
	return script.Result{}, nil
}

// A code that was changed after it was read is not published as if it had been.
func TestRC35ACodeChangedSinceItWasRead(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{says: cantBeRead}
	e.api.UseScripts(host)
	sound, bad := handFlow("mine", scriptOf("def run(input):\n  return {}\n")), handFlow("mine", scriptOf("def run(:\n"))
	is := func(code string) {
		if _, err := e.st.Pool().Exec(context.Background(), `UPDATE automations SET draft = $1 WHERE name = 'own.mine'`, code); err != nil {
			t.Error(err)
		}
	}
	e.draft("mine", bad)
	q := e.asked("own.mine", 0)
	is(sound)
	host.to(func(ctx context.Context, job script.Job) (script.Result, error) {
		is(bad)
		return cantBeRead(ctx, job)
	})
	e.refused(503, "unavailable", "POST", "/automations/own.mine/publish", yes(q))
	if n := e.versions("own.mine"); n != 0 || len(host.started()) != 1 {
		t.Errorf("%d versions after %d readings", n, len(host.started()))
	}
}

// A version is approved with its own code read, which the question shows: what
// was loaded where no script runs was read by nobody.
func TestRC35AVersionsCodeIsReadBeforeItsApproval(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{says: noneRuns}
	e.shipped = fstest.MapFS{"sweep.yaml": shippedFile(handFlow("sweep", scriptOf("def run(:\n")))}
	e.start()
	e.api.UseScripts(host)
	e.api.loadNow(context.Background())
	host.to(cantBeRead)
	q := e.asked("zaentrum.sweep", 1)
	if all := q["problems"].([]any); len(all) != 1 || all[0].(jsonMap)["details"] != "got ':'" {
		t.Errorf("the question of version 1: %v", all)
	}
	e.refused(422, "problems", "POST", "/automations/zaentrum.sweep/approve", yes(q))
	host.to(func(context.Context, script.Job) (script.Result, error) {
		return script.Result{}, context.DeadlineExceeded
	})
	e.api.codesRead.came = nil
	e.refused(503, "unavailable", "POST", "/automations/zaentrum.sweep/approve", yes(q))
	host.to(noneRuns)
	e.approve("zaentrum.sweep", 1)
	e.is("zaentrum.sweep", "on", 1, 0)
}

// The reading of a code is waited for so long, and no longer.
func TestRC35HowLongAReadingAndATryAreWaitedFor(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{says: func(_ context.Context, job script.Job) (script.Result, error) {
		if job.Check {
			return script.Result{}, nil
		}
		return script.Result{Answer: json.RawMessage(`{}`)}, nil
	}}
	e.api.UseScripts(host)
	e.publishedCode("mine", handFlow("mine", scriptOf("def run(input):\n  return {}\n")))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s", got)
	}
	short(t, &mostReading, 50*time.Millisecond)
	short(t, &mostTrying, 50*time.Millisecond)
	cut := make(chan bool, 9)
	host.to(func(ctx context.Context, _ script.Job) (script.Result, error) {
		select {
		case <-ctx.Done():
			cut <- true
		case <-time.After(5 * time.Second):
			cut <- false
		}
		return script.Result{}, context.DeadlineExceeded
	})
	e.draft("other", handFlow("other", scriptOf("def run(input):\n  return {\"x\": 1}\n")))
	if !<-cut {
		t.Error("a reading is waited for")
	}
	e.refused(503, "unavailable", "POST", "/automations/own.mine/try", jsonMap{"run": id, "step": "s0"})
	if !<-cut {
		t.Error("a try is waited for")
	}
}

// A version that ships with a code nobody can read is left out for it.
func TestRC35AShippedCodeIsReadToo(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{says: func(context.Context, script.Job) (script.Result, error) {
		return script.Result{Reason: script.ScriptError, Details: "got newline", Line: 1}, nil
	}}
	e.shipped = fstest.MapFS{"sweep.yaml": shippedFile(handFlow("sweep", scriptOf("def run(input)\n")))}
	e.start()
	e.api.UseScripts(host)
	e.api.loadNow(context.Background())
	var why struct {
		Code     string
		Problems []flow.Found
	}
	if err := json.Unmarshal([]byte(e.leftOut("zaentrum.sweep")), &why); err != nil {
		t.Fatal(err)
	}
	if why.Code != "problems" || len(why.Problems) != 1 || why.Problems[0].Code != "code" || why.Problems[0].Details != "got newline" || why.Problems[0].At != 1 {
		t.Errorf("left out for %+v", why)
	}
	// It is read again whenever it is loaded again.
	e.api.loadNow(context.Background())
	if n := e.versions("zaentrum.sweep"); n != 0 || e.leftOut("zaentrum.sweep") == "" {
		t.Errorf("loaded again: %d versions", n)
	}
	// An addon's too.
	e.install(e.code("one", handFlow("one", scriptOf("def run(input)\n"))))
	e.api.loadNow(context.Background())
	if left := e.leftOut("example.one"); e.versions("example.one") != 0 || !strings.Contains(left, `"details":"got newline"`) {
		t.Errorf("an addon's: %d versions, left out for %s", e.versions("example.one"), left)
	}
}

// One that ships and whose code was not read is left out for that, and tried
// again; the version before it goes on.
func TestRC35AShippedCodeNobodyRead(t *testing.T) {
	const sound, nobodyRead = "def run(input):\n  return {}\n", `{"code":"unread"}`
	unread := map[string]func(context.Context, script.Job) (script.Result, error){
		"not in time": func(context.Context, script.Job) (script.Result, error) {
			return script.Result{}, context.DeadlineExceeded
		},
		"broken": func(context.Context, script.Job) (script.Result, error) {
			return script.Result{Reason: script.ScriptError, Details: "process: not started", Broken: true}, nil
		},
	}
	for name, says := range unread {
		for _, bad := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, bad %t", name, bad), func(t *testing.T) {
				e := newCallEnv(t)
				e.asleep = true
				code := map[bool]string{false: sound, true: "def run(:\n"}[bad]
				old, next := flowOf("sweeping", "example sweep"), handFlow("sweep", scriptOf(code))
				e.shipped = fstest.MapFS{"sweep.yaml": shippedFile(next)}
				e.start()
				host := &saidScripts{says: says}
				e.api.UseScripts(host)
				e.install(e.code("sweep", old))
				loads := func(what, left, addonsLeft string, platform, addon, read int) {
					t.Helper()
					invalidateDiscovery()
					before := len(host.started())
					e.api.loadNow(context.Background())
					if p, a := e.versions("zaentrum.sweep"), e.versions("example.sweep"); p != platform || a != addon {
						t.Errorf("%s: %d versions of the platform's and %d of the addon's", what, p, a)
					}
					for name, want := range map[string]string{"zaentrum.sweep": left, "example.sweep": addonsLeft} {
						if is := e.leftOut(name); (is == "") != (want == "") || !strings.HasPrefix(is, want) {
							t.Errorf("%s: %s is left out for %q, want %q", what, name, is, want)
						}
					}
					if n := len(host.started()) - before; n != read {
						t.Errorf("%s: %d readings, want %d", what, n, read)
					}
				}
				loads("at first", nobodyRead, "", 0, 1, 1)
				e.extend(e.code("sweep", next))
				loads("the addon's next version", nobodyRead, nobodyRead, 0, 1, 2)
				// The addon's waits for its time, the platform's is read at each.
				loads("before it is due", nobodyRead, nobodyRead, 0, 1, 1)
				host.to(cantBeRead)
				e.later(time.Minute)
				if bad {
					loads("read, and bad", `{"code":"problems"`, `{"code":"problems"`, 0, 1, 1)
					return
				}
				loads("read", "", "", 1, 2, 1)
				loads("after that", "", "", 1, 2, 0)
				if due, ok := e.api.loads.due(); ok {
					t.Errorf("tried again at %s", due)
				}
			})
		}
	}
	// Nobody has to ask for the next try.
	t.Run("by itself", func(t *testing.T) {
		e := newCallEnv(t)
		short(t, &discoveryTTL, 50*time.Millisecond)
		short(t, &automationAgain, []time.Duration{200 * time.Millisecond})
		e.shipped = fstest.MapFS{"sweep.yaml": shippedFile(handFlow("sweep", scriptOf(sound)))}
		e.start()
		host := &saidScripts{says: unread["not in time"]}
		e.api.UseScripts(host)
		e.install(e.code("one", handFlow("one", scriptOf(sound))))
		e.asleep, e.api.now = true, time.Now
		e.autoEnv.running()
		await(t, "both are left out", func() bool { return e.keptAsLeftOut("zaentrum.sweep") && e.keptAsLeftOut("example.one") })
		host.to(cantBeRead)
		await(t, "both are loaded", func() bool { return e.versions("zaentrum.sweep") == 1 && e.versions("example.one") == 1 })
	})
	t.Run("where no script runs", func(t *testing.T) {
		e := newCallEnv(t)
		e.shipped = fstest.MapFS{"sweep.yaml": shippedFile(handFlow("sweep", scriptOf(sound)))}
		e.start()
		e.api.UseScripts(&saidScripts{says: noneRuns})
		e.api.loadNow(context.Background())
		if left := e.leftOut("zaentrum.sweep"); e.versions("zaentrum.sweep") != 1 || left != "" {
			t.Errorf("left out for %s", left)
		}
	})
}

// The limit for all files of an addon is that of the files: how long their codes
// wait to be read is none of it.
func TestRC35AnAddonsFilesAreReadFirst(t *testing.T) {
	e := newCallEnv(t)
	short(t, &automationFilesTimeout, 400*time.Millisecond)
	e.asleep = true
	files := 0
	host := &saidScripts{says: func(ctx context.Context, _ script.Job) (script.Result, error) {
		if files == 0 {
			files = e.addon.count("/automations/one.yaml") + e.addon.count("/automations/two.yaml")
		}
		select {
		case <-time.After(500 * time.Millisecond):
			return script.Result{}, nil
		case <-ctx.Done():
			return script.Result{}, ctx.Err()
		}
	}}
	e.api.UseScripts(host)
	e.install(e.code("one", handFlow("one", scriptOf("def run(input):\n  return {}\n"))),
		e.code("two", handFlow("two", scriptOf("def run(input):\n  return {\"x\": 1}\n"))))
	e.api.loadNow(context.Background())
	for _, name := range []string{"example.one", "example.two"} {
		if n, left := e.versions(name), e.leftOut(name); n != 1 || left != "" {
			t.Errorf("%s: %d versions, left out for %s", name, n, left)
		}
	}
	if files != 2 {
		t.Errorf("%d files were read before the first code", files)
	}
}

// A try by a step's id is of the last time it began, waits for the place as a run
// of its own, and tells one reason from another by its details, not by its line.
func TestRC35WhatATryIsOf(t *testing.T) {
	e := newCallEnv(t)
	n := 0
	host := &saidScripts{says: func(_ context.Context, job script.Job) (script.Result, error) {
		if job.Check {
			return script.Result{}, nil
		}
		n++
		return script.Result{Answer: json.RawMessage(fmt.Sprintf(`{"n":%d}`, n))}, nil
	}}
	e.api.UseScripts(host)
	code := scriptOf("def run(input):\n  return {}\n")
	e.publishedCode("twice", handFlow("twice", code, "kind: choose\nvalue: \"{s0.n}\"\ncases:\n  - name: again\n    most: 1\n    next: s0\notherwise: s2\n",
		"kind: end\noutcome: done\n"))
	e.publishedCode("fails", handFlow("fails", code))
	e.running()
	id := e.pressed("own.twice", nil)
	if got := e.ended(id); got != "done" || n != 2 {
		t.Fatalf("ended %s after %d starts", got, n)
	}
	out := e.must(200, "POST", "/automations/own.twice/try", jsonMap{"run": id, "step": "s0"})
	if out["step"] != "s0:2" || !reflect.DeepEqual(out["past"].(jsonMap)["answer"], jsonMap{"n": 2.0}) || out["result"] != "different" {
		t.Errorf("tried %v", out)
	}
	if want := []string{id, id, ""}; !slices.Equal(host.of, want) {
		t.Errorf("the turns were %q, want %q", host.of, want)
	}

	fails := func(details string, line int) {
		host.to(func(context.Context, script.Job) (script.Result, error) {
			return script.Result{Reason: script.ScriptError, Details: details, Line: line}, nil
		})
	}
	fails("fail: a", 2)
	id = e.pressed("own.fails", nil)
	if got := e.ended(id); got != "failed script-error" {
		t.Fatalf("ended %s", got)
	}
	for _, c := range []struct {
		details string
		line    int
		want    string
	}{{"fail: a", 2, "same"}, {"fail: a", 3, "same"}, {"fail: b", 2, "different"}} {
		fails(c.details, c.line)
		if out := e.must(200, "POST", "/automations/own.fails/try", jsonMap{"run": id, "step": "s0"}); out["result"] != c.want {
			t.Errorf("%+v: %v", c, out)
		}
	}
}

// Another text is the draft's, and may ask for what the draft's step names; where
// the draft has no such script, and for the code that ran, it is what the run's
// did. Nothing is called for it.
func TestRC35WhatATriedTextMayAskFor(t *testing.T) {
	e := newCallEnv(t)
	e.scripted()
	e.queueing()
	e.publishedCode("mine", handFlow("mine", finding, scriptOf(queues, "catalog queue")))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s", got)
	}
	calls := len(e.calls())
	const finds = "def run(input):\n  return call(\"catalog find\", {\"search\": \"new\"})\n"
	asks := jsonMap{"kind": "call", "command": "catalog find", "with": jsonMap{"search": "new"}}
	notDeclared := func(command string) jsonMap {
		return jsonMap{"reason": "not-declared", "details": "command: " + command}
	}
	for _, c := range []struct {
		name, draft, text string
		same              bool
		now               jsonMap // without its steps and its line
	}{
		{"no draft", "", finds, false, notDeclared("catalog find")},
		{"newly named in the draft", handFlow("mine", finding, scriptOf(queues, "catalog queue", "catalog find")), finds, false, jsonMap{"ask": asks}},
		{"what the run has too", handFlow("mine", finding, scriptOf(queues, "catalog queue", "catalog find")), queues, true, nil},
		{"not named in the draft any more", handFlow("mine", finding, scriptOf(queues, "catalog find")), queues, false, notDeclared("catalog queue")},
		{"no text", handFlow("mine", finding, scriptOf(queues, "catalog find")), "", true, nil},
		{"no such step in the draft", handFlow("mine", finding), queues, true, nil},
		{"no such step, and not the run's", handFlow("mine", finding), finds, false, notDeclared("catalog find")},
		{"no script in the draft", handFlow("mine", finding, finding), queues, true, nil},
		{"a draft that can't be read", "flow: [", queues, true, nil},
	} {
		if c.draft != "" {
			e.save("own.mine", c.draft)
		}
		body := jsonMap{"run": id, "step": "s1"}
		if c.text != "" {
			body["text"] = c.text
		}
		out := e.must(200, "POST", "/automations/own.mine/try", body)
		now := out["now"].(jsonMap)
		delete(now, "steps")
		delete(now, "line")
		if c.same != (out["result"] == "same") || !c.same && !reflect.DeepEqual(now, c.now) {
			t.Errorf("%s: %v", c.name, out)
		}
	}
	if n := len(e.calls()); n != calls {
		t.Errorf("%d calls for the tries", n-calls)
	}
}

// ─── what is not tried ───────────────────────────────────────────────────────

func TestRC35WhatIsNotTried(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{says: func(_ context.Context, job script.Job) (script.Result, error) {
		return script.Result{Answer: json.RawMessage(`{"n":1}`)}, nil
	}}
	e.api.UseScripts(host)
	// Its first answer is longer than what stays of a text.
	long := strings.Repeat("a line of the log. ", 5000)
	e.saying(saidJSON(200, `{"data":{"done":{"total":3,"log":"`+long+`"}}}`))
	e.publishedCode("mine", handFlow("mine", finding, scriptOf("def run(input):\n  return {}\n")))
	e.publishedCode("other", handFlow("other", onHour))
	e.running()
	id, other := e.pressed("own.mine", nil), e.pressed("own.other", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s", got)
	}
	last := func() script.Job {
		all := host.started()
		return all[len(all)-1]
	}
	job := last()
	if job.Check || !strings.Contains(string(job.Input), long) {
		t.Fatalf("started with %.100s", job.Input)
	}
	const try = "/automations/own.mine/try"
	if out := e.must(200, "POST", try, jsonMap{"run": id, "step": "s1"}); out["result"] != "same" {
		t.Errorf("tried %v", out)
	}
	if again := last(); !again.Loose || string(again.Input) != string(job.Input) || again.Code != job.Code {
		t.Error("tried with something else than the run gave it")
	}
	started := len(host.started())
	e.refused(400, "body", "POST", try, jsonMap{"run": id})
	e.refused(400, "body", "POST", try, jsonMap{"step": "s1"})
	e.refused(400, "nul", "POST", try, jsonMap{"run": id, "step": "s1", "text": "x\x00"})
	e.refused(404, "no-run", "POST", try, jsonMap{"run": strings.Repeat("0", 32), "step": "s1"})
	e.refused(404, "no-run", "POST", try, jsonMap{"run": other, "step": "s0"})
	e.refused(404, "no-step", "POST", try, jsonMap{"run": id, "step": "s0"})
	e.refused(404, "no-step", "POST", try, jsonMap{"run": id, "step": "s1:2"})
	e.refused(404, "no-step", "POST", try, jsonMap{"run": id, "step": "gone"})
	e.refused(404, "no-automation", "POST", "/automations/own.gone/try", jsonMap{"run": id, "step": "s1"})
	if rec := e.do(nil, "POST", try, jsonMap{"run": id, "step": "s1"}); rec.Code != 401 {
		t.Errorf("nobody tries: %d", rec.Code)
	}
	if n := len(host.started()); n != started {
		t.Errorf("%d started for what is not tried", n-started)
	}
	host.to(func(context.Context, script.Job) (script.Result, error) {
		return script.Result{Reason: script.ScriptError, Details: "lock: seccomp", Broken: true}, nil
	})
	if v := e.refused(503, "unavailable", "POST", try, jsonMap{"run": id, "step": "s1"}); v["details"] != "lock: seccomp" {
		t.Errorf("where none runs: %v", v)
	}
	host.to(func(context.Context, script.Job) (script.Result, error) {
		return script.Result{}, errors.New("cut off")
	})
	if rec := e.do(adminOne, "POST", try, jsonMap{"run": id, "step": "s1"}); rec.Code != 500 {
		t.Errorf("a fault of portal-api's own: %d %s", rec.Code, rec.Body)
	}

	// The log keeps the beginning of a long text alone, once the run is over.
	if _, _, err := e.st.KeepRunLog(context.Background(), 90, nil); err != nil {
		t.Fatal(err)
	}
	e.refused(409, "cut", "POST", try, jsonMap{"run": id, "step": "s1"})
	e.api.UseScripts(nil)
	e.refused(503, "unavailable", "POST", try, jsonMap{"run": id, "step": "s1"})
}

// The code of one that ships is not another's to change, also for a try.
func TestRC35AnotherTextIsForOwnOnes(t *testing.T) {
	e := newCallEnv(t)
	host := &saidScripts{says: func(_ context.Context, job script.Job) (script.Result, error) {
		if job.Check {
			return script.Result{}, nil
		}
		return script.Result{Answer: json.RawMessage(`{}`)}, nil
	}}
	e.shipped = fstest.MapFS{"sweep.yaml": shippedFile(handFlow("sweep", scriptOf("def run(input):\n  return {}\n")))}
	e.restart()
	e.api.UseScripts(host)
	e.api.loadNow(context.Background())
	e.approve("zaentrum.sweep", 1)
	e.running()
	id := e.pressed("zaentrum.sweep", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s", got)
	}
	const try = "/automations/zaentrum.sweep/try"
	e.refused(409, "not-own", "POST", try, jsonMap{"run": id, "step": "s0", "text": "def run(input):\n  return {}\n"})
	if out := e.must(200, "POST", try, jsonMap{"run": id, "step": "s0"}); out["result"] != "same" {
		t.Errorf("tried %v", out)
	}
}

// What a script asked for and got no answer to is asked in a try, and says no
// word; and one that goes on has come to nothing yet.
func TestRC35ATryOfWhatHasNoEnd(t *testing.T) {
	e := newCallEnv(t)
	release := make(chan struct{})
	e.saying(func(w http.ResponseWriter, c tookCall) {
		<-release
		_, _ = w.Write([]byte(`{"data":{"done":{"total":3}}}`))
	})
	ask := script.Result{Ask: &script.Ask{Kind: script.Call, Command: "catalog find", With: json.RawMessage(`{"search":"new"}`)}}
	host := &saidScripts{says: func(_ context.Context, job script.Job) (script.Result, error) {
		switch {
		case job.Check:
			return script.Result{}, nil
		case len(job.Asked) > 0:
			return script.Result{Answer: json.RawMessage(`{}`)}, nil
		}
		return ask, nil
	}}
	e.api.UseScripts(host)
	e.publishedCode("mine", handFlow("mine", scriptOf("def run(input):\n  return {}\n", "catalog find")))
	e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "it calls", func() bool { return len(e.calls()) == 1 })
	out := e.must(200, "POST", "/automations/own.mine/try", jsonMap{"run": id, "step": "s0"})
	if out["result"] != nil || len(out["past"].(jsonMap)) != 0 || out["now"].(jsonMap)["ask"] == nil {
		t.Errorf("tried %v", out)
	}
	close(release)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s", got)
	}
	if out := e.must(200, "POST", "/automations/own.mine/try", jsonMap{"run": id, "step": "s0"}); out["result"] != "same" {
		t.Errorf("tried after its end: %v", out)
	}
}

// ─── the answers the pages are built from ────────────────────────────────────

// scriptPages are those of a draft with a code that can't be read, of runs with a
// script, and of tries. What a code comes to is said here, not found by a process.
func scriptPages(p *pages, e *callEnv) {
	t := e.t
	t.Helper()
	// When the run began stands in what a script is given too.
	same, given := sameEachTime(), regexp.MustCompile(`\\"began\\":\\"[^"\\]*\\"`)
	p.e, p.normal = e.autoEnv, func(file []byte) []byte {
		return given.ReplaceAllLiteral(same(file), []byte(`\"began\":\"2026-03-01T09:00:00Z\"`))
	}
	defer func() { p.normal = nil }()
	asks := func(kind string) script.Result {
		return script.Result{Ask: &script.Ask{Kind: kind, Command: "catalog queue", With: json.RawMessage(`{"search":"new"}`)}, Steps: 9}
	}
	host := &saidScripts{says: func(_ context.Context, job script.Job) (script.Result, error) {
		switch {
		case strings.Contains(job.Code, "(:"):
			return script.Result{Reason: script.ScriptError, Details: "got ':', want ')'", Line: 1}, nil
		case job.Check:
			return script.Result{}, nil
		case strings.Contains(job.Code, "gone"):
			return script.Result{Reason: script.ScriptError, Details: `key "gone" not in dict`, Line: 2, Steps: 4}, nil
		case strings.Contains(job.Code, "old"):
			return script.Result{Ask: &script.Ask{Kind: script.Plan, Command: "catalog queue", With: json.RawMessage(`{"search":"old"}`)}, Steps: 5}, nil
		case len(job.Asked) == 0:
			return asks(script.Plan), nil
		case len(job.Asked) == 1:
			return asks(script.Call), nil
		}
		return script.Result{Answer: json.RawMessage(`{"found":3,"titles":3,"said":"queued 3"}`), Steps: 27}, nil
	}}
	e.api.UseScripts(host)
	e.queueing()

	rev := e.draft("mine", handFlow("mine", finding, scriptOf("def run(:\n  return {}\n")))
	p.take("draft-code", 200, "GET", "/automations/own.mine/draft", nil)
	rev = p.take("draft-script", 200, "PUT", "/automations/own.mine/draft", jsonMap{"revision": rev,
		"code": handFlow("mine", finding, scriptOf(queues, "catalog queue"))})["revision"].(float64)
	e.publish("own.mine")
	e.publishedCode("failing", handFlow("fails", scriptOf("def run(input):\n  return {\"x\": input[\"gone\"]}\n")))
	e.running()
	run := func(file, name, want string) string {
		t.Helper()
		id := e.pressed(name, nil)
		if got := e.ended(id); got != want {
			t.Fatalf("%s: ended %s", file, got)
		}
		marksHold(t, file, p.take(file, 200, "GET", "/automation-runs/"+id+"?drawing=1", nil))
		return id
	}
	id := run("run-script", "own.mine", "done")
	run("run-script-failed", "own.failing", "failed script-error")
	const try = "/automations/own.mine/try"
	p.take("try-same", 200, "POST", try, jsonMap{"run": id, "step": "s1:1"})
	p.take("try-asks", 200, "POST", try, jsonMap{"run": id, "step": "s1:1", "text": "def run(input):\n  return plan(\"catalog queue\", {\"search\": \"old\"})\n"})
	p.take("try-different", 200, "POST", try, jsonMap{"run": id, "step": "s1:1", "text": "def run(input):\n  return {\"x\": input[\"gone\"]}\n"})
	p.take("try-no-step", 404, "POST", try, jsonMap{"run": id, "step": "s0:1"})
}
