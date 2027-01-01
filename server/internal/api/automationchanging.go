package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The commands that change automations from a terminal (section Automations
// from a terminal). Each is the page's own route. What its question shows is
// read from the page's read of that, with for naming the command: the answer
// then says under seen what the change would be made to, the call sends that
// back, and a call that was shown something else than what holds by then is
// refused and nothing is done. A page sends none of it and gets what it got.

// changingCommands are those that change automations, beside pausing, resuming
// and the runs'. None is open to an automation.
func changingCommands() []Command {
	name := Param{Name: "name", In: "path", Type: "string", Required: true, Positional: true, Summary: "the automation, as owner.name"}
	notice := Param{Name: "id", In: "path", Type: "string", Required: true, Positional: true,
		Summary: "the notice's id, as automations notices lists it"}
	// bound is a question whose plan says what the call is made to.
	bound := `"bind": {"plan": "seen", "query": "seen"}`
	automationState := `{"label": "automation", "path": "name"}, {"label": "state", "path": "state", "values": ` + stateValues + `}`
	return []Command{
		{
			Name: "automations switch", Summary: "switches automations on or off",
			Method: http.MethodPatch, Path: "/automations/settings", Role: "admin",
			Params: []Param{{Name: "state", In: "body", Type: "bool", Required: true, Positional: true, Summary: "on or off",
				Values: raw(`{"on": true, "off": false}`)}},
			Body: raw(`{"enabled": "{state}"}`),
			Confirm: raw(`{"plan": {"path": "/automations", "output": {"lines": [
				{"text": "automations: {enabled}", "values": {"enabled": {"true": "on", "false": "off"}}}]}}}`),
			Output: raw(`{"lines": [{"text": "automations: {enabled}", "values": {"enabled": {"true": "on", "false": "off"}}}]}`),
		},
		{
			Name: "automations import", Summary: "saves a file as the draft of an automation, with --title as that of a new one",
			Method: http.MethodPut, Path: "/automations/{name}/draft?for=import", Role: "admin",
			Params: []Param{name,
				{Name: "path", In: "body", Type: "file", Required: true, Positional: true, Summary: "the file with the flow's code"},
				{Name: "title", Type: "string", Summary: "the title of a new automation, whose name is then the first input"}},
			// The revision is what the save goes by: a draft that was saved
			// since the question is not written over.
			Body: raw(`{"code": "{path}", "revision": "{plan.revision}", "title": "{title}"}`),
			Confirm: raw(`{"plan": {"path": "/automations/{name}/draft", "output": {"fields": [
				{"label": "automation", "path": "name"},
				{"label": "draft", "path": "savedAt", "format": "date", "when": {"path": "savedAt", "set": true}},
				{"label": "draft saved by", "path": "savedBy", "when": {"path": "savedBy", "set": true}}]}}}`),
			Output: raw(`{"sections": [
				{"lines": [
					{"text": "{input.path}: line {fault.line}: {text.fault}", "when": {"path": "fault", "set": true}},
					{"text": "problems: {problems|count}", "when": {"path": "problems", "set": true}}]},
				{"when": {"path": "text.problems", "set": true}, "items": "text.problems", "columns": [
					{"heading": "STEP", "path": "step", "values": ` + noneShown + `}, {"heading": "FIELD", "path": "field"},
					{"heading": "LINE", "path": "line"}, {"heading": "PROBLEM", "path": "problem"}]},
				{"lines": [
					{"text": "service: {noAnswer}, no answer", "when": {"path": "noAnswer", "set": true}},
					{"text": "draft of {name}: saved"}]}]}`),
		},
		{
			Name: "automations withdraw", Summary: "withdraws the approval",
			Method: http.MethodPost, Path: "/automations/{name}/withdraw", Role: "admin",
			Params: []Param{name},
			Confirm: raw(`{"plan": {"path": "/automations/{name}?for=withdraw", "output": {"sections": [
				{"fields": [{"label": "automation", "path": "name"}, {"label": "version", "path": "text.version"},
					{"label": "state", "path": "text.state"}]},
				{"lines": [{"text": "runs: stopped"}, {"text": "open questions: default or hold"}, {"text": "holds: stay"},
					{"text": "begun actions: continue"}, {"text": "retiring: stops"}]}]}}, ` + bound + `}`),
			Output: raw(`{"fields": [` + automationState + `]}`),
		},
		{
			Name: "automations copy", Summary: "copies an automation into a new draft",
			Method: http.MethodPost, Path: "/automations/{name}/copy", Role: "admin",
			Params: []Param{name,
				{Name: "title", In: "body", Type: "string", Required: true, Summary: "the copy's title"},
				{Name: "key", In: "body", Type: "string", Required: true, Summary: "the copy's name after own."}},
			Body: raw(`{"title": "{title}", "key": "{key}"}`),
			Confirm: raw(`{"plan": {"path": "/automations/{name}?for=copy", "output": {"sections": [
				{"fields": [{"label": "automation", "path": "name"}, {"label": "title", "path": "title"},
					{"label": "version", "path": "copying"}, {"label": "state", "path": "text.state"}]},
				{"title": "parameters", "when": {"path": "text.parameters", "set": true}, "items": "text.parameters", "columns": [
					{"heading": "NAME", "path": "label"}, {"heading": "VALUE", "path": "value"}, {"heading": "DEFAULT", "path": "default"}]}]}}, ` +
				bound + `}`),
			Output: raw(`{"fields": [{"label": "automation", "path": "name"}, {"label": "title", "path": "title"},
				{"label": "state", "path": "state", "values": ` + stateValues + `}, {"label": "copied from", "path": "text.copiedFrom"}]}`),
		},
		{
			Name: "automations resume-restored", Summary: "resumes what a restore paused",
			Method: http.MethodPost, Path: "/automations/resume-restored", Role: "admin",
			Confirm: raw(`{"plan": {"path": "/automations?for=resume-restored", "output": {"sections": [
				{"lines": [{"text": "automations paused: {pausedByRestore}"}]},
				{"when": {"path": "restore", "set": true}, "items": "restore", "columns": [
					{"heading": "NAME", "path": "name"}, {"heading": "TITLE", "path": "title"}, {"heading": "STATE", "path": "state"},
					{"heading": "APPROVED BY", "path": "approvedBy", "values": ` + noneShown + `},
					{"heading": "APPROVED ON", "path": "approvedOn", "format": "date"},
					{"heading": "PAUSED BY", "path": "pausedBy", "values": ` + noneShown + `}]}]}},
				"done": {"path": "pausedByRestore", "is": [0]}, ` + bound + `}`),
			Output: raw(`{"sections": [{"lines": [{"text": "no automations", "when": {"path": "list", "set": false}}]},
				{"when": {"path": "list", "set": true}, "items": "list", "columns": [
					{"heading": "NAME", "path": "name"}, {"heading": "TITLE", "path": "title"}, {"heading": "STATE", "path": "state"},
					{"heading": "PAUSED BY", "path": "pausedBy", "values": ` + noneShown + `}]}]}`),
		},
		{
			Name: "automations remove", Summary: "removes one of the installation's own",
			Method: http.MethodDelete, Path: "/automations/{name}", Role: "admin",
			Params: []Param{name},
			Confirm: raw(`{"plan": {"path": "/automations/{name}?for=remove", "output": {"sections": [
				{"fields": [{"label": "automation", "path": "name"}, {"label": "title", "path": "title"},
					{"label": "from", "path": "text.from"}, {"label": "version", "path": "text.version"},
					{"label": "state", "path": "text.state"}]},
				{"lines": [{"text": "from: not own", "when": {"path": "from", "not": ["own"]}},
					{"text": "deleted: versions, draft, parameters", "when": {"path": "from", "is": ["own"]}}]}]}},
				"stop": {"path": "from", "not": ["own"]}, "type": {"input": "name"}, ` + bound + `}`),
			Output: raw(`{"fields": [` + automationState + `]}`),
		},
		{
			Name: "automations set", Summary: "sets parameters' values",
			Method: http.MethodPatch, Path: "/automations/{name}/settings", Role: "admin",
			Params: []Param{name,
				{Name: "set", Type: "list", Summary: "a parameter's value, name=value, once for each"},
				{Name: "default", Type: "list", Summary: "a parameter back to its default, by its name, once for each"}},
			Body: raw(`{"set": "{set}", "default": "{default}"}`),
			Confirm: raw(`{"plan": {"path": "/automations/{name}?for=set", "output": {"sections": [
				{"fields": [{"label": "automation", "path": "name"}]},
				{"items": "changes", "columns": [
					{"heading": "NAME", "path": "label"}, {"heading": "BEFORE", "path": "before"}, {"heading": "AFTER", "path": "after"}]}]}}, ` +
				bound + `}`),
			Output: raw(`{"sections": [{"items": "text.parameters", "columns": [
				{"heading": "NAME", "path": "label"}, {"heading": "VALUE", "path": "value"}, {"heading": "DEFAULT", "path": "default"}]}]}`),
		},
		{
			Name: "automations again", Summary: "runs a failed run again from a step",
			Method: http.MethodPost, Path: "/automation-runs/{id}/again", Role: "admin",
			Params: []Param{
				{Name: "id", In: "path", Type: "string", Required: true, Positional: true, Summary: "the failed run's id"},
				{Name: "step", Type: "string", Summary: "the step's id to go on from, the failed one where none is given"},
				{Name: "version", Type: "string", Values: raw(`["its-own", "now"]`),
					Summary: "the run's own version or the one approved now, that one where it differs and none is given"},
				{Name: "unknown", Type: "bool", Summary: "call again what has an unknown result"}},
			// What was told is named: the press is refused where something else
			// holds by then, and a version is part of it.
			Body: raw(`{"step": "{step}", "version": "{plan.send.version}", "unknown": "{plan.send.unknown}", "told": "{plan.told}"}`),
			Confirm: raw(`{"plan": {"path": "/automation-runs/{id}/again?choose=1", "output": {"sections": [
				{"fields": [{"label": "run", "path": "run"}, {"label": "automation", "path": "automation"},
					{"label": "step", "path": "text.step"}, {"label": "version", "path": "text.version"}]},
				{"lines": [{"text": "steps: {text.from}"}]},
				{"lines": [{"text": "inside: {insideTotal}", "when": {"path": "text.inside", "set": true}}]},
				{"when": {"path": "text.inside", "set": true}, "items": "text.inside", "columns": [
					{"heading": "STEP", "path": "step"}, {"heading": "ITEM", "path": "item", "values": ` + noneShown + `}]},
				{"lines": [{"text": "more: {text.more}", "when": {"path": "text.more", "set": true}}]},
				{"when": {"path": "text.beside", "set": true}, "fields": [
					{"label": "beside", "path": "text.beside.id"}, {"label": "time", "path": "text.beside.at", "format": "date"},
					{"label": "state", "path": "text.beside.state"}]},
				{"lines": [{"text": "calls: {text.calls|count}", "when": {"path": "text.calls", "set": true}},
					{"text": "unknown: {text.unknown}", "when": {"path": "text.unknown", "set": true}}]},
				{"when": {"path": "text.calls", "set": true}, "items": "text.calls", "columns": [
					{"heading": "AUTOMATION", "path": "automation"}, {"heading": "STEP", "path": "step"},
					{"heading": "COMMAND", "path": "command", "values": ` + noneShown + `}, {"heading": "TIME", "path": "at", "format": "date"},
					{"heading": "RESULT", "path": "result"}]},
				{"title": "cleared", "when": {"path": "text.cleared", "set": true}, "items": "text.cleared", "columns": [
					{"heading": "AUTOMATION", "path": "automation"}, {"heading": "STEP", "path": "step"},
					{"heading": "ITEM", "path": "item", "values": ` + noneShown + `}, {"heading": "TIME", "path": "at", "format": "date"},
					{"heading": "LOG", "path": "log"}, {"heading": "RESULT", "path": "result"}]},
				{"title": "missing", "when": {"path": "text.missing", "set": true}, "items": "text.missing", "columns": [
					{"heading": "AUTOMATION", "path": "automation"}, {"heading": "STEP", "path": "step"},
					{"heading": "NAME", "path": "name"}, {"heading": "VALUE", "path": "value"}]},
				{"lines": [{"text": "call again: --unknown", "when": {"path": "blocked", "set": true}}]}]}},
				"stop": {"path": "blocked", "set": true}}`),
			Output: raw(`{"fields": ` + runFields + `}`),
		},
		{
			Name: "automations notices read", Summary: "marks one notice seen",
			Method: http.MethodPost, Path: "/automation-notices/{id}/read", Role: "admin",
			Params:  []Param{notice},
			Confirm: raw(`{}`),
			Output:  raw(`{"lines": [{"text": "unseen: {unseen}"}]}`),
		},
		{
			Name: "automations notices read-all", Summary: "marks the notices seen",
			Method: http.MethodPost, Path: "/automation-notices/read-all", Role: "admin",
			// What is marked is what the question counted: one told later stays
			// unseen, and where what was counted holds otherwise by then, nothing
			// is marked.
			Confirm: raw(`{"plan": {"path": "/automation-notices?for=read-all", "output": {"lines": [{"text": "unseen: {unseen}"}]}},
				"done": {"path": "unseen", "is": [0]}, ` + bound + `}`),
			Output: raw(`{"lines": [{"text": "read: {read}"}, {"text": "unseen: {unseen}"}]}`),
		},
	}
}

// resumeCommand is resume as a person gets it: a copy's first one asks about
// its original, and the question shows what is paused. An automation's pass
// resumes without it (forPass).
func resumeCommand() Command {
	c := pauseCommand("resume", "resumes an automation")
	c.Params = append(c.Params, Param{Name: "pauseOriginal", Type: "bool",
		Summary: "on a copy's first resume: whether its original is paused, as it is where this is left out"})
	c.Body = raw(`{"pauseOriginal": "{pauseOriginal}", "asked": "{plan.resumeAsks.asks}"}`)
	c.Confirm = raw(`{"plan": {"path": "/automations/{name}?for=resume", "output": {"sections": [
		{"fields": [{"label": "automation", "path": "name"}, {"label": "state", "path": "text.state"},
			{"label": "paused by", "path": "text.pausedBy", "when": {"path": "text.pausedBy", "set": true}}]},
		{"lines": [
			{"text": "original: {resumeAsks.original.title} ({resumeAsks.original.name})", "when": {"path": "resumeAsks.asks", "set": true}},
			{"text": "pause original: {resumeAsks.pause}", "when": {"path": "resumeAsks.asks", "set": true}}]},
		{"title": "paused by the original", "when": {"path": "resumeAsks.paused", "set": true}, "items": "resumeAsks.paused", "columns": [
			{"heading": "NAME", "path": "name"}, {"heading": "TITLE", "path": "title"}]},
		{"lines": [{"text": "decision points: {resumeAsks.points}", "when": {"path": "resumeAsks.points", "set": true}}]}]}},
		"bind": {"plan": "seen", "query": "seen"}}`)
	c.Output = raw(`{"sections": [
		{"fields": [{"label": "automation", "path": "name"}, {"label": "state", "path": "state"}]},
		{"title": "paused by the original", "when": {"path": "pausedByOriginal", "set": true}, "items": "pausedByOriginal", "columns": [
			{"heading": "NAME", "path": "name"}, {"heading": "TITLE", "path": "title"}]}]}`)
	return c
}

// ─── what the call is made to ────────────────────────────────────────────────

// seenAs names what a question showed of what its call changes.
func seenAs(facts ...any) string {
	b, _ := json.Marshal(facts) // what the store holds
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// stillSeen refuses a change whose question showed something else than what
// holds now. A call that names nothing, as a page's, is held to nothing.
func stillSeen(r *http.Request, now func() (string, error)) error {
	seen := r.URL.Query().Get("seen")
	if seen == "" {
		return nil
	}
	got, err := now()
	if err == nil && got != seen {
		err = changedMeanwhile("", nil)
	}
	return err
}

// approvedAs is which approval stands, null where none does.
func approvedAs(p *store.AutomationApproval) any {
	if p == nil {
		return nil
	}
	return []any{p.Number, p.At, p.DeclaredHash}
}

// pausesAs is who pauses one, and since when.
func pausesAs(pauses []store.AutomationPause) [][]any {
	out := [][]any{}
	for _, p := range pauses {
		out = append(out, []any{p.Kind, p.Who, p.ByName, p.At})
	}
	return out
}

// seenWithdraw is the approval that is withdrawn.
func seenWithdraw(tx *store.AutomationTx, name string) (string, error) {
	approval, err := tx.Approval(name)
	return seenAs("withdraw", name, approvedAs(approval)), err
}

// seenCopy is what a copy takes: the code and the parameters' values.
func seenCopy(tx *store.AutomationTx, name string) (string, error) {
	row, err := tx.Get(name)
	if err != nil {
		return "", err
	}
	approval, err := tx.Approval(name)
	if err != nil {
		return "", err
	}
	number, code := row.LastNumber, ""
	if approval != nil {
		number = approval.Number
	}
	switch {
	case number > 0:
		v, err := tx.Version(name, number)
		if err != nil {
			return "", err
		}
		code = v.Code
	case row.Draft != nil:
		code = *row.Draft
	}
	return seenAs("copy", name, number, code, row.Parameters), nil
}

// seenRemove is what a removal deletes.
func seenRemove(tx *store.AutomationTx, name string) (string, error) {
	row, err := tx.Get(name)
	if err != nil {
		return "", err
	}
	approval, err := tx.Approval(name)
	return seenAs("remove", name, row.CreatedAt, row.Revision, row.LastNumber, row.Parameters, approvedAs(approval)), err
}

// seenSet is the parameters and their values as they are before a change.
func seenSet(tx *store.AutomationTx, name string, world automationWorld) (string, error) {
	row, err := tx.Get(name)
	if err != nil {
		return "", err
	}
	v, err := automationViewOf(tx, row, nil, world)
	if err != nil {
		return "", err
	}
	number := 0
	if v.version != nil {
		number = v.version.Number
	}
	return seenAs("set", name, number, parametersOf(v.def, row.Parameters)), nil
}

// resumeQuestion is what a resume asks: a copy's first one about its original.
type resumeQuestion struct {
	// Asks says that the original is there to be paused, and Pause whether the
	// call pauses it, "yes" or "no".
	Asks     bool       `json:"asks"`
	Original *namedOne  `json:"original,omitempty"`
	Pause    string     `json:"pause,omitempty"`
	Paused   []namedOne `json:"paused,omitempty"`
	Points   []string   `json:"points,omitempty"`
}

// resumeAsked is the question of resuming one and what the resume lifts, with
// what names them.
func resumeAsked(tx *store.AutomationTx, name string, world automationWorld) (q resumeQuestion, seen string, err error) {
	row, err := tx.Get(name)
	if err != nil {
		return q, "", err
	}
	pauses, err := tx.Pauses(name)
	if err != nil {
		return q, "", err
	}
	approval, err := tx.Approval(name)
	if err != nil {
		return q, "", err
	}
	if row.CopiedFrom != "" && row.ResumedAt == nil && row.LastNumber > 0 {
		copied, err := automationViewOf(tx, row, nil, world)
		if err != nil {
			return q, "", err
		}
		of, err := findOriginal(tx, row, world)
		if err != nil {
			return q, "", err
		}
		// A copy that waits is not resumed, and nothing is asked of it.
		if of.asks && copied.state() != "waiting" {
			q.Asks, q.Original = true, &namedOne{row.CopiedFrom, of.title}
			if q.Paused, err = pausedBy(tx, row.CopiedFrom, row.Name, nil); err != nil {
				return q, "", err
			}
		}
	}
	return q, seenAs("resume", name, pausesAs(pauses), approvedAs(approval), row.ResumedAt, q.Asks, q.Original, q.Paused), nil
}

// notAsked is why a resume doesn't ask about the original, as the page doesn't:
// an answer given to it is refused with that.
func notAsked(tx *store.AutomationTx, name string, world automationWorld) error {
	row, err := tx.Get(name)
	if err != nil {
		return err
	}
	view, err := automationViewOf(tx, row, nil, world)
	if err != nil {
		return err
	}
	code := "original-off"
	switch {
	case row.RemovedAt != nil:
		code = "removed"
	case row.CopiedFrom == "":
		code = "not-copy"
	case row.ResumedAt != nil:
		code = "resumed-before"
	case row.LastNumber == 0 || view.state() == "waiting":
		code = "not-approved"
	}
	return refusing(http.StatusConflict, code)
}

// restoredRow is one of those a restore paused, as the question and its answer
// list it.
type restoredRow struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	State      string `json:"state"`
	ApprovedBy string `json:"approvedBy,omitempty"`
	ApprovedOn string `json:"approvedOn,omitempty"`
	// PausedBy are the others that pause it, which stay.
	PausedBy string `json:"pausedBy"`
}

// restoredRows are those of the list that a restore paused, the removed ones
// left out.
func restoredRows(list []automationRow) []restoredRow {
	out := []restoredRow{}
	for _, row := range list {
		restore := func(p pauseView) bool { return p.By == "restore" }
		if row.State == "removed" || !slices.ContainsFunc(row.PausedBy, restore) {
			continue
		}
		one := restoredRow{Name: row.Name, Title: row.Title, State: codeWord(stateWords, row.State),
			PausedBy: pausedByText(slices.DeleteFunc(slices.Clone(row.PausedBy), restore))}
		if row.ApprovedBy != nil {
			one.ApprovedBy = *row.ApprovedBy
		}
		if row.ApprovedOn != nil {
			one.ApprovedOn = *row.ApprovedOn
		}
		out = append(out, one)
	}
	return out
}

// seenRestored is what resume-restored lifts: those a restore paused, each with
// its approval and its pauses.
func seenRestored(tx *store.AutomationTx) (string, error) {
	names, err := tx.RestorePaused()
	if err != nil {
		return "", err
	}
	facts := []any{}
	for _, name := range names {
		row, err := tx.Get(name)
		if errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil {
			continue
		} else if err != nil {
			return "", err
		}
		approval, err := tx.Approval(name)
		if err != nil {
			return "", err
		}
		pauses, err := tx.Pauses(name)
		if err != nil {
			return "", err
		}
		facts = append(facts, []any{name, approvedAs(approval), pausesAs(pauses)})
	}
	return seenAs("resume-restored", facts), nil
}

// ─── what the question of a command shows ────────────────────────────────────

// changedValue is a parameter's value before a change and after it, as the
// page writes one.
type changedValue struct {
	Label  string `json:"label"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// questionOf adds to an automation's page what the question of the command
// named by for shows, and holds the call to.
func questionOf(tx *store.AutomationTx, command string, query url.Values, world automationWorld, doc *automationDoc) (err error) {
	switch command {
	case "withdraw":
		doc.Seen, err = seenWithdraw(tx, doc.Name)
	case "copy":
		doc.Copying = "draft"
		if doc.Version != nil {
			doc.Copying = strconv.Itoa(*doc.Version)
		}
		doc.Seen, err = seenCopy(tx, doc.Name)
	case "remove":
		doc.Seen, err = seenRemove(tx, doc.Name)
	case "resume":
		var q resumeQuestion
		q, doc.Seen, err = resumeAsked(tx, doc.Name, world)
		switch {
		case q.Asks:
			q.Pause = yesNo(query.Get("pauseOriginal") != "false")
		case err == nil && query.Has("pauseOriginal"):
			err = notAsked(tx, doc.Name, world)
		}
		doc.ResumeAsks = &q
	case "set":
		if doc.Changes, err = changesOf(tx, doc.Name, world, query["set"], query["default"]); err == nil {
			doc.Seen, err = seenSet(tx, doc.Name, world)
		}
	}
	return err
}

// changesOf are the values that set would change, refused as the change is.
func changesOf(tx *store.AutomationTx, name string, world automationWorld, set, back []string) ([]changedValue, error) {
	row, err := tx.Get(name)
	if err != nil {
		return nil, err
	}
	v, err := settable(tx, row, world)
	if err != nil {
		return nil, err
	}
	given, err := typedValues(v.def, set, back)
	if err != nil {
		return nil, err
	}
	values, err := newValues(v.def, row.Parameters, given)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	before, after := parametersOf(v.def, row.Parameters), parametersOf(v.def, string(b))
	out := []changedValue{}
	for i, p := range before {
		name, _ := p["name"].(string)
		if _, named := given[name]; !named {
			continue
		}
		kind, _ := p["type"].(string)
		label, _ := p["label"].(string)
		if label == "" {
			label = name
		}
		out = append(out, changedValue{Label: visible(label), Before: parameterValue(kind, p["value"]),
			After: parameterValue(kind, after[i]["value"])})
	}
	return out, nil
}

// typedValues reads what a terminal sets, name=value once for each, by the
// types of the parameters, as a start's inputs are read, and the names it takes
// back to their defaults, which are null. A name is there once. name= is the
// empty text, which newValues refuses of every other kind.
func typedValues(d flow.Definition, set, back []string) (map[string]any, error) {
	defs, named := parameterDefs(d), map[string]bool{}
	once := func(name string) error {
		if named[name] {
			return refusing(http.StatusBadRequest, "twice", "parameter", clip(name, 64))
		}
		named[name] = true
		return nil
	}
	for _, s := range set {
		name, _, ok := strings.Cut(s, "=")
		if !ok {
			continue // setInput refuses it
		}
		if err := once(name); err != nil {
			return nil, err
		}
	}
	for _, name := range back {
		if err := once(name); err != nil {
			return nil, err
		}
	}
	sent, err := setInput(defs, startBody{Set: set})
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, name := range back {
		out[name] = nil
	}
	for name, raw := range sent {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

// ─── running a failed run again ──────────────────────────────────────────────

// againSends is what a press from a terminal sends, beside the step and what
// was told.
type againSends struct {
	Version string `json:"version"`
	// Unknown is the yes to the repeated calls: given for those whose result is
	// unknown, and for those that were done as the page gives it.
	Unknown bool `json:"unknown"`
}

// againText is what the page's form shows, a row each and all of them.
type againText struct {
	Step    string `json:"step"`
	Version string `json:"version"`
	// From are the ids of the steps it can go on from, as --step takes one.
	From   string      `json:"from"`
	Inside []insideRow `json:"inside,omitempty"`
	// More is how many places inside there are beyond those listed.
	More    int          `json:"more,omitempty"`
	Beside  *besideRow   `json:"beside,omitempty"`
	Calls   []againCall  `json:"calls,omitempty"`
	Unknown int          `json:"unknown,omitempty"`
	Cleared []clearedRow `json:"cleared,omitempty"`
	Missing []missingRow `json:"missing,omitempty"`
}

type insideRow struct {
	Step string `json:"step"`
	// Item are the numbers of the items it stands in, from the outside in.
	Item string `json:"item"`
}

type besideRow struct {
	ID    string `json:"id"`
	At    string `json:"at"`
	State string `json:"state"`
}

type againCall struct {
	Automation string `json:"automation"`
	Step       string `json:"step"`
	Command    string `json:"command"`
	At         string `json:"at"`
	Result     string `json:"result"`
}

type clearedRow struct {
	Automation string `json:"automation"`
	Step       string `json:"step"`
	Item       string `json:"item"`
	At         string `json:"at"`
	Log        string `json:"log"`
	Result     string `json:"result"`
}

type missingRow struct {
	Automation string `json:"automation"`
	Step       string `json:"step"`
	Name       string `json:"name"`
	Value      string `json:"value"`
}

// chosenAgain is a look from a terminal.
type chosenAgain struct {
	againView
	Send againSends `json:"send"`
	// Blocked: a result is unknown and nobody said to call again.
	Blocked bool      `json:"blocked"`
	Text    againText `json:"text"`
}

// stepOfRunPath is the step a path of a run ends at: "each:1[3]/copy:1" is of
// copy.
func stepOfRunPath(path string) string {
	step, _, _ := strings.Cut(path[strings.LastIndexByte(path, '/')+1:], ":")
	return step
}

var itemForm = regexp.MustCompile(`\[(\d+)\]`)

// itemsOfRunPath are the numbers of the items a path stands in, from the
// outside in: "" for none.
func itemsOfRunPath(path string) string {
	out := []string{}
	for _, m := range itemForm.FindAllStringSubmatch(path, -1) {
		out = append(out, m[1])
	}
	return strings.Join(out, ", ")
}

// againShown puts what the page's form shows into rows. title names a step of
// the automation that is run again.
func againShown(v againView, title func(step string) string) againText {
	out := againText{Step: title(v.Step)}
	from := make([]string, len(v.Steps))
	for i, step := range v.Steps {
		from[i] = visible(step)
	}
	out.From = strings.Join(from, ", ")
	titleOf := func(automation, step string) string {
		if automation == v.Automation {
			return title(step)
		}
		return visible(step)
	}
	for _, path := range v.Inside {
		out.Inside = append(out.Inside, insideRow{Step: title(stepOfRunPath(path)), Item: itemsOfRunPath(path)})
	}
	out.More = max(0, v.InsideTotal-len(v.Inside))
	if b := v.Beside; b != nil {
		out.Beside = &besideRow{ID: b.ID, At: b.At, State: codeWord(runStateWords, b.State)}
	}
	// The calls stand by automation and step, as the page groups them, and in a
	// group those whose result is unknown stand first.
	groups := map[[2]string]int{}
	for _, c := range v.Repeated {
		step := stepOfRunPath(c.Path)
		if c.Cleared {
			// Of the step it was inside, in the flow around it.
			out.Cleared = append(out.Cleared, clearedRow{Automation: c.Automation, Step: title(step), Item: itemsOfRunPath(c.Path),
				At: c.At, Log: "cleared", Result: "unknown"})
			continue
		}
		key := [2]string{c.Automation, step}
		if _, ok := groups[key]; !ok {
			groups[key] = len(groups)
		}
		if c.Result != "done" {
			out.Unknown++
		}
		out.Calls = append(out.Calls, againCall{Automation: c.Automation, Step: step, Command: visible(c.Command), At: c.At,
			Result: c.Result})
	}
	slices.SortStableFunc(out.Calls, func(x, y againCall) int {
		if d := groups[[2]string{x.Automation, x.Step}] - groups[[2]string{y.Automation, y.Step}]; d != 0 {
			return d
		}
		done := func(c againCall) int {
			if c.Result == "done" {
				return 1
			}
			return 0
		}
		return done(x) - done(y)
	})
	for i, c := range out.Calls {
		out.Calls[i].Step = titleOf(c.Automation, c.Step)
	}
	for _, m := range v.Missing {
		out.Missing = append(out.Missing, missingRow{Automation: m.Automation, Step: titleOf(m.Automation, m.Step),
			Name: visible(m.Value), Value: "missing"})
	}
	return out
}

// titleBy names a step by the first of the definitions that has it, as the
// page does: its title, else its id.
func titleBy(definitions ...flow.Definition) func(string) string {
	titles := make([]map[string]string, len(definitions))
	for i, d := range definitions {
		titles[i] = stepTitles(d)
	}
	return func(step string) string {
		for _, of := range titles {
			if title, ok := of[step]; ok {
				if title != "" {
					return visible(title)
				}
				break
			}
		}
		return visible(step)
	}
}

// defaultVersion is the version a press goes on by where none is chosen, as the
// page sets it: the one that runs now where that is another than the run's.
func (a *API) defaultVersion(r *http.Request, id string) (string, error) {
	run, _, _, err := a.autos.AutomationRun(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return itsOwnVersion, nil // the look says why
	} else if err != nil {
		return "", noRun(err)
	}
	world := a.automationInstallation(r.Context())
	out := itsOwnVersion
	err = a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(run.Automation)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		pauses, err := tx.Pauses(run.Automation)
		if err != nil {
			return err
		}
		v, err := automationViewOf(tx, row, pauses, world)
		if err != nil {
			return err
		}
		if s := v.state(); (s == "on" || s == "paused") && v.version.Number != run.Version {
			out = versionNow
		}
		return nil
	})
	return out, err
}

// chooseAgain is the look of a terminal: the page's, with what a press of it
// sends and the form's rows.
func (a *API) chooseAgain(w http.ResponseWriter, r *http.Request, id string) {
	q := r.URL.Query()
	version := q.Get("version")
	if version == "" {
		var err error
		if version, err = a.defaultVersion(r, id); err != nil {
			automationFailed(w, err)
			return
		}
	}
	plan, err := a.planAgain(r, id, q.Get("step"), version)
	if err != nil {
		automationFailed(w, err)
		return
	}
	// A step the chosen version doesn't have keeps the title the run knew it by.
	_, code, _, err := a.autos.AutomationRun(r.Context(), id)
	if err != nil {
		automationFailed(w, noRun(err))
		return
	}
	own, _, _ := flow.Parse(code) // the look has read it
	out := chosenAgain{againView: againViewOf(plan), Send: againSends{Version: version}}
	out.Text = againShown(out.againView, titleBy(plan.Def, own))
	out.Text.Version = strconv.Itoa(plan.Version) + ", old run"
	if version == versionNow {
		out.Text.Version = strconv.Itoa(plan.Version) + ", current"
	}
	said := q.Get("unknown") == "true"
	out.Send.Unknown = len(plan.Repeated) > 0 && (out.Text.Unknown+len(out.Text.Cleared) == 0 || said)
	out.Blocked = out.Text.Unknown+len(out.Text.Cleared) > 0 && !said
	writeJSON(w, http.StatusOK, out)
}
