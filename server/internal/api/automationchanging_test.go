package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// The commands that change automations from a terminal, on the routes the pages
// use: what their questions read, what their calls are held to, and that a page
// gets what it got.

// asJSON is a value as JSON, to hold it whole to a text.
func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var seenForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// shown reads what a question of a command shows, and answers it with what its
// call is held to.
func (e *autoEnv) shown(target string) (doc jsonMap, seen string) {
	e.t.Helper()
	doc = e.must(200, "GET", target, nil)
	seen, _ = doc["seen"].(string)
	if !seenForm.MatchString(seen) {
		e.t.Fatalf("GET %s: seen = %q", target, seen)
	}
	return doc, seen
}

// outdated is a call whose question showed something else than what holds: it is
// refused in the page's words, and no person's name is said.
func (e *autoEnv) outdated(method, target string, body any) {
	e.t.Helper()
	out := e.must(409, method, target, body)
	if got := asJSON(out); got != `{"error":"changed-meanwhile","message":"question: outdated","values":{"at":"","by":""}}` {
		e.t.Errorf("%s %s: %s", method, target, got)
	}
}

func TestTheChangingCommandsAreAnAdminsAndNoAutomations(t *testing.T) {
	e := newAutoEnv(t)
	own, there := ownDescriptor(), e.discovered("portal")
	of := map[string]Command{}
	for _, c := range own.Commands {
		of[c.Name] = c
	}
	want := map[string]string{
		"automations switch": "PATCH /automations/settings", "automations import": "PUT /automations/{name}/draft?for=import",
		"automations withdraw": "POST /automations/{name}/withdraw", "automations copy": "POST /automations/{name}/copy",
		"automations resume-restored": "POST /automations/resume-restored", "automations remove": "DELETE /automations/{name}",
		"automations set": "PATCH /automations/{name}/settings", "automations again": "POST /automation-runs/{id}/again",
		"automations notices read":     "POST /automation-notices/{id}/read",
		"automations notices read-all": "POST /automation-notices/read-all",
	}
	got := map[string]string{}
	for _, c := range changingCommands() {
		got[c.Name] = c.Method + " " + c.Path
		if c.Role != "admin" || c.Auto != nil || bool(c.Key) || c.Confirm == nil || c.Output == nil {
			t.Errorf("%s: role %q, auto %v, key %v, asks %v", c.Name, c.Role, c.Auto, c.Key, c.Confirm != nil)
		}
		if said, why := closedTo(own, of[c.Name]); said {
			t.Errorf("%s says something for automations: %q", c.Name, why)
		}
		if _, ok := there[c.Name]; !ok {
			t.Errorf("%s: not in the document", c.Name)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the commands: %v", got)
	}

	// An automation resumes as it did: nothing is asked of its pass, and no
	// input is there for it. A person is asked.
	plain := pauseCommand("resume", "resumes an automation")
	passed, lacks := forPass(of["automations resume"])
	if !reflect.DeepEqual(passed, plain) || len(lacks) != 0 {
		t.Errorf("a pass gets %+v without %v", passed, lacks)
	}
	if string(plain.Confirm) != "{}" || plain.Body != nil || len(plain.Params) != 1 {
		t.Errorf("the plain one: %+v", plain)
	}
	if c := of["automations resume"]; len(c.Params) != 2 || c.Params[1].Name != "pauseOriginal" || c.Body == nil || c.Auto == nil || !c.Auto.Key ||
		!slices.Contains(portalOpen, c.Name) {
		t.Errorf("a person gets %+v", c)
	}
	world := e.api.automationInstallation(context.Background())
	if in := world.inst.Commands["portal automations resume"].Inputs; !reflect.DeepEqual(in, map[string]bool{"name": true}) {
		t.Errorf("the check of a flow knows %v", in)
	}
	for _, c := range changingCommands() {
		if world.inst.Commands["portal "+c.Name].Closed == "" {
			t.Errorf("a flow may call %s", c.Name)
		}
	}
}

// What is new in an answer is there only where a question asks for it.
func TestAPageReadsWhatItRead(t *testing.T) {
	e := newAutoEnv(t)
	name := e.kept("sweep", "sweeping")
	e.draft("new", flowOf("new", "catalog nothing"))
	for target, not := range map[string][]string{
		"/automations":                            {"restore", "seen"},
		"/automations/" + name:                    {"seen", "copying", "resumeAsks", "changes"},
		"/automations/own.new/draft":              {"text"},
		"/automation-notices":                     {"seen"},
		"/automations/" + name + "?for=nothing":   {"seen", "copying", "resumeAsks", "changes"},
		"/automations?for=withdraw":               {"restore", "seen"},
		"/automations/own.new/draft?for=withdraw": {"text"},
	} {
		doc := e.must(200, "GET", target, nil)
		for _, member := range not {
			if _, there := doc[member]; there {
				t.Errorf("GET %s holds %s", target, member)
			}
		}
	}
}

func TestWithdrawIsHeldToTheApprovalItShowed(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("sweep", flowOf("sweeping", "catalog failed"))
	e.publish("own.sweep")
	doc, old := e.shown("/automations/own.sweep?for=withdraw")
	if text := doc["text"].(jsonMap); doc["name"] != "own.sweep" || text["version"] != "1" || text["state"] != "on" {
		t.Errorf("the question: %v %v", doc["name"], text)
	}
	// Published again since: another approval stands.
	e.save("own.sweep", flowOf("sweeping more", "catalog failed"))
	e.publish("own.sweep")
	e.outdated("POST", "/automations/own.sweep/withdraw?seen="+old, nil)
	e.is("own.sweep", "on", 2, 0)
	_, seen := e.shown("/automations/own.sweep?for=withdraw")
	if doc := e.must(200, "POST", "/automations/own.sweep/withdraw?seen="+seen, nil); doc["state"] != "waiting" {
		t.Errorf("withdrawn: %v", doc["state"])
	}
	// Nothing stands now: what was seen is no longer so.
	e.outdated("POST", "/automations/own.sweep/withdraw?seen="+seen, nil)
	e.refused(409, "not-approved", "POST", "/automations/own.sweep/withdraw", nil)
}

func TestCopyIsHeldToWhatItShowed(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("set", parameterized)
	e.approve("zaentrum.set", 1)
	e.must(200, "PATCH", "/automations/zaentrum.set/settings", jsonMap{"parameters": jsonMap{"batch": 7}})
	doc, old := e.shown("/automations/zaentrum.set?for=copy")
	if doc["copying"] != "1" || doc["title"] != "set" {
		t.Errorf("the question: %v %v", doc["copying"], doc["title"])
	}
	if first := asJSON(doc["text"].(jsonMap)["parameters"].([]any)[0]); first != `{"default":"20","label":"batch","value":"7"}` {
		t.Errorf("its first parameter: %s", first)
	}
	body := jsonMap{"title": "mine", "key": "set"}
	// A value that was changed since goes with the copy, which nobody saw.
	e.must(200, "PATCH", "/automations/zaentrum.set/settings", jsonMap{"parameters": jsonMap{"batch": 8}})
	e.outdated("POST", "/automations/zaentrum.set/copy?seen="+old, body)
	e.refused(404, "no-automation", "GET", "/automations/own.set", nil)
	_, seen := e.shown("/automations/zaentrum.set?for=copy")
	if doc := e.must(201, "POST", "/automations/zaentrum.set/copy?seen="+seen, body); doc["name"] != "own.set" || !strings.Contains(values(doc), `"batch":8`) {
		t.Errorf("the copy: %v", doc)
	}

	// Of a draft the draft is copied, as it was shown.
	e.draft("d", flowOf("d", "catalog failed"))
	doc, old = e.shown("/automations/own.d?for=copy")
	if doc["copying"] != "draft" {
		t.Errorf("copying %v", doc["copying"])
	}
	e.save("own.d", flowOf("d", "catalog rename"))
	e.outdated("POST", "/automations/own.d/copy?seen="+old, jsonMap{"title": "two", "key": "two"})
	e.refused(404, "no-automation", "GET", "/automations/own.two", nil)
	_, seen = e.shown("/automations/own.d?for=copy")
	e.must(201, "POST", "/automations/own.d/copy?seen="+seen, jsonMap{"title": "two", "key": "two"})
}

func TestRemoveIsHeldToWhatItShowed(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("gone", flowOf("gone", "catalog failed"))
	doc, old := e.shown("/automations/own.gone?for=remove")
	if doc["from"] != "own" || doc["name"] != "own.gone" {
		t.Errorf("the question: %v %v", doc["from"], doc["name"])
	}
	e.save("own.gone", flowOf("gone", "catalog rename"))
	e.outdated("DELETE", "/automations/own.gone?seen="+old, nil)
	_, seen := e.shown("/automations/own.gone?for=remove")
	if got := asJSON(e.must(200, "DELETE", "/automations/own.gone?seen="+seen, nil)); got != `{"name":"own.gone","state":"removed"}` {
		t.Errorf("removed: %s", got)
	}
	e.refused(404, "no-automation", "GET", "/automations/own.gone", nil)

	// The approval is part of what is deleted: withdrawn since, it is another
	// question.
	e.draft("stands", flowOf("stands", "catalog failed"))
	e.publish("own.stands")
	_, old = e.shown("/automations/own.stands?for=remove")
	e.must(200, "POST", "/automations/own.stands/withdraw", nil)
	e.outdated("DELETE", "/automations/own.stands?seen="+old, nil)
	e.must(200, "GET", "/automations/own.stands", nil)

	// A page is answered nothing, as it was.
	e.draft("page", flowOf("page", "catalog failed"))
	if rec := e.do(adminOne, "DELETE", "/automations/own.page", nil); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("the page: %d %s", rec.Code, rec.Body)
	}

	// One that ships is removed by no one, and its question says from where it
	// is.
	e.ship("set", parameterized)
	doc, seen = e.shown("/automations/zaentrum.set?for=remove")
	if doc["from"] != "platform" {
		t.Errorf("from %v", doc["from"])
	}
	e.refused(409, "not-own", "DELETE", "/automations/zaentrum.set?seen="+seen, nil)
}

