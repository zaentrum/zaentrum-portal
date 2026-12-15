package api

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// How an addon's answer is shown (chapter 19, 19.3.3 and 19.6): show maps the
// answer of the declared read onto the template's fields, in the words a
// descriptor has for a command's output. Every text is plain text: portal-api
// writes a control character and a bidirectional formatting character of an
// answer as a space, and cuts a value longer than its field's limit with "…".
// A field show names nothing for, or whose values are all missing, is left
// out; an app draws nothing it wasn't given a field for, and never reads one
// as markup. What can't be mapped — a list that is none — is the addon's
// failure.

// The limits of an answer's values, beside those of schema 1 a declaration
// is held to (extends.go).
const (
	maxCards    = 20
	maxListRows = 50
	ellipsis    = "…"
)

// inText is a place in a text where a value goes: {<path>} or
// {<path>|<format>}.
var inText = regexp.MustCompile(`\{([^{}|]+)(?:\|([^{}]*))?\}`)

// shower maps one contribution's answers; picture seals a picture's path.
type shower struct {
	picture func(path string) string
	// details are the addon's pages for one thing, by key, which an open
	// names: a value of its with is held to what the page takes.
	details map[string]*Contribution
	// values are the details' values decoded (valuesOf), by page key and
	// value name, where one shower holds many values to the same pages; a
	// value not among them is decoded where it is held.
	values map[string]map[string]map[string]json.RawMessage
}

// answerAt is the value at a dotted path of an answer: "" is the answer itself.
func answerAt(v any, path string) any {
	path = strings.TrimSpace(path)
	if path == "" {
		return v
	}
	for _, name := range strings.Split(path, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[name]
	}
	return v
}

// word is a value as values and a when name it: null, true, false, a number
// as it is written, a text as it is.
func word(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	case json.Number:
		return x.String()
	case string:
		return x
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// holdsValue reports whether a value is something: not null, empty, 0 or
// false.
func holdsValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// holds reports whether a when holds for v. One that is not there does.
func holds(w *ContributionWhen, v any) bool {
	if w == nil {
		return true
	}
	got := word(answerAt(v, w.Path))
	among := func(values []json.RawMessage) bool {
		for _, raw := range values {
			want, err := decodeAnswer(raw)
			if err == nil && word(want) == got {
				return true
			}
		}
		return false
	}
	switch {
	case w.Set != nil:
		return holdsValue(answerAt(v, w.Path)) == *w.Set
	case len(w.Is) > 0:
		return among(w.Is)
	case len(w.Not) > 0:
		return !among(w.Not)
	}
	return true
}

// plain is a text of an answer as an app is given it: each control
// character and bidirectional formatting character, and each line or
// paragraph separator, a space; cut to limit characters with "…", limit 0
// being none.
func plain(s string, limit int) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s)
	if limit > 0 && utf8.RuneCountInString(s) > limit {
		runes := []rune(s)
		s = string(runes[:limit-1]) + ellipsis
	}
	return s
}

// cell is a value as a text writes it: in the words values name for it, in
// its format, or as it comes — a list joined by ", ", null as "—".
func cell(v any, format string, values map[string]string) string {
	if words, ok := values[word(v)]; ok {
		return words
	}
	switch format {
	case "bytes":
		if n, ok := number(v); ok {
			return bytesText(n)
		}
	case "count":
		if list, ok := v.([]any); ok {
			return countText(float64(len(list)))
		}
		if n, ok := number(v); ok {
			return countText(n)
		}
	}
	switch x := v.(type) {
	case nil:
		return "—"
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = word(e)
		}
		return strings.Join(parts, ", ")
	}
	return word(v)
}

func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

// bytesText is a size in decimal units: in MB below 1 GB, then in GB with one
// decimal and no trailing zero, and in TB from 1,000 GB.
func bytesText(n float64) string {
	oneDecimal := func(f float64) string { return strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64) }
	switch {
	case math.Round(n/1e6) < 1000:
		return strconv.FormatFloat(math.Round(n/1e6), 'f', 0, 64) + " MB"
	case math.Round(n/1e8)/10 < 1000:
		return oneDecimal(n/1e9) + " GB"
	}
	return oneDecimal(n/1e12) + " TB"
}

