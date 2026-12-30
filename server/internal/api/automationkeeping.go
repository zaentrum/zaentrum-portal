package api

import (
	"context"
	"log"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// The keeping of the automations' run log (package store), once an hour by one
// portal-api, whether the runner is on or off.

// How often a pass is made, and how often a portal-api looks whether one is
// due. Variables, so that a test is short.
var keepEvery, keepLook = time.Hour, time.Minute

// RunKeeping keeps the run log until ctx ends.
func (a *API) RunKeeping(ctx context.Context) {
	if a.autos == nil {
		return
	}
	for {
		a.keepLog(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(keepLook):
		}
	}
}

// keepLog makes the pass that is due, if one is.
func (a *API) keepLog(ctx context.Context) {
	defer survived("automations: a pass over the run log")
	due, err := a.autos.KeepingDue(ctx, keepEvery)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("automations: whether the run log is due to be gone through could not be read: %v", err)
		}
		return
	}
	if !due {
		return
	}
	days := a.cfg.RunsKeptDays
	if days < config.LeastRunsKeptDays || days > config.MostRunsKeptDays {
		days = config.MostRunsKeptDays
	}
	done, _, err := runner.Keep(ctx, a.autos, days)
	if err != nil && ctx.Err() == nil {
		log.Printf("automations: the run log could not be gone through to its end, and is again in an hour: %v", err)
	}
	if done.Cut+done.Runs+done.Notices > 0 {
		log.Printf("automations: %d answers were cut to 64 KiB, %d runs past %d days and %d notices past 90 went, in %s",
			done.Cut, done.Runs, days, done.Notices, done.Duration.Round(time.Millisecond))
	}
}
