package api

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// addVersion gives an automation a next version with no approval, past what a
// route would take.
func (e *autoEnv) addVersion(name, code string) {
	e.t.Helper()
	err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		_, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: code, Hash: "h", CreatedAt: e.clock()})
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// back are the parameters a page lists as gone back to their defaults.
func back(doc jsonMap) string {
	b, _ := json.Marshal(doc["backToDefault"])
	return string(b)
}

// A published version drops the values it doesn't keep: they don't come back
// with a later one that would.
func TestAutomationsPublishPrunes(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("set", parameterized)
	e.publish("own.set")
	e.must(200, "PATCH", "/automations/own.set/settings", jsonMap{"parameters": jsonMap{"batch": 7, "which": "b"}})
	e.save("own.set", strings.Replace(parameterized, "most: 200", "most: 100", 1))
	doc := e.publish("own.set")
	if got := values(doc); !strings.Contains(got, `"batch":20,`) || !strings.Contains(got, `"which":"b"`) || back(doc) != `["batch"]` {
		t.Errorf("after the next version: %s, back %s", got, back(doc))
	}
	e.save("own.set", parameterized)
	if got := values(e.publish("own.set")); !strings.Contains(got, `"batch":20,`) {
		t.Errorf("a dropped value came back: %s", got)
	}
}

// So does an approved one, and not before it is.
func TestAutomationsApprovePrunes(t *testing.T) {
	e := newAutoEnv(t)
	code := strings.Replace(parameterized, "command: catalog failed", "command: example sweep", 1)
	e.install(e.code("sweep", code))
	e.row("example.sweep")
	e.approve("example.sweep", 1)
	e.must(200, "PATCH", "/automations/example.sweep/settings", jsonMap{"parameters": jsonMap{"batch": 7}})
	e.extend(e.code("sweep", strings.Replace(code, "most: 200", "most: 100", 1)))
	e.row("example.sweep")
	e.is("example.sweep", "on", 1, 2)
	doc := e.must(200, "GET", "/automations/example.sweep", nil)
	if got := values(doc); !strings.Contains(got, `"batch":7,`) || back(doc) != `[]` {
		t.Errorf("while it waits: %s, back %s", got, back(doc))
	}
	doc = e.approve("example.sweep", 2)
	if got := values(doc); !strings.Contains(got, `"batch":20,`) || back(doc) != `["batch"]` {
		t.Errorf("approved: %s, back %s", got, back(doc))
	}
}

// An approval that goes on keeps what each command declared when it was given,
// not what it declares by then: an update approves no change of a command.
func TestAutomationsCarriedApprovalKeepsWhatWasDeclared(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("sweep", flowOf("sweep", "catalog failed"))
	e.approve("zaentrum.sweep", 1)
	e.catalog.serve(catalogDescriptor(autoCommand("failed", "query", openRead("title", "log", "file"))))
	e.is("zaentrum.sweep", "waiting", 1, 0)
	e.ship("sweep", flowOf("sweep", "catalog failed")+"    retry:\n      times: 2\n")
	e.is("zaentrum.sweep", "waiting", 2, 0)
	doc := e.must(200, "GET", "/automations/zaentrum.sweep", nil)
	if changed := doc["commandsChanged"].([]any); doc["approvedBy"] != "first" || len(changed) != 1 {
		t.Errorf("carried: %v", doc)
	}
	e.approve("zaentrum.sweep", 2)
	e.is("zaentrum.sweep", "on", 2, 0)
}

// What a question to a model holds can't be told where a service it follows
// didn't answer: the platform's own waits then.
func TestAutomationsModelBesideSilentService(t *testing.T) {
	read := func(code string) flow.Definition {
		t.Helper()
		d, _, err := flow.Parse(code)
		if err != nil {
			t.Fatalf("%v: %s", err, code)
		}
		return d
	}
	const (
		head  = "flow: 1\ntitle: t\nstarts:\n  - id: go\n    kind: hand\n    next: one\nsteps:\n  - id: one\n    kind: action\n    command: a read\n"
		model = "  - id: ask-it\n    kind: model\n    question: \"{one.x}\"\n    answer:\n      - name: k\n        type: number\n"
	)
	was, is := read(head+model), read(head+"    retry:\n      times: 2\n"+model)
	w := automationWorld{inst: &flow.Installation{Commands: map[string]flow.Command{"a read": {}}}}
	if !carries("platform", was, is, w) {
		t.Error("with every service answering it goes on")
	}
	w.unanswered = map[string]bool{"a": true}
	if carries("platform", was, is, w) {
		t.Error("beside a silent service it goes on")
	}
}

