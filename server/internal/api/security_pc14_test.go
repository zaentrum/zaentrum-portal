package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
)

// ─── a stand-in for chino-api's lock routes ──────────────────────────────────

// fakeLock is chino-api's admin lock routes (P.C13): GET answers whether the
// account has a code and since when, DELETE clears it, 204 also when there is
// none. It keeps the codes' days by account, records every call as it came,
// and answers status in place of either where status is set; hang holds
// every call until its request is given up. Beside them it answers chino-api's
// public configuration, GET /api/config, or config in its place; those reads
// are kept apart from the calls.
type fakeLock struct {
	*httptest.Server
	mu     sync.Mutex
	set    map[string]time.Time
	status int
	body   string
	hang   bool
	calls  []lockCall

	config  *configAnswer
	configs []http.Header
}

// configAnswer is what the stand-in answers in place of its configuration.
type configAnswer struct {
	status int
	body   string
}

// chinoConfig is chino-api's configuration as its first release sends it.
const chinoConfig = `{"product":"chino","apiBase":"https://media.test/api","oidcIssuer":"https://media.test/auth/realms/zaentrum",` +
	`"oidcAudience":"","oidcEnabled":true,"oidcClientId":{"tv":"chino-tv","mobile":"chino-mobile","web":"chino-web"}}`

// lockCall is one call as chino-api saw it.
type lockCall struct {
	method, path string // path as sent, escapes kept
	header       http.Header
}

const lockPrefix = "/api/v1/admin/accounts/"

func newFakeLock(t *testing.T) *fakeLock {
	t.Helper()
	f := &fakeLock{set: map[string]time.Time{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if r.URL.Path == "/api/config" {
			f.configs = append(f.configs, r.Header.Clone())
			say := configAnswer{http.StatusOK, chinoConfig}
			if f.config != nil {
				say = *f.config
			}
			f.mu.Unlock()
			w.WriteHeader(say.status)
			_, _ = w.Write([]byte(say.body))
			return
		}
		f.calls = append(f.calls, lockCall{method: r.Method, path: r.URL.EscapedPath(), header: r.Header.Clone()})
		hang, status, body := f.hang, f.status, f.body
		f.mu.Unlock()
		if hang {
			<-r.Context().Done()
			return
		}
		if status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, lockPrefix)
		sub, isLock := strings.CutSuffix(rest, "/lock")
		if !ok || !isLock || sub == "" || strings.Contains(sub, "/") {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			at, has := f.set[sub]
			if !has {
				writeJSON(w, http.StatusOK, map[string]any{"set": false})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"set": true, "setAt": at.Format(time.RFC3339)})
		case http.MethodDelete:
			delete(f.set, sub)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// setCode gives the account sub a code, set at at.
func (f *fakeLock) setCode(sub string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set[sub] = at
}

func (f *fakeLock) hasCode(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.set[sub]
	return ok
}

func (f *fakeLock) seen() []lockCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// clears are the calls that clear a code, as they came.
func (f *fakeLock) clears() []lockCall {
	return slices.DeleteFunc(f.seen(), func(c lockCall) bool { return c.method != http.MethodDelete })
}

func (f *fakeLock) answer(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

func (f *fakeLock) answerConfig(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.config = &configAnswer{status, body}
}

// configReads are the reads of the configuration, as they came.
func (f *fakeLock) configReads() []http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.configs)
}

// lockEnv is the people's portal-api with chino-api's lock routes faked, and
// Mia, a capped user, whose tokens' subject is her account's id.
type lockEnv struct {
	*peopleEnv
	lock *fakeLock
	mia  string
}

const miaID = "user-mia"

// miaPortal and miaMedia are Mia, signed in to the portal and to chino.
var (
	miaPortal = authtest.Person("zaentrum-web", "mia", "zaentrum-user")
	miaMedia  = authtest.Person("chino-web", "mia", "zaentrum-user")
)

func newLockEnv(t *testing.T) *lockEnv {
	t.Helper()
	e := newPeopleEnv(t)
	f := newFakeLock(t)
	e.api.lock = chino.NewLock(f.URL)
	e.api.codes = newFakeCodes()
	t.Cleanup(e.api.codeRuns.Wait)
	mia := e.kc.Add(kctest.Seed{ID: miaID, Username: "mia", FirstName: "Mia", Roles: []string{kctest.UserRole}, MaxRating: "12"})
	return &lockEnv{peopleEnv: e, lock: f, mia: mia}
}

// person is GET /people/{id} as the admin, decoded.
func (e *lockEnv) person(id string) (int, map[string]any) {
	e.t.Helper()
	rec := e.do(adminPortal, http.MethodGet, "/api/portal/people/"+id, nil)
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		e.t.Fatalf("not JSON: %s", rec.Body)
	}
	return rec.Code, doc
}

func security(t *testing.T, doc map[string]any) (lock any, secondFactor map[string]any) {
	t.Helper()
	sec, ok := doc["security"].(map[string]any)
	if !ok {
		t.Fatalf("no security in %v", doc)
	}
	if _, has := sec["lock"]; !has {
		t.Fatalf("security without lock: %v", sec)
	}
	sf, _ := sec["secondFactor"].(map[string]any)
	return sec["lock"], sf
}

// ─── one person ──────────────────────────────────────────────────────────────

