package api

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The answers the pages are built from: testdata/automations, one file for each
// route and each state a route gives, each a real answer with fixed times and
// ids. A test run compares them; with PORTAL_TEST_WRITE_PAGES set it writes
// them.

const autoPages = "testdata/automations"

// pages takes answers and holds each to its file.
type pages struct {
	e     *autoEnv
	taken []string
	// normal, where it is set, makes of a file what is the same each time.
	normal func([]byte) []byte
	// answered, where it is set, is given each answer as it was taken, with the
	// request.
	answered func(of string, out jsonMap)
}

func (p *pages) take(file string, status int, method, target string, body any) jsonMap {
	t := p.e.t
	t.Helper()
	rec := p.e.do(adminOne, method, target, body)
	if rec.Code != status {
		t.Fatalf("%s: %s %s = %d %s, want %d", file, method, target, rec.Code, rec.Body, status)
	}
	out := jsonMap{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v: %s", file, err, rec.Body)
	}
	if p.answered != nil {
		p.answered(method+" "+target, out)
	}
	page := struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Sent   any             `json:"sent,omitempty"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}{method, "/api/portal" + target, body, status, rec.Body.Bytes()}
	var got bytes.Buffer
	enc := json.NewEncoder(&got)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(page); err != nil {
		t.Fatal(err)
	}
	// A body too large to keep in a file is left out of it.
	if b, _ := json.Marshal(body); len(b) > 4096 {
		page.Sent = nil
	}
	got.Reset()
	if err := enc.Encode(page); err != nil {
		t.Fatal(err)
	}
	if p.normal != nil {
		made := p.normal(got.Bytes())
		got.Reset()
		got.Write(made)
	}
	p.taken = append(p.taken, file+".json")
	path := filepath.Join(autoPages, file+".json")
	if os.Getenv("PORTAL_TEST_WRITE_PAGES") != "" {
		if err := os.MkdirAll(autoPages, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if want, err := os.ReadFile(path); err != nil || !bytes.Equal(want, got.Bytes()) {
		t.Errorf("%s is not what is answered (%v):\n%s", path, err, got.Bytes())
	}
	return out
}

// approvalPages are the answers of approving, publishing, pausing, copying and
// the parameters.
func approvalPages(p *pages) {
	e := p.e
	t := e.t
	t.Helper()
	e.ship("set", parameterized)
	const platform, own = "/automations/zaentrum.set", "/automations/own.mine"

	// A loaded one that waits.
	q := p.take("changes-loaded", 200, "GET", platform+"/changes?version=1", nil)
	e.later(time.Minute)
	p.take("approved", 200, "POST", platform+"/approve", yes(q))
	p.take("approve-not-waiting", 409, "POST", platform+"/approve", yes(q))
	p.take("parameters-saved", 200, "PATCH", platform+"/settings", jsonMap{"parameters": jsonMap{"batch": 50, "word": "night"}})
	p.take("parameters-refused", 400, "PATCH", platform+"/settings", jsonMap{"parameters": jsonMap{"batch": 500}})
	p.take("parameters-unknown", 400, "PATCH", platform+"/settings", jsonMap{"parameters": jsonMap{"none": 1}})

	// Publishing.
	e.later(time.Minute)
	made := e.draft("mine", flowOf("mine", "catalog retry all"))
	q = p.take("changes-first", 200, "GET", own+"/changes", nil)
	body := yes(q)
	body["note"] = "first"
	p.take("publish-changed-meanwhile", 409, "POST", own+"/publish", jsonMap{"revision": made, "hash": q["hash"], "declared": "0"})
	published := p.take("published", 200, "POST", own+"/publish", body)
	p.take("publish-no-draft", 409, "POST", own+"/publish", jsonMap{"revision": published["revision"], "hash": q["hash"], "declared": q["declared"]})
	e.save("own.mine", flowOf("mine", "catalog failed"))
	p.take("changes-next", 200, "GET", own+"/changes", nil)
	e.catalog.set(true)
	p.take("publish-no-answer", 503, "POST", own+"/publish", yes(p.e.asked("own.mine", 0)))
	e.catalog.set(false)
	e.save("own.mine", flowOf("mine", "catalog gone"))
	p.take("publish-problems", 422, "POST", own+"/publish", yes(p.e.asked("own.mine", 0)))
	e.save("own.mine", "flow: 1\n  x\n")
	rev := e.asked("own.mine", 0)["revision"]
	p.take("publish-fault", 422, "POST", own+"/publish", jsonMap{"revision": rev, "hash": "", "declared": ""})

	// A newer version waits beside the one that runs.
	e.later(time.Minute)
	e.ship("set", strings.Replace(parameterized, "command: catalog failed", "command: catalog retry all", 1))
	p.take("automation-newer-waiting", 200, "GET", platform, nil)
	q = p.take("changes-newer", 200, "GET", platform+"/changes?version=2", nil)
	body = yes(q)
	body["declared"] = "0"
	p.take("approve-changed-meanwhile", 409, "POST", platform+"/approve", body)

	// Pausing.
	e.later(time.Minute)
	p.take("paused", 200, "POST", own+"/pause", nil)
	e.pause(store.AutomationPause{Name: "own.mine", Kind: "automation", ByName: "zaentrum.set", At: e.clock()})
	e.pause(store.AutomationPause{Name: "own.mine", Kind: "restore", At: e.clock()})
	p.take("list-paused-and-waiting", 200, "GET", "/automations", nil)
	// A resume needs the switch on.
	e.api.cfg.AutomationsEnabled = true
	p.take("resumed", 200, "POST", own+"/resume", nil)
	e.api.cfg.AutomationsEnabled = false

	// A command declared otherwise than it was approved.
	e.catalog.serve(catalogDescriptor(autoCommand("failed", "query", openRead("title", "log")),
		autoCommand("retry all", "mutation", openChange("title"))))
	p.take("automation-command-changed", 200, "GET", own, nil)
	p.take("changes-command", 200, "GET", own+"/changes?version=1", nil)

	// Withdrawing.
	p.take("withdrawn", 200, "POST", platform+"/withdraw", nil)
	p.take("withdraw-not-approved", 409, "POST", platform+"/withdraw", nil)
	e.approve("zaentrum.set", 2)

	// Copying, and the copy's first resume.
	e.later(time.Minute)
	p.take("copied", 201, "POST", platform+"/copy", jsonMap{"title": "my set", "key": "set"})
	p.take("copy-name-taken", 409, "POST", platform+"/copy", jsonMap{"title": "my set", "key": "set"})
	e.publish("own.set")
	e.pause(store.AutomationPause{Name: "own.mine", Kind: "automation", ByName: "zaentrum.set", At: e.clock()})
	e.api.cfg.AutomationsEnabled = true
	p.take("copy-asks", 409, "POST", "/automations/own.set/resume", nil)
	p.take("copy-resumed", 200, "POST", "/automations/own.set/resume", jsonMap{"pauseOriginal": true})
	p.take("copy-answered-meanwhile", 409, "POST", "/automations/own.set/resume", jsonMap{"pauseOriginal": true})
	e.api.cfg.AutomationsEnabled = false
	p.take("list-copied", 200, "GET", "/automations", nil)
}

func TestAutomationsPages(t *testing.T) {
	e := newAutoEnv(t)
	p := &pages{e: e}
	p.take("list-none", 200, "GET", "/automations", nil)

	// What ships: one of the platform's, one of it left out, and an addon's.
	e.ship("nightly-retry", nightly(t))
	e.ship("closed", flowOf("closed", "catalog rules"))
	e.later(time.Minute)
	e.install(e.code("sweep", flowOf("sweeping", "example sweep")))
	e.row("example.sweep")

	// One of the installation's own.
	e.later(time.Minute)
	made := p.take("draft-made-empty", 201, "POST", "/automations", jsonMap{"title": "my sweep", "key": "sweep"})
	p.take("made-name-taken", 409, "POST", "/automations", jsonMap{"title": "my sweep", "key": "sweep"})
	p.take("made-name-refused", 400, "POST", "/automations", jsonMap{"title": "my sweep", "key": "My Sweep"})
	p.take("list", 200, "GET", "/automations", nil)
	p.take("automation-draft", 200, "GET", "/automations/own.sweep", nil)
	p.take("automation-waiting", 200, "GET", "/automations/zaentrum.nightly-retry", nil)
	p.take("automation-waiting-addon", 200, "GET", "/automations/example.sweep", nil)
	p.take("automation-none", 404, "GET", "/automations/own.none", nil)
	p.take("versions", 200, "GET", "/automations/zaentrum.nightly-retry/versions", nil)
	p.take("version", 200, "GET", "/automations/zaentrum.nightly-retry/versions/1", nil)
	p.take("version-none", 404, "GET", "/automations/zaentrum.nightly-retry/versions/2", nil)
	p.take("draft-not-own", 409, "GET", "/automations/example.sweep/draft", nil)

	// The editor.
	rev := made["revision"]
	save := func(file string, status int, body jsonMap) {
		t.Helper()
		body["revision"] = rev
		e.later(time.Minute)
		out := p.take(file, status, "PUT", "/automations/own.sweep/draft", body)
		if status == 200 {
			rev = out["revision"]
		}
	}
	save("draft-saved", 200, jsonMap{"code": nightly(t)})
	save("draft-fault", 200, jsonMap{"code": "flow: 1\ntitle: my sweep\n\nstarts: nonsense\n"})
	save("draft-command-gone", 200, jsonMap{"code": flowOf("my sweep", "catalog gone")})
	save("draft-command-closed", 200, jsonMap{"code": flowOf("my sweep", "catalog rules")})
	// The fact it waits for is one the catalog offers: what is left of it is that
	// the runner doesn't run it yet.
	e.catalog.serve(factsDescriptor(jsonMap{"name": "catalog.title.added", "label": "title added", "data": []string{"title"}}))
	save("draft-kind-not-yet", 200, jsonMap{"code": "flow: 1\ntitle: my sweep\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: w\n\nsteps:\n  - id: w\n    kind: wait\n    fact: catalog.title.added\n"})
	e.catalog.serve(catalogDescriptor())
	old := rev
	save("draft-drawn", 200, jsonMap{"definition": jsonMap{"flow": 1, "title": "my sweep",
		"starts": []any{jsonMap{"id": "by-hand", "kind": "hand", "next": "only"}},
		"steps":  []any{jsonMap{"id": "only", "kind": "action", "command": "catalog failed"}}}})
	p.take("draft", 200, "GET", "/automations/own.sweep/draft", nil)
	e.catalog.set(true)
	p.take("draft-no-answer", 200, "GET", "/automations/own.sweep/draft", nil)
	e.catalog.set(false)
	p.take("draft-changed-meanwhile", 409, "PUT", "/automations/own.sweep/draft", jsonMap{"revision": old, "code": "flow: 1\n"})
	p.take("draft-nul", 400, "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": "\x00"})
	p.take("draft-too-large", 413, "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": string(make([]byte, mostCodeBody))})
	e.later(time.Minute)
	p.take("draft-dropped", 200, "DELETE", "/automations/own.sweep/draft", nil)

	// An addon that is gone.
	if _, err := e.st.RemoveAddon(context.Background(), "example", ""); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	p.take("automation-removed", 200, "GET", "/automations/example.sweep", nil)
	p.take("list-removed", 200, "GET", "/automations", nil)

	// Approving, publishing and what comes after, on a portal of its own.
	p.e = newAutoEnv(t)
	approvalPages(p)

	// The palette, on a portal of its own.
	p.e = newAutoEnv(t)
	stepsPages(p)

	// The runs, each carried out by the runner against the test services.
	runPages(p, newCallEnv(t))
	drawingPages(p, newCallEnv(t))
	framePages(p, newCallEnv(t))

	// What automations told, on a portal of its own.
	p.e = newAutoEnv(t)
	toldPages(p)

	// After a restore, where an automation stopped, and the settings.
	p.e = newAutoEnv(t)
	restorePages(p)
	p.e = newAutoEnv(t)
	alertPages(p)
	p.e = newAutoEnv(t)
	settingsPages(p)

	// Every file there is of this test's.
	files, err := os.ReadDir(autoPages)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !slices.Contains(p.taken, f.Name()) {
			t.Errorf("%s is no answer of this test", f.Name())
		}
	}
}
