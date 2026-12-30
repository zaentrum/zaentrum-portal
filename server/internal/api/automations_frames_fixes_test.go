package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// stepFirst is a step as an entry of branches: has it.
func stepFirst(step string) string {
	return indented(6, "- "+strings.TrimLeft(indented(2, step), " "))
}

// sideBySide is a parallel of branches, each of one level: a name, the step it
// begins with, and its steps.
func sideBySide(branches ...[]string) string {
	out := "kind: parallel\nbranches:\n"
	for _, b := range branches {
		out += "  - name: " + b[0] + "\n    first: " + b[1] + "\n    steps:\n"
		for _, step := range b[2:] {
			out += stepFirst(step)
		}
	}
	return out
}

// tooLarge is a number jsonb takes no more than a test's decoder does: it is
// read as a smaller one.
const tooLarge = "1e200000"

// read is an answer of the route, with what it says as it is written.
func (e *callEnv) read(url string) (jsonMap, string) {
	e.t.Helper()
	w := e.do(adminOne, "GET", url, nil)
	if w.Code != 200 {
		e.t.Fatalf("GET %s: %d %s", url, w.Code, w.Body.String())
	}
	page := jsonMap{}
	if err := json.Unmarshal([]byte(strings.ReplaceAll(w.Body.String(), tooLarge, "1e200")), &page); err != nil {
		e.t.Fatalf("GET %s: %v", url, err)
	}
	return page, w.Body.String()
}

// shownAll is the page of a run with its drawing and every row, and holds marks
// and rows together.
func (e *callEnv) shownAll(of, id, ask string) jsonMap {
	e.t.Helper()
	page, _ := e.read("/automation-runs/" + id + "?drawing=marks&limit=100" + ask)
	framesHold(e, of+" "+ask, page)
	return page
}

// markOf is the mark of a step on a page, nil where it has none.
func markOf(page jsonMap, step string) jsonMap {
	for _, x := range page["marks"].([]any) {
		if m := x.(jsonMap); m["step"] == step {
			return m
		}
	}
	return nil
}

// countsOf are the counts of a mark: total, done, failed, left, running and
// shown, "-" for one it hasn't.
func countsOf(m jsonMap) string {
	out := []string{}
	for _, k := range []string{"total", "done", "failed", "left", "running", "shown"} {
		if v, ok := m[k]; ok {
			out = append(out, fmt.Sprint(v))
		} else {
			out = append(out, "-")
		}
	}
	return strings.Join(out, " ")
}

// statesOf are the rows of a page by their paths: the state and the reason of
// the step's own row.
func statesOf(page jsonMap) map[string]string {
	out := map[string]string{}
	for _, x := range page["steps"].([]any) {
		if row := x.(jsonMap); row["kind"] != "plan" {
			reason, _ := row["reason"].(string)
			out[row["path"].(string)] = strings.TrimSpace(row["state"].(string) + " " + reason)
		}
	}
	return out
}

// oneByOne holds each row of a page to what step= answers of its path.
func (e *callEnv) oneByOne(id string, page jsonMap) {
	e.t.Helper()
	for _, x := range page["steps"].([]any) {
		row := x.(jsonMap)
		alone, _ := e.read("/automation-runs/" + id + "?step=" + url.QueryEscape(row["path"].(string)))
		if !slices.ContainsFunc(alone["steps"].([]any), func(x any) bool {
			got := x.(jsonMap)
			return got["path"] == row["path"] && got["state"] == row["state"] && got["reason"] == row["reason"] && got["kind"] == row["kind"]
		}) {
			e.t.Errorf("%v alone is %v, in the list %v", row["path"], alone["steps"], row)
		}
	}
}

// newStart is a start of the server over the database as it is: every
// migration again, with drop also the index of 030, as over the log a server
// without it has written.
func (e *callEnv) newStart(drop bool) {
	e.t.Helper()
	if drop {
		e.exec(`DROP INDEX IF EXISTS automation_run_log_level`)
	}
	if err := e.st.Migrate(e.t.Context(), db.Migrations, "zaentrum-admin"); err != nil {
		e.t.Fatalf("the server does not start: %v", err)
	}
}