// P.C14: GET /people/{id} answers the person as the list has them, with
// security: whether a code is set and since when, as chino-api says it with
// the admin's own bearer, and which second factors the account has. Never a
// code, a hash, or a credential's id or data.
func TestPC14OnePersonWithTheirSecurity(t *testing.T) {
	e := newLockEnv(t)
	e.kc.AddCredential(e.mia, "password")
	otp := e.kc.AddCredential(e.mia, "otp")
	e.lock.setCode(e.mia, time.Date(2026, 11, 3, 18, 42, 0, 0, time.UTC))
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+e.mia+"/invite", nil); rec.Code != http.StatusCreated {
		t.Fatalf("invite: %d %s", rec.Code, rec.Body)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/portal/people/"+e.mia, nil)
	bearer := "Bearer " + e.iss.Token(t, adminPortal)
	req.Header.Set("Authorization", bearer)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var doc map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &doc)
	if doc["id"] != e.mia || doc["username"] != "mia" || doc["displayName"] != "Mia" || doc["role"] != "user" ||
		doc["maxRating"] != float64(12) || doc["enabled"] != true || doc["self"] != false {
		t.Errorf("the person: %v", doc)
	}
	if inv, _ := doc["invite"].(map[string]any); inv["status"] != "pending" || inv["token"] != nil {
		t.Errorf("the invite: %v", doc["invite"])
	}
	lock, sf := security(t, doc)
	if l, _ := lock.(map[string]any); l["set"] != true || l["setAt"] != "2026-11-03T18:42:00Z" {
		t.Errorf("lock: %v", lock)
	}
	if sf["set"] != true || !slices.Equal(anyStrings(sf["kinds"]), []string{"otp"}) {
		t.Errorf("second factor: %v", sf)
	}
	if body := rec.Body.String(); strings.Contains(body, otp) || strings.Count(body, "password") != 1 || !strings.Contains(body, `"password":{"set":true}`) || strings.Contains(body, "totp") {
		t.Errorf("the answer carries a credential's id or data: %s", body)
	}
	calls := e.lock.seen()
	if len(calls) != 1 || calls[0].method != http.MethodGet || calls[0].path != lockPrefix+e.mia+"/lock" {
		t.Fatalf("chino-api was asked %+v", calls)
	}
	if got := calls[0].header.Get("Authorization"); got != bearer {
		t.Errorf("chino-api was asked with %q, not the admin's own bearer", got)
	}
	if calls[0].header.Get(chino.DeletionHeader) != "" {
		t.Error("asking for a code carried the account deletion token")
	}

	// Without a code: set false and no day; without a second factor: set
	// false and no kinds. The admin's own page says self.
	e.lock.setCode(e.admin, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	_, doc = e.person(e.admin)
	if doc["self"] != true {
		t.Errorf("the admin's own page: %v", doc)
	}
	leo := e.add(map[string]any{"username": "leo", "displayName": "Leo", "role": "user"}).Person.ID
	_, doc = e.person(leo)
	lock, sf = security(t, doc)
	if l, _ := lock.(map[string]any); l["set"] != false || l["setAt"] != nil {
		t.Errorf("no code: %v", lock)
	}
	if sf["set"] != false || len(anyStrings(sf["kinds"])) != 0 || sf["kinds"] == nil {
		t.Errorf("no second factor: %v", sf)
	}
	if pw, _ := doc["security"].(map[string]any)["password"].(map[string]any); pw["set"] != false {
		t.Errorf("no password before the invite is used: %v", pw)
	}

	// Every kind of second factor is named, each once, in one order; a
	// password is none.
	e.kc.AddCredential(leo, "webauthn")
	e.kc.AddCredential(leo, "recovery-authn-codes")
	e.kc.AddCredential(leo, "otp")
	e.kc.AddCredential(leo, "otp")
	e.kc.AddCredential(leo, "webauthn-passwordless")
	e.kc.AddCredential(leo, "kerberos")
	_, doc = e.person(leo)
	if _, sf = security(t, doc); !slices.Equal(anyStrings(sf["kinds"]), []string{"otp", "webauthn", "webauthn-passwordless", "recovery-authn-codes"}) {
		t.Errorf("kinds: %v", sf["kinds"])
	}
}

func anyStrings(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// P.C14: where chino-api can't say whether a code is set — it refuses, is
// older than the lock, answers what is no answer, can't be reached, takes
// too long, or isn't configured — lock is null and the rest of the answer
// stands, so the tab says it couldn't ask and shows the rest.
func TestPC14TheLockIsNullWhereChinoAPIDoesNotSay(t *testing.T) {
	short := lockReadTimeout
	lockReadTimeout = 200 * time.Millisecond
	t.Cleanup(func() { lockReadTimeout = short })
	for name, setup := range map[string]func(e *lockEnv){
		"refuses":        func(e *lockEnv) { e.lock.answer(http.StatusForbidden, "forbidden") },
		"fails":          func(e *lockEnv) { e.lock.answer(http.StatusServiceUnavailable, "no database") },
		"older":          func(e *lockEnv) { e.lock.answer(http.StatusNotFound, "404 page not found") },
		"no answer":      func(e *lockEnv) { e.lock.answer(http.StatusOK, "<html>a proxy's page</html>") },
		"no set":         func(e *lockEnv) { e.lock.answer(http.StatusOK, `{"setAt":"2026-11-03T18:42:00Z"}`) },
		"unreachable":    func(e *lockEnv) { e.lock.Close() },
		"too slow":       func(e *lockEnv) { e.lock.mu.Lock(); e.lock.hang = true; e.lock.mu.Unlock() },
		"not configured": func(e *lockEnv) { e.api.lock = nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			e.kc.AddCredential(e.mia, "otp")
			e.lock.setCode(e.mia, time.Now())
			setup(e)
			code, doc := e.person(e.mia)
			if code != http.StatusOK {
				t.Fatalf("%d", code)
			}
			lock, sf := security(t, doc)
			if lock != nil {
				t.Errorf("lock: %v, want null", lock)
			}
			if doc["username"] != "mia" || sf["set"] != true {
				t.Errorf("the rest of the answer: %v", doc)
			}
		})
	}
}

