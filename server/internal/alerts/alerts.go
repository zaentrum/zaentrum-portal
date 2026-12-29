// Package alerts holds the rules of the platform's five alerts: when each
// starts and when it ends, read from the status of the platform's resource,
// and the words its title, its text and its end are written in
// (spec/portal/operations.md, Alerts).
//
// It writes nothing itself: Decide takes what the status says, the
// settings and the alerts that are active, and answers which start, which end
// and which are written again. portal-api keeps them (package store) and mails
// them (package api).
package alerts

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// The five kinds of alert.
const (
	PartNotReady    = "part-not-ready"
	VolumeFull      = "volume-full"
	CertificateEnds = "certificate-ends"
	NoGoodBackup    = "no-good-backup"
	UpdateFailed    = "update-failed"
)

// Kinds are the five, in the order the alerts page lists them.
var Kinds = []string{PartNotReady, VolumeFull, CertificateEnds, NoGoodBackup, UpdateFailed}

// The subjects of the alerts that have one subject each.
const (
	AboutCertificate = "certificate"
	AboutBackups     = "backups"
	AboutUpdate      = "update"
)

// Every is how often portal-api reads the status; Kept how long an alert is
// kept after it ended; Grace how old the platform's resource is before any
// alert is raised.
const (
	Every = 60 * time.Second
	Kept  = 90 * 24 * time.Hour
	Grace = time.Hour
)

// Link is the page of the portal that explains an alert of kind.
func Link(kind string) string {
	switch kind {
	case VolumeFull:
		return "/portal/storage"
	case CertificateEnds:
		return "/portal/alerts"
	case NoGoodBackup:
		return "/portal/backups"
	}
	return "/portal/operator"
}

// ─── the settings ────────────────────────────────────────────────────────────

// Range is a threshold's least and most value and its default.
type Range struct {
	Field              string
	Least, Most, Deflt int
}

// The four thresholds, as spec.alerts names them.
var (
	PartNotReadyMinutes = Range{"partNotReadyMinutes", 1, 1440, 10}
	VolumeFullPercent   = Range{"volumeFullPercent", 50, 99, 90}
	CertificateDays     = Range{"certificateDays", 1, 90, 14}
	BackupAgeDays       = Range{"backupAgeDays", 1, 30, 2}
)

// Thresholds are the four, in the order of the kinds they belong to.
var Thresholds = []Range{PartNotReadyMinutes, VolumeFullPercent, CertificateDays, BackupAgeDays}

// Of is the value a setting has: v where it lies in the range, else the
// default — the resource holds no defaults, and the cluster refuses a value
// outside its range.
func (r Range) Of(v *int) int {
	if v == nil || *v < r.Least || *v > r.Most {
		return r.Deflt
	}
	return *v
}

// Holds: v lies in the range.
func (r Range) Holds(v int) bool { return v >= r.Least && v <= r.Most }

// Settings are spec.alerts with the defaults applied.
type Settings struct {
	PartNotReadyMinutes int
	VolumeFullPercent   int
	CertificateDays     int
	BackupAgeDays       int
	// Mail is spec.alerts.mail: whether alerts are mailed.
	Mail bool
}

// Defaults are the settings of a resource that names none.
func Defaults() Settings {
	return Settings{PartNotReadyMinutes.Deflt, VolumeFullPercent.Deflt, CertificateDays.Deflt, BackupAgeDays.Deflt, true}
}

// ─── what the status says ────────────────────────────────────────────────────

// Knowledge is whether the operator writes a fact.
type Knowledge int

const (
	// Known: the operator writes it.
	Known Knowledge = iota
	// Older: the operator is older than the fact.
	Older
	// Unlearned: whether it writes it could not be learned.
	Unlearned
)

