package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// portal-api's own commands an automation may call, the pass it takes for
// them, and their keys (chapter 23, sections What an automation acts as and
// The runner).

// passFor is the claims of a pass of own.mine for one request of portal-api.
func passFor(command, method, target, body string) pass.AutomationClaims {
	return pass.AutomationClaims{Iss: "https://media.example/api/portal", Aud: portalServiceName, Sub: "own.mine",
		Run: "6f0c2a", Step: "s0:1", Call: 1, Command: command,
		Request: pass.RequestHash(method, "/api/portal"+target, []byte(body))}
}

// signed is the header of the pass with the claims.
func (e *callEnv) signed(claims pass.AutomationClaims) string {
	e.t.Helper()
	token, err := e.api.pass.SignAutomation(claims)
	if err != nil {
		e.t.Fatal(err)
	}
	return "Bearer " + token
}

// sent has handler h answer a request with these headers.
func sent(h http.Handler, method, target, body string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/portal"+target, bytes.NewReader([]byte(body)))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// passed sends a pause or a resume of own.other with a pass of own.mine and
// its key.
func (e *callEnv) passed(h http.Handler, verb string, change func(*pass.AutomationClaims)) *httptest.ResponseRecorder {
	e.t.Helper()
	target := "/automations/own.other/" + verb
	claims := passFor("portal automations "+verb, "POST", target, "")
	if change != nil {
		change(&claims)
	}
	return sent(h, "POST", target, "", "Authorization", e.signed(claims), keyHeader,
		claims.Run+"/"+claims.Step+"/"+strconv.Itoa(claims.Call))
}

// pausedBy are who paused the automation, as "kind name".
func (e *callEnv) pausedBy(name string) []string {
	e.t.Helper()
	rows, err := e.st.Pool().Query(context.Background(),
		`SELECT by_kind || ' ' || by_name FROM automation_pauses WHERE name = $1 ORDER BY 1`, name)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, strings.TrimSpace(s))
	}
	return out
}

