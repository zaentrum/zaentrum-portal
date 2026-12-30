package flow

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// What a flow is held to of the facts an installation offers, and what is read
// of a fact's schema.

const factSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$defs": {
    "identity": {"type": "object", "properties": {"itemId": {"type": "string"}, "extraId": {"type": ["string", "null"]}}},
    "state": {"type": "string", "enum": ["done", "failed"]}
  },
  "type": "object",
  "allOf": [{"$ref": "#/$defs/identity"}],
  "properties": {
    "state": {"$ref": "#/$defs/state"},
    "attempt": {"type": "integer"},
    "share": {"type": "number"},
    "forced": {"type": "boolean"},
    "reasons": {"type": "array", "items": {"enum": ["video", "audio"]}},
    "source": {"const": "scan"},
    "original": {"type": "object", "properties": {"path": {"type": "string"}, "size": {"type": "integer"}}},
    "labels": {"type": "object", "additionalProperties": {"type": "string"}},
    "extra": {"type": "object"},
    "more": {},
    "a.b": {"type": "string"}
  },
  "if": {"properties": {"state": {"const": "failed"}}},
  "then": {"properties": {"why": {"type": "string", "enum": ["no"]}}}
}`

func TestASchemaIsReadForItsFields(t *testing.T) {
	got, ok := ReadSchema([]byte(factSchema))
	if !ok {
		t.Fatal("no schema")
	}
	want := Schema{
		Fields: []Field{
			{Path: "attempt", Type: "int"},
			{Path: "extra", Type: "map"},
			{Path: "extraId", Type: "string"},
			{Path: "forced", Type: "bool"},
			{Path: "itemId", Type: "string"},
			{Path: "labels", Type: "map"},
			{Path: "more", Type: "any"},
			{Path: "original.path", Type: "string"},
			{Path: "original.size", Type: "int"},
			{Path: "reasons", Type: "list", Values: []any{"video", "audio"}},
			{Path: "share", Type: "number"},
			{Path: "source", Type: "string", Values: []any{"scan"}},
			{Path: "state", Type: "string", Values: []any{"done", "failed"}},
			// Said under a condition: the field is there, and its values are
			// not those of every fact.
			{Path: "why", Type: "string"},
		},
		Open:     []string{"extra", "labels", "more"},
		Complete: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestASchemaThatCannotBeFollowedCallsNoFieldUnknown(t *testing.T) {
	for name, schema := range map[string]string{
		"another document":  `{"properties":{"a":{"type":"string"}},"allOf":[{"$ref":"envelope.schema.json"}]}`,
		"a place not there": `{"properties":{"a":{"type":"string"}},"$ref":"#/$defs/gone"}`,
		"a dynamic one":     `{"properties":{"a":{"type":"string"}},"$dynamicRef":"#x"}`,
		"round and round":   `{"$defs":{"x":{"$ref":"#/$defs/x"}},"$ref":"#/$defs/x","properties":{"a":{"type":"string"}}}`,
		"no field at all":   `{"type":"object"}`,
	} {
		got, ok := ReadSchema([]byte(schema))
		if !ok || got.Complete {
			t.Errorf("%s: complete %v, a schema %v", name, got.Complete, ok)
		}
		if name != "no field at all" && (len(got.Fields) != 1 || got.Fields[0].Path != "a") {
			t.Errorf("%s: the fields that were found: %+v", name, got.Fields)
		}
	}
	for _, none := range []string{"", "[]", "null", `"x"`, "{"} {
		if _, ok := ReadSchema([]byte(none)); ok {
			t.Errorf("%q is taken for a schema", none)
		}
	}
}

// Of a schema that goes on and on a part is read, and no field is said to be
// missing by it.
func TestALargeSchemaIsReadInPart(t *testing.T) {
	of := func(objects int) Schema {
		p := make([]string, objects)
		for i := range p {
			p[i] = fmt.Sprintf(`"a%d":{"type":"object"}`, i)
		}
		s, ok := ReadSchema([]byte(`{"type":"object","properties":{` + strings.Join(p, ",") + `}}`))
		if !ok {
			t.Fatal("no schema")
		}
		return s
	}
	if s := of(mostSchemaNodes - 1); !s.Complete || len(s.Fields) != mostSchemaNodes-1 {
		t.Errorf("the most: whole %v, %d fields", s.Complete, len(s.Fields))
	}
	if s := of(mostSchemaNodes + 100); s.Complete {
		t.Errorf("past the most: whole, with %d fields", len(s.Fields))
	}
}

// factFlow starts by a fact and waits for another, each with a where.
func factFlow(startFact, startKey, waitFact, waitKey string) string {
	return "flow: 1\ntitle: x\nstarts:\n  - id: f\n    kind: fact\n    fact: " + startFact + "\n    where:\n      \"" + startKey + "\": x\n    next: w\n" +
		"steps:\n  - id: w\n    kind: wait\n    fact: " + waitFact + "\n    where:\n      \"" + waitKey + "\": [y, z]\n"
}

func offering() Installation {
	return Installation{Facts: map[string]Fact{
		"catalog.step.ended":   {Data: []string{"title"}, Fields: map[string]bool{"state": true, "original.path": true, "labels": true}, Open: []string{"labels"}},
		"catalog.item.removed": {},
	}}
}

func TestFactsAndTheirFieldsAreHeldToTheInstallation(t *testing.T) {
	inst := offering()
	for _, c := range []struct {
		name, start, startKey, wait, waitKey string
		want                                 []Problem
	}{
		{"offered", "catalog.step.ended", "state", "catalog.step.ended", "original.path", nil},
		{"under a map", "catalog.step.ended", "labels.de", "catalog.step.ended", "labels", nil},
		{"no schema", "catalog.item.removed", "anything", "catalog.item.removed", "at.all", nil},
		{"facts nobody offers", "catalog.gone", "state", "other.gone", "state",
			[]Problem{{"starts/f/fact", "not-offered"}, {"steps/w/fact", "not-offered"}}},
		{"fields it doesn't have", "catalog.step.ended", "stat", "catalog.step.ended", "original",
			[]Problem{{"starts/f/where/stat", "not-offered"}, {"steps/w/where/original", "not-offered"}}},
		{"under no map", "catalog.step.ended", "state.x", "catalog.step.ended", "labelsx",
			[]Problem{{"starts/f/where/state.x", "not-offered"}, {"steps/w/where/labelsx", "not-offered"}}},
		{"no path", "catalog.step.ended", "a..b", "catalog.item.removed", ".a",
			[]Problem{{"starts/f/where/a..b", "form"}, {"steps/w/where/.a", "form"}}},
	} {
		got := problems(t, factFlow(c.start, c.startKey, c.wait, c.waitKey), &inst, "not-offered", "form")
		if !slices.Equal(got, c.want) && len(got)+len(c.want) > 0 {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
	gone := factFlow("catalog.gone", "state", "catalog.step.ended", "nothing")
	// A service that may offer it didn't answer; the fields of one that is
	// offered are held all the same.
	unsure := offering()
	unsure.FactsUnsure = true
	want := []Problem{{"steps/w/where/nothing", "not-offered"}}
	if got := problems(t, gone, &unsure, "not-offered"); !slices.Equal(got, want) {
		t.Errorf("unsure: got %v", got)
	}
	for _, lists := range []*Installation{nil, {}} {
		if got := problems(t, gone, lists, "not-offered"); len(got) != 0 {
			t.Errorf("without the list: got %v", got)
		}
		if got := problems(t, factFlow("catalog.gone", "a..b", "catalog.gone", "a"), lists, "form"); len(got) != 1 {
			t.Errorf("a path's form is no matter of a list: got %v", got)
		}
	}
}

// What is made of the fact that started a run, or of one a wait was met by,
// holds what that fact is declared to hold.
func TestAFactHoldsWhatItDeclares(t *testing.T) {
	inst := Installation{Facts: map[string]Fact{
		"catalog.one.thing": {Data: []string{"log"}},
		"other.one.thing":   {Data: []string{"person"}},
		"catalog.no.data":   {},
	}}
	asks := func(start, wait, question string) []string {
		d, _, err := Parse("flow: 1\ntitle: x\nstarts:\n  - id: f\n    kind: fact\n    fact: " + start + "\n    next: w\n" +
			"steps:\n  - id: w\n    kind: wait\n    fact: " + wait + "\n    next: m\n  - id: m\n    kind: model\n    question: \"" + question + "\"\n")
		if err != nil {
			t.Fatal(err)
		}
		return MayDo(d, &inst).Sends
	}
	for _, c := range []struct {
		start, wait, question string
		want                  []string
	}{
		{"catalog.one.thing", "other.one.thing", "{start.x}", []string{"log"}},
		{"catalog.one.thing", "other.one.thing", "{w.x}", []string{"person"}},
		{"other.one.thing", "catalog.no.data", "{start.x} {w.x}", []string{"person"}},
		// The names of a fact say nothing of what it holds: its declaration does.
		{"catalog.no.data", "catalog.no.data", "{start.x} {w.x}", []string{}},
		// Where nothing declares it, one of the catalog's holds a title and its file.
		{"catalog.not.offered", "other.not.offered", "{start.x} {w.x}", []string{"file", "title"}},
	} {
		if got := asks(c.start, c.wait, c.question); !slices.Equal(got, c.want) && len(got)+len(c.want) > 0 {
			t.Errorf("%s then %s asked %s: sends %v, want %v", c.start, c.wait, c.question, got, c.want)
		}
	}
}
