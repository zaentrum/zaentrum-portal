package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
)

// fromChinoAPI is what chino-api asks with the account deletion token, and
// with claims' bearer where there are any.
func (e *lockEnv) fromChinoAPI(method, path string, claims map[string]any) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set(chino.DeletionHeader, deletionToken)
	if claims != nil {
		req.Header.Set("Authorization", "Bearer "+e.iss.Token(e.t, claims))
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// ownBearer is the claims of the account id's own sign-in.
func ownBearer(id, username string) map[string]any {
	claims := authtest.Person("chino-web", username, "zaentrum-user")
	claims["sub"] = id
	return claims
}

// saysOf has the identity provider answer each read, or each deletion, of
// the account id with status and body.
func (e *lockEnv) saysOf(id, method string, status int, body string) {
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != method || !strings.HasSuffix(r.URL.Path, "/users/"+id) {
			return false
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return true
	})
}

// zaentrum/chino-api#64: chino-api is told that an account is gone, or
// there, only where the identity provider says it for certain; else it is
// told nothing.
func TestWhetherAnAccountIsGone(t *testing.T) {
	const noRealm = `{"error":"Realm not found.  Did you type in a bad URL?"}`
	hidden := func(e *lockEnv) string { return e.kc.UserByName("zaentrum-verify") }
	mia := func(e *lockEnv) string { return e.mia }
	for name, c := range map[string]struct {
		who   func(e *lockEnv) string
		set   func(e *lockEnv)
		code  int
		state string
	}{
		"there":                  {who: mia, code: 200, state: "there"},
		"hidden, and there":      {who: hidden, code: 200, state: "there"},
		"gone":                   {who: func(*lockEnv) string { return "deleted-account" }, code: 200, state: "gone"},
		"no id of an account":    {who: func(*lockEnv) string { return "a%20b" }, code: 503},
		"a 404 page":             {who: mia, set: func(e *lockEnv) { e.saysOf(e.mia, "GET", 404, "404 page not found") }, code: 503},
		"no such realm":          {who: mia, set: func(e *lockEnv) { e.saysOf(e.mia, "GET", 404, noRealm) }, code: 503},
		"a 200 without the id":   {who: mia, set: func(e *lockEnv) { e.saysOf(e.mia, "GET", 200, "{}") }, code: 502},
		"a 500 for this account": {who: mia, set: func(e *lockEnv) { e.saysOf(e.mia, "GET", 500, "") }, code: 502},
		"a 503":                  {who: mia, set: func(e *lockEnv) { e.saysOf(e.mia, "GET", 503, "") }, code: 503},
		"an outside provider":    {who: mia, set: func(e *lockEnv) { e.api.people = nil }, code: 503},
		"no token set up":        {who: mia, set: func(e *lockEnv) { e.api.cfg.AccountDeletionToken = "" }, code: 503},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			sub := c.who(e)
			if c.set != nil {
				c.set(e)
			}
			rec := e.fromChinoAPI(http.MethodGet, "/api/portal/accounts/"+sub, nil)
			var said map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &said)
			if rec.Code != c.code {
				t.Fatalf("%d %s, want %d", rec.Code, rec.Body, c.code)
			}
			if c.state == "" {
				if said["state"] != nil {
					t.Errorf("a state where it can't be told: %s", rec.Body)
				}
				return
			}
			if said["state"] != c.state || said["account"] != sub {
				t.Errorf("%s, want %s of %s", rec.Body, c.state, sub)
			}
		})
	}

	// The deletion token alone opens it: no admin's sign-in does.
	e := newLockEnv(t)
	if rec := e.do(adminPortal, http.MethodGet, "/api/portal/accounts/"+e.mia, nil); rec.Code != http.StatusForbidden {
		t.Errorf("an admin without the token: %d %s", rec.Code, rec.Body)
	}
}

// zaentrum/chino-api#64: a person's own deletion answers that their account
// is gone, on which chino-api deletes their data, never on a 404 of the
// identity provider that does not say so, nor for an account the People page
// hides.
func TestAnOwnDeletionSaysGoneOnlyOfAnAccountThatIs(t *testing.T) {
	const wrong404 = "404 page not found"
	for name, c := range map[string]struct {
		set  func(e *lockEnv)
		code int
	}{
		"the read answered a wrong 404":     {func(e *lockEnv) { e.saysOf(e.mia, "GET", 404, wrong404) }, http.StatusServiceUnavailable},
		"the deletion answered a wrong 404": {func(e *lockEnv) { e.saysOf(e.mia, "DELETE", 404, wrong404) }, http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			c.set(e)
			if rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia")); rec.Code != c.code || strings.Contains(rec.Body.String(), "gone") {
				t.Errorf("%d %s, want %d", rec.Code, rec.Body, c.code)
			}
			if e.kc.User(e.mia) == nil {
				t.Error("the account went")
			}
		})
	}

	// One of the platform's own accounts: refused, and there.
	e := newLockEnv(t)
	verify := e.kc.UserByName("zaentrum-verify")
	if rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(verify, "zaentrum-verify")); rec.Code != http.StatusConflict || e.kc.User(verify) == nil {
		t.Errorf("a hidden account: %d %s, want 409", rec.Code, rec.Body)
	}

	// Deleted by someone else between the look and the deletion: gone.
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/users/"+e.mia) {
			e.kc.Config.Handler.ServeHTTP(httptest.NewRecorder(), r.Clone(r.Context()))
		}
		return false
	})
	if rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia")); rec.Code != http.StatusNoContent {
		t.Errorf("gone in between: %d %s, want 204", rec.Code, rec.Body)
	}
	if rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia")); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"gone"`) {
		t.Errorf("gone already: %d %s, want 404 gone", rec.Code, rec.Body)
	}
}
