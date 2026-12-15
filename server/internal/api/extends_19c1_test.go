package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// requestsSection is what an addon that takes requests adds to the apps, as
// the figures of chapter 19 draw it: a group in search, two sections on a
// title's page, a page of rows of cards, a page with a list and its actions,
// and a page for one thing, which the cards and the rows open.
const requestsSection = `{
  "schema": 1,
  "pictures": "/api/pictures/",
  "contributions": [
    { "key": "find", "slot": "search.group", "title": "not in the library",
      "params": [ { "name": "q", "in": "query", "from": "search.words" } ],
      "read": { "path": "/api/titles/find" },
      "show": { "template": "cards", "items": "results",
        "when": { "path": "held", "is": [false] },
        "card": { "title": "{title}", "line": "{year}", "picture": "{poster}",
          "open": { "key": "title", "with": { "kind": "{kind}", "id": "{id}" } } } } },
    { "key": "asked", "slot": "title.section", "title": "who asked", "role": "admin",
      "params": [ { "name": "kind", "in": "path", "from": "title.kind" },
                  { "name": "id", "in": "path", "from": "title.id" } ],
      "read": { "path": "/api/requests/{kind}/{id}" },
      "show": { "template": "facts", "facts": [
        { "label": "asked by", "text": "{askedBy}" },
        { "label": "asked", "time": "{askedAt}", "when": { "path": "askedAt", "set": true } } ] } },
    { "key": "like", "slot": "title.section", "title": "like this, not in the library",
      "params": [ { "name": "kind", "from": "title.kind" }, { "name": "tmdb", "from": "title.tmdb" } ],
      "read": { "path": "/api/titles/{kind}/{tmdb}/like" },
      "show": { "template": "cards",
        "card": { "title": "{title}", "line": "{year}", "picture": "{poster}",
          "open": { "item": "{libraryId}", "else": { "key": "title", "with": { "kind": "{kind}", "id": "{id}" } } } } } },
    { "key": "discover", "slot": "page", "title": "discover", "icon": "compass", "ord": 10,
      "show": { "template": "rows", "empty": "Nothing to discover right now.",
        "rows": [
          { "title": "popular", "read": { "path": "/api/discover/popular" }, "items": "results",
            "card": { "title": "{title}", "line": "{year}", "picture": "{poster}",
              "badge": { "text": "{state}", "values": { "asked": "asked" }, "tones": { "asked": "amber" } },
              "open": { "item": "{libraryId}", "else": { "key": "title", "with": { "kind": "{kind}", "id": "{id}" } } } } },
          { "title": "coming soon", "read": { "path": "/api/discover/upcoming" },
            "card": { "title": "{title}", "line": "{year}",
              "open": { "key": "title", "with": { "kind": "{kind}", "id": "{id}" } } } } ] } },
    { "key": "mine", "slot": "page", "title": "asked for", "icon": "download", "ord": 20,
      "read": { "path": "/api/requests" },
      "show": { "template": "list", "items": "items", "empty": "Nothing asked for yet.",
        "row": { "title": "{title}", "line": "{year}", "picture": "{poster}", "note": "{note}",
          "status": { "text": "{state}", "values": { "pending": "waiting", "done": "in the library" },
                      "states": { "pending": "information", "done": "success", "failed": "error" } },
          "time": "{askedAt}",
          "open": { "item": "{libraryId}", "else": { "key": "title", "with": { "kind": "{kind}", "id": "{id}" } } },
          "actions": [
            { "key": "cancel", "label": "cancel", "danger": true,
              "when": { "path": "state", "is": ["pending"] },
              "params": [ { "name": "id", "type": "int" } ],
              "with": { "id": "{requestId}" },
              "call": { "method": "POST", "path": "/api/requests/{id}/cancel" },
              "confirm": { "text": "Cancel this request?" },
              "done": { "toast": "Cancelled." } } ] } } },
    { "key": "title", "slot": "detail",
      "params": [ { "name": "kind" }, { "name": "id" } ],
      "read": { "path": "/api/titles/{kind}/{id}" },
      "show": { "template": "detail", "title": "{title}", "picture": "{poster}",
        "facts": [ { "label": "year", "text": "{year}" }, { "label": "runtime", "text": "{runtime}" } ],
        "text": "{overview}",
        "status": { "text": "{state}", "values": { "pending": "asked for" }, "states": { "pending": "information" } },
        "actions": [
          { "key": "ask", "label": "request", "when": { "path": "canAsk", "is": [true] },
            "params": [ { "name": "id", "type": "int" }, { "name": "title" } ],
            "with": { "id": "{id}", "title": "{title}" },
            "call": { "method": "POST", "path": "/api/requests", "body": { "id": "{id}", "title": "{title}" } },
            "done": { "toast": "Asked for {title}" } } ],
        "sections": [ { "title": "more like it", "items": "like",
          "card": { "title": "{title}", "line": "{year}", "picture": "{poster}",
            "open": { "key": "title", "with": { "kind": "{kind}", "id": "{id}" } } } } ] } }
  ]
}`

// withSection is the descriptor of version 2 of an addon that takes
// requests, with section as its extends.chino.
func withSection(section string) string {
	return `{"capabilityVersion": 2, "service": "requests", "version": "1.0.0",
	  "commands": [{"name": "asked", "summary": "what was asked for", "method": "GET", "path": "/api/requests"}],
	  "extends": {"chino": ` + section + `}}`
}

// requests is requestsSection as JSON values a test changes.
func requests(t *testing.T) map[string]any {
	t.Helper()
	var s map[string]any
	if err := json.Unmarshal([]byte(requestsSection), &s); err != nil {
		t.Fatalf("the section of an addon that takes requests: %v", err)
	}
	return s
}

// at walks a JSON value along keys and indices.
func at(v any, path ...any) any {
	for _, step := range path {
		switch s := step.(type) {
		case string:
			v = v.(map[string]any)[s]
		case int:
			v = v.([]any)[s]
		}
	}
	return v
}

// set puts value at the end of a path; nil takes a key away.
func set(v any, value any, path ...any) {
	parent := at(v, path[:len(path)-1]...)
	switch s := path[len(path)-1].(type) {
	case string:
		if value == nil {
			delete(parent.(map[string]any), s)
			return
		}
		parent.(map[string]any)[s] = value
	case int:
		parent.([]any)[s] = value
	}
}

// contribution is the contribution of a section with that key.
func contribution(s map[string]any, key string) map[string]any {
	for _, c := range s["contributions"].([]any) {
		if c.(map[string]any)["key"] == key {
			return c.(map[string]any)
		}
	}
	panic("no contribution " + key)
}

// copied is a contribution of the section again, under another key.
func copied(s map[string]any, key, as string) map[string]any {
	var c map[string]any
	_ = json.Unmarshal([]byte(encoded(contribution(s, key))), &c)
	c["key"] = as
	return c
}

func add(s map[string]any, c ...map[string]any) {
	for _, one := range c {
		s["contributions"] = append(s["contributions"].([]any), one)
	}
}

func encoded(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func long(n int) string { return strings.Repeat("a", n) }

// installServed installs, as a check or for real, the addon that serves v1
// and v2 at their paths, and answers what portal-api answered and wrote.
func installServed(t *testing.T, v1, v2 string, dryRun bool) (*httptest.ResponseRecorder, *fakeAddonStore) {
	t.Helper()
	addon := declares(t, v1, v2)
	fake := newFakeStore()
	rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": strings.Replace(addon.URL, "127.0.0.1", "localhost", 1), "dryRun": dryRun})
	return rec, fake
}

// answer is what an install answered, as much as these tests read of it.
type answer struct {
	Contributions     *int   `json:"contributions"`
	ContributionsNote string `json:"contributionsNote"`
}

func answered(t *testing.T, rec *httptest.ResponseRecorder) answer {
	t.Helper()
	var a answer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("the answer is not JSON: %v (%s)", err, rec.Body)
	}
	return a
}

// refuses asserts that an install of an addon that serves section refuses
// it, as a check and for real, with the reason, and writes nothing; and that
// a chart addon, which is registered by the same plan, is refused it too.
func refuses(t *testing.T, section any, why string) {
	t.Helper()
	descriptor := withSection(encoded(section))
	for _, dryRun := range []bool{true, false} {
		rec, fake := installServed(t, "", descriptor, dryRun)
		said := rec.Body.String()
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(said, "the addon's manifest is invalid: extends.chino: ") || !strings.Contains(said, why) {
			t.Errorf("dry run %v: want 422 and the reason %q, got %d %s", dryRun, why, rec.Code, said)
		}
		if len(fake.installs) != 0 {
			t.Errorf("dry run %v: nothing is written, but %d installs were", dryRun, len(fake.installs))
		}
	}
	_, err := planAddon("http://requests", decodeManifest(t, descriptor), "apps", "")
	var refused *manifestError
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), why) {
		t.Errorf("a chart addon's plan refuses it too, with the reason %q: %v", why, err)
	}
}

// accepts asserts that an install of an addon that serves section goes
// through, and answers what it wrote.
func accepts(t *testing.T, section any) store.AddonInstall {
	t.Helper()
	rec, fake := installServed(t, "", withSection(encoded(section)), false)
	if rec.Code != http.StatusOK || len(fake.installs) != 1 {
		t.Fatalf("the install goes through: %d %s, %d installs", rec.Code, rec.Body, len(fake.installs))
	}
	return fake.installs[0]
}

// 19.C1: an addon that takes requests declares what chapter 19's figures
// draw, and an install accepts it: the check says how many contributions it
// read and writes nothing, and the install keeps the section with the
// addon's manifest — each contribution with its slot, its values and what
// its slot hands over, its read, its template and its actions — as schema 1
// reads it: what schema 1 doesn't declare, and what another template has,
// is not kept.
func TestRC19C1AnAddonThatTakesRequestsDeclaresWhatItAddsAndTheInstallKeepsIt(t *testing.T) {
	s := requests(t)
	// What no rule sees is not kept: a field schema 1 doesn't declare, and a
	// field another template has.
	set(s, "#ff0000", "contributions", 0, "show", "card", "colour")
	set(s, []any{map[string]any{"title": "kept nowhere"}}, "contributions", 0, "show", "rows")

	check, fake := installServed(t, "", withSection(encoded(s)), true)
	if check.Code != http.StatusOK || len(fake.installs) != 0 {
		t.Fatalf("a check writes nothing: %d %s, %d installs", check.Code, check.Body, len(fake.installs))
	}
	if a := answered(t, check); a.Contributions == nil || *a.Contributions != 6 || a.ContributionsNote != "" {
		t.Errorf("the check says it read six contributions, and nothing set aside: %s", check.Body)
	}

	in := accepts(t, s)
	if strings.Contains(string(in.Addon.Manifest), "colour") || strings.Contains(string(in.Addon.Manifest), "kept nowhere") {
		t.Errorf("what schema 1 doesn't read is not kept: %s", in.Addon.Manifest)
	}
	kept, ok := storedApps(in.Addon.Manifest)
	if !ok {
		t.Fatalf("the manifest keeps the section: %s", in.Addon.Manifest)
	}
	if kept.Schema != 1 || kept.Pictures != "/api/pictures/" || len(kept.Contributions) != 6 {
		t.Fatalf("the section kept: %+v", kept)
	}
	want := []struct {
		key, slot, template, read string
		handed                    []string
	}{
		{"find", "search.group", "cards", "/api/titles/find", []string{"search.words"}},
		{"asked", "title.section", "facts", "/api/requests/{kind}/{id}", []string{"title.kind", "title.id"}},
		{"like", "title.section", "cards", "/api/titles/{kind}/{tmdb}/like", []string{"title.kind", "title.tmdb"}},
		{"discover", "page", "rows", "", nil},
		{"mine", "page", "list", "/api/requests", nil},
		{"title", "detail", "detail", "/api/titles/{kind}/{id}", nil},
	}
	for i, w := range want {
		c := kept.Contributions[i]
		read := ""
		if c.Read != nil {
			read = c.Read.Path
		}
		if c.Key != w.key || c.Slot != w.slot || c.Show.Template != w.template || read != w.read || !slices.Equal(c.Handed(), w.handed) {
			t.Errorf("contribution %d: %s to %s as %s reading %q, handed %v; want %+v", i, c.Key, c.Slot, c.Show.Template, read, c.Handed(), w)
		}
	}
	if c := kept.Contributions[1]; c.Role != "admin" || len(c.Show.Facts) != 2 || c.Show.Facts[1].When == nil || c.Show.Facts[1].Time != "{askedAt}" {
		t.Errorf("the section for admins, with its facts: %+v", c)
	}
	if rows := kept.Contributions[3].Show.Rows; len(rows) != 2 || rows[0].Read == nil || rows[0].Card.Badge.Tones["asked"] != "amber" {
		t.Errorf("the page of rows, each with a read of its own: %+v", rows)
	}
	if row := kept.Contributions[4].Show.Row; row == nil || len(row.Actions) != 1 || row.Actions[0].Call.Path != "/api/requests/{id}/cancel" ||
		!row.Actions[0].Danger || row.Actions[0].Confirm.Text != "Cancel this request?" || row.Open.Else.Key != "title" {
		t.Errorf("the list, its row's open and its action: %+v", row)
	}
	if d := kept.Contributions[5]; len(d.Params) != 2 || d.Show.Actions[0].Done.Toast != "Asked for {title}" ||
		string(d.Show.Actions[0].Call.Body) != `{"id":"{id}","title":"{title}"}` || len(d.Show.Sections) != 1 {
		t.Errorf("the page for one thing: %+v", d)
	}
	if kept.Contributions[0].Show.Rows != nil {
		t.Errorf("a field of another template is not kept: %+v", kept.Contributions[0].Show)
	}
}

