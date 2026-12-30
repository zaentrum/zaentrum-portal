package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Loops and branches as a run's page has them: items beside each step, and the
// marks of one item with the counts of its frame.

// A flow with a for each and a side by side is published and runs to its end,
// both among the kinds that run (R.C48).
func TestRC48AFlowWithBothIsPublishedAndRun(t *testing.T) {
	e := newCallEnv(t)
	for _, kind := range []string{"each", "parallel"} {
		if slices.Contains(runner.NotYet.Steps, kind) {
			t.Errorf("a step of the kind %s is not run yet", kind)
		}
	}
	e.sayingLists(map[string][]string{"own.mine": {"t1", "t2"}}, nil)
	e.publishedCode("mine", handFlow("mine", listFind+"next: s1\n",
		loopOver("{s0.ids}", "", "x", holdStep("x", "{item}"))+"next: s2\n",
		"kind: parallel\nbranches:\n  - name: left\n    first: l\n    steps:\n"+
			indented(6, "- "+strings.TrimLeft(indented(2, holdStep("l", "t3")), " "))+"  - name: right\n    first: r\n    steps:\n"+
			indented(6, "- "+strings.TrimLeft(indented(2, holdStep("r", "t4")), " "))))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "done" {
		t.Fatalf("it ended %s", got)
	}
	held := e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'call' AND (entry LIKE '%/x:1"%' OR entry LIKE '%/l:1"%' OR entry LIKE '%/r:1"%')`, id)
	if held != 4 {
		t.Errorf("%d calls in the frames, not 4", held)
	}
}

// indented is a text with each line that much further in.
func indented(by int, text string) string {
	in := strings.Repeat(" ", by)
	return in + strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "\n"+in) + "\n"
}

// loopOver is an each over a list, with these steps in it.
func loopOver(list, more, first string, steps ...string) string {
	out := "kind: each\nin: \"" + list + "\"\n" + more + "first: " + first + "\nsteps:\n"
	for _, s := range steps {
		out += indented(2, "- "+strings.TrimLeft(indented(2, s), " "))
	}
	return out
}

func holdStep(id, title string, more ...string) string {
	return "id: " + id + "\nkind: action\ncommand: catalog hold\nwith:\n  id: \"" + title + "\"\n" + strings.Join(more, "")
}

const listFind = "kind: action\ncommand: catalog find\nwith:\n  search: \"new\"\n  kind: \"movie\"\n"

// sayingLists has a search answer the list of an automation, and a hold do what
// its title says: hang until release, fail, fail once an item is done, or answer
// once a wait has begun.
func (e *callEnv) sayingLists(lists map[string][]string, release <-chan struct{}) {
	e.saying(func(w http.ResponseWriter, c tookCall) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(c.body, "Find(") {
			b, _ := json.Marshal(lists[c.claims.Sub])
			_, _ = fmt.Fprintf(w, `{"data":{"done":{"total":%d,"ids":%s}}}`, len(lists[c.claims.Sub]), b)
			return
		}
		if strings.Contains(c.body, "hang") {
			<-release
		}
		once := func(what string) {
			for range 5000 {
				if e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND `+what, c.claims.Run) > 0 {
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
		if strings.Contains(c.body, "late") {
			once(`kind = 'step' AND entry LIKE '%/w:1"%'`)
		}
		if strings.Contains(c.body, "refused") {
			if strings.Contains(c.body, "refused-after") {
				once(`kind = 'item'`)
			}
			_, _ = w.Write([]byte(`{"errors":[{"message":"this title has no original","extensions":{"code":"NO_ORIGINAL"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
	})
}

// ─── what marks have to say ──────────────────────────────────────────────────

// inItem is the end of an item's path: the frame's path and the number.
var inItem = regexp.MustCompile(`^(.*)\[(\d+)\]$`)

// framesHold holds the marks of a run to its rows and its log: the marks of the
// steps in a frame are what the rows of the item it shows come to, and the
// counts what its items came to. page is with marks and has all rows.
func framesHold(e *callEnv, of string, page jsonMap) {
	t := e.t
	t.Helper()
	if page["next"] != nil {
		t.Fatalf("%s: not all of its steps are in one answer", of)
	}
	rows, marks := page["steps"].([]any), page["marks"].([]any)
	last := map[string]jsonMap{}
	for _, x := range marks {
		m := x.(jsonMap)
		last[m["step"].(string)] = m
	}
	// A row is shown where each frame it stands in is at its last time, and at
	// the item it shows.
	shown := func(x any) bool {
		path := x.(jsonMap)["path"].(string)
		parts := strings.Split(path, "/")
		for i, part := range parts[:len(parts)-1] {
			m := last[part[:strings.IndexByte(part, ':')]]
			at := strings.Join(parts[:i+1], "/")
			if n, each := m["shown"]; each {
				at, _ = strings.CutSuffix(at, fmt.Sprintf("[%v]", n))
			}
			if at != m["path"] {
				return false
			}
		}
		return true
	}
	want := marksOfRows(slices.DeleteFunc(slices.Clone(rows), func(x any) bool { return !shown(x) }))
	got := []any{}
	begun, ended := map[string]map[string]bool{}, map[string]bool{}
	for _, x := range rows {
		parts := strings.Split(x.(jsonMap)["path"].(string), "/")
		for i := range parts[:len(parts)-1] {
			at, item := strings.Join(parts[:i+1], "/"), ""
			if m := inItem.FindStringSubmatch(at); m != nil {
				at, item = m[1], m[2]
			} else {
				item = strconv.Itoa(int(x.(jsonMap)["items"].([]any)[i].(jsonMap)["n"].(float64)))
			}
			if begun[at] == nil {
				begun[at] = map[string]bool{}
			}
			begun[at][item] = true
		}
		ended[x.(jsonMap)["path"].(string)] = x.(jsonMap)["ended"] != nil
	}
	for _, x := range marks {
		m := jsonMap{}
		for k, v := range x.(jsonMap) {
			m[k] = v
		}
		if m["total"] != nil {
			n := func(k string) int { return int(m[k].(float64)) }
			if n("done")+n("failed")+n("left")+n("running") != n("total") {
				t.Errorf("%s: %v don't come to its total", of, m)
			}
			// Branches go on from where their frame began, before their first
			// step has: only of an each is what goes on what has a row.
			if path := m["path"].(string); ended[path] && n("running") != 0 || m["shown"] != nil && n("done")+n("failed")+n("running") > len(begun[path]) {
				t.Errorf("%s: %v, and %d began", of, m, len(begun[path]))
			}
			if s := m["shown"]; s != nil && !begun[m["path"].(string)][fmt.Sprint(s)] && !strings.Contains(of, "item=") {
				t.Errorf("%s: %v shows an item that did not begin", of, m)
			}
		}
		for _, k := range []string{"total", "done", "failed", "left", "running", "shown"} {
			delete(m, k)
		}
		got = append(got, m)
	}
	byStep := func(a, b any) int { return strings.Compare(a.(jsonMap)["step"].(string), b.(jsonMap)["step"].(string)) }
	slices.SortFunc(got, byStep)
	slices.SortFunc(want, byStep)
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Errorf("%s: marks\n%s\nof the rows\n%s", of, g, w)
	}
	for _, x := range rows {
		row := x.(jsonMap)
		items, _ := row["items"].([]any)
		parts := strings.Split(row["path"].(string), "/")
		if len(items) != len(parts)-1 {
			t.Fatalf("%s: %v stands in %v", of, row["path"], items)
		}
		for i, x := range items {
			in := x.(jsonMap)
			frame, _, _ := strings.Cut(parts[i], ":")
			if n, _ := in["n"].(float64); in["frame"] != frame || n < 1 || n > in["of"].(float64) ||
				strings.HasSuffix(parts[i], "]") && !strings.HasSuffix(parts[i], fmt.Sprintf("[%v]", n)) {
				t.Errorf("%s: %v stands in %v", of, row["path"], items)
			}
		}
	}
}

// A run with frames in frames that goes on while it is read: rows and marks of
// one answer hold together at every moment, whatever item is asked for.
func TestFramesAreOfOneMoment(t *testing.T) {
	e := newCallEnv(t)
	never := make(chan struct{})
	close(never)
	e.sayingLists(map[string][]string{"own.mine": {"t1", "t2", "refused", "t4"}}, never)
	e.publishedCode("mine", handFlow("mine", listFind+"next: s1\n", loopOver("{s0.ids}", "at-once: 2\non-failure: go-on\n", "p",
		"id: p\nkind: parallel\nbranches:\n  - name: left\n    first: i\n    steps:\n"+
			indented(6, "- "+strings.TrimLeft(indented(2, "id: i\n"+loopOver("{s0.ids}", "at-once: 2\n", "x", holdStep("x", "{item}"))), " "))+
			"  - name: right\n    first: y\n    steps:\n"+indented(6, "- "+strings.TrimLeft(indented(2, holdStep("y", "{item}")), " ")))))
	e.running()
	moments := map[float64]bool{}
	for run := 0; run < 4 || len(moments) < 10 && run < 40; run++ {
		id := e.pressed("own.mine", nil)
		for over := false; !over; {
			over = e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND ended_at IS NOT NULL`, id) == 1
			for _, ask := range []string{"", "&item=s1:1", "&item=s1:2&item=i:1"} {
				page := e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks&limit=100"+ask, nil)
				framesHold(e, fmt.Sprintf("run %d with %q", run, ask), page)
				moments[page["total"].(float64)] = true
				if t.Failed() {
					return
				}
			}
		}
		if got := e.ended(id); got != "failed refused" && got != "failed NO_ORIGINAL" {
			t.Logf("it ended %s", got)
		}
	}
	if len(moments) < 10 {
		t.Errorf("the runs were read at %d moments alone", len(moments))
	}
}

