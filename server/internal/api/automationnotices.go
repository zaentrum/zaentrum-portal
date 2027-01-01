package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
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
	all, more, unseen, counted, err := a.autos.ToldNotices(r.Context(), caller(r), a.toldSince(), noticesShown, mostNoticesBytes)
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
	answer := map[string]any{"notices": out, "more": more, "unseen": unseen,
		"questions": questions, "questionsTotal": total, "moreQuestions": total > len(questions)}
	// The question of read-all: what it counts, and until when that was told.
	if r.URL.Query().Get("for") == "read-all" {
		answer["seen"] = countedAs(all, counted)
	}
	writeJSON(w, http.StatusOK, answer)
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
	// A terminal names what its question counted: what was told later stays
	// unseen. A page marks every one.
	var until *time.Time
	var counted string
	if s := r.URL.Query().Get("seen"); s != "" {
		at, sum, ok := strings.Cut(s, "@")
		t, err := time.Parse(time.RFC3339Nano, at)
		if !ok || sum == "" || err != nil {
			automationFailed(w, refusing(http.StatusBadRequest, "body"))
			return
		}
		until, counted = &t, sum
	}
	n, held, err := a.autos.SeeAllNotices(r.Context(), caller(r), a.toldSince(), until, counted)
	unseen := 0
	switch {
	case err != nil:
	case !held:
		err = changedMeanwhile("", nil)
	case until != nil:
		unseen, err = a.autos.UnseenNotices(r.Context(), caller(r), a.toldSince())
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"read": n, "unseen": unseen})
}

// countedAs names what the question of read-all counted: the time the newest
// notice was told at, the start of time where there is none, and the store's
// sum over those not seen.
func countedAs(all []store.ToldNotice, counted string) string {
	at := time.Unix(0, 0).UTC()
	if len(all) > 0 {
		at = all[0].At
	}
	return at.Format(time.RFC3339Nano) + "@" + counted
}