// Facts are what the status of the platform's resource says, as the five
// alerts read it. A section of the status that cannot be read is named in
// Unread, by the kind of alert that needs it: that alert neither starts nor
// ends while it cannot be read.
type Facts struct {
	// Created is when the platform's resource was made.
	Created time.Time
	// Phase and Version are status.phase and status.currentVersion.
	Phase   string
	Version string
	// Since is whether the operator says since when a part is not ready and
	// when the platform's certificate ends (R.C6), as the cluster's schema
	// says; ControllerVersion and ControllerImage are the version and the
	// image the operator's own controller reports, "" where it reports none.
	Since             Knowledge
	ControllerVersion string
	ControllerImage   string
	// Parts are status.components.
	Parts []Part
	// Ready is the condition Ready, nil without one.
	Ready *Condition
	// Check is the self-check status.verification records, nil without one.
	Check *Check
	// TLS: the platform has a certificate of its own (spec.tls).
	TLS bool
	// NotAfter is status.certificate.notAfter, nil without it.
	NotAfter *time.Time
	// Measured: the operator measures the volumes (status.storage is there).
	Measured bool
	// Volumes are status.storage.volumes.
	Volumes []Volume
	// External: the databases run outside the platform.
	External bool
	// BackupsOff: spec.backup.enabled is false.
	BackupsOff bool
	// Backup is the condition Backup, nil without one.
	Backup *Condition
	// LastSuccess and LastFailure are status.backup's.
	LastSuccess *time.Time
	LastFailure *time.Time
	// Unread are the kinds whose section of the status cannot be read.
	Unread map[string]bool
}

// Restoring: the operator restores the databases.
func (f Facts) Restoring() bool { return f.Phase == "Restoring" }

// SinceFrom is the first release of the operator that writes notReadySince.
const SinceFrom = "0.6.0"

// WritesSince: the operator that runs, not its schema alone, writes
// notReadySince — its controller reports SinceFrom or a later version, or a
// part of the status carries it — so that a part not ready without one is
// one meant to run at 0.
func (f Facts) WritesSince() bool {
	for _, p := range f.Parts {
		if p.NotReadySince != nil {
			return true
		}
	}
	return atLeast(f.ControllerVersion, SinceFrom)
}

// Operator is which operator runs: the digest of its controller's image
// where the image names one, else the image; "" where it reports none.
func (f Facts) Operator() string {
	image := strings.TrimSpace(f.ControllerImage)
	if i := strings.LastIndex(image, "@"); i >= 0 {
		return image[i+1:]
	}
	return image
}

// atLeast: version, a release's tag such as v0.6.1 or 0.6.1-rc.1, is from
// least on; false for a version that is no release's, such as latest or a
// digest.
func atLeast(version, least string) bool {
	parse := func(s string) ([3]int, bool) {
		var out [3]int
		s = strings.TrimPrefix(strings.TrimSpace(s), "v")
		s, _, _ = strings.Cut(s, "+")
		s, _, _ = strings.Cut(s, "-")
		parts := strings.Split(s, ".")
		if len(parts) != 3 {
			return out, false
		}
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				return out, false
			}
			out[i] = n
		}
		return out, true
	}
	v, ok := parse(version)
	l, _ := parse(least)
	if !ok {
		return false
	}
	for i := range v {
		if v[i] != l[i] {
			return v[i] > l[i]
		}
	}
	return true
}

// Part is one of status.components.
type Part struct {
	Name          string
	Ready         bool
	NotReadySince *time.Time
	Stalled       bool
}

// Condition is a condition of the status.
type Condition struct {
	Status string
	Reason string
	Since  *time.Time
}

// Check is the self-check status.verification records.
type Check struct {
	// Result is Passed, Failed, Running, Skipped or Error; Trigger update or
	// request; Version the version it checked; Started when it started, as
	// the status writes it, which tells one run from another.
	Result, Trigger, Version, Started string
	// Failed and Total count its checks; FailedChecks names those that
	// failed.
	Failed, Total int
	FailedChecks  []string
}

// Volume is one of status.storage.volumes.
type Volume struct {
	Name       string
	Size, Free *int64
	Filesystem string
	MeasuredAt *time.Time
}

// measured: the volume has a size and what is free.
func (v Volume) measured() bool { return v.Size != nil && v.Free != nil && *v.Size > 0 }

