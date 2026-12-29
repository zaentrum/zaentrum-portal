package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What a run is started with, how a page of its steps is read, and who reads it
// (sections What starts a run, A run's page and What an automation acts as,
// R.C33).

// ─── what a start keeps ──────────────────────────────────────────────────────

// The run goes by the parameters' values as they are when it is pressed, and by
// what the approval kept of its commands: what one command answers goes into a
// command of another service only as far as that says so.
func TestRC33APressedRunKeepsWhatItGoesBy(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("other", handFlow("other", held))
	code := strings.Replace(handFlow("mine",
		"kind: action\ncommand: catalog find\nwith:\n  search: \"new\"\n  limit: \"{setting.batch}\"\n",
		"kind: action\ncommand: portal automations runs\nwith:\n  name: own.other\n  limit: \"{s0.total}\"\n"),
		"\nstarts:", "\nparameters:\n  - name: batch\n    label: batch\n    type: int\n    default: 20\n\nstarts:", 1)
	e.publishedCode("mine", code)
	e.must(200, "PATCH", "/automations/own.mine/settings", jsonMap{"parameters": jsonMap{"batch": 7}})
	e.saying(func(w http.ResponseWriter, _ tookCall) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"done":{"total":3}}}`))
	})
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("ended %s: %v", got, e.must(200, "GET", "/automation-runs/"+id, nil))
	}
	if calls := e.calls(); len(calls) != 1 || !strings.Contains(calls[0].body, `"limit":7`) {
		t.Errorf("called with %v", calls)
	}
}

// The parameters' values of a run are kept with it and are on no page: they are
// not read for one.
func TestRC33ParametersAreNotReadForAPage(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	var texts []store.ShownText
	if err := e.st.ReadAutomations(context.Background(), func(tx *store.AutomationTx) (err error) {
		texts, err = tx.RunTexts(id, []int{1}, 100, 100)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(texts) != 1 || texts[0].Part != "input" {
		t.Errorf("read %+v", texts)
	}
}

// ─── stopping ────────────────────────────────────────────────────────────────

// A stop with its key is answered as it was answered the first time, though the
// run has ended since; without one it finds the run ended.
func TestRC33AStopSentAgainIsAnsweredAsBefore(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", onHour))
	e.running()
	id := e.pressed("own.mine", nil)
	stop := func(headers ...string) (int, string) {
		t.Helper()
		headers = append(headers, "Authorization", "Bearer "+e.iss.Token(t, adminOne))
		rec := sent(e.h, "POST", "/automation-runs/"+id+"/stop", "", headers...)
		return rec.Code, rec.Body.String()
	}
	code, first := stop(keyHeader, "press-1")
	if code != 200 {
		t.Fatalf("%d %s", code, first)
	}
	e.ended(id)
	if code, again := stop(keyHeader, "press-1"); code != 200 || again != first {
		t.Errorf("sent again: %d %s, the first %s", code, again, first)
	}
	if code, body := stop(); code != 409 || !strings.Contains(body, "run-ended") {
		t.Errorf("another: %d %s", code, body)
	}
}

// The portal-api that keeps a stop ends the run at once where its runner holds
// it: it does not wait for its next look.
func TestRC33AStopIsSeenAtOnce(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", onHour))
	e.running()
	var worst time.Duration
	for range 3 {
		id := e.pressed("own.mine", nil)
		eventually(t, "it waits for the hour", func() bool {
			return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
		})
		began := time.Now()
		e.must(200, "POST", "/automation-runs/"+id+"/stop", nil)
		if got := e.ended(id); got != "stopped by-admin" {
			t.Fatalf("ended %s", got)
		}
		worst = max(worst, time.Since(began))
	}
	t.Logf("from a stop to the run's end, in the portal-api that runs it: %s", worst)
	if worst > 2*time.Second {
		t.Errorf("a stop took %s", worst)
	}
}

// ─── the pages ───────────────────────────────────────────────────────────────

// stepsOf writes a run's log as n times the step s0 would: each time with what
// it was given, the plan of its call, the request and the answer, all the text.
func (e *callEnv) stepsOf(id string, n int, text string) {
	e.t.Helper()
	e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		SELECT $1, 1 + (v - 1) * 4 + k, now(), (ARRAY['step', 'call', 'answer', 'exit'])[k], 0,
			json_build_object('path', 's0:' || v, 'step', CASE k WHEN 1 THEN 's0' END, 'call', CASE WHEN k IN (2, 3) THEN 1 END,
				'came', CASE k WHEN 3 THEN 'answered' END, 'exit', CASE k WHEN 4 THEN 'next' END)::text
		FROM generate_series(1, $2::int) v, generate_series(1, 4) k`, id, n)
	e.exec(`INSERT INTO automation_run_texts (run, number, part, size, body)
		SELECT $1, 1 + (v - 1) * 4 + t.k, t.part, octet_length($3), $3 FROM generate_series(1, $2::int) v,
			(VALUES (1, 'given'), (2, 'plan'), (2, 'request'), (3, 'answer')) t (k, part)`, id, n, text)
}

