package api

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// What the check before a pass goes by: a current reading of the installation,
// and the approval the run began with.

// unlistedRegistry is the registry, which can stop listing its apps, its
// addons, or break the reading that asks it.
type unlistedRegistry struct {
	addonStore
	apps, addons, broken atomic.Bool
}

var errUnlisted = errors.New("the registry doesn't answer")

func (r *unlistedRegistry) ListApps(ctx context.Context) ([]model.App, error) {
	switch {
	case r.broken.Load():
		panic("the registry broke")
	case r.apps.Load():
		return nil, errUnlisted
	}
	return r.addonStore.ListApps(ctx)
}

func (r *unlistedRegistry) ListAddons(ctx context.Context) ([]model.Addon, error) {
	if r.addons.Load() {
		return nil, errUnlisted
	}
	return r.addonStore.ListAddons(ctx)
}

func (e *callEnv) unlisted() *unlistedRegistry {
	r := &unlistedRegistry{addonStore: e.api.addons}
	e.api.addons = r
	return r
}

// A page is answered from the last complete reading while a new one fails. A
// call is not: its command may be declared otherwise by now.
func TestACallIsHeldToACurrentReading(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog find")
	reg := e.unlisted()
	e.saying(saidJSON(200, `{"data":{"done":1}}`))
	answeredAs(t, e.call(run, "catalog find", nil), `1`)

	// The catalog declares more of the command while the registry can't be
	// listed, or the reading breaks.
	changed := callCatalog()
	for _, c := range changed["commands"].([]jsonMap) {
		if c["name"] == "find" {
			c["letsGo"] = true
		}
	}
	for name, fail := range map[string]*atomic.Bool{"the apps unlisted": &reg.apps, "a reading that breaks": &reg.broken} {
		e.catalog.serve(callCatalog())
		answeredAs(t, e.call(run, "catalog find", nil), `1`)
		fail.Store(true)
		e.catalog.serve(changed)
		before := len(e.calls())
		// The reading that fails makes nothing ready: a plan is read with a
		// pass as well.
		if _, end := e.api.prepareCall(context.Background(), run, "catalog find", nil, e.api.automationMayCall); end != callEnd(callUnread{"catalog"}) {
			t.Errorf("%s: made ready, %#v", name, end)
		}
		// Twice: the reading that failed, and what the cache keeps of it.
		e.catalog.serve(changed)
		for range 2 {
			if end := e.call(run, "catalog find", nil); end != (callUnread{"catalog"}) {
				t.Errorf("%s: %#v", name, end)
			}
		}
		if n := len(e.calls()) - before; n != 0 {
			t.Errorf("%s: %d calls", name, n)
		}
		if _, there := e.api.automationInstallation(context.Background()).commands["catalog find"]; !there {
			t.Errorf("%s: a page no longer has the command", name)
		}
		fail.Store(false)
	}
	e.catalog.serve(changed)
	if end := e.call(run, "catalog find", nil); end != (callBlocked{"command-changed"}) {
		t.Errorf("read again: %#v", end)
	}
}

// An addon that is switched off is not gone: where the addons can't be listed
// that can't be told, and the run waits.
func TestAnAddonIsNotGoneWhereTheAddonsAreNotListed(t *testing.T) {
	e := newCallEnv(t)
	e.install()
	run := e.approved("example sweep")
	reg := e.unlisted()
	if _, err := e.st.Pool().Exec(context.Background(), `UPDATE apps SET enabled = false WHERE key = 'example'`); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	if end := e.call(run, "example sweep", nil); end != (callUnread{"example"}) {
		t.Errorf("switched off: %#v", end)
	}
	// The reading is fresh, and the check's own listing fails.
	reg.addons.Store(true)
	if end := e.call(run, "example sweep", nil); end != (callUnread{"example"}) {
		t.Errorf("switched off, the addons unlisted: %#v", end)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d calls", n)
	}
}

// A run goes on under the approval it began with, and no other.
func TestARunIsHeldToTheApprovalItBeganWith(t *testing.T) {
	e := newCallEnv(t)
	e.draft("other", flowOf("other", "catalog find"))
	e.publish("own.other")
	run := e.approved("catalog hold")
	answeredAs(t, e.call(run, "catalog hold", map[string]any{"id": "1"}), `{"hold":true}`)

	// The command changes, and the same version is approved again: the run
	// goes on under what the newest approval of the version keeps.
	changed := callCatalog()
	changed["commands"].([]jsonMap)[0]["data"] = []string{"title", "person"}
	e.catalog.serve(changed)
	if end := e.call(run, "catalog hold", map[string]any{"id": "1"}); end != (callBlocked{"command-changed"}) {
		t.Errorf("changed: %#v", end)
	}
	e.approve("own.mine", 1)
	answeredAs(t, e.call(run, "catalog hold", map[string]any{"id": "1"}), `{"hold":true}`)

	// An approval of another automation is not the run's.
	foreign := run
	foreign.Approval = e.standing("own.other")
	if end := e.call(foreign, "catalog hold", map[string]any{"id": "1"}); end != (callBlocked{"stopped"}) {
		t.Errorf("another automation's approval: %#v", end)
	}
	// Nor one of another version.
	e.save("own.mine", flowOf("mine again", "catalog find"))
	e.publish("own.mine")
	later := run
	later.Version = 2
	if end := e.call(later, "catalog find", nil); end != (callBlocked{"stopped"}) {
		t.Errorf("an approval of another version: %#v", end)
	}

	// Removed and made anew under its name: the old one's run stops.
	if rec := e.do(adminOne, "DELETE", "/automations/own.mine", nil); rec.Code != 204 {
		t.Fatalf("removing = %d %s", rec.Code, rec.Body)
	}
	anew := e.approved("catalog hold")
	before := len(e.calls())
	if end := e.call(run, "catalog hold", map[string]any{"id": "1"}); end != (callBlocked{"stopped"}) || len(e.calls()) != before {
		t.Errorf("made anew: %#v", end)
	}
	answeredAs(t, e.call(anew, "catalog hold", map[string]any{"id": "1"}), `{"hold":true}`)
}
