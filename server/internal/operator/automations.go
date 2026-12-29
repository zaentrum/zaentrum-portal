package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
)

// ErrAutomationsUnknown: the cluster does not know spec.automations, as under
// an operator from before it, so a write of it would save nothing.
var ErrAutomationsUnknown = errors.New("the cluster does not know spec.automations")

// AutomationSettings are the runner's switch and how long runs are kept, as the
// resource holds them, with the defaults where it names none.
type AutomationSettings struct {
	Enabled      bool `json:"enabled"`
	RunsKeptDays int  `json:"runsKeptDays"`
}

type automationsSpec struct {
	Enabled      *bool `json:"enabled"`
	RunsKeptDays *int  `json:"runsKeptDays"`
}

func (s automationsSpec) settings() AutomationSettings {
	out := AutomationSettings{RunsKeptDays: 90}
	if s.Enabled != nil {
		out.Enabled = *s.Enabled
	}
	if s.RunsKeptDays != nil {
		out.RunsKeptDays = *s.RunsKeptDays
	}
	return out
}

// SetAutomations writes the fields of spec.automations given into the
// platform's resource, the first Zaentrum in the namespace, with a JSON merge
// patch validated strictly, and answers the settings as they are then; with
// none given it writes nothing. ErrNoResource where there is no such resource.
func (s *Service) SetAutomations(ctx context.Context, spec map[string]any) (AutomationSettings, error) {
	var out AutomationSettings
	if !s.k8s.InCluster() {
		return out, ErrNoResource
	}
	raw, err := s.k8s.GetResourceList(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural)
	switch {
	case k8s.IsNotFound(err):
		return out, ErrNoResource
	case err != nil:
		return out, &UnreadError{err}
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Automations automationsSpec `json:"automations"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return out, &UnreadError{fmt.Errorf("decode the Zaentrum resources: %w", err)}
	}
	if len(list.Items) == 0 {
		return out, ErrNoResource
	}
	cr := list.Items[0]
	if len(spec) == 0 {
		return cr.Spec.Automations.settings(), nil
	}
	if err := validName(cr.Metadata.Name); err != nil {
		return out, err
	}
	patch, err := json.Marshal(map[string]any{"spec": map[string]any{"automations": spec}})
	if err != nil {
		return out, err
	}
	raw, err = s.k8s.PatchResourceStrict(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural, cr.Metadata.Name, patch, false)
	if fields, words := k8s.UnknownFields(err); slices.ContainsFunc(fields, func(f string) bool {
		return f == "spec.automations" || strings.HasPrefix(f, "spec.automations.")
	}) {
		return out, fmt.Errorf("%w: %s", ErrAutomationsUnknown, words)
	}
	if err != nil {
		return out, err
	}
	var written struct {
		Spec struct {
			Automations *automationsSpec `json:"automations"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &written); err != nil {
		// The write landed where the answer can't be read: a caller that
		// tried again would write it twice.
		return cr.Spec.Automations.settings(), nil
	}
	if written.Spec.Automations == nil {
		return out, fmt.Errorf("%w: the apiserver answered the write without spec.automations", ErrAutomationsUnknown)
	}
	return written.Spec.Automations.settings(), nil
}
