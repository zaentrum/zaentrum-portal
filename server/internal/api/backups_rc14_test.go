package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/k8s/k8sfake"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// R.C14: the backups' interface (spec/portal/operations.md, Backups). The
// resource these tests seed has the annotations and the status fields the
// operator reads and writes.

const (
	setOK         = "2026-11-20T00-00-05Z"
	setIncomplete = "2026-11-19T00-00-05Z"
	setNewer      = "2026-11-18T00-00-05Z"
	setOther      = "2026-11-17T00-00-05Z"
	// setUnlisted is kept, and older than the sets the status lists.
	setUnlisted = "2026-10-01T00-00-05Z"
	setGone     = "2026-09-01T00-00-05Z"

	thePlatform = "media.example.org"
)

// backupParts are the parts of the resource a test changes before it is
// seeded.
type backupParts struct {
	spec, annotations, status, backup, storage map[string]any
}

// putBackups seeds the platform's resource with four sets on its claim, the
// newest made now.
func (e *opEnv) putBackups(change func(p *backupParts)) {
	now := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	p := &backupParts{
		spec:        map[string]any{"hostname": thePlatform},
		annotations: map[string]any{"example.org/kept": "yes"},
		backup: map[string]any{
			"lastSuccess": now, "lastDump": setOK, "job": "zaentrum-backup-1", "request": "asked-1",
			"dumps": []any{setOK, setIncomplete, setNewer, setOther, setUnlisted},
			"sets": []any{
				map[string]any{"name": setOK, "bytes": 1000, "version": "v0.6.9", "whole": true, "own": true, "versionRule": "ok"},
				map[string]any{"name": setIncomplete, "bytes": 10, "version": "v0.6.9", "whole": false, "own": true, "versionRule": "ok"},
				map[string]any{"name": setNewer, "bytes": 900, "version": "v0.7.0", "whole": true, "own": false, "versionRule": "newer"},
				map[string]any{"name": setOther, "bytes": 800, "whole": true, "versionRule": "not-comparable"},
			},
		},
		storage: map[string]any{
			"request": "look-1",
			"volumes": []any{
				map[string]any{"name": "postgres-data", "claim": "postgres-data", "filesystem": "node-1/a1"},
				map[string]any{"name": "backups", "claim": "backups", "sizeBytes": 5000, "freeBytes": 2000, "filesystem": "node-1/a1", "measuredAt": now},
			},
		},
	}
	p.status = map[string]any{"phase": "Ready", "currentVersion": "v0.6.9",
		"conditions": []any{map[string]any{"type": "Backup", "status": "True", "reason": "Succeeded", "message": "fine"}}}
	if change != nil {
		change(p)
	}
	p.status["backup"], p.status["storage"] = p.backup, p.storage
	e.kube.Put("zaentrums", map[string]any{"apiVersion": "zaentrum.io/v1alpha1", "kind": "Zaentrum",
		"metadata": map[string]any{"name": "zaentrum", "annotations": p.annotations}, "spec": p.spec})
	e.kube.SetStatus("zaentrums", "zaentrum", p.status)
}

func condition(kind, status, reason, message string) []any {
	return []any{map[string]any{"type": kind, "status": status, "reason": reason, "message": message}}
}

func (e *opEnv) annotations() map[string]any {
	md, _ := e.kube.Object("zaentrums", "zaentrum")["metadata"].(map[string]any)
	ann, _ := md["annotations"].(map[string]any)
	return ann
}

// logged is what portal-api logs while the test runs.
func logged(t *testing.T) *bytes.Buffer {
	var said bytes.Buffer
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &said
}

