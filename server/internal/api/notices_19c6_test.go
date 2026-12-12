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
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The addon that takes requests, as its service account: chapter 19's
// example, whose page for one thing is "title", opened with a kind (movie
// or series) and an id (a whole number).
var addonRequests = authtest.ServiceAccount("requests", "zaentrum-addon")

// noticeOpenEnv is portal-api with the addon that takes requests installed
// (appsEnv), and an addon "other" that adds nothing to the apps.
func noticeOpenEnv(t *testing.T) *appsEnv {
	t.Helper()
	e := newAppsEnv(t)
	e.store.apps["other"] = model.App{Key: "other", Title: "Other Addon", Icon: "puzzle", Enabled: true}
	e.store.addons["other"] = model.Addon{Key: "other", Title: "Other Addon"}
	return e
}

// opens is a notice's open as an addon posts it.
func opens(key string, with map[string]any) map[string]any {
	return map[string]any{"key": key, "with": with}
}

// 19.C6: an addon's service account posts a notice that opens a page for one
// thing of its own, in place of a link, with the values that page takes; the
// notice keeps it, and the person is served it — the key and the values, as
// text — beside the addon it is from. What an app needs to open it is there:
// the list names the page while it is offered, and its content answers to
// those values. A notice without a page is served open null; a page beside a
// title is kept, as the title comes first in the app.
func TestRC19C6ANoticeOpensAPageOfItsAddonsOwn(t *testing.T) {
	e := noticeOpenEnv(t)
	rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices",
		notice("user-viewer", "open", opens("title", map[string]any{"kind": "series", "id": "7"})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("posted: %d %s", rec.Code, rec.Body)
	}
	want := &model.NoticeOpen{Key: "title", With: map[string]string{"kind": "series", "id": "7"}}
	if got := decodeAs[model.Notice](t, rec); got.Addon != "requests" || got.Link != "" || !reflect.DeepEqual(got.Open, want) {
		t.Errorf("answered %+v", got)
	}
	if rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices",
		notice("user-viewer", "title", "with its title", "itemId", "item-1", "open", opens("title", map[string]any{"kind": "movie", "id": "4711"}))); rec.Code != http.StatusCreated {
		t.Fatalf("beside a title: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices",
		notice("user-viewer", "title", "a link", "link", "/portal/app/requests")); rec.Code != http.StatusCreated {
		t.Fatalf("a link alone: %d %s", rec.Code, rec.Body)
	}

	// What the person is served: newest first.
	rec = e.do(viewerMedia, http.MethodGet, "/api/portal/me/notices", nil)
	var served struct {
		Notices []map[string]json.RawMessage `json:"notices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &served); err != nil || len(served.Notices) != 3 {
		t.Fatalf("served %d %s", rec.Code, rec.Body)
	}
	for i, wantOpen := range []string{
		`null`,
		`{"key":"title","with":{"id":"4711","kind":"movie"}}`,
		`{"key":"title","with":{"id":"7","kind":"series"}}`,
	} {
		if got := string(served.Notices[i]["open"]); got != wantOpen {
			t.Errorf("notice %d: open %s, want %s", i, got, wantOpen)
		}
		if got := string(served.Notices[i]["addon"]); got != `"requests"` {
			t.Errorf("notice %d is from %s", i, got)
		}
	}
	if got := string(served.Notices[1]["itemId"]); got != `"item-1"` {
		t.Errorf("the title beside the page: %s", got)
	}

	// The app finds the page in the list the server answers it, and asks
	// its content with the notice's values.
	var l listed
	e.get(viewerMedia, "/api/portal/contributions/chino?schema=1", &l)
	if !slices.Contains(l.keys(), "requests/title") {
		t.Fatalf("the page is not in the list: %v", l.keys())
	}
	e.addon.json("/api/titles/tv/7", map[string]any{"title": "Sintel"})
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=series&id=7", nil); rec.Code != http.StatusOK {
		t.Errorf("the page, asked with the notice's values: %d %s", rec.Code, rec.Body)
	}

	// A page the server no longer offers the person is no longer in the
	// list, and its content is no contribution: the app only marks the
	// notice read. The notice still names it.
	e.change("requests", "title", func(c *model.AddonContribution) { c.On = false })
	e.get(viewerMedia, "/api/portal/contributions/chino?schema=1", &l)
	if slices.Contains(l.keys(), "requests/title") {
		t.Errorf("a page switched off is listed: %v", l.keys())
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=series&id=7", nil); rec.Code != http.StatusNotFound || code(t, rec) != "no_such_contribution" {
		t.Errorf("a page switched off: %d %s", rec.Code, rec.Body)
	}
	if got := e.listOf(viewerMedia); len(got.Notices) != 3 || got.Notices[2].Open == nil || got.Notices[2].Open.Key != "title" {
		t.Errorf("after the switch: %+v", got.Notices)
	}
}

// 19.C6: only an addon's own service account names a page, and only one of
// that addon's: a person posting to themselves is refused one, whatever addon
// they name; another addon's service account names a page of its own, and
// the addon that takes requests has none of the other's; an admin and a
// person don't post as an addon at all. Nothing is stored.
func TestRC19C6OnlyTheAddonsOwnServiceAccountNamesAPage(t *testing.T) {
	e := noticeOpenEnv(t)
	page := opens("title", map[string]any{"kind": "movie", "id": "4711"})
	viewerShell := authtest.Person("zaentrum-web", "viewer", "zaentrum-user")
	for _, c := range []struct {
		name   string
		claims map[string]any
		path   string
		body   map[string]any
		want   int
		reason string
	}{
		{"a person, to themselves, from the addon that has the page", viewerShell, "/api/portal/me/notices",
			ownNotice("requests", "open", page), http.StatusBadRequest, "only an addon's service account names a page"},
		{"a person, to themselves, with an empty open", viewerShell, "/api/portal/me/notices",
			ownNotice("requests", "open", map[string]any{}), http.StatusBadRequest, "only an addon's service account names a page"},
		{"another addon, naming the page by its key", addonOther, "/api/portal/notices",
			notice("user-viewer", "open", page), http.StatusBadRequest, `"title" is no page of the addon other`},
		{"another addon, naming the addon too", addonOther, "/api/portal/notices",
			notice("user-viewer", "addon", "requests", "open", page), http.StatusBadRequest, "unknown field"},
		{"an admin", adminPortal, "/api/portal/notices", notice("user-viewer", "open", page), http.StatusForbidden, ""},
		{"a person, as an addon", viewerMedia, "/api/portal/notices", notice("user-viewer", "open", page), http.StatusForbidden, ""},
	} {
		rec := e.do(c.claims, http.MethodPost, c.path, c.body)
		if rec.Code != c.want || !strings.Contains(rec.Body.String(), c.reason) {
			t.Errorf("%s: %d %s, want %d and %q", c.name, rec.Code, strings.TrimSpace(rec.Body.String()), c.want, c.reason)
		}
	}
	if got := e.notices.all(); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
	// "open": null is no page: the notice is posted as one that names none.
	if rec := e.do(viewerShell, http.MethodPost, "/api/portal/me/notices", ownNotice("requests", "open", nil)); rec.Code != http.StatusCreated {
		t.Errorf("open null, to themselves: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(addonOther, http.MethodPost, "/api/portal/notices", notice("user-viewer", "open", nil)); rec.Code != http.StatusCreated {
		t.Errorf("open null, from another addon: %d %s", rec.Code, rec.Body)
	}
	for _, n := range e.notices.all() {
		if n.Open != nil {
			t.Errorf("stored a page: %+v", n)
		}
	}
}

// 19.C6: portal-api refuses an open that names no page of the addon — a key
// of none of its contributions, or of one that is no page for one thing — and
// one whose values aren't those the page takes: one left out, one it doesn't
// know, one its values don't name, one not of its type, one given as no
// text; and an open beside a link, as it takes the link's place. Nothing is
// stored, and the reason says which.
func TestRC19C6APageThatIsNoneOfTheAddonsIsRefused(t *testing.T) {
	e := noticeOpenEnv(t)
	for name, c := range map[string]struct {
		body   map[string]any
		reason string
	}{
		"a key of none": {notice("user-viewer", "open", opens("nothing", map[string]any{"kind": "movie", "id": "1"})),
			`"nothing" is no page of the addon requests`},
		"no key": {notice("user-viewer", "open", map[string]any{"with": map[string]any{"kind": "movie", "id": "1"}}),
			`"" is no page of the addon requests`},
		"a page of its own, not one for one thing": {notice("user-viewer", "open", opens("mine", nil)),
			`"mine" is no page of the addon requests`},
		"a group in search": {notice("user-viewer", "open", opens("find", map[string]any{"q": "ee"})),
			`"find" is no page of the addon requests`},
		"a section on a title's page": {notice("user-viewer", "open", opens("like", map[string]any{"kind": "movie", "tmdb": "1"})),
			`"like" is no page of the addon requests`},
		"a value left out": {notice("user-viewer", "open", opens("title", map[string]any{"kind": "movie"})),
			`with leaves out "id", a value the page "title" takes`},
		"no values": {notice("user-viewer", "open", opens("title", nil)),
			`with leaves out "kind"`},
		"a value it doesn't know": {notice("user-viewer", "open", opens("title", map[string]any{"kind": "movie", "id": "1", "season": "2"})),
			`with names "season", a value the page "title" doesn't take`},
		"a value its values don't name": {notice("user-viewer", "open", opens("title", map[string]any{"kind": "book", "id": "1"})),
			`with["kind"] is no value the page "title" takes`},
		"a whole number written otherwise": {notice("user-viewer", "open", opens("title", map[string]any{"kind": "movie", "id": "07"})),
			`with["id"] is no value the page "title" takes`},
		"no number": {notice("user-viewer", "open", opens("title", map[string]any{"kind": "movie", "id": "seven"})),
			`with["id"] is no value the page "title" takes`},
		"a number, not a text": {notice("user-viewer", "open", opens("title", map[string]any{"kind": "movie", "id": 4711})),
			`with["id"] is text, as an app sends it`},
		"beside a link": {notice("user-viewer", "link", "/portal/app/requests", "open", opens("title", map[string]any{"kind": "movie", "id": "1"})),
			"opens a page in place of a link, never beside one"},
		"a field open doesn't have": {notice("user-viewer", "open", map[string]any{"key": "title", "values": map[string]any{"kind": "movie", "id": "1"}}),
			"unknown field"},
		"no object": {notice("user-viewer", "open", "title"), "invalid json"},
	} {
		rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices", c.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.reason) {
			t.Errorf("%s: %d %s, want 400 and %q", name, rec.Code, strings.TrimSpace(rec.Body.String()), c.reason)
		}
	}
	if got := e.notices.all(); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
	// An addon that is not installed here is refused as before, open or not.
	ghost := authtest.ServiceAccount("ghost", "zaentrum-addon")
	if rec := e.do(ghost, http.MethodPost, "/api/portal/notices", notice("user-viewer", "open", opens("title", map[string]any{"kind": "movie", "id": "1"}))); rec.Code != http.StatusForbidden {
		t.Errorf("an addon not installed: %d %s", rec.Code, rec.Body)
	}
}

