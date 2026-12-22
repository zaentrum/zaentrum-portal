package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// switchesEnv is portal-api's router, signed in to as the tests' callers,
// over a registry that keeps approvals and switches, with an addon that takes
// requests served at an address an install takes.
type switchesEnv struct {
	*tokenEnv
	addon *addonAt
}

func newSwitchesEnv(t *testing.T) *switchesEnv {
	t.Helper()
	e := newTokenEnv(t)
	addon := newAddonAt(t, withSection(requestsSection))
	addon.api = e.api
	e.api.addons = addon.store
	return &switchesEnv{tokenEnv: e, addon: addon}
}

// rows decodes one addon's contributions as a list answers them.
func rows(t *testing.T, rec *httptest.ResponseRecorder) addonContributions {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", rec.Code, rec.Body)
	}
	var a addonContributions
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("not a list of contributions: %v %s", err, rec.Body)
	}
	return a
}

func byKey(list []contributionRow) map[string]contributionRow {
	out := map[string]contributionRow{}
	for _, c := range list {
		out[c.Key] = c
	}
	return out
}

func keysOf(list []contributionRow, keep func(contributionRow) bool) []string {
	var out []string
	for _, c := range list {
		if keep(c) {
			out = append(out, c.Key)
		}
	}
	return out
}

func waits(c contributionRow) bool { return c.Waits }

// 19.C3, 19.4.4: settings, addons lists each addon's contributions, each with
// where it goes, its title, whether it waits for approval and its switch, and
// the hash of the manifest they hold for; zae lists every addon's, and one
// addon's that wait. They are the admins' alone.
func TestRC19C3TheListOfEachAddonsContributions(t *testing.T) {
	e := newSwitchesEnv(t)
	if rec := e.addon.post(map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("a scripted install: %d %s", rec.Code, rec.Body)
	}

	rec := e.do(adminPortal, http.MethodGet, "/api/portal/addons", nil)
	var list []installedAddon
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 {
		t.Fatalf("settings, addons: %d %s", rec.Code, rec.Body)
	}
	row := list[0]
	if len(row.ManifestSHA256) != 64 || row.ManifestSHA256 != e.addon.store.addons["requests"].ManifestSHA256 {
		t.Errorf("the row names the manifest its contributions hold for: %q", row.ManifestSHA256)
	}
	person := "who the person is"
	want := []contributionRow{
		{Addon: "requests", contributionView: contributionView{Key: "find", Slot: "search.group", Where: "a group in search", Title: "not in the library",
			Handed: []string{"the words people type in search", person}, Role: "user", Waits: true}, On: true},
		{Addon: "requests", contributionView: contributionView{Key: "asked", Slot: "title.section", Where: "a section on a title's page", Title: "who asked",
			Handed: []string{"the title a person has open", person}, Role: "admin", Waits: true}, On: true},
		{Addon: "requests", contributionView: contributionView{Key: "like", Slot: "title.section", Where: "a section on a title's page", Title: "like this, not in the library",
			Handed: []string{"the title a person has open", person}, Role: "user", Waits: true}, On: true},
		{Addon: "requests", contributionView: contributionView{Key: "discover", Slot: "page", Where: "a page", Title: "discover", Handed: []string{person}, Role: "user", Waits: true}, On: true},
		{Addon: "requests", contributionView: contributionView{Key: "mine", Slot: "page", Where: "a page", Title: "asked for", Handed: []string{person}, Role: "user", Waits: true}, On: true},
		{Addon: "requests", contributionView: contributionView{Key: "title", Slot: "detail", Where: "a page for one thing", Title: "", Handed: []string{person}, Role: "user", Waits: true}, On: true},
	}
	if len(row.Contributions) != len(want) {
		t.Fatalf("the row lists %d contributions, want %d: %+v", len(row.Contributions), len(want), row.Contributions)
	}
	for i, w := range want {
		g := row.Contributions[i]
		if g.Addon != w.Addon || g.Key != w.Key || g.Slot != w.Slot || g.Where != w.Where || g.Title != w.Title ||
			!slices.Equal(g.Handed, w.Handed) || g.Role != w.Role || g.Waits != w.Waits || g.On != w.On {
			t.Errorf("contribution %d: got %+v, want %+v", i, g, w)
		}
	}

	// zae portal contributions: every addon's, as one list.
	all := rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/contributions", nil))
	if len(all.Contributions) != len(want) || all.Contributions[0].Addon != "requests" || all.Contributions[5].Key != "title" {
		t.Errorf("every addon's contributions: %+v", all.Contributions)
	}
	// zae portal contributions approve's plan: one addon's that wait.
	one := rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions?waits=true", nil))
	if one.Addon != "requests" || one.ManifestSHA256 != row.ManifestSHA256 || len(one.Contributions) != 6 {
		t.Errorf("one addon's, with its manifest: %+v", one)
	}
	if rec := e.do(adminCLI, http.MethodGet, "/api/portal/addons/nobody/contributions", nil); rec.Code != http.StatusNotFound {
		t.Errorf("an addon that isn't installed: %d %s", rec.Code, rec.Body)
	}

	// Approved, nothing waits: the plan shows none.
	if rec := e.addon.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("confirmed: %d %s", rec.Code, rec.Body)
	}
	if one := rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions?waits=true", nil)); len(one.Contributions) != 0 {
		t.Errorf("nothing waits: %+v", one.Contributions)
	}
	if one := rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions", nil)); len(keysOf(one.Contributions, waits)) != 0 || len(one.Contributions) != 6 {
		t.Errorf("each is approved: %+v", one.Contributions)
	}

	for _, rt := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/portal/contributions", ""},
		{http.MethodGet, "/api/portal/addons/requests/contributions", ""},
		{http.MethodPatch, "/api/portal/addons/requests/contributions/find", `{"on": false}`},
		{http.MethodPost, "/api/portal/addons/requests/contributions/approve", `{"manifestSha256": "` + row.ManifestSHA256 + `"}`},
	} {
		if rec := e.do(viewerPortal, rt.method, rt.path, rt.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s is the admins': %d", rt.method, rt.path, rec.Code)
		}
		if rec := e.do(nil, rt.method, rt.path, rt.body); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s takes a sign-in: %d", rt.method, rt.path, rec.Code)
		}
	}
	if c := byKey(e.addon.list(t))["find"]; !c.On {
		t.Errorf("a refused switch changes nothing: %+v", c)
	}
}

