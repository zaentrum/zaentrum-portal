package alerts

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// R.C8: the rules of When an alert starts and ends (spec/portal/operations.md,
// Alerts), each at its threshold and its edges, and the words of The alerts.

var now = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) *time.Time  { t := now.Add(-d); return &t }
func from(d time.Duration) *time.Time { t := now.Add(d); return &t }
func bytes(n int64) *int64            { return &n }

// facts are a platform installed a month ago, whose operator says all it
// can, with every part ready, a backup an hour old and nothing measured.
func facts() Facts {
	return Facts{
		Created: now.Add(-30 * 24 * time.Hour), Phase: "Ready", Version: "1.4.0", Since: Known, ControllerVersion: "v0.6.4",
		Parts:       []Part{{Name: "chino-api", Ready: true}, {Name: "katalog-manager", Ready: true}},
		Ready:       &Condition{Status: "True", Reason: "AllComponentsReady"},
		Check:       &Check{Result: "Passed", Trigger: "update", Version: "1.4.0", Started: "2026-11-19T10:00:00Z", Total: 12},
		Backup:      &Condition{Status: "True", Reason: "Succeeded"},
		LastSuccess: ago(time.Hour),
		Measured:    true,
	}
}

// active is an alert as the table holds it, from what a start wrote.
func active(id string, s Start) Alert {
	return Alert{ID: id, Kind: s.Kind, About: s.About, Title: s.Title, Text: s.Text, Values: s.Values, Memo: s.Memo, StartedAt: now}
}

// only is the one start of kind, failing the test where there is not one.
func only(t *testing.T, c Changes, kind string) Start {
	t.Helper()
	var out []Start
	for _, s := range c.Starts {
		if s.Kind == kind {
			out = append(out, s)
		}
	}
	if len(out) != 1 {
		t.Fatalf("starts of %s = %+v, want one", kind, out)
	}
	return out[0]
}

func none(t *testing.T, c Changes, what string) {
	t.Helper()
	if len(c.Starts)+len(c.Ends) > 0 {
		t.Fatalf("%s: %d starts %+v and %d ends %+v, want none", what, len(c.Starts), c.Starts, len(c.Ends), c.Ends)
	}
}

func ended(t *testing.T, c Changes, id, text string) {
	t.Helper()
	for _, e := range c.Ends {
		if e.ID == id {
			if e.Text != text {
				t.Errorf("%s ended with %q, want %q", id, e.Text, text)
			}
			return
		}
	}
	t.Fatalf("%s did not end: %+v", id, c)
}

func TestRC8APartStartsOnceItHasNotBeenReadyForLongerThanItsSetting(t *testing.T) {
	s := Defaults()
	f := facts()
	// Exactly the setting is not older than it.
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(10 * time.Minute)}
	none(t, Decide(now, f, s, nil), "not ready for exactly 10 minutes")

	f.Parts[0].NotReadySince = ago(10*time.Minute + time.Second)
	st := only(t, Decide(now, f, s, nil), PartNotReady)
	if st.About != "chino-api" || st.Title != "A part is not ready: chino-api" ||
		st.Text != "chino-api has not been ready for more than 10 minutes. Open operator to see why." || st.Memo.Minutes != 10 {
		t.Errorf("start = %+v", st)
	}

	// {minutes} is the setting as it was when the alert started, and a count
	// of one is singular.
	s.PartNotReadyMinutes = 1
	f.Parts[0].NotReadySince = ago(61 * time.Second)
	if st := only(t, Decide(now, f, s, nil), PartNotReady); !strings.Contains(st.Text, "for more than 1 minute.") {
		t.Errorf("text = %q", st.Text)
	}
	a := active("a1", st)
	s.PartNotReadyMinutes = 60
	c := Decide(now, f, s, []Alert{a})
	none(t, c, "a part still not ready after the setting was raised")

	// Not counted: a part meant to run at 0 (no notReadySince), a part whose
	// own rollout has given up, and every part while the platform restores.
	s = Defaults()
	f.Parts[0] = Part{Name: "chino-api"}
	none(t, Decide(now, f, s, nil), "a part meant to run at 0")
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(time.Hour), Stalled: true}
	for _, st := range Decide(now, f, s, nil).Starts {
		if st.Kind == PartNotReady {
			t.Errorf("a stalled part started %+v", st)
		}
	}
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(time.Hour)}
	f.Phase = "Restoring"
	none(t, Decide(now, f, s, nil), "restoring")
}

