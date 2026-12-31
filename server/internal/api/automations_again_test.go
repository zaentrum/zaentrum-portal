package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/db"
)

// A run that failed, run again by an admin (R.C50), as the interface has it.

// silentStep is a call whose answers can be lost within a second.
const silentStep = "kind: action\ncommand: catalog hold\nwith:\n  id: \"t2\"\nretry:\n  times: 1\n  wait: 1s\n"

// losing has the service do what it is asked and lose its answer while lost says so.
func (e *callEnv) losing(lost *atomic.Bool) {
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if lost.Load() && strings.Contains(c.body, `"t2"`) {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
	})
}

// It goes out with the older run's key, bytes and names, and the new run beside
// them; the pages name each other, and the log of the process who asked.
func TestARunIsRunAgain(t *testing.T) {
	e := newCallEnv(t)
	var lost atomic.Bool
	lost.Store(true)
	e.losing(&lost)
	e.publishedCode("mine", handFlow("mine", held, silentStep, held))
	e.running()
	id := e.pressed("own.mine", nil)
	of := "/automation-runs/" + id
	if got := e.ended(id); got != "failed no-answer" {
		t.Fatal(got)
	}
	was, _ := json.Marshal(e.must(200, "GET", of, nil))
	before := e.calls()
	look := e.must(200, "GET", of+"/again", nil)
	if b, _ := json.Marshal(look); look["step"] != "s1" || look["path"] != "s1:1" || look["version"] != 1.0 || len(look["repeated"].([]any)) != 0 ||
		len(look["missing"].([]any)) != 0 || fmt.Sprint(look["steps"]) != "[s0 s1]" {
		t.Errorf("%s", b)
	}
	lost.Store(false)
	page := e.as(adminTwo, 201, "POST", of+"/again", jsonMap{"told": look["told"]})
	next, _ := page["id"].(string)
	if got := e.ended(next); got != "done" {
		t.Fatal(got)
	}
	calls := e.calls()[len(before):]
	first := before[len(before)-1]
	if len(calls) != 2 || calls[0].key != id+"/s1:1/1" || calls[0].body != first.body || calls[0].target != first.target ||
		calls[0].claims.Run != id || calls[0].claims.Step != "s1:1" || calls[0].claims.Call != 1 || calls[0].claims.Again != next {
		t.Errorf("sent again as %+v, first %+v", calls, first)
	}
	if calls[1].claims.Run != next || calls[1].claims.Again != "" || calls[1].key != next+"/s2:1/1" {
		t.Errorf("the next call is %+v", calls[1])
	}

	page = e.must(200, "GET", "/automation-runs/"+next, nil)
	if b, _ := json.Marshal(page["againOf"]); string(b) != `{"automation":"own.mine","id":"`+id+`","step":"s1"}` || page["startedBy"] != "second" {
		t.Errorf("it is of %s, by %v", b, page["startedBy"])
	}
	kept := e.rowOf(next, "s0:1")
	if kept["state"] != "kept" || kept["kept"] != true || kept["key"] != id+"/s0:1/1" || kept["answer"] == nil || kept["exit"] != "next" {
		t.Errorf("what was done before: %v", kept)
	}
	if row := e.rowOf(next, "s1:1"); row["state"] != "done" || row["kept"] != true || row["key"] != id+"/s1:1/1" {
		t.Errorf("what goes on: %v", row)
	}
	// The older run is as it was, but that its page says which one went on.
	now := e.must(200, "GET", of, nil)
	on := now["wentOn"].(jsonMap)
	if on["id"] != next || on["by"] != "second" || on["state"] != "done" || on["at"] == nil {
		t.Errorf("%v", on)
	}
	delete(now, "wentOn")
	if b, _ := json.Marshal(now); string(b) != string(was) {
		t.Errorf("the older run is\n%s\nand was\n%s", b, was)
	}
	list, _ := json.Marshal(e.must(200, "GET", "/automations/own.mine/runs", nil))
	if !strings.Contains(string(list), `"againOf"`) || !strings.Contains(string(list), `"wentOn"`) {
		t.Errorf("the list: %s", list)
	}
	marksHold(t, "a run again", e.must(200, "GET", "/automation-runs/"+next+"?drawing=marks&limit=100", nil))

	// Whoever comes second is told whose it is.
	for _, method := range []string{"GET", "POST"} {
		v := e.refused(409, "run-again", method, of+"/again", nil)
		if v["run"] != next || v["by"] != "second" || v["state"] != "done" || v["at"] == nil {
			t.Errorf("%s: %v", method, v)
		}
	}
	if v := e.refused(409, "not-failed", "POST", "/automation-runs/"+next+"/again", nil); v["state"] != "done" {
		t.Errorf("%v", v)
	}

	// The older one is gone, and the newer is read on.
	e.exec(`UPDATE automation_runs SET swept = true WHERE id = $1`, id)
	page = e.must(200, "GET", "/automation-runs/"+next, nil)
	if b, _ := json.Marshal(page["againOf"]); string(b) != `{"id":"`+id+`","step":"s1"}` || len(page["steps"].([]any)) < 3 {
		t.Errorf("without the older one: %s", b)
	}
}

