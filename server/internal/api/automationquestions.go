package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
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
	// ShowsLine is what it shows, on one line (automationtext.go), and ShowsCut
	// that a value or the line was cut.
	ShowsLine string `json:"showsLine"`
	ShowsCut  bool   `json:"showsCut"`
	Run       string `json:"run"`
	// Path is what an answer names as its step.
	Path string `json:"path"`
	// Items say which item and which branch it is asked in.
	Items []itemView `json:"items,omitempty"`
	Since time.Time  `json:"since"`
	Until time.Time  `json:"until"`
}

// itemsOfQuestions are the items and branches each of them stands in, in their
// order. A run whose pages are gone by now leaves its own without.
func (a *API) itemsOfQuestions(ctx context.Context, all []store.AskedQuestion) ([][]itemView, error) {
	out := make([][]itemView, len(all))
	runs := map[string][]int{} // those that stand in a frame, by their run
	for i, q := range all {
		if strings.Contains(q.Path, "/") {
			runs[q.Run] = append(runs[q.Run], i)
		}
	}
	if len(runs) == 0 {
		return out, nil
	}
	flows := map[string]*runner.Flow{}
	err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		for id, of := range runs {
			run, err := tx.ShownRun(id)
			if errors.Is(err, store.ErrNotFound) {
				continue
			} else if err != nil {
				return err
			}
			f := flows[run.Flow]
			if f == nil {
				code, err := tx.RunFlow(run.Flow)
				if err != nil {
					return err
				}
				d, _, _ := flow.Parse(code)
				f = runner.NewFlow(d, nil)
				flows[run.Flow] = f
			}
			paths := []string{}
			for _, i := range of {
				paths = append(paths, all[i].Path)
			}
			around, err := tx.FramesAround(id, paths)
			if err != nil {
				return err
			}
			for _, i := range of {
				items, err := f.ItemsOf(all[i].Path, around)
				if err != nil {
					return fmt.Errorf("run %s: %w", id, err)
				}
				out[i] = askedIn(f, items)
			}
		}
		return nil
	})
	return out, err
}

// openQuestions are the open ones as the answer holds them: no more of them
// than the bytes of the notices allow, one at least, and how many there are.
func (a *API) openQuestions(ctx context.Context) ([]json.RawMessage, int, error) {
	all, total, err := a.autos.OpenQuestions(ctx, questionsShown)
	if err != nil {
		return nil, 0, err
	}
	items, err := a.itemsOfQuestions(ctx, all)
	if err != nil {
		return nil, 0, err
	}
	out := []json.RawMessage{}
	size := 0
	for i, q := range all {
		line, cut := showsLine(json.RawMessage(q.Shows))
		b, err := json.Marshal(questionView{Automation: q.Automation, Title: q.Title, Step: q.Step, Shows: json.RawMessage(q.Shows),
			ShowsLine: line, ShowsCut: cut,
			Run: q.Run, Path: q.Path, Items: items[i], Since: q.Since, Until: q.Until})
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
