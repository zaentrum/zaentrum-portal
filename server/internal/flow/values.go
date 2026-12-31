package flow

import (
	"slices"
	"strings"
)

// The flow as a graph of its steps: which answer a step can read, and where the
// data in a value comes from.

// level is the steps that stand side by side: of the flow, of an each or of a
// branch.
type level struct {
	ids   []string
	has   map[string]bool
	to    map[string][]string // the exits of each
	frame string              // the step they stand in, "" for the flow's own
}

type spot struct {
	step  M
	level *level
	each  string // the closest each it stands in
}

// place is where a value is read from: a step of a level, or, with no step, after
// all of it.
type place struct {
	level *level
	at    string
	self  bool // the step reads its own answer, as its progress does
}

// parsed is what a text names, and false where a brace stands alone.
type parsed struct {
	refs []ref
	ok   bool
}

// graph is a flow's steps by id, with the levels they stand in.
type graph struct {
	ids     []string // of the steps, in the order of the code
	at      map[string]spot
	inner   map[string]*level // of an each by its id, of a branch by id/name
	top     *level
	starts  []any
	after   map[string]map[string]bool // what is reached after a step
	texts   map[string]map[string]bool // of a model step: the parts it writes
	parsed  map[string]parsed          // the values each text names
	models  bool                       // the flow has a step that asks a model
	count   int
	deepest int
}

func newGraph(d Definition) graph {
	g := graph{at: map[string]spot{}, inner: map[string]*level{}, after: map[string]map[string]bool{},
		texts: map[string]map[string]bool{}, parsed: map[string]parsed{}, starts: items(d["starts"])}
	g.top = g.lay(items(d["steps"]), "", "", 0)
	return g
}

func exits(s M) []string {
	l := []string{}
	for _, e := range []string{"next", "yes", "no", "otherwise", "late", "failed"} {
		if isText(s[e]) {
			l = append(l, str(s[e]))
		}
	}
	for _, c := range items(s["cases"]) {
		if n := c.(M)["next"]; isText(n) {
			l = append(l, str(n))
		}
	}
	return l
}

// lay sets the steps of a level and of every frame in it.
func (g *graph) lay(steps []any, frame, each string, deep int) *level {
	l := &level{has: map[string]bool{}, to: map[string][]string{}, frame: frame}
	for _, s := range steps {
		id := str(s.(M)["id"])
		l.ids = append(l.ids, id)
		l.has[id] = true
	}
	g.deepest = max(g.deepest, deep)
	for _, x := range steps {
		s := x.(M)
		id := str(s["id"])
		g.count++
		g.ids = append(g.ids, id)
		g.at[id] = spot{s, l, each}
		if s["kind"] == "model" {
			g.models = true
			g.texts[id] = map[string]bool{}
			for _, a := range items(s["answer"]) {
				if part := a.(M); part["type"] == "text" {
					g.texts[id][str(part["name"])] = true
				}
			}
		}
		l.to[id] = exits(s)
		within := each
		if s["kind"] == "each" {
			within = id
		}
		if _, ok := s["steps"]; ok {
			g.inner[id] = g.lay(items(s["steps"]), id, within, deep+1)
		}
		for _, b := range items(s["branches"]) {
			g.inner[id+"/"+str(b.(M)["name"])] = g.lay(items(b.(M)["steps"]), id, within, deep+1)
		}
	}
	return l
}

// reached are the steps of a level that the exits lead to from those of from,
// these among them.
func reached(l *level, from []string) map[string]bool {
	seen, todo := map[string]bool{}, slices.Clone(from)
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[x] || !l.has[x] {
			continue
		}
		seen[x] = true
		todo = append(todo, l.to[x]...)
	}
	return seen
}

// places are where the step id reads its values from: itself and the frames it
// stands in.
func (g *graph) places(id string) []place {
	out := []place{}
	for x := id; x != ""; x = g.at[x].level.frame {
		out = append(out, place{level: g.at[x].level, at: x})
	}
	return out
}