// 19.C6, after the review: each time the notices are served, a page is held
// again to its addon's section as it is then. An upgrade that narrows what
// the page takes serves the notice whose values it no longer takes as one
// that opens none — the page is still listed, and its content would refuse
// those values — while a notice whose values still fit keeps its page; a
// page no section declares any more serves none either. The notices
// themselves are kept as they were posted.
func TestRC19C6APageThatNoLongerFitsIsServedAsNone(t *testing.T) {
	e := noticeOpenEnv(t)
	for _, with := range []map[string]any{{"kind": "series", "id": "7"}, {"kind": "movie", "id": "1"}} {
		if rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices", notice("user-viewer", "open", opens("title", with))); rec.Code != http.StatusCreated {
			t.Fatalf("posted %v: %d %s", with, rec.Code, rec.Body)
		}
	}
	upgrade := func(from, to string) {
		t.Helper()
		section := strings.Replace(appsExample, from, to, 1)
		if section == appsExample {
			t.Fatalf("no %s in the section", from)
		}
		ad := e.store.addons["requests"]
		m := manifestWith(t, "requests", section)
		ad.Manifest, ad.Contributions = m, model.ApproveContributions(ad.Contributions, model.ContributionsOf(m), false)
		e.store.addons["requests"] = ad
	}
	opened := func() []*model.NoticeOpen {
		t.Helper()
		var out []*model.NoticeOpen
		for _, n := range e.listOf(viewerMedia).Notices {
			out = append(out, n.Open)
		}
		return out
	}
	page := func(kind, id string) *model.NoticeOpen {
		return &model.NoticeOpen{Key: "title", With: map[string]string{"kind": kind, "id": id}}
	}
	if got := opened(); !reflect.DeepEqual(got, []*model.NoticeOpen{page("movie", "1"), page("series", "7")}) {
		t.Fatalf("before the upgrade: %+v", got)
	}

	// The page's id is now one of a few words: neither notice's id is one.
	upgrade(`{"name": "id", "in": "path", "type": "int"}],`, `{"name": "id", "in": "path", "values": {"tt1": "1"}}],`)
	if got := opened(); !reflect.DeepEqual(got, []*model.NoticeOpen{nil, nil}) {
		t.Errorf("after the page's id changed: %+v", got)
	}
	var l listed
	e.get(viewerMedia, "/api/portal/contributions/chino?schema=1", &l)
	if !slices.Contains(l.keys(), "requests/title") {
		t.Errorf("the page left the list: %v", l.keys())
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id=1", nil); rec.Code != http.StatusBadRequest || code(t, rec) != "bad_value" {
		t.Errorf("the page with an old notice's values: %d %s", rec.Code, rec.Body)
	}

	// The page takes movies alone: the series' notice opens none, the
	// movie's still opens its page.
	upgrade(`"values": {"movie": "movie", "series": "tv"}`, `"values": {"movie": "movie"}`)
	if got := opened(); !reflect.DeepEqual(got, []*model.NoticeOpen{page("movie", "1"), nil}) {
		t.Errorf("after the page took movies alone: %+v", got)
	}

	// The addon declares no section any more.
	ad := e.store.addons["requests"]
	ad.Manifest = json.RawMessage(`{"capabilityVersion": 2, "service": "requests"}`)
	e.store.addons["requests"] = ad
	if got := opened(); !reflect.DeepEqual(got, []*model.NoticeOpen{nil, nil}) {
		t.Errorf("without a section: %+v", got)
	}
	// Kept as posted.
	for _, n := range e.notices.all() {
		if n.Open == nil || n.Open.Key != "title" {
			t.Errorf("the notice kept %+v", n.Open)
		}
	}
}

