package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
)

// fakePassKeys keeps the public halves as the registry does: the key last
// recorded is in use, the others replaced when it was.
type fakePassKeys struct {
	mu   sync.Mutex
	keys map[string]json.RawMessage
	gone map[string]time.Time
}

func (f *fakePassKeys) RecordPassKey(_ context.Context, kid string, jwk json.RawMessage, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keys == nil {
		f.keys, f.gone = map[string]json.RawMessage{}, map[string]time.Time{}
	}
	for id := range f.keys {
		if _, ok := f.gone[id]; !ok && id != kid {
			f.gone[id] = at
		}
	}
	f.keys[kid] = jwk
	delete(f.gone, kid)
	return nil
}

func (f *fakePassKeys) PassKeys(_ context.Context, after time.Time) ([]json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []json.RawMessage
	for id, k := range f.keys {
		if at, ok := f.gone[id]; !ok || at.After(after) {
			out = append(out, k)
		}
	}
	return out, nil
}

// withPassKey gives the environment's portal-api a key of its own, from a
// file, as the platform's Secret is mounted.
func withPassKey(t *testing.T, e *tokenEnv) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	e.api.cfg.PassKeyFile = file
	e.api.pass = pass.NewKeeper(file, &fakePassKeys{})
	if err := e.api.pass.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// passSet reads GET /api/portal/pass/keys as an addon does: without a
