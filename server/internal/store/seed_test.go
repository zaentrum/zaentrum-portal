package store

import (
	"context"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/db"
)

// What a migration does to the rows the seed wrote: it changes one only while
// it still holds the seed's own value, so what an admin wrote in the registry
// stays, and so does every row that is not the seed's.

// marks is what a tile shows beside its name: the badge, its tone and the
// status square.
type marks struct{ badge, tone, status string }

func storedMarks(t *testing.T, st *Store, key string) marks {
	t.Helper()
	tl, err := st.GetTile(context.Background(), key)
	if err != nil {
		t.Fatalf("tile %s: %v", key, err)
	}
	return marks{tl.Badge, tl.BadgeTone, tl.Status}
}

// registryDump is every row of the registry's apps and tiles, as text: two
// boots that leave the same dump changed nothing between them.
func registryDump(t *testing.T, st *Store) string {
	t.Helper()
	var dump string
	err := st.pool.QueryRow(context.Background(), `
		SELECT coalesce((SELECT string_agg(a::text, E'\n' ORDER BY a.key) FROM apps a), '')
		    || E'\n--\n'
		    || coalesce((SELECT string_agg(tl::text, E'\n' ORDER BY tl.key) FROM tiles tl), '')`).Scan(&dump)
	if err != nil {
		t.Fatal(err)
	}
	return dump
}

// H.C9: an installation from before the change loses the badges and status
// squares the seed wrote, which nothing ever checked. A badge or a status an
// admin wrote in the registry stays, and so does every tile that is not the
// seed's; the launchpad's answer carries what is left. A second boot changes
// nothing.
func TestHC9TheSeedsBadgesAndSquaresGoAndAnAdminsStay(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	// The registry as an installation holds it today: every migration before
	// this one, with the seed's badges and squares.
	if err := st.Migrate(ctx, migrationsBefore(t, "016"), "zaentrum-admin"); err != nil {
		t.Fatalf("the migrations before 016: %v", err)
	}
	for key, want := range map[string]marks{
		"chino.open":          {"ready", "success", "online"},
		"tv.open":             {"soon", "", "offline"},
		"musig.open":          {"soon", "", "offline"},
		"katalog.catalog":     {"admin", "info", "online"},
		"katalog-manage.open": {"admin", "info", "online"},
	} {
		if got := storedMarks(t, st, key); got != want {
			t.Fatalf("before the change, %s = %+v, want the seed's %+v", key, got, want)
		}
	}

	// What an admin wrote in the registry since. The catalog's tile has a
	// badge and a status of the admin's own. tv keeps the seed's word in a
	// tone the admin chose, so its badge is the admin's; its status is still
	// the seed's. And two tiles that are not the seed's hold the very values
	// the seed wrote: one an admin made, one an addon's.
	exec(t, st, `UPDATE tiles SET badge = 'beta', badge_tone = 'warning', status = 'degraded' WHERE key = 'katalog.catalog'`)
	exec(t, st, `UPDATE tiles SET badge_tone = 'warning' WHERE key = 'tv.open'`)
	exec(t, st, `INSERT INTO apps (key, title, base_url) VALUES ('wiki', 'wiki', '/wiki/'), ('notes', 'notes', '/notes/')`)
	exec(t, st, `INSERT INTO tiles (key, app_key, space_key, title, badge, badge_tone, status) VALUES
		('wiki.open',   'wiki',  'manage', 'wiki',  'admin', 'info',    'online'),
		('addon.notes', 'notes', 'apps',   'notes', 'ready', 'success', 'online')`)

	want := map[string]marks{
		// The seed's own: gone.
		"chino.open":          {},
		"musig.open":          {},
		"katalog-manage.open": {},
		// The admin's badge and status: as written.
		"katalog.catalog": {"beta", "warning", "degraded"},
		// The admin's badge stays; the seed's status goes.
		"tv.open": {"soon", "warning", ""},
		// Not the seed's tiles: untouched.
		"wiki.open":   {"admin", "info", "online"},
		"addon.notes": {"ready", "success", "online"},
	}
	var first string
	for boot := 1; boot <= 2; boot++ { // every boot applies every migration
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatalf("boot %d: %v", boot, err)
		}
		for key, w := range want {
			if got := storedMarks(t, st, key); got != w {
				t.Errorf("boot %d: %s = %+v, want %+v", boot, key, got, w)
			}
		}
		if dump := registryDump(t, st); boot == 1 {
			first = dump
		} else if dump != first {
			t.Errorf("the second boot changed the registry:\n%s\nafter the first:\n%s", dump, first)
		}
	}

	// The answer the home page reads, as an admin gets it: each tile with
	// what is left, in the registry's order.
	lp, err := st.Launchpad(ctx, []string{"zaentrum-admin"})
	if err != nil {
		t.Fatal(err)
	}
	answered := map[string]marks{}
	for _, sp := range lp.Spaces {
		for _, tl := range sp.Tiles {
			answered[tl.Key] = marks{tl.Badge, tl.BadgeTone, tl.Status}
		}
	}
	if len(answered) != len(want) {
		t.Errorf("the answer holds %d tiles, want %d: %+v", len(answered), len(want), answered)
	}
	for key, w := range want {
		if got, ok := answered[key]; !ok || got != w {
			t.Errorf("the answer's %s = %+v, want %+v", key, got, w)
		}
	}
}

// H.C9: a fresh registry is seeded and cleared in one boot, so no seed tile
// starts with a badge or a square; and a seed tile an admin deleted, which
// the seed puts back on the next boot, comes back without them.
func TestHC9AFreshRegistryAndAReseededTileHaveNone(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	seeded := []string{"chino.open", "tv.open", "musig.open", "katalog.catalog", "katalog-manage.open"}
	for _, key := range seeded {
		if got := storedMarks(t, st, key); got != (marks{}) {
			t.Errorf("a fresh registry's %s = %+v, want no badge and no status", key, got)
		}
	}
	exec(t, st, `DELETE FROM tiles WHERE key IN ('chino.open', 'katalog-manage.open')`)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	for _, key := range seeded {
		if got := storedMarks(t, st, key); got != (marks{}) {
			t.Errorf("after the seed put it back, %s = %+v, want no badge and no status", key, got)
		}
	}
}