// thingsSection is an addon with three pages for one thing whose values are
// free text: "thing" takes a slug that fills a segment of its read's path
// and a word in the query; "named" takes a slug declared in the query whose
// name its read's path holds too, which fills that segment as well (filled);
// "many" takes six words in the query.
const thingsSection = `{"schema": 1, "contributions": [
  {"key": "thing", "slot": "detail",
   "params": [{"name": "slug", "in": "path"}, {"name": "q", "in": "query"}],
   "read": {"path": "/api/things/{slug}"},
   "show": {"template": "detail", "title": "{title}"}},
  {"key": "named", "slot": "detail",
   "params": [{"name": "slug", "in": "query"}],
   "read": {"path": "/api/named/{slug}"},
   "show": {"template": "detail", "title": "{title}"}},
  {"key": "many", "slot": "detail",
   "params": [{"name": "a", "in": "query"}, {"name": "b", "in": "query"}, {"name": "c", "in": "query"},
              {"name": "d", "in": "query"}, {"name": "e", "in": "query"}, {"name": "f", "in": "query"}],
   "read": {"path": "/api/many"},
   "show": {"template": "detail", "title": "{title}"}}
]}`

var addonThings = authtest.ServiceAccount("things", "zaentrum-addon")

// thingsEnv is noticeOpenEnv with the addon "things" installed too.
func thingsEnv(t *testing.T) *appsEnv {
	t.Helper()
	e := noticeOpenEnv(t)
	e.install("things", thingsSection, time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), e.addon.srv.URL)
	return e
}

