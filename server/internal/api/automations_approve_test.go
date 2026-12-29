package api

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// asked is what publish or approve asks about: the draft with 0.
func (e *autoEnv) asked(name string, version int) jsonMap {
	e.t.Helper()
	target := "/automations/" + name + "/changes"
	if version > 0 {
		target += "?version=" + numeral(float64(version))
	}
	return e.must(200, "GET", target, nil)
}

// yes is the body that answers a question yes: what it showed.
func yes(q jsonMap) jsonMap {
	out := jsonMap{"hash": q["hash"], "declared": q["declared"]}
	if q["version"] == nil {
		out["revision"] = q["revision"]
	} else {
		out["version"] = q["version"]
	}
	return out
}

func (e *autoEnv) publish(name string) jsonMap {
	e.t.Helper()
	return e.must(200, "POST", "/automations/"+name+"/publish", yes(e.asked(name, 0)))
}

func (e *autoEnv) approve(name string, version int) jsonMap {
	e.t.Helper()
	return e.must(200, "POST", "/automations/"+name+"/approve", yes(e.asked(name, version)))
}

// save keeps code as the draft of one of the installation's own.
func (e *autoEnv) save(name, code string) {
	e.t.Helper()
	rev := e.must(200, "GET", "/automations/"+name+"/draft", nil)["revision"]
	e.must(200, "PUT", "/automations/"+name+"/draft", jsonMap{"revision": rev, "code": code})
}

// is holds the row of the list to a state, the version that runs and the newer
// one that waits (0: none).
func (e *autoEnv) is(name, state string, version, newer int) {
	e.t.Helper()
	r := e.row(name)
	num := func(v any) int {
		f, _ := v.(float64)
		return int(f)
	}
	if r == nil || r["state"] != state || num(r["version"]) != version || num(r["newer"]) != newer {
		e.t.Errorf("%s = %v, want %s at version %d with %d waiting", name, r, state, version, newer)
	}
}

func TestAutomationsPublish(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog failed"))
	q := e.asked("own.mine", 0)
	lines := q["changes"].([]any)
	if q["against"] != nil || q["version"] != nil || len(lines) == 0 {
		t.Fatalf("the question: %v", q)
	}
	for _, l := range lines {
		if l.(jsonMap)["kind"] != "new" {
			t.Errorf("a first version's line: %v", l)
		}
	}
	body := yes(q)
	body["note"] = "first"
	doc := e.must(200, "POST", "/automations/own.mine/publish", body)
	if doc["state"] != "on" || doc["version"] != 1.0 || doc["approvedBy"] != "first" || doc["draft"] != false {
		t.Fatalf("published: %v", doc)
	}
	if v := doc["versions"].([]any)[0].(jsonMap); v["note"] != "first" || v["by"] != "first" {
		t.Errorf("the version: %v", v)
	}
	if d := e.must(200, "GET", "/automations/own.mine/draft", nil); d["code"] != nil {
		t.Errorf("the draft stays: %v", d)
	}
	e.refused(409, "no-draft", "POST", "/automations/own.mine/publish", jsonMap{"revision": doc["revision"], "hash": q["hash"], "declared": q["declared"]})
	e.refused(409, "no-draft", "GET", "/automations/own.mine/changes", nil)

	// What was shown is no longer what there is.
	e.save("own.mine", flowOf("mine", "catalog retry all"))
	stale := yes(e.asked("own.mine", 0))
	e.save("own.mine", flowOf("mine two", "catalog retry all"))
	e.refused(409, "changed-meanwhile", "POST", "/automations/own.mine/publish", stale)
	q = e.asked("own.mine", 0)
	wrong := yes(q)
	wrong["hash"] = "0"
	e.refused(409, "changed-meanwhile", "POST", "/automations/own.mine/publish", wrong)
	wrong = yes(q)
	wrong["declared"] = "0"
	e.refused(409, "changed-meanwhile", "POST", "/automations/own.mine/publish", wrong)
	wrong = yes(q)
	wrong["outside"] = true
	e.refused(409, "changed-meanwhile", "POST", "/automations/own.mine/publish", wrong)
	wrong = yes(q)
	wrong["note"] = strings.Repeat("a", 121)
	e.refused(400, "note", "POST", "/automations/own.mine/publish", wrong)
	e.catalog.set(true)
	if v := e.refused(503, "no-answer", "POST", "/automations/own.mine/publish", yes(q)); v["service"] != "catalog" {
		t.Errorf("which service: %v", v)
	}
	e.catalog.set(false)
	e.save("own.mine", flowOf("mine", "catalog gone"))
	e.refused(422, "problems", "POST", "/automations/own.mine/publish", yes(e.asked("own.mine", 0)))
	e.save("own.mine", "flow: 1\n  x\n")
	if f := e.asked("own.mine", 0); f["fault"] == nil {
		t.Errorf("no fault: %v", f)
	}
	rev := e.must(200, "GET", "/automations/own.mine/draft", nil)["revision"]
	e.refused(422, "fault", "POST", "/automations/own.mine/publish", jsonMap{"revision": rev, "hash": "0", "declared": "0"})
	if n := e.versions("own.mine"); n != 1 {
		t.Fatalf("%d versions after refusals", n)
	}

	// The next one says what differs, with old and new.
	e.save("own.mine", flowOf("mine", "catalog retry all"))
	q = e.asked("own.mine", 0)
	b, _ := json.Marshal(q["changes"])
	if q["against"] != 1.0 || !strings.Contains(string(b), `"catalog failed"`) || !strings.Contains(string(b), `"catalog retry all"`) {
		t.Errorf("changes: %s", b)
	}
	if doc := e.publish("own.mine"); doc["version"] != 2.0 || doc["state"] != "on" {
		t.Errorf("the second: %v", doc)
	}
}

