package api

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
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
	save("draft-kind-not-yet", 200, jsonMap{"code": "flow: 1\ntitle: my sweep\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: w\n\nsteps:\n  - id: w\n    kind: wait\n    fact: catalog.title.added\n"})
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
