package operator

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
)

// Backups.
//
// The operator makes the backups of the bundled databases, measures the claim
// they are on, and restores one. It says where all of it stands in
// status.backup, status.storage and the conditions Backup and Restore, and is
// asked by annotations on the platform's resource, each answered once the
// status holds its value. portal-api reads the one and writes the other,
// spec.backup besides; it makes, reads and restores no backup itself.
//
// A restore replaces every database. RequestRestore therefore decides on one
// reading of the resource and writes on the condition that nothing changed it
// since, so that two admins never ask for one at once.

const (
	// AnnotationBackupRequest asks for a backup now; answered in
	// status.backup.request.
	AnnotationBackupRequest = "zaentrum.io/backup-request"
	// AnnotationStorageRequest has every claim measured, the backups' among
	// them; answered in status.storage.request.
	AnnotationStorageRequest = "zaentrum.io/storage-request"
	// AnnotationRestoreRequest asks for a restore: a set's name, "#" and a
	// value of the request's own; answered in status.backup.restore.request.
	AnnotationRestoreRequest = "zaentrum.io/restore-request"
	// AnnotationRestoreAnyVersion, holding a set's name, lets that set be
	// restored although its version cannot be compared with the platform's.
	// The operator never removes it.
	AnnotationRestoreAnyVersion = "zaentrum.io/restore-any-version"
)

// The operator's defaults for what spec.backup and spec.hostname leave out.
const (
	defaultBackupSchedule  = "@daily"
	defaultBackupRetention = 7
	defaultBackupClaim     = "backups"
	defaultHostname        = "zaentrum.localhost"
)

// What GET /backups says of a set's restore (restorable).
const (
	RestorableYes           = "yes"
	RestorableNewer         = "newer"
	RestorableNotComparable = "not-comparable"
	RestorableIncomplete    = "incomplete"
)

// Where the backups stand (state).
const (
	BackupsOK      = "ok"
	BackupsFailed  = "failed"
	BackupsOld     = "old"
	BackupsNoneYet = "none-yet"
	BackupsOff     = "off"
	BackupsRunning = "running"
)

// Why a request is refused. ErrNoResource is the platform without an
// operator.
var (
	ErrBackupsExternal = errors.New("the databases are external")
	ErrBackupsUnknown  = errors.New("the cluster does not know spec.backup")
	// ErrBackupsOff: spec.backup.enabled is false. ErrBackupsNoVolume: it
	// says nothing, and the databases are not on a volume of their own.
	ErrBackupsOff      = errors.New("backups are off")
	ErrBackupsNoVolume = errors.New("the databases are not on a volume of their own")
	// ErrBackupRunning: a backup runs. ErrBackupWaiting: one asked for has
	// no answer yet.
	ErrBackupRunning = errors.New("a backup runs")
	ErrBackupWaiting = errors.New("a backup asked for waits")
	// ErrRestoreRunning: the operator reports a restore that runs.
	// ErrRestoreWaiting: one asked for has no answer yet.
	ErrRestoreRunning = errors.New("a restore runs")
	ErrRestoreWaiting = errors.New("a restore asked for waits")
	// ErrRestoreSince: the status has another last restore than the one who
	// asks knows of.
	ErrRestoreSince = errors.New("another restore has ended")
	// ErrNotThePlatform: the name typed is not the platform's.
	ErrNotThePlatform = errors.New("the name typed is not the platform's")
	ErrNoSuchSet      = errors.New("the backups' claim holds no such set")
	ErrSetIncomplete  = errors.New("the set is incomplete")
	// ErrResourceBusy: the resource changed on every attempt.
	ErrResourceBusy = errors.New("the platform's resource changed on every attempt")
)

// SetVersionError is a set the version rule refuses.
type SetVersionError struct {
	// Newer: a newer release made the set, which is never restored; else its
	// version cannot be compared with the platform's.
	Newer             bool
	Version, Platform string
}

func (e *SetVersionError) Error() string {
	if e.Newer {
		return "a newer release made the set"
	}
	return "the set's version cannot be compared with the platform's"
}

// UnreadError is the platform's resource that could not be read, so nothing
// was asked or written.
type UnreadError struct{ Err error }