// Each page of a run's steps is the part of the whole list it stands for, also
// where the entries of its steps lie among those of others, and one step alone
// is what the list has of it.
func TestFramesPagesAreTheList(t *testing.T) {
	e := newCallEnv(t)
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	e.sayingLists(map[string][]string{"own.mine": {"t1", "hang2", "t3", "hang4", "t5", "refused", "t7"}}, release)
	e.publishedCode("mine", handFlow("mine", listFind+"next: s1\n",
		loopOver("{s0.ids}", "at-once: 4\non-failure: go-on\n", "x", holdStep("x", "{item}", "next: y\n"), holdStep("y", "{s1.item}"))+"next: s2\nfailed: s2\n",
		"kind: wait\nfor: 1h\n"))
	e.running()
	id := e.pressed("own.mine", nil)
	hold := func() {
		t.Helper()
		all := e.must(200, "GET", "/automation-runs/"+id+"?limit=100", nil)["steps"].([]any)
		for _, limit := range []int{1, 2, 5} {
			got := []any{}
			for offset, pages := 0, 0; ; pages++ {
				page := e.must(200, "GET", fmt.Sprintf("/automation-runs/%s?limit=%d&offset=%d", id, limit, offset), nil)
				got = append(got, page["steps"].([]any)...)
				if page["next"] == nil {
					break
				}
				offset = int(page["next"].(float64))
			}
			if !reflect.DeepEqual(got, all) {
				g, _ := json.MarshalIndent(got, "", " ")
				a, _ := json.MarshalIndent(all, "", " ")
				t.Fatalf("by %d the list is\n%s\nand at once\n%s", limit, g, a)
			}
		}
		for _, x := range all {
			row := x.(jsonMap)
			one := e.must(200, "GET", "/automation-runs/"+id+"?step="+strings.NewReplacer("[", "%5B", "]", "%5D", "/", "%2F").Replace(row["path"].(string)), nil)["steps"].([]any)
			if !slices.ContainsFunc(one, func(x any) bool { return reflect.DeepEqual(x, row) }) {
				t.Errorf("%v alone is %v, in the list %v", row["path"], one, row)
			}
		}
	}
	eventually(t, "two hang, and the others are over", func() bool {
		return e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'item'`, id) == 5
	})
	hold()
	free()
	eventually(t, "it waits", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	hold()
}

// The item that is shown is the first that failed, not the one with the lowest
// number; and of a frame's texts a page reads what it was given and answered, not
// its items and their values.
func TestFramesTheFirstThatFailed(t *testing.T) {
	e := newCallEnv(t)
	e.sayingLists(map[string][]string{"own.mine": {"refused-after", "refused", "t3"}}, nil)
	e.publishedCode("mine", handFlow("mine", listFind+"next: s1\n", loopOver("{s0.ids}", "at-once: 2\non-failure: go-on\ngives: \"{item}\"\n", "x", holdStep("x", "{item}"))))
	e.running()
	id := e.pressed("own.mine", nil)
	e.ended(id)
	page := e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks&limit=100", nil)
	framesHold(e, "the run", page)
	for _, x := range page["marks"].([]any) {
		if m := x.(jsonMap); m["step"] == "s1" && (m["shown"] != 2.0 || m["failed"] != 2.0 || m["done"] != 1.0 || m["total"] != 3.0) {
			t.Errorf("the mark is %v", m)
		}
	}
	if err := e.st.ReadAutomations(t.Context(), func(tx *store.AutomationTx) error {
		numbers := []int{}
		for n := range 100 {
			numbers = append(numbers, n)
		}
		texts, err := tx.RunTexts(id, numbers, 100, 100)
		for _, x := range texts {
			if !slices.Contains([]string{"input", "given", "plan", "request", "answer"}, x.Part) {
				t.Errorf("%s of entry %d is read", x.Part, x.Number)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM automation_run_texts WHERE run = $1 AND (part = 'value' OR part LIKE 'item/%')`, id); n != 6 {
		t.Errorf("the log has %d texts of items", n)
	}
}

// A step in an item that is left ends with it, while the run goes on; what is
// open in a frame as the run is stopped is left too.
func TestFramesWhatIsLeft(t *testing.T) {
	e := newCallEnv(t)
	e.sayingLists(map[string][]string{"own.fails": {"t1", "late-refused", "t3"}, "own.stopped": {"t1", "t2", "t3"}}, nil)
	for _, key := range []string{"fails", "stopped"} {
		e.publishedCode(key, handFlow(key, listFind+"next: s1\n",
			loopOver("{s0.ids}", "at-once: 2\n", "x", holdStep("x", "{item}", "next: w\n"), "id: w\nkind: wait\nfor: 1h\n")+"failed: s2\n", "kind: wait\nfor: 1h\n"))
	}
	e.running()
	waits := func(id, step string) {
		t.Helper()
		eventually(t, "it waits in "+step, func() bool {
			return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock' AND step LIKE $2`, id, step) == 1
		})
	}
	holds := func(id, state string, done, failed, left, running float64) {
		t.Helper()
		page := e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks&limit=100", nil)
		framesHold(e, "with "+state, page)
		for _, x := range page["marks"].([]any) {
			if m := x.(jsonMap); m["step"] == "s1" && (m["done"] != done || m["failed"] != failed || m["left"] != left || m["running"] != running) {
				t.Errorf("with %s the mark is %v", state, m)
			}
		}
		for _, x := range page["steps"].([]any) {
			if row := x.(jsonMap); row["path"] == "s1:1[1]/w:1" && (row["state"] != state || (row["ended"] == nil) != (state == "waiting")) {
				t.Errorf("the wait of the first item is %v, not %s", row, state)
			}
		}
	}
	id := e.pressed("own.fails", nil)
	waits(id, "s2%")
	holds(id, "left", 0, 1, 2, 0)

	id = e.pressed("own.stopped", nil)
	waits(id, "s1%")
	eventually(t, "both wait", func() bool {
		return e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'step' AND entry LIKE '%/w:1"%'`, id) == 2
	})
	holds(id, "waiting", 0, 0, 1, 2)
	e.must(200, "POST", "/automation-runs/"+id+"/stop", nil)
	e.ended(id)
	holds(id, "stopped", 0, 0, 3, 0)
}

// item takes a frame's id and a number, once for each frame, beside a drawing.
func TestFramesItemsValuesAreHeld(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	for _, query := range []string{"drawing=1&item=", "drawing=1&item=s1", "drawing=1&item=s1:", "drawing=1&item=:1", "drawing=1&item=s1:0", "drawing=1&item=s1:01",
		"drawing=1&item=s1:-1", "drawing=1&item=s1:x", "drawing=1&item=s1:1&item=s1:2", "item=s1:1", "drawing=1&item=s1:99999999999999999999"} {
		e.refused(400, "body", "GET", "/automation-runs/"+id+"?"+query, nil)
	}
	// A frame that isn't there is as none.
	e.must(200, "GET", "/automation-runs/"+id+"?drawing=1&item=none:1&item=s0:4", nil)
}

// ─── the answer files ────────────────────────────────────────────────────────

// framePages takes the answers of runs with loops and branches, each but the
// long one of a run the runner carried out against the test services.
func framePages(p *pages, e *callEnv) {
	t := e.t
	t.Helper()
	p.e, p.normal = e.autoEnv, sameEachTime()
	p.answered = func(of string, out jsonMap) {
		t.Helper()
		if out["marks"] != nil && out["next"] == nil {
			framesHold(e, of, out)
		}
	}
	defer func() { p.normal, p.answered = nil, nil }()

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	e.sayingLists(map[string][]string{
		"own.going": {"t1", "hang2", "hang3", "hang4", "t5", "t6", "t7"},
		"own.stops": {"t1", "refused", "t3", "t4"}, "own.goes-on": {"t1", "refused", "t3", "t4"},
		"own.nested": {"t1", "t2"}, "own.waits": {"t1", "late2", "t3"},
	}, release)
	publish := func(key, code string) string {
		t.Helper()
		e.later(time.Minute)
		e.publishedCode(key, code)
		return "own." + key
	}
	loop := func(more string, steps ...string) string {
		first, _, _ := strings.Cut(strings.TrimPrefix(steps[0], "id: "), "\n")
		return loopOver("{s0.ids}", more, first, steps...)
	}
	flowOver := func(title, frame string) string { return handFlow(title, listFind+"next: s1\n", frame) }
	going := publish("going", flowOver("three at once", loop("at-once: 3\n", holdStep("x", "{item}"))))
	stops := publish("stops", flowOver("stops at a failure", loop("", holdStep("x", "{item}"))))
	goesOn := publish("goes-on", flowOver("goes on after a failure", loop("on-failure: go-on\n", holdStep("x", "{item}"))))
	nested := publish("nested", flowOver("one in another", loop("", "id: i\n"+loopOver("{s0.ids}", "next: y\n", "x", holdStep("x", "{s1.item}-{item}")), holdStep("y", "{item}"))))
	branches := publish("branches", handFlow("side by side", "kind: parallel\nbranches:\n  - name: left\n    first: l\n    steps:\n"+
		indented(6, "- "+strings.TrimLeft(indented(2, holdStep("l", "t1")), " "))+"  - name: right\n    first: r\n    steps:\n"+
		indented(6, "- "+strings.TrimLeft(indented(2, holdStep("r", "refused-after")), " "))))
	waits := publish("waits", flowOver("all wait", loop("at-once: 2\n", holdStep("x", "{item}", "next: w\n"), "id: w\nkind: wait\nfor: 1h\n")))

	const run = "/automation-runs/"
	stop := e.running()
	over := func(name, file string, more ...string) {
		t.Helper()
		id := e.pressed(name, nil)
		e.ended(id)
		p.take("run-"+file, 200, "GET", run+id+"?drawing=1", nil)
		for i := 0; i < len(more); i += 2 {
			p.take("run-"+more[i], 200, "GET", run+id+more[i+1], nil)
		}
	}
	id := e.pressed(going, nil)
	eventually(t, "one is done, three go on", func() bool {
		return e.count(`SELECT count(*) FILTER (WHERE kind = 'item') * 10 + count(*) FILTER (WHERE kind = 'call') FROM automation_run_log WHERE run = $1`, id) == 15
	})
	p.take("run-each-going", 200, "GET", run+id+"?drawing=1", nil)
	p.take("run-each-item", 200, "GET", run+id+"?drawing=marks&item=s1:1", nil)
	// Three go on and one is done: the seventh item has not begun.
	p.take("run-each-not-begun", 200, "GET", run+id+"?drawing=marks&item=s1:7", nil)
	over(stops, "each-stopped", "each-step", "?step=s1%3A1%5B2%5D%2Fx%3A1")
	over(goesOn, "each-went-on")
	over(nested, "each-in-each", "each-in-each-item", "?drawing=marks&item=s1:1&item=i:1")
	over(branches, "parallel-failed")
	id = e.pressed(waits, nil)
	eventually(t, "all wait", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	p.take("run-each-waiting", 200, "GET", run+id+"?drawing=1", nil)
	stop()
	free()

	id = e.manyItems(10_000)
	p.take("run-each-many", 200, "GET", run+id+"?drawing=1&limit=5", nil)
}

// manyItems writes the log of a run over n items, each with a choice and a call,
// of which the last three go on, and answers its id.
func (e *callEnv) manyItems(n int) string {
	e.t.Helper()
	e.publishedCode("many", handFlow("many items", listFind+"next: s1\n", loopOver("{s0.ids}", "at-once: 3\n", "c",
		"id: c\nkind: choose\nvalue: \"{s0.total}\"\ncases:\n  - name: too many\n    least: 100000\n    next: x\notherwise: x\n", holdStep("x", "{item}"))))
	base, id := e.pressed("own.many", nil), fmt.Sprintf("%032x", n)
	at := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	e.exec(`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, step, begun, place)
		SELECT $2, automation, version, approval, flow, at_once, start, $3, $5, 'running', $4, true, true FROM automation_runs WHERE id = $1`,
		base, id, at, fmt.Sprintf("s1:1[%d]/x:1", n), 6+7*n-9)
	e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, 1, $2, 'start', 1, '{"start":"by-hand"}'),
		($1, 2, $2, 'step', 1, '{"path":"s0:1","step":"s0"}'), ($1, 3, $2, 'call', 1, '{"path":"s0:1","call":1}'),
		($1, 4, $2, 'answer', 1, '{"path":"s0:1","call":1,"came":"answered"}'), ($1, 5, $2, 'exit', 1, '{"path":"s0:1","exit":"next","next":"s1"}'),
		($1, 6, $2, 'step', 1, format('{"path":"s1:1","step":"s1","of":%s,"do":%s,"atOnce":3,"size":9}', $3::int, $3::int))`, id, at, n)
	// Entry k of item v, after the start, the search and the frame's step, as
	// the runner writes one.
	e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		SELECT $1, 6 + row_number() OVER (ORDER BY v, k), $2::timestamptz + v * interval '1 second', (ARRAY['step', 'exit', 'step', 'call', 'answer', 'exit', 'item'])[k], 1,
			format((ARRAY[
				'{"path":"%s/c:1","step":"c"}',
				'{"path":"%s/c:1","exit":"otherwise","next":"x"}',
				'{"path":"%s/x:1","step":"x"}',
				'{"path":"%s/x:1","call":1,"key":"%s/%s/x:1/1"}',
				'{"path":"%s/x:1","call":1,"came":"answered"}',
				'{"path":"%s/x:1","exit":"next"}',
				'{"path":"%s","state":"done"}'
			])[k], item, $1::text, item)
		FROM (SELECT v, k, 's1:1[' || v || ']' AS item FROM generate_series(1, $3::int) v, generate_series(1, 7) k WHERE v <= $3::int - 3 OR k <= 4) e`, id, at, n)
	return id
}

// What the page of a run over 10,000 items costs, told alone where asked for.
func TestMeasureFramesPages(t *testing.T) {
	if os.Getenv("PORTAL_MEASURE") == "" {
		t.Skip("PORTAL_MEASURE is not set")
	}
	e := newCallEnv(t)
	id := e.manyItems(10_000)
	index, err := os.ReadFile("../../db/migrations/030_automation_levels.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{`DROP INDEX automation_run_log_level`, string(index)} {
		began := time.Now()
		e.exec(x)
		t.Logf("without the index, then with it: %v", time.Since(began).Round(time.Millisecond))
		e.exec(`ANALYZE automation_run_log`)
		for _, q := range []string{"", "?offset=10000", "?offset=19900", "?drawing=marks", "?drawing=marks&item=s1:17", "?step=s1%3A1%5B17%5D%2Fx%3A1"} {
			took := []time.Duration{}
			for range 5 {
				began := time.Now()
				e.must(200, "GET", "/automation-runs/"+id+q, nil)
				took = append(took, time.Since(began))
			}
			slices.Sort(took)
			t.Logf("%-40q %v", q, took[2].Round(time.Millisecond))
		}
	}
	var size string
	if err := e.st.Pool().QueryRow(t.Context(), `SELECT pg_size_pretty(pg_relation_size('automation_run_log')) || ', the index ' || pg_size_pretty(pg_relation_size('automation_run_log_level'))`).Scan(&size); err != nil {
		t.Fatal(err)
	}
	t.Logf("the log has %s", size)
}