// A step whose plan said there is nothing to do (confirm.done) sent nothing and
// was answered null: the run again keeps it so, and neither tells it nor makes
// it once more. A script's call the same.
func TestARunAgainKeepsAStepWithNothingToDo(t *testing.T) {
	for kind, c := range map[string]struct{ step, answer string }{
		"action": {"kind: action\ncommand: catalog clear\n", "null"},
		"script": {scriptOf(`def run(input):
  plan("catalog clear", {})
  return {"said": call("catalog clear", {})}
`, "catalog clear"), `{"said":null}`},
	} {
		t.Run(kind, func(t *testing.T) {
			e := newCallEnv(t)
			if kind == "script" {
				e.scripted()
			}
			e.catalog.serve(callCatalog(clearing()))
			var lost atomic.Bool
			lost.Store(true)
			e.saying(func(w http.ResponseWriter, c tookCall) {
				switch {
				case strings.Contains(c.body, "query Held"):
					_, _ = w.Write([]byte(`{"data":{"done":{"set":false}}}`))
				case lost.Load() && strings.Contains(c.body, `"t2"`):
					http.Error(w, "down", http.StatusBadGateway)
				default:
					_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
				}
			})
			e.publishedCode("mine", handFlow("mine", c.step, silentStep))
			e.running()
			id := e.pressed("own.mine", nil)
			of := "/automation-runs/" + id + "/again"
			if got := e.ended(id); got != "failed no-answer" {
				t.Fatal(got)
			}
			var nothing int
			if err := e.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM automation_run_log
				WHERE run = $1 AND kind = 'call' AND entry::json->>'nothing' = 'true'`, id).Scan(&nothing); err != nil || nothing != 1 {
				t.Errorf("the log says of %d calls that they send nothing, want 1: %v", nothing, err)
			}
			was := len(e.calls())
			look := e.must(200, "GET", of, nil)
			if look["step"] != "s1" || len(look["repeated"].([]any)) != 0 {
				t.Errorf("%v", look)
			}
			// From the step before, only the call without an answer is made once more.
			if told := e.must(200, "GET", of+"?step=s0", nil)["repeated"].([]any); len(told) != 1 || told[0].(jsonMap)["path"] != "s1:1" {
				t.Errorf("from s0: %v", told)
			}
			lost.Store(false)
			next, _ := e.must(201, "POST", of, jsonMap{"told": look["told"]})["id"].(string)
			if got := e.ended(next); got != "done" {
				t.Fatal(got)
			}
			if calls := e.calls()[was:]; len(calls) != 1 || !strings.Contains(calls[0].body, `"t2"`) {
				t.Errorf("it made %+v", calls)
			}
			var kept string
			row := e.rowOf(next, "s0:1")
			if err := e.st.Pool().QueryRow(context.Background(), `SELECT body FROM automation_run_texts JOIN automation_run_log l USING (run, number)
				WHERE run = $1 AND l.kind = 'kept' AND l.entry::json->>'path' = 's0:1' AND part = 'answer'`, next).Scan(&kept); err != nil || kept != c.answer || row["state"] != "kept" {
				t.Errorf("it has %q, %v: %v", kept, err, row)
			}
		})
	}
}

// The press is held to what the look told: without it, with another's, and
// without a yes to what nobody knows, nothing begins.
func TestARunAgainIsHeldToWhatWasTold(t *testing.T) {
	e := newCallEnv(t)
	var lost atomic.Bool
	lost.Store(true)
	e.losing(&lost)
	e.publishedCode("mine", handFlow("mine", held, silentStep))
	e.running()
	id := e.pressed("own.mine", nil)
	of := "/automation-runs/" + id + "/again"
	if got := e.ended(id); got != "failed no-answer" {
		t.Fatal(got)
	}
	runs := e.runs()
	look := e.must(200, "GET", of+"?step=s0", nil)
	told := look["repeated"].([]any)
	if len(told) != 2 {
		t.Fatalf("%v", look)
	}
	if c := told[0].(jsonMap); c["result"] != "done" || c["path"] != "s0:1" || c["key"] != id+"/s0:1/1" || c["run"] != id {
		t.Errorf("%v", c)
	}
	if c := told[1].(jsonMap); c["result"] != "unknown" || c["path"] != "s1:1" || c["command"] != "catalog hold" || c["key"] != id+"/s1:1/1" || c["at"] == nil || c["run"] != id {
		t.Errorf("%v", c)
	}
	for what, body := range map[string]jsonMap{
		"told of nothing":  {"step": "s0"},
		"only a yes":       {"step": "s0", "unknown": true},
		"no yes":           {"step": "s0", "told": look["told"]},
		"told otherwise":   {"step": "s0", "unknown": true, "told": "0123"},
		"of another step":  {"step": "s1", "unknown": true, "told": look["told"]},
		"another version":  {"step": "s0", "version": "its-own", "unknown": true, "told": "x"},
		"a field too many": {"stop": "s0"},
		"no version":       {"version": "next"},
	} {
		rec := e.do(adminOne, "POST", of, body)
		want := map[bool]int{true: 400, false: 409}[what == "a field too many" || what == "no version"]
		if rec.Code != want || want == 409 && !strings.Contains(rec.Body.String(), `"now":{"run":"`+id) {
			t.Errorf("%s: %d %s", what, rec.Code, rec.Body)
		}
	}
	if v := e.refused(409, "no-step", "GET", of+"?step=nobody", nil); v["step"] != "nobody" {
		t.Errorf("%v", v)
	}
	// It waits for the admin: a pause and a withdrawal between the two are seen.
	e.must(200, "POST", "/automations/own.mine/pause", nil)
	yes := jsonMap{"step": "s0", "unknown": true, "told": look["told"]}
	e.refused(409, "paused", "POST", of, yes)
	e.must(200, "POST", "/automations/own.mine/resume", nil)
	if e.runs() != runs {
		t.Fatalf("%d runs, there were %d", e.runs(), runs)
	}
	lost.Store(false)
	next := e.must(201, "POST", of, yes)["id"].(string)
	if got := e.ended(next); got != "done" {
		t.Error(got)
	}
	if c := e.calls()[len(e.calls())-1]; c.key != next+"/s1:1/1" || c.claims.Again != "" {
		t.Errorf("a new call: %+v", c)
	}
}

// By the version that runs now, where the flow was mended.
func TestARunAgainByTheVersionNow(t *testing.T) {
	e := newCallEnv(t)
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if strings.Contains(c.body, `"wrong"`) {
			_, _ = w.Write([]byte(`{"errors":[{"message":"no such title","extensions":{"code":"NO_TITLE"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
	})
	wrong := "kind: action\ncommand: catalog hold\nwith:\n  id: \"wrong\"\n"
	e.publishedCode("mine", handFlow("mine", held, wrong))
	e.running()
	id := e.pressed("own.mine", nil)
	of := "/automation-runs/" + id + "/again"
	if got := e.ended(id); got != "failed refused" {
		t.Fatal(got)
	}
	e.save("own.mine", handFlow("mine", held, strings.Replace(wrong, "wrong", "right", 1)))
	e.publish("own.mine")
	if v := e.must(200, "GET", of+"?version=its-own", nil); v["version"] != 1.0 {
		t.Errorf("%v", v)
	}
	look := e.must(200, "GET", of+"?version=now", nil)
	if look["version"] != 2.0 || look["path"] != "s1:1" {
		t.Errorf("%v", look)
	}
	page := e.must(201, "POST", of, jsonMap{"version": "now", "told": look["told"]})
	next := page["id"].(string)
	if got := e.ended(next); got != "done" || page["version"] != 2.0 {
		t.Errorf("%s, version %v", got, page["version"])
	}
	if c := e.calls()[len(e.calls())-1]; !strings.Contains(c.body, `"right"`) {
		t.Errorf("%+v", c)
	}

	// Of neither where the approvals are gone, and of none while they are off.
	id = e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatal(got)
	}
	e.save("own.mine", handFlow("mine", wrong))
	e.publish("own.mine")
	id = e.pressed("own.mine", nil)
	of = "/automation-runs/" + id + "/again"
	if got := e.ended(id); got != "failed refused" {
		t.Fatal(got)
	}
	// Nor where a command is declared otherwise than it was approved.
	serves := func(d jsonMap) {
		e.catalog.serve(d)
		discCache.mu.Lock()
		discCache.found, discCache.complete, discCache.until = nil, nil, time.Time{}
		discCache.invalidated++
		discCache.mu.Unlock()
	}
	serves(callCatalogWith("hold", jsonMap{"data": []string{"title", "log"}}))
	for _, version := range []string{"its-own", "now"} {
		if v := e.refused(409, "not-approved", "GET", of+"?version="+version, nil); fmt.Sprint(v["commands"]) != "[catalog hold]" {
			t.Errorf("%s: %v", version, v)
		}
	}
	serves(callCatalog())
	e.must(200, "GET", of, nil)
	e.must(200, "POST", "/automations/own.mine/withdraw", nil)
	e.refused(409, "not-approved", "POST", of, nil)
	e.refused(409, "not-approved", "POST", of, jsonMap{"version": "now"})
	e.api.cfg.AutomationsEnabled = false
	e.refused(409, "automations-off", "POST", of, nil)
}

// Who answered a question is not said to an automation's pass, also where the
// version that runs now has another step, or none, where the question was; nor of
// the run that goes on from there. An admin reads it.
func TestARunAgainSaysNoPassWhoAnswered(t *testing.T) {
	const asks = "  - id: q\n    kind: ask\n    title: one asked\n    show:\n      n: \"1\"\n    yes: d\n    no: d\n"
	const tells = "  - id: q\n    kind: tell\n    title: said\n    show:\n      n: \"1\"\n    next: d\n"
	const does = "  - id: d\n    kind: action\n    command: catalog hold\n    with:\n      id: \"t2\"\n"
	const head = "flow: 1\ntitle: x\nstarts:\n  - id: by-hand\n    kind: hand\n    next: q\nsteps:\n"
	for _, c := range []struct{ name, now, version string }{
		{"by its own version", "", ""},
		{"another kind now", head + tells + does, "now"},
		{"no such step now", strings.Replace(head, "next: q", "next: d", 1) + does, "now"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newCallEnv(t)
			person := adminOne["preferred_username"].(string)
			var bad atomic.Bool
			bad.Store(true)
			e.saying(func(w http.ResponseWriter, _ tookCall) {
				if bad.Load() {
					w.WriteHeader(http.StatusConflict)
					_, _ = w.Write([]byte(`{"code":"not-now"}`))
					return
				}
				_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
			})
			e.publishedCode("mine", head+asks+does)
			e.publishedCode("reads", handFlow("reads", "kind: wait\nfor: 1d\n"))
			e.running()
			id := e.pressed("own.mine", nil)
			of := "/automation-runs/" + id
			eventually(t, "it asks", func() bool { return e.must(200, "GET", of, nil)["questionsTotal"] == 1.0 })
			path := e.must(200, "GET", of, nil)["questions"].([]any)[0].(jsonMap)["path"].(string)
			e.must(200, "POST", of+"/answer", map[string]any{"step": path, "yes": true})
			if got := e.ended(id); got != "failed refused" {
				t.Fatal(got)
			}
			if c.now != "" {
				e.save("own.mine", c.now)
				e.publish("own.mine")
			}
			again := func(id, version string) string {
				t.Helper()
				of := "/automation-runs/" + id + "/again"
				look := e.must(200, "GET", of+"?step=d&version="+version, nil)
				return e.must(201, "POST", of, jsonMap{"step": "d", "version": version, "told": look["told"], "unknown": true})["id"].(string)
			}
			one := again(id, c.version)
			if got := e.ended(one); got != "failed refused" {
				t.Fatal(got)
			}
			bad.Store(false)
			two := again(one, "its-own")
			if got := e.ended(two); got != "done" {
				t.Fatal(got)
			}
			reader := e.pressed("own.reads", nil)
			says := func(s string) bool { return strings.Contains(s, `"`+person) || strings.Contains(s, `\"`+person) }
			for _, next := range []string{one, two} {
				for _, target := range []string{"/automation-runs/" + next, "/automation-runs/" + next + "?step=" + path} {
					claims := passFor("portal automations run", "GET", target, "")
					claims.Sub, claims.Run = "own.reads", reader
					rec := sent(e.h, "GET", target, "", "Authorization", e.signed(claims))
					if got := rec.Body.String(); rec.Code != 200 || says(got) {
						t.Errorf("a pass reads who answered: %d %s", rec.Code, got)
					}
				}
				if b, _ := json.Marshal(e.rowOf(next, path)); !says(string(b)) {
					t.Errorf("an admin doesn't read it: %s", b)
				}
			}
		})
	}
}

// What is missing by the version now is told with the run, the step and the name.
func TestARunAgainTellsWhatIsMissing(t *testing.T) {
	e := newCallEnv(t)
	e.saying(saidJSON(200, `{"errors":[{"message":"no","extensions":{"code":"NO"}}]}`))
	e.publishedCode("mine", handFlow("mine", held))
	e.running()
	id := e.pressed("own.mine", nil)
	of := "/automation-runs/" + id + "/again?version=now"
	if got := e.ended(id); got != "failed refused" {
		t.Fatal(got)
	}
	if look := e.must(200, "GET", of, nil); len(look["missing"].([]any)) != 0 || look["beside"] != nil {
		t.Errorf("%v", look)
	}
	e.save("own.mine", handFlow("mine", "kind: action\ncommand: catalog hold\nwith:\n  id: \"{start.none}\"\n"))
	e.publish("own.mine")
	look := e.must(200, "GET", of, nil)
	if b, _ := json.Marshal(look["missing"]); string(b) != `[{"automation":"own.mine","run":"`+id+`","step":"s0","value":"start.none"}]` {
		t.Errorf("%s", b)
	}
	e.refused(409, "not-told", "POST", "/automation-runs/"+id+"/again", jsonMap{"version": "now"})
}

// Nobody who is no admin can do it. That no pass is taken for it says the test of
// every route.
func TestOnlyAnAdminRunsAgain(t *testing.T) {
	e := newCallEnv(t)
	e.saying(saidJSON(200, `{"errors":[{"message":"no","extensions":{"code":"NO"}}]}`))
	e.publishedCode("mine", handFlow("mine", held))
	e.running()
	id := e.pressed("own.mine", nil)
	of := "/automation-runs/" + id + "/again"
	if got := e.ended(id); got != "failed refused" {
		t.Fatal(got)
	}
	for who, c := range map[string]struct {
		claims map[string]any
		code   int
	}{"nobody": {nil, 401}, "a person": {viewerPortal, 403}, "an admin of the media app": {adminMedia, 403}} {
		for _, method := range []string{"GET", "POST"} {
			if rec := e.do(c.claims, method, of, "{}"); rec.Code != c.code {
				t.Errorf("%s: %s %d", who, method, rec.Code)
			}
		}
	}
	if n := e.count(`SELECT count(*) FROM automation_runs WHERE again_of <> ''`); n != 0 {
		t.Errorf("%d run again", n)
	}
}

// The migration goes over runs that are there, twice, and what an older
// portal-api writes beside it goes on for none. The database has one run again
// of a run, whoever asks, and one more after a stopped one.
func TestTheRunsAgainMigration(t *testing.T) {
	ctx := context.Background()
	st := autoStore(t)
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(db.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() < "034" {
			b, err := fs.ReadFile(db.Migrations, "migrations/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			before["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	tries := func(q string) error {
		_, err := st.Pool().Exec(ctx, q)
		return err
	}
	exec := func(q string) {
		t.Helper()
		if err := tries(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	if err := st.Migrate(ctx, before, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	run := func(id, more, values string) string {
		return `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state` + more + `)
			VALUES ('` + id + `', 'own.a', 1, 1, 'f', 1, 'by-hand', now(), 1, 'running'` + values + `)`
	}
	exec(`INSERT INTO automation_run_flows (sum, code, declared) VALUES ('f', '', '{}')`)
	exec(run("before", "", ""))
	for range 2 {
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatal(err)
		}
	}
	exec(run("after", "", ""))
	exec(run("again", ", again_of", ", 'before'"))
	if err := tries(run("second", ", again_of", ", 'before'")); err == nil || !strings.Contains(err.Error(), "automation_runs_again") {
		t.Errorf("a second one: %v", err)
	}
	exec(`UPDATE automation_runs SET state = 'stopped' WHERE id = 'again'`)
	exec(run("third", ", again_of", ", 'before'"))
	if err := tries(run("fourth", ", again_of", ", 'before'")); err == nil {
		t.Error("two that go on for one run")
	}
	var says string
	if err := st.Pool().QueryRow(ctx, `SELECT string_agg(id || '=' || again_of || again_step, ' ' ORDER BY id) FROM automation_runs`).Scan(&says); err != nil ||
		says != "after= again=before before= third=before" {
		t.Errorf("%q %v", says, err)
	}
	if _, ok, err := st.RanAgain(ctx, "after"); ok || err != nil {
		t.Errorf("one goes on for a run of an older portal-api: %v", err)
	}
}
