package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A progress (19.C21, chapter 19, 19.3.5 and 19.6) says how far something on
// its way is: a requested title being fetched, say. It stands on a list's row
// and on a page for one thing, nowhere else. Its share, its size or its
// episodes, its speed and its time left are paths into the answer, which
// portal-api passes on as numbers, leaving out one that is no number, is below
// 0 or is past its limit; the app writes them in the person's language and
// guesses none. The step itself is the row's or the page's status.

// answerPath is a path into an answer: names joined by dots, none of them
// empty, with no space, brace or bar, as a text's {path} names a value.
var answerPath = regexp.MustCompile(`^[^\s.{}|]+(?:\.[^\s.{}|]+)*$`)

// dataKeys are the parts of a section whose keys are the addon's data, not
// the fields of schema 1: the words values are written as, a badge's tones, a
// status's states, what an open or an action hands on, a call's body, and
// what a when compares with. A key there named progress is a value's name.
var dataKeys = map[string]bool{}

func init() {
	for _, k := range []string{"values", "tones", "states", "with", "body", "is", "not"} {
		dataKeys[foldKey(k)] = true
	}
}

// progressPlaced says where a section has a progress anywhere but on a list's
// row or a page for one thing: "" where it has none. It reads the section as
// the addon wrote it, before what a template doesn't have is dropped, and
// names the fields as a decoder that folds case reads them, as s was decoded.
func progressPlaced(raw json.RawMessage, s *AppsSection) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return ""
	}
	progress := foldKey("progress")
	// allowed reports whether the object at path, as folded keys and indices,
	// is a list's row or a page for one thing.
	allowed := func(path []any) bool {
		if len(path) < 3 || path[0] != foldKey("contributions") || path[2] != foldKey("show") {
			return false
		}
		i, ok := path[1].(int)
		if !ok || i >= len(s.Contributions) {
			return false
		}
		switch template := s.Contributions[i].Show.Template; {
		case len(path) == 3:
			return template == "detail"
		case len(path) == 4:
			return template == "list" && path[3] == foldKey("row")
		}
		return false
	}
	var why string
	var walk func(v any, path []any, where string)
	walk = func(v any, path []any, where string) {
		if why != "" {
			return
		}
		switch x := v.(type) {
		case map[string]any:
			for _, k := range sortedKeys(x) {
				fk := foldKey(k)
				switch {
				// A null says nothing.
				case fk == progress && x[k] != nil && !allowed(path):
					of := "the section"
					if i, ok := contributionAt(path); ok && i < len(s.Contributions) {
						of = fmt.Sprintf("the contribution %q", s.Contributions[i].Key)
					}
					why = fmt.Sprintf("%s has a progress in %s: a progress stands only on a list's row or a page for one thing", of, joinWhere(where, k))
					return
				case dataKeys[fk]:
					continue
				}
				walk(x[k], append(append([]any{}, path...), fk), joinWhere(where, k))
			}
		case []any:
			for i, e := range x {
				walk(e, append(append([]any{}, path...), i), fmt.Sprintf("%s[%d]", where, i))
			}
		}
	}
	walk(v, nil, "")
	return why
}

// contributionAt is the index of the contribution a path is in.
func contributionAt(path []any) (int, bool) {
	if len(path) < 2 || path[0] != foldKey("contributions") {
		return 0, false
	}
	i, ok := path[1].(int)
	return i, ok
}

func joinWhere(where, key string) string {
	if where == "" {
		return key
	}
	return where + "." + key
}

// answerPath holds a declared path into the answer to the rules of a text and
// to the shape of a path; at is where it stands, for the reason. An empty one
// names nothing.
func (k *contributionCheck) answerPath(at, v, example string) {
	if v == "" || k.why != "" {
		return
	}
	k.text(at, v, 0)
	if k.why == "" && !answerPath.MatchString(v) {
		k.failf("has %q in %s, which is no path into the answer: names joined by dots, such as %s", v, at, example)
	}
}

