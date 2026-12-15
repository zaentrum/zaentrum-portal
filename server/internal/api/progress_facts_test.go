package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"
)

// A progress's failed count and last report, and a list row's "how many
// more" (19.3.5, 19.6): paths into the addon's answer, declared beside the
// ones a progress and a row have, passed on only where the answer holds them.

// factsProgress is a progress that names a share and the two new values.
func factsProgress() map[string]any {
	return map[string]any{"share": "p.share", "failed": "p.failed", "lastReport": "p.report"}
}

// withFacts is the section of an addon that takes requests, with the two
// values in the progress of its list's row and of its page for one thing, and
// the row's "how many more".
func withFacts(t *testing.T) map[string]any {
	t.Helper()
	s := requests(t)
	set(s, factsProgress(), "contributions", 4, "show", "row", "progress")
	set(s, "others", "contributions", 4, "show", "row", "more")
	set(s, factsProgress(), "contributions", 5, "show", "progress")
	return s
}

// The declaration takes each of the three, and keeps them as written.
func TestFactsTheDeclarationTakesEachOfThem(t *testing.T) {
	in := accepts(t, withFacts(t))
	var m map[string]any
	if err := json.Unmarshal(in.Addon.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	section := at(m, "extends", "chino")
	for _, where := range [][]any{{"contributions", 4, "show", "row", "progress"}, {"contributions", 5, "show", "progress"}} {
		if kept, _ := at(section, where...).(map[string]any); !reflect.DeepEqual(kept, factsProgress()) {
			t.Errorf("%s is kept as %v, want %v", pathName(where), kept, factsProgress())
		}
	}
	if more := at(section, "contributions", 4, "show", "row", "more"); more != "others" {
		t.Errorf("the row's more is kept as %v", more)
	}
	// Each of the two alone names no value: refused; beside a share, taken.
	for _, p := range []map[string]any{{"failed": "f"}, {"lastReport": "r"}, {"failed": "f", "lastReport": "r"}} {
		s := requests(t)
		set(s, p, "contributions", 4, "show", "row", "progress")
		refuses(t, s, `that names neither a share nor any other value: share, done, total, episodes, speed or left`)
		p["share"] = "s"
		set(s, p, "contributions", 4, "show", "row", "progress")
		accepts(t, s)
	}
}

// A path that is none, or a value of the wrong kind, is refused as the other
// paths are.
func TestFactsAPathThatIsNoneIsRefused(t *testing.T) {
	cases := []struct {
		name  string
		path  []any
		value any
		why   string
	}{
		{"a failed count in braces", []any{"progress", "failed"}, "{p.failed}", `has "{p.failed}" in show.row.progress.failed, which is no path into the answer`},
		{"a failed count with a space", []any{"progress", "failed"}, "p failed", `has "p failed" in show.row.progress.failed, which is no path into the answer`},
		{"a failed count that is a number", []any{"progress", "failed"}, 3, `is number, which is not what schema 1 declares there`},
		{"a last report with an empty name", []any{"progress", "lastReport"}, "p..report", `has "p..report" in show.row.progress.lastReport, which is no path into the answer`},
		{"a last report with a format", []any{"progress", "lastReport"}, "p.report|time", `has "p.report|time" in show.row.progress.lastReport, which is no path into the answer`},
		{"a last report that names an address", []any{"progress", "lastReport"}, "www.example.org", `names an address in show.row.progress.lastReport`},
		{"a last report with a line break", []any{"progress", "lastReport"}, "p.\nreport", `holds a control character in show.row.progress.lastReport`},
		{"a more in braces", []any{"more"}, "{others}", `has "{others}" in show.row.more, which is no path into the answer`},
		{"a more that starts with a dot", []any{"more"}, ".others", `has ".others" in show.row.more, which is no path into the answer`},
		{"a more that is a number", []any{"more"}, 2, `is number, which is not what schema 1 declares there`},
		{"a more with a direction mark", []any{"more"}, "oth‏ers", `holds a bidirectional formatting character in show.row.more`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := withFacts(t)
			set(s, c.value, append([]any{"contributions", 4, "show", "row"}, c.path...)...)
			refuses(t, s, c.why)
		})
	}
	t.Run("a progress of neither value in the page's progress", func(t *testing.T) {
		s := withFacts(t)
		set(s, map[string]any{"text": "waiting"}, "contributions", 5, "show", "progress")
		refuses(t, s, `that names neither a share nor any other value`)
	})
}

