package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What a test of a flow is given (section Testing a flow, The input), what it
// leaves behind, and how many there are at once.

// ─── a past run ──────────────────────────────────────────────────────────────

// began begins a run of own.<key> by any of its starts with an input, as what makes
// such a start does.
func (e *callEnv) began(key, start string, input map[string]any) (id string) {
	e.t.Helper()
	name := "own." + key
	if err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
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
			Def: d, Start: start, Input: input, Settings: map[string]any{}})
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	if loop := e.api.loop.Load(); loop != nil {
		loop.Came()
	}
	return id
}

const everyStart = "  - id: by-hand\n    kind: hand\n    next: s0\n    takes:\n      - name: title\n        type: text\n        label: A title\n        default: \"\"\n" +
	"  - id: timed\n    kind: schedule\n    cron: 0 3 1 1 *\n    next: s0\n" +
	"  - id: by-fact\n    kind: fact\n    fact: catalog.step.ended\n    where:\n      state: done\n    next: s0\n" +
	"  - id: fell\n    kind: failed\n    of: [own.other]\n    next: s0\n" +
	"  - id: given\n    kind: flow\n    next: s0\n    takes:\n      - name: title\n        type: text\n        label: A title\n"

// The input of a past run is taken whichever start it had, and one is typed for
// each: by what the start takes, as a fact, or as a failure says it.
func TestATestsInputOfEachStart(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.answersAll()
	e.publishedCode("mine", startingFlow("mine", everyStart, tells("{start}")))
	e.running()
	failure := jsonMap{"run": "r1", "automation": "own.other", "reason": "refused", "step": "s4", "ended": "2026-03-01T09:00:00Z"}
	for start, input := range map[string]map[string]any{"by-hand": {"title": "a"}, "timed": {}, "by-fact": {"itemId": "t1", "state": "done"}, "fell": failure, "given": {"title": "b"}} {
		id := e.began("mine", start, input)
		if got := e.ended(id); got != "done" {
			t.Fatalf("%s: the run ended %s", start, got)
		}
		want, _ := json.Marshal(input)
		run := e.must(200, "GET", "/automation-runs/"+id, nil)
		e.save("own.mine", startingFlow("mine", everyStart, tells("{start}"), tells("more")))
		for what, body := range map[string]jsonMap{"past": {"run": id}, "typed": {"start": start, "input": input}} {
			page := e.tested("mine", body)
			if page["start"] != start || textOf(page, "input") != string(want) || textOf(page, "input") != textOf(run, "input") {
				t.Errorf("%s, %s: the start %v with %s, want %s", start, what, page["start"], textOf(page, "input"), want)
			}
			if got := cameTo(page); got != `s0 done {"x":`+string(want)+`}; s1 done {"x":"more"}; done` {
				t.Errorf("%s, %s: it came to %s", start, what, got)
			}
			if from, _ := page["fromRun"].(string); (from == id) != (what == "past") {
				t.Errorf("%s, %s: from the run %v", start, what, page["fromRun"])
			}
		}
		// What it began with, and by which start, is the past run's alone where that
		// is asked for.
		if page := e.tested("mine", jsonMap{"run": id, "start": "timed"}); page["start"] != "timed" || textOf(page, "input") != string(want) {
			t.Errorf("another start: %v", page)
		}
	}
	// A draft that has the run's start no more begins by the one it has.
	last := e.began("mine", "timed", nil)
	e.ended(last)
	e.save("own.mine", handFlow("mine", tells("x")))
	if page := e.tested("mine", jsonMap{"run": last}); page["start"] != "by-hand" || cameTo(page) != `s0 done {"x":"x"}; done` {
		t.Errorf("a start that is gone: %v %s", page["start"], cameTo(page))
	}
	// A version is tested as a draft is.
	e.publish("own.mine")
	e.save("own.mine", handFlow("mine", tells("y")))
	if page := e.tested("mine", jsonMap{"version": 2}); page["version"] != 2.0 || page["revision"] != nil || cameTo(page) != `s0 done {"x":"x"}; done` {
		t.Errorf("version 2: %v %v %s", page["version"], page["revision"], cameTo(page))
	}
}