// sign-in.
func (e *tokenEnv) passSet() jose.JSONWebKeySet {
	e.t.Helper()
	rec := e.do(nil, http.MethodGet, "/api/portal/pass/keys", nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET /api/portal/pass/keys = %d %s", rec.Code, rec.Body)
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(rec.Body.Bytes(), &set); err != nil {
		e.t.Fatalf("the keys are no JWK Set: %v\n%s", err, rec.Body)
	}
	return set
}

// 19.C5: GET /api/portal/pass/keys answers the public half of the key as a
// JWK Set to anyone, without a sign-in: no bearer, or one that is no token,
// changes nothing. Without a key it answers an empty set.
func TestRC19C5TheKeysAnswerWithoutASignIn(t *testing.T) {
	e := newTokenEnv(t)
	if rec := e.do(nil, http.MethodGet, "/api/portal/pass/keys", nil); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"keys":[]}` {
		t.Errorf("without a key: %d %s", rec.Code, rec.Body)
	}
	withPassKey(t, e)
	set := e.passSet()
	if len(set.Keys) != 1 {
		t.Fatalf("the set holds %d keys", len(set.Keys))
	}
	k := set.Keys[0]
	if !k.IsPublic() || k.Algorithm != "ES256" || k.Use != "sig" || k.KeyID == "" {
		t.Errorf("the key is %+v", k)
	}
	if pub, ok := k.Key.(*ecdsa.PublicKey); !ok || pub.Curve != elliptic.P256() {
		t.Errorf("the key is no ECDSA key on P-256: %T", k.Key)
	}
	rec := e.do(nil, http.MethodGet, "/api/portal/pass/keys", nil)
	if strings.Contains(rec.Body.String(), `"d"`) {
		t.Errorf("the set names the private part: %s", rec.Body)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/portal/pass/keys", nil)
	req.Header.Set("Authorization", "Bearer not-a-token")
	got := httptest.NewRecorder()
	e.h.ServeHTTP(got, req)
	if got.Code != http.StatusOK || got.Body.String() != rec.Body.String() {
		t.Errorf("with a bearer that is no token: %d %s", got.Code, got.Body)
	}
}

// addonRequest is what an addon received.
type addonRequest struct {
	method, rawPath, query string
	header                 http.Header
}

// passAddon is an addon at its in-cluster address that records every request
// it gets, and answers /moved with a redirect.
func passAddon(t *testing.T, e *tokenEnv) func() []addonRequest {
	t.Helper()
	var (
		mu  sync.Mutex
		got []addonRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, addonRequest{method: r.Method, rawPath: r.URL.EscapedPath(), query: r.URL.RawQuery, header: r.Header.Clone()})
		mu.Unlock()
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	e.store.apps["requests"] = model.App{Key: "requests", Title: "requests", Enabled: true, ProxyURL: srv.URL}
	return func() []addonRequest {
		mu.Lock()
		defer mu.Unlock()
		out := got
		got = nil
		return out
	}
}

// callAs makes c at the addon requests for the person claims signs in, as a
// route for a contribution does, with the person's cookie beside their
// token; it answers the person's token and what the call answered.
func (e *tokenEnv) callAs(claims map[string]any, c addonCall) (string, *http.Response, error) {
	e.t.Helper()
	jwtv, err := auth.NewJWTVerifier(context.Background(), e.iss.URL, "chino", e.api.cfg.AdminRole, false, false)
	if err != nil {
		e.t.Fatal(err)
	}
	mw := auth.NewMiddleware(jwtv, auth.Policy{AdminRole: e.api.cfg.AdminRole, AddonRole: e.api.cfg.AddonRole, AdminClients: e.api.cfg.AdminClients})
	var (
		resp    *http.Response
		callErr error
	)
	h := mw.Authn(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app := e.store.apps["requests"]
		resp, callErr = e.api.callAddon(r, &app, c)
	}))
	token := e.iss.Token(e.t, claims)
	req := httptest.NewRequest(http.MethodGet, "/api/portal/contributions/chino/requests/find?words=x", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Cookie", "session=the-persons-cookie")
	req.Header.Set("X-Forwarded-For", "192.0.2.7")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("not signed in: %d %s", rec.Code, rec.Body)
	}
	if resp != nil {
		e.t.Cleanup(func() { _ = resp.Body.Close() })
	}
	return token, resp, callErr
}

func headerNames(h http.Header) []string {
	out := make([]string, 0, len(h))
	for name := range h {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// 19.C5: a call portal-api makes at an addon for a contribution carries a
// pass of its own as its bearer, and nothing of the person's request: not
// their token, not their cookie, not another of their headers. The pass names
// the addon as its audience, the person's subject and role — admin for an
// admin, whichever app they signed in through — and checks against the set.
func TestRC19C5TheAddonIsHandedAPassAndNeverThePersonsToken(t *testing.T) {
	e := newTokenEnv(t)
	withPassKey(t, e)
	received := passAddon(t, e)
	for _, c := range []struct {
		name   string
		claims map[string]any
		sub    string
		role   string
	}{
		{"a viewer in the media app", viewerMedia, "user-viewer", "user"},
		{"an admin in the media app", adminMedia, "user-admin", "admin"},
		{"an admin in the portal", adminPortal, "user-admin", "admin"},
	} {
		token, resp, err := e.callAs(c.claims, addonCall{Method: http.MethodGet, Path: "/api/titles/find", Query: url.Values{"q": {"ee"}}})
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %v %v", c.name, err, resp)
		}
		got := received()
		if len(got) != 1 {
			t.Fatalf("%s: the addon received %d calls", c.name, len(got))
		}
		r := got[0]
		if r.method != http.MethodGet || r.rawPath != "/api/titles/find" || r.query != "q=ee" {
			t.Errorf("%s: the addon was called %s %s?%s", c.name, r.method, r.rawPath, r.query)
		}
		if names := headerNames(r.header); !slices.Equal(names, []string{"Accept", "Accept-Encoding", "Authorization", "User-Agent"}) {
			t.Errorf("%s: the addon received the headers %v", c.name, names)
		}
		for name, values := range r.header {
			for _, v := range values {
				if strings.Contains(v, token) || strings.Contains(v, "the-persons-cookie") || strings.Contains(v, "192.0.2.7") {
					t.Errorf("%s: the person's request reached the addon in %s", c.name, name)
				}
			}
		}
		bearer, ok := strings.CutPrefix(r.header.Get("Authorization"), "Bearer ")
		if !ok || bearer == token {
			t.Fatalf("%s: the addon's bearer is %q", c.name, r.header.Get("Authorization"))
		}
		tok, err := jwt.ParseSigned(bearer, []jose.SignatureAlgorithm{jose.ES256})
		if err != nil {
			t.Fatalf("%s: the bearer is no pass: %v", c.name, err)
		}
		set := e.passSet()
		keys := set.Key(tok.Headers[0].KeyID)
		var std jwt.Claims
		var claims pass.Claims
		if len(keys) != 1 || tok.Claims(keys[0].Key, &std, &claims) != nil {
			t.Fatalf("%s: the pass does not check against the set", c.name)
		}
		if err := std.Validate(jwt.Expected{AnyAudience: jwt.Audience{"requests"}, Time: time.Now()}); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		want := pass.Claims{Iss: "http://example.com/api/portal", Aud: "requests", Sub: c.sub, Role: c.role, Iat: claims.Iat, Exp: claims.Iat + 60}
		if !reflect.DeepEqual(claims, want) {
			t.Errorf("%s: the pass names %+v, want %+v", c.name, claims, want)
		}
	}

	// The platform's public origin, where portal-api is given it, is the
	// pass's issuer, whatever host the request came to.
	e.api.cfg.PublicURL = "https://media.example.org/"
	if _, _, err := e.callAs(viewerMedia, addonCall{Method: http.MethodGet, Path: "/api/titles/find"}); err != nil {
		t.Fatal(err)
	}
	got := received()
	bearer := strings.TrimPrefix(got[0].header.Get("Authorization"), "Bearer ")
	tok, _ := jwt.ParseSigned(bearer, []jose.SignatureAlgorithm{jose.ES256})
	var claims pass.Claims
	_ = tok.UnsafeClaimsWithoutVerification(&claims)
	if claims.Iss != "https://media.example.org/api/portal" {
		t.Errorf("the issuer is %q", claims.Iss)
	}

	// An action is a POST of its JSON body, with the pass, and a value that
	// fills a path stays inside its segment.
	if _, _, err := e.callAs(viewerMedia, addonCall{Method: http.MethodPost, Path: "/api/requests/a%2Fb", Body: []byte(`{"id":7}`)}); err != nil {
		t.Fatal(err)
	}
	got = received()
	if len(got) != 1 || got[0].method != http.MethodPost || got[0].rawPath != "/api/requests/a%2Fb" ||
		got[0].header.Get("Content-Type") != "application/json" || !strings.HasPrefix(got[0].header.Get("Authorization"), "Bearer ey") {
		t.Errorf("the action reached the addon as %+v", got)
	}

	// An addon's redirect is its answer: it is not followed.
	_, resp, err := e.callAs(viewerMedia, addonCall{Method: http.MethodGet, Path: "/moved"})
	if err != nil || resp.StatusCode != http.StatusFound || len(received()) != 1 {
		t.Errorf("a redirect: %v %v", err, resp)
	}
}

// 19.C5: without a key portal-api signs no pass, and so calls no addon for a
// contribution: never with the person's token instead.
func TestRC19C5WithoutAKeyNoAddonIsCalled(t *testing.T) {
	e := newTokenEnv(t)
	e.api.pass = pass.NewKeeper("", &fakePassKeys{})
	received := passAddon(t, e)
	_, _, err := e.callAs(viewerMedia, addonCall{Method: http.MethodGet, Path: "/api/titles/find"})
	if !errors.Is(err, pass.ErrNoKey) {
		t.Errorf("the call: %v", err)
	}
	if got := received(); len(got) != 0 {
		t.Errorf("the addon was called %d times without a pass", len(got))
	}
}

// 19.C5: where portal-api is given the platform's public address, a pass's
// issuer is its origin, whatever the request that the call serves says: its
// Host header, a forwarded host or scheme. Without it — a portal-api run
// outside the operator — the issuer is the origin the request came to.
func TestRC19C5AnIssuerGivenIsNeverTheRequestsHost(t *testing.T) {
	e := newTokenEnv(t)
	withPassKey(t, e)
	issuer := func(host string, headers map[string]string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/portal/contributions/chino", nil)
		r.Host = host
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		iss, err := e.api.passIssuer(r)
		if err != nil {
			t.Fatal(err)
		}
		return iss
	}
	e.api.cfg.PublicURL = "https://media.example.org/portal/"
	for _, host := range []string{"media.example.org", "elsewhere.example.net", "evil.example.com:8443", ""} {
		got := issuer(host, map[string]string{"X-Forwarded-Host": "forged.example.com", "X-Forwarded-Proto": "http"})
		if got != "https://media.example.org/api/portal" {
			t.Errorf("Host %q: the issuer is %q", host, got)
		}
	}
	e.api.cfg.PublicURL = ""
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	if got := issuer("media.example.org", map[string]string{"X-Forwarded-Proto": "https"}); got != "https://media.example.org/api/portal" {
		t.Errorf("without a public address: %q", got)
	}
	issuer("media.example.org", nil)
	if n := strings.Count(said.String(), "PORTAL_PUBLIC_URL"); n != 1 {
		t.Errorf("the log says it %d times, once: %q", n, said.String())
	}
}

// 19.C5: where PORTAL_PUBLIC_URL is given but is no public address, no pass
// is signed — the issuer never falls back to the request's host — and the
// log says so once; no addon is called.
func TestRC19C5AnAddressThatIsNoneSignsNoPass(t *testing.T) {
	for _, bad := range []string{"media.example.org", "ftp://media.example.org", "https://", "http//media.example.org"} {
		e := newTokenEnv(t)
		withPassKey(t, e)
		received := passAddon(t, e)
		e.api.cfg.PublicURL = bad
		var said bytes.Buffer
		log.SetOutput(&said)
		for i := 0; i < 2; i++ {
			if _, _, err := e.callAs(viewerMedia, addonCall{Method: http.MethodGet, Path: "/api/titles/find"}); !errors.Is(err, errNoIssuer) {
				t.Errorf("%q: %v", bad, err)
			}
		}
		log.SetOutput(os.Stderr)
		if got := received(); len(got) != 0 {
			t.Errorf("%q: the addon was called %d times", bad, len(got))
		}
		if n := strings.Count(said.String(), "PORTAL_PUBLIC_URL"); n != 1 {
			t.Errorf("%q: the log says it %d times: %q", bad, n, said.String())
		}
	}
}
