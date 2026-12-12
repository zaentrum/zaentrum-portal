package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// brokenPlan is the plan of a chart addon "broken" whose primary is its own
// Service: one the registration reads the manifest of.
func brokenPlan() map[string]any {
	return map[string]any{
		"chart": map[string]any{
			"name": "broken", "version": "1.0.0",
			"annotations": map[string]any{"zaentrum.io/addon": "true", "zaentrum.io/primary": "broken"},
		},
		"valuesErrors": []any{}, "violations": []any{},
		"objects":   []any{map[string]any{"kind": "Service", "name": "broken"}, map[string]any{"kind": "Deployment", "name": "broken"}},
		"workloads": []any{map[string]any{"kind": "Deployment", "name": "broken", "images": []any{"ghcr.io/example/broken:1.0.0"}, "ports": []any{8080}}},
	}
}

// #27: a fault while one chart addon's manifest is read is that addon's
// registration error, logged with the stack; the others register, and the
// loop goes on.
func TestAFaultInOneChartAddonsRegistrationIsItsAlone(t *testing.T) {
	logged := captureLog(t)
	e := newChartEnv(t)
	e.api.workloads = fakeWorkloads{available: true}
	served := decodeManifest(t, chartManifest)
	e.api.registration.fetch = func(_ context.Context, proxyURL string) (Descriptor, error) {
		if proxyURL == "http://broken" {
			var m map[string]string
			m["boom"] = "a write to a nil map" // a fault, as a bug in a read would be
		}
		return served, nil
	}
	chart := map[string]any{"chart": map[string]any{"ref": "oci://registry.example.org/charts/example", "version": "1.2.0"}}
	e.seed("broken", chart, nil)
	e.plans("broken", "Ready", brokenPlan(), nil)
	e.seed("example", chart, nil)
	e.kube.SetStatus(addonPlural, "example", readyStatus(e, "1.2.0", "example"))

	e.api.syncChartAddons(context.Background())

	if len(e.store.installs) != 1 || e.store.installs[0].Addon.Key != "example" {
		t.Fatalf("the addon after the one that faulted must register: %d installs", len(e.store.installs))
	}
	why := e.api.registrationErrors(context.Background())["broken"]
	if !strings.Contains(why, "stopped on a fault") || !strings.Contains(why, "nil map") {
		t.Errorf("the fault is the addon's registration error: %q", why)
	}
	if got := logged.String(); !strings.Contains(got, `the registration of "broken" stopped on a fault`) || !strings.Contains(got, "runtime/debug.Stack") {
		t.Errorf("the log names the addon, with the stack: %s", got)
	}
	// Fixed: the next pass registers it, and its error goes.
	e.api.registration.fetch = func(context.Context, string) (Descriptor, error) {
		d := decodeManifest(t, chartManifest)
		d.Service = "broken"
		d.Components = d.Components[:1]
		d.Components[0].Name, d.Components[0].Workload = "broken", "broken"
		d.UI = nil
		return d, nil
	}
	registerInstalls(e.store)
	e.api.syncChartAddons(context.Background())
	if why := e.api.registrationErrors(context.Background())["broken"]; why != "" {
		t.Errorf("once it registers, no error stays: %q", why)
	}
}

// faultingAddons is the registry with a fault where a test puts one.
type faultingAddons struct {
	*fakeAddonStore
	listFault, removeFault bool
}

func (f *faultingAddons) ListAddons(ctx context.Context) ([]model.Addon, error) {
	if f.listFault {
		panic("the list faulted")
	}
	return f.fakeAddonStore.ListAddons(ctx)
}

func (f *faultingAddons) RemoveAddon(ctx context.Context, key, declaredSpace string) (store.AddonRemoval, error) {
	if f.removeFault && key == "gone" {
		panic("the removal faulted")
	}
	return f.fakeAddonStore.RemoveAddon(ctx, key, declaredSpace)
}

// #27, beside it: a fault in unregistering one addon, or in the pass
// itself, ends that and not portal-api.
func TestAFaultInARegistrationPassEndsThePassOnly(t *testing.T) {
	logged := captureLog(t)
	e := newChartEnv(t)
	e.api.workloads = fakeWorkloads{available: true}
	faulting := &faultingAddons{fakeAddonStore: e.store, removeFault: true}
	e.api.addons = faulting
	for _, key := range []string{"gone", "left"} {
		e.store.addons[key] = model.Addon{Key: key, ChartRef: "oci://registry.example.org/charts/" + key}
	}

	e.api.syncChartAddons(context.Background())
	if len(e.store.removals) != 1 || !strings.HasPrefix(e.store.removals[0], "left|") {
		t.Errorf("the addon after the one whose removal faulted goes too: %v", e.store.removals)
	}
	if !strings.Contains(logged.String(), `the unregistration of "gone" stopped on a fault`) {
		t.Errorf("the log names the addon: %s", logged)
	}

	faulting.listFault = true
	e.api.syncChartAddons(context.Background())
	if !strings.Contains(logged.String(), "a pass of the registration of chart addons stopped on a fault") {
		t.Errorf("the log says the pass stopped: %s", logged)
	}
}

// faultingSweeps are the notices and alerts with a fault in every call.
type faultingSweeps struct {
	noticeStore
	alertStore
}

func (faultingSweeps) SweepNotices(context.Context, time.Time) (int, error) {
	panic("the sweep faulted")
}
func (faultingSweeps) SweepAlerts(context.Context, time.Time) (int, error) {
	panic("the sweep faulted")
}
func (faultingSweeps) AlertsMailDue(context.Context, time.Time, int) ([]store.Alert, error) {
	panic("the read faulted")
}

// #27, beside it: the other loops beside the requests — the sweeps of
// notices and alerts, the alerts' mail — end a pass on a fault, not
// portal-api.
func TestAFaultInASweepOrTheAlertsMailEndsThatPassOnly(t *testing.T) {
	logged := captureLog(t)
	a := &API{notices: faultingSweeps{}, alerts: faultingSweeps{}}
	a.sweepNotices(context.Background())
	a.sweepAlerts(context.Background())
	a.mailAlerts(context.Background())
	for _, want := range []string{
		"notices: a sweep of the notices past their retention stopped on a fault",
		"alerts: a sweep of the alerts past their keeping stopped on a fault",
		"alerts: a look at the alerts' mails stopped on a fault",
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the log lacks %q: %s", want, logged)
		}
	}
}
