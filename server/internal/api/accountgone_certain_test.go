package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
)

// The hard cases of zaentrum/chino-api#64: what portal-api says of an account
// takes the person's data, so it says gone, or deleted, only of one that is.

// A 2xx for the deletion may come of something in front of the identity
// provider: the account is there, and neither its own deletion nor an
// admin's says otherwise.
func TestADeletionAnswered2xxIsNotYetAnAccountGone(t *testing.T) {
	for name, says := range map[string]struct {
		status int
		body   string
	}{
		"a 200 page":     {http.StatusOK, "<html>maintenance</html>"},
		"an empty 200":   {http.StatusOK, ""},
		"a 202":          {http.StatusAccepted, ""},
		"a 204":          {http.StatusNoContent, ""},
		"a wrong 404":    {http.StatusNotFound, "404 page not found"},
		"a 404 in words": {http.StatusNotFound, `{"error":"User not found"}`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			if rec := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+e.mia+"/invite", nil); rec.Code != http.StatusCreated {
				t.Fatalf("invite: %d %s", rec.Code, rec.Body)
			}
			e.saysOf(e.mia, http.MethodDelete, says.status, says.body)
			own := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia"))
			if own.Code != http.StatusServiceUnavailable || strings.Contains(own.Body.String(), "gone") {
				t.Errorf("the person's own: %d %s, want 503", own.Code, own.Body)
			}
			if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia, nil); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("an admin's: %d %s, want 503", rec.Code, rec.Body)
			}
			if n := len(e.chino.undos()); n != 1 {
				t.Errorf("an admin's: chino-api was asked %d times to undo its deletion, want once: the person stays", n)
			}
			if inv, _ := e.invites.LatestInvites(t.Context()); e.kc.User(e.mia) == nil || len(inv) != 1 {
				t.Errorf("there: %v, invites %v", e.kc.User(e.mia) != nil, inv)
			}
		})
	}
}

// An account that went, of which the identity provider then does not tell, is
// not said to be deleted; chino-api asks again and is told.
func TestADeletionThatCannotBeConfirmed(t *testing.T) {
	e := newLockEnv(t)
	var deleted, mended atomic.Bool
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/users/"+e.mia) {
			return false
		}
		if r.Method == http.MethodDelete {
			deleted.Store(true)
			return false
		}
		if deleted.Load() && !mended.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		return false
	})
	own := func() *httptest.ResponseRecorder {
		return e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia"))
	}
	if rec := own(); rec.Code != http.StatusServiceUnavailable || e.kc.User(e.mia) != nil {
		t.Errorf("not confirmed: %d %s, want 503", rec.Code, rec.Body)
	}
	mended.Store(true)
	if rec := own(); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"gone"`) {
		t.Errorf("asked again: %d %s, want 404 gone", rec.Code, rec.Body)
	}
}

// Where people sign in to another realm than the managed one, an account that
// is there is unknown to the managed one: neither route calls it gone. An
// issuer the platform gives itself, by name or address, on http or https,
// names the managed realm.
func TestAnAccountOfAnotherRealmIsNotGone(t *testing.T) {
	for issuer, managed := range map[string]bool{
		"https://media.example.org/auth/realms/zaentrum":      true,
		"https://media.example.org:8443/auth/realms/zaentrum": true,
		"https://sso.example.org/realms/zaentrum":             true,
		"http://192.0.2.10/auth/realms/zaentrum":              true,
		"http://zaentrum.localhost/auth/realms/zaentrum/":     true,
		"https://sso.example.org/realms/household":            false,
		"https://sso.example.org/realms/zaentrum-old":         false,
		"https://sso.example.org/realms/zaentrum/more":        false,
		"https://id.example.org":                              false,
		"":                                                    false,
	} {
		t.Run(issuer, func(t *testing.T) {
			e := newLockEnv(t)
			logged := captureLog(t)
			e.api.cfg.PeopleRealm, e.api.cfg.OIDCIssuer = "zaentrum", issuer
			look := e.fromChinoAPI(http.MethodGet, "/api/portal/accounts/of-another-realm", nil)
			own := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer("of-another-realm", "somebody"))
			if managed {
				if look.Code != http.StatusOK || own.Code != http.StatusNotFound {
					t.Errorf("managed: %d %s and %d %s, want 200 and 404", look.Code, look.Body, own.Code, own.Body)
				}
				return
			}
			for _, rec := range []*httptest.ResponseRecorder{look, own} {
				if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "gone") {
					t.Errorf("%d %s, want 503", rec.Code, rec.Body)
				}
			}
			if n := strings.Count(logged.String(), "the realm managed here is"); n != 2 {
				t.Errorf("%d lines in the log, want one for each: %s", n, logged)
			}
		})
	}
}

// What is kept here of an account goes with it, also where it was gone when
// its own deletion came: a deletion before may have stopped in between.
func TestAnAccountGoneAlreadyLeavesNoInvite(t *testing.T) {
	e := newLockEnv(t)
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+e.mia+"/invite", nil); rec.Code != http.StatusCreated {
		t.Fatalf("invite: %d %s", rec.Code, rec.Body)
	}
	if err := e.api.people.Keycloak().Delete(t.Context(), e.mia); err != nil {
		t.Fatal(err)
	}
	if rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia")); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"gone"`) {
		t.Errorf("%d %s, want 404 gone", rec.Code, rec.Body)
	}
	if inv, _ := e.invites.LatestInvites(t.Context()); len(inv) != 0 {
		t.Errorf("invites stay: %v", inv)
	}
}