// What a service answers stands in the entry of a step that tells its progress,
// also what jsonb does not take, and what reads like a member of an entry. Such
// a run ends, is shown whole and survives a new start of the server.
func TestFramesValuesTheDatabaseDoesNotTake(t *testing.T) {
	for name, value := range map[string]string{
		"nul":       `"a\u0000b"`,
		"huge":      `1e200000`,
		"lookalike": `{"state":"failed","exit":"no","atOnce":1,"reason":"command-changed","path":"s9:1"}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newCallEnv(t)
			framed(t)
			e.saying(func(w http.ResponseWriter, c tookCall) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(c.body, "Find(") {
					_, _ = w.Write([]byte(`{"data":{"done":{"total":2,"ids":["t1","t2"],"name":` + value + `}}}`))
					return
				}
				_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
			})
			told := "progress:\n  done: \"{s0.name}\"\n  of: \"{s0.total}\"\n"
			e.publishedCode("mine", handFlow("mine", listFind+"next: s1\n"+told,
				loopOver("{s0.ids}", told, "x", holdStep("x", "{item}", told))))
			e.running()
			id := e.pressed("own.mine", nil)
			if got := e.ended(id); strings.TrimSpace(got) != "done" {
				t.Fatalf("the run ended %q", got)
			}
			page := e.shownAll(name, id, "")
			if got := countsOf(markOf(page, "s1")); got != "2 2 0 0 0 2" {
				t.Errorf("the loop counts %s", got)
			}
			if got := markOf(page, "s0")["exits"]; !reflect.DeepEqual(got, []any{"next"}) {
				t.Errorf("the search took %v", got)
			}
			if len(page["steps"].([]any)) != 4 {
				t.Errorf("the rows are %v", statesOf(page))
			}
			e.oneByOne(id, page)
			if _, said := e.read("/automation-runs/" + id); name == "huge" && !strings.Contains(said, `"done":`+tooLarge) {
				t.Errorf("the progress is not answered as it was told: %s", said)
			}
			for _, drop := range []bool{false, true} {
				e.newStart(drop)
				if again := e.shownAll(name, id, ""); !reflect.DeepEqual(again, page) {
					t.Errorf("after a new start the page is %v", again)
				}
			}
		})
	}
}

// A run that ends as a command was changed, with no item that failed: the item
// whose step ended it is shown, that step failed. What the end cut off beside it
// is left, also in the list of steps, but for the frames the step stands in.
func TestFramesACommandChanged(t *testing.T) {
	e := newCallEnv(t)
	framed(t)
	never := make(chan struct{})
	close(never)
	e.sayingLists(map[string][]string{"own.mine": {"2s", "1h", "1h"}}, never)
	e.publishedCode("mine", handFlow("mine", listFind+"next: s1\n", loopOver("{s0.ids}", "at-once: 3\n", "p",
		"id: p\n"+sideBySide(
			[]string{"one", "w", "id: w\nkind: wait\nfor: \"{s1.item}\"\nnext: x\n", holdStep("x", "t1")},
			[]string{"two", "y", "id: y\nkind: wait\nfor: 1h\n"}))))
	e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "all wait", func() bool {
		return e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'step' AND entry LIKE '%"step":"y"%'`, id) == 3
	})
	d := callCatalog()
	for _, c := range d["commands"].([]jsonMap) {
		if c["name"] == "hold" {
			c["data"] = []string{"title", "person"}
		}
	}
	e.catalog.serve(d)
	discCache.mu.Lock()
	discCache.found, discCache.complete, discCache.until = nil, nil, time.Time{}
	discCache.invalidated++
	discCache.mu.Unlock()
	if got := e.ended(id); got != "failed command-changed" {
		t.Fatalf("the run ended %q", got)
	}

	page := e.shownAll("changed", id, "")
	if got, want := statesOf(page), map[string]string{
		"s0:1": "done",
		"s1:1": "failed command-changed",

		"s1:1[1]/p:1":     "failed command-changed",
		"s1:1[1]/p:1/w:1": "done",
		"s1:1[1]/p:1/x:1": "failed command-changed",
		"s1:1[1]/p:1/y:1": "left",

		"s1:1[2]/p:1":     "left",
		"s1:1[2]/p:1/w:1": "left",
		"s1:1[2]/p:1/y:1": "left",
		"s1:1[3]/p:1":     "left",
		"s1:1[3]/p:1/w:1": "left",
		"s1:1[3]/p:1/y:1": "left",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("the rows are %v", got)
	}
	if got := countsOf(markOf(page, "s1")); got != "3 0 0 3 0 1" {
		t.Errorf("the loop counts %s", got)
	}
	if m := markOf(page, "x"); m["state"] != "failed" || m["reason"] != "command-changed" {
		t.Errorf("the step that ended it is %v", m)
	}
	if got := countsOf(markOf(page, "p")); got != "2 0 0 2 0 -" {
		t.Errorf("its parallel counts %s", got)
	}
	e.oneByOne(id, page)
	// Another item is as the list of steps has it, and another limit too.
	for _, x := range e.shownAll("changed", id, "&item=s1:2")["marks"].([]any) {
		if m := x.(jsonMap); m["step"] == "w" && m["state"] != "left" || m["step"] == "p" && m["state"] != "left" {
			t.Errorf("of the second item %v", m)
		}
	}
	for offset := range 12 {
		for _, x := range e.must(200, "GET", fmt.Sprintf("/automation-runs/%s?limit=1&offset=%d", id, offset), nil)["steps"].([]any) {
			row := x.(jsonMap)
			reason, _ := row["reason"].(string)
			if got, want := strings.TrimSpace(row["state"].(string)+" "+reason), statesOf(page)[row["path"].(string)]; got != want {
				t.Errorf("%v alone on a page is %s, not %s", row["path"], got, want)
			}
		}
	}
}

