package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

// An admin's answer to what a run asks (section The flow, ask). An admin's
// bearer alone: no automation answers a question, as automationGate takes no
// pass here.

type answerBody struct {
	// Step is the question's path, needed where the run has asked more than one.
	Step string `json:"step"`
	// Yes is true or false; a terminal says yes or no.
	Yes json.RawMessage `json:"yes"`
}

// yesOf reads an answer, and false where it is neither.
func yesOf(raw json.RawMessage) (yes, ok bool) {
	switch string(raw) {
	case `true`, `"yes"`:
		return true, true
	case `false`, `"no"`:
		return false, true
	}
	return false, false
}

func (a *API) answerQuestion(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body answerBody
	if err := automationBody(w, r, mostAutomationBody, &body); err != nil {
		automationFailed(w, err)
		return
	}
	yes, ok := yesOf(body.Yes)
	if !ok || strings.ContainsRune(body.Step, 0) { // the database keeps no such text
		automationFailed(w, refusing(http.StatusBadRequest, "body"))
		return
	}
	out, several, err := a.autos.Answer(r.Context(), id, body.Step, yes, callerName(r))
	switch q := out.Question; {
	case err != nil:
		err = noRun(err)
	case out.Said:
		if loop := a.loop.Load(); loop != nil {
			loop.Heed()
		}
		a.answerRun(w, r, id, http.StatusOK, true)
		return
	case several != nil:
		err = refusing(http.StatusConflict, "step-needed", "steps", several)
	case q != nil && (q.Answer == "yes" || q.Answer == "no"):
		// With when, which a paused run's rows don't say yet.
		err = refusing(http.StatusConflict, "answered", "by", q.By, "answer", q.Answer, "at", stampOf(q.At))
	case out.Ended:
		run, _, _, read := a.autos.AutomationRun(r.Context(), id)
		switch {
		case read != nil:
			err = noRun(read)
		case run.EndedAt == nil:
			// It goes on no more, and its end is not written yet.
			err = refusing(http.StatusConflict, "run-ended")
		default:
			err = refusing(http.StatusConflict, "run-ended", "state", run.State, "reason", run.Reason)
		}
	default:
		err = refusing(http.StatusConflict, "not-asked")
	}
	automationFailed(w, err)
}
