package flow

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	// A text that reads back as itself without quotes: words, the five parts of a
	// schedule, a duration.
	plainRe = regexp.MustCompile(`^\p{L}[\p{L}\p{N}_ .,/()*%+=-]*$|^[0-9]+( [0-9*,/-]+){4}$|^[1-9][0-9]*[smhd]$`)
	// What some YAML reader takes for something else than a text.
	otherRe = regexp.MustCompile(`(?i)^(y|n|yes|no|on|off|true|false|null|~|\.inf|\.nan|-?\.inf)$`)
	keyRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)
	// What no line of a text of several lines may hold.
	unfitRe  = regexp.MustCompile(`[\r\x{0}-\x{8}\x{b}-\x{1f}\x{7f}-\x{9f}\x{2028}\x{2029}\x{feff}\x{fffe}\x{ffff}]`)
	spacedRe = regexp.MustCompile(`(^|\n)[ \t]+(\n|$)`)
	// An indicator of depth says where a text begins that begins with a space, a
	// tab or an empty line.
	deeperRe = regexp.MustCompile(`^[ \t]|^\n`)
)

func quoted(v string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range v {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\t':
			b.WriteString(`\t`)
		// Controls, and what turns or hides the text around it.
		case c < 0x20, c >= 0x7f && c < 0xa0, c == 0xfeff, c == 0x2028, c == 0x2029, c >= 0x200b && c <= 0x200f,
			c >= 0x202a && c <= 0x202e, c >= 0x2066 && c <= 0x2069, c == 0xfffe, c == 0xffff:
			fmt.Fprintf(&b, `\u%04x`, c)
		default:
			b.WriteRune(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func scalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	s := v.(string)
	if plainRe.MatchString(s) && !otherRe.MatchString(s) && tr(s) == s {
		return s
	}
	return quoted(s)
}

// blocky says that a text is written with "|": it has more than one line and
// every one of them reads back.
func blocky(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok && strings.Contains(s, "\n") && utf8.ValidString(s) && !unfitRe.MatchString(s) && strings.Trim(s, " ") != "" &&
		strings.Trim(s, "\n") != "" && !spacedRe.MatchString(s) && !strings.HasSuffix(s, "\n\n")
}

// inlined is a list of plain values on one line.
func inlined(l []any) string {
	parts := make([]string, len(l))
	for i, x := range l {
		if s, ok := x.(string); ok && strings.Contains(s, ",") {
			parts[i] = quoted(s)
		} else {
			parts[i] = scalar(x)
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func key(k string) string {
	if keyRe.MatchString(k) && !otherRe.MatchString(k) {
		return k
	}
	return quoted(k)
}

type writer struct {
	def   Definition
	out   []string
	notes M
}

func comment(t string) string {
	if t == "" {
		return "#"
	}
	return "# " + t
}

// beside is the remark at the end of an entry's line.
func (w *writer) beside(path string) string {
	n, _ := w.notes[path].(M)
	if t, ok := n["beside"].(string); ok {
		return " " + comment(t)
	}
	return ""
}

// above writes the remarks that stand above an entry.
func (w *writer) above(path, pad string) {
	n, _ := w.notes[path].(M)
	above, _ := n["above"].([]any)
	for _, t := range above {
		w.out = append(w.out, pad+comment(t.(string)))
	}
}

// put writes a name and its value: lead stands before the name, pad under it.
func (w *writer) put(lead, name string, v any, pad, path string) {
	s, ok := blocky(v)
	if !ok {
		w.out = append(w.out, lead+name+": "+scalar(v)+w.beside(path))
		return
	}
	body := strings.TrimSuffix(s, "\n")
	indicator := "|"
	if deeperRe.MatchString(body) {
		indicator += "2"
	}
	if body == s {
		indicator += "-"
	}
	w.out = append(w.out, lead+name+": "+indicator+w.beside(path))
	for _, l := range strings.Split(body, "\n") {
		if l != "" {
			l = pad + "  " + l
		}
		w.out = append(w.out, l)
	}
}

// fields writes the fields of a type in the order of the table; skip is the name
// of an entry of a list, which is written already.
func (w *writer) fields(typ string, o M, pad, path, skip string) {
	for _, f := range shape[typ] {
		v, ok := o[f.name]
		if !ok || f.name == skip {
			continue
		}
		here := f.name
		if path != "" {
			here = path + "/" + f.name
		}
		what, _, _ := strings.Cut(f.how, ":")
		if typ == "flow" && (what == "list" || what == "layout") && len(w.out) > 0 {
			w.out = append(w.out, "")
		}
		w.above(here, pad)
		switch what {
		case "scalar":
			w.put(pad, key(f.name), v, pad, here) // "yes" and "no" are exits
		case "scalars":
			w.out = append(w.out, pad+f.name+": "+inlined(v.([]any))+w.beside(here))
		case "object":
			of, _, _ := listOf(f.how)
			w.out = append(w.out, pad+f.name+":"+w.beside(here))
			w.fields(of, v.(M), pad+"  ", here, "")
		case "map", "layout":
			m := v.(M)
			none := ""
			if len(m) == 0 {
				none = " {}"
			}
			w.out = append(w.out, pad+f.name+":"+none+w.beside(here))
			for _, k := range w.order(what == "layout", m) {
				p := here + "/" + seg(k)
				w.above(p, pad+"  ")
				if l, ok := m[k].([]any); ok {
					w.out = append(w.out, pad+"  "+key(k)+": "+inlined(l)+w.beside(p))
				} else {
					w.put(pad+"  ", key(k), m[k], pad+"  ", p)
				}
			}
		case "list":
			l := v.([]any)
			of, name, _ := listOf(f.how)
			none := ""
			if len(l) == 0 {
				none = " []"
			}
			w.out = append(w.out, pad+f.name+":"+none+w.beside(here))
			for i, x := range l {
				e := x.(M)
				if typ == "flow" && f.name == "steps" && i > 0 {
					w.out = append(w.out, "")
				}
				p := here + "/" + seg(e[name].(string))
				w.above(p, pad+"  ")
				// The name of an entry is one line, whatever it holds.
				w.out = append(w.out, pad+"  - "+name+": "+scalar(e[name])+w.beside(p))
				w.fields(of, e, pad+"    ", p, name)
			}
		}
	}
}

// order is the order of a map's names: the places of the layout as their starts
// and steps are written, another map by name.
func (w *writer) order(layout bool, m M) []string {
	if !layout {
		return sorted(m)
	}
	return slices.DeleteFunc(stepIDs(w.def), func(id string) bool { _, ok := m[id]; return !ok })
}

// Write writes a definition as code, in the one form. It takes what Parse or
// Decode gave: a definition of another shape panics.
func Write(d Definition) string {
	notes, _ := d["notes"].(M)
	w := &writer{def: d, notes: notes}
	w.fields("flow", d, "", "", "")
	w.above("end", "")
	return strings.Join(w.out, "\n") + "\n"
}
