package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
)

// goodProgress is a progress that names every value a progress has (19.6):
// the share, the size, the episodes, the speed, the time left, the addon's
// own words, its state and where it shows.
func goodProgress() map[string]any {
	return map[string]any{
		"share": "p.share", "done": "p.done", "total": "p.total",
		"episodes": map[string]any{"done": "p.there", "of": "p.of"},
		"speed":    "p.speed", "left": "p.left", "text": "{p.why}",
		"state": map[string]any{"text": "{step}", "states": map[string]any{"moving": "active", "stalled": "waiting", "broke": "failed"}},
		"when":  map[string]any{"path": "p", "set": true},
	}
}

// withProgress is the section of an addon that takes requests with a
// progress on its list's row (contributions[4], "mine") and on its page for
// one thing (contributions[5], "title").
func withProgress(t *testing.T) map[string]any {
	t.Helper()
	s := requests(t)
	set(s, goodProgress(), "contributions", 4, "show", "row", "progress")
	set(s, goodProgress(), "contributions", 5, "show", "progress")
	return s
}

// 19.C21, 19.3.5: a progress on a list's row and on a page for one thing is
// taken, and the install keeps it with the section, each of its values; one
// that names a single value, and a progress that is null, are taken too.
func TestRC19C21AProgressOnAListsRowAndAPageForOneThingIsTaken(t *testing.T) {
	in := accepts(t, withProgress(t))
	var m map[string]any
	if err := json.Unmarshal(in.Addon.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	section := at(m, "extends", "chino")
	for _, where := range [][]any{{"contributions", 4, "show", "row", "progress"}, {"contributions", 5, "show", "progress"}} {
		kept, _ := at(section, where...).(map[string]any)
		if !reflect.DeepEqual(kept, goodProgress()) {
			t.Errorf("%s is kept as %v, want %v", pathName(where), kept, goodProgress())
		}
	}

	for _, p := range []any{map[string]any{"share": "pct"}, map[string]any{"left": "eta.seconds"},
		map[string]any{"episodes": map[string]any{"done": "there", "of": "of"}}, nil} {
		s := requests(t)
		set(s, p, "contributions", 4, "show", "row", "progress")
		if p == nil {
			at(s, "contributions", 4, "show", "row").(map[string]any)["progress"] = nil
		}
		accepts(t, s)
	}
}

// 19.C21, 19.3.5: a progress anywhere but on a list's row or a page for one
// thing is refused, however its name is written — in another case, or with
// a letter a decoder folds to one of its own — and wherever the addon hides
// it: on a card, a row of cards, a section, a fact, an action, an open, a
// status, a list as a whole, a contribution, the section, a template's field
// that template doesn't have, or inside a progress. A key named progress among
// the addon's data — values, states, tones, what an open hands on, what a
// when compares with — is a value's name, and is taken.
func TestRC19C21AProgressAnywhereElseIsRefused(t *testing.T) {
	p := goodProgress
	cases := []struct {
		name string
		path []any
		key  string
		why  string
	}{
		{"on a card in search", []any{"contributions", 0, "show", "card"}, "progress",
			`the contribution "find" has a progress in contributions[0].show.card.progress`},
		{"on a group in search", []any{"contributions", 0, "show"}, "progress",
			`the contribution "find" has a progress in contributions[0].show.progress`},
		{"among a section's facts", []any{"contributions", 1, "show", "facts", 0}, "progress",
			`the contribution "asked" has a progress in contributions[1].show.facts[0].progress`},
		{"on a section of facts", []any{"contributions", 1, "show"}, "progress",
			`the contribution "asked" has a progress in contributions[1].show.progress`},
		{"on a card of a section", []any{"contributions", 2, "show", "card"}, "progress",
			`the contribution "like" has a progress in contributions[2].show.card.progress`},
		{"on a row of cards", []any{"contributions", 3, "show", "rows", 0}, "progress",
			`the contribution "discover" has a progress in contributions[3].show.rows[0].progress`},
		{"on a card in a row", []any{"contributions", 3, "show", "rows", 1, "card"}, "progress",
			`the contribution "discover" has a progress in contributions[3].show.rows[1].card.progress`},
		{"on a list as a whole", []any{"contributions", 4, "show"}, "progress",
			`the contribution "mine" has a progress in contributions[4].show.progress`},
		{"on a contribution", []any{"contributions", 4}, "progress",
			`the contribution "mine" has a progress in contributions[4].progress`},
		{"on a row's action", []any{"contributions", 4, "show", "row", "actions", 0}, "progress",
			`the contribution "mine" has a progress in contributions[4].show.row.actions[0].progress`},
		{"on a row's open", []any{"contributions", 4, "show", "row", "open"}, "progress",
			`the contribution "mine" has a progress in contributions[4].show.row.open.progress`},
		{"on a row's status", []any{"contributions", 4, "show", "row", "status"}, "progress",
			`the contribution "mine" has a progress in contributions[4].show.row.status.progress`},
		{"inside a progress", []any{"contributions", 4, "show", "row", "progress"}, "progress",
			`the contribution "mine" has a progress in contributions[4].show.row.progress.progress`},
		{"on a card of a page for one thing", []any{"contributions", 5, "show", "sections", 0, "card"}, "progress",
			`the contribution "title" has a progress in contributions[5].show.sections[0].card.progress`},
		{"on a section of a page for one thing", []any{"contributions", 5, "show", "sections", 0}, "progress",
			`the contribution "title" has a progress in contributions[5].show.sections[0].progress`},
		{"on an action of a page for one thing", []any{"contributions", 5, "show", "actions", 0}, "progress",
			`the contribution "title" has a progress in contributions[5].show.actions[0].progress`},
		{"among a page's facts", []any{"contributions", 5, "show", "facts", 0}, "progress",
			`the contribution "title" has a progress in contributions[5].show.facts[0].progress`},
		{"on the section", []any{}, "progress", `the section has a progress in progress`},
		{"in capitals, on a card", []any{"contributions", 0, "show", "card"}, "PROGRESS",
			`the contribution "find" has a progress in contributions[0].show.card.PROGRESS`},
		{"with a capital, on a card", []any{"contributions", 0, "show", "card"}, "Progress",
			`the contribution "find" has a progress in contributions[0].show.card.Progress`},
		{"with a long s, on a card", []any{"contributions", 0, "show", "card"}, "progreſs",
			`the contribution "find" has a progress in contributions[0].show.card.progreſs`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := withProgress(t)
			set(s, p(), append(append([]any{}, c.path...), c.key)...)
			refuses(t, s, c.why)
		})
	}
	t.Run("on a row of a template that has none", func(t *testing.T) {
		s := withProgress(t)
		set(s, map[string]any{"title": "{title}", "progress": p()}, "contributions", 0, "show", "row")
		refuses(t, s, `the contribution "find" has a progress in contributions[0].show.row.progress`)
	})
	t.Run("a value's name among the addon's data", func(t *testing.T) {
		s := withProgress(t)
		set(s, map[string]any{"progress": "on its way"}, "contributions", 3, "show", "rows", 0, "card", "badge", "values")
		set(s, map[string]any{"progress": "blue"}, "contributions", 3, "show", "rows", 0, "card", "badge", "tones")
		set(s, map[string]any{"progress": "information"}, "contributions", 4, "show", "row", "status", "states")
		set(s, []any{map[string]any{"progress": 1}}, "contributions", 0, "show", "when", "is")
		set(s, map[string]any{"kind": "{kind}", "id": "{id}", "progress": "{p}"}, "contributions", 0, "show", "card", "open", "with")
		accepts(t, s)
	})
	t.Run("null, anywhere", func(t *testing.T) {
		s := withProgress(t)
		at(s, "contributions", 0, "show", "card").(map[string]any)["progress"] = nil
		accepts(t, s)
	})
}

