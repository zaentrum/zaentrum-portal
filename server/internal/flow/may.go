package flow

import (
	"slices"
	"strings"
)

// What it may do is read from its steps (section What an automation is), and
// nothing of it is typed a second time.

// Called is a command a flow calls, as its declaration has it.
type Called struct {
	Name    string `json:"name"`
	Service string `json:"service"`
	Offered bool   `json:"offered"` // the installation declares it
	Changes bool   `json:"changes"`
	LetsGo  bool   `json:"letsGo"`
}

// May is what a flow may do. Every list is sorted and holds a name once.
type May struct {
	Commands    []Called `json:"commands"`    // of its actions and scripts
	Points      []string `json:"points"`      // the decision points it answers
	Facts       []string `json:"facts"`       // the facts it starts at and waits for
	Automations []string `json:"automations"` // the automations it runs
	Sends       []string `json:"sends"`       // the kinds of data it sends to a model
	Fills       bool     `json:"fills"`       // it fills the library
}

// The kinds of data, as a command declares them.
var kinds = []string{"file", "log", "person", "title"}

// MayDo reads what a definition, as Parse or Decode gave it, may do. inst may be
// nil: then no command is known to change anything, and of a model's question
// only what the catalog's facts hold is named. What a command does not declare is
// never sent, and so is no kind.
func MayDo(d Definition, inst *Installation) May {
	g := newGraph(d)
	commands, points, facts := map[string]bool{}, map[string]bool{}, map[string]bool{}
	automations, sends := map[string]bool{}, map[string]bool{}
	asked := g.tracer(false) // where the data of every question comes from
	for _, s := range g.starts {
		s := s.(M)
		if name := str(s["point"]); name != "" && s["kind"] == "point" {
			points[name] = true
		}
		if name := str(s["fact"]); name != "" && s["kind"] == "fact" {
			facts[name] = true
		}
	}
	for _, id := range sorted(g.at) {
		s := g.at[id].step
		switch s["kind"] {
		case "action":
			if c := str(s["command"]); c != "" {
				commands[c] = true
			}
		case "script":
			for _, c := range items(s["calls"]) {
				commands[str(c)] = true
			}
		case "wait":
			if name := str(s["fact"]); name != "" {
				facts[name] = true
			}
		case "flow":
			if name := str(s["flow"]); name != "" {
				automations[name] = true
			}
		case "model":
			asked.value(s["question"], g.at[id].each)
		}
	}
	for o := range asked.from {
		switch {
		case o.fact && strings.HasPrefix(o.name, "catalog."):
			sends["title"], sends["file"] = true, true
		case !o.fact && inst != nil:
			for _, k := range inst.Commands[o.name].Data {
				if slices.Contains(kinds, k) {
					sends[k] = true
				}
			}
		}
	}
	out := May{Commands: []Called{}, Points: sorted(points), Facts: sorted(facts), Automations: sorted(automations),
		Sends: sorted(sends), Fills: d["fills"] == true}
	for _, name := range sorted(commands) {
		c := Called{Name: name, Service: service(name)}
		if inst != nil {
			var declared Command
			declared, c.Offered = inst.Commands[name]
			c.Changes, c.LetsGo = declared.Changes, declared.LetsGo
		}
		out.Commands = append(out.Commands, c)
	}
	return out
}
