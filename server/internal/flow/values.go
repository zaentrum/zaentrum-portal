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

// graph is a flow's steps by id, with the levels they stand in.
type graph struct {
	ids     []string // of the steps, in the order of the code
	at      map[string]spot
	inner   map[string]*level // of an each by its id, of a branch by id/name
	top     *level
	starts  []any
	after   map[string]map[string]bool // what is reached after a step
	models  bool                       // the flow has a step that asks a model
	count   int
	deepest int
}

func newGraph(d Definition) graph {
	g := graph{at: map[string]spot{}, inner: map[string]*level{}, after: map[string]map[string]bool{}, starts: items(d["starts"])}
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
		g.models = g.models || s["kind"] == "model"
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

// origin is where data comes from: a command's answer, or a fact or a decision
// point's question.
type origin struct {
	fact bool
	name string
}

// tracer follows values back to where their data comes from, or, with wrote, to
// a text a model wrote.
type tracer struct {
	g     *graph
	wrote bool
	seen  map[string]bool // the answers followed already, as values may go in a circle
	from  map[origin]bool
	text  bool // a text a model wrote is among the values
}

func (g *graph) tracer(wrote bool) *tracer {
	return &tracer{g: g, wrote: wrote, seen: map[string]bool{}, from: map[origin]bool{}}
}

func (t *tracer) follow(key string) bool {
	if t.seen[key] {
		return false
	}
	t.seen[key] = true
	return true
}

// value follows the values in v; each is the each they are read in.
func (t *tracer) value(v any, each string) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			t.value(e, each)
		}
	case M:
		for _, k := range sorted(x) {
			t.value(x[k], each)
		}
	case string:
		rs, _ := refs(x)
		for _, r := range rs {
			switch r.head {
			case "setting", "run", "index":
			case "item":
				t.items(each)
			case "start":
				t.start()
			default:
				t.answer(r.head, r.rest)
			}
		}
	}
}

// start is what started the run.
func (t *tracer) start() {
	for _, s := range t.g.starts {
		s := s.(M)
		for _, k := range []string{"fact", "point"} {
			if name := str(s[k]); name != "" && s["kind"] == k {
				t.from[origin{true, name}] = true
			}
		}
	}
}

// items follows the items of an each: what its list is.
func (t *tracer) items(each string) {
	if each != "" && t.follow(each+".item") {
		t.value(t.g.at[each].step["in"], t.g.at[each].each)
	}
}

// answer follows what a step answers at the path rest, the whole answer where it
// is empty.
func (t *tracer) answer(id string, rest []string) {
	s, ok := t.g.at[id]
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	// Why a step failed is a code of the platform's and holds nothing.
	if !ok || first == "reason" {
		return
	}
	switch s.step["kind"] {
	case "action":
		t.from[origin{false, str(s.step["command"])}] = true
	case "wait":
		if name := str(s.step["fact"]); name != "" {
			t.from[origin{true, name}] = true
		}
	case "each":
		if first == "item" {
			t.items(id)
		} else if (first == "" || first == "results") && t.follow(id+".results") {
			t.value(s.step["gives"], id)
		}
	case "model":
		// An answer holds every kind its question held. What a model wrote is
		// its text parts, whatever the question held.
		if t.wrote {
			t.text = t.text || slices.ContainsFunc(items(s.step["answer"]), func(a any) bool {
				part := a.(M)
				return part["type"] == "text" && (first == "" || part["name"] == first)
			})
		} else if t.follow(id) {
			t.value(s.step["question"], s.each)
		}
	case "flow":
		// What another automation answers may hold what it was given.
		if t.follow(id) {
			t.value(s.step["with"], s.each)
		}
	case "script":
		// What a script made is of every kind it was given and called.
		if t.follow(id) {
			for _, call := range items(s.step["calls"]) {
				t.from[origin{false, str(call)}] = true
			}
			t.given(id)
		}
	}
}

// given follows what a script step is handed: what started the run and the
// answers of the steps before it. The items of the eaches it stands in are of
// these too, as a list is read from nothing else.
func (t *tracer) given(id string) {
	t.start()
	here := t.g.places(id)
	for _, y := range t.g.ids {
		if t.g.unread(y, here) == "" {
			t.answer(y, nil)
		}
	}
}

// service is the service a command belongs to: its first word.
func service(command string) string {
	s, _, _ := strings.Cut(command, " ")
	return s
}
