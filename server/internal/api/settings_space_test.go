package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// launchpadOf is the launchpad as claims are answered it.
func launchpadOf(t *testing.T, e *tokenEnv, claims map[string]any) model.Launchpad {
	t.Helper()
	rec := e.do(claims, http.MethodGet, "/api/portal/launchpad", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("launchpad = %d %s", rec.Code, rec.Body)
	}
	var lp model.Launchpad
	if err := json.Unmarshal(rec.Body.Bytes(), &lp); err != nil {
		t.Fatal(err)
	}
	return lp
}

func spaceKeysOf(lp model.Launchpad) []string {
	var out []string
	for _, sp := range lp.Spaces {
		out = append(out, sp.Key)
	}
	return out
}

// H.C4: the launchpad answers an admin the settings space, last, with the
// consoles in the specification's order (mail, alerts, backups and storage after operator,
// H.C19), each opened inside the portal, with no badge and no status.
func TestHC4AnAdminIsAnsweredSettingsLastWithTheConsoles(t *testing.T) {
	e := audienceEnv(t)
	lp := launchpadOf(t, e, adminPortal)
	if got := spaceKeysOf(lp); !slices.Equal(got, []string{"apps", "manage", "settings"}) {
		t.Fatalf("an admin's spaces are %v, want apps, manage, settings", got)
	}
	settings := lp.Spaces[len(lp.Spaces)-1]
	if settings.Title != "settings" || settings.Order <= lp.Spaces[len(lp.Spaces)-2].Order {
		t.Errorf("settings is %q at %d, after %d", settings.Title, settings.Order, lp.Spaces[len(lp.Spaces)-2].Order)
	}
	want := []struct{ title, description, href string }{
		{"registry", "Apps, spaces, tiles and addons", "/portal/settings"},
		{"people", "Accounts, invites and rating caps", "/portal/people"},
		{"operator", "Instances, scaling and updates", "/portal/operator"},
		{"mail", "Mail server, and what is sent", "/portal/mail"},
		{"alerts", "What is watched, and what is wrong", "/portal/alerts"},
		{"backups", "Backups of the databases, and restoring", "/portal/backups"},
		{"storage", "Volumes, and what takes the room", "/portal/storage"},
		{"automations", "Flows, runs, decision points", "/portal/automations"},
		{"logs", "Every container's logs, redacted", "/portal/logs"},
		{"events", "The event bus and a live tail", "/portal/events"},
		{"database", "Chosen tables, read-only", "/portal/database"},
		{"export", "A support bundle, redacted", "/portal/export"},
	}
	if len(settings.Tiles) != len(want) {
		t.Fatalf("settings has %d tiles, want %d: %+v", len(settings.Tiles), len(want), settings.Tiles)
	}
	keys := map[string]bool{}
	for i, w := range want {
		tl := settings.Tiles[i]
		if tl.Title != w.title || tl.Description != w.description || tl.Href != w.href || tl.Open != "inline" ||
			tl.External || tl.Disabled || tl.Badge != "" || tl.Status != "" || tl.Icon == "" || tl.Key == "" || keys[tl.Key] {
			t.Errorf("tile %d is %+v, want %s %q at %s, inline, no badge or status", i, tl, w.title, w.description, w.href)
		}
		if i > 0 && tl.Order <= settings.Tiles[i-1].Order {
			t.Errorf("tile %s is ordered %d after %d", tl.Title, tl.Order, settings.Tiles[i-1].Order)
		}
		keys[tl.Key] = true
	}
}

// H.C4: a viewer, and an admin signed in through another client, are
// answered no settings space.
func TestHC4NoOneButAnAdminOfThePortalIsAnsweredSettings(t *testing.T) {
	e := audienceEnv(t)
	for name, claims := range map[string]map[string]any{
		"a viewer": viewerMedia, "a viewer through the portal": viewerPortal, "an admin through another client": adminMedia,
	} {
		if got := spaceKeysOf(launchpadOf(t, e, claims)); slices.Contains(got, "settings") {
			t.Errorf("%s is answered %v", name, got)
		}
	}
}