// thing posts a notice from "things" that opens key with with.
func (e *appsEnv) thing(key string, with map[string]any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(addonThings, http.MethodPost, "/api/portal/notices", notice("user-viewer", "open", opens(key, with)))
}

// 19.C6, after the review: a value that fills a segment of the page's path
// fills that one alone, as the content route holds it: one with a slash or a
// backslash, a dot segment, or none at all is refused; any other word fills
// it, escaped, an escape written out as it is among them. The content route
// answers the same values alike.
func TestRC19C6APathValueFillsOneSegment(t *testing.T) {
	e := thingsEnv(t)
	for _, c := range []struct {
		slug string
		want int
	}{
		{"a/b", http.StatusBadRequest}, {"..", http.StatusBadRequest}, {".", http.StatusBadRequest},
		{"..;x", http.StatusBadRequest}, {`a\b`, http.StatusBadRequest}, {"", http.StatusBadRequest},
		{"a%2Fb", http.StatusCreated}, {"%2e%2e", http.StatusCreated}, {"two words", http.StatusCreated}, {"a?b#c", http.StatusCreated},
	} {
		rec := e.thing("thing", map[string]any{"slug": c.slug, "q": "x"})
		if rec.Code != c.want || (c.want == http.StatusBadRequest && !strings.Contains(rec.Body.String(), `with["slug"] is no value the page "thing" takes`)) {
			t.Errorf("slug %q: %d %s, want %d", c.slug, rec.Code, strings.TrimSpace(rec.Body.String()), c.want)
		}
		content := e.get(viewerMedia, "/api/portal/contributions/chino/things/thing?q=x&slug="+url.QueryEscape(c.slug), nil)
		if refused := content.Code == http.StatusBadRequest && code(t, content) == "bad_value"; refused != (c.want == http.StatusBadRequest) {
			t.Errorf("slug %q: the content route answers %d %s", c.slug, content.Code, strings.TrimSpace(content.Body.String()))
		}
	}
	if got := len(e.notices.all()); got != 4 {
		t.Errorf("stored %d notices, want the 4 taken", got)
	}
}