func (e *UnreadError) Error() string { return e.Err.Error() }
func (e *UnreadError) Unwrap() error { return e.Err }

// setName is the name of a set: when its backup began, in UTC. The operator
// takes no other.
var setName = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}Z$`)

// BackupSettings are the four settings of spec.backup the portal sets, with
// the operator's defaults for those left out. ClaimName is "" for the
// platform's own claim.
type BackupSettings struct {
	Enabled   bool   `json:"enabled"`
	Schedule  string `json:"schedule"`
	Retention int    `json:"retention"`
	ClaimName string `json:"claimName"`
}

// BackupClaim is the claim the backups are on, its figures null until it is
// measured.
type BackupClaim struct {
	Name      string `json:"name"`
	SizeBytes *int64 `json:"sizeBytes"`
	FreeBytes *int64 `json:"freeBytes"`
	// WithDatabases: it is known to be on one disk with the databases.
	WithDatabases bool       `json:"withDatabases"`
	MeasuredAt    *time.Time `json:"measuredAt"`
	// Request is the reading of the claim answered last.
	Request string `json:"request"`
}

// LastBackup is the newest good backup.
type LastBackup struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
	// Bytes is null where the set is not among those listed.
	Bytes *int64 `json:"bytes"`
}

// BackupFailure is the newest backup that failed; Reason is "" once a later
// one ended, as the operator keeps the reason of the last backup alone.
type BackupFailure struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

// BackupSet is one set on the claim.
type BackupSet struct {
	Name   string     `json:"name"`
	MadeAt *time.Time `json:"madeAt"`
	Bytes  int64      `json:"bytes"`
	// Version is "" where the set does not say what made it, and Own null.
	Version    string `json:"version"`
	Whole      bool   `json:"whole"`
	Own        *bool  `json:"own"`
	Restorable string `json:"restorable"`
}

// Restore is the last restore, as status.backup.restore has it. Reason is the
// reason of the condition Restore where the restore was refused.
type Restore struct {
	Request    string     `json:"request"`
	Result     string     `json:"result"`
	Job        string     `json:"job,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Message    string     `json:"message,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

// Backups are the platform's backups as GET /backups answers them.
type Backups struct {
	// Platform is the name the platform is reached at, which a restore takes
	// as typed.
	Platform string `json:"platform"`
	Version  string `json:"version"`
	Enabled  bool   `json:"enabled"`
	// NoVolume: no backup is made, and not because it was switched off: the
	// databases are not on a volume of their own.
	NoVolume  bool           `json:"noVolume"`
	Schedule  string         `json:"schedule"`
	Retention int            `json:"retention"`
	Claim     BackupClaim    `json:"claim"`
	State     string         `json:"state"`
	Last      *LastBackup    `json:"last"`
	Failure   *BackupFailure `json:"failure"`
	Backups   []BackupSet    `json:"backups"`
	Restore   *Restore       `json:"restore"`
	// RestoreAsked is the restore asked for that the operator has not taken up:
	// its value, which restore.request holds once it has; "" for none.
	RestoreAsked string `json:"restoreAsked"`
	// Request is the backup asked for that was answered last.
	Request string `json:"request"`
	// TimeZone is the zone the backups' job reads the schedule in, NextRun
	// when it is next due there and TimeZoneRefused why spec.backup.timeZone
	// is not used, as status.backup has them: "", null and "" where it says
	// none.
	TimeZone        string     `json:"timeZone"`
	NextRun         *time.Time `json:"nextRun"`
	TimeZoneRefused string     `json:"timeZoneRefused"`
	// RunningSchedule is the schedule the backups' job holds, as
	// status.backup.schedule names it: "" where the operator names none and
	// while backups are off. Schedule is the one the resource asks for, which
	// differs while the operator does not apply it.
	RunningSchedule string `json:"runningSchedule"`
	// ScheduleText is the schedule that runs as zae says it (scheduleText),
	// the one asked for where the operator names none. WaitingScheduleText is
	// the one asked for while another runs (waitingText), else "".
	ScheduleText        string `json:"scheduleText"`
	WaitingScheduleText string `json:"waitingScheduleText"`
}