// Where the flow asks a model, a yes says whether anything leaves the
// installation; no model step runs yet, so the question is held to it on an
// installation that has one.
func TestAutomationsOutsideIsNamed(t *testing.T) {
	d, lines, err := flow.Parse("flow: 1\ntitle: t\nstarts:\n  - id: go\n    kind: hand\n    next: one\nsteps:\n  - id: one\n" +
		"    kind: action\n    command: a read\n    next: two\n  - id: two\n    kind: model\n    question: \"{one.name}\"\n" +
		"    answer:\n      - name: k\n        type: number\n")
	if err != nil {
		t.Fatal(err)
	}
	w := automationWorld{inst: &flow.Installation{Commands: map[string]flow.Command{"a read": {}}}}
	_, declared := w.declared(d)
	yes, no := true, false
	for _, c := range []struct {
		outside *bool
		want    string
	}{{nil, "changed-meanwhile"}, {&yes, "changed-meanwhile"}, {&no, ""}} {
		_, _, err := w.asShown(d, lines, shownAs{Hash: flow.Hash(d), Declared: declared, Outside: c.outside}, "", nil)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("outside %v: %q, want %q", c.outside, got, c.want)
		}
	}
}

// What an approval kept of its commands can't be read: every command counts as
// changed, so it waits, no update carries it, and it can be approved again.
func TestAutomationsUnreadableDeclarations(t *testing.T) {
	e := newAutoEnv(t)
	spoil := func() {
		t.Helper()
		if _, err := e.st.Pool().Exec(context.Background(), `UPDATE automation_approvals SET declared = '[]'`); err != nil {
			t.Fatal(err)
		}
	}
	e.ship("sweep", flowOf("sweep", "catalog failed"))
	e.approve("zaentrum.sweep", 1)
	spoil()
	e.is("zaentrum.sweep", "waiting", 1, 0)
	doc := e.must(200, "GET", "/automations/zaentrum.sweep", nil)
	if changed := doc["commandsChanged"].([]any); len(changed) != 1 || changed[0].(jsonMap)["command"] != "catalog failed" {
		t.Errorf("its page: %v", doc["commandsChanged"])
	}
	lines := e.asked("zaentrum.sweep", 1)["changes"].([]any)
	if len(lines) != 1 || lines[0].(jsonMap)["kind"] != "command" || lines[0].(jsonMap)["path"] != "catalog failed" {
		t.Errorf("the question's lines: %v", lines)
	}
	e.approve("zaentrum.sweep", 1)
	e.is("zaentrum.sweep", "on", 1, 0)

	spoil()
	e.ship("sweep", flowOf("sweep", "catalog failed")+"    retry:\n      times: 2\n")
	e.is("zaentrum.sweep", "waiting", 1, 2)
}

