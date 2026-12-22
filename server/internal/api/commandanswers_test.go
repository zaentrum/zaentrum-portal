package api

import (
	"net/http"
	"strings"
	"testing"
)

// A removal of a row that isn't there names its kind and its key, in the words
// of the registry's other refusals (H.C20): for the console as for
// `zae portal … remove`.
func TestARemovalOfARowThatIsntThere(t *testing.T) {
	e := registryEnv(t)
	for path, want := range map[string]string{
		"apps/k":       "There is no app k.",
		"spaces/k":     "There is no space k.",
		"tiles/k":      "There is no tile k.",
		"extensions/k": "There is no slot row k.",
	} {
		rec := e.do(adminPortal, http.MethodDelete, "/api/portal/"+path, nil)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusNotFound || got != want {
			t.Errorf("%s: %d %q, want 404 %q", path, rec.Code, got, want)
		}
	}
	// An addon removes its own slot rows by their keys, and is answered the same.
	rec := e.do(addonSample, http.MethodDelete, "/api/portal/extensions/sample.none", nil)
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusNotFound || got != "There is no slot row sample.none." {
		t.Errorf("by the addon: %d %q", rec.Code, got)
	}
}