// factCame puts a fact into the log of facts, as it comes over the platform.
func (e *callEnv) factCame(name, event, body string) {
	e.t.Helper()
	e.exec(`INSERT INTO automation_facts (number, name, event, occurred_at, came_at, body, keep_from)
		SELECT nextval('automation_fact_numbers'), $1, $2, clock_timestamp(), clock_timestamp(), $3, clock_timestamp()`, name, event, body)
	e.api.loop.Load().Came()
}

// What isn't called has the answer of the same step in the past run: of a call, a
// question, a fact, an automation and each item. One that is typed goes before it,
// and a step that is another one now has none.
func TestATestTakesThePastRunsAnswers(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.answersAll()
	e.publishedCode("inner", innerFlow("inner", takesTitle, held))
	ask := "kind: ask\ntitle: \"next: on\"\nshow:\n  n: seven\nyes: s2\nno: s2\n"
	wait := "kind: wait\nfact: catalog.step.ended\nwhere:\n  itemId: \"t1\"\n"
	inner := runsStep("own.inner", "with:\n  title: x\n")
	each := loopOver("{s4.ids}", "next: s6\n", "x", holdStep("x", "{item}", "next: y\n"), "id: y\nkind: tell\nshow:\n  x: \"{x.hold}\"\n")
	say := tells("{s0.message} {s1.by} {s2.state} {s3.state} {s5.done}")
	whole := []string{queueing, ask, wait, inner, finding, each, say}
	e.publishedCode("mine", handFlow("mine", whole...))
	e.running()
	id := e.pressed("own.mine", nil)
	of := "/automation-runs/" + id
	eventually(t, "it asks", func() bool { return e.must(200, "GET", of, nil)["questionsTotal"] == 1.0 })
	e.as(adminTwo, 200, "POST", of+"/answer", jsonMap{"step": "s1:1", "yes": true})
	eventually(t, "it waits for a fact", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'fact'`, id) == 1
	})
	e.factCame("catalog.step.ended", "f1", `{"itemId":"t1","state":"done"}`)
	if got := e.ended(id); got != "done" {
		t.Fatalf("the run ended %s: %s", got, cameTo(e.must(200, "GET", of+"?limit=100", nil)))
	}
	who := adminTwo["preferred_username"].(string)
	told := `s6 done {"x":"queued 3 ` + who + ` done done 2"}; done`
	items := `s4 done!; s5 done; s5:1[1]/x done <run; s5:1[1]/y done {"x":true}; s5:1[2]/x done <run; s5:1[2]/y done {"x":true}; `
	runs := e.runs()

	test := func(name string, body jsonMap, want string, steps ...string) {
		t.Helper()
		e.save("own.mine", handFlow("mine", steps...))
		body["run"] = id
		before := len(e.calls())
		page := e.tested("mine", body)
		if got := cameTo(page); got != want {
			t.Errorf("%s: it came to\n%s\nwant\n%s", name, got, want)
		}
		e.onlyRead(before)
		testMarksHold(t, page)
	}
	test("the same flow", jsonMap{}, `s0 plan done!; s0 done <run; s1 done yes <run; s2 done <run; s3 done <run; `+items+told, whole...)
	test("typed before it", answers("s0", saying(jsonMap{"message": "typed"}), "s1", jsonMap{"exit": "no"}, "x", saying(jsonMap{"hold": "all"})),
		`s0 plan done!; s0 done <typed; s1 done no <typed; s2 done <run; s3 done <run; s4 done!; s5 done; s5:1[1]/x done <typed; s5:1[1]/y done {"x":"all"}; `+
			`s5:1[2]/x done <typed; s5:1[2]/y done {"x":"all"}; s6 done {"x":"typed `+adminOne["preferred_username"].(string)+` done done 2"}; done`, whole...)
	test("a fact that is not the one any more", jsonMap{}, `s0 plan done!; s0 done <run; s1 done yes <run; s2 not-called; done`,
		queueing, ask, strings.Replace(wait, "t1", "t2", 1), inner, finding, each, say)
	test("a wait for another fact", jsonMap{}, `s0 plan done!; s0 done <run; s1 done yes <run; s2 not-called; done`,
		queueing, ask, strings.Replace(wait, "step.ended", "step.left", 1), inner, finding, each, say)
	test("another command", jsonMap{}, `s0 not-called; done`, held, ask, wait, inner, finding, each, tells("x"))

	// Of an answer only the beginning is kept: it is none, and that is said.
	e.exec(`UPDATE automation_run_texts t SET cut = true FROM automation_run_log l WHERE l.run = t.run AND l.number = t.number AND l.kind = 'answer' AND t.run = $1`, id)
	test("one that is cut", jsonMap{}, `s0 plan done!; s0 not-called cut; done`, whole...)
	e.exec(`UPDATE automation_run_texts SET cut = true WHERE part = 'input' AND run = $1`, id)
	e.refused(409, "cut", "POST", "/automations/own.mine/test", jsonMap{"run": id})
	if n := e.runs(); n != runs {
		t.Errorf("%d runs more", n-runs)
	}
}

// How a past run's call failed is an answer where the service said so, and none
// where the run itself was the reason.
func TestATestTakesHowAPastRunFailed(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	code := handFlow("mine", held+"next: s1\nfailed: s1\n", tells("{s0.reason}"))
	e.publishedCode("mine", code)
	e.running()
	e.saying(saidJSON(200, `{"errors":[{"message":"this title has no original","extensions":{"code":"NO_ORIGINAL"}}]}`))
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatal(got)
	}
	e.save("own.mine", code+"# tried\n")
	if got := cameTo(e.tested("mine", jsonMap{"run": id})); got != `s0 failed failed refused <run; s1 done {"x":"refused"}; done` {
		t.Errorf("refused: %s", got)
	}
	e.exec(`ALTER TABLE automation_run_log DISABLE TRIGGER USER`)
	e.exec(`UPDATE automation_run_log SET entry = replace(entry, '"reason":"refused"', '"reason":"value-missing"') WHERE run = $1 AND kind = 'exit'`, id)
	if got := cameTo(e.tested("mine", jsonMap{"run": id})); got != `s0 not-called; done` {
		t.Errorf("a value that was missing then: %s", got)
	}
}

// ─── what is refused ─────────────────────────────────────────────────────────

func TestWhatIsNotTested(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("other", handFlow("other", tells("x")))
	e.draft("mine", startingFlow("mine", everyStart, held, tells("x"), runsStep("own.other", "")))
	const test = "/automations/own.mine/test"
	e.refused(503, "unavailable", "POST", test, nil)
	e.tries()
	e.running()
	other := e.pressed("own.other", nil)
	e.ended(other)
	hand := func(more jsonMap) jsonMap { return merged(jsonMap{"start": "by-hand"}, more) }
	step := func(is jsonMap) jsonMap { return hand(answers("s0", is)) }
	e.refused(404, "no-automation", "POST", "/automations/own.none/test", nil)
	e.refused(404, "no-version", "POST", test, jsonMap{"version": 3})
	e.refused(409, "no-draft", "POST", "/automations/own.other/test", nil)
	e.refused(409, "changed-meanwhile", "POST", test, hand(jsonMap{"revision": 999}))
	e.refused(400, "start-needed", "POST", test, nil)
	e.refused(400, "no-start", "POST", test, jsonMap{"start": "none"})
	e.refused(404, "no-run", "POST", test, jsonMap{"run": strings.Repeat("0", 32)})
	e.refused(404, "no-run", "POST", test, jsonMap{"run": other})
	for name, body := range map[string]any{"a list": `[1]`, "a field there is none of": jsonMap{"flow": "x"}, "a run and an input": hand(jsonMap{"run": other, "input": jsonMap{}}),
		"a version and a revision": jsonMap{"version": 1, "revision": 1}, "a version under none": jsonMap{"version": -1}} {
		if rec := e.do(adminOne, "POST", test, body); rec.Code != 400 || !strings.Contains(rec.Body.String(), `"error":"body"`) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	for name, c := range map[string]struct {
		code string
		body jsonMap
	}{
		"an input it doesn't take":           {"not-declared", hand(jsonMap{"input": jsonMap{"none": "x"}})},
		"a needed one":                       {"value-missing", jsonMap{"start": "given"}},
		"another type":                       {"value", hand(jsonMap{"input": jsonMap{"title": 3}})},
		"a fact its start isn't for":         {"value", jsonMap{"start": "by-fact", "input": jsonMap{"state": "failed"}}},
		"a schedule gives nothing":           {"not-declared", jsonMap{"start": "timed", "input": jsonMap{"title": "x"}}},
		"a failure has no such field":        {"not-declared", jsonMap{"start": "fell", "input": jsonMap{"title": "x"}}},
		"nor a number":                       {"value", jsonMap{"start": "fell", "input": jsonMap{"run": 1}}},
		"an answer of a step there is none":  {"not-declared", hand(answers("s9", saying(1)))},
		"of one that tells":                  {"value", hand(answers("s1", saying(1)))},
		"with an exit too":                   {"value", step(jsonMap{"answer": 1, "exit": "failed"})},
		"an exit a call has not":             {"value", step(jsonMap{"exit": "yes"})},
		"a reason no service gives":          {"value", step(jsonMap{"exit": "failed", "reason": "value-missing"})},
		"a reason that is no code":           {"value", hand(answers("s2", jsonMap{"exit": "failed", "reason": "It didn't work"}))},
		"one that no automation ends with":   {"value", hand(answers("s2", jsonMap{"exit": "failed", "reason": "command-changed"}))},
		"a reason of one that is late":       {"value", step(jsonMap{"exit": "late", "reason": "refused"})},
		"the calls of one that is no script": {"value", step(jsonMap{"calls": []any{}})},
		"nothing":                            {"value", step(jsonMap{})},
	} {
		if rec := e.do(adminOne, "POST", test, c.body); rec.Code != 400 || !strings.Contains(rec.Body.String(), `"error":"`+c.code+`"`) {
			t.Errorf("%s: %d %s, want %s", name, rec.Code, rec.Body, c.code)
		}
	}
	// A typed answer over what a request takes is refused, and never cut.
	e.refused(413, "too-large", "POST", test, step(saying(strings.Repeat("x", 1<<20))))
	// A fact that doesn't meet its start says the page's word for it.
	if got := e.message("POST", test, jsonMap{"start": "by-fact", "input": jsonMap{"state": "failed"}}); got != "where: not met" {
		t.Errorf("a fact its start isn't for: %q", got)
	}
	if rec := e.do(nil, "POST", test, hand(nil)); rec.Code != 401 {
		t.Errorf("nobody tests: %d", rec.Code)
	}
	if n := e.count(`SELECT count(*) FROM automation_tests`); n != 0 {
		t.Errorf("%d tests of what is refused", n)
	}
	e.save("own.mine", "flow: [")
	if v := e.refused(422, "fault", "POST", test, nil); v["line"] == nil || v["code"] == nil {
		t.Errorf("a fault: %v", v)
	}
	// An automation's pass reads no test, whatever it may read of runs.
	e.save("own.mine", handFlow("mine", tells("x")))
	id := e.tested("mine", nil)["id"].(string)
	for _, target := range []string{"/automation-runs/" + id, "/automation-runs/" + id + "?step=s0:1"} {
		claims := passFor("portal automations run", "GET", target, "")
		claims.Sub, claims.Run = "own.other", other
		e.exec(`UPDATE automation_runs SET ended_at = NULL, state = 'running' WHERE id = $1`, other)
		if rec := sent(e.h, "GET", target, "", "Authorization", e.signed(claims)); rec.Code != 404 || !strings.Contains(rec.Body.String(), "no-run") {
			t.Errorf("a pass at %s: %d %s", target, rec.Code, rec.Body)
		}
	}
	for _, verb := range []string{"/again", "/answer"} {
		if rec := e.do(adminOne, "POST", "/automation-runs/"+id+verb, jsonMap{"step": "s0:1", "yes": true}); rec.Code != 404 && rec.Code != 400 {
			t.Errorf("%s: %d %s", verb, rec.Code, rec.Body)
		}
	}
	e.api.UseScripts(&saidScripts{says: noneRuns})
	e.refused(404, "no-run", "POST", "/automations/own.mine/try", jsonMap{"run": id, "step": "s0"})
	e.refused(409, "run-ended", "POST", "/automation-runs/"+id+"/stop", nil)
	e.api.cfg.AutomationsEnabled = false
	e.refused(409, "automations-off", "POST", test, nil)
	e.api.cfg.AutomationsEnabled = true
}

// ─── no run ──────────────────────────────────────────────────────────────────

// A test counts as no run: no table but its own three has another row after it,
// while the runner is at work beside it and another automation begins by every
// failure. One that is paused, that was never published and whose approval was
// withdrawn is tested all the same.
func TestATestCountsAsNoRun(t *testing.T) {
	e := newCallEnv(t)
	e.answersAll()
	e.tries()
	fails := handFlow("mine", finding, tells("told"), "kind: ask\ntitle: \"next: on\"\nshow:\n  n: seven\nyes: s3\nno: s3\n", runsStep("own.other", ""), "kind: end\noutcome: failed\nreason: refused\n")
	e.publishedCode("other", innerFlow("other", "", tells("x")))
	e.publishedCode("watches", startingFlow("watches", "  - id: fell\n    kind: failed\n    next: s0\n", tells("{start.run}")))
	e.publishedCode("paused", strings.Replace(fails, "title: mine", "title: paused", 1))
	e.must(200, "POST", "/automations/own.paused/pause", nil)
	e.publishedCode("withdrawn", strings.Replace(fails, "title: mine", "title: withdrawn", 1))
	e.must(200, "POST", "/automations/own.withdrawn/withdraw", nil)
	e.draft("mine", fails)
	said := logLines(t, nil)
	e.running()
	list := func() string {
		out := []string{}
		for _, x := range e.must(200, "GET", "/automations", nil)["automations"].([]any) {
			b, _ := json.Marshal(x)
			out = append(out, string(b))
		}
		return strings.Join(out, "\n")
	}
	eventually(t, "the facts have a place", func() bool { return e.count(`SELECT count(*) FROM automation_fact_places`) > 0 })
	lines, before := list(), tablesAsTheyAre(t, e.st)
	body := answers("s2", jsonMap{"exit": "yes"}, "s3", saying(jsonMap{"state": "done", "secret": "of the answer"}))
	for key, more := range map[string]jsonMap{"mine": nil, "paused": {"version": 1}, "withdrawn": {"version": 1}} {
		page := e.tested(key, merged(body, more))
		if got := cameTo(page); !strings.HasSuffix(got, "s4 failed refused; failed refused") {
			t.Errorf("%s came to %s", key, got)
		}
	}
	after := tablesAsTheyAre(t, e.st)
	for name, is := range after {
		if own := strings.HasPrefix(name, "automation_test"); own != (is != before[name]) {
			t.Errorf("the table %s was %s and is %s", name, before[name], is)
		}
	}
	if is := list(); is != lines {
		t.Errorf("the list was\n%s\nand is\n%s", lines, is)
	}
	if out := e.must(200, "GET", "/automations/own.paused/runs", nil); out["total"] != 0.0 {
		t.Errorf("its runs %v", out)
	}
	if s := said(); strings.Contains(s, "of the answer") || strings.Contains(s, "told") {
		t.Errorf("the log says %s", s)
	}
	id := e.pressed("own.other", nil)
	e.ended(id)
	if n := e.runs(); n != 1 {
		t.Errorf("%d runs, one of them pressed", n)
	}
}

// ─── how many, and how long ──────────────────────────────────────────────────

// gated has every search wait until release is called.
func (e *callEnv) gated() (release func()) {
	gate := make(chan struct{})
	e.saying(func(w http.ResponseWriter, c tookCall) {
		<-gate
		saidJSON(200, `{"data":{"done":{"total":3}}}`)(w, c)
	})
	release = sync.OnceFunc(func() { close(gate) })
	e.t.Cleanup(release)
	return release
}

// Each admin has one test at a time, and three go on in all, whichever portal-api
// has them. Who comes to it, reads it and stops it is any admin.
func TestTestsHaveTheirLimits(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	release := e.gated()
	e.draft("mine", handFlow("mine", finding, tells("old")))
	first := e.api
	const test = "/automations/own.mine/test"
	id := e.must(201, "POST", test, nil)["id"].(string)
	if v := e.refused(409, "test-goes-on", "POST", test, nil); v["id"] != id {
		t.Errorf("which one goes on: %v", v)
	}
	second := e.as(adminTwo, 201, "POST", test, nil)["id"].(string)

	// Another portal-api on the same database counts them too.
	e.restart()
	e.tries()
	if v := e.refused(409, "test-goes-on", "POST", test, nil); v["id"] != id {
		t.Errorf("which one goes on, by another: %v", v)
	}
	third := merged(adminOne, jsonMap{"sub": "the-third", "preferred_username": "third"})
	fourth := merged(adminOne, jsonMap{"sub": "the-fourth", "preferred_username": "fourth"})
	e.as(third, 201, "POST", test, nil)
	if out := e.as(fourth, 409, "POST", test, nil); out["error"] != "tests-full" {
		t.Errorf("a fourth: %v", out)
	}

	// The draft is changed while they go on: that is of the next one.
	e.save("own.mine", handFlow("mine", finding, tells("new")))
	// One is stopped through the other portal-api, by another admin.
	page := e.as(adminTwo, 200, "POST", "/automation-runs/"+id+"/stop", nil)
	if page["state"] != "stopped" || page["reason"] != "by-admin" || page["stoppedBy"] != adminTwo["preferred_username"] {
		t.Errorf("stopped: %v", page)
	}
	e.must(201, "POST", test, nil)
	release()
	if got := cameTo(e.testOver(second)); got != `s0 done!; s1 done {"x":"old"}; done` {
		t.Errorf("the second came to %s", got)
	}
	first.trials.Load().Close()
	e.api.trials.Load().Close()
	if got := cameTo(e.testOver(id)); !strings.HasSuffix(got, "stopped by-admin") || strings.Contains(got, "s1") {
		t.Errorf("the one that was stopped came to %s", got)
	}
	if n := e.count(`SELECT count(*) FROM automation_tests WHERE ended_at IS NULL`); n != 0 {
		t.Errorf("%d go on", n)
	}
}

// What ends a test but itself: its process stops, dies, or is switched off, and its
// automation goes.
func TestWhatEndsATest(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	release := e.gated()
	e.draft("mine", handFlow("mine", finding, held))
	const test = "/automations/own.mine/test"
	begin := func() string {
		t.Helper()
		before := len(e.calls())
		id := e.must(201, "POST", test, nil)["id"].(string)
		eventually(t, "it calls", func() bool { return len(e.calls()) == before+1 })
		return id
	}
	is := func(what, id, want string) {
		t.Helper()
		if got := cameTo(e.must(200, "GET", "/automation-runs/"+id+"?limit=100", nil)); !strings.HasSuffix(got, want) {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}

	id := begin()
	e.api.trials.Load().Close()
	is("the process stops", id, "; failed runner-stopped")
	e.refused(503, "unavailable", "POST", test, nil)

	// One that died is ended by whoever comes to it next: a page, a test, keeping.
	old := `UPDATE automation_tests SET held_at = clock_timestamp() - interval '61 seconds' WHERE id = $1`
	e.api.trials.Store(e.api.newTrials())
	id = begin()
	dead := e.api.trials.Load()
	e.exec(old, id)
	is("it died", id, "; failed runner-stopped")

	e.api.trials.Store(e.api.newTrials())
	id = begin()
	e.exec(old, id)
	next := begin()
	if next == id {
		t.Error("no other test")
	}
	is("it died, and another begins", id, "; failed runner-stopped")
	e.exec(old, next)
	if _, _, err := e.st.KeepRunLog(context.Background(), 90, nil); err != nil {
		t.Fatal(err)
	}
	is("it died, and what is kept is gone through", next, "; failed runner-stopped")

	// The switch, as one that boots with it off finds what goes on.
	id = begin()
	e.api.cfg.AutomationsEnabled = false
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.RunRuns(ctx)
	}()
	eventually(t, "it is ended", func() bool { return e.count(`SELECT count(*) FROM automation_tests WHERE ended_at IS NULL`) == 0 })
	cancel()
	<-done
	e.api.cfg.AutomationsEnabled = true
	is("it is switched off", id, "; stopped switched-off")

	// The automation goes: nothing more is called for it.
	e.draft("goes", handFlow("goes", finding, finding))
	before := len(e.calls())
	id = e.must(201, "POST", "/automations/own.goes/test", nil)["id"].(string)
	eventually(t, "it calls", func() bool { return len(e.calls()) == before+1 })
	e.exec(`UPDATE automations SET removed_at = now() WHERE name = 'own.goes'`)
	calls := len(e.calls())
	release()
	e.testOver(id)
	is("its automation goes", id, "failed removed")
	if n := len(e.calls()); n != calls {
		t.Errorf("%d calls after it", n-calls)
	}
	dead.Close()
	e.api.trials.Load().Close()
	if n := e.count(`SELECT count(*) FROM automation_test_log WHERE kind = 'end'`); n != e.count(`SELECT count(*) FROM automation_tests`) {
		t.Errorf("%d ends in the logs", n)
	}
}

// A test is there for a day after its end, and goes with its texts then.
func TestATestIsKeptForADay(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.draft("mine", handFlow("mine", tells("x")))
	old, young := e.tested("mine", nil)["id"].(string), e.tested("mine", nil)["id"].(string)
	keep := func() {
		t.Helper()
		if _, ran, err := e.st.KeepRunLog(context.Background(), 90, nil); err != nil || !ran {
			t.Fatal(ran, err)
		}
	}
	left := func() string {
		var is string
		if err := e.st.Pool().QueryRow(context.Background(), `SELECT (SELECT count(*) FROM automation_tests) || ' ' || (SELECT count(DISTINCT run) FROM automation_test_log)
			|| ' ' || (SELECT count(DISTINCT run) FROM automation_test_texts)`).Scan(&is); err != nil {
			t.Fatal(err)
		}
		return is
	}
	e.exec(`UPDATE automation_tests SET ended_at = clock_timestamp() - interval '23 hours 59 minutes'`)
	keep()
	if got := left(); got != "2 2 2" {
		t.Errorf("before the day is over: %s", got)
	}
	e.must(200, "GET", "/automation-runs/"+old, nil)
	e.exec(`UPDATE automation_tests SET ended_at = clock_timestamp() - interval '24 hours 1 minute' WHERE id = $1`, old)
	e.refused(404, "no-run", "GET", "/automation-runs/"+old, nil)
	keep()
	if got := left(); got != "1 1 1" {
		t.Errorf("after it: %s", got)
	}
	e.must(200, "GET", "/automation-runs/"+young, nil)
}

// An older portal-api beside this one knows no test: what it does to all the runs
// touches none, and it finds none; and one more that boots changes none.
func TestAnOlderPortalAPIBesideATest(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	release := e.gated()
	e.draft("mine", handFlow("mine", finding, tells("x")))
	id := e.must(201, "POST", "/automations/own.mine/test", nil)["id"].(string)
	eventually(t, "it calls", func() bool { return len(e.calls()) == 1 })
	ctx := context.Background()
	// It ends all runs as it is switched off, and stops, reads and lists by the
	// tables of the runs.
	if n, err := runner.EndAll(ctx, e.st, "switched-off"); err != nil || n != 0 {
		t.Errorf("it ended %d: %v", n, err)
	}
	if _, err := e.st.StopRun(ctx, id, "first"); err != store.ErrNotFound {
		t.Errorf("it stops it: %v", err)
	}
	if err := e.st.ReadAutomations(ctx, func(tx *store.AutomationTx) error { _, err := tx.ShownRun(id); return err }); err != store.ErrNotFound {
		t.Errorf("it shows it: %v", err)
	}
	if going, err := e.st.RunGoing(ctx, id, "own.mine"); err != nil || going {
		t.Errorf("it takes a run's pass for it: %v %v", going, err)
	}
	if err := e.st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	release()
	if got := cameTo(e.testOver(id)); got != `s0 done!; s1 done {"x":"x"}; done` {
		t.Errorf("it came to %s", got)
	}
}

// ─── the form of a fact ──────────────────────────────────────────────────────

// The palette carries the example a fact's schema brings, which the form of a test
// is filled with.
func TestThePaletteCarriesAFactsExample(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	for _, x := range e.must(200, "GET", "/automation-steps", nil)["facts"].([]any) {
		if got, _ := json.Marshal(x.(jsonMap)["example"]); string(got) != stepExample {
			t.Errorf("the example %s", got)
		}
	}
	for schema, want := range map[string]string{
		`{"example":{"a":1}}`:                                    `{"a":1}`,
		`{"examples":[{"a":2},{"a":3}]}`:                         `{"a":2}`,
		`{"examples":[],"example":{"a":4}}`:                      `{"a":4}`,
		`{"examples":[7]}`:                                       ``,
		`{"properties":{"a":{"examples":["x"]}}}`:                ``,
		`{"example":{"a":"` + strings.Repeat("x", 8<<10) + `"}}`: ``,
	} {
		is, ok := flow.ReadSchema([]byte(schema))
		if !ok || string(is.Example) != want {
			t.Errorf("%.60s: %s", schema, is.Example)
		}
	}
}

// A secret of a command is in no text of a test, whoever gave it.
func TestATestKeepsNoSecret(t *testing.T) {
	e := newCallEnv(t)
	e.tries()
	e.answersAll()
	e.draft("mine", handFlow("mine", "kind: action\ncommand: catalog link\n", "kind: action\ncommand: catalog rotate\n", tells("{s1.message}")))
	e.tested("mine", answers("s1", saying(jsonMap{"token": "typed-one", "message": "m"})))
	if n := e.count(`SELECT count(*) FROM automation_test_texts WHERE body LIKE '%hidden%' OR body LIKE '%typed-one%'`); n != 0 {
		t.Errorf("%d texts hold a secret", n)
	}
	if n := e.count(`SELECT count(*) FROM automation_test_texts`); n == 0 {
		t.Error("there are no texts")
	}
}