// Every path the hash covers that differs is a line of the question: a retry
// and an exit as much as an input or a word.
func TestAutomationsChangesAreWhole(t *testing.T) {
	e := newAutoEnv(t)
	first := "flow: 1\ntitle: t\nstarts:\n  - id: by-hand\n    kind: hand\n    next: a\nsteps:\n  - id: a\n    kind: action\n    command: catalog failed\n"
	e.draft("mine", first)
	e.publish("own.mine")
	second := first + "    retry:\n      times: 2\n    failed: b\n  - id: b\n    kind: end\n    outcome: failed\n"
	e.save("own.mine", second)
	older, _, err := flow.Parse(first)
	if err != nil {
		t.Fatal(err)
	}
	newer, _, err := flow.Parse(second)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(flow.Changes(older, newer))
	got, _ := json.Marshal(e.asked("own.mine", 0)["changes"])
	var a, b []jsonMap
	_ = json.Unmarshal(want, &a)
	_ = json.Unmarshal(got, &b)
	wanted, _ := json.Marshal(a)
	answered, _ := json.Marshal(b)
	if len(a) < 3 || string(wanted) != string(answered) {
		t.Errorf("changes = %s, want %s", answered, wanted)
	}
}

func TestAutomationsTwoPublishAtOnce(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog failed"))
	for round := range 10 {
		e.save("own.mine", flowOf("mine "+numeral(float64(round)), "catalog failed"))
		body := yes(e.asked("own.mine", 0))
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, who := range []map[string]any{adminOne, adminTwo} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = e.do(who, "POST", "/automations/own.mine/publish", body).Code
			}()
		}
		wg.Wait()
		if codes[0]+codes[1] != 200+409 || e.versions("own.mine") != round+1 {
			t.Fatalf("round %d: %v, %d versions", round, codes, e.versions("own.mine"))
		}
	}
}

// A save and a publish from the same revision at once: one of them is taken.
func TestAutomationsSaveWhilePublishing(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog failed"))
	for round := range 20 {
		e.save("own.mine", flowOf("mine "+numeral(float64(round)), "catalog failed"))
		before := e.versions("own.mine")
		body := yes(e.asked("own.mine", 0))
		var wg sync.WaitGroup
		var published, saved int
		wg.Add(2)
		go func() {
			defer wg.Done()
			published = e.do(adminOne, "POST", "/automations/own.mine/publish", body).Code
		}()
		go func() {
			defer wg.Done()
			saved = e.do(adminTwo, "PUT", "/automations/own.mine/draft",
				jsonMap{"revision": body["revision"], "code": flowOf("other", "catalog failed")}).Code
		}()
		wg.Wait()
		if published+saved != 200+409 {
			t.Fatalf("round %d: publish %d, save %d", round, published, saved)
		}
		if got := e.versions("own.mine") - before; (published == 200) != (got == 1) {
			t.Fatalf("round %d: publish %d, %d new versions", round, published, got)
		}
	}
}

