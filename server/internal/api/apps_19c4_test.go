package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
)

const listRoute = "/api/portal/contributions/chino?schema=1"

// 19.C4: a signed-in person is answered their contributions, in the order an
// app shows them — by slot, then the addons as they were installed, then each
// addon's by its order — each with its addon, the addon's name, its key,
// slot, template, title and icon; the schema it is answered with, when it was
// read, and newer. One for admins is answered to an admin alone, whichever
// app they signed in through.
func TestRC19C4TheListIsThePersonsContributions(t *testing.T) {
	e := newAppsEnv(t)
	var l listed
	if rec := e.get(viewerMedia, listRoute, &l); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	want := []string{"requests/find", "requests/like", "requests/mine", "requests/discover", "requests/title"}
	if !slices.Equal(l.keys(), want) {
		t.Errorf("a viewer is answered %v, want %v", l.keys(), want)
	}
	if l.Schema != 1 || l.Newer == nil || len(l.Newer) != 0 {
		t.Errorf("schema %d, newer %v", l.Schema, l.Newer)
	}
	if _, err := time.Parse(time.RFC3339, l.ReadAt); err != nil {
		t.Errorf("readAt %q", l.ReadAt)
	}
	mine := l.Contributions[2]
	if mine != (listedContribution{Addon: "requests", AddonTitle: "requests", Key: "mine", Slot: "page", Template: "list",
		Title: "what I asked for", Icon: "inbox"}) {
		t.Errorf("a page is listed as %+v", mine)
	}
	for _, admin := range []map[string]any{adminMedia, adminPortal} {
		var la listed
		e.get(admin, listRoute, &la)
		if want := []string{"requests/find", "requests/asked", "requests/like", "requests/mine", "requests/discover", "requests/title"}; !slices.Equal(la.keys(), want) {
			t.Errorf("an admin is answered %v, want %v", la.keys(), want)
		}
	}
	if rec := e.do(nil, http.MethodGet, listRoute, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a sign-in: %d", rec.Code)
	}
}

// 19.C4: an app asks with the highest schema it knows and is answered with
// that or less; a list asked without one is refused, bad_value.
func TestRC19C4TheListIsAnsweredInASchemaTheAppKnows(t *testing.T) {
	e := newAppsEnv(t)
	for _, schema := range []string{"", "0", "-1", "one", "1.5"} {
		rec := e.get(viewerMedia, "/api/portal/contributions/chino?schema="+schema, nil)
		if rec.Code != http.StatusBadRequest || code(t, rec) != "bad_value" {
			t.Errorf("schema %q: %d %s", schema, rec.Code, rec.Body)
		}
	}
	var l listed
	e.get(viewerMedia, "/api/portal/contributions/chino?schema=7", &l)
	if l.Schema != 1 || len(l.Contributions) != 5 {
		t.Errorf("an app that knows schema 7 is answered %d with %d contributions", l.Schema, len(l.Contributions))
	}
}

// 19.C4: the list carries a tag; a request that names it is answered 304,
// with nothing, until the list changes — a contribution switched off.
func TestRC19C4TheListCarriesATag(t *testing.T) {
	e := newAppsEnv(t)
	first := e.get(viewerMedia, listRoute, nil)
	tag := first.Header().Get("ETag")
	if tag == "" || !strings.HasPrefix(tag, `"`) {
		t.Fatalf("the list's tag is %q", tag)
	}
	ask := func(claims map[string]any, tag string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, listRoute, nil)
		req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, claims))
		req.Header.Set("If-None-Match", tag)
		rec := newRecorder()
		e.h.ServeHTTP(rec, req)
		return rec.Result()
	}
	if resp := ask(viewerMedia, tag); resp.StatusCode != http.StatusNotModified || resp.ContentLength > 0 {
		t.Errorf("the tag it has: %d", resp.StatusCode)
	}
	if resp := ask(viewerMedia, `"another", W/`+tag); resp.StatusCode != http.StatusNotModified {
		t.Errorf("among others, weak: %d", resp.StatusCode)
	}
	if resp := ask(adminMedia, tag); resp.StatusCode != http.StatusOK {
		t.Errorf("an admin's list is another: %d", resp.StatusCode)
	}
	e.change("requests", "like", func(c *model.AddonContribution) { c.On = false })
	resp := ask(viewerMedia, tag)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("ETag") == tag {
		t.Errorf("after a switch: %d, tag %s", resp.StatusCode, resp.Header.Get("ETag"))
	}
}

