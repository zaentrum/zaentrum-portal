package store

import (
	"context"
	"slices"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

func contributionsByKey(t *testing.T, st *Store, key string) map[string]model.AddonContribution {
	t.Helper()
	ad, err := st.GetAddon(context.Background(), key)
	if err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	out := map[string]model.AddonContribution{}
	for _, c := range ad.Contributions {
		out[c.Key] = c
	}
	return out
}

// 19.C2, 19.4.3: the registry keeps, for each contribution, its slot, what it
// is handed, whether it is approved and what was approved; an install the
// admin confirmed approves each, a refresh keeps what was approved and leaves
// what moved or is new waiting, what the manifest no longer declares goes,
// and everything goes with the addon.
func TestRC19C2TheRegistryKeepsEachContributionsApproval(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	in := AddonInstall{
		App:        model.App{Key: "requests", Title: "requests", Kind: "tool", Enabled: true, BaseURL: "/portal/app/requests", ProxyURL: "http://requests"},
		Addon:      model.Addon{Key: "requests", Address: "http://requests", Version: "1.0.0", Manifest: []byte(`{"service":"requests"}`), ManifestSHA256: "aa"},
		Components: []model.AddonComponent{{Name: "requests", Workload: "requests", Role: "primary"}},
		Contributions: []model.AddonContribution{
			{Key: "find", Slot: "search.group", Handed: []string{"search.words"}},
			{Key: "asked", Slot: "title.section", Handed: []string{"title.kind", "title.id"}, Role: "admin"},
			{Key: "discover", Slot: "page", Role: "user"},
		},
		ApproveContributions: true,
	}
	if err := st.InstallAddon(ctx, in); err != nil {
		t.Fatalf("install: %v", err)
	}
	ad, err := st.GetAddon(ctx, "requests")
	if err != nil || len(ad.Contributions) != 3 || ad.Contributions[0].Key != "find" || ad.Contributions[2].Key != "discover" {
		t.Fatalf("kept in the manifest's order: %+v, %v", ad, err)
	}
	for _, c := range ad.Contributions {
		if !c.Approved || c.ApprovedSlot != c.Slot || !slices.Equal(c.ApprovedHanded, c.Handed) || c.ApprovedRole != c.Role {
			t.Errorf("%s approved as it is: %+v", c.Key, c)
		}
	}

	// A refresh: asked is handed less and narrowed to the admins it was, discover
	// moved, soon is new, find goes.
	in.ApproveContributions = false
	in.Addon.ManifestSHA256 = "bb"
	in.Contributions = []model.AddonContribution{
		{Key: "asked", Slot: "title.section", Handed: []string{"title.id"}, Role: "admin"},
		{Key: "discover", Slot: "detail", Role: "admin"},
		{Key: "soon", Slot: "page"},
	}
	if err := st.InstallAddon(ctx, in); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	got := contributionsByKey(t, st, "requests")
	if c := got["asked"]; !c.Approved || !slices.Equal(c.Handed, []string{"title.id"}) || !slices.Equal(c.ApprovedHanded, []string{"title.kind", "title.id"}) {
		t.Errorf("handed less, it stays approved as it was approved: %+v", c)
	}
	if c := got["discover"]; c.Approved || c.Slot != "detail" || c.ApprovedSlot != "page" || c.Role != "admin" || c.ApprovedRole != "user" {
		t.Errorf("moved, it waits, with the slot and role it was approved in: %+v", c)
	}
	if c := got["soon"]; c.Approved || c.ApprovedSlot != "" || c.ApprovedRole != "" || c.Handed == nil || c.Role != "user" {
		t.Errorf("new, it waits, for users as it names no role: %+v", c)
	}

	// asked, widened to everyone signed in, waits with the role approved kept.
	in.Addon.ManifestSHA256 = "cc"
	in.Contributions[0].Role = "user"
	if err := st.InstallAddon(ctx, in); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if c := contributionsByKey(t, st, "requests")["asked"]; c.Approved || c.Role != "user" || c.ApprovedRole != "admin" {
		t.Errorf("widened, it waits: %+v", c)
	}
	if _, ok := got["find"]; ok || len(got) != 3 {
		t.Errorf("what the manifest no longer declares goes: %+v", got)
	}
	list, err := st.ListAddons(ctx)
	if err != nil || len(list) != 1 || len(list[0].Contributions) != 3 {
		t.Errorf("the list carries them too: %+v, %v", list, err)
	}

	if _, err := st.RemoveAddon(ctx, "requests", ""); err != nil {
		t.Fatalf("remove: %v", err)
	}
	var left int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM addon_contributions`).Scan(&left); err != nil || left != 0 {
		t.Errorf("they go with the addon: %d left, %v", left, err)
	}
}

// 19.C2: an addon installed with a section before approval was kept boots
// into one whose contributions each wait, with their slot and what they are
// handed; a boot after that changes nothing an install wrote.
func TestRC19C2AnAddonInstalledBeforeApprovalWasKeptWaits(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, migrationsBefore(t, "019"), "zaentrum-admin"); err != nil {
		t.Fatalf("pre-019: %v", err)
	}
	exec(t, st, `INSERT INTO apps (key, title, proxy_url, base_url) VALUES ('requests', 'requests', 'http://requests', '/portal/app/requests'), ('plain', 'plain', 'http://plain', '/portal/app/plain')`)
	exec(t, st, `INSERT INTO addons (key, address, version, manifest, manifest_sha256) VALUES
		('requests', 'http://requests', '1.0.0', $1, 'aa'),
		('plain', 'http://plain', '1.0.0', '{"service":"plain"}', 'bb')`,
		`{"service":"requests","extends":{"chino":{"schema":1,"contributions":[
			{"key":"find","slot":"search.group","params":[{"name":"q","from":"search.words"},{"name":"r","from":"search.words"}]},
			{"key":"like","slot":"title.section","role":"admin","params":[{"name":"kind","from":"title.kind"},{"name":"x"},{"name":"tmdb","from":"title.tmdb"}]},
			{"key":"discover","slot":"page"}]}}}`)
	for boot := 1; boot <= 2; boot++ {
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatalf("boot %d: %v", boot, err)
		}
	}
	ad, err := st.GetAddon(ctx, "requests")
	if err != nil || len(ad.Contributions) != 3 {
		t.Fatalf("each contribution is kept once: %+v, %v", ad, err)
	}
	want := []model.AddonContribution{
		{Key: "find", Slot: "search.group", Handed: []string{"search.words"}, Role: "user"},
		{Key: "like", Slot: "title.section", Handed: []string{"title.kind", "title.tmdb"}, Role: "admin"},
		{Key: "discover", Slot: "page", Handed: []string{}, Role: "user"},
	}
	for i, w := range want {
		c := ad.Contributions[i]
		if c.Key != w.Key || c.Slot != w.Slot || !slices.Equal(c.Handed, w.Handed) || c.Role != w.Role || c.Approved || c.ApprovedSlot != "" || c.ApprovedRole != "" {
			t.Errorf("contribution %d waits: %+v, want %+v", i, c, w)
		}
	}
	if plain, err := st.GetAddon(ctx, "plain"); err != nil || len(plain.Contributions) != 0 {
		t.Errorf("an addon that adds nothing has none: %+v, %v", plain, err)
	}

	// Approved by an install since, a boot keeps it so.
	if err := st.InstallAddon(ctx, AddonInstall{
		App:           model.App{Key: "requests", Title: "requests", Kind: "tool", Enabled: true},
		Addon:         model.Addon{Key: "requests", Address: "http://requests", Manifest: []byte(`{"service":"requests"}`), ManifestSHA256: "cc"},
		Contributions: want, ApproveContributions: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	for key, c := range contributionsByKey(t, st, "requests") {
		if !c.Approved {
			t.Errorf("%s: a boot keeps what an install approved: %+v", key, c)
		}
	}
}
