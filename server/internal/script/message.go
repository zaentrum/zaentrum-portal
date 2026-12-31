package script

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"unicode/utf8"
)

// What crosses the pipe: one message each way, its length first. portal-api
// takes nothing of the other side's word: what comes is held to its size, its
// form and what the script may ask for.

// Plan and Call are what a script asks for.
const (
	Plan = "plan"
	Call = "call"
)

// Ask is what a script asks for: a command's plan, or its call.
type Ask struct {
	Kind    string `json:"kind"`
	Command string `json:"command"`
	// With are the inputs, a map of JSON in the order of their names, as the
	// script's process writes them.
	With json.RawMessage `json:"with"`
}

// Asked is an ask that was answered.
type Asked struct {
	Ask
	Answer json.RawMessage `json:"answer"`
}

// Job is one start of a script.
type Job struct {
	Code string `json:"code"`
	// Check only reads the code: nothing of it runs.
	Check bool `json:"check,omitempty"`
	// Input is what run is given, a map of JSON.
	Input json.RawMessage `json:"input,omitempty"`
	// Calls are the commands it may ask for.
	Calls []string `json:"calls,omitempty"`
	// Asked is what it asked before, in that order: it has to ask the same
	// again. Loose has each answered in whatever order it comes, as a try of
	// another code needs it.
	Asked []Asked `json:"asked,omitempty"`
	Loose bool    `json:"loose,omitempty"`
}

// The reasons a script gives no answer, by the codes of the run log.
const (
	ScriptError  = "script-error"
	OverLimit    = "over-limit"
	NotDeclared  = "not-declared"
	ValueMissing = "value-missing"
)

// Result is what came of a start: an answer, an ask, or a reason. With Check
// all three are empty where the code can be read.
type Result struct {
	Answer json.RawMessage `json:"answer,omitempty"`
	Ask    *Ask            `json:"ask,omitempty"`

	Reason string `json:"reason,omitempty"`
	// Details is a name and its value, or the script's own message; Line is where
	// in the code, 0 where that is nowhere.
	Details string `json:"details,omitempty"`
	Line    int    `json:"line,omitempty"`

	Steps uint64 `json:"steps,omitempty"` // of the language

	// Broken: it is nothing of the script's, as no script runs here or its process
	// was lost. No process says so.
	Broken bool `json:"-"`
	// None: no script runs on this system at all, so none will at another try.
	None bool `json:"-"`
}

// broken is a script-error that is none of the script's.
func broken(details string) Result {
	return Result{Reason: ScriptError, Details: details, Broken: true}
}

func failed(reason, details string) Result { return Result{Reason: reason, Details: details} }

const (
	mostJob    = 4 << 20   // of a message to the process
	mostResult = 256 << 10 // and of one from it
)

// fits holds a job to what a script is given.
func (j Job) fits() (Result, bool) {
	type sized struct {
		name     string
		is, most int
	}
	sizes := []sized{{"code", len(j.Code), mostCode}, {"input", len(j.Input), mostInput}, {"asks", len(j.Asked), mostAsks}}
	together := 0
	for i, a := range j.Asked {
		together += len(a.Answer)
		sizes = append(sizes, sized{fmt.Sprintf("answer %d", i+1), len(a.Answer), mostAnswer})
	}
	for _, s := range append(sizes, sized{"answers", together, mostAnswers}) {
		if s.is > s.most {
			return failed(OverLimit, fmt.Sprintf("%s: %d of %d", s.name, s.is, s.most)), false
		}
	}
	return Result{}, true
}

// encode is a message as JSON, its signs as they are.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

var errTooLong = errors.New("a message too long")

func send(w io.Writer, message []byte, most int) error {
	if len(message) > most {
		return errTooLong
	}
	_, err := w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(message))), message...))
	return err
}

func receive(r io.Reader, most int) ([]byte, error) {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(size[:])
	if uint64(n) > uint64(most) {
		return nil, errTooLong
	}
	// It grows with what comes, not with what was said.
	message, err := io.ReadAll(io.LimitReader(r, int64(n)))
	if err == nil && len(message) < int(n) {
		err = io.ErrUnexpectedEOF
	}
	return message, err
}

