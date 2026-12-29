package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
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
	written("4 minutes")
	check()
	is("before the loop runs", "")
	e.api.alertsBegan = e.clock()
	check()
	is("the loop just began", "")
	e.later(2 * time.Minute)
	written("2 minutes 50 seconds")
	check()
	is("written less than 3 minutes ago", "")
	written("4 minutes")
	runSQL(t, e.st, `UPDATE automation_runs SET let_go = clock_timestamp() WHERE id = $1`, id)
	check()
	is("let go a moment ago", "")
	written("4 minutes")
	check()
	is("written by nobody", "failed: runner stopped. Open automations to see why. -> /portal/automations/"+name+"/runs/"+id)
	written("1 second")
	check()
	is("written again", "")
	if _, ended := e.toldOf(); len(ended) != 1 || !strings.HasPrefix(ended[0], "sweeping goes on.") {
		t.Errorf("ended: %q", ended)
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
		list[0].(jsonMap)["about"] != name || !strings.Contains(string(watched), `"1 is on"`) || strings.Contains(string(watched), "part-not-ready") {
		t.Fatalf("%v", out)
	}
	id := list[0].(jsonMap)["id"].(string)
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
	e.api.alertsBegan = e.clock().Add(-time.Hour)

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
