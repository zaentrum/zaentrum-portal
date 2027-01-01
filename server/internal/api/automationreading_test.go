package api

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// discovered are the commands of a service in the document of version 2, by
// their names, as a CLI is given them.
func (e *autoEnv) discovered(service string) map[string]jsonMap {
	e.t.Helper()
	out := map[string]jsonMap{}
	for _, s := range e.must(200, "GET", "/cli/discovery?capabilityVersion=2", nil)["services"].([]any) {
		if s := s.(jsonMap); s["service"] == service {
			for _, c := range s["commands"].([]any) {
				c := c.(jsonMap)
				out[c["name"].(string)] = c
			}
		}
	}
	return out
}

// Discovery passes on that a command takes a key (R.C31), for portal-api's own
// four that do and for an addon's that says so; and the commands open to
// automations are the ones that were.
func TestDiscoveryPassesOnTheKeyAndOpensNothing(t *testing.T) {
	e := newAutoEnv(t)
	keyed := []string{}
	for name, c := range e.discovered("portal") {
		if _, there := c["key"]; there {
			if c["key"] != true {
				t.Errorf("%s: key = %v", name, c["key"])
			}
			keyed = append(keyed, name)
		}
	}
	slices.Sort(keyed)
	if want := []string{"automations pause", "automations resume", "automations start", "automations stop"}; !slices.Equal(keyed, want) {
		t.Errorf("portal's commands with a key: %v, want %v", keyed, want)
	}
	if want := []string{"storage", "automations pause", "automations resume", "automations runs", "automations run"}; !slices.Equal(portalOpen, want) {
		t.Errorf("portal's commands open to automations: %v, want %v", portalOpen, want)
	}
	own := ownDescriptor()
	for _, c := range own.Commands {
		said, why := closedTo(own, c)
		if open := said && why == ""; open != slices.Contains(portalOpen, c.Name) {
			t.Errorf("%s: open to automations = %v", c.Name, open)
		}
	}
	for _, c := range readingCommands() {
		if c.Auto != nil || c.Method != "GET" || c.Confirm != nil {
			t.Errorf("%s: says something for automations, changes or asks", c.Name)
		}
		if _, there := e.discovered("portal")[c.Name]; !there {
			t.Errorf("%s: not in the document", c.Name)
		}
	}

	// An addon's, as it says it: what is no yes or no is no key, and leaves the
	// command readable.
	e.install()
	command := func(name string, key any) jsonMap {
		return jsonMap{"name": name, "summary": name, "method": "POST", "path": "/" + name, "key": key}
	}
	e.addon.serve(jsonMap{"capabilityVersion": 2, "service": "example", "commands": []jsonMap{
		command("keyed", true), command("unkeyed", false), command("odd", "yes"),
	}})
	of := e.discovered("example")
	if of["keyed"]["key"] != true {
		t.Errorf("keyed: %v", of["keyed"])
	}
	for _, name := range []string{"unkeyed", "odd"} {
		if c, there := of[name]; !there || c["key"] != nil {
			t.Errorf("%s: %v, there %v", name, c, there)
		}
	}
}

// What a descriptor says of key is no part of what an install keeps: an addon
// installed before is not another one now.
func TestAKeyChangesNoInstalledAddonsHash(t *testing.T) {
	sum := func(command string) (string, string) {
		t.Helper()
		raw := []byte(`{"capabilityVersion": 2, "service": "example", "commands": [` + command + `]}`)
		var d Descriptor
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		readAutomationDecls(raw, &d)
		manifest, hash := canonicalManifest(d)
		return string(manifest), hash
	}
	_, without := sum(`{"name": "a", "summary": "a", "method": "POST", "path": "/a"}`)
	manifest, with := sum(`{"name": "a", "summary": "a", "method": "POST", "path": "/a", "key": true}`)
	if with != without || strings.Contains(manifest, "key") {
		t.Errorf("the manifest with a key: %s", manifest)
	}
}

