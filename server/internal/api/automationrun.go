package api

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// How an automation is set and held (sections Copying one, and an automation's
// parameters): pause, resume and a copy's first one, the parameters' values and
// copy.

// pauseAutomation sets an admin's pause. One that was never published has
// nothing to pause.
func (a *API) pauseAutomation(w http.ResponseWriter, r *http.Request) {
	a.changeAutomation(w, r, func(tx *store.AutomationTx, row store.Automation) error {
		switch {
		case row.RemovedAt != nil:
			return refusing(http.StatusConflict, "removed")
		case row.LastNumber == 0:
			return nil
		}
		return tx.Pause(store.AutomationPause{Name: row.Name, Kind: "admin", Who: callerName(r), At: a.clock()})
	})
}

// namedOne is an automation a question names.
type namedOne struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// resumeAutomation lifts every pause. The first time on a copy it asks, unless
// its original can't be on beside it: pauseOriginal is the answer.
func (a *API) resumeAutomation(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var body struct {
		PauseOriginal *bool `json:"pauseOriginal"`
		// Asked says that a terminal's question asked about the original: where
		// it says nothing else, the original is paused, as the page's tick is
		// set.
		Asked *bool `json:"asked"`
	}
	if r.ContentLength != 0 {
		if err := automationBody(w, r, mostAutomationBody, &body); err != nil {
			automationFailed(w, err)
			return
		}
	}
	if body.Asked != nil && *body.Asked && body.PauseOriginal == nil {
		yes := true
		body.PauseOriginal = &yes
	}
	world := a.automationInstallation(r.Context())
	// Where it was copied from, which never changes: the two are held in the
	// order of their names, so that two resumes never wait for each other.
	var from string
	if err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		from = row.CopiedFrom
		return err
	}); err != nil {
		automationFailed(w, err)
		return
	}
	var stay []namedOne
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		// Every automation this may change is locked first: the two, and those
		// the original paused, whose pauses may go over to the copy.
		names := []string{name}
		if from != "" {
			paused, err := tx.PausedByAutomation(from)
			if err != nil {
				return err
			}
			names = append(names, from)
			for _, p := range paused {
				names = append(names, p.Name)
			}
		}
		if err := tx.Lock(names); err != nil {
			return err
		}
		if err := stillSeen(r, func() (string, error) {
			_, seen, err := resumeAsked(tx, name, world)
			return seen, err
		}); err != nil {
			return err
		}
		row, err := tx.Get(name)
		switch {
		case err != nil:
			return err
		case row.RemovedAt != nil:
			return refusing(http.StatusConflict, "removed")
		case !a.cfg.AutomationsEnabled:
			return refusing(http.StatusConflict, "automations-off")
		case from != "" && row.ResumedAt != nil && body.PauseOriginal != nil:
			// Another admin answered the question.
			return changedMeanwhile(row.ResumedBy, row.ResumedAt)
		}
		if from != "" && row.ResumedAt == nil && row.LastNumber > 0 {
			if stay, err = a.firstResume(tx, row, world, body.PauseOriginal, callerName(r)); err != nil {
				return err
			}
		}
		return tx.Resume(name)
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerAutomation(w, r, name, http.StatusOK, func(doc *automationDoc) { doc.PausedByOriginal = stay })
}

// isOriginalOf says that original is the one the copy was made of, and not one
// made under its name after it was removed.
func isOriginalOf(original, copied store.Automation) bool {
	return !original.CreatedAt.After(copied.CreatedAt)
}

// firstResume is a copy's first resume: with the tick the original has an
// admin's pause in the same step, so that one of the two is on and not both.
// Where the original is off after it, by that tick or anyway, what it paused is
// the copy's to lift where it can; stay is what it can't.
func (a *API) firstResume(tx *store.AutomationTx, row store.Automation, world automationWorld, pauseOriginal *bool,
	by string) (stay []namedOne, err error) {
	copied, err := automationViewOf(tx, row, nil, world)
	if err != nil {
		return nil, err
	}
	// A copy that waits wouldn't go on, and its original might be paused.
	if copied.state() == "waiting" {
		return nil, refusing(http.StatusConflict, "not-approved")
	}
	of, err := findOriginal(tx, row, world)
	if err != nil {
		return nil, err
	}
	now, off := a.clock(), true
	if of.asks {
		switch {
		case pauseOriginal == nil:
			paused, err := pausedBy(tx, row.CopiedFrom, row.Name, nil)
			if err != nil {
				return nil, err
			}
			return nil, refusing(http.StatusConflict, "copy-asks",
				"original", namedOne{row.CopiedFrom, of.title},
				"copy", namedOne{row.Name, copied.line(nil).Title},
				"paused", paused,
				// No automation answers a decision point yet.
				"points", []string{})
		case *pauseOriginal:
			if err := tx.Pause(store.AutomationPause{Name: row.CopiedFrom, Kind: "admin", Who: by, At: now}); err != nil {
				return nil, err
			}
		default:
			off = false
		}
	}
	switch {
	case !off:
	case handsOver(copied.def):
		err = tx.HandPauses(row.CopiedFrom, row.Name, of.before)
	default:
		stay, err = pausedBy(tx, row.CopiedFrom, row.Name, of.before)
	}
	if err != nil {
		return nil, err
	}
	return stay, tx.MarkResumed(row.Name, by, now)
}