// R.C38: an admin has the tile of the automations whatever their switch says,
// as its page is where it is switched on. Nobody else has it.
func TestRC38TheTileStandsWhateverTheSwitchSays(t *testing.T) {
	e := audienceEnv(t)
	tile := func(claims map[string]any) (out []string) {
		for _, sp := range launchpadOf(t, e, claims).Spaces {
			for _, tl := range sp.Tiles {
				if tl.Key == "settings.automations" {
					out = append(out, sp.Key+" "+tl.Group+" "+tl.Href)
				}
			}
		}
		return out
	}
	for _, on := range []bool{false, true} {
		e.api.cfg.AutomationsEnabled = on
		if got := tile(adminPortal); !slices.Equal(got, []string{"settings platform /portal/automations"}) {
			t.Errorf("switched on %v, an admin has %v", on, got)
		}
		if got := tile(viewerPortal); got != nil {
			t.Errorf("switched on %v, a viewer has %v", on, got)
		}
	}
}

// H.C4: a space of the registry keyed settings, made before the key was
// refused, gives an admin its tiles after the consoles, in one settings
// space, and is a space like any other for anyone else.
func TestHC4ARegistrySpaceKeyedSettingsJoinsThePortalsOwn(t *testing.T) {
	e := audienceEnv(t)
	e.store.spaces["settings"] = model.Space{Key: "settings", Title: "my settings", Order: 5, Audience: []string{}}
	e.store.tiles["chino.settings"] = model.Tile{Key: "chino.settings", AppKey: "chino", SpaceKey: "settings", Title: "mine", Enabled: true, Audience: []string{}}
	lp := launchpadOf(t, e, adminPortal)
	if got := spaceKeysOf(lp); !slices.Equal(got, []string{"apps", "manage", "settings"}) {
		t.Fatalf("an admin's spaces are %v, want one settings, last", got)
	}
	tiles := lp.Spaces[2].Tiles
	if len(tiles) != 13 || tiles[12].Key != "chino.settings" || tiles[0].Title != "registry" {
		t.Errorf("settings' tiles are %+v, want the consoles and then the registry's", tiles)
	}
	if got := tileKeysOf(launchpadOf(t, e, viewerPortal)); !slices.Contains(got, "settings/chino.settings") {
		t.Errorf("a viewer is answered %v, want the registry's space settings as any other", got)
	}
}

// H.C4: the registry refuses to write a space keyed settings, in any case,
// by POST or by PATCH, with the sentence of Words, and writes nothing.
func TestHC4TheRegistryRefusesTheKeySettings(t *testing.T) {
	e := audienceEnv(t)
	e.store.spaces["settings"] = model.Space{Key: "settings", Title: "old", Order: 5, Audience: []string{}}
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{
		{http.MethodPost, "/api/portal/spaces", map[string]any{"key": "settings", "title": "settings"}},
		{http.MethodPost, "/api/portal/spaces", map[string]any{"key": "Settings", "title": "mine"}},
		{http.MethodPost, "/api/portal/spaces", map[string]any{"key": " settings ", "title": "mine"}},
		{http.MethodPatch, "/api/portal/spaces/settings", map[string]any{"title": "renamed"}},
		{http.MethodPatch, "/api/portal/spaces/SETTINGS", map[string]any{"title": "renamed"}},
	} {
		rec := e.do(adminPortal, c.method, c.path, c.body)
		if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != "settings is the portal's own space. Choose another key." {
			t.Errorf("%s %s %v = %d %q", c.method, c.path, c.body, rec.Code, rec.Body)
		}
	}
	if got := e.store.spaces["settings"]; got.Title != "old" || len(e.store.spaces) != 4 {
		t.Errorf("a refused write wrote: %+v, %d spaces", got, len(e.store.spaces))
	}
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/spaces", map[string]any{"key": "setting", "title": "setting"}); rec.Code != http.StatusOK {
		t.Errorf("another key = %d %s", rec.Code, rec.Body)
	}
}

