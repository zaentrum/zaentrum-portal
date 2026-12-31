package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// An automation inside another, and one a failure starts (R.C48, R.C50), as the
// interface has them: what publishing says, what the palette offers, and how a
// run's page names the other run.

// stepsOpen has a test publish steps of kinds that are not open yet.
func stepsOpen(t *testing.T, kinds ...string) {
	was := runner.NotYet
	runner.NotYet.Steps = slices.DeleteFunc(slices.Clone(was.Steps), func(kind string) bool { return slices.Contains(kinds, kind) })
	t.Cleanup(func() { runner.NotYet = was })
}

// innerFlow is an automation others may run, with what it takes; runsStep is a
// step that runs one.
func innerFlow(title, takes string, steps ...string) string {
	return startingFlow(title, "  - id: given\n    kind: flow\n"+takes+"    next: s0\n  - id: by-hand\n    kind: hand\n    next: s0\n", steps...)
}

func runsStep(name, more string) string { return "kind: flow\nflow: " + name + "\n" + more }

const takesTitle = "    takes:\n      - name: title\n        type: text\n        label: A title\n      - name: count\n        type: int\n        label: How many\n        default: 3\n"

func problemsAt(draft jsonMap) string {
	out := []string{}
	list, _ := draft["problems"].([]any)
	for _, p := range list {
		out = append(out, p.(jsonMap)["path"].(string)+" "+p.(jsonMap)["code"].(string))
	}
	return strings.Join(out, ", ")
}

// A start by a failure and a step that runs another automation are open.
func TestRC50BothKindsAreOpen(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", startingFlow("mine", "  - id: fell\n    kind: failed\n    next: s0\n", runsStep("own.other", "")))
	if got := problemCodes(e.must(200, "GET", "/automations/own.mine/draft", nil)); strings.Contains(got, "not-yet") || !strings.Contains(got, "no-automation") {
		t.Errorf("%q", got)
	}
}

