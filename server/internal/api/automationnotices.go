package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What automations told (section Asking and telling), for admins: one list for
// all of them, each marks their own.
//
//	GET  /automation-notices            the newest first, and how many are unseen
//	POST /automation-notices/{id}/read  one, seen by the admin who asks
//	POST /automation-notices/read-all   every one kept

// An answer holds no more than noticesShown notices, and ends before it would
// pass mostNoticesBytes as it is written; one notice is always answered.
const (
	noticesShown     = 500
	mostNoticesBytes = 1 << 20
)

type toldView struct {
	ID         string          `json:"id"`
	Automation string          `json:"automation"`
	Title      string          `json:"title"`
	Step       string          `json:"step"`
	Shows      json.RawMessage `json:"shows"`
	// ShowsLine is what it shows, on one line (automationtext.go), and ShowsCut
	// that a value or the line was cut.
	ShowsLine string    `json:"showsLine"`
	ShowsCut  bool      `json:"showsCut"`
	Run       *string   `json:"run"`
	At        time.Time `json:"at"`
	Count     int       `json:"count"`
	Seen      bool      `json:"seen"`
}

// toldSince is from when a notice is still kept.
func (a *API) toldSince() time.Time { return a.clock().Add(-store.ToldKept) }

func (a *API) listToldNotices(w http.ResponseWriter, r *http.Request) {
	all, more, unseen, err := a.autos.ToldNotices(r.Context(), caller(r), a.toldSince(), noticesShown, mostNoticesBytes)
	if err != nil {
		automationFailed(w, err)
		return
	}
	// Each is written on its own, to count what it takes: a value's text can
	// be six times as long in JSON.
	out := []json.RawMessage{}
	size := 128 // what stands around them
	for _, n := range all {
		line, cut := showsLine(n.Shows)
		b, err := json.Marshal(toldView{ID: n.ID, Automation: n.Automation, Title: n.Title, Step: n.Step, Shows: n.Shows, Run: n.Run,
			ShowsLine: line, ShowsCut: cut,
			At: n.At, Count: n.Count, Seen: n.Seen})
		if err != nil {
			automationFailed(w, err)
			return
		}
		if size += len(b) + 1; size > mostNoticesBytes && len(out) > 0 {
			more = true
			break
		}
		out = append(out, b)
	}
	// The open questions stand beside them: unseen counts the notices alone.
	questions, total, err := a.openQuestions(r.Context())
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notices": out, "more": more, "unseen": unseen,
		"questions": questions, "questionsTotal": total, "moreQuestions": total > len(questions)})
}

func (a *API) readToldNotice(w http.ResponseWriter, r *http.Request) {
	err := a.autos.SeeNotice(r.Context(), caller(r), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		err = refusing(http.StatusNotFound, "no-notice")
	}
	var unseen int
	if err == nil {
		unseen, err = a.autos.UnseenNotices(r.Context(), caller(r), a.toldSince())
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unseen": unseen})
}

func (a *API) readAllToldNotices(w http.ResponseWriter, r *http.Request) {
	n, err := a.autos.SeeAllNotices(r.Context(), caller(r), a.toldSince())
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"read": n, "unseen": 0})
}