func TestSetShowsBeforeAndAfter(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("set", parameterized)
	e.approve("zaentrum.set", 1)
	const at, settings = "/automations/zaentrum.set?for=set", "/automations/zaentrum.set/settings"
	asked := func(set ...string) string { return at + "&" + url.Values{"set": set}.Encode() }
	set := []string{"batch=7", "full=80", "longest=3h", "at=04:00", "all=true", "which=b"}
	doc, old := e.shown(asked(set...))
	want := `[{"after":"7","before":"20","label":"batch"},{"after":"80 %","before":"90 %","label":"full"},` +
		`{"after":"3 hours","before":"12 hours","label":"longest"},{"after":"04:00","before":"03:00","label":"at"},` +
		`{"after":"yes","before":"no","label":"all"},{"after":"b","before":"a","label":"which"}]`
	if got := asJSON(doc["changes"]); got != want {
		t.Errorf("changes: %s", got)
	}
	// Only what is set is listed, and nothing is changed by the question.
	if doc, _ := e.shown(asked("which=a")); asJSON(doc["changes"]) != `[{"after":"a","before":"a","label":"which"}]` {
		t.Errorf("one: %s", asJSON(doc["changes"]))
	}
	if got := values(e.must(200, "GET", "/automations/zaentrum.set", nil)); !strings.Contains(got, `"batch":20`) {
		t.Errorf("after the question: %s", got)
	}

	// The question refuses what the change would.
	for _, c := range []struct {
		code, values string
		set          []string
	}{
		{"no-parameter", `{"parameter":"none"}`, []string{"none=1"}},
		{"value", `{"least":1,"most":200,"parameter":"batch"}`, []string{"batch=0"}},
		{"value", `{"least":1,"most":200,"parameter":"batch"}`, []string{"batch=many"}},
		{"body", `{}`, []string{"batch"}},
		{"twice", `{"parameter":"batch"}`, []string{"batch=1", "batch=2"}},
		// name= is the empty text, which is no value of any other kind.
		{"value", `{"least":1,"most":200,"parameter":"batch"}`, []string{"batch="}},
		{"value", `{"least":null,"most":null,"parameter":"full"}`, []string{"full="}},
		{"value", `{"least":null,"most":"2d","parameter":"longest"}`, []string{"longest="}},
		{"value", `{"least":null,"most":null,"parameter":"at"}`, []string{"at="}},
		{"value", `{"least":null,"most":null,"parameter":"all"}`, []string{"all="}},
		{"value", `{"least":null,"most":null,"parameter":"which"}`, []string{"which="}},
	} {
		if got := asJSON(e.refused(400, c.code, "GET", asked(c.set...), nil)); got != c.values {
			t.Errorf("%v: %s", c.set, got)
		}
		if got := asJSON(e.refused(400, c.code, "PATCH", settings, jsonMap{"set": c.set})); got != c.values {
			t.Errorf("%v, the change: %s", c.set, got)
		}
	}
	e.refused(400, "body", "PATCH", settings, jsonMap{"set": []string{"batch=7"}, "parameters": jsonMap{"batch": 7}})
	e.refused(400, "body", "PATCH", settings, jsonMap{"default": []string{"batch"}, "parameters": jsonMap{"batch": 7}})
	// A name is there once, whether it is set or taken back.
	for _, c := range []struct {
		code      string
		set, back []string
	}{
		{"twice", []string{"batch=1"}, []string{"batch"}},
		{"twice", nil, []string{"batch", "batch"}},
		{"no-parameter", nil, []string{"none"}},
	} {
		name := "batch"
		if c.code == "no-parameter" {
			name = "none"
		}
		got := e.must(400, "GET", at+"&"+url.Values{"set": c.set, "default": c.back}.Encode(), nil)
		if got["error"] != c.code || asJSON(got["values"]) != `{"parameter":"`+name+`"}` {
			t.Errorf("%v %v: %s", c.set, c.back, asJSON(got))
		}
		if got := e.must(400, "PATCH", settings, jsonMap{"set": c.set, "default": c.back}); got["error"] != c.code {
			t.Errorf("%v %v, the change: %s", c.set, c.back, asJSON(got))
		}
	}
	if got := e.must(400, "PATCH", settings, jsonMap{"set": []string{"batch=1"}, "default": []string{"batch"}}); got["message"] != "parameter batch: name: twice" {
		t.Errorf("in words: %v", got["message"])
	}

	// Changed by another since the question: what was shown as before is not so.
	e.must(200, "PATCH", settings, jsonMap{"parameters": jsonMap{"batch": 9}})
	e.outdated("PATCH", settings+"?seen="+old, jsonMap{"set": set})
	if got := values(e.must(200, "GET", "/automations/zaentrum.set", nil)); !strings.Contains(got, `"batch":9`) || !strings.Contains(got, `"which":"a"`) {
		t.Errorf("after the refusal: %s", got)
	}
	_, seen := e.shown(asked(set...))
	doc = e.must(200, "PATCH", settings+"?seen="+seen, jsonMap{"set": set})
	if got := values(doc); got != `{"all":true,"at":"04:00","batch":7,"full":80,"longest":"3h","which":"b","word":"x"}` {
		t.Errorf("set: %s", got)
	}

	// Back to its default is shown as a change is, beside what is set, and
	// keeps no value.
	back := url.Values{"default": {"which", "batch"}, "set": {"word="}}
	doc, seen = e.shown(at + "&" + back.Encode())
	want = `[{"after":"20","before":"7","label":"batch"},{"after":"a","before":"b","label":"which"},{"after":"\"\"","before":"x","label":"word"}]`
	if got := asJSON(doc["changes"]); got != want {
		t.Errorf("back: %s", got)
	}
	doc = e.must(200, "PATCH", settings+"?seen="+seen, jsonMap{"default": back["default"], "set": back["set"]})
	if got := values(doc); got != `{"all":true,"at":"04:00","batch":20,"full":80,"longest":"3h","which":"a","word":""}` {
		t.Errorf("taken back: %s", got)
	}
	var kept string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT parameters::text FROM automations WHERE name = 'zaentrum.set'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(kept, `"batch"`) || strings.Contains(kept, `"which"`) || !strings.Contains(kept, `"full"`) {
		t.Errorf("kept: %s", kept)
	}

	// What a terminal sets on one that is removed, or can't be read, is
	// refused as a page's is.
	e.ship("set", "")
	e.refused(409, "removed", "GET", asked("batch=1"), nil)
}