// refusedWith holds an answer to a refusal, and the resource to not having
// been written.
func (e *opEnv) refusedWith(rec *httptest.ResponseRecorder, status int, code string) {
	e.t.Helper()
	if rec.Code != status || e.decodeBody(rec)["error"] != code {
		e.t.Errorf("answered %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
	if n := len(e.patches()); n != 0 {
		e.t.Errorf("a refusal wrote %d times: %v", n, e.patches())
	}
}

func (e *opEnv) restore(name, body string) *httptest.ResponseRecorder {
	return e.do(http.MethodPost, "/api/portal/backups/"+name+"/restore", body)
}

const confirmed = `{"confirm": "` + thePlatform + `"}`

func TestRC14BackupsAreRead(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(func(p *backupParts) {
		p.spec["backup"] = map[string]any{"schedule": "0 */6 * * *"}
		p.status["conditions"] = condition("Restore", "False", "NewerVersion", "refused: …")
		p.backup["restore"] = map[string]any{"request": setNewer + "#1", "result": "Refused", "message": "refused: …",
			"startedAt": "2026-11-20T10:00:00Z", "finishedAt": "2026-11-20T10:00:00Z"}
	})
	rec := e.do(http.MethodGet, "/api/portal/backups", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	got := e.decodeBody(rec)
	at, measured := got["last"].(map[string]any)["at"], got["claim"].(map[string]any)["measuredAt"]
	if at == nil || at != measured {
		t.Errorf("last.at %v and claim.measuredAt %v are the status's", at, measured)
	}
	var want map[string]any
	_ = json.Unmarshal([]byte(`{
		"available": true, "platform": "media.example.org", "version": "v0.6.9",
		"enabled": true, "noVolume": false, "schedule": "0 */6 * * *", "retention": 7, "restoreAsked": "",
		"timeZone": "", "nextRun": null, "timeZoneRefused": "", "scheduleText": "0 */6 * * *, the cluster's time",
		"runningSchedule": "", "waitingScheduleText": "",
		"claim": {"name": "backups", "sizeBytes": 5000, "freeBytes": 2000, "withDatabases": true, "request": "look-1"},
		"state": "ok", "last": {"name": "2026-11-20T00-00-05Z", "bytes": 1000}, "failure": null, "request": "asked-1",
		"backups": [
			{"name": "2026-11-20T00-00-05Z", "madeAt": "2026-11-20T00:00:05Z", "bytes": 1000, "version": "v0.6.9", "whole": true, "own": true, "restorable": "yes"},
			{"name": "2026-11-19T00-00-05Z", "madeAt": "2026-11-19T00:00:05Z", "bytes": 10, "version": "v0.6.9", "whole": false, "own": true, "restorable": "incomplete"},
			{"name": "2026-11-18T00-00-05Z", "madeAt": "2026-11-18T00:00:05Z", "bytes": 900, "version": "v0.7.0", "whole": true, "own": false, "restorable": "newer"},
			{"name": "2026-11-17T00-00-05Z", "madeAt": "2026-11-17T00:00:05Z", "bytes": 800, "version": "", "whole": true, "own": null, "restorable": "not-comparable"}],
		"restore": {"request": "2026-11-18T00-00-05Z#1", "result": "Refused", "message": "refused: …", "reason": "NewerVersion",
			"startedAt": "2026-11-20T10:00:00Z", "finishedAt": "2026-11-20T10:00:00Z"}
	}`), &want)
	delete(got["last"].(map[string]any), "at")
	delete(got["claim"].(map[string]any), "measuredAt")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GET answered\n%v\nwant\n%v", got, want)
	}
}

func TestRC14BackupsNotAvailable(t *testing.T) {
	e := newOpEnv(t)
	if rec := e.do(http.MethodGet, "/api/portal/backups", nil); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"available":false,"reason":"no-operator"}` {
		t.Errorf("without a resource: %d %s", rec.Code, rec.Body)
	}
	e.putBackups(func(p *backupParts) { p.spec["databases"] = map[string]any{"mode": "external"} })
	if rec := e.do(http.MethodGet, "/api/portal/backups", nil); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"available":false,"reason":"external-databases"}` {
		t.Errorf("external databases: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPatch, "/api/portal/backups", `{"enabled": true}`},
		{http.MethodPost, "/api/portal/backups", ""},
		{http.MethodPost, "/api/portal/backups/look", ""},
		{http.MethodPost, "/api/portal/backups/" + setOK + "/restore", confirmed},
	} {
		e.refusedWith(e.do(c.method, c.path, c.body), http.StatusConflict, "backups_databases_external")
	}
	e.kube.Remove("zaentrums", "zaentrum")
	e.refusedWith(e.restore(setOK, confirmed), http.StatusConflict, "backups_not_run_by_operator")
	e.kube.Forbidden["zaentrums"] = true
	e.refusedWith(e.do(http.MethodGet, "/api/portal/backups", nil), http.StatusServiceUnavailable, "platform_read_forbidden")
	e.refusedWith(e.restore(setOK, confirmed), http.StatusServiceUnavailable, "platform_read_forbidden")
}

func TestRC14BackupsState(t *testing.T) {
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	failed := func(p *backupParts) {
		p.backup["lastFailure"] = ago(time.Minute)
		p.status["conditions"] = condition("Backup", "False", "Failed",
			"zaentrum-backup-2 failed: no space left; the latest that succeeded wrote "+setOK+", 2026-11-20 00:01 UTC")
	}
	for name, c := range map[string]struct {
		change  func(p *backupParts)
		state   string
		enabled bool
		reason  string
	}{
		"ok":                                    {nil, "ok", true, ""},
		"running":                               {func(p *backupParts) { failed(p); p.backup["running"] = "zaentrum-backup-3" }, "running", true, "no space left"},
		"failed":                                {failed, "failed", true, "no space left"},
		"none yet":                              {func(p *backupParts) { p.backup = map[string]any{} }, "none-yet", true, ""},
		"old after the two days of the default": {func(p *backupParts) { p.backup["lastSuccess"] = ago(49 * time.Hour) }, "old", true, ""},
		"within the days the alerts name": {func(p *backupParts) {
			p.backup["lastSuccess"] = ago(49 * time.Hour)
			p.spec["alerts"] = map[string]any{"backupAgeDays": 3}
		}, "ok", true, ""},
		"off": {func(p *backupParts) { failed(p); p.spec["backup"] = map[string]any{"enabled": false} }, "off", false, "no space left"},
		"off, as the operator says": {func(p *backupParts) {
			p.status["conditions"] = condition("Backup", "False", "Disabled", "the bundled Postgres keeps its data on an emptyDir")
		}, "off", false, ""},
		"switched on, before the operator says so": {func(p *backupParts) {
			p.spec["backup"] = map[string]any{"enabled": true}
			p.status["conditions"] = condition("Backup", "False", "Disabled", "the bundled Postgres is not backed up")
		}, "ok", true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(c.change)
			got := e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
			if got["state"] != c.state || got["enabled"] != c.enabled {
				t.Errorf("state %v, enabled %v, want %s, %v", got["state"], got["enabled"], c.state, c.enabled)
			}
			if f, _ := got["failure"].(map[string]any); c.reason != "" && f["reason"] != c.reason {
				t.Errorf("failure = %v, want the reason %q alone", got["failure"], c.reason)
			}
		})
	}
}

// After a change of the claim, what the status lists is the former claim's.
func TestRC14SetsOfAnotherClaimDontCount(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(func(p *backupParts) { p.spec["backup"] = map[string]any{"claimName": "old-backups"} })
	got := e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
	claim := got["claim"].(map[string]any)
	if len(got["backups"].([]any)) != 0 || claim["name"] != "old-backups" || claim["sizeBytes"] != nil || claim["withDatabases"] != false {
		t.Errorf("backups %v, claim %v", got["backups"], claim)
	}
	e.refusedWith(e.restore(setOK, confirmed), http.StatusNotFound, "restore_backup_not_found")
}

func TestRC14SettingsAreWritten(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(func(p *backupParts) { p.spec["backup"] = map[string]any{"size": "9Gi", "claimName": "old-backups"} })
	rec := e.do(http.MethodPatch, "/api/portal/backups", `{"enabled": true, "schedule": "@weekly", "retention": 30, "claimName": ""}`)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":true,"schedule":"@weekly","retention":30,"claimName":""}` {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	raw, _ := json.Marshal(e.kube.Object("zaentrums", "zaentrum")["spec"].(map[string]any)["backup"])
	if string(raw) != `{"enabled":true,"retention":30,"schedule":"@weekly","size":"9Gi"}` {
		t.Errorf("spec.backup = %s", raw)
	}
	// One field alone keeps the others.
	rec = e.do(http.MethodPatch, "/api/portal/backups", `{"enabled": false}`)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":false,"schedule":"@weekly","retention":30,"claimName":""}` {
		t.Errorf("PATCH enabled = %d %s", rec.Code, rec.Body)
	}
}