func (e *callEnv) keys() (n int) {
	e.t.Helper()
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM command_keys`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// saidAs holds a call's answer to a JSON object.
func saidAs(t *testing.T, end callEnd, want string) {
	t.Helper()
	got, ok := end.(callAnswered)
	if !ok {
		t.Fatalf("ended %#v, want an answer", end)
	}
	var said bytes.Buffer
	if err := json.Compact(&said, got.Answer); err != nil || said.String() != want {
		t.Errorf("answered %s, want %s", got.Answer, want)
	}
}

// An automation pauses another by portal-api's own command, which portal-api
// answers through its own handler: a pause of its own beside the others, which
// it alone lifts.
func TestAnAutomationPausesAndResumesByItsOwnCommand(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	e.published("third", "catalog hold")
	run := e.approved("portal automations pause", "portal automations resume")
	step := func(n int) automationRun {
		r := run
		r.Step = "s" + strconv.Itoa(n) + ":1"
		return r
	}
	name := map[string]any{"name": "own.other"}

	saidAs(t, e.call(step(0), "portal automations pause", name), `{"name":"own.other","state":"paused"}`)
	if got := e.pausedBy("own.other"); !slices.Equal(got, []string{"automation own.mine"}) {
		t.Fatalf("paused by %v", got)
	}

	// Another automation's and an admin's stand beside it, and stay.
	if rec := e.passed(e.h, "pause", func(c *pass.AutomationClaims) { c.Sub, c.Run = "own.third", "aaaa" }); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.must(200, "POST", "/automations/own.other/pause", nil)
	saidAs(t, e.call(step(1), "portal automations resume", name), `{"name":"own.other","state":"paused"}`)
	got := e.pausedBy("own.other")
	if !slices.Equal(got, []string{"admin", "automation own.third"}) {
		t.Fatalf("paused by %v", got)
	}

	// What it did not pause, it does not resume.
	saidAs(t, e.call(step(2), "portal automations resume", name), `{"name":"own.other","state":"paused"}`)
	if after := e.pausedBy("own.other"); !slices.Equal(after, got) {
		t.Errorf("paused by %v", after)
	}
}

// Each change by an automation is written down: a line of the log with the
// automation and its run, and the run beside the name in the pause. Where
// there was nothing to do, no line.
func TestWhatAnAutomationChangedIsWrittenDown(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	call := 0
	does := func(verb, again string, want ...string) {
		t.Helper()
		call++
		logged.Reset()
		if rec := e.passed(e.h, verb, func(c *pass.AutomationClaims) { c.Call, c.Again = call, again }); rec.Code != 200 {
			t.Fatalf("%s: %d %s", verb, rec.Code, rec.Body)
		}
		var lines []string
		for _, line := range strings.Split(logged.String(), "\n") {
			if strings.Contains(line, "own.other") {
				lines = append(lines, line[strings.Index(line, "automations: "):])
			}
		}
		if !slices.Equal(lines, want) {
			t.Errorf("call %d, %s: written %q, want %q", call, verb, lines, want)
		}
	}
	who := func() (run string) {
		t.Helper()
		err := e.st.Pool().QueryRow(context.Background(),
			`SELECT who FROM automation_pauses WHERE name = 'own.other' AND by_kind = 'automation'`).Scan(&run)
		if err != nil {
			t.Fatal(err)
		}
		return run
	}

	does("pause", "", `automations: own.mine paused own.other in its run "6f0c2a"`)
	if run := who(); run != "6f0c2a" {
		t.Errorf("the pause names the run %q", run)
	}
	does("pause", "")
	does("resume", "7b1d", `automations: own.mine resumed own.other in its run "6f0c2a", again in "7b1d"`)
	does("resume", "")
	e.must(200, "POST", "/automations/own.other/pause", nil)
	does("pause", "")
}

// Where there is nothing to pause, the command answers and changes nothing.
func TestAPauseWithNothingToDoChangesNothing(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	e.draft("sketch", flowOf("Sketch", "catalog retry all"))
	e.install(e.code("sweeping", flowOf("Sweeping", "example sweep")))
	run := e.approved("portal automations pause", "portal automations resume")
	e.must(200, "POST", "/automations/own.other/pause", nil)
	for i, c := range []struct{ name, state string }{
		{"own.sketch", "draft"}, {"example.sweeping", "waiting"}, {"own.other", "paused"},
	} {
		r := run
		r.Call = i + 1
		saidAs(t, e.call(r, "portal automations pause", map[string]any{"name": c.name}),
			`{"name":"`+c.name+`","state":"`+c.state+`"}`)
	}
	for name, want := range map[string][]string{"own.sketch": {}, "example.sweeping": {}, "own.other": {"admin"}} {
		if got := e.pausedBy(name); !slices.Equal(got, want) {
			t.Errorf("%s paused by %v", name, got)
		}
	}
}

// An automation changes neither itself nor the free-space floor.
func TestAPassPausesNeitherItselfNorTheFreeSpaceFloor(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	run := e.approved("portal automations pause", "portal automations resume")
	for _, c := range []struct {
		command, name, code string
	}{
		{"portal automations pause", "own.mine", "refused"},
		{"portal automations resume", "own.mine", "refused"},
		{"portal automations pause", "zaentrum.free-space-floor", "refused"},
		{"portal automations resume", "zaentrum.free-space-floor", "refused"},
		{"portal automations pause", "own.none", "no-automation"},
	} {
		run.Call++
		// portal-api's own sentence is its code.
		if end := e.call(run, c.command, map[string]any{"name": c.name}); end != (callRefused{Code: c.code, Said: c.code}) {
			t.Errorf("%s %s: %#v", c.command, c.name, end)
		}
	}
	for _, name := range []string{"own.mine", "zaentrum.free-space-floor"} {
		if got := e.pausedBy(name); len(got) != 0 {
			t.Errorf("%s paused by %v", name, got)
		}
	}
}

// storage is answered to an automation without what the catalog says, which is
// asked with a person's sign-in.
func TestAnAutomationReadsTheStorageWithoutTheCatalog(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("portal storage")
	end := e.call(run, "portal storage", nil)
	got, ok := end.(callAnswered)
	if !ok {
		t.Fatalf("%#v", end)
	}
	var said jsonMap
	if err := json.Unmarshal(got.Answer, &said); err != nil {
		t.Fatal(err)
	}
	if said["library"] != nil || said["libraryError"] != nil || len(said["largest"].([]any)) != 0 || said["reason"] != "no-operator" {
		t.Errorf("answered %s", got.Answer)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("the catalog was asked %d times", n)
	}
}

// Of portal-api's own commands three are open to automations, and no other.
func TestTheOpenCommandsOfPortalApi(t *testing.T) {
	e := newCallEnv(t)
	world := e.api.callWorld(context.Background())
	var open []string
	closed := map[string]bool{}
	for name, c := range world.commands {
		switch {
		case c.Service != portalServiceName:
		case c.Closed == "":
			open = append(open, name)
		default:
			closed[name] = true
		}
	}
	slices.Sort(open)
	if want := []string{"portal automations pause", "portal automations resume", "portal automations run", "portal automations runs",
		"portal storage"}; !slices.Equal(open, want) {
		t.Errorf("open: %v", open)
	}
	// A run is started, stopped and answered by an admin alone.
	for _, name := range []string{"portal alerts", "portal automations answer", "portal automations start", "portal automations stop",
		"portal backups", "portal mail"} {
		if !closed[name] {
			t.Errorf("%s is not closed", name)
		}
	}
}

// A pass is refused at every route but the five.
func TestAPassIsRefusedAtEveryOtherRoute(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	param := regexp.MustCompile(`\{[^}]*\}`)
	open := []string{"GET /storage", "POST /automations/{}/pause", "POST /automations/{}/resume", "GET /automations/{}/runs",
		"GET /automation-runs/{}"}
	seen, routes := 0, 0
	try := func(method, target string) {
		t.Helper()
		// With the pass of each of the five.
		for _, command := range []string{"portal storage", "portal automations pause", "portal automations resume",
			"portal automations runs", "portal automations run"} {
			claims := passFor(command, method, target, "")
			rec := sent(e.h, method, target, "", "Authorization", e.signed(claims), keyHeader, "6f0c2a/s0:1/1")
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"refused"`) {
				t.Errorf("%s %s as %s: %d %s", method, target, command, rec.Code, rec.Body)
			}
		}
		routes++
	}
	err := chi.Walk(e.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path, ours := strings.CutPrefix(route, "/api/portal")
		if !ours || method == http.MethodConnect {
			return nil
		}
		if slices.Contains(open, method+" "+param.ReplaceAllString(path, "{}")) {
			seen++
			return nil
		}
		target := strings.ReplaceAll(param.ReplaceAllString(path, "own.other"), "*", "x")
		try(method, target)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	try("GET", "/nothing")
	try("POST", "/storage")
	try("GET", "/automations/own.other/pause")
	try("POST", "/automations/own.other/pause?x=1")
	if seen != 5 || routes < 80 {
		t.Errorf("%d of the five routes, %d others", seen, routes)
	}
	if got := e.pausedBy("own.other"); len(got) != 0 {
		t.Errorf("paused by %v", got)
	}
}

