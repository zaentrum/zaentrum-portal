package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Every automations' route is an admin's, by the server's own check: nobody is
// not signed in, and neither a person nor an admin through another app may.
func TestAutomationsRoutesAreAdmins(t *testing.T) {
	e := newAutoEnv(t)
	walked := 0
	number := regexp.MustCompile(`\{number[^}]*\}`)
	err := chi.Walk(e.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/portal/automations") {
			return nil
		}
		walked++
		path := strings.ReplaceAll(strings.TrimPrefix(route, "/api/portal"), automationNamed, "own.none")
		path = strings.TrimSuffix(number.ReplaceAllString(path, "1"), "/")
		for who, want := range map[string]struct {
			claims map[string]any
			status int
		}{"nobody": {nil, 401}, "a person": {viewerPortal, 403}, "an admin of the media app": {adminMedia, 403}} {
			if rec := e.do(want.claims, method, path, "{}"); rec.Code != want.status {
				t.Errorf("%s %s as %s = %d, want %d", method, path, who, rec.Code, want.status)
			}
		}
		if rec := e.do(adminOne, method, path, "{}"); rec.Code == 401 || rec.Code == 403 || rec.Code >= 500 {
			t.Errorf("%s %s as an admin = %d %s", method, path, rec.Code, rec.Body)
		}
		return nil
	})
	if err != nil || walked < 9 {
		t.Fatalf("walked %d routes: %v", walked, err)
	}
}

// What is not built yet answers as any unknown address.
func TestAutomationsRoutesNotThereAreUnknown(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog failed"))
	unknown := e.do(adminOne, "GET", "/no-such-address", nil)
	for _, route := range []string{"GET /automation-points"} {
		method, path, _ := strings.Cut(route, " ")
		if rec := e.do(adminOne, method, path, "{}"); rec.Code != unknown.Code || rec.Body.String() != unknown.Body.String() {
			t.Errorf("%s = %d %q, want %d %q", route, rec.Code, rec.Body, unknown.Code, unknown.Body)
		}
	}
}

