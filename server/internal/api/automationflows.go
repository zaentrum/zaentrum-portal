package api

import (
	"context"
	"log"
	"slices"
	"sync"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The automations that others may run (R.C48): those whose version is approved
// now and has a start by another automation. A definition is held to them as it
// is to the commands: what it gives one, that no automation comes to run itself
// through others, and that no more than runner.MostDeep stand inside each other,
// the outermost counted. The runner holds each start to the same once more, as
// another version may be approved by then.

// flowRead is what others need of an approved version.
type flowRead struct {
	title string
	start flow.M // by another automation, nil where it has none
	runs  []string
	lets  bool // it calls a command that lets something go
}

// flowsRead keeps that by the approval's id: a version never changes.
type flowsRead struct {
	sync.Mutex
	of map[int64]flowRead
}

// mostFlowsRead is how many are kept before they are read anew.
const mostFlowsRead = 1000

func readFlow(code, declared string) flowRead {
	d, _, err := flow.Parse(code)
	if err != nil {
		return flowRead{} // it is run by none
	}
	may := flow.MayDo(d, keptInstallation(declared))
	out := flowRead{title: titleOf(d), runs: may.Automations,
		lets: slices.ContainsFunc(may.Commands, func(c flow.Called) bool { return c.LetsGo })}
	if starts := runner.Starts(d, runner.ByFlow); len(starts) > 0 {
		out.start = starts[0]
	}
	return out
}

// flowsNow are the automations that are there and approved, by name.
func (a *API) flowsNow(tx *store.AutomationTx) (map[string]flowRead, error) {
	standing, err := tx.Standing()
	if err != nil {
		return nil, err
	}
	out := map[string]flowRead{}
	for _, s := range standing {
		a.flows.Lock()
		read, ok := a.flows.of[s.Approval]
		a.flows.Unlock()
		if !ok {
			_, p, err := tx.StandingApproval(s.Name)
			if err != nil {
				return nil, err
			}
			v, err := tx.Version(s.Name, s.Number)
			if err != nil {
				return nil, err
			}
			read = readFlow(v.Code, p.Declared)
			// Where another approval came meanwhile, this one's id is not its.
			if p.Number == s.Number {
				a.flows.Lock()
				if a.flows.of == nil || len(a.flows.of) >= mostFlowsRead {
					a.flows.of = map[int64]flowRead{}
				}
				a.flows.of[s.Approval] = read
				a.flows.Unlock()
			}
		}
		out[s.Name] = read
	}
	return out, nil
}

// withFlows adds them to the installation, for a definition of the automation
// self.
func (a *API) withFlows(tx *store.AutomationTx, w automationWorld, self string) (automationWorld, error) {
	flows, err := a.flowsNow(tx)
	if err != nil {
		return w, err
	}
	inst := *w.inst
	inst.Automations = map[string]flow.Automation{}
	for name, f := range flows {
		if f.start == nil {
			continue
		}
		held := flow.Automation{Takes: map[string]bool{}, Declared: map[string]flow.M{}, LetsGo: letsGo(flows, name, map[string]bool{})}
		for _, take := range runner.TakesOf(f.start) {
			input, _ := take["name"].(string)
			_, has := take["default"]
			held.Takes[input], held.Declared[input] = !has, take
		}
		inst.Automations[name] = held
	}
	w.inst, w.flows, w.self = &inst, flows, self
	return w, nil
}

// withFlowsRead is withFlows where no transaction is at hand. Where they can't be
// read nothing is held to them, and the runner does.
func (a *API) withFlowsRead(ctx context.Context, w automationWorld, self string) automationWorld {
	out := w
	if err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) (err error) {
		out, err = a.withFlows(tx, w, self)
		return err
	}); err != nil {
		log.Printf("automations: those that others run could not be read: %v", err)
		return w
	}
	return out
}