// refusalCodes are the codes this package and the runner's run again refuse
// with, as they stand in the code.
func refusalCodes(t *testing.T) []string {
	t.Helper()
	codes := []string{codeRefused, codeUnavailable, keyRunning, "not-approved", "over-limit"}
	literal := func(x ast.Expr) {
		if l, ok := x.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, _ := strconv.Unquote(l.Value)
			codes = append(codes, s)
		}
	}
	for _, pattern := range []string{"*.go", "../runner/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) == 0 {
			t.Fatal(pattern, err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if name, ok := x.Fun.(*ast.Ident); ok && len(x.Args) > 1 && (name.Name == "refusing" || name.Name == "said") {
						literal(x.Args[1])
					}
				case *ast.CompositeLit:
					if name, ok := x.Type.(*ast.Ident); ok && name.Name == "NoAgain" {
						for _, e := range x.Elts {
							if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "Code" {
								literal(kv.Value)
							}
						}
					}
				}
				return true
			})
		}
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// Every refusal says itself in words: an attribute and its value or status,
// with no person's name and nothing a cluster said.
func TestEveryRefusalHasWords(t *testing.T) {
	codes := refusalCodes(t)
	if len(codes) < 60 {
		t.Fatalf("only %d codes found: %v", len(codes), codes)
	}
	// What a refusal may carry that is nobody's business in its words.
	values := map[string]any{"by": "Alex Example", "details": "the cluster said no", "answer": "their answer",
		"at": "2026-03-01T09:00:00Z", "run": "r-1"}
	for _, code := range codes {
		if _, ok := refusalWords[code]; !ok && code != "fault" {
			t.Errorf("%s has no words", code)
		}
		// A page tells these from the other refusals by it (terminalWords.ts).
		if strings.Contains(code, "_") {
			t.Errorf("%s: a code of these routes has no \"_\"", code)
		}
		said := refusalSentence(code, values)
		for _, hidden := range []string{"Alex", "cluster said", "their answer"} {
			if strings.Contains(said, hidden) {
				t.Errorf("%s says %q", code, said)
			}
		}
	}
	for _, c := range []struct {
		code   string
		values map[string]any
		said   string
	}{
		{"name-taken", nil, "name: taken"},
		{"fault", map[string]any{"line": 3, "code": "open-quote"}, "line 3: quote: not closed"},
		{"problems", map[string]any{"problems": []flow.Found{{Line: 4, Code: "missing"}, {Line: 9, Code: "name"}}}, "problems: 2, line 4: value: missing"},
		{"no-answer", map[string]any{"service": "catalog"}, "service: catalog, no answer"},
		{"value", map[string]any{"parameter": "batch", "least": 1, "most": 200}, "parameter batch: allowed: 1 to 200"},
		{"runs-kept-days", map[string]any{"least": 7, "most": 365}, "allowed: 7 to 365"},
		{"value", map[string]any{"input": "n", "least": nil, "most": nil}, "input n: value: not allowed"},
		{"value-missing", map[string]any{"input": "title"}, "input title: value: missing"},
		{"run-ended", map[string]any{"state": "done", "reason": ""}, "run: ended, done"},
		{"no-start", map[string]any{"start": "x"}, "start: missing"},
		{"title", map[string]any{"most": 40}, "title: value: not allowed"},
		{"something-new", nil, "something-new"},
	} {
		if said := refusalSentence(c.code, c.values); said != c.said {
			t.Errorf("%s %v: %q, want %q", c.code, c.values, said, c.said)
		}
	}
}

// A refusal as a route answers it: the code, its values, an empty object where
// it has none, and the words.
func TestARefusalIsAnsweredWithItsWords(t *testing.T) {
	e := newAutoEnv(t)
	for target, want := range map[string]string{
		"/automations/own.none":          `{"error":"no-automation","values":{},"message":"automation: unknown"}`,
		"/automations/own.none/versions": `{"error":"no-automation","values":{},"message":"automation: unknown"}`,
	} {
		rec := e.do(adminOne, "GET", target, nil)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != 404 || got != want {
			t.Errorf("%s: %d %s", target, rec.Code, got)
		}
	}
}

