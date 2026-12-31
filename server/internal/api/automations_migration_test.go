package api

import (
	"context"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"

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

// A migration that changes the runs' table while a run is written waits for
// the writer, and neither of the two is given up for a deadlock.
func TestAMigrationWhileARunIsWritten(t *testing.T) {
	ctx := context.Background()
	st := autoStore(t)
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(db.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() < "028" {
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
	if _, err := st.Pool().Exec(ctx, `INSERT INTO automation_run_flows (sum, code, declared) VALUES ('f', '', '{}');
		INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state)
			VALUES ('r', 'own.a', 1, 1, 'f', 1, 'by-hand', now(), 1, 'running')`); err != nil {
		t.Fatal(err)
	}
	writer, err := pgx.ConnectConfig(ctx, st.Pool().Config().ConnConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close(context.Background()) }()
	tx, err := writer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM automation_runs WHERE id = 'r' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	migrated := make(chan error, 1)
	go func() { migrated <- st.Migrate(ctx, db.Migrations, "zaentrum-admin") }()
	for began, waiting := time.Now(), 0; waiting == 0; time.Sleep(5 * time.Millisecond) {
		if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if time.Since(began) > 10*time.Second {
			t.Fatal("the migration never waited for the writer")
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE automation_runs SET held_at = now() WHERE id = 'r'`); err != nil {
		t.Errorf("the run is not written: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Errorf("the run is not written: %v", err)
	}
	if err := <-migrated; err != nil {
		t.Errorf("the migration: %v", err)
	}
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
	// of 027, four of 028, one of 029, five of 031, one of 032, one of 033 and
	// three of 035.
	if len(is) != len(was)+28 {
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