// letsGo says that an automation, or one it runs, calls a command that lets
// something go.
func letsGo(flows map[string]flowRead, name string, seen map[string]bool) bool {
	if seen[name] {
		return false
	}
	seen[name] = true
	return flows[name].lets || slices.ContainsFunc(flows[name].runs, func(inner string) bool { return letsGo(flows, inner, seen) })
}

// around are the circles and the depth of the definition d of the automation
// w.self: at each step that runs another, and at a second start by another
// automation, as nobody could say which of the two is meant.
func (w automationWorld) around(d flow.Definition, lines flow.Lines) []flow.Found {
	problems := []flow.Problem{}
	starts := runner.Starts(d, runner.ByFlow)
	for _, s := range starts[min(1, len(starts)):] {
		id, _ := s["id"].(string)
		problems = append(problems, flow.Problem{Path: "starts/" + pathPart(id) + "/kind", Code: "several"})
	}
	if w.flows == nil {
		return flow.Locate(problems, lines)
	}
	runs := func(name string) []string {
		if name == w.self {
			return nil // what is approved of it now is what d takes the place of
		}
		return w.flows[name].runs
	}
	// The longest way down from an automation, and whether one leads to another.
	var deep func(name string, seen []string) int
	deep = func(name string, seen []string) int {
		most := 0
		for _, inner := range runs(name) {
			if !slices.Contains(seen, inner) {
				most = max(most, deep(inner, append(slices.Clone(seen), inner)))
			}
		}
		return most + 1
	}
	leads := func(from, to string) bool {
		seen, next := map[string]bool{}, []string{from}
		for len(next) > 0 {
			name := next[0]
			if next = next[1:]; name == to {
				return true
			}
			if !seen[name] {
				seen[name] = true
				next = append(next, runs(name)...)
			}
		}
		return false
	}
	// How many stand around it, where others run it.
	var above func(name string, seen []string) int
	above = func(name string, seen []string) int {
		most := 0
		for outer, f := range w.flows {
			if outer != w.self && slices.Contains(f.runs, name) && !slices.Contains(seen, outer) {
				most = max(most, 1+above(outer, append(slices.Clone(seen), outer)))
			}
		}
		return most
	}
	over := -1
	for _, at := range flow.Runs(d) {
		switch {
		case leads(at.Flow, w.self):
			problems = append(problems, flow.Problem{Path: at.Path, Code: "goes-round"})
		default:
			if over < 0 {
				over = above(w.self, []string{w.self})
			}
			if over+1+deep(at.Flow, []string{at.Flow}) > runner.MostDeep {
				problems = append(problems, flow.Problem{Path: at.Path, Code: "too-deep"})
			}
		}
	}
	return flow.Locate(problems, lines)
}

// leadsTo are the automations an approved version runs, and those they run.
func leadsTo(flows map[string]flowRead, name string) []string {
	seen, next := map[string]bool{}, slices.Clone(flows[name].runs)
	out := []string{}
	for len(next) > 0 {
		inner := next[0]
		if next = next[1:]; !seen[inner] {
			seen[inner] = true
			out = append(out, inner)
			next = append(next, flows[inner].runs...)
		}
	}
	slices.Sort(out)
	return out
}

// paletteAutomation is an automation others may run, as the palette says it.
type paletteAutomation struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	// Takes are what it is given, as its start declares them: name, type,
	// label, default, least, most and values.
	Takes []flow.M `json:"takes"`
	// Runs is every automation it leads to, over however many others, so that
	// the editor offers none that would close a circle.
	Runs []string `json:"runs"`
}

func paletteAutomations(flows map[string]flowRead) []paletteAutomation {
	out := []paletteAutomation{}
	for name, f := range flows {
		if f.start != nil {
			out = append(out, paletteAutomation{Name: name, Title: f.title, Takes: runner.TakesOf(f.start), Runs: leadsTo(flows, name)})
		}
	}
	slices.SortFunc(out, func(a, b paletteAutomation) int {
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
	return out
}
