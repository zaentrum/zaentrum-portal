// Package flow is an automation's definition and its code (section Automations
// of the specification, R.C45): the reader and the writer of the code, the
// check for problems and hints, the hash of the meaning (R.C32), what a flow
// may do (R.C30) and what changed between two definitions.
//
// The code is a strict part of YAML that no library reads. What the code holds
// and in which order stands in shape.json, the table Every field as data, and
// the signs that are not seen in signs.json. Both, and the texts this package is
// held to, are copies from zaentrum/schemas, automations/v1 (testdata/pinned
// names the commit). A reader in another language holds to the same texts.
//
// Nothing in the running service calls this package yet.
package flow

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// M is a map of a definition.
type M = map[string]any

// Definition is an automation's definition as data: maps, lists, texts, numbers
// (float64), booleans and nil, as encoding/json makes them. Its fields are
// those of the table Every field; "notes" holds the remarks, by the path of the
// entry each stands with.
type Definition = M

// Lines holds, by path, the line of the code an entry stands at.
type Lines map[string]int

// Near is the line of path, or of the closest entry it is part of, and 0 where
// there is none.
func (l Lines) Near(path string) int {
	for path != "" && l[path] == 0 {
		path = path[:max(strings.LastIndex(path, "/"), 0)]
	}
	return l[path]
}

//go:embed shape.json
var shapeJSON []byte

// field is one field of the form: its name, how it is written, the form of its
// value, the kinds that take it ("" every one) and the kinds that need it ("*"
// every one).
type field struct{ name, how, form, takes, needs string }

// shape is the table Every field: the fields of each type in the order they are
// written.
var shape = loadShape(shapeJSON)

func loadShape(data []byte) map[string][]field {
	var rows map[string][][5]string
	if err := json.Unmarshal(data, &rows); err != nil {
		panic(fmt.Sprintf("flow: shape.json: %v", err))
	}
	out := map[string][]field{}
	for typ, list := range rows {
		for _, r := range list {
			out[typ] = append(out[typ], field{r[0], r[1], r[2], r[3], r[4]})
		}
	}
	return out
}

// listOf reads how a list of named entries is written, "list:<type>:<name>:<rule>":
// the type of its entries, the field that names them and the rule the name is
// held to.
func listOf(how string) (typ, name, rule string) {
	k := append(strings.Split(how, ":"), "", "", "")
	return k[1], k[2], k[3]
}

// seg is a name as a part of a path.
func seg(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1") }

func items(v any) []any { l, _ := v.([]any); return l }
func str(v any) string  { s, _ := v.(string); return s }

// sorted are the names of a map in their order.
func sorted[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// StepCount is how many steps a definition has, with those that stand in
// others; its starts are none.
func StepCount(d Definition) int { return len(stepIDs(d)) - len(items(d["starts"])) }

// stepIDs are the ids of a definition in the order of its code: the starts,
// then the steps with what stands in them.
func stepIDs(d Definition) []string {
	ids := []string{}
	for _, s := range items(d["starts"]) {
		ids = append(ids, s.(M)["id"].(string))
	}
	var walk func(v any)
	walk = func(v any) {
		for _, s := range items(v) {
			s := s.(M)
			ids = append(ids, s["id"].(string))
			walk(s["steps"])
			for _, b := range items(s["branches"]) {
				walk(b.(M)["steps"])
			}
		}
	}
	walk(d["steps"])
	return ids
}
