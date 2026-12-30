package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

func TestFactsOfADescriptorAreHeldToTheirForm(t *testing.T) {
	one := func(edit func(jsonMap)) []any {
		f := jsonMap{"name": "catalog.step.ended", "label": "step ended"}
		if edit != nil {
			edit(f)
		}
		return []any{f}
	}
	read := func(facts any) ([]DeclaredFact, []unreadFact) {
		raw, _ := json.Marshal(facts)
		return declaredFacts(raw)
	}
	got, unread := read(one(func(f jsonMap) {
		f["labels"] = jsonMap{"de": "Schritt"}
		f["data"] = []string{"title", "file", "title"}
		f["schema"] = "/facts/step-ended.json"
		f["another"] = 1
	}))
	if len(unread) != 0 || len(got) != 1 || got[0].Name != "catalog.step.ended" || got[0].Schema != "/facts/step-ended.json" ||
		!slices.Equal(got[0].Data, []string{"file", "title"}) || got[0].Labels["de"] != "Schritt" {
		t.Fatalf("%v %+v", unread, got)
	}
	if got, unread := read(one(nil)); len(unread) != 0 || len(got) != 1 || got[0].Data != nil {
		t.Errorf("no data said: %v %+v", unread, got)
	}
	many := make([]any, mostFacts+1)
	for i := range many {
		many[i] = jsonMap{"name": "a.b" + strings.Repeat("x", i), "label": "x"}
	}
	if got, unread := read(many[:mostFacts]); len(unread) != 0 || len(got) != mostFacts {
		t.Errorf("the most: %v", unread)
	}
	for why, facts := range map[string]any{"no-list": jsonMap{}, "too-many": many} {
		if got, unread := read(facts); len(got) != 0 || !slices.Equal(unread, []unreadFact{{Why: why}}) {
			t.Errorf("%s: %+v, not read %v", why, got, unread)
		}
	}
	long := strings.Repeat("x", mostFactWord)
	for name, c := range map[string]struct {
		facts []any
		why   string
	}{
		"an entry that is null":  {[]any{nil}, "facts[1] form"},
		"an entry that is text":  {[]any{"catalog.step.ended"}, "facts[1] form"},
		"no name":                {one(func(f jsonMap) { delete(f, "name") }), "facts[1] name"},
		"a name of one part":     {one(func(f jsonMap) { f["name"] = "ended" }), "facts[1] name"},
		"a name with capitals":   {one(func(f jsonMap) { f["name"] = "catalog.Ended" }), "facts[1] name"},
		"a name with a space":    {one(func(f jsonMap) { f["name"] = "catalog.step ended" }), "facts[1] name"},
		"a name for any service": {one(func(f jsonMap) { f["name"] = "*.step.ended" }), "facts[1] name"},
		"a name too long":        {one(func(f jsonMap) { f["name"] = "a." + long }), "facts[1] name"},
		"no label":               {one(func(f jsonMap) { delete(f, "label") }), "catalog.step.ended label"},
		"a label of spaces":      {one(func(f jsonMap) { f["label"] = "  " }), "catalog.step.ended label"},
		"a label too long":       {one(func(f jsonMap) { f["label"] = long + "x" }), "catalog.step.ended label"},
		"an empty label":         {one(func(f jsonMap) { f["labels"] = jsonMap{"de": ""} }), "catalog.step.ended label"},
		"labels that are a list": {one(func(f jsonMap) { f["labels"] = []string{"x"} }), "catalog.step.ended form"},
		"data that is none":      {one(func(f jsonMap) { f["data"] = []string{"title", "secret"} }), "catalog.step.ended data"},
		"data that is text":      {one(func(f jsonMap) { f["data"] = "title" }), "catalog.step.ended form"},
		"a schema elsewhere":     {one(func(f jsonMap) { f["schema"] = "https://example.org/s.json" }), "catalog.step.ended schema"},
		"a schema at a host":     {one(func(f jsonMap) { f["schema"] = "//example.org/s.json" }), "catalog.step.ended schema"},
		"a schema relative":      {one(func(f jsonMap) { f["schema"] = "s.json" }), "catalog.step.ended schema"},
		"a schema with a query":  {one(func(f jsonMap) { f["schema"] = "/s.json?a=1" }), "catalog.step.ended schema"},
		"a schema with a part":   {one(func(f jsonMap) { f["schema"] = "/s.json#a" }), "catalog.step.ended schema"},
		"a schema with a back":   {one(func(f jsonMap) { f["schema"] = `/\example.org` }), "catalog.step.ended schema"},
		"a schema with a space":  {one(func(f jsonMap) { f["schema"] = "/s .json" }), "catalog.step.ended schema"},
		"a schema with a break":  {one(func(f jsonMap) { f["schema"] = "/s\n.json" }), "catalog.step.ended schema"},
		"a schema too long":      {one(func(f jsonMap) { f["schema"] = "/" + long }), "catalog.step.ended schema"},
	} {
		// It closes itself alone: the one before it and the one after are read.
		list := slices.Concat([]any{jsonMap{"name": "a.first", "label": "x"}}, c.facts, []any{jsonMap{"name": "a.last", "label": "x"}})
		got, unread := read(list)
		if len(got) != 2 || got[0].Name != "a.first" || got[1].Name != "a.last" {
			t.Errorf("%s: read %+v", name, got)
		}
		if len(unread) != 1 || unread[0].Name+" "+unread[0].Why != c.why {
			t.Errorf("%s: not read %v, want %s", name, unread, c.why)
		}
	}
	// A name the list has twice is neither's, whichever of them is right.
	got, unread = read(slices.Concat(one(nil), []any{jsonMap{"name": "a.other", "label": "x"}}, one(func(f jsonMap) { f["label"] = "" }), one(nil)))
	if len(got) != 1 || got[0].Name != "a.other" || !slices.Equal(unread, []unreadFact{{"catalog.step.ended", "twice"},
		{"catalog.step.ended", "label"}, {"catalog.step.ended", "twice"}}) {
		t.Errorf("twice: %+v, not read %v", got, unread)
	}
}