// factsEnv is portal-api with the addon that takes requests installed with the
// three paths on its list's row and its page for one thing.
func factsEnv(t *testing.T, declared bool) *appsEnv {
	t.Helper()
	e := newAppsEnv(t)
	s := map[string]any{}
	if err := json.Unmarshal([]byte(appsExample), &s); err != nil {
		t.Fatal(err)
	}
	progress := map[string]any{"share": "p.share", "text": "{p.why}"}
	if declared {
		progress = factsProgress()
		progress["text"] = "{p.why}"
		set(s, "others", "contributions", 3, "show", "row", "more")
	}
	set(s, progress, "contributions", 3, "show", "row", "progress")
	set(s, progress, "contributions", 5, "show", "progress")
	e.install("requests", encoded(s), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), e.addon.srv.URL)
	return e
}

func rowsOfTitles(t *testing.T, e *appsEnv) map[string]map[string]any {
	t.Helper()
	var got struct {
		Items []map[string]any `json:"items"`
	}
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/mine", &got); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	out := map[string]map[string]any{}
	for _, row := range got.Items {
		out[row["title"].(string)] = row
	}
	return out
}

// The API passes each of the three on where the answer holds it: a count
// as a whole number, 0 as 0, a time as RFC 3339 in UTC; a value that is
// missing, null, of the wrong kind, a fraction, below 0, past its limit, or a
// time in another form is left out.
func TestFactsAnAppIsGivenThem(t *testing.T) {
	e := factsEnv(t, true)
	rawAnswer(e, "/api/requests", `{"requests": [
	  {"title": "all three", "others": 3, "p": {"share": 10, "failed": 2, "report": "2026-12-01T10:00:00Z"}},
	  {"title": "zeros", "others": 0, "p": {"share": 10, "failed": 0, "report": "2026-12-01T10:00:00+00:00"}},
	  {"title": "another offset", "p": {"share": 10, "report": "2026-12-01T12:30:00+02:00"}},
	  {"title": "none of them", "p": {"share": 10}},
	  {"title": "nulls", "others": null, "p": {"share": 10, "failed": null, "report": null}},
	  {"title": "texts", "others": "3", "p": {"share": 10, "failed": "2", "report": 1764583200}},
	  {"title": "fractions", "others": 1.5, "p": {"share": 10, "failed": 0.5}},
	  {"title": "below 0", "others": -1, "p": {"share": 10, "failed": -1}},
	  {"title": "whole written otherwise", "others": 4.0, "p": {"share": 10, "failed": 2E0}},
	  {"title": "at the limit", "others": 9999, "p": {"share": 10, "failed": 9999}},
	  {"title": "past the limit", "others": 10000, "p": {"share": 10, "failed": 10000}},
	  {"title": "booleans and objects", "others": true, "p": {"share": 10, "failed": {"n": 1}, "report": ["2026-12-01T10:00:00Z"]}},
	  {"title": "times that are none", "p": {"share": 10, "report": "yesterday"}},
	  {"title": "a date alone", "p": {"share": 10, "report": "2026-12-01"}},
	  {"title": "a time without a zone", "p": {"share": 10, "report": "2026-12-01T10:00:00"}},
	  {"title": "only the two", "p": {"failed": 1, "report": "2026-12-01T10:00:00Z"}},
	  {"title": "the two beside words", "p": {"failed": 1, "report": "2026-12-01T10:00:00Z", "why": "stalled"}},
	  {"title": "the last year", "p": {"share": 10, "report": "9999-12-31T23:59:59-23:59"}},
	  {"title": "before the first year", "p": {"share": 10, "report": "0001-01-01T00:00:00+23:59"}},	  {"title": "only the more", "others": 7}
	]}`)
	rows := rowsOfTitles(t, e)
	want := map[string]struct {
		more     any
		progress map[string]any
	}{
		"all three":               {3.0, map[string]any{"state": "active", "share": 10.0, "failed": 2.0, "lastReport": "2026-12-01T10:00:00Z"}},
		"zeros":                   {0.0, map[string]any{"state": "active", "share": 10.0, "failed": 0.0, "lastReport": "2026-12-01T10:00:00Z"}},
		"another offset":          {nil, map[string]any{"state": "active", "share": 10.0, "lastReport": "2026-12-01T10:30:00Z"}},
		"none of them":            {nil, map[string]any{"state": "active", "share": 10.0}},
		"nulls":                   {nil, map[string]any{"state": "active", "share": 10.0}},
		"texts":                   {nil, map[string]any{"state": "active", "share": 10.0}},
		"fractions":               {nil, map[string]any{"state": "active", "share": 10.0}},
		"below 0":                 {nil, map[string]any{"state": "active", "share": 10.0}},
		"whole written otherwise": {4.0, map[string]any{"state": "active", "share": 10.0, "failed": 2.0}},
		"at the limit":            {9999.0, map[string]any{"state": "active", "share": 10.0, "failed": 9999.0}},
		"past the limit":          {nil, map[string]any{"state": "active", "share": 10.0}},
		"booleans and objects":    {nil, map[string]any{"state": "active", "share": 10.0}},
		"times that are none":     {nil, map[string]any{"state": "active", "share": 10.0}},
		"a date alone":            {nil, map[string]any{"state": "active", "share": 10.0}},
		"a time without a zone":   {nil, map[string]any{"state": "active", "share": 10.0}},
		"only the two":            {nil, nil},
		"the two beside words":    {nil, map[string]any{"state": "active", "failed": 1.0, "lastReport": "2026-12-01T10:00:00Z", "text": "stalled"}},
		"the last year":           {nil, map[string]any{"state": "active", "share": 10.0}},
		"before the first year":   {nil, map[string]any{"state": "active", "share": 10.0}},
		"only the more":           {7.0, nil},
	}
	if len(rows) != len(want) {
		t.Fatalf("%d rows, want %d: %v", len(rows), len(want), rows)
	}
	for title, w := range want {
		row, ok := rows[title]
		if !ok {
			t.Errorf("no row %q", title)
			continue
		}
		if got, has := row["more"]; has != (w.more != nil) || (has && got != w.more) {
			t.Errorf("%s: more is %v (%v), want %v", title, got, has, w.more)
		}
		p, has := row["progress"]
		switch {
		case w.progress == nil && has:
			t.Errorf("%s: no progress wanted, got %v", title, p)
		case w.progress != nil && !reflect.DeepEqual(p, any(w.progress)):
			t.Errorf("%s: the progress is %v, want %v", title, p, w.progress)
		}
	}

	// A page for one thing is given the two as a row is.
	rawAnswer(e, "/api/titles/movie/3", `{"title": "A page", "p": {"share": 10, "failed": 0, "report": "2026-12-01T10:00:00Z"}}`)
	var page map[string]any
	if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id=3", &page); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	wantPage := map[string]any{"state": "active", "share": 10.0, "failed": 0.0, "lastReport": "2026-12-01T10:00:00Z"}
	if !reflect.DeepEqual(page["progress"], any(wantPage)) {
		t.Errorf("the page's progress is %v, want %v", page["progress"], wantPage)
	}
}