// running counts what has begun a step and has not ended: not a branch that
// never began, not one that was left, whose end ends no step of another branch.
func TestFramesRunningHasBegun(t *testing.T) {
	e := newCallEnv(t)
	framed(t)
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	e.sayingLists(nil, release)
	// The third fails once the first's call is under way, which then goes on.
	e.publishedCode("mine", handFlow("mine", sideBySide(
		[]string{"goes", "a", holdStep("a", "hang")},
		[]string{"waits", "w", "id: w\nkind: wait\nfor: 1h\n"},
		[]string{"fails", "v", "id: v\nkind: wait\nfor: 1s\nnext: b\n", "id: b\nkind: end\noutcome: failed\nreason: refused\n"})))
	e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "one ended, one was left", func() bool {
		return e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'item'`, id) == 2
	})
	page := e.shownAll("running", id, "")
	if got := countsOf(markOf(page, "s0")); got != "3 0 1 1 1 -" {
		t.Errorf("the parallel counts %s", got)
	}
	states := statesOf(page)
	if states["s0:1/a:1"] != "running" || states["s0:1/w:1"] != "left" {
		t.Errorf("the rows are %v", states)
	}
	if m := markOf(page, "a"); m["state"] != "running" {
		t.Errorf("the branch that goes on is %v", m)
	}

	// The run as it stood when two of the three had begun.
	before := strings.Repeat("b", 32)
	e.exec(`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, begun)
		SELECT $2, automation, version, approval, flow, at_once, start, began_at, 1, 'running', true FROM automation_runs WHERE id = $1`, id, before)
	e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		SELECT $2, number, at, kind, hold, entry FROM automation_run_log WHERE run = $1 AND number <=
			(SELECT number FROM automation_run_log WHERE run = $1 AND kind = 'step' AND starts_with(entry, '{"path":"s0:1/w:1"'))`, id, before)
	two := e.shownAll("two begun", before, "")
	if got := countsOf(markOf(two, "s0")); got != "3 0 0 1 2 -" {
		t.Errorf("with two begun the parallel counts %s", got)
	}
	if got := len(two["steps"].([]any)); got != 3 {
		t.Errorf("with two begun the rows are %v", statesOf(two))
	}

	free()
	e.ended(id)
	if got := countsOf(markOf(e.shownAll("ended", id, ""), "s0")); got != "3 1 1 1 0 -" {
		t.Errorf("the parallel counts %s", got)
	}
}