// ─── clearing a code ─────────────────────────────────────────────────────────

// P.C14: DELETE /people/{id}/lock has chino-api clear the code, asked with
// the admin's own Authorization header — not a credential of portal-api's,
// not the account deletion token — and answers 204; asked again, it clears
// nothing more and answers 204 again. The log names the admin and the
// account, never a code.
func TestPC14AnAdminClearsACode(t *testing.T) {
	e := newLockEnv(t)
	logged := captureLog(t)
	e.lock.setCode(e.mia, time.Now())
	req := httptest.NewRequest(http.MethodDelete, "/api/portal/people/"+e.mia+"/lock", nil)
	bearer := "Bearer " + e.iss.Token(t, adminCLI)
	req.Header.Set("Authorization", bearer)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"id":"user-mia","cleared":true}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if e.lock.hasCode(e.mia) {
		t.Fatal("the code stays")
	}
	calls := e.lock.clears()
	if len(calls) != 1 || calls[0].path != lockPrefix+e.mia+"/lock" {
		t.Fatalf("chino-api was asked %+v", calls)
	}
	h := calls[0].header
	if h.Get("Authorization") != bearer {
		t.Errorf("chino-api was asked with %q, not the admin's own bearer", h.Get("Authorization"))
	}
	if h.Get(chino.DeletionHeader) != "" {
		t.Error("clearing a code carried the account deletion token")
	}
	if !strings.Contains(logged.String(), "people: user-admin cleared the code of the account "+e.mia) {
		t.Errorf("log: %s", logged)
	}
	if _, doc := e.person(e.mia); doc == nil {
		t.Fatal("no page after the clear")
	} else if lock, _ := security(t, doc); lock.(map[string]any)["set"] != false {
		t.Errorf("after the clear: %v", lock)
	}
	// Again: there is none, which the answer says, and nothing is cleared.
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/lock", nil); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"id":"user-mia","cleared":false}` {
		t.Errorf("again: %d %s", rec.Code, rec.Body)
	}
	if n := len(e.lock.clears()); n != 1 || strings.Count(logged.String(), " cleared the code") != 1 {
		t.Errorf("a code that was none was cleared: %d calls, log %s", n, logged)
	}
	if n := len(e.kc.CallsMatching("PUT")) + len(e.kc.CallsMatching("POST")) + len(e.kc.CallsMatching("DELETE")); n != 0 {
		t.Errorf("clearing a code wrote to the identity provider: %d writes", n)
	}
}

// P.C14: what chino-api does not do is said to the admin as 502, in a
// sentence; without chino-api to ask, 503.
func TestPC14ClearingACodeChinoAPIDidNotClear(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(e *lockEnv)
		code  int
		says  string
	}{
		"refuses":        {func(e *lockEnv) { e.lock.answer(http.StatusForbidden, "forbidden") }, http.StatusBadGateway, "chino-api did not clear Mia's code. Try again."},
		"fails":          {func(e *lockEnv) { e.lock.answer(http.StatusServiceUnavailable, "") }, http.StatusBadGateway, "chino-api did not clear Mia's code. Try again."},
		"unreachable":    {func(e *lockEnv) { e.lock.Close() }, http.StatusBadGateway, "chino-api did not clear Mia's code. Try again."},
		"older":          {func(e *lockEnv) { e.lock.answer(http.StatusNotFound, "") }, http.StatusBadGateway, chinoOlder},
		"not configured": {func(e *lockEnv) { e.api.lock = nil }, http.StatusServiceUnavailable, noChinoForLock},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			e.lock.setCode(e.mia, time.Now())
			c.setup(e)
			rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/lock", nil)
			if rec.Code != c.code || strings.TrimSpace(rec.Body.String()) != c.says {
				t.Errorf("%d %q, want %d %q", rec.Code, rec.Body, c.code, c.says)
			}
		})
	}
}

// ─── removing a second factor ────────────────────────────────────────────────

// P.C14: DELETE /people/{id}/second-factor removes every second factor of
// the account — an authenticator app, a security key, a passkey, recovery
// codes — and leaves its password and what is no second factor; it reads
// them back. Asked again, it answers that there was nothing to remove.
func TestPC14AnAdminRemovesASecondFactor(t *testing.T) {
	e := newLockEnv(t)
	logged := captureLog(t)
	for _, kind := range []string{"password", "otp", "webauthn", "webauthn-passwordless", "recovery-authn-codes", "kerberos"} {
		e.kc.AddCredential(e.mia, kind)
	}
	rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/second-factor", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := e.kc.CredentialTypes(e.mia); !slices.Equal(got, []string{"password", "kerberos"}) {
		t.Errorf("left: %v, want the password and what is no second factor", got)
	}
	if n := len(e.kc.CallsMatching("DELETE /users/" + e.mia + "/credentials/")); n != 4 {
		t.Errorf("%d deletions of a credential, want 4", n)
	}
	if !strings.Contains(logged.String(), "people: user-admin removed the second factor of the account "+e.mia+" (otp, webauthn, webauthn-passwordless, recovery-authn-codes)") {
		t.Errorf("log: %s", logged)
	}
	_, doc := e.person(e.mia)
	if _, sf := security(t, doc); sf["set"] != false {
		t.Errorf("after: %v", sf)
	}
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/second-factor", nil); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"id":"user-mia","removed":false,"kinds":[]}` {
		t.Errorf("again: %d %s", rec.Code, rec.Body)
	}
	if strings.Count(logged.String(), " removed the second factor") != 1 {
		t.Errorf("one that was none reads as removed: %s", logged)
	}
	if len(e.lock.seen()) != 1 {
		t.Errorf("removing a second factor asked chino-api: %+v", e.lock.seen())
	}
}