func TestRC14SettingsRefused(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	for body, code := range map[string]string{
		`{"retention": 0}`:               "backups_retention_invalid",
		`{"retention": 366}`:             "backups_retention_invalid",
		`{"retention": "7"}`:             "backups_retention_invalid",
		`{"schedule": "every day"}`:      "backups_schedule_invalid",
		`{"schedule": 7}`:                "backups_schedule_invalid",
		`{"claimName": "Not a claim"}`:   "backups_claim_invalid",
		`{"claimName": "../backups"}`:    "backups_claim_invalid",
		`{"enabled": "yes"}`:             "backups_value_invalid",
		`{"enabled":true,"retention":0}`: "backups_retention_invalid",
	} {
		e.refusedWith(e.do(http.MethodPatch, "/api/portal/backups", body), http.StatusBadRequest, code)
	}
	if rec := e.do(http.MethodPatch, "/api/portal/backups", `{"size": "9Gi"}`); rec.Code != http.StatusBadRequest || len(e.patches()) != 0 {
		t.Errorf("the claim's size is not set here: %d %s", rec.Code, rec.Body)
	}
	e.kube.Unknown = func(string, map[string]any) []string { return []string{"spec.backup"} }
	rec := e.do(http.MethodPatch, "/api/portal/backups", `{"retention": 9}`)
	if rec.Code != http.StatusServiceUnavailable || e.decodeBody(rec)["error"] != "backups_settings_unknown" || !strings.Contains(rec.Body.String(), "unknown field") {
		t.Errorf("a schema without spec.backup refuses the write: %d %s", rec.Code, rec.Body)
	}
}

