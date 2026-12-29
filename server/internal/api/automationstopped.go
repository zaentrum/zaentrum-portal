package api

import (
	"context"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The sixth alert, an automation stopped: what the store reads of the run log
// and the automations, decided by package alerts and written with the five, so
// that it is mailed, shown and read as they are.

// checkGap is how long may lie between two checks that follow each other: one
// is made every 60 seconds.
const checkGap = 90 * time.Second

// soundness is what the checks of the run log in a row came to. A silent run is
// told only once they have been answered, and found the database at home, for
// as long as a run may be silent: a portal-api that has just come back, one
// whose database just has, and one whose machine slept have not had the time to
// write their runs.
type soundness struct {
	since, last time.Time
	numbers     string // the database's, as the last check found them
}

// noted takes a check at now and answers for how long they have held. A
// database that is not at home, a restore that was met since the last check and
// a gap longer than checkGap begin the time anew, as a check that failed does.
func (s *soundness) noted(now time.Time, home bool, numbers string) time.Duration {
	if !home {
		*s = soundness{}
		return 0
	}
	if s.since.IsZero() || now.Before(s.last) || now.Sub(s.last) > checkGap || !store.SameHome(s.numbers, numbers) {
		s.since = now
	}
	s.last, s.numbers = now, numbers
	return now.Sub(s.since)
}

// stopped is what one check does about the automations.
func (a *API) stopped(ctx context.Context, active []store.Alert) (alerts.Changes, error) {
	about := []string{}
	for _, al := range active {
		if al.Kind == alerts.AutomationStopped {
			about = append(about, al.About)
		}
	}
	f, err := a.autos.Stopped(ctx, about, alerts.Kept)
	if err != nil {
		a.alertSound = soundness{}
		return alerts.Changes{}, err
	}
	// By the wall clock, which goes on while the machine sleeps.
	proven := a.alertSound.noted(a.clock().Round(0), f.Home, f.Numbers) >= alerts.Silent
	all := map[string]alerts.Stopped{}
	for name, x := range f.All {
		s := alerts.Stopped{Title: shownTitle(x.Code, x.Title), Removed: x.Removed, Approved: x.Approved, AdminPaused: x.AdminPaused, Done: x.Done}
		if x.Failed > 0 {
			s.Failed = &alerts.Failures{Count: x.Failed, Run: x.FirstRun, Began: x.FirstBegan, Ended: x.FirstEnded, Reason: x.LastReason}
		}
		if x.SilentRun != "" {
			s.Silent = &alerts.SilentRun{Run: x.SilentRun, Began: x.SilentBegan, Unproven: !proven}
		}
		if x.PausedBy != "" {
			s.Pause = &alerts.OtherPause{Title: shownTitle(x.PausedByCode, x.PausedByTitle), At: x.PausedAt}
			if s.Pause.Title == "" {
				s.Pause.Title = x.PausedBy
			}
		}
		if s.Title == "" && x.Title == "" && !x.Removed {
			s.Title = name
		}
		all[name] = s
	}
	return alerts.DecideAutomations(f.At, !a.cfg.AutomationsEnabled, all, activeOf(active)), nil
}

// shownTitle is the title the list names an automation by: the one its code
// says, else the row's.
func shownTitle(code, title string) string {
	if code != "" {
		if d, _, err := flow.Parse(code); err == nil {
			if t := titleOf(d); t != "" {
				return t
			}
		}
	}
	return title
}
