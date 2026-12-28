package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrNoForm says that a definition has no code of its own: the form can't hold
// it as it is.
var ErrNoForm = errors.New("flow: the definition has no code of its own")

// Decode reads a definition given as JSON. It takes exactly those that have a
// code: what Write writes of it reads back as the same data. A field the table
// does not have, a value of another shape and a remark that is no line are
// refused.
func Decode(data []byte) (d Definition, err error) {
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("flow: the definition is no JSON object: %w", err)
	}
	// Write takes a definition of the right shape and panics on another.
	defer func() {
		if recover() != nil {
			d, err = nil, ErrNoForm
		}
	}()
	if d == nil || !remarks(d["notes"]) {
		return nil, ErrNoForm
	}
	read, _, err := Parse(Write(d))
	if err != nil || !sameData(read, d) {
		return nil, ErrNoForm
	}
	return read, nil
}

// remarks says that the remarks are of the form: by path, "above" a list of lines
// and "beside" one line.
func remarks(v any) bool {
	if v == nil {
		return true
	}
	notes, ok := v.(M)
	if !ok {
		return false
	}
	one := func(t any) bool {
		s, ok := t.(string)
		return ok && !strings.ContainsAny(s, "\r\n") && printable(s)
	}
	for _, n := range notes {
		entry, ok := n.(M)
		if !ok {
			return false
		}
		for k, t := range entry {
			switch k {
			case "beside":
				if !one(t) {
					return false
				}
			case "above":
				lines, ok := t.([]any)
				if !ok {
					return false
				}
				for _, l := range lines {
					if !one(l) {
						return false
					}
				}
			default:
				return false
			}
		}
	}
	return true
}

// sameData says that two definitions are the same data.
func sameData(a, b Definition) bool {
	return string(canonical(nil, a)) == string(canonical(nil, b))
}