// copyOriginal is what a copy's first resume finds of where it was copied from.
type copyOriginal struct {
	// asks: it is to be asked whether the original is paused, which title names.
	asks  bool
	title string
	// before is set where another has the original's name since: what that one
	// paused is its own, and none of the original's.
	before *time.Time
}

func findOriginal(tx *store.AutomationTx, row store.Automation, world automationWorld) (out copyOriginal, err error) {
	original, err := tx.Get(row.CopiedFrom)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	if !isOriginalOf(original, row) {
		out.before = &original.CreatedAt
		return out, nil
	}
	pauses, err := tx.Pauses(original.Name)
	if err != nil {
		return out, err
	}
	theirs, err := automationViewOf(tx, original, pauses, world)
	if err != nil {
		return out, err
	}
	// The question is asked unless the original can't go on beside the copy: an
	// admin holds it, it is removed or it has no approval. One that only waits,
	// for a command declared otherwise, would.
	out.asks = original.RemovedAt == nil && theirs.approval != nil &&
		!slices.ContainsFunc(pauses, func(p store.AutomationPause) bool { return p.Kind == "admin" })
	out.title = theirs.line(nil).Title
	return out, nil
}

// pausedBy are the automations the original paused, but the copy itself; with
// before, those it paused until then.
func pausedBy(tx *store.AutomationTx, original, but string, before *time.Time) ([]namedOne, error) {
	set, err := tx.PausedByAutomation(original)
	if err != nil {
		return nil, err
	}
	rows, err := tx.All()
	if err != nil {
		return nil, err
	}
	out := []namedOne{}
	for _, p := range set {
		i := slices.IndexFunc(rows, func(row store.Automation) bool { return row.Name == p.Name })
		if p.Name != but && i >= 0 && (before == nil || p.At.Before(*before)) {
			out = append(out, namedOne{p.Name, rows[i].Title})
		}
	}
	return out, nil
}

// handsOver says that a flow both pauses and resumes automations.
func handsOver(d flow.Definition) bool {
	calls := flow.MayDo(d, nil).Commands
	for _, name := range []string{"portal automations pause", "portal automations resume"} {
		if !slices.ContainsFunc(calls, func(c flow.Called) bool { return c.Name == name }) {
			return false
		}
	}
	return true
}

// ─── parameters ──────────────────────────────────────────────────────────────

// parameterDefs are a definition's parameters by their names.
func parameterDefs(d flow.Definition) map[string]flow.M {
	out := map[string]flow.M{}
	list, _ := d["parameters"].([]any)
	for _, x := range list {
		p, _ := x.(flow.M)
		name, _ := p["name"].(string)
		out[name] = p
	}
	return out
}

// pruneParameters drops the values a new version doesn't keep, those whose
// parameter is gone or has another type or range, and names those that went
// back to their defaults.
func pruneParameters(tx *store.AutomationTx, row store.Automation, d flow.Definition) error {
	defs, values := parameterDefs(d), keptValues(row.Parameters)
	back := slices.DeleteFunc(slices.Clone(row.BackToDefault), func(name string) bool { _, ok := defs[name]; return !ok })
	dropped := false
	for name, kept := range maps.Clone(values) {
		p, ok := defs[name]
		if stillSet(p, kept) {
			continue
		}
		delete(values, name)
		dropped = true
		if ok && !slices.Contains(back, name) {
			back = append(back, name)
		}
	}
	if !dropped && len(back) == len(row.BackToDefault) {
		return nil
	}
	slices.Sort(back)
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return tx.SetParameters(row.Name, string(b), back)
}