// A version published since the question is another's parameters, also where
// they read the same.
func TestSetIsHeldToTheVersionItShowed(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("p", parameterized)
	e.publish("own.p")
	const at, settings = "/automations/own.p?for=set&set=batch%3D7", "/automations/own.p/settings"
	_, old := e.shown(at)
	e.save("own.p", strings.Replace(parameterized, "title: set", "title: set again", 1))
	e.publish("own.p")
	e.outdated("PATCH", settings+"?seen="+old, jsonMap{"set": []string{"batch=7"}})
	_, seen := e.shown(at)
	if got := values(e.must(200, "PATCH", settings+"?seen="+seen, jsonMap{"set": []string{"batch=7"}})); !strings.Contains(got, `"batch":7`) {
		t.Errorf("set: %s", got)
	}
}

func TestResumeAsksAsThePageDoes(t *testing.T) {
	e := newAutoEnv(t)
	original, copy := e.copied("a")
	resume := "/automations/" + copy + "/resume"
	of := "/automations/" + copy + "?for=resume"

	doc, old := e.shown(of)
	if got := asJSON(doc["resumeAsks"]); got != `{"asks":true,"original":{"name":"zaentrum.a","title":"a"},"pause":"yes"}` {
		t.Errorf("the question: %s", got)
	}
	if doc, _ := e.shown(of + "&pauseOriginal=false"); doc["resumeAsks"].(jsonMap)["pause"] != "no" {
		t.Errorf("without the tick: %v", doc["resumeAsks"])
	}
	// An admin paused the original since: it is not asked any more.
	e.must(200, "POST", "/automations/"+original+"/pause", nil)
	e.outdated("POST", resume+"?seen="+old, jsonMap{"asked": true})
	e.is(copy, "paused", 1, 0)
	e.must(200, "POST", "/automations/"+original+"/resume", nil)

	// Asked and nothing said: the tick is set, and the original is paused.
	_, seen := e.shown(of)
	e.must(200, "POST", resume+"?seen="+seen, jsonMap{"asked": true})
	e.is(copy, "on", 1, 0)
	if got := e.pausers(original); got != "admin first" {
		t.Errorf("the original: %q", got)
	}
	// Answered: nothing more is asked of the copy, and an answer is outdated.
	doc, seen = e.shown(of)
	if got := asJSON(doc["resumeAsks"]); got != `{"asks":false}` {
		t.Errorf("asked again: %s", got)
	}
	e.refused(409, "changed-meanwhile", "POST", resume, jsonMap{"asked": true})
	e.must(200, "POST", resume+"?seen="+seen, jsonMap{"asked": false})

	original, copy = e.copied("b")
	_, seen = e.shown("/automations/" + copy + "?for=resume")
	e.must(200, "POST", "/automations/"+copy+"/resume?seen="+seen, jsonMap{"asked": true, "pauseOriginal": false})
	e.is(copy, "on", 1, 0)
	e.is(original, "on", 1, 0)

	// A page's call says nothing of asked and is asked, as it was.
	_, copy = e.copied("c")
	e.refused(409, "copy-asks", "POST", "/automations/"+copy+"/resume", nil)
	e.refused(409, "copy-asks", "POST", "/automations/"+copy+"/resume", jsonMap{"asked": false})

	// What the resume lifts is part of what was shown: a pause that came since
	// is not lifted unseen.
	e.draft("plain", flowOf("plain", "catalog failed"))
	e.publish("own.plain")
	doc, old = e.shown("/automations/own.plain?for=resume")
	if doc["resumeAsks"].(jsonMap)["asks"] != false {
		t.Errorf("of no copy: %v", doc["resumeAsks"])
	}
	e.must(200, "POST", "/automations/own.plain/pause", nil)
	e.outdated("POST", "/automations/own.plain/resume?seen="+old, jsonMap{"asked": false})
	e.is("own.plain", "paused", 1, 0)

	// So is the approval it goes on by: withdrawn since, nothing is resumed.
	_, old = e.shown("/automations/own.plain?for=resume")
	e.must(200, "POST", "/automations/own.plain/withdraw", nil)
	e.outdated("POST", "/automations/own.plain/resume?seen="+old, jsonMap{"asked": false})
	if got := e.pausers("own.plain"); got != "admin first" {
		t.Errorf("lifted all the same: %q", got)
	}
}

