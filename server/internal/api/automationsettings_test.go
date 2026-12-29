package api

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/k8s/k8sfake"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// operated gives portal-api the platform's resource in a cluster of its own,
// with spec.automations as given.
func (e *autoEnv) operated(automations jsonMap) *k8sfake.Server {
	e.t.Helper()
	kube := k8sfake.New(e.t)
	spec := jsonMap{}
	if automations != nil {
		spec["automations"] = automations
	}
	kube.Put("zaentrums", map[string]any{"apiVersion": "zaentrum.io/v1alpha1", "kind": "Zaentrum",
		"metadata": map[string]any{"name": "zaentrum"}, "spec": map[string]any(spec)})
	e.api.cfg.OperatorGroup, e.api.cfg.OperatorVersion, e.api.cfg.OperatorPlural = "zaentrum.io", "v1alpha1", "zaentrums"
	e.api.op = operator.New(kube.Client("zaentrum"), e.api.cfg)
	return kube
}

// restorePages are the answers after a restore of the database.
func restorePages(p *pages) {
	e := p.e
	t := e.t
	t.Helper()
	// The list shows each one's last run, with an id and moments of the database.
	p.normal = sameEachTime()
	defer func() { p.normal = nil }()
	ctx := context.Background()
	sweep, guard := e.kept("sweep", "sweeping"), e.kept("guard", "guarding")
	e.must(200, "POST", "/automations/"+guard+"/pause", nil)
	id := begunRun(t, e.st, sweep)
	// The database is put back from a set: it is another one.
	runSQL(t, e.st, `UPDATE automation_home SET database_oid = '1'`)
	// Until it is dealt with, nothing is started.
	e.api.cfg.AutomationsEnabled = true
	p.take("start-restored", 409, "POST", "/automations/"+sweep+"/start", nil)
	e.api.cfg.AutomationsEnabled = false
	if err := e.api.MeetRestore(ctx); err != nil {
		t.Fatal(err)
	}
	runSQL(t, e.st, `UPDATE automation_pauses SET paused_at = $1 WHERE by_kind = 'restore'`, e.clock())
	var ended string
	if err := e.st.Pool().QueryRow(ctx, `SELECT state || ' ' || reason FROM automation_runs WHERE id = $1`, id).Scan(&ended); err != nil {
		t.Fatal(err)
	}
	if ended != "stopped restored" {
		t.Errorf("the run: %s", ended)
	}
	before := p.take("after-a-restore", 200, "GET", "/automations", nil)
	if before["pausedByRestore"] != 2.0 {
		t.Errorf("after the restore: %v", before["pausedByRestore"])
	}
	p.take("resume-restored", 200, "POST", "/automations/resume-restored", nil)
	// The restore's pause is gone, the admin's is not.
	if after := e.must(200, "GET", "/automations", nil); after["pausedByRestore"] != 0.0 {
		t.Errorf("after resuming: %v", after["pausedByRestore"])
	}
	if got := e.pausers(sweep) + "|" + e.pausers(guard); got != "|admin first" {
		t.Errorf("paused by %q", got)
	}
	if again := e.must(200, "POST", "/automations/resume-restored", nil); len(again["resumed"].([]any))+len(again["paused"].([]any)) != 0 {
		t.Errorf("a second time: %v", again)
	}
}

// alertPages is the answer of the alerts where an automation stopped, without an
// operator.
func alertPages(p *pages) {
	e := p.e
	t := e.t
	t.Helper()
	e.api.cfg.AutomationsEnabled = true
	id := begunRun(t, e.st, e.kept("sweep", "sweeping"))
	runSQL(t, e.st, `UPDATE automation_runs SET state = 'failed', reason = 'refused', began_at = $2, ended_at = clock_timestamp()
		WHERE id = $1`, id, e.clock())
	e.api.checkAlerts(context.Background())
	// Ids the database and the runner gave are not the same twice.
	runSQL(t, e.st, `UPDATE alerts SET id = '44444444-4444-4444-4444-444444444444',
		vals = jsonb_set(vals, '{run}', '"0123456789abcdef0123456789abcdef"')`)
	p.take("alert-automation", 200, "GET", "/alerts", nil)
}

