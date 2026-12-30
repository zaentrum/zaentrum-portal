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

// Asked is a step that asks a model, and which adapter it asks: "default",
// "named" by Adapter, or "value", where Adapter is the value that names it when
// the run comes there.
type Asked struct {
	Step    string `json:"step"`
	By      string `json:"by"`
	Adapter string `json:"adapter,omitempty"`
}

// May is what a flow may do. Every list is sorted and holds a name once.
type May struct {
	Commands    []Called `json:"commands"`    // of its actions and scripts
	Points      []string `json:"points"`      // the decision points it answers
	Facts       []string `json:"facts"`       // the facts it starts at and waits for
	Automations []string `json:"automations"` // the automations it runs
	Models      []Asked  `json:"models"`      // its steps that ask a model, by their ids
	Sends       []string `json:"sends"`       // the kinds of data it sends to a model
	Fills       bool     `json:"fills"`       // it fills the library
}

// The kinds of data, as a command declares them.
var kinds = []string{"file", "log", "person", "title"}

// MayDo reads what a definition, as Parse or Decode gave it, may do. inst may be
// nil: then no command is known to change anything, and of a model's question
// only what the catalog's facts hold is named. What a command or a fact does not
// declare is never sent, and so is no kind.
func MayDo(d Definition, inst *Installation) May {
	g := newGraph(d)
	commands, points, facts := map[string]bool{}, map[string]bool{}, map[string]bool{}
	automations, sends := map[string]bool{}, map[string]bool{}
	var known map[string]Command
	if inst != nil {
		known = inst.Commands
	}
	// Where the data of every question comes from.
	data, models := g.tracer(known, false), []Asked{}
	from := map[origin]bool{}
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
			for o := range data.value(s["question"], g.at[id].each).from {
				from[o] = true
			}
			asked := Asked{Step: id, By: "default"}
			if adapter := str(s["adapter"]); adapter != "" {
				asked.By, asked.Adapter = "named", adapter
				if strings.Contains(adapter, "{") {
					asked.By = "value"
				}
			}
			models = append(models, asked)
		}
	}
	for o := range from {
		var data []string
		if o.person {
			data = []string{"person"}
		} else if o.fact {
			var declared Fact
			var is bool
			if inst != nil && o.name != "" {
				declared, is = inst.Facts[o.name]
			}
			switch {
			case is:
				data = declared.Data
			// Where nothing declares it, one of the catalog's holds what the
			// catalog's say: a title and its file.
			case o.name == "" || strings.HasPrefix(o.name, "catalog."):
				data = []string{"title", "file"}
			}
		} else {
			data = known[o.name].Data
		}
		for _, k := range data {
			if slices.Contains(kinds, k) {
				sends[k] = true
			}
		}
	}
	out := May{Commands: []Called{}, Points: sorted(points), Facts: sorted(facts), Automations: sorted(automations),
		Models: models, Sends: sorted(sends), Fills: d["fills"] == true}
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