// message is what the refusal of a route says in words.
func (e *autoEnv) message(method, target string, body any) string {
	e.t.Helper()
	var out struct {
		Message string `json:"message"`
	}
	rec := e.do(adminOne, method, target, body)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Message == "" {
		e.t.Fatalf("%s %s: %d %s", method, target, rec.Code, rec.Body)
	}
	return out.Message
}

// Where the page of a route says another word than the code's own, the route
// answers that one: a draft saved over, the question of publishing, and what a
// test has no room for.
func TestARoutesRefusalSaysItsPagesWord(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog failed"))
	stale := jsonMap{"revision": 999, "code": "flow: 1\n"}
	big := `{"code":"` + strings.Repeat("#", mostCodeBody) + `"}`
	for said, c := range map[string]struct {
		method, path string
		body         any
	}{
		"draft: changed":   {"PUT", "/automations/own.mine/draft", stale},
		"flow: too large":  {"PUT", "/automations/own.mine/draft", big},
		"input: too large": {"POST", "/automations/own.mine/test", big},
	} {
		if got := e.message(c.method, c.path, c.body); got != said {
			t.Errorf("%s %s: %q, want %q", c.method, c.path, got, said)
		}
	}
	if got := e.message("DELETE", "/automations/own.mine/draft?revision=999", nil); got != "draft: changed" {
		t.Errorf("a draft dropped over another's save: %q", got)
	}
	e.publish("own.mine")
	for method, path := range map[string]string{"GET": "/automations/own.mine/changes", "POST": "/automations/own.mine/publish"} {
		doc := e.must(200, "GET", "/automations/own.mine", nil)
		var body any
		if method == "POST" {
			body = jsonMap{"revision": doc["revision"], "hash": "x", "declared": "x"}
		}
		if got := e.message(method, path, body); got != "question: outdated" {
			t.Errorf("%s %s with no draft: %q", method, path, got)
		}
	}
}

// The page's words are these: each stands in its table.
func TestTheWordsForATerminalAreThePages(t *testing.T) {
	table, err := os.ReadFile("../../../src/lib/automationsWords.ts")
	if err != nil {
		t.Fatal(err)
	}
	for _, words := range []map[string]string{faultWords, problemWords, kindWords, leftOutWords, startWords, unitWords, stateWords, runStateWords} {
		for code, word := range words {
			if !strings.Contains(string(table), "'"+word+"'") {
				t.Errorf("%s: %q is not in the page's table", code, word)
			}
		}
	}
}

func TestTextsAreWrittenAsThePageWritesThem(t *testing.T) {
	for want, got := range map[string]string{
		`""`:                        valueText(""),
		"yes":                       valueText(true),
		"null":                      valueText(nil),
		"none":                      valueText([]any{}),
		`a, 5, no`:                  valueText([]any{"a", json.Number("5"), false}),
		`x\u00a0y\u202ez`:           valueText("x\u00a0y\u202ez"),
		`\u001b[31m`:                valueText("\x1b[31m"),
		"40 %":                      parameterValue("percent", 40),
		"5 minutes":                 parameterValue("duration", "5m"),
		"soon":                      parameterValue("duration", "soon"),
		"every day, 03:05":          scheduleText("5 3 * * *"),
		"Monday, 23:00":             scheduleText("0 23 * * 1"),
		"day 2 of the month, 00:30": scheduleText("30 0 2 * *"),
		"*/5 * * * *":               scheduleText("*/5 * * * *"),
		`a: "" ; `:                  `a: ` + valueText("") + ` ; `,
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	// What is cut is said beside the line, and what is missing in its place.
	for raw, want := range map[string]struct {
		line string
		cut  bool
	}{
		`[{"name": "n", "value": 3}, {"name": "who", "value": null, "reason": "value-missing"}, {"name": "none", "value": null},
			{"name": "when", "value": "two\nlines"}, {"name": "e\u001b", "value": "x"}]`: {`n: 3; who: value missing; none: —; when: two lines; e\u001b: x`, false},
		`[{"name": "long", "value": "abc", "cut": true, "size": 9}, {"name": "n", "value": 3}]`: {"long: abc; n: 3", true},
	} {
		if line, cut := showsLine(json.RawMessage(raw)); line != want.line || cut != want.cut {
			t.Errorf("%q cut %v, want %q cut %v", line, cut, want.line, want.cut)
		}
	}
	// A long one is cut on its line, between letters.
	long := func(n int) (string, bool) {
		raw, _ := json.Marshal([]any{jsonMap{"name": "v", "value": strings.Repeat("ü", n)}})
		return showsLine(raw)
	}
	if got, cut := long(237); got != "v: "+strings.Repeat("ü", 237) || cut {
		t.Errorf("240 letters: %q, cut %v", got, cut)
	}
	if got, cut := long(5000); got != "v: "+strings.Repeat("ü", 237)+"…" || !cut {
		t.Errorf("past 240 letters: %q, cut %v", got, cut)
	}
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	for before, want := range map[time.Duration]string{
		time.Second: "1 second ago", 59 * time.Second: "59 seconds ago", time.Minute: "1 minute ago", 3 * time.Hour: "3 hours ago",
		47 * time.Hour: "47 hours ago", 48 * time.Hour: "2 days ago", -2 * time.Hour: "in 2 hours",
	} {
		if got := agoText(now.Add(-before), now); got != want {
			t.Errorf("%v before: %q, want %q", before, got, want)
		}
	}
}

// member says that the path is one of the JSON members of a type, through its
// lists.
func member(t reflect.Type, path string) bool {
	for _, name := range strings.Split(path, ".") {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return false
		}
		var next reflect.Type
		for _, f := range reflect.VisibleFields(t) {
			if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag == name && f.IsExported() {
				next = f.Type
			}
		}
		if next == nil {
			return false
		}
		t = next
	}
	return true
}