// 19.C4: who is answered what. A contribution that waits for approval, one
// switched off, one whose row no longer covers what the manifest declares,
// one for admins asked by a viewer, any of an addon whose app is switched
// off, and everything for an account with a rating cap — whatever its value
// — for a client's service account and while portal-api has no key: none of
// them is in the list, and asked for, each is no_such_contribution, and the
// addon is never called.
func TestRC19C4WhatIsNotAnsweredIsNoContribution(t *testing.T) {
	cases := []struct {
		name   string
		claims map[string]any
		key    string
		change func(e *appsEnv)
	}{
		{"waiting", viewerMedia, "mine", func(e *appsEnv) {
			e.change("requests", "mine", func(c *model.AddonContribution) { c.Approved, c.ApprovedSlot = false, "" })
		}},
		{"switched off", viewerMedia, "mine", func(e *appsEnv) {
			e.change("requests", "mine", func(c *model.AddonContribution) { c.On = false })
		}},
		{"approved for less than it is handed now", viewerMedia, "like", func(e *appsEnv) {
			e.change("requests", "like", func(c *model.AddonContribution) { c.ApprovedHanded = []string{"title.kind"} })
		}},
		{"approved for admins, answered to everyone now", viewerMedia, "mine", func(e *appsEnv) {
			e.change("requests", "mine", func(c *model.AddonContribution) { c.ApprovedRole = model.ContributionForAdmins })
		}},
		{"for admins", viewerMedia, "asked", func(*appsEnv) {}},
		{"its app switched off", viewerMedia, "mine", func(e *appsEnv) {
			ad := e.store.addons["requests"]
			ad.AppEnabled = false
			e.store.addons["requests"] = ad
		}},
		{"a rating cap", cappedViewer(12), "mine", func(*appsEnv) {}},
		{"a rating cap of 0", cappedViewer(0), "mine", func(*appsEnv) {}},
		{"a rating cap that is no number", cappedViewer("twelve"), "mine", func(*appsEnv) {}},
		{"a rating cap beside claims gone wrong", func() map[string]any {
			c := cappedViewer(12)
			c["realm_access"] = "not an object"
			return c
		}(), "mine", func(*appsEnv) {}},
		{"a service account", authtest.ServiceAccount("sample", "zaentrum-user"), "mine", func(*appsEnv) {}},
		{"no key", viewerMedia, "mine", func(e *appsEnv) { e.api.pass = pass.NewKeeper("", &fakePassKeys{}) }},
	}
	for _, c := range cases {
		e := newAppsEnv(t)
		e.addon.json("/api/requests", map[string]any{"requests": []any{}})
		c.change(e)
		var l listed
		e.get(c.claims, listRoute, &l)
		if slices.Contains(l.keys(), "requests/"+c.key) {
			t.Errorf("%s: the list holds %s", c.name, c.key)
		}
		rec := e.get(c.claims, "/api/portal/contributions/chino/requests/"+c.key, nil)
		if rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
			t.Errorf("%s: its content is %d %s", c.name, rec.Code, rec.Body)
		}
		if c.key == "mine" {
			rec = e.post(c.claims, "/api/portal/contributions/chino/requests/mine/actions/withdraw", `{"id": 7}`)
			if rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
				t.Errorf("%s: its action is %d %s", c.name, rec.Code, rec.Body)
			}
		}
		if got := e.addon.seen(); len(got) != 0 {
			t.Errorf("%s: the addon was called %d times", c.name, len(got))
		}
		if c.claims["max_rating"] != nil || c.name == "a service account" || c.name == "no key" {
			if len(l.Contributions) != 0 {
				t.Errorf("%s: the list is %v, and empty for it", c.name, l.keys())
			}
		}
	}
}

// 19.C4: of all addons an app shows two groups in search, three sections on
// a title's page and four pages: those of the addons installed first.
func TestRC19C4AnAppShowsAsManyAsItsSlotsTake(t *testing.T) {
	e := newAppsEnv(t)
	for i, name := range []string{"later", "first", "last"} {
		at := []time.Time{time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)}[i]
		e.install(name, appsExample, at, e.addon.srv.URL)
	}
	var l listed
	e.get(adminMedia, listRoute, &l)
	bySlot := map[string][]string{}
	for _, c := range l.Contributions {
		bySlot[c.Slot] = append(bySlot[c.Slot], c.Addon+"/"+c.Key)
	}
	want := map[string][]string{
		"search.group":  {"first/find", "requests/find"},
		"title.section": {"first/asked", "first/like", "requests/asked"},
		"page":          {"first/mine", "first/discover", "requests/mine", "requests/discover"},
		"detail":        {"first/title", "requests/title", "later/title", "last/title"},
	}
	for slot, keys := range want {
		if !slices.Equal(bySlot[slot], keys) {
			t.Errorf("%s: %v, want %v", slot, bySlot[slot], keys)
		}
	}
	if rec := e.get(adminMedia, "/api/portal/contributions/chino/later/find?words=ee", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a group an app doesn't show is answered: %d", rec.Code)
	}
}

// passOfCall is the pass a call carried, checked against the set.
func (e *appsEnv) passOfCall(c addonCallSeen) pass.Claims {
	e.t.Helper()
	bearer, ok := strings.CutPrefix(c.Auth, "Bearer ")
	if !ok {
		e.t.Fatalf("the call carried %q", c.Auth)
	}
	tok, err := jwt.ParseSigned(bearer, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		e.t.Fatalf("the call's bearer is no pass: %v", err)
	}
	set := e.passSet()
	keys := set.Key(tok.Headers[0].KeyID)
	var claims pass.Claims
	if len(keys) != 1 || tok.Claims(keys[0].Key, &claims) != nil {
		e.t.Fatal("the call's pass does not check against the set")
	}
	return claims
}