// At the three routes a pass is held to what it says.
func TestAPassOfPortalApiIsHeldToItsClaims(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	target := "/automations/own.other/pause"
	claims := passFor("portal automations pause", "POST", target, "")
	key := "6f0c2a/s0:1/1"
	changed := func(change func(*pass.AutomationClaims)) string {
		c := claims
		change(&c)
		return e.signed(c)
	}
	good := e.signed(claims)
	token := strings.TrimPrefix(good, "Bearer ")
	person := "Bearer " + e.iss.Token(t, adminOne)
	for name, c := range map[string]struct {
		status  int
		body    string
		headers []string
	}{
		"another service's": {401, "", []string{"Authorization", changed(func(c *pass.AutomationClaims) { c.Aud = "catalog" }), keyHeader, key}},
		"another request's": {401, `{}`, []string{"Authorization", good, keyHeader, key}},
		"with a body":       {403, `{}`, []string{"Authorization", e.signed(passFor("portal automations pause", "POST", target, `{}`)), keyHeader, key}},
		"another command's": {403, "", []string{"Authorization", changed(func(c *pass.AutomationClaims) { c.Command = "portal automations resume" }), keyHeader, key}},
		"no automation's":   {403, "", []string{"Authorization", changed(func(c *pass.AutomationClaims) { c.Sub = "first" }), keyHeader, key}},
		"a test's":          {403, "", []string{"Authorization", changed(func(c *pass.AutomationClaims) { c.Test = true }), keyHeader, key}},
		"without a key":     {403, "", []string{"Authorization", good}},
		"with another key":  {403, "", []string{"Authorization", good, keyHeader, "6f0c2a/s0:1/2"}},
		"with two keys":     {403, "", []string{"Authorization", good, keyHeader, key, keyHeader, key}},
		"beside a sign-in":  {403, "", []string{"Authorization", good, "Authorization", "Bearer x", keyHeader, key}},
		// A pass stands alone: one header, "Bearer " and the pass. In any
		// other form it is refused, and no sign-in beside it is taken.
		"after a sign-in's header":      {403, "", []string{"Authorization", person, "Authorization", good, keyHeader, key}},
		"after a sign-in, one header":   {403, "", []string{"Authorization", person + " " + token, keyHeader, key}},
		"after a sign-in and a comma":   {403, "", []string{"Authorization", person + "," + token, keyHeader, key}},
		"after a sign-in and a tab":     {403, "", []string{"Authorization", person + "\t" + token, keyHeader, key}},
		"before a sign-in":              {403, "", []string{"Authorization", good + " " + person, keyHeader, key}},
		"under Basic":                   {403, "", []string{"Authorization", "Basic " + token, keyHeader, key}},
		"bare":                          {403, "", []string{"Authorization", token, keyHeader, key}},
		"with bearer written otherwise": {403, "", []string{"Authorization", "bearer " + token, keyHeader, key}},
		"with two spaces":               {403, "", []string{"Authorization", "Bearer  " + token, keyHeader, key}},
		"the type written otherwise": {403, "", []string{"Authorization", person, "Authorization",
			"Basic " + base64.RawURLEncoding.EncodeToString([]byte(`{"TYP":"application/Automation+JWT"}`)) + ".e30.AA", keyHeader, key}},
	} {
		rec := sent(e.h, "POST", target, c.body, c.headers...)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), `"refused"`) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if got := e.pausedBy("own.other"); len(got) != 0 || e.keys() != 0 {
		t.Errorf("paused by %v, %d keys", got, e.keys())
	}
	// A read takes no key but the call's own either.
	read := e.signed(passFor("portal storage", "GET", "/storage", ""))
	if rec := sent(e.h, "GET", "/storage", "", "Authorization", read, keyHeader, "another"); rec.Code != 403 {
		t.Errorf("a read with another key: %d %s", rec.Code, rec.Body)
	}
	// A test reads.
	test := passFor("portal storage", "GET", "/storage", "")
	test.Test = true
	if rec := sent(e.h, "GET", "/storage", "", "Authorization", e.signed(test)); rec.Code != 200 {
		t.Errorf("a test's read: %d %s", rec.Code, rec.Body)
	}

	// With the switch off the platform does what it does today: a pass is
	// no sign-in.
	e.api.cfg.AutomationsEnabled = false
	if rec := sent(e.h, "POST", target, "", "Authorization", good, keyHeader, key); rec.Code != 401 {
		t.Errorf("switched off: %d %s", rec.Code, rec.Body)
	}
	if got := e.pausedBy("own.other"); len(got) != 0 {
		t.Errorf("paused by %v", got)
	}
}