// P.C14: where the identity provider answers the removal and still lists a
// second factor, the admin is told so, 502, and nothing says it is gone.
func TestPC14ASecondFactorTheProviderKeeps(t *testing.T) {
	e := newLockEnv(t)
	e.kc.AddCredential(e.mia, "otp")
	e.kc.KeepCredentials = true
	rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/second-factor", nil)
	if rec.Code != http.StatusBadGateway || strings.TrimSpace(rec.Body.String()) != "The identity provider did not remove Mia's second factor. Try again." {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	e.kc.KeepCredentials = false
	e.kc.Fail = http.StatusInternalServerError
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/second-factor", nil); rec.Code != http.StatusBadGateway ||
		strings.Contains(rec.Body.String(), "java") {
		t.Errorf("the provider failing: %d %s", rec.Code, rec.Body)
	}
}

// P.C18: the two clearings from the CLI, each at the route the tab calls,
// asking first with the line of the tab's question, and the route takes the
// person by their username.
func TestPC18TheTwoClearingsAreDeclared(t *testing.T) {
	declared := map[string]Command{}
	for _, c := range ownDescriptor().Commands {
		declared[c.Name] = c
	}
	e := newLockEnv(t)
	e.lock.setCode(e.mia, time.Now())
	e.kc.AddCredential(e.mia, "otp")
	// The plan is told of the person's document, the answer of the clearing's:
	// each line shows for what its `when` names.
	for _, want := range []struct {
		name, path   string
		asks, prints []string
	}{
		{"people clear-code", "/people/username:{username}/lock",
			[]string{
				`security.lock.set is [true]: {displayName}'s account opens without a code on a shared device until {displayName} sets a new one.`,
				`security.lock.set is [false]: code: not set`,
				`security.lock unset: code: unknown`,
			},
			[]string{`cleared is [true]: {input.username}'s code cleared`, `cleared is [false]: code: not set`}},
		{"people remove-second-factor", "/people/username:{username}/second-factor",
			[]string{
				`security.secondFactor.set is [true]: {displayName} signs in with the password alone until {displayName} adds a second factor again.`,
				`security.secondFactor.set is [false]: second factor: off`,
			},
			[]string{`removed is [true]: {input.username}'s second factor removed`, `removed is [false]: second factor: off`}},
	} {
		c := declared[want.name]
		if c.Method != http.MethodDelete || c.Path != want.path || c.Role != "admin" || len(c.Params) != 1 || c.Params[0].Name != "username" {
			t.Errorf("%q: %+v", want.name, c)
			continue
		}
		var confirm struct {
			Plan struct {
				Path   string
				Output declaredLines
			}
		}
		if err := json.Unmarshal(c.Confirm, &confirm); err != nil {
			t.Fatal(err)
		}
		if p := confirm.Plan; p.Path != "/people/username:{username}" || !slices.Equal(p.Output.told(), want.asks) {
			t.Errorf("%q asks %q", want.name, p.Output.told())
		}
		var output declaredLines
		if err := json.Unmarshal(c.Output, &output); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(output.told(), want.prints) {
			t.Errorf("%q prints %q", want.name, output.told())
		}
		// Twice: the second time nothing is set, which is no failure either.
		path := "/api/portal" + strings.Replace(c.Path, "{username}", "mia", 1)
		for range 2 {
			if rec := e.do(adminPortal, c.Method, path, nil); rec.Code != http.StatusOK {
				t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
			}
		}
	}
	if e.lock.hasCode(e.mia) || len(e.kc.CredentialTypes(e.mia)) != 0 {
		t.Errorf("left: a code %v, credentials %v", e.lock.hasCode(e.mia), e.kc.CredentialTypes(e.mia))
	}
}

// P.C18: `zae portal people security` reads the person the security tab
// reads and prints, under the tab's headings and in its words, whether a code
// is set and since when, and whether a second factor is on. It asks nothing,
// and only an admin is answered.
func TestPC18PeopleSecuritySaysWhatTheTabSays(t *testing.T) {
	var cmd Command
	for _, c := range ownDescriptor().Commands {
		if c.Name == "people security" {
			cmd = c
		}
	}
	if cmd.Method != http.MethodGet || cmd.Path != "/people/username:{username}" || cmd.Role != "admin" || cmd.Confirm != nil ||
		len(cmd.Params) != 1 || cmd.Params[0].Name != "username" || !cmd.Params[0].Positional || !cmd.Params[0].Required {
		t.Fatalf("people security: %+v", cmd)
	}
	e := newLockEnv(t)
	path := "/api/portal" + strings.Replace(cmd.Path, "{username}", "mia", 1)
	says := func(want ...string) {
		t.Helper()
		rec := e.do(adminCLI, cmd.Method, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if got := fieldsSaid(t, cmd.Output, rec.Body.Bytes()); !slices.Equal(got, want) {
			t.Errorf("prints %q, want %q", got, want)
		}
	}

	says("account lock", "status: not set", "second factor", "status: off")

	e.lock.setCode(e.mia, time.Date(2026, 11, 3, 18, 42, 0, 0, time.UTC))
	for _, kind := range []string{"password", "recovery-authn-codes", "webauthn-passwordless", "webauthn", "otp"} {
		e.kc.AddCredential(e.mia, kind)
	}
	says("account lock", "status: set", "since: date 2026-11-03T18:42:00Z",
		"second factor", "status: authenticator app, passkey, recovery codes")

	// chino-api does not say: the code is unknown, the rest is as it is.
	e.lock.answer(http.StatusServiceUnavailable, "")
	says("account lock", "status: unknown", "second factor", "status: authenticator app, passkey, recovery codes")

	for _, claims := range []map[string]any{viewerPortal, adminMedia, miaMedia, addonSample} {
		if rec := e.do(claims, cmd.Method, path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%v: %d", claims["azp"], rec.Code)
		}
	}
}

// P.C18: a second factor of a kind without a word of its own reads “on”, as
// on the tab.
func TestPC18AKindWithoutAWordReadsOn(t *testing.T) {
	for want, f := range map[string]people.SecondFactor{
		"off":     {Kinds: []string{}},
		"on":      {Set: true, Kinds: []string{"a-new-kind"}},
		"passkey": {Set: true, Kinds: []string{"webauthn", "a-new-kind"}},
	} {
		if got := secondFactorText(f); got != want {
			t.Errorf("%v: %q, want %q", f.Kinds, got, want)
		}
	}
}

// fieldsSaid is an answer as a declared output of sections of fields has zae
// print it: each title, then "label: value" for each field whose `when`
// holds. A date stands as "date " and the time the answer holds, as zae
// writes it in its own machine's zone.
func fieldsSaid(t *testing.T, output json.RawMessage, answer []byte) []string {
	t.Helper()
	var o struct {
		Sections []struct {
			Title  string
			Fields []struct {
				Label, Path, Format string
				Values              map[string]string
				When                *struct {
					Path string
					Set  bool
				}
			}
		}
	}
	var v any
	if err := json.Unmarshal(output, &o); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(answer, &v); err != nil {
		t.Fatal(err)
	}
	at := func(path string) string {
		x := v
		for _, k := range strings.Split(path, ".") {
			m, _ := x.(map[string]any)
			x = m[k]
		}
		if x == nil {
			return "null"
		}
		return fmt.Sprint(x)
	}
	var out []string
	for _, s := range o.Sections {
		out = append(out, s.Title)
		for _, f := range s.Fields {
			if f.When != nil && (at(f.When.Path) != "null") != f.When.Set {
				continue
			}
			value := at(f.Path)
			if words, ok := f.Values[value]; ok {
				value = words
			} else if f.Format == "date" {
				value = "date " + value
			}
			out = append(out, f.Label+": "+value)
		}
	}
	return out
}

// declaredLines are a command's output lines as the descriptor carries them.
type declaredLines struct {
	Lines []struct {
		Text string
		When struct {
			Path string
			Is   []any
			Set  *bool
		}
	}
}

// told is each line behind the condition it shows under.
func (d declaredLines) told() []string {
	var out []string
	for _, l := range d.Lines {
		when := fmt.Sprintf("%s is %v", l.When.Path, l.When.Is)
		if l.When.Set != nil && !*l.When.Set {
			when = l.When.Path + " unset"
		}
		out = append(out, when+": "+l.Text)
	}
	return out
}

// P.C14: a removal that stopped part way is no removal to the admin, and the
// log still names who took away what is gone.
func TestPC14ARemovalThatStoppedPartWayIsLogged(t *testing.T) {
	e := newLockEnv(t)
	e.kc.AddCredential(e.mia, "otp")
	e.kc.AddCredential(e.mia, "webauthn")
	e.kc.FailCredential = "webauthn"
	logged := captureLog(t)
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/second-factor", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("%d %s, want 502", rec.Code, rec.Body)
	}
	if got := e.kc.CredentialTypes(e.mia); !slices.Equal(got, []string{"webauthn"}) {
		t.Fatalf("left: %v", got)
	}
	if !strings.Contains(logged.String(), "people: user-admin removed a part of the second factor of the account "+e.mia+" (otp)") {
		t.Errorf("log: %s", logged)
	}
	if strings.Contains(logged.String(), "removed the second factor") {
		t.Errorf("the log says it is gone: %s", logged)
	}
	_, doc := e.person(e.mia)
	if _, sf := security(t, doc); sf["set"] != true || !slices.Equal(anyStrings(sf["kinds"]), []string{"webauthn"}) {
		t.Errorf("after: %v", sf)
	}
}

// P.C14: the log names the account and the admin by their ids, never by a
// username, whether chino-api and the identity provider do as asked or not.
func TestPC14TheLogNamesAccountsByID(t *testing.T) {
	e := newLockEnv(t)
	id := e.kc.Add(kctest.Seed{ID: "account-17", Username: "leopold", FirstName: "Leopold", Roles: []string{kctest.UserRole}})
	e.kc.AddCredential(id, "otp")
	logged := captureLog(t)
	ask := func(method, path string, status int) {
		t.Helper()
		if rec := e.do(adminPortal, method, "/api/portal/people/"+id+path, nil); rec.Code != status {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, status)
		}
	}
	e.lock.answer(http.StatusServiceUnavailable, "")
	ask(http.MethodGet, "", http.StatusOK)
	ask(http.MethodDelete, "/lock", http.StatusBadGateway)
	e.lock.answer(http.StatusNotFound, "")
	ask(http.MethodDelete, "/lock", http.StatusBadGateway)
	e.lock.answer(0, "")
	e.lock.setCode(id, time.Now())
	ask(http.MethodDelete, "/lock", http.StatusOK)
	ask(http.MethodDelete, "/lock", http.StatusOK)
	e.kc.KeepCredentials = true
	ask(http.MethodDelete, "/second-factor", http.StatusBadGateway)
	e.kc.KeepCredentials = false
	ask(http.MethodDelete, "/second-factor", http.StatusOK)
	ask(http.MethodDelete, "/second-factor", http.StatusOK)
	e.api.codeRuns.Wait()

	said := logged.String()
	for _, want := range []string{
		"people: chino-api did not say whether the account account-17 has a code",
		"people: chino-api did not clear the code of the account account-17 for user-admin:",
		"people: user-admin asked to clear the code of the account account-17: chino-api has no lock route",
		"people: user-admin cleared the code of the account account-17",
		"people: user-admin asked to clear the code of the account account-17: it had none",
		"people: user-admin asked to remove the second factor of the account account-17: it had none",
		"people: the identity provider kept a second factor: otp, of the account account-17, for user-admin",
		"people: user-admin removed the second factor of the account account-17 (otp)",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in the log: %s", want, said)
		}
	}
	if strings.Contains(strings.ToLower(said), "leopold") || strings.Contains(said, "admin (") || strings.Contains(said, "people: admin ") {
		t.Errorf("a username in the log: %s", said)
	}
}

