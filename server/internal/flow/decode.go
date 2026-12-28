package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ErrNoForm says that a definition has no code of its own: the form can't hold
// it as it is.
var ErrNoForm = errors.New("flow: the definition has no code of its own")

// What a definition of the form can't pass, seen before any of it is written:
// frames four deep are about 25 maps and lists in one another, and each value
// takes a byte of the code at least.
const (
	mostNested = 64
	mostValues = mostWritten
)

// within says that v stays in these, and takes what it holds from left.
func within(v any, deep int, left *int) bool {
	*left--
	if deep > mostNested || *left < 0 {
		return false
	}
	switch x := v.(type) {
	case M:
		for _, y := range x {
			if !within(y, deep+1, left) {
				return false
			}
		}
	case []any:
		for _, y := range x {
			if !within(y, deep+1, left) {
				return false
			}
		}
	}
	return true
}

// exact says that the JSON is what it reads as: its texts whole, as Go puts
// U+FFFD for half a pair and for a byte that is no UTF-8 and says nothing, and
// no number written with an exponent.
func exact(data []byte) bool {
	if !utf8.Valid(data) || loneSurrogate(string(data)) {
		return false
	}
	tokens := json.NewDecoder(bytes.NewReader(data))
	tokens.UseNumber()
	for {
		t, err := tokens.Token()
		if err != nil {
			return true // the end: it was read once already
		}
		if n, ok := t.(json.Number); ok && strings.ContainsAny(string(n), "eE") {
			return false
		}
	}
}

// Decode reads a definition given as JSON. It takes exactly those that have a
// code: what Write writes of it reads back as the same data. A field the table
// does not have, a value of another shape, a remark that is no line, a text that
// is not whole and a number with an exponent are refused.
func Decode(data []byte) (d Definition, err error) {
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("flow: the definition is no JSON object: %w", err)
	}
	if !exact(data) {
		return nil, ErrNoForm
	}
	if left := mostValues; !within(d, 1, &left) {
		return nil, ErrNoForm
	}
	// Write takes a definition of the right shape and panics on another.
	defer func() {
		if recover() != nil {
			d, err = nil, ErrNoForm
		}
	}()
	// What reading gives is of the form; a definition is one of it where it is
	// that very data, its remarks included.
	read, _, err := Parse(Write(d))
	if err != nil || !bytes.Equal(canonical(nil, read), canonical(nil, d)) {
		return nil, ErrNoForm
	}
	return read, nil
}
