package flow

import (
	"encoding/json"
	"reflect"
	"testing"
)

// A value written out for an input of another automation is held to its type,
// choices and range. testdata/written.json is this repository's, and the check
// in the browser is held to it too.
func TestWrittenValuesAreHeldToTheInput(t *testing.T) {
	var c struct {
		Installation Installation `json:"installation"`
		Typed        string       `json:"typed"`
		Problems     [][3]any     `json:"problems"`
	}
	if err := json.Unmarshal(readFile(t, "testdata/written.json"), &c); err != nil {
		t.Fatal(err)
	}
	d, lines, err := Parse(c.Typed)
	if err != nil {
		t.Fatal(err)
	}
	got := [][3]any{}
	for _, f := range Locate(Check(d, &c.Installation), lines) {
		got = append(got, [3]any{float64(f.Line), f.Path, f.Code})
	}
	if !reflect.DeepEqual(got, c.Problems) {
		t.Errorf("got\n%v\nwant\n%v", got, c.Problems)
	}
}