// setParameters changes the values it is given; null takes a parameter back to
// its default. A save clears what is listed as gone back to default.
func (a *API) setParameters(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Parameters map[string]any `json:"parameters"`
		// Set is what a terminal sets instead, name=value once for each, and
		// Default the names it takes back to their defaults.
		Set     []string `json:"set"`
		Default []string `json:"default"`
	}
	err := automationBody(w, r, mostAutomationBody, &body)
	typed := body.Set != nil || body.Default != nil
	if err == nil && typed && body.Parameters != nil {
		err = refusing(http.StatusBadRequest, "body")
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	world := a.automationInstallation(r.Context())
	a.changeAutomation(w, r, func(tx *store.AutomationTx, row store.Automation) error {
		v, err := settable(tx, row, world)
		if err != nil {
			return err
		}
		if err := stillSeen(r, func() (string, error) { return seenSet(tx, row.Name, world) }); err != nil {
			return err
		}
		given := body.Parameters
		if typed {
			if given, err = typedValues(v.def, body.Set, body.Default); err != nil {
				return err
			}
		}
		values, err := newValues(v.def, row.Parameters, given)
		if err != nil {
			return err
		}
		b, err := json.Marshal(values)
		if err != nil {
			return err
		}
		return tx.SetParameters(row.Name, string(b), nil)
	})
}

// settable is an automation whose parameters can be set.
func settable(tx *store.AutomationTx, row store.Automation, world automationWorld) (automationView, error) {
	if row.RemovedAt != nil {
		return automationView{}, refusing(http.StatusConflict, "removed")
	}
	v, err := automationViewOf(tx, row, nil, world)
	// Which parameters a version that can't be read has can't be told, and the
	// values are kept as they are.
	if err == nil && v.fault != nil {
		err = refusing(http.StatusUnprocessableEntity, "fault", "line", v.fault.Line, "code", v.fault.Code)
	}
	return v, err
}

// newValues are the values kept of a definition's parameters once those given
// are set: null takes one back to its default.
func newValues(d flow.Definition, kept string, given map[string]any) (map[string]keptValue, error) {
	defs, values := parameterDefs(d), keptValues(kept)
	maps.DeleteFunc(values, func(name string, kept keptValue) bool {
		return !stillSet(defs[name], kept)
	})
	for _, name := range slices.Sorted(maps.Keys(given)) {
		p, value := defs[name], given[name]
		switch {
		case p == nil:
			return nil, refusing(http.StatusBadRequest, "no-parameter", "parameter", clip(name, 64))
		case value == nil:
			delete(values, name)
		case !flow.MayBeSet(p, value):
			return nil, refusing(http.StatusBadRequest, "value", "parameter", name, "least", p["least"], "most", p["most"])
		default:
			values[name] = keptValue{Value: value, Shape: parameterShape(p)}
		}
	}
	return values, nil
}

// ─── copy ────────────────────────────────────────────────────────────────────

// copyAutomation makes one of the installation's own of another: its
// definition and its parameters' values as they are, as a draft.
func (a *API) copyAutomation(w http.ResponseWriter, r *http.Request) {
	source := chi.URLParam(r, "name")
	var body struct {
		Title string `json:"title"`
		Key   string `json:"key"`
	}
	if err := automationBody(w, r, mostAutomationBody, &body); err != nil {
		automationFailed(w, err)
		return
	}
	name, err := newAutomation(body.Title, body.Key)
	if err != nil {
		automationFailed(w, err)
		return
	}
	err = a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(source)
		if err != nil {
			return err
		}
		if row.RemovedAt != nil {
			return refusing(http.StatusConflict, "removed")
		}
		if err := stillSeen(r, func() (string, error) { return seenCopy(tx, source) }); err != nil {
			return err
		}
		// The version that runs, else the newest, else the draft.
		number := row.LastNumber
		approval, err := tx.Approval(source)
		if err != nil {
			return err
		}
		if approval != nil {
			number = approval.Number
		}
		var from string
		switch {
		case number > 0:
			v, err := tx.Version(source, number)
			if err != nil {
				return err
			}
			from = v.Code
		case row.Draft != nil:
			from = *row.Draft
		default:
			return refusing(http.StatusConflict, "no-draft")
		}
		d, _, err := flow.Parse(from)
		if fault, ok := faultOf(err); ok {
			return refusing(http.StatusUnprocessableEntity, "fault", "line", fault.Line, "code", fault.Code)
		} else if err != nil {
			return err
		}
		d["title"] = body.Title
		delete(d, "titles")
		code := flow.Write(d)
		now, by := a.clock(), callerName(r)
		return tx.Create(store.Automation{Name: name, Origin: "own", Title: body.Title, Draft: &code, DraftBy: by, DraftAt: &now,
			CreatedBy: by, CreatedAt: now, CopiedFrom: source, CopiedVersion: number, Parameters: row.Parameters})
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerAutomation(w, r, name, http.StatusCreated)
}