func TestPublishingHoldsAStepToTheAutomationItRuns(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("inner", innerFlow("inner", takesTitle, held))
	e.publishedCode("alone", handFlow("alone", held))
	e.draft("draft", innerFlow("draft", "", held)) // not approved
	for name, c := range map[string]struct{ step, want string }{
		"right":      {runsStep("own.inner", "with:\n  title: x\n"), ""},
		"all":        {runsStep("own.inner", "with:\n  title: x\n  count: 4\n"), ""},
		"missing":    {runsStep("own.inner", ""), "steps/s0/with/title missing"},
		"undeclared": {runsStep("own.inner", "with:\n  title: x\n  more: 1\n"), "steps/s0/with/more no-such-input"},
		"nowhere":    {runsStep("own.nowhere", ""), "steps/s0/flow no-automation"},
		"no-start":   {runsStep("own.alone", ""), "steps/s0/flow no-automation"},
		"unapproved": {runsStep("own.draft", ""), "steps/s0/flow no-automation"},
	} {
		e.draft("o-"+name, handFlow("o-"+name, c.step))
		got := problemsAt(e.must(200, "GET", "/automations/own.o-"+name+"/draft", nil))
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// What the question before the approval says it runs.
	q := e.must(200, "GET", "/automations/own.o-right/changes", nil)
	if b, _ := json.Marshal(q); !strings.Contains(string(b), `"automations":["own.inner"]`) {
		t.Errorf("the question: %s", b)
	}
	// A withdrawal of the inner one, and the draft that ran it is wrong.
	e.must(200, "POST", "/automations/own.inner/withdraw", nil)
	if got := problemsAt(e.must(200, "GET", "/automations/own.o-right/draft", nil)); !strings.HasPrefix(got, "steps/s0/flow") {
		t.Errorf("after the withdrawal: %q", got)
	}
}

// A value written out is held to what the inner automation's input takes, so
// that no version is published whose every run would fail at that step.
func TestPublishingHoldsAWrittenValueToTheInput(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("inner", innerFlow("inner", "    takes:\n      - name: batch\n        type: int\n        label: batch\n        default: 10\n        most: 200\n      - name: kind\n        type: choice\n        label: kind\n        values: [film, show]\n", held))
	for name, c := range map[string]struct{ with, want string }{
		"fits":   {"  batch: 200\n  kind: show\n", ""},
		"before": {"  batch: \"{run.id}\"\n  kind: film\n", ""},
		"over":   {"  batch: 500\n  kind: film\n", "steps/s0/with/batch range"},
		"other":  {"  kind: song\n", "steps/s0/with/kind range"},
		"text":   {"  batch: many\n  kind: film\n", "steps/s0/with/batch form"},
	} {
		e.draft("o-"+name, handFlow("o-"+name, runsStep("own.inner", "with:\n"+c.with)))
		if got := problemsAt(e.must(200, "GET", "/automations/own.o-"+name+"/draft", nil)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if rec := e.do(adminOne, "POST", "/automations/own.o-over/publish", yes(e.asked("own.o-over", 0))); rec.Code < 400 || !strings.Contains(rec.Body.String(), "steps/s0/with/batch") {
		t.Errorf("publish: %d %s", rec.Code, rec.Body)
	}
}

// No automation comes to run itself, over however many others, and no more than
// five stand in each other: both ways, down and up. What is wrong can't be
// published.
func TestPublishingRefusesACircleAndDepth(t *testing.T) {
	e := newCallEnv(t)
	at := func(name string) string {
		t.Helper()
		return problemsAt(e.must(200, "GET", "/automations/own."+name+"/draft", nil))
	}
	e.publishedCode("five", innerFlow("five", "", held))
	for i, name := range []string{"four", "three", "two"} {
		e.publishedCode(name, innerFlow(name, "", held, runsStep("own."+[]string{"five", "four", "three"}[i], "")))
	}
	// Four in a row: a fifth goes, a sixth does not.
	e.publishedCode("one", innerFlow("one", "", runsStep("own.two", "")))
	e.draft("none", innerFlow("none", "", runsStep("own.one", ""), runsStep("own.two", "")))
	if got := at("none"); got != "steps/s0/flow too-deep" {
		t.Errorf("a sixth around: %q", got)
	}
	// Below: the last one runs one more now, and is itself run by four.
	e.publishedCode("other", innerFlow("other", "", held))
	e.save("own.five", innerFlow("five", "", runsStep("own.other", "")))
	if got := at("five"); got != "steps/s0/flow too-deep" {
		t.Errorf("a sixth inside: %q", got)
	}
	// A circle, from every side, in a frame too, and with itself.
	e.save("own.five", innerFlow("five", "", "kind: parallel\nbranches:\n  - name: b\n    first: x\n    steps:\n      - id: x\n        kind: flow\n        flow: own.two\n  - name: c\n    first: y\n    steps:\n      - id: y\n        kind: wait\n        for: 1h\n"))
	if got := at("five"); got != "steps/s0/branches/b/steps/x/flow goes-round" {
		t.Errorf("a circle: %q", got)
	}
	e.save("own.five", innerFlow("five", "", runsStep("own.five", "")))
	if got := at("five"); got != "steps/s0/flow goes-round" {
		t.Errorf("itself: %q", got)
	}
	rec := e.do(adminOne, "POST", "/automations/own.five/publish", jsonMap{"hash": "x"})
	if rec.Code < 400 {
		t.Errorf("it is published: %d %s", rec.Code, rec.Body)
	}
	e.draft("fresh", innerFlow("fresh", "", runsStep("own.fresh", "")))
	if got := at("fresh"); got != "steps/s0/flow no-automation, steps/s0/flow goes-round" {
		t.Errorf("one that is nowhere approved: %q", got)
	}
	// A second start of the kind.
	e.draft("twice", startingFlow("twice", "  - id: given\n    kind: flow\n    next: s0\n  - id: again\n    kind: flow\n    next: s0\n", held))
	if got := at("twice"); got != "starts/again/kind several" {
		t.Errorf("two starts: %q", got)
	}
}

// A flow that asks a model runs no automation that lets something go, however
// many others lie between; one that asks none does.
func TestAModelReachesNothingThatLetsGo(t *testing.T) {
	stepsOpen(t, "model")
	e := newCallEnv(t)
	e.publishedCode("lets", innerFlow("lets", "", "kind: action\ncommand: catalog unhold\nwith:\n  id: \"t1\"\n"))
	e.publishedCode("holds", innerFlow("holds", "", held))
	e.publishedCode("four", innerFlow("four", "", held, runsStep("own.lets", "")))
	e.publishedCode("three", innerFlow("three", "", runsStep("own.holds", ""), runsStep("own.four", "")))
	e.publishedCode("two", innerFlow("two", "", runsStep("own.three", "")))
	model := "kind: model\nquestion: which\nanswer:\n  - name: pick\n    type: choice\n    values: [x, y]\n"
	for inner, want := range map[string]string{"lets": "steps/s1/flow lets-go", "four": "steps/s1/flow lets-go", "three": "steps/s1/flow lets-go",
		"two": "steps/s1/flow lets-go", "holds": ""} {
		e.draft("m-"+inner, handFlow("m-"+inner, model, runsStep("own."+inner, "")))
		if got := problemsAt(e.must(200, "GET", "/automations/own.m-"+inner+"/draft", nil)); got != want {
			t.Errorf("%s after a model: %q, want %q", inner, got, want)
		}
		e.draft("h-"+inner, handFlow("h-"+inner, held, runsStep("own."+inner, "")))
		if got := problemsAt(e.must(200, "GET", "/automations/own.h-"+inner+"/draft", nil)); got != "" {
			t.Errorf("%s without one: %q", inner, got)
		}
	}
}

// Two that are published at once and would run each other: one of them is refused,
// or the runner lets no circle be closed; here they come one after the other, and
// the second sees the first.
func TestTheSecondOfTwoSeesTheFirst(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("one", innerFlow("one", "", held))
	e.publishedCode("two", innerFlow("two", "", held))
	e.save("own.one", innerFlow("one", "", runsStep("own.two", "")))
	e.save("own.two", innerFlow("two", "", runsStep("own.one", "")))
	asked := e.asked("own.two", 0)
	e.publish("own.one")
	if rec := e.do(adminOne, "POST", "/automations/own.two/publish", yes(asked)); rec.Code < 400 || !strings.Contains(rec.Body.String(), "goes-round") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

// The palette has the automations a step may run, with what each takes and every
// automation it leads to, so that the editor can leave out those that would close
// a circle.
func TestThePaletteHasTheAutomations(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("inner", innerFlow("An inner one", takesTitle, held))
	e.publishedCode("alone", handFlow("alone", held))
	e.draft("draft", innerFlow("draft", "", held))
	b, _ := json.Marshal(e.must(200, "GET", "/automation-steps", nil)["automations"])
	want := `[{"name":"own.inner","runs":[],"takes":[{"label":"A title","name":"title","type":"text"},{"default":3,"label":"How many","name":"count","type":"int"}],"title":"An inner one"}]`
	if string(b) != want {
		t.Errorf("%s\nwant\n%s", b, want)
	}
	// Over however many others it leads.
	e.publishedCode("upper", innerFlow("upper", "", runsStep("own.inner", "with:\n  title: x\n")))
	e.publishedCode("top", innerFlow("top", "", runsStep("own.upper", "")))
	got := map[string]string{}
	for _, a := range e.must(200, "GET", "/automation-steps", nil)["automations"].([]any) {
		runs, _ := json.Marshal(a.(jsonMap)["runs"])
		got[a.(jsonMap)["name"].(string)] = string(runs)
	}
	for name, runs := range map[string]string{"own.inner": `[]`, "own.upper": `["own.inner"]`, "own.top": `["own.inner","own.upper"]`} {
		if got[name] != runs {
			t.Errorf("%s leads to %s, want %s", name, got[name], runs)
		}
	}
}

// ─── the pages ───────────────────────────────────────────────────────────────

// rowOf is a step's row on a run's page.
func (e *callEnv) rowOf(id, path string) jsonMap {
	e.t.Helper()
	for _, x := range e.must(200, "GET", "/automation-runs/"+id, nil)["steps"].([]any) {
		if row := x.(jsonMap); row["path"] == path {
			return row
		}
	}
	return nil
}

// The outer run's page says which run its step waits for and what that waits for,
// so that one sees why nothing moves; the inner one's says inside which it is.
func TestAPageNamesTheOtherRun(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("inner", innerFlow("inner", "", onHour))
	e.publishedCode("outer", handFlow("outer", runsStep("own.inner", "")))
	e.running()
	first, second := e.pressed("own.outer", nil), ""
	inner := func(id string) jsonMap {
		row := e.rowOf(id, "s0:1")
		if row == nil {
			return jsonMap{}
		}
		in, _ := row["inner"].(jsonMap)
		return in
	}
	eventually(t, "it waits inside", func() bool { return inner(first)["waitsFor"] == "clock" })
	in := inner(first)
	if in["automation"] != "own.inner" || in["version"] != 1.0 || in["state"] != "waiting" || in["until"] == nil {
		t.Errorf("%v", in)
	}
	if row := e.rowOf(first, "s0:1"); row["automation"] != "own.inner" || row["name"] != "own.inner" || row["kind"] != "flow" {
		t.Errorf("%v", row)
	}
	// The step's mark says it too, on a page that no longer holds the step's row,
	// however many rows came since.
	marked := func(id string) jsonMap {
		page := e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks&offset=1000", nil)
		if n := len(page["steps"].([]any)); n != 0 {
			t.Fatalf("the page holds %d rows", n)
		}
		in, _ := page["marks"].([]any)[0].(jsonMap)["inner"].(jsonMap)
		return in
	}
	if got := marked(first); !reflect.DeepEqual(got, in) {
		t.Errorf("the mark says %v, the row %v", got, in)
	}
	page := e.must(200, "GET", "/automation-runs/"+in["id"].(string), nil)
	if b, _ := json.Marshal(page); !strings.Contains(string(b), fmt.Sprintf(`"outer":{"automation":"own.outer","id":"%s","path":"s0:1"}`, first)) {
		t.Errorf("the inner run: %s", b)
	}

	// A second one: the inner automation has one run at once, and this one waits
	// for its turn. The outer automation has one too, so another runs it.
	e.publishedCode("besides", handFlow("besides", runsStep("own.inner", "")))
	second = e.pressed("own.besides", nil)
	eventually(t, "it waits for its turn", func() bool { return inner(second)["waitsFor"] == "place" })
	if in := inner(second); in["state"] != "waiting" {
		t.Errorf("%v", in)
	}
	e.must(200, "POST", "/automations/own.inner/pause", nil)
	eventually(t, "both are paused", func() bool { return inner(first)["state"] == "paused" && inner(second)["state"] == "paused" })
	e.must(200, "POST", "/automations/own.inner/resume", nil)
	eventually(t, "both go on", func() bool { return inner(first)["state"] == "waiting" && inner(second)["state"] == "waiting" })

	// The stop goes down with it, and names nobody there.
	e.must(200, "POST", "/automation-runs/"+first+"/stop", nil)
	if got := e.ended(first); got != "stopped by-admin" {
		t.Error(got)
	}
	inside := in["id"].(string)
	if got := e.ended(inside); got != "stopped outer-ended" {
		t.Error(got)
	}
	b, _ := json.Marshal(e.must(200, "GET", "/automation-runs/"+inside, nil))
	if strings.Contains(string(b), `"first"`) {
		t.Errorf("it says who stopped the outer run: %s", b)
	}

	// Gone, as the log is kept for so long only: the row still names it.
	e.exec(`UPDATE automation_runs SET swept = true WHERE id = $1`, inside)
	if in := inner(first); in["id"] != inside || in["state"] != nil {
		t.Errorf("%v", in)
	}
	// And the other way: an outer run that is gone is named, with no run of an
	// automation to lead to.
	other := inner(second)["id"].(string)
	// Only a run that has ended goes.
	e.must(200, "POST", "/automation-runs/"+second+"/stop", nil)
	if got := e.ended(second); got != "stopped by-admin" {
		t.Error(got)
	}
	e.exec(`UPDATE automation_runs SET swept = true WHERE id = $1`, second)
	b, _ = json.Marshal(e.must(200, "GET", "/automation-runs/"+other, nil))
	if want := fmt.Sprintf(`"outer":{"id":"%s","path":"s0:1"}`, second); !strings.Contains(string(b), want) {
		t.Errorf("the outer run is gone: %s", b)
	}
}

// Each inner run calls with its own automation, version and approval.
func TestAnInnerRunCallsWithItsOwnApproval(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("inner", innerFlow("inner", takesTitle, "kind: action\ncommand: catalog hold\nwith:\n  id: \"{start.title}\"\n"))
	e.publishedCode("outer", handFlow("outer", runsStep("own.inner", "with:\n  title: t7\n"), held))
	e.running()
	id := e.pressed("own.outer", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("%s", got)
	}
	calls := e.calls()
	if len(calls) != 2 || calls[0].claims.Sub != "own.inner" || calls[1].claims.Sub != "own.outer" ||
		calls[0].claims.Run == id || calls[1].claims.Run != id || !strings.Contains(calls[0].body, `"t7"`) {
		t.Errorf("%+v", calls)
	}
}

func TestAPageNamesTheFailedRun(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("fails", handFlow("fails", held))
	e.publishedCode("after", startingFlow("after", "  - id: fell\n    kind: failed\n    of: [own.fails]\n    next: s0\n", "kind: tell\nshow:\n  what: \"{start.reason}\"\n"))
	e.saying(func(w http.ResponseWriter, c tookCall) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":"not-now"}`))
	})
	e.running()
	id := e.pressed("own.fails", nil)
	if got := e.ended(id); got != "failed refused" {
		t.Fatal(got)
	}
	var began string
	eventually(t, "a run begins", func() bool {
		return e.st.Pool().QueryRow(context.Background(), `SELECT id FROM automation_runs WHERE automation = 'own.after'`).Scan(&began) == nil
	})
	if got := e.ended(began); got != "done" {
		t.Error(got)
	}
	b, _ := json.Marshal(e.must(200, "GET", "/automation-runs/"+began, nil))
	if !strings.Contains(string(b), fmt.Sprintf(`"failedRun":{"automation":"own.fails","id":"%s"}`, id)) || strings.Contains(string(b), `"startedBy"`) {
		t.Errorf("%s", b)
	}
	list, _ := json.Marshal(e.must(200, "GET", "/automations/own.after/runs", nil))
	if !strings.Contains(string(list), `"failedRun"`) {
		t.Errorf("the list: %s", list)
	}
	// Gone: still named, with no run of an automation to lead to.
	e.exec(`UPDATE automation_runs SET swept = true WHERE id = $1`, id)
	b, _ = json.Marshal(e.must(200, "GET", "/automation-runs/"+began, nil))
	if !strings.Contains(string(b), fmt.Sprintf(`"failedRun":{"id":"%s"}`, id)) {
		t.Errorf("the run that failed is gone: %s", b)
	}
}

// ─── the migration ───────────────────────────────────────────────────────────

// The migration goes over runs that are there, twice, and what an older
// portal-api beside it writes goes on: it names none of the new columns.
func TestTheInnerRunsMigration(t *testing.T) {
	ctx := context.Background()
	st := autoStore(t)
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(db.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() < "033" {
			b, err := fs.ReadFile(db.Migrations, "migrations/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			before["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	exec := func(q string) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	if err := st.Migrate(ctx, before, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	older := func(id string) string {
		return `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state)
			VALUES ('` + id + `', 'own.a', 1, 1, 'f', 1, 'by-hand', now(), 1, 'running'); INSERT INTO automation_run_stops (run, by_name, at) VALUES ('` + id + `', 'first', now())`
	}
	exec(`INSERT INTO automation_run_flows (sum, code, declared) VALUES ('f', '', '{}'); ` + older("before"))
	for range 2 {
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatal(err)
		}
	}
	exec(older("after"))
	for _, id := range []string{"before", "after"} {
		var says string
		if err := st.Pool().QueryRow(ctx, `SELECT concat_ws('|', outer_run, outer_path, outer_try, depth, by_failure, reason_of.reason) FROM automation_runs r
			JOIN automation_run_stops reason_of ON reason_of.run = r.id WHERE id = $1`, id).Scan(&says); err != nil || says != "||0|1|f|by-admin" {
			t.Errorf("%s: %q %v", id, says, err)
		}
	}
	run, _, _, err := st.AutomationRun(ctx, "after")
	if err != nil || run.OuterRun != "" || run.Depth != 1 {
		t.Errorf("%+v %v", run, err)
	}
}
