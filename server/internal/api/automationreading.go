package api

import "net/http"

// What a terminal reads of the automations' pages (section Automations from a
// terminal): the tab, an automation's page, its versions and what automations
// told. Each is the page's own read, printed; none is open to an automation.

const (
	// stateValues are the words of an automation's state.
	stateValues = `{"draft": "draft", "on": "on", "paused": "paused", "waiting": "waits for approval", "removed": "removed"}`
	// noneShown writes what a column holds nothing of.
	noneShown = `{"": "—"}`
)

// readingCommands are those that show what the pages show.
func readingCommands() []Command {
	name := Param{Name: "name", In: "path", Type: "string", Required: true, Positional: true, Summary: "the automation, as owner.name"}
	query := func(name, summary string) Param {
		return Param{Name: name, In: "query", Type: "int", Summary: summary}
	}
	return []Command{
		{
			Name: "automations", Summary: "every automation, what waits first",
			Method: http.MethodGet, Path: "/automations", Role: "admin",
			Output: raw(`{"sections": [
				{"lines": [
					{"text": "automations: {enabled}", "values": {"enabled": {"true": "on", "false": "off"}}},
					{"text": "time zone: {timeZone}"},
					{"text": "time zone refused: {timeZoneRefused}", "when": {"path": "timeZoneRefused", "set": true}},
					{"text": "away: {factsAway}", "when": {"path": "factsAway", "set": true}},
					{"text": "no automations", "when": {"path": "automations", "set": false}}]},
				{"when": {"path": "automations", "set": true}, "items": "automations", "columns": [
					{"heading": "NAME", "path": "name"}, {"heading": "TITLE", "path": "title"}, {"heading": "FROM", "path": "text.from"},
					{"heading": "VERSION", "path": "text.version"}, {"heading": "NEW", "path": "text.newer"},
					{"heading": "DRAFT", "path": "text.draft"}, {"heading": "STATE", "path": "text.state"},
					{"heading": "FAULT", "path": "text.fault"}, {"heading": "PAUSED BY", "path": "text.pausedBy"},
					{"heading": "LAST RUN", "path": "text.lastRun"}, {"heading": "BEGAN", "path": "text.began"}]},
				{"title": "left out", "when": {"path": "leftOut", "set": true}, "items": "leftOut", "columns": [
					{"heading": "NAME", "path": "name"}, {"heading": "FROM", "path": "text.from"}, {"heading": "WHY", "path": "text.why"}]}]}`),
		},
		{
			Name: "automations show", Summary: "what an automation's page shows",
			Method: http.MethodGet, Path: "/automations/{name}", Role: "admin",
			Params: []Param{name},
			Output: raw(`{"sections": [
				{"fields": [
					{"label": "name", "path": "name"}, {"label": "title", "path": "title"}, {"label": "from", "path": "text.from"},
					{"label": "version", "path": "text.version"},
					{"label": "new version", "path": "text.newer", "when": {"path": "text.newer", "set": true}},
					{"label": "draft", "path": "text.draft", "when": {"path": "text.draft", "set": true}},
					{"label": "state", "path": "text.state"},
					{"label": "fault", "path": "text.fault", "when": {"path": "text.fault", "set": true}},
					{"label": "release", "path": "release", "when": {"path": "release", "set": true}},
					{"label": "starts", "path": "text.starts", "when": {"path": "text.starts", "set": true}},
					{"label": "steps", "path": "text.steps", "when": {"path": "text.steps", "set": true}},
					{"label": "last run", "path": "lastRun.began", "format": "date", "when": {"path": "lastRun", "set": true}},
					{"label": "next run", "path": "nextRun", "format": "date", "when": {"path": "nextRun", "set": true}},
					{"label": "approved by", "path": "approvedBy", "when": {"path": "approvedBy", "set": true}},
					{"label": "approved on", "path": "approvedOn", "format": "date", "when": {"path": "approvedOn", "set": true}},
					{"label": "copied from", "path": "text.copiedFrom", "when": {"path": "text.copiedFrom", "set": true}},
					{"label": "original now", "path": "copiedFrom.originalNow", "when": {"path": "copiedFrom.originalNow", "set": true}},
					{"label": "paused by", "path": "text.pausedBy", "when": {"path": "text.pausedBy", "set": true}}]},
				{"title": "parameters", "when": {"path": "text.parameters", "set": true}, "items": "text.parameters", "columns": [
					{"heading": "NAME", "path": "label"}, {"heading": "VALUE", "path": "value"}, {"heading": "DEFAULT", "path": "default"}]},
				{"title": "may do", "when": {"path": "text.commands", "set": true}, "items": "text.commands", "columns": [
					{"heading": "ACTION", "path": "action"}, {"heading": "SERVICE", "path": "service"}, {"heading": "CHANGES", "path": "changes"},
					{"heading": "OFFERED", "path": "offered"}]},
				{"lines": [
					{"text": "decision points: {text.points}", "when": {"path": "text.points", "set": true}},
					{"text": "sent to a model: {text.sends}", "when": {"path": "text.sends", "set": true}}]},
				{"title": "versions", "when": {"path": "versions", "set": true}, "items": "versions", "columns": [
					{"heading": "VERSION", "path": "number"}, {"heading": "ON", "path": "at", "format": "date"},
					{"heading": "BY", "path": "by", "values": ` + noneShown + `}, {"heading": "NOTE", "path": "note", "values": ` + noneShown + `}]}]}`),
		},
		{
			Name: "automations versions", Summary: "an automation's versions, the newest first",
			Method: http.MethodGet, Path: "/automations/{name}/versions", Role: "admin",
			Params: []Param{name, query("limit", "how many, 50 where none is given and at most"), query("offset", "how many to leave out")},
			Page:   raw(`{"size": "limit", "offset": "offset", "default": 50, "max": 50, "total": "total"}`),
			Output: raw(`{"sections": [{"lines": [{"text": "versions: none", "when": {"path": "versions", "set": false}}], "items": "versions", "columns": [
				{"heading": "VERSION", "path": "number"}, {"heading": "BY", "path": "by", "values": ` + noneShown + `},
				{"heading": "ON", "path": "at", "format": "date"}, {"heading": "RELEASE", "path": "release", "values": ` + noneShown + `},
				{"heading": "NOTE", "path": "note", "values": ` + noneShown + `}, {"heading": "RUNS", "path": "text.runs"}]}]}`),
		},
		{
			Name: "automations notices", Summary: "what automations told, the newest first, and the open questions",
			Method: http.MethodGet, Path: "/automation-notices", Role: "admin",
			Output: raw(`{"sections": [
				{"lines": [{"text": "no notices", "when": {"path": "notices", "set": false}}]},
				{"when": {"path": "notices", "set": true}, "items": "notices", "columns": [
					{"heading": "ID", "path": "id"}, {"heading": "TIME", "path": "at", "format": "date"},
					{"heading": "AUTOMATION", "path": "automation"}, {"heading": "TITLE", "path": "title"},
					{"heading": "SHOWS", "path": "showsLine"},
					{"heading": "CUT", "path": "showsCut", "values": {"true": "yes", "false": "no"}}, {"heading": "RUN", "path": "run"},
					{"heading": "SEEN", "path": "seen", "values": {"true": "yes", "false": "no"}}]},
				{"lines": [{"text": "further notices", "when": {"path": "more", "set": true}}]},
				{"title": "open questions", "when": {"path": "questions", "set": true}, "items": "questions", "columns": [
					{"heading": "AUTOMATION", "path": "automation"}, {"heading": "TITLE", "path": "title"},
					{"heading": "SHOWS", "path": "showsLine"},
					{"heading": "CUT", "path": "showsCut", "values": {"true": "yes", "false": "no"}}, {"heading": "RUN", "path": "run"},
					{"heading": "SINCE", "path": "since", "format": "date"}, {"heading": "UNTIL", "path": "until", "format": "date"}]},
				{"lines": [{"text": "further questions", "when": {"path": "moreQuestions", "set": true}}]}]}`),
		},
	}
}
