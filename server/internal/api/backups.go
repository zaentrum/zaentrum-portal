package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// ─── backups ─────────────────────────────────────────────────────────────────
//
// The backups of the platform's databases, as the operator makes and reports
// them (package operator, backups.go): what there is, the settings, a backup
// now, a reading of the claim, and a restore.
//
//	GET   /backups                  admin  the settings, the claim, the sets, the last restore
//	PATCH /backups                  admin  writes spec.backup
//	POST  /backups                  admin  asks for a backup now
//	POST  /backups/look             admin  asks for a reading of what the claim holds
//	POST  /backups/{name}/restore   admin  asks for a restore, with the platform's name typed
//
// A request reaches the cluster as portal-api's own service account, so the
// log's line is the only record of who asked.

// The refusals of the backup routes: a case worded as on the mail page keeps
// its code there (mail.go).
var (
	refuseBackupsNotRunByOperator = refusal{Error: "backups_not_run_by_operator", Message: "This platform is not run by the operator, so its backups cannot be read from here."}
	refuseBackupsExternal         = refusal{Error: "backups_databases_external", Message: "The databases run outside the platform. Back them up where they run."}
	refuseBackupsUnknown          = refusal{Error: "backups_settings_unknown", Message: "The cluster does not know backup settings. Update the operator, which brings them."}
	refuseBackupsMayNotChange     = refusal{Error: "backups_write_forbidden", Message: "The portal is not allowed to change the platform's backups. Update the operator, which gives the portal that right."}
	refuseBackupsClusterRefused   = refusal{Error: "backups_write_refused", Message: "The cluster refused the change."}
	refuseBackupsBusy             = refusal{Error: "backups_resource_busy", Message: "The platform's settings changed meanwhile. Try again."}

	refuseBackupSchedule  = refusal{Error: "backups_schedule_invalid", Values: map[string]any{"field": "schedule"}, Message: "This is not a cron schedule."}
	refuseBackupRetention = refusal{Error: "backups_retention_invalid", Values: map[string]any{"field": "retention", "least": backupsKeptLeast, "most": backupsKeptMost}, Message: "A number from 1 to 365."}
	refuseBackupClaim     = refusal{Error: "backups_claim_invalid", Values: map[string]any{"field": "claimName"}, Message: "This is not a name a claim can have."}

	refuseBackupsOff      = refusal{Error: "backups_off", Message: "Backups are off. No new backup is made."}
	refuseBackupsNoVolume = refusal{Error: "backups_no_volume", Message: "The databases are not on a volume of their own yet. Backups start once they are."}
	refuseBackupRunning   = refusal{Error: "backups_running", Message: "A backup already runs."}
	refuseBackupWaiting   = refusal{Error: "backups_waiting", Message: "A backup asked for has not started yet."}

	refuseRestoreName          = refusal{Error: "restore_name_mismatch", Message: "The name typed is not the platform's."}
	refuseRestoreNoSet         = refusal{Error: "restore_backup_not_found", Message: "The backups' claim does not hold it."}
	refuseRestoreIncomplete    = refusal{Error: "restore_backup_incomplete", Message: "This backup is incomplete."}
	refuseRestoreRunning       = refusal{Error: "restore_running", Message: "A restore already runs."}
	refuseRestoreWaiting       = refusal{Error: "restore_waiting", Message: "A restore asked for has not started yet."}
	refuseRestoreSince         = refusal{Error: "restore_since", Message: "Another restore has ended meanwhile."}
	refuseRestoreNotComparable = refusal{Error: "restore_version_not_comparable", Message: "Its version cannot be compared with this platform's."}
)

// refuseRestoreNewer is a set a newer release made.
func refuseRestoreNewer(version, platform string) refusal {
	return refusal{Error: "restore_version_newer", Values: map[string]any{"version": version, "platform": platform},
		Message: "This backup was made by " + version + ", which is newer than this platform (" + platform + "). Update the platform first."}
}

// refuseBackupValueKind is a value of the wrong kind in a field without a
// sentence of its own.
func refuseBackupValueKind(field string) refusal {
	return refusal{Error: "backups_value_invalid", Values: map[string]any{"field": field}, Message: field + " has a value of the wrong kind."}
}

// How many backups can be kept.
const (
	backupsKeptLeast = 1
	backupsKeptMost  = 365
)

