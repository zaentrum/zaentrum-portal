package flow

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// The hash of the meaning (section Approving one): SHA-256 of the definition as
// canonical JSON (RFC 8785) without what is left out here. An approval holds it,
// and what changed between two is read from the same pruned definition.

// meaning is the definition without the places the hash leaves out, which are
// these and no other: layout, the remarks, title and titles, the title of a
// start, and the title of a step in a frame too, but not of an ask or a tell,
// whose title is a word an admin reads and answers. Nothing under with, show,
// where or code is ever left out, whatever it is called there.
func meaning(d Definition) M {
	out := without(d, "layout", "notes", "title", "titles")
	if v, ok := out["starts"].([]any); ok {
		starts := make([]any, len(v))
		for i, s := range v {
			starts[i] = without(s.(M), "title")
		}
		out["starts"] = starts
	}
	if v, ok := out["steps"].([]any); ok {
		out["steps"] = meaningOfSteps(v)
	}
	return out
}

func meaningOfSteps(steps []any) []any {
	out := make([]any, len(steps))
	for i, x := range steps {
		s := x.(M)
		if s["kind"] != "ask" && s["kind"] != "tell" {
			s = without(s, "title")
		} else {
			s = without(s)
		}
		if v, ok := s["steps"].([]any); ok {
			s["steps"] = meaningOfSteps(v)
		}
		if v, ok := s["branches"].([]any); ok {
			branches := make([]any, len(v))
			for j, b := range v {
				b := without(b.(M))
				if inside, ok := b["steps"].([]any); ok {
					b["steps"] = meaningOfSteps(inside)
				}
				branches[j] = b
			}
			s["branches"] = branches
		}
		out[i] = s
	}
	return out
}

// without is a copy of a map without the names given.
func without(m M, names ...string) M {
	out := make(M, len(m))
	for k, v := range m {
		if !slices.Contains(names, k) {
			out[k] = v
		}
	}
	return out
}

// Hash is the hash of the meaning of a definition as Parse or Decode gave it, in
// hexadecimal. Two definitions have one hash where Changes has no line.
func Hash(d Definition) string {
	sum := sha256.Sum256(canonical(nil, meaning(d)))
	return hex.EncodeToString(sum[:])
}

// canonical appends a value as RFC 8785 writes it.
func canonical(b []byte, v any) []byte {
	switch x := v.(type) {
	case nil:
		return append(b, "null"...)
	case bool:
		return strconv.AppendBool(b, x)
	case float64:
		return append(b, number(x)...)
	case string:
		return canonicalText(b, x)
	case []any:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			b = canonical(b, e)
		}
		return append(b, ']')
	}
	m := v.(M)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// The names stand in the order of their UTF-16 code units.
	slices.SortFunc(keys, func(a, b string) int { return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b))) })
	b = append(b, '{')
	for i, k := range keys {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(canonicalText(b, k), ':')
		b = canonical(b, m[k])
	}
	return append(b, '}')
}

func canonicalText(b []byte, s string) []byte {
	const digits = "0123456789abcdef"
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\\':
			b = append(b, '\\', c)
		case '\b':
			b = append(b, '\\', 'b')
		case '\t':
			b = append(b, '\\', 't')
		case '\n':
			b = append(b, '\\', 'n')
		case '\f':
			b = append(b, '\\', 'f')
		case '\r':
			b = append(b, '\\', 'r')
		default:
			if c < 0x20 {
				b = append(b, '\\', 'u', '0', '0', digits[c>>4], digits[c&15])
			} else {
				b = append(b, c)
			}
		}
	}
	return append(b, '"')
}

// number writes a number as ECMAScript does: the shortest digits that read back,
// in the exponent form below 1e-6 and from 1e21 on.
func number(f float64) string {
	if f == 0 {
		return "0"
	}
	if f < 0 {
		return "-" + number(-f)
	}
	mantissa, power, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	exp, _ := strconv.Atoi(power)
	k, n := len(digits), exp+1 // f is 0.digits times ten to the n
	switch {
	case math.IsInf(f, 0):
		return "null" // not of a definition: no reader gives one
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	out := digits[:1]
	if k > 1 {
		out += "." + digits[1:]
	}
	return out + "e" + sign + strconv.Itoa(max(n-1, 1-n))
}