// settingsPages are the answers of the settings, each refusal among them.
func settingsPages(p *pages) {
	e := p.e
	t := e.t
	t.Helper()
	const at = "/automations/settings"
	p.take("settings-not-operated", 409, "PATCH", at, jsonMap{"enabled": true})
	kube := e.operated(nil)
	p.take("settings-enabled", 400, "PATCH", at, jsonMap{"enabled": "yes"})
	p.take("settings-runs-kept-days", 400, "PATCH", at, jsonMap{"runsKeptDays": 6})
	p.take("settings-floor", 400, "PATCH", at, jsonMap{"floor": 1})
	p.take("settings-saved", 200, "PATCH", at, jsonMap{"enabled": true, "runsKeptDays": 30})
	kube.Forbidden["zaentrums"] = true
	p.take("settings-write-forbidden", 503, "PATCH", at, jsonMap{"enabled": false})
	delete(kube.Forbidden, "zaentrums")
	fail := func(code int, words string) func(k8sfake.Call) (int, string, bool) {
		return func(c k8sfake.Call) (int, string, bool) { return code, words, c.Method == "PATCH" }
	}
	kube.Fail = fail(422, "spec.automations.runsKeptDays: refused")
	p.take("settings-write-refused", 422, "PATCH", at, jsonMap{"runsKeptDays": 8})
	kube.Fail = fail(500, "out of order")
	p.take("settings-cluster-failed", 502, "PATCH", at, jsonMap{"runsKeptDays": 8})
	kube.Fail = nil
	kube.Unknown = func(string, map[string]any) []string { return []string{"spec.automations"} }
	p.take("settings-unknown", 503, "PATCH", at, jsonMap{"runsKeptDays": 8})
}