// A version that can't be read is refused where it would be needed, and takes
// nothing with it.
func TestAutomationsUnreadableVersionIsRefused(t *testing.T) {
	e := newAutoEnv(t)
	const settings, broken = "/automations/own.set/settings", "flow: 1\n  x: y\n"
	e.draft("set", parameterized)
	e.publish("own.set")
	e.must(200, "PATCH", settings, jsonMap{"parameters": jsonMap{"batch": 7}})
	e.addVersion("own.set", broken)
	e.refused(422, "fault", "POST", "/automations/own.set/approve", jsonMap{"version": 2, "hash": "", "declared": ""})

	e.approved("own.set", broken)
	e.refused(422, "fault", "PATCH", settings, jsonMap{"parameters": jsonMap{}})
	var kept string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT parameters FROM automations WHERE name = 'own.set'`).Scan(&kept); err != nil ||
		!strings.Contains(kept, `"batch"`) {
		t.Errorf("the values: %q %v", kept, err)
	}
	e.refused(422, "fault", "POST", "/automations/own.set/copy", jsonMap{"title": "c", "key": "c"})
	e.refused(409, "not-waiting", "POST", "/automations/own.set/approve", jsonMap{"version": 3, "hash": "", "declared": ""})

	// The next one is held against nothing.
	e.addVersion("own.set", flowOf("set", "catalog failed"))
	if q := e.asked("own.set", 4); q["against"] != 3.0 {
		t.Errorf("the question: %v", q)
	}
	e.approve("own.set", 4)
	e.is("own.set", "on", 4, 0)
}

var pausesAndResumes = flowOf("lifts", "portal automations pause") + "    next: back\n  - id: back\n    kind: action\n    command: portal automations resume\n"

// heldBy makes one of the installation's own, published, that by has paused.
func (e *autoEnv) heldBy(key, by string) string {
	e.t.Helper()
	name := "own." + key
	e.draft(key, flowOf(key, "catalog failed"))
	e.publish(name)
	e.pause(store.AutomationPause{Name: name, Kind: "automation", ByName: by, At: e.clock()})
	return name
}

// An original that only waits, for a command declared otherwise, is asked about:
// it has its approval, and would go on beside the copy.
func TestAutomationsCopyAsksOfAWaitingOriginal(t *testing.T) {
	e := newAutoEnv(t)
	original, copy := e.copied("a")
	e.approved(copy, flowOf("other", "catalog retry all"))
	e.catalog.serve(catalogDescriptor(autoCommand("failed", "query", openRead("file")), autoCommand("retry all", "mutation", openChange())))
	e.is(original, "waiting", 1, 0)
	e.refused(409, "copy-asks", "POST", "/automations/"+copy+"/resume", nil)
	e.must(200, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": true})
	if got := e.pausers(original); got != "admin first" {
		t.Errorf("the original: %q", got)
	}
}

// What the original paused goes over to the copy wherever the original is off
// after the resume, and is listed where the copy can't lift it; where the
// original goes on, it stays the original's.
func TestAutomationsCopyTakesWhatAnOffOriginalPaused(t *testing.T) {
	for _, c := range []struct {
		how string
		off func(e *autoEnv, original string)
	}{
		{"paused", func(e *autoEnv, original string) { e.must(200, "POST", "/automations/"+original+"/pause", nil) }},
		{"withdrawn", func(e *autoEnv, original string) { e.must(200, "POST", "/automations/"+original+"/withdraw", nil) }},
		{"removed", func(e *autoEnv, _ string) { e.ship("a", "") }},
	} {
		// A copy that pauses and resumes can lift them, another can't.
		for _, lifts := range []bool{true, false} {
			e := newAutoEnv(t)
			original, copy := e.copied("a")
			if lifts {
				e.approved(copy, pausesAndResumes)
			}
			other := e.heldBy("other", original)
			c.off(e, original)
			doc := e.must(200, "POST", "/automations/"+copy+"/resume", nil)
			listed, _ := doc["pausedByOriginal"].([]any)
			switch got := e.pausers(other); {
			case lifts && (got != "automation "+copy || len(listed) != 0):
				t.Errorf("%s: %q, listed %v", c.how, got, listed)
			case !lifts && (got != "automation "+original || len(listed) != 1 || listed[0].(jsonMap)["name"] != other):
				t.Errorf("%s, can't lift: %q, listed %v", c.how, got, listed)
			}
		}
	}

	// An original that goes on keeps them.
	e := newAutoEnv(t)
	original, copy := e.copied("a")
	e.approved(copy, pausesAndResumes)
	other := e.heldBy("other", original)
	doc := e.must(200, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": false})
	if got := e.pausers(other); got != "automation "+original || doc["pausedByOriginal"] != nil {
		t.Errorf("an original that goes on: %q, %v", got, doc["pausedByOriginal"])
	}
}

// Under the name of a deleted original another may be made: what that one paused
// stays its own.
func TestAutomationsCopyLeavesANamesakesPauses(t *testing.T) {
	for _, lifts := range []bool{true, false} {
		e := newAutoEnv(t)
		e.on, e.api.cfg.AutomationsEnabled = true, true
		e.draft("first", flowOf("first", "catalog failed"))
		e.publish("own.first")
		e.must(201, "POST", "/automations/own.first/copy", jsonMap{"title": "second", "key": "second"})
		e.publish("own.second")
		if lifts {
			e.approved("own.second", pausesAndResumes)
		}
		old := e.heldBy("old", "own.first")
		if rec := e.do(adminOne, "DELETE", "/automations/own.first", nil); rec.Code != 204 {
			t.Fatalf("removed: %d %s", rec.Code, rec.Body)
		}
		e.later(time.Minute)
		e.draft("first", flowOf("another", "catalog failed"))
		e.publish("own.first")
		e.later(time.Minute)
		newer := e.heldBy("newer", "own.first")

		doc := e.must(200, "POST", "/automations/own.second/resume", nil)
		listed, _ := doc["pausedByOriginal"].([]any)
		want := "automation own.first"
		if lifts {
			want = "automation own.second"
		}
		if got := e.pausers(old); got != want {
			t.Errorf("lifts %v, the old one's: %q", lifts, got)
		}
		if got := e.pausers(newer); got != "automation own.first" {
			t.Errorf("lifts %v, the namesake's: %q", lifts, got)
		}
		if !lifts && (len(listed) != 1 || listed[0].(jsonMap)["name"] != old) {
			t.Errorf("listed: %v", listed)
		}
	}
}

// Two copies of one original that had paused both are resumed at the same
// moment: neither waits for the other.
func TestAutomationsTwoCopiesOfOneOriginal(t *testing.T) {
	e := newAutoEnv(t)
	original, first := e.copied("two")
	e.must(201, "POST", "/automations/"+original+"/copy", jsonMap{"title": "other", "key": "other"})
	second := "own.other"
	e.publish(second)
	for _, name := range []string{first, second} {
		e.approved(name, pausesAndResumes)
		e.pause(store.AutomationPause{Name: name, Kind: "automation", ByName: original, At: e.clock()})
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, autoDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	// The original is held until both are under way, each with what it locks
	// first.
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM automations WHERE name = $1 FOR UPDATE`, original); err != nil {
		t.Fatal(err)
	}
	e.asleep = true
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, name := range []string{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.do(adminOne, "POST", "/automations/"+name+"/resume", jsonMap{"pauseOriginal": true}).Code
		}()
	}
	await(t, "both wait", func() bool {
		var n int
		err := e.st.Pool().QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
		return err == nil && n == 2
	})
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if codes[0] != 200 || codes[1] != 200 {
		t.Errorf("answered %v", codes)
	}
}