// progress holds a progress to the rules: each of its values a path into the
// answer, its episodes both a path to those there and to how many, its text
// to its limit, its states the three a progress has; and one that names
// neither a share nor any other value is none.
func (k *contributionCheck) progress(where string, p *ContributionProgress) {
	if p == nil || k.why != "" {
		return
	}
	path := func(at, v string) { k.answerPath(where+"."+at, v, "progress.share") }
	path("share", p.Share)
	path("done", p.Done)
	path("total", p.Total)
	path("speed", p.Speed)
	path("left", p.Left)
	path("failed", p.Failed)
	path("lastReport", p.LastReport)
	if e := p.Episodes; e != nil {
		if e.Done == "" || e.Of == "" {
			k.failf("has episodes in %s.episodes that name no path for done or for of: the episodes that are there, and of how many", where)
			return
		}
		path("episodes.done", e.Done)
		path("episodes.of", e.Of)
	}
	if p.Share == "" && p.Done == "" && p.Total == "" && p.Speed == "" && p.Left == "" && p.Episodes == nil {
		k.failf("has a progress in %s that names neither a share nor any other value: share, done, total, episodes, speed or left", where)
		return
	}
	k.text(where+".text", p.Text, maxProgressText)
	if st := p.State; st != nil {
		k.text(where+".state.text", st.Text, 0)
		k.oneOf(where+".state.states", "state", st.States, progressStates)
	}
	k.when(where+".when", p.When)
}

// progressNumber is the value at path of v as a number an app is given: one
// that is no number, is below 0 or is past limit is left out.
func progressNumber(v any, path string, limit float64) (float64, bool) {
	f, _, ok := progressValue(v, path, limit)
	return f, ok
}

// progressWhole is the value at path of v as a whole number an app is given:
// one that is no number, is a fraction, is below 0 or is past limit is left
// out.
func progressWhole(v any, path string, limit float64) (float64, bool) {
	f, n, ok := progressValue(v, path, limit)
	if !ok || !whole(n) {
		return 0, false
	}
	return f, true
}

// progressValue is the value at path of v, a number from 0 to limit, and as
// the addon wrote it.
func progressValue(v any, path string, limit float64) (float64, json.Number, bool) {
	if strings.TrimSpace(path) == "" {
		return 0, "", false
	}
	n, ok := answerAt(v, path).(json.Number)
	if !ok {
		return 0, "", false
	}
	f, err := n.Float64()
	switch {
	case err != nil, f < 0, f > limit:
		return 0, "", false
	case f == 0:
		return 0, n, true // never -0
	}
	return f, n, true
}

// maxWholeExponent bounds the exponent whole counts with, so that adding
// the digits of an answer of answerBound bytes never overflows.
const maxWholeExponent = 1 << 30

// whole reports whether the number n, as JSON writes it, is a whole number:
// told from its digits, not from the float it is read as, which loses a
// fraction near the largest whole numbers.
func whole(n json.Number) bool {
	n = json.Number(strings.ToLower(string(n)))
	s, e, _ := strings.Cut(strings.TrimPrefix(string(n), "-"), "e")
	if strings.Trim(s, "0.") == "" {
		return true // 0, with any exponent
	}
	exp := 0
	if e != "" {
		var err error
		exp, err = strconv.Atoi(e)
		switch {
		case err != nil, exp < -maxWholeExponent:
			// An exponent too large to read, or so low that no answer has the
			// digits to make it whole: past any limit, or a fraction.
			return false
		case exp > maxWholeExponent:
			return true // past any limit, and left out as that
		}
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		exp -= len(s) - i - 1
		s = s[:i] + s[i+1:]
	}
	digits := strings.TrimRight(s, "0")
	return exp+len(s)-len(digits) >= 0
}

