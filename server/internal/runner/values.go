package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// Where a value comes from (the section of that name). A value is JSON's:
// a text, a json.Number, which keeps its digits, a yes or no, a list or a map,
// and nil, which is one that isn't there. What a definition itself holds has
// float64 for its numbers.

// M is a map of JSON.
type M = map[string]any

// fault is why a step fails before anything is asked or called: a reason of the
// run log, and the field it was found in.
type fault struct{ reason, field string }

func (f *fault) Error() string { return f.reason + ": " + f.field }

func isFault(err error) bool {
	var f *fault
	return errors.As(err, &f)
}

// Load reads a long text of the run's log, by its entry and its part.
type Load func(entry int, part string) (string, error)

// values reads the values a step names. It holds the last text it read, as one
// step mostly asks for more than one value of the same answer.
type values struct {
	run  *Run
	line *Line // the step's
	load Load
	// own is the answer of the step itself, which its progress may name before
	// it is in the log.
	own, ownText string

	entry int
	part  string
	text  string
	// left is how much the values of one step may still hold.
	left int
	// fixed keeps what is named beside own, where it can't change: a value too
	// long to be shown as one that isn't there.
	fixed map[string]json.RawMessage
}

func (r *Run) values(l *Line, load Load) *values {
	return &values{run: r, line: l, load: load, left: mostAnswer}
}

func (v *values) read(entry int, part string) (string, error) {
	if v.entry != entry || v.part != part {
		text, err := v.load(entry, part)
		if err != nil {
			return "", err
		}
		v.entry, v.part, v.text = entry, part, text
	}
	return v.text, nil
}

// ref is what a value in braces names, as JSON, and nil where it isn't there.
func (v *values) ref(ref flow.Ref) (json.RawMessage, error) {
	if v.fixed == nil || ref.Head == v.own {
		return v.read1(ref)
	}
	name := ref.Head + "." + strings.Join(ref.Path, ".")
	is, ok := v.fixed[name]
	if !ok {
		var err error
		if is, err = v.read1(ref); err != nil {
			return nil, err
		}
		if len(is) > mostDetails {
			is = nil
		}
		v.fixed[name] = is
	}
	return is, nil
}

// around are the lines a step's values are read from: its own, and each around
// that.
func (v *values) around(fn func(l *Line) bool) bool {
	for l := v.line; ; l = v.run.State.line(l.Up) {
		if fn(l) {
			return true
		}
		if l.Frame == "" {
			return false
		}
	}
}

// item is the item of the closest each, or of the one of that id, with its
// number; ok is false where the step stands in none.
func (v *values) item(each string) (l *Line, ok bool) {
	ok = v.around(func(x *Line) bool {
		l = x
		return x.Frame != "" && (x.Frame == each || each == "") && v.run.Flow.steps[x.Frame]["kind"] == "each"
	})
	return l, ok
}