// list is what settings, addons lists of the addon now.
func (a *addonAt) list(t *testing.T) []contributionRow {
	t.Helper()
	ad, err := a.store.GetAddon(t.Context(), "requests")
	if err != nil {
		t.Fatal(err)
	}
	return contributionRows(*ad)
}

// 19.C3, 19.4.4: on and off switch one contribution, named by its addon and
// its key, and change nothing else of it or of another; off, it is answered
// to no app, and on again, it is answered as before.
func TestRC19C3OnAndOffChangeOnlyThatContribution(t *testing.T) {
	e := newSwitchesEnv(t)
	if rec := e.addon.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	before := e.addon.store.kept(t, "requests")

	rec := e.do(adminCLI, http.MethodPatch, "/api/portal/addons/requests/contributions/like", map[string]any{"on": false})
	var c contributionRow
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &c) != nil || c.Key != "like" || c.On || c.Waits || c.Where != "a section on a title's page" {
		t.Fatalf("off answers the contribution as it is then: %d %s", rec.Code, rec.Body)
	}
	after := e.addon.store.kept(t, "requests")
	for key, was := range before {
		now := after[key]
		if now.On != (key != "like") || now.Approved != was.Approved || now.ApprovedSlot != was.ApprovedSlot ||
			!slices.Equal(now.ApprovedHanded, was.ApprovedHanded) || now.ApprovedRole != was.ApprovedRole || now.Slot != was.Slot {
			t.Errorf("%s: off changes like's switch and nothing else: %+v, was %+v", key, now, was)
		}
	}
	listed := byKey(e.addon.list(t))
	if listed["like"].On || !listed["find"].On {
		t.Errorf("the list shows the switches: %+v", listed)
	}

	rec = e.do(adminPortal, http.MethodPatch, "/api/portal/addons/requests/contributions/like", map[string]any{"on": true})
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &c) != nil || !c.On {
		t.Fatalf("on: %d %s", rec.Code, rec.Body)
	}
	for key, now := range e.addon.store.kept(t, "requests") {
		if !now.On || now.Approved != before[key].Approved {
			t.Errorf("%s: on again, as it was: %+v", key, now)
		}
	}

	for _, bad := range []struct {
		path string
		body any
		code int
	}{
		{"/api/portal/addons/requests/contributions/nope", map[string]any{"on": false}, http.StatusNotFound},
		{"/api/portal/addons/nobody/contributions/find", map[string]any{"on": false}, http.StatusNotFound},
		{"/api/portal/addons/requests/contributions/find", map[string]any{}, http.StatusBadRequest},
		{"/api/portal/addons/requests/contributions/find", map[string]any{"on": "off"}, http.StatusBadRequest},
		{"/api/portal/addons/requests/contributions/find", map[string]any{"on": false, "approved": true}, http.StatusBadRequest},
		{"/api/portal/addons/requests/contributions/find", `{"on": false, "x": "` + strings.Repeat("a", maxContributionBody) + `"}`, http.StatusBadRequest},
	} {
		if rec := e.do(adminCLI, http.MethodPatch, bad.path, bad.body); rec.Code != bad.code {
			t.Errorf("PATCH %s %v: want %d, got %d %s", bad.path, bad.body, bad.code, rec.Code, rec.Body)
		}
	}
	if !e.addon.store.kept(t, "requests")["find"].On {
		t.Error("a refused switch changes nothing")
	}
}

