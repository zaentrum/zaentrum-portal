package flow

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// What changed between two (section The routes): a line for every path the hash
// covers that differs. It is read from the same pruned definition the hash is
// taken of, by one walk over the table Every field; there is no list of what is
// worth showing.

// Change is one line. Kind is changed, new, gone, order or script; a path ends at
// a value, at a list of plain values, or at a list or a map that is empty, and
// what stands in a list is named by its id or its name. (The kind command is no
// path of a definition: it is read from the commands' declarations.)
type Change struct {
	Path  string
	Kind  string
	Old   any
	New   any
	Lines []ScriptLine // of a script: every line, went, came or stayed
}

// ScriptLine is a line of a script that changed.
type ScriptLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// MarshalJSON leaves old out of a line that is new and new out of one that is
// gone, and keeps a value that is null.
func (c Change) MarshalJSON() ([]byte, error) {
	out := M{"path": c.Path, "kind": c.Kind}
	if c.Kind != "new" {
		out["old"] = c.Old
	}
	if c.Kind != "gone" {
		out["new"] = c.New
	}
	if c.Kind == "script" {
		out["lines"] = c.Lines
	}
	return json.Marshal(out)
}

// Changes is what differs from older to newer, both as Parse or Decode gave
// them; older may be nil, then every path is new. The lines stand in the order of
// the code.
func Changes(older, newer Definition) []Change {
	a := M{}
	if older != nil {
		a = meaning(older)
	}
	d := &differ{out: []Change{}}
	d.object("flow", "", a, meaning(newer))
	return d.out
}

type differ struct{ out []Change }

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "/" + name
}

// object compares the fields of two entries of a type.
func (d *differ) object(typ, path string, a, b M) {
	for _, f := range shape[typ] {
		x, inA := a[f.name]
		y, inB := b[f.name]
		if !inA && !inB {
			continue
		}
		d.value(f, typ, join(path, f.name), x, inA, y, inB)
	}
}

// value compares what a field holds on each side, where it is there.
func (d *differ) value(f field, typ, path string, a any, inA bool, b any, inB bool) {
	what, _, _ := strings.Cut(f.how, ":")
	of, name, _ := listOf(f.how) // the type of an object or of a list's entries
	// Whether a side goes further down: a path ends at a value, at a list of
	// plain values and at a list or a map that is empty.
	deep := func(v any) bool {
		switch x := v.(type) {
		case M:
			return len(x) > 0
		case []any:
			return what == "list" && len(x) > 0
		}
		return false
	}
	switch {
	case inA && inB && !deep(a) && !deep(b):
		if !reflect.DeepEqual(a, b) {
			if typ == "step" && f.name == "code" {
				d.script(path, a, b)
				return
			}
			d.out = append(d.out, Change{Path: path, Kind: "changed", Old: a, New: b})
		}
		return
	case inA && !inB && !deep(a):
		d.out = append(d.out, Change{Path: path, Kind: "gone", Old: a})
		return
	case inB && !inA && !deep(b):
		d.out = append(d.out, Change{Path: path, Kind: "new", New: b})
		return
	case inA && inB && deep(a) != deep(b):
		// An empty list or map on one side and one that holds something on the
		// other: the one goes, and what the other holds comes.
		if !deep(a) {
			d.out = append(d.out, Change{Path: path, Kind: "gone", Old: a})
			a = nil
		} else {
			d.out = append(d.out, Change{Path: path, Kind: "new", New: b})
			b = nil
		}
	}
	switch what {
	case "object":
		x, _ := a.(M)
		y, _ := b.(M)
		d.object(of, path, x, y)
	case "map", "layout":
		x, _ := a.(M)
		y, _ := b.(M)
		names := sorted(x)
		for k := range y {
			if _, ok := x[k]; !ok {
				names = append(names, k)
			}
		}
		slices.Sort(names)
		for _, k := range names {
			v, inX := x[k]
			w, inY := y[k]
			d.value(field{name: k, how: "scalar"}, "map", path+"/"+seg(k), v, inX, w, inY)
		}
	case "list":
		d.list(of, name, path, items(a), items(b))
	}
}

// list compares two lists of named entries: an entry is the one of its name.
func (d *differ) list(typ, name, path string, a, b []any) {
	byName := func(l []any) (map[string]M, []string) {
		m, order := map[string]M{}, []string{}
		for _, x := range l {
			e := x.(M)
			k := str(e[name])
			m[k] = e
			order = append(order, k)
		}
		return m, order
	}
	x, first := byName(a)
	y, then := byName(b)
	common := func(order []string, other map[string]M) []any {
		out := []any{}
		for _, k := range order {
			if _, ok := other[k]; ok {
				out = append(out, k)
			}
		}
		return out
	}
	// A line for the order wherever a kept or a new entry stands elsewhere than
	// behind those that were there: without one, a new entry put first would read
	// as one put last.
	plain := common(first, y)
	for _, k := range then {
		if _, ok := x[k]; !ok {
			plain = append(plain, k)
		}
	}
	listed := func(order []string) []any {
		out := make([]any, len(order))
		for i, k := range order {
			out[i] = k
		}
		return out
	}
	if is := listed(then); !reflect.DeepEqual(plain, is) {
		d.out = append(d.out, Change{Path: path, Kind: "order", Old: listed(first), New: is})
	}
	// The newer order, each entry that is gone after the one it stood behind.
	after := map[string][]string{}
	last := ""
	for _, k := range first {
		if _, ok := y[k]; ok {
			last = k
		} else {
			after[last] = append(after[last], k)
		}
	}
	all := slices.Clone(after[""])
	for _, k := range then {
		all = append(append(all, k), after[k]...)
	}
	for _, k := range all {
		d.object(typ, path+"/"+seg(k), x[k], y[k])
	}
}

// mostCompared bounds the comparing of two scripts line by line; beyond it every
// line that differs went and came.
const mostCompared = 4 << 20

func (d *differ) script(path string, a, b any) {
	x, y := str(a), str(b)
	was, is := x, y
	if strings.HasSuffix(x, "\n") && strings.HasSuffix(y, "\n") {
		was, is = strings.TrimSuffix(x, "\n"), strings.TrimSuffix(y, "\n")
	}
	d.out = append(d.out, Change{Path: path, Kind: "script", Old: a, New: b,
		Lines: lineDiff(strings.Split(was, "\n"), strings.Split(is, "\n"))})
}

// lineDiff is the lines of both, by their longest common subsequence.
func lineDiff(a, b []string) []ScriptLine {
	out := []ScriptLine{}
	add := func(kind string, lines ...string) {
		for _, l := range lines {
			out = append(out, ScriptLine{kind, l})
		}
	}
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	add("stayed", a[:head]...)
	x, y := a[head:len(a)-tail], b[head:len(b)-tail]
	if len(x)*len(y) > mostCompared {
		add("went", x...)
		add("came", y...)
	} else {
		// long[i][j]: the common lines of x from i and y from j.
		long := make([][]int32, len(x)+1)
		for i := range long {
			long[i] = make([]int32, len(y)+1)
		}
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					long[i][j] = long[i+1][j+1] + 1
				} else {
					long[i][j] = max(long[i+1][j], long[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) || j < len(y) {
			switch {
			case i < len(x) && j < len(y) && x[i] == y[j]:
				add("stayed", x[i])
				i, j = i+1, j+1
			case i < len(x) && (j == len(y) || long[i+1][j] >= long[i][j+1]):
				add("went", x[i])
				i++
			default:
				add("came", y[j])
				j++
			}
		}
	}
	add("stayed", a[len(a)-tail:]...)
	return out
}
