package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A run that failed is run again from a step (section Running it again from a
// step). It is an admin's act: no command says it, so no automation's pass is
// taken for it. A look says what it comes to and changes nothing, and the press
// is held to what the look told.

// Which version a run again goes on by: the one it had, or the one approved now.
const (
	itsOwnVersion = "its-own"
	versionNow    = "now"
)

// againBody is a press. Told is what the look answered, which it has to name
// where the look told of anything, and Unknown says yes to its repeated calls.
type againBody struct {
	Step    string `json:"step"`
	Version string `json:"version"`
	Unknown bool   `json:"unknown"`
	Told    string `json:"told"`
}

// againView is what a run again comes to.
type againView struct {
	Run        string `json:"run"`
	Automation string `json:"automation"`
	Version    int    `json:"version"`
	// Step is where it goes on, Path the time it began, and Inside where in it.
	// Steps are those it can go on from, the first first.
	Step   string   `json:"step"`
	Path   string   `json:"path"`
	Inside []string `json:"inside,omitempty"`
	// InsideTotal is how many places inside there are, of which Inside names the
	// first hundred.
	InsideTotal int      `json:"insideTotal,omitempty"`
	Steps       []string `json:"steps"`
	// Repeated are the calls it makes once more that may have been done, or were,
	// and Missing the values its steps name that aren't there, or those of a run
	// inside it.
	Repeated []repeatedView   `json:"repeated"`
	Missing  []runner.Missing `json:"missing"`
	Told     string           `json:"told"`
	// Beside is a run about the same title or extra that goes on now.
	Beside *besideView `json:"beside,omitempty"`
}

type besideView struct {
	ID    string `json:"id"`
	State string `json:"state"`
	At    string `json:"at"`
}

type repeatedView struct {
	Run        string `json:"run"`
	Automation string `json:"automation"`
	Path       string `json:"path"`
	Command    string `json:"command,omitempty"`
	Key        string `json:"key,omitempty"`
	At         string `json:"at"`
	// Result is "unknown", or "done" of one that was answered.
	Result string `json:"result"`
	// Cleared: in place of all the calls of that run, which are not known any more
	// as its log is gone. Path is of the step it was inside, At when it began.
	Cleared bool `json:"cleared,omitempty"`
}

func againViewOf(p *runner.RunAgain) againView {
	v := againView{Run: p.Old.ID, Automation: p.Old.Automation, Version: p.Version, Step: p.Step, Path: p.Path, Inside: p.Inside, InsideTotal: p.InsideTotal, Steps: p.Steps,
		Repeated: []repeatedView{}, Missing: p.Missing, Told: p.Told}
	if v.Missing == nil {
		v.Missing = []runner.Missing{}
	}
	if b := p.Beside; b != nil {
		v.Beside = &besideView{ID: b.ID, State: b.State, At: stamp(b.At)}
	}
	for _, c := range p.Repeated {
		result := "unknown"
		if c.Known {
			result = "done"
		}
		key := c.Key
		if c.Cleared {
			key = "" // it is of no call
		}
		v.Repeated = append(v.Repeated, repeatedView{Run: c.Run, Automation: c.Automation, Path: c.Path, Command: c.Command, Key: key,
			At: stamp(c.At), Result: result, Cleared: c.Cleared})
	}
	return v
}

// planAgain is what a run again comes to now, or the refusal that says why there
// is none.
func (a *API) planAgain(r *http.Request, id, step, version string) (*runner.RunAgain, error) {
	from := runner.AgainFrom{Run: id, Step: step}
	switch version {
	case "", itsOwnVersion:
	case versionNow:
		from.Now = func(ctx context.Context, name string) (*runner.Target, error) {
			return runner.Standing(ctx, a.autos, settingsOf, name)
		}
	default:
		return nil, refusing(http.StatusBadRequest, "body")
	}
	// What the commands declare now is read before anything is looked at.
	reading, cancel := context.WithTimeout(r.Context(), startReading)
	world := a.callWorld(reading)
	cancel()
	plan, err := runner.PlanAgain(r.Context(), a.autos, from)
	if err != nil {
		return nil, a.noAgain(r.Context(), id, err)
	}
	if changed := world.changedCommands(plan.Declared, plan.Def); len(changed) > 0 {
		names := []string{}
		for _, c := range changed {
			names = append(names, c.Command)
		}
		return nil, refusing(http.StatusConflict, "not-approved", "commands", names)
	}
	return plan, nil
}

// noAgain is the refusal of a run that is not run again.
func (a *API) noAgain(ctx context.Context, id string, err error) error {
	var no *runner.NoAgain
	switch {
	case errors.Is(err, store.ErrRunAgain):
		// Another press was first: say whose it is.
		by, ok, reading := a.autos.RanAgain(ctx, id)
		if reading != nil {
			return reading
		}
		if !ok {
			return refusing(http.StatusConflict, "changed") // and is stopped by now
		}
		no = &runner.NoAgain{Code: "run-again", By: by}
	case errors.Is(err, store.ErrTextGone):
		no = &runner.NoAgain{Code: "log-gone"}
	case !errors.As(err, &no):
		return noRun(err)
	}
	switch no.Code {
	case "not-failed":
		return refusing(http.StatusConflict, no.Code, "state", no.State)
	case "run-again":
		return refusing(http.StatusConflict, no.Code, "run", no.By.ID, "state", no.By.State, "by", no.By.By, "at", stamp(no.By.At))
	case "no-step":
		return refusing(http.StatusConflict, no.Code, "step", clip(no.Step, 64))
	}
	return refusing(http.StatusConflict, no.Code)
}

// lookAgain says what a run again would come to.
func (a *API) lookAgain(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// A terminal's question says so: it is answered in rows, with the version
	// chosen where none is named (automationchanging.go).
	if q.Has("choose") {
		a.chooseAgain(w, r, chi.URLParam(r, "id"))
		return
	}
	plan, err := a.planAgain(r, chi.URLParam(r, "id"), q.Get("step"), q.Get("version"))
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, againViewOf(plan))
}

// runAgain begins it.
func (a *API) runAgain(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body againBody
	if r.ContentLength != 0 {
		if err := automationBody(w, r, mostAutomationBody, &body); err != nil {
			automationFailed(w, err)
			return
		}
	}
	next, err := a.beginAgain(r, id, body)
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.wakeRunner()
	a.answerRun(w, r, next, http.StatusCreated, true)
}

func (a *API) beginAgain(r *http.Request, id string, body againBody) (next string, err error) {
	if !a.cfg.AutomationsEnabled {
		return "", refusing(http.StatusConflict, "automations-off")
	}
	plan, err := a.planAgain(r, id, body.Step, body.Version)
	if err != nil {
		return "", err
	}
	tells := len(plan.Repeated) > 0 || len(plan.Missing) > 0
	switch {
	case body.Told != "" && body.Told != plan.Told:
		return "", refusing(http.StatusConflict, "changed", "now", againViewOf(plan))
	case body.Told == "" && tells, len(plan.Repeated) > 0 && !body.Unknown:
		return "", refusing(http.StatusConflict, "not-told", "now", againViewOf(plan))
	}
	who := callerName(r)
	if err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		if next, err = plan.Write(tx, who, nil); err != nil {
			return err
		}
		return plan.May(tx)
	}); err != nil {
		var no *automationRefusal
		if errors.Is(err, store.ErrRestored) || errors.As(err, &no) {
			return "", err
		}
		return "", a.noAgain(r.Context(), id, err)
	}
	plan.Began(next, who)
	return next, nil
}
