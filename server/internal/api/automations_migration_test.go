package api

import (
	"context"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

var tableTime = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// tablesAsTheyAre is every table the schema has with a digest of its rows.
func tablesAsTheyAre(t *testing.T, st *store.Store) map[string]string {
	t.Helper()
	ctx := context.Background()
	rows, err := st.Pool().Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	out := map[string]string{}
	for _, name := range names {
		var digest string
		if err := st.Pool().QueryRow(ctx, `SELECT count(*)::text || ' ' || md5(coalesce(string_agg(x::text, E'\n' ORDER BY x::text), '')) FROM `+
			name+` x`).Scan(&digest); err != nil {
			t.Fatal(err)
		}
		out[name] = digest
	}
	return out
}

// The migration goes onto a portal's database with what it holds, and again at
// every start; the tables that were there are as they were, so a portal-api of
// before goes on beside it.
func TestAutomationsMigration(t *testing.T) {
	ctx := context.Background()
	st := autoStore(t)
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(db.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() < "025" {
			b, err := fs.ReadFile(db.Migrations, "migrations/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			before["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := st.Pool().Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, before, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	install := store.AddonInstall{App: model.App{Key: "example", Title: "Example", Kind: "tool", Enabled: true},
		Addon: model.Addon{Key: "example", Manifest: []byte(`{"service":"example"}`), ManifestSHA256: "0"}}
	if _, err := st.InstallAddon(ctx, install); err != nil {
		t.Fatal(err)
	}
	was := tablesAsTheyAre(t, st)
	for range 2 {
		if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatal(err)
		}
	}
	is := tablesAsTheyAre(t, st)
	// Six of migration 025, the keys of portal-api's own commands in 026, six
	// of 027 and four of 028.
	if len(is) != len(was)+17 {
		t.Errorf("%d tables before and %d after", len(was), len(is))
	}
	for name, digest := range was {
		if is[name] != digest {
			t.Errorf("%s changed: %q, then %q", name, digest, is[name])
		}
	}
	// And with automations in it, as at every start after.
	if err := st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
		if err := tx.Ensure("own.kept", "own", "kept", tableTime); err != nil {
			return err
		}
		_, err := tx.AddVersion(store.AutomationVersion{Name: "own.kept", Code: "flow: 1\n", Hash: "h", CreatedAt: tableTime})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	held := tablesAsTheyAre(t, st)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	for name, digest := range tablesAsTheyAre(t, st) {
		if held[name] != digest {
			t.Errorf("%s changed at a later start: %q, then %q", name, held[name], digest)
		}
	}
}
