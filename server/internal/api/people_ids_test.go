package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// #46: an identity provider may find an account by its id in other letters
// than it keeps. What portal-api and chino-api keep of a person is named by
// the id the identity provider answered, never as the path spells it.

func TestAnInviteByAnIDInOtherLetters(t *testing.T) {
	e := newPeopleEnv(t)
	e.kc.CaseInsensitiveIDs = true
	added := e.add(map[string]any{"username": "mia", "displayName": "Mia", "role": "user"})
	id, other := added.Person.ID, strings.ToUpper(added.Person.ID)

	rec := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+other+"/invite", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, inv := range e.invites.rows {
		if inv.UserID != id {
			t.Errorf("an invite is kept for %q, want %q", inv.UserID, id)
		}
	}
	// The older link stops working, as it does for any new one.
	if rec := e.public("203.0.113.5", http.MethodGet, "/api/portal/invites/"+added.Invite.Token, nil); rec.Code != http.StatusNotFound {
		t.Errorf("the older link: %d", rec.Code)
	}
}

func TestSwitchingOffByAnIDInOtherLettersRevokesTheInvite(t *testing.T) {
	e := newPeopleEnv(t)
	e.kc.CaseInsensitiveIDs = true
	added := e.add(map[string]any{"username": "mia", "displayName": "Mia", "role": "user"})
	other := strings.ToUpper(added.Person.ID)

	for _, enabled := range []bool{false, true} {
		if rec := e.patch(adminPortal, other, map[string]any{"enabled": enabled}); rec.Code != http.StatusOK {
			t.Fatalf("enabled %v: %d %s", enabled, rec.Code, rec.Body)
		}
	}
	if rec := e.public("203.0.113.5", http.MethodGet, "/api/portal/invites/"+added.Invite.Token, nil); rec.Code != http.StatusNotFound {
		t.Errorf("the invite of a person who was switched off: %d", rec.Code)
	}
}

func TestDeletingAPersonByAnIDInOtherLetters(t *testing.T) {
	e := newPeopleEnv(t)
	e.kc.CaseInsensitiveIDs = true
	e.store.apps["sample"] = model.App{Key: "sample", Title: "Sample Addon"}
	e.store.addons["sample"] = model.Addon{Key: "sample"}
	id := e.add(map[string]any{"username": "mia", "displayName": "Mia", "role": "user"}).Person.ID
	if rec := e.do(addonSample, http.MethodPost, "/api/portal/notices", notice(id)); rec.Code != http.StatusCreated {
		t.Fatalf("a notice: %d %s", rec.Code, rec.Body)
	}

	rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+strings.ToUpper(id), nil)
	if rec.Code != http.StatusOK || decodeAs[map[string]any](t, rec)["deleted"] != id {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if e.kc.User(id) != nil {
		t.Error("the account stays")
	}
	if len(e.chino.calls) != 1 || e.chino.calls[0].URL.Path != "/api/v1/admin/accounts/"+id+"/data" {
		t.Errorf("chino-api was asked %v", e.chino.calls)
	}
	if rows, _ := e.invites.LatestInvites(context.Background()); len(rows) != 0 {
		t.Errorf("invites stay: %v", rows)
	}
	if n := len(e.notices.of(id)); n != 0 {
		t.Errorf("%d notices stay", n)
	}
}
