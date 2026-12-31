package flow

import (
	"slices"
	"strings"
)

// Read is a value a step names that comes from before it: what an earlier step
// answered, what started the run, or a parameter.
type Read struct {
	Step string // that names it
	Ref
}

// Name is the value as a text names it, without its braces.
func (r Ref) Name() string { return strings.Join(append([]string{r.Head}, r.Path...), ".") }

// From are the values that the steps read which may run from a step of the top
// level on, where none of those steps gives them: they have to be there before.
// Again are all those steps, the ones in their frames too. What a script reads
// is not known, nor is an item of the list it runs for.
func From(d Definition, step string) (reads []Read, again map[string]bool) {
	g := newGraph(d)
	top := reached(g.top, []string{step})
	again = map[string]bool{}
	for _, id := range g.ids {
		at := id
		for g.at[at].level.frame != "" {
			at = g.at[at].level.frame
		}
		again[id] = top[at]
	}
	for _, id := range g.ids {
		if !again[id] {
			continue
		}
		seen := map[string]bool{}
		named(g.at[id].step, func(text string) {
			pieces, _ := Pieces(text)
			for _, p := range pieces {
				if p.Ref == nil || again[p.Ref.Head] || seen[p.Ref.Name()] || slices.Contains([]string{"item", "index", "run"}, p.Ref.Head) {
					continue
				}
				seen[p.Ref.Name()] = true
				reads = append(reads, Read{id, *p.Ref})
			}
		})
	}
	return reads, again
}

// named gives each text of a step that may name a value to fn, but those of the
// steps inside it.
func named(v any, fn func(string)) {
	switch v := v.(type) {
	case string:
		fn(v)
	case []any:
		for _, x := range v {
			named(x, fn)
		}
	case M:
		for _, name := range sorted(v) {
			if !slices.Contains([]string{"steps", "branches", "code"}, name) {
				named(v[name], fn)
			}
		}
	}
}
