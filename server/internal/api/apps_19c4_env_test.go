package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/catalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// appsExample is the section of chapter 19's example, an addon that
// takes requests: a group in search, two sections on a title's page — one
// for admins — a page with a list and one with rows, and a page for one
// thing with an action.
const appsExample = `{
  "schema": 1, "pictures": "/api/pictures/",
  "contributions": [
    {"key": "find", "slot": "search.group", "title": "not in the library",
     "params": [{"name": "q", "in": "query", "from": "search.words"}],
     "read": {"path": "/api/titles/find"},
     "show": {"template": "cards", "when": {"path": "held", "is": [false]},
       "card": {"title": "{title}", "line": "{year}", "picture": "{poster}",
         "badge": {"text": "{state}", "values": {"asked": "asked"}, "tones": {"asked": "amber"}},
         "open": {"key": "title", "with": {"kind": "{kind}", "id": "{id}"}}}}},
    {"key": "asked", "slot": "title.section", "title": "asked for", "role": "admin",
     "params": [{"name": "kind", "in": "path", "from": "title.kind"}, {"name": "tmdb", "in": "path", "from": "title.tmdb"}],
     "read": {"path": "/api/titles/{kind}/{tmdb}"},
     "show": {"template": "facts", "facts": [{"label": "asked by", "text": "{askedBy}"}, {"label": "asked", "time": "{askedAt}"}]}},
    {"key": "like", "slot": "title.section", "title": "like this",
     "params": [{"name": "kind", "in": "path", "from": "title.kind"}, {"name": "tmdb", "in": "path", "from": "title.tmdb"}],
     "read": {"path": "/api/titles/{kind}/{tmdb}"},
     "show": {"template": "cards", "items": "similar",
       "card": {"title": "{title}", "open": {"key": "title", "with": {"kind": "{kind}", "id": "{id}"}}}}},
    {"key": "mine", "slot": "page", "title": "what I asked for", "icon": "inbox",
     "read": {"path": "/api/requests"},
     "show": {"template": "list", "items": "requests", "empty": "You asked for nothing yet.",
       "row": {"title": "{title}", "line": "{year}", "time": "{askedAt}",
         "status": {"text": "{state}", "states": {"asked": "warning", "done": "success"}},
         "open": {"item": "{libraryId}", "else": {"key": "title", "with": {"kind": "{kind}", "id": "{id}"}}},
         "actions": [{"key": "withdraw", "label": "withdraw", "danger": true,
           "params": [{"name": "id", "type": "int"}], "with": {"id": "{id}"},
           "call": {"method": "POST", "path": "/api/requests/{id}/withdraw"},
           "confirm": {"text": "Withdraw {title}?"}, "done": {"toast": "Withdrew {title}"}}]}}},
    {"key": "discover", "slot": "page", "title": "discover", "icon": "compass",
     "show": {"template": "rows", "empty": "Nothing to discover.", "rows": [
       {"title": "popular", "read": {"path": "/api/discover/popular"}, "card": {"title": "{title}"}},
       {"title": "new", "read": {"path": "/api/discover/new"}, "card": {"title": "{title}"}}]}},
    {"key": "title", "slot": "detail",
     "params": [{"name": "kind", "in": "path", "values": {"movie": "movie", "series": "tv"}}, {"name": "id", "in": "path", "type": "int"}],
     "read": {"path": "/api/titles/{kind}/{id}"},
     "show": {"template": "detail", "title": "{title}", "picture": "{poster}", "text": "{overview}",
       "facts": [{"label": "year", "text": "{year}"}], "status": {"text": "{state}"},
       "actions": [{"key": "ask", "label": "request", "when": {"path": "canAsk", "is": [true]},
         "params": [{"name": "id", "type": "int"}, {"name": "title"}], "with": {"id": "{id}", "title": "{title}"},
         "call": {"method": "POST", "path": "/api/requests", "body": {"id": "{id}", "title": "{title}"}},
         "done": {"toast": "Asked for {title}"}}],
       "sections": [{"title": "more", "items": "similar", "card": {"title": "{title}"}}]}}
  ]}`

// addonCallSeen is what the stand-in addon received.
type addonCallSeen struct {
	Method, Path, RawQuery, Auth, Body string
	Header                             http.Header
}

// standIn is an addon at its in-cluster address that answers each path from
// a table, and records every call.
type standIn struct {
	mu      sync.Mutex
	answers map[string]func(w http.ResponseWriter, r *http.Request)
	calls   []addonCallSeen
	srv     *httptest.Server
}

func (s *standIn) answer(path string, h func(w http.ResponseWriter, r *http.Request)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[path] = h
}

// json answers path with v.
func (s *standIn) json(path string, v any) {
	s.answer(path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	})
}

// seen are the calls the addon received since the last look.
func (s *standIn) seen() []addonCallSeen {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.calls
	s.calls = nil
	return out
}