// One entry of facts[] in a wrong form takes nothing of the service with it, and
// the palette says which it is; nor does a facts[] that is no list.
func TestAFactInAWrongFormClosesItselfAlone(t *testing.T) {
	e := newAutoEnv(t)
	e.install()
	e.addon.file("/seen.json", `{"type":"object","properties":{"by":{"type":"string"}}}`)
	good := jsonMap{"name": "example.item.seen", "label": "seen", "schema": "/seen.json"}
	said := func(facts any) (names, commands []string, unread string) {
		t.Helper()
		d := exampleDescriptor()
		d["facts"] = facts
		e.addon.serve(d)
		out := e.must(200, "GET", "/automation-steps", nil)
		for _, x := range out["services"].([]any) {
			if s := x.(jsonMap); s["service"] == "example" {
				for _, c := range s["commands"].([]any) {
					commands = append(commands, c.(jsonMap)["name"].(string))
				}
			}
		}
		if rec := e.do(nil, "GET", "/cli/discovery?capabilityVersion=2", nil); !strings.Contains(rec.Body.String(), `"service":"example"`) {
			t.Errorf("the service is gone from the discovery: %s", rec.Body)
		}
		b, _ := json.Marshal(out["factsUnread"])
		return factNamesOf(t, out), commands, string(b)
	}
	_, all, unread := said([]jsonMap{good})
	if len(all) == 0 || unread != "[]" {
		t.Fatalf("with a good one: commands %v, not read %s", all, unread)
	}
	names, commands, unread := said([]jsonMap{{"name": "example.later", "label": "x", "data": []string{"title", "a-later-kind"}}, good})
	if !slices.Equal(names, []string{"example.item.seen"}) || !slices.Equal(commands, all) ||
		unread != `[{"name":"example.later","service":"example","title":"Example","why":"data"}]` {
		t.Errorf("with a kind of data that is none: facts %v, commands %v, not read %s", names, commands, unread)
	}
	names, commands, unread = said("none")
	if len(names) != 0 || !slices.Equal(commands, all) || unread != `[{"name":"","service":"example","title":"Example","why":"no-list"}]` {
		t.Errorf("with no list: facts %v, commands %v, not read %s", names, commands, unread)
	}
}