func (v *values) read1(ref flow.Ref) (json.RawMessage, error) {
	s := &v.run.State
	head, path := ref.Head, ref.Path
	each := ""
	if len(path) > 0 && (path[0] == "item" || path[0] == "index") {
		if _, ok := v.item(head); ok {
			each, head, path = head, path[0], path[1:]
		}
	}
	if head == "item" || head == "index" {
		l, ok := v.item(each)
		if !ok || head == "index" && len(path) > 0 {
			return nil, nil
		}
		if head == "index" {
			return json.Marshal(l.N)
		}
		text, err := v.read(l.Entry, partItem+strconv.Itoa(l.N))
		if err != nil {
			return nil, err
		}
		return pick(text, path), nil
	}
	var text string
	var err error
	switch ref.Head {
	case "run":
		switch strings.Join(ref.Path, ".") {
		case "id":
			return json.Marshal(v.run.ID)
		case "began":
			return json.Marshal(s.Began.UTC().Format(time.RFC3339))
		}
		return nil, nil
	case "start", "setting":
		text, err = v.read(1, map[string]string{"start": partInput, "setting": partSettings}[ref.Head])
	default:
		if len(ref.Path) > 0 && ref.Path[0] == "reason" {
			// Why a step failed is the runner's own word, and nothing stands
			// under it. An answer's field of that name is not read.
			var reason string
			if len(ref.Path) == 1 && v.around(func(l *Line) (ok bool) { reason, ok = l.Reasons[ref.Head]; return ok }) {
				return json.Marshal(reason)
			}
			return nil, nil
		}
		entry := 0
		if v.own != "" && ref.Head == v.own {
			text = v.ownText
		} else if v.around(func(l *Line) (ok bool) { entry, ok = l.Answers[ref.Head]; return ok }) {
			text, err = v.read(entry, partAnswer)
		} else {
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}
	return pick(text, ref.Path), nil
}

// pick is what stands at a path of a JSON text, and nil where nothing does,
// null among it. A path goes through maps alone.
func pick(text string, path []string) json.RawMessage {
	raw := []byte(text)
	if !json.Valid(raw) {
		return nil
	}
	at := At(raw, path)
	if len(at) == 0 || string(at) == "null" {
		return nil
	}
	return bytes.Clone(at) // and the text can go
}

// decode reads JSON with the digits of its numbers kept. A text, which may be
// long, needs no Decoder, whose buffers come to four times as much.
func decode(raw []byte) (any, error) {
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

// written is a value as JSON, its signs as they are.
func written(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err) // a value is JSON's
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// value is what a value of the definition stands for: nil where it isn't there.
// One in braces alone keeps its type; with text around it, it becomes text, and
// that isn't there where one of its values isn't.
func (v *values) value(field string, x any) (any, error) {
	text, ok := x.(string)
	if !ok {
		return x, nil
	}
	pieces, ok := flow.Pieces(text)
	if !ok {
		return nil, &fault{"not-declared", field}
	}
	var b strings.Builder
	for _, p := range pieces {
		if p.Ref == nil {
			b.WriteString(p.Text)
			continue
		}
		raw, err := v.ref(*p.Ref)
		if err != nil || raw == nil {
			return nil, err
		}
		if v.left -= len(raw); v.left < 0 {
			return nil, &fault{"over-limit", field}
		}
		is, err := decode(raw)
		if err != nil {
			return nil, err
		}
		if len(pieces) == 1 {
			return is, nil
		}
		if s, ok := is.(string); ok {
			b.WriteString(s)
		} else {
			b.WriteString(written(is))
		}
	}
	return b.String(), nil
}

// asJSON is a value as JSON, "" where it isn't there. One in braces alone is not
// decoded: it may be long.
func (v *values) asJSON(field string, x any) (string, error) {
	if raw, alone, err := v.alone(field, x); alone || err != nil {
		return string(raw), err
	}
	is, err := v.value(field, x)
	if err != nil || is == nil {
		return "", err
	}
	return written(is), nil
}

// alone is what a value in braces alone stands for, as it is written.
func (v *values) alone(field string, x any) (raw json.RawMessage, alone bool, err error) {
	text, ok := x.(string)
	if !ok {
		return nil, false, nil
	}
	pieces, ok := flow.Pieces(text)
	if !ok {
		return nil, false, &fault{"not-declared", field}
	}
	if len(pieces) != 1 || pieces[0].Ref == nil {
		return nil, false, nil
	}
	raw, err = v.ref(*pieces[0].Ref)
	return raw, true, err
}

// list is a value that has to be a list, as it is written.
func (v *values) list(field string, x any) (json.RawMessage, error) {
	raw, alone, err := v.alone(field, x)
	switch {
	case err != nil:
		return nil, err
	case alone && raw == nil:
		return nil, &fault{"value-missing", field}
	case !alone:
		if _, err := v.needed(field, x); err != nil {
			return nil, err
		}
	}
	if !alone || raw[0] != '[' {
		return nil, &fault{"not-declared", field}
	}
	return raw, nil
}

// whole is a value that has to be a whole number from 1 to most.
func (v *values) whole(field string, x any, most int) (int, error) {
	is, err := v.needed(field, x)
	if err != nil {
		return 0, err
	}
	n, ok := number(is)
	switch {
	case !ok || !n.IsInt():
		return 0, &fault{"not-declared", field}
	case n.Cmp(big.NewFloat(1)) < 0 || n.Cmp(big.NewFloat(float64(most))) > 0:
		return 0, &fault{overLimit, field}
	}
	i, _ := n.Int64()
	return int(i), nil
}

// needed is a value a step can't do without.
func (v *values) needed(field string, x any) (any, error) {
	is, err := v.value(field, x)
	if err == nil && is == nil {
		err = &fault{"value-missing", field}
	}
	return is, err
}

// stray is flow.Strays of an input of a step, which the definition says, and what
// is kept.
func (f *Flow) stray(step, name string, x any) bool {
	key := step + "/" + name
	is, ok := f.strays[key]
	if !ok {
		is = flow.Strays(f.Def, f.Commands, f.kept, step, x)
		f.strays[key] = is
	}
	return is
}

// inputs are the values a command is called with. One that isn't there or is
// empty, in a list too, and one whose data stays with another service stop the
// step; so does a map, as no command declares an input of that type. Another
// automation is given one that is empty as it is, and one that isn't there not at
// all: what its start needs is held to there.
func (v *values) inputs(step flow.M) (M, error) {
	with, _ := step["with"].(M)
	out, inner := M{}, step["kind"] == "flow"
	names := make([]string, 0, len(with))
	for name := range with {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		field, x := "with/"+name, with[name]
		if v.run.Flow.stray(step["id"].(string), name, x) {
			return nil, &fault{"not-declared", field}
		}
		var is any
		var err error
		if list, ok := x.([]any); ok {
			all := make([]any, len(list))
			for i, y := range list {
				if all[i], err = v.needed(field, y); err != nil {
					return nil, err
				}
			}
			is = all
		} else if is, err = v.value(field, x); err != nil {
			return nil, err
		} else if is == nil && inner {
			continue
		} else if is == nil {
			return nil, &fault{"value-missing", field}
		}
		one := []any{is}
		if list, ok := is.([]any); ok {
			one = list
		}
		if len(one) == 0 && !inner {
			return nil, &fault{"value-missing", field}
		}
		for _, y := range one {
			switch y.(type) {
			case M, []any:
				return nil, &fault{"not-declared", field}
			}
			if y == nil || y == any("") && !inner {
				return nil, &fault{"value-missing", field}
			}
		}
		out[name] = is
	}
	return out, nil
}

// duration is a field that is a duration, or a value that has to be one.
func (v *values) duration(field string, x any, most time.Duration) (time.Duration, error) {
	is, err := v.needed(field, x)
	if err != nil {
		return 0, err
	}
	d, ok := flow.Duration(is)
	switch {
	case !ok:
		return 0, &fault{"not-declared", field}
	case most > 0 && d > most:
		return 0, &fault{"over-limit", field}
	}
	return d, nil
}

// choice is the first of the cases that holds for the value, and "otherwise"
// where none does, with the step each names.
func (v *values) choice(step flow.M, is any) (name, next string, err error) {
	cases, _ := step["cases"].([]any)
	for _, x := range cases {
		c := x.(flow.M)
		holds, err := v.holds(c, is)
		if err != nil {
			return "", "", err
		}
		if holds {
			name, _ = c["name"].(string)
			next, _ = c["next"].(string)
			return name, next, nil
		}
	}
	next, _ = step["otherwise"].(string)
	return "otherwise", next, nil
}

// holds says that a case holds for a value. One that isn't there meets a case
// with set, false, and no other; and a case held against a value that isn't
// there holds for none.
func (v *values) holds(c flow.M, is any) (bool, error) {
	field := "cases/" + c["name"].(string)
	if set, ok := c["set"].(bool); ok {
		return set == (is != nil), nil
	}
	if is == nil {
		return false, nil
	}
	for _, group := range []string{"is", "not"} {
		list, ok := c[group].([]any)
		if !ok {
			continue
		}
		found := false
		for _, x := range list {
			against, err := v.value(field, x)
			if err != nil {
				return false, err
			}
			if against == nil && group == "not" {
				return false, nil
			}
			found = found || against != nil && equal(is, against)
		}
		return found == (group == "is"), nil
	}
	n, ok := number(is)
	if !ok {
		return false, nil
	}
	held := false
	for _, bound := range []string{"least", "most"} {
		x, ok := c[bound]
		if !ok {
			continue
		}
		against, err := v.value(field, x)
		if err != nil {
			return false, err
		}
		m, ok := number(against)
		if !ok || bound == "least" && n.Cmp(m) < 0 || bound == "most" && n.Cmp(m) > 0 {
			return false, nil
		}
		held = true
	}
	return held, nil
}

// number is a value's number, exact for as many digits as an answer sensibly
// has, and quick for any exponent.
func number(v any) (*big.Float, bool) {
	var text string
	switch x := v.(type) {
	case json.Number:
		text = x.String()
	case float64:
		text = written(x)
	default:
		return nil, false
	}
	n, _, err := big.ParseFloat(text, 10, 1024, big.ToNearestEven)
	return n, err == nil
}

// equal says that two values are of one type and the same.
func equal(a, b any) bool {
	if n, ok := number(a); ok {
		m, ok := number(b)
		return ok && n.Cmp(m) == 0
	}
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, equal)
	case M:
		y, ok := b.(M)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			if w, ok := y[k]; !ok || !equal(v, w) {
				return false
			}
		}
		return true
	}
	switch b.(type) {
	case []any, M:
		return false
	}
	return a == b
}