// 19.C21, 19.3.5 and 19.6: each value of a progress is a path into the
// answer, its episodes name both, its text holds to the rules of a text and
// to 40 characters, its states are active, waiting and failed, and one that
// names neither a share nor any other value is none. A progress is one: two,
// or a thousand, are refused, as is one named twice. So is the same on a page
// for one thing.
func TestRC19C21AProgressIsHeldToItsRules(t *testing.T) {
	row := []any{"contributions", 4, "show", "row", "progress"}
	const where = "show.row.progress"
	many := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = goodProgress()
		}
		return out
	}
	cases := []struct {
		name  string
		field []any
		value any
		why   string
	}{
		{"a share in braces", []any{"share"}, "{p.share}", `has "{p.share}" in show.row.progress.share, which is no path into the answer`},
		{"a share that is a number written as a text", []any{"share"}, "62", ``},
		{"a share that is a number", []any{"share"}, 62, `is number, which is not what schema 1 declares there`},
		{"a share with a space", []any{"share"}, "p share", `has "p share" in show.row.progress.share, which is no path into the answer`},
		{"a share that starts with a dot", []any{"share"}, ".p", `has ".p" in show.row.progress.share, which is no path into the answer`},
		{"a share with an empty name", []any{"share"}, "p..share", `has "p..share" in show.row.progress.share, which is no path into the answer`},
		{"a share with a format", []any{"done"}, "p.done|bytes", `has "p.done|bytes" in show.row.progress.done, which is no path into the answer`},
		{"a speed with a line break", []any{"speed"}, "p.\nspeed", `holds a control character in show.row.progress.speed`},
		{"a time left with a direction mark", []any{"left"}, "p.left‏", `holds a bidirectional formatting character in show.row.progress.left`},
		{"a total that names an address", []any{"total"}, "www.example.org", `names an address in show.row.progress.total`},
		{"episodes without of", []any{"episodes"}, map[string]any{"done": "p.there"}, `has episodes in show.row.progress.episodes that name no path for done or for of`},
		{"episodes without done", []any{"episodes"}, map[string]any{"of": "p.of"}, `has episodes in show.row.progress.episodes that name no path for done or for of`},
		{"episodes that are empty", []any{"episodes"}, map[string]any{}, `has episodes in show.row.progress.episodes that name no path for done or for of`},
		{"episodes that are a text", []any{"episodes"}, "p.there", `is string, which is not what schema 1 declares there`},
		{"episodes of a path that is none", []any{"episodes"}, map[string]any{"done": "p.there", "of": "{p.of}"}, `has "{p.of}" in show.row.progress.episodes.of, which is no path into the answer`},
		{"a text of 41 characters", []any{"text"}, long(41), `has 41 characters in show.row.progress.text, which takes 40 at the most`},
		{"a text with a direction mark", []any{"text"}, "waiting‮for a source", `holds a bidirectional formatting character in show.row.progress.text`},
		{"a text with an isolate", []any{"text"}, "⁧waiting", `holds a bidirectional formatting character in show.row.progress.text`},
		{"a text with a control character", []any{"text"}, "waiting\u0007", `holds a control character in show.row.progress.text`},
		{"a text with a line separator", []any{"text"}, "waiting for a source", `holds a line or paragraph separator in show.row.progress.text`},
		{"a text that names an address", []any{"text"}, "see https://example.org", `names an address in show.row.progress.text`},
		{"a state of the design system's status", []any{"state", "states"}, map[string]any{"broke": "error"},
			`gives "broke" the state "error" in show.row.progress.state.states, which is none of the design system's: active, waiting, failed`},
		{"a state that draws a colour", []any{"state", "states"}, map[string]any{"moving": "#00f"},
			`gives "moving" the state "#00f" in show.row.progress.state.states`},
		{"a state whose text has a direction mark", []any{"state", "text"}, "{step}‎", `holds a bidirectional formatting character in show.row.progress.state.text`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := withProgress(t)
			set(s, c.value, append(append([]any{}, row...), c.field...)...)
			if c.why == "" {
				// A path may be any name, digits too.
				accepts(t, s)
				return
			}
			refuses(t, s, c.why)
		})
	}
	t.Run("a progress that names no value", func(t *testing.T) {
		s := withProgress(t)
		set(s, map[string]any{"text": "waiting for a source", "state": map[string]any{"text": "{step}"},
			"when": map[string]any{"path": "p", "set": true}}, row...)
		refuses(t, s, `has a progress in `+where+` that names neither a share nor any other value`)
		set(s, map[string]any{}, row...)
		refuses(t, s, `has a progress in `+where+` that names neither a share nor any other value`)
	})
	t.Run("two progresses on a row", func(t *testing.T) {
		s := withProgress(t)
		set(s, many(2), row...)
		refuses(t, s, `is array, which is not what schema 1 declares there`)
		set(s, many(50), row...)
		refuses(t, s, `is array, which is not what schema 1 declares there`)
		set(s, many(1000), row...)
		refusedWhole(t, s, `it is larger than 256 KiB`)
	})
	t.Run("a progress named twice", func(t *testing.T) {
		s := withProgress(t)
		one := encoded(goodProgress())
		twice := strings.Replace(encoded(s), `"progress":`+one, `"progress":`+one+`,"progress":`+one, 1)
		refusedWhole(t, twice, `it names the key "progress" twice`)
		cased := strings.Replace(encoded(s), `"progress":`+one, `"progress":`+one+`,"Progress":`+one, 1)
		refusedWhole(t, cased, `it names the keys "progress" and "Progress", which differ only by case`)
	})
	t.Run("on a page for one thing", func(t *testing.T) {
		s := withProgress(t)
		set(s, long(41), "contributions", 5, "show", "progress", "text")
		refuses(t, s, `has 41 characters in show.progress.text, which takes 40 at the most`)
		s = withProgress(t)
		set(s, "{p.share}", "contributions", 5, "show", "progress", "share")
		refuses(t, s, `has "{p.share}" in show.progress.share, which is no path into the answer`)
		s = withProgress(t)
		set(s, map[string]any{"moving": "success"}, "contributions", 5, "show", "progress", "state", "states")
		refuses(t, s, `gives "moving" the state "success" in show.progress.state.states`)
	})
}