// All schemas of one service have one time together, and slots of their own:
// an addon with a hundred that nobody answers takes the catalog's fact nothing.
func TestAServiceWhoseSchemasNobodyAnswersIsSlowForItselfAlone(t *testing.T) {
	e := newAutoEnv(t)
	e.catalog.file("/facts/step-ended.json", stepSchema)
	e.catalog.serve(factsDescriptor(stepEnded()))
	e.install()
	e.addon.mu.Lock()
	e.addon.call = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	e.addon.mu.Unlock()
	d := exampleDescriptor()
	facts := []jsonMap{}
	for i := range mostFacts {
		facts = append(facts, jsonMap{"name": fmt.Sprintf("example.n%d", i), "label": "x", "schema": fmt.Sprintf("/slow/%d", i)})
	}
	d["facts"] = facts
	e.addon.serve(d)
	invalidateDiscovery()
	began := time.Now()
	if rec := e.do(nil, "GET", "/cli/discovery?capabilityVersion=2", nil); rec.Code != 200 {
		t.Fatalf("discovery = %d", rec.Code)
	}
	if took := time.Since(began); took > factSchemasWithin+1500*time.Millisecond {
		t.Errorf("the reading took %s", took)
	}
	out := e.must(200, "GET", "/automation-steps", nil)
	if n := len(out["facts"].([]any)); n != mostFacts+1 {
		t.Errorf("%d facts", n)
	}
	for _, x := range out["facts"].([]any) {
		if f := x.(jsonMap); f["name"] == "catalog.step.ended" && len(f["fields"].([]any)) != 3 {
			t.Errorf("the catalog's fact lost its fields: %v", f)
		}
	}
}

// stepSchema is a fact's schema as a service answers it.
const stepSchema = `{"$defs":{"state":{"enum":["done","failed"]}},"type":"object","properties":{
	"itemId":{"type":"string"},"state":{"$ref":"#/$defs/state"},"reasons":{"type":"array","items":{"type":"string"}}}}`

func factsDescriptor(facts ...jsonMap) jsonMap {
	d := catalogDescriptor()
	d["facts"] = facts
	return d
}

func stepEnded() jsonMap {
	return jsonMap{"name": "catalog.step.ended", "label": "step ended", "labels": jsonMap{"de": "Schritt beendet"},
		"data": []string{"title", "file"}, "schema": "/facts/step-ended.json"}
}

func factNamesOf(t *testing.T, palette jsonMap) []string {
	t.Helper()
	out := []string{}
	for _, x := range palette["facts"].([]any) {
		out = append(out, x.(jsonMap)["name"].(string))
	}
	return out
}

func TestThePaletteSaysTheFactsWithTheirFields(t *testing.T) {
	e := newAutoEnv(t)
	e.catalog.file("/facts/step-ended.json", stepSchema)
	e.catalog.file("/facts/list.json", `[1]`)
	e.catalog.file("/facts/half.json", `{"properties":{"a":{"type":"string"}},"$ref":"other.json"}`)
	e.catalog.file("/facts/large.json", `{"properties":{"a":{"type":"string"}},"description":"`+strings.Repeat("x", platformDescriptorLimit)+`"}`)
	e.catalog.serve(factsDescriptor(stepEnded(),
		jsonMap{"name": "catalog.item.removed", "label": "title removed", "data": []string{}},
		jsonMap{"name": "catalog.z.gone", "label": "z", "schema": "/facts/gone.json"},
		jsonMap{"name": "catalog.z.list", "label": "z", "schema": "/facts/list.json"},
		jsonMap{"name": "catalog.z.half", "label": "z", "schema": "/facts/half.json"},
		jsonMap{"name": "catalog.z.large", "label": "z", "schema": "/facts/large.json"},
		jsonMap{"name": "shared.thing.happened", "label": "of the catalog"}))
	// An addon declares one of its own, and one whose name the catalog has too.
	addon := exampleDescriptor()
	addon["facts"] = []jsonMap{
		{"name": "example.item.seen", "label": "seen", "schema": "/schema.json"},
		{"name": "shared.thing.happened", "label": "of the addon"},
	}
	e.install()
	e.addon.file("/schema.json", `{"type":"object","properties":{"by":{"type":"string"}}}`)
	e.addon.serve(addon)

	out := e.must(200, "GET", "/automation-steps", nil)
	want := []string{"catalog.item.removed", "catalog.step.ended", "catalog.z.gone", "catalog.z.half", "catalog.z.large", "catalog.z.list", "example.item.seen"}
	if got := factNamesOf(t, out); !slices.Equal(got, want) {
		t.Fatalf("the facts %v", got)
	}
	said := map[string]string{}
	for _, x := range out["facts"].([]any) {
		b, _ := json.Marshal(x)
		said[x.(jsonMap)["name"].(string)] = string(b)
	}
	for name, want := range map[string]string{
		"catalog.step.ended": `{"data":["file","title"],"fields":[{"path":"itemId","type":"string"},{"path":"reasons","type":"list"},` +
			`{"path":"state","type":"string","values":["done","failed"]}],"label":"step ended","labels":{"de":"Schritt beendet"},` +
			`"name":"catalog.step.ended","service":"catalog"}`,
		"catalog.item.removed": `{"data":[],"fields":[],"label":"title removed","labels":{},"name":"catalog.item.removed","service":"catalog"}`,
		"catalog.z.gone":       `{"data":null,"fields":[],"label":"z","labels":{},"name":"catalog.z.gone","service":"catalog"}`,
		"catalog.z.list":       `{"data":null,"fields":[],"label":"z","labels":{},"name":"catalog.z.list","service":"catalog"}`,
		"catalog.z.large":      `{"data":null,"fields":[],"label":"z","labels":{},"name":"catalog.z.large","service":"catalog"}`,
		"catalog.z.half":       `{"data":null,"fields":[{"path":"a","type":"string"}],"label":"z","labels":{},"name":"catalog.z.half","service":"catalog"}`,
		"example.item.seen":    `{"data":null,"fields":[{"path":"by","type":"string"}],"label":"seen","labels":{},"name":"example.item.seen","service":"example","title":"Example"}`,
	} {
		if said[name] != want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, said[name], want)
		}
	}
	if n := e.addon.count("/schema.json"); n != 1 {
		t.Errorf("the addon's schema was asked %d times in one reading", n)
	}
	// A schema that could not be followed to its end calls no field unknown.
	world := e.api.automationInstallation(context.Background())
	if f := world.inst.Facts["catalog.z.half"]; f.Fields != nil {
		t.Errorf("held to fields of half a schema: %v", f.Fields)
	}
	if f := world.inst.Facts["catalog.step.ended"]; len(f.Fields) != 3 || !slices.Equal(f.Data, []string{"file", "title"}) {
		t.Errorf("%+v", f)
	}
	// Discovery passes none of them on.
	rec := e.do(nil, "GET", "/cli/discovery?capabilityVersion=2", nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "catalog.step.ended") {
		t.Errorf("discovery = %d %s", rec.Code, rec.Body)
	}
}

