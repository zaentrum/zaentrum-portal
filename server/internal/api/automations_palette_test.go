package api

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

// What the palette says of a command's answer, and what it says of
// portal-api's own to an automation.

// A sentence that names what the command was given names no path of its
// answer. Two parts over one list are one output, with the columns of both.
// No secret is offered, nor anything under one.
func TestRC47AnOutputIsAPathOfTheAnswer(t *testing.T) {
	declared := json.RawMessage(`{"sections": [
		{"lines": [{"text": "no title matches {input.id}: {count}"}, {"text": "{ input.step | count }"}]},
		{"items": "rows", "columns": [{"heading": "a", "path": "a"}, {"heading": "t", "path": "token"}]},
		{"items": "rows", "columns": [{"heading": "b", "path": "b"}, {"heading": "again", "path": "a"}]},
		{"fields": [{"label": "token", "path": "link.token"}, {"label": "deep", "path": "link.token.value"},
			{"label": "url", "path": "link.url"}]}]}`)
	got := outputPaths(declared, []string{"rows.token", "link.token"})
	want := []paletteOutput{
		{Path: "count"},
		{Path: "rows", Columns: []paletteOutput{{Path: "a", Label: "a"}, {Path: "b", Label: "b"}}},
		{Path: "link.url", Label: "url"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("outputs %+v", got)
	}
	if got := outputPaths(declared, []string{""}); len(got) != 0 {
		t.Errorf("of an answer that is all secret: %+v", got)
	}
}

// An automation is offered of portal-api's own storage what a pass gets: the
// palette, the check of a flow and the call go by the same. What zae reads is
// as it was.
func TestRC47TheStorageOfAnAutomationIsWhatItsPassGets(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("portal storage")

	outputs, inputs := []string{}, []string{}
	for _, s := range e.must(200, "GET", "/automation-steps", nil)["services"].([]any) {
		for _, c := range s.(jsonMap)["commands"].([]any) {
			if c.(jsonMap)["name"] != "portal storage" {
				continue
			}
			for _, o := range c.(jsonMap)["outputs"].([]any) {
				outputs = append(outputs, o.(jsonMap)["path"].(string))
			}
			for _, i := range c.(jsonMap)["inputs"].([]any) {
				inputs = append(inputs, i.(jsonMap)["name"].(string))
			}
		}
	}
	slices.Sort(outputs)
	if want := []string{"databases", "measuringError", "volumes"}; !slices.Equal(outputs, want) {
		t.Errorf("outputs %v, want %v", outputs, want)
	}
	if len(inputs) != 0 {
		t.Errorf("inputs %v", inputs)
	}

	// What it is offered is in the answer it gets.
	got, ok := e.call(run, "portal storage", nil).(callAnswered)
	if !ok {
		t.Fatalf("no answer")
	}
	var said jsonMap
	if err := json.Unmarshal(got.Answer, &said); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"databases", "volumes"} {
		if _, there := said[path]; !there {
			t.Errorf("the answer has no %s", path)
		}
	}

	for _, name := range []string{"limit", "offset"} {
		end := e.call(run, "portal storage", map[string]any{name: 5})
		if end != callEnd(callRefused{Code: "not-declared"}) {
			t.Errorf("%s: %#v", name, end)
		}
	}
	draft := e.must(201, "POST", "/automations", jsonMap{"title": "paged", "key": "paged",
		"code": flowOf("Paged", "portal storage") + "    with:\n      limit: 5\n"})
	if problems, _ := json.Marshal(draft["problems"]); len(draft["problems"].([]any)) == 0 {
		t.Errorf("a flow that gives it a limit is in order: %s", problems)
	}

	world := e.api.automationInstallation(context.Background())
	if in := world.inst.Commands["portal storage"].Inputs; len(in) != 0 {
		t.Errorf("the check of a flow knows %v", in)
	}
	for _, c := range ownDescriptor().Commands {
		if c.Name == "storage" && (len(c.Params) != 2 || !given(c.Page)) {
			t.Errorf("what zae reads has %d inputs", len(c.Params))
		}
	}
}