// 19.C3, 19.4.3: an admin approves what waits — every one of an addon's, as
// zae does after showing them, or one, as the portal's approve does — as the
// manifest declares it now, naming the manifest the list showed. One that
// changed since the list is refused, 409, and nothing is approved.
func TestRC19C3ApproveFromWaiting(t *testing.T) {
	e := newSwitchesEnv(t)
	if rec := e.addon.post(map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("a scripted install: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(adminPortal, http.MethodPatch, "/api/portal/addons/requests/contributions/mine", map[string]any{"on": false}); rec.Code != http.StatusOK {
		t.Fatalf("off: %d %s", rec.Code, rec.Body)
	}
	listed := rows(t, e.do(adminPortal, http.MethodGet, "/api/portal/addons/requests/contributions", nil))
	shown := listed.ManifestSHA256

	// The portal's approve: one contribution.
	approved := rows(t, e.do(adminPortal, http.MethodPost, "/api/portal/addons/requests/contributions/approve",
		map[string]any{"manifestSha256": shown, "waitingSha256": byKey(listed.Contributions)["find"].WaitingSHA256, "key": "find"}))
	if w := keysOf(approved.Contributions, waits); !slices.Equal(w, []string{"asked", "like", "discover", "mine", "title"}) {
		t.Errorf("find alone is approved: %v", w)
	}
	if c := e.addon.store.kept(t, "requests")["find"]; c.ApprovedSlot != "search.group" || !slices.Equal(c.ApprovedHanded, []string{"search.words"}) || c.ApprovedRole != "user" {
		t.Errorf("approved as the manifest declares it: %+v", c)
	}

	// The addon is refreshed meanwhile: asked is handed more. The list the
	// admin approves from showed the manifest before.
	s := requests(t)
	asked := contribution(s, "asked")
	asked["params"] = append(asked["params"].([]any), map[string]any{"name": "imdb", "in": "query", "from": "title.imdb"})
	e.addon.serving.set(withSection(encoded(s)))
	if rec := e.addon.post(map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	before := e.addon.store.kept(t, "requests")
	for _, body := range []map[string]any{
		{"manifestSha256": shown, "waitingSha256": listed.WaitingSHA256},
		{"manifestSha256": shown, "waitingSha256": byKey(listed.Contributions)["asked"].WaitingSHA256, "key": "asked"},
	} {
		rec := e.do(adminCLI, http.MethodPost, "/api/portal/addons/requests/contributions/approve", body)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "changed since it was listed") {
			t.Errorf("approving from a list of another manifest: want 409, got %d %s", rec.Code, rec.Body)
		}
	}
	for key, c := range e.addon.store.kept(t, "requests") {
		if c.Approved != before[key].Approved || c.ApprovedSlot != before[key].ApprovedSlot || !slices.Equal(c.ApprovedHanded, before[key].ApprovedHanded) {
			t.Errorf("%s: nothing is approved: %+v, was %+v", key, c, before[key])
		}
	}

	// zae: the plan lists what waits now, and the approval names its manifest.
	plan := rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions?waits=true", nil))
	if plan.ManifestSHA256 == shown || !slices.Equal(keysOf(plan.Contributions, waits), []string{"asked", "like", "discover", "mine", "title"}) {
		t.Fatalf("the plan: %+v", plan)
	}
	if c := byKey(plan.Contributions)["asked"]; !slices.Equal(c.Handed, []string{"the title a person has open", "who the person is"}) || c.Role != "admin" {
		t.Errorf("the plan shows what each is handed, and for whom: %+v", c)
	}
	rec := e.do(adminCLI, http.MethodPost, "/api/portal/addons/requests/contributions/approve",
		map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": plan.WaitingSHA256})
	approved = rows(t, rec)
	if w := keysOf(approved.Contributions, waits); len(w) != 0 {
		t.Errorf("everything that waited is approved: %v", w)
	}
	if got := approvedKeys(t, rec); !slices.Equal(got, []string{"asked", "like", "discover", "mine", "title"}) {
		t.Errorf("the answer names what it approved: %v", got)
	}
	if c := e.addon.store.kept(t, "requests")["asked"]; !slices.Equal(c.ApprovedHanded, []string{"title.kind", "title.id", "title.imdb"}) || c.ApprovedRole != "admin" {
		t.Errorf("asked is approved handed what it is handed now, for the admins: %+v", c)
	}
	if c := byKey(approved.Contributions)["mine"]; c.On || c.Waits {
		t.Errorf("an approval leaves the switch as it is: %+v", c)
	}

	for _, bad := range []struct {
		body any
		code int
	}{
		{map[string]any{}, http.StatusBadRequest},
		{map[string]any{"manifestSha256": plan.ManifestSHA256}, http.StatusBadRequest},
		{map[string]any{"waitingSha256": plan.WaitingSHA256}, http.StatusBadRequest},
		{map[string]any{"manifestSha256": "abc", "waitingSha256": plan.WaitingSHA256}, http.StatusBadRequest},
		{map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": "abc"}, http.StatusBadRequest},
		{map[string]any{"manifestSha256": strings.ToUpper(plan.ManifestSHA256), "waitingSha256": plan.WaitingSHA256}, http.StatusBadRequest},
		{map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": plan.WaitingSHA256, "key": "nope"}, http.StatusNotFound},
		{map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": plan.WaitingSHA256, "approveContributions": true}, http.StatusBadRequest},
	} {
		if rec := e.do(adminCLI, http.MethodPost, "/api/portal/addons/requests/contributions/approve", bad.body); rec.Code != bad.code {
			t.Errorf("approve %v: want %d, got %d %s", bad.body, bad.code, rec.Code, rec.Body)
		}
	}
	if rec := e.do(adminCLI, http.MethodPost, "/api/portal/addons/nobody/contributions/approve",
		map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": plan.WaitingSHA256}); rec.Code != http.StatusNotFound {
		t.Errorf("an addon that isn't installed: %d %s", rec.Code, rec.Body)
	}

	// Nothing waits now: the plan shows none, and an approval of it approves
	// nothing and says so.
	plan = rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions?waits=true", nil))
	if len(plan.Contributions) != 0 {
		t.Fatalf("nothing waits: %+v", plan.Contributions)
	}
	rec = e.do(adminCLI, http.MethodPost, "/api/portal/addons/requests/contributions/approve",
		map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": plan.WaitingSHA256})
	if got := approvedKeys(t, rec); rec.Code != http.StatusOK || len(got) != 0 {
		t.Errorf("nothing is approved, and the answer says so: %d %s", rec.Code, rec.Body)
	}
}

// approvedKeys are the keys an approval answers it approved; it names them,
// an empty list where it approved nothing.
func approvedKeys(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var a struct {
		Approved *[]string `json:"approved"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || a.Approved == nil {
		t.Fatalf("an approval answers what it approved: %v %s", err, rec.Body)
	}
	return *a.Approved
}

// 19.C3, the review's probes: under the same manifest, what waits may not be
// what the list showed — the addon removed and installed again, or a chart
// addon upgraded and rolled back, between zae's plan and its call. The call
// sends back the fingerprint of what its plan showed waiting, and where what
// waits is another, nothing is approved, 409.
func TestRC19C3AnApprovalApprovesOnlyWhatThePlanShowed(t *testing.T) {
	t.Run("removed and installed again", func(t *testing.T) {
		e := newSwitchesEnv(t)
		if rec := e.addon.confirm(); rec.Code != http.StatusOK {
			t.Fatalf("install: %d %s", rec.Code, rec.Body)
		}
		// A refresh hands asked more: it waits.
		s := requests(t)
		asked := contribution(s, "asked")
		asked["params"] = append(asked["params"].([]any), map[string]any{"name": "imdb", "in": "query", "from": "title.imdb"})
		e.addon.serving.set(withSection(encoded(s)))
		if rec := e.addon.post(map[string]any{}); rec.Code != http.StatusOK {
			t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
		}
		plan := rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions?waits=true", nil))
		if !slices.Equal(keysOf(plan.Contributions, waits), []string{"asked"}) {
			t.Fatalf("the plan shows asked waiting: %+v", plan.Contributions)
		}
		// Removed, and installed again from the same manifest by a script.
		delete(e.addon.store.addons, "requests")
		if rec := e.addon.post(map[string]any{}); rec.Code != http.StatusOK {
			t.Fatalf("installed again: %d %s", rec.Code, rec.Body)
		}
		if e.addon.store.addons["requests"].ManifestSHA256 != plan.ManifestSHA256 {
			t.Fatal("the same manifest")
		}
		rec := e.do(adminCLI, http.MethodPost, "/api/portal/addons/requests/contributions/approve",
			map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": plan.WaitingSHA256})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "what waits for your approval changed since it was listed") {
			t.Errorf("what waits is not what the plan showed: want 409, got %d %s", rec.Code, rec.Body)
		}
		for key, c := range e.addon.store.kept(t, "requests") {
			if c.Approved {
				t.Errorf("%s: nothing is approved: %+v", key, c)
			}
		}
	})

	t.Run("a chart's upgrade and its rollback", func(t *testing.T) {
		e := newSwitchesEnv(t)
		if rec := e.addon.confirm(); rec.Code != http.StatusOK {
			t.Fatalf("install: %d %s", rec.Code, rec.Body)
		}
		if rec := e.do(adminCLI, http.MethodPatch, "/api/portal/addons/requests/contributions/like", map[string]any{"on": false}); rec.Code != http.StatusOK {
			t.Fatalf("off: %d %s", rec.Code, rec.Body)
		}
		plan := rows(t, e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions?waits=true", nil))
		listed := rows(t, e.do(adminPortal, http.MethodGet, "/api/portal/addons/requests/contributions", nil))
		if len(plan.Contributions) != 0 {
			t.Fatalf("nothing waits: %+v", plan.Contributions)
		}
		// The upgrade drops find and like; the rollback brings them back, new.
		s := requests(t)
		var kept []any
		for _, c := range s["contributions"].([]any) {
			if k := c.(map[string]any)["key"]; k != "find" && k != "like" {
				kept = append(kept, c)
			}
		}
		s["contributions"] = kept
		e.addon.serving.set(withSection(encoded(s)))
		if rec := e.addon.post(map[string]any{}); rec.Code != http.StatusOK {
			t.Fatalf("upgrade: %d %s", rec.Code, rec.Body)
		}
		e.addon.serving.set(withSection(requestsSection))
		if rec := e.addon.post(map[string]any{}); rec.Code != http.StatusOK {
			t.Fatalf("rollback: %d %s", rec.Code, rec.Body)
		}
		if e.addon.store.addons["requests"].ManifestSHA256 != plan.ManifestSHA256 {
			t.Fatal("the same manifest")
		}
		rec := e.do(adminCLI, http.MethodPost, "/api/portal/addons/requests/contributions/approve",
			map[string]any{"manifestSha256": plan.ManifestSHA256, "waitingSha256": plan.WaitingSHA256})
		if rec.Code != http.StatusConflict {
			t.Errorf("find and like wait, which the plan never showed: want 409, got %d %s", rec.Code, rec.Body)
		}
		// The portal's approve of like names what its row showed of it.
		rec = e.do(adminPortal, http.MethodPost, "/api/portal/addons/requests/contributions/approve",
			map[string]any{"manifestSha256": listed.ManifestSHA256, "waitingSha256": byKey(listed.Contributions)["like"].WaitingSHA256, "key": "like"})
		if rec.Code != http.StatusConflict {
			t.Errorf("like waits, which its row showed approved: want 409, got %d %s", rec.Code, rec.Body)
		}
		kept2 := e.addon.store.kept(t, "requests")
		if kept2["find"].Approved || kept2["like"].Approved {
			t.Errorf("nothing is approved: %+v", kept2)
		}
		// Listed again, it is approved as its row shows it.
		again := byKey(rows(t, e.do(adminPortal, http.MethodGet, "/api/portal/addons/requests/contributions", nil)).Contributions)["like"]
		rec = e.do(adminPortal, http.MethodPost, "/api/portal/addons/requests/contributions/approve",
			map[string]any{"manifestSha256": listed.ManifestSHA256, "waitingSha256": again.WaitingSHA256, "key": "like"})
		if got := approvedKeys(t, rec); rec.Code != http.StatusOK || !slices.Equal(got, []string{"like"}) {
			t.Errorf("listed again, like is approved: %d %s", rec.Code, rec.Body)
		}
	})
}

// 19.C3, the review: on shows the contribution it hands the addon's data to
// again, read at its own route, before it asks.
func TestRC19C3OnShowsTheContributionFirst(t *testing.T) {
	e := newSwitchesEnv(t)
	if rec := e.addon.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	rec := e.do(adminCLI, http.MethodGet, "/api/portal/addons/requests/contributions/asked", nil)
	var c contributionRow
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &c) != nil || c.Key != "asked" || c.Where != "a section on a title's page" ||
		c.Title != "who asked" || c.Role != "admin" || !slices.Equal(c.Handed, []string{"the title a person has open", "who the person is"}) {
		t.Errorf("one contribution, as the list has it: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/portal/addons/requests/contributions/nope", "/api/portal/addons/nobody/contributions/asked"} {
		if rec := e.do(adminCLI, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: want 404, got %d", path, rec.Code)
		}
	}
	if rec := e.do(viewerPortal, http.MethodGet, "/api/portal/addons/requests/contributions/asked", nil); rec.Code != http.StatusForbidden {
		t.Errorf("the admins' alone: %d", rec.Code)
	}
}

// 19.C3, 19.4.4 and ADR-0025: portal-api declares `zae portal contributions`,
// `contributions on`, `off` and `approve` in its own descriptor, in the words
// of section 19.13, and each call, plan and read of them is a route its
// router serves, with the declared method; the descriptor holds to the rules
// it holds every other to.
func TestRC19C3PortalDeclaresTheSwitchesAndTheirRoutes(t *testing.T) {
	closed, _ := auth.NewJWTVerifier(t.Context(), "http://127.0.0.1:1/realms/none", "", "zaentrum-admin", false, false)
	r := chi.NewRouter()
	(&API{addons: newFakeStore()}).Register(r, auth.NewMiddleware(closed, auth.Policy{AdminRole: "zaentrum-admin", AddonRole: "zaentrum-addon"}))
	routes := map[string]bool{}
	_ = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes[method+" "+strings.TrimSuffix(route, "/")] = true
		return nil
	})

	d := ownDescriptor()
	declared := map[string]Command{}
	for _, c := range d.Commands {
		declared[c.Name] = c
	}
	for _, want := range []struct{ name, method, path string }{
		{"contributions", "GET", "/contributions"},
		{"contributions on", "PATCH", "/addons/{addon}/contributions/{key}"},
		{"contributions off", "PATCH", "/addons/{addon}/contributions/{key}"},
		{"contributions approve", "POST", "/addons/{addon}/contributions/approve"},
	} {
		c, ok := declared[want.name]
		if !ok || c.Method != want.method || c.Path != want.path || c.Role != "admin" {
			t.Errorf("portal-api declares %q as %s %s for admins: %+v", want.name, want.method, want.path, c)
		}
	}
	if missing := notServed(d, routes); len(missing) != 0 {
		t.Errorf("portal-api declares what its router does not serve: %v", missing)
	}
	if why := d.breaks(&platformService{name: portalServiceName, base: portalServiceBase}); why != "" {
		t.Errorf("portal-api's own descriptor breaks a rule: %s", why)
	}

	// The words: the list's columns, approved or waiting, on or off, and the
	// approval's plan with its question.
	words := func(raw json.RawMessage) string { return string(raw) }
	list := words(declared["contributions"].Output)
	for _, heading := range []string{"addon", "key", "where", "title", "approved", "on"} {
		if !strings.Contains(list, `{"heading":"`+heading+`"`) {
			t.Errorf("the list's columns are addon, key, where, title, approved and on: %s", list)
		}
	}
	for _, value := range []string{`"false":"approved","true":"waiting"`, `"false":"off","true":"on"`} {
		if !strings.Contains(list, value) {
			t.Errorf("approved or waiting, on or off: %s", list)
		}
	}
	approve := declared["contributions approve"]
	if !strings.Contains(words(approve.Confirm), `"text":"approve what {addon} adds to the apps?"`) ||
		!strings.Contains(words(approve.Confirm), `"path":"/addons/{addon}/contributions?waits=true"`) ||
		!strings.Contains(words(approve.Confirm), `"title":"waits for your approval"`) ||
		!strings.Contains(words(approve.Confirm), `"admin":"admins only"`) ||
		!strings.Contains(words(approve.Confirm), `{"heading":"handed","path":"handed"}`) {
		t.Errorf("approve shows what each that waits is handed, and asks: %s", approve.Confirm)
	}
	if words(approve.Body) != `{"manifestSha256":"{plan.manifestSha256}","waitingSha256":"{plan.waitingSha256}"}` {
		t.Errorf("approve names the manifest and what waited, as its plan showed them: %s", approve.Body)
	}
	// Where nothing waits, the plan says so in place of the question, and
	// the answer where it approved nothing.
	for _, want := range []string{`{"text":"nothing waits for your approval","when":{"path":"contributions","set":false}}`,
		`{"text":"approve what {addon} adds to the apps?","when":{"path":"contributions","set":true}}`} {
		if !strings.Contains(words(approve.Confirm), want) {
			t.Errorf("approve's plan: %s, want %s", approve.Confirm, want)
		}
	}
	if !strings.Contains(words(approve.Output), `{"text":"nothing was approved","when":{"path":"approved","set":false}}`) {
		t.Errorf("approve's answer says where nothing was approved: %s", approve.Output)
	}

	// Each that changes something asks: on after showing the contribution, at
	// its own route, off without a plan.
	if c := declared["contributions on"].Confirm; !strings.Contains(words(c), `"path":"/addons/{addon}/contributions/{key}"`) ||
		!strings.Contains(words(c), `{"label":"handed","path":"handed"}`) || !strings.Contains(words(c), `"admin":"admins only"`) ||
		!strings.Contains(words(c), `{"label":"where","path":"where"}`) || !strings.Contains(words(c), `{"label":"title","path":"title"}`) {
		t.Errorf("on shows where it goes, its title, what it is handed and admins only before it asks: %s", c)
	}
	if c := declared["contributions off"].Confirm; words(c) != `{}` {
		t.Errorf("off asks, without a plan: %s", c)
	}
	// A test mail, a reading of the backups' claim, a backup, a measuring of
	// the volumes and an alert marked as seen change no setting and take
	// nothing away: they ask nothing.
	asksNothing := map[string]bool{"mail test": true, "backups look": true, "backups now": true, "storage measure": true,
		"alerts read": true, "alerts read-all": true}
	for _, c := range d.Commands {
		if !asksNothing[c.Name] && c.Method != http.MethodGet && len(c.Confirm) == 0 {
			t.Errorf("%q changes something and asks nothing", c.Name)
		}
	}
	if words(declared["contributions on"].Body) != `{"on":true}` || words(declared["contributions off"].Body) != `{"on":false}` {
		t.Errorf("on and off: %s, %s", declared["contributions on"].Body, declared["contributions off"].Body)
	}
}

// 19.C3: a contribution keyed approve is switched as any other: the route of
// the approval is no contribution's.
func TestRC19C3AContributionKeyedApproveIsSwitchedAsAnyOther(t *testing.T) {
	e := newTokenEnv(t)
	s := requests(t)
	contribution(s, "discover")["key"] = "approve"
	addon := newAddonAt(t, withSection(encoded(s)))
	addon.api = e.api
	e.api.addons = addon.store
	if rec := addon.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	rec := e.do(adminCLI, http.MethodPatch, "/api/portal/addons/requests/contributions/approve", map[string]any{"on": false})
	if rec.Code != http.StatusOK || addon.store.kept(t, "requests")["approve"].On {
		t.Errorf("switched off: %d %s", rec.Code, rec.Body)
	}
	rec = e.do(adminCLI, http.MethodPost, "/api/portal/addons/requests/contributions/approve", map[string]any{
		"manifestSha256": addon.store.addons["requests"].ManifestSHA256, "waitingSha256": model.WaitingFingerprint(addon.store.addons["requests"].Contributions, "")})
	if rec.Code != http.StatusOK || addon.store.kept(t, "requests")["approve"].On {
		t.Errorf("the approval is the approval's route, and leaves the switch: %d %s", rec.Code, rec.Body)
	}
}
