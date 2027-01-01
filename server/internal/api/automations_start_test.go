package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
)

// A run is started by hand, read and stopped by portal-api's routes (sections
// What starts a run, The run log, A run's page and The automations' interface,
// R.C33). The fault to keep out: a run begun twice, or one of an automation
// that may not start.

// ─── what the tests share ────────────────────────────────────────────────────

// handFlow is a flow with a hand's start and the steps, each a step's lines.
func handFlow(title string, steps ...string) string {
	return startingFlow(title, "  - id: by-hand\n    kind: hand\n    next: s0\n", steps...)
}

// startingFlow is a flow with these starts; the steps are s0, s1 and on.
func startingFlow(title, starts string, steps ...string) string {
	var b strings.Builder
	b.WriteString("flow: 1\ntitle: " + title + "\n\nstarts:\n" + starts + "\nsteps:\n")
	for i, step := range steps {
		b.WriteString("  - id: s" + strconv.Itoa(i) + "\n    " + strings.ReplaceAll(strings.TrimRight(step, "\n"), "\n", "\n    ") + "\n")
		if i+1 < len(steps) && !strings.Contains(step, "next:") {
			b.WriteString("    next: s" + strconv.Itoa(i+1) + "\n")
		}
	}
	return b.String()
}

const (
	held   = "kind: action\ncommand: catalog hold\nwith:\n  id: \"t1\"\n"
	onHour = "kind: wait\nfor: 1h\n"
)

// pressed starts a run by hand and answers its id.
func (e *autoEnv) pressed(name string, body any) string {
	e.t.Helper()
	id, _ := e.must(201, "POST", "/automations/"+name+"/start", body)["id"].(string)
	if id == "" {
		e.t.Fatal("a start without a run")
	}
	return id
}

// count is how many rows a query counts.
func (e *autoEnv) count(query string, args ...any) (n int) {
	e.t.Helper()
	if err := e.st.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *autoEnv) runs() int {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM automation_runs`)
}

// eventually waits until is says so.
func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for began := time.Now(); !is(); time.Sleep(2 * time.Millisecond) {
		if time.Since(began) > 30*time.Second {
			t.Fatalf("30 seconds, and %s is not so", what)
		}
	}
}

// begun says that the run had a place.
func (e *autoEnv) begun(id string) bool {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND begun`, id) == 1
}

// logLines keeps what the process's log says until the test ends, and calls on
// for every line.
func logLines(t *testing.T, on func(line string)) func() string {
	t.Helper()
	var mu sync.Mutex
	var b bytes.Buffer
	was := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		b.Write(p)
		mu.Unlock()
		if on != nil {
			on(string(p))
		}
		return len(p), nil
	}))
	t.Cleanup(func() { log.SetOutput(was) })
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return b.String()
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// ─── refusals ────────────────────────────────────────────────────────────────

func TestRC33AStartByHandIsRefusedAsItsCauseSays(t *testing.T) {
	e := newCallEnv(t)
	start := func(name string) string { return "/automations/" + name + "/start" }

	e.refused(404, "no-automation", "POST", start("own.none"), nil)

	// Removed: one of the platform's that ships no more.
	e.ship("gone", handFlow("gone", held))
	e.must(200, "GET", "/automations", nil)
	e.approve("zaentrum.gone", 1)
	e.ship("gone", "")
	// An update starts portal-api again, here with the switch on.
	e.restart()

	// Not approved: a draft alone, and one whose approval is withdrawn.
	e.draft("sketch", handFlow("sketch", held))
	e.refused(409, "not-approved", "POST", start("own.sketch"), nil)
	e.publishedCode("back", handFlow("back", held))
	e.must(200, "POST", "/automations/own.back/withdraw", nil)
	e.refused(409, "not-approved", "POST", start("own.back"), nil)

	e.publishedCode("held", handFlow("held", held))
	e.must(200, "POST", "/automations/own.held/pause", nil)
	e.refused(409, "paused", "POST", start("own.held"), nil)

	// The switch is looked at before the pause, the approval before the switch,
	// and the removal before all.
	e.api.cfg.AutomationsEnabled = false
	e.publishedCode("free", handFlow("free", held))
	e.refused(409, "automations-off", "POST", start("own.free"), nil)
	e.refused(409, "automations-off", "POST", start("own.held"), nil)
	e.refused(409, "not-approved", "POST", start("own.back"), nil)
	e.refused(409, "removed", "POST", start("zaentrum.gone"), nil)
	e.api.cfg.AutomationsEnabled = true
	e.refused(409, "removed", "POST", start("zaentrum.gone"), nil)
	if n := e.runs(); n != 0 {
		t.Fatalf("%d runs of starts that were refused", n)
	}

	// A command declared otherwise since the approval.
	e.publishedCode("changed", handFlow("changed", held))
	e.catalog.serve(callCatalogWith("hold", jsonMap{"data": []string{"title", "log"}}))
	got := e.refused(409, "not-approved", "POST", start("own.changed"), nil)
	if b, _ := json.Marshal(got); string(b) != `{"commands":["catalog hold"]}` {
		t.Errorf("values %s", b)
	}
	e.catalog.serve(callCatalog())
	e.pressed("own.changed", nil)
}