func TestRC14Schedules(t *testing.T) {
	for _, s := range []string{"@daily", "@weekly", "@every 12h", "0 0 * * *", "0 */12 * * *", "15,45 1-5/2 1 jan-MAR mon", "0 0 ? * 0"} {
		if !validSchedule(s) {
			t.Errorf("%q is a schedule", s)
		}
	}
	for _, s := range []string{"", "daily", "@fortnightly", "@every", "@every day", "@every -1h", "0 0 * *", "0 0 * * * *", "60 0 * * *", "0 24 * * *",
		"0 0 0 * *", "0 0 * 13 *", "0 0 * * 7", "*/0 * * * *", "5-1 * * * *", "1, * * * *", "-1 * * * *", "+1 * * * *", "TZ=UTC 0 0 * * *"} {
		if validSchedule(s) {
			t.Errorf("%q is no schedule", s)
		}
	}
}

func TestRC14ABackupNow(t *testing.T) {
	said := logged(t)
	e := newOpEnv(t)
	e.putBackups(func(p *backupParts) { p.annotations[operator.AnnotationBackupRequest] = "asked-1" })
	rec := e.do(http.MethodPost, "/api/portal/backups", nil)
	request, _ := e.decodeBody(rec)["request"].(string)
	if rec.Code != http.StatusAccepted || request == "" || request == "asked-1" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if ann := e.annotations(); ann["zaentrum.io/backup-request"] != request || ann["example.org/kept"] != "yes" {
		t.Errorf("annotations = %v", ann)
	}
	if !strings.Contains(said.String(), "asked for a backup: request "+request) {
		t.Errorf("the log names the request: %q", said)
	}
	// Until the operator has answered it, a second one is refused.
	rec = e.do(http.MethodPost, "/api/portal/backups", nil)
	if rec.Code != http.StatusConflict || e.decodeBody(rec)["error"] != "backups_waiting" || e.annotations()["zaentrum.io/backup-request"] != request {
		t.Errorf("a second request: %d %s", rec.Code, rec.Body)
	}
}

