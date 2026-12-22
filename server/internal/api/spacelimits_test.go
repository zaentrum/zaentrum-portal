package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// H.C12: five spaces at most (spec/portal/home.md). The sentences are the
// section Words', word for word.
const (
	wantSpacesFull = "A home page has five spaces at most, settings included."
	wantSpaceName  = "A space's name is one word of eight letters at most."
)

// H.C12: the registry takes four spaces at most, settings being the fifth. A
// space of the registry keyed settings from before is part of that fifth.
func TestHC12TheRegistryTakesFourSpaces(t *testing.T) {
	e := audienceEnv(t) // apps, manage, ops
	e.store.spaces["settings"] = model.Space{Key: "settings", Title: "settings"}
	add := func(key string) (int, string) {
		rec := e.do(adminPortal, http.MethodPost, "/api/portal/spaces", map[string]any{"key": key, "title": key})
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	if code, body := add("fourth"); code != http.StatusOK {
		t.Fatalf("the fourth space = %d %s", code, body)
	}
	if code, body := add("fifth"); code != http.StatusBadRequest || body != wantSpacesFull {
		t.Errorf("the fifth space = %d %q", code, body)
	}
	if _, ok := e.store.spaces["fifth"]; ok {
		t.Error("a refused add wrote")
	}
	// A key that is there is said to be there, full or not.
	if code, body := add("ops"); code != http.StatusConflict {
		t.Errorf("a key that is there = %d %q", code, body)
	}
}

// H.C12: a space's name is one word of eight letters at most, when it is added
// and when it is changed.
func TestHC12ASpacesNameIsOneShortWord(t *testing.T) {
	e := audienceEnv(t)
	for _, title := range []string{"ninechars", "two words", "a\tb", "füüüüüüüü"} {
		for _, c := range []struct{ method, path string }{
			{http.MethodPost, "/api/portal/spaces"},
			{http.MethodPatch, "/api/portal/spaces/ops"},
		} {
			rec := e.do(adminPortal, c.method, c.path, map[string]any{"key": "new", "title": title})
			if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != wantSpaceName {
				t.Errorf("%s %q = %d %q", c.method, title, rec.Code, rec.Body)
			}
		}
	}
	if len(e.store.spaces) != 3 || e.store.spaces["ops"].Title != "ops" {
		t.Errorf("a refused write wrote: %+v", e.store.spaces)
	}
	// Eight letters, however many bytes.
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/spaces", map[string]any{"key": "a-long-key-of-its-own", "title": "bücherei"}); rec.Code != http.StatusOK {
		t.Errorf("eight letters = %d %s", rec.Code, rec.Body)
	}
}

// H.C12: what a registry holds from before stays: more spaces than four and
// longer names are changed in everything but the name, which may be sent along
// unchanged.
func TestHC12SpacesFromBeforeStay(t *testing.T) {
	e := audienceEnv(t)
	for _, key := range []string{"d", "e", "f"} {
		e.store.spaces[key] = model.Space{Key: key, Title: key}
	}
	e.store.spaces["old"] = model.Space{Key: "old", Title: "the old collection"}
	for _, body := range []map[string]any{
		{"order": 3},
		{"title": "the old collection", "order": 4},
		{"title": "shorter"},
	} {
		if rec := e.do(adminPortal, http.MethodPatch, "/api/portal/spaces/old", body); rec.Code != http.StatusOK {
			t.Errorf("patch %v = %d %s", body, rec.Code, rec.Body)
		}
	}
}

// H.C12: an addon that brings a space of its own is held to the same, at the
// check, at the install and when its chart is registered; one whose space is
// there already is installed as before.
func TestHC12AnAddonsSpace(t *testing.T) {
	manifest := func(title string) string {
		return strings.Replace(localhostManifest, `"ui": {`, `"ui": {"space": {"key": "own", "title": "`+title+`"},`, 1)
	}
	if manifest("own") == localhostManifest {
		t.Fatal("the manifest got no space")
	}
	long, short := "the addon's own", "own"
	for _, c := range []struct {
		name   string
		title  string
		spaces []model.Space
		want   string // the refusal; "" for installed
	}{
		{"a new space", short, nil, ""},
		{"a new space of a long name", long, nil, wantSpaceName},
		{"a fifth space", short, []model.Space{{Key: "b", Title: "b"}, {Key: "c", Title: "c"}, {Key: "d", Title: "d"}}, wantSpacesFull},
		{"its space there, the home page full", short, []model.Space{{Key: "own", Title: short}, {Key: "b", Title: "b"}, {Key: "c", Title: "c"}, {Key: "d", Title: "d"}}, ""},
		{"its long name unchanged", long, []model.Space{{Key: "own", Title: long}}, ""},
		{"renamed to a long name, the old one kept", long, []model.Space{{Key: "own", Title: short}}, ""},
		{"renamed to a short name", "new", []model.Space{{Key: "own", Title: short}}, ""},
		{"a core space, which no manifest renames", long, []model.Space{{Key: "own", Title: "own", Core: true}}, ""},
	} {
		addr := manifestServer(t, manifest(c.title))
		for _, dryRun := range []bool{true, false} {
			fake := newFakeStore()
			for _, sp := range c.spaces {
				fake.spaces[sp.Key] = sp
			}
			rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": addr, "dryRun": dryRun})
			installs := 0
			if c.want == "" && !dryRun {
				installs = 1
			}
			switch {
			case c.want == "" && rec.Code != http.StatusOK,
				c.want != "" && (rec.Code != http.StatusUnprocessableEntity || strings.TrimSpace(rec.Body.String()) != c.want):
				t.Errorf("%s (dry run %v) = %d %s", c.name, dryRun, rec.Code, rec.Body)
			case len(fake.installs) != installs:
				t.Errorf("%s (dry run %v): %d installs, want %d", c.name, dryRun, len(fake.installs), installs)
			case installs == 1:
				// The title written: the manifest's, or the stored one where the
				// manifest's would rename the space against the rule.
				want := c.title
				for _, sp := range c.spaces {
					if sp.Key == "own" && c.title == long {
						want = sp.Title
					}
				}
				if got := fake.installs[0].Space; got == nil || got.Title != want {
					t.Errorf("%s: space written = %+v, want the title %q", c.name, got, want)
				}
			}
		}
	}
}

// H.C12: a chart addon whose space is refused is not registered, and its
// registration says why.
func TestHC12AChartAddonsSpace(t *testing.T) {
	e := newChartEnv(t)
	e.api.workloads = fakeWorkloads{available: true}
	served := decodeManifest(t, strings.Replace(chartManifest, `"ui": {`, `"ui": {"space": {"key": "own", "title": "far too long"},`, 1))
	e.api.registration.fetch = func(context.Context, string) (Descriptor, error) { return served, nil }
	e.seed("example", map[string]any{"chart": map[string]any{"ref": "oci://registry.example.org/charts/example", "version": "1.2.0"}}, nil)
	e.kube.SetStatus(addonPlural, "example", readyStatus(e, "1.2.0", "example"))
	e.api.syncChartAddons(context.Background())
	if len(e.store.installs) != 0 || !strings.Contains(e.store.regErrors["example"], wantSpaceName) {
		t.Errorf("installs %d, registration errors %v", len(e.store.installs), e.store.regErrors)
	}
}