// claimName is a name a claim can have, of at most 253 characters.
var claimName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// backupsRefusal is the refusal, and its status, for what the operator
// package answered a backup route with.
func backupsRefusal(err error) (int, refusal) {
	var version *operator.SetVersionError
	if errors.As(err, &version) {
		if version.Newer {
			return http.StatusConflict, refuseRestoreNewer(version.Version, version.Platform)
		}
		f := refuseRestoreNotComparable
		f.Values = map[string]any{"version": version.Version, "platform": version.Platform}
		return http.StatusConflict, f
	}
	for _, c := range []struct {
		err    error
		status int
		f      refusal
	}{
		{operator.ErrNoResource, http.StatusConflict, refuseBackupsNotRunByOperator},
		{operator.ErrBackupsExternal, http.StatusConflict, refuseBackupsExternal},
		{operator.ErrBackupsOff, http.StatusConflict, refuseBackupsOff},
		{operator.ErrBackupsNoVolume, http.StatusConflict, refuseBackupsNoVolume},
		{operator.ErrBackupRunning, http.StatusConflict, refuseBackupRunning},
		{operator.ErrBackupWaiting, http.StatusConflict, refuseBackupWaiting},
		{operator.ErrRestoreRunning, http.StatusConflict, refuseRestoreRunning},
		{operator.ErrRestoreWaiting, http.StatusConflict, refuseRestoreWaiting},
		{operator.ErrRestoreSince, http.StatusConflict, refuseRestoreSince},
		{operator.ErrResourceBusy, http.StatusConflict, refuseBackupsBusy},
		{operator.ErrNotThePlatform, http.StatusBadRequest, refuseRestoreName},
		{operator.ErrNoSuchSet, http.StatusNotFound, refuseRestoreNoSet},
		{operator.ErrSetIncomplete, http.StatusConflict, refuseRestoreIncomplete},
	} {
		if errors.Is(err, c.err) {
			return c.status, c.f
		}
	}
	var unread *operator.UnreadError
	var ae *k8s.APIError
	switch {
	case errors.As(err, &unread):
		return unreadable(err)
	case errors.Is(err, operator.ErrBackupsUnknown):
		return http.StatusServiceUnavailable, refuseBackupsUnknown.with(err.Error())
	case k8s.IsNotFound(err):
		return http.StatusConflict, refuseBackupsNotRunByOperator
	case k8s.IsForbidden(err):
		return http.StatusServiceUnavailable, refuseBackupsMayNotChange.with(err.Error())
	case errors.As(err, &ae) && (ae.Code == http.StatusBadRequest || ae.Code == http.StatusUnprocessableEntity):
		return http.StatusUnprocessableEntity, refuseBackupsClusterRefused.with(err.Error())
	}
	return http.StatusBadGateway, refuseClusterFailed.with(err.Error())
}

// refuseBackups answers a write that was refused, and logs who asked for
// what. A write without an answer is not one refused: the cluster may have
// taken it.
func (a *API) refuseBackups(w http.ResponseWriter, r *http.Request, what string, err error) {
	status, f := backupsRefusal(err)
	outcome := "refused"
	var unread *operator.UnreadError
	if f.Error == refuseClusterFailed.Error && !errors.As(err, &unread) {
		outcome = "no answer, may have been written"
	}
	log.Printf("backups: %s (%s) asked for %s: %s, %s: %v", requester(r), caller(r), what, outcome, f.Error, err)
	refuse(w, status, f)
}

// getBackups handles GET /backups.
func (a *API) getBackups(w http.ResponseWriter, r *http.Request) {
	unavailable := func(reason string) {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": reason})
	}
	if a.op == nil {
		unavailable("no-operator")
		return
	}
	b, err := a.op.Backups(r.Context(), a.clock())
	switch {
	case errors.Is(err, operator.ErrNoResource):
		unavailable("no-operator")
	case errors.Is(err, operator.ErrBackupsExternal):
		unavailable("external-databases")
	case err != nil:
		log.Printf("backups: the platform's resource could not be read: %v", err)
		status, f := unreadable(err)
		refuse(w, status, f)
	default:
		writeJSON(w, http.StatusOK, struct {
			Available bool `json:"available"`
			*operator.Backups
		}{true, b})
	}
}

// backupSettingsBody is what PATCH /backups takes, each field as it came, so
// that a value of the wrong kind is refused with its field's sentence.
type backupSettingsBody struct {
	Enabled   json.RawMessage `json:"enabled"`
	Schedule  json.RawMessage `json:"schedule"`
	Retention json.RawMessage `json:"retention"`
	ClaimName json.RawMessage `json:"claimName"`
}