// resultOf reads what a process said, which may be anything, and holds it to
// what its job allows. An error is what no script can cause.
func resultOf(message []byte, job Job) (Result, error) {
	var r Result
	if !utf8.Valid(message) {
		return Result{}, errors.New("no UTF-8")
	}
	if err := plain(message, mostDeep+3); err != nil {
		return Result{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(message))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Result{}, errors.New("another form")
	}
	if r.Steps > mostSteps || r.Line < 0 || r.Line > mostCode {
		return Result{}, errors.New("a number out of its range")
	}
	said := 0
	for _, is := range []bool{r.Answer != nil, r.Ask != nil, r.Reason != ""} {
		if is {
			said++
		}
	}
	switch {
	case said != 1 && !(said == 0 && job.Check):
		return Result{}, errors.New("not one of an answer, an ask and a reason")
	case job.Check && (r.Answer != nil || r.Ask != nil):
		return Result{}, errors.New("an answer of a code that was only to be read")
	case r.Reason == "" && (r.Details != "" || r.Line != 0):
		return Result{}, errors.New("details without a reason")
	case r.Reason != "":
		if !slices.Contains([]string{ScriptError, OverLimit, NotDeclared, ValueMissing}, r.Reason) || len(r.Details) > mostDetails {
			return Result{}, errors.New("a reason that isn't one")
		}
	case r.Ask != nil:
		return r, r.Ask.allowed(job)
	case r.Answer != nil:
		if len(r.Answer) > mostGiven || r.Answer[0] != '{' || plain(r.Answer, mostDeep) != nil {
			return Result{}, errors.New("an answer that is none")
		}
	}
	return r, nil
}

// allowed holds an ask to what the job lets the script ask for.
func (a *Ask) allowed(job Job) error {
	switch {
	case a.Kind != Plan && a.Kind != Call:
		return errors.New("an ask for something else")
	case !slices.Contains(job.Calls, a.Command):
		return errors.New("an ask for a command the step doesn't name")
	case len(job.Asked) >= mostAsks:
		return errors.New("an ask too many")
	case len(a.With) > mostGiven || len(a.With) == 0 || a.With[0] != '{':
		return errors.New("inputs that are none")
	}
	var with map[string]any
	dec := json.NewDecoder(bytes.NewReader(a.With))
	dec.UseNumber()
	if err := dec.Decode(&with); err != nil {
		return errors.New("inputs that are none")
	}
	for _, v := range with {
		list, many := v.([]any)
		if !many {
			list = []any{v}
		}
		if len(list) == 0 {
			return errors.New("an input that is empty")
		}
		for _, one := range list {
			switch one := one.(type) {
			case bool, json.Number:
			case string:
				if one == "" {
					return errors.New("an input that is empty")
				}
			default:
				return errors.New("an input of a form no command takes")
			}
		}
	}
	return nil
}

// plain says that a text is one value of JSON, at most deep levels of lists and
// maps, in which no map names a key twice.
func plain(text []byte, deep int) error {
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	type level struct {
		names map[string]bool // of a map
		key   bool            // a name comes next
	}
	var in []level
	for {
		token, err := dec.Token()
		if err != nil {
			return errors.New("no JSON")
		}
		if n := len(in); n > 0 && in[n-1].key {
			if name, ok := token.(string); ok {
				if in[n-1].names[name] {
					return errors.New("a name twice")
				}
				in[n-1].names[name], in[n-1].key = true, false
				continue
			}
		}
		switch token {
		case json.Delim('{'):
			in = append(in, level{names: map[string]bool{}, key: true})
		case json.Delim('['):
			in = append(in, level{})
		case json.Delim('}'), json.Delim(']'):
			in = in[:len(in)-1]
		}
		if len(in) > deep {
			return errors.New("too deep")
		}
		if token == json.Delim('{') || token == json.Delim('[') {
			continue
		}
		// A value has ended.
		if n := len(in); n == 0 {
			break
		} else if in[n-1].names != nil {
			in[n-1].key = true
		}
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("more than one value")
	}
	return nil
}
