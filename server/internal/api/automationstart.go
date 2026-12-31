package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A run started by hand and stopped (sections What starts a run, The switch and
// The automations' interface). The run is made as a schedule's start makes it:
// what may start is looked at in the change that writes the run, under the
// automation's row, so that a pause, a withdrawal, a removal or a new approval
// is either before it and refuses it, or after it and finds the run.

// startReading is how long the commands' declarations may take before a start.
const startReading = 5 * time.Second

// startBody names the start, where several start by hand, and what it takes:
// input by the takes' names, or set as a terminal gives it, name=value each.
type startBody struct {
	Start string                     `json:"start"`
	Input map[string]json.RawMessage `json:"input"`
	Set   []string                   `json:"set"`
}

func (a *API) startAutomation(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var body startBody
	if r.ContentLength != 0 {
		if err := automationBody(w, r, mostAutomationBody, &body); err != nil {
			automationFailed(w, err)
			return
		}
	}
	// What the commands declare now is read before the automation is held.
	reading, cancel := context.WithTimeout(r.Context(), startReading)
	world := a.callWorld(reading)
	cancel()
	var asked runner.Asked
	var id string
	var over bool
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		if row.RemovedAt != nil {
			return refusing(http.StatusConflict, "removed")
		}
		approval, p, err := tx.StandingApproval(name)
		if err != nil {
			return err
		}
		if approval == 0 {
			return refusing(http.StatusConflict, "not-approved")
		}
		v, err := tx.Version(name, p.Number)
		if err != nil {
			return err
		}
		d, _, err := flow.Parse(v.Code)
		if fault, ok := faultOf(err); ok {
			return refusing(http.StatusUnprocessableEntity, "fault", "line", fault.Line, "code", fault.Code)
		} else if err != nil {
			return err
		}
		// One whose command is declared otherwise waits for its approval.
		if changed := world.changedCommands(p.Declared, d); len(changed) > 0 {
			names := []string{}
			for _, c := range changed {
				names = append(names, c.Command)
			}
			return refusing(http.StatusConflict, "not-approved", "commands", names)
		}
		if !a.cfg.AutomationsEnabled {
			return refusing(http.StatusConflict, "automations-off")
		}
		pauses, err := tx.Pauses(name)
		if err != nil {
			return err
		}
		if len(pauses) > 0 {
			return refusing(http.StatusConflict, "paused")
		}
		start, err := handStart(d, body.Start)
		if err != nil {
			return err
		}
		input, err := startInput(start, body)
		if err != nil {
			return err
		}
		startID, _ := start["id"].(string)
		asked = runner.Asked{Automation: name, Approval: approval, Version: p.Number, Code: v.Code, Declared: p.Declared, Def: d,
			Start: startID, By: callerName(r), Input: input, Settings: settingsOf(d, row.Parameters)}
		id, over, err = runner.Begin(tx, asked)
		return err
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	runner.Began(asked, id, over)
	a.wakeRunner()
	a.answerRun(w, r, id, http.StatusCreated, true)
}

// handStart is the start a press means: the one there is, or the one named.
func handStart(d flow.Definition, named string) (flow.M, error) {
	starts := runner.Starts(d, runner.ByHand)
	if len(starts) == 0 {
		return nil, refusing(http.StatusConflict, "no-hand-start")
	}
	if named == "" {
		if len(starts) == 1 {
			return starts[0], nil
		}
		list := []map[string]any{}
		for _, s := range starts {
			title, _ := s["title"].(string)
			list = append(list, map[string]any{"id": s["id"], "title": title})
		}
		return nil, refusing(http.StatusBadRequest, "start-needed", "starts", list)
	}
	for _, s := range starts {
		if s["id"] == named {
			return s, nil
		}
	}
	return nil, refusing(http.StatusBadRequest, "no-start", "start", clip(named, 64))
}

// startInput is what a start is given (runner.Taken), or the refusal of what is
// wrong with it.
func startInput(start flow.M, body startBody) (map[string]any, error) {
	given := body.Input
	if body.Set != nil {
		takes := map[string]flow.M{}
		for _, take := range runner.TakesOf(start) {
			name, _ := take["name"].(string)
			takes[name] = take
		}
		var err error
		if given, err = setInput(takes, body); err != nil {
			return nil, err
		}
	}
	out, err := runner.Taken(start, given)
	var fault *runner.TakeFault
	if !errors.As(err, &fault) {
		return out, err
	}
	switch fault.Why {
	case runner.TakeUnknown:
		return nil, refusing(http.StatusBadRequest, "not-declared", "input", clip(fault.Input, 64))
	case runner.TakeMissing:
		return nil, refusing(http.StatusBadRequest, "value-missing", "input", fault.Input)
	}
	return nil, takeRefused(fault.Take, fault.Input)
}

func takeRefused(take flow.M, name string) *automationRefusal {
	return refusing(http.StatusBadRequest, "value", "input", name, "least", take["least"], "most", take["most"])
}

// setInput reads name=value, each value as its take's type says.
func setInput(takes map[string]flow.M, body startBody) (map[string]json.RawMessage, error) {
	if body.Input != nil {
		return nil, refusing(http.StatusBadRequest, "body")
	}
	out := map[string]json.RawMessage{}
	for _, s := range body.Set {
		name, value, ok := strings.Cut(s, "=")
		if _, twice := out[name]; !ok || twice {
			return nil, refusing(http.StatusBadRequest, "body")
		}
		out[name] = jsonValue(value)
		switch takes[name]["type"] {
		case "int", "percent":
			if _, err := strconv.ParseInt(value, 10, 64); err == nil {
				out[name] = jsonValue(json.Number(value))
			}
		case "bool":
			if value == "true" || value == "false" {
				out[name] = json.RawMessage(value)
			}
		}
	}
	return out, nil
}

// stopRun keeps that an admin stopped a run, which ends as whoever holds it
// sees that. A second stop changes nothing.
func (a *API) stopRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	going, err := a.autos.StopRun(r.Context(), id, callerName(r))
	if errors.Is(err, store.ErrNotFound) {
		a.stopTest(w, r, id)
		return
	}
	if err != nil {
		automationFailed(w, noRun(err))
		return
	}
	if !going {
		run, _, _, err := a.autos.AutomationRun(r.Context(), id)
		if err != nil {
			automationFailed(w, noRun(err))
			return
		}
		automationFailed(w, refusing(http.StatusConflict, "run-ended", "state", run.State, "reason", run.Reason))
		return
	}
	// A runner looks at what was said of its runs every few seconds: this one
	// looks now.
	if loop := a.loop.Load(); loop != nil {
		loop.Heed()
	}
	a.answerRun(w, r, id, http.StatusOK, true)
}

// wakeRunner has this portal-api's runner look now; another one looks within
// seconds.
func (a *API) wakeRunner() {
	if loop := a.loop.Load(); loop != nil {
		loop.Wake()
	}
}