// Where the page asks nothing about an original, an answer to it is refused with
// why, and nothing is done. Without one the question is as it was.
func TestAnAnswerWhereNothingIsAskedIsRefused(t *testing.T) {
	e := newAutoEnv(t)
	refused := func(name, code, word string) {
		t.Helper()
		of := "/automations/" + name + "?for=resume"
		e.must(200, "GET", of, nil)
		for _, said := range []string{"&pauseOriginal=true", "&pauseOriginal=false"} {
			want := `{"error":"` + code + `","message":"` + word + `","values":{}}`
			if got := asJSON(e.must(409, "GET", of+said, nil)); got != want {
				t.Errorf("%s%s: %s", name, said, got)
			}
		}
	}

	_, copy := e.copied("a")
	e.must(200, "POST", "/automations/"+copy+"/resume", jsonMap{"pauseOriginal": true})
	refused(copy, "resumed-before", "pause original: asked at the first resume only")
	// One that is no copy, and one that ships.
	e.draft("plain", flowOf("plain", "catalog failed"))
	e.publish("own.plain")
	refused("own.plain", "not-copy", "copied from: none")
	refused("zaentrum.a", "not-copy", "copied from: none")

	original, copy := e.copied("b")
	e.must(200, "POST", "/automations/"+original+"/pause", nil)
	refused(copy, "original-off", "original: off")

	_, copy = e.copied("c")
	e.must(200, "POST", "/automations/"+copy+"/withdraw", nil)
	refused(copy, "not-approved", "not approved")
	// A copy of a draft has no version yet.
	e.must(201, "POST", "/automations/own.plain/copy", jsonMap{"title": "mine", "key": "mine"})
	e.draft("never", flowOf("never", "catalog failed"))
	e.must(201, "POST", "/automations/own.never/copy", jsonMap{"title": "bare", "key": "bare"})
	refused("own.bare", "not-approved", "not approved")

	e.must(204, "DELETE", "/automations/own.plain", nil)
	e.refused(404, "no-automation", "GET", "/automations/own.plain?for=resume&pauseOriginal=true", nil)
}

