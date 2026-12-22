package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
)

// newCappedAdmin is lukas, an admin who still holds a rating cap.
func newCappedAdmin(t *testing.T) (*peopleEnv, string) {
	t.Helper()
	e := newPeopleEnv(t)
	id := e.kc.Add(kctest.Seed{ID: "user-lukas", Username: "lukas", FirstName: "Lukas", MaxRating: "12", Roles: []string{kctest.AdminRole, kctest.UserRole}})
	return e, id
}

const capped = `{"max_rating":["12"]}`

// A change made on the condition of a role the person no longer has writes
// nothing at all: not the limit it takes off, not the name beside it, not the
// role.
func TestPC3AChangeForARoleThePersonNoLongerHas(t *testing.T) {
	e, id := newCappedAdmin(t)
	if rec := e.patch(adminPortal, id, map[string]any{"role": "user"}); rec.Code != http.StatusOK {
		t.Fatalf("demoted: %d %s", rec.Code, rec.Body)
	}
	for _, body := range []map[string]any{
		{"maxRating": nil, "ifRole": "admin"},
		{"maxRating": nil, "displayName": "Lukas K", "ifRole": "admin"},
		{"role": "admin", "maxRating": nil, "ifRole": "admin"},
		{"enabled": false, "ifRole": "admin"},
	} {
		rec := e.patch(adminPortal, id, body)
		var got refusal
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if rec.Code != http.StatusConflict || got.Error != "role_changed" || got.Message != "The role of Lukas has changed. Nothing was saved." {
			t.Errorf("%v: %d %s, want 409 role_changed", body, rec.Code, rec.Body)
		}
		u := e.kc.User(id)
		if got := e.attrs(id); got != capped || u["firstName"] != "Lukas" || u["enabled"] != true || e.isAdmin(id) {
			t.Errorf("%v: something was written: %s %v %v admin %v", body, got, u["firstName"], u["enabled"], e.isAdmin(id))
		}
	}

	// The role it is: the change is made.
	if rec := e.patch(adminPortal, id, map[string]any{"maxRating": nil, "ifRole": "user"}); rec.Code != http.StatusOK || e.attrs(id) == capped {
		t.Errorf("the role they have: %d %s, %s", rec.Code, rec.Body, e.attrs(id))
	}
}

// Without the condition a change is made as before; a condition that names no
// role is refused.
func TestPC3TheRoleOfAConditionIsOneOfTheTwo(t *testing.T) {
	e, id := newCappedAdmin(t)
	for _, role := range []string{"", "owner", "Admin"} {
		if rec := e.patch(adminPortal, id, map[string]any{"maxRating": nil, "ifRole": role}); rec.Code != http.StatusBadRequest || e.attrs(id) != capped {
			t.Errorf("ifRole %q: %d %s, %s", role, rec.Code, rec.Body, e.attrs(id))
		}
	}
	if rec := e.patch(adminPortal, id, map[string]any{"maxRating": nil}); rec.Code != http.StatusOK || e.attrs(id) == capped {
		t.Errorf("without a condition: %d %s, %s", rec.Code, rec.Body, e.attrs(id))
	}
}

// `zae portal people set` (P.C17) reads the person for its question and sends
// the role it showed with the change, so that a change typed for one role is
// not made once the person has the other.
func TestPC3PeopleSetSendsTheRoleItsQuestionShowed(t *testing.T) {
	var body map[string]string
	for _, c := range ownDescriptor().Commands {
		if c.Name == "people set" {
			if err := json.Unmarshal(c.Body, &body); err != nil {
				t.Fatal(err)
			}
		}
	}
	// {plan.role}: zae fills it from the answer of the command's plan.
	if body["ifRole"] != "{plan.role}" {
		t.Fatalf("set's body has the role its plan read: %q", body["ifRole"])
	}

	e, id := newCappedAdmin(t)
	const byLukas = "/api/portal/people/username:lukas"
	shown := decodeAs[personView](t, e.do(adminCLI, http.MethodGet, byLukas, nil)).Role
	// Between the question and the answer to it, another admin demotes him.
	if rec := e.patch(adminPortal, id, map[string]any{"role": "user"}); rec.Code != http.StatusOK {
		t.Fatalf("demoted: %d %s", rec.Code, rec.Body)
	}
	rec := e.do(adminCLI, http.MethodPatch, byLukas, map[string]any{"maxRating": nil, "ifRole": shown})
	if shown != "admin" || rec.Code != http.StatusConflict || e.attrs(id) != capped {
		t.Errorf("shown %q, then: %d %s, %s", shown, rec.Code, rec.Body, e.attrs(id))
	}
}

// The role is read where the change is made: one that waited for a demotion
// under way meets the role the demotion left.
func TestPC3AChangeThatWaitedForADemotion(t *testing.T) {
	e, id := newCappedAdmin(t)
	reached, _, release := e.held(func(r *http.Request) bool {
		return r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "role-mappings")
	})
	defer release()
	demotion := inBackground(func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, map[string]any{"role": "user"}) })
	within(t, reached, "the demotion")
	save := inBackground(func() *httptest.ResponseRecorder {
		return e.patch(adminPortal, id, map[string]any{"maxRating": nil, "ifRole": "admin"})
	})
	release()
	if rec := within(t, demotion, "the demotion's answer"); rec.Code != http.StatusOK {
		t.Fatalf("demoted: %d %s", rec.Code, rec.Body)
	}
	if rec := within(t, save, "the save's answer"); rec.Code != http.StatusConflict || e.attrs(id) != capped {
		t.Errorf("the save: %d %s, %s", rec.Code, rec.Body, e.attrs(id))
	}
}