// Anybody can call without the token: that fills no log. And an id in the
// path writes no line of its own.
func TestTheLogOfTheLookAtAnAccount(t *testing.T) {
	e := newLockEnv(t)
	logged := captureLog(t)
	for range 20 {
		if rec := e.do(nil, http.MethodGet, "/api/portal/accounts/"+e.mia, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("without the token: %d %s", rec.Code, rec.Body)
		}
	}
	if n := strings.Count(logged.String(), "without the deletion token"); n != 1 {
		t.Errorf("%d lines for 20 calls without a sign-in, want 1: %s", n, logged)
	}
	e.fromChinoAPI(http.MethodGet, "/api/portal/accounts/a%0aforged", nil)
	if strings.Contains(logged.String(), "\nforged") {
		t.Errorf("the id wrote a line of its own: %s", logged)
	}
}

// No spelling of the path, method or header opens the look without the token,
// nothing differs then between an account and none, and the token alone opens
// nothing else.
func TestOnlyTheTokenOpensTheLookAtAnAccount(t *testing.T) {
	e := newLockEnv(t)
	for _, path := range []string{"/api/portal/accounts/" + e.mia, "/api/portal/accounts/none", "/api/portal/accounts/" + e.mia + "/",
		"//api/portal/accounts/" + e.mia, "/api/portal//accounts/" + e.mia, "/api/portal/accounts/%2e%2e%2fme",
		"/api/portal/ACCOUNTS/" + e.mia, "/api/portal/apps/../accounts/" + e.mia} {
		for _, method := range []string{"GET", "HEAD", "POST", "DELETE", "OPTIONS"} {
			for _, header := range [][2]string{{"X-None", ""}, {chino.DeletionHeader, ""}, {chino.DeletionHeader, "wrong"}, {"X-Real-Ip", "127.0.0.1"}, {"X-Http-Method-Override", "GET"}} {
				req := httptest.NewRequest(method, "http://portal-api"+path, nil)
				req.Header.Set(header[0], header[1])
				rec := httptest.NewRecorder()
				e.h.ServeHTTP(rec, req)
				if rec.Code < 400 || strings.Contains(rec.Body.String(), "there") || strings.Contains(rec.Body.String(), "gone") {
					t.Errorf("%s %s with %v: %d %s", method, path, header, rec.Code, rec.Body)
				}
			}
		}
	}
	there, none := e.do(nil, http.MethodGet, "/api/portal/accounts/"+e.mia, nil), e.do(nil, http.MethodGet, "/api/portal/accounts/none", nil)
	if there.Code != none.Code || there.Body.String() != none.Body.String() {
		t.Errorf("an outsider can tell: %d %s / %d %s", there.Code, there.Body, none.Code, none.Body)
	}
	for _, x := range [][2]string{{"DELETE", "/api/portal/me"}, {"GET", "/api/portal/me"}, {"GET", "/api/portal/people"}, {"DELETE", "/api/portal/people/" + e.mia}} {
		if rec := e.fromChinoAPI(x[0], x[1], nil); rec.Code < 400 {
			t.Errorf("the token alone: %v %d", x, rec.Code)
		}
	}
}

