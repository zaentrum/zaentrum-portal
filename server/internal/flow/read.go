package flow

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Fault is code that can't be read: the line and why, one of tab, open-quote,
// text, number, quote, not-taken, list, indent, key, unknown-key, twice,
// no-value, one-value, name-first, name, reserved, position, version and
// too-large.
type Fault struct {
	Line int    `json:"line"`
	Code string `json:"code"`
}

func (f Fault) Error() string { return fmt.Sprintf("line %d: %s", f.Line, f.Code) }

// fail ends the reading with a fault; Parse recovers it.
func fail(line int, code string) { panic(Fault{line, code}) }

var (
	numberRe = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]*[1-9])?$`)
	// What a YAML reader takes for a number or for nothing, written in a way
	// the platform doesn't.
	oddRe     = regexp.MustCompile(`^(~|Null|NULL|True|TRUE|False|FALSE|[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?|0o[0-7]+|0x[0-9a-fA-F]+|[-+]?\.(inf|Inf|INF)|\.(nan|NaN|NAN))$`)
	idRe      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	singleRe  = regexp.MustCompile(`^'([^']|'')*'$`)
	notOursRe = regexp.MustCompile("^[&*!%@`|>{}\\[\\],?]|^-( |$)")
	headerRe  = regexp.MustCompile(`^\|([1-9])?([-+])?$`)
	keyedRe   = regexp.MustCompile(`^("(?:[^"\\]|\\.)*"|\p{L}[^:#"]*?):(?: +(.*))?$`)
	blankRe   = regexp.MustCompile(`^[ \t]*$`)
	escapeRe  = regexp.MustCompile(`\\(u[0-9a-fA-F]{4}|U[0-9a-fA-F]{8}|.)`)
	// The names some YAML reader takes for something else than a text.
	otherNameRe = regexp.MustCompile(`^(true|True|TRUE|false|False|FALSE|null|Null|NULL)$`)
)

// reserved are what a value can begin with beside a step's id: no start and no
// step is called so.
var reserved = map[string]bool{"start": true, "setting": true, "run": true, "item": true, "index": true, "results": true}

// A name of a map or of a list's entry stands in the path of all that is in it,
// so it is short: 200 signs at most.
func tooLong(name string) bool { return utf8.RuneCountInString(name) > 200 }

