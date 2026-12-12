package store

import (
	"context"
	"fmt"
	"testing"
	"unicode/utf8"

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
	if len(answered) != len(want)-len(seededOff) {
		t.Errorf("the answer holds %d tiles, want %d: %+v", len(answered), len(want)-len(seededOff), answered)
	}
	for key, w := range want {
		got, ok := answered[key]
		switch {
		case seededOff[key] && ok:
			t.Errorf("the answer holds %s, which is switched off (H.C10)", key)
		case !seededOff[key] && (!ok || got != w):
			t.Errorf("the answer's %s = %+v, want %+v", key, got, w)
		}
	}
}

// seededOff are the seed's tiles that are switched off: they can't be
// opened, so no launchpad answers them (H.C10).
var seededOff = map[string]bool{"tv.open": true, "musig.open": true}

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

// words is a row's name and its description, as the registry stores them.
type words struct{ title, description string }

func appWords(t *testing.T, st *Store, key string) words {
	t.Helper()
	app, err := st.GetApp(context.Background(), key)
	if err != nil {
		t.Fatalf("app %s: %v", key, err)
	}
	return words{app.Title, app.Description}
}

func tileWords(t *testing.T, st *Store, key string) words {
	t.Helper()
	tl, err := st.GetTile(context.Background(), key)
	if err != nil {
		t.Fatalf("tile %s: %v", key, err)
	}
	return words{tl.Title, tl.Description}
}

// answeredWords is the name and the description of every tile in the
// launchpad's answer for a caller holding roles, by the tile's key.
func answeredWords(t *testing.T, st *Store, roles ...string) map[string]words {
	t.Helper()
	lp, err := st.Launchpad(context.Background(), roles)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]words{}
	for _, sp := range lp.Spaces {
		for _, tl := range sp.Tiles {
			out[tl.Key] = words{tl.Title, tl.Description}
		}
	}
	return out
}

// H.C7: an installation from before the change gets the words of the
// specification where a word is still the seed's: the names in lowercase, as
// the tiles show them, the descriptions in sentence case. An app and its
// tile hold the same words in two tables, and each word of each row is
// judged on its own: what an admin wrote stays, and so does every row that
// is not the seed's. The launchpad's answer carries the tiles' words. A
// second boot changes nothing.
func TestHC7TheSeedsWordsBecomeTheSpecificationsAndAnAdminsStay(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	// The registry as an installation holds it before the change.
	if err := st.Migrate(ctx, migrationsBefore(t, "017"), "zaentrum-admin"); err != nil {
		t.Fatalf("the migrations before 017: %v", err)
	}
	for key, want := range map[string]words{"chino": {"chino", "movies & shows"}, "katalog": {"Catalog", "browse the catalog"}} {
		if got := appWords(t, st, key); got != want {
			t.Fatalf("before the change, the app %s = %+v, want the seed's %+v", key, got, want)
		}
	}
	for key, want := range map[string]words{"chino.open": {"chino", "movies & shows"}, "katalog.catalog": {"Catalog", "browse the catalog"}} {
		if got := tileWords(t, st, key); got != want {
			t.Fatalf("before the change, the tile %s = %+v, want the seed's %+v", key, got, want)
		}
	}

	// What an admin wrote in the registry since. The app chino has a
	// description of the admin's own, its tile still the seed's. The
	// catalog's tile has a name of the admin's own and still the seed's
	// description, its app still both of the seed's. And rows that are not
	// the seed's hold the very words the seed wrote: an admin's own app and
	// tile, and an addon's.
	exec(t, st, `UPDATE apps SET description = 'films for the family' WHERE key = 'chino'`)
	exec(t, st, `UPDATE tiles SET title = 'Library' WHERE key = 'katalog.catalog'`)
	exec(t, st, `INSERT INTO apps (key, title, description, base_url) VALUES
		('wiki',  'Catalog', 'browse the catalog', '/wiki/'),
		('notes', 'notes',   'movies & shows',     '/notes/')`)
	exec(t, st, `INSERT INTO tiles (key, app_key, space_key, title, description) VALUES
		('wiki.open',   'wiki',  'manage', 'Catalog', 'browse the catalog'),
		('addon.notes', 'notes', 'apps',   'notes',   'movies & shows')`)

	wantApps := map[string]words{
		"chino":   {"chino", "films for the family"},        // the admin's description
		"katalog": {"catalog", "Every title and its files"}, // the seed's own: both
		"tv":      {"tv", "live channels"},                  // not named by the change
		"musig":   {"musig", "music"},                       // not named by the change
		"wiki":    {"Catalog", "browse the catalog"},        // not the seed's row
		"notes":   {"notes", "movies & shows"},              // not the seed's row
	}
	wantTiles := map[string]words{
		"chino.open":      {"chino", "Movies and shows"},            // the seed's own
		"katalog.catalog": {"Library", "Every title and its files"}, // the admin's name, the seed's description
		"tv.open":         {"tv", "live channels"},
		"musig.open":      {"musig", "music"},
		"wiki.open":       {"Catalog", "browse the catalog"},
		"addon.notes":     {"notes", "movies & shows"},
	}
	var first string
	for boot := 1; boot <= 2; boot++ { // every boot applies every migration
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatalf("boot %d: %v", boot, err)
		}
		for key, w := range wantApps {
			if got := appWords(t, st, key); got != w {
				t.Errorf("boot %d: the app %s = %+v, want %+v", boot, key, got, w)
			}
		}
		for key, w := range wantTiles {
			if got := tileWords(t, st, key); got != w {
				t.Errorf("boot %d: the tile %s = %+v, want %+v", boot, key, got, w)
			}
		}
		if dump := registryDump(t, st); boot == 1 {
			first = dump
		} else if dump != first {
			t.Errorf("the second boot changed the registry:\n%s\nafter the first:\n%s", dump, first)
		}
	}

	// The answer the home page reads, as an admin gets it.
	answered := answeredWords(t, st, "zaentrum-admin")
	for key, w := range wantTiles {
		got, ok := answered[key]
		switch {
		case seededOff[key] && ok:
			t.Errorf("the answer holds %s, which is switched off (H.C10)", key)
		case !seededOff[key] && (!ok || got != w):
			t.Errorf("the answer's %s = %+v, want %+v", key, got, w)
		}
	}
}

