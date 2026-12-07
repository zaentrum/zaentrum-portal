package operator

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s/k8sfake"
)

// R.C8: the alerts read the status of the platform's resource section by
// section — one this portal cannot read costs the alert that needs it and
// nothing else — and learn whether the operator says since when a part is
// not ready from a write of spec.alerts the cluster checks and does not
// keep.
func TestRC8TheStatusIsReadOneSectionAtATime(t *testing.T) {
	s, fake := rolloutService(t)
	ctx := context.Background()
	if st, err := s.AlertStatus(ctx); st != nil || !errors.Is(err, ErrNoResource) {
		t.Fatalf("no resource: %+v, %v", st, err)
	}
	fake.Put(zaentrums, map[string]any{
		"apiVersion": "zaentrum.io/v1alpha1", "kind": "Zaentrum",
		"metadata": map[string]any{"name": "zaentrum", "generation": 3, "creationTimestamp": "2026-10-01T08:00:00Z"},
		"spec": map[string]any{"version": "1.4.0", "tls": map[string]any{"secretName": "zaentrum-tls"},
			"backup": map[string]any{"enabled": false}, "alerts": map[string]any{"volumeFullPercent": 80, "mail": false}},
	})
	fake.SetStatus(zaentrums, "zaentrum", map[string]any{
		"phase": "Degraded", "currentVersion": "1.4.0", "controller": map[string]any{"image": "registry.example.org/operator:v0.6.4", "version": "v0.6.4"},
		"components": []any{
			map[string]any{"name": "chino-api", "ready": false, "notReadySince": "2026-11-20T11:00:00Z", "stalled": true},
			map[string]any{"name": "katalog-manager", "ready": true},
		},
		// A certificate this portal cannot read.
		"certificate": map[string]any{"notAfter": "soon"},
		"backup":      map[string]any{"lastSuccess": "2026-11-19T00:00:00Z"},
		"storage": map[string]any{"volumes": []any{
			map[string]any{"name": "media", "claim": "media", "sizeBytes": 1000, "freeBytes": 50, "filesystem": "n1:abc", "measuredAt": "2026-11-20T11:30:00Z"},
		}},
		"verification": map[string]any{"result": "Failed", "trigger": "update", "version": "1.4.0", "startedAt": "2026-11-20T10:00:00Z",
			"passed": 9, "failed": 2, "warned": 1, "skipped": 0,
			"checks": []any{map[string]any{"name": "tls", "status": "fail"}, map[string]any{"name": "stream", "status": "fail"}, map[string]any{"name": "web", "status": "ok"}}},
		"conditions": []any{
			map[string]any{"type": "Ready", "status": "False", "reason": "RolloutStalled", "lastTransitionTime": "2026-11-20T11:00:00Z"},
			map[string]any{"type": "Backup", "status": "False", "reason": "Disabled", "lastTransitionTime": "2026-11-20T11:00:00Z"},
		},
	})
	st, err := s.AlertStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f := st.Facts
	if st.Resource != "zaentrum" || st.Generation != 3 || !f.Created.Equal(time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)) ||
		f.Phase != "Degraded" || f.Version != "1.4.0" || !f.TLS || !f.BackupsOff || f.External || f.ControllerVersion != "v0.6.4" {
		t.Errorf("facts = %+v", f)
	}
	if !f.Unread[alerts.CertificateEnds] || len(f.Unread) != 1 || f.NotAfter != nil {
		t.Errorf("unread = %v, notAfter %v: the certificate alone", f.Unread, f.NotAfter)
	}
	if len(f.Parts) != 2 || f.Parts[0].NotReadySince == nil || !f.Parts[0].Stalled || f.Parts[1].NotReadySince != nil {
		t.Errorf("parts = %+v", f.Parts)
	}
	if !f.Measured || len(f.Volumes) != 1 || *f.Volumes[0].Size != 1000 || f.Volumes[0].Filesystem != "n1:abc" {
		t.Errorf("volumes = %+v", f.Volumes)
	}
	if c := f.Check; c == nil || c.Failed != 2 || c.Total != 12 || len(c.FailedChecks) != 2 || c.Trigger != "update" {
		t.Errorf("check = %+v", f.Check)
	}
	if f.Ready == nil || f.Ready.Reason != "RolloutStalled" || f.Backup == nil || f.Backup.Reason != "Disabled" || f.LastSuccess == nil {
		t.Errorf("conditions = %+v %+v", f.Ready, f.Backup)
	}
	set := st.Spec.Settings()
	if set != (alerts.Settings{PartNotReadyMinutes: 10, VolumeFullPercent: 80, CertificateDays: 14, BackupAgeDays: 2, Mail: false}) {
		t.Errorf("settings = %+v", set)
	}

	// Sections the status does not have are absent, and the volumes then not
	// measured: an operator older than the measuring.
	fake.SetStatus(zaentrums, "zaentrum", map[string]any{"phase": "Ready"})
	st, _ = s.AlertStatus(ctx)
	if f := st.Facts; f.Measured || len(f.Unread) != 0 || f.Check != nil || f.Backup != nil {
		t.Errorf("an empty status = %+v", f)
	}
}

func TestRC8WhetherTheOperatorKnowsAlertsIsLearnedWithoutAWrite(t *testing.T) {
	s, fake := rolloutService(t)
	ctx := context.Background()
	fake.Put(zaentrums, map[string]any{"apiVersion": "zaentrum.io/v1alpha1", "kind": "Zaentrum",
		"metadata": map[string]any{"name": "zaentrum", "generation": 2}, "spec": map[string]any{"version": "1.4.0"}})
	st, err := s.AlertStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if known, err := s.AlertsKnown(ctx, st); !known || err != nil {
		t.Errorf("a schema with spec.alerts: %v, %v", known, err)
	}
	// An operator from before spec.alerts: its schema refuses the field.
	fake.Unknown = func(_ string, obj map[string]any) []string {
		if spec, _ := obj["spec"].(map[string]any); spec != nil && spec["alerts"] != nil {
			return []string{"spec.alerts"}
		}
		return nil
	}
	if known, err := s.AlertsKnown(ctx, st); known || err != nil {
		t.Errorf("a schema without spec.alerts: %v, %v", known, err)
	}
	// One that refuses it otherwise: it could not be learned.
	fake.Fail = func(c k8sfake.Call) (int, string, bool) {
		return http.StatusForbidden, "forbidden", c.Method == http.MethodPatch
	}
	if _, err := s.AlertsKnown(ctx, st); !k8s.IsForbidden(err) {
		t.Errorf("forbidden: %v", err)
	}
	// Nothing was written.
	if g := fake.Generation(zaentrums, "zaentrum"); g != 2 {
		t.Errorf("generation %d", g)
	}
	if spec := fake.Object(zaentrums, "zaentrum")["spec"].(map[string]any); spec["alerts"] != nil {
		t.Errorf("spec.alerts written: %v", spec["alerts"])
	}
}