// Every member a reading command names is one its route answers.
func TestTheReadingCommandsNameWhatIsAnswered(t *testing.T) {
	answers := map[string]reflect.Type{
		"automations":      reflect.TypeOf(automationList{}),
		"automations show": reflect.TypeOf(automationDoc{}),
		"automations versions": reflect.TypeOf(struct {
			Versions []versionRow `json:"versions"`
			Total    int          `json:"total"`
		}{}),
		"automations notices": reflect.TypeOf(struct {
			Notices       []toldView     `json:"notices"`
			More          bool           `json:"more"`
			Questions     []questionView `json:"questions"`
			MoreQuestions bool           `json:"moreQuestions"`
		}{}),
	}
	type part struct {
		Items   string `json:"items"`
		Columns []struct {
			Path string `json:"path"`
		} `json:"columns"`
		Fields []struct {
			Path string `json:"path"`
			When *struct {
				Path string `json:"path"`
			} `json:"when"`
		} `json:"fields"`
		Lines []struct {
			Text string `json:"text"`
			When *struct {
				Path string `json:"path"`
			} `json:"when"`
		} `json:"lines"`
		When *struct {
			Path string `json:"path"`
		} `json:"when"`
	}
	for _, c := range readingCommands() {
		var out struct {
			Sections []part `json:"sections"`
		}
		if err := json.Unmarshal(c.Output, &out); err != nil || len(out.Sections) == 0 {
			t.Fatal(c.Name, err)
		}
		at := answers[c.Name]
		check := func(of reflect.Type, path string) {
			if !member(of, path) {
				t.Errorf("%s: %s is no member of the answer", c.Name, path)
			}
		}
		for _, s := range out.Sections {
			row := at
			if s.Items != "" {
				check(at, s.Items)
				for _, name := range strings.Split(s.Items, ".") {
					for row.Kind() == reflect.Pointer {
						row = row.Elem()
					}
					for _, f := range reflect.VisibleFields(row) {
						if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag == name {
							row = f.Type
							break
						}
					}
				}
			}
			for _, x := range s.Columns {
				check(row, x.Path)
			}
			for _, x := range s.Fields {
				check(at, x.Path)
				if x.When != nil {
					check(at, x.When.Path)
				}
			}
			for _, x := range s.Lines {
				if x.When != nil {
					check(at, x.When.Path)
				}
				for _, part := range strings.Split(x.Text, "{")[1:] {
					path, _, _ := strings.Cut(part, "}")
					check(at, path)
				}
			}
			if s.When != nil {
				check(at, s.When.Path)
			}
		}
	}
}

