package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
)

// Alerts.
//
// portal-api raises the platform's five alerts from the status of its
// resource, which it reads as itself every 60 seconds (package alerts). The
// settings are spec.alerts, which the alerts page writes; the resource holds
// no defaults, and portal-api applies them.
//
// Each section of the status an alert needs is read on its own, so that one
// this portal cannot read costs that alert and nothing else.

// ErrAlertsUnknown: the cluster does not know alert settings — the resource's
// schema has no spec.alerts, as under an operator from before them — so a
// write of them would save nothing. SetAlerts wraps it with the cluster's
// words.
var ErrAlertsUnknown = errors.New("the cluster does not know spec.alerts")

// AlertSpec is spec.alerts as the resource holds it: nil for a setting left
// out.
type AlertSpec struct {
	PartNotReadyMinutes *int  `json:"partNotReadyMinutes,omitempty"`
	VolumeFullPercent   *int  `json:"volumeFullPercent,omitempty"`
	CertificateDays     *int  `json:"certificateDays,omitempty"`
	BackupAgeDays       *int  `json:"backupAgeDays,omitempty"`
	Mail                *bool `json:"mail,omitempty"`
}

// Settings are the settings with their defaults applied.
func (s AlertSpec) Settings() alerts.Settings {
	out := alerts.Settings{
		PartNotReadyMinutes: alerts.PartNotReadyMinutes.Of(s.PartNotReadyMinutes),
		VolumeFullPercent:   alerts.VolumeFullPercent.Of(s.VolumeFullPercent),
		CertificateDays:     alerts.CertificateDays.Of(s.CertificateDays),
		BackupAgeDays:       alerts.BackupAgeDays.Of(s.BackupAgeDays),
		Mail:                true,
	}
	if s.Mail != nil {
		out.Mail = *s.Mail
	}
	return out
}

// AlertStatus is the platform's resource as the alerts read it.
type AlertStatus struct {
	// Resource and Generation are the resource's name and its spec's
	// generation.
	Resource   string
	Generation int64
	// Spec is spec.alerts; empty where the resource has none, or one this
	// portal cannot read.
	Spec AlertSpec
	// Facts are what the status says.
	Facts alerts.Facts
}

// alertCR is the resource as the alerts read it: what they need of the spec,
// and each section of the status raw.
type alertCR struct {
	Metadata struct {
		Name              string    `json:"name"`
		Generation        int64     `json:"generation"`
		CreationTimestamp time.Time `json:"creationTimestamp"`
	} `json:"metadata"`
	Spec struct {
		TLS    json.RawMessage `json:"tls"`
		Alerts json.RawMessage `json:"alerts"`
		Backup struct {
			Enabled *bool `json:"enabled"`
		} `json:"backup"`
		Databases struct {
			Mode string `json:"mode"`
		} `json:"databases"`
	} `json:"spec"`
	Status struct {
		Phase          string          `json:"phase"`
		CurrentVersion string          `json:"currentVersion"`
		Components     json.RawMessage `json:"components"`
		Certificate    json.RawMessage `json:"certificate"`
		Verification   json.RawMessage `json:"verification"`
		Backup         json.RawMessage `json:"backup"`
		Storage        json.RawMessage `json:"storage"`
		Conditions     json.RawMessage `json:"conditions"`
		Controller     json.RawMessage `json:"controller"`
	} `json:"status"`
}