// A page says where the next one starts, by the times a step began, whatever
// rows each of those has: followed, the pages give every row once.
func TestRC33AStepsPageSaysWhereTheNextStarts(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	e.stepsOf(id, 150, "{}")
	seen, offsets, at := map[string]int{}, []int{}, 0
	for {
		out := e.must(200, "GET", "/automation-runs/"+id+"?limit=40&offset="+strconv.Itoa(at), nil)
		for _, x := range out["steps"].([]any) {
			seen[x.(jsonMap)["path"].(string)+" "+x.(jsonMap)["kind"].(string)]++
		}
		if out["total"] != 150.0 {
			t.Fatalf("%v of them", out["total"])
		}
		next, more := out["next"].(float64)
		if !more {
			break
		}
		at = int(next)
		offsets = append(offsets, at)
	}
	if !slices.Equal(offsets, []int{40, 80, 120}) {
		t.Errorf("the pages start at %v", offsets)
	}
	// Each of the 150 has its plan's row and its call's.
	if len(seen) != 300 {
		t.Errorf("%d rows were seen", len(seen))
	}
	for row, n := range seen {
		if n != 1 {
			t.Errorf("%s was seen %d times", row, n)
		}
	}
	for query, want := range map[string]any{"?limit=1": 1.0, "?offset=149": nil, "?offset=150": nil, "?limit=100&offset=50": nil} {
		if got := e.must(200, "GET", "/automation-runs/"+id+query, nil)["next"]; got != want {
			t.Errorf("%s: next %v, want %v", query, got, want)
		}
	}
}

// One answer holds no more than its most, of runs and of steps.
func TestRC33APageHasAMost(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	e.stepsOf(id, 101, "{}")
	e.exec(`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at, begun)
		SELECT md5($1 || g), automation, version, approval, flow, at_once, start, now(), 1, 'done', now(), true
		FROM automation_runs, generate_series(1, 200) g WHERE id = $1`, id)
	// A limit past the most is none, and the page is as without one.
	for query, want := range map[string]int{"?limit=200": 200, "?limit=201": 50} {
		runs := e.must(200, "GET", "/automations/own.mine/runs"+query, nil)
		if n := len(runs["runs"].([]any)); n != want || runs["total"] != 201.0 {
			t.Errorf("%s: %d runs of %v", query, n, runs["total"])
		}
	}
	// Two rows for each time: the plan's and the call's.
	for query, want := range map[string]int{"?limit=100": 200, "?limit=101": 100} {
		steps := e.must(200, "GET", "/automation-runs/"+id+query, nil)
		if n := len(steps["steps"].([]any)); n != want || steps["next"] != float64(want/2) {
			t.Errorf("%s: %d rows, next %v", query, n, steps["next"])
		}
	}
}

// A page of many steps has the beginnings of their long texts, one step named by
// a row's path all of each as far as one is shown.
func TestRC33OneStepHasItsTextsWhole(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	long := strings.Repeat("a", 100_000)
	e.stepsOf(id, 3, long)
	e.exec(`UPDATE automation_run_texts SET body = $2, size = octet_length($2) WHERE run = $1 AND part = 'input'`, id, long)
	texts := func(query string, length int) []any {
		t.Helper()
		out := e.must(200, "GET", "/automation-runs/"+id+query, nil)
		input := out["input"].(jsonMap)
		if got := len(input["text"].(string)); got != 64<<10 || input["cut"] != true {
			t.Errorf("%q: the input has %d bytes", query, got)
		}
		rows := out["steps"].([]any)
		for _, x := range rows {
			row := x.(jsonMap)
			for _, part := range []string{"given", "request", "answer"} {
				text, there := row[part].(jsonMap)
				if !there {
					continue
				}
				if got := len(text["text"].(string)); got != length || text["size"] != 100_000.0 || text["cut"] != true {
					t.Errorf("%q: %s of %s has %d bytes, size %v, cut %v", query, part, row["path"], got, text["size"], text["cut"])
				}
			}
		}
		return rows
	}
	if rows := texts("", 2<<10); len(rows) != 6 {
		t.Errorf("%d rows", len(rows))
	}
	// Its plan's row and its call's, whatever limit and offset say.
	rows := texts("?step=s0:2&limit=1&offset=2", 64<<10)
	if len(rows) != 2 || rows[0].(jsonMap)["path"] != "s0:2" || rows[0].(jsonMap)["given"] == nil || rows[0].(jsonMap)["request"] == nil ||
		rows[0].(jsonMap)["answer"] == nil || rows[1].(jsonMap)["kind"] != "plan" {
		t.Errorf("one step: %d rows", len(rows))
	}
	out := e.must(200, "GET", "/automation-runs/"+id+"?step=s0:2", nil)
	if out["total"] != 3.0 || out["next"] != nil {
		t.Errorf("one step: total %v, next %v", out["total"], out["next"])
	}
	for _, none := range []string{"s0:4", "s0", "s0:%25", "%00", "%ff"} {
		if rows := e.must(200, "GET", "/automation-runs/"+id+"?step="+none, nil)["steps"].([]any); len(rows) != 0 {
			t.Errorf("%q: %d rows", none, len(rows))
		}
	}

	// A text is cut by what it takes in the answer, between two letters.
	for letter, letters := range map[string]int{`"`: 1024, "<": 341, "é": 1024, "語": 682, "\x01": 341, "😀": 512} {
		e.exec(`UPDATE automation_run_texts SET body = repeat($2, 5000), size = octet_length(repeat($2, 5000)) WHERE run = $1 AND part = 'answer'`, id, letter)
		answer := e.must(200, "GET", "/automation-runs/"+id+"?limit=1", nil)["steps"].([]any)[0].(jsonMap)["answer"].(jsonMap)
		if got := answer["text"].(string); got != strings.Repeat(letter, letters) || answer["cut"] != true {
			t.Errorf("of %q: %d bytes", letter, len(got))
		}
	}
	// One that takes just as much as is shown is whole.
	e.exec(`UPDATE automation_run_texts SET body = repeat('a', 2048), size = 2048 WHERE run = $1 AND part = 'answer'`, id)
	answer := e.must(200, "GET", "/automation-runs/"+id+"?limit=1", nil)["steps"].([]any)[0].(jsonMap)["answer"].(jsonMap)
	if len(answer["text"].(string)) != 2048 || answer["cut"] != false {
		t.Errorf("a text of 2 KiB: %v", answer["cut"])
	}
}