// 19.C4: a group in search is prepared from its declared read: the words go
// to the addon as the value that takes them, with a pass, and the answer is
// mapped onto cards — those its when holds for, each with its title, line,
// sealed picture, badge in its tone, and what it opens. The app is answered
// the template's fields, never the addon's path or its answer.
func TestRC19C4AGroupInSearchIsPreparedFromItsRead(t *testing.T) {
	e := newAppsEnv(t)
	e.addon.json("/api/titles/find", []any{
		map[string]any{"id": 4711, "kind": "movie", "title": "The Daily Dweebs", "year": 2017, "poster": "/api/pictures/4711.png",
			"held": false, "state": "asked", "secret": "not for the app"},
		map[string]any{"id": 4712, "kind": "movie", "title": "Held already", "year": 2015, "held": true},
		map[string]any{"id": 4713, "kind": "series", "title": "No year", "held": false},
	})
	var out struct {
		Template, Addon, Key, Title string
		Items                       []map[string]any
	}
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee%20d", &out)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	calls := e.addon.seen()
	if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/titles/find" || calls[0].RawQuery != "q=ee+d" {
		t.Fatalf("the addon was called %+v", calls)
	}
	if p := e.passOfCall(calls[0]); p.Aud != "requests" || p.Sub != "user-viewer" || p.Role != "user" {
		t.Errorf("the pass names %+v", p)
	}
	if out.Template != "cards" || out.Addon != "requests" || out.Key != "find" || out.Title != "not in the library" {
		t.Errorf("the content is %+v", out)
	}
	if len(out.Items) != 2 {
		t.Fatalf("%d cards, the two its when holds for: %s", len(out.Items), rec.Body)
	}
	first := out.Items[0]
	if first["title"] != "The Daily Dweebs" || first["line"] != "2017" {
		t.Errorf("the first card: %v", first)
	}
	if b, _ := first["badge"].(map[string]any); b["text"] != "asked" || b["tone"] != "amber" {
		t.Errorf("the badge: %v", first["badge"])
	}
	if o, _ := first["open"].(map[string]any); o["key"] != "title" || fmt.Sprint(o["with"]) != "map[id:4711 kind:movie]" {
		t.Errorf("what it opens: %v", first["open"])
	}
	if pic, _ := first["picture"].(string); !strings.HasPrefix(pic, "/api/portal/contributions/chino/requests/pictures/") {
		t.Errorf("the picture's address is %q", first["picture"])
	}
	if _, ok := out.Items[1]["line"]; ok {
		t.Errorf("a line whose values are all missing is left out: %v", out.Items[1])
	}
	for _, leak := range []string{"/api/titles", "not for the app", e.addon.srv.URL, "4711.png"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the content holds %q", leak)
		}
	}
	for _, words := range []string{"", strings.Repeat("e", 201)} {
		rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words="+url.QueryEscape(words), nil)
		if rec.Code != http.StatusBadRequest || code(t, rec) != "bad_value" {
			t.Errorf("%d words: %d %s", len(words), rec.Code, rec.Body)
		}
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words="+strings.Repeat("é", 200), nil); rec.Code != http.StatusOK {
		t.Errorf("200 characters: %d", rec.Code)
	}
}

// 19.C4: only what a contribution declares is called. Values the request
// adds beside the declared ones go nowhere; a value of the wrong type, one
// its values don't name, one that would leave its segment, a value missing,
// an undeclared contribution or action: each is refused, and the addon is
// not called.
func TestRC19C4OnlyWhatIsDeclaredIsCalled(t *testing.T) {
	e := newAppsEnv(t)
	e.addon.json("/api/titles/find", []any{})
	e.addon.json("/api/titles/tv/7", map[string]any{"title": "x"})
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee&q=other&path=/api/admin&title=1", nil)
	calls := e.addon.seen()
	if rec.Code != http.StatusOK || len(calls) != 1 || calls[0].RawQuery != "q=ee" {
		t.Errorf("declared values only: %d %+v", rec.Code, calls)
	}
	rec = e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=series&id=7&extra=1", nil)
	calls = e.addon.seen()
	if rec.Code != http.StatusOK || len(calls) != 1 || calls[0].Path != "/api/titles/tv/7" || calls[0].RawQuery != "" {
		t.Errorf("a page for one thing, its values mapped: %d %+v", rec.Code, calls)
	}
	for _, target := range []string{
		"/api/portal/contributions/chino/requests/title?kind=series&id=seven",
		"/api/portal/contributions/chino/requests/title?kind=series&id=7.5",
		"/api/portal/contributions/chino/requests/title?kind=series&id=%207",
		"/api/portal/contributions/chino/requests/title?kind=book&id=7",
		"/api/portal/contributions/chino/requests/title?kind=..&id=7",
		"/api/portal/contributions/chino/requests/title?id=7",
		"/api/portal/contributions/chino/requests/find",
	} {
		if rec := e.get(viewerMedia, target, nil); rec.Code != http.StatusBadRequest || code(t, rec) != "bad_value" {
			t.Errorf("%s: %d %s", target, rec.Code, rec.Body)
		}
	}
	for _, target := range []string{
		"/api/portal/contributions/chino/requests/nothing",
		"/api/portal/contributions/chino/requests/actions",
		"/api/portal/contributions/chino/other/find?words=ee",
	} {
		if rec := e.get(viewerMedia, target, nil); rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
			t.Errorf("%s: %d %s", target, rec.Code, rec.Body)
		}
	}
	for _, target := range []string{
		"/api/portal/contributions/chino/requests/title/actions/delete",
		"/api/portal/contributions/chino/requests/find/actions/ask",
	} {
		if rec := e.post(viewerMedia, target, `{"id": 7, "title": "x"}`); rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
			t.Errorf("%s: %d %s", target, rec.Code, rec.Body)
		}
	}
	for _, body := range []string{`{"id": "7", "title": "x"}`, `{"id": 7}`, `{"id": 7.5, "title": "x"}`, `[7]`, `{"id": 7, "title": 8}`, `not json`} {
		if rec := e.post(viewerMedia, "/api/portal/contributions/chino/requests/title/actions/ask", body); rec.Code != http.StatusBadRequest || code(t, rec) != "bad_value" {
			t.Errorf("an action with %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if got := e.addon.seen(); len(got) != 0 {
		t.Errorf("the addon was called %d times: %+v", len(got), got)
	}
}

// 19.C4: a section on a title's page reads the title at the catalog with the
// person's own token, and is handed its kind and identities. A title the
// person may not see is no title there; one that lacks an identity the
// section takes is not asked for, and is answered empty.
func TestRC19C4ASectionReadsItsTitleWithThePersonsToken(t *testing.T) {
	e := newAppsEnv(t)
	e.titles["t-1"] = `{"id": "t-1", "type": "movie", "externalIds": {"tmdb": "123", "imdb": "tt9"}}`
	e.titles["t-2"] = `{"id": "t-2", "type": "series", "externalIds": {"tvdb": "55"}}`
	e.titles["t-3"] = `{"id": "t-3", "type": "episode", "externalIds": {"tmdb": "9"}}`
	e.addon.json("/api/titles/movie/123", map[string]any{"similar": []any{map[string]any{"title": "Like it", "kind": "movie", "id": 5}},
		"askedBy": "mia", "askedAt": "2026-11-28T10:00:00+01:00"})
	var out struct {
		Items []map[string]any
		Facts []map[string]any
	}
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/like?title=t-1", &out)
	if rec.Code != http.StatusOK || len(out.Items) != 1 || out.Items[0]["title"] != "Like it" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if calls := e.addon.seen(); len(calls) != 1 || calls[0].Path != "/api/titles/movie/123" {
		t.Errorf("the addon was called %+v", calls)
	}
	if len(e.bearers) != 1 || e.bearers[0] == "" || !strings.HasPrefix(e.bearers[0], "Bearer ") {
		t.Errorf("the catalog was asked with %v", e.bearers)
	}
	rec = e.get(adminMedia, "/api/portal/contributions/chino/requests/asked?title=t-1", &out)
	if rec.Code != http.StatusOK || len(out.Facts) != 2 || out.Facts[0]["text"] != "mia" || out.Facts[1]["time"] != "2026-11-28T09:00:00Z" {
		t.Errorf("facts: %d %s", rec.Code, rec.Body)
	}
	e.addon.seen()
	for _, id := range []string{"t-unseen", "t-3"} {
		rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/like?title="+id, nil)
		if rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
			t.Errorf("%s: %d %s", id, rec.Code, rec.Body)
		}
	}
	rec = e.get(viewerMedia, "/api/portal/contributions/chino/requests/like?title=t-2", &out)
	if rec.Code != http.StatusOK || len(out.Items) != 0 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("a title without the identity it takes: %d %s", rec.Code, rec.Body)
	}
	if calls := e.addon.seen(); len(calls) != 0 {
		t.Errorf("the addon was asked %d times for titles it was not to be", len(calls))
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/like", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("no title: %d", rec.Code)
	}
}

