package runner

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// Answers are read where they lie: decoded, 8 MiB of short numbers become a few
// hundred. What is given here is one whole JSON value (json.Valid) and nothing
// around it but white space; of anything else what comes out says nothing.

// Parts calls fn for each member of an object, with its name as it is written,
// and for each element of a list, with no name; for another value never. What fn
// gets are pieces of raw.
func Parts(raw []byte, fn func(name, value []byte)) {
	i := blank(raw, 0)
	if i >= len(raw) || raw[i] != '{' && raw[i] != '[' {
		return
	}
	object := raw[i] == '{'
	for i = blank(raw, i+1); i < len(raw) && raw[i] != '}' && raw[i] != ']'; {
		var name []byte
		if object {
			end := after(raw, i)
			name = raw[i:end]
			i = blank(raw, blank(raw, end)+1) // past the colon
		}
		end := after(raw, i)
		if end <= i {
			return
		}
		fn(name, raw[i:end])
		if i = blank(raw, end); i < len(raw) && raw[i] == ',' {
			i = blank(raw, i+1)
		}
	}
}

// Name is a member's name of how it is written.
func Name(written []byte) string {
	if len(written) >= 2 && bytes.IndexByte(written, '\\') < 0 && utf8.Valid(written) {
		return string(written[1 : len(written)-1])
	}
	var s string
	_ = json.Unmarshal(written, &s)
	return s
}

// At is the piece of raw that stands at a path through objects alone, and nil
// where nothing does. Of a name that is there twice the last counts, as it does
// for a decoder.
func At(raw []byte, path []string) []byte {
	raw = bytes.TrimSpace(raw)
	for _, name := range path {
		if len(raw) == 0 || raw[0] != '{' {
			return nil
		}
		var is []byte
		Parts(raw, func(n, value []byte) {
			if Name(n) == name {
				is = value
			}
		})
		raw = is
	}
	return raw
}

func blank(raw []byte, i int) int {
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\n' || raw[i] == '\t' || raw[i] == '\r') {
		i++
	}
	return i
}

// after is the end of the value that begins at i.
func after(raw []byte, i int) int {
	depth := 0
	for i < len(raw) {
		switch raw[i] {
		case '"':
			for i++; i < len(raw) && raw[i] != '"'; i++ {
				if raw[i] == '\\' {
					i++
				}
			}
			i = min(i+1, len(raw))
		case '{', '[':
			depth++
			i++
			continue
		case '}', ']':
			if depth == 0 {
				return i
			}
			depth--
			i++
		case ',', ':', ' ', '\n', '\t', '\r':
			if depth == 0 {
				return i
			}
			i++
			continue
		default:
			for i < len(raw) && !bytes.ContainsRune([]byte(",:]} \n\t\r"), rune(raw[i])) {
				i++
			}
		}
		if depth == 0 {
			return i
		}
	}
	return i
}
