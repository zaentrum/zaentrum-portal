package flow

import (
	"slices"
	"strings"
)

// What a run that goes on where another failed has to know of the flow it goes
// on by, and of the one its values were made by: which values its steps need
// that come from before, and what those hold.

// ─── what they hold ──────────────────────────────────────────────────────────

// Held is what a value kept from an older run may hold: who answered an ask, and
// data that stays with those services.
type Held struct {
	Person   bool     `json:"person,omitempty"`
	Services []string `json:"services,omitempty"`
}

// Kept is that by the step whose answer it is: KeptStart is what started the
// run, and KeptRun what the run itself shows.
type Kept map[string]Held

const (
	KeptStart = "start"
	KeptRun   = ""
)

// into adds it to where data comes from.
func (k Kept) into(from map[origin]bool, id string) {
	if k[id].Person {
		from[origin{person: true}] = true
	}
	for _, name := range k[id].Services {
		from[origin{name: name, stays: true}] = true
	}
}

// Keeps is what the values of the steps in ids hold, and of what started the
// run, by the flow that made them: commands are its own as they were approved,
// and kept what it had itself from a run before. A step neither knows of may
// hold who answered.
func Keeps(d Definition, commands map[string]Command, kept Kept, ids []string) Kept {
	g := newGraph(d)
	known := g.known(commands)
	t := g.tracer(known, false).keeps(kept)
	out := Kept{}
	add := func(id string, from map[origin]bool) {
		var h Held
		for o := range from {
			data := known[o.name].Data
			switch {
			case o.person:
				h.Person = true
			case o.fact:
			case o.stays:
				h.Services = append(h.Services, o.name)
			case data == nil || slices.Contains(data, "person"):
				h.Services = append(h.Services, service(o.name))
			}
		}
		slices.Sort(h.Services)
		if h.Services = slices.Compact(h.Services); h.Person || len(h.Services) > 0 {
			out[id] = h
		}
	}
	add(KeptStart, t.start)
	for _, id := range ids {
		s, ok := g.at[id]
		h, before := kept[id]
		switch {
		case !ok && before:
			out[id] = h
		case !ok:
			out[id] = Held{Person: true}
		case s.step["kind"] == "each":
			from := t.of(edges{from: map[origin]bool{}, to: []node{{id, "item"}, {id, "results"}}})
			add(id, from.from)
		default:
			add(id, t.follow(node{id, ""}).from)
		}
	}
	if SaysWho(d, kept) {
		out[KeptRun] = Held{Person: true}
	}
	return out
}

// ─── what they need ──────────────────────────────────────────────────────────

// Needs says which values the steps of a flow need that come from before them.
type Needs struct{ g graph }

// NewNeeds reads a definition that is in order.
func NewNeeds(d Definition) *Needs { return &Needs{newGraph(d)} }

// Need is a value that a step names.
type Need struct {
	Step string // that names it
	Ref
	// Outer: it is from outside the steps the line is of, so what is around has
	// it or nobody does. Else it is of a step of the line, which has answered
	// with There, and else isn't there.
	Outer, There bool
}

// Name is the value as a text names it, without its braces.
func (r Ref) Name() string { return strings.Join(append([]string{r.Head}, r.Path...), ".") }