// 19.C1, 19.3.5: two contributions have one key, or a key is not of its
// shape.
func TestRC19C1AKeyIsOneContributionsAndOfItsShape(t *testing.T) {
	t.Run("two contributions have one key", func(t *testing.T) {
		s := requests(t)
		contribution(s, "like")["key"] = "asked"
		refuses(t, s, `two contributions have the key "asked", and a key is one contribution's`)
	})
	for _, key := range []string{"", "Find", "1find", "-find", "find_it", "find it", "fïnd", long(33)} {
		t.Run(fmt.Sprintf("the key %q", key), func(t *testing.T) {
			s := requests(t)
			contribution(s, "find")["key"] = key
			refuses(t, s, fmt.Sprintf("contributions[0] has the key %q, which is not of its shape: one word of lowercase letters, digits and hyphens that starts with a letter, 32 characters at the most", key))
		})
	}
	t.Run("a key of 32 characters", func(t *testing.T) {
		s := requests(t)
		contribution(s, "find")["key"] = "a" + strings.Repeat("-1", 15) + "b"
		accepts(t, s)
	})
}

// 19.C1, 19.3.5: a slot is none of schema 1's, or a template is not one its
// slot takes.
func TestRC19C1ASlotIsSchema1sAndTakesItsTemplate(t *testing.T) {
	for _, slot := range []string{"", "home.row", "search.empty", "player", "Search.Group"} {
		t.Run(fmt.Sprintf("the slot %q", slot), func(t *testing.T) {
			s := requests(t)
			contribution(s, "find")["slot"] = slot
			refuses(t, s, fmt.Sprintf(`the contribution "find" goes to the slot %q, which is none of schema 1's: search.group, title.section, page, detail`, slot))
		})
	}
	for name, c := range map[string]struct {
		key, template, takes string
	}{
		"a list in search":              {"find", "list", "cards"},
		"rows on a title's page":        {"asked", "rows", "cards or facts"},
		"cards as a page":               {"discover", "cards", "rows or list"},
		"facts as a page for one thing": {"title", "facts", "detail"},
		"no template":                   {"mine", "", "rows or list"},
		"a template of its own":         {"find", "carousel", "cards"},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			got := contribution(s, c.key)
			got["show"].(map[string]any)["template"] = c.template
			refuses(t, s, fmt.Sprintf(`the contribution %q shows the template %q, which the slot %s doesn't take: it takes %s`, c.key, c.template, got["slot"], c.takes))
		})
	}
}

// 19.C1, 19.3.5: a path breaks the rule of a path; a read names a method or a
// body; an action's call is not a POST.
func TestRC19C1APathHoldsToTheRuleAReadIsAGetAndAnActionAPost(t *testing.T) {
	for _, path := range []string{"api/titles/find", "/api/../people", "/api/%2e%2e/people", "/api/%252e%252e/people", "/api//titles",
		`/api\titles`, "/api/titles#x", "/api/titles find", "/api/t%C3%ADtles", "/api/%2Fpeople", "/api/a..b", "/api/.;x/titles"} {
		t.Run("a read's path "+path, func(t *testing.T) {
			s := requests(t)
			set(s, path, "contributions", 0, "read", "path")
			refuses(t, s, fmt.Sprintf(`the contribution "find" declares the path %q for its read, which breaks the rule of a path`, path))
		})
	}
	t.Run("a row's read", func(t *testing.T) {
		s := requests(t)
		set(s, "/api/discover/../../people", "contributions", 3, "show", "rows", 1, "read", "path")
		refuses(t, s, `the contribution "discover" declares the path "/api/discover/../../people" for its show.rows[1].read, which breaks the rule of a path`)
	})
	t.Run("the pictures", func(t *testing.T) {
		s := requests(t)
		s["pictures"] = "/api/pictures/%2e%2e/"
		refuses(t, s, `its pictures "/api/pictures/%2e%2e/" break the rule of a path`)
	})
	t.Run("an action's call", func(t *testing.T) {
		s := requests(t)
		set(s, "/api/requests/../../people", "contributions", 4, "show", "row", "actions", 0, "call", "path")
		refuses(t, s, `the contribution "mine" declares the path "/api/requests/../../people" for show.row.actions[0].call, which breaks the rule of a path`)
	})
	for _, method := range []any{"GET", "get", "POST"} {
		t.Run(fmt.Sprintf("a read that names the method %v", method), func(t *testing.T) {
			s := requests(t)
			set(s, method, "contributions", 0, "read", "method")
			refuses(t, s, `the contribution "find" names a method for its read: a read is a GET at the addon`)
		})
	}
	t.Run("a read that names a body", func(t *testing.T) {
		s := requests(t)
		set(s, map[string]any{"q": "{q}"}, "contributions", 0, "read", "body")
		refuses(t, s, `the contribution "find" names a body for its read: a read is a GET at the addon, and carries none`)
	})
	t.Run("a read that names null for both says nothing", func(t *testing.T) {
		s := requests(t)
		read := at(s, "contributions", 0, "read").(map[string]any)
		read["method"], read["body"] = nil, nil
		accepts(t, s)
	})
	for _, method := range []string{"DELETE", "GET", "PUT", ""} {
		t.Run(fmt.Sprintf("an action's call with %q", method), func(t *testing.T) {
			s := requests(t)
			set(s, method, "contributions", 5, "show", "actions", 0, "call", "method")
			refuses(t, s, fmt.Sprintf(`the contribution "title" calls with %q in show.actions[0].call: an action's call is a POST at the addon`, method))
		})
	}
	t.Run("an action with no call", func(t *testing.T) {
		s := requests(t)
		set(s, nil, "contributions", 4, "show", "row", "actions", 0, "call")
		refuses(t, s, `the contribution "mine" calls with "" in show.row.actions[0].call: an action's call is a POST at the addon`)
	})
}

// 19.C1, 19.3.5: a text or a path names a scheme or a host — a description
// holds no address.
func TestRC19C1ADescriptionHoldsNoAddress(t *testing.T) {
	for name, c := range map[string]struct {
		value any
		path  []any
		where string
	}{
		"a card's title with a scheme and a host": {"https://elsewhere.example/x", []any{"contributions", 0, "show", "card", "title"}, "show.card.title"},
		"a scheme in capitals":                    {"see HTTP://elsewhere.example", []any{"contributions", 0, "show", "card", "line"}, "show.card.line"},
		"a picture on another host":               {"//elsewhere.example/poster.jpg", []any{"contributions", 0, "show", "card", "picture"}, "show.card.picture"},
		"a picture at an address":                 {"[::1]:8080 //[::1]/p.jpg", []any{"contributions", 5, "show", "picture"}, "show.picture"},
		"a picture as data":                       {"data:image/png;base64,AAAA", []any{"contributions", 2, "show", "card", "picture"}, "show.card.picture"},
		"an item that runs":                       {"javascript:alert(1)", []any{"contributions", 4, "show", "row", "open", "item"}, "show.row.open.item"},
		"a value an open gives":                   {"ftp://elsewhere.example/{id}", []any{"contributions", 0, "show", "card", "open", "with", "id"}, `show.card.open.with["id"]`},
		"a host in a toast":                       {"see www.elsewhere.example", []any{"contributions", 5, "show", "actions", 0, "done", "toast"}, "show.actions[0].done.toast"},
		"mail in a question":                      {"Write to mailto:someone@elsewhere.example?", []any{"contributions", 4, "show", "row", "actions", 0, "confirm", "text"}, "show.row.actions[0].confirm.text"},
		"a title":                                 {"https://x.example", []any{"contributions", 3, "title"}, "title"},
		"the words a status is written as":        {"see https://x.example", []any{"contributions", 4, "show", "row", "status", "values", "done"}, `show.row.status.values["done"]`},
		"an empty page's sentence":                {"Ask at //elsewhere.example", []any{"contributions", 3, "show", "empty"}, "show.empty"},
		"a scheme with one slash":                 {"https:/elsewhere.example/p.jpg", []any{"contributions", 0, "show", "card", "picture"}, "show.card.picture"},
		"three slashes":                           {"///elsewhere.example/p.jpg", []any{"contributions", 0, "show", "card", "picture"}, "show.card.picture"},
		"backslashes":                             {`\\elsewhere.example\p.jpg`, []any{"contributions", 0, "show", "card", "picture"}, "show.card.picture"},
		"a scheme and backslashes":                {`https:\\elsewhere.example`, []any{"contributions", 0, "show", "card", "line"}, "show.card.line"},
		"an item beside a detail":                 {"javascript:alert(1)", []any{"contributions", 0, "show", "card", "open", "item"}, "show.card.open.item"},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			key := at(s, c.path[:2]...).(map[string]any)["key"]
			refuses(t, s, fmt.Sprintf(`the contribution %q names an address in %s, %q: a description holds no address`, key, c.where, c.value))
		})
	}
	t.Run("a path that names a host", func(t *testing.T) {
		s := requests(t)
		set(s, "/api/titles/find?next=https://elsewhere.example", "contributions", 0, "read", "path")
		refuses(t, s, `declares the path "/api/titles/find?next=https://elsewhere.example" for its read, which breaks the rule of a path`)
	})
	// What only looks like one is a text.
	for _, text := range []string{"Note: a film", "10:30", "and/or", "1 // 2", "metadata:x", "S1: E2"} {
		t.Run("not an address: "+text, func(t *testing.T) {
			s := requests(t)
			set(s, text, "contributions", 5, "show", "actions", 0, "done", "toast")
			accepts(t, s)
		})
	}
}

// 19.C1, 19.3.5: from names what the contribution's slot doesn't hand over,
// or a contribution to search.group, title.section or page takes a value
// with no from.
func TestRC19C1AValueIsWhatTheSlotHandsOver(t *testing.T) {
	for name, c := range map[string]struct {
		key, from, why string
	}{
		"search takes a title":                 {"find", "title.id", `takes the value "q" from "title.id", which the slot search.group doesn't hand over: it hands over search.words`},
		"search takes a person":                {"find", "person.email", `takes the value "q" from "person.email", which the slot search.group doesn't hand over: it hands over search.words`},
		"a title's page takes what is typed":   {"asked", "search.words", `takes the value "kind" from "search.words", which the slot title.section doesn't hand over: it hands over title.kind, title.id, title.tmdb, title.imdb, title.tvdb`},
		"a title's page takes what it watched": {"like", "title.watched", `takes the value "kind" from "title.watched", which the slot title.section doesn't hand over`},
		"a page for one thing takes a title":   {"title", "title.id", `takes the value "kind" from "title.id", which the slot detail doesn't hand over: it hands over nothing`},
		"search takes no from":                 {"find", "", `takes the value "q" with no from: a contribution to search.group takes only what its slot hands over`},
		"a title's page takes no from":         {"asked", "", `takes the value "kind" with no from: a contribution to title.section takes only what its slot hands over`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			param := at(contribution(s, c.key), "params", 0).(map[string]any)
			if c.from == "" {
				delete(param, "from")
			} else {
				param["from"] = c.from
			}
			refuses(t, s, fmt.Sprintf("the contribution %q %s", c.key, c.why))
		})
	}
	t.Run("a page takes a value with no from", func(t *testing.T) {
		s := requests(t)
		contribution(s, "mine")["params"] = []any{map[string]any{"name": "state"}}
		refuses(t, s, `the contribution "mine" takes the value "state" with no from: a contribution to page takes only what its slot hands over`)
	})
	t.Run("a page takes what is typed", func(t *testing.T) {
		s := requests(t)
		contribution(s, "mine")["params"] = []any{map[string]any{"name": "q", "from": "search.words"}}
		refuses(t, s, `the contribution "mine" takes the value "q" from "search.words", which the slot page doesn't hand over: it hands over nothing`)
	})
	t.Run("an action takes what a slot hands over", func(t *testing.T) {
		s := requests(t)
		set(s, "search.words", "contributions", 5, "show", "actions", 0, "params", 1, "from")
		refuses(t, s, `the contribution "title" takes the value "title" from "search.words" in show.actions[0]: an action's values come from the row or the answer, and its slot hands it nothing`)
	})
	t.Run("each identity of a title is handed over", func(t *testing.T) {
		s := requests(t)
		contribution(s, "like")["params"] = []any{
			map[string]any{"name": "kind", "from": "title.kind"}, map[string]any{"name": "id", "from": "title.id"},
			map[string]any{"name": "tmdb", "from": "title.tmdb"}, map[string]any{"name": "imdb", "from": "title.imdb"},
			map[string]any{"name": "tvdb", "from": "title.tvdb"},
		}
		in := accepts(t, s)
		kept, _ := storedApps(in.Addon.Manifest)
		if got := kept.Contributions[2].Handed(); !slices.Equal(got, []string{"title.kind", "title.id", "title.tmdb", "title.imdb", "title.tvdb"}) {
			t.Errorf("what the slot hands over for it: %v", got)
		}
	})
}