// A command declared otherwise than it was approved: the automation waits, the
// question shows what it declared then and now, and the same version is approved
// again with it.
func TestAutomationsChangedDeclaration(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog retry all"))
	e.publish("own.mine")
	e.ship("sweep", flowOf("sweep", "catalog retry all"))
	early := yes(e.asked("zaentrum.sweep", 1))
	other := openChange("title")
	e.catalog.serve(catalogDescriptor(autoCommand("retry all", "mutation", other)))
	// What was shown before the change is approved by nobody.
	e.refused(409, "changed-meanwhile", "POST", "/automations/zaentrum.sweep/approve", early)
	e.approve("zaentrum.sweep", 1)

	e.is("own.mine", "waiting", 1, 0)
	doc := e.must(200, "GET", "/automations/own.mine", nil)
	changed := doc["commandsChanged"].([]any)
	if len(changed) != 1 {
		t.Fatalf("commands changed: %v", changed)
	}
	c := changed[0].(jsonMap)
	was, _ := json.Marshal(c["old"].(jsonMap)["data"])
	is, _ := json.Marshal(c["new"].(jsonMap)["data"])
	if c["command"] != "catalog retry all" || string(was) != "[]" || string(is) != `["title"]` {
		t.Errorf("then and now: %v", c)
	}
	q := e.asked("own.mine", 1)
	lines := q["changes"].([]any)
	if len(lines) != 1 || lines[0].(jsonMap)["kind"] != "command" || lines[0].(jsonMap)["path"] != "catalog retry all" {
		t.Errorf("the question's lines: %v", lines)
	}
	e.approve("own.mine", 1)
	e.is("own.mine", "on", 1, 0)
	e.refused(409, "not-waiting", "POST", "/automations/own.mine/approve", yes(e.asked("own.mine", 1)))

	// A platform's service may change its method, path and document with a
	// release: what was approved goes on.
	moved := autoCommand("retry all", "mutation", other)
	moved["path"], moved["body"] = "/query/next", jsonMap{"query": "mutation { retry_all_of_them }"}
	e.catalog.serve(catalogDescriptor(moved))
	e.is("own.mine", "on", 1, 0)
	e.is("zaentrum.sweep", "on", 1, 0)
}

