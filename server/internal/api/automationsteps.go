package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// The palette (chapter 23, R.C47): every step, with its form, that the
// installation offers, by service, made from the declarations as they were
// read last. Nothing of it is a list kept by hand.

type paletteAnswer struct {
	Services []paletteService `json:"services"`
	// Starts and Steps are the kinds of start and of step the platform runs
	// now.
	Starts []string `json:"starts"`
	Steps  []string `json:"steps"`
	// Automations are those that start by flow; the decision points and the
	// model adapters come with their slices.
	Automations []paletteAutomation `json:"automations"`
	Points      []any               `json:"points"`
	Facts       []paletteFact       `json:"facts"`
	// FactsUnread are the facts a service declares that aren't read.
	FactsUnread []paletteFactUnread `json:"factsUnread"`
	Adapters    []any               `json:"adapters"`
	// LeftOut are the commands that say automation and are closed all the
	// same; NoAnswer the services that didn't answer.
	LeftOut  []paletteLeftOut `json:"leftOut"`
	NoAnswer []string         `json:"noAnswer"`
}

type paletteService struct {
	// Service is the name a flow writes its commands with; Title is an
	// addon's app's.
	Service  string           `json:"service"`
	Title    string           `json:"title,omitempty"`
	Commands []paletteCommand `json:"commands"`
}

type paletteCommand struct {
	// Name is what a step writes as its command.
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Changes bool   `json:"changes"`
	Key     bool   `json:"key"`
	LetsGo  bool   `json:"letsGo"`
	// Data is null where the command says nothing of its answer's data.
	Data    []string        `json:"data"`
	Plan    bool            `json:"plan"`
	Wait    bool            `json:"wait"`
	Inputs  []paletteInput  `json:"inputs"`
	Outputs []paletteOutput `json:"outputs"`
	// Page is there for a command with pages.
	Page *palettePage `json:"page,omitempty"`
	// PlanOutputs are the paths of its plan's answer, where the plan says how
	// that is shown.
	PlanOutputs []paletteOutput `json:"planOutputs,omitempty"`
}

type paletteInput struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // string, int, bool or list
	Required bool   `json:"required"`
	// Values are the words it takes, where it takes some alone; Default is
	// written in them.
	Values  []string        `json:"values,omitempty"`
	Default json.RawMessage `json:"default,omitempty"`
	Summary string          `json:"summary,omitempty"`
}

type paletteOutput struct {
	// Path is a path of the answer the command's output names, "" for the
	// answer itself.
	Path  string `json:"path"`
	Label string `json:"label,omitempty"`
	// Columns are the paths of one entry, where the path holds a list.
	Columns []paletteOutput `json:"columns,omitempty"`
}

type paletteLeftOut struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// automationSteps answers GET /api/portal/automation-steps. It waits for no
// service: it says what was read last.
func (a *API) automationSteps(w http.ResponseWriter, r *http.Request) {
	world := a.withFlowsRead(r.Context(), a.automationInstallation(r.Context()), "")
	titles, off := map[string]string{}, map[string]bool{}
	if apps, err := a.addons.ListApps(r.Context()); err == nil {
		for _, app := range apps {
			titles[app.Key], off[app.Key] = app.Title, !app.Enabled
		}
	}
	starts, steps := flow.Kinds(runner.NotYet)
	out := paletteAnswer{
		Services: []paletteService{}, Starts: starts, Steps: steps,
		Automations: paletteAutomations(world.flows), Points: []any{}, Facts: paletteFacts(world, titles),
		FactsUnread: factsUnreadOf(world.services, titles), Adapters: []any{},
		LeftOut: []paletteLeftOut{}, NoAnswer: append([]string{}, world.missing...),
	}
	if world.unread {
		// Nothing was read yet: none of the platform's configured services
		// has answered.
		if a.cfg.KatalogManagerURL != "" {
			out.NoAnswer = append(out.NoAnswer, catalogServiceName)
		}
		if a.cfg.ChinoAPIURL != "" {
			out.NoAnswer = append(out.NoAnswer, chinoServiceName)
		}
		slices.Sort(out.NoAnswer)
	}
	// A switched-off app is not asked, so it did not fail to answer.
	out.NoAnswer = slices.DeleteFunc(out.NoAnswer, func(service string) bool { return off[service] })
	at := map[string]int{}
	for _, name := range world.order {
		c := world.commands[name]
		switch {
		case !c.Said:
		case c.Closed != "":
			out.LeftOut = append(out.LeftOut, paletteLeftOut{Name: name, Why: c.Closed})
		default:
			service, _, _ := strings.Cut(name, " ")
			i, there := at[service]
			if !there {
				i = len(out.Services)
				at[service] = i
				s := paletteService{Service: service, Commands: []paletteCommand{}}
				if c.Addon {
					s.Title = titles[c.Service]
				}
				out.Services = append(out.Services, s)
			}
			out.Services[i].Commands = append(out.Services[i].Commands, paletteOf(c, world))
		}
	}
	slices.SortStableFunc(out.Services, func(a, b paletteService) int { return strings.Compare(a.Service, b.Service) })
	writeJSON(w, http.StatusOK, out)
}

