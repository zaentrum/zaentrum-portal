package api

import (
	"errors"
	"log"
	"net/http"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// After a restore every automation has the restore's pause (runner.Meet).
// resume-restored lifts those together, once an admin has seen what stands
// approved, and no other pause.

// stillPaused is an automation that stays paused, and by whom.
type stillPaused struct {
	Name     string      `json:"name"`
	Title    string      `json:"title"`
	PausedBy []pauseView `json:"pausedBy"`
}

// restoredDoc answers resume-restored: the automations that go on, and those
// that stay paused by another. One that waits for an approval, a draft and a
// removed one are in neither.
type restoredDoc struct {
	Resumed []namedOne    `json:"resumed"`
	Paused  []stillPaused `json:"paused"`
	// List is what the page lists afterwards, in one: those resumed, those
	// still paused and the rest, which the lifting doesn't put on. For a
	// terminal.
	List []restoredRow `json:"list,omitempty"`
}

func (a *API) resumeRestored(w http.ResponseWriter, r *http.Request) {
	// A restore that was not dealt with yet is dealt with first.
	if err := a.MeetRestore(r.Context()); err != nil {
		automationFailed(w, err)
		return
	}
	world := a.automationInstallation(r.Context())
	apps := a.appTitles(r)
	var out restoredDoc
	var rest []restoredRow
	lifted := 0
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		out, rest = restoredDoc{Resumed: []namedOne{}, Paused: []stillPaused{}}, nil
		names, err := tx.RestorePaused()
		if err != nil {
			return err
		}
		lifted = len(names)
		if err := tx.Lock(names); err != nil {
			return err
		}
		if err := stillSeen(r, func() (string, error) { return seenRestored(tx) }); err != nil {
			return err
		}
		if err := tx.ResumeRestored(names); err != nil {
			return err
		}
		for _, name := range names {
			row, err := tx.Get(name)
			if errors.Is(err, store.ErrNotFound) {
				continue // gone since it was named
			} else if err != nil {
				return err
			}
			pauses, err := tx.Pauses(name)
			if err != nil {
				return err
			}
			v, err := automationViewOf(tx, row, pauses, world)
			if err != nil {
				return err
			}
			switch line := v.line(apps); {
			case row.RemovedAt != nil:
			case len(pauses) > 0:
				out.Paused = append(out.Paused, stillPaused{Name: name, Title: line.Title, PausedBy: line.PausedBy})
			case line.State == "on":
				out.Resumed = append(out.Resumed, namedOne{Name: name, Title: line.Title})
			default:
				rest = append(rest, restoredRow{Name: name, Title: line.Title, State: codeWord(stateWords, line.State)})
			}
		}
		return nil
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	if lifted > 0 {
		log.Printf("automations: %s resumed what a restore paused: %d automations", requester(r), lifted)
	}
	if r.URL.Query().Get("seen") != "" {
		for _, one := range out.Resumed {
			out.List = append(out.List, restoredRow{Name: one.Name, Title: one.Title, State: codeWord(stateWords, "on")})
		}
		for _, one := range out.Paused {
			out.List = append(out.List, restoredRow{Name: one.Name, Title: one.Title, State: codeWord(stateWords, "paused"),
				PausedBy: pausedByText(one.PausedBy)})
		}
		out.List = append(out.List, rest...)
	}
	writeJSON(w, http.StatusOK, out)
}
