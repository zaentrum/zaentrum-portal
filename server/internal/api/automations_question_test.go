package api

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A parameter's value in the question is the one it has once the version is
// approved: the kept one where the name, the type and the range are the same,
// else the default.
func TestAutomationsQuestionValues(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("set", parameterized)
	const at = "/automations/zaentrum.set"
	if got := e.asked("zaentrum.set", 1)["values"].(jsonMap); got["batch"] != 20.0 || got["word"] != "x" {
		t.Errorf("before a value is set: %v", got)
	}
	e.approve("zaentrum.set", 1)
	e.must(200, "PATCH", at+"/settings", jsonMap{"parameters": jsonMap{"batch": 50, "full": 60, "word": "night"}})

	// batch gets another range, full another type, word stays. It calls another
	// command too, so it waits.
	next := strings.NewReplacer("most: 200", "most: 300", "type: percent\n    default: 90", "type: int\n    default: 7",
		"command: catalog failed", "command: catalog retry all").Replace(parameterized)
	if !strings.Contains(next, "most: 300") || !strings.Contains(next, "default: 7") || !strings.Contains(next, "retry all") {
		t.Fatal("the flow did not change as meant")
	}
	e.ship("set", next)
	got := e.asked("zaentrum.set", 2)["values"].(jsonMap)
	for name, v := range (jsonMap{"batch": 20.0, "full": 7.0, "word": "night"}) {
		if got[name] != v {
			t.Errorf("%s = %v, want %v", name, got[name], v)
		}
	}
	// What the question showed is what the approval leaves.
	doc := e.approve("zaentrum.set", 2)
	for _, x := range doc["parameters"].([]any) {
		p := x.(jsonMap)
		if !reflect.DeepEqual(p["value"], got[p["name"].(string)]) {
			t.Errorf("%s = %v after the yes, the question said %v", p["name"], p["value"], got[p["name"].(string)])
		}
	}
}

// Before is what the approved version may do, with what its commands declared
// at its approval.
func TestAutomationsQuestionBefore(t *testing.T) {
	e := newAutoEnv(t)
	asks := "flow: 1\ntitle: ask\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: look\n\nsteps:\n" +
		"  - id: look\n    kind: action\n    command: catalog failed\n    next: think\n" +
		"  - id: think\n    kind: model\n    question: \"what of {look.items}\"\n    answer:\n      - name: pick\n        type: text\n"
	serve := func(data ...string) {
		e.catalog.serve(catalogDescriptor(autoCommand("failed", "query", openRead(data...)),
			autoCommand("retry all", "mutation", openChange("title"))))
	}
	serve("title")

	// The runner asks no model and runs no script yet, so no route keeps or
	// approves such a flow: the versions and the approval are kept as they
	// would be.
	e.draft("ask", asks)
	const name = "own.ask"
	version := func(code string) flow.Definition {
		t.Helper()
		d, _, err := flow.Parse(code)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
			_, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: flow.Write(d), Hash: flow.Hash(d),
				CreatedBy: "first", CreatedAt: e.clock()})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := version(asks)
	if q := e.asked(name, 1); q["before"] != nil {
		t.Errorf("nothing was approved: %v", q["before"])
	}
	declared, declaredHash := e.api.automationInstallation(context.Background()).declared(d)
	if err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		return tx.Approve(store.AutomationApproval{Name: name, Number: 1, Declared: declared, DeclaredHash: declaredHash,
			By: "first", At: e.clock()})
	}); err != nil {
		t.Fatal(err)
	}

	// The command declares another kind of data now.
	serve("title", "log")
	q := e.asked(name, 1)
	sends := func(of string) any { return q[of].(jsonMap)["sends"] }
	if !reflect.DeepEqual(sends("before"), []any{"title"}) || !reflect.DeepEqual(sends("mayDo"), []any{"log", "title"}) {
		t.Errorf("sends before %v, now %v", sends("before"), sends("mayDo"))
	}

	// A command that is new through a script.
	version(asks + "  - id: more\n    kind: script\n    calls: [catalog retry all]\n    code: |\n      pass\n")
	q = e.asked(name, 2)
	names := func(of string) []string {
		out := []string{}
		for _, c := range q[of].(jsonMap)["commands"].([]any) {
			out = append(out, c.(jsonMap)["name"].(string))
		}
		return out
	}
	if !reflect.DeepEqual(names("before"), []string{"catalog failed"}) || !reflect.DeepEqual(names("mayDo"), []string{"catalog failed", "catalog retry all"}) {
		t.Errorf("commands before %v, now %v", names("before"), names("mayDo"))
	}
}