// What an approval keeps of a command (section When a command changes): each
// row of the table, for a service of the platform and for an addon.
func TestAutomationsKept(t *testing.T) {
	type served struct {
		service, key string
		c            Command
	}
	read := func() Command {
		return Command{Name: "items", Method: "POST", Path: "/query", Body: json.RawMessage(`{"query":"query { a }"}`),
			Auto: &automationDecl{Automation: true, Data: []string{"title"}}}
	}
	world := func(kind string, s served) automationWorld {
		d := Descriptor{Service: s.service, Kind: kind, Commands: []Command{s.c}}
		if kind == "addon" {
			d.ProxyKey = s.key
		}
		return installationOf(&discovered{services: []Descriptor{d}}, nil)
	}
	d, _, err := flow.Parse(flowOf("t", "thing items"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		row             string
		change          func(*served)
		platform, addon bool // held
	}{
		{"nothing", func(*served) {}, false, false},
		{"whether it changes something", func(s *served) { s.c.Body = json.RawMessage(`{"query":"mutation { a }"}`) }, true, true},
		{"the kinds of data", func(s *served) { s.c.Auto.Data = []string{"log", "title"} }, true, true},
		{"whether it lets something go", func(s *served) { s.c.Auto.LetsGo = true }, true, true},
		{"its method", func(s *served) { s.c.Method = "PUT" }, false, true},
		{"its path", func(s *served) { s.c.Path = "/all" }, false, true},
		{"its document", func(s *served) { s.c.Body = json.RawMessage(`{"query":"query { b }"}`) }, false, true},
	} {
		for kind, held := range map[string]bool{"platform": c.platform, "addon": c.addon} {
			before := served{service: "thing", key: "thing", c: read()}
			kept, _ := world(kind, before).declared(d)
			after := served{service: "thing", key: "thing", c: read()}
			c.change(&after)
			now := world(kind, after)
			changed := now.changedCommands(kept, d)
			if (len(changed) == 1) != held {
				t.Errorf("%s of a %s: changed %v, want held %v", c.row, kind, changed, held)
			}
			if _, hash := now.declared(d); (hash != hashOfKept(kept)) != held {
				t.Errorf("%s of a %s: what a yes names moved is not %v", c.row, kind, held)
			}
		}
	}
	// Whose service it is: an addon's by its app's key.
	before := world("addon", served{service: "thing", key: "thing", c: read()})
	kept, _ := before.declared(d)
	if len(world("addon", served{service: "thing", key: "other", c: read()}).changedCommands(kept, d)) != 1 {
		t.Error("another app's addon goes unsaid")
	}
	// And the platform's by its own: an addon that serves its command is another.
	kept, _ = world("platform", served{service: "thing", c: read()}).declared(d)
	if len(world("addon", served{service: "thing", key: "other", c: read()}).changedCommands(kept, d)) != 1 {
		t.Error("another's service goes unsaid")
	}
}

// hashOfKept is what a yes would have named for what was kept.
func hashOfKept(kept string) string {
	var named map[string]keptCommand
	_ = json.Unmarshal([]byte(kept), &named)
	_, hash := declaredJSON(named)
	return hash
}

// Data about a person is approved apart, with a tick of its own. No model step
// runs yet, so the question is held to it on an installation that has one.
func TestAutomationsPersonsData(t *testing.T) {
	d, lines, err := flow.Parse("flow: 1\ntitle: t\nstarts:\n  - id: go\n    kind: hand\n    next: one\nsteps:\n  - id: one\n" +
		"    kind: action\n    command: a read\n    next: two\n  - id: two\n    kind: model\n    question: \"{one.name}\"\n" +
		"    answer:\n      - name: k\n        type: number\n")
	if err != nil {
		t.Fatal(err)
	}
	w := automationWorld{inst: &flow.Installation{Commands: map[string]flow.Command{"a read": {Data: []string{"person"}}}}}
	_, declared := w.declared(d)
	shown := shownAs{Hash: flow.Hash(d), Declared: declared, Outside: new(bool)}
	if _, _, err := w.asShown(d, lines, shown, "", nil); err == nil || err.Error() != "person" {
		t.Errorf("without the tick: %v", err)
	}
	shown.Person = true
	if _, _, err := w.asShown(d, lines, shown, "", nil); err != nil {
		t.Errorf("with it: %v", err)
	}
}

// Which new versions go on without an approval.
func TestAutomationsCarries(t *testing.T) {
	read := func(code string) flow.Definition {
		t.Helper()
		d, _, err := flow.Parse(code)
		if err != nil {
			t.Fatalf("%v: %s", err, code)
		}
		return d
	}
	w := automationWorld{inst: &flow.Installation{Commands: map[string]flow.Command{
		"a read": {Data: []string{"title"}}, "a more": {Data: []string{"file"}},
	}}}
	const (
		head  = "flow: 1\ntitle: t\nfills: true\n"
		start = "starts:\n  - id: go\n    kind: hand\n    next: one\n"
		step  = "steps:\n  - id: one\n    kind: action\n    command: a read\n"
		model = "  - id: ask-it\n    kind: model\n    question: \"{one.x}\"\n    answer:\n      - name: k\n        type: number\n"
	)
	base := head + start + step
	for _, c := range []struct {
		name          string
		was, is       string
		any, platform bool // goes on: for any origin, for the platform's own
	}{
		{"the same", base, base, true, true},
		{"its title and places", base, strings.Replace(base, "title: t", "title: u", 1) + "layout:\n  one: [1, 2]\n", true, true},
		{"a word and a retry", base, base + "    retry:\n      times: 2\n", false, true},
		{"less", base + "  - id: two\n    kind: action\n    command: a more\n", base, false, true},
		{"a command", base, base + "  - id: two\n    kind: action\n    command: a more\n", false, false},
		{"a start", base, head + start + "  - id: nightly\n    kind: schedule\n    cron: 0 3 * * *\n    next: one\n" + step, false, false},
		{"a schedule's time", head + "starts:\n  - id: go\n    kind: schedule\n    cron: 0 3 * * *\n    next: one\n" + step,
			head + "starts:\n  - id: go\n    kind: schedule\n    cron: 0 4 * * *\n    next: one\n" + step, false, false},
		{"a point", base, head + start + "  - id: p\n    kind: point\n    point: example.full\n    next: one\n" + step, false, false},
		{"a fact", base, base + "  - id: two\n    kind: wait\n    fact: catalog.title.added\n", false, false},
		{"an automation", base, base + "  - id: two\n    kind: flow\n    flow: own.other\n", false, false},
		{"a kind of data", base, base + model, false, false},
		{"fills no longer", base, strings.Replace(base, "fills: true\n", "", 1), false, false},
	} {
		was, is := read(c.was), read(c.is)
		for origin, want := range map[string]bool{"own": c.any, "addon": c.any, "platform": c.platform} {
			if got := carries(origin, was, is, w); got != want {
				t.Errorf("%s, %s: goes on %v, want %v", c.name, origin, got, want)
			}
		}
	}
}

// An approved one goes on where its next version does, and waits beside it
// where it doesn't.
func TestAutomationsApprovalGoesOn(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("sweep", flowOf("sweep", "catalog failed"))
	e.is("zaentrum.sweep", "waiting", 1, 0)
	e.approve("zaentrum.sweep", 1)
	e.is("zaentrum.sweep", "on", 1, 0)

	// The platform's own after an update: a retry goes on, with who approved.
	e.ship("sweep", flowOf("sweep", "catalog failed")+"    retry:\n      times: 2\n")
	e.is("zaentrum.sweep", "on", 2, 0)
	if r := e.row("zaentrum.sweep"); r["approvedBy"] != "first" {
		t.Errorf("approved by %v", r["approvedBy"])
	}
	// One that asks for another command waits, and the approved one goes on.
	e.ship("sweep", flowOf("sweep", "catalog retry all"))
	e.is("zaentrum.sweep", "on", 2, 3)
	// The one after it, in order with the approved one, goes on from it.
	e.ship("sweep", flowOf("sweep", "catalog failed")+"    retry:\n      times: 3\n")
	e.is("zaentrum.sweep", "on", 4, 0)
	e.ship("sweep", flowOf("sweep", "catalog retry all"))
	old := yes(e.asked("zaentrum.sweep", 5))
	e.ship("sweep", flowOf("sweeping", "catalog retry all"))
	e.refused(409, "changed-meanwhile", "POST", "/automations/zaentrum.sweep/approve", old)
	e.approve("zaentrum.sweep", 6)
	e.is("zaentrum.sweep", "on", 6, 0)

	// An addon's: the same meaning goes on, another waits.
	sweep := flowOf("sweeping", "example sweep")
	e.install(e.code("sweep", sweep))
	e.row("example.sweep")
	e.approve("example.sweep", 1)
	e.extend(e.code("sweep", "# a remark\n"+sweep+"layout:\n  only: [1, 2]\n"))
	e.row("example.sweep")
	e.is("example.sweep", "on", 2, 0)
	e.extend(e.code("sweep", sweep+"    retry:\n      times: 2\n"))
	e.row("example.sweep")
	e.is("example.sweep", "on", 2, 3)
}

// A command of a service that doesn't answer takes no approval away.
func TestAutomationsSilentServiceKeepsApprovals(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("sweep", flowOf("sweep", "catalog failed"))
	e.approve("zaentrum.sweep", 1)
	e.catalog.set(true)
	e.is("zaentrum.sweep", "on", 1, 0)
	e.ship("sweep", flowOf("sweep", "catalog failed")+"    retry:\n      times: 2\n")
	e.is("zaentrum.sweep", "on", 2, 0)
	e.catalog.set(false)
	e.is("zaentrum.sweep", "on", 2, 0)
}

func TestAutomationsWithdraw(t *testing.T) {
	e := newAutoEnv(t)
	sweep := flowOf("sweeping", "example sweep")
	e.install(e.code("sweep", sweep))
	e.row("example.sweep")
	e.refused(409, "not-approved", "POST", "/automations/example.sweep/withdraw", nil)
	e.approve("example.sweep", 1)
	e.extend(e.code("sweep", sweep+"    retry:\n      times: 2\n"))
	e.row("example.sweep")
	e.approve("example.sweep", 2)
	if doc := e.must(200, "POST", "/automations/example.sweep/withdraw", nil); doc["state"] != "waiting" || doc["approvedBy"] != nil {
		t.Fatalf("withdrawn: %v", doc)
	}
	// Every version of it: only the newest waits for approval now.
	e.refused(409, "changed-meanwhile", "POST", "/automations/example.sweep/approve", yes(e.asked("example.sweep", 1)))
	e.approve("example.sweep", 2)

	// Its addon removed: the approval goes with it, and doesn't come back.
	if _, err := e.st.RemoveAddon(context.Background(), "example", ""); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	e.is("example.sweep", "removed", 2, 0)
	for _, route := range []string{"approve", "pause", "resume"} {
		var body any
		if route == "approve" {
			body = jsonMap{"version": 2, "hash": "", "declared": ""}
		}
		e.refused(409, "removed", "POST", "/automations/example.sweep/"+route, body)
	}
	e.refused(409, "removed", "PATCH", "/automations/example.sweep/settings", jsonMap{"parameters": jsonMap{}})
	e.refused(409, "removed", "POST", "/automations/example.sweep/copy", jsonMap{"title": "c", "key": "c"})
	e.install(e.code("sweep", sweep+"    retry:\n      times: 2\n"))
	e.row("example.sweep")
	e.is("example.sweep", "waiting", 2, 0)
}

func TestAutomationsPause(t *testing.T) {
	e := newAutoEnv(t)
	// The switch changes nothing here but the answer.
	e.api.cfg.AutomationsEnabled = true
	if out := e.must(200, "GET", "/automations", nil); out["enabled"] != true {
		t.Errorf("enabled: %v", out)
	}
	e.draft("mine", flowOf("mine", "catalog failed"))
	if doc := e.must(200, "POST", "/automations/own.mine/pause", nil); doc["state"] != "draft" || len(doc["pausedBy"].([]any)) != 0 {
		t.Fatalf("a draft paused: %v", doc)
	}
	e.publish("own.mine")
	doc := e.must(200, "POST", "/automations/own.mine/pause", nil)
	e.as(adminTwo, 200, "POST", "/automations/own.mine/pause", nil)
	by := doc["pausedBy"].([]any)
	if doc["state"] != "paused" || len(by) != 1 || by[0].(jsonMap)["by"] != "admin" || by[0].(jsonMap)["name"] != "first" {
		t.Fatalf("paused: %v", doc)
	}
	// An admin's resume lifts all.
	e.pause(store.AutomationPause{Name: "own.mine", Kind: "automation", ByName: "zaentrum.floor", At: e.clock()})
	e.pause(store.AutomationPause{Name: "own.mine", Kind: "restore", At: e.clock()})
	if n := e.must(200, "GET", "/automations", nil)["pausedByRestore"]; n != 1.0 {
		t.Errorf("paused by a restore: %v", n)
	}
	if doc := e.must(200, "POST", "/automations/own.mine/resume", nil); doc["state"] != "on" || len(doc["pausedBy"].([]any)) != 0 {
		t.Errorf("resumed: %v", doc)
	}

	// The free-space floor takes no automation's pause; a restore's and an
	// admin's hold it.
	const floor = "zaentrum.free-space-floor"
	e.ship("free-space-floor", flowOf("floor", "catalog failed"))
	e.approve(floor, 1)
	e.pause(store.AutomationPause{Name: floor, Kind: "automation", ByName: "own.mine", At: e.clock()})
	e.is(floor, "on", 1, 0)
	e.pause(store.AutomationPause{Name: floor, Kind: "restore", At: e.clock()})
	e.is(floor, "paused", 1, 0)
	e.must(200, "POST", "/automations/"+floor+"/pause", nil)
	if got := e.pausers(floor); got != "admin first, restore " {
		t.Errorf("the floor: %q", got)
	}
}

// pause sets a pause as the runner, the floor or a restore will.
func (e *autoEnv) pause(p store.AutomationPause) {
	e.t.Helper()
	if err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error { return tx.Pause(p) }); err != nil {
		e.t.Fatal(err)
	}
}

