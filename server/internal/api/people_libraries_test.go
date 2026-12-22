package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
)

// librariesAt are the libraries the account id holds in the identity provider,
// sorted: it promises no order.
func librariesAt(e *peopleEnv, id string) string {
	attrs, _ := e.kc.User(id)["attributes"].(map[string]any)
	raw, _ := json.Marshal(attrs["libraries"])
	var ids []string
	_ = json.Unmarshal(raw, &ids)
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

// An id the catalog no longer names stays on an account through a change of
// the others, and is never newly given: not to an account that does not hold
// it, not again once it was taken off.
func TestPC5ALibraryTheCatalogNoLongerNames(t *testing.T) {
	e, libs, _ := newRightsEnv(t)
	holder := e.kc.Add(kctest.Seed{ID: "user-ben", Username: "ben", FirstName: "Ben", Roles: []string{kctest.UserRole},
		Attributes: map[string][]string{"libraries": {"kids", "attic"}}})
	const no = "The catalog has no library with that id.\n"

	rec := e.patch(adminPortal, holder, map[string]any{"libraries": []string{"attic", "shows"}})
	if rec.Code != http.StatusOK || librariesAt(e, holder) != "attic shows" {
		t.Fatalf("kept beside another: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}
	if rec = e.patch(adminPortal, holder, map[string]any{"onlyLibraries": []string{"attic"}}); rec.Code != http.StatusOK || librariesAt(e, holder) != "attic" {
		t.Errorf("kept alone, as zae sends it: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}

	writes := len(e.kc.CallsMatching("PUT"))
	for name, c := range map[string]struct {
		id  string
		ids []string
	}{
		"one it never held, beside one it holds": {holder, []string{"attic", "cellar"}},
		"another account's":                      {"user-mia", []string{"attic"}},
	} {
		if rec := e.patch(adminPortal, c.id, map[string]any{"libraries": c.ids, "maxStreams": 2}); rec.Code != http.StatusBadRequest || rec.Body.String() != no {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body)
		}
	}
	if n := len(e.kc.CallsMatching("PUT")); n != writes {
		t.Errorf("%d writes at the identity provider for refused changes", n-writes)
	}

	// Taken off, it is as unknown as any other.
	if rec = e.patch(adminPortal, holder, map[string]any{"libraries": []string{"kids"}}); rec.Code != http.StatusOK {
		t.Fatalf("taken off: %d %s", rec.Code, rec.Body)
	}
	if rec = e.patch(adminPortal, holder, map[string]any{"libraries": []string{"kids", "attic"}}); rec.Code != http.StatusBadRequest || librariesAt(e, holder) != "kids" {
		t.Errorf("given again: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}

	// While the catalog does not say, no list is written, a held one either;
	// the rest of the account still changes, and the libraries stay.
	libs.err = errors.New("no answer")
	if rec = e.patch(adminPortal, holder, map[string]any{"libraries": []string{"kids"}}); rec.Code != http.StatusBadGateway {
		t.Errorf("a list while the catalog does not say: %d %s", rec.Code, rec.Body)
	}
	if rec = e.patch(adminPortal, holder, map[string]any{"maxHeight": 720, "displayName": "Ben B"}); rec.Code != http.StatusOK || librariesAt(e, holder) != "kids" {
		t.Errorf("the rest: %d %s, holds %s", rec.Code, rec.Body, librariesAt(e, holder))
	}
}

// With ifLibraries a change holds only over that list, compared as a set:
// else nothing of it is written. Without it there is no condition, as
// `zae portal people set` sends none.
func TestPC5AChangeHoldsOnlyOverTheListItWasMadeOver(t *testing.T) {
	const changed = `"libraries_changed"`
	const sentence = `"The libraries of Ben have changed. Nothing was saved."`
	// wider asks for both libraries, which is more than an account that was
	// narrowed to one holds.
	wider := []string{"kids", "shows"}
	for name, c := range map[string]struct {
		held []string
		body map[string]any
		code int
		want string
	}{
		"the same list":                    {[]string{"kids", "shows"}, map[string]any{"libraries": []string{"kids"}, "ifLibraries": []string{"kids", "shows"}}, 200, "kids"},
		"in another order":                 {[]string{"kids", "shows"}, map[string]any{"libraries": []string{"kids"}, "ifLibraries": []string{"shows", "kids", "shows"}}, 200, "kids"},
		"narrowed since":                   {[]string{"kids"}, map[string]any{"libraries": wider, "ifLibraries": []string{"kids", "shows"}}, 409, "kids"},
		"widened since":                    {[]string{"kids", "shows"}, map[string]any{"libraries": []string{"shows"}, "ifLibraries": []string{"kids"}}, 409, "kids shows"},
		"null, and still none":             {nil, map[string]any{"libraries": []string{"kids"}, "ifLibraries": nil}, 200, "kids"},
		"null, and a list by now":          {[]string{"kids"}, map[string]any{"libraries": wider, "ifLibraries": nil}, 409, "kids"},
		"a list, and none by now":          {nil, map[string]any{"libraries": []string{"kids"}, "ifLibraries": []string{"kids"}}, 409, ""},
		"every library, over another list": {[]string{"kids"}, map[string]any{"libraries": nil, "ifLibraries": []string{"kids", "shows"}}, 409, "kids"},
		"over an id the catalog dropped":   {[]string{"kids"}, map[string]any{"libraries": []string{"attic", "kids"}, "ifLibraries": []string{"attic", "kids"}}, 409, "kids"},
		"no condition":                     {[]string{"kids"}, map[string]any{"libraries": wider}, 200, "kids shows"},
	} {
		e, _, _ := newRightsEnv(t)
		var attrs map[string][]string
		if c.held != nil {
			attrs = map[string][]string{"libraries": c.held}
		}
		id := e.kc.Add(kctest.Seed{ID: "user-ben", Username: "ben", FirstName: "Ben", Roles: []string{kctest.UserRole}, Attributes: attrs})
		c.body["maxStreams"] = 2
		rec := e.patch(adminPortal, id, c.body)
		if rec.Code != c.code || librariesAt(e, id) != c.want {
			t.Errorf("%s: %d %s, holds %q, want %d and %q", name, rec.Code, rec.Body, librariesAt(e, id), c.code, c.want)
		}
		if c.code != http.StatusConflict {
			continue
		}
		if body := rec.Body.String(); !strings.Contains(body, changed) || !strings.Contains(body, sentence) {
			t.Errorf("%s: %s", name, body)
		}
		if n := len(e.kc.CallsMatching("PUT")); n != 0 {
			t.Errorf("%s: %d writes at the identity provider", name, n)
		}
	}

	e, _, mia := newRightsEnv(t)
	for _, c := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"ifLibraries": "kids", "libraries": []string{"kids"}}, "ifLibraries is a list of library ids, or null for none\n"},
		{map[string]any{"ifLibraries": nil}, "Nothing to change.\n"},
		{map[string]any{"ifLibraries": []string{"kids"}, "ifRole": "user"}, "Nothing to change.\n"},
	} {
		if rec := e.patch(adminPortal, mia, c.body); rec.Code != http.StatusBadRequest || rec.Body.String() != c.want {
			t.Errorf("%v: %d %q", c.body, rec.Code, rec.Body)
		}
	}
}

// What a change is judged by is the account as it stands at its write, not as
// it stood when the change arrived: one admin takes attic off while another
// sends a list with it from before.
func TestPC5ALibraryChangeIsJudgedAtTheWrite(t *testing.T) {
	stale := []string{"attic", "kids", "shows"}
	for name, c := range map[string]struct {
		body map[string]any
		code int
	}{
		"an id the catalog does not name": {map[string]any{"libraries": stale}, http.StatusBadRequest},
		"the list it was made over":       {map[string]any{"libraries": stale, "ifLibraries": []string{"attic", "kids"}}, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, _ := newRightsEnv(t)
			id := e.kc.Add(kctest.Seed{ID: "user-ben", Username: "ben", FirstName: "Ben", Roles: []string{kctest.UserRole},
				Attributes: map[string][]string{"libraries": {"attic", "kids"}}})
			reached, _, release := e.held(isWrite)
			defer release()
			first := inBackground(func() *httptest.ResponseRecorder {
				return e.patch(adminPortal, id, map[string]any{"libraries": []string{"kids"}})
			})
			within(t, reached, "the first write")
			next := inBackground(func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, c.body) })
			// Time for the second change to come as far as it can while the
			// first is being written.
			var rec *httptest.ResponseRecorder
			select {
			case rec = <-next:
			case <-time.After(300 * time.Millisecond):
			}
			release()
			if done := within(t, first, "the first change"); done.Code != http.StatusOK {
				t.Fatalf("the first change: %d %s", done.Code, done.Body)
			}
			if rec == nil {
				rec = within(t, next, "the second change")
			}
			if rec.Code != c.code || librariesAt(e, id) != "kids" {
				t.Errorf("%d %s, holds %q, want %d and kids", rec.Code, rec.Body, librariesAt(e, id), c.code)
			}
		})
	}
}