// With the switch off discovery names the commands of the automations as with
// it on, in either version: version 1 names no platform service, and so none.
func TestWithTheSwitchOffDiscoveryNamesTheCommandsOfAutomations(t *testing.T) {
	e := newCallEnv(t)
	named := func(query string) (out []string) {
		t.Helper()
		rec := sent(e.h, "GET", "/cli/discovery"+query, "")
		var doc struct {
			Services []struct {
				Service  string `json:"service"`
				Commands []struct {
					Name string `json:"name"`
				} `json:"commands"`
			} `json:"services"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); rec.Code != 200 || err != nil {
			t.Fatalf("%d %v", rec.Code, err)
		}
		storage := false
		for _, s := range doc.Services {
			for _, c := range s.Commands {
				storage = storage || s.Service == "portal" && c.Name == "storage"
				if strings.HasPrefix(c.Name, "automations ") {
					out = append(out, c.Name)
				}
			}
		}
		// The document of version 1 names no platform service.
		if query != "" && !storage {
			t.Errorf("portal's other commands are gone from %q", query)
		}
		slices.Sort(out)
		return out
	}
	all := []string{"automations again", "automations answer", "automations copy", "automations import", "automations notices",
		"automations notices read", "automations notices read-all", "automations pause", "automations remove", "automations resume",
		"automations resume-restored", "automations run", "automations runs", "automations set", "automations show", "automations start",
		"automations stop", "automations switch", "automations versions", "automations withdraw"}
	for _, on := range []bool{true, false} {
		e.api.cfg.AutomationsEnabled = on
		invalidateDiscovery()
		if got := named("?capabilityVersion=2"); !slices.Equal(got, all) {
			t.Errorf("switched on %v: %v", on, got)
		}
		if got := named(""); got != nil {
			t.Errorf("switched on %v, version 1: %v", on, got)
		}
	}
}

// The same key twice at the same moment, at two portal-apis on one database:
// the command is done once.
func TestTheSameKeyAtTheSameMomentIsDoneOnce(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	first := e.h
	e.restart()
	second := e.h

	// The first is held where it takes the automation's row.
	ctx := context.Background()
	lock, err := e.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err := lock.Exec(ctx, `SELECT 1 FROM automations WHERE name = 'own.other' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() { answered <- e.passed(first, "pause", nil) }()
	for deadline := time.Now().Add(10 * time.Second); e.keys() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the key was not written before the work began")
		}
	}
	if rec := e.passed(second, "pause", nil); rec.Code != 409 || !strings.Contains(rec.Body.String(), `"key-running"`) {
		t.Errorf("while the first runs: %d %s", rec.Code, rec.Body)
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	done := <-answered
	if done.Code != 200 {
		t.Fatalf("%d %s", done.Code, done.Body)
	}

	// After an admin's resume the same call answers as it did, and pauses
	// nothing again.
	e.must(200, "POST", "/automations/own.other/resume", nil)
	again := e.passed(second, "pause", nil)
	if again.Code != 200 || again.Body.String() != done.Body.String() {
		t.Errorf("again: %d %s, at first %s", again.Code, again.Body, done.Body)
	}
	if got := e.pausedBy("own.other"); len(got) != 0 {
		t.Errorf("done a second time: paused by %v", got)
	}

	// The key for another request.
	other := e.passed(first, "resume", nil)
	if other.Code != 409 || !strings.Contains(other.Body.String(), `"key-used"`) {
		t.Errorf("another request: %d %s", other.Code, other.Body)
	}

	// The same key is another caller's own.
	if rec := e.passed(first, "pause", func(c *pass.AutomationClaims) { c.Sub = "own.third" }); rec.Code != 200 {
		t.Errorf("another caller: %d %s", rec.Code, rec.Body)
	}
	if got := e.pausedBy("own.other"); !slices.Equal(got, []string{"automation own.third"}) {
		t.Errorf("paused by %v", got)
	}
}

// A call that broke off is never done a second time.
func TestACallThatBrokeOffIsNotDoneAgain(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := e.st.Pool().Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE FUNCTION no_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'broken'; END $$`)
	exec(`CREATE TRIGGER no_pause BEFORE INSERT ON automation_pauses FOR EACH ROW EXECUTE FUNCTION no_pause()`)
	if rec := e.passed(e.h, "pause", nil); rec.Code != 500 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	exec(`DROP TRIGGER no_pause ON automation_pauses`)
	broken := func(why string) {
		t.Helper()
		rec := e.passed(e.h, "pause", nil)
		if rec.Code != 500 || !strings.Contains(rec.Body.String(), `"key-broken-off"`) {
			t.Errorf("%s: %d %s", why, rec.Code, rec.Body)
		}
		if got := e.pausedBy("own.other"); len(got) != 0 {
			t.Errorf("%s: done a second time: paused by %v", why, got)
		}
	}
	broken("after a failure")
	// One whose run says nothing for a minute broke off too: its portal-api
	// is gone.
	exec(`UPDATE command_keys SET seen_at = now() - interval '2 minutes'`)
	broken("after a run that is gone")
	// One that still says so runs.
	exec(`UPDATE command_keys SET seen_at = now()`)
	if rec := e.passed(e.h, "pause", nil); rec.Code != 409 {
		t.Errorf("while it runs: %d %s", rec.Code, rec.Body)
	}
	// A key is kept for 7 days.
	exec(`UPDATE command_keys SET seen_at = '-infinity', started_at = now() - interval '6 days'`)
	broken("after six days")
	exec(`UPDATE command_keys SET started_at = now() - interval '8 days'`)
	if rec := e.passed(e.h, "pause", nil); rec.Code != 200 {
		t.Errorf("after 8 days: %d %s", rec.Code, rec.Body)
	}
}

// What went wrong inside is for the log alone: an answer is a code.
func TestNoInternalTextLeavesWithAPassOrAKey(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	admin := "Bearer " + e.iss.Token(t, adminOne)
	person := func(key string) *httptest.ResponseRecorder {
		return sent(e.h, "POST", "/automations/own.other/pause", "", "Authorization", admin, keyHeader, key)
	}
	only := func(what string, rec *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		want := `{"error":"` + code + `","values":{},"message":"` + refusalSentence(code, nil) + `"}`
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != status || got != want {
			t.Errorf("%s: %d %s", what, rec.Code, got)
		}
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := e.st.Pool().Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}

	// A keyed call that ends in a failure, a person's and an automation's, the
	// first time and every time after.
	exec(`CREATE FUNCTION no_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'the inside'; END $$`)
	exec(`CREATE TRIGGER no_pause BEFORE INSERT ON automation_pauses FOR EACH ROW EXECUTE FUNCTION no_pause()`)
	for range 2 {
		only("a person's that failed", person("mine-1"), 500, "key-broken-off")
		only("an automation's that failed", e.passed(e.h, "pause", nil), 500, "key-broken-off")
	}
	exec(`DROP TRIGGER no_pause ON automation_pauses`)

	// The keys of calls can't be read.
	exec(`DROP TABLE command_keys`)
	only("a person's, no command keys", person("mine-2"), 503, "unavailable")
	only("an automation's, no command keys", e.passed(e.h, "pause", nil), 503, "unavailable")

	// Nor can the keys passes are signed with.
	good := e.signed(passFor("portal storage", "GET", "/storage", ""))
	e.st.Pool().Close()
	only("no signing keys", sent(e.h, "GET", "/storage", "", "Authorization", good), 503, "unavailable")
}

// An automation that was removed is not paused.
func TestARemovedAutomationIsNotPaused(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	if _, err := e.st.Pool().Exec(context.Background(), `UPDATE automations SET removed_at = now() WHERE name = 'own.other'`); err != nil {
		t.Fatal(err)
	}
	rec := e.passed(e.h, "pause", nil)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"removed"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if got := e.pausedBy("own.other"); len(got) != 0 {
		t.Errorf("paused by %v", got)
	}
}

// The work of a keyed call goes on where whoever asked for it leaves.
func TestAKeyedCallGoesOnWithoutItsCaller(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	ctx := context.Background()
	lock, err := e.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err := lock.Exec(ctx, `SELECT 1 FROM automations WHERE name = 'own.other' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	asking, leave := context.WithCancel(ctx)
	defer leave()
	req := httptest.NewRequest("POST", "/api/portal/automations/own.other/pause", nil).WithContext(asking)
	req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, adminOne))
	req.Header.Set(keyHeader, "mine-1")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		done <- rec
	}()
	for deadline := time.Now().Add(10 * time.Second); e.keys() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no key was written")
		}
	}
	leave()
	// Long enough for a call that ends with its caller to have ended.
	time.Sleep(200 * time.Millisecond)
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := <-done; rec.Code != 200 {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if got := e.pausedBy("own.other"); !slices.Equal(got, []string{"admin"}) {
		t.Errorf("paused by %v", got)
	}
}