// spec is spec.backup as the merge patch writes it: the settings given, a
// setting left out kept, an empty schedule or claim the operator's own.
func (b backupSettingsBody) spec() (map[string]any, refusal) {
	spec := map[string]any{}
	if !leftOut(b.Enabled) {
		var on bool
		if json.Unmarshal(b.Enabled, &on) != nil {
			return nil, refuseBackupValueKind("enabled")
		}
		spec["enabled"] = on
	}
	if !leftOut(b.Schedule) {
		s, ok := textField(b.Schedule)
		s = strings.Join(strings.Fields(s), " ")
		switch {
		case !ok || s != "" && !validSchedule(s):
			return nil, refuseBackupSchedule
		case s == "":
			spec["schedule"] = nil
		default:
			spec["schedule"] = s
		}
	}
	if !leftOut(b.Retention) {
		n, ok := wholeNumber(b.Retention)
		if !ok || n < backupsKeptLeast || n > backupsKeptMost {
			return nil, refuseBackupRetention
		}
		spec["retention"] = n
	}
	if !leftOut(b.ClaimName) {
		s, ok := textField(b.ClaimName)
		s = strings.TrimSpace(s)
		switch {
		case !ok || s != "" && (len(s) > 253 || !claimName.MatchString(s)):
			return nil, refuseBackupClaim
		case s == "":
			spec["claimName"] = nil
		default:
			spec["claimName"] = s
		}
	}
	return spec, refusal{}
}

// patchBackups handles PATCH /backups: the settings given, written into
// spec.backup, and the four as they are then.
func (a *API) patchBackups(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMailBody)
	var body backupSettingsBody
	if !decode(w, r, &body) {
		return
	}
	spec, refused := body.spec()
	if refused.Error != "" {
		refuse(w, http.StatusBadRequest, refused)
		return
	}
	const what = "a change of the backup settings"
	if a.op == nil {
		a.refuseBackups(w, r, what, operator.ErrNoResource)
		return
	}
	settings, err := a.op.SetBackups(r.Context(), spec)
	if err != nil {
		a.refuseBackups(w, r, what, err)
		return
	}
	if len(spec) > 0 {
		log.Printf("backups: %s (%s) saved the backup settings", requester(r), caller(r))
	}
	writeJSON(w, http.StatusOK, settings)
}

// askBackups answers a request to the operator: 202 with its value, or the
// refusal; either way the log says who asked for what.
func (a *API) askBackups(w http.ResponseWriter, r *http.Request, what string, ask func() (string, error)) {
	if a.op == nil {
		a.refuseBackups(w, r, what, operator.ErrNoResource)
		return
	}
	request, err := ask()
	if err != nil {
		a.refuseBackups(w, r, what, err)
		return
	}
	log.Printf("backups: %s (%s) asked for %s: request %s", requester(r), caller(r), what, request)
	writeJSON(w, http.StatusAccepted, map[string]any{"request": request})
}

// backUpNow handles POST /backups.
func (a *API) backUpNow(w http.ResponseWriter, r *http.Request) {
	a.askBackups(w, r, "a backup", func() (string, error) { return a.op.RequestBackup(r.Context()) })
}

// lookAtBackups handles POST /backups/look.
func (a *API) lookAtBackups(w http.ResponseWriter, r *http.Request) {
	a.askBackups(w, r, "a reading of the backups' claim", func() (string, error) { return a.op.RequestReading(r.Context()) })
}

// restoreBackup handles POST /backups/{name}/restore {confirm, anyVersion,
// lastRestore}. lastRestore may be left out.
func (a *API) restoreBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMailBody)
	var body struct {
		Confirm     json.RawMessage `json:"confirm"`
		AnyVersion  json.RawMessage `json:"anyVersion"`
		LastRestore json.RawMessage `json:"lastRestore"`
	}
	if !decode(w, r, &body) {
		return
	}
	var anyVersion bool
	if !leftOut(body.AnyVersion) && json.Unmarshal(body.AnyVersion, &anyVersion) != nil {
		refuse(w, http.StatusBadRequest, refuseBackupValueKind("anyVersion"))
		return
	}
	var last *string
	if !leftOut(body.LastRestore) && json.Unmarshal(body.LastRestore, &last) != nil {
		refuse(w, http.StatusBadRequest, refuseBackupValueKind("lastRestore"))
		return
	}
	// A value of another kind is no name, and "" is no platform's.
	confirm, _ := textField(body.Confirm)
	name := chi.URLParam(r, "name")
	what := fmt.Sprintf("a restore of %.64q", name)
	if anyVersion {
		what += " whatever its version"
	}
	a.askBackups(w, r, what, func() (string, error) {
		return a.op.RequestRestore(r.Context(), name, confirm, anyVersion, last)
	})
}
