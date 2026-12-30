package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s/k8sfake"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// begunRun begins a run of an approved automation and answers its id.
func begunRun(t *testing.T, st *store.Store, name string) (id string) {
	t.Helper()
	if err := st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		approval, p, err := tx.StandingApproval(name)
		if err != nil {
			return err
		}
		v, err := tx.Version(name, p.Number)
		if err != nil {
			return err
		}
		d, _, err := flow.Parse(v.Code)
		if err != nil {
			return err
		}
		id, _, err = runner.Begin(tx, runner.Asked{Automation: name, Approval: approval, Version: p.Number, Code: v.Code, Declared: p.Declared,
			Def: d, Start: "by-hand", By: "first"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func runSQL(t *testing.T, st *store.Store, query string, args ...any) {
	t.Helper()
	if _, err := st.Pool().Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// ranRun is a run that ended so, now; what had ended before it did so a minute
// earlier, as it is where the runner writes them one after the other.
func ranRun(t *testing.T, st *store.Store, name, state, reason string) string {
	t.Helper()
	runSQL(t, st, `UPDATE automation_runs SET began_at = began_at - interval '1 minute', ended_at = ended_at - interval '1 minute'
		WHERE ended_at IS NOT NULL`)
	id := begunRun(t, st, name)
	runSQL(t, st, `UPDATE automation_runs SET state = $2, reason = $3, ended_at = clock_timestamp() WHERE id = $1`, id, state, reason)
	return id
}

// kept is an approved automation of the installation's own.
func (e *autoEnv) kept(key, title string) string {
	e.t.Helper()
	code := flowOf(title, "catalog failed")
	e.draft(key, code)
	e.approved("own."+key, code)
	return "own." + key
}

// toldOf is what is told: the active alerts of GET /alerts, each with what it
// links to, then the ends' sentences, the newest first.
func (e *autoEnv) toldOf() (active, ended []string) {
	e.t.Helper()
	for _, x := range e.must(200, "GET", "/alerts", nil)["alerts"].([]any) {
		if a := x.(jsonMap); a["state"] == "active" {
			active = append(active, fmt.Sprintf("%v -> %v", a["text"], a["link"]))
		}
	}
	rows, err := e.st.Pool().Query(context.Background(), `SELECT end_text FROM alerts WHERE ended_at IS NOT NULL ORDER BY ended_at DESC`)
	if err != nil {
		e.t.Fatal(err)
	}
	if ended, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		e.t.Fatal(err)
	}
	return active, ended
}

// Every start and every end of the sixth alert is read from the run log and
// the automations, and one alert stands for one automation.
func TestAnAutomationThatStoppedIsAlerted(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	e.api.cfg.AutomationsEnabled = true
	name := e.kept("sweep", "sweeping")
	page := "/portal/automations/" + name
	check := func() {
		e.later(time.Minute)
		e.api.checkAlerts(ctx)
	}
	// is holds the one active alert, "" for none, and the newest end.
	is := func(what, active, ended string) {
		t.Helper()
		got, gone := e.toldOf()
		switch {
		case active == "" && len(got) != 0, active != "" && (len(got) != 1 || !strings.Contains(got[0], active)):
			t.Errorf("%s: active %q, want %q", what, got, active)
		}
		if ended != "" && (len(gone) == 0 || !strings.HasPrefix(gone[0], ended)) {
			t.Errorf("%s: ended %q, want %q", what, gone, ended)
		}
	}
	check()
	is("nothing ran", "", "")

	first := ranRun(t, e.st, name, "failed", "refused")
	check()
	is("a run failed", "A run of sweeping that started on ", "")
	is("its link", "failed: refused. Open automations to see why. -> "+page+"/runs/"+first, "")
	check()
	is("looked again", "A run of sweeping that started on ", "")

	ranRun(t, e.st, name, "failed", "no-answer")
	check()
	is("another failed", "2 runs of sweeping failed since ", "")
	is("the first run stays", "the last one: no answer. Open automations to see why. -> "+page+"/runs/"+first, "")

	ranRun(t, e.st, name, "done", "")
	check()
	is("one ran to its end", "", "sweeping ran to its end.")
	check()
	is("what failed before raises none again", "", "")

	ranRun(t, e.st, name, "failed", "over-limit")
	check()
	is("a new one", "over its limit", "")
	e.must(200, "POST", "/automations/"+name+"/pause", nil)
	check()
	is("paused by an admin", "", "sweeping was paused by an admin, so it is not watched now.")
	runSQL(t, e.st, `UPDATE automation_runs SET ended_at = ended_at - interval '1 minute' WHERE ended_at IS NOT NULL`)
	e.must(200, "POST", "/automations/"+name+"/resume", nil)
	check()
	is("resumed: the failure is not told twice", "", "")

	ranRun(t, e.st, name, "failed", "refused")
	check()
	e.must(200, "POST", "/automations/"+name+"/withdraw", nil)
	check()
	is("withdrawn", "", "The approval of sweeping was withdrawn, so it is not watched now.")
	runSQL(t, e.st, `UPDATE automation_runs SET ended_at = ended_at - interval '1 minute' WHERE ended_at IS NOT NULL`)
	e.approved(name, flowOf("sweeping", "catalog failed"))
	check()
	is("approved again", "", "")

	// Paused by another automation.
	e.pause(store.AutomationPause{Name: name, Kind: "automation", ByName: "own.guard", At: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)})
	check()
	is("another paused it", "own.guard paused sweeping on 1 March 2026, 09:00 UTC. Open automations to see it. -> "+page, "")
	runSQL(t, e.st, `DELETE FROM automation_pauses WHERE name = $1`, name)
	check()
	is("lifted", "", "sweeping goes on.")

	// Switched off.
	ranRun(t, e.st, name, "failed", "refused")
	check()
	e.api.cfg.AutomationsEnabled = false
	check()
	is("switched off", "", "Automations are off, so sweeping is not watched now.")
	ranRun(t, e.st, name, "failed", "refused")
	check()
	is("none while off", "", "")
	e.api.cfg.AutomationsEnabled = true
	check()
	is("on again", "A run of sweeping", "")

	// A restore's pause ends nothing and starts nothing.
	e.pause(store.AutomationPause{Name: name, Kind: "restore", At: e.clock()})
	check()
	is("paused by a restore", "A run of sweeping", "")

	// Removed.
	e.must(204, "DELETE", "/automations/"+name, nil)
	check()
	is("removed", "", "sweeping was removed.")
}

// A run that should go on and that nobody has written for 3 minutes is alerted,
// once the alerts' loop has run for as long: a run that waits or is paused with
// its automation is written by whoever holds it.
func TestARunNobodyWritesIsAlerted(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	e.api.cfg.AutomationsEnabled = true
	name := e.kept("sweep", "sweeping")
	id := begunRun(t, e.st, name)
	written := func(ago string) {
		runSQL(t, e.st, `UPDATE automation_runs SET begun = true, state = 'waiting', began_at = clock_timestamp() - interval '1 hour',
			held_at = clock_timestamp() - $2::interval, let_go = NULL WHERE id = $1`, id, ago)
	}
	check := func() {
		e.later(time.Minute)
		e.api.checkAlerts(ctx)
	}
	is := func(what, want string) {
		t.Helper()
		if got, _ := e.toldOf(); strings.Join(got, "\n") != want && (want == "" || len(got) != 1 || !strings.Contains(got[0], want)) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	// The checks hold once they have found it for 3 minutes.
	written("4 minutes")
	for range 3 {
		check()
		is("the checks have not held for 3 minutes", "")
	}
	check()
	alerted := "failed: runner stopped. Open automations to see why. -> /portal/automations/" + name + "/runs/"
	is("written by nobody", alerted+id)
	// One that began before it and ran to its end since says nothing of it.
	ran(t, e.st, begunRun(t, e.st, name), "done", 2*time.Hour, 0)
	written("1 second")
	check()
	is("written again", "")
	if _, ended := e.toldOf(); len(ended) != 1 || !strings.HasPrefix(ended[0], "sweeping goes on.") {
		t.Errorf("ended: %q", ended)
	}
	written("2 minutes 50 seconds")
	check()
	is("written less than 3 minutes ago", "")
	written("4 minutes")
	runSQL(t, e.st, `UPDATE automation_runs SET let_go = clock_timestamp() WHERE id = $1`, id)
	check()
	is("let go a moment ago", "")

	// failed is a check that cannot read the run log.
	failed := func() {
		runSQL(t, e.st, `ALTER TABLE automation_versions RENAME TO versions_away`)
		// With no minute between it and the one before: it is no gap that
		// begins the time anew.
		e.api.checkAlerts(ctx)
		runSQL(t, e.st, `ALTER TABLE versions_away RENAME TO automation_versions`)
	}
	// Each of these begins the 3 minutes anew, and an alert that stands for a
	// silent run stays while they pass.
	for _, c := range []struct {
		what string
		do   func()
		// checks are how many it takes then until the run is told.
		checks int
	}{
		{"nothing", func() {}, 1},
		{"90 seconds between two checks", func() { e.later(30 * time.Second) }, 1},
		{"a gap of more than 90 seconds", func() { e.later(31 * time.Second) }, 4},
		{"a check that failed", failed, 4},
		{"a database that is not at home, with the numbers it had", func() {
			// The same row in a table made anew, and then the old table back.
			runSQL(t, e.st, `ALTER TABLE automation_home RENAME TO home_real;
				CREATE TABLE automation_home (LIKE home_real INCLUDING ALL);
				INSERT INTO automation_home SELECT * FROM home_real`)
			check()
			runSQL(t, e.st, `DROP TABLE automation_home; ALTER TABLE home_real RENAME TO automation_home`)
		}, 4},
		{"a restore that was met", func() {
			runSQL(t, e.st, `ALTER TABLE automation_home RENAME TO home_before;
				CREATE TABLE automation_home (LIKE home_before INCLUDING ALL);
				INSERT INTO automation_home SELECT * FROM home_before;
				DROP TABLE home_before`)
			if err := e.api.MeetRestore(ctx); err != nil {
				t.Fatal(err)
			}
			// The restore stopped the run: another one.
			id = begunRun(t, e.st, name)
		}, 4},
	} {
		written("1 second")
		for range 4 {
			check()
		}
		is(c.what+": before", "")
		written("4 minutes")
		c.do()
		written("4 minutes")
		n := 0
		for got := []string{}; len(got) == 0 && n < 8; got, _ = e.toldOf() {
			check()
			n++
		}
		is(c.what, alerted+id)
		if n != c.checks {
			t.Errorf("%s: told at check %d, want %d", c.what, n, c.checks)
		}
		failed()
		check()
		is(c.what+": it stands while the checks do not hold", alerted+id)
	}
}

// With no operator the sixth alert alone is raised and answered, read by each
// admin for themselves.
func TestTheSixthAlertNeedsNoOperator(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	logs := captureLog(t)
	e.api.cfg.AutomationsEnabled = true
	name := e.kept("sweep", "sweeping")
	runSQL(t, e.st, `INSERT INTO alerts (kind, about, title, text, started_at) VALUES ('volume-full', 'media', 't', 'x', $1)`, e.clock())
	ranRun(t, e.st, name, "failed", "refused")
	e.api.checkAlerts(ctx)
	if !strings.Contains(logs.String(), "alerts: the platform is not run by the operator, so no alert is raised but the automations'") {
		t.Errorf("log: %s", logs)
	}
	out := e.must(200, "GET", "/alerts", nil)
	list := out["alerts"].([]any)
	watched, _ := json.Marshal(out["watched"])
	if out["available"] != false || out["reason"] != "no-operator" || len(list) != 1 || list[0].(jsonMap)["kind"] != "automation-stopped" ||
		list[0].(jsonMap)["about"] != name || !strings.Contains(string(watched), `"1 is on"`) || strings.Contains(string(watched), "part-not-ready") ||
		out["unseen"] != 1.0 {
		t.Fatalf("%v", out)
	}
	id := list[0].(jsonMap)["id"].(string)
	if got := e.as(adminTwo, 200, "POST", "/alerts/"+id+"/read", nil); got["unseen"] != 0.0 {
		t.Errorf("unseen once read: %v", got)
	}
	runSQL(t, e.st, `DELETE FROM alert_seen`)
	seen := func(admin map[string]any) bool {
		for _, x := range e.as(admin, 200, "GET", "/alerts", nil)["alerts"].([]any) {
			if a := x.(jsonMap); a["id"] == id {
				return a["seen"] == true
			}
		}
		t.Fatal("the alert is not listed")
		return false
	}
	e.as(adminOne, 200, "POST", "/alerts/"+id+"/read", nil)
	if !seen(adminOne) || seen(adminTwo) {
		t.Error("read by one admin")
	}
}

// alerting is an approved automation on a portal whose runner is on, with what
// a check then tells: check makes the next one and answers the active alerts.
func alerting(t *testing.T) (e *autoEnv, name string, check func() string) {
	t.Helper()
	e = newAutoEnv(t)
	e.api.cfg.AutomationsEnabled = true
	name = e.kept("sweep", "sweeping")
	return e, name, func() string {
		e.later(time.Minute)
		e.api.checkAlerts(context.Background())
		active, _ := e.toldOf()
		return strings.Join(active, "\n")
	}
}

// ran has a run's times be those, so long ago.
func ran(t *testing.T, st *store.Store, id, state string, began, ended time.Duration) {
	t.Helper()
	runSQL(t, st, `UPDATE automation_runs SET state = $2, began_at = clock_timestamp() - $3 * interval '1 second',
		ended_at = clock_timestamp() - $4 * interval '1 second' WHERE id = $1`, id, state, began.Seconds(), ended.Seconds())
}

// What failed before an admin resumed the automation, or before its standing
// approval, is not told, whether or not a check came in between; nor is a run
// on its way out.
func TestNoOldFailureIsTold(t *testing.T) {
	for what, then := range map[string]func(e *autoEnv, name string){
		"paused by an admin and resumed": func(e *autoEnv, name string) {
			e.must(200, "POST", "/automations/"+name+"/pause", nil)
			e.must(200, "POST", "/automations/"+name+"/resume", nil)
		},
		"paused by a restore and resumed": func(e *autoEnv, name string) {
			e.restored()
			e.must(200, "POST", "/automations/resume-restored", nil)
		},
		"approved anew": func(e *autoEnv, name string) {
			e.must(200, "POST", "/automations/"+name+"/withdraw", nil)
			e.approved(name, flowOf("sweeping", "catalog failed"))
			// By the database's clock, as portal-api's is.
			runSQL(e.t, e.st, `UPDATE automation_approvals SET approved_at = clock_timestamp() WHERE withdrawn_at IS NULL`)
		},
		"a run on its way out": func(e *autoEnv, name string) {
			runSQL(e.t, e.st, `UPDATE automation_runs SET swept = true`)
		},
	} {
		t.Run(what, func(t *testing.T) {
			e, name, check := alerting(t)
			ranRun(t, e.st, name, "failed", "refused")
			then(e, name)
			if got := check(); got != "" {
				t.Errorf("told: %s", got)
			}
			ranRun(t, e.st, name, "failed", "refused")
			if got := check(); !strings.HasPrefix(got, "A run of sweeping ") {
				t.Errorf("what failed after it: %q", got)
			}
		})
	}
}

// A failure written while an alert's end was decided is not lost: up to 10
// seconds before what was looked at counts.
func TestAFailureBesideAnEndIsNotLost(t *testing.T) {
	e, name, check := alerting(t)
	ranRun(t, e.st, name, "failed", "refused")
	check()
	ranRun(t, e.st, name, "done", "")
	if got := check(); got != "" {
		t.Fatalf("not ended: %s", got)
	}
	id := ranRun(t, e.st, name, "failed", "refused")
	ended := func(before string) {
		runSQL(t, e.st, `UPDATE automation_runs SET ended_at = (SELECT (end_vals->>'through')::timestamptz FROM alerts
			WHERE ended_at IS NOT NULL) - $2::interval WHERE id = $1`, id, before)
	}
	ended("20 seconds")
	if got := check(); got != "" {
		t.Errorf("one of 20 seconds before the end: %s", got)
	}
	ended("5 seconds")
	if got := check(); got == "" {
		t.Error("one of 5 seconds before the end is lost")
	}
}

// What is told of failed runs: not one that a run begun after it has done
// since, however they ended; none older than 90 days; and the link is to the
// one that failed first.
func TestWhichFailedRunsAreTold(t *testing.T) {
	t.Run("a run that began before it and ran to its end after it", func(t *testing.T) {
		e, name, check := alerting(t)
		done, failed := begunRun(t, e.st, name), begunRun(t, e.st, name)
		ran(t, e.st, failed, "failed", time.Hour, time.Minute)
		ran(t, e.st, done, "done", 2*time.Hour, 0)
		if got := check(); got == "" {
			t.Error("the failure is not told")
		}
	})
	t.Run("90 days", func(t *testing.T) {
		e, name, check := alerting(t)
		id := begunRun(t, e.st, name)
		ran(t, e.st, id, "failed", 92*24*time.Hour, 91*24*time.Hour)
		if got := check(); got != "" {
			t.Errorf("one of 91 days ago: %s", got)
		}
		// The approval of the test's clock is of before it.
		ran(t, e.st, id, "failed", 92*24*time.Hour, 89*24*time.Hour)
		runSQL(t, e.st, `UPDATE automation_approvals SET approved_at = now() - interval '100 days'`)
		if got := check(); got == "" {
			t.Error("one of 89 days ago is not told")
		}
	})
	t.Run("one an alert was ended for", func(t *testing.T) {
		e, name, check := alerting(t)
		ranRun(t, e.st, name, "failed", "refused")
		if check() == "" {
			t.Fatal("the failure is not told")
		}
		runSQL(t, e.st, `UPDATE automation_runs SET ended_at = ended_at - interval '1 minute'`)
		e.api.cfg.AutomationsEnabled = false
		check()
		e.api.cfg.AutomationsEnabled = true
		if got := check(); got != "" {
			t.Errorf("switched off and on again: %s", got)
		}
	})
	t.Run("the first", func(t *testing.T) {
		e, name, check := alerting(t)
		first := ranRun(t, e.st, name, "failed", "refused")
		ranRun(t, e.st, name, "failed", "no-answer")
		if got := check(); !strings.HasSuffix(got, "/portal/automations/"+name+"/runs/"+first) || !strings.HasPrefix(got, "2 runs of ") {
			t.Errorf("%q", got)
		}
	})
}

// A run that ran beside one that failed, and ended before it, keeps that one
// from being told: keeping leaves it while the failed one is kept.
func TestKeepingBringsNoAlert(t *testing.T) {
	e, name, check := alerting(t)
	const day = 24 * time.Hour
	failed, done := begunRun(t, e.st, name), begunRun(t, e.st, name)
	ran(t, e.st, failed, "failed", 93*day, day)
	ran(t, e.st, done, "done", 92*day, 91*day)
	if got := check(); got != "" {
		t.Fatalf("before keeping: %s", got)
	}
	if _, ran, err := runner.Keep(context.Background(), e.st, 90); err != nil || !ran {
		t.Fatal(ran, err)
	}
	if got := check(); got != "" {
		t.Errorf("after keeping: %s", got)
	}
}

// A run that waits for its first place is written by nobody, and that is no
// trouble.
func TestARunThatWaitsForItsFirstPlaceIsNotSilent(t *testing.T) {
	e, name, check := alerting(t)
	id := begunRun(t, e.st, name)
	runSQL(t, e.st, `UPDATE automation_runs SET began_at = clock_timestamp() - interval '1 hour' WHERE id = $1 AND NOT begun`, id)
	for range 5 {
		if got := check(); got != "" {
			t.Fatalf("told: %s", got)
		}
	}
}

// A status that cannot be read stops the five and not the sixth; where there is
// no resource, unseen counts the sixth alone.
func TestTheSixthAlertNeedsNoStatus(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	st := autoStore(t)
	e.api.alerts, e.api.autos = st, st
	e.api.cfg.AutomationsEnabled = true
	e.status(nil, e.allReady())
	code := flowOf("failing", "catalog failed")
	if err := st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		if err := tx.Ensure("own.a", "own", "failing", e.clock()); err != nil {
			return err
		}
		n, err := tx.AddVersion(store.AutomationVersion{Name: "own.a", Code: code, Hash: "h", CreatedAt: e.clock()})
		if err != nil {
			return err
		}
		return tx.Approve(store.AutomationApproval{Name: "own.a", Number: n, Declared: "{}", DeclaredHash: "h", By: "first", At: e.clock()})
	}); err != nil {
		t.Fatal(err)
	}
	ranRun(t, st, "own.a", "failed", "refused")
	e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
		return http.StatusServiceUnavailable, "unavailable", c.Method == http.MethodGet
	}
	e.api.checkAlerts(context.Background())
	e.kube.Fail = nil
	list := e.list().Alerts
	if len(list) != 1 || list[0].Kind != "automation-stopped" || list[0].State != "active" {
		t.Fatalf("%+v", list)
	}
	runSQL(t, st, `INSERT INTO alerts (kind, about, title, text, started_at) VALUES ('volume-full', 'media', 't', 'x', $1)`, e.clock())
	if got := e.list().Unseen; got != 2 {
		t.Errorf("with a resource: %d unseen", got)
	}
	e.kube.Remove("zaentrums", "zaentrum")
	if doc := e.list(); doc.Unseen != 1 || len(doc.Alerts) != 1 {
		t.Errorf("without a resource: %d unseen, %d listed", doc.Unseen, len(doc.Alerts))
	}
	rec := e.do(adminPortal, http.MethodPost, "/api/portal/alerts/"+list[0].ID+"/read", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"unseen":0`) {
		t.Errorf("read: %d %s", rec.Code, rec.Body)
	}
}

// Each way the sixth alert starts and ends is mailed, also where the mail
// server takes the third try only.
func TestTheSixthAlertIsMailed(t *testing.T) {
	replies := map[string]string{".": "451 4.3.0 try again later"}
	e := newAlertEnv(t, mailtest.Options{Replies: replies})
	st := autoStore(t)
	e.api.alerts, e.api.autos = st, st
	e.api.cfg.AutomationsEnabled = true
	e.status(nil, e.allReady())
	ctx := context.Background()
	auto := func(key, title string) string {
		name, code := "own."+key, flowOf(title, "catalog failed")
		if err := st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
			if err := tx.Ensure(name, "own", title, e.clock()); err != nil {
				return err
			}
			n, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: code, Hash: "h", CreatedAt: e.clock()})
			if err != nil {
				return err
			}
			return tx.Approve(store.AutomationApproval{Name: name, Number: n, Declared: "{}", DeclaredHash: "h", By: "first", At: e.clock()})
		}); err != nil {
			t.Fatal(err)
		}
		return name
	}
	failing, silent, paused := auto("a", "failing"), auto("b", "silent"), auto("c", "paused")
	failed := ranRun(t, st, failing, "failed", "refused")
	stuck := begunRun(t, st, silent)
	runSQL(t, st, `UPDATE automation_runs SET begun = true, held_at = clock_timestamp() - interval '4 minutes',
		began_at = clock_timestamp() - interval '1 hour' WHERE id = $1`, stuck)
	runSQL(t, st, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at) VALUES ($1, 'automation', $2, '', $3)`,
		paused, failing, e.clock())
	// The checks have held for as long as a run may be silent.
	f, err := st.Stopped(ctx, nil, alerts.Kept)
	if err != nil {
		t.Fatal(err)
	}
	e.api.alertSound = soundness{since: e.clock().Add(-alerts.Silent), last: e.clock(), numbers: f.Numbers}

	// The third try: two rounds refused, then the server takes it.
	third := func() {
		t.Helper()
		e.round()
		e.pass(5 * time.Minute)
		e.round()
		before := len(e.smtp.Mails())
		delete(replies, ".")
		e.pass(5 * time.Minute)
		e.round()
		if len(e.smtp.Mails()) == before {
			t.Error("the third try sent nothing")
		}
		replies["."] = "451 4.3.0 try again later"
	}
	third()
	bodies := func() (subjects []string, all string) {
		for _, m := range e.smtp.Mails() {
			subject, _, text := readMail(t, m)
			if m.To[0] == "owner@example.org" {
				subjects = append(subjects, subject)
				all += text + "\n"
			}
		}
		slices.Sort(subjects)
		return subjects, all
	}
	subjects, all := bodies()
	want := []string{"An automation stopped: failing", "An automation stopped: paused", "An automation stopped: silent"}
	if got := slices.Compact(slices.Clone(subjects)); !slices.Equal(got, want) {
		t.Errorf("subjects = %q", got)
	}
	for _, link := range []string{"/portal/automations/" + failing + "/runs/" + failed, "/portal/automations/" + silent + "/runs/" + stuck,
		"/portal/automations/" + paused} {
		if !strings.Contains(all, link) {
			t.Errorf("no mail links to %s:\n%s", link, all)
		}
	}
	states := func() (out []string) {
		for _, a := range e.list().Alerts {
			out = append(out, a.State+" "+a.Mail.State+" "+a.Text)
		}
		slices.Sort(out)
		return out
	}
	for _, s := range states() {
		if !strings.HasPrefix(s, "active sent ") {
			t.Errorf("%s", s)
		}
	}

	// Each ends another way.
	ranRun(t, st, failing, "done", "")
	runSQL(t, st, `UPDATE automation_runs SET held_at = clock_timestamp() WHERE id = $1`, stuck)
	runSQL(t, st, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at) VALUES ($1, 'admin', 'first', 'first', $2)`,
		paused, e.clock())
	sent := len(e.smtp.Mails())
	e.pass(time.Minute)
	third()
	_, all = bodies()
	for _, end := range []string{"failing ran to its end.", "silent goes on.", "paused was paused by an admin, so it is not watched now."} {
		if !strings.Contains(all, end) {
			t.Errorf("no mail says %q", end)
		}
	}
	if len(e.smtp.Mails()) <= sent {
		t.Error("no end mail")
	}
	for _, s := range states() {
		if !strings.HasPrefix(s, "ended ") {
			t.Errorf("%s", s)
		}
	}
}
