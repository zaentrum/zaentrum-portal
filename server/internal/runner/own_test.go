package runner

import "time"

// The steps of the run's own line, as the tests of a flow without a frame ask for
// them.

func (r *Run) Next(now time.Time, load Load) (Action, error) { return r.NextOf("", now, load) }

func (r *Run) Ready(key, plan, request string) (Entry, bool) {
	return r.ReadyOf(&r.State.Line, key, plan, request)
}

func (r *Run) Came(o Outcome, now time.Time, load Load) ([]Entry, error) {
	return r.CameOf(&r.State.Line, o, now, load)
}

func (r *Run) Following(limit time.Duration, now time.Time) Entry {
	return r.FollowingOf(&r.State.Line, limit, now)
}

func (r *Run) Followed(o Outcome, load Load) ([]Entry, error) {
	return r.FollowedOf(&r.State.Line, o, load)
}