// 19.C6, after the review: a value holding a control character — U+0000,
// which the database can't keep, a line break, a tab, DEL, a C1 control —
// is refused, 400, wherever it goes; and so is a value longer than 200
// characters, the bound of a value an app hands over (19.3.2), and more
// values than a page takes (19.3.5). As a declared text (19.3.5), a value
// with a bidirectional formatting character — the marks U+200E, U+200F and
// U+061C among them — or a line or paragraph separator is refused too, which
// the web would refuse to open (#26). 200 characters of any script are
// taken, and so is a text right to left.
func TestRC19C6AValueIsPlainAndBounded(t *testing.T) {
	e := thingsEnv(t)
	for name, c := range map[string]struct {
		with   map[string]any
		reason string
	}{
		"U+0000":                {map[string]any{"slug": "s", "q": "a\x00b"}, `with["q"] holds a control character`},
		"a line break":          {map[string]any{"slug": "s", "q": "a\nb"}, `with["q"] holds a control character`},
		"a tab":                 {map[string]any{"slug": "s", "q": "a\tb"}, `with["q"] holds a control character`},
		"DEL":                   {map[string]any{"slug": "s", "q": "a\x7fb"}, `with["q"] holds a control character`},
		"a C1 control":          {map[string]any{"slug": "s", "q": "a\u0085b"}, `with["q"] holds a control character`},
		"in the path":           {map[string]any{"slug": "a\x00b", "q": "x"}, `with["slug"] holds a control character`},
		"turned around":         {map[string]any{"slug": "s", "q": "a\u202eb"}, `with["q"] holds a bidirectional formatting character`},
		"a left-to-right mark":  {map[string]any{"slug": "s", "q": "a\u200eb"}, `with["q"] holds a bidirectional formatting character`},
		"a right-to-left mark":  {map[string]any{"slug": "s", "q": "a\u200fb"}, `with["q"] holds a bidirectional formatting character`},
		"an Arabic letter mark": {map[string]any{"slug": "s", "q": "a\u061cb"}, `with["q"] holds a bidirectional formatting character`},
		"an isolate":            {map[string]any{"slug": "s", "q": "a\u2066b\u2069"}, `with["q"] holds a bidirectional formatting character`},
		"a line separator":      {map[string]any{"slug": "s", "q": "a\u2028b"}, `with["q"] holds a line or paragraph separator`},
		"a paragraph separator": {map[string]any{"slug": "s", "q": "a\u2029b"}, `with["q"] holds a line or paragraph separator`},
		"201 characters":        {map[string]any{"slug": "s", "q": strings.Repeat("x", 201)}, `with["q"] is at most 200 characters; this one has 201`},
		"201 of another one":    {map[string]any{"slug": "s", "q": strings.Repeat("é", 201)}, `with["q"] is at most 200 characters; this one has 201`},
		"nine values": {map[string]any{"slug": "s", "q": "x", "a": "1", "b": "1", "c": "1", "d": "1", "e": "1", "f": "1", "g": "1"},
			"with has 9 values, and a page takes 8 at the most"},
	} {
		rec := e.thing("thing", c.with)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.reason) {
			t.Errorf("%s: %d %s, want 400 and %q", name, rec.Code, strings.TrimSpace(rec.Body.String()), c.reason)
		}
	}
	if got := e.notices.all(); len(got) != 0 {
		t.Errorf("stored %+v", got)
	}
	for _, q := range []string{strings.Repeat("x", 200), strings.Repeat("é", 200), "שלום עולם", "مرحبا", "<&>"} {
		if rec := e.thing("thing", map[string]any{"slug": "s", "q": q}); rec.Code != http.StatusCreated {
			t.Errorf("%d characters: %d %s", len([]rune(q)), rec.Code, rec.Body)
		}
	}
}