func TestRC14ABackupNowRefused(t *testing.T) {
	for code, change := range map[string]func(p *backupParts){
		"backups_off": func(p *backupParts) { p.spec["backup"] = map[string]any{"enabled": false} },
		"backups_no_volume": func(p *backupParts) {
			p.status["conditions"] = condition("Backup", "False", "Disabled", "")
		},
		"backups_running": func(p *backupParts) { p.backup["running"] = "zaentrum-backup-2" },
		"restore_running": func(p *backupParts) {
			p.backup["restore"] = map[string]any{"request": setOK, "result": "Running"}
		},
		"restore_waiting": func(p *backupParts) { p.annotations[operator.AnnotationRestoreRequest] = setOK + "#1" },
	} {
		t.Run(code, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(change)
			e.refusedWith(e.do(http.MethodPost, "/api/portal/backups", nil), http.StatusConflict, code)
		})
	}
}

func TestRC14TheClaimIsReadAgain(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	seen := map[any]bool{}
	for range 2 {
		rec := e.do(http.MethodPost, "/api/portal/backups/look", nil)
		request := e.decodeBody(rec)["request"]
		if rec.Code != http.StatusAccepted || request == "" || seen[request] || e.annotations()["zaentrum.io/storage-request"] != request {
			t.Fatalf("POST look = %d %s, annotations %v", rec.Code, rec.Body, e.annotations())
		}
		seen[request] = true
	}
}