// countText is a whole number with a comma between thousands: 1,204.
func countText(n float64) string {
	if n != math.Trunc(n) || math.Abs(n) >= 1e15 {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	digits := strconv.FormatInt(int64(math.Abs(n)), 10)
	var b strings.Builder
	if n < 0 {
		b.WriteByte('-')
	}
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return b.String()
}

// text fills a declared text from v: each {path} with its value, as cell
// writes it. A text whose values are all missing is left out (ok false); one
// with no place for a value is as it was declared.
func text(declared string, v any, values map[string]string, limit int) (string, bool) {
	if declared == "" {
		return "", false
	}
	places, missing := 0, 0
	out := inText.ReplaceAllStringFunc(declared, func(m string) string {
		parts := inText.FindStringSubmatch(m)
		places++
		got := answerAt(v, parts[1])
		if got == nil {
			missing++
		}
		return cell(got, strings.TrimSpace(parts[2]), values)
	})
	if places > 0 && missing == places {
		return "", false
	}
	out = plain(out, limit)
	return out, strings.TrimSpace(out) != ""
}

// firstValue is the value of a text's first place, which a badge's tone and
// a status's state are named by.
func firstValue(declared string, v any) any {
	if m := inText.FindStringSubmatch(declared); m != nil {
		return answerAt(v, m[1])
	}
	return nil
}

// timeOf is a text that gives a time in RFC 3339, as the app is given it.
func timeOf(declared string, v any) (string, bool) {
	s, ok := text(declared, v, nil, 0)
	if !ok {
		return "", false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return t.UTC().Format(time.RFC3339), true
}

// rowsOf are the rows at items in v, else v itself; ok false where they are
// no list, which show can't be mapped onto.
func rowsOf(v any, items string) ([]any, bool) {
	list, ok := answerAt(v, items).([]any)
	return list, ok
}

// field adds a text to a template's fields where it says something.
func field(out map[string]any, name, declared string, v any, values map[string]string, limit int) {
	if s, ok := text(declared, v, values, limit); ok {
		out[name] = s
	}
}

func (s *shower) card(c *ContributionCard, row any) map[string]any {
	out := map[string]any{}
	if c == nil {
		return out
	}
	field(out, "title", c.Title, row, nil, maxCardTitle)
	field(out, "line", c.Line, row, nil, maxCardLine)
	if pic := s.pictureOf(c.Picture, row); pic != "" {
		out["picture"] = pic
	}
	if b := c.Badge; b != nil {
		if t, ok := text(b.Text, row, b.Values, maxCardBadge); ok {
			tone := b.Tones[word(firstValue(b.Text, row))]
			if tone == "" {
				tone = "neutral"
			}
			out["badge"] = map[string]any{"text": t, "tone": tone}
		}
	}
	if o := s.open(c.Open, row); o != nil {
		out["open"] = o
	}
	return out
}

// pictureOf is a picture's sealed address, "" where the answer names none
// that lies under the section's pictures.
func (s *shower) pictureOf(declared string, v any) string {
	p, ok := text(declared, v, nil, 0)
	if !ok || s.picture == nil {
		return ""
	}
	return s.picture(p)
}

// cards are the cards of rows that when holds for, 20 at the most.
func (s *shower) cards(rows []any, when *ContributionWhen, c *ContributionCard) []map[string]any {
	out := []map[string]any{}
	for _, row := range rows {
		if len(out) == maxCards {
			break
		}
		if holds(when, row) {
			out = append(out, s.card(c, row))
		}
	}
	return out
}

// open is what a card or a row opens: a page for one thing of the same
// addon with every value it takes, or a library title; else its else; nil
// where it names nothing.
func (s *shower) open(o *ContributionOpen, row any) map[string]any {
	if o == nil {
		return nil
	}
	switch {
	case o.Key != "":
		with := map[string]any{}
		complete := true
		for _, name := range sortedKeys(o.With) {
			v, ok := text(o.With[name], row, nil, 0)
			if !ok || !s.takes(o.Key, name, v) {
				complete = false
				break
			}
			with[name] = v
		}
		if complete {
			return map[string]any{"key": o.Key, "with": with}
		}
	case o.Item != "":
		if item, ok := text(o.Item, row, nil, 0); ok {
			return map[string]any{"item": item}
		}
	}
	return s.open(o.Else, row)
}

// takes reports whether the page for one thing key takes v as its value
// name: of its type and its values, and where it fills a segment of its
// read's path, one that fits it. A card whose open it doesn't take opens its
// else, or nothing, never a page that would refuse it.
func (s *shower) takes(key, name, v string) bool {
	d := s.details[key]
	if d == nil {
		return true
	}
	for _, p := range d.Params {
		if p.Name != name {
			continue
		}
		mapped, decoded := s.values[key][p.Name]
		if !decoded {
			var ok bool
			if mapped, ok = valuesOf(p); !ok {
				return false
			}
		}
		sent, ok := typedBy(p, mapped, v)
		if !ok {
			return false
		}
		return d.Read == nil || !pathValue(p, d.Read.Path) || fitsSegment(sentText(sent))
	}
	return true
}

// facts are the facts whose when holds and that say something: a label and
// a text of limit, or a time.
func (s *shower) facts(facts []ContributionFact, v any, limit int) []map[string]any {
	out := []map[string]any{}
	for _, f := range facts {
		if !holds(f.When, v) {
			continue
		}
		fact := map[string]any{}
		field(fact, "label", f.Label, v, nil, maxFactLabel)
		switch {
		case f.Time != "":
			t, ok := timeOf(f.Time, v)
			if !ok {
				continue
			}
			fact["time"] = t
		default:
			t, ok := text(f.Text, v, f.Values, limit)
			if !ok {
				continue
			}
			fact["text"] = t
		}
		out = append(out, fact)
	}
	return out
}

func (s *shower) status(st *ContributionStatus, v any) map[string]any {
	if st == nil {
		return nil
	}
	t, ok := text(st.Text, v, st.Values, maxStatus)
	if !ok {
		return nil
	}
	state := st.States[word(firstValue(st.Text, v))]
	if state == "" {
		state = "neutral"
	}
	return map[string]any{"text": t, "state": state}
}

// actions are the actions offered on v whose when holds, each with the
// values its call takes, typed as its params declare — a whole number as a
// number — as the app sends them back: one that lacks one, or has one that
// can't be typed so or that fills no segment of its call's path, is not
// offered.
func (s *shower) actions(actions []ContributionAction, v any) []map[string]any {
	out := []map[string]any{}
	for _, a := range actions {
		if !holds(a.When, v) || a.Call == nil {
			continue
		}
		callPath, _, _ := strings.Cut(a.Call.Path, "?")
		inPath := map[string]bool{}
		for _, m := range pathPlaceholder.FindAllStringSubmatch(callPath, -1) {
			inPath[m[1]] = true
		}
		with := map[string]any{}
		complete := true
		for _, p := range a.Params {
			declared, ok := a.With[p.Name]
			if !ok {
				complete = false
				break
			}
			var given any
			if m := inText.FindStringSubmatch(declared); m != nil && m[0] == declared && m[2] == "" {
				given = answerAt(v, m[1])
				if n, isNumber := given.(json.Number); isNumber && p.Type != "int" {
					given = n.String()
				}
			} else if t, ok := text(declared, v, nil, 0); ok {
				given = t
			}
			typedGiven, ok := givenAs(p, given)
			if given == nil || !ok {
				complete = false
				break
			}
			sent, ok := typed(p, typedGiven)
			if !ok || (inPath[p.Name] && !fitsSegment(sentText(sent))) {
				complete = false
				break
			}
			with[p.Name] = typedGiven
		}
		if !complete {
			continue
		}
		action := map[string]any{"key": a.Key, "with": with}
		field(action, "label", a.Label, v, nil, maxActionLabel)
		if a.Danger {
			action["danger"] = true
		}
		if a.Confirm != nil {
			if q, ok := text(a.Confirm.Text, v, nil, maxActionAsk); ok {
				action["confirm"] = q
			}
		}
		out = append(out, action)
	}
	return out
}

// listRow is a list's row: its lines, its picture, its status and time, its
// progress, what it opens and its actions.
func (s *shower) listRow(r *ContributionItem, row any) map[string]any {
	out := map[string]any{}
	if r == nil {
		return out
	}
	field(out, "title", r.Title, row, nil, maxItemTitle)
	field(out, "line", r.Line, row, nil, maxItemLine)
	field(out, "note", r.Note, row, nil, maxItemNote)
	if pic := s.pictureOf(r.Picture, row); pic != "" {
		out["picture"] = pic
	}
	if st := s.status(r.Status, row); st != nil {
		out["status"] = st
	}
	if r.Time != "" {
		if t, ok := timeOf(r.Time, row); ok {
			out["time"] = t
		}
	}
	if p := s.progress(r.Progress, row); p != nil {
		out["progress"] = p
	}
	if more, ok := progressWhole(row, r.More, maxItemMore); ok {
		out["more"] = more
	}
	if o := s.open(r.Open, row); o != nil {
		out["open"] = o
	}
	if as := s.actions(r.Actions, row); len(as) > 0 {
		out["actions"] = as
	}
	return out
}

// detail is a page for one thing, from its answer.
func (s *shower) detail(show *ContributionShow, v any) (map[string]any, error) {
	if _, ok := v.(map[string]any); !ok {
		return nil, errAddonFailed
	}
	out := map[string]any{}
	field(out, "title", show.Title, v, nil, maxDetailTitle)
	if pic := s.pictureOf(show.Picture, v); pic != "" {
		out["picture"] = pic
	}
	if facts := s.facts(show.Facts, v, maxDetailFact); len(facts) > 0 {
		out["facts"] = facts
	}
	field(out, "text", show.Text, v, nil, maxDetailText)
	if st := s.status(show.Status, v); st != nil {
		out["status"] = st
	}
	if p := s.progress(show.Progress, v); p != nil {
		out["progress"] = p
	}
	if as := s.actions(show.Actions, v); len(as) > 0 {
		out["actions"] = as
	}
	sections := []map[string]any{}
	for i := range show.Sections {
		sec := &show.Sections[i]
		if !holds(sec.When, v) {
			continue
		}
		rows, ok := rowsOf(v, sec.Items)
		if !ok {
			continue
		}
		section := map[string]any{"title": plain(sec.Title, maxTitle), "items": s.cards(rows, nil, sec.Card)}
		sections = append(sections, section)
	}
	if len(sections) > 0 {
		out["sections"] = sections
	}
	return out, nil
}