// 19.C4: two contributions of one addon that name the same read with the
// same values share one call, for one person, for ten seconds — at once too;
// another person's is their own, and after ten seconds, or an action, it is
// read again.
func TestRC19C4TwoContributionsWithOneReadAreOneCall(t *testing.T) {
	e := newAppsEnv(t)
	e.titles["t-1"] = `{"id": "t-1", "type": "movie", "externalIds": {"tmdb": "123"}}`
	release := make(chan struct{})
	e.addon.answer("/api/titles/movie/123", func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = w.Write([]byte(`{"similar": [], "askedBy": "mia"}`))
	})
	now := time.Now()
	e.api.calls.now = func() time.Time { return now }
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, key := range []string{"asked", "like"} {
		wg.Add(1)
		go func(i int, key string) {
			defer wg.Done()
			codes[i] = e.get(adminMedia, "/api/portal/contributions/chino/requests/"+key+"?title=t-1", nil).Code
		}(i, key)
	}
	time.Sleep(200 * time.Millisecond)
	close(release)
	wg.Wait()
	if codes[0] != http.StatusOK || codes[1] != http.StatusOK {
		t.Fatalf("answered %v", codes)
	}
	if calls := e.addon.seen(); len(calls) != 1 {
		t.Errorf("two sections with one read: %d calls", len(calls))
	}
	e.get(adminMedia, "/api/portal/contributions/chino/requests/like?title=t-1", nil)
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/like?title=t-1", nil)
	if calls := e.addon.seen(); len(calls) != 1 {
		t.Errorf("within ten seconds, the admin's is kept and the viewer's is their own: %d calls", len(calls))
	}
	now = now.Add(11 * time.Second)
	e.get(adminMedia, "/api/portal/contributions/chino/requests/like?title=t-1", nil)
	if calls := e.addon.seen(); len(calls) != 1 {
		t.Errorf("after ten seconds: %d calls", len(calls))
	}
	e.addon.json("/api/requests/7/withdraw", map[string]any{})
	e.post(adminMedia, "/api/portal/contributions/chino/requests/mine/actions/withdraw", `{"id": 7}`)
	e.get(adminMedia, "/api/portal/contributions/chino/requests/like?title=t-1", nil)
	if calls := e.addon.seen(); len(calls) != 2 {
		t.Errorf("after an action the read is made again: %d calls", len(calls))
	}
}