// ─── who may ─────────────────────────────────────────────────────────────────

// pc14Routes are the three routes, for the account id.
func pc14Routes(id string) []struct{ method, path string } {
	return []struct{ method, path string }{
		{http.MethodGet, "/api/portal/people/" + id},
		{http.MethodDelete, "/api/portal/people/" + id + "/lock"},
		{http.MethodDelete, "/api/portal/people/" + id + "/second-factor"},
	}
}

// P.C14: what a stolen token can do here. The three routes take the admin
// role on a token of the portal's own clients alone. A token of an app — the
// person's own, or an admin's from chino — is refused, on the person's own
// account too; so is an addon's service account, a token in the address, an
// expired one and one of another issuer. A refusal reads no account and asks
// chino-api nothing, so it says the same, in the same time, for an account
// that exists and one that doesn't.
func TestPC14WhatAStolenTokenCanAndCannotDo(t *testing.T) {
	e := newLockEnv(t)
	e.kc.AddCredential(e.mia, "otp")
	e.lock.setCode(e.mia, time.Now())
	other := authtest.New(t)
	expired := map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}
	for k, v := range adminPortal {
		expired[k] = v
	}
	kcBefore, lockBefore := len(e.kc.CallsMatching("")), len(e.lock.seen())
	send := func(method, target string, header string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	bearer := func(claims map[string]any) string { return "Bearer " + e.iss.Token(t, claims) }
	callers := []struct {
		name          string
		header, query string
		code          int
	}{
		{"no bearer", "", "", http.StatusUnauthorized},
		{"Mia's own app token", bearer(miaMedia), "", http.StatusForbidden},
		{"Mia through the portal", bearer(miaPortal), "", http.StatusForbidden},
		{"a viewer through the portal", bearer(viewerPortal), "", http.StatusForbidden},
		{"an admin's app token", bearer(adminMedia), "", http.StatusForbidden},
		{"an addon's service account", bearer(addonSample), "", http.StatusForbidden},
		{"an admin's token in the address", "", "?access_token=" + e.iss.Token(t, adminPortal), http.StatusUnauthorized},
		{"an expired admin token", bearer(expired), "", http.StatusUnauthorized},
		{"an admin token of another issuer", "Bearer " + other.Token(t, adminPortal), "", http.StatusUnauthorized},
		{"an admin token not as a bearer", "Basic " + e.iss.Token(t, adminPortal), "", http.StatusUnauthorized},
	}
	known, unknown := pc14Routes(e.mia), pc14Routes("no-such-account")
	for _, c := range callers {
		for j := range known {
			ofMia := send(known[j].method, known[j].path+c.query, c.header)
			ofNone := send(unknown[j].method, unknown[j].path+c.query, c.header)
			if ofMia.Code != c.code || ofNone.Code != c.code {
				t.Errorf("%s: %s %s = %d, and for no account %d, want %d", c.name, known[j].method, known[j].path, ofMia.Code, ofNone.Code, c.code)
			}
			if ofMia.Body.String() != ofNone.Body.String() {
				t.Errorf("%s: %s answers %q for an account and %q for none", c.name, known[j].method, ofMia.Body, ofNone.Body)
			}
		}
	}
	if n := len(e.kc.CallsMatching("")) - kcBefore; n != 0 {
		t.Errorf("refused callers made %d calls to the identity provider", n)
	}
	if n := len(e.lock.seen()) - lockBefore; n != 0 {
		t.Errorf("refused callers made %d calls to chino-api", n)
	}
	if !e.lock.hasCode(e.mia) || !slices.Contains(e.kc.CredentialTypes(e.mia), "otp") {
		t.Fatal("a refused caller changed Mia's code or second factor")
	}
	// The admin through the CLI may: the command line has the routes.
	for _, rt := range pc14Routes(e.mia) {
		if rec := e.do(adminCLI, rt.method, rt.path, nil); rec.Code/100 != 2 {
			t.Errorf("the admin through the CLI: %s %s = %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
}

// P.C14: an account that is not a person's — unknown, one of the platform's
// own, an id that would leave its segment, a username nobody has (P.C17) — is
// 404, in the same words on each route, and costs no call
// to chino-api: no route answers more of an account than that it is none.
func TestPC14AnAccountThatIsNoPersonsIs404(t *testing.T) {
	e := newLockEnv(t)
	verify := e.kc.UserByName("zaentrum-verify")
	e.lock.setCode(verify, time.Now())
	e.kc.AddCredential(verify, "otp")
	for _, id := range []string{"no-such-account", verify, "..", ".", "username:alex", "username:zaentrum-verify", "user-mia%2F..%2Fuser-admin", "%2E%2E"} {
		for _, rt := range pc14Routes(id) {
			rec := e.do(adminPortal, rt.method, rt.path, nil)
			if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != "No such person." {
				t.Errorf("%s %s: %d %q", rt.method, rt.path, rec.Code, rec.Body)
			}
		}
	}
	if calls := e.lock.seen(); len(calls) != 0 {
		t.Errorf("chino-api was asked of accounts that are no person's: %+v", calls)
	}
	if !e.lock.hasCode(verify) || !slices.Contains(e.kc.CredentialTypes(verify), "otp") {
		t.Error("the platform's own account was changed")
	}
}

// P.C14: an admin does not remove their own second factor here — another
// admin can — nor that of an account that administers the identity
// provider, which is changed in its console: 409, and no credential is
// touched. Their own code, and that account's, an admin may clear: the code
// is chino-api's, not the identity provider's.
func TestPC14AnAdminActingOnThemselves(t *testing.T) {
	e := newLockEnv(t)
	for _, id := range []string{e.admin, e.owner} {
		e.kc.AddCredential(id, "password")
		e.kc.AddCredential(id, "otp")
		e.lock.setCode(id, time.Now())
	}
	for name, c := range map[string]struct {
		id, says string
	}{
		"their own":                     {e.admin, "Your own second factor is changed under sign-in and security, not here."},
		"the identity provider's admin": {e.owner, "Zaentrum Administrator administers Keycloak itself: change this account in Keycloak's admin console."},
	} {
		rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+c.id+"/second-factor", nil)
		if rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != c.says {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body)
		}
	}
	if n := len(e.kc.CallsMatching("DELETE")); n != 0 {
		t.Errorf("%d deletions at the identity provider", n)
	}
	for _, id := range []string{e.admin, e.owner} {
		if !slices.Equal(e.kc.CredentialTypes(id), []string{"password", "otp"}) {
			t.Errorf("%s: %v", id, e.kc.CredentialTypes(id))
		}
		if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+id+"/lock", nil); rec.Code != http.StatusOK {
			t.Errorf("clearing the code of %s: %d %s", id, rec.Code, rec.Body)
		}
		if e.lock.hasCode(id) {
			t.Errorf("the code of %s stays", id)
		}
	}
	// Another admin removes the first one's second factor.
	lukas := e.add(map[string]any{"username": "lukas", "displayName": "Lukas", "role": "admin"}).Person.ID
	lukasClaims := authtest.Person("zaentrum-web", "lukas", "zaentrum-admin", "zaentrum-user")
	lukasClaims["sub"] = lukas
	if rec := e.do(lukasClaims, http.MethodDelete, "/api/portal/people/"+e.admin+"/second-factor", nil); rec.Code != http.StatusOK {
		t.Errorf("another admin: %d %s", rec.Code, rec.Body)
	}
	if !slices.Equal(e.kc.CredentialTypes(e.admin), []string{"password"}) {
		t.Errorf("after another admin: %v", e.kc.CredentialTypes(e.admin))
	}
}