// unread says why the answer of the step y can't be read from here: "later",
// "inside", or "" where it can. It goes from y outwards to the first level the
// reader stands in too.
func (g *graph) unread(y string, here []place) string {
	named := y
	for {
		for _, p := range here {
			if p.level != g.at[y].level {
				continue
			}
			switch {
			case p.at == "":
			case y != named && p.at == y:
				// Both stand in this frame, and not on one level of it: a branch
				// beside, which is never before.
				return "later"
			default:
				if g.after[y] == nil {
					g.after[y] = reached(p.level, p.level.to[y])
				}
				if !g.after[y][p.at] {
					return "later"
				}
			}
			return ""
		}
		f := g.at[y].level.frame
		if g.at[f].step["kind"] == "each" {
			return "inside"
		}
		y = f
	}
}

// origin is where data comes from: a command's answer, or, with fact, something
// that was said without being asked, by a fact or a decision point's question,
// or, with person, the name of the admin who answered, or, with stays, a service
// whose data was kept from an older run and goes to no other.
type origin struct {
	fact   bool
	name   string // of a command, a fact or a service, "" for a point of the catalog
	person bool
	stays  bool
}

// node is what a step answers: the whole, the items or the results of an each,
// or one text of a model.
type node struct{ id, part string }

// edges are what stands in a node itself: the data that comes in there, a text a
// model wrote there, and the nodes its values name.
type edges struct {
	from map[origin]bool
	text bool
	to   []node
}

// flows is what is in a value, followed to its end.
type flows struct {
	from map[origin]bool
	text bool // a text a model wrote is among it
}

// tracer follows values back to where their data comes from, or, with wrote, to
// a text a model wrote. Each step is read once, and each node is followed once.
// Data of a command the installation does not offer is left out, as nothing is
// held to it.
type tracer struct {
	g     *graph
	known map[string]Command
	wrote bool
	start map[origin]bool // what started the run
	kept  Kept            // what the run has from an older one
	read  map[node]edges
	done  map[node]flows
}

// keeps has it follow what the run has from an older one too.
func (t *tracer) keeps(kept Kept) *tracer {
	t.kept = kept
	kept.into(t.start, KeptStart)
	return t
}

func (g *graph) tracer(known map[string]Command, wrote bool) *tracer {
	t := &tracer{g: g, known: known, wrote: wrote, start: map[origin]bool{}, read: map[node]edges{}, done: map[node]flows{}}
	for _, s := range g.starts {
		switch s := s.(M); s["kind"] {
		case "fact":
			t.fact(t.start, str(s["fact"]))
		case "point":
			t.point(t.start, str(s["point"]))
		}
	}
	return t
}

// fact: its data is what its service declares of it.
func (t *tracer) fact(into map[origin]bool, name string) {
	if name != "" {
		into[origin{fact: true, name: name}] = true
	}
}

// point: a decision point declares no kinds of data. One of the catalog's asks
// with a title and its file.
func (t *tracer) point(into map[origin]bool, name string) {
	if strings.HasPrefix(name, "catalog.") {
		into[origin{fact: true}] = true
	}
}

func (t *tracer) command(into map[origin]bool, name string) {
	if _, ok := t.known[name]; ok {
		into[origin{name: name}] = true
	}
}

// node is the node a value names by a step and the path behind, and false where
// it holds nothing that is followed.
func (t *tracer) node(id string, rest []string) (node, bool) {
	s, ok := t.g.at[id]
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	// Why a step failed is the runner's own word and holds nothing.
	if !ok || first == "reason" {
		return node{}, false
	}
	switch s.step["kind"] {
	case "each":
		switch first {
		case "item":
			return node{id, "item"}, true
		case "", "results":
			return node{id, "results"}, true
		}
		return node{}, false
	case "ask":
		// It says who answered, which is a person's, and when.
		return node{id, ""}, first == "" || first == "by"
	case "model":
		// What a model wrote is its text parts; all it was asked is in each.
		if t.wrote {
			return node{id, first}, first == "" || t.g.texts[id][first]
		}
	}
	return node{id, ""}, true
}

// values adds what the values in v name to e; each is the each they are read in.
func (t *tracer) values(e *edges, v any, each string) {
	switch x := v.(type) {
	case []any:
		for _, y := range x {
			t.values(e, y, each)
		}
	case M:
		for _, k := range sorted(x) {
			t.values(e, x[k], each)
		}
	case string:
		rs, _ := t.g.refs(x)
		for _, r := range rs {
			switch r.head {
			case "setting", "run", "index":
			case "item":
				if each != "" {
					e.to = append(e.to, node{each, "item"})
				}
			case "start":
				for o := range t.start {
					e.from[o] = true
				}
			default:
				if n, ok := t.node(r.head, r.rest); ok {
					e.to = append(e.to, n)
				}
			}
		}
	}
}