func TestRC8APartsAlertEndsWhenItIsReadyStoppedOrGone(t *testing.T) {
	s := Defaults()
	f := facts()
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(time.Hour)}
	a := active("a1", only(t, Decide(now, f, s, nil), PartNotReady))

	f.Parts[0] = Part{Name: "chino-api", Ready: true}
	ended(t, Decide(now, f, s, []Alert{a}), "a1", "chino-api is ready again.")
	f.Parts[0] = Part{Name: "chino-api"}
	ended(t, Decide(now, f, s, []Alert{a}), "a1", "chino-api was stopped, so it is not watched now.")
	// Stopped only where the operator that runs writes notReadySince: its
	// controller reports a release that does, or a part carries it — not
	// the cluster's schema alone.
	g := f
	g.ControllerVersion = "latest"
	none(t, Decide(now, g, s, []Alert{a}), "a part not ready, no proof the operator writes notReadySince")
	g.Parts = []Part{{Name: "chino-api"}, {Name: "katalog-manager", NotReadySince: ago(time.Minute)}}
	ended(t, Decide(now, g, s, []Alert{a}), "a1", "chino-api was stopped, so it is not watched now.")
	f.Parts = f.Parts[1:]
	ended(t, Decide(now, f, s, []Alert{a}), "a1", "chino-api is no longer a part of the platform.")

	// Ready and gone need no more than the name and ready: they end it under
	// any operator. Under one found older than the check it ends; where that
	// could not be learned it stays.
	for _, k := range []Knowledge{Older, Unlearned} {
		g := facts()
		g.Since = k
		ended(t, Decide(now, g, s, []Alert{a}), "a1", "chino-api is ready again.")
		g.Parts = g.Parts[1:]
		ended(t, Decide(now, g, s, []Alert{a}), "a1", "chino-api is no longer a part of the platform.")
	}
	g = facts()
	g.Since, g.Parts[0] = Older, Part{Name: "chino-api", NotReadySince: ago(time.Hour)}
	ended(t, Decide(now, g, s, []Alert{a}), "a1", "chino-api is not watched now: the platform's operator is older than this check.")
	g.Since = Unlearned
	none(t, Decide(now, g, s, []Alert{a}), "not learned")

	// While the platform restores, no alert about a part ends either.
	f.Phase = "Restoring"
	none(t, Decide(now, f, s, []Alert{a}), "restoring")
}

// An operator that runs from latest says no release, and nothing else may be
// not ready: a part's alert remembers the operator it started under, which
// wrote notReadySince, and while that one runs a part without it was stopped.
func TestRC8AStoppedPartEndsUnderTheOperatorItsAlertStartedUnder(t *testing.T) {
	s := Defaults()
	f := facts()
	f.ControllerVersion, f.ControllerImage = "latest", "registry.example.org/zaentrum-operator:latest"
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(time.Hour)}
	st := only(t, Decide(now, f, s, nil), PartNotReady)
	if st.Memo.Operator != "registry.example.org/zaentrum-operator:latest" {
		t.Fatalf("memo = %+v", st.Memo)
	}
	a := active("a1", st)
	f.Parts[0] = Part{Name: "chino-api"}
	if f.WritesSince() {
		t.Fatal("nothing else carries notReadySince here")
	}
	ended(t, Decide(now, f, s, []Alert{a}), "a1", "chino-api was stopped, so it is not watched now.")

	// Another operator since, which says no release either: not proof.
	g := f
	g.ControllerImage = "registry.example.org/zaentrum-operator@sha256:0123456789abcdef"
	none(t, Decide(now, g, s, []Alert{a}), "another operator")
	// A digest is the operator's identity where the image names one.
	if g.Operator() != "sha256:0123456789abcdef" {
		t.Errorf("operator = %q", g.Operator())
	}
}

func TestRC8WhetherTheOperatorThatRunsWritesSinceWhen(t *testing.T) {
	for v, want := range map[string]bool{"v0.6.0": true, "0.6.0-rc.1": true, "v0.6.4": true, "v1.0.0": true, "v0.5.9": false,
		"latest": false, "3f2a9c1b7d4e": false, "": false, "v0.6": false} {
		if got := (Facts{ControllerVersion: v}).WritesSince(); got != want {
			t.Errorf("WritesSince(%q) = %v", v, got)
		}
	}
}