const parameterized = `flow: 1
title: set
parameters:
  - name: batch
    label: batch
    type: int
    default: 20
    least: 1
    most: 200
  - name: full
    label: full
    type: percent
    default: 90
  - name: longest
    label: longest
    type: duration
    default: 12h
    most: 2d
  - name: at
    label: at
    type: time
    default: "03:00"
  - name: all
    label: all
    type: bool
    default: false
  - name: which
    label: which
    type: choice
    values: [a, b]
    default: a
  - name: word
    label: word
    type: text
    default: x
starts:
  - id: by-hand
    kind: hand
    next: only
steps:
  - id: only
    kind: action
    command: catalog failed
`

// values are the parameters of a page by their names, as one text.
func values(doc jsonMap) string {
	out := jsonMap{}
	for _, p := range doc["parameters"].([]any) {
		out[p.(jsonMap)["name"].(string)] = p.(jsonMap)["value"]
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func TestAutomationsParameters(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("set", parameterized)
	const settings = "/automations/zaentrum.set/settings"
	defaults := values(e.must(200, "GET", "/automations/zaentrum.set", nil))
	for name, bad := range map[string][]any{
		"batch": {0, 201, 1.5, "20"}, "full": {-1, 101}, "longest": {"3d", "soon", 1}, "at": {"24:00", 3},
		"all": {"true"}, "which": {"c", 1}, "word": {strings.Repeat("a", 201), "a\nb", "a\x00", 1},
	} {
		for _, v := range bad {
			if got := e.refused(400, "value", "PATCH", settings, jsonMap{"parameters": jsonMap{name: v}}); got["parameter"] != name {
				t.Errorf("%s = %v: %v", name, v, got)
			}
		}
	}
	e.refused(400, "no-parameter", "PATCH", settings, jsonMap{"parameters": jsonMap{"batch": 2, "none": 1}})
	e.refused(400, "body", "PATCH", settings, jsonMap{"values": jsonMap{}})
	if got := values(e.must(200, "GET", "/automations/zaentrum.set", nil)); got != defaults {
		t.Fatalf("a refused save kept something: %s", got)
	}
	doc := e.must(200, "PATCH", settings, jsonMap{"parameters": jsonMap{"batch": 200, "full": 0, "longest": "2d", "at": "23:59",
		"all": true, "which": "b", "word": strings.Repeat("a", 200)}})
	set := `{"all":true,"at":"23:59","batch":200,"full":0,"longest":"2d","which":"b","word":"` + strings.Repeat("a", 200) + `"}`
	if got := values(doc); got != set {
		t.Fatalf("set: %s", got)
	}
	doc = e.must(200, "PATCH", settings, jsonMap{"parameters": jsonMap{"word": nil, "all": nil}})
	if got := values(doc); !strings.Contains(got, `"word":"x"`) || !strings.Contains(got, `"all":false`) || !strings.Contains(got, `"batch":200`) {
		t.Errorf("back to defaults: %s", got)
	}

	// A new version keeps what has the same type and range, once approved.
	e.approve("zaentrum.set", 1)
	next := strings.Replace(parameterized, "most: 200", "most: 100", 1)
	next = strings.Replace(next, "values: [a, b]", "values: [a, b, c]", 1)
	next = strings.Replace(next, "    default: \"03:00\"", "    default: \"04:00\"", 1)
	e.ship("set", next)
	e.is("zaentrum.set", "on", 2, 0)
	doc = e.must(200, "GET", "/automations/zaentrum.set", nil)
	got := values(doc)
	back, _ := json.Marshal(doc["backToDefault"])
	if !strings.Contains(got, `"batch":20,`) || !strings.Contains(got, `"which":"a"`) || !strings.Contains(got, `"at":"23:59"`) ||
		!strings.Contains(got, `"full":0`) || string(back) != `["batch","which"]` {
		t.Errorf("after the next version: %s, back %s", got, back)
	}
	doc = e.must(200, "PATCH", settings, jsonMap{"parameters": jsonMap{}})
	if back, _ := json.Marshal(doc["backToDefault"]); string(back) != "[]" {
		t.Errorf("after a save: %s", back)
	}
}

func TestAutomationsCopy(t *testing.T) {
	e := newAutoEnv(t)
	original := strings.Replace(parameterized, "title: set\n", "title: set\ntitles:\n  de: gesetzt\n", 1)
	e.ship("set", original)
	e.approve("zaentrum.set", 1)
	e.must(200, "PATCH", "/automations/zaentrum.set/settings", jsonMap{"parameters": jsonMap{"batch": 7}})
	doc := e.must(201, "POST", "/automations/zaentrum.set/copy", jsonMap{"title": "mine", "key": "set"})
	from, _ := doc["copiedFrom"].(jsonMap)
	if doc["name"] != "own.set" || doc["title"] != "mine" || doc["titles"] != nil || doc["state"] != "draft" ||
		from["name"] != "zaentrum.set" || from["version"] != 1.0 || from["title"] != "set" || from["originalNow"] != nil ||
		!strings.Contains(values(doc), `"batch":7`) {
		t.Fatalf("the copy: %v", doc)
	}
	e.refused(409, "name-taken", "POST", "/automations/zaentrum.set/copy", jsonMap{"title": "mine", "key": "set"})
	e.refused(400, "name", "POST", "/automations/zaentrum.set/copy", jsonMap{"title": "mine", "key": "No"})
	e.refused(404, "no-automation", "POST", "/automations/own.none/copy", jsonMap{"title": "mine", "key": "x"})
	// Published, it starts paused, and the original goes on.
	doc = e.publish("own.set")
	if doc["state"] != "paused" || doc["pausedBy"].([]any)[0].(jsonMap)["by"] != "admin" || !strings.Contains(values(doc), `"batch":7`) {
		t.Errorf("published: %v", doc)
	}
	e.is("zaentrum.set", "on", 1, 0)
	// No update changes a copy; its page says the original has a new version.
	e.ship("set", strings.Replace(original, "command: catalog failed", "command: catalog failed\n    retry:\n      times: 2", 1))
	doc = e.must(200, "GET", "/automations/own.set", nil)
	if from := doc["copiedFrom"].(jsonMap); from["originalNow"] != 2.0 || doc["versionsTotal"] != 1.0 {
		t.Errorf("after an update: %v", doc)
	}
}

// copied makes an original of the platform, approved, and its copy, published
// and so paused.
func (e *autoEnv) copied(key string) (original, copy string) {
	e.t.Helper()
	original, copy = "zaentrum."+key, "own."+key
	// A copy is made to be resumed, which needs the switch on.
	e.on, e.api.cfg.AutomationsEnabled = true, true
	e.ship(key, flowOf(key, "catalog failed"))
	e.approve(original, 1)
	e.must(201, "POST", "/automations/"+original+"/copy", jsonMap{"title": key + " copy", "key": key})
	e.publish(copy)
	return original, copy
}

// approved gives one of the installation's own a version that is approved, past
// what publish would refuse today.
func (e *autoEnv) approved(name, code string) {
	e.t.Helper()
	err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		n, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: code, Hash: "h", CreatedAt: e.clock()})
		if err != nil {
			return err
		}
		return tx.Approve(store.AutomationApproval{Name: name, Number: n, Declared: "{}", DeclaredHash: "h", By: "first", At: e.clock()})
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// pausers are who paused it, as one text.
func (e *autoEnv) pausers(name string) string {
	e.t.Helper()
	out := []string{}
	for _, p := range e.must(200, "GET", "/automations/"+name, nil)["pausedBy"].([]any) {
		m := p.(jsonMap)
		out = append(out, m["by"].(string)+" "+m["name"].(string))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func TestAutomationsCopyFirstResume(t *testing.T) {
	e := newAutoEnv(t)

	// The original is on: asked, and with the tick it is paused in one step.
	original, copy := e.copied("a")
	v := e.refused(409, "copy-asks", "POST", "/automations/"+copy+"/resume", nil)
	if v["original"].(jsonMap)["name"] != original || v["original"].(jsonMap)["title"] != "a" || v["copy"].(jsonMap)["title"] != "a copy" ||
		len(v["paused"].([]any)) != 0 || len(v["points"].([]any)) != 0 {
		t.Errorf("the question: %v", v)
	}
	e.is(copy, "paused", 1, 0)
	e.is(original, "on", 1, 0)
	e.must(200, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": true})
	e.is(copy, "on", 1, 0)
	if got := e.pausers(original); got != "admin first" {
		t.Errorf("the original: %q", got)
	}
	// Answered once: who answers after is told so, and it isn't asked again.
	e.refused(409, "changed-meanwhile", "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": false})
	e.must(200, "POST", "/automations/"+original+"/resume", nil)
	e.must(200, "POST", "/automations/"+copy+"/pause", nil)
	e.must(200, "POST", "/automations/"+copy+"/resume", nil)
	e.is(copy, "on", 1, 0)
	e.is(original, "on", 1, 0)

	// Without the tick both are on.
	original, copy = e.copied("b")
	e.must(200, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": false})
	e.is(copy, "on", 1, 0)
	e.is(original, "on", 1, 0)

	// Not asked: an admin paused the original already.
	original, copy = e.copied("c")
	e.must(200, "POST", "/automations/"+original+"/pause", nil)
	e.must(200, "POST", "/automations/"+copy+"/resume", nil)
	e.is(copy, "on", 1, 0)

	// Not asked: it waits for approval.
	original, copy = e.copied("d")
	e.must(200, "POST", "/automations/"+original+"/withdraw", nil)
	e.must(200, "POST", "/automations/"+copy+"/resume", nil)
	e.is(copy, "on", 1, 0)
	if got := e.pausers(original); got != "" {
		t.Errorf("the waiting original: %q", got)
	}

	// Not asked: it is removed.
	original, copy = e.copied("f")
	e.ship("f", "")
	e.must(200, "POST", "/automations/"+copy+"/resume", nil)
	e.is(copy, "on", 1, 0)

	// Not asked: its original is gone, though another has its name since.
	e.draft("first", flowOf("first", "catalog failed"))
	e.publish("own.first")
	e.must(201, "POST", "/automations/own.first/copy", jsonMap{"title": "second", "key": "second"})
	e.publish("own.second")
	if rec := e.do(adminOne, "DELETE", "/automations/own.first", nil); rec.Code != 204 {
		t.Fatalf("removed: %d %s", rec.Code, rec.Body)
	}
	e.later(time.Minute)
	e.draft("first", flowOf("another", "catalog failed"))
	e.publish("own.first")
	if from := e.must(200, "GET", "/automations/own.second", nil)["copiedFrom"].(jsonMap); from["title"] != "" || from["originalNow"] != nil {
		t.Errorf("another under its name: %v", from)
	}
	e.must(200, "POST", "/automations/own.second/resume", nil)
	e.is("own.second", "on", 1, 0)

	// Paused by another automation and by a restore it is asked, and with the
	// tick the original has an admin's pause too.
	original, copy = e.copied("g")
	e.pause(store.AutomationPause{Name: original, Kind: "automation", ByName: "zaentrum.floor", At: e.clock()})
	e.pause(store.AutomationPause{Name: original, Kind: "restore", At: e.clock()})
	e.refused(409, "copy-asks", "POST", "/automations/"+copy+"/resume", nil)
	e.must(200, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": true})
	if got := e.pausers(original); got != "admin first, automation zaentrum.floor, restore " {
		t.Errorf("the original: %q", got)
	}

	// A copy that waits wouldn't go on: nothing is paused for it.
	original, copy = e.copied("h")
	e.must(200, "POST", "/automations/"+copy+"/withdraw", nil)
	e.refused(409, "not-approved", "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": true})
	if got := e.pausers(original); got != "" {
		t.Errorf("the original of a copy that waits: %q", got)
	}
}

// What the original had paused goes over to a copy that pauses and resumes too,
// and is listed otherwise.
func TestAutomationsCopyPauses(t *testing.T) {
	e := newAutoEnv(t)
	both := flowOf("lifts", "portal automations pause") + "    next: back\n  - id: back\n    kind: action\n    command: portal automations resume\n"
	for key, code := range map[string]string{"goes": both, "stays": flowOf("pauses", "portal automations pause")} {
		original, copy := e.copied(key)
		e.approved(copy, code)
		other := "own." + key + "-other"
		e.draft(key+"-other", flowOf("other", "catalog failed"))
		e.publish(other)
		e.pause(store.AutomationPause{Name: other, Kind: "automation", ByName: original, At: e.clock()})
		v := e.refused(409, "copy-asks", "POST", "/automations/"+copy+"/resume", nil)
		paused := v["paused"].([]any)
		if len(paused) != 1 || paused[0].(jsonMap)["name"] != other {
			t.Errorf("paused by the original: %v", paused)
		}
		e.must(200, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": true})
		want := map[string]string{"goes": "automation " + copy, "stays": "automation " + original}[key]
		if got := e.pausers(other); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
}

// Two admins resume a copy at the same moment: one answer is taken.
func TestAutomationsTwoResumeACopyAtOnce(t *testing.T) {
	e := newAutoEnv(t)
	for round := range 8 {
		key := "r" + numeral(float64(round))
		original, copy := e.copied(key)
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, who := range []map[string]any{adminOne, adminTwo} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = e.do(who, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": i == 0}).Code
			}()
		}
		wg.Wait()
		if codes[0]+codes[1] != 200+409 {
			t.Fatalf("round %d: %v", round, codes)
		}
		// With the tick's answer the original is paused, without it not.
		if got := e.pausers(original); (codes[0] == 200) != (got == "admin first") || e.pausers(copy) != "" {
			t.Fatalf("round %d: %v, the original %q", round, codes, got)
		}
	}
}