// edges reads a node, once.
func (t *tracer) edges(n node) edges {
	if e, ok := t.read[n]; ok {
		return e
	}
	e := edges{from: map[origin]bool{}}
	s := t.g.at[n.id]
	// A flow step has no case: its answer says nothing of what ran inside.
	switch s.step["kind"] {
	case "action":
		t.command(e.from, str(s.step["command"]))
	case "wait":
		t.fact(e.from, str(s.step["fact"]))
	case "ask":
		e.from[origin{person: true}] = true
	case "each":
		// The items are what its list is, the results what it keeps of them.
		if n.part == "item" {
			t.values(&e, s.step["in"], s.each)
		} else {
			t.values(&e, s.step["gives"], n.id)
		}
	case "model":
		// An answer holds every kind its question held.
		if t.wrote {
			e.text = n.part != "" || len(t.g.texts[n.id]) > 0
		} else {
			t.values(&e, s.step["question"], s.each)
		}
	case "script":
		// What a script made is of every kind it was given and called.
		e = t.given(n.id)
		for _, call := range items(s.step["calls"]) {
			t.command(e.from, str(call))
		}
	}
	t.kept.into(e.from, n.id)
	t.read[n] = e
	return e
}

// given is what a script step is handed: what started the run and the answers of
// the steps before it. The items of the eaches it stands in are of these too, as
// a list is read from nothing else; but one kept from an older run was read as
// that one's flow says, and so was what the step was handed there.
func (t *tracer) given(id string) edges {
	e := edges{from: map[origin]bool{}}
	for o := range t.start {
		e.from[o] = true
	}
	here := t.g.places(id)
	for _, p := range here {
		t.kept.into(e.from, p.at)
	}
	for _, y := range t.g.ids {
		if t.g.unread(y, here) != "" {
			continue
		}
		if n, ok := t.node(y, nil); ok {
			e.to = append(e.to, n)
		}
	}
	return e
}

// follow is what is in a node and in all it names; values may name each other in
// a circle.
func (t *tracer) follow(n node) flows {
	if f, ok := t.done[n]; ok {
		return f
	}
	f := flows{from: map[origin]bool{}}
	seen, todo := map[node]bool{n: true}, []node{n}
	for len(todo) > 0 {
		e := t.edges(todo[len(todo)-1])
		todo = todo[:len(todo)-1]
		for o := range e.from {
			f.from[o] = true
		}
		f.text = f.text || e.text
		for _, m := range e.to {
			if !seen[m] {
				seen[m] = true
				todo = append(todo, m)
			}
		}
	}
	t.done[n] = f
	return f
}

// of is what is in all that e names.
func (t *tracer) of(e edges) flows {
	f := flows{from: map[origin]bool{}, text: e.text}
	for o := range e.from {
		f.from[o] = true
	}
	seen := map[node]bool{}
	for _, n := range e.to {
		if seen[n] {
			continue
		}
		seen[n] = true
		g := t.follow(n)
		for o := range g.from {
			f.from[o] = true
		}
		f.text = f.text || g.text
	}
	return f
}

// value is what is in the values of v, read in each.
func (t *tracer) value(v any, each string) flows {
	e := edges{from: map[origin]bool{}}
	t.values(&e, v, each)
	return t.of(e)
}

// SaysWho says whether a value anywhere in the flow may hold who answered an
// ask, as it names the ask's answer whole or its by, or a script is handed it:
// what a run keeps of its steps may then hold a person. A definition that can't
// be read may, and so may a run whose values were kept from one where they did.
func SaysWho(d Definition, kept Kept) bool {
	if d == nil || kept[KeptRun].Person {
		return true
	}
	g := newGraph(d)
	t := g.tracer(nil, false).keeps(kept)
	for _, id := range sorted(g.at) {
		s := g.at[id]
		named := t.value(s.step, s.each).from
		if s.step["kind"] == "script" {
			named = t.of(t.given(id)).from // it names nothing, and is handed all there is
		}
		for o := range named {
			if o.person {
				return true
			}
		}
	}
	return false
}

// service is the service a command belongs to: its first word.
func service(command string) string {
	s, _, _ := strings.Cut(command, " ")
	return s
}