// ownZone is a schedule that names its zone itself: TZ= or CRON_TZ=, the
// zone, then the times.
var ownZone = regexp.MustCompile(`^\s*(?:CRON_TZ|TZ)=(\S+)\s+(.+?)\s*$`)

// scheduleText is a schedule and the zone its times are read in: the
// schedule's own where it names one, else the one the operator reports, else
// the cluster's. An interval (@every) is read in none. zae's lines cannot work
// this out, so it is said here; the backups page has words of its own.
func scheduleText(schedule, zone string) string {
	if own := ownZone.FindStringSubmatch(schedule); own != nil {
		zone, schedule = own[1], own[2]
	}
	if strings.HasPrefix(schedule, "@every") {
		return schedule
	}
	if zone == "" {
		zone = "the cluster's time"
	}
	return schedule + ", " + zone
}

// waitingText is a schedule that waits: with the zone it names itself, else
// with none, as nothing says which it will be read in.
func waitingText(schedule string) string {
	if own := ownZone.FindStringSubmatch(schedule); own != nil {
		return scheduleText(schedule, "")
	}
	return schedule
}

// backupSpec is spec.backup, as much of it as the portal reads.
type backupSpec struct {
	Enabled   *bool  `json:"enabled"`
	Schedule  string `json:"schedule"`
	Retention int    `json:"retention"`
	ClaimName string `json:"claimName"`
}

// backupCR is the platform's resource as the backups read it.
type backupCR struct {
	Metadata struct {
		Name            string            `json:"name"`
		ResourceVersion string            `json:"resourceVersion"`
		Annotations     map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Hostname  string `json:"hostname"`
		Databases struct {
			Mode string `json:"mode"`
		} `json:"databases"`
		Backup backupSpec      `json:"backup"`
		Alerts json.RawMessage `json:"alerts"`
	} `json:"spec"`
	Status struct {
		Phase          string `json:"phase"`
		CurrentVersion string `json:"currentVersion"`
		Conditions     []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
		Backup struct {
			LastSuccess *time.Time `json:"lastSuccess"`
			LastDump    string     `json:"lastDump"`
			LastFailure *time.Time `json:"lastFailure"`
			Dumps       []string   `json:"dumps"`
			Running     string     `json:"running"`
			Request     string     `json:"request"`
			// The schedule the CronJob holds, its zone, when it is next
			// due and why the zone asked for is not used; an older
			// operator reports none of them.
			Schedule        string     `json:"schedule"`
			TimeZone        string     `json:"timeZone"`
			NextRun         *time.Time `json:"nextRun"`
			TimeZoneRefused string     `json:"timeZoneRefused"`
			Sets            []struct {
				Name        string `json:"name"`
				Bytes       int64  `json:"bytes"`
				Version     string `json:"version"`
				Whole       bool   `json:"whole"`
				Own         *bool  `json:"own"`
				VersionRule string `json:"versionRule"`
			} `json:"sets"`
			Restore *Restore `json:"restore"`
		} `json:"backup"`
		Storage struct {
			Request string `json:"request"`
			Volumes []struct {
				Name       string     `json:"name"`
				Claim      string     `json:"claim"`
				SizeBytes  *int64     `json:"sizeBytes"`
				FreeBytes  *int64     `json:"freeBytes"`
				Filesystem string     `json:"filesystem"`
				MeasuredAt *time.Time `json:"measuredAt"`
			} `json:"volumes"`
		} `json:"storage"`
	} `json:"status"`
}

// condition is the reason and the message of a condition that has the status
// given, "" and "" for none.
func (cr *backupCR) condition(kind, status string) (reason, message string) {
	for _, c := range cr.Status.Conditions {
		if c.Type == kind && c.Status == status {
			return c.Reason, c.Message
		}
	}
	return "", ""
}

func (cr *backupCR) platform() string {
	if cr.Spec.Hostname == "" {
		return defaultHostname
	}
	return cr.Spec.Hostname
}

