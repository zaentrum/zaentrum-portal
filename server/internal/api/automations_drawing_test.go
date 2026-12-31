package api

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// What a run's drawing is made from (section A run's page): drawing beside a
// run's page answers the flow the run runs and a mark for each step of it the
// run came to.

// ─── marks and rows ──────────────────────────────────────────────────────────

// marksOfRows are the marks a list of steps comes to: the whole list of a run,
// newest first, as a page answers it.
func marksOfRows(rows []any) []any {
	order := []string{}
	paths, times, exits, own := map[string]string{}, map[string]float64{}, map[string][]any{}, map[string][]jsonMap{}
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i].(jsonMap)
		step, path := row["step"].(string), row["path"].(string)
		if times[step] == 0 {
			order, exits[step] = append(order, step), []any{}
		}
		if paths[step] != path {
			paths[step], own[step] = path, nil
			times[step]++
		}
		if row["kind"] == "plan" || row["asked"] == true {
			continue
		}
		own[step] = append(own[step], row)
		if exit, ok := row["exit"]; ok && !slices.Contains(exits[step], exit) {
			exits[step] = append(exits[step], exit)
		}
	}
	out := []any{}
	for _, step := range order {
		first, last := own[step][0], own[step][len(own[step])-1]
		mark := jsonMap{"step": step, "times": times[step], "path": paths[step], "state": last["state"], "began": first["began"],
			"exits": exits[step]}
		for _, k := range []string{"ended", "until", "reason", "inner"} {
			if v, ok := last[k]; ok {
				mark[k] = v
			}
		}
		out = append(out, mark)
	}
	return out
}

// marksHold holds the marks of an answer to the rows of the same answer, which
// has all of its run's.
func marksHold(t *testing.T, of string, page jsonMap) {
	t.Helper()
	if page["next"] != nil {
		t.Fatalf("%s: not all of its steps are in one answer", of)
	}
	got, want := page["marks"], marksOfRows(page["steps"].([]any))
	if !reflect.DeepEqual(got, any(want)) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Errorf("%s: marks\n%s\nof the rows\n%s", of, g, w)
	}
}

