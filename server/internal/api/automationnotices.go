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

// noticesShown is how many notices one answer holds.
const noticesShown = 500

type toldView struct {
	ID         string          `json:"id"`
	Automation string          `json:"automation"`
	Title      string          `json:"title"`
	Step       string          `json:"step"`
	Shows      json.RawMessage `json:"shows"`
	Run        *string         `json:"run"`
	At         time.Time       `json:"at"`
	Count      int             `json:"count"`
	Seen       bool            `json:"seen"`
}

// toldSince is from when a notice is still kept.
func (a *API) toldSince() time.Time { return a.clock().Add(-store.ToldKept) }

func (a *API) listToldNotices(w http.ResponseWriter, r *http.Request) {
	all, more, unseen, err := a.autos.ToldNotices(r.Context(), caller(r), a.toldSince(), noticesShown)
	if err != nil {
		automationFailed(w, err)
		return
	}
	out := make([]toldView, len(all))
	for i, n := range all {
		out[i] = toldView{ID: n.ID, Automation: n.Automation, Title: n.Title, Step: n.Step, Shows: n.Shows, Run: n.Run, At: n.At,
			Count: n.Count, Seen: n.Seen}
	}
	writeJSON(w, http.StatusOK, map[string]any{"notices": out, "more": more, "unseen": unseen})
}

func (a *API) readToldNotice(w http.ResponseWriter, r *http.Request) {
	err := a.autos.SeeNotice(r.Context(), caller(r), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		err = refusing(http.StatusNotFound, "no-notice")
	}
	var unseen int
	if err == nil {
		_, _, unseen, err = a.autos.ToldNotices(r.Context(), caller(r), a.toldSince(), 0)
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
