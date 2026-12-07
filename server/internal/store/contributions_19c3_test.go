package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

const pageStored = `{"key":"discover","slot":"page"}`

// switchesInstall is an install of an addon that takes requests: a group in
// search, a section on a title's page and a page, approved where approve.
func switchesInstall(sha string, approve bool, stored ...string) AddonInstall {
	all := ""
	for i, s := range stored {
		if i > 0 {
			all += ","
		}
		all += s
	}
	manifest := requestsManifest(all)
	return AddonInstall{
		App:           model.App{Key: "requests", Title: "requests", Kind: "tool", Enabled: true, BaseURL: "/portal/app/requests", ProxyURL: "http://requests"},
		Addon:         model.Addon{Key: "requests", Address: "http://requests", Version: "1.0.0", Manifest: manifest, ManifestSHA256: sha},
		Components:    []model.AddonComponent{{Name: "requests", Workload: "requests", Role: "primary"}},
		Contributions: model.ContributionsOf(manifest), ApproveContributions: approve,
	}
}

func migrated(t *testing.T) (*Store, context.Context) {
	t.Helper()
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	return st, ctx
}

// 19.C3, 19.4.4: each contribution has a switch, on once it is approved; on
// and off each change that contribution's switch and nothing else, of it or
// of another, and are kept.
func TestRC19C3OnAndOffChangeOnlyThatContribution(t *testing.T) {
	st, ctx := migrated(t)
	if _, err := st.InstallAddon(ctx, switchesInstall("h1", true, findStored, likeStored, pageStored)); err != nil {
		t.Fatalf("install: %v", err)
	}
	before := contributionsByKey(t, st, "requests")
	for key, c := range before {
		if !c.On || !c.Approved {
			t.Fatalf("%s is on once it is approved: %+v", key, c)
		}
	}

	after, err := st.SetContributionOn(ctx, "requests", "like", false)
	if err != nil || len(after) != 3 {
		t.Fatalf("off: %+v, %v", after, err)
	}
	got := contributionsByKey(t, st, "requests")
	for key, c := range got {
		want := before[key]
		want.On = key != "like"
		if c.On != want.On || c.Approved != want.Approved || c.Slot != want.Slot || c.ApprovedSlot != want.ApprovedSlot ||
			!slices.Equal(c.Handed, want.Handed) || !slices.Equal(c.ApprovedHanded, want.ApprovedHanded) || c.ApprovedRole != want.ApprovedRole {
			t.Errorf("%s: off changes like's switch alone: %+v, was %+v", key, c, before[key])
		}
	}
	list, err := st.ListAddons(ctx)
	if err != nil || len(list) != 1 || list[0].Contributions[1].Key != "like" || list[0].Contributions[1].On || !list[0].Contributions[0].On {
		t.Errorf("the list reads the switches too: %+v, %v", list, err)
	}

	if _, err := st.SetContributionOn(ctx, "requests", "like", true); err != nil {
		t.Fatalf("on: %v", err)
	}
	for key, c := range contributionsByKey(t, st, "requests") {
		if !c.On || !c.Approved {
			t.Errorf("%s: on again, like is as it was: %+v", key, c)
		}
	}

	if _, err := st.SetContributionOn(ctx, "requests", "nope", false); !errors.Is(err, ErrNoContribution) {
		t.Errorf("a key the addon doesn't add: %v", err)
	}
	if _, err := st.SetContributionOn(ctx, "nobody", "find", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("an addon that isn't installed: %v", err)
	}
}

