package api

import (
	"context"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The sixth alert, an automation stopped: what the store reads of the run log
// and the automations, decided by package alerts and written with the five, so
// that it is mailed, shown and read as they are.

// stopped is what one check does about the automations. A silent run is looked
// for once the alerts' loop has run for as long as one may be silent: a
// portal-api that has just come back has not had the time to write its runs.
func (a *API) stopped(ctx context.Context, active []store.Alert) (alerts.Changes, error) {
	about := []string{}
	for _, al := range active {
		if al.Kind == alerts.AutomationStopped {
			about = append(about, al.About)
		}
	}
	up := !a.alertsBegan.IsZero() && a.clock().Sub(a.alertsBegan) >= alerts.Silent
	f, err := a.autos.Stopped(ctx, about, alerts.Kept, up && a.cfg.AutomationsEnabled)
	if err != nil {
		return alerts.Changes{}, err
	}
	all := map[string]alerts.Stopped{}
	for name, x := range f.All {
		s := alerts.Stopped{Title: shownTitle(x.Code, x.Title), Removed: x.Removed, Approved: x.Approved, AdminPaused: x.AdminPaused, Done: x.Done}
		if x.Failed > 0 {
			s.Failed = &alerts.Failures{Count: x.Failed, Run: x.FirstRun, Began: x.FirstBegan, Ended: x.FirstEnded, Reason: x.LastReason}
		}
		if x.SilentRun != "" {
			s.Silent = &alerts.SilentRun{Run: x.SilentRun, Began: x.SilentBegan}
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
