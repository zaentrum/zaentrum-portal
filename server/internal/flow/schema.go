package flow

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// What a fact's schema says of its fields (section Automations from a terminal,
// facts[].schema). The schema is one JSON Schema document: a reference in it is
// followed where it names a place of the document itself, "#/…", and no other.

// Field is a path a fact's body has, with names with dots, as where names it.
type Field struct {
	Path string `json:"path"`
	// Type is string, int, number, bool, list, map (any names under it) or any.
	Type string `json:"type"`
	// Values are those the schema names, where it names them.
	Values []any `json:"values,omitempty"`
}

// Schema is what a fact's schema says of its body.
type Schema struct {
	Fields []Field // by their paths
	// Open are the paths under which any name may stand, "" for the body.
	Open []string
	// Complete: every part of the schema could be read. Where it isn't, no
	// path can be said to be missing.
	Complete bool
	// Example is the body the schema brings as one, the first of examples, nil
	// where it brings none, or a large one.
	Example json.RawMessage
}

// mostExample is how large an example is at most, in bytes.
const mostExample = 8 << 10

// exampleOf is the example at the root of a schema.
func exampleOf(root M) json.RawMessage {
	is := root["example"]
	if list := items(root["examples"]); len(list) > 0 {
		is = list[0]
	}
	if _, object := is.(M); !object {
		return nil
	}
	if text, err := json.Marshal(is); err == nil && len(text) <= mostExample {
		return text
	}
	return nil
}

// What is read of one schema at most, so that no document makes the reading go
// on and on.
const (
	mostSchemaNodes = 4_000
	mostSchemaDepth = 12
)

type schemaRead struct {
	root  M
	found map[string]*Field
	open  map[string]bool
	whole bool
	nodes int
}

// ReadSchema reads a fact's schema, and answers false where raw is no JSON
// object.
func ReadSchema(raw []byte) (Schema, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var root M
	if dec.Decode(&root) != nil || root == nil {
		return Schema{}, false
	}
	r := &schemaRead{root: root, found: map[string]*Field{}, open: map[string]bool{}, whole: true}
	r.node(root, "", 0, true)
	out := Schema{Fields: []Field{}, Open: []string{}, Example: exampleOf(root)}
	for _, f := range r.found {
		if f.Type == "" {
			f.Type = "any"
		}
		out.Fields = append(out.Fields, *f)
	}
	slices.SortFunc(out.Fields, func(a, b Field) int { return strings.Compare(a.Path, b.Path) })
	for path := range r.open {
		out.Open = append(out.Open, path)
	}
	slices.Sort(out.Open)
	// A schema that names no field says nothing of them.
	out.Complete = r.whole && len(out.Fields) > 0
	return out, true
}

// node reads what one schema says at prefix. names: what it says of values
// counts; under a condition it narrows them and does not.
func (r *schemaRead) node(x any, prefix string, depth int, names bool) {
	n, ok := x.(M)
	if !ok {
		return
	}
	if r.nodes++; r.nodes > mostSchemaNodes || depth > mostSchemaDepth {
		r.whole = false
		return
	}
	for _, k := range []string{"$dynamicRef", "$recursiveRef"} {
		if _, ok := n[k]; ok {
			r.whole = false
		}
	}
	if ref, ok := n["$ref"]; ok {
		if target, ok := r.resolve(ref); ok {
			r.node(target, prefix, depth+1, names)
		} else {
			r.whole = false
		}
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf"} {
		for _, part := range items(n[k]) {
			r.node(part, prefix, depth+1, names)
		}
	}
	for _, k := range []string{"then", "else"} {
		r.node(n[k], prefix, depth+1, false)
	}
	if _, ok := n["patternProperties"]; ok {
		r.open[strings.TrimSuffix(prefix, ".")] = true
	}
	// A map: names the schema does not list, with what their values are.
	if _, ok := n["additionalProperties"].(M); ok {
		r.open[strings.TrimSuffix(prefix, ".")] = true
	}
	properties, _ := n["properties"].(M)
	for _, name := range sorted(properties) {
		// A name with a dot in it can't be named by a path.
		if name != "" && !strings.Contains(name, ".") {
			r.property(properties[name], prefix+name, depth+1, names)
		}
	}
}