func TestAutomationsMadeSavedDroppedRemoved(t *testing.T) {
	e := newAutoEnv(t)
	if out := e.must(200, "GET", "/automations", nil); out["enabled"] != false || len(out["automations"].([]any)) != 0 {
		t.Fatalf("at first: %v", out)
	}
	made := e.must(201, "POST", "/automations", jsonMap{"title": "my sweep", "key": "sweep"})
	problems, _ := json.Marshal(made["problems"])
	if made["name"] != "own.sweep" || !strings.Contains(made["code"].(string), "title: my sweep") || made["savedBy"] != "first" ||
		!strings.Contains(string(problems), `"no-start"`) || !strings.Contains(string(problems), `"no-steps"`) {
		t.Fatalf("made: %v", made)
	}
	e.refused(409, "name-taken", "POST", "/automations", jsonMap{"title": "again", "key": "sweep"})
	for _, key := range []string{"", "Sweep", "a.b", "-a", strings.Repeat("a", 33)} {
		e.refused(400, "name", "POST", "/automations", jsonMap{"title": "x", "key": key})
	}
	e.must(201, "POST", "/automations", jsonMap{"title": "x", "key": strings.Repeat("a", 32)})
	for _, title := range []string{"", "  ", "two\nlines", strings.Repeat("a", 41), "a\x00b"} {
		e.refused(400, "title", "POST", "/automations", jsonMap{"title": title, "key": "other"})
	}
	if r := e.row("own.sweep"); r["state"] != "draft" || r["draft"] != true || r["version"] != nil || r["from"] != "own" || r["title"] != "my sweep" {
		t.Fatalf("the row: %v", r)
	}

	// A fault is kept as it was typed, and said with its line.
	rev := made["revision"].(float64)
	typed := "flow: 1\ntitle: my sweep\n\nstarts: nonsense  \n\t\n"
	e.later(time.Minute)
	saved := e.as(adminTwo, 200, "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": typed})
	fault, _ := saved["fault"].(jsonMap)
	if saved["code"] != typed || saved["definition"] != nil || fault == nil || fault["line"] == nil || saved["savedBy"] != "second" {
		t.Fatalf("a fault: %v", saved)
	}
	// An older revision is refused, with who saved and when.
	v := e.refused(409, "changed-meanwhile", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": "flow: 1\n"})
	if v["by"] != "second" || v["at"] != "2026-03-01T09:01:00Z" {
		t.Errorf("who saved: %v", v)
	}
	if got := e.must(200, "GET", "/automations/own.sweep/draft", nil); got["code"] != typed {
		t.Errorf("a refused save changed the draft: %v", got)
	}
	rev = saved["revision"].(float64)
	e.refused(400, "nul", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": "flow: 1\n\x00"})
	e.refused(400, "body", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev})
	e.refused(400, "body", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": "a", "definition": jsonMap{}})
	e.refused(400, "body", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": "a", "more": 1})
	e.refused(400, "body", "PUT", "/automations/own.sweep/draft", "{\"revision\":1,\"code\":\"\xff\"}")
	e.refused(400, "definition", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "definition": jsonMap{"flow": 1, "nope": true}})

	// What was drawn is kept as the writer's code of it.
	drawn := jsonMap{"flow": 1, "title": "drawn", "starts": []any{jsonMap{"id": "by-hand", "kind": "hand", "next": "only"}},
		"steps": []any{jsonMap{"id": "only", "kind": "action", "command": "catalog failed"}}}
	saved = e.must(200, "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "definition": drawn})
	if saved["code"] != flowOf("drawn", "catalog failed") || len(saved["problems"].([]any)) != 0 || saved["fault"] != nil {
		t.Fatalf("drawn: %v", saved)
	}

	// Dropped, the revision moves: a save begun before is refused.
	rev = saved["revision"].(float64)
	e.refused(409, "changed-meanwhile", "DELETE", "/automations/own.sweep/draft?revision=1", nil)
	dropped := e.must(200, "DELETE", "/automations/own.sweep/draft?revision="+numeral(rev), nil)
	if dropped["code"] != nil || dropped["revision"].(float64) <= rev {
		t.Fatalf("dropped: %v", dropped)
	}
	e.refused(409, "changed-meanwhile", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": rev, "code": "flow: 1\n"})

	if rec := e.do(adminOne, "DELETE", "/automations/own.sweep", nil); rec.Code != 204 {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	e.refused(404, "no-automation", "GET", "/automations/own.sweep", nil)
	e.refused(404, "no-automation", "GET", "/automations/own.sweep/draft", nil)
	e.refused(404, "no-automation", "PUT", "/automations/own.sweep/draft", jsonMap{"revision": 1, "code": "a"})
}

// A file's code made into a new one takes the title typed; with a fault in it,
// it is kept as it is, and the list has the title typed.
func TestAutomationsImportedTakesTheTitleTyped(t *testing.T) {
	e := newAutoEnv(t)
	made := e.must(201, "POST", "/automations", jsonMap{"title": "mine", "key": "sweep",
		"code": "flow: 1\ntitle: \"theirs\" # kept\nstarts: []\nsteps: []\n"})
	if made["code"] != "flow: 1\ntitle: mine # kept\nstarts: []\nsteps: []\n" || e.row("own.sweep")["title"] != "mine" {
		t.Fatalf("made: %v, %v", made["code"], e.row("own.sweep")["title"])
	}
	faulty := "flow: 1\ntitle: theirs\nstarts: nonsense\n"
	made = e.must(201, "POST", "/automations", jsonMap{"title": "other", "key": "faulty", "code": faulty})
	if made["code"] != faulty || made["fault"] == nil || e.row("own.faulty")["title"] != "other" {
		t.Fatalf("with a fault: %v, %v", made, e.row("own.faulty")["title"])
	}
}

// Two admins save from the same revision at once: one is kept, the other is told
// who saved.
func TestAutomationsTwoSaveAtOnce(t *testing.T) {
	e := newAutoEnv(t)
	rev := e.draft("mine", flowOf("mine", "catalog failed"))
	e.api.automationInstallation(context.Background())
	for round := range 20 {
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, who := range []map[string]any{adminOne, adminTwo} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = e.do(who, "PUT", "/automations/own.mine/draft", jsonMap{"revision": rev, "code": "# " + numeral(float64(i)) + "\n"}).Code
			}()
		}
		wg.Wait()
		if codes[0]+codes[1] != 200+409 {
			t.Fatalf("round %d: %v", round, codes)
		}
		rev = e.must(200, "GET", "/automations/own.mine/draft", nil)["revision"].(float64)
	}
}

func TestAutomationsBodiesAreBounded(t *testing.T) {
	e := newAutoEnv(t)
	rev := e.draft("mine", "flow: 1\n")
	big := strings.Repeat("#", mostCodeBody)
	for _, c := range []struct{ method, path string }{{"POST", "/automations"}, {"PUT", "/automations/own.mine/draft"}} {
		v := e.refused(413, "too-large", c.method, c.path, `{"code":"`+big+`"}`)
		if v["limit"] != float64(mostCodeBody) {
			t.Errorf("%v", v)
		}
	}
	// Code past what is read at all is kept, and is a fault.
	long := "flow: 1\n" + strings.Repeat("# a remark\n", 30000)
	saved := e.must(200, "PUT", "/automations/own.mine/draft", jsonMap{"revision": rev, "code": long})
	if fault, _ := saved["fault"].(jsonMap); fault == nil || fault["code"] != "too-large" || saved["code"] != long {
		t.Errorf("fault = %v", saved["fault"])
	}
}

// A draft says what is wrong with it on this installation: a command that is
// not offered, one that is not open, and one of a service that did not answer,
// which is not a command that is gone.
func TestAutomationsDraftProblems(t *testing.T) {
	e := newAutoEnv(t)
	for command, want := range map[string]string{"catalog gone": "not-offered", "catalog rules": "not-open", "catalog failed": ""} {
		key := strings.ReplaceAll(command, " ", "-")
		e.draft(key, flowOf(key, command))
		if got := problemCodes(e.must(200, "GET", "/automations/own."+key+"/draft", nil)); got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
	}
	e.catalog.set(true)
	got := e.must(200, "GET", "/automations/own.catalog-failed/draft", nil)
	if problemCodes(got) != "no-answer" || got["noAnswer"].([]any)[0] != "catalog" {
		t.Errorf("with the catalog silent: %v", got)
	}
	e.catalog.set(false)
	// A wait for a fact nobody offers, and a step the runner doesn't run yet.
	e.draft("later", "flow: 1\ntitle: later\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: w\n\nsteps:\n  - id: w\n    kind: wait\n    fact: catalog.title.added\n    next: s\n  - id: s\n    kind: answer\n    outcome: done\n")
	if got := problemCodes(e.must(200, "GET", "/automations/own.later/draft", nil)); got != "not-offered,not-yet" {
		t.Errorf("a wait for a fact nobody offers: %q", got)
	}
}

func problemCodes(draft jsonMap) string {
	out := []string{}
	list, _ := draft["problems"].([]any)
	for _, p := range list {
		out = append(out, p.(jsonMap)["code"].(string))
	}
	return strings.Join(out, ",")
}

// What a command says for automations is read, and no part of what discovery
// answers a CLI, but that it takes a key: a CLI sends one (R.C31).
func TestAutomationsFieldsStayOutOfDiscovery(t *testing.T) {
	e := newAutoEnv(t)
	var doc struct {
		Services []struct {
			Service  string
			Commands []jsonMap
		}
	}
	rec := e.do(nil, "GET", "/cli/discovery?capabilityVersion=2", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	commands := 0
	for _, s := range doc.Services {
		for _, c := range s.Commands {
			if s.Service == "catalog" {
				commands++
			}
			if name := c["name"]; s.Service == "catalog" && (c["key"] == true) != (name == "retry all") {
				t.Errorf("discovery answers key %v of catalog %v", c["key"], name)
			}
			for _, field := range []string{"automation", "data", "letsGo", "secrets"} {
				if _, ok := c[field]; ok {
					t.Errorf("discovery answers %s of %s %v", field, s.Service, c["name"])
				}
			}
		}
	}
	if commands != 3 {
		t.Fatalf("%d commands of the catalog: %s", commands, rec.Body)
	}
}

// ─── loading ─────────────────────────────────────────────────────────────────

// nightly is the shared example, as it ships.
func nightly(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../flow/testdata/shared/examples/nightly.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A shipped one is loaded once, by two servers at once too; one that differs is
// the next version.
func TestAutomationsShippedIsLoadedOnce(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("nightly-retry", nightly(t))
	r := e.row("zaentrum.nightly-retry")
	if r["state"] != "waiting" || r["version"] != 1.0 || r["from"] != "platform" || r["title"] != "nightly retry" || r["draft"] != false {
		t.Fatalf("the row: %v", r)
	}
	e.start()
	e.row("zaentrum.nightly-retry")
	if n := e.versions("zaentrum.nightly-retry"); n != 1 {
		t.Fatalf("%d versions after a second start", n)
	}
	// Two servers that start at once, with the next one.
	for round := range 10 {
		code := nightly(t) + "# " + numeral(float64(round)) + "\n"
		e.shipped["nightly-retry.yaml"].Data = []byte(code)
		e.start()
		first := e.api
		e.start()
		second := e.api
		var wg sync.WaitGroup
		for _, a := range []*API{first, second} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				a.loadNow(context.Background())
			}()
		}
		wg.Wait()
		if n := e.versions("zaentrum.nightly-retry"); n != round+2 {
			t.Fatalf("round %d: %d versions", round, n)
		}
	}
	// Taken from the image, it is removed, and its versions stay.
	e.ship("nightly-retry", "")
	if r := e.row("zaentrum.nightly-retry"); r["state"] != "removed" || e.versions("zaentrum.nightly-retry") != 11 {
		t.Errorf("gone from the image: %v", r)
	}
}

func TestAutomationsLeftOut(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("faulty", "flow: 1\n  title: x\n")
	e.ship("closed", flowOf("closed", "catalog rules"))
	e.ship("Bad_Name", flowOf("x", "catalog failed"))
	for name, want := range map[string]string{
		"zaentrum.faulty": `"code":"fault"`, "zaentrum.closed": `"code":"not-open"`, "zaentrum.Bad_Name": `{"code":"name"}`,
	} {
		if got := e.leftOut(name); !strings.Contains(got, want) {
			t.Errorf("%s: left out %q, want %q", name, got, want)
		}
		if e.row(name) != nil {
			t.Errorf("%s is loaded", name)
		}
	}
	// A version loaded before goes on while the next is left out.
	e.ship("sweep", flowOf("sweep", "catalog failed"))
	e.ship("sweep", flowOf("sweep", "catalog gone"))
	if e.row("zaentrum.sweep")["version"] != 1.0 || !strings.Contains(e.leftOut("zaentrum.sweep"), "not-offered") {
		t.Errorf("sweep: %v %s", e.row("zaentrum.sweep"), e.leftOut("zaentrum.sweep"))
	}
	e.ship("sweep", flowOf("sweep", "catalog retry all"))
	if e.row("zaentrum.sweep")["version"] != 2.0 || e.leftOut("zaentrum.sweep") != "" {
		t.Errorf("sweep again: %v %s", e.row("zaentrum.sweep"), e.leftOut("zaentrum.sweep"))
	}
}

// A service that did not answer is not a command that is gone: what calls it is
// loaded all the same.
func TestAutomationsSilentServiceIsNoCommandGone(t *testing.T) {
	e := newAutoEnv(t)
	e.catalog.set(true)
	e.ship("nightly-retry", nightly(t))
	if e.row("zaentrum.nightly-retry") == nil || e.leftOut("zaentrum.nightly-retry") != "" {
		t.Fatalf("left out: %s", e.leftOut("zaentrum.nightly-retry"))
	}
}

func TestAutomationsOfAnAddon(t *testing.T) {
	e := newAutoEnv(t)
	sweep := flowOf("sweeping", "example sweep")
	e.install(e.code("sweep", sweep))
	r := e.row("example.sweep")
	if r == nil || r["from"] != "example" || r["fromTitle"] != "Example" || r["state"] != "waiting" || r["version"] != 1.0 {
		t.Fatalf("the row: %v %s", r, e.leftOut("example.sweep"))
	}
	if doc := e.must(200, "GET", "/automations/example.sweep", nil); doc["release"] != "1.2.0" {
		t.Errorf("release: %v", doc["release"])
	}
	// The same checksum is read once.
	asked := e.addon.count("/automations/sweep.yaml")
	invalidateDiscovery()
	e.row("example.sweep")
	if e.addon.count("/automations/sweep.yaml") != asked || e.versions("example.sweep") != 1 {
		t.Errorf("read again")
	}
	// An addon's draft is nobody's.
	e.refused(409, "not-own", "GET", "/automations/example.sweep/draft", nil)
	e.refused(409, "not-own", "PUT", "/automations/example.sweep/draft", jsonMap{"revision": 1, "code": "a"})
	e.refused(409, "not-own", "DELETE", "/automations/example.sweep/draft", nil)
	e.refused(409, "not-own", "DELETE", "/automations/example.sweep", nil)

	// A new checksum is the next version, read at the descriptors.
	e.extend(e.code("sweep", flowOf("sweeping more", "example sweep")))
	if r := e.row("example.sweep"); r["title"] != "sweeping more" || e.versions("example.sweep") != 2 {
		t.Fatalf("the next version: %v", r)
	}
	// Left out, with why.
	wrong := autoDeclares("other", "something else")
	e.addon.file("/automations/other.yaml", flowOf("other", "example sweep"))
	gone := autoDeclares("gone", "nothing")
	e.extend(e.code("sweep", sweep), wrong, gone, jsonMap{"key": "up", "path": "/../secret", "sha256": "0"},
		jsonMap{"key": "n\x00l", "path": "/x", "sha256": "0"})
	for name, want := range map[string]string{"example.other": `{"code":"checksum"}`, "example.gone": `{"code":"unreadable"}`,
		"example.up": `{"code":"path"}`, "example.nl": `{"code":"name"}`} {
		e.row("example.sweep")
		if got := e.leftOut(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}

	// An addon that can't be reached changes nothing.
	e.addon.set(true)
	if r := e.row("example.sweep"); r["state"] != "waiting" || e.leftOut("example.other") == "" {
		t.Errorf("unreachable: %v", r)
	}
	e.addon.set(false)

	// One it declares no more is removed; its versions stay.
	e.extend()
	if r := e.row("example.sweep"); r["state"] != "removed" || e.versions("example.sweep") != 3 {
		t.Errorf("declared no more: %v, %d versions", r, e.versions("example.sweep"))
	}
	// Declared again it is there again.
	e.extend(e.code("sweep", sweep))
	if r := e.row("example.sweep"); r["state"] != "waiting" || e.versions("example.sweep") != 3 {
		t.Errorf("declared again: %v", r)
	}
	// The addon removed.
	if _, err := e.st.RemoveAddon(context.Background(), "example", ""); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	if r := e.row("example.sweep"); r["state"] != "removed" || e.versions("example.sweep") != 3 || e.leftOut("example.other") != "" {
		t.Errorf("the addon removed: %v", r)
	}
}

// No addon calls itself by an owner's word of a name, and no app is added
// under one.
func TestAutomationsReservedNames(t *testing.T) {
	e := newAutoEnv(t)
	for _, name := range []string{"zaentrum", "own", "portal", "catalog"} {
		d := Descriptor{CapabilityVersion: 2, Service: name}
		if why, _ := d.leftOut(nil); why == "" {
			t.Errorf("%s is taken", name)
		}
		if _, err := planAddon("http://example", d, "apps", ""); err == nil {
			t.Errorf("%s installs", name)
		}
		if rec := e.do(adminOne, "POST", "/apps", jsonMap{"key": name, "title": "x"}); rec.Code != 400 {
			t.Errorf("an app %s = %d %s", name, rec.Code, rec.Body)
		}
	}
}

// A version never changes: the database refuses every statement that would.
func TestAutomationsVersionNeverChanges(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("sweep", flowOf("sweep", "catalog failed"))
	ctx := context.Background()
	for _, sql := range []string{
		`UPDATE automation_versions SET code = 'x'`,
		`UPDATE automation_versions SET number = number`,
		`DELETE FROM automation_versions`,
		`TRUNCATE automation_versions CASCADE`,
		`TRUNCATE automations CASCADE`,
		`DELETE FROM automations`,
		`UPDATE automations SET name = 'zaentrum.other'`,
		`INSERT INTO automation_versions (name, number, code, hash, created_at) VALUES ('zaentrum.sweep', 1, 'x', 'y', now())
		 ON CONFLICT (name, number) DO UPDATE SET code = 'x'`,
		`MERGE INTO automation_versions v USING (VALUES (1)) s(n) ON v.number = s.n WHEN MATCHED THEN UPDATE SET code = 'x'`,
		`MERGE INTO automation_versions v USING (VALUES (1)) s(n) ON v.number = s.n WHEN MATCHED THEN DELETE`,
	} {
		if _, err := e.st.Pool().Exec(ctx, sql); err == nil {
			t.Errorf("taken: %s", sql)
		}
	}
	var code string
	if err := e.st.Pool().QueryRow(ctx, `SELECT code FROM automation_versions WHERE name = 'zaentrum.sweep'`).Scan(&code); err != nil ||
		code != flowOf("sweep", "catalog failed") {
		t.Errorf("the version: %q %v", code, err)
	}
}

func TestAutomationsVersions(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog failed"))
	err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		for range 52 {
			if _, err := tx.AddVersion(store.AutomationVersion{Name: "own.mine", Code: flowOf("mine", "catalog failed"), Hash: "h",
				CreatedBy: "first", CreatedAt: e.clock()}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	page := e.must(200, "GET", "/automations/own.mine/versions", nil)
	if list := page["versions"].([]any); len(list) != versionsShown || page["total"] != 52.0 || list[0].(jsonMap)["number"] != 52.0 {
		t.Fatalf("the first 50: %d of %v", len(list), page["total"])
	}
	if list := e.must(200, "GET", "/automations/own.mine/versions?offset=50", nil)["versions"].([]any); len(list) != 2 {
		t.Errorf("the rest: %v", list)
	}
	one := e.must(200, "GET", "/automations/own.mine/versions/2", nil)
	if one["code"] != flowOf("mine", "catalog failed") || one["definition"].(jsonMap)["title"] != "mine" || one["by"] != "first" {
		t.Errorf("one: %v", one)
	}
	e.refused(404, "no-version", "GET", "/automations/own.mine/versions/53", nil)
	e.refused(404, "no-version", "GET", "/automations/own.mine/versions/99999999999", nil)
	e.refused(404, "no-automation", "GET", "/automations/own.none/versions", nil)
	// Removed, its versions go with it.
	if rec := e.do(adminOne, "DELETE", "/automations/own.mine", nil); rec.Code != 204 || e.versions("own.mine") != 0 {
		t.Errorf("removed: %d, %d versions", rec.Code, e.versions("own.mine"))
	}
}

func numeral(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}