// What a copy's original paused is shown before the copy is resumed.
func TestResumeShowsWhatTheOriginalPaused(t *testing.T) {
	e := newAutoEnv(t)
	_, copy := e.copied("a")
	e.draft("other", flowOf("other", "catalog failed"))
	e.publish("own.other")
	runSQL(t, e.st, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at) VALUES ('own.other', 'automation', 'zaentrum.a', '', now())`)
	doc, old := e.shown("/automations/" + copy + "?for=resume")
	if got := asJSON(doc["resumeAsks"].(jsonMap)["paused"]); got != `[{"name":"own.other","title":"other"}]` {
		t.Errorf("paused by the original: %s", got)
	}
	runSQL(t, e.st, `DELETE FROM automation_pauses WHERE name = 'own.other'`)
	e.outdated("POST", "/automations/"+copy+"/resume?seen="+old, jsonMap{"asked": true})
}

func TestResumeRestoredIsHeldToWhatItShowed(t *testing.T) {
	e := newAutoEnv(t)
	a, b := e.kept("a", "a"), e.kept("b", "b")
	e.draft("c", flowOf("c", "catalog failed"))
	doc, _ := e.shown("/automations?for=resume-restored")
	if doc["pausedByRestore"] != 0.0 || doc["restore"] != nil {
		t.Errorf("before a restore: %v %v", doc["pausedByRestore"], doc["restore"])
	}
	e.restored()
	doc, old := e.shown("/automations?for=resume-restored")
	rows := asJSON(doc["restore"])
	const on = `"approvedOn":"2026-03-01T09:00:00Z"`
	// A draft was paused too, and is listed with its state.
	want := `[{"approvedBy":"first",` + on + `,"name":"` + a + `","pausedBy":"","state":"paused","title":"a"},` +
		`{"approvedBy":"first",` + on + `,"name":"` + b + `","pausedBy":"","state":"paused","title":"b"},` +
		`{"name":"own.c","pausedBy":"","state":"draft","title":"c"}]`
	if rows != want || doc["pausedByRestore"] != 3.0 {
		t.Errorf("the question: %v %s", doc["pausedByRestore"], rows)
	}

	// An admin pauses one between.
	e.must(200, "POST", "/automations/"+b+"/pause", nil)
	e.outdated("POST", "/automations/resume-restored?seen="+old, nil)
	if got := e.must(200, "GET", "/automations", nil)["pausedByRestore"]; got != 3.0 {
		t.Fatalf("lifted all the same: %v", got)
	}
	doc, seen := e.shown("/automations?for=resume-restored")
	if got := asJSON(doc["restore"].([]any)[0]); !strings.Contains(asJSON(doc["restore"]), `"name":"`+b+`","pausedBy":"admin","state":"paused"`) {
		t.Errorf("the pause beside: %s, first %s", asJSON(doc["restore"]), got)
	}
	out := e.must(200, "POST", "/automations/resume-restored?seen="+seen, nil)
	want = `[{"name":"` + a + `","pausedBy":"","state":"on","title":"a"},{"name":"` + b + `","pausedBy":"admin","state":"paused","title":"b"},` +
		`{"name":"own.c","pausedBy":"","state":"draft","title":"c"}]`
	if got := asJSON(out["list"]); got != want || named(out["resumed"]) != a || named(out["paused"]) != b {
		t.Errorf("done: %s, %v", got, out)
	}
	// A page is answered as it was.
	e.restored()
	if out := e.must(200, "POST", "/automations/resume-restored", nil); out["list"] != nil {
		t.Errorf("the page: %v", out)
	}

	// Each goes on by its approval, which is part of what was shown.
	e.restored()
	_, old = e.shown("/automations?for=resume-restored")
	e.must(200, "POST", "/automations/"+a+"/withdraw", nil)
	e.outdated("POST", "/automations/resume-restored?seen="+old, nil)
	if got := e.pausers(a); got != "restore " {
		t.Errorf("lifted all the same: %q", got)
	}
}

func TestAnImportSavesAFileAsTheDraft(t *testing.T) {
	e := newAutoEnv(t)
	const of = "/automations/own.new/draft"
	const put = of + "?for=import"

	// Of a new one: nothing there yet, at revision 0.
	doc := e.must(200, "GET", of+"?title=New+one", nil)
	if doc["name"] != "own.new" || doc["revision"] != 0.0 || doc["code"] != nil || doc["savedAt"] != nil {
		t.Errorf("of a new one: %v", doc)
	}
	e.refused(404, "no-automation", "GET", of, nil)
	e.refused(400, "title", "GET", of+"?title=", nil)
	e.refused(400, "title", "GET", of+"?title=two%0Alines", nil)
	e.refused(400, "name", "GET", "/automations/own.-no/draft?title=x", nil)
	e.refused(409, "not-own", "GET", "/automations/zaentrum.new/draft?title=x", nil)

	code := flowOf("of the file", "catalog failed")
	e.refused(400, "body", "PUT", put, jsonMap{"title": "new one", "revision": 1, "code": code})
	e.refused(400, "body", "PUT", put, jsonMap{"title": "new one", "revision": 0, "definition": jsonMap{"flow": 1}})
	e.refused(400, "title", "PUT", put, jsonMap{"title": "", "revision": 0, "code": code})
	e.refused(409, "not-own", "PUT", "/automations/zaentrum.new/draft", jsonMap{"title": "x", "revision": 0, "code": code})
	e.refused(404, "no-automation", "GET", "/automations/own.new", nil)

	doc = e.must(201, "PUT", put, jsonMap{"title": "New one", "revision": 0, "code": code})
	if doc["code"] != strings.Replace(code, "of the file", "New one", 1) || asJSON(doc["text"]) != `{}` || doc["fault"] != nil {
		t.Errorf("made: %v", doc)
	}
	e.refused(409, "name-taken", "GET", of+"?title=again", nil)
	e.refused(409, "name-taken", "PUT", put, jsonMap{"title": "again", "revision": 0, "code": code})

	// The draft's revision holds the save.
	read := e.must(200, "GET", of, nil)["revision"]
	e.save("own.new", flowOf("saved by another", "catalog failed"))
	if got := e.must(409, "PUT", put, jsonMap{"revision": read, "code": code}); got["message"] != "draft: changed" {
		t.Errorf("a stale save: %v", got)
	}

	// A file with a fault is saved as the page saves one.
	save := func(code string) jsonMap {
		t.Helper()
		return e.must(200, "PUT", put, jsonMap{"revision": e.must(200, "GET", of, nil)["revision"], "code": code})
	}
	doc = save("flow: 1\n\ttitle: x\n")
	if asJSON(doc["fault"]) != `{"code":"tab","line":2}` || asJSON(doc["text"]) != `{"fault":"tab: not allowed"}` || doc["code"] != "flow: 1\n\ttitle: x\n" {
		t.Errorf("a fault: %s %s", asJSON(doc["fault"]), asJSON(doc["text"]))
	}

	// Problems stand by the step's title, the field's word and the problem's.
	doc = save("flow: 1\ntitle: x\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: only\n\nsteps:\n  - id: only\n    title: Do it\n    kind: action\n    command: catalog nothing\n")
	rows := doc["text"].(jsonMap)["problems"].([]any)
	found := doc["problems"].([]any)
	if len(rows) == 0 || len(rows) != len(found) {
		t.Fatalf("%s of %s", asJSON(rows), asJSON(found))
	}
	if got := asJSON(rows[0]); got != `{"field":"command","line":13,"problem":"not offered","step":"Do it"}` {
		t.Errorf("the problem: %s", got)
	}

	// What can't be kept is refused, in the words of the page's file.
	revision := e.must(200, "GET", of, nil)["revision"]
	if got := e.must(400, "PUT", put, jsonMap{"revision": revision, "code": "a\x00b"}); got["message"] != "file: not readable" {
		t.Errorf("a file with a zero: %v", got)
	}
	if got := e.must(400, "PUT", of, jsonMap{"revision": revision, "code": "a\x00b"}); got["message"] != "value: not allowed" {
		t.Errorf("the page's: %v", got)
	}
	// And a page's save is answered without words.
	if doc := e.must(200, "PUT", of, jsonMap{"revision": revision, "code": code}); doc["text"] != nil {
		t.Errorf("the page's: %v", doc["text"])
	}
}

func TestReadAllMarksWhatTheQuestionCounted(t *testing.T) {
	e := newAutoEnv(t)
	const of, all = "/automation-notices?for=read-all", "/automation-notices/read-all"
	counted := func(until string, unseen float64) string {
		t.Helper()
		doc := e.must(200, "GET", of, nil)
		seen, _ := doc["seen"].(string)
		if at, sum, _ := strings.Cut(seen, "@"); at != until || !seenForm.MatchString(sum) || doc["unseen"] != unseen {
			t.Fatalf("counted %v %q, want %v until %s", doc["unseen"], seen, unseen, until)
		}
		return url.QueryEscape(seen)
	}
	counted("1970-01-01T00:00:00Z", 0)
	id := func(n string) string { return strings.Repeat(n, 8) + "-1111-1111-1111-111111111111" }
	add := func(n, at string) {
		t.Helper()
		runSQL(t, e.st, `INSERT INTO automation_notices (id, automation, title, step, shows, path, since, at) VALUES
			('`+id(n)+`', 'own.sweep', 'my sweep', 'found', '[]', '`+n+`', '`+at+`', '`+at+`')`)
	}
	add("1", "2026-03-01T08:00:00.000001Z")
	add("2", "2026-03-01T08:00:00.123456Z")
	seen := counted("2026-03-01T08:00:00.123456Z", 2)
	// One told after the question stays unseen.
	add("3", "2026-03-01T08:00:00.123457Z")
	if got := asJSON(e.must(200, "POST", all+"?seen="+seen, nil)); got != `{"read":2,"unseen":1}` {
		t.Errorf("marked: %s", got)
	}
	for _, bad := range []string{"yesterday", "2026-03-01T08:00:00Z", "2026-03-01T08:00:00Z@", "@abc"} {
		e.refused(400, "body", "POST", all+"?seen="+url.QueryEscape(bad), nil)
	}
	// A page marks every one, as it did.
	if got := asJSON(e.must(200, "POST", all, nil)); got != `{"read":1,"unseen":0}` {
		t.Errorf("the page: %s", got)
	}

	// Where what was counted holds otherwise, none is marked: nothing is read
	// that the question didn't count.
	add("4", "2026-03-01T08:30:00Z")
	add("5", "2026-03-01T09:00:00Z")
	for _, c := range []struct {
		what           string
		until          string
		before, unseen float64
		change         func()
	}{
		{"one written late with an earlier time", "2026-03-01T09:00:00Z", 2, 3, func() { add("6", "2026-03-01T08:45:00Z") }},
		{"one told again with no later time", "2026-03-01T09:00:00Z", 3, 3, func() {
			runSQL(t, e.st, `UPDATE automation_notices SET count = count + 1 WHERE id = '`+id("4")+`'`)
		}},
		{"one told again later", "2026-03-01T09:00:00Z", 3, 3, func() {
			runSQL(t, e.st, `UPDATE automation_notices SET count = count + 1, at = '2026-03-01T09:30:00Z' WHERE id = '`+id("4")+`'`)
		}},
		{"one read meanwhile", "2026-03-01T09:30:00Z", 3, 2, func() { e.must(200, "POST", "/automation-notices/"+id("5")+"/read", nil) }},
	} {
		old := counted(c.until, c.before)
		c.change()
		e.outdated("POST", all+"?seen="+old, nil)
		if got := e.must(200, "GET", "/automation-notices", nil)["unseen"]; got != c.unseen {
			t.Errorf("%s: %v unseen, want %v", c.what, got, c.unseen)
		}
	}
	if got := asJSON(e.must(200, "POST", all+"?seen="+counted("2026-03-01T09:30:00Z", 2), nil)); got != `{"read":2,"unseen":0}` {
		t.Errorf("counted again: %s", got)
	}
}

func TestAPlaceReadsAsOnThePage(t *testing.T) {
	raw, err := os.ReadFile("testdata/places.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Path, Code, Of, Field, Word string
		Labels                      map[string]string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		of, field := placeOf(c.Path, c.Labels)
		if got := strings.Join(field, " "); of != c.Of || got != c.Field || problemWord(c.Code, c.Path) != c.Word {
			t.Errorf("%s %s: of %q, field %q, word %q", c.Path, c.Code, of, got, problemWord(c.Code, c.Path))
		}
	}
}

func TestAFailedRunIsLookedAtFromATerminal(t *testing.T) {
	e := newCallEnv(t)
	var lost atomic.Bool
	lost.Store(true)
	e.losing(&lost)
	titled := strings.Replace(held, "kind: action\n", "kind: action\ntitle: Hold it\n", 1)
	e.publishedCode("mine", handFlow("mine", titled, silentStep))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "failed no-answer" {
		t.Fatal(got)
	}
	of := "/automation-runs/" + id + "/again"
	page := e.must(200, "GET", of, nil)
	if page["send"] != nil || page["text"] != nil || page["blocked"] != nil {
		t.Errorf("the page's look: %v", page)
	}
	look := e.must(200, "GET", of+"?choose=1", nil)
	if asJSON(look["send"]) != `{"unknown":false,"version":"its-own"}` || look["blocked"] != false || look["told"] != page["told"] {
		t.Errorf("%s", asJSON(look))
	}
	if got := asJSON(look["text"]); got != `{"from":"s0, s1","step":"s1","version":"1, old run"}` {
		t.Errorf("the rows: %s", got)
	}

	// From the step before it two calls are made once more, one of them with an
	// unknown result: nothing goes without the word for it.
	look = e.must(200, "GET", of+"?choose=1&step=s0", nil)
	if asJSON(look["send"]) != `{"unknown":false,"version":"its-own"}` || look["blocked"] != true {
		t.Errorf("%s", asJSON(look))
	}
	text := look["text"].(jsonMap)
	calls := text["calls"].([]any)
	if len(calls) != 2 || text["unknown"] != 1.0 || text["step"] != "Hold it" {
		t.Fatalf("%s", asJSON(text))
	}
	// The one whose result is unknown stands first in its step's group, and the
	// groups stand as their calls came.
	first, second := calls[0].(jsonMap), calls[1].(jsonMap)
	if first["step"] != "Hold it" || first["result"] != "done" || second["step"] != "s1" || second["result"] != "unknown" ||
		first["command"] != "catalog hold" || first["automation"] != "own.mine" || first["at"] == "" {
		t.Errorf("%s", asJSON(calls))
	}
	said := e.must(200, "GET", of+"?choose=1&step=s0&unknown=true", nil)
	if asJSON(said["send"]) != `{"unknown":true,"version":"its-own"}` || said["blocked"] != false {
		t.Errorf("%s", asJSON(said))
	}

	// Another version runs now: that one is chosen, and named with it.
	e.save("own.mine", handFlow("mine", titled, strings.Replace(silentStep, "t2", "t3", 1)))
	e.publish("own.mine")
	look = e.must(200, "GET", of+"?choose=1", nil)
	if asJSON(look["send"]) != `{"unknown":false,"version":"now"}` || look["version"] != 2.0 || look["text"].(jsonMap)["version"] != "2, current" {
		t.Errorf("%s", asJSON(look))
	}
	// So it is of one that is paused, which goes on by it once resumed.
	e.must(200, "POST", "/automations/own.mine/pause", nil)
	if paused := e.must(200, "GET", of+"?choose=1", nil); asJSON(paused["send"]) != `{"unknown":false,"version":"now"}` {
		t.Errorf("paused: %s", asJSON(paused["send"]))
	}
	e.must(200, "POST", "/automations/own.mine/resume", nil)
	old := e.must(200, "GET", of+"?choose=1&version=its-own", nil)
	if asJSON(old["send"]) != `{"unknown":false,"version":"its-own"}` || old["text"].(jsonMap)["version"] != "1, old run" {
		t.Errorf("%s", asJSON(old))
	}
	// A version published between: what was told is another's, and nothing
	// goes.
	e.save("own.mine", handFlow("mine", titled, strings.Replace(silentStep, "t2", "t4", 1)))
	e.publish("own.mine")
	e.refused(409, "changed", "POST", of, jsonMap{"version": "now", "told": look["told"]})
	e.refused(404, "no-run", "GET", "/automation-runs/00000000000000000000000000000000/again?choose=1", nil)
}

// A log that was cleared away alone, with no call whose result is unknown beside
// it, needs the word too: nothing says to call again by itself.
func TestAClearedLogAloneNeedsTheWordToo(t *testing.T) {
	e := newCallEnv(t)
	id, inner, _ := e.failingInside()
	e.exec(`UPDATE automation_runs SET swept = true WHERE id = $1`, inner)
	e.exec(`DELETE FROM automation_run_log WHERE run = $1`, inner)
	e.exec(`DELETE FROM automation_runs WHERE id = $1`, inner)
	of := "/automation-runs/" + id + "/again?choose=1"
	look := e.must(200, "GET", of, nil)
	text := look["text"].(jsonMap)
	if text["unknown"] != nil || text["calls"] != nil || len(text["cleared"].([]any)) != 1 {
		t.Fatalf("%s", asJSON(text))
	}
	if send := look["send"].(jsonMap); send["unknown"] != false || look["blocked"] != true {
		t.Errorf("unsaid: %s, blocked %v", asJSON(send), look["blocked"])
	}
	said := e.must(200, "GET", of+"&unknown=true", nil)
	if send := said["send"].(jsonMap); send["unknown"] != true || said["blocked"] != false {
		t.Errorf("said: %s, blocked %v", asJSON(send), said["blocked"])
	}
	// A terminal asks nothing without it.
	if a := e.autoEnv.ask("automations again", termIn{"id": id}); a.ends != "stop" {
		t.Errorf("it ends %q", a.ends)
	}
}

// Rows of a look: where in a frame, the run beside, cleared logs and values that
// are missing.
func TestTheRowsOfALookSayAllThePageSays(t *testing.T) {
	v := againView{Automation: "own.mine", Step: "each", Inside: []string{"each:1[3]/copy:1", "side:1/note:1", "each:1[17]/inner:1[4]/find:2"},
		InsideTotal: 103, Steps: []string{"first", "each"}, Beside: &besideView{ID: "x", State: "waiting", At: "2026-03-01T09:00:00Z"},
		Repeated: []repeatedView{
			{Automation: "own.mine", Path: "each:1[0]/a:1", Command: "one do", At: "1", Result: "done"},
			{Automation: "own.mine", Path: "b:1", Command: "one do", At: "2", Result: "unknown"},
			{Automation: "own.mine", Path: "each:1[1]/a:1", Command: "one do", At: "3", Result: "unknown"},
			{Automation: "own.other", Path: "a:1", Command: "one do", At: "4", Result: "done"},
			{Automation: "own.other", Path: "each:1[2]/run:1", At: "5", Result: "unknown", Cleared: true},
		}}
	v.Missing = append(v.Missing, struct {
		Run        string `json:"run"`
		Automation string `json:"automation"`
		Step       string `json:"step"`
		Value      string `json:"value"`
	}{Automation: "own.mine", Step: "a", Value: "start.none"})
	text := againShown(v, func(step string) string { return "<" + step + ">" })
	for got, want := range map[string]string{
		asJSON(text.Inside): `[{"step":"\u003ccopy\u003e","item":"3"},{"step":"\u003cnote\u003e","item":""},{"step":"\u003cfind\u003e","item":"17, 4"}]`,
		asJSON(text.From):   `"first, each"`,
		asJSON(text.More):   `100`,
		asJSON(text.Beside): `{"id":"x","at":"2026-03-01T09:00:00Z","state":"waiting"}`,
		// By automation and step, in a group the unknown first.
		asJSON(text.Calls): `[{"automation":"own.mine","step":"\u003ca\u003e","command":"one do","at":"3","result":"unknown"},` +
			`{"automation":"own.mine","step":"\u003ca\u003e","command":"one do","at":"1","result":"done"},` +
			`{"automation":"own.mine","step":"\u003cb\u003e","command":"one do","at":"2","result":"unknown"},` +
			`{"automation":"own.other","step":"a","command":"one do","at":"4","result":"done"}]`,
		asJSON(text.Unknown): `2`,
		// A cleared log is of the step the run was inside, in this flow.
		asJSON(text.Cleared): `[{"automation":"own.other","step":"\u003crun\u003e","item":"2","at":"5","log":"cleared","result":"unknown"}]`,
		asJSON(text.Missing): `[{"automation":"own.mine","step":"\u003ca\u003e","name":"start.none","value":"missing"}]`,
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