// settings are spec.backup with the operator's defaults. Where the spec does
// not say whether backups are made, the operator does: it makes them wherever
// the databases are on a volume of their own, and else says Disabled.
func (cr *backupCR) settings() BackupSettings {
	b := cr.Spec.Backup
	out := BackupSettings{Schedule: b.Schedule, Retention: b.Retention, ClaimName: b.ClaimName}
	if b.Enabled != nil {
		out.Enabled = *b.Enabled
	} else {
		reason, _ := cr.condition("Backup", "False")
		out.Enabled = reason != "Disabled"
	}
	if out.Schedule == "" {
		out.Schedule = defaultBackupSchedule
	}
	if out.Retention == 0 {
		out.Retention = defaultBackupRetention
	}
	return out
}

func (cr *backupCR) claim() BackupClaim {
	out := BackupClaim{Name: cr.Spec.Backup.ClaimName, Request: cr.Status.Storage.Request}
	if out.Name == "" {
		out.Name = defaultBackupClaim
	}
	disk, databases := "", ""
	for _, v := range cr.Status.Storage.Volumes {
		switch {
		case v.Name == "backups" && v.Claim == out.Name:
			out.SizeBytes, out.FreeBytes, out.MeasuredAt = v.SizeBytes, v.FreeBytes, v.MeasuredAt
			disk = v.Filesystem
		case v.Name == "postgres-data":
			databases = v.Filesystem
		}
	}
	out.WithDatabases = disk != "" && disk == databases
	return out
}

// listed says whether the status lists the sets of the claim the resource
// names. After a change of the claim it lists the former one's until the new
// one is read, and the operator trusts none of them either.
func (cr *backupCR) listed() bool {
	name := cr.claim().Name
	for _, v := range cr.Status.Storage.Volumes {
		if v.Name == "backups" {
			return v.Claim == name
		}
	}
	return false
}

func (cr *backupCR) sets() []BackupSet {
	out := []BackupSet{}
	if !cr.listed() {
		return out
	}
	for _, s := range cr.Status.Backup.Sets {
		set := BackupSet{Name: s.Name, Bytes: s.Bytes, Version: s.Version, Whole: s.Whole, Own: s.Own}
		if at, err := time.Parse("2006-01-02T15-04-05Z", s.Name); err == nil {
			set.MadeAt = &at
		}
		switch {
		case !s.Whole:
			set.Restorable = RestorableIncomplete
		case s.VersionRule == "ok":
			set.Restorable = RestorableYes
		case s.VersionRule == "newer":
			set.Restorable = RestorableNewer
		default:
			// Also a set the operator has not ruled on.
			set.Restorable = RestorableNotComparable
		}
		out = append(out, set)
	}
	return out
}

// restore is the last restore, and why it was refused where it was.
func (cr *backupCR) restore() *Restore {
	if cr.Status.Backup.Restore == nil {
		return nil
	}
	out := *cr.Status.Backup.Restore
	out.Reason = ""
	if out.Result == "Refused" {
		out.Reason, _ = cr.condition("Restore", "False")
	}
	return &out
}

// restoring is the refusal of anything that a restore keeps from starting:
// one that runs, or one asked for that the operator has not answered.
func (cr *backupCR) restoring() error {
	r := cr.Status.Backup.Restore
	if cr.Status.Phase == "Restoring" || r != nil && (r.Result == "Stopping" || r.Result == "Running") {
		return ErrRestoreRunning
	}
	if cr.restoreAsked() != "" {
		return ErrRestoreWaiting
	}
	return nil
}

// lastRestore is the request the status's last restore answers, "" for none.
func (cr *backupCR) lastRestore() string {
	if r := cr.Status.Backup.Restore; r != nil {
		return r.Request
	}
	return ""
}

// restoreAsked is the value of a restore asked for that the status has not
// answered, "" for none.
func (cr *backupCR) restoreAsked() string {
	if !cr.waits(AnnotationRestoreRequest, cr.lastRestore()) {
		return ""
	}
	return strings.TrimSpace(cr.Metadata.Annotations[AnnotationRestoreRequest])
}

// noVolume says that the operator makes no backup because the databases are
// not on a volume of their own: the condition Backup says Disabled for that
// and for backups switched off alike, and only the latter has spec.backup say
// so. The alerts read it the same way (package alerts, backupsNow).
func (cr *backupCR) noVolume() bool {
	return cr.Spec.Backup.Enabled == nil && !cr.settings().Enabled
}