// H.C7: a fresh registry is seeded and worded in one boot, in both tables,
// and a seed row an admin deleted, which the seed puts back on the next
// boot, comes back with the words of the specification.
func TestHC7AFreshRegistryAndAReseededRowHaveTheWords(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	check := func(when string) {
		t.Helper()
		for key, want := range map[string]words{"chino": {"chino", "Movies and shows"}, "katalog": {"catalog", "Every title and its files"}} {
			if got := appWords(t, st, key); got != want {
				t.Errorf("%s, the app %s = %+v, want %+v", when, key, got, want)
			}
		}
		for key, want := range map[string]words{"chino.open": {"chino", "Movies and shows"}, "katalog.catalog": {"catalog", "Every title and its files"}} {
			if got := tileWords(t, st, key); got != want {
				t.Errorf("%s, the tile %s = %+v, want %+v", when, key, got, want)
			}
		}
	}
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	check("in a fresh registry")
	// The catalog's app goes, and its tile with it; chino's tile goes alone
	// (the app is core and stays).
	exec(t, st, `DELETE FROM apps WHERE key = 'katalog'`)
	exec(t, st, `DELETE FROM tiles WHERE key = 'chino.open'`)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	check("after the seed put them back")
}

// H.C7: a registry from before the catalog was split holds that seed's
// words, "katalog" and "catalog management". 004 makes them "Catalog" and
// "browse the catalog", and the same boot goes on to the words of the
// specification, in both tables.
func TestHC7ARegistryFromBeforeTheCatalogWasSplitEndsWithTheSameWords(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, migrationsBefore(t, "004"), "zaentrum-admin"); err != nil {
		t.Fatalf("the migrations before 004: %v", err)
	}
	// As that seed wrote the catalog: one app, one tile, no second app yet.
	exec(t, st, `DELETE FROM apps WHERE key = 'katalog-manage'`)
	exec(t, st, `UPDATE apps  SET title = 'katalog', description = 'catalog management' WHERE key = 'katalog'`)
	exec(t, st, `UPDATE tiles SET title = 'katalog', description = 'catalog management' WHERE key = 'katalog.catalog'`)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	want := words{"catalog", "Every title and its files"}
	if got := appWords(t, st, "katalog"); got != want {
		t.Errorf("the app katalog = %+v, want %+v", got, want)
	}
	if got := tileWords(t, st, "katalog.catalog"); got != want {
		t.Errorf("the tile katalog.catalog = %+v, want %+v", got, want)
	}
}