// ─── an outside identity provider ────────────────────────────────────────────

// P.C14: with an outside identity provider there is no people page, and a
// code is cleared from the command line with the admin's bearer: the id is
// the account's subject, passed to chino-api as one segment, escaped. A
// username is refused, as portal-api knows none there; an id that would
// leave its segment is no account's. The person and their second factor are
// the provider's, refused as every people route refuses there.
func TestPC14ClearingACodeWithAnOutsideIdentityProvider(t *testing.T) {
	e := newLockEnv(t)
	e.api.people = nil
	sub := "idp|5f3c9a"
	e.lock.setCode(sub, time.Now())
	rec := e.do(adminCLI, http.MethodDelete, "/api/portal/people/"+sub+"/lock", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if e.lock.hasCode(sub) {
		t.Error("the code stays")
	}
	if calls := e.lock.clears(); len(calls) != 1 || calls[0].path != lockPrefix+"idp%7C5f3c9a/lock" {
		t.Errorf("chino-api was asked %+v", calls)
	}
	e.lock.setCode(e.mia, time.Now())
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/lock", nil); rec.Code != http.StatusOK {
		t.Errorf("through the portal: %d %s", rec.Code, rec.Body)
	}

	rec = e.do(adminCLI, http.MethodDelete, "/api/portal/people/username:mia/lock", nil)
	if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != usernameNoID {
		t.Errorf("a username: %d %q", rec.Code, rec.Body)
	}
	for _, id := range []string{"..", ".", "a%2F..%2Fdata", "%2E%2E", "a%5Cb", "a%20b", strings.Repeat("a", 256)} {
		if rec := e.do(adminCLI, http.MethodDelete, "/api/portal/people/"+id+"/lock", nil); rec.Code != http.StatusNotFound {
			t.Errorf("%q: %d %s", id, rec.Code, rec.Body)
		}
	}
	for _, rt := range pc14Routes(e.mia) {
		if rt.path == "/api/portal/people/"+e.mia+"/lock" {
			continue
		}
		rec := e.do(adminCLI, rt.method, rt.path, nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "People live in your identity provider") {
			t.Errorf("%s %s: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	for _, claims := range []map[string]any{viewerPortal, adminMedia, miaMedia, addonSample} {
		if rec := e.do(claims, http.MethodDelete, "/api/portal/people/"+sub+"/lock", nil); rec.Code != http.StatusForbidden {
			t.Errorf("%v: %d", claims["azp"], rec.Code)
		}
	}
	if calls := e.lock.clears(); len(calls) != 2 {
		t.Errorf("chino-api was asked %d times, want the two clears: %+v", len(calls), calls)
	}

	// Without the people client's secret the people routes are not set up,
	// these three too, and chino-api is not asked.
	e = newLockEnv(t)
	e.lock.setCode(e.mia, time.Now())
	e.api.people = people.New(keycloak.New(keycloak.Config{URL: e.kc.Base(), Realm: "zaentrum", ClientID: "zaentrum-people"}), "zaentrum-admin", "zaentrum-user", nil)
	for _, rt := range pc14Routes(e.mia) {
		if rec := e.do(adminPortal, rt.method, rt.path, nil); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Secret zaentrum-people") {
			t.Errorf("no secret: %s %s: %d %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	if len(e.lock.seen()) != 0 || !e.lock.hasCode(e.mia) {
		t.Error("without the people client's secret chino-api was asked")
	}
}

// P.C14: a subject passed on to chino-api stays in its one segment.
func TestPC14ASubjectStaysInItsSegment(t *testing.T) {
	for sub, ok := range map[string]bool{
		"0b9e6c1e-2b4a-4f61-9a43-0d6f3f2a8e10": true, "idp|5f3c9a": true, "oauth2:1234": true, "a.b_c-d~e": true,
		"": false, ".": false, "..": false, "a/b": false, `a\b`: false, "a%2Fb": false, "a?b": false, "a#b": false,
		"a b": false, "a\tb": false, "ä": false, "a\x7f": false, strings.Repeat("a", 256): false, strings.Repeat("a", 255): true,
	} {
		if validSubject(sub) != ok {
			t.Errorf("validSubject(%q) = %v, want %v", sub, !ok, ok)
		}
	}
}

// P.C14: an account that administers the identity provider is found by its
// effective roles of realm-management — given directly, through a group or
// through a composite role — and each rule that keeps such an account to
// the provider's console holds for all three: its second factor, a change,
// a deletion, an invite link, and the list says "keycloak". An account that
// holds none is a person the page changes.
func TestPC14AnAccountThatAdministersTheProviderIsFoundByItsEffectiveRoles(t *testing.T) {
	e := newLockEnv(t)
	e.kc.Composite("platform-owner", "manage-realm")
	managed := map[string]string{
		"directly":            e.kc.Add(kctest.Seed{Username: "direct", FirstName: "Dora", Roles: []string{kctest.UserRole}, RealmManagement: []string{"realm-admin"}}),
		"through a group":     e.kc.Add(kctest.Seed{Username: "grouped", FirstName: "Greta", Roles: []string{kctest.UserRole}, GroupRealmManagement: []string{"manage-users"}}),
		"through a composite": e.kc.Add(kctest.Seed{Username: "composed", FirstName: "Carla", Roles: []string{kctest.UserRole, "platform-owner"}}),
	}
	for name, id := range managed {
		e.kc.AddCredential(id, "otp")
		for what, rec := range map[string]*httptest.ResponseRecorder{
			"remove second factor": e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+id+"/second-factor", nil),
			"change":               e.patch(adminPortal, id, map[string]any{"displayName": "Someone"}),
			"delete":               e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+id, nil),
			"invite":               e.do(adminPortal, http.MethodPost, "/api/portal/people/"+id+"/invite", nil),
		} {
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "administers Keycloak itself") {
				t.Errorf("%s, %s: %d %s", name, what, rec.Code, rec.Body)
			}
		}
		if _, doc := e.person(id); doc["managed"] != "keycloak" {
			t.Errorf("%s: the page reads %v", name, doc["managed"])
		}
		if !slices.Equal(e.kc.CredentialTypes(id), []string{"otp"}) || e.kc.User(id) == nil {
			t.Errorf("%s: the account was changed", name)
		}
	}
	if n := len(e.kc.CallsMatching("DELETE")) + len(e.kc.CallsMatching("PUT")); n != 0 {
		t.Errorf("%d writes to accounts that administer the provider", n)
	}
	e.kc.AddCredential(e.mia, "otp")
	if _, doc := e.person(e.mia); doc["managed"] != nil {
		t.Errorf("Mia, who holds none, reads %v", doc["managed"])
	}
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia+"/second-factor", nil); rec.Code != http.StatusOK {
		t.Errorf("Mia: %d %s", rec.Code, rec.Body)
	}
}