// callCatalogWith is callCatalog with one command declared otherwise.
func callCatalogWith(name string, fields jsonMap) jsonMap {
	d := callCatalog()
	for _, c := range d["commands"].([]jsonMap) {
		if c["name"] == name {
			for k, v := range fields {
				c[k] = v
			}
		}
	}
	return d
}

func TestRC33TheStartThatIsPressed(t *testing.T) {
	e := newCallEnv(t)
	cron := "  - id: nightly\n    kind: schedule\n    cron: 0 3 * * *\n    next: s0\n"
	e.publishedCode("timed", startingFlow("timed", cron, held))
	e.refused(409, "no-hand-start", "POST", "/automations/own.timed/start", nil)

	two := "  - id: all\n    kind: hand\n    title: everything\n    next: s0\n" + cron + "  - id: one\n    kind: hand\n    next: s0\n"
	e.publishedCode("two", startingFlow("two", two, held))
	got := e.refused(400, "start-needed", "POST", "/automations/own.two/start", nil)
	if b, _ := json.Marshal(got); string(b) != `{"starts":[{"id":"all","title":"everything"},{"id":"one","title":""}]}` {
		t.Errorf("values %s", b)
	}
	for _, id := range []string{"none", "nightly"} {
		if v := e.refused(400, "no-start", "POST", "/automations/own.two/start", jsonMap{"start": id}); v["start"] != id {
			t.Errorf("values %v", v)
		}
	}
	if n := e.runs(); n != 0 {
		t.Fatalf("%d runs of starts that were refused", n)
	}
	out := e.must(201, "POST", "/automations/own.two/start", jsonMap{"start": "one"})
	if out["start"] != "one" || out["startKind"] != "hand" || out["startedBy"] != adminOne["preferred_username"] {
		t.Errorf("the run: %v", out)
	}
}

// taking is a hand's start that takes a value of each type.
const taking = `  - id: by-hand
    kind: hand
    next: s0
    takes:
      - name: count
        label: count
        type: int
        least: 1
        most: 10
      - name: share
        label: share
        type: percent
        default: 50
      - name: after
        label: after
        type: duration
        default: 1h
      - name: at
        label: at
        type: time
        default: "03:00"
      - name: deep
        label: deep
        type: bool
        default: false
      - name: mode
        label: mode
        type: choice
        values: [some, all]
        default: some
      - name: note
        label: note
        type: text
        default: ""
`

