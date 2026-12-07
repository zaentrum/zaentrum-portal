package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// approvingStore is the registry as the store writes an install: what an
// addon adds to the apps is kept with its approval, decided against what the
// registry held as the store decides it, so the next install reads it back.
type approvingStore struct{ *fakeAddonStore }

func (f approvingStore) InstallAddon(ctx context.Context, in store.AddonInstall) ([]model.AddonContribution, error) {
	if _, err := f.fakeAddonStore.InstallAddon(ctx, in); err != nil {
		return nil, err
	}
	ad := in.Addon
	ad.Components = in.Components
	ad.Contributions = model.ApproveContributions(f.addons[ad.Key].Contributions, in.Contributions, in.ApproveContributions)
	f.addons[ad.Key] = ad
	f.apps[in.App.Key] = in.App
	for _, c := range in.Components {
		f.claims[c.Workload] = ad.Key
	}
	return ad.Contributions, nil
}

// kept is what the registry keeps of each contribution of an addon, by key.
func (f approvingStore) kept(t *testing.T, addon string) map[string]model.AddonContribution {
	t.Helper()
	out := map[string]model.AddonContribution{}
	for _, c := range f.addons[addon].Contributions {
		out[c.Key] = c
	}
	return out
}

// adds is the list an install's check and its answer carry.
func adds(t *testing.T, rec *httptest.ResponseRecorder) []contributionView {
	t.Helper()
	var a struct {
		Adds *[]contributionView `json:"adds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || a.Adds == nil {
		t.Fatalf("the answer lists what the addon adds to the apps: %v %s", err, rec.Body)
	}
	return *a.Adds
}

func waiting(list []contributionView) []string {
	var out []string
	for _, c := range list {
		if c.Waits {
			out = append(out, c.Key)
		}
	}
	return out
}

// addonAt serves descriptor at an address an install takes, and installs from
// it into a registry that keeps approvals.
type addonAt struct {
	t       *testing.T
	serving *servingAddon
	address string
	store   approvingStore
	api     *API
}

func newAddonAt(t *testing.T, descriptor string) *addonAt {
	t.Helper()
	s := &servingAddon{body: descriptor}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	st := approvingStore{newFakeStore()}
	return &addonAt{t: t, serving: s, address: strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), store: st, api: &API{addons: st}}
}

func (a *addonAt) post(body map[string]any) *httptest.ResponseRecorder {
	a.t.Helper()
	body["proxyUrl"] = a.address
	return postInstall(a.t, a.api, body)
}

// confirm is an install an admin confirmed in the check: the check first, then
// the install that approves what it listed, naming the manifest it read.
func (a *addonAt) confirm() *httptest.ResponseRecorder {
	a.t.Helper()
	check := a.post(map[string]any{"dryRun": true})
	if check.Code != http.StatusOK {
		return check
	}
	return a.post(map[string]any{"approveContributions": true, "manifestSha256": checkedHash(a.t, check)})
}

// checkedHash is the hash of the manifest a check read, as it answers it.
func checkedHash(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var a struct {
		ManifestSHA256 string `json:"manifestSha256"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || len(a.ManifestSHA256) != 64 {
		t.Fatalf("the check answers the hash of the manifest it read: %v %s", err, rec.Body)
	}
	return a.ManifestSHA256
}

// 19.C2, 19.4.3 and the Words of 19.13: the install's check lists each
// contribution — where it goes, its title, and what the addon is handed for
// it — in the words of the portal and of zae, and writes nothing.
func TestRC19C2TheCheckListsEachContributionInWords(t *testing.T) {
	rec, fake := installServed(t, "", withSection(requestsSection), true)
	if rec.Code != http.StatusOK || len(fake.installs) != 0 {
		t.Fatalf("a check writes nothing: %d %s, %d installs", rec.Code, rec.Body, len(fake.installs))
	}
	person := "who the person is"
	want := []contributionView{
		{Key: "find", Slot: "search.group", Where: "a group in search", Title: "not in the library",
			Handed: []string{"the words people type in search", person}},
		{Key: "asked", Slot: "title.section", Where: "a section on a title's page", Title: "who asked",
			Handed: []string{"the title a person has open", person}},
		{Key: "like", Slot: "title.section", Where: "a section on a title's page", Title: "like this, not in the library",
			Handed: []string{"the title a person has open", person}},
		{Key: "discover", Slot: "page", Where: "a page", Title: "discover", Handed: []string{person}},
		{Key: "mine", Slot: "page", Where: "a page", Title: "asked for", Handed: []string{person}},
		{Key: "title", Slot: "detail", Where: "a page for one thing", Title: "", Handed: []string{person}},
	}
	got := adds(t, rec)
	if len(got) != len(want) {
		t.Fatalf("the check lists %d contributions, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Key != w.Key || g.Slot != w.Slot || g.Where != w.Where || g.Title != w.Title || !slices.Equal(g.Handed, w.Handed) {
			t.Errorf("contribution %d: %+v, want %+v", i, g, w)
		}
	}
	// Not installed yet: without approval each would wait.
	if w := waiting(got); len(w) != 6 {
		t.Errorf("a check without approveContributions says each would wait: %v", w)
	}

	// A check with the approval the install will carry says none waits.
	a := newAddonAt(t, withSection(requestsSection))
	if w := waiting(adds(t, a.post(map[string]any{"dryRun": true, "approveContributions": true}))); len(w) != 0 {
		t.Errorf("a check with approveContributions says none would wait: %v", w)
	}

	// An addon that adds nothing to the apps lists nothing; a section of a
	// schema the platform doesn't know lists nothing and says the sentence.
	rec, _ = installServed(t, "", `{"capabilityVersion": 2, "service": "requests", "version": "1.0.0"}`, true)
	if got := adds(t, rec); len(got) != 0 {
		t.Errorf("no section, nothing listed: %+v", got)
	}
	rec, _ = installServed(t, "", withSection(`{"schema": 2, "contributions": [{"key": "x", "slot": "home.row"}]}`), true)
	if got := adds(t, rec); len(got) != 0 || answered(t, rec).ContributionsNote != appsSetAside {
		t.Errorf("a section set aside lists nothing and says so: %s", rec.Body)
	}
}

// 19.C2: confirming the install approves what the check listed — the portal
// and zae send approveContributions — and a scripted install without it
// installs the addon, and its contributions wait.
func TestRC19C2ConfirmingApprovesAndAScriptedInstallLeavesThemWaiting(t *testing.T) {
	confirmed := newAddonAt(t, withSection(requestsSection))
	rec := confirmed.confirm()
	if rec.Code != http.StatusOK || len(confirmed.store.installs) != 1 {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	if w := waiting(adds(t, rec)); len(w) != 0 {
		t.Errorf("confirmed, none waits: %v", w)
	}
	in := confirmed.store.installs[0]
	if !in.ApproveContributions || len(in.Contributions) != 6 {
		t.Fatalf("the store is told the contributions and their approval: %+v", in.Contributions)
	}
	for key, c := range confirmed.store.kept(t, "requests") {
		if !c.Approved || c.ApprovedSlot != c.Slot || !slices.Equal(c.ApprovedHanded, c.Handed) {
			t.Errorf("%s is approved as it is: %+v", key, c)
		}
	}
	if c := confirmed.store.kept(t, "requests")["asked"]; c.Slot != "title.section" || !slices.Equal(c.Handed, []string{"title.kind", "title.id"}) {
		t.Errorf("the registry keeps its slot and what it is handed: %+v", c)
	}

	scripted := newAddonAt(t, withSection(requestsSection))
	rec = scripted.post(map[string]any{})
	if rec.Code != http.StatusOK || len(scripted.store.installs) != 1 {
		t.Fatalf("a scripted install without approval installs the addon: %d %s", rec.Code, rec.Body)
	}
	if w := waiting(adds(t, rec)); len(w) != 6 {
		t.Errorf("its answer says each waits: %v", w)
	}
	for key, c := range scripted.store.kept(t, "requests") {
		if c.Approved || c.ApprovedSlot != "" {
			t.Errorf("%s waits, nothing of it approved: %+v", key, c)
		}
	}
	// Installed again, unchanged and still without approval: they still wait.
	if w := waiting(adds(t, scripted.post(map[string]any{}))); len(w) != 6 {
		t.Errorf("a refresh approves nothing that waits: %v", w)
	}
	// Confirmed later, they are approved.
	if w := waiting(adds(t, scripted.confirm())); len(w) != 0 {
		t.Errorf("an install confirmed later approves them: %v", w)
	}
}

// 19.C2: a refresh approves nothing. What asks for nothing more stays
// approved — unchanged, handed less, or retitled, as nothing but its slot and
// what it is handed is approved — with what was approved kept; what is new or
// handed more waits; what the manifest no longer declares goes. Its check
// says which would wait.
func TestRC19C2ARefreshKeepsWhatWasApprovedAndWhatAsksForMoreWaits(t *testing.T) {
	a := newAddonAt(t, withSection(requestsSection))
	if rec := a.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}

	s := requests(t)
	asked := contribution(s, "asked") // handed less: the title's id alone
	asked["params"] = []any{map[string]any{"name": "id", "in": "path", "from": "title.id"}}
	set(s, "/api/requests/{id}", "contributions", 1, "read", "path")
	like := contribution(s, "like") // handed more: its identity outside the library too
	like["params"] = append(like["params"].([]any), map[string]any{"name": "imdb", "in": "query", "from": "title.imdb"})
	contribution(s, "discover")["title"] = "discover more" // retitled
	soon := copied(s, "discover", "soon")                  // new
	soon["title"] = "coming soon"
	var kept []any // mine goes
	for _, c := range s["contributions"].([]any) {
		if c.(map[string]any)["key"] != "mine" {
			kept = append(kept, c)
		}
	}
	s["contributions"] = kept
	add(s, soon)
	a.serving.set(withSection(encoded(s)))

	check := a.post(map[string]any{"dryRun": true})
	if w := waiting(adds(t, check)); !slices.Equal(w, []string{"like", "soon"}) || len(a.store.installs) != 1 {
		t.Errorf("the refresh's check says which would wait, and writes nothing: %v, %d installs", w, len(a.store.installs))
	}

	rec := a.post(map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	if w := waiting(adds(t, rec)); !slices.Equal(w, []string{"like", "soon"}) {
		t.Errorf("the refresh's answer says which wait: %v", w)
	}
	got := a.store.kept(t, "requests")
	for _, key := range []string{"find", "asked", "discover", "title"} {
		if !got[key].Approved {
			t.Errorf("%s asks for nothing more and stays approved: %+v", key, got[key])
		}
	}
	if c := got["asked"]; !slices.Equal(c.Handed, []string{"title.id"}) || !slices.Equal(c.ApprovedHanded, []string{"title.kind", "title.id"}) {
		t.Errorf("handed less, what was approved is kept as it was approved: %+v", c)
	}
	if c := got["like"]; c.Approved || c.ApprovedSlot != "title.section" || !slices.Equal(c.ApprovedHanded, []string{"title.kind", "title.tmdb"}) ||
		!slices.Equal(c.Handed, []string{"title.kind", "title.tmdb", "title.imdb"}) {
		t.Errorf("handed more, it waits, and what was approved of it stays: %+v", c)
	}
	if c := got["soon"]; c.Approved || c.ApprovedSlot != "" {
		t.Errorf("new, it waits: %+v", c)
	}
	if _, ok := got["mine"]; ok || len(got) != 6 {
		t.Errorf("one the manifest no longer declares goes: %+v", got)
	}

	// Declared again, what went is new, and waits.
	a.serving.set(withSection(requestsSection))
	if w := waiting(adds(t, a.post(map[string]any{}))); !slices.Contains(w, "mine") {
		t.Errorf("what went and came back is new, and waits: %v", w)
	}
}

// 19.C2: a contribution that moved to another slot waits, with the slot it
// was approved in kept; back in that slot, it asks for nothing more.
func TestRC19C2AContributionThatMovedWaits(t *testing.T) {
	section := func(slot string) string {
		return withSection(`{"schema": 1, "contributions": [{"key": "news", "slot": "` + slot + `", "title": "news",
		  "read": {"path": "/api/news"}, "show": {"template": "cards", "card": {"title": "{title}"}}}]}`)
	}
	a := newAddonAt(t, section("title.section"))
	if rec := a.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	a.serving.set(section("search.group"))
	if w := waiting(adds(t, a.post(map[string]any{}))); !slices.Equal(w, []string{"news"}) {
		t.Errorf("moved to another slot, it waits: %v", w)
	}
	if c := a.store.kept(t, "requests")["news"]; c.Slot != "search.group" || c.ApprovedSlot != "title.section" {
		t.Errorf("the slot it was approved in is kept: %+v", c)
	}
	a.serving.set(section("title.section"))
	if w := waiting(adds(t, a.post(map[string]any{}))); len(w) != 0 {
		t.Errorf("back in the slot it was approved in, it waits no more: %v", w)
	}
}

// 19.C2: a refresh whose section breaks a rule is refused and writes nothing
// (19.C1), so what was approved stays as it was.
func TestRC19C2ARefreshThatBreaksARuleKeepsWhatWasApproved(t *testing.T) {
	a := newAddonAt(t, withSection(requestsSection))
	if rec := a.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	before := a.store.addons["requests"]
	s := requests(t)
	contribution(s, "find")["params"] = []any{map[string]any{"name": "q", "from": "title.id"}}
	a.serving.set(withSection(encoded(s)))
	for _, approve := range []bool{false, true} {
		rec := a.post(map[string]any{"approveContributions": approve})
		if rec.Code != http.StatusUnprocessableEntity || len(a.store.installs) != 1 {
			t.Fatalf("a refresh that breaks a rule is refused: %d %s, %d installs", rec.Code, rec.Body, len(a.store.installs))
		}
	}
	after := a.store.addons["requests"]
	if after.ManifestSHA256 != before.ManifestSHA256 || len(after.Contributions) != 6 {
		t.Fatalf("the old section is kept: %+v", after.Contributions)
	}
	for _, c := range after.Contributions {
		if !c.Approved {
			t.Errorf("%s stays approved: %+v", c.Key, c)
		}
	}
}

// 19.C2: a chart addon's registration is an install nobody confirmed — its
// chart's plan holds no manifest — so what it adds waits; its upgrade is a
// refresh: what was approved stays, and what is new waits.
func TestRC19C2AChartAddonsUpgradeIsARefresh(t *testing.T) {
	e := newChartEnv(t)
	st := approvingStore{e.store}
	e.api.addons = st
	e.api.workloads = fakeWorkloads{available: true}
	e.kube.Put("zaentrums", map[string]any{"metadata": map[string]any{"name": "zaentrum"}, "spec": map[string]any{"hostname": "zaentrum.example.org"}})
	served := decodeManifest(t, chartManifest)
	served.CapabilityVersion = 2
	served.Extends = json.RawMessage(`{"chino": ` + requestsSection + `}`)
	e.api.registration.fetch = func(context.Context, string) (Descriptor, error) { return served, nil }
	e.seed("example", map[string]any{"chart": map[string]any{"ref": "oci://registry.example.org/charts/example", "version": "1.2.0"}}, nil)
	e.kube.SetStatus(addonPlural, "example", readyStatus(e, "1.2.0", "example"))
	e.api.syncChartAddons(context.Background())
	if len(st.installs) != 1 || st.installs[0].ApproveContributions {
		t.Fatalf("registered once, approving nothing: %d installs", len(st.installs))
	}
	for key, c := range st.kept(t, "example") {
		if c.Approved {
			t.Errorf("%s of a chart addon nobody approved waits: %+v", key, c)
		}
	}

	// An admin approves them (as settings and zae portal contributions
	// approve will), and the chart is upgraded: its new manifest adds a page.
	ad := st.addons["example"]
	ad.Contributions = model.ApproveContributions(nil, ad.Contributions, true)
	st.addons["example"] = ad
	s := requests(t)
	soon := copied(s, "discover", "soon")
	soon["title"] = "coming soon"
	s["contributions"] = slices.DeleteFunc(s["contributions"].([]any), func(c any) bool { return c.(map[string]any)["key"] == "discover" })
	add(s, soon)
	served.Extends = json.RawMessage(`{"chino": ` + encoded(s) + `}`)
	e.kube.SetStatus(addonPlural, "example", readyStatus(e, "1.3.0", "example"))
	e.api.syncChartAddons(context.Background())
	if len(st.installs) != 2 || st.installs[1].ApproveContributions {
		t.Fatalf("the upgrade registers it again, approving nothing: %d installs", len(st.installs))
	}
	got := st.kept(t, "example")
	for _, key := range []string{"find", "asked", "like", "mine", "title"} {
		if !got[key].Approved {
			t.Errorf("%s was approved before and stays: %+v", key, got[key])
		}
	}
	if got["soon"].Approved {
		t.Errorf("what the upgrade adds waits: %+v", got["soon"])
	}
	if _, ok := got["discover"]; ok {
		t.Errorf("what the upgrade dropped goes: %+v", got)
	}
}

// 19.C2: the approval of each contribution, as the store decides it when an
// install or a refresh writes them.
func TestRC19C2TheApprovalOfEachContribution(t *testing.T) {
	c := func(key, slot string, handed ...string) model.AddonContribution {
		return model.AddonContribution{Key: key, Slot: slot, Handed: handed}
	}
	approved := model.ApproveContributions(nil, []model.AddonContribution{
		c("find", "search.group", "search.words"), c("asked", "title.section", "title.kind", "title.id"), c("discover", "page"),
	}, true)
	for _, a := range approved {
		if !a.Approved || a.ApprovedSlot != a.Slot || !slices.Equal(a.ApprovedHanded, a.Handed) {
			t.Errorf("approved as it is: %+v", a)
		}
	}
	for name, tc := range map[string]struct {
		next  model.AddonContribution
		waits bool
	}{
		"unchanged":                {c("find", "search.group", "search.words"), false},
		"handed less":              {c("asked", "title.section", "title.id"), false},
		"handed the same, reorder": {c("asked", "title.section", "title.id", "title.kind"), false},
		"handed more":              {c("asked", "title.section", "title.kind", "title.id", "title.tvdb"), true},
		"handed another":           {c("asked", "title.section", "title.tmdb"), true},
		"moved":                    {c("discover", "detail"), true},
		"new":                      {c("soon", "page"), true},
		"a page, as ever":          {c("discover", "page"), false},
	} {
		got := model.ApproveContributions(approved, []model.AddonContribution{tc.next}, false)
		if len(got) != 1 || got[0].Approved == tc.waits {
			t.Errorf("%s: %+v, want waits %v", name, got, tc.waits)
		}
	}
	// What is gone is not kept, and what was approved of a contribution that
	// waits is kept until it is approved again.
	moved := model.ApproveContributions(approved, []model.AddonContribution{c("discover", "detail")}, false)
	if len(moved) != 1 || moved[0].ApprovedSlot != "page" {
		t.Errorf("only what next holds, with what was approved of it: %+v", moved)
	}
	if again := model.ApproveContributions(moved, []model.AddonContribution{c("discover", "detail")}, true); !again[0].Approved || again[0].ApprovedSlot != "detail" {
		t.Errorf("approved again where it is now: %+v", again)
	}
}

// 19.C2: what an install approves is what its check listed. The check answers
// the hash of the manifest it read, the one the install keeps; an install that
// approves names it. One whose addon changed since the check is refused, 409,
// with the sentence that says so, and writes and approves nothing; one that
// approves without naming a check is refused, 400. An install that approves
// nothing names none.
func TestRC19C2AnApprovalIsOfTheManifestTheCheckRead(t *testing.T) {
	a := newAddonAt(t, withSection(requestsSection))
	check := a.post(map[string]any{"dryRun": true})
	hash := checkedHash(t, check)

	// The addon changes after the check: what the check listed is not what
	// would be installed.
	s := requests(t)
	contribution(s, "like")["params"] = append(contribution(s, "like")["params"].([]any), map[string]any{"name": "imdb", "in": "query", "from": "title.imdb"})
	a.serving.set(withSection(encoded(s)))
	rec := a.post(map[string]any{"approveContributions": true, "manifestSha256": hash})
	if rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != changedSinceCheck || len(a.store.installs) != 0 {
		t.Fatalf("an install of another manifest than the check read: want 409 and %q, nothing written; got %d %s, %d installs", changedSinceCheck, rec.Code, rec.Body, len(a.store.installs))
	}
	rec = a.post(map[string]any{"approveContributions": true})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "manifestSha256") || len(a.store.installs) != 0 {
		t.Fatalf("an approval that names no check: want 400 naming manifestSha256, nothing written; got %d %s", rec.Code, rec.Body)
	}

	// Checked again, the install names what that check read, and approves it.
	again := a.post(map[string]any{"dryRun": true})
	if checkedHash(t, again) == hash {
		t.Fatal("another manifest has another hash")
	}
	rec = a.post(map[string]any{"approveContributions": true, "manifestSha256": checkedHash(t, again)})
	if rec.Code != http.StatusOK || len(a.store.installs) != 1 || a.store.installs[0].Addon.ManifestSHA256 != checkedHash(t, again) {
		t.Fatalf("the install approves what the check listed: %d %s", rec.Code, rec.Body)
	}
	if w := waiting(adds(t, rec)); len(w) != 0 {
		t.Errorf("approved, none waits: %v", w)
	}

	// An install that approves nothing names no check.
	b := newAddonAt(t, withSection(requestsSection))
	if rec := b.post(map[string]any{}); rec.Code != http.StatusOK || len(b.store.installs) != 1 {
		t.Errorf("an install without approval needs no hash: %d %s", rec.Code, rec.Body)
	}
}

// 19.C2: a contribution whose role widens — from the admins to everyone signed
// in, named or by naming none — is handed to more people, and waits like one
// handed more; one that narrows to the admins stays approved. What was
// approved of each is kept: its role among it.
func TestRC19C2AContributionWhoseRoleWidensWaits(t *testing.T) {
	a := newAddonAt(t, withSection(requestsSection))
	if rec := a.confirm(); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	if c := a.store.kept(t, "requests")["asked"]; c.Role != "admin" || c.ApprovedRole != "admin" {
		t.Fatalf("the registry keeps its role and the role approved: %+v", c)
	}
	if c := a.store.kept(t, "requests")["find"]; c.Role != "user" || c.ApprovedRole != "user" {
		t.Fatalf("a contribution that names no role is for users: %+v", c)
	}

	for _, widened := range []any{"user", nil} {
		s := requests(t)
		set(s, widened, "contributions", 1, "role") // asked, for the admins
		contribution(s, "find")["role"] = "admin"
		a.serving.set(withSection(encoded(s)))
		rec := a.post(map[string]any{})
		if w := waiting(adds(t, rec)); !slices.Equal(w, []string{"asked"}) {
			t.Errorf("role %v: what widens waits, what narrows doesn't: %v", widened, w)
		}
		got := a.store.kept(t, "requests")
		if c := got["asked"]; c.Approved || c.Role != "user" || c.ApprovedRole != "admin" {
			t.Errorf("role %v: widened, it waits with the role approved kept: %+v", widened, c)
		}
		if c := got["find"]; !c.Approved || c.Role != "admin" || c.ApprovedRole != "user" {
			t.Errorf("narrowed, it stays approved as it was approved: %+v", c)
		}
	}

	// Back to everyone, find asks for nothing it was not approved for.
	s := requests(t)
	set(s, "user", "contributions", 1, "role")
	a.serving.set(withSection(encoded(s)))
	if w := waiting(adds(t, a.post(map[string]any{}))); !slices.Equal(w, []string{"asked"}) {
		t.Errorf("find, back to the role it was approved for, waits no more; asked still waits: %v", w)
	}
}

// 19.C2: the approval of a contribution's role, as the store decides it.
func TestRC19C2TheApprovalOfAContributionsRole(t *testing.T) {
	c := func(role string) model.AddonContribution {
		return model.AddonContribution{Key: "asked", Slot: "title.section", Handed: []string{"title.id"}, Role: role}
	}
	for name, tc := range map[string]struct {
		approved, next string
		waits          bool
	}{
		"admin, widened to user":   {"admin", "user", true},
		"admin, widened to none":   {"admin", "", true},
		"user, narrowed to admin":  {"user", "admin", false},
		"none, narrowed to admin":  {"", "admin", false},
		"admin, as it was":         {"admin", "admin", false},
		"user, as it was, named":   {"", "user", false},
		"none, as it was, unnamed": {"", "", false},
	} {
		approved := model.ApproveContributions(nil, []model.AddonContribution{c(tc.approved)}, true)
		got := model.ApproveContributions(approved, []model.AddonContribution{c(tc.next)}, false)
		if got[0].Approved == tc.waits || got[0].ApprovedRole != model.ContributionRole(tc.approved) {
			t.Errorf("%s: %+v, want waits %v", name, got[0], tc.waits)
		}
	}
}

// 19.C2, for whoever answers a contribution (19.C4) and for the answer's
// waits: a row counts as approved only where it is approved and what was
// approved of it covers what the manifest declares of it now; a row with no
// role approved counts as nothing approved.
func TestRC19C2ARowCountsAsApprovedWhereWhatWasApprovedCoversTheManifest(t *testing.T) {
	now := model.AddonContribution{Key: "asked", Slot: "title.section", Handed: []string{"title.id"}, Role: "user"}
	row := func(change func(r *model.AddonContribution)) model.AddonContribution {
		r := model.AddonContribution{Key: "asked", Slot: "title.section", Handed: []string{"title.id"}, Role: "user",
			Approved: true, ApprovedSlot: "title.section", ApprovedHanded: []string{"title.kind", "title.id"}, ApprovedRole: "user"}
		if change != nil {
			change(&r)
		}
		return r
	}
	for name, tc := range map[string]struct {
		row    model.AddonContribution
		counts bool
	}{
		"approved, covering":          {row(nil), true},
		"not approved":                {row(func(r *model.AddonContribution) { r.Approved = false }), false},
		"approved in another slot":    {row(func(r *model.AddonContribution) { r.ApprovedSlot = "page" }), false},
		"approved handed less":        {row(func(r *model.AddonContribution) { r.ApprovedHanded = []string{"title.kind"} }), false},
		"approved for the admins":     {row(func(r *model.AddonContribution) { r.ApprovedRole = "admin" }), false},
		"no role approved":            {row(func(r *model.AddonContribution) { r.ApprovedRole = "" }), false},
		"nothing approved":            {row(func(r *model.AddonContribution) { r.ApprovedSlot = "" }), false},
		"another contribution's row":  {row(func(r *model.AddonContribution) { r.Key = "like" }), false},
		"the row of nothing (no row)": {model.AddonContribution{}, false},
	} {
		if got := model.CountsAsApproved(tc.row, now); got != tc.counts {
			t.Errorf("%s: counts %v, want %v", name, got, tc.counts)
		}
	}
	admins := now
	admins.Role = "admin"
	if !model.CountsAsApproved(row(nil), admins) || !model.CountsAsApproved(row(func(r *model.AddonContribution) { r.ApprovedRole = "admin" }), admins) {
		t.Error("for the admins, it is covered by a role approved for users or for admins")
	}
	// A refresh over a row with no role approved fails closed: it waits.
	got := model.ApproveContributions([]model.AddonContribution{row(func(r *model.AddonContribution) { r.ApprovedRole = "" })}, []model.AddonContribution{now}, false)
	if got[0].Approved {
		t.Errorf("no role approved, nothing is: %+v", got[0])
	}
}

// decidingStore is a registry whose rows an install decides otherwise than a
// read before it showed: an admin approved them meanwhile, say.
type decidingStore struct{ approvingStore }

func (f decidingStore) GetAddon(ctx context.Context, key string) (*model.Addon, error) {
	ad, err := f.approvingStore.GetAddon(ctx, key)
	if ad != nil {
		ad.Contributions = nil
	}
	return ad, err
}

func (f decidingStore) InstallAddon(ctx context.Context, in store.AddonInstall) ([]model.AddonContribution, error) {
	in.ApproveContributions = true
	return f.approvingStore.InstallAddon(ctx, in)
}

// 19.C2: an install answers what the store decided in its transaction, not
// what a read before it showed; a check answers what an install would decide.
func TestRC19C2AnInstallAnswersWhatTheStoreDecided(t *testing.T) {
	a := newAddonAt(t, withSection(requestsSection))
	st := decidingStore{a.store}
	a.api.addons = st
	if w := waiting(adds(t, a.post(map[string]any{"dryRun": true}))); len(w) != 6 {
		t.Errorf("a check answers what an install without approval would decide: %v", w)
	}
	if w := waiting(adds(t, a.post(map[string]any{}))); len(w) != 0 {
		t.Errorf("the install answers the rows the store decided: %v", w)
	}
}

// 19.C2: the body of an install: a hash of another shape than a check answers
// is refused, 400, not taken for a changed addon; a field of another type is
// refused naming it; a body over 64 KiB is refused; and each writes nothing.
func TestRC19C2AnInstallsBodyIsHeldToItsShape(t *testing.T) {
	a := newAddonAt(t, withSection(requestsSection))
	for name, c := range map[string]struct {
		body   string
		status int
		says   string
	}{
		"a hash too short":      {`{"proxyUrl":"` + a.address + `","approveContributions":true,"manifestSha256":"abc"}`, http.StatusBadRequest, "64 lowercase hexadecimal digits"},
		"a hash in capitals":    {`{"proxyUrl":"` + a.address + `","approveContributions":true,"manifestSha256":"` + strings.Repeat("A", 64) + `"}`, http.StatusBadRequest, "64 lowercase hexadecimal digits"},
		"a hash, checking":      {`{"proxyUrl":"` + a.address + `","dryRun":true,"manifestSha256":"x"}`, http.StatusBadRequest, "64 lowercase hexadecimal digits"},
		"approval as a string":  {`{"proxyUrl":"` + a.address + `","approveContributions":"true"}`, http.StatusBadRequest, "approveContributions is a string, and it takes true or false"},
		"a hash as a number":    {`{"proxyUrl":"` + a.address + `","approveContributions":true,"manifestSha256":7}`, http.StatusBadRequest, "manifestSha256 is a number, and it takes a string"},
		"no JSON":               {`proxyUrl=` + a.address, http.StatusBadRequest, "no JSON object"},
		"a body over 64 KiB":    {`{"proxyUrl":"` + a.address + `","space":"` + strings.Repeat("a", 64<<10) + `"}`, http.StatusRequestEntityTooLarge, "64 KiB at the most"},
		"no address, as before": {`{"dryRun":true}`, http.StatusBadRequest, "proxyUrl is required"},
	} {
		rec := httptest.NewRecorder()
		a.api.installAddon(rec, httptest.NewRequest(http.MethodPost, "/api/portal/addons", strings.NewReader(c.body)))
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: want %d saying %q, got %d %s", name, c.status, c.says, rec.Code, rec.Body)
		}
	}
	if len(a.store.installs) != 0 {
		t.Errorf("nothing is written: %d installs", len(a.store.installs))
	}
}

// 19.C2: the check names the role of each contribution, so the portal and zae
// write "admins only" beside one for the admins, and the role approved is one
// the admin was shown.
func TestRC19C2TheCheckNamesTheRoleOfEachContribution(t *testing.T) {
	rec, _ := installServed(t, "", withSection(requestsSection), true)
	roles := map[string]string{}
	for _, c := range adds(t, rec) {
		roles[c.Key] = c.Role
	}
	if roles["asked"] != "admin" || roles["find"] != "user" || roles["title"] != "user" {
		t.Errorf("each contribution's role, user where it names none: %v", roles)
	}
}
