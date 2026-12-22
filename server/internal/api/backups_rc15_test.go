package api

import (
	"net/http"
	"testing"
)

// R.C15: what the backups page needs of GET /backups beyond R.C14
// (spec/portal/operations.md, The backups' interface): backups that wait for
// the databases' volume told from backups that are off, and a restore asked
// for that the operator has not taken up yet.

func TestRC15NoVolumeIsToldFromOff(t *testing.T) {
	disabled := func(p *backupParts) {
		p.status["conditions"] = condition("Backup", "False", "Disabled", "the bundled Postgres keeps its data on an emptyDir")
	}
	for name, c := range map[string]struct {
		change   func(p *backupParts)
		noVolume bool
	}{
		"backups are made":         {nil, false},
		"no volume of their own":   {disabled, true},
		"switched off":             {func(p *backupParts) { disabled(p); p.spec["backup"] = map[string]any{"enabled": false} }, false},
		"switched on all the same": {func(p *backupParts) { disabled(p); p.spec["backup"] = map[string]any{"enabled": true} }, false},
		"a backup failed": {func(p *backupParts) {
			p.status["conditions"] = condition("Backup", "False", "Failed", "zaentrum-backup-2 failed: no space left")
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(c.change)
			got := e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
			if got["noVolume"] != c.noVolume {
				t.Errorf("noVolume = %v, want %v (state %v, enabled %v)", got["noVolume"], c.noVolume, got["state"], got["enabled"])
			}
		})
	}
}

func TestRC15ARestoreAskedForIsAnswered(t *testing.T) {
	before := map[string]any{"request": setOther + "#before", "result": "Succeeded"}
	for name, c := range map[string]struct {
		annotation string
		restore    map[string]any
		asked      string
	}{
		"none asked for":                {"", nil, ""},
		"the first, not taken up":       {setOK + "#1", nil, setOK + "#1"},
		"another after one that ended":  {setOK + "#1", before, setOK + "#1"},
		"taken up, and running":         {setOK + "#1", map[string]any{"request": setOK + "#1", "result": "Running"}, ""},
		"answered with a refusal":       {setOK + "#1", map[string]any{"request": setOK + "#1", "result": "Refused"}, ""},
		"as the operator reads it":      {" " + setOK + "#1\n", map[string]any{"request": setOK + "#1", "result": "Succeeded"}, ""},
		"the one that ended, left over": {setOther + "#before", before, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(func(p *backupParts) {
				if c.annotation != "" {
					p.annotations["zaentrum.io/restore-request"] = c.annotation
				}
				if c.restore != nil {
					p.backup["restore"] = c.restore
				}
			})
			got := e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
			if got["restoreAsked"] != c.asked {
				t.Errorf("restoreAsked = %v, want %q", got["restoreAsked"], c.asked)
			}
		})
	}
}

// A page names the last restore it knows of. Where the status has another by
// now, somebody has restored meanwhile, and what was asked for is not set.
func TestRC15ARestoreNamesTheLastOneItKnows(t *testing.T) {
	ended := func(p *backupParts) {
		p.backup["restore"] = map[string]any{"request": setOther + "#1", "result": "Succeeded"}
	}
	for name, c := range map[string]struct {
		change func(p *backupParts)
		// field is what the body says beside the name, "" for nothing.
		field  string
		status int
		code   string
	}{
		"the one the status has":       {ended, `"lastRestore": "` + setOther + `#1"`, http.StatusAccepted, ""},
		"none, and there was none":     {nil, `"lastRestore": ""`, http.StatusAccepted, ""},
		"left out, as zae leaves it":   {ended, "", http.StatusAccepted, ""},
		"null":                         {ended, `"lastRestore": null`, http.StatusAccepted, ""},
		"none, and one has ended":      {ended, `"lastRestore": ""`, http.StatusConflict, "restore_since"},
		"the one before":               {ended, `"lastRestore": "` + setOK + `#0"`, http.StatusConflict, "restore_since"},
		"one, and the status has none": {nil, `"lastRestore": "` + setOK + `#0"`, http.StatusConflict, "restore_since"},
		"a value of another kind":      {ended, `"lastRestore": 1`, http.StatusBadRequest, "backups_value_invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(c.change)
			body := `{"confirm": "` + thePlatform + `"`
			if c.field != "" {
				body += ", " + c.field
			}
			rec := e.restore(setOK, body+"}")
			if c.code != "" {
				e.refusedWith(rec, c.status, c.code)
				return
			}
			if rec.Code != c.status {
				t.Errorf("restore = %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// A restore that ends between the reading and the write is seen too.
func TestRC15ARestoreThatEndsAsOneIsAskedFor(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	e.beforeAPatch(func() {
		obj := e.kube.Object("zaentrums", "zaentrum")
		obj["status"].(map[string]any)["backup"].(map[string]any)["restore"] = map[string]any{"request": setOther + "#theirs", "result": "Succeeded"}
		e.kube.Put("zaentrums", obj)
	})
	rec := e.restore(setOK, `{"confirm": "`+thePlatform+`", "lastRestore": ""}`)
	if rec.Code != http.StatusConflict || e.decodeBody(rec)["error"] != "restore_since" || e.annotations()["zaentrum.io/restore-request"] != nil {
		t.Errorf("restore = %d %s, annotations %v", rec.Code, rec.Body, e.annotations())
	}
}

// A reload between the request and the operator's taking it up.
func TestRC15ARestoreIsThereRightAfterItWasAskedFor(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	rec := e.restore(setOK, confirmed)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	request := e.decodeBody(rec)["request"]
	got := e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
	if got["restoreAsked"] != request || got["restore"] != nil {
		t.Errorf("restoreAsked = %v, restore = %v, want %v and none", got["restoreAsked"], got["restore"], request)
	}
}
