package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// #23: an app kept from before whose key breaks the rule of a key (R.C29) is
// answered by the app proxy as an app switched off — nothing reaches it — and
// the log names it once; the registry's list marks it, with why, and an admin
// can delete it.
func TestTheProxyAnswersAnAppWhoseKeyBreaksTheRuleAsSwitchedOff(t *testing.T) {
	logged := captureLog(t)
	e, received := proxyEnv(t)
	target := e.store.apps["sample"].ProxyURL
	// Each key with the request path it is asked by.
	faults := map[string]string{
		"proxy fault": "/api/portal/apps/proxy%20fault/api/x",
		"proxy%fault": "/api/portal/apps/proxy%25fault/api/x",
		"proxy;fault": "/api/portal/apps/proxy;fault/api/x",
		"proxy-café":  "/api/portal/apps/proxy-caf%C3%A9/api/x",
	}
	for key := range faults {
		e.store.apps[key] = model.App{Key: key, Title: key, Enabled: true, ProxyURL: target}
	}
	for key, path := range faults {
		for range 2 {
			rec := e.do(viewerMedia, http.MethodGet, path, nil)
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "app is disabled") {
				t.Errorf("%q: %d %s, want 404 as an app switched off", key, rec.Code, rec.Body)
			}
		}
		if n := strings.Count(logged.String(), "the app "+jsonQuote(key)+" is used as one switched off"); n != 1 {
			t.Errorf("%q: the log names it %d times, want once: %s", key, n, logged)
		}
	}
	if got := received(); len(got) != 0 {
		t.Errorf("an app whose key breaks the rule received %+v", got)
	}
	// An app whose key holds to the rule is reached as before.
	if rec := e.do(viewerMedia, http.MethodGet, "/api/portal/apps/sample/api/x", nil); rec.Code != http.StatusOK || len(received()) != 1 {
		t.Errorf("sample: %d %s", rec.Code, rec.Body)
	}

	// The registry's list marks each, with why; the others carry no mark.
	rec := e.do(adminPortal, http.MethodGet, "/api/portal/apps", nil)
	var apps []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &apps); err != nil {
		t.Fatalf("%s", rec.Body)
	}
	for _, app := range apps {
		key, _ := app["key"].(string)
		fault, marked := app["keyFault"].(string)
		_, broken := faults[key]
		switch {
		case broken && (!marked || !strings.Contains(fault, "an app's key is one segment of a path") || !strings.Contains(fault, "used as an app switched off")):
			t.Errorf("%q is not marked: %v", key, app)
		case !broken && marked:
			t.Errorf("%q is marked: %v", key, app)
		}
	}

	// An admin deletes one.
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/apps/proxy%20fault", nil); rec.Code >= 300 {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, kept := e.store.apps["proxy fault"]; kept {
		t.Error("the app is kept after its delete")
	}
}

func jsonQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

// #23, beside it: an addon kept from before whose key breaks the rule is
// called on no route for the apps either — its contributions are none, and
// nothing reaches it — as an addon switched off.
func TestAnAddonWhoseKeyBreaksTheRuleIsCalledByNoRoute(t *testing.T) {
	e := newAppsEnv(t)
	e.install("contrib;fault", appsExample, time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), e.addon.srv.URL)
	e.addon.json("/api/titles/find", []any{})
	rec := e.get(viewerMedia, "/api/portal/contributions/chino?schema=1", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "contrib;fault") || !strings.Contains(rec.Body.String(), `"addon":"requests"`) {
		t.Errorf("the contributions: %d %s", rec.Code, rec.Body)
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/contrib;fault/find?words=x", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a contribution of it: %d %s, want 404", rec.Code, rec.Body)
	}
	if calls := e.addon.seen(); len(calls) != 0 {
		t.Errorf("the addon was called: %+v", calls)
	}
}

// #23, after the review: an admin deletes an app kept from before whatever
// its key holds — a '/' among it, which a path names escaped — and a key that
// holds to the rule is deleted as before.
func TestAnAdminDeletesAnAppWhateverItsKeyHolds(t *testing.T) {
	e := audienceEnv(t)
	for key, path := range map[string]string{
		"a/b":    "/api/portal/apps/a%2Fb",
		"a/b/c":  "/api/portal/apps/a%2Fb%2Fc",
		"a%2Fb":  "/api/portal/apps/a%252Fb",
		"a b":    "/api/portal/apps/a%20b",
		"100%":   "/api/portal/apps/100%25",
		"sample": "/api/portal/apps/sample",
		"café/x": "/api/portal/apps/caf%C3%A9%2Fx",
	} {
		e.store.apps[key] = model.App{Key: key, Title: key, Enabled: true}
		rec := e.do(adminPortal, http.MethodDelete, path, nil)
		if rec.Code >= 300 {
			t.Errorf("DELETE %s: %d %s", path, rec.Code, rec.Body)
		}
		if _, kept := e.store.apps[key]; kept {
			t.Errorf("the app %q is kept after DELETE %s", key, path)
		}
	}
}