// asWritten is an entry as the runner writes one: its members in their order,
// the path first.
func asWritten(t *testing.T, entry jsonMap) string {
	t.Helper()
	b, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	var e runner.Entry
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	if b, err = json.Marshal(e); err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// randomLog writes a run of its own, like the run base but with a log made by
// chance, and answers its id: four steps begun over and over, each time with
// what a step's log may hold, in any order.
func (e *callEnv) randomLog(base string, seed uint64) (id string) {
	e.t.Helper()
	r := rand.New(rand.NewPCG(seed, 27))
	pick := func(of ...string) string { return of[r.IntN(len(of))] }
	state := pick("running", "waiting", "paused", "done", "failed", "stopped")
	ended := state == "done" || state == "failed" || state == "stopped"
	id = fmt.Sprintf("%032x", seed+1000)
	e.exec(`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at, begun)
		SELECT $2, automation, version, approval, flow, at_once, start, now(), 1, $3, CASE WHEN $4 THEN now() END, true
		FROM automation_runs WHERE id = $1`, base, id, state, ended)
	base0, number := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC), 0
	add := func(kind string, entry jsonMap) {
		number++
		e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, $2, $3, $4, 0, $5)`,
			id, number, base0.Add(time.Duration(number)*time.Second), kind, asWritten(e.t, entry))
	}
	until := func(entry jsonMap) jsonMap {
		if r.IntN(3) == 0 {
			entry["until"] = base0.Add(time.Duration(1000+number) * time.Second)
		}
		return entry
	}
	add("start", jsonMap{"start": "by-hand"})
	visits := map[string]int{}
	for range 1 + r.IntN(20) {
		step := pick("a", "b", "c", "d")
		visits[step]++
		path, call := step+":"+strconv.Itoa(visits[step]), 0
		add("step", until(jsonMap{"step": step, "path": path}))
		for range r.IntN(7) {
			switch kind := pick("plan", "call", "again", "answer", "answer", "follow", "followed", "due", "paused", "resumed"); kind {
			case "plan":
				add(kind, until(jsonMap{"path": path, "came": pick("refused", "no-answer", "silent")}))
			case "call":
				call++
				add(kind, jsonMap{"path": path, "call": call})
				if r.IntN(2) == 0 {
					e.exec(`INSERT INTO automation_run_texts (run, number, part, size, body) VALUES ($1, $2, 'plan', 2, '{}')`, id, number)
				}
			case "answer":
				add(kind, until(jsonMap{"path": path, "call": call, "came": pick("answered", "refused", "no-answer")}))
			case "follow":
				add(kind, until(jsonMap{"path": path}))
			default:
				add(kind, jsonMap{"path": path})
			}
		}
		if r.IntN(4) > 0 {
			exit := jsonMap{"path": path, "exit": pick("next", "failed", "late", "some")}
			if exit["exit"] == "failed" || exit["exit"] == "late" {
				exit["reason"] = pick("refused", "no-answer")
			}
			add("exit", exit)
		}
	}
	if ended {
		reason := ""
		if state != "done" {
			reason = pick("refused", "by-admin")
		}
		add("end", jsonMap{"state": state, "reason": reason})
	}
	return id
}

// Whatever a log holds, a mark is what the list of steps says of its step: how
// often it began, the exits of every time, and of the last time the state of
// the step's own row, which is made by the same code.
func TestRC33MarksAreTheListsRows(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	base := e.pressed("own.mine", nil)
	for seed := range uint64(150) {
		id := e.randomLog(base, seed)
		marksHold(t, fmt.Sprintf("the log of seed %d", seed), e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks&limit=100", nil))
		if t.Failed() {
			return
		}
	}
}

// A run that goes on while it is read: the marks and the rows of one answer are
// of one moment.
func TestRC33MarksAndRowsAreOfOneMoment(t *testing.T) {
	e := newCallEnv(t)
	var over atomic.Bool
	e.saying(func(w http.ResponseWriter, _ tookCall) {
		w.Header().Set("Content-Type", "application/json")
		total := 1
		if over.Load() {
			total = 0
		}
		time.Sleep(time.Millisecond)
		_, _ = fmt.Fprintf(w, `{"data":{"done":{"total":%d}}}`, total)
	})
	e.publishedCode("mine", handFlow("goes round", "kind: action\ncommand: catalog find\nwith:\n  search: \"new\"\n",
		"kind: choose\nvalue: \"{s0.total}\"\ncases:\n  - name: more\n    least: 1\n    next: s0\notherwise: s2\n",
		"kind: end\noutcome: done\n"))
	e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "it has begun", func() bool {
		return e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'step'`, id) > 0
	})
	moments := map[float64]bool{}
	for read := range 200 {
		page := e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks&limit=100", nil)
		rows, sum := page["steps"].([]any), 0.0
		for _, x := range page["marks"].([]any) {
			mark := x.(jsonMap)
			sum += mark["times"].(float64)
			// The newest first: the step's own row of its last time.
			i := slices.IndexFunc(rows, func(x any) bool {
				return x.(jsonMap)["path"] == mark["path"] && x.(jsonMap)["kind"] != "plan"
			})
			if i < 0 {
				t.Fatalf("read %d: no row of %v", read, mark["path"])
			}
			for _, k := range []string{"state", "began", "ended", "until", "reason"} {
				if row := rows[i].(jsonMap); row[k] != mark[k] {
					t.Fatalf("read %d: %s of %v is %v in its mark and %v in its row", read, k, mark["path"], mark[k], row[k])
				}
			}
		}
		if total := page["total"].(float64); sum != total {
			t.Fatalf("read %d: %v times in the marks, %v in the list", read, sum, total)
		}
		moments[sum] = true
	}
	if len(moments) < 10 {
		t.Errorf("the run was read at %d moments alone", len(moments))
	}
	over.Store(true)
	e.ended(id)
}