// ─── progress and the next run ───────────────────────────────────────────────

func TestRC33ARunSaysItsProgress(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	for kept, want := range map[string]any{`{"done":3,"of":10}`: "3 of 10", `{"done":null,"of":10}`: nil} {
		e.exec(`UPDATE automation_runs SET progress = $2 WHERE id = $1`, id, kept)
		page := e.must(200, "GET", "/automation-runs/"+id, nil)
		list := e.must(200, "GET", "/automations/own.mine/runs", nil)["runs"].([]any)[0].(jsonMap)
		if page["progressText"] != want || list["progressText"] != want || page["progress"].(jsonMap)["of"] != 10.0 {
			t.Errorf("%s: %v and %v", kept, page["progressText"], list["progressText"])
		}
	}
}

// A schedule's next time is the installation's zone's.
func TestRC33TheNextRunGoesByTheZone(t *testing.T) {
	e := newCallEnv(t)
	e.api.cfg.TimeZone = "Europe/Zurich"
	e.publishedCode("mine", startingFlow("mine", "  - id: noon\n    kind: schedule\n    cron: 0 12 * * *\n    next: s0\n", held))
	// Noon in Zurich on the first of March is eleven in UTC.
	if got := e.row("own.mine")["nextRun"]; got != "2026-03-01T11:00:00Z" {
		t.Errorf("next %v", got)
	}
}

// ─── who reads ───────────────────────────────────────────────────────────────

// The pass of a run that was stopped reads nothing from that moment on, before
// anyone ended the run: stopped by an admin, its approval withdrawn or its
// automation removed. A paused run's pass reads.
func TestRC33ThePassOfAStoppedRunReadsNothing(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("other", handFlow("other", held))
	other := e.pressed("own.other", nil)
	for _, c := range []struct {
		key, method, path string
		status, after     int
	}{
		{"stopped", "POST", "/automation-runs/{run}/stop", 200, 403},
		{"withdrawn", "POST", "/automations/{name}/withdraw", 200, 403},
		{"removed", "DELETE", "/automations/{name}", 204, 403},
		{"paused", "POST", "/automations/{name}/pause", 200, 200},
	} {
		name := "own." + c.key
		e.publishedCode(c.key, handFlow(c.key, held))
		run := e.pressed(name, nil)
		read := func(command, target string) int {
			t.Helper()
			claims := passFor(command, "GET", target, "")
			claims.Sub, claims.Run = name, run
			return sent(e.h, "GET", target, "", "Authorization", e.signed(claims)).Code
		}
		reads := func() []int {
			return []int{read("portal automations runs", "/automations/own.other/runs"),
				read("portal automations run", "/automation-runs/"+other),
				read("portal automations run", "/automation-runs/"+other+"?step=s0:1")}
		}
		if got := reads(); !slices.Equal(got, []int{200, 200, 200}) {
			t.Fatalf("%s: before, %v", c.key, got)
		}
		e.must(c.status, c.method, strings.NewReplacer("{run}", run, "{name}", name).Replace(c.path), nil)
		if n := e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND ended_at IS NULL`, run); n != 1 {
			t.Fatalf("%s: the run has ended", c.key)
		}
		if got := reads(); !slices.Equal(got, []int{c.after, c.after, c.after}) {
			t.Errorf("%s: after, %v", c.key, fmt.Sprint(got))
		}
	}
}
