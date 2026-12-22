package api

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// deletionThenLooks answers mia's deletion by lost, or lets it through for 0,
// and the reads of her account after it by looks, one after the other: a
// status, 200 for an account still there, 0 to let the read through. The
// account goes unless kept.
func (e *lockEnv) deletionThenLooks(lost int, kept bool, looks ...int) {
	var deleted atomic.Bool
	var n atomic.Int64
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/users/"+e.mia) {
			return false
		}
		if r.Method == http.MethodDelete {
			if deleted.Swap(true) || !kept && lost == 0 {
				return false
			}
			if !kept {
				_ = e.api.people.Keycloak().Delete(r.Context(), e.mia) // answered below, lost
			}
			w.WriteHeader(lost)
			return true
		}
		if !deleted.Load() {
			return false
		}
		i := int(n.Add(1)) - 1
		if i >= len(looks) || looks[i] == 0 {
			return false
		}
		w.WriteHeader(looks[i])
		if looks[i] == http.StatusOK {
			_, _ = io.WriteString(w, `{"id":"`+e.mia+`","username":"mia","enabled":true}`)
		}
		return true
	})
}

// zaentrum/chino-api#64: an admin's deletion the identity provider took keeps
// chino-api's block where nobody can tell whether the account is gone: it
// most likely is, and a device still signed in would write rows nobody
// deletes. Where a look says that the account is gone, it is deleted, its
// invites too, whatever came before. A second try ends what a first one left.
func TestAnAdminsDeletionThatIsNotConfirmed(t *testing.T) {
	const ok, away, no = http.StatusOK, http.StatusServiceUnavailable, http.StatusInternalServerError
	for name, c := range map[string]struct {
		lost           int
		kept           bool
		looks          []int
		first, undos   int
		second         int
		invitesBetween int
	}{
		"confirmed":                                 {first: 200, second: 404},
		"taken, both looks fail":                    {looks: []int{away, away}, first: 503, second: 404, invitesBetween: 1},
		"taken, the first look fails":               {looks: []int{away}, first: 200, second: 404},
		"taken, the first look is stale":            {looks: []int{ok}, first: 200, second: 404},
		"the answer lost, the look says gone":       {lost: no, first: 200, second: 404},
		"a 200 page, the account there":             {lost: ok, kept: true, first: 503, undos: 1, second: 200, invitesBetween: 1},
		"a 200 page, the account there, looks fail": {lost: ok, kept: true, looks: []int{away, away}, first: 503, second: 200, invitesBetween: 1},
		"refused, the look fails":                   {lost: no, kept: true, looks: []int{away}, first: 502, undos: 1, second: 200, invitesBetween: 1},
		"refused, the account there":                {lost: no, kept: true, first: 502, undos: 1, second: 200, invitesBetween: 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			if rec := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+e.mia+"/invite", nil); rec.Code != http.StatusCreated {
				t.Fatalf("invite: %d %s", rec.Code, rec.Body)
			}
			invites := func() int {
				inv, _ := e.invites.LatestInvites(t.Context())
				return len(inv)
			}
			e.deletionThenLooks(c.lost, c.kept, c.looks...)
			first := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia, nil)
			if gone := e.kc.User(e.mia) == nil; first.Code != c.first || gone == c.kept {
				t.Errorf("the first try: %d %s, gone %v; want %d", first.Code, first.Body, gone, c.first)
			}
			if n := len(e.chino.undos()); n != c.undos {
				t.Errorf("chino-api was asked %d times to undo its deletion, want %d", n, c.undos)
			}
			if n := invites(); n != c.invitesBetween {
				t.Errorf("%d invites after the first try, want %d", n, c.invitesBetween)
			}
			second := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia, nil)
			if second.Code != c.second || e.kc.User(e.mia) != nil || invites() != 0 || len(e.chino.undos()) != c.undos {
				t.Errorf("the second try: %d %s, there %v, %d invites, %d undos; want %d and nothing left",
					second.Code, second.Body, e.kc.User(e.mia) != nil, invites(), len(e.chino.undos()), c.second)
			}
		})
	}
}

// A second try cleans up only after an account that is gone for certain: a
// hidden one, or one the identity provider can't tell of, keeps its invites.
func TestAPersonNotFoundKeepsTheirInvites(t *testing.T) {
	e := newLockEnv(t)
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+e.mia+"/invite", nil); rec.Code != http.StatusCreated {
		t.Fatalf("invite: %d %s", rec.Code, rec.Body)
	}
	e.saysOf(e.mia, http.MethodGet, http.StatusNotFound, "404 page not found")
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+e.mia, nil); rec.Code != http.StatusNotFound {
		t.Errorf("%d %s, want 404", rec.Code, rec.Body)
	}
	if inv, _ := e.invites.LatestInvites(t.Context()); len(inv) != 1 {
		t.Errorf("the invites went on a 404 that doesn't say the account is gone: %v", inv)
	}
}

// An identity provider that says in other words that it has no such account,
// as a newer one may, has nobody called gone, and the log shows the words,
// once and without the account's id.
func TestOtherWordsForNoSuchAccountAreLogged(t *testing.T) {
	e := newLockEnv(t)
	logged := captureLog(t)
	body := `{"error":"No user with id ` + e.mia + `"}`
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/users/"+e.mia) || e.kc.User(e.mia) != nil {
			return false
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, body)
		return true
	})
	for range 3 {
		if rec := e.fromChinoAPI(http.MethodDelete, "/api/portal/me", ownBearer(e.mia, "mia")); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%d %s, want 503", rec.Code, rec.Body)
		}
	}
	const words = `"No user with id …"`
	if n := strings.Count(logged.String(), words); n != 1 {
		t.Errorf("the words are logged %d times, want once: %s", n, logged)
	}
	body = "<html>\n404</html>"
	e.fromChinoAPI(http.MethodGet, "/api/portal/accounts/"+e.mia, nil)
	if !strings.Contains(logged.String(), `"<html>\n404</html>"`) {
		t.Errorf("other words again are not logged: %s", logged)
	}
}