// refusedWhole asserts that an install of an addon that serves section is
// refused, as a check and for real, with the reason, and writes nothing,
// where the descriptor as a whole is refused before its section is read.
func refusedWhole(t *testing.T, section any, why string) {
	t.Helper()
	for _, dryRun := range []bool{true, false} {
		rec, fake := installServed(t, "", withSection(encoded(section)), dryRun)
		if said := rec.Body.String(); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(said, why) || len(fake.installs) != 0 {
			t.Errorf("dry run %v: want 422 and the reason %q, and nothing written; got %d %s, %d installs", dryRun, why, rec.Code, said, len(fake.installs))
		}
	}
}

// progressEnv is portal-api with the addon that takes requests installed
// with a progress on its list's row and on its page for one thing.
func progressEnv(t *testing.T) *appsEnv {
	t.Helper()
	e := newAppsEnv(t)
	s := map[string]any{}
	if err := json.Unmarshal([]byte(appsExample), &s); err != nil {
		t.Fatal(err)
	}
	set(s, goodProgress(), "contributions", 3, "show", "row", "progress")
	set(s, goodProgress(), "contributions", 5, "show", "progress")
	e.install("requests", encoded(s), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), e.addon.srv.URL)
	return e
}

// rawAnswer has the stand-in answer path with body as it is written, so that
// a number is as the addon wrote it.
func rawAnswer(e *appsEnv, path, body string) {
	e.addon.answer(path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
}

// 19.C21, 19.6: an app is given a row's progress as the chapter defines it:
// its state, always — active, waiting or failed, active where the addon's
// value names none — and of its share, its size or its episodes, its speed,
// its time left and its text, those the answer gives, as numbers. A value that
// is no number, is below 0 or is past its limit is left out, and a share left
// out is a share that isn't known; done more than total leaves out the size;
// a show's episodes take the size's place; the text is plain and cut at 40.
// Nothing else of the answer gets through, and a row with nothing on its way
// has no progress.
func TestRC19C21AnAppIsGivenARowsProgressAsNumbers(t *testing.T) {
	e := progressEnv(t)
	why := "a‏b\nc " + strings.Repeat("d", 50)
	whyJSON, _ := json.Marshal(why)
	rawAnswer(e, "/api/requests", `{"requests": [
	  {"title": "Sintel", "step": "moving", "p": {"share": 62, "done": 1400000000, "total": 2200000000, "speed": 12000000, "left": 240, "colour": "#f00"}},
	  {"title": "Big Buck Bunny", "step": "moving", "p": {"share": null, "done": 1400000000, "speed": 12000000}},
	  {"title": "a share as a text", "p": {"share": "62", "speed": 1}},
	  {"title": "a share past 100", "p": {"share": 100.5, "speed": 1}},
	  {"title": "a share below 0", "p": {"share": -1, "speed": 1}},
	  {"title": "a share past any number", "p": {"share": 1e400, "speed": 1}},
	  {"title": "values of no number", "p": {"share": true, "speed": {"x": 1}, "left": [1]}},
	  {"title": "Elephants Dream", "step": "stalled", "p": {"share": 62, "done": 1400000000, "total": 2200000000, "why": "waiting for a source"}},
	  {"title": "Tears of Steel", "step": "broke", "p": {"share": 38, "done": 800000000, "total": 2100000000, "why": "the copy broke off"}},
	  {"title": "Pioneer One", "step": "moving", "p": {"share": 37.5, "there": 3, "of": 8, "done": 1, "total": 2}},
	  {"title": "Spring", "step": "ready"},
	  {"title": "HERO", "p": {}},
	  {"title": "Agent 327", "p": {"colour": "#f00"}},
	  {"title": "done past total", "p": {"done": 3000000000, "total": 2200000000, "speed": 0, "left": 0}},
	  {"title": "past the limits", "p": {"share": 0, "left": 2592001, "there": 10000, "of": 8, "done": 5, "total": 10}},
	  {"title": "at the limits", "p": {"share": 100, "left": 2592000, "there": 9999, "of": 9999}},
	  {"title": "words", "step": "sideways", "p": {"share": 1E1, "why": `+string(whyJSON)+`}},
	  {"title": "below 0", "p": {"share": -0, "done": -1, "total": -5, "speed": -3, "left": -1, "there": -1, "of": 8}},
	  {"title": "episodes of past the limit", "p": {"there": 3, "of": 10000, "done": 5, "total": 10}},
	  {"title": "0 of 0 episodes", "p": {"there": 0, "of": 0, "done": 5, "total": 10}},
	  {"title": "0 of 1 episode", "p": {"there": 0, "of": 1}},
	  {"title": "the largest whole numbers", "p": {"done": 9007199254740991, "total": 9007199254740991, "speed": 9007199254740991}},
	  {"title": "past the largest whole number", "p": {"done": 9007199254740992, "total": 1e308, "speed": 9007199254740992}},
	  {"title": "fractions", "p": {"share": 37.5, "done": 1.5, "total": 2.25, "speed": 0.5}},
	  {"title": "a fraction a float loses", "p": {"done": 9007199254740990.5, "total": 9007199254740991, "speed": 4503599627370495.5}},
	  {"title": "whole numbers written otherwise", "p": {"done": 1.4e9, "total": 22E8, "speed": 100.0, "left": 0e-999999999999999999999}},
	  {"title": "whole numbers written otherwise, 2", "p": {"done": 5.0, "total": 1.5E1, "speed": 0e-999999999999999999999}},
	  {"title": "whole numbers written otherwise, 3", "p": {"done": 0e-999999999999999999999, "total": 5.0, "speed": 1.5E1}},
	  {"title": "whole numbers written otherwise, 4", "p": {"done": 1.5E1, "total": 0e-999999999999999999999, "speed": 5.0}},
	  {"title": "fractions written with an exponent", "p": {"done": 1E-1, "total": 1.5E1, "speed": 1E-1}},
	  {"title": "a total written with an exponent, a fraction", "p": {"done": 5.0, "total": 1E-1}},
	  {"title": "fractions with an exponent too low to read", "p": {"done": 1e-999999999999999999999, "total": 5, "speed": 1e-999999999999999999999}},
	  {"title": "a total with an exponent too low to read", "p": {"done": 5, "total": 1e-999999999999999999999}},
	  {"title": "fractions with the lowest exponent", "p": {"done": 0.5e-9223372036854775808, "total": 5, "speed": 0.5e-9223372036854775808}},
	  {"title": "a total with the lowest exponent", "p": {"done": 5, "total": 0.5e-9223372036854775808}},
	  {"title": "episodes done, a fraction", "p": {"there": 2.5, "of": 8, "done": 5, "total": 10}},
	  {"title": "episodes in all, a fraction", "p": {"there": 3, "of": 8.5, "done": 5, "total": 10}},
	  {"title": "episodes a fraction, and no size", "p": {"share": 30, "there": 2.5, "of": 8.5}},
	  {"title": "episodes written otherwise", "p": {"there": 3.0, "of": 8E0}}
	]}`)
	var got struct {
		Items []map[string]any `json:"items"`
	}
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/mine", &got)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	active := func(more map[string]any) map[string]any {
		out := map[string]any{"state": "active"}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	want := map[string]map[string]any{
		"Sintel":                             active(map[string]any{"share": 62.0, "done": 1.4e9, "total": 2.2e9, "speed": 1.2e7, "left": 240.0}),
		"Big Buck Bunny":                     active(map[string]any{"done": 1.4e9, "speed": 1.2e7}),
		"a share as a text":                  active(map[string]any{"speed": 1.0}),
		"a share past 100":                   active(map[string]any{"speed": 1.0}),
		"a share below 0":                    active(map[string]any{"speed": 1.0}),
		"a share past any number":            active(map[string]any{"speed": 1.0}),
		"values of no number":                active(nil),
		"Elephants Dream":                    {"state": "waiting", "share": 62.0, "done": 1.4e9, "total": 2.2e9, "text": "waiting for a source"},
		"Tears of Steel":                     {"state": "failed", "share": 38.0, "done": 8e8, "total": 2.1e9, "text": "the copy broke off"},
		"Pioneer One":                        active(map[string]any{"share": 37.5, "episodes": map[string]any{"done": 3.0, "of": 8.0}}),
		"Spring":                             nil,
		"HERO":                               nil,
		"Agent 327":                          nil,
		"done past total":                    active(map[string]any{"speed": 0.0, "left": 0.0}),
		"past the limits":                    active(map[string]any{"share": 0.0, "done": 5.0, "total": 10.0}),
		"at the limits":                      active(map[string]any{"share": 100.0, "left": 2592000.0, "episodes": map[string]any{"done": 9999.0, "of": 9999.0}}),
		"words":                              active(map[string]any{"share": 10.0, "text": "a b c " + strings.Repeat("d", 33) + "…"}),
		"below 0":                            active(map[string]any{"share": 0.0}),
		"episodes of past the limit":         active(map[string]any{"done": 5.0, "total": 10.0}),
		"0 of 0 episodes":                    active(map[string]any{"done": 5.0, "total": 10.0}),
		"0 of 1 episode":                     active(map[string]any{"episodes": map[string]any{"done": 0.0, "of": 1.0}}),
		"the largest whole numbers":          active(map[string]any{"done": 9007199254740991.0, "total": 9007199254740991.0, "speed": 9007199254740991.0}),
		"past the largest whole number":      active(nil),
		"fractions":                          active(map[string]any{"share": 37.5}),
		"a fraction a float loses":           active(map[string]any{"total": 9007199254740991.0}),
		"whole numbers written otherwise":    active(map[string]any{"done": 1.4e9, "total": 2.2e9, "speed": 100.0, "left": 0.0}),
		"whole numbers written otherwise, 2": active(map[string]any{"done": 5.0, "total": 15.0, "speed": 0.0}),
		"whole numbers written otherwise, 3": active(map[string]any{"done": 0.0, "total": 5.0, "speed": 15.0}),
		"whole numbers written otherwise, 4": active(map[string]any{"speed": 5.0}),
		"fractions written with an exponent": active(map[string]any{"total": 15.0}),
		"a total written with an exponent, a fraction": active(map[string]any{"done": 5.0}),
		"fractions with an exponent too low to read":   active(map[string]any{"total": 5.0}),
		"a total with an exponent too low to read":     active(map[string]any{"done": 5.0}),
		"fractions with the lowest exponent":           active(map[string]any{"total": 5.0}),
		"a total with the lowest exponent":             active(map[string]any{"done": 5.0}),
		"episodes done, a fraction":                    active(map[string]any{"done": 5.0, "total": 10.0}),
		"episodes in all, a fraction":                  active(map[string]any{"done": 5.0, "total": 10.0}),
		"episodes a fraction, and no size":             active(map[string]any{"share": 30.0}),
		"episodes written otherwise":                   active(map[string]any{"episodes": map[string]any{"done": 3.0, "of": 8.0}}),
	}
	if len(got.Items) != len(want) {
		t.Fatalf("%d rows, want %d: %v", len(got.Items), len(want), got.Items)
	}
	for _, row := range got.Items {
		title, _ := row["title"].(string)
		w, known := want[title]
		if !known {
			t.Errorf("a row %q", title)
			continue
		}
		p, has := row["progress"]
		switch {
		case w == nil && has:
			t.Errorf("%s: nothing is on its way, and the row has the progress %v", title, p)
		case w != nil && !reflect.DeepEqual(p, any(w)):
			t.Errorf("%s: the progress is %v, want %v", title, p, w)
		}
	}
	if strings.Contains(rec.Body.String(), ":-0") {
		t.Errorf("a share of -0 is given as 0: %s", rec.Body)
	}
}

// 19.C21, 19.6: a page for one thing is given its progress as a row is, under
// its status; a page with nothing on its way has none.
func TestRC19C21AnAppIsGivenAPagesProgressAsNumbers(t *testing.T) {
	e := progressEnv(t)
	rawAnswer(e, "/api/titles/movie/3", `{"title": "Sintel", "state": "coming", "step": "stalled",
	  "p": {"share": 62, "done": 1400000000, "total": 2200000000, "speed": 0, "why": "waiting for a source", "url": "https://example.org/x"}}`)
	rawAnswer(e, "/api/titles/movie/4", `{"title": "Tears of Steel", "state": "ready"}`)
	var page map[string]any
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id=3", &page); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	want := map[string]any{"state": "waiting", "share": 62.0, "done": 1.4e9, "total": 2.2e9, "speed": 0.0, "text": "waiting for a source"}
	if !reflect.DeepEqual(page["progress"], any(want)) {
		t.Errorf("the page's progress is %v, want %v", page["progress"], want)
	}
	if st, _ := page["status"].(map[string]any); st["text"] != "coming" {
		t.Errorf("the step is the page's status: %v", page["status"])
	}
	page = nil
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id=4", &page)
	if _, has := page["progress"]; has || page["title"] != "Tears of Steel" {
		t.Errorf("a page with nothing on its way: %v", page)
	}
}

// callsAt reads target as a viewer at each of the times after start, on
// portal-api's clock, and answers how many of those reads reached the addon.
func callsAt(t *testing.T, e *appsEnv, target string, start time.Time, at ...time.Duration) int {
	t.Helper()
	e.addon.seen()
	for _, d := range at {
		now := start.Add(d)
		e.api.calls.now = func() time.Time { return now }
		if rec := e.get(viewerMedia, target, nil); rec.Code != http.StatusOK {
			t.Fatalf("GET %s at %v: %d %s", target, d, rec.Code, rec.Body)
		}
	}
	return len(e.addon.seen())
}

// 19.C21, 19.4.7: an answer that carries a progress in the state active is
// kept for 4 seconds, so a page that reads again every 5 seconds reaches the
// addon each time; one without a progress, or whose progresses all wait or
// failed, is kept 10 seconds, as before — on a list and on a page for one
// thing alike, and for a contribution that declares no progress.
func TestRC19C21AnAnswerWithAnActiveProgressIsKeptFourSeconds(t *testing.T) {
	start := time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)
	every5 := []time.Duration{0, 5 * time.Second, 10 * time.Second}
	list := func(rows string) string { return `{"requests": [` + rows + `]}` }
	const (
		active  = `{"title": "Sintel", "step": "moving", "p": {"share": 62, "speed": 12000000}}`
		waits   = `{"title": "Elephants Dream", "step": "stalled", "p": {"share": 62, "why": "waiting for a source"}}`
		failed  = `{"title": "Tears of Steel", "step": "broke", "p": {"share": 38}}`
		nothing = `{"title": "Spring", "step": "ready"}`
		hidden  = `{"title": "HERO", "step": "moving", "p": {}}`
	)
	for _, c := range []struct {
		name, answer string
		calls        int
	}{
		{"an active progress", list(active), 3},
		{"an active progress among others", list(nothing + "," + waits + "," + active), 3},
		{"no progress", list(nothing), 2},
		{"progresses that wait", list(waits + "," + nothing), 2},
		{"a progress that failed", list(failed), 2},
		{"a step that moves but no progress shown", list(hidden), 2},
	} {
		t.Run("a list: "+c.name, func(t *testing.T) {
			e := progressEnv(t)
			rawAnswer(e, "/api/requests", c.answer)
			if n := callsAt(t, e, "/api/portal/contributions/chino/requests/mine", start, every5...); n != c.calls {
				t.Errorf("read at 0, 5 and 10 seconds, the addon was asked %d times, want %d", n, c.calls)
			}
		})
	}
	for _, c := range []struct {
		name, answer string
		calls        int
	}{
		{"an active progress", `{"title": "Sintel", "step": "moving", "p": {"done": 1400000000, "speed": 12000000}}`, 3},
		{"a progress that waits", `{"title": "Sintel", "step": "stalled", "p": {"share": 62}}`, 2},
		{"no progress", `{"title": "Sintel", "step": "ready"}`, 2},
	} {
		t.Run("a page for one thing: "+c.name, func(t *testing.T) {
			e := progressEnv(t)
			rawAnswer(e, "/api/titles/movie/3", c.answer)
			if n := callsAt(t, e, "/api/portal/contributions/chino/requests/title?kind=movie&id=3", start, every5...); n != c.calls {
				t.Errorf("read at 0, 5 and 10 seconds, the addon was asked %d times, want %d", n, c.calls)
			}
		})
	}
	t.Run("a contribution that declares no progress", func(t *testing.T) {
		e := newAppsEnv(t)
		rawAnswer(e, "/api/requests", list(active))
		if n := callsAt(t, e, "/api/portal/contributions/chino/requests/mine", start, every5...); n != 2 {
			t.Errorf("read at 0, 5 and 10 seconds, the addon was asked %d times, want 2", n)
		}
	})
}

