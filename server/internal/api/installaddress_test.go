package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// #24: an install's address that is not one portal-api can read is the
// request's fault — 400, with a sentence that names what is wrong, before
// anything is read; never 502, which is for an addon that was reached and
// failed.
func TestAMalformedInstallAddressIsRefusedBeforeAnythingIsRead(t *testing.T) {
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	for address, want := range map[string]string{
		"http://exa mple":           `proxyUrl "http://exa mple" is no URL portal-api can read: invalid character " " in host name`,
		"http://example:port":       `proxyUrl "http://example:port" is no URL portal-api can read: invalid port ":port" after host`,
		"%zz":                       `proxyUrl "%zz" is no URL portal-api can read`,
		"example":                   `proxyUrl "example" is no http(s) URL: the addon's in-cluster address starts with http:// or https://`,
		"ftp://example":             `proxyUrl "ftp://example" is no http(s) URL`,
		"http://":                   `proxyUrl "http://" names no host`,
		"http:///path":              `proxyUrl "http:///path" names no host`,
		"https://addon.example.org": `proxyUrl "https://addon.example.org" is no in-cluster address`,
		"http://192.0.2.10:8080":    `proxyUrl "http://192.0.2.10:8080" is no in-cluster address`,
		"http://127.0.0.1:8080":     `proxyUrl "http://127.0.0.1:8080" must name the addon's primary Service — its host a DNS-1123 label, not an IP address`,
		"http://[fe80::1]:8080":     `proxyUrl "http://[fe80::1]:8080" must name the addon's primary Service`,
		"http://under_score":        `proxyUrl "http://under_score" must name the addon's primary Service`,
		strings.Replace(srv.URL, "localhost", "127.0.0.1", 1): `not an IP address`,
	} {
		for _, dryRun := range []bool{true, false} {
			fake := newFakeStore()
			rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": address, "dryRun": dryRun})
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%q (dry run %v): %d %s, want 400 and %q", address, dryRun, rec.Code, strings.TrimSpace(rec.Body.String()), want)
			}
			if len(fake.installs) != 0 {
				t.Errorf("%q: %d installs written", address, len(fake.installs))
			}
		}
	}
	if n := reads.Load(); n != 0 {
		t.Errorf("a malformed address must be refused before anything is read: %d reads", n)
	}
}

// #24, beside it: a descriptor the addon served that breaks a rule of a
// descriptor — a key named twice — is refused with the reason, 422: the
// addon answered. An addon that does not answer, or answers with a failure,
// stays 502.
func TestAnInstallTellsARefusedAnswerFromAFailedOne(t *testing.T) {
	twice := strings.Replace(localhostManifest, `"service": "example"`, `"service": "example", "service": "example"`, 1)
	if twice == localhostManifest {
		t.Fatal("the manifest does not hold the service as the test expects")
	}
	rec := postInstall(t, &API{addons: newFakeStore()}, map[string]any{"proxyUrl": manifestServer(t, twice), "dryRun": true})
	if rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "the addon's manifest is invalid: its capability descriptor is not one the platform takes: ") ||
		!strings.Contains(rec.Body.String(), `"service"`) {
		t.Errorf("a key named twice: %d %s, want 422 with the reason", rec.Code, rec.Body)
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	if rec := postInstall(t, &API{addons: newFakeStore()}, map[string]any{"proxyUrl": strings.Replace(failing.URL, "127.0.0.1", "localhost", 1), "dryRun": true}); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "answered 500") {
		t.Errorf("an addon that fails: %d %s, want 502", rec.Code, rec.Body)
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	address := strings.Replace(gone.URL, "127.0.0.1", "localhost", 1)
	gone.Close()
	if rec := postInstall(t, &API{addons: newFakeStore()}, map[string]any{"proxyUrl": address, "dryRun": true}); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "did not answer") {
		t.Errorf("an addon that does not answer: %d %s, want 502", rec.Code, rec.Body)
	}
}

// #24, beside it: the registry holds an app's proxyUrl to the rule the proxy
// and discovery read it by — an http(s) URL in the cluster — and refuses
// another where it is written, 400 with the same sentence, rather than
// keep an address that answers 502 for ever after. No proxyUrl is none.
func TestTheRegistryRefusesAProxyAddressItCannotRead(t *testing.T) {
	e := audienceEnv(t)
	// An app that is there: a change of one that isn't is answered 404
	// (H.C20).
	e.store.apps["kept"] = model.App{Key: "kept", Title: "x"}
	for address, want := range map[string]string{
		"http://exa mple":           `proxyUrl "http://exa mple" is no URL portal-api can read`,
		"example":                   `proxyUrl "example" is no http(s) URL`,
		"http://":                   `proxyUrl "http://" names no host`,
		"https://addon.example.org": `proxyUrl "https://addon.example.org" is no in-cluster address`,
	} {
		rec := e.do(adminPortal, http.MethodPost, "/api/portal/apps", map[string]any{"key": "mine", "title": "x", "proxyUrl": address})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("POST an app at %q: %d %s, want 400 and %q", address, rec.Code, rec.Body, want)
		}
		rec = e.do(adminPortal, http.MethodPatch, "/api/portal/apps/kept", map[string]any{"title": "x", "proxyUrl": address})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("PATCH an app at %q: %d %s, want 400 and %q", address, rec.Code, rec.Body, want)
		}
		if _, stored := e.store.apps["mine"]; stored || e.store.apps["kept"].ProxyURL != "" {
			t.Errorf("an app at %q is stored", address)
		}
	}
	for i, address := range []string{"", "http://example", "http://example.media.svc:8080", " http://example "} {
		if rec := e.do(adminPortal, http.MethodPost, "/api/portal/apps", map[string]any{"key": fmt.Sprintf("mine-%d", i), "title": "x", "proxyUrl": address}); rec.Code != http.StatusOK {
			t.Errorf("POST an app at %q: %d %s", address, rec.Code, rec.Body)
		}
	}
}