// 19.C3: a refresh keeps each switch, and so does a boot; a writer that knows
// no switches — an older image, in a rolling update or after a rollback —
// writes the contribution rows anew and leaves the switches as they are; what
// the manifest no longer declares goes with its switch.
func TestRC19C3TheSwitchesOutliveARefreshAndAnOlderWriter(t *testing.T) {
	st, ctx := migrated(t)
	if _, err := st.InstallAddon(ctx, switchesInstall("h1", true, findStored, likeStored)); err != nil {
		t.Fatalf("install: %v", err)
	}
	if _, err := st.SetContributionOn(ctx, "requests", "find", false); err != nil {
		t.Fatalf("off: %v", err)
	}
	decided, err := st.InstallAddon(ctx, switchesInstall("h2", false, findStored, likeStored, pageStored))
	if err != nil || decided[0].On || !decided[1].On || !decided[2].On || decided[2].Approved {
		t.Fatalf("a refresh keeps find off, and discover is new: on, and waiting: %+v, %v", decided, err)
	}

	// The older writer's refresh: the rows anew, by the columns it knows.
	exec(t, st, `DELETE FROM addon_contributions WHERE addon_key = 'requests'`)
	exec(t, st, `INSERT INTO addon_contributions (addon_key, key, slot, handed, role, approved, approved_slot, approved_handed, approved_role, ord) VALUES
		('requests', 'find', 'search.group', '{search.words}', 'user', true, 'search.group', '{search.words}', 'user', 0),
		('requests', 'like', 'title.section', '{title.id}', 'user', true, 'title.section', '{title.id}', 'user', 1),
		('requests', 'discover', 'page', '{}', 'user', false, '', '{}', '', 2)`)
	exec(t, st, `UPDATE addons SET version = '1.0.1', refreshed_at = now() WHERE key = 'requests'`)
	if c := contributionsByKey(t, st, "requests")["find"]; c.On {
		t.Errorf("an older writer's rows leave find off: %+v", c)
	}
	// The older writer drops find, and adds it again: it comes back off, the
	// safe direction.
	exec(t, st, `DELETE FROM addon_contributions WHERE addon_key = 'requests' AND key = 'find'`)
	exec(t, st, `UPDATE addons SET manifest = $1, manifest_sha256 = 'h2b' WHERE key = 'requests'`, string(requestsManifest(likeStored+","+pageStored)))
	exec(t, st, `INSERT INTO addon_contributions (addon_key, key, slot, handed, role, approved, approved_slot, approved_handed, approved_role, ord) VALUES
		('requests', 'find', 'search.group', '{search.words}', 'user', false, '', '{}', '', 3)`)
	exec(t, st, `UPDATE addons SET manifest = $1, manifest_sha256 = 'h2c' WHERE key = 'requests'`, string(requestsManifest(findStored+","+likeStored+","+pageStored)))
	if c := contributionsByKey(t, st, "requests")["find"]; c.On {
		t.Errorf("dropped and added again by an older writer, find comes back off: %+v", c)
	}
	if err := st.ReconcileContributions(ctx); err != nil {
		t.Fatal(err)
	}
	if c := contributionsByKey(t, st, "requests")["find"]; c.On {
		t.Errorf("a boot leaves find off: %+v", c)
	}

	// find goes, and comes back: new, so on, and waiting.
	if _, err := st.InstallAddon(ctx, switchesInstall("h3", false, likeStored)); err != nil {
		t.Fatal(err)
	}
	var off []string
	if err := st.pool.QueryRow(ctx, `SELECT contributions_off FROM addons WHERE key = 'requests'`).Scan(&off); err != nil || len(off) != 0 {
		t.Errorf("what the manifest no longer declares goes with its switch: %v, %v", off, err)
	}
	decided, err = st.InstallAddon(ctx, switchesInstall("h4", false, findStored, likeStored))
	if err != nil || !decided[0].On || decided[0].Approved {
		t.Errorf("back, find is new: on, and waiting: %+v, %v", decided, err)
	}
}

// shown is the fingerprint a list shows of what of an addon waits, of key's
// alone where it names one.
func shown(t *testing.T, st *Store, key string) string {
	t.Helper()
	ad, err := st.GetAddon(context.Background(), "requests")
	if err != nil {
		t.Fatal(err)
	}
	return model.WaitingFingerprint(ad.Contributions, key)
}