func TestRC14ARestoreIsAskedFor(t *testing.T) {
	said := logged(t)
	e := newOpEnv(t)
	e.putBackups(func(p *backupParts) {
		// The one before has ended, and left the annotations it was asked with.
		p.annotations[operator.AnnotationRestoreRequest] = setOK + "#1"
		p.annotations[operator.AnnotationRestoreAnyVersion] = setOther
		p.backup["restore"] = map[string]any{"request": setOK + "#1", "result": "Succeeded"}
	})
	rec := e.restore(setOK, confirmed)
	request, _ := e.decodeBody(rec)["request"].(string)
	if rec.Code != http.StatusAccepted || !strings.HasPrefix(request, setOK+"#") || request == setOK+"#1" || len(request) < len(setOK)+9 {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	ann := e.annotations()
	if _, left := ann["zaentrum.io/restore-any-version"]; ann["zaentrum.io/restore-request"] != request || left || ann["example.org/kept"] != "yes" {
		t.Errorf("annotations = %v", ann)
	}
	if line := said.String(); !strings.Contains(line, `backups: anonymous (anonymous) asked for a restore of "`+setOK+`": request `+request) {
		t.Errorf("the log names who asked for what: %q", line)
	}
	// Until the operator has answered it, another is refused.
	rec = e.restore(setOK, confirmed)
	if rec.Code != http.StatusConflict || e.decodeBody(rec)["error"] != "restore_waiting" || e.annotations()["zaentrum.io/restore-request"] != request {
		t.Errorf("a second restore: %d %s", rec.Code, rec.Body)
	}
}

func TestRC14ARestoreWhateverItsVersion(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	rec := e.restore(setOther, `{"confirm": "`+thePlatform+`", "anyVersion": true}`)
	if rec.Code != http.StatusAccepted || e.annotations()["zaentrum.io/restore-any-version"] != setOther {
		t.Errorf("restore = %d %s, annotations %v", rec.Code, rec.Body, e.annotations())
	}
}

// A set that is kept and not among those the status lists goes to the
// operator, which reads the claim for it.
func TestRC14ARestoreOfAnOlderSet(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	if rec := e.restore(setUnlisted, confirmed); rec.Code != http.StatusAccepted {
		t.Errorf("restore = %d %s", rec.Code, rec.Body)
	}
}

func TestRC14ARestoreRefused(t *testing.T) {
	restoring := func(result string) func(p *backupParts) {
		return func(p *backupParts) {
			p.backup["restore"] = map[string]any{"request": setOther + "#1", "result": result}
		}
	}
	for name, c := range map[string]struct {
		set, body string
		change    func(p *backupParts)
		status    int
		code      string
	}{
		"no name typed":              {setOK, `{}`, nil, 400, "restore_name_mismatch"},
		"an empty name":              {setOK, `{"confirm": ""}`, nil, 400, "restore_name_mismatch"},
		"another name":               {setOK, `{"confirm": "other.example.org"}`, nil, 400, "restore_name_mismatch"},
		"in other letters":           {setOK, `{"confirm": "Media.example.org"}`, nil, 400, "restore_name_mismatch"},
		"with a space":               {setOK, `{"confirm": "media.example.org "}`, nil, 400, "restore_name_mismatch"},
		"the resource's name":        {setOK, `{"confirm": "zaentrum"}`, nil, 400, "restore_name_mismatch"},
		"a name of another kind":     {setOK, `{"confirm": true}`, nil, 400, "restore_name_mismatch"},
		"an empty name, no hostname": {setOK, `{"confirm": ""}`, func(p *backupParts) { delete(p.spec, "hostname") }, 400, "restore_name_mismatch"},
		"anyVersion of another kind": {setOK, `{"confirm": "media.example.org", "anyVersion": "yes"}`, nil, 400, "backups_value_invalid"},
		"a set that is gone":         {setGone, confirmed, nil, 404, "restore_backup_not_found"},
		"no set's name":              {"latest", confirmed, nil, 404, "restore_backup_not_found"},
		"a value behind the name":    {setOK + "%23x", confirmed, nil, 404, "restore_backup_not_found"},
		"an incomplete set":          {setIncomplete, confirmed, nil, 409, "restore_backup_incomplete"},
		"a newer release's":          {setNewer, `{"confirm": "media.example.org", "anyVersion": true}`, nil, 409, "restore_version_newer"},
		"one not to be compared":     {setOther, confirmed, nil, 409, "restore_version_not_comparable"},
		"while one stops the parts":  {setOK, confirmed, restoring("Stopping"), 409, "restore_running"},
		"while one runs":             {setOK, confirmed, restoring("Running"), 409, "restore_running"},
		"while the phase says so":    {setOK, confirmed, func(p *backupParts) { p.status["phase"] = "Restoring" }, 409, "restore_running"},
		"while one waits": {setOK, confirmed, func(p *backupParts) {
			restoring("Succeeded")(p)
			p.annotations[operator.AnnotationRestoreRequest] = setOK + "#2"
		}, 409, "restore_waiting"},
		"a status that cannot be read": {setOK, confirmed, func(p *backupParts) { p.backup["restore"] = "Running" }, 502, "cluster_unexpected_answer"},
	} {
		t.Run(name, func(t *testing.T) {
			said := logged(t)
			e := newOpEnv(t)
			e.putBackups(c.change)
			e.refusedWith(e.restore(c.set, c.body), c.status, c.code)
			if c.code != "backups_value_invalid" && !strings.Contains(said.String(), "refused, "+c.code) {
				t.Errorf("the log says the refusal: %q", said)
			}
		})
	}
}

// A claim changed under a restore would have the set read from a claim it was
// not checked on: claimName is not written while one waits or runs.
func TestRC14TheClaimStaysDuringARestore(t *testing.T) {
	restore := func(result string) func(p *backupParts) {
		return func(p *backupParts) {
			p.backup["restore"] = map[string]any{"request": setOK + "#1", "result": result}
			p.annotations[operator.AnnotationRestoreRequest] = setOK + "#1"
		}
	}
	for name, c := range map[string]struct {
		change func(p *backupParts)
		code   string
	}{
		"stopping": {restore("Stopping"), "restore_running"},
		"running":  {restore("Running"), "restore_running"},
		"waiting": {func(p *backupParts) {
			p.status["conditions"] = condition("Restore", "Unknown", "Waiting", "waits for the claim")
			p.annotations[operator.AnnotationRestoreRequest] = setOK + "#1"
		}, "restore_waiting"},
		"asked for, not answered": {func(p *backupParts) {
			restore("Succeeded")(p)
			p.annotations[operator.AnnotationRestoreRequest] = setOK + "#2"
		}, "restore_waiting"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(c.change)
			for _, body := range []string{`{"claimName": "other"}`, `{"claimName": ""}`, `{"retention": 9, "claimName": "other"}`} {
				e.refusedWith(e.do(http.MethodPatch, "/api/portal/backups", body), http.StatusConflict, c.code)
			}
			rec := e.do(http.MethodPatch, "/api/portal/backups", `{"enabled": true, "schedule": "@weekly", "retention": 9}`)
			if rec.Code != http.StatusOK {
				t.Errorf("the other settings: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// claim is spec.backup.claimName as the cluster holds it.
func (e *opEnv) claim() any {
	spec, _ := e.kube.Object("zaentrums", "zaentrum")["spec"].(map[string]any)
	backup, _ := spec["backup"].(map[string]any)
	return backup["claimName"]
}

// A restore asked for between the reading and the write of the claim is seen;
// a status written meanwhile only has the change decided again.
func TestRC14TheClaimAsARestoreArrives(t *testing.T) {
	const body = `{"claimName": "other"}`
	e := newOpEnv(t)
	e.putBackups(nil)
	e.beforeAPatch(func() {
		obj := e.kube.Object("zaentrums", "zaentrum")
		obj["metadata"].(map[string]any)["annotations"].(map[string]any)["zaentrum.io/restore-request"] = setOK + "#theirs"
		e.kube.Put("zaentrums", obj)
	})
	rec := e.do(http.MethodPatch, "/api/portal/backups", body)
	if rec.Code != http.StatusConflict || e.decodeBody(rec)["error"] != "restore_waiting" || e.claim() != nil {
		t.Errorf("PATCH = %d %s, claim %v", rec.Code, rec.Body, e.claim())
	}

	e = newOpEnv(t)
	e.putBackups(nil)
	e.beforeAPatch(func() { e.kube.Put("zaentrums", e.kube.Object("zaentrums", "zaentrum")) })
	if rec := e.do(http.MethodPatch, "/api/portal/backups", body); rec.Code != http.StatusOK || e.claim() != "other" || len(e.patches()) != 2 {
		t.Errorf("PATCH = %d %s after %d writes", rec.Code, rec.Body, len(e.patches()))
	}

	e = newOpEnv(t)
	e.putBackups(nil)
	e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
		return http.StatusConflict, "the object has been modified", c.Method == http.MethodPatch
	}
	rec = e.do(http.MethodPatch, "/api/portal/backups", body)
	if rec.Code != http.StatusConflict || e.decodeBody(rec)["error"] != "backups_resource_busy" {
		t.Errorf("PATCH = %d %s", rec.Code, rec.Body)
	}
}

// A write that reached the cluster, its answer lost, is not logged as refused.
func TestRC14AWriteWhoseAnswerIsLost(t *testing.T) {
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPatch, "/api/portal/backups", `{"retention": 9}`},
		{http.MethodPost, "/api/portal/backups/" + setOK + "/restore", confirmed},
	} {
		t.Run(c.method, func(t *testing.T) {
			said := logged(t)
			e := newOpEnv(t)
			e.putBackups(nil)
			next := e.kube.Config.Handler
			e.kube.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPatch {
					next.ServeHTTP(w, r)
					return
				}
				next.ServeHTTP(httptest.NewRecorder(), r)
				panic(http.ErrAbortHandler)
			})
			rec := e.do(c.method, c.path, c.body)
			if rec.Code != http.StatusBadGateway || e.decodeBody(rec)["error"] != "cluster_unexpected_answer" {
				t.Fatalf("answered %d %s", rec.Code, rec.Body)
			}
			if line := said.String(); !strings.Contains(line, "no answer, may have been written") || strings.Contains(line, "refused") {
				t.Errorf("the log: %q", line)
			}
		})
	}
}

// A report cut short holds ten sets at least: from there on an older name goes
// to the operator, and below it the list is the whole of the claim.
func TestRC14ARestoreWhereTheListMayBeCut(t *testing.T) {
	for listed, status := range map[int]int{9: http.StatusNotFound, 10: http.StatusAccepted, 30: http.StatusAccepted} {
		e := newOpEnv(t)
		e.putBackups(func(p *backupParts) {
			sets := p.backup["sets"].([]any)
			for i := len(sets); i < listed; i++ {
				sets = append(sets, map[string]any{"name": fmt.Sprintf("2026-11-%02dT00-00-05Z", i-3), "bytes": 1, "version": "v0.6.9", "whole": true, "versionRule": "ok"})
			}
			p.backup["sets"] = sets
		})
		if rec := e.restore(setGone, confirmed); rec.Code != status {
			t.Errorf("%d sets listed: %d %s, want %d", listed, rec.Code, rec.Body, status)
		}
	}
}

// Another admin's restore lands between the reading and the write: the write
// is refused, and the next reading finds that restore.
func TestRC14OneRestoreAtATime(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	e.beforeAPatch(func() {
		obj := e.kube.Object("zaentrums", "zaentrum")
		obj["metadata"].(map[string]any)["annotations"].(map[string]any)["zaentrum.io/restore-request"] = setOther + "#theirs"
		e.kube.Put("zaentrums", obj)
	})
	rec := e.restore(setOK, confirmed)
	if rec.Code != http.StatusConflict || e.decodeBody(rec)["error"] != "restore_waiting" || e.annotations()["zaentrum.io/restore-request"] != setOther+"#theirs" {
		t.Errorf("restore = %d %s, annotations %v", rec.Code, rec.Body, e.annotations())
	}
}

// The operator writes its status meanwhile: the request is decided again, and
// goes through.
func TestRC14ARestoreAsTheStatusChanges(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	e.beforeAPatch(func() { e.kube.Put("zaentrums", e.kube.Object("zaentrums", "zaentrum")) })
	if rec := e.restore(setOK, confirmed); rec.Code != http.StatusAccepted || len(e.patches()) != 2 {
		t.Errorf("restore = %d %s after %d writes", rec.Code, rec.Body, len(e.patches()))
	}
}

// beforeAPatch runs meanwhile as the first patch reaches the cluster.
func (e *opEnv) beforeAPatch(meanwhile func()) {
	next, once := e.kube.Config.Handler, sync.Once{}
	e.kube.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			once.Do(meanwhile)
		}
		next.ServeHTTP(w, r)
	})
}

func TestRC14BackupsAreAdminsOnly(t *testing.T) {
	e := newOpEnvAs(t, "zaentrum-user")
	e.putBackups(nil)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/portal/backups", ""},
		{http.MethodPatch, "/api/portal/backups", `{"enabled": false}`},
		{http.MethodPost, "/api/portal/backups", ""},
		{http.MethodPost, "/api/portal/backups/look", ""},
		{http.MethodPost, "/api/portal/backups/" + setOK + "/restore", confirmed},
	} {
		if rec := e.do(c.method, c.path, c.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s by a person who is no admin = %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if len(e.kube.Calls()) != 0 {
		t.Errorf("the cluster was asked: %v", e.kube.Calls())
	}
}