func TestRC8AVolumeStartsAtItsPercentComparedBeforeItIsRounded(t *testing.T) {
	s := Defaults()
	f := facts()
	vol := func(name string, size, free int64, fs string) Volume {
		return Volume{Name: name, Size: bytes(size), Free: bytes(free), Filesystem: fs, MeasuredAt: ago(time.Minute)}
	}
	// 89.99 % is below 90; 90 % is at it.
	f.Volumes = []Volume{vol("media", 1_000_000_000_000, 100_100_000_000, "n1:a")}
	none(t, Decide(now, f, s, nil), "89.99 % full")
	f.Volumes[0].Free = bytes(100_000_000_000)
	st := only(t, Decide(now, f, s, nil), VolumeFull)
	if st.About != "media" || st.Title != "A volume is almost full: library" ||
		st.Text != "The library volume is 90 % full: 100 GB of 1 TB are free. Open storage to see what takes the room." {
		t.Errorf("start = %+v", st)
	}
	// A percentage is written rounded down.
	f.Volumes[0].Free = bytes(10_500_000_000)
	if st := only(t, Decide(now, f, s, nil), VolumeFull); !strings.HasPrefix(st.Text, "The library volume is 98 % full: 10.5 GB of 1 TB") {
		t.Errorf("text = %q", st.Text)
	}
	// Figures older than two hours say when they were measured.
	f.Volumes[0].MeasuredAt = ago(3 * time.Hour)
	if st := only(t, Decide(now, f, s, nil), VolumeFull); !strings.Contains(st.Text, "98 % full, as measured on 20 November 2026, 09:00 UTC: ") {
		t.Errorf("text = %q", st.Text)
	}
	// A volume that is not measured, as the databases' where the server may
	// not read it, raises none.
	f.Volumes = []Volume{{Name: "postgres-data"}}
	none(t, Decide(now, f, s, nil), "not measured")
}

func TestRC8VolumesOfOneFilesystemAreOneDiskAndOneAlert(t *testing.T) {
	s := Defaults()
	f := facts()
	vol := func(name string, size, free int64, fs string) Volume {
		return Volume{Name: name, Size: bytes(size), Free: bytes(free), Filesystem: fs, MeasuredAt: ago(time.Minute)}
	}
	f.Volumes = []Volume{vol("backups", 500e9, 20e9, "n1:root"), vol("media", 500e9, 20e9, "n1:root"), vol("kafka", 100e9, 90e9, "")}
	st := only(t, Decide(now, f, s, nil), VolumeFull)
	if st.About != "media" || st.Title != "A volume is almost full: library and backups" ||
		!strings.HasPrefix(st.Text, "The disk of library and backups is 96 % full: 20 GB of 500 GB are free.") {
		t.Errorf("one disk = %+v", st)
	}
	a := active("v1", st)

	// An id that changes neither ends nor starts an alert: backups reports
	// another id and the same size, and is the same disk until it ends.
	f.Volumes[0].Filesystem = "n2:root"
	c := Decide(now, f, s, []Alert{a})
	none(t, c, "an id that changed")
	if len(c.Rewrites) != 1 || c.Rewrites[0].Title != "A volume is almost full: library and backups" {
		t.Errorf("rewrites = %+v", c.Rewrites)
	}
	// Another id and another size: another disk from this check on, with
	// its own alert by its own figures.
	f.Volumes[0] = vol("backups", 200e9, 10e9, "n2:root")
	c = Decide(now, f, s, []Alert{a})
	if b := only(t, c, VolumeFull); b.About != "backups" || b.Title != "A volume is almost full: backups" {
		t.Errorf("own alert = %+v", b)
	}
	if len(c.Rewrites) != 1 || c.Rewrites[0].Title != "A volume is almost full: library" {
		t.Errorf("rewrites = %+v", c.Rewrites)
	}

	// One disk is one alert: two alerts whose volumes come to report one
	// filesystem id become one, the first volume's; the other ends with a
	// sentence of its own, and no end mail.
	b := Alert{ID: "v2", Kind: VolumeFull, About: "backups", Memo: Memo{Volumes: []string{"backups"}, Size: 200e9}}
	single := Alert{ID: "v1", Kind: VolumeFull, About: "media", Memo: Memo{Volumes: []string{"media"}, Size: 500e9}}
	f.Volumes = []Volume{vol("media", 500e9, 20e9, "n1:root"), vol("backups", 500e9, 20e9, "n1:root")}
	c = Decide(now, f, s, []Alert{b, single})
	ended(t, c, "v2", "backups are on one disk with library; one alert watches it now.")
	for _, e := range c.Ends {
		if e.ID == "v2" && !e.NoMail {
			t.Errorf("a merged alert's end is mailed: %+v", e)
		}
	}
	if len(c.Rewrites) != 1 || c.Rewrites[0].ID != "v1" || c.Rewrites[0].Title != "A volume is almost full: library and backups" || len(c.Starts) != 0 {
		t.Errorf("merged = %+v", c)
	}

	// It ends below the setting, or once it is no longer measured.
	f.Volumes = []Volume{vol("media", 500e9, 60e9, "n1:root"), vol("backups", 500e9, 60e9, "n1:root")}
	ended(t, Decide(now, f, s, []Alert{a}), "v1", "The disk of library and backups is at 88 %.")
	a.Memo.Volumes = []string{"media"}
	f.Volumes = []Volume{{Name: "media"}}
	ended(t, Decide(now, f, s, []Alert{a}), "v1", "The library volume is not measured any more.")
}

