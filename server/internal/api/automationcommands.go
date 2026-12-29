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
// interface (chapter 23): pausing one and resuming it and reading its runs, to
// zae and to an automation itself, and starting a run and stopping one, to zae
// alone. The rest of what a terminal does with them comes with its own slice.
func automationCommands() []Command {
	return slices.Concat(pauseCommands(), runCommands())
}

// The words a run's state and reason have (section Words).
const (
	runStates  = `{"running": "running", "waiting": "waiting", "paused": "paused", "done": "done", "stopped": "stopped", "failed": "failed"}`
	runReasons = `{"refused": "refused", "no-answer": "no answer", "value-missing": "value missing", "command-changed": "command changed",
		"answer-too-large": "answer too large", "selection-changed": "selection changed", "script-error": "script error",
		"over-limit": "over its limit", "not-declared": "not declared", "ended-early": "ended early", "runner-stopped": "runner stopped",
		"no-adapter": "no adapter", "not-approved": "not approved", "by-admin": "by an admin", "restored": "restored",
		"switched-off": "switched off", "withdrawn": "approval withdrawn", "removed": "removed", "paused": "paused"}`
)

// runFields are the facts of a run's page, a line each.
const runFields = `[{"label": "id", "path": "id"}, {"label": "automation", "path": "automation"}, {"label": "version", "path": "version"},
	{"label": "started", "path": "began", "format": "date"}, {"label": "started by", "path": "startedByLine"},
	{"label": "state", "path": "state", "values": ` + runStates + `}, {"label": "reason", "path": "reason", "values": ` + runReasons + `},
	{"label": "waits for", "path": "waitsFor"}, {"label": "until", "path": "until", "format": "date"},
	{"label": "progress", "path": "progressText"}, {"label": "stopped by", "path": "stoppedBy"}]`

// runCommands are those of the runs.
func runCommands() []Command {
	named := func(in, name, summary string) Param {
		return Param{Name: name, In: in, Type: "string", Required: true, Positional: true, Summary: summary}
	}
	query := func(name, summary string) Param {
		return Param{Name: name, In: "query", Type: "int", Summary: summary}
	}
	name := named("path", "name", "the automation, as owner.name")
	id := named("path", "id", "the run's id, as automations runs lists it")
	return []Command{
		{
			Name: "automations runs", Summary: "an automation's runs, the newest first",
			Method: http.MethodGet, Path: "/automations/{name}/runs", Role: "admin",
			Params: []Param{name, query("limit", "how many, 50 where none is given, 200 at most"), query("offset", "how many to leave out")},
			Page:   raw(`{"size": "limit", "offset": "offset", "default": 50, "max": 200, "total": "total"}`),
			Output: raw(`{"sections": [{"lines": [{"text": "no runs yet", "when": {"path": "runs", "set": false}}], "items": "runs", "columns": [
				{"heading": "ID", "path": "id"}, {"heading": "STARTED", "path": "began", "format": "date"},
				{"heading": "STARTED BY", "path": "startedByLine"}, {"heading": "STATE", "path": "state", "values": ` + runStates + `},
				{"heading": "REASON", "path": "reason", "values": ` + runReasons + `}, {"heading": "PROGRESS", "path": "progressText"}]}]}`),
			Auto: &automationDecl{Automation: true},
		},
		{
			Name: "automations run", Summary: "one run with its steps, the newest first",
			Method: http.MethodGet, Path: "/automation-runs/{id}", Role: "admin",
			Params: []Param{id, query("limit", "how many steps, 50 where none is given, 100 at most"), query("offset", "how many steps to leave out"),
				{Name: "step", In: "query", Type: "string", Summary: "one step alone, by its path, with its whole texts"}},
			// The answer says where the next page starts: a step is more than one
			// row, or none, so no count of rows says it.
			Page: raw(`{"size": "limit", "cursor": "offset", "next": "next", "default": 50, "max": 100}`),
			Output: raw(`{"sections": [{"fields": ` + runFields + `}, {"items": "steps", "columns": [
				{"heading": "TIME", "path": "began", "format": "date"}, {"heading": "STEP", "path": "name"}, {"heading": "KIND", "path": "kind"},
				{"heading": "STATE", "path": "state", "values": ` + runStates + `}, {"heading": "ANSWER", "path": "answerLine"}]}]}`),
			Auto: &automationDecl{Automation: true},
		},
		{
			Name: "automations start", Summary: "starts a run by hand",
			Method: http.MethodPost, Path: "/automations/{name}/start", Role: "admin",
			Params: []Param{name,
				{Name: "start", In: "body", Type: "string", Summary: "the start's id, where several start by hand"},
				{Name: "set", In: "body", Type: "list", Summary: "what the start takes, name=value, once for each"}},
			Body:    raw(`{"start": "{start}", "set": "{set}"}`),
			Confirm: raw(`{}`),
			Output:  raw(`{"fields": ` + runFields + `}`),
		},
		{
			Name: "automations stop", Summary: "stops a run",
			Method: http.MethodPost, Path: "/automation-runs/{id}/stop", Role: "admin",
			Params:  []Param{id},
			Confirm: raw(`{}`),
			Output:  raw(`{"fields": ` + runFields + `}`),
		},
	}
}

// pauseCommands are those that pause an automation and resume it.
func pauseCommands() []Command {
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