// 19.C1, 19.3.5: an open names no detail contribution of the same addon, or
// leaves out a value it takes.
func TestRC19C1AnOpenNamesADetailWithEveryValueItTakes(t *testing.T) {
	t.Run("a key that is no contribution", func(t *testing.T) {
		s := requests(t)
		set(s, "nowhere", "contributions", 0, "show", "card", "open", "key")
		refuses(t, s, `the contribution "find" opens "nowhere" in show.card.open, which is no detail contribution of this addon`)
	})
	t.Run("a contribution that is no detail", func(t *testing.T) {
		s := requests(t)
		set(s, "mine", "contributions", 5, "show", "sections", 0, "card", "open", "key")
		refuses(t, s, `the contribution "title" opens "mine" in show.sections[0].card.open, which is no detail contribution of this addon`)
	})
	t.Run("another addon's detail is none of this one's", func(t *testing.T) {
		s := requests(t)
		set(s, "other.title", "contributions", 0, "show", "card", "open", "key")
		refuses(t, s, `opens "other.title" in show.card.open, which is no detail contribution of this addon`)
	})
	t.Run("a value left out", func(t *testing.T) {
		s := requests(t)
		set(s, nil, "contributions", 0, "show", "card", "open", "with", "id")
		refuses(t, s, `the contribution "find" opens "title" in show.card.open and leaves out "id", a value it takes`)
	})
	t.Run("no values at all", func(t *testing.T) {
		s := requests(t)
		set(s, nil, "contributions", 4, "show", "row", "open", "else", "with")
		refuses(t, s, `the contribution "mine" opens "title" in show.row.open.else and leaves out "kind", a value it takes`)
	})
	t.Run("in a row of cards, after else", func(t *testing.T) {
		s := requests(t)
		set(s, "nowhere", "contributions", 3, "show", "rows", 0, "card", "open", "else", "key")
		refuses(t, s, `the contribution "discover" opens "nowhere" in show.rows[0].card.open.else, which is no detail contribution of this addon`)
	})
	t.Run("an open that names nothing", func(t *testing.T) {
		s := requests(t)
		set(s, map[string]any{}, "contributions", 2, "show", "card", "open", "else")
		refuses(t, s, `the contribution "like" opens nothing in show.card.open.else: an open names a detail contribution of this addon, or a library title`)
	})
	t.Run("a detail that takes nothing is opened with nothing", func(t *testing.T) {
		s := requests(t)
		delete(contribution(s, "title"), "params")
		set(s, "/api/titles/latest", "contributions", 5, "read", "path")
		set(s, nil, "contributions", 0, "show", "card", "open", "with")
		accepts(t, s)
	})
}

// 19.C1, 19.3.5: a contribution shows a picture and the section names no
// pictures.
func TestRC19C1APictureIsUnderThePictures(t *testing.T) {
	for name, c := range map[string]struct {
		key, where string
	}{
		"a card":                 {"find", "show.card.picture"},
		"a row of a list":        {"mine", "show.row.picture"},
		"a page for one thing":   {"title", "show.picture"},
		"a card in a row":        {"discover", "show.rows[0].card.picture"},
		"a card in its sections": {"title", "show.sections[0].card.picture"},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			delete(s, "pictures")
			// Only the picture named here is left.
			for _, other := range []struct {
				key  string
				path []any
			}{
				{"find", []any{"show", "card", "picture"}}, {"like", []any{"show", "card", "picture"}},
				{"discover", []any{"show", "rows", 0, "card", "picture"}}, {"mine", []any{"show", "row", "picture"}},
				{"title", []any{"show", "picture"}}, {"title", []any{"show", "sections", 0, "card", "picture"}},
			} {
				if other.key == c.key && pathName(other.path) == c.where {
					continue
				}
				set(contribution(s, other.key), nil, other.path...)
			}
			refuses(t, s, fmt.Sprintf(`the contribution %q shows a picture in %s, and the section names no pictures: a picture is a path under them`, c.key, c.where))
		})
	}
	t.Run("no picture, no pictures", func(t *testing.T) {
		s := requests(t)
		delete(s, "pictures")
		for _, c := range []struct {
			key  string
			path []any
		}{
			{"find", []any{"show", "card", "picture"}}, {"like", []any{"show", "card", "picture"}},
			{"discover", []any{"show", "rows", 0, "card", "picture"}}, {"mine", []any{"show", "row", "picture"}},
			{"title", []any{"show", "picture"}}, {"title", []any{"show", "sections", 0, "card", "picture"}},
		} {
			set(contribution(s, c.key), nil, c.path...)
		}
		accepts(t, s)
	})
}

// pathName writes a path of keys and indices as a reason names a field.
func pathName(path []any) string {
	var b strings.Builder
	for _, step := range path {
		switch s := step.(type) {
		case string:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(s)
		case int:
			fmt.Fprintf(&b, "[%d]", s)
		}
	}
	return b.String()
}

// 19.C1, 19.3.5: a declared text holds a control character or a
// bidirectional formatting character. Its limits are TestRC19C1TheLimitsOfSchema1's.
func TestRC19C1ADeclaredTextIsPlainText(t *testing.T) {
	for name, c := range map[string]struct {
		value string
		path  []any
		what  string
		where string // where the path ends in a map's key
	}{
		"an escape that colours a terminal":   {"\x1b[31mnot in the library", []any{"contributions", 0, "title"}, "a control character", ""},
		"a line break in a toast":             {"Asked\nfor {title}", []any{"contributions", 5, "show", "actions", 0, "done", "toast"}, "a control character", ""},
		"a tab in a fact's label":             {"asked\tby", []any{"contributions", 1, "show", "facts", 0, "label"}, "a control character", ""},
		"a delete in a card's line":           {"{year}\x7f", []any{"contributions", 0, "show", "card", "line"}, "a control character", ""},
		"a control character of C1":           {"next\u0085line", []any{"contributions", 3, "show", "empty"}, "a control character", ""},
		"a null in what an open gives":        {"{id}\x00", []any{"contributions", 0, "show", "card", "open", "with", "id"}, "a control character", `show.card.open.with["id"]`},
		"a value's name":                      {"q\r", []any{"contributions", 0, "params", 0, "name"}, "a control character", ""},
		"the words of a badge":                {"as\x07ked", []any{"contributions", 3, "show", "rows", 0, "card", "badge", "values", "asked"}, "a control character", `show.rows[0].card.badge.values["asked"]`},
		"a right-to-left override in a title": {"\u202ewho asked", []any{"contributions", 1, "title"}, "a bidirectional formatting character", ""},
		"an isolate in a status":              {"\u2066{state}\u2069", []any{"contributions", 4, "show", "row", "status", "text"}, "a bidirectional formatting character", ""},
		"a right-to-left mark in a label":     {"cancel\u200f", []any{"contributions", 4, "show", "row", "actions", 0, "label"}, "a bidirectional formatting character", ""},
		"an Arabic letter mark in a question": {"\u061cCancel this request?", []any{"contributions", 4, "show", "row", "actions", 0, "confirm", "text"}, "a bidirectional formatting character", ""},
		"an embedding in a row's title":       {"\u202bpopular", []any{"contributions", 3, "show", "rows", 0, "title"}, "a bidirectional formatting character", ""},
		"a pop in an empty list's sentence":   {"Nothing yet.\u202c", []any{"contributions", 4, "show", "empty"}, "a bidirectional formatting character", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			key := at(s, c.path[:2]...).(map[string]any)["key"]
			where := c.where
			if where == "" {
				where = pathName(c.path[2:])
			}
			refuses(t, s, fmt.Sprintf("the contribution %q holds %s in %s: %q", key, c.what, where, c.value))
		})
	}
	// Markup is no rule's: a text is plain text, drawn as it is written, and
	// kept so.
	t.Run("markup is plain text", func(t *testing.T) {
		s := requests(t)
		set(s, `<b>{title}</b><script>alert(1)</script>`, "contributions", 0, "show", "card", "title")
		set(s, `Asked for <img src=x onerror=alert(1)> &amp; {title}`, "contributions", 5, "show", "actions", 0, "done", "toast")
		in := accepts(t, s)
		kept, _ := storedApps(in.Addon.Manifest)
		if got := kept.Contributions[0].Show.Card.Title; got != `<b>{title}</b><script>alert(1)</script>` {
			t.Errorf("a text is kept as it is written: %q", got)
		}
		if got := kept.Contributions[5].Show.Actions[0].Done.Toast; got != `Asked for <img src=x onerror=alert(1)> &amp; {title}` {
			t.Errorf("a text is kept as it is written: %q", got)
		}
	})
}

// 19.C1, 19.3.5: a title is one of the apps' own words for their views and
// menus.
func TestRC19C1ATitleIsNoneOfTheAppsOwnWords(t *testing.T) {
	for _, word := range []string{"home", "movies", "shows", "watchlist", "zap", "downloads", "search", "notifications",
		"settings", "account", "sign out", "help", "more", "Home", "SIGN OUT", " settings ", "sign  out"} {
		t.Run(word, func(t *testing.T) {
			s := requests(t)
			contribution(s, "discover")["title"] = word
			refuses(t, s, fmt.Sprintf(`the contribution "discover" is titled %q, which is one of the apps' own words for their views and menus`, word))
		})
	}
	t.Run("a title that holds one", func(t *testing.T) {
		s := requests(t)
		contribution(s, "discover")["title"] = "more to discover"
		accepts(t, s)
	})
}

// 19.C1, 19.3.5: an object names a key twice, or the section is larger than
// 64 KiB.
func TestRC19C1AnObjectNamesNoKeyTwiceAndTheSectionIsAt64KiBAtTheMost(t *testing.T) {
	for name, c := range map[string]struct{ from, to, why string }{
		"a key twice":                   {`"slot":"search.group"`, `"slot":"search.group","slot":"page"`, `it names the key "slot" twice`},
		"two keys that differ by case":  {`"title":"not in the library"`, `"title":"not in the library","Title":"home"`, `it names the keys "title" and "Title", which differ only by case`},
		"a key twice in a card's words": {`"tones":{"asked":"amber"}`, `"tones":{"asked":"amber","asked":"green"}`, `it names the key "asked" twice`},
	} {
		t.Run(name, func(t *testing.T) {
			section := encoded(requests(t))
			if !strings.Contains(section, c.from) {
				t.Fatalf("the section holds %s: %s", c.from, section)
			}
			section = strings.Replace(section, c.from, c.to, 1)
			// The descriptor that holds it is refused as a descriptor is: what
			// it names twice is read nowhere.
			for _, dryRun := range []bool{true, false} {
				rec, fake := installServed(t, "", withSection(section), dryRun)
				if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), c.why) || len(fake.installs) != 0 {
					t.Errorf("dry run %v: refused, with the reason %q, and nothing written: %d %s, %d installs", dryRun, c.why, rec.Code, rec.Body, len(fake.installs))
				}
			}
			// And the section is held to it by itself, where a plan meets it.
			_, err := planAddon("http://requests", Descriptor{CapabilityVersion: 2, Service: "requests",
				Extends: json.RawMessage(`{"chino":` + section + `}`)}, "apps", "")
			if err == nil || !strings.Contains(err.Error(), "extends.chino: "+c.why) {
				t.Errorf("a plan refuses the section with the reason %q: %v", c.why, err)
			}
		})
	}

	// sized is the section with a field no rule reads, at n bytes.
	sized := func(t *testing.T, n int) string {
		base := encoded(requests(t))
		pad := n - len(base) - len(`,"zz":""`)
		return strings.TrimSuffix(base, "}") + `,"zz":"` + strings.Repeat("x", pad) + `"}`
	}
	t.Run("64 KiB", func(t *testing.T) {
		section := sized(t, 64<<10)
		if len(section) != 64<<10 {
			t.Fatalf("the section has %d bytes", len(section))
		}
		accepts(t, section)
	})
	t.Run("a byte more", func(t *testing.T) {
		refuses(t, sized(t, 64<<10+1), "the section has 65537 bytes, and it has 64 KiB at the most")
	})
	t.Run("as written, its spaces counted", func(t *testing.T) {
		section := strings.Replace(sized(t, 64<<10-4), `"schema":1`, `"schema":     1`, 1)
		refuses(t, section, "the section has 65537 bytes")
	})
}