// H.C8: an installation from before the change, as the seed left it, gets
// "catalog admin" and "Scans, processing and rules" for the catalog's second
// app, in both tables, and the launchpad's answer carries them: a name of 15
// characters at most, which fits the narrowest tile. A second boot changes
// nothing, and a row an admin deleted, which the seed puts back, comes back
// with the new words.
func TestHC8CatalogManagementBecomesCatalogAdmin(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, migrationsBefore(t, "018"), "zaentrum-admin"); err != nil {
		t.Fatalf("the migrations before 018: %v", err)
	}
	old := words{"Catalog Management", "scan & settings"}
	if got := appWords(t, st, "katalog-manage"); got != old {
		t.Fatalf("before the change, the app = %+v, want the seed's %+v", got, old)
	}
	if got := tileWords(t, st, "katalog-manage.open"); got != old {
		t.Fatalf("before the change, the tile = %+v, want the seed's %+v", got, old)
	}

	want := words{"catalog admin", "Scans, processing and rules"}
	if n := utf8.RuneCountInString(want.title); n > 15 {
		t.Fatalf("the name has %d characters, and the narrowest tile has room for 15", n)
	}
	check := func(when string) {
		t.Helper()
		if got := appWords(t, st, "katalog-manage"); got != want {
			t.Errorf("%s, the app = %+v, want %+v", when, got, want)
		}
		if got := tileWords(t, st, "katalog-manage.open"); got != want {
			t.Errorf("%s, the tile = %+v, want %+v", when, got, want)
		}
		if got := answeredWords(t, st, "zaentrum-admin")["katalog-manage.open"]; got != want {
			t.Errorf("%s, the answer's tile = %+v, want %+v", when, got, want)
		}
	}
	var first string
	for boot := 1; boot <= 2; boot++ { // every boot applies every migration
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatalf("boot %d: %v", boot, err)
		}
		check(fmt.Sprintf("after boot %d", boot))
		if dump := registryDump(t, st); boot == 1 {
			first = dump
		} else if dump != first {
			t.Errorf("the second boot changed the registry:\n%s\nafter the first:\n%s", dump, first)
		}
	}
	// The app goes, and its tile with it; 002 and 004 put both back.
	exec(t, st, `DELETE FROM apps WHERE key = 'katalog-manage'`)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	check("after the seed put them back")
}

// H.C8: what an admin wrote stays. The app has a name and a description of
// the admin's own, and keeps both. The tile has a description of the admin's
// own under the seed's name: the name changes, the description stays. Rows
// that are not the seed's hold the seed's very words and keep them. A second
// boot changes nothing.
func TestHC8AnAdminsWordsForCatalogManagementStay(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, migrationsBefore(t, "018"), "zaentrum-admin"); err != nil {
		t.Fatalf("the migrations before 018: %v", err)
	}
	exec(t, st, `UPDATE apps SET title = 'Library tools', description = 'rescan and rules' WHERE key = 'katalog-manage'`)
	exec(t, st, `UPDATE tiles SET description = 'rescan the library' WHERE key = 'katalog-manage.open'`)
	exec(t, st, `INSERT INTO apps (key, title, description, base_url) VALUES ('wiki', 'Catalog Management', 'scan & settings', '/wiki/')`)
	exec(t, st, `INSERT INTO tiles (key, app_key, space_key, title, description) VALUES
		('wiki.open',     'wiki',           'manage', 'Catalog Management', 'scan & settings'),
		('katalog.tools', 'katalog-manage', 'manage', 'Catalog Management', 'scan & settings')`)

	wantApps := map[string]words{
		"katalog-manage": {"Library tools", "rescan and rules"},     // the admin's own, both
		"wiki":           {"Catalog Management", "scan & settings"}, // not the seed's row
	}
	wantTiles := map[string]words{
		"katalog-manage.open": {"catalog admin", "rescan the library"},   // the seed's name, the admin's description
		"wiki.open":           {"Catalog Management", "scan & settings"}, // not the seed's row
		"katalog.tools":       {"Catalog Management", "scan & settings"}, // the app's second tile, an admin's
	}
	var first string
	for boot := 1; boot <= 2; boot++ { // every boot applies every migration
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatalf("boot %d: %v", boot, err)
		}
		for key, w := range wantApps {
			if got := appWords(t, st, key); got != w {
				t.Errorf("boot %d: the app %s = %+v, want %+v", boot, key, got, w)
			}
		}
		for key, w := range wantTiles {
			if got := tileWords(t, st, key); got != w {
				t.Errorf("boot %d: the tile %s = %+v, want %+v", boot, key, got, w)
			}
		}
		if dump := registryDump(t, st); boot == 1 {
			first = dump
		} else if dump != first {
			t.Errorf("the second boot changed the registry:\n%s\nafter the first:\n%s", dump, first)
		}
	}
	answered := answeredWords(t, st, "zaentrum-admin")
	for key, w := range wantTiles {
		got, ok := answered[key]
		switch {
		case seededOff[key] && ok:
			t.Errorf("the answer holds %s, which is switched off (H.C10)", key)
		case !seededOff[key] && (!ok || got != w):
			t.Errorf("the answer's %s = %+v, want %+v", key, got, w)
		}
	}
}