func TestRC8TheCertificateStartsWithinItsDaysOrOnceItEnded(t *testing.T) {
	s := Defaults()
	f := facts()
	f.TLS = true
	f.NotAfter = from(14*24*time.Hour + time.Second)
	none(t, Decide(now, f, s, nil), "15 days less a second")
	f.NotAfter = from(14 * 24 * time.Hour)
	if st := only(t, Decide(now, f, s, nil), CertificateEnds); st.About != "certificate" || st.Title != "The certificate ends in 14 days" ||
		st.Text != "The platform's certificate ends on 4 December 2026, 12:00 UTC. After that browsers warn and the apps stop connecting. Renew it." {
		t.Errorf("start = %+v", st)
	}
	// The days until it ends are rounded up.
	f.NotAfter = from(time.Hour)
	if st := only(t, Decide(now, f, s, nil), CertificateEnds); st.Title != "The certificate ends in 1 day" {
		t.Errorf("title = %q", st.Title)
	}
	f.NotAfter = ago(0)
	st := only(t, Decide(now, f, s, nil), CertificateEnds)
	if st.Title != "The certificate has ended" ||
		st.Text != "The platform's certificate ended on 20 November 2026, 12:00 UTC. Browsers warn and the apps do not connect. Renew it." {
		t.Errorf("ended = %+v", st)
	}
	a := active("c1", st)

	f.NotAfter = from(90 * 24 * time.Hour)
	ended(t, Decide(now, f, s, []Alert{a}), "c1", "The certificate now ends on 18 February 2027, 12:00 UTC.")
	f.NotAfter = nil
	ended(t, Decide(now, f, s, []Alert{a}), "c1", "The platform's certificate cannot be read now, so it is not watched.")
	f.TLS = false
	ended(t, Decide(now, f, s, []Alert{a}), "c1", "The platform serves no certificate of its own now.")
	f.TLS, f.Since = true, Older
	ended(t, Decide(now, f, s, []Alert{a}), "c1", "The operator no longer says when the certificate ends, so it is not watched. Update the operator.")
}