// H.C4: an addon whose manifest names a space keyed settings is refused as the
// API refuses the key, at the check and at the install by its address, and
// nothing is written. A settings space from before stays as it is: the addon
// that names it is still installed and refreshed, and writes the space neither
// its title nor its order.
func TestH_C4AnAddonsSpaceKeyedSettings(t *testing.T) {
	const refusal = "settings is the portal's own space. Choose another key."
	for _, key := range []string{"settings", "Settings", " SETTINGS "} {
		addr := manifestServer(t, strings.Replace(localhostManifest, `"ui": {`, `"ui": {"space": {"key": "`+key+`", "title": "mine", "order": 1},`, 1))
		for _, dryRun := range []bool{true, false} {
			fake := newFakeStore()
			rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": addr, "dryRun": dryRun})
			if rec.Code != http.StatusUnprocessableEntity || strings.TrimSpace(rec.Body.String()) != refusal {
				t.Errorf("%q (dry run %v) = %d %s", key, dryRun, rec.Code, rec.Body)
			}
			if len(fake.installs) != 0 {
				t.Errorf("%q (dry run %v): a refused install wrote %+v", key, dryRun, fake.installs)
			}
		}
	}

	addr := manifestServer(t, strings.Replace(localhostManifest, `"ui": {`, `"ui": {"space": {"key": "settings", "title": "mine", "order": 1},`, 1))
	fake := newFakeStore()
	fake.spaces["settings"] = model.Space{Key: "settings", Title: "old", Order: 70}
	rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": addr})
	if rec.Code != http.StatusOK || len(fake.installs) != 1 {
		t.Fatalf("over a settings space from before = %d %s, %d installs", rec.Code, rec.Body, len(fake.installs))
	}
	in := fake.installs[0]
	if in.Space == nil || in.Space.Title != "old" || in.Space.Order != 70 {
		t.Errorf("the space written = %+v, want it as it was stored", in.Space)
	}
	if len(in.Tiles) != 1 || in.Tiles[0].SpaceKey != "settings" {
		t.Errorf("tiles = %+v, want them in the space they were in", in.Tiles)
	}
}

// H.C4: a chart addon whose manifest names a space keyed settings is not
// registered, and its registration says why.
func TestH_C4AChartAddonsSpaceKeyedSettings(t *testing.T) {
	e := newChartEnv(t)
	e.api.workloads = fakeWorkloads{available: true}
	served := decodeManifest(t, strings.Replace(chartManifest, `"ui": {`, `"ui": {"space": {"key": "settings", "title": "settings"},`, 1))
	e.api.registration.fetch = func(context.Context, string) (Descriptor, error) { return served, nil }
	e.seed("example", map[string]any{"chart": map[string]any{"ref": "oci://registry.example.org/charts/example", "version": "1.2.0"}}, nil)
	e.kube.SetStatus(addonPlural, "example", readyStatus(e, "1.2.0", "example"))
	e.api.syncChartAddons(context.Background())
	if len(e.store.installs) != 0 || !strings.Contains(e.store.regErrors["example"], "settings is the portal's own space. Choose another key.") {
		t.Errorf("installs %d, registration errors %v", len(e.store.installs), e.store.regErrors)
	}
}

// H.C6: each console is answered in its group, platform or, the four that
// look into the platform, diagnostics; a tile of the registry is in none.
func TestHC6TheConsolesAreAnsweredInTheirGroups(t *testing.T) {
	e := audienceEnv(t)
	e.store.spaces["settings"] = model.Space{Key: "settings", Title: "my settings", Order: 5, Audience: []string{}}
	e.store.tiles["chino.settings"] = model.Tile{Key: "chino.settings", AppKey: "chino", SpaceKey: "settings", Title: "mine", Enabled: true, Audience: []string{}}
	rec := e.do(adminPortal, http.MethodGet, "/api/portal/launchpad", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("launchpad = %d %s", rec.Code, rec.Body)
	}
	// Read as the web reads it: the field's name on the wire is group.
	var lp struct {
		Spaces []struct {
			Key   string
			Tiles []map[string]any
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &lp); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, sp := range lp.Spaces {
		for _, tl := range sp.Tiles {
			group, has := tl["group"]
			if sp.Key != "settings" {
				if has {
					t.Errorf("%s/%v is in the group %v", sp.Key, tl["title"], group)
				}
				continue
			}
			got = append(got, fmt.Sprintf("%v/%v", group, tl["title"]))
		}
	}
	want := []string{
		"platform/registry", "platform/people", "platform/operator", "platform/mail", "platform/alerts", "platform/backups", "platform/storage", "platform/automations",
		"diagnostics/logs", "diagnostics/events", "diagnostics/database", "diagnostics/export",
		"<nil>/mine",
	}
	if !slices.Equal(got, want) {
		t.Errorf("settings' tiles by group are %v, want %v", got, want)
	}
}