// A person's keys are their own: another's same key is another call.
func TestEachPersonHasKeysOfTheirOwn(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	for i, admin := range []map[string]any{adminOne, adminTwo} {
		rec := sent(e.h, "POST", "/automations/own.other/pause", "",
			"Authorization", "Bearer "+e.iss.Token(t, admin), keyHeader, "the same")
		if got := e.pausedBy("own.other"); rec.Code != 200 || !slices.Equal(got, []string{"admin"}) {
			t.Errorf("admin %d: %d %s, paused by %v", i+1, rec.Code, rec.Body, got)
		}
		e.must(200, "POST", "/automations/own.other/resume", nil)
	}
	if n := e.keys(); n != 2 {
		t.Errorf("%d keys", n)
	}
}

// A call that stopped on a fault broke off: whatever it had written, its
// answer is not kept, and it is not done again.
func TestACallThatStoppedOnAFaultBrokeOff(t *testing.T) {
	e := newCallEnv(t)
	done := 0
	call := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		e.api.once(rec, httptest.NewRequest("POST", "/api/portal/x", nil), "person:x", "k", "portal automations pause",
			func(w http.ResponseWriter, _ *http.Request) {
				done++
				writeJSON(w, http.StatusOK, pausedAs{Name: "half"})
				panic("a fault")
			})
		return rec
	}
	for i := range 2 {
		if rec := call(); rec.Code != 500 || strings.TrimSpace(rec.Body.String()) != `{"error":"key-broken-off","values":{},"message":"call: broke off, outcome unknown"}` {
			t.Errorf("call %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	if done != 1 {
		t.Errorf("done %d times", done)
	}
}

// The key is the caller's own text: a call that fails names its command and who
// called in the log, never the key.
func TestTheKeyStandsInNoLog(t *testing.T) {
	e := newCallEnv(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	rec := httptest.NewRecorder()
	e.api.once(rec, httptest.NewRequest("POST", "/api/portal/x", nil), "person:x", "the-caller-s-own-text", "portal automations pause",
		func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "out of order", http.StatusBadGateway) })
	if rec.Code != 500 || !strings.Contains(logged.String(), `a call of "portal automations pause" by "person:x" ended with 502`) {
		t.Errorf("%d, and the log says %q", rec.Code, logged.String())
	}
	if strings.Contains(logged.String(), "the-caller-s-own-text") {
		t.Errorf("the key stands in the log: %q", logged.String())
	}
}

