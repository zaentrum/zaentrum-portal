package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
)

// librariesAt are the libraries the account id holds in the identity provider,
// sorted: it promises no order.
func librariesAt(e *peopleEnv, id string) string {
	attrs, _ := e.kc.User(id)["attributes"].(map[string]any)
	raw, _ := json.Marshal(attrs["libraries"])
	var ids []string
	_ = json.Unmarshal(raw, &ids)
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

// An id the catalog no longer names stays on an account through a change of
// the others, and is never newly given: not to an account that does not hold
// it, not again once it was taken off.
func TestPC5ALibraryTheCatalogNoLongerNames(t *testing.T) {
	e, libs, _ := newRightsEnv(t)
	holder := e.kc.Add(kctest.Seed{ID: "user-ben", Username: "ben", FirstName: "Ben", Roles: []string{kctest.UserRole},
		Attributes: map[string][]string{"libraries": {"kids", "attic"}}})
	const no = "The catalog has no library with that id.\n"

	rec := e.patch(adminPortal, holder, map[string]any{"libraries": []string{"attic", "shows"}})
	if rec.Code != http.StatusOK || librariesAt(e, holder) != "attic shows" {
		t.Fatalf("kept beside another: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}
	if rec = e.patch(adminPortal, holder, map[string]any{"onlyLibraries": []string{"attic"}}); rec.Code != http.StatusOK || librariesAt(e, holder) != "attic" {
		t.Errorf("kept alone, as zae sends it: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}

	writes := len(e.kc.CallsMatching("PUT"))
	for name, c := range map[string]struct {
		id  string
		ids []string
	}{
		"one it never held, beside one it holds": {holder, []string{"attic", "cellar"}},
		"another account's":                      {"user-mia", []string{"attic"}},
	} {
		if rec := e.patch(adminPortal, c.id, map[string]any{"libraries": c.ids, "maxStreams": 2}); rec.Code != http.StatusBadRequest || rec.Body.String() != no {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body)
		}
	}
	if n := len(e.kc.CallsMatching("PUT")); n != writes {
		t.Errorf("%d writes at the identity provider for refused changes", n-writes)
	}

	// Taken off, it is as unknown as any other.
	if rec = e.patch(adminPortal, holder, map[string]any{"libraries": []string{"kids"}}); rec.Code != http.StatusOK {
		t.Fatalf("taken off: %d %s", rec.Code, rec.Body)
	}
	if rec = e.patch(adminPortal, holder, map[string]any{"libraries": []string{"kids", "attic"}}); rec.Code != http.StatusBadRequest || librariesAt(e, holder) != "kids" {
		t.Errorf("given again: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}

	// While the catalog does not say, no list is written, a held one either;
	// the rest of the account still changes, and the libraries stay.
	libs.err = errors.New("no answer")
	if rec = e.patch(adminPortal, holder, map[string]any{"libraries": []string{"kids"}}); rec.Code != http.StatusBadGateway {
		t.Errorf("a list while the catalog does not say: %d %s", rec.Code, rec.Body)
	}
	if rec = e.patch(adminPortal, holder, map[string]any{"maxHeight": 720, "displayName": "Ben B"}); rec.Code != http.StatusOK || librariesAt(e, holder) != "kids" {
		t.Errorf("the rest: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}
}
