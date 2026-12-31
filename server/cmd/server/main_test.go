package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// asPortalAPI has the test's own program be portal-api.
const asPortalAPI = "PORTAL_TEST_AS_PORTAL_API"

func TestMain(m *testing.M) {
	if os.Getenv(asPortalAPI) != "" || script.Started(os.Args) {
		main()
		return
	}
	os.Exit(m.Run())
}

// ownDatabase is a new database beside the one PORTAL_TEST_DATABASE_URL names.
func ownDatabase(t *testing.T) string {
	t.Helper()
	dsn, ctx := os.Getenv("PORTAL_TEST_DATABASE_URL"), context.Background()
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("PORTAL_TEST_DATABASE_URL is not set in CI — the process's test would skip")
		}
		t.Skip("PORTAL_TEST_DATABASE_URL not set — skipping Postgres tests")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	name := strings.TrimPrefix(u.Path, "/") + "_main"
	for _, q := range []string{`DROP DATABASE IF EXISTS `, `CREATE DATABASE `} {
		if _, err := conn.Exec(ctx, q+pgx.Identifier{name}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}
	u.Path = "/" + name
	return u.String()
}

const waits = "flow: 1\ntitle: sample\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: a\n\nsteps:\n  - id: a\n    kind: wait\n    for: 1h\n"

const runsAScript = "flow: 1\ntitle: sample\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: a\n\nsteps:\n  - id: a\n    kind: script\n    code: |\n      def run(input):\n        return {}\n"

// The process begins the runner. On its signal the runner is stopped before
// anything else is waited for, and the process waits until its runs are let go.
func TestTheProcessAndItsRunner(t *testing.T) {
	dsn, ctx := ownDatabase(t), context.Background()
	st, err := store.New(ctx, dsn, "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	// Nothing begins before the database is known to be no restored one.
	if _, _, err := runner.Meet(ctx, st); err != nil {
		t.Fatal(err)
	}
	for name, code := range map[string]string{"own.a": waits, "own.b": runsAScript} {
		d, _, err := flow.Parse(code)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
			now := time.Now()
			if err := tx.Ensure(name, "own", "sample", now); err != nil {
				return err
			}
			if _, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: code, Hash: "h", CreatedAt: now}); err != nil {
				return err
			}
			if err := tx.Approve(store.AutomationApproval{Name: name, Number: 1, Declared: "{}", DeclaredHash: "d", By: "first", At: now}); err != nil {
				return err
			}
			id, _, err := tx.StandingApproval(name)
			if err != nil {
				return err
			}
			_, _, err = runner.Begin(tx, runner.Asked{Automation: name, Approval: id, Version: 1, Code: code, Declared: "{}", Def: d, Start: "by-hand", By: "first"})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}

	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	_, port, _ := net.SplitHostPort(address)
	var said bytes.Buffer
	p := exec.Command(os.Args[0])
	p.Stdout, p.Stderr = &said, &said
	p.Env = []string{asPortalAPI + "=1", "SERVER_PORT=" + port, "PG_URL=" + dsn, "AUTH_DISABLED=true", "PORTAL_AUTOMATIONS_ENABLED=true",
		"PORTAL_KATALOG_MANAGER_URL=-", "PORTAL_KATALOG_API_URL=-"}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- p.Wait() }()
	t.Cleanup(func() { _ = p.Process.Kill() })
	is := func(what, q string) {
		t.Helper()
		for began := time.Now(); ; time.Sleep(10 * time.Millisecond) {
			var ok bool
			if err := st.Pool().QueryRow(ctx, q).Scan(&ok); err != nil {
				t.Fatal(err)
			}
			if ok {
				return
			}
			select {
			case err := <-ended:
				t.Fatalf("%s: the process ended, %v:\n%s", what, err, &said)
			default:
			}
			if time.Since(began) > 12*time.Second {
				_ = p.Process.Kill()
				<-ended
				t.Fatalf("not so after 12 seconds: %s:\n%s", what, &said)
			}
		}
	}
	is("the runner has the run", `SELECT waits_for = 'clock' AND held_at IS NOT NULL FROM automation_runs WHERE automation = 'own.a'`)
	// It has the process's scripts: one runs, or the reason is that none does here.
	is("the script's run is over", `SELECT state IN ('done', 'failed') FROM automation_runs WHERE automation = 'own.b'`)
	var state, details string
	if err := st.Pool().QueryRow(ctx, `SELECT r.state, coalesce(max(l.entry::json->>'details'), '') FROM automation_runs r
		JOIN automation_run_log l ON l.run = r.id WHERE r.automation = 'own.b' GROUP BY r.state`).Scan(&state, &details); err != nil {
		t.Fatal(err)
	}
	if want := map[bool]string{true: "done ", false: "failed lock: none on " + runtime.GOOS}[runtime.GOOS == "linux"]; state+" "+details != want {
		t.Errorf("the script's run ended %s %s, want %s", state, details, want)
	}

	// A request that keeps the server from closing, and the run's row, which
	// keeps the runner from letting go.
	var request net.Conn
	for began := time.Now(); request == nil; time.Sleep(10 * time.Millisecond) {
		if request, err = net.Dial("tcp", address); err != nil && time.Since(began) > 10*time.Second {
			t.Fatal(err)
		}
	}
	defer request.Close()
	if _, err := fmt.Fprintf(request, "POST /api/portal/automations HTTP/1.1\r\nHost: portal\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	row, err := st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = row.Rollback(ctx) }()
	if _, err := row.Exec(ctx, `SELECT 1 FROM automation_runs WHERE automation = 'own.a' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	if err := p.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	is("the runs are let go while a request is open", `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%SET held_at = NULL%')`)
	request.Close()
	select {
	case err := <-ended:
		t.Fatalf("the process ended before its runner, %v:\n%s", err, &said)
	case <-time.After(4 * time.Second): // past the time the pools have to close
	}
	if err := row.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("the process ended with %v:\n%s", err, &said)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the process goes on")
	}
	is("the run is free", `SELECT held_at IS NULL FROM automation_runs WHERE automation = 'own.a'`)

	// It looked at its start whether scripts run here.
	want := "scripts: ready"
	if runtime.GOOS != "linux" {
		want = "scripts: none runs, lock: none on " + runtime.GOOS
	}
	if strings.Count(said.String(), "scripts: ") != 1 || !strings.Contains(said.String(), want+"\n") {
		t.Errorf("not %q once in:\n%s", want, &said)
	}
}