// A step whose every time is past the page's rows has its mark, with the times
// and the exits of all of them.
func TestRC33AMarkIsOfTheWholeLog(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	// "once" begins first and fails; then two steps take turns, one of which
	// left by late at its first time.
	e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		SELECT $1, 1 + (v - 1) * 2 + k, now(), (ARRAY['step', 'exit'])[k], 0,
			CASE k WHEN 1 THEN format('{"path":"%s:%s","step":"%s"}', step, v, step)
				ELSE format('{"path":"%s:%s","exit":"%s"}', step, v, CASE v WHEN 1 THEN 'failed' WHEN 2 THEN 'late' ELSE 'next' END) END
		FROM generate_series(1, 150) v, generate_series(1, 2) k,
			LATERAL (SELECT CASE WHEN v = 1 THEN 'once' WHEN v % 2 = 0 THEN 'even' ELSE 'odd' END AS step) s`, id)
	got := []string{}
	for _, x := range e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks", nil)["marks"].([]any) {
		m := x.(jsonMap)
		got = append(got, fmt.Sprintf("%v %v %v %v %v", m["step"], m["times"], m["path"], m["state"], m["exits"]))
	}
	want := []string{"once 1 once:1 failed [failed]", "even 75 even:150 done [late next]", "odd 74 odd:149 done [next]"}
	if !slices.Equal(got, want) {
		t.Errorf("marks %q, want %q", got, want)
	}
}

// ─── beside the page ─────────────────────────────────────────────────────────

// drawing adds to a run's page and changes nothing of it. The flow is the one
// the run runs, as a version is answered, whatever stands under the name now,
// and the marks are the same whatever page of the steps is asked for.
func TestRC33ADrawingIsBesideThePage(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held, onHour)+"\nlayout:\n  by-hand: [0, 0]\n  s0: [216, 0]\n  s1: [432, 40]\n")
	e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "it waits", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	version := e.must(200, "GET", "/automations/own.mine/versions/1", nil)["definition"]
	if version.(jsonMap)["layout"] == nil {
		t.Fatal("a version without places")
	}
	read := func(query string) jsonMap { return e.must(200, "GET", "/automation-runs/"+id+query, nil) }
	same := func() {
		t.Helper()
		plain, whole, marks := read(""), read("?drawing=1"), read("?drawing=marks")
		if !reflect.DeepEqual(whole["definition"], version) {
			t.Errorf("the definition is %v", whole["definition"])
		}
		if !reflect.DeepEqual(whole["marks"], marks["marks"]) || len(marks["marks"].([]any)) != 2 {
			t.Errorf("marks %v and %v", whole["marks"], marks["marks"])
		}
		if _, there := marks["definition"]; there {
			t.Error("marks alone come with the definition")
		}
		delete(whole, "definition")
		delete(whole, "marks")
		delete(marks, "marks")
		if !reflect.DeepEqual(whole, plain) || !reflect.DeepEqual(marks, plain) {
			t.Errorf("the page beside a drawing is %v and %v, alone %v", whole, marks, plain)
		}
	}
	same()
	all := read("?drawing=marks")["marks"]
	for _, query := range []string{"&limit=1", "&offset=1&limit=1", "&offset=9", "&step="} {
		if got := read("?drawing=marks" + query)["marks"]; !reflect.DeepEqual(got, all) {
			t.Errorf("%s: marks %v", query, got)
		}
	}
	// The automation is removed and made anew with another flow.
	e.must(204, "DELETE", "/automations/own.mine", nil)
	e.later(time.Minute)
	e.publishedCode("mine", handFlow("another", "kind: end\noutcome: done\n"))
	if got := read("?drawing=1")["definition"]; !reflect.DeepEqual(got, version) {
		t.Errorf("made anew, the definition is %v", got)
	}
}

// drawing takes 1 and marks, and stands beside a page of steps alone.
func TestRC33ADrawingsValuesAreHeld(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	for _, query := range []string{"drawing=", "drawing", "drawing=0", "drawing=2", "drawing=Marks", "drawing=1%20", "drawing=true"} {
		e.refused(400, "body", "GET", "/automation-runs/"+id+"?"+query, nil)
	}
	e.refused(404, "no-run", "GET", "/automation-runs/0123456789abcdef?drawing=1", nil)
}

func TestRC33ADrawingIsNotOfOneStep(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	for _, query := range []string{"drawing=1&step=s0:1", "drawing=marks&step=s0:1", "step=none&drawing=marks"} {
		e.refused(400, "body", "GET", "/automation-runs/"+id+"?"+query, nil)
	}
}

// The drawing is the page's: the command a pass names doesn't have it.
func TestRC33APassReadsNoDrawing(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	for query, want := range map[string]int{"": 200, "?limit=1": 200, "?drawing=1": 403, "?drawing=marks": 403, "?limit=1&drawing=": 403} {
		target := "/automation-runs/" + id + query
		claims := passFor("portal automations run", "GET", target, "")
		claims.Run = id
		rec := sent(e.h, "GET", target, "", "Authorization", e.signed(claims))
		if rec.Code != want || strings.Contains(rec.Body.String(), `"marks"`) {
			t.Errorf("%q: %d %s", query, rec.Code, rec.Body)
		}
	}
}

// ─── the answer files ────────────────────────────────────────────────────────

// drawingPages takes the answers of a run's drawing, each of a run the runner
// carried out against the test services.
func drawingPages(p *pages, e *callEnv) {
	t := e.t
	t.Helper()
	p.e, p.normal = e.autoEnv, sameEachTime()
	p.answered = func(of string, out jsonMap) {
		t.Helper()
		if out["definition"] != nil || out["marks"] != nil {
			marksHold(t, of, out)
		}
	}
	defer func() { p.normal, p.answered = nil, nil }()

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	var finds, holds atomic.Int32
	e.saying(func(w http.ResponseWriter, c tookCall) {
		w.Header().Set("Content-Type", "application/json")
		say := func(body string) { _, _ = w.Write([]byte(body)) }
		const no = `{"errors":[{"message":"this title has no original","extensions":{"code":"NO_ORIGINAL"}}]}`
		switch {
		case strings.Contains(c.body, "Find("):
			// The flow that goes round does so three times.
			say(`{"data":{"done":{"total":` + strconv.Itoa(max(0, 3-int(finds.Add(1)))) + `}}}`)
		case strings.Contains(c.body, `"once"`) && holds.Add(1) == 1:
			say(no)
		case strings.Contains(c.body, `"refused"`):
			say(no)
		case strings.Contains(c.body, `"hang"`):
			<-release
			say(`{"data":{"done":{"hold":true}}}`)
		default:
			say(`{"data":{"done":{"hold":true}}}`)
		}
	})

	publish := func(key, code string) string {
		t.Helper()
		e.later(time.Minute)
		e.publishedCode(key, code)
		return "own." + key
	}
	hold := func(id string, more ...string) string {
		return "kind: action\ncommand: catalog hold\nwith:\n  id: \"" + id + "\"\n" + strings.Join(more, "")
	}
	find := "kind: action\ncommand: catalog find\nwith:\n  search: \"new\"\n  kind: \"movie\"\n"
	places := "\nlayout:\n  by-hand: [0, 0]\n  s0: [216, 0]\n  s1: [432, 0]\n  s2: [648, 0]\n  s3: [648, 120]\n"
	failing := publish("round", handFlow("goes round", find, hold("once", "next: s2\nfailed: s2\n"),
		"kind: choose\nvalue: \"{s0.total}\"\ncases:\n  - name: again\n    least: 1\n    next: s0\notherwise: s3\n",
		hold("refused"))+places)
	going := publish("going", handFlow("going", hold("t1"), hold("hang")))
	waiting := publish("waiting", handFlow("waits", hold("t1"), "kind: wait\nfor: 1h\n"))
	short := publish("short", handFlow("short", hold("t1")))
	lost := publish("lost", handFlow("cannot be read", hold("t1")))

	const run = "/automation-runs/"
	ended := func(name string) string {
		t.Helper()
		id := e.pressed(name, nil)
		e.ended(id)
		return id
	}

	// What a start answers, taken with no runner yet, has no step.
	begun := e.pressed(short, nil)
	p.take("run-drawing-start", 200, "GET", run+begun+"?drawing=1", nil)
	stop := e.running()
	e.ended(begun)

	failed := ended(failing)
	p.take("run-drawing-failed", 200, "GET", run+failed+"?drawing=1", nil)
	p.take("run-drawing-marks", 200, "GET", run+failed+"?drawing=marks", nil)

	before := len(e.calls())
	first := e.pressed(going, nil)
	eventually(t, "the second call has arrived", func() bool { return len(e.calls()) == before+2 })
	p.take("run-drawing-going", 200, "GET", run+first+"?drawing=1", nil)

	id := e.pressed(waiting, nil)
	eventually(t, "it waits", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	p.take("run-drawing-waiting", 200, "GET", run+id+"?drawing=1", nil)

	gone := ended(short)
	e.must(204, "DELETE", "/automations/"+short, nil)
	p.take("run-drawing-removed", 200, "GET", run+gone+"?drawing=1", nil)

	// Code no portal-api reads, as a later one may have written it.
	unread := ended(lost)
	e.exec(`UPDATE automation_run_flows SET code = E'flow: 1\n  x\n' WHERE sum = (SELECT flow FROM automation_runs WHERE id = $1)`, unread)
	p.take("run-drawing-unread", 200, "GET", run+unread+"?drawing=1", nil)
	stop()
	free()
}