// 19.C21, 19.4.7: however often an app asks for a content whose progress is
// active — every second, or many at once — portal-api asks the addon at most
// once in 4 seconds for one person and one content; another person's reads
// are theirs.
func TestRC19C21AnActiveProgressAsksTheAddonAtMostOnceInFourSeconds(t *testing.T) {
	e := progressEnv(t)
	rawAnswer(e, "/api/requests", `{"requests": [{"title": "Sintel", "step": "moving", "p": {"share": 62}}]}`)
	start := time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)
	const mine = "/api/portal/contributions/chino/requests/mine"
	var at []time.Duration
	for ms := 0; ms < 12000; ms += 500 {
		at = append(at, time.Duration(ms)*time.Millisecond)
	}
	// 24 reads over 12 seconds: at 0, 4 and 8 seconds the addon is asked.
	if n := callsAt(t, e, mine, start, at...); n != 3 {
		t.Errorf("24 reads in 12 seconds asked the addon %d times, want 3", n)
	}
	if n := callsAt(t, e, mine, start, 11999*time.Millisecond); n != 0 {
		t.Errorf("a read 3.999 seconds after the last call asked the addon %d times", n)
	}

	// Many at once: one call.
	later := start.Add(time.Hour)
	e.api.calls.now = func() time.Time { return later }
	e.addon.seen()
	slow := make(chan struct{})
	e.addon.answer("/api/requests", func(w http.ResponseWriter, _ *http.Request) {
		<-slow
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"requests": [{"title": "Sintel", "step": "moving", "p": {"share": 63}}]}`))
	})
	done := make(chan int, 10)
	for i := 0; i < 10; i++ {
		go func() { done <- e.get(viewerMedia, mine, nil).Code }()
	}
	waitFor(t, func() bool { return len(e.addon.peek()) == 1 })
	close(slow)
	for i := 0; i < 10; i++ {
		if code := <-done; code != http.StatusOK {
			t.Errorf("a read at once: %d", code)
		}
	}
	if n := len(e.addon.seen()); n != 1 {
		t.Errorf("10 reads at once asked the addon %d times, want 1", n)
	}

	// Another person is asked for on their own.
	other := authtest.Person("chino-web", "someone-else", "zaentrum-user")
	if rec := e.get(other, mine, nil); rec.Code != http.StatusOK || len(e.addon.seen()) != 1 {
		t.Errorf("another person's read is their own: %d", rec.Code)
	}
}

// peek is what the stand-in addon received so far, left for seen.
func (s *standIn) peek() []addonCallSeen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// waitFor waits until ok holds, for 10 seconds at the most.
func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("it never came")
		}
		time.Sleep(time.Millisecond)
	}
}

// 19.C21, 19.4.7: how long a kept answer holds is read from the whole answer,
// and while that is read the other reads — every person's — go on: a read of
// another content is answered at once, and the read that waited is answered
// as kept.
func TestRC19C21AKeptAnswersLifeIsReadWhileOtherReadsGoOn(t *testing.T) {
	c := newAppsCalls()
	answer := func(body string) func() ([]byte, error) {
		return func() ([]byte, error) { return []byte(body), nil }
	}
	if _, err := c.read("a", nil, answer("kept")); err != nil {
		t.Fatal(err)
	}
	reading, release := make(chan struct{}), make(chan struct{})
	released := sync.OnceFunc(func() { close(release) })
	t.Cleanup(released)
	life := func([]byte) time.Duration {
		close(reading)
		<-release
		return readKept
	}
	first := make(chan string, 1)
	go func() {
		body, _ := c.read("a", life, answer("asked again"))
		first <- string(body)
	}()
	<-reading
	other := make(chan string, 1)
	go func() {
		body, _ := c.read("b", nil, answer("another"))
		other <- string(body)
	}()
	var got string
	waitFor(t, func() bool {
		select {
		case got = <-other:
			return true
		default:
			return false
		}
	})
	released()
	if got != "another" {
		t.Errorf("another read was answered %q", got)
	}
	if body := <-first; body != "kept" {
		t.Errorf("the read whose life was read was answered %q, want the kept answer", body)
	}
}

// 19.C21, 19.4.7: where the answer is kept anew while its life is read, the
// read takes the new one, held to its own life.
func TestRC19C21AnAnswerKeptAnewWhileItsLifeIsReadIsTheOneTaken(t *testing.T) {
	c := newAppsCalls()
	start := time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)
	now := start
	c.now = func() time.Time { return now }
	if _, err := c.read("a", nil, func() ([]byte, error) { return []byte("old"), nil }); err != nil {
		t.Fatal(err)
	}
	now = start.Add(5 * time.Second)
	asked := 0
	life := func(body []byte) time.Duration {
		asked++
		if asked == 1 {
			// Meanwhile the old answer is dropped and a new one kept.
			c.mu.Lock()
			c.keep("a", []byte("new"))
			c.mu.Unlock()
		}
		return readKeptMoving
	}
	var body []byte
	var err error
	read := make(chan struct{})
	go func() {
		body, err = c.read("a", life, func() ([]byte, error) { return []byte("called"), nil })
		close(read)
	}()
	waitFor(t, func() bool {
		select {
		case <-read:
			return true
		default:
			return false
		}
	})
	if err != nil || string(body) != "new" || asked != 2 {
		t.Errorf("got %q %v after %d lives, want the answer kept anew, its life read once more", body, err, asked)
	}
	if c.size != len("new") || len(c.kept) != 1 {
		t.Errorf("%d bytes and %d answers kept, want the new one alone", c.size, len(c.kept))
	}
}
