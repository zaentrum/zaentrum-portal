package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// The schedule's time zone (spec/portal/operations.md, Backups): the operator
// reports the zone its CronJob reads the schedule in, when it is next due
// there, and why a zone asked for is not used.

const zurich = "Europe/Zurich"

// zoned is the platform's resource with a schedule and, where given, what the
// operator reports of its zone.
func zoned(schedule string, report map[string]any) func(p *backupParts) {
	return func(p *backupParts) {
		p.spec["backup"] = map[string]any{"schedule": schedule}
		for k, v := range report {
			p.backup[k] = v
		}
	}
}

func (e *opEnv) readBackups() map[string]any {
	e.t.Helper()
	rec := e.do(http.MethodGet, "/api/portal/backups", nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	return e.decodeBody(rec)
}

func TestBackupsSayTheSchedulesZone(t *testing.T) {
	const next, refusal = "2026-11-20T23:00:00Z", `spec.backup.timeZone "Mars/Olympus" is not a name of the time zone database`
	for name, c := range map[string]struct {
		schedule string
		report   map[string]any
		zone     string
		next     any
		refused  string
		said     string
	}{
		"an older operator reports no zone": {"0 3 * * *", nil, "", nil, "", "0 3 * * *, the cluster's time"},
		"a zone": {"0 3 * * *", map[string]any{"timeZone": zurich, "nextRun": next},
			zurich, next, "", "0 3 * * *, Europe/Zurich"},
		"a zone and a descriptor": {"@daily", map[string]any{"timeZone": zurich, "nextRun": next},
			zurich, next, "", "@daily, Europe/Zurich"},
		"a zone refused, none before it": {"0 3 * * *", map[string]any{"timeZoneRefused": refusal},
			"", nil, refusal, "0 3 * * *, the cluster's time"},
		"a zone refused, the one before it stays": {"0 3 * * *", map[string]any{"timeZone": zurich, "nextRun": next, "timeZoneRefused": refusal},
			zurich, next, refusal, "0 3 * * *, Europe/Zurich"},
		"a schedule that names its zone": {"CRON_TZ=Asia/Tokyo 0 3 * * *", nil, "", nil, "", "0 3 * * *, Asia/Tokyo"},
		"the short form of it":           {"TZ=UTC @daily", nil, "", nil, "", "@daily, UTC"},
		"its own zone over the CronJob's": {"TZ=UTC 0 3 * * *", map[string]any{"timeZone": zurich, "nextRun": next},
			zurich, next, "", "0 3 * * *, UTC"},
		"an interval": {"@every 5h", nil, "", nil, "", "@every 5h"},
		"an interval under a zone": {"@every 90m", map[string]any{"timeZone": zurich},
			zurich, nil, "", "@every 90m"},
		"an interval that names a zone": {"CRON_TZ=UTC @every 5h", nil, "", nil, "", "@every 5h"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(zoned(c.schedule, c.report))
			got := e.readBackups()
			want := map[string]any{"schedule": c.schedule, "timeZone": c.zone, "nextRun": c.next,
				"timeZoneRefused": c.refused, "scheduleText": c.said}
			for field, value := range want {
				if v, ok := got[field]; !ok || v != value {
					t.Errorf("%s = %v, want %v", field, v, value)
				}
			}
		})
	}
}

// Backups that are off have no next run and no zone to refuse, whatever a
// status not yet written again says.
func TestBackupsOffHaveNoNextRun(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(func(p *backupParts) {
		p.spec["backup"] = map[string]any{"enabled": false}
		p.backup["timeZone"], p.backup["nextRun"], p.backup["timeZoneRefused"] = zurich, "2026-11-20T23:00:00Z", "refused"
	})
	got := e.readBackups()
	if got["nextRun"] != nil || got["timeZoneRefused"] != "" || got["timeZone"] != zurich {
		t.Errorf("off: nextRun %v, timeZoneRefused %v, timeZone %v", got["nextRun"], got["timeZoneRefused"], got["timeZone"])
	}
}

// Saving the settings writes the fields given alone: the zone, which the page
// doesn't set, stays as the resource has it.
func TestBackupSettingsKeepTheZone(t *testing.T) {
	for name, body := range map[string]string{
		"another schedule":            `{"schedule": "0 4 * * *"}`,
		"every setting of the dialog": `{"enabled": true, "schedule": "@weekly", "retention": 9, "claimName": "elsewhere"}`,
		"the schedule left empty":     `{"schedule": "@daily"}`,
		"switched off":                `{"enabled": false}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(func(p *backupParts) {
				p.spec["backup"] = map[string]any{"schedule": "0 3 * * *", "timeZone": zurich, "size": "9Gi"}
			})
			if rec := e.do(http.MethodPatch, "/api/portal/backups", body); rec.Code != http.StatusOK {
				t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
			}
			spec, _ := e.kube.Object("zaentrums", "zaentrum")["spec"].(map[string]any)["backup"].(map[string]any)
			if spec["timeZone"] != zurich || spec["size"] != "9Gi" {
				t.Errorf("spec.backup = %v", spec)
			}
			for _, p := range e.patches() {
				if raw, _ := json.Marshal(p); strings.Contains(string(raw), "timeZone") {
					t.Errorf("the write names the zone: %s", raw)
				}
			}
		})
	}
}

// whenHolds is a when as zae reads it: set, else the values of is, else not.
func whenHolds(t *testing.T, w *declaredOutputWhen, answer map[string]any) bool {
	t.Helper()
	if w == nil {
		return true
	}
	v, _ := pathIn(answer, w.Path)
	if w.Set != nil {
		return (v != nil && v != "" && v != false) == *w.Set
	}
	got, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	among := func(values []json.RawMessage) bool {
		return slices.ContainsFunc(values, func(raw json.RawMessage) bool { return string(raw) == string(got) })
	}
	if len(w.Is) > 0 {
		return among(w.Is)
	}
	return !among(w.Not)
}

// printed are the lines `backups` prints of an answer, by each line's when.
func printed(t *testing.T, o declaredOutput, answer map[string]any) []string {
	t.Helper()
	var out []string
	for _, s := range o.Sections {
		if s.When.Path == "reason" {
			continue
		}
		for _, l := range s.Lines {
			if whenHolds(t, l.When, answer) {
				out = append(out, l.Text)
			}
		}
	}
	return out
}

// `zae portal backups` says the schedule with the zone it is read in, the next
// backup where one is reported, and a zone refused.
func TestBackupsCommandSaysTheZone(t *testing.T) {
	const next = "next backup: {nextRun|date}"
	const refused = "time zone refused: {timeZoneRefused}"
	for name, c := range map[string]struct {
		report       map[string]any
		next, refuse bool
	}{
		"an older operator": {nil, false, false},
		"a zone":            {map[string]any{"timeZone": zurich, "nextRun": "2026-11-20T23:00:00Z"}, true, false},
		"a zone refused":    {map[string]any{"timeZoneRefused": "no such zone"}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(zoned("0 3 * * *", c.report))
			lines := printed(t, outputOf(t, declaredBackups(t)["backups"]), e.readBackups())
			head := "backups of {platform} · {scheduleText} · the newest {retention} kept · claim {claim.name}, {claim.freeBytes|bytes} free"
			if len(lines) == 0 || lines[0] != head {
				t.Errorf("the first line of %q, want %q", lines, head)
			}
			if slices.Contains(lines, next) != c.next || slices.Contains(lines, refused) != c.refuse {
				t.Errorf("next %v, refused %v: %q", c.next, c.refuse, lines)
			}
		})
	}
}