// ─── the alerts ──────────────────────────────────────────────────────────────

// Alert is an active alert as portal-api keeps it.
type Alert struct {
	ID          string
	Kind, About string
	Title, Text string
	Values      map[string]any
	Memo        Memo
	StartedAt   time.Time
}

// Memo is what an alert keeps from one check to the next.
type Memo struct {
	// Minutes is the setting a part's alert started with, and Operator the
	// operator that ran then (Facts.Operator) — one that wrote notReadySince,
	// which the start needs.
	Minutes  int    `json:"minutes,omitempty"`
	Operator string `json:"operator,omitempty"`
	// Volumes are the volumes of a disk's alert at the last check, Size its
	// volume's size then.
	Volumes []string `json:"volumes,omitempty"`
	Size    int64    `json:"size,omitempty"`
	// LastSuccess is the newest good backup at the last check.
	LastSuccess *time.Time `json:"lastSuccess,omitempty"`
	// Stalled: a rollout that gave up holds the update's alert; Rollout: it
	// is a rollout of the version last checked, not an update; Version the
	// version it is of.
	Stalled bool   `json:"stalled,omitempty"`
	Rollout bool   `json:"rollout,omitempty"`
	Version string `json:"version,omitempty"`
	// Check is the failed self-check the update's alert holds for, until a
	// later one passes.
	Check *Check `json:"check,omitempty"`
	// What an automation's alert was raised for (automations.go): its cause,
	// the run it is for with when that began, when it failed, how many failed,
	// and the automation's title, for an end once the automation is gone.
	Cause string     `json:"cause,omitempty"`
	Run   string     `json:"run,omitempty"`
	Began *time.Time `json:"began,omitempty"`
	Since *time.Time `json:"since,omitempty"`
	Count int        `json:"count,omitempty"`
	Title string     `json:"title,omitempty"`
}

// Start is an alert to start.
type Start struct {
	Kind, About string
	Title, Text string
	Values      map[string]any
	Memo        Memo
}

// End is an alert to end, with the sentence of its end. NoMail: no end
// mail goes for it.
type End struct {
	ID, Kind, About string
	Text            string
	Values          map[string]any
	NoMail          bool
}

// Rewrite is an active alert written again: its title, its text and its
// figures as the status says them now.
type Rewrite struct {
	ID, Kind, About string
	Title, Text     string
	Values          map[string]any
	Memo            Memo
}

// Changes are what one check does.
type Changes struct {
	Starts   []Start
	Ends     []End
	Rewrites []Rewrite
}

func (c *Changes) start(kind, about string, w words, m Memo) {
	c.Starts = append(c.Starts, Start{Kind: kind, About: about, Title: w.title, Text: w.text, Values: w.values, Memo: m})
}

func (c *Changes) end(a Alert, text string, values map[string]any) {
	c.Ends = append(c.Ends, End{ID: a.ID, Kind: a.Kind, About: a.About, Text: text, Values: values})
}

func (c *Changes) rewrite(a Alert, w words, m Memo) {
	c.Rewrites = append(c.Rewrites, Rewrite{ID: a.ID, Kind: a.Kind, About: a.About, Title: w.title, Text: w.text, Values: w.values, Memo: m})
}

// Decide decides one check: which alerts start, which of those active end, and
// which are written again, from what the status says at now. One alert of a
// kind is active for one subject.
func Decide(now time.Time, f Facts, s Settings, active []Alert) Changes {
	var c Changes
	byKind := map[string][]Alert{}
	for _, a := range active {
		byKind[a.Kind] = append(byKind[a.Kind], a)
	}
	for _, kind := range Kinds {
		if f.Unread[kind] {
			continue
		}
		switch kind {
		case PartNotReady:
			checkParts(&c, now, f, s, byKind[kind])
		case VolumeFull:
			checkVolumes(&c, now, f, s, byKind[kind])
		case CertificateEnds:
			checkCertificate(&c, now, f, s, byKind[kind])
		case NoGoodBackup:
			checkBackups(&c, now, f, s, byKind[kind])
		case UpdateFailed:
			checkUpdate(&c, f, byKind[kind])
		}
	}
	return c
}