// P.C14: after the lookup every rule and every call uses the id the identity
// provider answered, however the request spelled it: the admin's own
// account in other letters is still their own, the credentials and
// chino-api are asked of the account as kept.
func TestPC14TheIDTheProviderAnsweredIsUsed(t *testing.T) {
	e := newLockEnv(t)
	e.kc.CaseInsensitiveIDs = true
	e.kc.AddCredential(e.admin, "otp")
	e.kc.AddCredential(e.mia, "otp")
	e.lock.setCode(e.mia, time.Now())

	rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/USER-ADMIN/second-factor", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Your own second factor") {
		t.Errorf("the admin's own account in other letters: %d %s", rec.Code, rec.Body)
	}
	if !slices.Equal(e.kc.CredentialTypes(e.admin), []string{"otp"}) {
		t.Error("the admin's own second factor went")
	}

	code, doc := e.person("USER-MIA")
	if code != http.StatusOK || doc["id"] != e.mia {
		t.Fatalf("GET in other letters: %d %v", code, doc)
	}
	if lock, _ := security(t, doc); lock == nil || lock.(map[string]any)["set"] != true {
		t.Errorf("the lock read in other letters: %v", lock)
	}
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/USER-MIA/lock", nil); rec.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body)
	}
	if e.lock.hasCode(e.mia) {
		t.Error("the code of the account as kept stays")
	}
	for _, c := range e.lock.seen() {
		if c.path != lockPrefix+e.mia+"/lock" {
			t.Errorf("chino-api was asked of %s", c.path)
		}
	}
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/USER-MIA/second-factor", nil); rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if len(e.kc.CredentialTypes(e.mia)) != 0 {
		t.Errorf("left: %v", e.kc.CredentialTypes(e.mia))
	}
	for _, c := range e.kc.CallsMatching("") {
		if strings.Contains(c, "/credentials") && !strings.Contains(c, "/users/"+e.mia+"/") && !strings.Contains(c, "/users/"+e.admin+"/") {
			t.Errorf("a credential call not of the account as kept: %s", c)
		}
	}
}