// waits says whether the annotation asks for something the status has not
// answered, as the operator reads it.
func (cr *backupCR) waits(annotation, answered string) bool {
	asked := strings.TrimSpace(cr.Metadata.Annotations[annotation])
	return asked != "" && asked != answered
}

func (cr *backupCR) backups(now time.Time) *Backups {
	set, b := cr.settings(), cr.Status.Backup
	out := &Backups{Platform: cr.platform(), Version: cr.Status.CurrentVersion,
		Enabled: set.Enabled, NoVolume: cr.noVolume(), Schedule: set.Schedule, Retention: set.Retention,
		Claim: cr.claim(), Backups: cr.sets(), Restore: cr.restore(), RestoreAsked: cr.restoreAsked(), Request: b.Request,
		TimeZone: b.TimeZone}
	// Backups that are off run no schedule and are next due never, whatever a
	// status not yet written again says.
	if set.Enabled {
		out.RunningSchedule, out.NextRun, out.TimeZoneRefused = b.Schedule, b.NextRun, b.TimeZoneRefused
	}
	runs := cmp.Or(out.RunningSchedule, set.Schedule)
	out.ScheduleText = scheduleText(runs, b.TimeZone)
	if runs != set.Schedule {
		out.WaitingScheduleText = waitingText(set.Schedule)
	}
	if b.LastSuccess != nil {
		out.Last = &LastBackup{Name: b.LastDump, At: *b.LastSuccess}
		for _, s := range out.Backups {
			if s.Name == b.LastDump {
				out.Last.Bytes = &s.Bytes
			}
		}
	}
	reason, message := cr.condition("Backup", "False")
	failed := reason == "Failed"
	if b.LastFailure != nil {
		out.Failure = &BackupFailure{At: *b.LastFailure}
		if failed {
			out.Failure.Reason = failureReason(message)
		}
	}
	var spec AlertSpec
	if !isNull(cr.Spec.Alerts) && json.Unmarshal(cr.Spec.Alerts, &spec) != nil {
		spec = AlertSpec{}
	}
	age := time.Duration(alerts.BackupAgeDays.Of(spec.BackupAgeDays)) * 24 * time.Hour
	switch {
	case b.Running != "":
		out.State = BackupsRunning
	case !set.Enabled:
		out.State = BackupsOff
	case failed:
		out.State = BackupsFailed
	case b.LastSuccess == nil:
		out.State = BackupsNoneYet
	case now.Sub(*b.LastSuccess) > age:
		out.State = BackupsOld
	default:
		out.State = BackupsOK
	}
	return out
}

// failureReason is the reason in the condition Backup's sentence of a backup
// that failed: "{job} failed: {reason}; the latest that succeeded wrote …".
// A sentence of another form is the reason whole.
func failureReason(message string) string {
	end := len(message)
	for _, next := range []string{"; the update to ", "; the latest that succeeded wrote ", "; no backup has succeeded yet"} {
		if i := strings.Index(message, next); i >= 0 && i < end {
			end = i
		}
	}
	reason := message[:end]
	if job, why, ok := strings.Cut(reason, " failed: "); ok && !strings.Contains(job, " ") {
		reason = why
	}
	return reason
}

// backupCR reads the platform's resource, the first Zaentrum in the
// namespace. ErrNoResource when there is none, ErrBackupsExternal where the
// databases are not the platform's; any other error is an UnreadError.
func (s *Service) backupCR(ctx context.Context) (*backupCR, error) {
	if !s.k8s.InCluster() {
		return nil, ErrNoResource
	}
	raw, err := s.k8s.GetResourceList(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural)
	switch {
	case k8s.IsNotFound(err):
		return nil, ErrNoResource
	case err != nil:
		return nil, &UnreadError{err}
	}
	var list struct {
		Items []backupCR `json:"items"`
	}
	// A status that cannot be read is an error, never one without a restore.
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, &UnreadError{fmt.Errorf("decode the Zaentrum resources: %w", err)}
	}
	if len(list.Items) == 0 {
		return nil, ErrNoResource
	}
	cr := &list.Items[0]
	if cr.Spec.Databases.Mode == "external" {
		return nil, ErrBackupsExternal
	}
	return cr, nil
}

