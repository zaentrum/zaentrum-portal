package api

import (
	"net/http"
	"strings"
	"testing"
)

// A change of a person that names no value is refused and writes nothing:
// `zae portal people set` with none given sends the role its question showed
// (ifRole) alone, which is no change.
func TestAChangeOfAPersonWithNothingToChange(t *testing.T) {
	e, id := newCappedAdmin(t)
	for _, body := range []map[string]any{
		{},
		{"ifRole": "admin"},
		{"ifRole": "user"}, // a role they don't have: still nothing to change
		{"displayName": nil, "role": nil, "email": nil, "enabled": nil, "ifRole": "admin"},
	} {
		rec := e.patch(adminPortal, id, body)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusBadRequest || got != "Nothing to change." {
			t.Errorf("%v: %d %q, want 400 \"Nothing to change.\"", body, rec.Code, got)
		}
	}
	rec := e.do(adminCLI, http.MethodPatch, "/api/portal/people/username:lukas", map[string]any{"ifRole": "admin"})
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusBadRequest || got != "Nothing to change." {
		t.Errorf("by username: %d %q", rec.Code, got)
	}
	if e.attrs(id) != capped {
		t.Errorf("something was written: %s", e.attrs(id))
	}

	// Each value alone is a change, one that takes something off too.
	for _, body := range []map[string]any{
		{"maxRating": nil}, {"libraries": nil}, {"onlyLibraries": []string{}}, {"downloads": true},
		{"maxHeight": nil}, {"maxStreams": nil}, {"email": ""}, {"enabled": true}, {"displayName": "Lukas"}, {"role": "admin"},
	} {
		if rec := e.patch(adminPortal, id, body); strings.Contains(rec.Body.String(), "Nothing to change.") {
			t.Errorf("%v: %d %s", body, rec.Code, rec.Body)
		}
	}
}
