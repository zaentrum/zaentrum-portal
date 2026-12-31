package script

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"unicode/utf8"

	"go.starlark.net/starlark"
)

// JSON as the language's values and back. A map keeps the order it is written
// in, so that the same text gives a script the same input each time.

// valueOf reads a text of JSON. A whole number stays one, whatever its size; any
// other is the nearest the language has. No text is None.
func valueOf(text []byte) (starlark.Value, error) {
	if len(text) == 0 {
		return starlark.None, nil
	}
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	v, err := next(dec)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func next(dec *json.Decoder) (starlark.Value, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, errors.New("no JSON")
	}
	switch x := token.(type) {
	case bool:
		return starlark.Bool(x), nil
	case string:
		return starlark.String(x), nil
	case json.Number:
		if !strings.ContainsAny(string(x), ".eE") {
			if n, ok := new(big.Int).SetString(string(x), 10); ok {
				return starlark.MakeBigInt(n), nil
			}
		}
		f, err := x.Float64()
		if err != nil {
			return nil, errors.New("a number too large")
		}
		return starlark.Float(f), nil
	case json.Delim:
		if x == '[' {
			var list []starlark.Value
			for dec.More() {
				v, err := next(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return starlark.NewList(list), err
		}
		dict := new(starlark.Dict)
		for dec.More() {
			name, err := next(dec)
			if err != nil {
				return nil, err
			}
			v, err := next(dec)
			if err != nil {
				return nil, err
			}
			if err := dict.SetKey(name, v); err != nil {
				return nil, err
			}
		}
		_, err := dec.Token()
		return dict, err
	}
	return starlark.None, nil
}

// jsonOf writes a value of the script as JSON: what is named by what, for the
// reason it can't be.
func jsonOf(v starlark.Value, what string) (json.RawMessage, error) {
	w := writer{what: what}
	if err := w.value(v, 0); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type writer struct {
	bytes.Buffer
	what string
}

func (w *writer) no(why string) error { return stopped(NotDeclared, w.what+": "+why) }

// value writes v, which stands in deep lists and maps.
func (w *writer) value(v starlark.Value, deep int) error {
	if w.Len() > mostGiven {
		return stopped(OverLimit, fmt.Sprintf("%s: more than %d", w.what, mostGiven))
	}
	switch v := v.(type) {
	case starlark.NoneType:
		w.WriteString("null")
	case starlark.Bool:
		fmt.Fprintf(w, "%t", bool(v))
	case starlark.Int:
		// Its digits cost more than their number.
		if n := v.BigInt().BitLen(); n > 4*mostGiven {
			return stopped(OverLimit, fmt.Sprintf("%s: more than %d", w.what, mostGiven))
		}
		w.WriteString(v.String())
	case starlark.Float:
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return w.no("no number")
		}
		text, err := json.Marshal(float64(v))
		if err != nil {
			return err
		}
		w.Write(text)
	case starlark.String:
		return w.text(string(v))
	case *starlark.List:
		return w.list(v, deep)
	case starlark.Tuple:
		return w.list(v, deep)
	case *starlark.Dict:
		if deep++; deep > mostDeep {
			return w.no(fmt.Sprintf("deeper than %d", mostDeep))
		}
		w.WriteByte('{')
		for i, item := range v.Items() {
			name, ok := starlark.AsString(item[0])
			if !ok {
				return w.no("a name of the type " + item[0].Type())
			}
			if i > 0 {
				w.WriteByte(',')
			}
			if err := w.text(name); err != nil {
				return err
			}
			w.WriteByte(':')
			if err := w.value(item[1], deep); err != nil {
				return err
			}
		}
		w.WriteByte('}')
	default:
		return w.no(v.Type())
	}
	if w.Len() > mostGiven {
		return stopped(OverLimit, fmt.Sprintf("%s: more than %d", w.what, mostGiven))
	}
	return nil
}

func (w *writer) list(v starlark.Indexable, deep int) error {
	if deep++; deep > mostDeep {
		return w.no(fmt.Sprintf("deeper than %d", mostDeep))
	}
	w.WriteByte('[')
	for i := range v.Len() {
		if i > 0 {
			w.WriteByte(',')
		}
		if err := w.value(v.Index(i), deep); err != nil {
			return err
		}
	}
	w.WriteByte(']')
	return nil
}

func (w *writer) text(s string) error {
	if len(s) > mostGiven {
		return stopped(OverLimit, fmt.Sprintf("%s: more than %d", w.what, mostGiven))
	}
	if !utf8.ValidString(s) {
		return w.no("a text that isn't one")
	}
	text, err := encode(s)
	w.Write(text)
	return err
}

// sortedByName is a map in the order of its names, which are texts: two asks
// with the same inputs are the same text.
func sortedByName(d *starlark.Dict) *starlark.Dict {
	items := d.Items()
	slices.SortFunc(items, func(a, b starlark.Tuple) int {
		return strings.Compare(string(a[0].(starlark.String)), string(b[0].(starlark.String)))
	})
	out := starlark.NewDict(len(items))
	for _, item := range items {
		_ = out.SetKey(item[0], item[1])
	}
	return out
}