// paletteOf is an open command of the installation w as the palette says it.
func paletteOf(c automationCommand, w automationWorld) paletteCommand {
	auto := c.Command.Auto
	secrets := slices.Concat(auto.Secrets, c.Withheld)
	out := paletteCommand{
		Name: c.Name, Summary: c.Command.Summary,
		Changes: !reads(c.Command.Method, c.Command.Body), Key: auto.Key, LetsGo: auto.LetsGo, Data: auto.Data,
		Wait: given(c.Command.Wait), Inputs: []paletteInput{},
		Outputs: withTotal(outputPaths(c.Command.Output, secrets), pageTotal(c.Command), secrets),
		Page:    countedPage(c.Command),
	}
	var confirm struct {
		Plan *declaredCall `json:"plan"`
	}
	out.Plan = given(c.Command.Confirm) && json.Unmarshal(c.Command.Confirm, &confirm) == nil && confirm.Plan != nil
	if out.Plan {
		out.PlanOutputs = planOutputs(c, *confirm.Plan, w)
	}
	page := commandPageOf(c.Command)
	for _, p := range c.Command.Params {
		in := paletteInput{Name: p.Name, Type: inputType(p), Required: p.Required, Summary: p.Summary}
		values := inputValuesOf(p)
		for _, v := range values {
			in.Values = append(in.Values, v.Word)
		}
		if given(p.Default) {
			in.Default = inWords(p.Default, values)
		}
		if p.Name == page.Size && !given(in.Default) {
			in.Default = jsonValue(page.size())
		}
		out.Inputs = append(out.Inputs, in)
	}
	return out
}

// planOutputs are the paths of the answer of a command's plan: those of the
// plan's own output, else of the output it borrows with as from another command
// of the service, as zae prints it. The command's secrets are left out, and
// those of the command borrowed from.
func planOutputs(c automationCommand, plan declaredCall, w automationWorld) []paletteOutput {
	secrets := c.Command.Auto.Secrets
	declared := plan.Output
	var own answerShape
	if !given(declared) || json.Unmarshal(declared, &own) != nil || !own.saysSomething() {
		service, _, _ := strings.Cut(c.Name, " ")
		other, there := w.commands[service+" "+plan.As]
		if plan.As == "" || !there {
			return nil
		}
		declared = other.Command.Output
		if other.Command.Auto != nil {
			secrets = slices.Concat(secrets, other.Command.Auto.Secrets)
		}
	}
	return outputPaths(declared, secrets)
}

// inWords is a declared default, which is written as it is sent, as a flow
// writes it: by the words of the input's values.
func inWords(sent json.RawMessage, values []inputValue) json.RawMessage {
	word := func(v json.RawMessage) json.RawMessage {
		for _, value := range values {
			if string(canonicalJSON(value.Sent)) == string(canonicalJSON(v)) {
				return jsonValue(value.Word)
			}
		}
		return v
	}
	var list []json.RawMessage
	if json.Unmarshal(sent, &list) == nil {
		for i, v := range list {
			list[i] = word(v)
		}
		return jsonValue(list)
	}
	return word(sent)
}

// answerShape is one part of how an answer is shown: a table, fields,
// sentences, or parts one after another.
type answerShape struct {
	Title   string  `json:"title"`
	Items   *string `json:"items"`
	Columns []struct {
		Heading string `json:"heading"`
		Path    string `json:"path"`
	} `json:"columns"`
	Fields []struct {
		Label string `json:"label"`
		Path  string `json:"path"`
	} `json:"fields"`
	Lines []struct {
		Text string `json:"text"`
	} `json:"lines"`
	Sections []answerShape `json:"sections"`
}

// saysSomething is whether an output has a part, as zae asks it.
func (o answerShape) saysSomething() bool {
	return o.Items != nil || len(o.Columns) > 0 || len(o.Fields) > 0 || len(o.Lines) > 0 || len(o.Sections) > 0
}

// linePlaceholder is a path of the answer a sentence names, without how it is
// written ("{size|bytes}").
var linePlaceholder = regexp.MustCompile(`\{([^{}|]+)(?:\|[^{}]*)?\}`)

// pageTotal is the path of the answer at which a command's page says how many
// there are in all, "" where it names none.
func pageTotal(c Command) string {
	var page struct {
		Total string `json:"total"`
	}
	if !given(c.Page) || json.Unmarshal(c.Page, &page) != nil {
		return ""
	}
	return page.Total
}