// Backups reads the platform's backups.
func (s *Service) Backups(ctx context.Context, now time.Time) (*Backups, error) {
	cr, err := s.backupCR(ctx)
	if err != nil {
		return nil, err
	}
	return cr.backups(now), nil
}

// SetBackups writes the fields of spec.backup given, a nil one removed, and
// answers the settings as they are then. It validates strictly, as SetMail
// does: ErrBackupsUnknown where the schema has no spec.backup.
//
// claimName is refused while a restore waits or runs: the set was checked on
// the claim named then, and would be read from the new one without the version
// rule. It is therefore written, as annotate writes, only while the resource
// is still as it was read.
func (s *Service) SetBackups(ctx context.Context, spec map[string]any) (BackupSettings, error) {
	_, claim := spec["claimName"]
	for attempt := 1; attempt <= verifyAttempts; attempt++ {
		cr, err := s.backupCR(ctx)
		if err != nil {
			return BackupSettings{}, err
		}
		if len(spec) == 0 {
			return cr.settings(), nil
		}
		body := map[string]any{"spec": map[string]any{"backup": spec}}
		if claim {
			if err := cr.restoring(); err != nil {
				return BackupSettings{}, err
			}
			if cr.Metadata.ResourceVersion == "" {
				return BackupSettings{}, errors.New("the platform's resource has no resourceVersion to write on")
			}
			body["metadata"] = map[string]any{"resourceVersion": cr.Metadata.ResourceVersion}
		}
		if err := validName(cr.Metadata.Name); err != nil {
			return BackupSettings{}, err
		}
		patch, err := json.Marshal(body)
		if err != nil {
			return BackupSettings{}, err
		}
		raw, err := s.k8s.PatchResourceStrict(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural, cr.Metadata.Name, patch, false)
		if claim && k8s.IsConflict(err) {
			continue
		}
		return cr.written(raw, err)
	}
	return BackupSettings{}, ErrResourceBusy
}