// AlertStatus reads the platform's resource — the first Zaentrum in the
// namespace — as the alerts read it. ErrNoResource when there is none to
// read; any other error is the cluster's. Whether the operator says since
// when a part is not ready is not read here: AlertsKnown learns it.
func (s *Service) AlertStatus(ctx context.Context) (*AlertStatus, error) {
	if !s.k8s.InCluster() {
		return nil, ErrNoResource
	}
	raw, err := s.k8s.GetResourceList(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural)
	switch {
	case k8s.IsNotFound(err):
		return nil, ErrNoResource
	case err != nil:
		return nil, err
	}
	var list struct {
		Items []alertCR `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("decode the Zaentrum resources: %w", err)
	}
	if len(list.Items) == 0 {
		return nil, ErrNoResource
	}
	cr := list.Items[0]
	out := &AlertStatus{Resource: cr.Metadata.Name, Generation: cr.Metadata.Generation}
	if !isNull(cr.Spec.Alerts) {
		var spec AlertSpec
		if json.Unmarshal(cr.Spec.Alerts, &spec) == nil {
			out.Spec = spec
		}
	}
	out.Facts = factsOf(cr)
	return out, nil
}

// factsOf reads each section of the status an alert needs on its own: one
// that cannot be read is named in Unread, by the alerts that need it.
func factsOf(cr alertCR) alerts.Facts {
	f := alerts.Facts{
		Created:    cr.Metadata.CreationTimestamp,
		Phase:      strings.TrimSpace(cr.Status.Phase),
		Version:    strings.TrimSpace(cr.Status.CurrentVersion),
		TLS:        !isNull(cr.Spec.TLS),
		External:   cr.Spec.Databases.Mode == "external",
		BackupsOff: cr.Spec.Backup.Enabled != nil && !*cr.Spec.Backup.Enabled,
		Unread:     map[string]bool{},
	}
	var controller struct {
		Image   string `json:"image"`
		Version string `json:"version"`
	}
	if readSection(cr.Status.Controller, &controller) {
		f.ControllerVersion, f.ControllerImage = strings.TrimSpace(controller.Version), strings.TrimSpace(controller.Image)
	}
	unread := func(kinds ...string) {
		for _, k := range kinds {
			f.Unread[k] = true
		}
	}

	var conds []struct {
		Type               string     `json:"type"`
		Status             string     `json:"status"`
		Reason             string     `json:"reason"`
		LastTransitionTime *time.Time `json:"lastTransitionTime"`
	}
	if !readSection(cr.Status.Conditions, &conds) {
		unread(alerts.NoGoodBackup, alerts.UpdateFailed)
	}
	for _, c := range conds {
		cond := &alerts.Condition{Status: c.Status, Reason: c.Reason, Since: c.LastTransitionTime}
		switch c.Type {
		case "Ready":
			f.Ready = cond
		case "Backup":
			f.Backup = cond
		}
	}

	var comps []struct {
		Name          string     `json:"name"`
		Ready         bool       `json:"ready"`
		NotReadySince *time.Time `json:"notReadySince"`
		Stalled       bool       `json:"stalled"`
	}
	if readSection(cr.Status.Components, &comps) {
		for _, c := range comps {
			f.Parts = append(f.Parts, alerts.Part{Name: c.Name, Ready: c.Ready, NotReadySince: c.NotReadySince, Stalled: c.Stalled})
		}
	} else {
		unread(alerts.PartNotReady, alerts.UpdateFailed)
	}

	var cert struct {
		NotAfter *time.Time `json:"notAfter"`
	}
	if readSection(cr.Status.Certificate, &cert) {
		f.NotAfter = cert.NotAfter
	} else {
		unread(alerts.CertificateEnds)
	}

	var backup struct {
		LastSuccess *time.Time `json:"lastSuccess"`
		LastFailure *time.Time `json:"lastFailure"`
	}
	if readSection(cr.Status.Backup, &backup) {
		f.LastSuccess, f.LastFailure = backup.LastSuccess, backup.LastFailure
	} else {
		unread(alerts.NoGoodBackup)
	}

	var storage struct {
		Volumes []struct {
			Name       string     `json:"name"`
			SizeBytes  *int64     `json:"sizeBytes"`
			FreeBytes  *int64     `json:"freeBytes"`
			Filesystem string     `json:"filesystem"`
			MeasuredAt *time.Time `json:"measuredAt"`
		} `json:"volumes"`
	}
	if readSection(cr.Status.Storage, &storage) {
		f.Measured = !isNull(cr.Status.Storage)
		for _, v := range storage.Volumes {
			f.Volumes = append(f.Volumes, alerts.Volume{Name: v.Name, Size: v.SizeBytes, Free: v.FreeBytes,
				Filesystem: strings.TrimSpace(v.Filesystem), MeasuredAt: v.MeasuredAt})
		}
	} else {
		unread(alerts.VolumeFull)
	}

	var run struct {
		Result    string `json:"result"`
		Trigger   string `json:"trigger"`
		Version   string `json:"version"`
		StartedAt string `json:"startedAt"`
		Passed    int    `json:"passed"`
		Failed    int    `json:"failed"`
		Warned    int    `json:"warned"`
		Skipped   int    `json:"skipped"`
		Checks    []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if readSection(cr.Status.Verification, &run) {
		if result := strings.TrimSpace(run.Result); result != "" {
			ch := &alerts.Check{Result: result, Trigger: strings.TrimSpace(run.Trigger), Version: strings.TrimSpace(run.Version),
				Started: strings.TrimSpace(run.StartedAt), Failed: run.Failed, Total: run.Passed + run.Failed + run.Warned + run.Skipped}
			if n := len(run.Checks); n > ch.Total {
				ch.Total = n
			}
			for _, c := range run.Checks {
				if c.Status == "fail" {
					ch.FailedChecks = append(ch.FailedChecks, c.Name)
				}
			}
			f.Check = ch
		}
	} else {
		unread(alerts.UpdateFailed)
	}
	return f
}

// readSection reads one section of the status into v; true where it is
// absent, which leaves v as it is.
func readSection(raw json.RawMessage, v any) bool {
	if isNull(raw) {
		return true
	}
	return json.Unmarshal(raw, v) == nil
}

// AlertsKnown learns whether the cluster knows spec.alerts: whether the
// operator is one that says since when a part is not ready and when the
// platform's certificate ends, which came with them (R.C6). It asks the
// apiserver to check a write of spec.alerts, validated strictly, in a dry run
// that writes nothing. An error is the cluster's: it could not be learned.
func (s *Service) AlertsKnown(ctx context.Context, st *AlertStatus) (bool, error) {
	probe := alerts.PartNotReadyMinutes.Of(st.Spec.PartNotReadyMinutes)
	_, err := s.SetAlerts(ctx, st.Resource, map[string]any{alerts.PartNotReadyMinutes.Field: probe}, true)
	switch {
	case errors.Is(err, ErrAlertsUnknown):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// SetAlerts writes spec.alerts of the resource named with a JSON merge patch:
// every field of spec is set, a nil one removed, one left out kept as it is.
// It answers the generation the write made. A dry run checks the patch and
// writes nothing.
//
// The write validates strictly, as SetMail's does: ErrAlertsUnknown, with the
// apiserver's words, where the schema has no spec.alerts — and for an answer
// that holds none, from an apiserver that does not validate strictly.
func (s *Service) SetAlerts(ctx context.Context, resource string, spec map[string]any, dryRun bool) (int64, error) {
	if err := validName(resource); err != nil {
		return 0, err
	}
	patch, err := json.Marshal(map[string]any{"spec": map[string]any{"alerts": spec}})
	if err != nil {
		return 0, err
	}
	raw, err := s.k8s.PatchResourceStrict(ctx, s.cfg.OperatorGroup, s.cfg.OperatorVersion, s.cfg.OperatorPlural, resource, patch, dryRun)
	if fields, words := k8s.UnknownFields(err); slices.ContainsFunc(fields, func(f string) bool {
		return f == "spec.alerts" || strings.HasPrefix(f, "spec.alerts.")
	}) {
		return 0, fmt.Errorf("%w: %s", ErrAlertsUnknown, words)
	}
	if err != nil {
		return 0, err
	}
	var cr struct {
		Metadata struct {
			Generation int64 `json:"generation"`
		} `json:"metadata"`
		Spec struct {
			Alerts json.RawMessage `json:"alerts"`
		} `json:"spec"`
	}
	if json.Unmarshal(raw, &cr) != nil {
		// The write landed when the answer is unreadable; a caller that
		// retried would write it twice.
		return 0, nil
	}
	if a := bytes.TrimSpace(cr.Spec.Alerts); len(a) == 0 || a[0] != '{' {
		return 0, fmt.Errorf("%w: the apiserver answered the write without spec.alerts", ErrAlertsUnknown)
	}
	return cr.Metadata.Generation, nil
}