// 19.C1, 19.3.5: the limits of schema 1, each where an install meets it. The
// limits of what an app shows of all addons, of cards in a row and of rows of
// a list bound what is answered, and are no install's.
func TestRC19C1TheLimitsOfSchema1(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(s map[string]any)
		why    string
	}{
		{"contributions of one addon: nine", func(s map[string]any) {
			add(s, copied(s, "title", "t2"), copied(s, "title", "t3"), copied(s, "title", "t4"), copied(s, "title", "t5"))
		}, "it declares 10 contributions, and an addon declares 9 at the most"},
		{"one search.group", func(s map[string]any) { add(s, copied(s, "find", "find-2")) },
			"it declares 2 contributions to search.group, and an addon declares 1 there at the most"},
		{"two title.section", func(s map[string]any) { add(s, copied(s, "like", "like-2")) },
			"it declares 3 contributions to title.section, and an addon declares 2 there at the most"},
		{"two page", func(s map[string]any) { add(s, copied(s, "discover", "discover-2")) },
			"it declares 3 contributions to page, and an addon declares 2 there at the most"},
		{"four detail", func(s map[string]any) {
			add(s, copied(s, "title", "t2"), copied(s, "title", "t3"), copied(s, "title", "t4"), copied(s, "title", "t5"))
			s["contributions"] = slices.DeleteFunc(s["contributions"].([]any), func(c any) bool { return c.(map[string]any)["key"] == "like" })
		}, "it declares 5 contributions to detail, and an addon declares 4 there at the most"},
		{"a title: 40", func(s map[string]any) { contribution(s, "find")["title"] = long(41) },
			`the contribution "find" has 41 characters in title, which takes 40 at the most`},
		{"a row's title on a page: 40", func(s map[string]any) { set(s, long(41), "contributions", 3, "show", "rows", 1, "title") },
			`the contribution "discover" has 41 characters in show.rows[1].title, which takes 40 at the most`},
		{"a card's title: 80", func(s map[string]any) { set(s, long(81), "contributions", 0, "show", "card", "title") },
			`has 81 characters in show.card.title, which takes 80 at the most`},
		{"a card's line: 40", func(s map[string]any) { set(s, long(41), "contributions", 2, "show", "card", "line") },
			`the contribution "like" has 41 characters in show.card.line, which takes 40 at the most`},
		{"a card's badge: 12", func(s map[string]any) {
			set(s, long(13), "contributions", 3, "show", "rows", 0, "card", "badge", "text")
		},
			`has 13 characters in show.rows[0].card.badge.text, which takes 12 at the most`},
		{"the words of a badge: 12", func(s map[string]any) {
			set(s, long(13), "contributions", 3, "show", "rows", 0, "card", "badge", "values", "asked")
		}, `has 13 characters in show.rows[0].card.badge.values["asked"], which takes 12 at the most`},
		{"a list's row: its title 80", func(s map[string]any) { set(s, long(81), "contributions", 4, "show", "row", "title") },
			`has 81 characters in show.row.title, which takes 80 at the most`},
		{"a list's row: its line 40", func(s map[string]any) { set(s, long(41), "contributions", 4, "show", "row", "line") },
			`has 41 characters in show.row.line, which takes 40 at the most`},
		{"a list's row: its note 80", func(s map[string]any) { set(s, long(81), "contributions", 4, "show", "row", "note") },
			`has 81 characters in show.row.note, which takes 80 at the most`},
		{"a list's row: its status 24", func(s map[string]any) { set(s, long(25), "contributions", 4, "show", "row", "status", "text") },
			`has 25 characters in show.row.status.text, which takes 24 at the most`},
		{"the words of a status: 24", func(s map[string]any) {
			set(s, long(25), "contributions", 4, "show", "row", "status", "values", "done")
		},
			`has 25 characters in show.row.status.values["done"], which takes 24 at the most`},
		{"a fact: its label 24", func(s map[string]any) { set(s, long(25), "contributions", 1, "show", "facts", 0, "label") },
			`the contribution "asked" has 25 characters in show.facts[0].label, which takes 24 at the most`},
		{"a fact: its text 80", func(s map[string]any) { set(s, long(81), "contributions", 1, "show", "facts", 0, "text") },
			`has 81 characters in show.facts[0].text, which takes 80 at the most`},
		{"six facts", func(s map[string]any) {
			facts := at(s, "contributions", 1, "show", "facts").([]any)
			for len(facts) < 7 {
				facts = append(facts, map[string]any{"label": "more", "text": "{more}"})
			}
			set(s, facts, "contributions", 1, "show", "facts")
		}, `the contribution "asked" has 7 facts in show.facts, and 6 at the most`},
		{"a page for one thing: its title 120", func(s map[string]any) { set(s, long(121), "contributions", 5, "show", "title") },
			`the contribution "title" has 121 characters in show.title, which takes 120 at the most`},
		{"a page for one thing: facts of 40", func(s map[string]any) { set(s, long(41), "contributions", 5, "show", "facts", 1, "text") },
			`has 41 characters in show.facts[1].text, which takes 40 at the most`},
		{"a page for one thing: six facts", func(s map[string]any) {
			facts := at(s, "contributions", 5, "show", "facts").([]any)
			for len(facts) < 7 {
				facts = append(facts, map[string]any{"text": "{more}"})
			}
			set(s, facts, "contributions", 5, "show", "facts")
		}, `the contribution "title" has 7 facts in show.facts, and 6 at the most`},
		{"a page for one thing: a text of 600", func(s map[string]any) { set(s, long(601), "contributions", 5, "show", "text") },
			`has 601 characters in show.text, which takes 600 at the most`},
		{"a page for one thing: a status of 24", func(s map[string]any) { set(s, long(25), "contributions", 5, "show", "status", "text") },
			`the contribution "title" has 25 characters in show.status.text, which takes 24 at the most`},
		{"a page for one thing: four sections", func(s map[string]any) {
			sections := at(s, "contributions", 5, "show", "sections").([]any)
			for len(sections) < 5 {
				sections = append(sections, sections[0])
			}
			set(s, sections, "contributions", 5, "show", "sections")
		}, `has 5 sections in show.sections, and a page for one thing has 4 at the most`},
		{"an action: its label 24", func(s map[string]any) { set(s, long(25), "contributions", 4, "show", "row", "actions", 0, "label") },
			`has 25 characters in show.row.actions[0].label, which takes 24 at the most`},
		{"an action: its question 200", func(s map[string]any) {
			set(s, long(201), "contributions", 4, "show", "row", "actions", 0, "confirm", "text")
		}, `has 201 characters in show.row.actions[0].confirm.text, which takes 200 at the most`},
		{"an action: its toast 120", func(s map[string]any) { set(s, long(121), "contributions", 5, "show", "actions", 0, "done", "toast") },
			`has 121 characters in show.actions[0].done.toast, which takes 120 at the most`},
		{"three actions on a row", func(s map[string]any) {
			actions := at(s, "contributions", 4, "show", "row", "actions").([]any)
			set(s, append(actions, actions[0], actions[0], actions[0]), "contributions", 4, "show", "row", "actions")
		}, `the contribution "mine" has 4 actions in show.row.actions, and 3 at the most`},
		{"three actions on a page for one thing", func(s map[string]any) {
			actions := at(s, "contributions", 5, "show", "actions").([]any)
			set(s, append(actions, actions[0], actions[0], actions[0]), "contributions", 5, "show", "actions")
		}, `the contribution "title" has 4 actions in show.actions, and 3 at the most`},
		{"empty: 120", func(s map[string]any) { set(s, long(121), "contributions", 4, "show", "empty") },
			`the contribution "mine" has 121 characters in show.empty, which takes 120 at the most`},
		{"rows on a page: 6", func(s map[string]any) {
			rows := at(s, "contributions", 3, "show", "rows").([]any)
			set(s, append(rows, rows[1], rows[1], rows[1], rows[1], rows[1]), "contributions", 3, "show", "rows")
		}, `the contribution "discover" has 7 rows in show.rows, and a page has 6 at the most`},
		{"values of a contribution: 8", func(s map[string]any) {
			var params []any
			for i := range 9 {
				params = append(params, map[string]any{"name": fmt.Sprintf("q%d", i), "from": "search.words"})
			}
			contribution(s, "find")["params"] = params
		}, `the contribution "find" takes 9 values in params, and a contribution takes 8 at the most`},
		{"values of an action: 8", func(s map[string]any) {
			var params []any
			with := map[string]any{}
			for i := range 9 {
				params = append(params, map[string]any{"name": fmt.Sprintf("v%d", i)})
				with[fmt.Sprintf("v%d", i)] = "{id}"
			}
			action := at(s, "contributions", 5, "show", "actions", 0).(map[string]any)
			action["params"], action["with"] = params, with
		}, `the contribution "title" takes 9 values in show.actions[0].params, and an action takes 8 at the most`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := requests(t)
			c.change(s)
			refuses(t, s, c.why)
		})
	}

	// At every limit, nothing is refused.
	t.Run("at its limits", func(t *testing.T) {
		s := requests(t)
		add(s, copied(s, "title", "t2"), copied(s, "title", "t3"), copied(s, "title", "t4"))
		contribution(s, "find")["title"] = long(40)
		set(s, long(80), "contributions", 0, "show", "card", "title")
		set(s, long(40), "contributions", 0, "show", "card", "line")
		set(s, long(12), "contributions", 3, "show", "rows", 0, "card", "badge", "text")
		set(s, long(24), "contributions", 4, "show", "row", "status", "text")
		set(s, long(120), "contributions", 4, "show", "empty")
		set(s, long(120), "contributions", 5, "show", "title")
		set(s, long(600), "contributions", 5, "show", "text")
		set(s, long(24), "contributions", 5, "show", "actions", 0, "label")
		set(s, long(200), "contributions", 4, "show", "row", "actions", 0, "confirm", "text")
		set(s, long(120), "contributions", 5, "show", "actions", 0, "done", "toast")
		set(s, strings.Repeat("é", 24), "contributions", 1, "show", "facts", 0, "label") // characters, not bytes
		facts := at(s, "contributions", 1, "show", "facts").([]any)
		for len(facts) < 6 {
			facts = append(facts, map[string]any{"label": "more", "text": long(80)})
		}
		set(s, facts, "contributions", 1, "show", "facts")
		rows := at(s, "contributions", 3, "show", "rows").([]any)
		set(s, append(rows, rows[1], rows[1], rows[1], rows[1]), "contributions", 3, "show", "rows")
		actions := at(s, "contributions", 4, "show", "row", "actions").([]any)
		set(s, append(actions, actionAs(actions[0], "again"), actionAs(actions[0], "once-more")), "contributions", 4, "show", "row", "actions")
		var params []any
		for i := range 8 {
			params = append(params, map[string]any{"name": fmt.Sprintf("q%d", i), "from": "search.words"})
		}
		contribution(s, "find")["params"] = params
		in := accepts(t, s)
		if kept, _ := storedApps(in.Addon.Manifest); len(kept.Contributions) != 9 {
			t.Errorf("nine contributions are kept: %d", len(kept.Contributions))
		}
	})
}

// 19.C1, 19.9: an action has a label, and a group, a section and a page a
// title, which a screen reader names it by.
func TestRC19C1AnActionHasALabelAndAPlaceATitle(t *testing.T) {
	for name, c := range map[string]struct {
		key, title string
	}{
		"a group in search":         {"find", ""},
		"a section on a title page": {"asked", "   "},
		"a page":                    {"discover", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			got := contribution(s, c.key)
			if c.title == "" {
				delete(got, "title")
			} else {
				got["title"] = c.title
			}
			refuses(t, s, fmt.Sprintf(`the contribution %q goes to %s and has no title: a group, a section and a page are named by it`, c.key, got["slot"]))
		})
	}
	t.Run("a page for one thing is named by what it shows", func(t *testing.T) {
		s := requests(t)
		delete(contribution(s, "title"), "title")
		accepts(t, s)
	})
	for _, label := range []any{nil, "", "  "} {
		t.Run(fmt.Sprintf("an action labelled %#v", label), func(t *testing.T) {
			s := requests(t)
			set(s, label, "contributions", 4, "show", "row", "actions", 0, "label")
			refuses(t, s, `the contribution "mine" has an action in show.row.actions[0] with no label: an action is named by it`)
		})
	}
}