// 19.C6, after the review, a defect of 19.C4 fixed with it: a value declared
// in the query whose name the read's path also holds fills that segment too
// (filled), and is held to it wherever a page's value is checked — in a
// notice's page, and in a card's or a row's open, which opens its else, or
// nothing, rather than a page that would refuse it. Before, pathValue went by
// in alone, and both took "a/b", which the content route refuses.
func TestRC19C6AQueryValueThePathNamesFillsOneSegment(t *testing.T) {
	e := thingsEnv(t)
	if rec := e.thing("named", map[string]any{"slug": "a/b"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `with["slug"] is no value the page "named" takes`) {
		t.Errorf("a/b in a notice: %d %s", rec.Code, rec.Body)
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/things/named?slug="+url.QueryEscape("a/b"), nil); rec.Code != http.StatusBadRequest || code(t, rec) != "bad_value" {
		t.Errorf("a/b at the content route: %d %s", rec.Code, rec.Body)
	}
	if rec := e.thing("named", map[string]any{"slug": "s"}); rec.Code != http.StatusCreated {
		t.Errorf("s in a notice: %d %s", rec.Code, rec.Body)
	}
	e.addon.json("/api/named/s", map[string]any{"title": "Sintel"})
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/things/named?slug=s", nil); rec.Code != http.StatusOK {
		t.Errorf("s at the content route: %d %s", rec.Code, rec.Body)
	}

	section, ok := storedApps(e.store.addons["things"].Manifest)
	if !ok {
		t.Fatal("no section")
	}
	s := &shower{details: map[string]*Contribution{}}
	for i := range section.Contributions {
		s.details[section.Contributions[i].Key] = &section.Contributions[i]
	}
	open := &ContributionOpen{Key: "named", With: map[string]string{"slug": "{slug}"}, Else: &ContributionOpen{Item: "{item}"}}
	if got := s.open(open, map[string]any{"slug": "a/b", "item": "item-1"}); !reflect.DeepEqual(got, map[string]any{"item": "item-1"}) {
		t.Errorf("a card's open with a/b: %v", got)
	}
	if got := s.open(open, map[string]any{"slug": "s", "item": "item-1"}); !reflect.DeepEqual(got, map[string]any{"key": "named", "with": map[string]any{"slug": "s"}}) {
		t.Errorf("a card's open with s: %v", got)
	}
	if !pathValue(ContributionValue{Name: "slug", In: "query"}, "/api/named/{slug}") || pathValue(ContributionValue{Name: "q", In: "query"}, "/api/named/{slug}?q={q}") {
		t.Error("pathValue goes by in, not by what the path names")
	}
}

// countedAddons is the registry, counting how often the addons are read.
type countedAddons struct {
	addonStore
	lists, gets atomic.Int64
}

func (c *countedAddons) ListAddons(ctx context.Context) ([]model.Addon, error) {
	c.lists.Add(1)
	return c.addonStore.ListAddons(ctx)
}

func (c *countedAddons) GetAddon(ctx context.Context, key string) (*model.Addon, error) {
	c.gets.Add(1)
	return c.addonStore.GetAddon(ctx, key)
}

