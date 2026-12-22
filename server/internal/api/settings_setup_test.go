package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// addonSetupEnv is audienceEnv with four installed addons: two that declare setup
// sections, one whose setup names none and one that declares no setup.
func addonSetupEnv(t *testing.T) *tokenEnv {
	t.Helper()
	e := audienceEnv(t)
	for _, ad := range []struct{ key, title, manifest string }{
		{"zeta", "zeta", `{"service":"zeta","setup":{"path":"/api/setup","sections":[{"key":"policy","ord":20},{"key":"sources","ord":10}]}}`},
		{"example", "Example", `{"service":"example","setup":{"path":"/api/setup","sections":[{"key":"sources"}]}}`},
		{"bare", "bare", `{"service":"bare","setup":{"path":"/api/setup"}}`},
		{"plain", "plain", `{"service":"plain"}`},
	} {
		e.store.apps[ad.key] = model.App{Key: ad.key, Title: ad.title, Icon: "puzzle", Enabled: true}
		e.store.addons[ad.key] = model.Addon{Key: ad.key, Manifest: json.RawMessage(ad.manifest)}
	}
	// Installed before manifests were kept.
	e.store.apps["legacy"] = model.App{Key: "legacy", Title: "legacy", Enabled: true}
	e.store.addons["legacy"] = model.Addon{Key: "legacy"}
	return e
}

// H.C17: an admin's settings holds one tile for each installed addon that
// declares setup sections, by name, in the group addons, opening its
// checklist at an address of its own, with what the browser asks the addon.
// The server says nothing of the state: it asks no addon.
func TestHC17SettingsHoldsATileForEachAddonWithSetupSections(t *testing.T) {
	e := addonSetupEnv(t)
	rec := e.do(adminPortal, http.MethodGet, "/api/portal/launchpad", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("launchpad = %d %s", rec.Code, rec.Body)
	}
	// Read as the web reads it.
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
			if tl["group"] != "addons" {
				if _, has := tl["setup"]; has {
					t.Errorf("%s/%v has a setup", sp.Key, tl["key"])
				}
				continue
			}
			line, err := json.Marshal([]any{sp.Key, tl["key"], tl["title"], tl["href"], tl["open"], tl["icon"], tl["description"], tl["badge"], tl["status"], tl["setup"]})
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, string(line))
		}
	}
	want := []string{
		`["settings","settings.addon.example","Example","/portal/settings/addons/example","inline","puzzle","","","",{"addon":"example","path":"/api/setup","sections":["sources"]}]`,
		`["settings","settings.addon.zeta","zeta","/portal/settings/addons/zeta","inline","puzzle","","","",{"addon":"zeta","path":"/api/setup","sections":["sources","policy"]}]`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the addons group is\n%v\nwant\n%v", got, want)
	}
}

// H.C17: nobody but an admin of the portal's own clients is answered an
// addon's setup tile.
func TestHC17NoOneButAnAdminOfThePortalIsAnsweredASetupTile(t *testing.T) {
	e := addonSetupEnv(t)
	if got := launchpadKeys(t, e, adminPortal); !slices.Contains(got, "settings/settings.addon.example") {
		t.Fatalf("an admin is answered %v", got)
	}
	for name, claims := range map[string]map[string]any{
		"a viewer": viewerMedia, "a viewer through the portal": viewerPortal, "an admin through another client": adminMedia,
	} {
		for _, key := range launchpadKeys(t, e, claims) {
			if key == "settings/settings.addon.example" || key == "settings/settings.addon.zeta" {
				t.Errorf("%s is answered %s", name, key)
			}
		}
	}
}