// item= holds for every number of the list: one past what the loop takes on, or
// that has not begun, is shown with no step begun; a number past the list is as
// none.
func TestFramesAnItemThatHasNotBegun(t *testing.T) {
	e := newCallEnv(t)
	framed(t)
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	e.sayingLists(map[string][]string{"own.mine": {"t1", "hang2", "t3", "t4", "t5"}}, release)
	e.publishedCode("mine", handFlow("mine", listFind+"next: s1\n", loopOver("{s0.ids}", "most: 3\n", "x", holdStep("x", "{item}"))))
	e.running()
	id := e.pressed("own.mine", nil)
	eventually(t, "the second hangs", func() bool {
		return e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'call'`, id) == 3
	})
	for asked, want := range map[int]struct {
		shown int
		inner string
	}{1: {1, "s1:1[1]/x:1"}, 2: {2, "s1:1[2]/x:1"}, 3: {3, ""}, 4: {4, ""}, 5: {5, ""}, 6: {2, "s1:1[2]/x:1"}, 70000: {2, "s1:1[2]/x:1"}} {
		page := e.shownAll("asked", id, fmt.Sprintf("&item=s1:%d", asked))
		inner := ""
		if m := markOf(page, "x"); m != nil {
			inner = m["path"].(string)
		}
		if got := countsOf(markOf(page, "s1")); got != fmt.Sprintf("5 1 0 3 1 %d", want.shown) || inner != want.inner {
			t.Errorf("item %d: the loop counts %s, its step is %q", asked, got, inner)
		}
	}
}

// A frame counts the ends of its own items alone: the step's first time is not
// its tenth, though one path begins with the other.
func TestFramesTheTenthTime(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	for _, entry := range []string{
		`{"path":"s1:1[1]","state":"done"}`, `{"path":"s1:10[1]","state":"failed"}`, `{"path":"s1:10[2]","state":"done"}`,
		`{"path":"p:1","state":"done","branch":"a"}`, `{"path":"p:10","state":"failed","branch":"a"}`,
	} {
		e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
			SELECT $1, max(number) + 1, now(), 'item', 0, $2 FROM automation_run_log WHERE run = $1`, id, entry)
	}
	if err := e.st.ReadAutomations(t.Context(), func(tx *store.AutomationTx) error {
		for path, want := range map[string]store.Ended{"s1:1": {Done: 1, All: 1}, "s1:10": {Done: 1, Failed: 1, All: 2, Fell: 1},
			"p:1": {Done: 1, All: 1}, "p:10": {Failed: 1, All: 1}} {
			if got, err := tx.RunEnded(id, "", path); err != nil || got != want {
				t.Errorf("of %s %+v ended, %v", path, got, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A case may have any name, so an exit is read as it stands in its entry, also
// with what is escaped there.
func TestFramesAnExitsName(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	names := []string{`plain`, `a "quoted" one`, `back\slash`, `<b> & c`, "two\nlines"}
	for i, name := range names {
		for _, x := range []struct {
			kind  string
			entry jsonMap
		}{{"step", jsonMap{"step": "q"}}, {"exit", jsonMap{"exit": name}}} {
			x.entry["path"] = fmt.Sprintf("q:%d", i+1)
			e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
				SELECT $1, max(number) + 1, now(), $2, 0, $3 FROM automation_run_log WHERE run = $1`, id, x.kind, asWritten(t, x.entry))
		}
	}
	if err := e.st.ReadAutomations(t.Context(), func(tx *store.AutomationTx) error {
		marks, _, err := tx.RunMarks(id, []string{""})
		for _, m := range marks {
			if m.Step == "q" && !slices.Equal(m.Exits, names) {
				t.Errorf("the exits are %q", m.Exits)
			}
		}
		if !slices.ContainsFunc(marks, func(m store.RunMark) bool { return m.Step == "q" }) {
			t.Errorf("no mark of the step in %v", marks)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Where the run's code can't be read any more, the log says which frame is a
// loop. No count is below zero and they never add up to more than the total;
// where the log can't say how many branches go on, the frame has no counts.
func TestFramesCodeThatCantBeRead(t *testing.T) {
	e := newCallEnv(t)
	framed(t)
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	e.sayingLists(map[string][]string{"own.loops": {"t1", "hang2", "t3"}}, release)
	e.publishedCode("mine", handFlow("mine", sideBySide(
		[]string{"one", "a", holdStep("a", "hang")},
		[]string{"two", "b", holdStep("b", "t2")},
		[]string{"three", "c", holdStep("c", "t3")})))
	e.publishedCode("loops", handFlow("loops", listFind+"next: s1\n", loopOver("{s0.ids}", "", "x", holdStep("x", "{item}"))))
	e.running()
	both, loop := e.pressed("own.mine", nil), e.pressed("own.loops", nil)
	eventually(t, "two branches and one item ended", func() bool {
		return e.count(`SELECT count(*) FILTER (WHERE run = $1) * 10 + count(*) FILTER (WHERE run = $2)
			FROM automation_run_log WHERE kind = 'item'`, both, loop) == 21
	})
	eventually(t, "the second item hangs", func() bool {
		return e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'call'`, loop) == 3
	})
	unreadable := func() {
		e.exec(`UPDATE automation_run_flows SET code = 'flow: ['`)
	}
	marks := func(id, step string) string {
		return countsOf(markOf(e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks", nil), step))
	}
	if got := marks(both, "s0"); got != "3 2 0 0 1 -" {
		t.Errorf("readable, the parallel counts %s", got)
	}
	unreadable()
	if got := marks(both, "s0"); got != "- - - - - -" {
		t.Errorf("unreadable, the parallel counts %s", got)
	}
	if got := marks(loop, "s1"); got != "3 1 0 1 1 2" {
		t.Errorf("unreadable, the loop counts %s", got)
	}
	free()
	e.ended(both)
	e.ended(loop)
	unreadable()
	if got := marks(both, "s0"); got != "3 3 0 0 0 -" {
		t.Errorf("ended and unreadable, the parallel counts %s", got)
	}
	if got := marks(loop, "s1"); got != "3 3 0 0 0 3" {
		t.Errorf("ended and unreadable, the loop counts %s", got)
	}
}