func TestRC33WhatAStartIsGiven(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("takes", startingFlow("takes", taking, held))
	const start = "/automations/own.takes/start"
	input := func(v jsonMap) jsonMap { return jsonMap{"input": v} }
	for name, c := range map[string]struct {
		body        any
		code, input string
	}{
		"one the start doesn't take":          {input(jsonMap{"count": 1, "other": 1}), "not-declared", "other"},
		"undeclared goes before missing":      {input(jsonMap{"other": 1}), "not-declared", "other"},
		"one that is needed":                  {input(jsonMap{}), "value-missing", "count"},
		"nothing at all":                      {nil, "value-missing", "count"},
		"null is not given":                   {input(jsonMap{"count": nil}), "value-missing", "count"},
		"missing goes before a wrong type":    {input(jsonMap{"deep": "yes"}), "value-missing", "count"},
		"a text for a number":                 {input(jsonMap{"count": "3"}), "value", "count"},
		"a part of a number":                  {input(jsonMap{"count": 1.5}), "value", "count"},
		"past the range":                      {input(jsonMap{"count": 11}), "value", "count"},
		"under the range":                     {input(jsonMap{"count": 0}), "value", "count"},
		"a wrong type goes before the limits": {input(jsonMap{"count": 11, "deep": "yes"}), "value", "deep"},
		"past a hundred percent":              {input(jsonMap{"count": 1, "share": 101}), "value", "share"},
		"no duration":                         {input(jsonMap{"count": 1, "after": "soon"}), "value", "after"},
		"no time":                             {input(jsonMap{"count": 1, "at": "3 o'clock"}), "value", "at"},
		"no choice":                           {input(jsonMap{"count": 1, "mode": "most"}), "value", "mode"},
		"a list":                              {input(jsonMap{"count": 1, "mode": []any{"all"}}), "value", "mode"},
		"a text of two lines":                 {input(jsonMap{"count": 1, "note": "a\nb"}), "value", "note"},
		"a long text":                         {input(jsonMap{"count": 1, "note": strings.Repeat("a", 201)}), "value", "note"},
		"a number past what a number holds":   {`{"input": {"count": 1e400}}`, "value", "count"},
		"set: one the start doesn't take":     {jsonMap{"set": []string{"count=1", "other=1"}}, "not-declared", "other"},
		"set: no number":                      {jsonMap{"set": []string{"count=many"}}, "value", "count"},
		"set: no yes or no":                   {jsonMap{"set": []string{"count=1", "deep=yes"}}, "value", "deep"},
		"set: without a value":                {jsonMap{"set": []string{"count"}}, "body", ""},
		"set: twice":                          {jsonMap{"set": []string{"count=1", "count=2"}}, "body", ""},
		"set and input":                       {jsonMap{"set": []string{"count=1"}, "input": jsonMap{}}, "body", ""},
		"a field there is none of":            {jsonMap{"inputs": jsonMap{}}, "body", ""},
		"a body that is none":                 {`[1]`, "body", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e.t = t
			v := e.refused(400, c.code, "POST", start, c.body)
			if got, _ := v["input"].(string); got != c.input {
				t.Errorf("values %v, want the input %q", v, c.input)
			}
			if c.code == "value" && c.input == "count" && (v["least"] != 1.0 || v["most"] != 10.0) {
				t.Errorf("values %v", v)
			}
		})
	}
	e.t = t
	if n := e.runs(); n != 0 {
		t.Fatalf("%d runs of starts that were refused", n)
	}
	// What is kept is what was given and the defaults of the rest.
	held := func(id, want string) {
		t.Helper()
		got := e.must(200, "GET", "/automation-runs/"+id, nil)["input"].(jsonMap)["text"]
		if got != want {
			t.Errorf("kept %s, want %s", got, want)
		}
	}
	held(e.pressed("own.takes", input(jsonMap{"count": 3})),
		`{"after":"1h","at":"03:00","count":3,"deep":false,"mode":"some","note":"","share":50}`)
	held(e.pressed("own.takes", jsonMap{"set": []string{"count=10", "deep=true", "note=a=b", "mode=all", "share=0", "after=2d", "at=23:59"}}),
		`{"after":"2d","at":"23:59","count":10,"deep":true,"mode":"all","note":"a=b","share":0}`)

	// A whole number keeps its digits, and one a number can't hold exactly is
	// refused.
	e.publishedCode("long", startingFlow("long", "  - id: by-hand\n    kind: hand\n    next: s0\n    takes:\n      - name: n\n        label: n\n        type: int\n", "kind: end\noutcome: done\n"))
	held(e.pressed("own.long", `{"input": {"n": 9007199254740991}}`), `{"n":9007199254740991}`)
	held(e.pressed("own.long", `{"input": {"n": 100000000000000000e-11}}`), `{"n":1000000}`)
	for _, n := range []string{"9007199254740993", "-9007199254740992", "1e300"} {
		e.refused(400, "value", "POST", "/automations/own.long/start", `{"input": {"n": `+n+`}}`)
	}
}

// ─── the run it makes ────────────────────────────────────────────────────────