// 19.C3, 19.4.3 and 19.4.4: an admin approves what waits in settings, addons
// or with zae portal contributions approve: as the manifest the registry
// keeps declares it now, for the manifest and what waited as the list showed
// them. Named by another manifest, nothing is approved.
func TestRC19C3ApproveFromWaiting(t *testing.T) {
	st, ctx := migrated(t)
	if _, err := st.InstallAddon(ctx, switchesInstall("h1", false, findStored, likeStored, pageStored)); err != nil {
		t.Fatalf("a scripted install: %v", err)
	}
	if _, err := st.SetContributionOn(ctx, "requests", "discover", false); err != nil {
		t.Fatal(err)
	}
	waiting := func() (out []string) {
		ad, err := st.GetAddon(ctx, "requests")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range ad.Contributions {
			if !model.CountsAsApproved(c, c) {
				out = append(out, c.Key)
			}
		}
		return out
	}
	if w := waiting(); len(w) != 3 {
		t.Fatalf("each waits: %v", w)
	}

	if _, _, err := st.ApproveWaiting(ctx, "requests", "h0", shown(t, st, "find"), "find"); !errors.Is(err, ErrManifestChanged) {
		t.Errorf("another manifest than the one kept: %v", err)
	}
	if w := waiting(); len(w) != 3 {
		t.Errorf("nothing is approved: %v", w)
	}

	if _, approved, err := st.ApproveWaiting(ctx, "requests", "h1", shown(t, st, "like"), "like"); err != nil || !slices.Equal(approved, []string{"like"}) {
		t.Fatalf("approve like: %v, %v", approved, err)
	}
	if w := waiting(); !slices.Equal(w, []string{"find", "discover"}) {
		t.Errorf("like alone is approved: %v", w)
	}
	c := contributionsByKey(t, st, "requests")["like"]
	if c.ApprovedSlot != "title.section" || !slices.Equal(c.ApprovedHanded, []string{"title.id"}) || c.ApprovedRole != "user" || !c.On {
		t.Errorf("approved as the manifest declares it, and on: %+v", c)
	}

	after, approved, err := st.ApproveWaiting(ctx, "requests", "h1", shown(t, st, ""), "")
	if err != nil || len(after) != 3 || !slices.Equal(approved, []string{"find", "discover"}) {
		t.Fatalf("approve what waits: %+v, %v, %v", after, approved, err)
	}
	if w := waiting(); len(w) != 0 {
		t.Errorf("what waited is approved: %v", w)
	}
	if c := contributionsByKey(t, st, "requests")["discover"]; c.On || !c.Approved {
		t.Errorf("an approval leaves the switch as it is: %+v", c)
	}

	// Nothing waits: an approval of what the list showed, nothing, approves
	// nothing, and says so.
	if _, approved, err := st.ApproveWaiting(ctx, "requests", "h1", shown(t, st, ""), ""); err != nil || len(approved) != 0 {
		t.Errorf("nothing waits, nothing is approved: %v, %v", approved, err)
	}
	if _, _, err := st.ApproveWaiting(ctx, "requests", "h1", shown(t, st, ""), "nope"); !errors.Is(err, ErrNoContribution) {
		t.Errorf("a key the addon doesn't add: %v", err)
	}
	if _, _, err := st.ApproveWaiting(ctx, "nobody", "h1", shown(t, st, ""), ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("an addon that isn't installed: %v", err)
	}

	// Rows an older writer left for another manifest are decided again first,
	// and the approval is of the manifest kept.
	exec(t, st, `UPDATE addons SET manifest = $1, manifest_sha256 = 'h2' WHERE key = 'requests'`,
		string(requestsManifest(`{"key":"find","slot":"title.section","params":[{"name":"id","from":"title.id"}]}`)))
	if _, _, err := st.ApproveWaiting(ctx, "requests", "h1", shown(t, st, ""), ""); !errors.Is(err, ErrManifestChanged) {
		t.Errorf("the list showed another manifest: %v", err)
	}
	if after, _, err := st.ApproveWaiting(ctx, "requests", "h2", shown(t, st, ""), ""); err != nil || len(after) != 1 || after[0].ApprovedSlot != "title.section" || !after[0].Approved {
		t.Errorf("find, moved, is approved where it goes now: %+v, %v", after, err)
	}
}