// Line are the values from before that a line of steps needs as it goes on: the
// flow's own, with no frame, the ones of an each, or those of the branch of that
// name. It goes on with the step at, which begins, or with inside after it, as
// that has all it was given. has says which steps have answered.
//
// Of a step of the line that has not: the value isn't there where the one that
// names it comes before that step does, on every way; and also where it comes
// before it on one, and never did where the flow runs from its start. What a
// script reads is not known.
func (n *Needs) Line(frame, branch, at string, inside bool, has func(id string) bool) (needs []Need) {
	g := &n.g
	l, starts := n.level(frame, branch)
	if l == nil {
		return nil
	}
	from := l.from(at, inside)
	// ways are the steps that are come to from those, never by the step without.
	type way struct {
		begun   bool // from where the flow begins, else from where it goes on
		without string
	}
	known := map[way]map[string]bool{}
	ways := func(w way) map[string]bool {
		if is, ok := known[w]; ok {
			return is
		}
		seeds := from
		if w.begun {
			seeds = starts
		}
		known[w] = l.ways(seeds, w.without)
		return known[w]
	}
	seen := map[string]bool{}
	add := func(need Need) {
		if key := need.Step + " " + need.Name(); !seen[key] {
			seen[key] = true
			needs = append(needs, need)
		}
	}
	on := func(id string) string { return n.on(l, id) }
	reads := func(x, reader string, v any, each string) {
		named(v, func(text string) {
			refs, _ := Pieces(text)
			for _, p := range refs {
				if p.Ref == nil || p.Ref.Head == "index" || p.Ref.Head == "run" {
					continue
				}
				need := Need{Step: reader, Ref: *p.Ref}
				first := ""
				if len(need.Path) > 0 {
					first = need.Path[0]
				}
				if need.Head == "item" {
					// Of a list in the line itself it is there once that begins.
					if on(each) == "" {
						need.Outer = true
						add(need)
					}
					continue
				}
				if _, ok := g.at[need.Head]; !ok {
					need.Outer = true // what started it, or a parameter
					add(need)
					continue
				}
				if first == "reason" || first == "index" {
					continue // that a step failed is no value one needs
				}
				y := on(need.Head)
				switch {
				case y == "":
					need.Outer = true
				case y == x:
					continue // its own, or of its own steps
				case x == "":
					// What an item gives, at its end.
					if need.There = has(need.Head); !need.There && ways(way{})[y] {
						continue
					}
				case !ways(way{without: y})[x]:
					continue // y answers before
				case has(need.Head):
					need.There = true
				case ways(way{without: x})[y] && ways(way{begun: true, without: y})[x]:
					continue // it may come before, and need not have in any run
				}
				add(need)
			}
		})
	}
	for _, id := range g.ids {
		x := on(id)
		if x == "" || !ways(way{})[x] {
			continue
		}
		s := g.at[id]
		if s.step["kind"] != "each" {
			reads(x, id, s.step, s.each)
			continue
		}
		reads(x, id, allBut(s.step, "gives"), s.each)
		reads(x, id, s.step["gives"], id)
	}
	if f, ok := g.at[frame]; ok && f.step["kind"] == "each" {
		reads("", frame, f.step["gives"], frame)
	}
	return needs
}

// Reaches says that such a line may still come to the step id, or to the one it
// stands in.
func (n *Needs) Reaches(frame, branch, at string, inside bool, id string) bool {
	l, _ := n.level(frame, branch)
	if _, ok := n.g.at[id]; l == nil || !ok {
		return false
	}
	return l.ways(l.from(at, inside), "")[n.on(l, id)]
}

// level are the steps of a line, and the ones it may begin with.
func (n *Needs) level(frame, branch string) (l *level, starts []string) {
	g := &n.g
	if frame == "" {
		for _, s := range g.starts {
			starts = append(starts, str(s.(M)["next"]))
		}
		return g.top, starts
	}
	of := g.at[frame].step
	if branch == "" {
		return g.inner[frame], []string{str(of["first"])}
	}
	for _, b := range items(of["branches"]) {
		if b := b.(M); b["name"] == branch {
			starts = []string{str(b["first"])}
		}
	}
	return g.inner[frame+"/"+branch], starts
}

// on is the step of the line that a step is, or stands in; "" for one outside it.
func (n *Needs) on(l *level, id string) string {
	for id != "" && n.g.at[id].level != l {
		id = n.g.at[id].level.frame
	}
	return id
}

// from are the steps a line goes on with that stands at one.
func (l *level) from(at string, inside bool) []string {
	if inside {
		return l.to[at]
	}
	return []string{at}
}

// ways are the steps that are come to from those, never by the step without.
func (l *level) ways(from []string, without string) map[string]bool {
	seen, todo := map[string]bool{}, slices.Clone(from)
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if x == without || seen[x] || !l.has[x] {
			continue
		}
		seen[x] = true
		todo = append(todo, l.to[x]...)
	}
	return seen
}

func allBut(m M, name string) M {
	out := M{}
	for k, v := range m {
		if k != name {
			out[k] = v
		}
	}
	return out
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