// The settings write spec.automations, each field alone too, and refuse what
// the resource refuses.
func TestAutomationSettingsWriteTheResource(t *testing.T) {
	e := newAutoEnv(t)
	logs := captureLog(t)
	kube := e.operated(nil)
	const at = "/automations/settings"
	written := func() string {
		b, _ := json.Marshal(kube.Object("zaentrums", "zaentrum")["spec"])
		return string(b)
	}
	patches := func() (n int) {
		for _, c := range kube.Calls() {
			if c.Method == "PATCH" {
				n++
			}
		}
		return n
	}
	is := func(out jsonMap, want string) {
		t.Helper()
		if got, _ := json.Marshal(out); string(got) != want {
			t.Errorf("answered %s, want %s", got, want)
		}
	}
	is(e.must(200, "PATCH", at, jsonMap{}), `{"enabled":false,"runsKeptDays":90}`)
	if patches() != 0 {
		t.Error("nothing was written, and nothing should be")
	}
	is(e.must(200, "PATCH", at, jsonMap{"enabled": true}), `{"enabled":true,"runsKeptDays":90}`)
	is(e.must(200, "PATCH", at, jsonMap{"runsKeptDays": 7}), `{"enabled":true,"runsKeptDays":7}`)
	is(e.must(200, "PATCH", at, jsonMap{"runsKeptDays": 365, "enabled": nil}), `{"enabled":true,"runsKeptDays":365}`)
	if got := written(); got != `{"automations":{"enabled":true,"runsKeptDays":365}}` {
		t.Errorf("the resource: %s", got)
	}
	if !strings.Contains(logs.String(), "automations: ") || !strings.Contains(logs.String(), " saved the settings") {
		t.Errorf("log: %s", logs)
	}
	sent := patches()
	for _, body := range []string{`{"runsKeptDays":6}`, `{"runsKeptDays":366}`, `{"runsKeptDays":7.5}`, `{"runsKeptDays":"30"}`,
		`{"enabled":1}`, `{"floor":1}`, `{"enabled":true,"spec":{}}`, `[]`} {
		rec := e.do(adminOne, "PATCH", at, body)
		if rec.Code != 400 {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	if patches() != sent {
		t.Error("a refused body was written")
	}
	for who, claims := range map[string]map[string]any{"nobody": nil, "a person": viewerPortal, "an admin of the media app": adminMedia} {
		if rec := e.do(claims, "PATCH", at, jsonMap{"enabled": false}); rec.Code != 401 && rec.Code != 403 {
			t.Errorf("%s = %d", who, rec.Code)
		}
	}
	kube.Remove("zaentrums", "zaentrum")
	e.refused(409, "not-run-by-operator", "PATCH", at, jsonMap{"enabled": false})
}

// The list says the zone the schedules go by, and a saved draft the next three
// times of each schedule start in it.
func TestTheSchedulesZoneAndNextTimes(t *testing.T) {
	e := newAutoEnv(t)
	code := func(crons ...string) string {
		out := "flow: 1\ntitle: nightly\n\nstarts:\n"
		for i, c := range crons {
			out += "  - id: " + []string{"first", "second"}[i] + "\n    kind: schedule\n    cron: " + c + "\n    next: only\n"
		}
		return out + "\nsteps:\n  - id: only\n    kind: action\n    command: catalog failed\n"
	}
	next := func(key string, crons ...string) string {
		t.Helper()
		out := e.must(200, "GET", "/automations/own."+key+"/draft", nil)
		if crons != nil {
			out = e.must(200, "PUT", "/automations/own."+key+"/draft", jsonMap{"revision": out["revision"], "code": code(crons...)})
		}
		b, _ := json.Marshal(out["next"])
		return string(b)
	}
	zone := func() (string, any) {
		out := e.must(200, "GET", "/automations", nil)
		return out["timeZone"].(string), out["timeZoneRefused"]
	}
	e.draft("a", code("0 3 * * *"))
	if z, refused := zone(); z != "UTC" || refused != nil {
		t.Errorf("no zone given: %s %v", z, refused)
	}
	if got := next("a"); got != `{"first":["2026-03-02T03:00:00Z","2026-03-03T03:00:00Z","2026-03-04T03:00:00Z"]}` {
		t.Errorf("in UTC: %s", got)
	}
	e.api.cfg.TimeZone = "Europe/Zurich"
	if z, refused := zone(); z != "Europe/Zurich" || refused != nil {
		t.Errorf("a zone: %s %v", z, refused)
	}
	// Each is written by the zone's clock, which the pages show as it is.
	if got := next("a"); got != `{"first":["2026-03-02T03:00:00+01:00","2026-03-03T03:00:00+01:00","2026-03-04T03:00:00+01:00"]}` {
		t.Errorf("in the zone: %s", got)
	}
	// Winter and summer time, each with its offset.
	if got := next("a", "0 3 28 * *"); got != `{"first":["2026-03-28T03:00:00+01:00","2026-04-28T03:00:00+02:00","2026-05-28T03:00:00+02:00"]}` {
		t.Errorf("across the change of the clocks: %s", got)
	}
	// One with a problem has none, one that never comes has none.
	got := next("a", "0 3 * * *", "61 3 * * *")
	if !strings.HasPrefix(got, `{"first":[`) || strings.Contains(got, "second") {
		t.Errorf("one start with a problem: %s", got)
	}
	if got := next("a", "0 0 30 2 *"); got != `{}` {
		t.Errorf("never: %s", got)
	}
	e.api.cfg.TimeZone = "Nowhere/Town"
	if z, refused := zone(); z != "UTC" || refused != "Nowhere/Town" {
		t.Errorf("a name not known: %s %v", z, refused)
	}
}

// With the runner switched off a restore is dealt with all the same.
func TestARestoreIsMetWhileTheRunnerIsOff(t *testing.T) {
	e := newAutoEnv(t)
	e.api.cfg.AutomationsEnabled = false
	name := e.kept("sweep", "sweeping")
	id := begunRun(t, e.st, name)
	runSQL(t, e.st, `UPDATE automation_home SET database_oid = '1'`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.api.MeetRestore(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.api.endRuns(ctx, 0, 0)
	run, _, _, err := e.st.AutomationRun(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != "stopped" || run.Reason != "restored" {
		t.Errorf("the run: %s %s", run.State, run.Reason)
	}
	if by := e.pausers(name); !slices.Equal(strings.Fields(by), []string{"restore"}) {
		t.Errorf("paused by %q", by)
	}
}