// 19.C1, 19.3.1: a section of a schema this platform doesn't know is set
// aside: the install goes through without it, its check says so in the words
// of chapter 19, the log names the addon, and nothing of it is kept — so a
// platform that comes to know its schema reads it at a refresh, and holds it
// to the rules then.
func TestRC19C1ASectionOfAnUnknownSchemaIsSetAside(t *testing.T) {
	broken := requests(t)
	contribution(broken, "find")["slot"] = "home.row" // a slot schema 1 doesn't have, which a newer schema may
	newer := encoded(broken)
	for name, section := range map[string]string{
		"schema 2":                    strings.Replace(newer, `"schema":1`, `"schema":2`, 1),
		"schema 0":                    strings.Replace(newer, `"schema":1`, `"schema":0`, 1),
		"no schema":                   strings.Replace(newer, `,"schema":1`, ``, 1),
		"a schema that is no number":  strings.Replace(newer, `"schema":1`, `"schema":"1"`, 1),
		"a schema of one and a half":  strings.Replace(newer, `"schema":1`, `"schema":1.5`, 1),
		"a section that is no object": `["schema", 1]`,
		"a section that is a word":    `"everything"`,
	} {
		t.Run(name, func(t *testing.T) {
			check, _ := installServed(t, "", withSection(section), true)
			if a := answered(t, check); check.Code != http.StatusOK || a.ContributionsNote != appsSetAside || a.Contributions == nil || *a.Contributions != 0 {
				t.Errorf("the check says the section is set aside: %d %s", check.Code, check.Body)
			}
			var said bytes.Buffer
			log.SetOutput(&said)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			rec, fake := installServed(t, "", withSection(section), false)
			if rec.Code != http.StatusOK || len(fake.installs) != 1 || answered(t, rec).ContributionsNote != appsSetAside {
				t.Fatalf("the install goes through, and says so: %d %s", rec.Code, rec.Body)
			}
			manifest := string(fake.installs[0].Addon.Manifest)
			if strings.Contains(manifest, "extends") || strings.Contains(manifest, "chino") {
				t.Errorf("nothing of the section is kept: %s", manifest)
			}
			if _, ok := storedApps(fake.installs[0].Addon.Manifest); ok {
				t.Error("no section is accepted")
			}
			if line := said.String(); !strings.Contains(line, `addons: "requests" is installed without its section extends.chino, whose schema`) {
				t.Errorf("the log names the addon: %s", line)
			}
		})
	}
	t.Run("the words it is said in", func(t *testing.T) {
		if appsSetAside != "This platform doesn't know what this addon adds to the apps: nothing is added." {
			t.Errorf("the sentence of chapter 19's Words: %q", appsSetAside)
		}
	})
	t.Run("a schema the log quotes", func(t *testing.T) {
		var said bytes.Buffer
		log.SetOutput(&said)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })
		section := `{"schema": "2\u001b[2J\n3"}`
		if rec, fake := installServed(t, "", withSection(section), false); rec.Code != http.StatusOK || len(fake.installs) != 1 {
			t.Fatalf("set aside: %d %s", rec.Code, rec.Body)
		}
		if line := said.String(); strings.Count(line, "\n") != 1 || strings.ContainsRune(line, 0x1b) {
			t.Errorf("what the addon said writes no line of its own: %q", line)
		}
	})
	t.Run("no section, no word of one", func(t *testing.T) {
		for _, descriptor := range []string{
			`{"capabilityVersion": 2, "service": "requests"}`,
			`{"capabilityVersion": 2, "service": "requests", "extends": {}}`,
			`{"capabilityVersion": 2, "service": "requests", "extends": {"portal": {"schema": 1}}}`,
			`{"capabilityVersion": 2, "service": "requests", "extends": {"chino": null}}`,
			`{"capabilityVersion": 2, "service": "requests", "extends": null}`,
			`{"capabilityVersion": 2, "service": "requests", "extends": ["chino"]}`,
		} {
			rec, fake := installServed(t, "", descriptor, false)
			if a := answered(t, rec); rec.Code != http.StatusOK || a.ContributionsNote != "" || *a.Contributions != 0 ||
				strings.Contains(string(fake.installs[0].Addon.Manifest), "extends") {
				t.Errorf("%s: installed with nothing added and nothing said: %d %s", descriptor, rec.Code, rec.Body)
			}
		}
	})
}

// 19.C1: a descriptor of version 1 declares no section — extends is version
// 2's — so whatever one carries is not read, at either path: its install
// goes through as it did, adds nothing to the apps and keeps nothing of it.
func TestRC19C1ADescriptorOfVersion1CarriesNoSection(t *testing.T) {
	broken := requests(t)
	contribution(broken, "find")["slot"] = "home.row"
	for name, section := range map[string]string{"a section schema 1 takes": requestsSection, "one that breaks its rules": encoded(broken)} {
		for where, served := range map[string][2]string{
			"at the path of version 1":                    {`{"service": "requests", "extends": {"chino": ` + section + `}}`, ""},
			"at the path of version 2, naming no version": {"", `{"service": "requests", "extends": {"chino": ` + section + `}}`},
			"at the path of version 2, naming version 1":  {"", `{"capabilityVersion": 1, "service": "requests", "extends": {"chino": ` + section + `}}`},
		} {
			t.Run(name+", "+where, func(t *testing.T) {
				rec, fake := installServed(t, served[0], served[1], false)
				if rec.Code != http.StatusOK || len(fake.installs) != 1 {
					t.Fatalf("installed as before: %d %s", rec.Code, rec.Body)
				}
				if a := answered(t, rec); *a.Contributions != 0 || a.ContributionsNote != "" {
					t.Errorf("nothing is added to the apps, and nothing set aside: %s", rec.Body)
				}
				if manifest := string(fake.installs[0].Addon.Manifest); strings.Contains(manifest, "extends") {
					t.Errorf("nothing of it is kept: %s", manifest)
				}
			})
		}
	}
	// So a manifest of version 1 keeps the hash it always had.
	plain := `{"service": "requests", "version": "1.0.0"}`
	_, before := canonicalManifest(decodeManifest(t, plain))
	carrying := decodeManifest(t, `{"service": "requests", "version": "1.0.0", "extends": {"chino": `+requestsSection+`}}`)
	if _, after := canonicalManifest(carrying); after != before {
		t.Error("a manifest of version 1 that carries a section is hashed as one that carries none")
	}
}

