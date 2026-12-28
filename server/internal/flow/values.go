package flow

import "strings"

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

// graph is a flow's steps by id, with the levels they stand in.
type graph struct {
	at      map[string]spot
	inner   map[string]*level // of an each by its id, of a branch by id/name
	top     *level
	starts  []any
	models  bool // the flow has a step that asks a model
	count   int
	deepest int
}

func newGraph(d Definition) graph {
	g := graph{at: map[string]spot{}, inner: map[string]*level{}, starts: items(d["starts"])}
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

// origin is where data comes from: a command's answer, or a fact or a decision
// point's question.
type origin struct {
	fact bool
	name string
}

// trace collects where the data of the values in v comes from. each is the each
// they are read in; seen holds the answers already followed, as values may go in
// a circle.
func (g *graph) trace(v any, each string, seen map[string]bool, into map[origin]bool) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			g.trace(e, each, seen, into)
		}
	case M:
		for _, k := range sorted(x) {
			g.trace(x[k], each, seen, into)
		}
	case string:
		rs, _ := refs(x)
		for _, r := range rs {
			g.traceRef(r, each, seen, into)
		}
	}
}

func (g *graph) traceRef(r ref, each string, seen map[string]bool, into map[origin]bool) {
	switch r.head {
	case "setting", "run", "index":
		return
	case "item":
		g.traceItems(each, seen, into)
		return
	case "start":
		for _, s := range g.starts {
			s := s.(M)
			for _, k := range []string{"fact", "point"} {
				if name := str(s[k]); name != "" && s["kind"] == k {
					into[origin{true, name}] = true
				}
			}
		}
		return
	}
	s, ok := g.at[r.head]
	first := ""
	if len(r.rest) > 0 {
		first = r.rest[0]
	}
	// Why a step failed is a code of the platform's and holds nothing.
	if !ok || first == "reason" {
		return
	}
	follow := func(key string) bool {
		if seen[key] {
			return false
		}
		seen[key] = true
		return true
	}
	switch s.step["kind"] {
	case "action":
		into[origin{false, str(s.step["command"])}] = true
	case "wait":
		if name := str(s.step["fact"]); name != "" {
			into[origin{true, name}] = true
		}
	case "each":
		if first == "item" {
			g.traceItems(r.head, seen, into)
		} else if first == "results" && follow(r.head+".results") {
			g.trace(s.step["gives"], r.head, seen, into)
		}
	case "model":
		// An answer holds every kind its question held.
		if follow(r.head) {
			g.trace(s.step["question"], s.each, seen, into)
		}
	case "script", "flow":
		// What a script or another automation answers may hold what it was
		// given and, of a script, what it called.
		if follow(r.head) {
			for _, call := range items(s.step["calls"]) {
				into[origin{false, str(call)}] = true
			}
			g.trace(s.step["with"], s.each, seen, into)
		}
	}
}

// traceItems traces the items of an each: what its list is.
func (g *graph) traceItems(each string, seen map[string]bool, into map[origin]bool) {
	if each == "" || seen[each+".item"] {
		return
	}
	seen[each+".item"] = true
	g.trace(g.at[each].step["in"], g.at[each].each, seen, into)
}

// origins is where the data of the values in v comes from.
func (g *graph) origins(v any, each string) map[origin]bool {
	into := map[origin]bool{}
	g.trace(v, each, map[string]bool{}, into)
	return into
}

// service is the service a command belongs to: its first word.
func service(command string) string {
	s, _, _ := strings.Cut(command, " ")
	return s
}
