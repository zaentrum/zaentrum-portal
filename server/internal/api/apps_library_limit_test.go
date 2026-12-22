package api

import (
	"maps"
	"net/http"
	"slices"
	"testing"
)

// librariesViewer is the viewer with a libraries claim of value on their
// token: an account limited to some libraries (P.C5).
func librariesViewer(value any) map[string]any {
	c := maps.Clone(viewerMedia)
	c["libraries"] = value
	return c
}

// libraryLimits are the tokens of an account limited to some libraries. The
// claim's presence is what counts: whatever it holds, the account is limited.
func libraryLimits() map[string]map[string]any {
	broken := librariesViewer([]string{"kids"})
	broken["realm_access"] = "not an object"
	admin := maps.Clone(adminMedia)
	admin["libraries"] = []string{"kids"}
	both := librariesViewer([]string{"kids"})
	both["max_rating"] = 12
	return map[string]map[string]any{
		"one library":                  librariesViewer([]string{"kids"}),
		"two libraries":                librariesViewer([]string{"kids", "shows"}),
		"a claim that is no list":      librariesViewer("kids"),
		"an empty list":                librariesViewer([]string{}),
		"a claim of null":              librariesViewer(nil),
		"a claim of false":             librariesViewer(false),
		"beside claims gone wrong":     broken,
		"an admin with a library list": admin,
		"beside a rating cap":          both,
	}
}

// doorsEnv is the example addon with something to answer at every door.
func doorsEnv(t *testing.T) *appsEnv {
	t.Helper()
	e := newAppsEnv(t)
	e.titles["t-1"] = `{"id": "t-1", "type": "movie", "externalIds": {"tmdb": "123"}}`
	e.addon.json("/api/titles/find", []any{map[string]any{"title": "x", "held": false}})
	e.addon.json("/api/titles/movie/123", map[string]any{"askedBy": "a", "similar": []any{}})
	e.addon.json("/api/titles/movie/7", map[string]any{"title": "x", "canAsk": true, "similar": []any{}})
	e.addon.json("/api/requests", map[string]any{"requests": []any{}})
	e.addon.json("/api/discover/popular", []any{})
	e.addon.json("/api/discover/new", []any{})
	e.addon.json("/api/requests/7/withdraw", map[string]any{})
	e.addon.json("/api/requests", map[string]any{"requests": []any{}})
	return e
}

// The content of every contribution and every declared action of the
// example, as an app asks for them.
var (
	contentDoors = []string{
		"/api/portal/contributions/chino/requests/find?words=ee",
		"/api/portal/contributions/chino/requests/asked?title=t-1",
		"/api/portal/contributions/chino/requests/like?title=t-1",
		"/api/portal/contributions/chino/requests/mine",
		"/api/portal/contributions/chino/requests/discover",
		"/api/portal/contributions/chino/requests/title?kind=movie&id=7",
	}
	actionDoors = map[string]string{
		"/api/portal/contributions/chino/requests/mine/actions/withdraw": `{"id": 7}`,
		"/api/portal/contributions/chino/requests/title/actions/ask":     `{"id": 7, "title": "x"}`,
	}
)

// 19.4.5: an account limited to some libraries is answered as one with a
// rating cap is, at every door an app has for addons: the list, which the
// apps' menus are made of, is empty; each contribution's content, with any
// progress in it, and each action is no_such_contribution; and no pass is
// signed, since no call reaches the addon.
func TestAnAccountLimitedToLibrariesIsAnsweredNothingOfAnAddon(t *testing.T) {
	for name, claims := range libraryLimits() {
		e := doorsEnv(t)
		var l listed
		if rec := e.get(claims, listRoute, &l); rec.Code != http.StatusOK || l.Contributions == nil || len(l.Contributions) != 0 {
			t.Errorf("%s: the list is %d %v, and empty for it", name, rec.Code, l.keys())
		}
		for _, door := range contentDoors {
			rec := e.get(claims, door, nil)
			if rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
				t.Errorf("%s: GET %s is %d %s", name, door, rec.Code, rec.Body)
			}
		}
		for door, body := range actionDoors {
			rec := e.post(claims, door, body)
			if rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
				t.Errorf("%s: POST %s is %d %s", name, door, rec.Code, rec.Body)
			}
		}
		if got := e.addon.seen(); len(got) != 0 {
			t.Errorf("%s: the addon was handed %d passes", name, len(got))
		}
	}
}

// The doors above are doors: an account without a limit is answered at every
// one of them that its role has, so what the test above refuses is refused
// for the limit.
func TestAnAccountWithoutALibraryLimitIsAnsweredAtEveryDoor(t *testing.T) {
	e := doorsEnv(t)
	for _, door := range contentDoors {
		if rec := e.get(adminMedia, door, nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s is %d %s", door, rec.Code, rec.Body)
		}
	}
	for door, body := range actionDoors {
		if rec := e.post(adminMedia, door, body); rec.Code != http.StatusOK {
			t.Errorf("POST %s is %d %s", door, rec.Code, rec.Body)
		}
	}
}

// Taking the limit away brings the contributions back at the next read: the
// limit is read from each request's token, and nothing of it is kept. The
// same holds the other way, also for a content already read and kept.
func TestALibraryLimitIsReadAtEveryRead(t *testing.T) {
	e := doorsEnv(t)
	const mine = "/api/portal/contributions/chino/requests/mine"
	limited := librariesViewer([]string{"kids"})

	var before listed
	first := e.get(viewerMedia, listRoute, &before)
	if rec := e.get(viewerMedia, mine, nil); rec.Code != http.StatusOK || len(before.Contributions) == 0 {
		t.Fatalf("without a limit: %v, content %d %s", before.keys(), rec.Code, rec.Body)
	}

	// Limited: the list an app kept is not confirmed, and the content read
	// a moment ago is not answered.
	req := mustRequest(t, listRoute)
	req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, limited))
	req.Header.Set("If-None-Match", first.Header().Get("ETag"))
	held := newRecorder()
	e.h.ServeHTTP(held, req)
	if held.Code != http.StatusOK {
		t.Errorf("a list kept from before the limit: %d", held.Code)
	}
	if rec := e.get(limited, mine, nil); rec.Code != http.StatusNotFound {
		t.Errorf("a content kept from before the limit: %d %s", rec.Code, rec.Body)
	}

	// The limit taken away.
	req = mustRequest(t, listRoute)
	req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, viewerMedia))
	req.Header.Set("If-None-Match", held.Header().Get("ETag"))
	back := newRecorder()
	e.h.ServeHTTP(back, req)
	if back.Code != http.StatusOK {
		t.Errorf("the empty list kept while limited: %d", back.Code)
	}
	var after listed
	e.get(viewerMedia, listRoute, &after)
	if !slices.Equal(after.keys(), before.keys()) {
		t.Errorf("after the limit: %v, want %v", after.keys(), before.keys())
	}
	if rec := e.get(viewerMedia, mine, nil); rec.Code != http.StatusOK {
		t.Errorf("the content after the limit: %d %s", rec.Code, rec.Body)
	}
}