// 19.C6, the second look: a list's pages are held to their addons' sections
// at the cost of one read of the addons, never one per notice, and of one
// decoding of each addon's section and of each of its values maps, however
// many notices name its pages — here a hundred, of two addons, one of whose
// page takes a kind among a thousand. Holding one more notice to its page
// decodes neither again.
func TestRC19C6AListDecodesEachSectionOnce(t *testing.T) {
	var kinds []string
	for i := 0; i < 1000; i++ {
		kinds = append(kinds, fmt.Sprintf(`"k%04d": "v%04d"`, i, i))
	}
	from := `"values": {"movie": "movie", "series": "tv"}`
	large := strings.Replace(appsExample, from, `"values": {"movie": "movie", "series": "tv", `+strings.Join(kinds, ", ")+`}`, 1)
	if large == appsExample {
		t.Fatalf("no %s in the section", from)
	}
	e := thingsEnv(t)
	ad := e.store.addons["requests"]
	ad.Manifest = manifestWith(t, "requests", large)
	e.store.addons["requests"] = ad
	counted := &countedAddons{addonStore: e.api.addons}
	e.api.addons = counted

	for i := 0; i < 90; i++ {
		kind := []string{"movie", "series", fmt.Sprintf("k%04d", i)}[i%3]
		with := map[string]any{"kind": kind, "id": strconv.Itoa(i + 1)}
		if rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices", notice("user-viewer", "open", opens("title", with))); rec.Code != http.StatusCreated {
			t.Fatalf("posted %v: %d %s", with, rec.Code, rec.Body)
		}
	}
	for i := 0; i < 10; i++ {
		if rec := e.thing("thing", map[string]any{"slug": fmt.Sprintf("s%d", i), "q": "x"}); rec.Code != http.StatusCreated {
			t.Fatalf("posted a thing: %d %s", rec.Code, rec.Body)
		}
	}

	lists, gets := counted.lists.Load(), counted.gets.Load()
	l := e.listOf(viewerMedia)
	if got := counted.lists.Load() - lists; got != 1 {
		t.Errorf("the list read the addons %d times, want once", got)
	}
	if got := counted.gets.Load() - gets; got != 0 {
		t.Errorf("the list read an addon %d times one by one, want none", got)
	}
	if len(l.Notices) != 100 {
		t.Fatalf("served %d notices, want 100", len(l.Notices))
	}
	for _, n := range l.Notices {
		if n.Open == nil {
			t.Errorf("notice %s served without its page", n.ID)
		}
	}

	list, _, err := e.notices.Notices(context.Background(), "user-viewer", store.NoticesKept)
	if err != nil {
		t.Fatal(err)
	}
	pages := e.api.pagesNow(context.Background(), list)
	var one model.Notice
	for _, n := range list {
		if pages.open(n) == nil {
			t.Errorf("notice %s opens none", n.ID)
		}
		if n.Addon == "requests" {
			one = n
		}
	}
	if pages.sections != 2 || pages.maps != 1 {
		t.Errorf("decoded %d sections and %d values maps for a hundred notices of two addons, want 2 and 1", pages.sections, pages.maps)
	}
	// One more notice allocates its own few values: never the section, nor
	// the thousand kinds, again.
	if allocs := testing.AllocsPerRun(20, func() { pages.open(one) }); allocs > 100 {
		t.Errorf("holding one notice to its page allocates %.0f times, want a few", allocs)
	}
}

// 19.C6, the second look: a page's values are at most 1,000 characters
// together, counted as each value is, on the way in and on the way out — so
// a person's hundred notices stay well within what chino-api reads, however
// their values are escaped. A row written past the route with more is served
// as one that opens none.
func TestRC19C6APagesValuesAreBoundedTogether(t *testing.T) {
	e := thingsEnv(t)
	six := func(last string, each string) map[string]any {
		return map[string]any{"a": each, "b": each, "c": each, "d": each, "e": each, "f": last}
	}
	x, é := strings.Repeat("x", 200), strings.Repeat("é", 200)
	for _, c := range []struct {
		name string
		with map[string]any
		want int
	}{
		{"1000", six("", x), http.StatusCreated},
		{"1000 of another script", six("", é), http.StatusCreated},
		{"1001", six("x", x), http.StatusBadRequest},
		{"1200", six(x, x), http.StatusBadRequest},
	} {
		rec := e.thing("many", c.with)
		if rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, strings.TrimSpace(rec.Body.String()), c.want)
		}
		if c.want == http.StatusBadRequest && !strings.Contains(rec.Body.String(), "notice open: with's values are at most 1000 characters together; these have ") {
			t.Errorf("%s: %s", c.name, rec.Body)
		}
	}
	if got := len(e.notices.all()); got != 2 {
		t.Fatalf("stored %d notices, want the 2 taken", got)
	}

	// Past the route: the same two, and one with a character more.
	e.notices.mu.Lock()
	e.notices.seq++
	e.notices.rows = append(e.notices.rows, fakeNotice{sub: "user-viewer", Notice: model.Notice{
		ID: "00000099-0000-4000-8000-000000000099", Addon: "things", Title: "t", Body: "b", CreatedAt: noticeEpoch.Add(time.Hour),
		Open: &model.NoticeOpen{Key: "many", With: map[string]string{"a": x, "b": x, "c": x, "d": x, "e": x, "f": "x"}}}})
	e.notices.mu.Unlock()
	served := map[string]bool{}
	for _, n := range e.listOf(viewerMedia).Notices {
		served[n.ID] = n.Open != nil
	}
	if len(served) != 3 || !served["00000001-0000-4000-8000-000000000001"] || !served["00000002-0000-4000-8000-000000000002"] || served["00000099-0000-4000-8000-000000000099"] {
		t.Errorf("served with a page: %v, want the two taken and not the one past the route", served)
	}
}