// 19.C1, 19.3: zae ignores the section, so discovery passes none of it on, in
// either document — and holds a descriptor to the rules it always did,
// whatever its section says: the section is an install's to refuse.
func TestRC19C1DiscoveryPassesNoSectionOn(t *testing.T) {
	broken := requests(t)
	contribution(broken, "find")["slot"] = "home.row"
	for name, served := range map[string][2]string{
		"a section of version 2":          {"", withSection(requestsSection)},
		"one that breaks a rule":          {"", withSection(encoded(broken))},
		"one of a schema it doesn't know": {"", withSection(`{"schema": 2}`)},
		"extends that is no object":       {"", `{"capabilityVersion": 2, "service": "requests", "extends": 5}`},
		"a descriptor of version 1":       {`{"service": "requests", "extends": {"chino": ` + requestsSection + `}}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, served[0], served[1])
			in := newInstance(t, config.Config{}, proxied("requests", addon.URL))
			found := in.read()
			for version, doc := range map[int][]byte{1: found.v1, 2: found.v2} {
				if bytes.Contains(doc, []byte(`"extends"`)) || bytes.Contains(doc, []byte("chino")) {
					t.Errorf("the document of version %d holds the section: %s", version, doc)
				}
				// portal-api's own commands list what the addons add (19.C3):
				// the word is its own there, and no addon's section.
				var d struct {
					Services []json.RawMessage `json:"services"`
				}
				if err := json.Unmarshal(doc, &d); err != nil {
					t.Fatalf("the document of version %d: %v", version, err)
				}
				for _, s := range d.Services {
					if !bytes.Contains(s, []byte(`"service":"portal"`)) && bytes.Contains(s, []byte("contributions")) {
						t.Errorf("the document of version %d holds the section: %s", version, s)
					}
				}
			}
			v1, v2 := in.documents()
			if v1.service("requests") == nil || v2.service("requests") == nil {
				t.Errorf("the descriptor is in both documents: %v and %v; the log says %s", v1.names(), v2.names(), in.said())
			}
		})
	}
}

// 19.C1: a refresh reads the section again. What the addon serves is
// compared with what the install kept as an install keeps it, so a section
// served again in other spaces or another order of its keys, or with a
// field no rule reads, offers no refresh, and one that changed does; a
// refresh holds it to the rules again; and a section set aside offers none.
func TestRC19C1ARefreshReadsTheSectionAgain(t *testing.T) {
	addon := &servingAddon{body: withSection(requestsSection)}
	srv := httptest.NewServer(addon)
	t.Cleanup(srv.Close)
	address := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	fake := newFakeStore()
	a := &API{addons: fake}
	if rec := postInstall(t, a, map[string]any{"proxyUrl": address}); rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	registerInstalls(fake)

	refreshable := func(t *testing.T, descriptor string) bool {
		t.Helper()
		d := decodeManifest(t, descriptor)
		discCache.mu.Lock()
		discCache.until, discCache.found = time.Now().Add(time.Minute), &discovered{v1: []byte("{}"), v2: []byte("{}"), descs: []Descriptor{d}}
		discCache.mu.Unlock()
		t.Cleanup(invalidateDiscovery)
		rows, err := a.addonRows(context.Background(), "requests")
		if err != nil || len(rows) != 1 {
			t.Fatalf("the addon's row: %v %+v", err, rows)
		}
		return rows[0].RefreshAvailable
	}
	if refreshable(t, withSection(requestsSection)) {
		t.Error("the addon serves what was installed: nothing to refresh")
	}
	var spaced bytes.Buffer
	_ = json.Indent(&spaced, []byte(encoded(requests(t))), "", "    ")
	if refreshable(t, withSection(spaced.String())) {
		t.Error("the same section, in other spaces and another order of its keys, offers no refresh")
	}
	s := requests(t)
	set(s, "ignored", "contributions", 2, "show", "card", "colour")
	if refreshable(t, withSection(encoded(s))) {
		t.Error("a field no rule reads offers no refresh")
	}
	s = requests(t)
	contribution(s, "discover")["title"] = "discover more"
	if !refreshable(t, withSection(encoded(s))) {
		t.Error("a section that changed offers a refresh")
	}
	s = requests(t)
	contribution(s, "find")["params"] = []any{map[string]any{"name": "q", "from": "title.id"}}
	if !refreshable(t, withSection(encoded(s))) {
		t.Error("a section that breaks a rule now offers a refresh, which says why it is refused")
	}

	// The refresh holds it to the rules again, and writes nothing.
	addon.set(withSection(encoded(s)))
	rec := postInstall(t, a, map[string]any{"proxyUrl": address})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `from "title.id", which the slot search.group doesn't hand over`) || len(fake.installs) != 1 {
		t.Errorf("a refresh refuses what an install refuses: %d %s, %d installs", rec.Code, rec.Body, len(fake.installs))
	}
	// A refresh with a changed section keeps the new one.
	s = requests(t)
	contribution(s, "discover")["title"] = "discover more"
	addon.set(withSection(encoded(s)))
	if rec := postInstall(t, a, map[string]any{"proxyUrl": address}); rec.Code != http.StatusOK || len(fake.installs) != 2 {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	if kept, _ := storedApps(fake.installs[1].Addon.Manifest); kept.Contributions[3].Title != "discover more" {
		t.Errorf("the refresh keeps what it read: %+v", kept.Contributions[3])
	}

	// A section set aside: what is served offers no refresh while it is.
	newer := withSection(`{"schema": 2, "contributions": [{"key": "x", "slot": "home.row"}]}`)
	addon.set(newer)
	if rec := postInstall(t, a, map[string]any{"proxyUrl": address}); rec.Code != http.StatusOK {
		t.Fatalf("refresh to a section set aside: %d %s", rec.Code, rec.Body)
	}
	registerInstalls(fake)
	if refreshable(t, newer) {
		t.Error("a section set aside offers no refresh while the addon serves it")
	}
}

// servingAddon answers its descriptor at the path of version 2, as it is set.
type servingAddon struct {
	mu   sync.Mutex
	body string
}

func (s *servingAddon) set(body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.body = body
}

func (s *servingAddon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != wellKnownCapabilityV2 {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprint(w, s.body)
}

// 19.C1: a chart addon is registered by the same rules: one whose section
// breaks one is not registered, and its registration error says why.
func TestRC19C1AChartAddonIsHeldToTheSameRules(t *testing.T) {
	e := newChartEnv(t)
	e.api.workloads = fakeWorkloads{available: true}
	e.kube.Put("zaentrums", map[string]any{"metadata": map[string]any{"name": "zaentrum"}, "spec": map[string]any{"hostname": "zaentrum.example.org"}})
	s := requests(t)
	set(s, "https://elsewhere.example/{poster}", "contributions", 0, "show", "card", "picture")
	servedChart := decodeManifest(t, chartManifest)
	servedChart.CapabilityVersion = 2
	servedChart.Extends = json.RawMessage(`{"chino": ` + encoded(s) + `}`)
	e.api.registration.fetch = func(context.Context, string) (Descriptor, error) { return servedChart, nil }
	e.seed("example", map[string]any{"chart": map[string]any{"ref": "oci://registry.example.org/charts/example", "version": "1.2.0"}}, nil)
	e.kube.SetStatus(addonPlural, "example", readyStatus(e, "1.2.0", "example"))
	e.api.syncChartAddons(context.Background())
	if len(e.store.installs) != 0 {
		t.Fatalf("a chart addon whose section breaks a rule is not registered: %d installs", len(e.store.installs))
	}
	if msg := e.api.registrationErrors(context.Background())["example"]; !strings.Contains(msg, `extends.chino: the contribution "find" names an address in show.card.picture`) {
		t.Errorf("its registration error says why: %q", msg)
	}
	// Fixed, it is registered with its section.
	servedChart.Extends = json.RawMessage(`{"chino": ` + requestsSection + `}`)
	e.api.syncChartAddons(context.Background())
	if len(e.store.installs) != 1 {
		t.Fatalf("registered once its section holds to the rules: %d installs, error %q", len(e.store.installs), e.api.registrationErrors(context.Background())["example"])
	}
	if kept, ok := storedApps(e.store.installs[0].Addon.Manifest); !ok || len(kept.Contributions) != 6 {
		t.Errorf("the chart addon's section is kept: %s", e.store.installs[0].Addon.Manifest)
	}
}

// 19.C1, hostile sections: what an addon may write to reach past the rules,
// each refused with the rule it breaks — or, where it reaches nothing, taken
// as what it is.
func TestRC19C1AHostileSectionIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		change func(s map[string]any)
		why    string
	}{
		"a picture on another host, in capitals": {func(s map[string]any) {
			set(s, "HTTPS://ELSEWHERE.EXAMPLE/{poster}", "contributions", 0, "show", "card", "picture")
		}, `names an address in show.card.picture`},
		"a picture that runs": {func(s map[string]any) {
			set(s, "javascript:fetch('/api/portal/addons')", "contributions", 5, "show", "picture")
		}, `names an address in show.picture`},
		"pictures on another host": {func(s map[string]any) { s["pictures"] = "//elsewhere.example/pictures/" },
			`its pictures "//elsewhere.example/pictures/" break the rule of a path`},
		"pictures at a scheme": {func(s map[string]any) { s["pictures"] = "https://elsewhere.example/" },
			`its pictures "https://elsewhere.example/" break the rule of a path`},
		"a read past the addon, encoded twice": {func(s map[string]any) {
			set(s, "/api/%252e%252e/%252e%252e/api/portal/addons", "contributions", 0, "read", "path")
		}, `breaks the rule of a path: must not contain an encoded '%'`},
		"a read with a dot of another script": {func(s map[string]any) {
			set(s, "/api/‥/people", "contributions", 0, "read", "path")
		}, `breaks the rule of a path: must hold printable ASCII only`},
		"a read with a full-width solidus": {func(s map[string]any) {
			set(s, "/api/titles／..／people", "contributions", 0, "read", "path")
		}, `breaks the rule of a path`},
		"a read with a backslash": {func(s map[string]any) { set(s, `/api\..\people`, "contributions", 5, "read", "path") },
			`breaks the rule of a path: must not contain spaces, fragments or backslashes`},
		"an action that posts elsewhere": {func(s map[string]any) {
			set(s, "//elsewhere.example/api/requests", "contributions", 5, "show", "actions", 0, "call", "path")
		}, `declares the path "//elsewhere.example/api/requests" for show.actions[0].call, which breaks the rule of a path`},
		"a read that would post": {func(s map[string]any) { set(s, "POST", "contributions", 4, "read", "method") },
			`the contribution "mine" names a method for its read`},
		"an escape in a title": {func(s map[string]any) { contribution(s, "find")["title"] = "\x1b]0;owned\x07" },
			`the contribution "find" holds a control character in title: "\x1b]0;owned\a"`},
		"text that turns around": {func(s map[string]any) { set(s, "{title}\u202egnp.exe", "contributions", 0, "show", "card", "title") },
			`holds a bidirectional formatting character in show.card.title`},
		"a section far too large": {func(s map[string]any) { s["zz"] = strings.Repeat("x", 100<<10) },
			`the section has `},
		"too many contributions": {func(s map[string]any) {
			for i := range 40 {
				add(s, copied(s, "title", fmt.Sprintf("t%d", i)))
			}
		}, `it declares 46 contributions, and an addon declares 9 at the most`},
		"a slot of its own": {func(s map[string]any) { contribution(s, "mine")["slot"] = "player.overlay" },
			`goes to the slot "player.overlay", which is none of schema 1's`},
		"a template of its own": {func(s map[string]any) { set(s, "webview", "contributions", 3, "show", "template") },
			`shows the template "webview", which the slot page doesn't take`},
		"search that is handed the person": {func(s map[string]any) { set(s, "person.sub", "contributions", 0, "params", 0, "from") },
			`takes the value "q" from "person.sub", which the slot search.group doesn't hand over`},
		"a page that is handed what is typed": {func(s map[string]any) {
			contribution(s, "discover")["params"] = []any{map[string]any{"name": "q", "from": "search.words"}}
		}, `takes the value "q" from "search.words", which the slot page doesn't hand over: it hands over nothing`},
		"a page for one thing that is handed a title": {func(s map[string]any) { set(s, "title.imdb", "contributions", 5, "params", 1, "from") },
			`takes the value "id" from "title.imdb", which the slot detail doesn't hand over`},
		"a contribution for a role of its own": {func(s map[string]any) { contribution(s, "asked")["role"] = "owner" },
			`the contribution "asked" names the role "owner", which is none a contribution has: user or admin`},
		"a value sent in a header": {func(s map[string]any) { set(s, "header", "contributions", 0, "params", 0, "in") },
			`the contribution "find" takes the value "q" in "header", which is neither path nor query`},
		"a value of a type of its own": {func(s map[string]any) { set(s, "file", "contributions", 5, "show", "actions", 0, "params", 0, "type") },
			`takes the value "id" of the type "file" in show.actions[0].params, which is neither string nor int`},
		"a title where a list goes": {func(s map[string]any) { contribution(s, "find")["title"] = []any{"a", "b"} },
			// Older Go names the field contributions.title, newer contributions.0.title.
			`.title" is array, which is not what schema 1 declares there`},
		"contributions that are no list": {func(s map[string]any) { s["contributions"] = map[string]any{"find": "x"} },
			`"contributions" is object, which is not what schema 1 declares there`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			c.change(s)
			refuses(t, s, c.why)
		})
	}
	t.Run("an else that goes on and on", func(t *testing.T) {
		s := requests(t)
		open := map[string]any{"key": "title", "with": map[string]any{"kind": "{kind}", "id": "{id}"}}
		for range 500 {
			open = map[string]any{"item": "{libraryId}", "else": open}
		}
		set(s, open, "contributions", 0, "show", "card", "open")
		accepts(t, s)
		set(s, map[string]any{"item": "{libraryId}", "else": map[string]any{"key": "nowhere"}}, "contributions", 0, "show", "card", "open")
		refuses(t, s, `opens "nowhere" in show.card.open.else`)
	})
}

// actionAs is an action again, under another key.
func actionAs(action any, key string) map[string]any {
	var a map[string]any
	_ = json.Unmarshal([]byte(encoded(action)), &a)
	a["key"] = key
	return a
}

// 19.C1, the lead's ruling on 19.3.4: an action's key is of a contribution's
// key's shape and is one action's within its contribution, as it becomes a
// segment of the path an app runs it at.
func TestRC19C1AnActionsKeyIsOfItsShapeAndOneActions(t *testing.T) {
	for _, key := range []string{"", "Ask", "1ask", "-ask", "ask_it", "ask it", "ask/it", "ask?x", long(33)} {
		t.Run(fmt.Sprintf("the key %q", key), func(t *testing.T) {
			s := requests(t)
			set(s, key, "contributions", 5, "show", "actions", 0, "key")
			refuses(t, s, fmt.Sprintf(`the contribution "title" has the action key %q in show.actions[0], which is not of its shape: one word of lowercase letters, digits and hyphens that starts with a letter, 32 characters at the most`, key))
		})
	}
	t.Run("two actions of a row with one key", func(t *testing.T) {
		s := requests(t)
		actions := at(s, "contributions", 4, "show", "row", "actions").([]any)
		set(s, append(actions, actionAs(actions[0], "cancel")), "contributions", 4, "show", "row", "actions")
		refuses(t, s, `the contribution "mine" has two actions with the key "cancel" in show.row.actions, and a key is one action's`)
	})
	t.Run("two actions of a page for one thing with one key", func(t *testing.T) {
		s := requests(t)
		actions := at(s, "contributions", 5, "show", "actions").([]any)
		set(s, append(actions, actions[0]), "contributions", 5, "show", "actions")
		refuses(t, s, `the contribution "title" has two actions with the key "ask" in show.actions, and a key is one action's`)
	})
	t.Run("one key in two contributions", func(t *testing.T) {
		s := requests(t)
		set(s, "cancel", "contributions", 5, "show", "actions", 0, "key")
		accepts(t, s)
	})
}

// 19.C1, the lead's ruling on 19.3.5: a placeholder in a read's path, or in
// an action's call, that no value fills, and no slot hands over, is refused:
// the call would go out with braces in its path.
func TestRC19C1APlaceholderInAPathIsFilled(t *testing.T) {
	for name, c := range map[string]struct {
		path  []any
		value string
		why   string
	}{
		"a read's placeholder no value fills": {[]any{"contributions", 5, "read", "path"}, "/api/titles/{kind}/{idd}",
			`the contribution "title" declares the path "/api/titles/{kind}/{idd}" for its read, whose placeholder "{idd}" no value of it fills`},
		"one in the query": {[]any{"contributions", 0, "read", "path"}, "/api/titles/find?q={query}",
			`the contribution "find" declares the path "/api/titles/find?q={query}" for its read, whose placeholder "{query}" no value of it fills`},
		"what another slot hands over": {[]any{"contributions", 0, "read", "path"}, "/api/titles/{title.id}",
			`the contribution "find" declares the path "/api/titles/{title.id}" for its read, whose placeholder "{title.id}" names what a slot hands over, which reaches a path only through a value that takes it with from, under that value's own name`},
		"what its own slot hands over": {[]any{"contributions", 0, "read", "path"}, "/api/titles/find?q={search.words}",
			`the contribution "find" declares the path "/api/titles/find?q={search.words}" for its read, whose placeholder "{search.words}" names what a slot hands over, which reaches a path only through a value that takes it with from, under that value's own name`},
		"what a title's page hands over, beside a value that takes it": {[]any{"contributions", 1, "read", "path"}, "/api/requests/{title.imdb}",
			`the contribution "asked" declares the path "/api/requests/{title.imdb}" for its read, whose placeholder "{title.imdb}" names what a slot hands over`},
		"a row's read on a page, which is handed nothing": {[]any{"contributions", 3, "show", "rows", 0, "read", "path"}, "/api/discover/{list}",
			`the contribution "discover" declares the path "/api/discover/{list}" for its show.rows[0].read, whose placeholder "{list}" no value of it fills`},
		"an empty placeholder": {[]any{"contributions", 1, "read", "path"}, "/api/requests/{kind}/{}",
			`the contribution "asked" declares the path "/api/requests/{kind}/{}" for its read, whose placeholder "{}" no value of it fills`},
		"a brace of no placeholder": {[]any{"contributions", 1, "read", "path"}, "/api/requests/{kind/{id}",
			`the contribution "asked" declares the path "/api/requests/{kind/{id}" for its read, which holds a brace that opens or closes no placeholder`},
		"a brace that closes nothing": {[]any{"contributions", 4, "read", "path"}, "/api/requests}",
			`the contribution "mine" declares the path "/api/requests}" for its read, which holds a brace that opens or closes no placeholder`},
		"an action's placeholder no value of it fills": {[]any{"contributions", 4, "show", "row", "actions", 0, "call", "path"}, "/api/requests/{requestId}/cancel",
			`the contribution "mine" declares the path "/api/requests/{requestId}/cancel" for show.row.actions[0].call, whose placeholder "{requestId}" no value of the action fills`},
		"an action's placeholder the contribution's value fills, not the action's": {[]any{"contributions", 5, "show", "actions", 0, "call", "path"}, "/api/requests/{kind}",
			`the contribution "title" declares the path "/api/requests/{kind}" for show.actions[0].call, whose placeholder "{kind}" no value of the action fills`},
		"an action's brace of no placeholder": {[]any{"contributions", 5, "show", "actions", 0, "call", "path"}, "/api/requests/{",
			`the contribution "title" declares the path "/api/requests/{" for show.actions[0].call, which holds a brace that opens or closes no placeholder`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			refuses(t, s, c.why)
		})
	}
	for name, c := range map[string]struct {
		path  []any
		value string
	}{
		"a value in the query":              {[]any{"contributions", 0, "read", "path"}, "/api/titles/find?q={q}"},
		"an action's own value in the call": {[]any{"contributions", 4, "show", "row", "actions", 0, "call", "path"}, "/api/requests/{id}"},
	} {
		t.Run("filled: "+name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			accepts(t, s)
		})
	}
}

