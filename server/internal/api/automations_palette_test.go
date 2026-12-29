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

// The total a command's page declares is a path of its answer (R.C46): offered
// after what the output shows, once, not where it is a secret or lies under
// one; a command without pages has none.
func TestRC47TheTotalOfAPageIsAPathOfTheAnswer(t *testing.T) {
	e := newCallEnv(t)
	paged := func(name, total string, output jsonMap, secrets ...string) jsonMap {
		c := gql(name, "query", "Paged { done: paged { total } }", jsonMap{},
			merged(openRead("title"), jsonMap{"secrets": append([]string{}, secrets...)}),
			jsonMap{"page": jsonMap{"size": "limit", "offset": "offset", "total": total},
				"params": []jsonMap{input("limit", "int", nil), input("offset", "int", nil)}})
		if output != nil {
			c["output"] = output
		}
		return c
	}
	rows := jsonMap{"items": "rows", "columns": []jsonMap{{"heading": "id", "path": "id"}}}
	counted := jsonMap{"fields": []jsonMap{{"label": "in all", "path": "total"}, {"label": "new", "path": "fresh"}}}
	e.catalog.serve(callCatalog(
		paged("behind", "total", jsonMap{"sections": []jsonMap{rows}}),
		paged("shown", "total", counted),
		paged("secret", "total", jsonMap{"sections": []jsonMap{rows}}, "total"),
		paged("under a secret", "count.total", jsonMap{"sections": []jsonMap{rows}}, "count"),
		paged("without output", "total", nil),
		gql("unpaged", "query", "Unpaged { done: unpaged { total } }", jsonMap{}, openRead("title"), jsonMap{"output": jsonMap{"sections": []jsonMap{rows}}})))
	invalidateDiscovery()
	got := map[string]string{}
	for _, s := range e.must(200, "GET", "/automation-steps", nil)["services"].([]any) {
		for _, c := range s.(jsonMap)["commands"].([]any) {
			command := c.(jsonMap)
			b, _ := json.Marshal(command["outputs"])
			got[command["name"].(string)] = string(b)
		}
	}
	const list = `{"columns":[{"label":"id","path":"id"}],"path":"rows"}`
	for name, want := range map[string]string{
		"catalog behind":         `[` + list + `,{"path":"total"}]`,
		"catalog shown":          `[{"label":"in all","path":"total"},{"label":"new","path":"fresh"}]`,
		"catalog secret":         `[` + list + `]`,
		"catalog under a secret": `[` + list + `]`,
		"catalog without output": `[{"path":"total"}]`,
		"catalog unpaged":        `[` + list + `]`,
	} {
		if got[name] != want {
			t.Errorf("%s: %s, want %s", name, got[name], want)
		}
	}
}

// The palette names what a plan's answer holds: by the plan's own output, else
// by the one it borrows with as, nothing where it declares neither, and no
// secret of the command or of the one borrowed from.
func TestRC47AnOutputOfAPlan(t *testing.T) {
	e := newCallEnv(t)
	planned := func(name string, plan jsonMap, secrets ...string) jsonMap {
		plan["body"] = jsonMap{"query": "query Planned { done: planned { due } }", "result": "done"}
		return gql(name, "mutation", "Do { done: do { message } }", jsonMap{}, merged(openChange("title"), jsonMap{"secrets": secrets}),
			jsonMap{"confirm": jsonMap{"plan": plan}, "output": jsonMap{"fields": []jsonMap{{"label": "said", "path": "message"}}}})
	}
	shown := jsonMap{"fields": []jsonMap{{"label": "due", "path": "due"}, {"label": "key", "path": "key"}},
		"sections": []jsonMap{{"items": "rows", "columns": []jsonMap{{"heading": "id", "path": "id"}, {"heading": "pin", "path": "pin"}}}}}
	report := gql("report", "query", "Report { done: report { due } }", jsonMap{}, merged(openRead("title"), jsonMap{"secrets": []string{"rows.pin"}}),
		jsonMap{"output": jsonMap{"fields": []jsonMap{{"label": "titles", "path": "titles"}, {"label": "token", "path": "token"}},
			"sections": []jsonMap{{"items": "rows", "columns": []jsonMap{{"heading": "pin", "path": "pin"}}}}}})
	e.catalog.serve(callCatalog(report,
		planned("own-output", jsonMap{"output": shown}, "key"),
		planned("borrowed", jsonMap{"as": "report"}, "token"),
		planned("own-over-borrowed", jsonMap{"output": shown, "as": "report"}),
		planned("bare", jsonMap{})))
	invalidateDiscovery()
	got := map[string]string{}
	for _, s := range e.must(200, "GET", "/automation-steps", nil)["services"].([]any) {
		for _, c := range s.(jsonMap)["commands"].([]any) {
			command := c.(jsonMap)
			if paths, there := command["planOutputs"]; there {
				b, _ := json.Marshal(paths)
				got[command["name"].(string)] = string(b)
			}
		}
	}
	const own = `[{"label":"due","path":"due"},{"label":"key","path":"key"},{"columns":[{"label":"id","path":"id"},{"label":"pin","path":"pin"}],"path":"rows"}]`
	want := map[string]string{
		"catalog own-output": `[{"label":"due","path":"due"},{"columns":[{"label":"id","path":"id"},{"label":"pin","path":"pin"}],"path":"rows"}]`,
		// Its own secret, and that of the command it borrows from.
		"catalog borrowed":          `[{"label":"titles","path":"titles"},{"path":"rows"}]`,
		"catalog own-over-borrowed": own,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plans' outputs %v", got)
	}
}

// Before the first reading is made, the palette names the catalog among the
// services that did not answer.
func TestRC47BeforeTheFirstReadingTheCatalogHasNotAnswered(t *testing.T) {
	e := newAutoEnv(t)
	release := e.catalog.hold()
	defer release()
	e.asleep = true
	got := e.must(200, "GET", "/automation-steps", nil)["noAnswer"].([]any)
	if !reflect.DeepEqual(got, []any{"catalog"}) {
		t.Errorf("noAnswer %v", got)
	}
}

// An app that was switched off is not asked: the palette names it as no
// service that did not answer.
func TestRC47ASwitchedOffAppDidNotFailToAnswer(t *testing.T) {
	e := newAutoEnv(t)
	e.install()
	noAnswer := func() []any {
		t.Helper()
		return e.must(200, "GET", "/automation-steps", nil)["noAnswer"].([]any)
	}
	e.addon.set(true)
	if got := noAnswer(); !reflect.DeepEqual(got, []any{"example"}) {
		t.Fatalf("not answering: %v", got)
	}
	if _, err := e.st.Pool().Exec(context.Background(), `UPDATE apps SET enabled = false WHERE key = 'example'`); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	if got := noAnswer(); len(got) != 0 {
		t.Errorf("switched off: %v", got)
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