// A restored database is dealt with before the process serves anything: where
// that fails, it does not start.
func TestARestoreIsMetBeforeAnythingStarts(t *testing.T) {
	dsn, ctx := ownDatabase(t), context.Background()
	st, err := store.New(ctx, dsn, "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runner.Meet(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO automations (name, origin, title) VALUES ('own.a', 'own', 'sample');
		UPDATE automation_home SET database_oid = '1';
		CREATE FUNCTION no_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no pause'; END $$;
		CREATE TRIGGER no_pause BEFORE INSERT ON automation_pauses EXECUTE FUNCTION no_pause()`); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(free.Addr().String())
	free.Close()
	var said bytes.Buffer
	p := exec.Command(os.Args[0])
	p.Stdout, p.Stderr = &said, &said
	p.Env = []string{asPortalAPI + "=1", "SERVER_PORT=" + port, "PG_URL=" + dsn, "AUTH_DISABLED=true",
		"PORTAL_KATALOG_MANAGER_URL=-", "PORTAL_KATALOG_API_URL=-"}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- p.Wait() }()
	select {
	case err := <-ended:
		if err == nil || !strings.Contains(said.String(), "no pause") {
			t.Errorf("the process ended with %v:\n%s", err, &said)
		}
	case <-time.After(10 * time.Second):
		_ = p.Process.Kill()
		<-ended
		t.Errorf("the process started beside a restore that was not dealt with:\n%s", &said)
	}
}

// What doesn't close holds up neither the others nor the process.
func TestCloseWithin(t *testing.T) {
	never, other := make(chan bool), make(chan bool, 1)
	defer close(never)
	began := time.Now()
	closeWithin(50*time.Millisecond, func() { <-never }, func() { other <- true })
	if took := time.Since(began); took > 5*time.Second || len(other) != 1 {
		t.Errorf("%s, the other closed: %d", took, len(other))
	}
	closeWithin(time.Hour, func() {})
}