// 19.C1, 19.3.5 as the review reads it: a path names no scheme or host as
// it is written, beyond what the rule of a path holds it to — a read's, a
// row's read's, an action's call's and the pictures.
func TestRC19C1APathNamesNoAddress(t *testing.T) {
	for _, path := range []string{"/api/https:/evil.example/x", "/www.evil.example/x", "/api/javascript:alert(1)", "/mailto:x@evil.example"} {
		t.Run("a read's "+path, func(t *testing.T) {
			s := requests(t)
			set(s, path, "contributions", 0, "read", "path")
			refuses(t, s, fmt.Sprintf(`the contribution "find" names an address in the path %q for its read: a description holds no address`, path))
		})
	}
	t.Run("a row's read", func(t *testing.T) {
		s := requests(t)
		set(s, "/api/https:/evil.example/x", "contributions", 3, "show", "rows", 0, "read", "path")
		refuses(t, s, `the contribution "discover" names an address in the path "/api/https:/evil.example/x" for its show.rows[0].read: a description holds no address`)
	})
	t.Run("an action's call", func(t *testing.T) {
		s := requests(t)
		set(s, "/www.evil.example/{id}", "contributions", 4, "show", "row", "actions", 0, "call", "path")
		refuses(t, s, `the contribution "mine" names an address in the path "/www.evil.example/{id}" for show.row.actions[0].call: a description holds no address`)
	})
	t.Run("the pictures", func(t *testing.T) {
		s := requests(t)
		s["pictures"] = "/x/https:/evil.example/"
		refuses(t, s, `its pictures "/x/https:/evil.example/" name an address: a description holds no address`)
	})
}

// 19.C1, 19.3.5: www. at the start of a word names a host, whatever follows
// it; a letter of any script is part of a word.
func TestRC19C1WwwAtTheStartOfAWordNamesAHost(t *testing.T) {
	for name, c := range map[string]struct {
		value string
		path  []any
		where string
	}{
		"www and a placeholder":            {"www.{site}", []any{"contributions", 0, "show", "card", "line"}, "show.card.line"},
		"www and a word":                   {"see www.evil", []any{"contributions", 5, "show", "actions", 0, "done", "toast"}, "show.actions[0].done.toast"},
		"www and a host of another script": {"www.bücher.de", []any{"contributions", 4, "show", "empty"}, "show.empty"},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			refuses(t, s, fmt.Sprintf(`names an address in %s, %q: a description holds no address`, c.where, c.value))
		})
	}
	for _, text := range []string{"awww.cute", "ätel:5", "Ödata:1", "sawww. yes"} {
		t.Run("in a word: "+text, func(t *testing.T) {
			s := requests(t)
			set(s, text, "contributions", 5, "show", "actions", 0, "done", "toast")
			accepts(t, s)
		})
	}
}

// 19.C1, 19.3.5 and the review's S1 and S4: a text is held to the rules as it
// reads — the apps' own words, an address and a title of nothing are looked
// for in its compatibility form, without the characters that show nothing —
// and a line or paragraph separator is refused. A character that shows
// nothing is the text's own, and is kept: a joiner in Persian, a soft hyphen,
// an emoji's selector and joiner. A letter of another script that only looks
// like one is not folded.
func TestRC19C1ATextIsHeldToTheRulesAsItReads(t *testing.T) {
	for name, c := range map[string]struct {
		value string
		path  []any
		why   string
	}{
		"an own word with a space of no width": {"Home\u200b", []any{"contributions", 3, "title"},
			`the contribution "discover" is titled "Home\u200b", which is one of the apps' own words for their views and menus`},
		"an own word with a soft hyphen": {"Set\u00adtings", []any{"contributions", 3, "title"},
			`the contribution "discover" is titled "Set\u00adtings", which is one of the apps' own words`},
		"an own word in full-width letters": {"ｓｅｔｔｉｎｇｓ", []any{"contributions", 3, "title"},
			`the contribution "discover" is titled "ｓｅｔｔｉｎｇｓ", which is one of the apps' own words`},
		"a title of a space of no width": {"\u200b", []any{"contributions", 3, "title"},
			`the contribution "discover" goes to page and has no title`},
		"a title of a Hangul filler": {"\u3164", []any{"contributions", 0, "title"},
			`the contribution "find" goes to search.group and has no title`},
		"www with a space of no width in it": {"w\u200bww.evil.example", []any{"contributions", 5, "show", "actions", 0, "done", "toast"},
			`the contribution "title" names an address in show.actions[0].done.toast, "w\u200bww.evil.example": a description holds no address`},
		"a scheme with full-width solidi": {"https:／／evil.example", []any{"contributions", 0, "show", "card", "line"},
			`the contribution "find" names an address in show.card.line, "https:／／evil.example": a description holds no address`},
		"a left-to-right mark": {"cancel\u200e", []any{"contributions", 4, "show", "row", "actions", 0, "label"},
			`the contribution "mine" holds a bidirectional formatting character in show.row.actions[0].label: "cancel\u200e"`},
		"a line separator": {"Nothing\u2028yet.", []any{"contributions", 4, "show", "empty"},
			`the contribution "mine" holds a line or paragraph separator in show.empty: "Nothing\u2028yet."`},
		"a paragraph separator": {"Cancel\u2029this?", []any{"contributions", 4, "show", "row", "actions", 0, "confirm", "text"},
			`holds a line or paragraph separator in show.row.actions[0].confirm.text`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			refuses(t, s, c.why)
		})
	}
	t.Run("letters of other scripts and marks that show", func(t *testing.T) {
		s := requests(t)
		contribution(s, "discover")["title"] = "découvrir · 発見 · открыть"
		set(s, "Asked for {title} ✓", "contributions", 5, "show", "actions", 0, "done", "toast")
		accepts(t, s)
	})
	// What shows nothing by itself is part of real text, and kept as written.
	for name, text := range map[string]string{
		"a Persian word with its non-joiner": "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645",
		"a German word with a soft hyphen":   "Donau\u00addampf",
		"a heart with its selector":          "asked \u2764\ufe0f",
		"a family of emoji joined":           "asked \U0001f468\u200d\U0001f469\u200d\U0001f467",
		"a keycap":                           "asked 1\ufe0f\u20e3",
	} {
		t.Run("kept: "+name, func(t *testing.T) {
			s := requests(t)
			contribution(s, "discover")["title"] = text
			set(s, text, "contributions", 1, "show", "facts", 0, "label")
			in := accepts(t, s)
			kept, _ := storedApps(in.Addon.Manifest)
			if kept.Contributions[3].Title != text || kept.Contributions[1].Show.Facts[0].Label != text {
				t.Errorf("the text is kept as written: %q, %q", kept.Contributions[3].Title, kept.Contributions[1].Show.Facts[0].Label)
			}
		})
	}
}

// 19.C1, 19.6: a badge's tone is one of the design system's — neutral, blue,
// green or amber — and a status's state one of its — neutral, information,
// success, warning or error. A colour, or anything else, is refused.
func TestRC19C1ATonesAndStatesAreTheDesignSystems(t *testing.T) {
	for _, tone := range []string{"red", "#ff0000", "Amber", "rgb(255,0,0)", ""} {
		t.Run("the tone "+tone, func(t *testing.T) {
			s := requests(t)
			set(s, tone, "contributions", 3, "show", "rows", 0, "card", "badge", "tones", "asked")
			refuses(t, s, fmt.Sprintf(`the contribution "discover" gives "asked" the tone %q in show.rows[0].card.badge.tones, which is none of the design system's: neutral, blue, green, amber`, tone))
		})
	}
	for _, state := range []string{"danger", "ok", "Error", "#00ff00"} {
		t.Run("the state "+state, func(t *testing.T) {
			s := requests(t)
			set(s, state, "contributions", 4, "show", "row", "status", "states", "done")
			refuses(t, s, fmt.Sprintf(`the contribution "mine" gives "done" the state %q in show.row.status.states, which is none of the design system's: neutral, information, success, warning, error`, state))
		})
	}
	t.Run("a page for one thing's state", func(t *testing.T) {
		s := requests(t)
		set(s, "pending", "contributions", 5, "show", "status", "states", "pending")
		refuses(t, s, `the contribution "title" gives "pending" the state "pending" in show.status.states`)
	})
	t.Run("each of them", func(t *testing.T) {
		s := requests(t)
		set(s, map[string]any{"a": "neutral", "b": "blue", "c": "green", "d": "amber"}, "contributions", 3, "show", "rows", 0, "card", "badge", "tones")
		set(s, map[string]any{"a": "neutral", "b": "information", "c": "success", "d": "warning", "e": "error"}, "contributions", 4, "show", "row", "status", "states")
		accepts(t, s)
	})
}

// 19.C1, 19.3.3: a section of a page for one thing whose when doesn't hold
// is left out, so its when is kept, and held to the rules as a row's is.
func TestRC19C1ASectionOfAPageForOneThingKeepsItsWhen(t *testing.T) {
	s := requests(t)
	set(s, map[string]any{"path": "like", "set": true}, "contributions", 5, "show", "sections", 0, "when")
	in := accepts(t, s)
	kept, _ := storedApps(in.Addon.Manifest)
	if w := kept.Contributions[5].Show.Sections[0].When; w == nil || w.Path != "like" || w.Set == nil || !*w.Set {
		t.Errorf("the section's when is kept: %+v", kept.Contributions[5].Show.Sections[0])
	}
	set(s, "like\x1b", "contributions", 5, "show", "sections", 0, "when", "path")
	refuses(t, s, `the contribution "title" holds a control character in show.sections[0].when.path: "like\x1b"`)
}

// 19.C1, 19.3.1: a page's icon is a name of the portal's palette, a word of
// lowercase letters, digits and hyphens; any other is refused.
func TestRC19C1AnIconIsANameOfThePalette(t *testing.T) {
	for _, icon := range []string{"Download", "a/b", "<svg onload=x>", "../x", "download.svg", "https://x.example/i.png", long(33)} {
		t.Run(icon, func(t *testing.T) {
			s := requests(t)
			contribution(s, "mine")["icon"] = icon
			refuses(t, s, fmt.Sprintf(`the contribution "mine" names the icon %q, which is no name of the portal's palette: a word of lowercase letters, digits and hyphens`, icon))
		})
	}
	t.Run("a name of the palette", func(t *testing.T) {
		s := requests(t)
		contribution(s, "mine")["icon"] = "arrow-down-to-line"
		accepts(t, s)
	})
}

// 19.C1, 19.3.1 and 19.3.4: a value is named in camelCase, once within its
// contribution or its action, of its type, where a read or a call takes it,
// with values that are a map from the value given to the value sent; an
// action's value is held to that as a read's is, its name to a text's rules.
func TestRC19C1AValueIsNamedOnceInCamelCaseAndTyped(t *testing.T) {
	for _, name := range []string{"", "Q", "1q", "q-x", "q_x", "q x", "qü"} {
		t.Run(fmt.Sprintf("the name %q", name), func(t *testing.T) {
			s := requests(t)
			set(s, name, "contributions", 0, "params", 0, "name")
			refuses(t, s, fmt.Sprintf(`the contribution "find" takes a value named %q in params[0], which is no name in camelCase: a lowercase letter, then letters and digits`, name))
		})
	}
	for name, c := range map[string]struct {
		change func(s map[string]any)
		why    string
	}{
		"two values of a contribution named alike": {func(s map[string]any) { set(s, "kind", "contributions", 1, "params", 1, "name") },
			`the contribution "asked" takes two values named "kind" in params, and a name is one value's`},
		"two values of an action named alike": {func(s map[string]any) { set(s, "id", "contributions", 5, "show", "actions", 0, "params", 1, "name") },
			`the contribution "title" takes two values named "id" in show.actions[0].params, and a name is one value's`},
		"an action's value sent in a header": {func(s map[string]any) { set(s, "header", "contributions", 5, "show", "actions", 0, "params", 0, "in") },
			`the contribution "title" takes the value "id" in "header" in show.actions[0].params, which is neither path, query nor body`},
		"an action's value named with a control character": {func(s map[string]any) {
			set(s, "id\x00", "contributions", 5, "show", "actions", 0, "params", 0, "name")
		},
			`the contribution "title" holds a control character in show.actions[0].params[0].name: "id\x00"`},
		"values that are a list": {func(s map[string]any) { set(s, []any{"movie"}, "contributions", 1, "params", 0, "values") },
			`the contribution "asked" takes the value "kind" with values in params[0] that are no map from each value given to the string it is sent as`},
		"values a string is sent as a number": {func(s map[string]any) { set(s, map[string]any{"movie": 1}, "contributions", 1, "params", 0, "values") },
			`takes the value "kind" with values in params[0] that are no map from each value given to the string it is sent as`},
		"values a whole number is sent as a string": {func(s map[string]any) {
			set(s, map[string]any{"one": "1"}, "contributions", 4, "show", "row", "actions", 0, "params", 0, "values")
		}, `the contribution "mine" takes the value "id" with values in show.row.actions[0].params[0] that are no map from each value given to the whole number it is sent as`},
		"values a whole number is sent as a fraction": {func(s map[string]any) {
			set(s, map[string]any{"one": 1.5}, "contributions", 4, "show", "row", "actions", 0, "params", 0, "values")
		}, `that are no map from each value given to the whole number it is sent as`},
		"values that are a word": {func(s map[string]any) { set(s, "movie", "contributions", 0, "params", 0, "values") },
			`the contribution "find" takes the value "q" with values in params[0] that are no map`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			c.change(s)
			refuses(t, s, c.why)
		})
	}
	t.Run("values of their types, and an action's value in the body", func(t *testing.T) {
		s := requests(t)
		set(s, map[string]any{"movie": "MOVIE", "series": "TV"}, "contributions", 1, "params", 0, "values")
		set(s, map[string]any{"one": 1, "two": 2}, "contributions", 4, "show", "row", "actions", 0, "params", 0, "values")
		set(s, "body", "contributions", 5, "show", "actions", 0, "params", 1, "in")
		accepts(t, s)
	})
}