// 19.C3, the review's probes: under the same manifest, what waits may not be
// what the list showed — the addon removed and installed again, or a chart
// addon upgraded and rolled back, between the list and the approval. The
// approval names the fingerprint of what the list showed waiting, and
// approves nothing where what waits now is another.
func TestRC19C3AnApprovalApprovesOnlyWhatTheListShowedWaiting(t *testing.T) {
	waiting := func(st *Store) (out []string) {
		ad, err := st.GetAddon(context.Background(), "requests")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range ad.Contributions {
			if model.Waits(c) {
				out = append(out, c.Key)
			}
		}
		return out
	}

	t.Run("removed and installed again", func(t *testing.T) {
		st, ctx := migrated(t)
		if _, err := st.InstallAddon(ctx, switchesInstall("h1", true, findStored, likeStored)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.InstallAddon(ctx, switchesInstall("h2", false, findStored, likeStored, pageStored)); err != nil {
			t.Fatal(err)
		}
		listed := shown(t, st, "") // discover waits
		if _, err := st.RemoveAddon(ctx, "requests", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := st.InstallAddon(ctx, switchesInstall("h2", false, findStored, likeStored, pageStored)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.ApproveWaiting(ctx, "requests", "h2", listed, ""); !errors.Is(err, ErrWaitingChanged) {
			t.Errorf("find and like wait now, which the list never showed: %v", err)
		}
		if w := waiting(st); !slices.Equal(w, []string{"find", "like", "discover"}) {
			t.Errorf("nothing is approved: %v", w)
		}
	})

	t.Run("a chart's upgrade and its rollback", func(t *testing.T) {
		st, ctx := migrated(t)
		if _, err := st.InstallAddon(ctx, switchesInstall("h1", true, findStored, likeStored)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SetContributionOn(ctx, "requests", "like", false); err != nil {
			t.Fatal(err)
		}
		listed := shown(t, st, "") // nothing waits
		// The upgrade drops find and like; the rollback brings them back new.
		if _, err := st.InstallAddon(ctx, switchesInstall("h2", false, pageStored)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.InstallAddon(ctx, switchesInstall("h1", false, findStored, likeStored)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.ApproveWaiting(ctx, "requests", "h1", listed, ""); !errors.Is(err, ErrWaitingChanged) {
			t.Errorf("find and like wait now, which the list never showed: %v", err)
		}
		if w := waiting(st); !slices.Equal(w, []string{"find", "like"}) {
			t.Errorf("nothing is approved: %v", w)
		}
		// The portal's approve of one names what of that one it showed.
		if _, _, err := st.ApproveWaiting(ctx, "requests", "h1", listed, "like"); !errors.Is(err, ErrWaitingChanged) {
			t.Errorf("like waits now, which the list showed approved: %v", err)
		}
		if _, approved, err := st.ApproveWaiting(ctx, "requests", "h1", shown(t, st, "like"), "like"); err != nil || !slices.Equal(approved, []string{"like"}) {
			t.Errorf("listed again, like is approved: %v, %v", approved, err)
		}
	})
}

// 19.C3, 19.4.4: removing the addon removes its contributions, with their
// approval and their switches: installed again, each is new.
func TestRC19C3RemovingTheAddonRemovesItsContributions(t *testing.T) {
	st, ctx := migrated(t)
	if _, err := st.InstallAddon(ctx, switchesInstall("h1", true, findStored, likeStored)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetContributionOn(ctx, "requests", "find", false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RemoveAddon(ctx, "requests", ""); err != nil {
		t.Fatalf("remove: %v", err)
	}
	var rows int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM addon_contributions WHERE addon_key = 'requests'`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("its contributions go: %d, %v", rows, err)
	}
	if _, err := st.SetContributionOn(ctx, "requests", "find", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("there is nothing left to switch: %v", err)
	}
	if _, _, err := st.ApproveWaiting(ctx, "requests", "h1", model.WaitingFingerprint(nil, ""), ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("nor to approve: %v", err)
	}

	decided, err := st.InstallAddon(ctx, switchesInstall("h1", false, findStored, likeStored))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range decided {
		if !c.On || c.Approved || c.ApprovedSlot != "" {
			t.Errorf("installed again, %s is new: on, and waiting: %+v", c.Key, c)
		}
	}
}