// property reads one field: a path of its own, or, of an object with fields of
// its own, the paths under it.
func (r *schemaRead) property(x any, path string, depth int, names bool) {
	n, _ := x.(M)
	if n == nil {
		r.field(path, "", nil)
		r.open[path] = true
		return
	}
	before := len(r.found)
	typ, values := r.shape(n, depth)
	r.node(n, path+".", depth, names)
	if !names {
		values = nil
	}
	under := len(r.found) > before
	switch {
	case typ == "object" && (under || r.hasUnder(path)):
		// Its fields are the paths.
		return
	case typ == "object":
		r.open[path] = true
		typ = "map"
	case typ == "":
		r.open[path] = true
	}
	r.field(path, typ, values)
}

func (r *schemaRead) hasUnder(path string) bool {
	for other := range r.found {
		if strings.HasPrefix(other, path+".") {
			return true
		}
	}
	return false
}

func (r *schemaRead) field(path, typ string, values []any) {
	f := r.found[path]
	if f == nil {
		f = &Field{Path: path}
		r.found[path] = f
	}
	if f.Type == "" {
		f.Type = typ
	}
	if f.Values == nil {
		f.Values = values
	}
}

// shape is the type a property's schema says, and the values it names, through
// its own references.
func (r *schemaRead) shape(n M, depth int) (typ string, values []any) {
	for i := depth; i <= mostSchemaDepth; i++ {
		switch t := n["type"].(type) {
		case string:
			typ = t
		case []any:
			for _, x := range t {
				if s := str(x); s != "null" && typ == "" {
					typ = s
				}
			}
		}
		if list, ok := n["enum"].([]any); ok {
			values = scalars(list)
		}
		if c, ok := n["const"]; ok {
			values = scalars([]any{c})
		}
		target, ok := r.resolve(n["$ref"])
		next, isObject := target.(M)
		if typ != "" || values != nil || !ok || !isObject {
			break
		}
		n = next
	}
	switch {
	case typ == "integer":
		typ = "int"
	case typ == "boolean":
		typ = "bool"
	case typ == "array":
		typ = "list"
		if entry, ok := n["items"].(M); ok && values == nil {
			_, values = r.shape(entry, depth+1)
		}
	case typ == "null":
		typ = ""
	case typ == "" && len(values) > 0:
		switch values[0].(type) {
		case string:
			typ = "string"
		case bool:
			typ = "bool"
		default:
			typ = "number"
		}
	}
	if typ == "" {
		if _, ok := n["properties"]; ok {
			typ = "object"
		}
	}
	return typ, values
}

// scalars are the values of a list that where can name: nil where it has none.
func scalars(list []any) []any {
	var out []any
	for _, v := range list {
		switch v.(type) {
		case string, bool, float64:
			out = append(out, v)
		}
	}
	return out
}

// resolve is what a reference names in the document, and false where it names
// another, or nothing.
func (r *schemaRead) resolve(ref any) (any, bool) {
	s, ok := ref.(string)
	if !ok || s != "#" && !strings.HasPrefix(s, "#/") {
		return nil, false
	}
	var at any = r.root
	for _, part := range strings.Split(strings.TrimPrefix(strings.TrimPrefix(s, "#"), "/"), "/") {
		if part == "" {
			continue
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch x := at.(type) {
		case M:
			at, ok = x[part]
		case []any:
			i, err := strconv.Atoi(part)
			ok = err == nil && i >= 0 && i < len(x)
			if ok {
				at = x[i]
			}
		default:
			ok = false
		}
		if !ok {
			return nil, false
		}
	}
	return at, true
}
