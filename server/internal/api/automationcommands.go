package api

import (
	"net/http"
	"slices"
)

// withoutAutomationCommands is services without portal-api's commands of the
// automations: while the switch is off, discovery says nothing of them.
func withoutAutomationCommands(services []Descriptor) []Descriptor {
	declared := automationCommands()
	out := slices.Clone(services)
	for i, d := range out {
		if d.Service == portalServiceName && d.Kind != "addon" {
			out[i].Commands = slices.DeleteFunc(slices.Clone(d.Commands), func(c Command) bool {
				return slices.ContainsFunc(declared, func(x Command) bool { return x.Name == c.Name })
			})
		}
	}
	return out
}

// automationCommands are what portal-api declares of its automations'
// interface (chapter 23): pausing one and resuming it, to zae and to an
// automation itself. The rest of what a terminal does with them comes with its
// own slice.
func automationCommands() []Command {
	one := func(verb, summary string) Command {
		return Command{
			Name: "automations " + verb, Summary: summary,
			Method: http.MethodPost, Path: "/automations/{name}/" + verb, Role: "admin",
			Params: []Param{{Name: "name", In: "path", Type: "string", Required: true, Positional: true,
				Summary: "the automation, as owner.name"}},
			Confirm: raw(`{}`),
			Output:  raw(`{"fields": [{"label": "automation", "path": "name"}, {"label": "state", "path": "state"}]}`),
			Auto:    &automationDecl{Automation: true, Key: true, Data: []string{}},
		}
	}
	return []Command{
		one("pause", "pauses an automation"),
		one("resume", "resumes an automation"),
	}
}