// palettePage is what a command's pages are counted by: the list its output
// shows, "" where the answer is that list, and where it says how many there are
// in all.
type palettePage struct {
	List  string `json:"list"`
	Total string `json:"total,omitempty"`
}

// countedPage is the page of a command that has pages and shows a list; nil of
// any other, whose entries nothing says how to count.
func countedPage(c Command) *palettePage {
	var o answerShape
	if !given(c.Page) || !given(c.Output) || json.Unmarshal(c.Output, &o) != nil {
		return nil
	}
	list, ok := o.list()
	if !ok {
		return nil
	}
	return &palettePage{List: list, Total: pageTotal(c)}
}

// list is the path of the first list an output shows.
func (o answerShape) list() (string, bool) {
	if o.Items != nil {
		return *o.Items, true
	}
	if len(o.Columns) > 0 {
		return "", true
	}
	for _, s := range o.Sections {
		if path, ok := s.list(); ok {
			return path, true
		}
	}
	return "", false
}

// pagedOf counts the answer of a command with pages: the entries of its list,
// and the total where the command declares one. nil where it has no pages, and
// where the answer doesn't have one of the two.
func pagedOf(c Command, answer json.RawMessage) *runner.Paged {
	page := countedPage(c)
	if page == nil {
		return nil
	}
	at := func(path string) []byte {
		if path == "" {
			return runner.At(answer, nil)
		}
		return runner.At(answer, strings.Split(path, "."))
	}
	list := at(page.List)
	var entries []json.RawMessage
	if list == nil || json.Unmarshal(list, &entries) != nil {
		return nil
	}
	out := &runner.Paged{Entries: len(entries)}
	if page.Total != "" {
		var total *int64
		if json.Unmarshal(at(page.Total), &total) != nil || total == nil || *total < 0 {
			return nil
		}
		out.Total = total
	}
	return out
}

// withTotal adds the total of a command's pages to the paths its output names:
// behind them, unless it is one of them already, and not where it is left out.
func withTotal(outputs []paletteOutput, total string, secrets []string) []paletteOutput {
	if total == "" || isSecret(secrets, total) || slices.ContainsFunc(outputs, func(o paletteOutput) bool { return o.Path == total }) {
		return outputs
	}
	return append(outputs, paletteOutput{Path: total})
}

// isSecret is whether a path of an answer is one of the secrets, or lies under
// one; "" is all of the answer.
func isSecret(secrets []string, path string) bool {
	return slices.ContainsFunc(secrets, func(s string) bool {
		return s == "" || path == s || strings.HasPrefix(path, s+".")
	})
}

// outputPaths are the paths of the answer a command's output names, each with
// its label, once each, but those left out and what lies under them: its
// secrets, and what the answer to an automation does not have.
func outputPaths(declared json.RawMessage, secrets []string) []paletteOutput {
	out := []paletteOutput{}
	var o answerShape
	if !given(declared) || json.Unmarshal(declared, &o) != nil {
		return out
	}
	secret := func(path string) bool { return isSecret(secrets, path) }
	at := map[string]int{}
	add := func(entry paletteOutput) {
		if secret(entry.Path) {
			return
		}
		if i, there := at[entry.Path]; there {
			if out[i].Label == "" {
				out[i].Label = entry.Label
			}
			// Two parts over one list have the columns of both.
			for _, c := range entry.Columns {
				if !slices.ContainsFunc(out[i].Columns, func(x paletteOutput) bool { return x.Path == c.Path }) {
					out[i].Columns = append(out[i].Columns, c)
				}
			}
			return
		}
		at[entry.Path] = len(out)
		out = append(out, entry)
	}
	var walk func(o answerShape)
	walk = func(o answerShape) {
		if o.Items != nil || len(o.Columns) > 0 {
			list := paletteOutput{Label: o.Title}
			if o.Items != nil {
				list.Path = *o.Items
			}
			for _, c := range o.Columns {
				if !secret(strings.TrimPrefix(list.Path+"."+c.Path, ".")) {
					list.Columns = append(list.Columns, paletteOutput{Path: c.Path, Label: c.Heading})
				}
			}
			add(list)
		}
		for _, f := range o.Fields {
			add(paletteOutput{Path: f.Path, Label: f.Label})
		}
		for _, l := range o.Lines {
			for _, m := range linePlaceholder.FindAllStringSubmatch(l.Text, -1) {
				// {input.<name>} stands for what the command was given.
				if !inputInSentence.MatchString(m[0]) {
					add(paletteOutput{Path: m[1]})
				}
			}
		}
		for _, s := range o.Sections {
			walk(s)
		}
	}
	walk(o)
	return out
}