// A press makes the run a schedule's time makes: past at-once it waits for its
// place, and past those that may wait it is a run that failed. The runner that
// is told begins it at once, another within its look.
func TestRC33ARunPressedBeginsAtOnce(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	said := logLines(t, nil)
	e.running()
	first := e.pressed("own.mine", nil)
	if got := e.ended(first); got != "done" {
		t.Fatalf("ended %s", got)
	}
	eventually(t, "the line of the end", func() bool {
		return strings.Contains(said(), "run "+first+" of own.mine ended: done")
	})
	if !strings.Contains(said(), "run "+first+" of own.mine, version 1, begins by by-hand") {
		t.Errorf("the log: %s", said())
	}
	took := func(press *callEnv) (worst time.Duration) {
		for range 3 {
			began := time.Now()
			id := press.pressed("own.mine", nil)
			eventually(t, "the run is begun", func() bool { return press.begun(id) })
			worst = max(worst, time.Since(began))
			if got := press.ended(id); got != "done" {
				t.Fatalf("ended %s", got)
			}
		}
		return worst
	}
	told := took(e)
	// Another portal-api, without a runner of its own.
	other := &callEnv{autoEnv: &autoEnv{t: t, st: e.st, iss: e.iss, catalog: e.catalog, addon: e.addon, shipped: e.shipped, now: e.now},
		keyFile: e.keyFile}
	other.restart()
	found := took(other)
	t.Logf("from the press to the run's place: %s in the portal-api that runs it, %s by another's look", told, found)
	if told > 2*time.Second {
		t.Errorf("the runner that was told took %s", told)
	}
	if found > 8*time.Second {
		t.Errorf("the other runner took %s", found)
	}
}

func TestRC33PastAtOnceItWaitsAndPastTheMostItFails(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	said := logLines(t, nil)
	first := e.must(201, "POST", "/automations/own.mine/start", nil)
	second := e.must(201, "POST", "/automations/own.mine/start", nil)
	for _, run := range []jsonMap{first, second} {
		if run["state"] != "waiting" || run["waitsFor"] != "place" {
			t.Errorf("without a place: %v", run)
		}
	}
	// 9999 wait, and one more may.
	e.exec(`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, waits_for, asked_at)
		SELECT 'w' || g, automation, version, approval, flow, at_once, start, began_at, 1, state, waits_for, asked_at
		FROM automation_runs, generate_series(1, $2) g WHERE id = $1`, first["id"], 9_999-2)
	if run := e.must(201, "POST", "/automations/own.mine/start", nil); run["state"] != "waiting" {
		t.Fatalf("the ten thousandth: %v", run)
	}
	run := e.must(201, "POST", "/automations/own.mine/start", nil)
	if run["state"] != "failed" || run["reason"] != "over-limit" || run["ended"] == nil {
		t.Fatalf("one past those that may wait: %v", run)
	}
	want := "run " + run["id"].(string) + " of own.mine ended: failed, over-limit"
	if !strings.Contains(said(), want) {
		t.Errorf("no line %q in the log", want)
	}
}