// failingAddons is the registry while the addons can't be read.
type failingAddons struct{ addonStore }

func (failingAddons) ListAddons(context.Context) ([]model.Addon, error) {
	return nil, errors.New("the registry is away")
}

// 19.C6, the second look: where the addons can't be read as the notices are
// served, the notices are served all the same, 200, each opening none — a
// page is only a way for the app to open — and the log says so once, with
// the reason and nothing the notices say: no title, no text, no value.
func TestRC19C6AListIsServedWhileTheAddonsCantBeRead(t *testing.T) {
	e := thingsEnv(t)
	if rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices", notice("user-viewer", "title", "first-title", "body", "first-text",
		"open", opens("title", map[string]any{"kind": "movie", "id": "4711"}))); rec.Code != http.StatusCreated {
		t.Fatalf("posted: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(addonThings, http.MethodPost, "/api/portal/notices", notice("user-viewer", "title", "second-title", "body", "second-text",
		"open", opens("thing", map[string]any{"slug": "a-word-of-the-addons", "q": "another-word"}))); rec.Code != http.StatusCreated {
		t.Fatalf("posted a thing: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices", notice("user-viewer", "title", "third-title", "body", "third-text")); rec.Code != http.StatusCreated {
		t.Fatalf("posted without a page: %d %s", rec.Code, rec.Body)
	}
	e.api.addons = failingAddons{e.api.addons}

	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(was) })
	rec := e.do(viewerMedia, http.MethodGet, "/api/portal/me/notices", nil)
	log.SetOutput(was)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /me/notices = %d %s", rec.Code, rec.Body)
	}
	l := decodeAs[noticeList](t, rec)
	if len(l.Notices) != 3 || l.Unread != 3 {
		t.Errorf("served %d notices, %d unread, want 3 and 3", len(l.Notices), l.Unread)
	}
	for _, n := range l.Notices {
		if n.Open != nil {
			t.Errorf("notice %s served with its page %+v while the addons can't be read", n.ID, n.Open)
		}
	}
	lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "notices: the addons can't be read") || !strings.Contains(lines[0], "the registry is away") {
		t.Errorf("logged %q, want one line with the reason", logged.String())
	}
	for _, said := range []string{"4711", "a-word-of-the-addons", "another-word", "movie",
		"first-title", "first-text", "second-title", "second-text", "third-title", "third-text"} {
		if strings.Contains(logged.String(), said) {
			t.Errorf("the log holds %q, which a notice says: %s", said, logged.String())
		}
	}
}

// 19.C6, the second look: a notice whose addon is gone as the notices are
// served — removed between reading the notices and reading the addons; the
// registry takes an addon's notices with it — opens none, and the list is
// served, 200, another addon's page with it.
func TestRC19C6AGoneAddonsNoticeOpensNone(t *testing.T) {
	e := thingsEnv(t)
	if rec := e.do(addonRequests, http.MethodPost, "/api/portal/notices", notice("user-viewer", "open", opens("title", map[string]any{"kind": "movie", "id": "4711"}))); rec.Code != http.StatusCreated {
		t.Fatalf("posted: %d %s", rec.Code, rec.Body)
	}
	if rec := e.thing("thing", map[string]any{"slug": "s", "q": "x"}); rec.Code != http.StatusCreated {
		t.Fatalf("posted a thing: %d %s", rec.Code, rec.Body)
	}
	delete(e.store.addons, "requests")
	opened := map[string]*model.NoticeOpen{}
	for _, n := range e.listOf(viewerMedia).Notices {
		opened[n.Addon] = n.Open
	}
	want := map[string]*model.NoticeOpen{"requests": nil, "things": {Key: "thing", With: map[string]string{"slug": "s", "q": "x"}}}
	if !reflect.DeepEqual(opened, want) {
		t.Errorf("served %+v, want %+v", opened, want)
	}
}