// waitsFor is a flow by hand that waits for a fact, which a where narrows.
func waitsFor(title, fact, where string) string {
	out := "flow: 1\ntitle: " + title + "\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: only\n\nsteps:\n  - id: only\n    kind: wait\n    fact: " + fact + "\n"
	if where != "" {
		out += "    where:\n      " + where + "\n"
	}
	return out
}

func problemsOf(t *testing.T, e *autoEnv, name string) []string {
	t.Helper()
	out := []string{}
	for _, x := range e.must(200, "GET", "/automations/"+name+"/draft", nil)["problems"].([]any) {
		p := x.(jsonMap)
		out = append(out, p["path"].(string)+" "+p["code"].(string))
	}
	slices.Sort(out)
	return out
}

func TestAFactNobodyOffersIsAProblemOfADraft(t *testing.T) {
	e := newAutoEnv(t)
	e.catalog.file("/facts/step-ended.json", stepSchema)
	e.catalog.serve(factsDescriptor(stepEnded()))
	e.draft("good", waitsFor("good", "catalog.step.ended", "state: done"))
	e.draft("field", waitsFor("field", "catalog.step.ended", "stat: done"))
	e.draft("gone", waitsFor("gone", "catalog.gone.thing", "stat: done"))
	// The wait itself does not run yet.
	for name, want := range map[string][]string{
		"own.good":  {"steps/only/fact not-yet"},
		"own.field": {"steps/only/fact not-yet", "steps/only/where/stat not-offered"},
		"own.gone":  {"steps/only/fact not-offered", "steps/only/fact not-yet"},
	} {
		if got := problemsOf(t, e, name); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	// A service that doesn't answer makes no problem.
	e.catalog.set(true)
	if got := problemsOf(t, e, "own.gone"); !slices.Equal(got, []string{"steps/only/fact not-yet"}) {
		t.Errorf("the catalog is away: %v", got)
	}
	e.catalog.set(false)
	// Nor does an installed addon that is away, which may offer it.
	e.install()
	e.addon.set(true)
	if got := problemsOf(t, e, "own.gone"); !slices.Equal(got, []string{"steps/only/fact not-yet"}) {
		t.Errorf("an addon is away: %v", got)
	}
	e.addon.set(false)
	if got := problemsOf(t, e, "own.gone"); len(got) != 2 {
		t.Errorf("all answer: %v", got)
	}
	// A fact that breaks its form is offered by nobody.
	broken := stepEnded()
	broken["data"] = []string{"later"}
	e.catalog.serve(factsDescriptor(broken))
	if got := problemsOf(t, e, "own.good"); !slices.Equal(got, []string{"steps/only/fact not-offered", "steps/only/fact not-yet"}) {
		t.Errorf("its declaration breaks a rule: %v", got)
	}
}

// standing makes an automation of the installation's own that is approved,
// without the check: one that names a fact can't be published yet.
func standing(t *testing.T, e *autoEnv, name, code string) (approval int64) {
	t.Helper()
	ctx := context.Background()
	d, _, err := flow.Parse(code)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	err = e.st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
		if err := tx.Create(store.Automation{Name: name, Origin: "own", Title: name, CreatedBy: "first", CreatedAt: now}); err != nil {
			return err
		}
		number, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: code, Hash: flow.Hash(d), CreatedBy: "first", CreatedAt: now})
		if err != nil {
			return err
		}
		return tx.Approve(store.AutomationApproval{Name: name, Number: number, Declared: "{}", DeclaredHash: "x", By: "first", At: now})
	})
	if err != nil {
		t.Fatal(err)
	}
	versions, _, err := e.st.StandingVersions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		if v.Name == name {
			return v.Approval
		}
	}
	t.Fatalf("%s does not stand", name)
	return 0
}