// ─── a part is not ready ─────────────────────────────────────────────────────

func checkParts(c *Changes, now time.Time, f Facts, s Settings, active []Alert) {
	// While the platform restores, no alert about a part starts or ends.
	if f.Restoring() {
		return
	}
	parts := map[string]Part{}
	for _, p := range f.Parts {
		parts[p.Name] = p
	}
	// A part that is ready, or no part any more, ends its alert under any
	// operator: that needs its name and whether it is ready alone. A part
	// not ready without notReadySince was stopped only where the operator
	// that runs writes notReadySince.
	open := map[string]bool{}
	for _, a := range active {
		p, ok := parts[a.About]
		values := map[string]any{"part": a.About}
		switch {
		case !ok:
			c.end(a, partEnd(a.About, partGone), values)
		case p.Ready:
			c.end(a, partEnd(a.About, partReady), values)
		case f.Since == Older:
			c.end(a, partEnd(a.About, partOlder), values)
		case p.NotReadySince == nil && f.Since == Known && (f.WritesSince() || a.Memo.Operator != "" && a.Memo.Operator == f.Operator()):
			c.end(a, partEnd(a.About, partStopped), values)
		default:
			open[a.About] = true
		}
	}
	// Under an operator that does not say since when, none starts.
	if f.Since != Known {
		return
	}
	for _, p := range f.Parts {
		if open[p.Name] || p.Ready || p.NotReadySince == nil || p.Stalled {
			continue
		}
		if now.Sub(*p.NotReadySince) > time.Duration(s.PartNotReadyMinutes)*time.Minute {
			c.start(PartNotReady, p.Name, partWords(p.Name, s.PartNotReadyMinutes), Memo{Minutes: s.PartNotReadyMinutes, Operator: f.Operator()})
		}
	}
}

// ─── a volume is almost full ─────────────────────────────────────────────────

// volumeOrder is the order of the volumes: library, databases, backups,
// event broker. A disk's alert is about its first.
var volumeOrder = []string{"media", "postgres-data", "backups", "kafka"}

func orderOf(name string) int {
	if i := slices.Index(volumeOrder, name); i >= 0 {
		return i
	}
	return len(volumeOrder)
}

// full: used over size is at or above percent, compared before it is
// rounded.
func full(v Volume, percent int) bool {
	used := *v.Size - *v.Free
	return used*100 >= int64(percent)**v.Size
}

