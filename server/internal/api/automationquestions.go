package api

import (
	"context"
	"encoding/json"
	"time"
)

// The questions that are open (section Asking and telling), for the bell: they
// stand beside the notices, the oldest first. One leaves the list when it is
// answered, its time is over or its run goes on no more; reading changes
// nothing, so it is counted for every admin until then.

// questionsShown is how many one answer holds.
const questionsShown = 100

type questionView struct {
	Automation string          `json:"automation"`
	Title      string          `json:"title"`
	Step       string          `json:"step"`
	Shows      json.RawMessage `json:"shows"`
	Run        string          `json:"run"`
	// Path is what an answer names as its step.
	Path  string    `json:"path"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

// openQuestions are the open ones as the answer holds them: no more of them
// than the bytes of the notices allow, one at least, and how many there are.
func (a *API) openQuestions(ctx context.Context) ([]json.RawMessage, int, error) {
	all, total, err := a.autos.OpenQuestions(ctx, questionsShown)
	if err != nil {
		return nil, 0, err
	}
	out := []json.RawMessage{}
	size := 0
	for _, q := range all {
		b, err := json.Marshal(questionView{Automation: q.Automation, Title: q.Title, Step: q.Step, Shows: json.RawMessage(q.Shows),
			Run: q.Run, Path: q.Path, Since: q.Since, Until: q.Until})
		if err != nil {
			return nil, 0, err
		}
		if size += len(b) + 1; size > mostNoticesBytes && len(out) > 0 {
			break
		}
		out = append(out, b)
	}
	return out, total, nil
}