// The person and an admin delete one account at once: it goes, and both are
// answered so. Of the two last admins who delete themselves at once one stays.
func TestTwoDeletionsAtOnce(t *testing.T) {
	both := func(f, g func()) {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); f() }()
		go func() { defer wg.Done(); g() }()
		wg.Wait()
	}
	for range 10 {
		e := newLockEnv(t)
		var own, adm *httptest.ResponseRecorder
		both(func() { own = e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia")) },
			func() { adm = e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia, nil) })
		if e.kc.User(e.mia) != nil || !(own.Code == http.StatusNoContent || own.Code == http.StatusNotFound && strings.Contains(own.Body.String(), `"gone"`)) ||
			adm.Code != http.StatusOK && adm.Code != http.StatusNotFound {
			t.Errorf("own %d %s, admin %d %s", own.Code, own.Body, adm.Code, adm.Body)
		}
	}
	for range 10 {
		e := newLockEnv(t)
		ids := []string{"adm-a", "adm-b"}
		for _, id := range ids {
			e.kc.Add(kctest.Seed{ID: id, Username: id, Roles: []string{kctest.AdminRole, kctest.UserRole}})
		}
		e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.admin, "admin"))
		recs := make([]*httptest.ResponseRecorder, 2)
		ask := func(i int) func() {
			return func() { recs[i] = e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(ids[i], ids[i])) }
		}
		both(ask(0), ask(1))
		for i, rec := range recs {
			if (rec.Code == http.StatusNoContent) != (e.kc.User(ids[i]) == nil) || rec.Code != http.StatusNoContent && rec.Code != http.StatusConflict {
				t.Errorf("%s: %d %s, there %v", ids[i], rec.Code, rec.Body, e.kc.User(ids[i]) != nil)
			}
		}
	}
}

// The account goes between two reads of its own deletion, as an admin deletes
// it at the same moment: it is deleted, whichever read misses it first.
func TestAnAccountThatGoesDuringItsOwnDeletion(t *testing.T) {
	for read := 1; read <= 2; read++ {
		e := newLockEnv(t)
		var reads atomic.Int64
		e.interceptAll(func(_ http.ResponseWriter, r *http.Request) bool {
			if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/users/"+e.mia+"/role") && int(reads.Add(1)) == read {
				if err := e.api.people.Keycloak().Delete(r.Context(), e.mia); err != nil {
					t.Error(err)
				}
			}
			return false
		})
		rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia"))
		if rec.Code != http.StatusNoContent || e.kc.User(e.mia) != nil {
			t.Errorf("gone before read %d of the roles: %d %s, want 204", read, rec.Code, rec.Body)
		}
	}
}

// A 404 of another read than the account's own says nothing of the account.
func TestAWrong404OfTheRolesIsNoGoneAccount(t *testing.T) {
	e := newLockEnv(t)
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "/users/"+e.mia+"/role") {
			return false
		}
		http.NotFound(w, r)
		return true
	})
	if rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia")); rec.Code < 400 || strings.Contains(rec.Body.String(), "gone") || e.kc.User(e.mia) == nil {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