func TestRC8NoGoodBackupStartsWhenOneFailedOrTheNewestIsTooOld(t *testing.T) {
	s := Defaults()
	f := facts()
	f.LastSuccess = ago(48 * time.Hour)
	none(t, Decide(now, f, s, nil), "exactly 2 days old")
	f.LastSuccess = ago(48*time.Hour + time.Second)
	st := only(t, Decide(now, f, s, nil), NoGoodBackup)
	if st.About != "backups" || st.Title != "No backup for 2 days" ||
		st.Text != "The newest backup is from 18 November 2026, 11:59 UTC. Open backups to see why none was made since." {
		t.Errorf("too old = %+v", st)
	}
	a := active("b1", st)
	// A backup made since ends it; so does a setting that was raised.
	made := f
	made.LastSuccess = ago(time.Minute)
	ended(t, Decide(now, made, s, []Alert{a}), "b1", "A backup was made on 20 November 2026, 11:59 UTC.")
	raised := s
	raised.BackupAgeDays = 7
	ended(t, Decide(now, f, raised, []Alert{a}), "b1", "The backups are within the setting again.")

	f.LastSuccess = ago(time.Hour)
	f.Backup = &Condition{Status: "False", Reason: "Failed"}
	f.LastFailure = ago(30 * time.Minute)
	if st := only(t, Decide(now, f, s, nil), NoGoodBackup); st.Title != "The last backup failed" ||
		st.Text != "The backup of 20 November 2026, 11:30 UTC failed. The newest good one is from 20 November 2026, 11:00 UTC. Open backups to see why." {
		t.Errorf("failed = %+v", st)
	}
	f.LastSuccess = nil
	if st := only(t, Decide(now, f, s, nil), NoGoodBackup); st.Text != "The backup of 20 November 2026, 11:30 UTC failed. There is no good backup yet. Open backups to see why." {
		t.Errorf("failed, none good = %q", st.Text)
	}

	// None made, and the platform is older than the setting.
	f.Backup = &Condition{Status: "Unknown", Reason: "Scheduled"}
	f.Created = now.Add(-49 * time.Hour)
	if st := only(t, Decide(now, f, s, nil), NoGoodBackup); st.Title != "No backup for 2 days" ||
		st.Text != "No backup has been made since the platform was installed on 18 November 2026, 11:00 UTC. Open backups to see why." {
		t.Errorf("never = %+v", st)
	}
	f.Created = now.Add(-47 * time.Hour)
	none(t, Decide(now, f, s, nil), "a platform younger than the setting")

	// Not where backups are off or the databases are external.
	f.Created = now.Add(-30 * 24 * time.Hour)
	off := f
	off.Backup = &Condition{Status: "False", Reason: "Disabled"}
	none(t, Decide(now, off, s, nil), "backups off")
	ended(t, Decide(now, off, s, []Alert{a}), "b1", "Backups are off, so they are not watched now.")
	ext := f
	ext.External, ext.Backup = true, nil
	none(t, Decide(now, ext, s, nil), "external databases")
	ended(t, Decide(now, ext, s, []Alert{a}), "b1", "The databases run outside the platform now, so their backups are not watched here.")
}

func TestRC8AnUpdateFailedStartsAndEndsByItsRule(t *testing.T) {
	f := facts()
	f.Version = "1.5.0"
	f.Ready = &Condition{Status: "False", Reason: "RolloutStalled"}
	f.Parts[0].Stalled = true
	st := only(t, Decide(now, f, Defaults(), nil), UpdateFailed)
	if st.About != "update" || st.Title != "The update to 1.5.0 did not finish" ||
		st.Text != "This part could not start: chino-api. What ran before keeps running where it can. Open operator to see why." {
		t.Errorf("stalled = %+v", st)
	}
	a := active("u1", st)
	// The rollout of the version the self-check last checked is a restart's.
	f2 := f
	f2.Version = "1.4.0"
	if st := only(t, Decide(now, f2, Defaults(), nil), UpdateFailed); st.Title != "The rollout of 1.4.0 did not finish" {
		t.Errorf("rollout = %q", st.Title)
	}
	// Under an operator that does not say which parts, it names none.
	f2.Parts = []Part{{Name: "chino-api", Ready: true}}
	if st := only(t, Decide(now, f2, Defaults(), nil), UpdateFailed); st.Text != "The rollout did not finish. What ran before keeps running where it can. Open operator to see why." {
		t.Errorf("no part = %q", st.Text)
	}
	// More parts than fit: as many as fit, and how many more.
	many := f
	many.Parts = nil
	for i := 0; i < 30; i++ {
		many.Parts = append(many.Parts, Part{Name: "a-part-with-a-rather-long-name-" + string(rune('a'+i%26)), Stalled: true})
	}
	if st := only(t, Decide(now, many, Defaults(), nil), UpdateFailed); utf8.RuneCountInString(st.Text) > MaxText ||
		!strings.HasPrefix(st.Text, "These parts could not start: a-part-with-a-rather-long-name-a, ") ||
		!strings.Contains(st.Text, " more. What ran before keeps running where it can.") {
		t.Errorf("many = %q", st.Text)
	}

	// The rollout finishes.
	f.Ready = &Condition{Status: "True", Reason: "AllComponentsReady"}
	f.Parts[0].Stalled = false
	ended(t, Decide(now, f, Defaults(), []Alert{a}), "u1", "The update to 1.5.0 has finished.")

	// The check after an update failed: a check asked for that failed does
	// not start it.
	f.Check = &Check{Result: "Failed", Trigger: "request", Version: "1.5.0", Started: "t1", Failed: 2, Total: 12, FailedChecks: []string{"tls", "stream"}}
	none(t, Decide(now, f, Defaults(), nil), "a check asked for failed")
	f.Check.Trigger = "update"
	st = only(t, Decide(now, f, Defaults(), nil), UpdateFailed)
	if st.Title != "The check after the update to 1.5.0 failed" || st.Text != "2 of 12 checks failed: tls, stream. Open operator to see the checks." {
		t.Errorf("check failed = %+v", st)
	}
	a = active("u2", st)
	// After a failed check, only a later check that passed ends it: not the
	// failed check's own record, still there, nor a later one that failed,
	// whatever started it, nor one that runs.
	none(t, Decide(now, f, Defaults(), []Alert{a}), "the failed check's own record")
	f.Check = &Check{Result: "Failed", Trigger: "request", Version: "1.5.0", Started: "t2", Failed: 1, Total: 12}
	none(t, Decide(now, f, Defaults(), []Alert{a}), "a later check asked for failed")
	f.Check = &Check{Result: "Running", Trigger: "request", Version: "1.5.0", Started: "t3"}
	none(t, Decide(now, f, Defaults(), []Alert{a}), "a later check runs")
	f.Check = &Check{Result: "Passed", Trigger: "request", Version: "1.5.0", Started: "t3", Total: 12}
	ended(t, Decide(now, f, Defaults(), []Alert{a}), "u2", "The check has passed.")

	f.Check = &Check{Result: "Error", Trigger: "update", Version: "1.5.0", Started: "t4"}
	if st := only(t, Decide(now, f, Defaults(), nil), UpdateFailed); st.Text != "The check could not reach a result. Open operator to see why." {
		t.Errorf("error = %q", st.Text)
	}
	// While the platform restores, none starts or ends.
	f.Phase = "Restoring"
	none(t, Decide(now, f, Defaults(), nil), "restoring")
	none(t, Decide(now, f, Defaults(), []Alert{a}), "restoring, active")
}