// A secret is in no answer of a run: not in what a service answered, and not in
// its sentence of a refusal.
func TestRC33ARunHoldsNoSecret(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("linked", handFlow("linked", "kind: action\ncommand: catalog link\n"))
	const secret = "hunter2-hunter2"
	refuse := atomic.Bool{}
	e.saying(func(w http.ResponseWriter, _ tookCall) {
		if refuse.Load() {
			_, _ = w.Write([]byte(`{"errors":[{"message":"token ` + secret + ` is spent","extensions":{"code":"SPENT"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"done":{"url":"u","token":"` + secret + `"}}}`))
	})
	e.running()
	for i, want := range []string{"done", "failed refused"} {
		refuse.Store(i == 1)
		id := e.pressed("own.linked", nil)
		if got := e.ended(id); got != want {
			t.Fatalf("ended %s", got)
		}
		rec := e.do(adminOne, "GET", "/automation-runs/"+id, nil)
		if strings.Contains(rec.Body.String(), secret) || !strings.Contains(rec.Body.String(), `"command":"catalog link"`) {
			t.Errorf("the run: %s", rec.Body)
		}
	}
}

// ─── the runs of one, and stopping ───────────────────────────────────────────

func TestRC33TheRunsOfAnAutomationAndItsLastAndNext(t *testing.T) {
	e := newCallEnv(t)
	const cron = "  - id: nightly\n    kind: schedule\n    cron: 0 3 * * *\n    next: s0\n  - id: noon\n    kind: schedule\n    cron: 0 12 * * *\n    next: s0\n  - id: by-hand\n    kind: hand\n    next: s0\n"
	code := startingFlow("mine", cron, held)
	row := func() (last jsonMap, next any) {
		t.Helper()
		r := e.row("own.mine")
		doc := e.must(200, "GET", "/automations/own.mine", nil)
		a, _ := json.Marshal([]any{r["lastRun"], r["nextRun"]})
		b, _ := json.Marshal([]any{doc["lastRun"], doc["nextRun"]})
		if string(a) != string(b) {
			t.Errorf("the list says %s, the page %s", a, b)
		}
		last, _ = r["lastRun"].(jsonMap)
		return last, r["nextRun"]
	}
	e.draft("mine", code)
	if last, next := row(); last != nil || next != nil {
		t.Errorf("a draft: %v %v", last, next)
	}
	e.publish("own.mine")
	// The API's clock says 09:00: noon comes before three.
	if last, next := row(); last != nil || next != "2026-03-01T12:00:00Z" {
		t.Errorf("on: %v %v", last, next)
	}
	if got := e.must(200, "GET", "/automations/own.mine/runs", nil); got["total"] != 0.0 || len(got["runs"].([]any)) != 0 {
		t.Errorf("no runs: %v", got)
	}
	ids := []string{}
	for range 3 {
		ids = append(ids, e.pressed("own.mine", jsonMap{"start": "by-hand"}))
	}
	if last, _ := row(); last["id"] != ids[2] || last["state"] != "waiting" || last["ended"] != nil {
		t.Errorf("the last: %v", last)
	}
	listed := func(query string) (got []string, total float64) {
		t.Helper()
		out := e.must(200, "GET", "/automations/own.mine/runs"+query, nil)
		for _, x := range out["runs"].([]any) {
			got = append(got, x.(jsonMap)["id"].(string))
		}
		return got, out["total"].(float64)
	}
	for query, want := range map[string][]string{"": {ids[2], ids[1], ids[0]}, "?limit=2": {ids[2], ids[1]},
		"?limit=2&offset=2": {ids[0]}, "?offset=3": nil} {
		if got, total := listed(query); !slices.Equal(got, want) || total != 3 {
			t.Errorf("%q: %v of %v, want %v", query, got, total, want)
		}
	}
	e.must(200, "POST", "/automations/own.mine/pause", nil)
	if _, next := row(); next != nil {
		t.Errorf("paused: %v", next)
	}
	e.must(200, "POST", "/automations/own.mine/resume", nil)
	e.api.cfg.AutomationsEnabled = false
	if _, next := row(); next != nil {
		t.Errorf("off: %v", next)
	}
	e.api.cfg.AutomationsEnabled = true
	e.must(200, "POST", "/automations/own.mine/withdraw", nil)
	if last, next := row(); next != nil || last["id"] != ids[2] {
		t.Errorf("withdrawn: %v %v", last, next)
	}

	// Removed: its runs are answered as long as they are kept, and one made
	// anew under the name has none of them.
	e.must(204, "DELETE", "/automations/own.mine", nil)
	if got, total := listed(""); total != 3 || len(got) != 3 {
		t.Errorf("of a removed one: %v", got)
	}
	e.draft("mine", code)
	e.publish("own.mine")
	if last, _ := row(); last != nil {
		t.Errorf("made anew: %v", last)
	}
	if got, total := listed(""); total != 0 || got != nil {
		t.Errorf("made anew: %v", got)
	}
	e.refused(404, "no-automation", "GET", "/automations/own.never/runs", nil)
}

func TestRC33ARunIsStopped(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held, onHour))
	e.publishedCode("short", handFlow("short", held))
	e.refused(404, "no-run", "POST", "/automation-runs/0123456789abcdef/stop", nil)
	e.refused(404, "no-run", "GET", "/automation-runs/0123456789abcdef", nil)

	stop := e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "it waits for the hour", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	stop()
	// Who stopped it is said at once; its state changes as it ends.
	out := e.must(200, "POST", "/automation-runs/"+id+"/stop", nil)
	first, _ := out["stoppedBy"].(string)
	if first == "" || out["state"] != "waiting" {
		t.Fatalf("stopped: %v", out)
	}
	second := e.as(adminTwo, 200, "POST", "/automation-runs/"+id+"/stop", nil)
	if second["stoppedBy"] != first || second["stoppedAt"] != out["stoppedAt"] {
		t.Errorf("a second stop: %v", second)
	}
	e.running()
	if got := e.ended(id); got != "stopped by-admin" {
		t.Fatalf("ended %s", got)
	}
	v := e.refused(409, "run-ended", "POST", "/automation-runs/"+id+"/stop", nil)
	if v["state"] != "stopped" || v["reason"] != "by-admin" {
		t.Errorf("values %v", v)
	}
	done := e.pressed("own.short", nil)
	e.ended(done)
	if v := e.refused(409, "run-ended", "POST", "/automation-runs/"+done+"/stop", nil); v["state"] != "done" {
		t.Errorf("values %v", v)
	}
	if n := e.count(`SELECT count(*) FROM automation_run_stops WHERE run = $1`, done); n != 0 {
		t.Errorf("a stop is kept of a run that had ended")
	}
}