func checkVolumes(c *Changes, now time.Time, f Facts, s Settings, active []Alert) {
	var measured []Volume
	if f.Measured {
		for _, v := range f.Volumes {
			if v.measured() {
				measured = append(measured, v)
			}
		}
	}
	slices.SortStableFunc(measured, func(a, b Volume) int { return orderOf(a.Name) - orderOf(b.Name) })
	byName := map[string]Volume{}
	for _, v := range measured {
		byName[v.Name] = v
	}
	slices.SortStableFunc(active, func(a, b Alert) int { return orderOf(a.About) - orderOf(b.About) })

	// Each alert keeps its own volume first; one no longer measured ends.
	claimed := map[string]bool{}
	var measuredAlerts []Alert
	for _, a := range active {
		if _, ok := byName[a.About]; !ok {
			names := a.Memo.Volumes
			if len(names) == 0 {
				names = []string{a.About}
			}
			c.end(a, volumeGone(names), map[string]any{"volumes": names})
			continue
		}
		claimed[a.About] = true
		measuredAlerts = append(measuredAlerts, a)
	}
	// One disk is one alert: an alert whose volume now reports the
	// filesystem id of an earlier one's joins that one's disk, and ends.
	var live []Alert
	merged := map[string][]Alert{}
	for _, b := range measuredAlerts {
		vb := byName[b.About]
		into := -1
		for i, a := range live {
			if va := byName[a.About]; vb.Filesystem != "" && va.Filesystem == vb.Filesystem {
				into = i
				break
			}
		}
		if into < 0 {
			live = append(live, b)
			continue
		}
		delete(claimed, b.About)
		merged[live[into].ID] = append(merged[live[into].ID], b)
	}
	// Then the volumes of its disk: those with its filesystem id, and those
	// of its disk at the last check that report another id and the same size.
	for _, a := range live {
		v := byName[a.About]
		disk := []Volume{v}
		for _, w := range measured {
			if claimed[w.Name] {
				continue
			}
			sameID := v.Filesystem != "" && w.Filesystem == v.Filesystem
			stays := slices.Contains(a.Memo.Volumes, w.Name) && *w.Size == *v.Size
			if sameID || stays {
				claimed[w.Name] = true
				disk = append(disk, w)
			}
		}
		slices.SortStableFunc(disk, func(x, y Volume) int { return orderOf(x.Name) - orderOf(y.Name) })
		memo := Memo{Volumes: names(disk), Size: *v.Size}
		for _, b := range merged[a.ID] {
			// Its own volumes, now of this disk, and the disk's others; no
			// end mail goes for it.
			own := slices.DeleteFunc(slices.Clone(memo.Volumes), func(n string) bool {
				return n == a.About || n != b.About && !slices.Contains(b.Memo.Volumes, n)
			})
			other := slices.DeleteFunc(slices.Clone(memo.Volumes), func(n string) bool { return slices.Contains(own, n) })
			c.Ends = append(c.Ends, End{ID: b.ID, Kind: b.Kind, About: b.About, Text: volumeMerged(own, other),
				Values: map[string]any{"volumes": own, "with": other}, NoMail: true})
		}
		if !full(v, s.VolumeFullPercent) {
			c.end(a, volumeBelow(memo.Volumes, v), map[string]any{"volumes": memo.Volumes, "percent": percentOf(v)})
			continue
		}
		c.rewrite(a, volumeWords(now, memo.Volumes, v), memo)
	}
	// The other volumes, one disk for each filesystem id; a volume without
	// one joins none.
	var disks [][]Volume
	for _, v := range measured {
		if claimed[v.Name] {
			continue
		}
		joined := false
		for i, d := range disks {
			if v.Filesystem != "" && d[0].Filesystem == v.Filesystem {
				disks[i] = append(disks[i], v)
				joined = true
				break
			}
		}
		if !joined {
			disks = append(disks, []Volume{v})
		}
	}
	for _, d := range disks {
		if full(d[0], s.VolumeFullPercent) {
			c.start(VolumeFull, d[0].Name, volumeWords(now, names(d), d[0]), Memo{Volumes: names(d), Size: *d[0].Size})
		}
	}
}

func names(vs []Volume) []string {
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		out = append(out, v.Name)
	}
	return out
}

// percentOf is how full a volume is, in per cent, rounded down.
func percentOf(v Volume) int64 {
	return (*v.Size - *v.Free) * 100 / *v.Size
}

// ─── the certificate ends soon ───────────────────────────────────────────────

func checkCertificate(c *Changes, now time.Time, f Facts, s Settings, active []Alert) {
	var a *Alert
	if len(active) > 0 {
		a = &active[0]
	}
	switch {
	case f.Since == Older:
		if a != nil {
			c.end(*a, certificateOldOperator, nil)
		}
		return
	case !f.TLS:
		if a != nil {
			c.end(*a, certificateNone, nil)
		}
		return
	case f.NotAfter == nil:
		// Under an operator that says when it ends, the certificate cannot
		// be read; where that could not be learned, nothing changes.
		if a != nil && f.Since == Known {
			c.end(*a, certificateUnreadable, nil)
		}
		return
	}
	within := !f.NotAfter.After(now.Add(time.Duration(s.CertificateDays) * 24 * time.Hour))
	switch {
	case a != nil && !within:
		c.end(*a, "The certificate now ends on "+When(*f.NotAfter)+".", map[string]any{"notAfter": *f.NotAfter})
	case a != nil:
		c.rewrite(*a, certificateWords(now, *f.NotAfter), Memo{})
	case within:
		c.start(CertificateEnds, AboutCertificate, certificateWords(now, *f.NotAfter), Memo{})
	}
}