// An alert that comes and goes is a new alert each time it starts: one is
// active for its subject at a time.
func TestRC8AnAlertThatFlapsStartsAgainAsANewAlert(t *testing.T) {
	s := Defaults()
	f := facts()
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(time.Hour)}
	a := active("p1", only(t, Decide(now, f, s, nil), PartNotReady))
	// While it is active, it is not started again.
	none(t, Decide(now, f, s, []Alert{a}), "still not ready")
	f.Parts[0] = Part{Name: "chino-api", Ready: true}
	ended(t, Decide(now, f, s, []Alert{a}), "p1", "chino-api is ready again.")
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(time.Hour)}
	if st := only(t, Decide(now, f, s, nil), PartNotReady); st.About != "chino-api" {
		t.Errorf("again = %+v", st)
	}
}

// A section of the status that is missing says what the spec says of it; one
// that cannot be read is not watched while it cannot: nothing starts or ends
// by it.
func TestRC8AStatusFieldThatIsMissingOrUnreadable(t *testing.T) {
	s := Defaults()
	f := facts()
	f.Parts[0] = Part{Name: "chino-api", NotReadySince: ago(time.Hour)}
	a := active("p1", only(t, Decide(now, f, s, nil), PartNotReady))

	// Under an operator older than notReadySince, or where that could not be
	// learned, no part's alert starts; an active one ends under the older,
	// and stays where it could not be learned.
	for _, k := range []Knowledge{Older, Unlearned} {
		g := f
		g.Since = k
		none(t, Decide(now, g, s, nil), "an older operator")
	}
	g0 := f
	g0.Since = Older
	ended(t, Decide(now, g0, s, []Alert{a}), "p1", "chino-api is not watched now: the platform's operator is older than this check.")
	g0.Since = Unlearned
	g0.Parts = []Part{{Name: "chino-api"}}
	none(t, Decide(now, g0, s, []Alert{a}), "not learned, active")
	// A section that cannot be read.
	g := f
	g.Unread = map[string]bool{PartNotReady: true}
	g.Parts = nil
	none(t, Decide(now, g, s, []Alert{a}), "unreadable components")

	// Without status.storage the volumes are not watched: one active ends as
	// no longer measured.
	v := Alert{ID: "v1", Kind: VolumeFull, About: "media", Memo: Memo{Volumes: []string{"media"}}}
	g = facts()
	g.Measured, g.Volumes = false, []Volume{{Name: "media", Size: bytes(10), Free: bytes(0)}}
	c := Decide(now, g, s, []Alert{v})
	ended(t, c, "v1", "The library volume is not measured any more.")
	if len(c.Starts) != 0 {
		t.Errorf("starts = %+v", c.Starts)
	}
	w := Watch(now, g, s)
	if w[1].Now.Message != "not watched: update the operator, which measures the volumes" {
		t.Errorf("watched = %+v", w[1])
	}
}