func TestTheFactsThatAreNamedAreThoseOfStandingVersionsAndRunsThatGoOn(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	names := &factNames{a: e.api, standing: map[int64][]string{}, running: map[string][]string{}}
	read := func() []string {
		t.Helper()
		got, err := names.read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := read(); len(got) != 0 {
		t.Fatalf("none yet: %v", got)
	}
	both := "flow: 1\ntitle: both\nstarts:\n  - id: by-hand\n    kind: hand\n    next: only\n  - id: by-fact\n    kind: fact\n    fact: catalog.item.added\n    next: only\n" +
		"steps:\n  - id: only\n    kind: wait\n    fact: catalog.step.ended\n"
	approval := standing(t, e, "own.both", both)
	standing(t, e, "own.wait", waitsFor("wait", "catalog.item.removed", ""))
	// A draft names none.
	e.draft("drafted", waitsFor("drafted", "catalog.never.named", ""))
	want := []string{"catalog.item.added", "catalog.item.removed", "catalog.step.ended"}
	if got := read(); !slices.Equal(got, want) {
		t.Fatalf("of the standing versions: %v", got)
	}
	// A run goes on, paused too, and its automation stands no more.
	err := e.st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
		if _, err := tx.Get("own.both"); err != nil {
			return err
		}
		d, _, _ := flow.Parse(both)
		_, _, err := runner.Begin(tx, runner.Asked{Automation: "own.both", Approval: approval, Version: 1, Code: both, Declared: "{}", Def: d, Start: "by-hand"})
		if err != nil {
			return err
		}
		if err := tx.Pause(store.AutomationPause{Name: "own.both", Kind: "admin", Who: "first", ByName: "first", At: time.Now()}); err != nil {
			return err
		}
		return tx.Withdraw("own.both", "first", time.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := read(); !slices.Equal(got, want) {
		t.Errorf("with a run that goes on: %v", got)
	}
	if _, err := runner.EndAll(ctx, e.st, "switched-off"); err != nil {
		t.Fatal(err)
	}
	if got := read(); !slices.Equal(got, []string{"catalog.item.removed"}) {
		t.Errorf("once it ended: %v", got)
	}
}

// With no broker every name is away, the list says so, and the rest goes on.
func TestTheListSaysWhichFactsAreAway(t *testing.T) {
	defer func(look, again time.Duration) { factLook, factAgain = look, again }(factLook, factAgain)
	factLook, factAgain = 20*time.Millisecond, 20*time.Millisecond
	e := newAutoEnv(t)
	if got := e.must(200, "GET", "/automations", nil)["factsAway"]; got == nil || len(got.([]any)) != 0 {
		t.Fatalf("with the runner off: %v", got)
	}
	e.on = true
	e.start()
	standing(t, e, "own.wait", waitsFor("wait", "catalog.item.removed", ""))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.RunRuns(ctx)
	}()
	defer func() {
		cancel()
		<-done
		if got := e.must(200, "GET", "/automations", nil)["factsAway"].([]any); len(got) != 0 {
			t.Errorf("after the runner: %v", got)
		}
	}()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for end := time.Now().Add(30 * time.Second); ; <-tick.C {
		got := []string{}
		for _, x := range e.must(200, "GET", "/automations", nil)["factsAway"].([]any) {
			got = append(got, x.(string))
		}
		if slices.Equal(got, []string{"catalog.item.removed"}) {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("away: %v", got)
		}
	}
}