// written are the settings as the apiserver's answer to a write of spec.backup
// has them.
func (cr *backupCR) written(raw json.RawMessage, err error) (BackupSettings, error) {
	if fields, words := k8s.UnknownFields(err); slices.ContainsFunc(fields, func(f string) bool {
		return f == "spec.backup" || strings.HasPrefix(f, "spec.backup.")
	}) {
		return BackupSettings{}, fmt.Errorf("%w: %s", ErrBackupsUnknown, words)
	}
	if err != nil {
		return BackupSettings{}, err
	}
	var written struct {
		Spec struct {
			Backup json.RawMessage `json:"backup"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &written); err != nil {
		return BackupSettings{}, fmt.Errorf("decode the resource as written: %w", err)
	}
	if b := bytes.TrimSpace(written.Spec.Backup); len(b) == 0 || b[0] != '{' {
		return BackupSettings{}, fmt.Errorf("%w: the apiserver answered the write without spec.backup", ErrBackupsUnknown)
	}
	cr.Spec.Backup = backupSpec{}
	if err := json.Unmarshal(written.Spec.Backup, &cr.Spec.Backup); err != nil {
		return BackupSettings{}, fmt.Errorf("decode spec.backup as written: %w", err)
	}
	return cr.settings(), nil
}

// RequestBackup asks for a backup now, and answers the request's value. It is
// refused while the platform makes no backups, while one runs or one asked
// for waits — a new value over that one would leave whoever asked first
// without an answer — and while a restore runs or waits.
func (s *Service) RequestBackup(ctx context.Context) (string, error) {
	return s.annotate(ctx, func(cr *backupCR) (string, map[string]any, error) {
		if err := cr.restoring(); err != nil {
			return "", nil, err
		}
		switch b := cr.Status.Backup; {
		case cr.noVolume():
			return "", nil, ErrBackupsNoVolume
		case !cr.settings().Enabled:
			return "", nil, ErrBackupsOff
		case b.Running != "":
			return "", nil, ErrBackupRunning
		case cr.waits(AnnotationBackupRequest, b.Request):
			return "", nil, ErrBackupWaiting
		}
		request := s.token()
		return request, map[string]any{AnnotationBackupRequest: request}, nil
	})
}

// RequestReading has the operator read what the claims hold, and answers the
// request's value. Each has a reading of its own, begun after it was asked
// for, so a request never joins one that waits.
func (s *Service) RequestReading(ctx context.Context) (string, error) {
	return s.annotate(ctx, func(*backupCR) (string, map[string]any, error) {
		request := s.token()
		return request, map[string]any{AnnotationStorageRequest: request}, nil
	})
}

// RequestRestore asks for the databases to be set back to the set named, and
// answers the request's value. confirm is the platform's name as it was
// typed, and has to be that name to the letter. anyVersion lets a set go on
// whose version cannot be compared with the platform's, never one of a newer
// release. last, where given, is the request of the last restore the one who
// asks knows of, "" for none: where another has ended since, nothing is set.
func (s *Service) RequestRestore(ctx context.Context, name, confirm string, anyVersion bool, last *string) (string, error) {
	return s.annotate(ctx, func(cr *backupCR) (string, map[string]any, error) {
		if confirm != cr.platform() {
			return "", nil, ErrNotThePlatform
		}
		if err := cr.restoring(); err != nil {
			return "", nil, err
		}
		if last != nil && *last != cr.lastRestore() {
			return "", nil, ErrRestoreSince
		}
		if err := cr.restorable(name, anyVersion); err != nil {
			return "", nil, err
		}
		request := name + "#" + s.token()
		// Without anyVersion the annotation goes: one left by an earlier
		// restore would let the set go on though nobody said so now.
		set := map[string]any{AnnotationRestoreRequest: request, AnnotationRestoreAnyVersion: nil}
		if anyVersion {
			set[AnnotationRestoreAnyVersion] = name
		}
		return request, set, nil
	})
}

// setsListedAtLeast is how many sets a list that was cut short holds at least.
// The operator's report of a claim has the newest 30, fewer where they do not
// fit its 4096 bytes, and ten fit even with the longest version it takes.
const setsListedAtLeast = 10

// restorable refuses a set the claim does not hold, one that is not whole and
// one the version rule refuses. Where the status may not list all sets, or the
// last backup counted the name among those kept, a set not listed goes to the
// operator, which reads the claim for it and checks it before anything stops.
func (cr *backupCR) restorable(name string, anyVersion bool) error {
	if !setName.MatchString(name) || !cr.listed() {
		return ErrNoSuchSet
	}
	for _, s := range cr.sets() {
		if s.Name != name {
			continue
		}
		switch {
		case s.Restorable == RestorableIncomplete:
			return ErrSetIncomplete
		case s.Restorable == RestorableNewer, s.Restorable == RestorableNotComparable && !anyVersion:
			return &SetVersionError{Newer: s.Restorable == RestorableNewer, Version: s.Version, Platform: cr.Status.CurrentVersion}
		}
		return nil
	}
	if len(cr.Status.Backup.Sets) >= setsListedAtLeast || slices.Contains(cr.Status.Backup.Dumps, name) {
		return nil
	}
	return ErrNoSuchSet
}

// annotate sets the annotations decide answers, nil removing one, on the
// condition that the resource is still as decide read it; where it is not, as
// the operator writes its status often, decide reads again.
func (s *Service) annotate(ctx context.Context, decide func(*backupCR) (string, map[string]any, error)) (string, error) {
	for attempt := 1; attempt <= verifyAttempts; attempt++ {
		cr, err := s.backupCR(ctx)
		if err != nil {
			return "", err
		}
		request, set, err := decide(cr)
		if err != nil {
			return "", err
		}
		if err := validName(cr.Metadata.Name); err != nil {
			return "", err
		}
		if cr.Metadata.ResourceVersion == "" {
			return "", errors.New("the platform's resource has no resourceVersion to write on")
		}
		patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
			"resourceVersion": cr.Metadata.ResourceVersion, "annotations": set}})
		if err != nil {
			return "", err
		}
		_, err = s.k8s.PatchResource(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural, cr.Metadata.Name, patch)
		if err == nil {
			return request, nil
		}
		if !k8s.IsConflict(err) {
			return "", err
		}
	}
	return "", ErrResourceBusy
}