// progress is a progress as an app is given it, from v, a list's row or a
// page's answer: its state, always, and those of its share, its size or its
// episodes, its speed, its time left and its text that the answer gives. One
// whose when doesn't hold, or whose values and text are all missing, is left
// out: nil.
func (s *shower) progress(p *ContributionProgress, v any) map[string]any {
	if p == nil || !holds(p.When, v) {
		return nil
	}
	// The failed count and the last report ride along: they make no progress
	// of their own.
	paths := []string{p.Share, p.Done, p.Total, p.Speed, p.Left}
	if p.Episodes != nil {
		paths = append(paths, p.Episodes.Done, p.Episodes.Of)
	}
	words, hasWords := text(p.Text, v, nil, maxProgressText)
	said := hasWords
	for _, path := range paths {
		if strings.TrimSpace(path) != "" && answerAt(v, path) != nil {
			said = true
		}
	}
	if !said {
		return nil
	}
	state := "active"
	if st := p.State; st != nil {
		if named := st.States[word(firstValue(st.Text, v))]; named != "" {
			state = named
		}
	}
	out := map[string]any{"state": state}
	if share, ok := progressNumber(v, p.Share, maxProgressShare); ok {
		out["share"] = share
	}
	// The episodes take the size's place: a show's are counted, not weighed.
	episodes := false
	if e := p.Episodes; e != nil {
		there, okThere := progressWhole(v, e.Done, maxProgressEpisodes)
		of, okOf := progressWhole(v, e.Of, maxProgressEpisodes)
		okOf = okOf && of >= 1 // "0 of 0" counts nothing
		if okThere && okOf {
			out["episodes"] = map[string]any{"done": there, "of": of}
			episodes = true
		}
	}
	if !episodes {
		done, okDone := progressWhole(v, p.Done, maxProgressWhole)
		total, okTotal := progressWhole(v, p.Total, maxProgressWhole)
		// Done more than total leaves out the size.
		if !(okDone && okTotal && done > total) {
			if okDone {
				out["done"] = done
			}
			if okTotal {
				out["total"] = total
			}
		}
	}
	if speed, ok := progressWhole(v, p.Speed, maxProgressWhole); ok {
		out["speed"] = speed
	}
	if left, ok := progressNumber(v, p.Left, maxProgressLeft); ok {
		out["left"] = left
	}
	if failed, ok := progressWhole(v, p.Failed, maxProgressFailed); ok {
		out["failed"] = failed
	}
	if t, ok := timeAt(v, p.LastReport); ok {
		out["lastReport"] = t
	}
	if hasWords {
		out["text"] = words
	}
	return out
}

// timeAt is the time at path of v, given as the addon wrote it in RFC 3339 and
// as an app is given a time: in UTC. A value that is no text, or no time in
// that form, is left out.
func timeAt(v any, path string) (string, bool) {
	if strings.TrimSpace(path) == "" {
		return "", false
	}
	s, ok := answerAt(v, path).(string)
	if !ok {
		return "", false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	t = t.UTC()
	if y := t.Year(); y < 1 || y > 9999 {
		return "", false // not a year RFC 3339 can write
	}
	return t.Format(time.RFC3339), true
}

// keptFor is how long an answer to show's read is kept for the page that
// shows it (19.C21, 19.4.7): readKeptMoving where it carries a progress in
// the state active, as the app reads such a page again every 5 seconds, and
// readKept otherwise — a progress that waits or failed, or none. nil, readKept
// always, for a template that has no progress or a show that declares none.
func keptFor(show *ContributionShow) func([]byte) time.Duration {
	switch {
	case show.Template == "list" && show.Row != nil && show.Row.Progress != nil,
		show.Template == "detail" && show.Progress != nil:
	default:
		return nil
	}
	return func(body []byte) time.Duration {
		answer, err := decodeAnswer(body)
		if err == nil && moving(show, answer) {
			return readKeptMoving
		}
		return readKept
	}
}

// moving reports whether the content show makes of answer carries a progress
// in the state active: on one of the rows a list shows, or on the page.
func moving(show *ContributionShow, answer any) bool {
	var s shower
	active := func(p map[string]any) bool { return p != nil && p["state"] == "active" }
	if show.Template == "detail" {
		return active(s.progress(show.Progress, answer))
	}
	rows, ok := rowsOf(answer, show.Items)
	if !ok {
		return false
	}
	shown := 0
	for _, row := range rows {
		if shown == maxListRows {
			break
		}
		if !holds(show.When, row) {
			continue
		}
		shown++
		if active(s.progress(show.Row.Progress, row)) {
			return true
		}
	}
	return false
}
