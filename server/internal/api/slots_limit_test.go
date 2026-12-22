package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// slotKeys are the keys of the rows of search.empty that claims is answered.
func slotKeys(t *testing.T, e *tokenEnv, claims map[string]any) []string {
	t.Helper()
	rec := e.do(claims, http.MethodGet, "/api/portal/slots/search.empty", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("slots = %d %s", rec.Code, rec.Body)
	}
	var rows []model.Extension
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil || rows == nil {
		t.Fatalf("the rows are no list: %v %s", err, rec.Body)
	}
	keys := []string{}
	for _, x := range rows {
		keys = append(keys, x.Key)
	}
	return keys
}

// 19.4.5: a row of a slot that an addon owns is left out for an account with
// a rating cap or limited to some libraries, whatever the claim holds, and
// also for an admin's. A row that no addon owns is answered to everyone.
func TestAnAccountWithALimitIsAnsweredNoRowOfAnAddon(t *testing.T) {
	e := newTokenEnv(t)
	for _, x := range []model.Extension{
		{Key: "sample.ask", Addon: "sample", Slot: "search.empty", Kind: "link", URL: "/portal/app/sample?q={q}", Enabled: true},
		{Key: "sample.send", Addon: "sample", Slot: "search.empty", Kind: "action", URL: "/api/portal/apps/sample/x", Enabled: true},
		{Key: "help", Slot: "search.empty", Kind: "link", URL: "/portal/help", Enabled: true},
	} {
		e.store.extensions[x.Key] = x
	}
	all := []string{"help", "sample.ask", "sample.send"}
	own := []string{"help"}

	broken := librariesViewer([]string{"kids"})
	broken["realm_access"] = "not an object"
	admin := librariesViewer([]string{"kids"})
	admin["realm_access"] = adminMedia["realm_access"]
	for _, c := range []struct {
		name   string
		claims map[string]any
		want   []string
	}{
		{"no limit", viewerMedia, all},
		{"an admin without a limit", adminMedia, all},
		{"a rating cap", cappedViewer(12), own},
		{"a rating cap that is no number", cappedViewer("twelve"), own},
		{"some libraries", librariesViewer([]string{"kids"}), own},
		{"a libraries claim that is no list", librariesViewer(nil), own},
		{"a limit beside claims gone wrong", broken, own},
		{"an admin with a limit", admin, own},
		// The limit taken away: the rows are back at the next read.
		{"no limit again", viewerMedia, all},
	} {
		got := slotKeys(t, e, c.claims)
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
