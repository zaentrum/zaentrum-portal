package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// PATCH /automations/settings writes spec.automations of the platform's
// resource: the runner's switch and how long runs are kept. The operator hands
// them to portal-api and starts it again.

// automationSettingsBody is what it takes, each field as it came, so that a
// value of the wrong kind is refused with its field's code. A field that is
// not one of these, the free-space floor's too, is refused.
type automationSettingsBody struct {
	Enabled      json.RawMessage `json:"enabled"`
	RunsKeptDays json.RawMessage `json:"runsKeptDays"`
}

// spec is spec.automations as the merge patch writes it: what is left out is
// kept.
func (b automationSettingsBody) spec() (map[string]any, error) {
	spec := map[string]any{}
	if !leftOut(b.Enabled) {
		var on bool
		if json.Unmarshal(b.Enabled, &on) != nil {
			return nil, refusing(http.StatusBadRequest, "enabled")
		}
		spec["enabled"] = on
	}
	if !leftOut(b.RunsKeptDays) {
		n, ok := wholeNumber(b.RunsKeptDays)
		if !ok || n < config.LeastRunsKeptDays || n > config.MostRunsKeptDays {
			return nil, refusing(http.StatusBadRequest, "runs-kept-days", "least", config.LeastRunsKeptDays, "most", config.MostRunsKeptDays)
		}
		spec["runsKeptDays"] = n
	}
	return spec, nil
}

func (a *API) setAutomationSettings(w http.ResponseWriter, r *http.Request) {
	var body automationSettingsBody
	if err := automationBody(w, r, mostAutomationBody, &body); err != nil {
		automationFailed(w, err)
		return
	}
	spec, err := body.spec()
	if err != nil {
		automationFailed(w, err)
		return
	}
	if a.op == nil {
		automationFailed(w, refusing(http.StatusConflict, "not-run-by-operator"))
		return
	}
	settings, err := a.op.SetAutomations(r.Context(), spec)
	if err != nil {
		log.Printf("automations: the settings were not saved: %s", clusterWords(err))
		automationFailed(w, automationWriteRefusal(err))
		return
	}
	if len(spec) > 0 {
		log.Printf("automations: %s saved the settings", requester(r))
	}
	writeJSON(w, http.StatusOK, settings)
}

// automationWriteRefusal is the refusal of a write the cluster did not take.
func automationWriteRefusal(err error) *automationRefusal {
	var said *k8s.APIError
	var unread *operator.UnreadError
	details := clusterWords(err)
	switch {
	case errors.Is(err, operator.ErrNoResource), !errors.As(err, &unread) && k8s.IsNotFound(err):
		return refusing(http.StatusConflict, "not-run-by-operator")
	case errors.Is(err, operator.ErrAutomationsUnknown):
		return refusing(http.StatusServiceUnavailable, "settings-unknown", "details", details)
	case k8s.IsForbidden(err):
		return refusing(http.StatusServiceUnavailable, "write-forbidden", "details", details)
	case errors.As(err, &said) && (said.Code == http.StatusBadRequest || said.Code == http.StatusUnprocessableEntity):
		return refusing(http.StatusUnprocessableEntity, "write-refused", "details", details)
	}
	return refusing(http.StatusBadGateway, "cluster-failed", "details", details)
}
