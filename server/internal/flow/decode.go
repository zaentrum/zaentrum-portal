package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
	// What reading gives is of the form; a definition is one of it where it is
	// that very data, its remarks included.
	read, _, err := Parse(Write(d))
	if err != nil || !bytes.Equal(canonical(nil, read), canonical(nil, d)) {
		return nil, ErrNoForm
	}
	return read, nil
}