// An addon that declares none of the three is given what it was: an answer
// that holds the values under the names they would have changes nothing.
func TestFactsAnAddonThatDeclaresNoneIsUnchanged(t *testing.T) {
	e := factsEnv(t, false)
	rawAnswer(e, "/api/requests", `{"requests": [
	  {"title": "Row", "others": 3, "p": {"share": 10, "failed": 2, "report": "2026-12-01T10:00:00Z", "why": "waiting"}},
	  {"title": "Only the three", "others": 3, "p": {"failed": 2, "report": "2026-12-01T10:00:00Z"}}
	]}`)
	rows := rowsOfTitles(t, e)
	if want := map[string]any{"state": "active", "share": 10.0, "text": "waiting"}; !reflect.DeepEqual(rows["Row"]["progress"], any(want)) {
		t.Errorf("the progress is %v, want %v", rows["Row"]["progress"], want)
	}
	for title, row := range rows {
		if _, has := row["more"]; has {
			t.Errorf("%s has a more: %v", title, row)
		}
	}
	if _, has := rows["Only the three"]["progress"]; has {
		t.Errorf("an answer of the three alone has a progress where none is declared: %v", rows["Only the three"])
	}
}

// An addon that declares the three and answers none for a title is given the
// title as it was: no more, and a progress of what else it says.
func TestFactsATitleThatAnswersNoneHasNone(t *testing.T) {
	e := factsEnv(t, true)
	rawAnswer(e, "/api/requests", `{"requests": [
	  {"title": "Row", "p": {"share": 10, "why": "waiting"}},
	  {"title": "Bare"}
	]}`)
	rows := rowsOfTitles(t, e)
	if want := map[string]any{"state": "active", "share": 10.0, "text": "waiting"}; !reflect.DeepEqual(rows["Row"]["progress"], any(want)) {
		t.Errorf("the progress is %v, want %v", rows["Row"]["progress"], want)
	}
	for _, row := range rows {
		if _, has := row["more"]; has {
			t.Errorf("a more where none is answered: %v", row)
		}
	}
	if _, has := rows["Bare"]["progress"]; has {
		t.Errorf("a progress where nothing is on its way: %v", rows["Bare"])
	}
}