func TestRC8WatchedSaysWhatTheStatusSaysNow(t *testing.T) {
	f := facts()
	f.TLS, f.NotAfter = true, from(30*24*time.Hour)
	f.Volumes = []Volume{{Name: "media", Size: bytes(100), Free: bytes(38)}}
	w := Watch(now, f, Defaults())
	want := []string{"all 2 parts are ready", "the fullest is at 62 %", "it ends on 20 December 2026, 12:00 UTC",
		"the newest is from 20 November 2026, 11:00 UTC", "1.4.0 runs"}
	for i, m := range want {
		if w[i].Kind != Kinds[i] || w[i].Now.Message != m {
			t.Errorf("watched %d = %+v, want %q", i, w[i], m)
		}
	}
	if s := w[0].Setting; s == nil || *s != (Setting{Value: 10, Least: 1, Most: 1440}) || w[4].Setting != nil {
		t.Errorf("settings = %+v, %+v", w[0].Setting, w[4].Setting)
	}
	f.Parts[1] = Part{Name: "katalog-manager", NotReadySince: ago(time.Minute)}
	f.Since = Older
	f.Backup = &Condition{Status: "False", Reason: "Disabled"}
	f.TLS = false
	w = Watch(now, f, Defaults())
	for i, m := range []string{"not watched: update the operator, which says since when a part is not ready", "",
		"not watched: update the operator, which reads when the certificate ends", "not watched: the databases are not on a volume of their own yet"} {
		if m != "" && w[i].Now.Message != m {
			t.Errorf("watched %d = %q, want %q", i, w[i].Now.Message, m)
		}
	}
	f.Since = Known
	if w := Watch(now, f, Defaults()); w[0].Now.Message != "1 part is not ready" || w[2].Now.Message != "not watched: the platform serves no certificate of its own" {
		t.Errorf("watched = %+v", w)
	}
}

func TestRC8TheWordsAreCutCleanedAndCounted(t *testing.T) {
	f := facts()
	long := strings.Repeat("x", 120) + "\nmore"
	f.Parts[0] = Part{Name: long, NotReadySince: ago(time.Hour)}
	st := only(t, Decide(now, f, Defaults(), nil), PartNotReady)
	if n := utf8.RuneCountInString(st.Title); n != MaxTitle || !strings.HasSuffix(st.Title, "\u2026") {
		t.Errorf("title = %q (%d)", st.Title, n)
	}
	if strings.ContainsAny(st.Title+st.Text, "\n\r\t") {
		t.Errorf("a control character stayed: %q", st.Text)
	}
	if n := utf8.RuneCountInString(st.Text); n > MaxText {
		t.Errorf("text has %d characters", n)
	}
	// An end's sentence is cut to its limit too.
	u := Alert{ID: "u1", Kind: UpdateFailed, About: "update", Memo: Memo{Stalled: true, Version: strings.Repeat("9", 400)}}
	c := Decide(now, facts(), Defaults(), []Alert{u})
	if len(c.Ends) != 1 || utf8.RuneCountInString(c.Ends[0].Text) != MaxText || !strings.HasSuffix(c.Ends[0].Text, "\u2026 has finished.") {
		t.Errorf("end = %+v", c.Ends)
	}
	if Clean("a\nb\tc") != "a b c" || Count(1, "day") != "1 day" || Count(2, "day") != "2 days" {
		t.Errorf("clean, count")
	}
	for n, want := range map[int64]string{999_400_000: "999 MB", 999_600_000: "1 GB", 1_250_000_000: "1.3 GB", 999_960_000_000: "1 TB", 2_500_000_000_000: "2.5 TB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}