// 19.C4: the bounds of a call hold, and each is answered its code: a read
// not answered in time, 5 seconds and 3 for a group in search, addon_timeout;
// an answer larger than 256 KiB, one that is no JSON, a failure, a list that
// is none, addon_failed; more than 60 reads or 10 actions a minute for one
// person and one addon, too_many.
func TestRC19C4TheBoundsOfACallHold(t *testing.T) {
	if b := newAppsCalls(); b.readBound != 5*time.Second || b.searchBound != 3*time.Second || b.actionBound != 10*time.Second ||
		b.reads.Burst != 60 || b.reads.Every != time.Second || b.actions.Burst != 10 || b.actions.Every != 6*time.Second {
		t.Errorf("the bounds are %+v", b)
	}
	e := newAppsEnv(t)
	e.api.calls.searchBound, e.api.calls.readBound = 100*time.Millisecond, 300*time.Millisecond
	slow := func(d time.Duration) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(d):
			case <-r.Context().Done():
			}
			_, _ = w.Write([]byte(`[]`))
		}
	}
	e.addon.answer("/api/titles/find", slow(200*time.Millisecond))
	e.addon.answer("/api/requests", slow(200*time.Millisecond))
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", nil); rec.Code != http.StatusGatewayTimeout || code(t, rec) != "addon_timeout" {
		t.Errorf("a group in search past its bound: %d %s", rec.Code, rec.Body)
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/mine", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("a page's list within its bound, but no list: %d %s", rec.Code, rec.Body)
	}
	big := `{"requests": [` + strings.Repeat(`{"title": "x"},`, 256<<10/14) + `{}]}`
	for name, h := range map[string]func(http.ResponseWriter, *http.Request){
		"larger than 256 KiB": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(big)) },
		"no JSON":             func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`<html>`)) },
		"two answers":         func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{} {}`)) },
		"a failure":           func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) },
		"refused":             func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusForbidden) },
		"a redirect":          func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", http.StatusFound) },
		"a list that is none": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"requests": "none"}`)) },
	} {
		e.api.calls = newAppsCalls()
		e.addon.answer("/api/requests", h)
		if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/mine", nil); rec.Code != http.StatusBadGateway || code(t, rec) != "addon_failed" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	e.api.calls = newAppsCalls()
	e.addon.json("/api/titles/find", []any{})
	for i := 1; i <= 61; i++ {
		rec := e.get(viewerMedia, fmt.Sprintf("/api/portal/contributions/chino/requests/find?words=w%d", i), nil)
		switch {
		case i <= 60 && rec.Code != http.StatusOK:
			t.Fatalf("read %d: %d", i, rec.Code)
		case i == 61 && (rec.Code != http.StatusTooManyRequests || code(t, rec) != "too_many" || rec.Header().Get("Retry-After") == ""):
			t.Errorf("read 61: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := e.get(adminMedia, "/api/portal/contributions/chino/requests/find?words=w1", nil); rec.Code != http.StatusOK {
		t.Errorf("another person's reads are their own: %d", rec.Code)
	}
	e.addon.json("/api/requests/7/withdraw", map[string]any{})
	for i := 1; i <= 11; i++ {
		rec := e.post(viewerMedia, "/api/portal/contributions/chino/requests/mine/actions/withdraw", `{"id": 7}`)
		switch {
		case i <= 10 && rec.Code != http.StatusOK:
			t.Fatalf("action %d: %d %s", i, rec.Code, rec.Body)
		case i == 11 && rec.Code != http.StatusTooManyRequests:
			t.Errorf("action 11: %d", rec.Code)
		}
	}
}

// pngOf is a small PNG.
func pngOf(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// 19.C4: a picture is a path at the addon under its section's pictures; the
// content names an address of portal-api's own for it, sealed for the
// person and for 24 hours. The address needs no sign-in: portal-api fetches
// the picture at the addon with a pass for whom it was made and passes it
// on, a JPEG, PNG or WebP of 2 MiB at the most. A seal changed, of another
// addon, or ended, is no picture; a picture an answer names on another host,
// or outside the pictures, is left out.
func TestRC19C4PicturesAreSealedAndEnd(t *testing.T) {
	e := newAppsEnv(t)
	img := pngOf(t)
	e.addon.answer("/api/pictures/4711.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(img) })
	e.addon.answer("/api/pictures/page.html", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html><script>")) })
	e.addon.answer("/api/pictures/huge.png", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(append(img, make([]byte, 2<<20)...))
	})
	rows := []any{}
	for _, p := range []string{"/api/pictures/4711.png", "/api/pictures/page.html", "/api/pictures/huge.png",
		"https://elsewhere.example.org/x.png", "//elsewhere.example.org/x.png", "/api/other/x.png", "/api/pictures/../x.png",
		"javascript:alert(1)", "/api/pictures/x.png?size=w300"} {
		rows = append(rows, map[string]any{"title": p, "poster": p, "held": false})
	}
	e.addon.json("/api/titles/find", rows)
	var out struct{ Items []map[string]any }
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", &out)
	pictures := map[string]string{}
	for _, it := range out.Items {
		if p, ok := it["picture"].(string); ok {
			pictures[it["title"].(string)] = p
		}
	}
	if len(pictures) != 4 {
		t.Fatalf("pictures under the section's: %v", pictures)
	}
	for _, left := range []string{"https://elsewhere.example.org/x.png", "//elsewhere.example.org/x.png", "/api/other/x.png", "/api/pictures/../x.png", "javascript:alert(1)"} {
		if _, ok := pictures[left]; ok {
			t.Errorf("%s is given an address", left)
		}
	}
	e.addon.seen()
	get := func(target string) *http.Response {
		rec := newRecorder()
		e.h.ServeHTTP(rec, mustRequest(t, target))
		return rec.Result()
	}
	resp := get(pictures["/api/pictures/4711.png"])
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(resp.Body)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || !bytes.Equal(body.Bytes(), img) {
		t.Fatalf("the picture, without a sign-in: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(resp.Header.Get("Cache-Control"), "private, max-age=") {
		t.Errorf("headers %v", resp.Header)
	}
	calls := e.addon.seen()
	if len(calls) != 1 || calls[0].Path != "/api/pictures/4711.png" {
		t.Fatalf("the addon was asked %+v", calls)
	}
	if p := e.passOfCall(calls[0]); p.Sub != "user-viewer" || p.Aud != "requests" || p.Role != "user" {
		t.Errorf("fetched with a pass for %+v", p)
	}
	if resp := get(pictures["/api/pictures/x.png?size=w300"]); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("a picture the addon doesn't have: %d", resp.StatusCode)
	}
	if calls := e.addon.seen(); len(calls) != 1 || calls[0].RawQuery != "size=w300" {
		t.Errorf("a picture's query: %+v", calls)
	}
	for name, target := range map[string]string{
		"no picture":         pictures["/api/pictures/page.html"],
		"larger than 2 MiB":  pictures["/api/pictures/huge.png"],
		"a seal changed":     pictures["/api/pictures/4711.png"][:len(pictures["/api/pictures/4711.png"])-4] + "AAAA",
		"of another addon":   strings.Replace(pictures["/api/pictures/4711.png"], "/requests/", "/other/", 1),
		"a pass for a seal":  "/api/portal/contributions/chino/requests/pictures/" + strings.TrimPrefix(e.addonPass(t), "Bearer "),
		"no seal at all":     "/api/portal/contributions/chino/requests/pictures/x",
		"a seal of no key's": "/api/portal/contributions/chino/requests/pictures/eyJhbGciOiJFUzI1NiJ9.e30.AAAA",
	} {
		resp := get(target)
		want := http.StatusNotFound
		if name == "no picture" || name == "larger than 2 MiB" {
			want = http.StatusBadGateway
		}
		if resp.StatusCode != want {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// 24 hours on, the address ends.
	later := time.Now().Add(24*time.Hour + time.Minute)
	e.api.pass.WithClock(func() time.Time { return later })
	if resp := get(pictures["/api/pictures/4711.png"]); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a day on: %d", resp.StatusCode)
	}
}

// addonPass is a pass portal-api signed, as an addon received it.
func (e *appsEnv) addonPass(t *testing.T) string {
	t.Helper()
	e.addon.json("/api/titles/find", []any{})
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=pass", nil)
	calls := e.addon.seen()
	if len(calls) == 0 {
		t.Fatal("no call")
	}
	return calls[len(calls)-1].Auth
}

// 19.C4: an action is the declared POST at the addon with the values of its
// with, typed, in its body as declared, with a pass; it answers done's
// sentence filled. The addon refusing it is addon_refused.
func TestRC19C4AnActionIsTheDeclaredPost(t *testing.T) {
	e := newAppsEnv(t)
	e.addon.json("/api/titles/movie/7", map[string]any{"id": 7, "title": "Wing It!", "canAsk": true, "year": 2023,
		"similar": []any{map[string]any{"title": "Sprite Fright"}}})
	var page map[string]any
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id=7", &page)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	actions, _ := page["actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("the page's actions: %s", rec.Body)
	}
	ask := actions[0].(map[string]any)
	if ask["key"] != "ask" || ask["label"] != "request" || fmt.Sprint(ask["with"]) != "map[id:7 title:Wing It!]" {
		t.Errorf("the action is offered as %v", ask)
	}
	if page["title"] != "Wing It!" || fmt.Sprint(page["sections"]) != "[map[items:[map[title:Sprite Fright]] title:more]]" {
		t.Errorf("the page: %s", rec.Body)
	}
	e.addon.seen()
	with, _ := json.Marshal(ask["with"])
	e.addon.answer("/api/requests", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusCreated) })
	rec = e.post(viewerMedia, "/api/portal/contributions/chino/requests/title/actions/ask", string(with))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"done":{"toast":"Asked for Wing It!"}}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	calls := e.addon.seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/api/requests" || calls[0].RawQuery != "" ||
		calls[0].Body != `{"id":7,"title":"Wing It!"}` || calls[0].Header.Get("Content-Type") != "application/json" {
		t.Fatalf("the addon received %+v", calls)
	}
	if p := e.passOfCall(calls[0]); p.Aud != "requests" || p.Sub != "user-viewer" {
		t.Errorf("the action's pass: %+v", p)
	}
	e.addon.answer("/api/requests", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "asked already", http.StatusConflict) })
	if rec := e.post(viewerMedia, "/api/portal/contributions/chino/requests/title/actions/ask", string(with)); rec.Code != http.StatusConflict || code(t, rec) != "addon_refused" {
		t.Errorf("refused: %d %s", rec.Code, rec.Body)
	}
	e.addon.answer("/api/requests", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", http.StatusBadGateway) })
	if rec := e.post(viewerMedia, "/api/portal/contributions/chino/requests/title/actions/ask", string(with)); rec.Code != http.StatusBadGateway || code(t, rec) != "addon_failed" {
		t.Errorf("failed: %d %s", rec.Code, rec.Body)
	}
	// A row's action fills its path.
	e.addon.json("/api/requests/12/withdraw", map[string]any{"title": "Wing It!"})
	if rec := e.post(viewerMedia, "/api/portal/contributions/chino/requests/mine/actions/withdraw", `{"id": 12}`); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"done":{"toast":"Withdrew Wing It!"}}` {
		t.Errorf("a row's action: %d %s", rec.Code, rec.Body)
	}
	if calls := e.addon.seen(); len(calls) != 3 || calls[2].Path != "/api/requests/12/withdraw" || calls[2].Body != "" {
		t.Errorf("the row's call: %+v", calls)
	}
	// Not offered where its when doesn't hold.
	e.api.calls = newAppsCalls()
	e.addon.json("/api/titles/movie/8", map[string]any{"id": 8, "title": "Asked", "canAsk": false})
	page = nil
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id=8", &page)
	if _, ok := page["actions"]; ok {
		t.Errorf("an action whose when doesn't hold: %v", page["actions"])
	}
}

// 19.C4: what an addon answers is bounded and mapped, never passed through:
// a value is plain text — markup stays its characters, a control or
// bidirectional formatting character is a space — cut to its field's limit
// with "…"; no field the template doesn't name reaches the app; a list is
// held to its limit; and what can't be mapped is the addon's failure.
func TestRC19C4HostileAnswersAreBoundedAndMapped(t *testing.T) {
	e := newAppsEnv(t)
	hostile := "<script>alert(1)</script>‮\u0007" + strings.Repeat("x", 100)
	requests := []any{}
	for i := 0; i < 500; i++ {
		requests = append(requests, map[string]any{"title": hostile, "year": map[string]any{"html": "<b>"}, "id": i,
			"state": "asked", "askedAt": "yesterday", "libraryId": "<img src=x>", "onclick": "x()", "kind": "movie"})
	}
	e.addon.json("/api/requests", map[string]any{"requests": requests, "html": "<iframe>"})
	var out struct {
		Items []map[string]any
		Empty string
	}
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/mine", &out)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(out.Items) != 50 || out.Empty != "You asked for nothing yet." {
		t.Fatalf("%d rows, 50 at the most; empty %q", len(out.Items), out.Empty)
	}
	row := out.Items[0]
	title := row["title"].(string)
	if !strings.HasPrefix(title, "<script>alert(1)</script>  ") || len([]rune(title)) != 80 || !strings.HasSuffix(title, "…") {
		t.Errorf("the title is %q", title)
	}
	if strings.ContainsAny(title, "‮\u0007") {
		t.Errorf("a control character reached the app: %q", title)
	}
	if row["line"] != `{"html":"<b>"}` {
		t.Errorf("an object is written as its text: %v", row["line"])
	}
	if _, ok := row["time"]; ok {
		t.Errorf("a time that is none: %v", row["time"])
	}
	if o := row["open"].(map[string]any); o["item"] != "<img src=x>" {
		t.Errorf("open: %v", o)
	}
	if st := row["status"].(map[string]any); st["state"] != "warning" || st["text"] != "asked" {
		t.Errorf("status: %v", st)
	}
	for _, name := range []string{"onclick", "html", "id", "kind", "libraryId", "state", "askedAt", "year"} {
		if _, ok := row[name]; ok {
			t.Errorf("the field %q of the answer reached the app", name)
		}
	}
	if strings.Contains(rec.Body.String(), "iframe") || strings.Contains(rec.Body.String(), "x()") {
		t.Errorf("the answer's other fields reached the app")
	}
	a := row["actions"].([]any)[0].(map[string]any)
	if a["confirm"] != plain("Withdraw "+hostile+"?", maxActionAsk) || a["danger"] != true {
		t.Errorf("the row's action: %v", a)
	}

	// A group's cards: 20 at the most.
	many := []any{}
	for i := 0; i < 100; i++ {
		many = append(many, map[string]any{"title": fmt.Sprint(i), "held": false})
	}
	e.addon.json("/api/titles/find", many)
	var group struct{ Items []map[string]any }
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", &group)
	if len(group.Items) != 20 {
		t.Errorf("%d cards, 20 at the most", len(group.Items))
	}
	// An answer that is no list where cards take one; a detail that is no
	// object.
	e.addon.json("/api/titles/find", map[string]any{"titles": []any{}})
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=other", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("cards of no list: %d", rec.Code)
	}
	e.addon.json("/api/titles/movie/9", []any{})
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id=9", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("a detail of no object: %d", rec.Code)
	}
}

// 19.C4: a page with rows of cards reads each row; a row with nothing in it
// and one that failed are left out; where every row failed, the page did.
func TestRC19C4APagesRowThatFailedIsLeftOut(t *testing.T) {
	e := newAppsEnv(t)
	e.addon.json("/api/discover/popular", []any{map[string]any{"title": "Spring"}})
	e.addon.answer("/api/discover/new", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) })
	var out struct {
		Rows  []map[string]any
		Empty string
	}
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/discover", &out)
	if rec.Code != http.StatusOK || len(out.Rows) != 1 || out.Rows[0]["title"] != "popular" || out.Empty != "Nothing to discover." {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.api.calls = newAppsCalls()
	e.addon.json("/api/discover/popular", []any{})
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/discover", &out); rec.Code != http.StatusOK || len(out.Rows) != 0 {
		t.Errorf("an empty row and a failed one: %d %s", rec.Code, rec.Body)
	}
	e.api.calls = newAppsCalls()
	e.addon.answer("/api/discover/popular", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) })
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/discover", nil); rec.Code != http.StatusBadGateway || code(t, rec) != "addon_failed" {
		t.Errorf("every row failed: %d %s", rec.Code, rec.Body)
	}
}

// 19.C4: on these routes the person's token never reaches the addon: a read,
// a row's read, an action and a picture each carry a pass, and nothing of
// the person's request.
func TestRC19C4ThePersonsTokenNeverReachesTheAddon(t *testing.T) {
	e := newAppsEnv(t)
	e.titles["t-1"] = `{"id": "t-1", "type": "movie", "externalIds": {"tmdb": "123"}}`
	e.addon.json("/api/titles/find", []any{map[string]any{"title": "x", "held": false, "poster": "/api/pictures/a.png"}})
	e.addon.json("/api/titles/movie/123", map[string]any{"similar": []any{}})
	e.addon.json("/api/discover/popular", []any{})
	e.addon.json("/api/discover/new", []any{})
	e.addon.json("/api/requests/1/withdraw", map[string]any{})
	img := pngOf(t)
	e.addon.answer("/api/pictures/a.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(img) })
	token := e.iss.Token(t, viewerMedia)
	send := func(method, target, body string) *http.Response {
		req := mustRequest(t, target)
		req.Method = method
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Cookie", "session=the-persons-cookie")
		if body != "" {
			req.Body = http.NoBody
			req, _ = http.NewRequest(method, target, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Cookie", "session=the-persons-cookie")
		}
		rec := newRecorder()
		e.h.ServeHTTP(rec, req)
		return rec.Result()
	}
	var group struct{ Items []map[string]any }
	resp := send(http.MethodGet, "/api/portal/contributions/chino/requests/find?words=ee", "")
	_ = json.NewDecoder(resp.Body).Decode(&group)
	send(http.MethodGet, "/api/portal/contributions/chino/requests/like?title=t-1", "")
	send(http.MethodGet, "/api/portal/contributions/chino/requests/discover", "")
	send(http.MethodPost, "/api/portal/contributions/chino/requests/mine/actions/withdraw", `{"id": 1}`)
	send(http.MethodGet, group.Items[0]["picture"].(string), "")
	calls := e.addon.seen()
	if len(calls) != 6 {
		t.Fatalf("%d calls: %+v", len(calls), calls)
	}
	for _, c := range calls {
		for name, values := range c.Header {
			for _, v := range values {
				if strings.Contains(v, token) || strings.Contains(v, "the-persons-cookie") {
					t.Errorf("%s %s: the person's request reached the addon in %s", c.Method, c.Path, name)
				}
			}
		}
		if p := e.passOfCall(c); p.Aud != "requests" || p.Sub != "user-viewer" {
			t.Errorf("%s %s: %+v", c.Method, c.Path, p)
		}
	}
}

// 19.C4, 19.9: the app sends the person's language with every call, and
// portal-api passes it on to the addon's read and action: the first five
// ranges of Accept-Language, each a language range with its weight where
// that is one, and nothing else of the header. A read is kept for one
// language: the same read in another is another call. Without one, none goes
// on.
func TestRC19C4ThePersonsLanguageGoesOnToTheAddon(t *testing.T) {
	e := newAppsEnv(t)
	e.addon.json("/api/titles/find", []any{})
	e.addon.json("/api/requests/7/withdraw", map[string]any{})
	send := func(method, target, body, lang string) {
		t.Helper()
		req := mustRequest(t, target)
		if body != "" {
			req = httptestRequest(method, target, body)
		}
		req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, viewerMedia))
		if lang != "" {
			req.Header["Accept-Language"] = []string{lang}
		}
		rec := newRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, target, rec.Code, rec.Body)
		}
	}
	for i, c := range []struct{ sent, passed string }{
		{"de-CH, de;q=0.9, en;q=0.8", "de-CH, de;q=0.9, en;q=0.8"},
		{"rm,de-CH;Q=1.0,de ; q=0.8,fr;q=0.7,it;q=0.6,en;q=0.5,es;q=0.4", "rm, de-CH;q=1.0, de;q=0.8, fr;q=0.7, it;q=0.6"},
		{"<script>, de\r\nX-Injected: 1, sr-Latn-RS, en;q=abc, x-aaaaaaaaaa, *", "sr-Latn-RS, en, *"},
		{"", ""},
		{"<b>, ;q=1", ""},
	} {
		send(http.MethodGet, fmt.Sprintf("/api/portal/contributions/chino/requests/find?words=w%d", i), "", c.sent)
		calls := e.addon.seen()
		if len(calls) != 1 {
			t.Fatalf("%q: %d calls", c.sent, len(calls))
		}
		if got, ok := calls[0].Header["Accept-Language"]; c.passed == "" && ok || c.passed != "" && (len(got) != 1 || got[0] != c.passed) {
			t.Errorf("Accept-Language %q went on as %q, want %q", c.sent, got, c.passed)
		}
		for name := range calls[0].Header {
			if name == "X-Injected" {
				t.Errorf("%q: a header of its own reached the addon", c.sent)
			}
		}
	}
	// One read, two languages: two calls; the same language again: kept.
	send(http.MethodGet, "/api/portal/contributions/chino/requests/find?words=same", "", "de")
	send(http.MethodGet, "/api/portal/contributions/chino/requests/find?words=same", "", "fr")
	send(http.MethodGet, "/api/portal/contributions/chino/requests/find?words=same", "", "de")
	if calls := e.addon.seen(); len(calls) != 2 || calls[0].Header.Get("Accept-Language") != "de" || calls[1].Header.Get("Accept-Language") != "fr" {
		t.Errorf("one read in two languages: %+v", calls)
	}
	send(http.MethodPost, "/api/portal/contributions/chino/requests/mine/actions/withdraw", `{"id": 7}`, "it-CH, it;q=0.5")
	if calls := e.addon.seen(); len(calls) != 1 || calls[0].Header.Get("Accept-Language") != "it-CH, it;q=0.5" {
		t.Errorf("the action: %+v", calls)
	}
}