// A start in one portal-api is seen, read and stopped in another, whose runner
// does the work.
func TestRC33TwoPortalApis(t *testing.T) {
	one := newCallEnv(t)
	one.publishedCode("mine", handFlow("mine", held, onHour))
	two := &callEnv{autoEnv: &autoEnv{t: t, st: one.st, iss: one.iss, catalog: one.catalog, addon: one.addon, shipped: one.shipped,
		now: one.now}, keyFile: one.keyFile}
	two.restart()
	two.running()

	id := one.pressed("own.mine", nil)
	eventually(t, "the other's runner has it wait", func() bool {
		return two.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	for name, e := range map[string]*callEnv{"one": one, "two": two} {
		run := e.must(200, "GET", "/automation-runs/"+id, nil)
		list := e.must(200, "GET", "/automations/own.mine/runs", nil)
		if run["state"] != "waiting" || run["waitsFor"] != "clock" || list["total"] != 1.0 {
			t.Errorf("%s reads %v, %v", name, run, list["total"])
		}
	}
	began := time.Now()
	one.must(200, "POST", "/automation-runs/"+id+"/stop", nil)
	if got := two.ended(id); got != "stopped by-admin" {
		t.Fatalf("ended %s", got)
	}
	t.Logf("a stop in the other portal-api ended the run after %s", time.Since(began))
}

// Switched off, the runs are read and stopped and an automation is paused as
// with the runner on. A start and a resume are refused and do nothing: not the
// pause of a copy's original either, which its first resume would set.
func TestRC33SwitchedOffTheRunsAreReadAndStopped(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	e.publishedCode("other", handFlow("other", held))
	e.must(201, "POST", "/automations/own.mine/copy", jsonMap{"title": "twin", "key": "twin"})
	e.publish("own.twin")
	e.must(200, "POST", "/automations/own.other/pause", nil)
	id := e.pressed("own.mine", nil)
	answers := func() (out []string) {
		for _, target := range []string{"/automations/own.mine/runs", "/automation-runs/" + id} {
			rec := e.do(adminOne, "GET", target, nil)
			out = append(out, strconv.Itoa(rec.Code)+rec.Body.String())
		}
		return out
	}
	on := answers()
	e.api.cfg.AutomationsEnabled = false
	if off := answers(); !slices.Equal(on, off) {
		t.Errorf("on %v\noff %v", on, off)
	}
	runs := e.runs()
	e.refused(409, "automations-off", "POST", "/automations/own.mine/start", nil)
	if n := e.runs(); n != runs {
		t.Errorf("a start switched off: %d runs became %d", runs, n)
	}
	e.refused(409, "automations-off", "POST", "/automations/own.other/resume", nil)
	e.refused(409, "automations-off", "POST", "/automations/own.twin/resume", jsonMap{"pauseOriginal": true})
	for name, want := range map[string]int{"own.other": 1, "own.mine": 0} {
		if got := e.must(200, "GET", "/automations/"+name, nil)["pausedBy"].([]any); len(got) != want {
			t.Errorf("%s is paused by %v after a resume that was refused", name, got)
		}
	}
	if got := e.must(200, "POST", "/automations/own.mine/pause", nil)["state"]; got != "paused" {
		t.Errorf("a pause switched off: %v", got)
	}
	e.must(200, "POST", "/automation-runs/"+id+"/stop", nil)
}

// ─── who may ─────────────────────────────────────────────────────────────────

func TestRC33WhoStartsReadsAndStopsRuns(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	e.publishedCode("other", handFlow("other", held))
	// The run that reads is one of own.mine; another of it has been stopped.
	going, stopped, others := e.pressed("own.mine", nil), e.pressed("own.mine", nil), e.pressed("own.other", nil)
	e.must(200, "POST", "/automation-runs/"+stopped+"/stop", nil)
	e.exec(`UPDATE automation_runs SET state = 'stopped', reason = 'by-admin', ended_at = now(), waits_for = '' WHERE id = $1`, stopped)

	routes := []struct {
		method, target, command string
		admin                   int
		pass                    int // of a run that goes on
	}{
		{"POST", "/automations/own.other/start", "portal automations start", 201, 403},
		{"GET", "/automations/own.other/runs", "portal automations runs", 200, 200},
		{"GET", "/automation-runs/" + others, "portal automations run", 200, 200},
		{"POST", "/automation-runs/" + others + "/stop", "portal automations stop", 200, 403},
	}
	passed := func(run, command, method, target string) (int, string) {
		t.Helper()
		claims := passFor(command, method, target, "")
		claims.Run = run
		rec := sent(e.h, method, target, "", "Authorization", e.signed(claims), keyHeader, claims.Run+"/s0:1/1")
		return rec.Code, rec.Body.String()
	}
	for _, r := range routes {
		before := e.runs()
		if rec := e.do(nil, r.method, r.target, nil); rec.Code != 401 {
			t.Errorf("%s %s of nobody: %d", r.method, r.target, rec.Code)
		}
		if rec := e.do(authtest.Person("zaentrum-web", "third"), r.method, r.target, nil); rec.Code != 403 {
			t.Errorf("%s %s of a person: %d", r.method, r.target, rec.Code)
		}
		code, body := passed(going, r.command, r.method, r.target)
		if code != r.pass || r.pass == 403 && !strings.Contains(body, `"refused"`) {
			t.Errorf("%s %s of a pass: %d %s", r.method, r.target, code, body)
		}
		if r.pass == 200 {
			if strings.Contains(body, "startedBy\":") || strings.Contains(body, "stoppedBy") {
				t.Errorf("%s %s names a person to a pass: %s", r.method, r.target, body)
			}
			// The pass of a run that is stopped, of one there is none of, and of
			// another automation's.
			for _, run := range []string{stopped, "0123456789abcdef", others} {
				if code, body := passed(run, r.command, r.method, r.target); code != 403 || !strings.Contains(body, `"refused"`) {
					t.Errorf("%s %s with the pass of run %s: %d %s", r.method, r.target, run, code, body)
				}
			}
		} else if code, _ := passed(stopped, r.command, r.method, r.target); code != 403 {
			t.Errorf("%s %s with the pass of a stopped run: %d", r.method, r.target, code)
		}
		if n := e.runs(); n != before {
			t.Fatalf("%s %s: %d runs became %d", r.method, r.target, before, n)
		}
		if rec := e.do(adminOne, r.method, r.target, nil); rec.Code != r.admin {
			t.Errorf("%s %s of an admin: %d %s", r.method, r.target, rec.Code, rec.Body)
		}
	}
	// A repeat of an older run's call is made by the run beside it, which has to
	// go on.
	for run, want := range map[string]int{going: 200, stopped: 403} {
		target := "/automations/own.other/runs"
		claims := passFor("portal automations runs", "GET", target, "")
		claims.Run, claims.Again = stopped, run
		if rec := sent(e.h, "GET", target, "", "Authorization", e.signed(claims)); rec.Code != want {
			t.Errorf("made by %s: %d %s", run, rec.Code, rec.Body)
		}
	}
}

// An automation reads an automation's runs by portal-api's own command, and no
// person's name comes with it.
func TestRC33AnAutomationReadsRunsByItsCommand(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("other", handFlow("other", held))
	other := e.pressed("own.other", nil)
	e.publishedCode("reads", handFlow("reads", "kind: action\ncommand: portal automations runs\nwith:\n  name: own.other\n"))
	e.running()
	id := e.pressed("own.reads", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s: %v", got, e.must(200, "GET", "/automation-runs/"+id, nil))
	}
	answer := e.must(200, "GET", "/automation-runs/"+id, nil)["steps"].([]any)[0].(jsonMap)["answer"].(jsonMap)["text"].(string)
	if !strings.Contains(answer, other) || strings.Contains(answer, `"startedBy":`) {
		t.Errorf("read %s", answer)
	}
}

// ─── what a command says ─────────────────────────────────────────────────────

// The commands are declared as the others are, whatever the switch says, and
// what their output names is in what the routes answer.
func TestRC33TheCommandsOfRuns(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held, onHour))
	e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "it waits", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	e.must(200, "POST", "/automation-runs/"+id+"/stop", nil)
	e.ended(id)
	page := e.must(200, "GET", "/automation-runs/"+id, nil)
	list := e.must(200, "GET", "/automations/own.mine/runs", nil)

	declared := map[string]Command{}
	for _, c := range runCommands() {
		declared[c.Name] = c
	}
	type part struct {
		Items  string `json:"items"`
		Fields []struct {
			Path string `json:"path"`
		} `json:"fields"`
		Columns []struct {
			Path string `json:"path"`
		} `json:"columns"`
	}
	for name, answer := range map[string]jsonMap{"automations runs": list, "automations run": page, "automations start": page,
		"automations stop": page, "automations answer": page} {
		var out struct {
			part
			Sections []part `json:"sections"`
		}
		if err := json.Unmarshal(declared[name].Output, &out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, p := range append(out.Sections, out.part) {
			for _, f := range p.Fields {
				// waits for, until and progress are there where the run has them.
				if _, there := answer[f.Path]; !there && !slices.Contains([]string{"waitsFor", "until", "progressText"}, f.Path) {
					t.Errorf("%s: the answer has no %q", name, f.Path)
				}
			}
			if len(p.Columns) == 0 {
				continue
			}
			items, _ := answer[p.Items].([]any)
			for _, col := range p.Columns {
				if !slices.ContainsFunc(items, func(x any) bool { _, there := x.(jsonMap)[col.Path]; return there }) &&
					col.Path != "progressText" && col.Path != "answerLine" {
					t.Errorf("%s: no item of %q has %q", name, p.Items, col.Path)
				}
			}
		}
	}
	names := func() (out []string) {
		invalidateDiscovery()
		rec := sent(e.h, "GET", "/cli/discovery?capabilityVersion=2", "")
		var doc struct {
			Services []struct {
				Service  string `json:"service"`
				Commands []struct {
					Name string `json:"name"`
				} `json:"commands"`
			} `json:"services"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); rec.Code != 200 || err != nil {
			t.Fatalf("%v: %d %s", err, rec.Code, rec.Body)
		}
		for _, d := range doc.Services {
			for _, c := range d.Commands {
				if d.Service == "portal" && strings.HasPrefix(c.Name, "automations ") {
					out = append(out, c.Name)
				}
			}
		}
		return out
	}
	// A run's steps are paged by what the answer says, not by a count of rows,
	// and one step is named by its path.
	one := declared["automations run"]
	if got := string(one.Page); got != `{"cursor":"offset","default":50,"max":100,"next":"next","size":"limit"}` ||
		!slices.ContainsFunc(one.Params, func(p Param) bool { return p.Name == "step" && p.In == "query" && !p.Required }) {
		t.Errorf("automations run pages by %s, with %v", got, one.Params)
	}
	want := []string{"automations pause", "automations resume", "automations runs", "automations run", "automations start", "automations stop",
		"automations answer", "automations show", "automations versions", "automations notices", "automations switch", "automations import",
		"automations withdraw", "automations copy", "automations resume-restored", "automations remove", "automations set", "automations again",
		"automations notices read", "automations notices read-all"}
	if got := names(); !slices.Equal(got, want) {
		t.Errorf("declared: %v", got)
	}
	e.api.cfg.AutomationsEnabled = false
	if got := names(); !slices.Equal(got, want) {
		t.Errorf("declared while off: %v", got)
	}
}