func newStandIn(t *testing.T) *standIn {
	t.Helper()
	s := &standIn{answers: map[string]func(http.ResponseWriter, *http.Request){}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls = append(s.calls, addonCallSeen{Method: r.Method, Path: r.URL.EscapedPath(), RawQuery: r.URL.RawQuery,
			Auth: r.Header.Get("Authorization"), Body: string(body), Header: r.Header.Clone()})
		h := s.answers[r.URL.Path]
		s.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// manifestWith is a manifest of version 2 for addon whose extends.chino is
// section, as an install keeps it — read and held to schema 1 first.
func manifestWith(t *testing.T, addon, section string) json.RawMessage {
	t.Helper()
	d := Descriptor{CapabilityVersion: 2, Service: addon, Extends: json.RawMessage(`{"chino": ` + section + `}`)}
	reading, err := readApps(d)
	if err != nil || reading.section == nil {
		t.Fatalf("the section is no section schema 1 takes: %v", err)
	}
	m, err := json.Marshal(map[string]any{"capabilityVersion": 2, "service": addon, "extends": keptExtends(d)})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// appsEnv is portal-api with a key, an installed addon "requests" whose
// contributions are approved and on, the stand-in at its address, and a
// catalog.
type appsEnv struct {
	*tokenEnv
	addon   *standIn
	catalog *httptest.Server
	titles  map[string]string // catalog id -> its answer
	bearers []string          // what the catalog was asked with
	mu      sync.Mutex
}

func newAppsEnv(t *testing.T) *appsEnv {
	t.Helper()
	e := &appsEnv{tokenEnv: newTokenEnv(t), addon: newStandIn(t), titles: map[string]string{}}
	withPassKey(t, e.tokenEnv)
	e.api.calls = newAppsCalls()
	e.install("requests", appsExample, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), e.addon.srv.URL)
	e.catalog = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.bearers = append(e.bearers, r.Header.Get("Authorization"))
		answer, ok := e.titles[strings.TrimPrefix(r.URL.Path, "/api/v1/items/")]
		e.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(e.catalog.Close)
	e.api.catalog = catalog.New(e.catalog.URL)
	return e
}

// install registers an addon from its section, every contribution approved
// and on, its app switched on and reached at address.
func (e *appsEnv) install(addon, section string, at time.Time, address string) {
	e.t.Helper()
	m := manifestWith(e.t, addon, section)
	e.store.apps[addon] = model.App{Key: addon, Title: addon, Enabled: true, ProxyURL: address}
	e.store.addons[addon] = model.Addon{Key: addon, Title: addon, Manifest: m, ManifestSHA256: "sha", InstalledAt: at,
		AppEnabled: true, Contributions: model.ApproveContributions(nil, model.ContributionsOf(m), true)}
}

// change changes what the registry keeps of one contribution of addon.
func (e *appsEnv) change(addon, key string, f func(c *model.AddonContribution)) {
	ad := e.store.addons[addon]
	for i := range ad.Contributions {
		if ad.Contributions[i].Key == key {
			f(&ad.Contributions[i])
		}
	}
	e.store.addons[addon] = ad
}

// get asks a route as claims, and decodes a JSON answer into out.
func (e *appsEnv) get(claims map[string]any, target string, out any) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := e.do(claims, http.MethodGet, target, nil)
	if out != nil && rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			e.t.Fatalf("GET %s: %v\n%s", target, err, rec.Body)
		}
	}
	return rec
}

// post sends body as claims.
func (e *appsEnv) post(claims map[string]any, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader([]byte(body)))
	req.Header.Set("Authorization", "Bearer "+e.iss.Token(e.t, claims))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// code is a refusal's code.
func code(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var r struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	return r.Code
}

// listed is the list an app is answered.
type listed struct {
	Schema        int                  `json:"schema"`
	ReadAt        string               `json:"readAt"`
	Contributions []listedContribution `json:"contributions"`
	Newer         []newerContribution  `json:"newer"`
}

func (l listed) keys() []string {
	out := []string{}
	for _, c := range l.Contributions {
		out = append(out, c.Addon+"/"+c.Key)
	}
	return out
}

// cappedViewer is a viewer whose account has a rating cap.
func cappedViewer(age any) map[string]any {
	c := map[string]any{}
	for k, v := range viewerMedia {
		c[k] = v
	}
	c["max_rating"] = age
	return c
}

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

// mustRequest is a GET of target, without a sign-in.
func mustRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	return httptest.NewRequest(http.MethodGet, target, nil)
}

// httptestRequest is a request of method at target with body, without a
// sign-in.
func httptestRequest(method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

// aborted is the status fetchPicture answers for a picture whose connection
// was ended mid-way.
const aborted = -1

// fetchPicture asks for a picture without a sign-in, as an app does; a
// handler that ends the connection mid-way, as net/http does for
// ErrAbortHandler, answers aborted.
func fetchPicture(t *testing.T, e *appsEnv, target string) (resp *http.Response) {
	t.Helper()
	rec := newRecorder()
	defer func() {
		if v := recover(); v != nil {
			if v != http.ErrAbortHandler {
				panic(v)
			}
			resp = &http.Response{StatusCode: aborted, Header: rec.Header(), Body: http.NoBody}
		}
	}()
	e.h.ServeHTTP(rec, mustRequest(t, target))
	return rec.Result()
}