// What a run keeps of its key is its own to write: another holder's answer,
// word that it runs or breaking off changes nothing.
func TestAKeyIsItsHoldersToAnswer(t *testing.T) {
	e := newCallEnv(t)
	ctx := context.Background()
	k := store.CommandKey{Caller: "person:x", Key: "k", Command: "portal automations pause", Request: "r"}
	take := func(holder, want string) {
		t.Helper()
		got, _, err := e.st.TakeCommandKey(ctx, k, holder)
		if err != nil || got != want {
			t.Errorf("%s: %s %v, want %s", holder, got, err, want)
		}
	}
	take("first", store.KeyTaken)
	if err := errors.Join(
		e.st.AnswerCommandKey(ctx, k.Caller, k.Key, "second", store.KeyedAnswer{Status: 200, ContentType: "x", Body: []byte("x")}),
		e.st.BreakCommandKey(ctx, k.Caller, k.Key, "second")); err != nil {
		t.Fatal(err)
	}
	take("third", store.KeyRunning)
}

// Keys past their 7 days go without a call that names one, whatever the switch
// says; one whose work still runs stays.
func TestExpiredKeysAreSwept(t *testing.T) {
	e := newCallEnv(t)
	e.api.cfg.AutomationsEnabled = false
	if _, err := e.st.Pool().Exec(context.Background(), `
		INSERT INTO command_keys (caller, key, request, command, holder, started_at, seen_at, status) VALUES
		('a', 'answered long ago', 'r', 'c', 'h', now() - interval '8 days', now() - interval '8 days', 200),
		('a', 'broken off long ago', 'r', 'c', 'h', now() - interval '8 days', '-infinity', NULL),
		('a', 'runs since long ago', 'r', 'c', 'h', now() - interval '8 days', now(), NULL),
		('a', 'answered lately', 'r', 'c', 'h', now() - interval '6 days', now() - interval '6 days', 200)`); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.RunCommandKeySweep(ctx)
	}()
	for deadline := time.Now().Add(10 * time.Second); e.keys() != 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d keys are kept", e.keys())
		}
	}
	stop()
	<-done
	var kept string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT string_agg(key, ', ' ORDER BY key) FROM command_keys`).
		Scan(&kept); err != nil || kept != "answered lately, runs since long ago" {
		t.Errorf("kept %q %v", kept, err)
	}
}

// A person's key is kept too, and a request without one is as before.
func TestAPersonsKeyIsKeptForAPause(t *testing.T) {
	e := newCallEnv(t)
	e.published("other", "catalog hold")
	admin := "Bearer " + e.iss.Token(t, adminOne)
	pause := func(key string) *httptest.ResponseRecorder {
		return sent(e.h, "POST", "/automations/own.other/pause", "", "Authorization", admin, keyHeader, key)
	}
	first := pause("mine-1")
	if first.Code != 200 {
		t.Fatalf("%d %s", first.Code, first.Body)
	}
	e.must(200, "POST", "/automations/own.other/resume", nil)
	if again := pause("mine-1"); again.Code != 200 || again.Body.String() != first.Body.String() {
		t.Errorf("again: %d %s", again.Code, again.Body)
	}
	if got := e.pausedBy("own.other"); len(got) != 0 {
		t.Errorf("done a second time: paused by %v", got)
	}
	for name, key := range map[string]string{"empty": "", "too long": strings.Repeat("k", mostKey+1), "with a control": "a\x01b"} {
		if rec := pause(key); rec.Code != 400 {
			t.Errorf("a key %s: %d %s", name, rec.Code, rec.Body)
		}
	}
	e.must(200, "POST", "/automations/own.other/pause", nil)
	if got := e.pausedBy("own.other"); !slices.Equal(got, []string{"admin"}) || e.keys() != 1 {
		t.Errorf("paused by %v, %d keys", got, e.keys())
	}
}