// tr takes the spaces off both ends: spaces alone, the same in every language.
func tr(s string) string  { return strings.Trim(s, " ") }
func spaces(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

// printable holds a line to the characters a YAML text may have as they are:
// no control character but the tab, none that some YAML reader takes for the
// end of a line, and valid UTF-8. Another is written as an escape in quotes.
func printable(s string) bool {
	for i, c := range s {
		switch {
		case c == '\t', c >= 0x20 && c <= 0x7e, c >= 0xa0 && c <= 0x2027, c >= 0x202a && c <= 0xd7ff, c >= 0xe000 && c < 0xfffd, c >= 0x10000:
		case c == utf8.RuneError:
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

type line struct {
	n, indent int
	text      string
	comment   *string
}

// split takes a line apart: how far it stands in, what it says, and the remark
// behind it. A quote opens a text only where a name, a value or an item of a
// list begins; anywhere else it is a sign like another, as it is to YAML.
func split(raw string, n int) line {
	if !printable(raw) {
		fail(n, "text")
	}
	indent := spaces(raw)
	var quote byte
	// What may begin here; inside [ ]; the name of the line is behind.
	begins, list, named := true, false, false
	end := len(raw)
	var comment *string
	for i := indent; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			if quote == '"' && c == '\\' {
				i++
			} else if c == quote {
				if quote == '\'' && i+1 < len(raw) && raw[i+1] == '\'' {
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		if c == '#' && (i == indent || raw[i-1] == ' ') {
			end = i
			t := strings.TrimRight(strings.TrimPrefix(raw[i+1:], " "), " ")
			if hasHidden(t) {
				fail(n, "text")
			}
			comment = &t
			break
		}
		if c == ' ' {
			continue
		}
		if c == '\t' {
			fail(n, "tab")
		}
		spaced := i+1 == len(raw) || raw[i+1] == ' '
		switch {
		case begins && (c == '"' || c == '\''):
			quote, begins = c, false
		case begins && !list && !named && c == '-' && spaced:
			// The dash of an entry: what it holds begins behind it.
		case begins && !list && c == '[':
			list = true
		case list && c == ',':
			begins = true
		case !list && !named && c == ':' && spaced:
			named, begins = true, true
		default:
			begins = false
		}
	}
	if quote != 0 {
		fail(n, "open-quote")
	}
	return line{n, indent, tr(raw[indent:end]), comment}
}

type reader struct {
	ids     map[string]bool // of every start and step, frames included
	lines   Lines
	raws    []string
	at      int
	waiting []any // remarks that wait for the entry after them
	notes   M
	cur     *line
	laid    []string // the ids of the layout, in the order they are written
}

// Parse reads a definition's code, with the line of each of its entries. An
// error is a Fault.
func Parse(src string) (d Definition, lines Lines, err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(Fault)
			if !ok {
				panic(r)
			}
			d, lines, err = nil, nil, f
		}
	}()
	// Before anything is built of it: what reading costs grows with the code.
	if len(src) > mostWritten {
		fail(1, "too-large")
	}
	src = strings.TrimPrefix(src, "\ufeff") // the mark some editors put first
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	r := &reader{raws: strings.Split(src, "\n"), notes: M{}, ids: map[string]bool{}, lines: Lines{}}
	r.next()
	if r.cur != nil && r.cur.indent != 0 {
		fail(r.cur.n, "indent")
	}
	d = r.object("flow", 0, "")
	if r.cur != nil {
		fail(r.cur.n, "key")
	}
	if d["flow"] != 1.0 {
		fail(max(r.lines["flow"], 1), "version")
	}
	r.dropPlaces(d)
	if len(r.waiting) > 0 {
		r.notes["end"] = M{"above": r.waiting}
	}
	if len(r.notes) > 0 {
		d["notes"] = r.notes
	}
	return d, r.lines, nil
}

// dropPlaces takes out each place of the layout whose step is gone; its remark
// goes to the layout.
func (r *reader) dropPlaces(d Definition) {
	l, ok := d["layout"].(M)
	if !ok {
		return
	}
	there := map[string]bool{}
	for _, id := range stepIDs(d) {
		there[id] = true
	}
	for _, k := range r.laid {
		if there[k] {
			continue
		}
		delete(l, k)
		lost, ok := r.notes["layout/"+seg(k)].(M)
		if !ok {
			continue
		}
		delete(r.notes, "layout/"+seg(k))
		to := r.noteAt("layout")
		above, _ := to["above"].([]any)
		if a, ok := lost["above"].([]any); ok {
			above = append(above, a...)
		}
		if b, ok := lost["beside"]; ok {
			above = append(above, b)
		}
		to["above"] = above
	}
}

func (r *reader) next() {
	for r.at < len(r.raws) {
		l := split(r.raws[r.at], r.at+1)
		r.at++
		if l.text == "" {
			if l.comment != nil {
				r.waiting = append(r.waiting, *l.comment)
			}
			continue
		}
		r.cur = &l
		return
	}
	r.cur = nil
}

func (r *reader) noteAt(path string) M {
	n, ok := r.notes[path].(M)
	if !ok {
		n = M{}
		r.notes[path] = n
	}
	return n
}

// above puts the remarks that wait above the entry at path.
func (r *reader) above(path string) {
	if len(r.waiting) == 0 {
		return
	}
	n := r.noteAt(path)
	a, _ := n["above"].([]any)
	n["above"] = append(a, r.waiting...)
	r.waiting = nil
}

// note takes the line of an entry and its remarks: those above it and the one
// at its end.
func (r *reader) note(path string, l *line) {
	if _, ok := r.lines[path]; !ok {
		r.lines[path] = l.n
	}
	r.above(path)
	if l.comment != nil {
		r.noteAt(path)["beside"] = *l.comment
	}
}

// text reads one value of a line.
func text(s string, n int) any {
	if strings.HasPrefix(s, `"`) {
		var v string
		if j, ok := narrow(s); ok && json.Unmarshal([]byte(j), &v) == nil && !loneSurrogate(s) {
			return v
		}
		fail(n, "text")
	}
	if strings.HasPrefix(s, "'") {
		if !singleRe.MatchString(s) {
			fail(n, "text")
		}
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	switch s {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	if numberRe.MatchString(s) {
		v, _ := strconv.ParseFloat(s, 64)
		if math.Abs(v) > 1<<53-1 || (v == 0 && s != "0") || (v != 0 && math.Abs(v) < 1e-6) || strconv.FormatFloat(v, 'f', -1, 64) != s {
			fail(n, "number")
		}
		return v
	}
	if oddRe.MatchString(s) {
		fail(n, "quote")
	}
	if notOursRe.MatchString(s) {
		fail(n, "not-taken")
	}
	if strings.Contains(s, ": ") || strings.HasSuffix(s, ":") {
		fail(n, "text")
	}
	return s
}

// narrow writes YAML's escape of eight digits, which JSON doesn't have, as the
// one of four; false where it names no sign.
func narrow(s string) (string, bool) {
	ok := true
	return escapeRe.ReplaceAllStringFunc(s, func(e string) string {
		if len(e) != 10 {
			return e
		}
		c, err := strconv.ParseInt(e[2:], 16, 32)
		switch {
		case err != nil || !utf8.ValidRune(rune(c)):
			ok = false
			return e
		case c < 0x10000:
			return fmt.Sprintf(`\u%04x`, c)
		}
		high, low := utf16.EncodeRune(rune(c))
		return fmt.Sprintf(`\u%04x\u%04x`, high, low)
	}), ok
}

// loneSurrogate: encoding/json writes U+FFFD for half a pair and says nothing.
func loneSurrogate(s string) bool {
	high := false
	last := -1
	for _, m := range escapeRe.FindAllStringIndex(s, -1) {
		e := s[m[0]:m[1]]
		var c uint64
		if len(e) == 6 {
			c, _ = strconv.ParseUint(e[2:], 16, 32)
		}
		if high && (m[0] != last || c < 0xdc00 || c > 0xdfff) {
			return true
		}
		if !high && c >= 0xdc00 && c <= 0xdfff {
			return true
		}
		high = !high && c >= 0xd800 && c <= 0xdbff
		last = m[1]
	}
	return high
}

// inline reads a list written as [a, b].
func inline(s string, n int) []any {
	if !strings.HasSuffix(s, "]") || len(s) < 2 {
		fail(n, "list")
	}
	out := []any{}
	body := s[1 : len(s)-1]
	if tr(body) == "" {
		return out
	}
	from, begun, quote := 0, false, byte(0)
	push := func(to int) {
		t := tr(body[from:to])
		if t == "" {
			fail(n, "list")
		}
		if t[0] == '[' || t[0] == '{' {
			fail(n, "not-taken")
		}
		if t[0] != '"' && t[0] != '\'' && strings.ContainsAny(t, "[]{}") {
			fail(n, "list")
		}
		out = append(out, text(t, n))
		from, begun = to+1, false
	}
	for i := 0; i < len(body); i++ {
		c := body[i]
		if quote != 0 {
			if quote == '"' && c == '\\' && i+1 < len(body) {
				i++
			} else if c == quote {
				if quote == '\'' && i+1 < len(body) && body[i+1] == '\'' {
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		switch {
		case (c == '"' || c == '\'') && !begun:
			quote, begun = c, true
		case c == ',':
			push(i)
		case c != ' ':
			begun = true
		}
	}
	push(len(body))
	return out
}

// block reads a text of several lines written with "|", which stands deeper
// than its field's column.
func (r *reader) block(head string, column, n int) string {
	m := headerRe.FindStringSubmatch(head)
	if m == nil {
		fail(n, "not-taken")
	}
	lines := []string{}
	deep := 0
	if m[1] != "" {
		deep = column + int(m[1][0]-'0')
	}
	for r.at < len(r.raws) {
		s := r.raws[r.at]
		ind := spaces(s)
		if blankRe.MatchString(s) && strings.Contains(s, "\t") {
			fail(r.at+1, "tab")
		}
		if tr(s) == "" && (deep == 0 || len(s) <= deep) {
			lines = append(lines, "")
			r.at++
			continue
		}
		if deep == 0 {
			if ind < len(s) && s[ind] == '\t' {
				fail(r.at+1, "tab")
			}
			if ind <= column {
				break
			}
			deep = ind
		}
		if ind < deep {
			if ind > column {
				fail(r.at+1, "indent")
			}
			break
		}
		if !printable(s) {
			fail(r.at+1, "text")
		}
		lines = append(lines, s[deep:])
		r.at++
	}
	tail := 0
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
		tail++
	}
	if r.at >= len(r.raws) && tail > 0 {
		tail--
	}
	body := strings.Join(lines, "\n")
	switch {
	case m[2] == "-" || (m[2] == "" && body == ""):
		return body
	case m[2] == "+":
		if body != "" {
			body += "\n"
		}
		return body + strings.Repeat("\n", tail)
	}
	return body + "\n"
}

// keyOf takes "name: rest" apart.
func keyOf(n int, s string) (string, string) {
	m := keyedRe.FindStringSubmatch(s)
	if m == nil {
		fail(n, "key")
	}
	if m[1][0] == '"' {
		return text(m[1], n).(string), m[2]
	}
	name := tr(m[1]) // a space before the colon is not the name's
	if otherNameRe.MatchString(name) {
		fail(n, "quote")
	}
	return name, m[2]
}

// object reads the fields of a type that stand at column.
func (r *reader) object(typ string, column int, path string) M {
	out := M{}
	for r.cur != nil && r.cur.indent == column && !strings.HasPrefix(r.cur.text, "- ") && r.cur.text != "-" {
		l := r.cur
		key, rest := keyOf(l.n, l.text)
		how := ""
		for _, f := range shape[typ] {
			if f.name == key {
				how = f.how
			}
		}
		if how == "" {
			fail(l.n, "unknown-key")
		}
		if _, ok := out[key]; ok {
			fail(l.n, "twice")
		}
		here := key
		if path != "" {
			here = path + "/" + key
		}
		r.note(here, l)
		out[key] = r.value(how, rest, l, here)
	}
	if r.cur != nil && r.cur.indent > column {
		fail(r.cur.n, "indent")
	}
	return out
}

// value reads what a field holds, written as its how says.
func (r *reader) value(how, rest string, l *line, path string) any {
	what, _, _ := strings.Cut(how, ":")
	switch what {
	case "scalar":
		if rest == "" {
			fail(l.n, "no-value")
		}
		if rest[0] == '|' {
			v := r.block(rest, l.indent, l.n)
			r.next()
			return v
		}
		if rest[0] == '[' {
			fail(l.n, "one-value")
		}
		v := text(rest, l.n)
		r.next()
		return v
	case "scalars":
		return r.scalars(rest, l, path)
	case "object":
		typ, _, _ := listOf(how)
		if rest != "" {
			fail(l.n, "not-taken")
		}
		r.next()
		if r.cur == nil || r.cur.indent <= l.indent {
			fail(l.n, "no-value")
		}
		return r.object(typ, r.cur.indent, path)
	case "map", "layout":
		return r.entries(what == "layout", rest, l, path)
	}
	return r.list(how, rest, l, path)
}

// entries reads a map: names and their values, and the places of the layout.
func (r *reader) entries(layout bool, rest string, l *line, path string) M {
	if rest == "{}" {
		r.next()
		return M{}
	}
	if rest != "" {
		fail(l.n, "not-taken")
	}
	r.next()
	if r.cur == nil || r.cur.indent <= l.indent {
		fail(l.n, "no-value")
	}
	out := M{}
	column := r.cur.indent
	for r.cur != nil && r.cur.indent == column {
		e := r.cur
		key, v := keyOf(e.n, e.text)
		if tooLong(key) {
			fail(e.n, "name")
		}
		if _, ok := out[key]; ok {
			fail(e.n, "twice")
		}
		here := path + "/" + seg(key)
		r.note(here, e)
		switch {
		case layout:
			at := r.scalars(v, e, here)
			if len(at) != 2 && len(at) != 4 {
				fail(e.n, "position")
			}
			for _, x := range at {
				if f, ok := x.(float64); !ok || f != math.Trunc(f) {
					fail(e.n, "position")
				}
			}
			out[key] = at
			r.laid = append(r.laid, key)
		case v == "" || v[0] == '[':
			out[key] = r.scalars(v, e, here)
		case v[0] == '|':
			out[key] = r.block(v, e.indent, e.n)
			r.next()
		default:
			out[key] = text(v, e.n)
			r.next()
		}
	}
	if r.cur != nil && r.cur.indent > column {
		fail(r.cur.n, "indent")
	}
	return out
}

// list reads a list of named entries, each beginning with its name.
func (r *reader) list(how, rest string, l *line, path string) []any {
	typ, name, rule := listOf(how)
	if rest == "[]" {
		r.next()
		return []any{}
	}
	if rest != "" {
		fail(l.n, "not-taken")
	}
	r.next()
	if r.cur == nil || r.cur.indent < l.indent || !strings.HasPrefix(r.cur.text, "- ") {
		fail(l.n, "no-value")
	}
	out := []any{}
	seen := map[string]bool{}
	column := r.cur.indent
	for r.cur != nil && r.cur.indent == column && strings.HasPrefix(r.cur.text, "- ") {
		first := r.cur
		inner := first.text[2:]
		lead := len(inner) - len(tr(inner))
		k, v := keyOf(first.n, tr(inner))
		if k != name {
			fail(first.n, "name-first")
		}
		id, ok := text(v, first.n).(string)
		if !ok || tr(id) == "" || tooLong(id) || (rule != "" && !idRe.MatchString(id)) {
			fail(first.n, "name")
		}
		if rule == "id" && reserved[id] {
			fail(first.n, "reserved")
		}
		if seen[id] || (rule == "id" && r.ids[id]) {
			fail(first.n, "twice")
		}
		seen[id] = true
		if rule == "id" {
			r.ids[id] = true
		}
		here := path + "/" + seg(id)
		r.note(here, first)
		inside := column + 2 + lead
		r.next()
		o := M{}
		if r.cur != nil && r.cur.indent > column {
			if r.cur.indent != inside {
				fail(r.cur.n, "indent")
			}
			o = r.object(typ, inside, here)
			if _, ok := o[name]; ok {
				if r.cur != nil {
					fail(r.cur.n, "twice")
				}
				fail(len(r.raws), "twice")
			}
		}
		o[name] = id
		out = append(out, o)
	}
	if r.cur != nil && r.cur.indent > l.indent {
		fail(r.cur.n, "indent")
	}
	return out
}

// scalars reads a list of plain values, written as [a, b] or with a "-" each.
func (r *reader) scalars(rest string, l *line, path string) []any {
	if strings.HasPrefix(rest, "[") {
		v := inline(rest, l.n)
		r.next()
		return v
	}
	if rest != "" {
		fail(l.n, "list")
	}
	r.next()
	out := []any{}
	// Every dash stands in the first one's column: YAML reads a deeper one as
	// part of the value before it.
	column := -1
	for r.cur != nil && r.cur.indent >= l.indent && strings.HasPrefix(r.cur.text, "- ") {
		if column < 0 {
			column = r.cur.indent
		}
		if r.cur.indent != column {
			break
		}
		// A remark on one value goes above the list.
		r.above(path)
		if r.cur.comment != nil {
			r.waiting = []any{*r.cur.comment}
			r.above(path)
		}
		out = append(out, text(tr(r.cur.text[2:]), r.cur.n))
		r.next()
	}
	if len(out) == 0 {
		fail(l.n, "no-value")
	}
	// A dash in another column stays where the fields around the list find it,
	// deeper than they stand, and is refused there.
	return out
}