// ─── no good backup ──────────────────────────────────────────────────────────

func checkBackups(c *Changes, now time.Time, f Facts, s Settings, active []Alert) {
	var a *Alert
	if len(active) > 0 {
		a = &active[0]
	}
	off := f.BackupsOff || f.Backup != nil && f.Backup.Reason == "Disabled"
	switch {
	case f.External:
		if a != nil {
			c.end(*a, backupsExternal, nil)
		}
		return
	case off:
		if a != nil {
			c.end(*a, backupsOff, nil)
		}
		return
	}
	age := time.Duration(s.BackupAgeDays) * 24 * time.Hour
	failed := f.Backup != nil && f.Backup.Status == "False" && f.Backup.Reason == "Failed"
	old := f.LastSuccess != nil && now.Sub(*f.LastSuccess) > age
	never := f.LastSuccess == nil && now.Sub(f.Created) > age
	memo := Memo{LastSuccess: f.LastSuccess}
	switch {
	case a != nil && !failed && !old && !never:
		if made := f.LastSuccess; made != nil && (a.Memo.LastSuccess == nil || made.After(*a.Memo.LastSuccess)) {
			c.end(*a, "A backup was made on "+When(*made)+".", map[string]any{"madeAt": *made})
			return
		}
		c.end(*a, backupsWithin, nil)
	case a != nil:
		c.rewrite(*a, backupWords(now, f, failed), memo)
	case failed || old || never:
		c.start(NoGoodBackup, AboutBackups, backupWords(now, f, failed), memo)
	}
}

// ─── an update failed ────────────────────────────────────────────────────────

func checkUpdate(c *Changes, f Facts, active []Alert) {
	// While the platform restores, no alert about the update starts or ends.
	if f.Restoring() {
		return
	}
	stalled := f.Ready != nil && f.Ready.Status == "False" && f.Ready.Reason == "RolloutStalled"
	failedCheck := f.Check != nil && f.Check.Trigger == "update" && (f.Check.Result == "Failed" || f.Check.Result == "Error")
	// A rollout of the version the self-check last checked is no update: a
	// restart's.
	rollout := f.Check != nil && f.Check.Version != "" && f.Check.Version == f.Version
	if len(active) == 0 {
		switch {
		case stalled:
			c.start(UpdateFailed, AboutUpdate, stalledWords(f, rollout), Memo{Stalled: true, Rollout: rollout, Version: f.Version})
		case failedCheck:
			ch := *f.Check
			c.start(UpdateFailed, AboutUpdate, checkWords(ch), Memo{Check: &ch})
		}
		return
	}
	a := active[0]
	memo := a.Memo
	passed := false
	switch {
	case failedCheck:
		ch := *f.Check
		memo.Check = &ch
	case memo.Check != nil && f.Check != nil && f.Check.Result == "Passed" && f.Check.Started != memo.Check.Started:
		// After a failed check, only a later check that passed ends it,
		// whatever started it.
		memo.Check, passed = nil, true
	}
	if !stalled && memo.Check == nil {
		switch {
		case passed:
			c.end(a, updatePassed, nil)
		case a.Memo.Rollout:
			c.end(a, fit(MaxText, "The rollout of ", a.Memo.Version, " has finished."), map[string]any{"version": a.Memo.Version})
		default:
			c.end(a, fit(MaxText, "The update to ", a.Memo.Version, " has finished."), map[string]any{"version": a.Memo.Version})
		}
		return
	}
	if stalled {
		memo.Stalled, memo.Rollout, memo.Version = true, rollout, f.Version
		c.rewrite(a, stalledWords(f, rollout), memo)
		return
	}
	memo.Stalled = false
	c.rewrite(a, checkWords(*memo.Check), memo)
}