// The list, a page and the versions answer the texts beside their members, and
// say which version runs.
func TestAutomationsAreAnsweredWithTheirTexts(t *testing.T) {
	e := newAutoEnv(t)
	code := "flow: 1\ntitle: mine\n\nstarts:\n  - id: daily\n    kind: schedule\n    cron: \"5 3 * * *\"\n    next: s\n" +
		"  - id: press\n    kind: hand\n    next: s\n\n" +
		"parameters:\n  - name: share\n    label: share kept\n    type: percent\n    default: 40\n    least: 1\n    most: 90\n\n" +
		"steps:\n  - id: s\n    kind: action\n    command: catalog failed\n"
	e.draft("mine", code)
	row := e.row("own.mine")
	if want := (jsonMap{"from": "own", "version": "—", "state": "draft", "lastRun": "—"}); !reflect.DeepEqual(row["text"], want) {
		t.Errorf("a draft's texts: %v", row["text"])
	}
	e.publish("own.mine")
	e.save("own.mine", strings.Replace(code, "most: 90", "most: 80", 1))
	row = e.row("own.mine")
	if got := row["text"].(jsonMap); got["version"] != "1" || got["draft"] != "yes" || got["state"] != "on" || got["newer"] != nil {
		t.Errorf("published, with a draft: %v", got)
	}
	doc := e.must(200, "GET", "/automations/own.mine", nil)
	text := doc["text"].(jsonMap)
	for name, want := range map[string]any{
		"version": "1", "draft": "yes", "state": "on", "starts": "every day, 03:05; by hand", "steps": "1", "sends": "none",
	} {
		if text[name] != want {
			t.Errorf("%s of its page: %v, want %v", name, text[name], want)
		}
	}
	if got, want := text["parameters"], []any{jsonMap{"label": "share kept", "value": "40 %", "default": "40 %"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("parameters: %v", got)
	}
	if got, want := text["commands"], []any{jsonMap{"action": "failed", "service": "catalog", "changes": "no", "offered": "yes"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("may do: %v", got)
	}

	e.publish("own.mine")
	runs := func(query string) string {
		t.Helper()
		out := e.must(200, "GET", "/automations/own.mine/versions"+query, nil)
		s := numeral(out["total"].(float64))
		for _, v := range out["versions"].([]any) {
			v := v.(jsonMap)
			s += " " + numeral(v["number"].(float64)) + ":" + v["text"].(jsonMap)["runs"].(string)
		}
		return s
	}
	for query, want := range map[string]string{"": "2 2:yes 1:—", "?limit=1": "2 2:yes", "?limit=1&offset=1": "2 1:—"} {
		if got := runs(query); got != want {
			t.Errorf("versions%s: %s, want %s", query, got, want)
		}
	}
	for _, query := range []string{"?limit=0", "?limit=51", "?limit=x", "?offset=-1"} {
		e.refused(400, "body", "GET", "/automations/own.mine/versions"+query, nil)
	}
	// One whose approval is withdrawn runs no version.
	e.must(200, "POST", "/automations/own.mine/withdraw", nil)
	if got := runs(""); got != "2 2:— 1:—" {
		t.Errorf("withdrawn: %s", got)
	}

	// An admin's pause is said without their name.
	e.approve("own.mine", 2)
	e.must(200, "POST", "/automations/own.mine/pause", nil)
	row = e.row("own.mine")
	if got := row["text"].(jsonMap); got["state"] != "paused" || got["pausedBy"] != "admin" {
		t.Errorf("paused: %v", got)
	}
	if got := e.must(200, "GET", "/automations/own.mine", nil)["text"].(jsonMap); got["pausedBy"] != "admin" || got["state"] != "paused" {
		t.Errorf("paused, its page: %v", got)
	}
	// A paused one keeps the version it runs once it is resumed, and says it.
	if got := runs(""); got != "2 2:yes 1:—" {
		t.Errorf("paused: %s", got)
	}
}

// A row's values stand each on its own: the newer version that waits, the fault
// of its code and how long ago the last run began, none of them joined to the
// version or the state.
func TestARowsValuesAreNotJoined(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	one, two := 1, 2
	row := automationRow{From: "own", State: "paused", Version: &one, Newer: &two, Draft: true,
		Fault: &flow.Fault{Line: 3, Code: "open-quote"}, PausedBy: []pauseView{{By: "restore"}, {By: "automation", Name: "own.other"}},
		LastRun: &lastRunView{State: "done", Began: "2026-03-10T09:00:00Z"}}
	want := &pageText{From: "own", Version: "1", Newer: "2", Draft: "yes", State: "paused", Fault: "line 3: quote: not closed",
		PausedBy: "restore, own.other", LastRun: "done", Began: "3 hours ago"}
	if got := rowText(row, now); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	// An automation's page has them as its row has, and says of a command
	// whether it is offered beside its name.
	may := &flow.May{Commands: []flow.Called{{Name: "catalog gone", Service: "catalog"}, {Name: "catalog find", Service: "catalog", Offered: true, Changes: true}}}
	got := docText(automationDoc{automationRow: row, MayDo: may}, now)
	if got.Fault != want.Fault || got.PausedBy != want.PausedBy || got.Newer != "2" {
		t.Errorf("%+v", got)
	}
	if commands := []commandText{{Action: "gone", Service: "catalog", Changes: "no", Offered: "no"},
		{Action: "find", Service: "catalog", Changes: "yes", Offered: "yes"}}; !reflect.DeepEqual(got.Commands, commands) {
		t.Errorf("%+v", got.Commands)
	}
}

// Where there are more open questions than one answer holds, it says so.
func TestNoticesSayThatThereAreFurtherQuestions(t *testing.T) {
	e := newAutoEnv(t)
	if _, err := e.st.Pool().Exec(context.Background(), toldRows); err != nil {
		t.Fatal(err)
	}
	// A question is open while its run goes on, under an approval that holds.
	e.draft("mine", flowOf("mine", "catalog failed"))
	e.publish("own.mine")
	exec := func(query string) {
		t.Helper()
		if _, err := e.st.Pool().Exec(context.Background(), query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state)
		SELECT '1123456789abcdef0123456789abcdef', name, 1, id, 's', 1, 'by-hand', '2026-03-01T08:00:00Z', 1, 'waiting'
		FROM automation_approvals WHERE name = 'own.mine'`)
	asked := `INSERT INTO automation_questions (run, path, automation, step, title, shows, since, until)
		SELECT '1123456789abcdef0123456789abcdef', 'q:' || n, 'own.mine', 's', 'keep it', '[]',
			'2026-03-01T08:00:00Z', clock_timestamp() + interval '1 day'
		FROM generate_series(%d, %d) n`
	further := func(shown int, more bool) {
		t.Helper()
		out := e.must(200, "GET", "/automation-notices", nil)
		if questions, _ := out["questions"].([]any); len(questions) != shown || out["moreQuestions"] != more {
			t.Errorf("%d questions, further: %v, want %d and %v", len(questions), out["moreQuestions"], shown, more)
		}
	}
	exec(fmt.Sprintf(asked, 1, 100))
	further(100, false)
	exec(fmt.Sprintf(asked, 101, 101))
	further(100, true)
}

// Notices answer what they show on one line, and say where there are further
// questions.
func TestNoticesAnswerWhatTheyShowOnOneLine(t *testing.T) {
	e := newAutoEnv(t)
	if _, err := e.st.Pool().Exec(context.Background(), toldRows); err != nil {
		t.Fatal(err)
	}
	out := e.must(200, "GET", "/automation-notices", nil)
	if out["moreQuestions"] != false {
		t.Errorf("further questions: %v", out["moreQuestions"])
	}
	for _, x := range out["notices"].([]any) {
		n := x.(jsonMap)
		raw, _ := json.Marshal(n["shows"])
		want, cut := showsLine(raw)
		if line, ok := n["showsLine"].(string); !ok || line != want || n["showsCut"] != cut {
			t.Errorf("%v: %v, cut %v", n["id"], n["showsLine"], n["showsCut"])
		}
	}
}