// 19.C1, 19.3.4 and 19.6: an action's question and its toast, where it has
// them, and a card's badge say something.
func TestRC19C1AQuestionAToastAndABadgeSaySomething(t *testing.T) {
	for name, c := range map[string]struct {
		value string
		path  []any
		why   string
	}{
		"a question of nothing": {"", []any{"contributions", 4, "show", "row", "actions", 0, "confirm", "text"},
			`the contribution "mine" has a question in show.row.actions[0].confirm with no text`},
		"a question of spaces": {"   ", []any{"contributions", 4, "show", "row", "actions", 0, "confirm", "text"},
			`the contribution "mine" has a question in show.row.actions[0].confirm with no text`},
		"a toast of nothing": {"", []any{"contributions", 5, "show", "actions", 0, "done", "toast"},
			`the contribution "title" has a toast in show.actions[0].done with no text`},
		"a badge of nothing": {"", []any{"contributions", 3, "show", "rows", 0, "card", "badge", "text"},
			`the contribution "discover" has a badge in show.rows[0].card.badge with no text`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			refuses(t, s, c.why)
		})
	}
	t.Run("no question and no toast", func(t *testing.T) {
		s := requests(t)
		set(s, nil, "contributions", 4, "show", "row", "actions", 0, "confirm")
		set(s, nil, "contributions", 5, "show", "actions", 0, "done")
		accepts(t, s)
	})
}

// #36, 19.6 and 19.9: a fact is named by its label and shows a text or a
// time, and a card and a list's row are named by their titles. An app leaves
// one without out, without a word; the install refuses it, with the reason.
func TestAFactACardAndARowAreNamed(t *testing.T) {
	for name, c := range map[string]struct {
		value any
		path  []any
		why   string
	}{
		"a detail fact with no label": {nil, []any{"contributions", 5, "show", "facts", 0, "label"},
			`the contribution "title" has a fact in show.facts[0] with no label: a fact is named by it`},
		"a detail fact labelled with spaces": {"  ", []any{"contributions", 5, "show", "facts", 1, "label"},
			`the contribution "title" has a fact in show.facts[1] with no label: a fact is named by it`},
		"a fact of a section with no label": {"", []any{"contributions", 1, "show", "facts", 1, "label"},
			`the contribution "asked" has a fact in show.facts[1] with no label: a fact is named by it`},
		"a fact that shows nothing": {nil, []any{"contributions", 1, "show", "facts", 0, "text"},
			`the contribution "asked" has a fact in show.facts[0] with neither a text nor a time: a fact shows one`},
		"a card with no title": {"", []any{"contributions", 0, "show", "card", "title"},
			`the contribution "find" has a card in show.card with no title: a card is named by it`},
		"a row's card with no title": {nil, []any{"contributions", 3, "show", "rows", 1, "card", "title"},
			`the contribution "discover" has a card in show.rows[1].card with no title: a card is named by it`},
		"a section's card with no title": {" ", []any{"contributions", 5, "show", "sections", 0, "card", "title"},
			`the contribution "title" has a card in show.sections[0].card with no title: a card is named by it`},
		"a list's row with no title": {"", []any{"contributions", 4, "show", "row", "title"},
			`the contribution "mine" has a row in show.row with no title: a row is named by it`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			refuses(t, s, c.why)
		})
	}
	t.Run("a fact of a time alone", func(t *testing.T) {
		s := requests(t)
		set(s, nil, "contributions", 5, "show", "facts", 0, "text")
		set(s, "{releasedAt}", "contributions", 5, "show", "facts", 0, "time")
		accepts(t, s)
	})
}

// 19.C1: a contribution's key is none of the words the routes the apps ask
// keep beside it (19.4.1, 19.4.6).
func TestRC19C1AKeyIsNoneOfTheRoutesWords(t *testing.T) {
	for _, key := range []string{"pictures", "actions", "contributions"} {
		t.Run(key, func(t *testing.T) {
			s := requests(t)
			contribution(s, "mine")["key"] = key
			refuses(t, s, fmt.Sprintf(`contributions[4] has the key %q, a word the routes the apps ask keep beside a contribution's key: pictures, actions, contributions`, key))
		})
	}
}

// 19.C1: what is kept is in one spelling — a call's body, what a value is
// sent as and what a when compares with, written with their keys in another
// order, are the same section and keep its hash; a call's method is kept in
// capitals.
func TestRC19C1WhatIsKeptIsInOneSpelling(t *testing.T) {
	spelt := func(body, values, is string) string {
		section := strings.Replace(requestsSection, `"body": { "id": "{id}", "title": "{title}" }`, `"body": `+body, 1)
		section = strings.Replace(section, `{ "name": "kind", "in": "path", "from": "title.kind" }`, `{ "name": "kind", "in": "path", "from": "title.kind", "values": `+values+` }`, 1)
		return strings.Replace(section, `"is": [false]`, `"is": `+is, 1)
	}
	one := spelt(`{ "id": "{id}", "title": "{title}", "n": {"a": 1, "b": 2} }`, `{ "movie": "MOVIE", "series": "TV" }`, `[{"held": false, "by": "x"}]`)
	other := spelt(`{"n": {"b": 2, "a": 1}, "title": "{title}", "id": "{id}"}`, `{"series": "TV", "movie": "MOVIE"}`, `[{"by": "x", "held": false}]`)
	changed := spelt(`{"n": {"b": 2, "a": 1}, "title": "{title}", "id": "{id}", "more": true}`, `{"series": "TV", "movie": "MOVIE"}`, `[{"by": "x", "held": false}]`)
	if one == requestsSection || !strings.Contains(one, `"values"`) || !strings.Contains(one, `"held": false`) {
		t.Fatalf("the section is spelt as the test means: %s", one)
	}
	_, a := canonicalManifest(decodeManifest(t, withSection(one)))
	_, b := canonicalManifest(decodeManifest(t, withSection(other)))
	_, c := canonicalManifest(decodeManifest(t, withSection(changed)))
	if a != b {
		t.Error("the same section in another order of its keys keeps its hash")
	}
	if a == c {
		t.Error("a section that changed changes its hash")
	}
	in := accepts(t, other)
	kept, _ := storedApps(in.Addon.Manifest)
	if body := string(kept.Contributions[5].Show.Actions[0].Call.Body); body != `{"id":"{id}","n":{"a":1,"b":2},"title":"{title}"}` {
		t.Errorf("a call's body is kept in one spelling: %s", body)
	}
	if values := string(kept.Contributions[1].Params[0].Values); values != `{"movie":"MOVIE","series":"TV"}` {
		t.Errorf("a value's values are kept in one spelling: %s", values)
	}

	s := requests(t)
	set(s, "post", "contributions", 5, "show", "actions", 0, "call", "method")
	set(s, "Post", "contributions", 4, "show", "row", "actions", 0, "call", "method")
	in = accepts(t, s)
	kept, _ = storedApps(in.Addon.Manifest)
	if m1, m2 := kept.Contributions[5].Show.Actions[0].Call.Method, kept.Contributions[4].Show.Row.Actions[0].Call.Method; m1 != "POST" || m2 != "POST" {
		t.Errorf("a call's method is kept in capitals: %q, %q", m1, m2)
	}
}

// 19.C1: a path holds no brace percent-encoded, in any case: a value would
// be read as filling it, or the addon would read it as one.
func TestRC19C1APathHoldsNoEncodedBrace(t *testing.T) {
	for name, c := range map[string]struct {
		value string
		path  []any
		why   string
	}{
		"a read's":     {"/api/titles/%7Bq%7D", []any{"contributions", 0, "read", "path"}, `the contribution "find" declares the path "/api/titles/%7Bq%7D" for its read, which holds a brace percent-encoded`},
		"in lowercase": {"/api/titles/%7bq%7d", []any{"contributions", 0, "read", "path"}, `declares the path "/api/titles/%7bq%7d" for its read, which holds a brace percent-encoded`},
		"a row's":      {"/api/discover/x%7D", []any{"contributions", 3, "show", "rows", 0, "read", "path"}, `for its show.rows[0].read, which holds a brace percent-encoded`},
		"a call's":     {"/api/requests/%7bid%7d", []any{"contributions", 4, "show", "row", "actions", 0, "call", "path"}, `declares the path "/api/requests/%7bid%7d" for show.row.actions[0].call, which holds a brace percent-encoded`},
	} {
		t.Run(name, func(t *testing.T) {
			s := requests(t)
			set(s, c.value, c.path...)
			refuses(t, s, c.why)
		})
	}
}

// 19.C1, 19.4.6: the pictures are one path, under which every picture lies,
// so they hold no query and no brace; and a picture written out with no
// placeholder is a path.
func TestRC19C1APictureIsAPathUnderThePictures(t *testing.T) {
	for _, pictures := range []string{"/api/pictures/?size=w342", "/api/{size}/", "/api/%7Bsize%7D/", "/api/pictures}"} {
		t.Run("the pictures "+pictures, func(t *testing.T) {
			s := requests(t)
			s["pictures"] = pictures
			refuses(t, s, fmt.Sprintf(`its pictures %q hold a query or a brace: they are one path, under which every picture lies`, pictures))
		})
	}
	for picture, why := range map[string]string{
		"poster.jpg":                   "must start with '/'",
		"/api/pictures/../people":      "must not contain '..'",
		"/api/pictures/%2e%2e/x.jpg":   "must not contain '..'",
		"/api/pictures/poster one.jpg": "must not contain spaces, fragments or backslashes",
	} {
		t.Run("a picture written out: "+picture, func(t *testing.T) {
			s := requests(t)
			set(s, picture, "contributions", 0, "show", "card", "picture")
			refuses(t, s, fmt.Sprintf(`the contribution "find" shows the picture %q in show.card.picture, which breaks the rule of a path: %s`, picture, why))
		})
	}
	t.Run("a picture written out that is a path", func(t *testing.T) {
		s := requests(t)
		set(s, "/api/pictures/fallback.jpg", "contributions", 0, "show", "card", "picture")
		accepts(t, s)
	})
	// 19.C1, the review's N1: a picture written out lies under the pictures,
	// as it is decoded.
	for name, c := range map[string]struct{ pictures, picture string }{
		"another route of the addon":      {"/api/pictures/", "/api/requests/secret.jpg"},
		"a page for one thing's picture":  {"/api/pictures/", "/api/requests/1/poster.jpg"},
		"a name that only begins as them": {"/api/pictures", "/api/picturesque.jpg"},
		"the pictures themselves":         {"/api/pictures/", "/api/pictures"},
	} {
		t.Run("not under the pictures: "+name, func(t *testing.T) {
			s := requests(t)
			s["pictures"] = c.pictures
			set(s, c.picture, "contributions", 0, "show", "card", "picture")
			refuses(t, s, fmt.Sprintf(`the contribution "find" shows the picture %q in show.card.picture, which is no path under the section's pictures %q`, c.picture, c.pictures))
		})
	}
	for name, c := range map[string]struct{ pictures, picture string }{
		"pictures without a slash at their end": {"/api/pictures", "/api/pictures/fallback.jpg"},
		"a letter of it encoded":                {"/api/pictures/", "/api/%70ictures/fallback.jpg"},
		"with a query":                          {"/api/pictures/", "/api/pictures/fallback.jpg?size=w342"},
	} {
		t.Run("under the pictures: "+name, func(t *testing.T) {
			s := requests(t)
			s["pictures"] = c.pictures
			set(s, c.picture, "contributions", 0, "show", "card", "picture")
			accepts(t, s)
		})
	}
}
