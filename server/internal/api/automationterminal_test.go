package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// What a terminal prints and sends of the changing commands, by their
// declarations: the part of zae's rules that they use, over the real routes. A
// path of a column or a line that the answer doesn't have, or an input that is
// sent elsewhere than its route reads it, shows here.

// termIn are the inputs of one run of a command: a string, a bool, a list of
// strings, or a file.
type termIn map[string]any

type termFile struct{ path, text string }

type termWhen struct {
	Path string            `json:"path"`
	Set  *bool             `json:"set"`
	Is   []json.RawMessage `json:"is"`
	Not  []json.RawMessage `json:"not"`
}

type termLine struct {
	Text   string                       `json:"text"`
	Label  string                       `json:"label"`
	Path   string                       `json:"path"`
	When   *termWhen                    `json:"when"`
	Values map[string]map[string]string `json:"values"`
}

type termOutput struct {
	Title    string       `json:"title"`
	When     *termWhen    `json:"when"`
	Lines    []termLine   `json:"lines"`
	Fields   []termColumn `json:"fields"`
	Items    *string      `json:"items"`
	Columns  []termColumn `json:"columns"`
	Sections []termOutput `json:"sections"`
}

type termColumn struct {
	Heading string            `json:"heading"`
	Label   string            `json:"label"`
	Path    string            `json:"path"`
	When    *termWhen         `json:"when"`
	Values  map[string]string `json:"values"`
}

// pathOf reads a value of an answer by a path of names.
func pathOf(v any, path string) any {
	for _, name := range strings.Split(path, ".") {
		m, _ := v.(jsonMap)
		v = m[name]
	}
	return v
}

// termWord is a value as a values map and a when name it.
func termWord(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case []any:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = termWord(e)
		}
		return strings.Join(out, ", ")
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func holdsWhen(w *termWhen, v any) bool {
	if w == nil {
		return true
	}
	got := pathOf(v, w.Path)
	among := func(list []json.RawMessage) bool {
		return slices.ContainsFunc(list, func(raw json.RawMessage) bool {
			var x any
			_ = json.Unmarshal(raw, &x)
			return termWord(x) == termWord(got)
		})
	}
	switch {
	case w.Set != nil:
		set := false
		switch x := got.(type) {
		case bool:
			set = x
		case float64:
			set = x != 0
		case string:
			set = x != ""
		case []any:
			set = len(x) > 0
		case jsonMap:
			set = len(x) > 0
		}
		return set == *w.Set
	case len(w.Is) > 0:
		return among(w.Is)
	case len(w.Not) > 0:
		return !among(w.Not)
	}
	return false
}

func cellOf(v any, values map[string]string) string {
	if w, ok := values[termWord(v)]; ok {
		return w
	}
	if v == nil {
		return "—"
	}
	return termWord(v)
}

var termPlace = regexp.MustCompile(`\{([^{}|]+)(\|count)?\}`)

// print writes an answer by an output, a line for each line, field and row, the
// cells of a row between bars.
func (o termOutput) print(v any, in termIn, out *[]string) {
	if !holdsWhen(o.When, v) {
		return
	}
	if o.Title != "" {
		*out = append(*out, o.Title)
	}
	for _, l := range o.Lines {
		if !holdsWhen(l.When, v) {
			continue
		}
		*out = append(*out, termPlace.ReplaceAllStringFunc(l.Text, func(m string) string {
			parts := termPlace.FindStringSubmatch(m)
			if name, ok := strings.CutPrefix(parts[1], "input."); ok {
				if f, ok := in[name].(termFile); ok {
					return f.path
				}
				return fmt.Sprint(in[name])
			}
			got := pathOf(v, parts[1])
			if list, ok := got.([]any); ok && parts[2] != "" {
				return fmt.Sprint(len(list))
			}
			return cellOf(got, l.Values[parts[1]])
		}))
	}
	for _, f := range o.Fields {
		if holdsWhen(f.When, v) {
			*out = append(*out, f.Label+": "+cellOf(pathOf(v, f.Path), f.Values))
		}
	}
	if len(o.Columns) > 0 {
		rows := v
		if o.Items != nil {
			rows = pathOf(v, *o.Items)
		}
		list, _ := rows.([]any)
		heads := make([]string, len(o.Columns))
		for i, c := range o.Columns {
			heads[i] = c.Heading
		}
		*out = append(*out, strings.Join(heads, "|"))
		for _, row := range list {
			cells := make([]string, len(o.Columns))
			for i, c := range o.Columns {
				cells[i] = cellOf(pathOf(row, c.Path), c.Values)
			}
			*out = append(*out, strings.Join(cells, "|"))
		}
	}
	for _, s := range o.Sections {
		s.print(v, in, out)
	}
}

func printedBy(t *testing.T, declared json.RawMessage, v any, in termIn) string {
	t.Helper()
	var o termOutput
	if err := json.Unmarshal(declared, &o); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	o.print(v, in, &out)
	return strings.Join(out, "\n")
}

// termAsk is a command after its question: what was shown, and the call that
// goes with a yes.
type termAsk struct {
	e    *autoEnv
	c    Command
	in   termIn
	plan jsonMap
	// shows is what the plan prints; ends is "stop" or "done" where nothing is
	// asked; types is what has to be typed.
	shows, ends, types string
	bind               string
}

var wholeHole = regexp.MustCompile(`^\{([A-Za-z0-9_.]+)\}$`)

// where is the place of an input in a call of path with body.
func where(p Param, path string, body json.RawMessage) string {
	path, _, _ = strings.Cut(path, "?")
	switch {
	case p.In != "":
		return p.In
	case strings.Contains(path, "{"+p.Name+"}"):
		return "path"
	case strings.Contains(string(body), `"{`+p.Name+`}"`), p.Type == "file":
		return "body"
	}
	return "query"
}

func (a *termAsk) value(name string) (any, bool) {
	v, given := a.in[name]
	if !given {
		return nil, false
	}
	i := slices.IndexFunc(a.c.Params, func(p Param) bool { return p.Name == name })
	if f, ok := v.(termFile); ok {
		return f.text, true
	}
	// A word that stands for another value is sent as that.
	var sent map[string]any
	if json.Unmarshal(a.c.Params[i].Values, &sent) == nil && sent != nil {
		return sent[fmt.Sprint(v)], true
	}
	return v, true
}

func (a *termAsk) target(path string, body json.RawMessage) string {
	path, fixed, _ := strings.Cut(path, "?")
	query := url.Values{}
	for _, p := range a.c.Params {
		v, given := a.value(p.Name)
		if !given {
			if p.Required {
				a.e.t.Fatalf("%s needs %s", a.c.Name, p.Name)
			}
			continue
		}
		switch where(p, path, body) {
		case "path":
			path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(fmt.Sprint(v)))
		case "query":
			if list, ok := v.([]string); ok {
				query[p.Name] = list
			} else {
				query.Set(p.Name, fmt.Sprint(v))
			}
		}
	}
	all := strings.Trim(fixed+"&"+query.Encode(), "&")
	if all != "" {
		path += "?" + all
	}
	return path
}

// ask reads the question of a command as a terminal does.
func (e *autoEnv) ask(command string, in termIn) *termAsk {
	e.t.Helper()
	i := slices.IndexFunc(ownDescriptor().Commands, func(c Command) bool { return c.Name == command })
	if i < 0 {
		e.t.Fatalf("no command %s", command)
	}
	a := &termAsk{e: e, c: ownDescriptor().Commands[i], in: in}
	var confirm struct {
		Plan *struct {
			Path   string          `json:"path"`
			Output json.RawMessage `json:"output"`
		} `json:"plan"`
		Stop, Done *termWhen
		Type       *struct{ Input string } `json:"type"`
		Bind       *struct{ Plan, Query string }
	}
	if err := json.Unmarshal(a.c.Confirm, &confirm); err != nil {
		e.t.Fatal(err)
	}
	if confirm.Type != nil {
		a.types = fmt.Sprint(in[confirm.Type.Input])
	}
	if confirm.Plan == nil {
		return a
	}
	a.plan = e.must(200, "GET", a.target(confirm.Plan.Path, nil), nil)
	a.shows = printedBy(e.t, confirm.Plan.Output, a.plan, in)
	if confirm.Stop != nil && holdsWhen(confirm.Stop, a.plan) {
		a.ends = "stop"
	}
	if confirm.Done != nil && holdsWhen(confirm.Done, a.plan) {
		a.ends = "done"
	}
	if b := confirm.Bind; b != nil && a.ends == "" {
		bound, _ := a.plan[b.Plan].(string)
		if bound == "" {
			e.t.Fatalf("%s: the plan has no %s", command, b.Plan)
		}
		a.bind = b.Query + "=" + url.QueryEscape(bound)
	}
	return a
}

// send is the call that a yes makes: its status, its answer and what is
// printed of it.
func (a *termAsk) send() (int, jsonMap, string) {
	a.e.t.Helper()
	target := a.target(a.c.Path, a.c.Body)
	if a.bind != "" {
		if strings.Contains(target, "?") {
			target += "&" + a.bind
		} else {
			target += "?" + a.bind
		}
	}
	var body any
	if a.c.Body != nil {
		var decl jsonMap
		if err := json.Unmarshal(a.c.Body, &decl); err != nil {
			a.e.t.Fatal(err)
		}
		filled := jsonMap{}
		for k, v := range decl {
			hole := wholeHole.FindStringSubmatch(fmt.Sprint(v))
			switch {
			case hole == nil:
				filled[k] = v
			case strings.HasPrefix(hole[1], "plan."):
				filled[k] = pathOf(a.plan, strings.TrimPrefix(hole[1], "plan."))
			default:
				if got, given := a.value(hole[1]); given {
					filled[k] = got
				}
			}
		}
		body = filled
	}
	rec := a.e.do(adminOne, a.c.Method, target, body)
	out := jsonMap{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			a.e.t.Fatal(err)
		}
	}
	if rec.Code >= 300 {
		return rec.Code, out, fmt.Sprint(out["message"])
	}
	return rec.Code, out, printedBy(a.e.t, a.c.Output, out, a.in)
}

func (a *termAsk) asks(want ...string) *termAsk {
	a.e.t.Helper()
	if got := a.shows; got != strings.Join(want, "\n") {
		a.e.t.Errorf("%s shows\n%s\nwant\n%s", a.c.Name, got, strings.Join(want, "\n"))
	}
	return a
}

func (a *termAsk) yes(status int, want ...string) jsonMap {
	a.e.t.Helper()
	code, out, printed := a.send()
	if code != status || printed != strings.Join(want, "\n") {
		a.e.t.Errorf("%s = %d\n%s\nwant %d\n%s", a.c.Name, code, printed, status, strings.Join(want, "\n"))
	}
	return out
}

func TestATerminalSwitchesAndWithdraws(t *testing.T) {
	e := newAutoEnv(t)
	e.operated(nil)
	e.draft("sweep", flowOf("sweeping", "catalog failed"))
	e.publish("own.sweep")

	e.api.cfg.AutomationsEnabled = true
	e.ask("automations switch", termIn{"state": "off"}).asks("automations: on").yes(200, "automations: off")
	e.api.cfg.AutomationsEnabled = false
	e.ask("automations switch", termIn{"state": "on"}).asks("automations: off").yes(200, "automations: on")

	e.ask("automations withdraw", termIn{"name": "own.sweep"}).asks("automation: own.sweep", "version: 1", "state: on",
		"runs: stopped", "open questions: default or hold", "holds: stay", "begun actions: continue", "retiring: stops").
		yes(200, "automation: own.sweep", "state: waits for approval")
}

func TestATerminalCopiesSetsAndRemoves(t *testing.T) {
	e := newAutoEnv(t)
	e.ship("set", parameterized)
	e.approve("zaentrum.set", 1)
	e.ask("automations set", termIn{"name": "zaentrum.set", "set": []string{"batch=7", "longest=3h"}}).
		asks("automation: zaentrum.set", "NAME|BEFORE|AFTER", "batch|20|7", "longest|12 hours|3 hours").
		yes(200, "NAME|VALUE|DEFAULT", "batch|7|20", "full|90 %|90 %", "longest|3 hours|12 hours", "at|03:00|03:00", "all|no|no",
			"which|a|a", "word|x|x")
	// Taken back to its default: shown as a change, beside what is set.
	e.ask("automations set", termIn{"name": "zaentrum.set", "set": []string{"full=80"}, "default": []string{"longest"}}).
		asks("automation: zaentrum.set", "NAME|BEFORE|AFTER", "full|90 %|80 %", "longest|3 hours|12 hours").
		yes(200, "NAME|VALUE|DEFAULT", "batch|7|20", "full|80 %|90 %", "longest|12 hours|12 hours", "at|03:00|03:00", "all|no|no",
			"which|a|a", "word|x|x")
	e.ask("automations set", termIn{"name": "zaentrum.set", "default": []string{"full"}}).
		asks("automation: zaentrum.set", "NAME|BEFORE|AFTER", "full|80 %|90 %").
		yes(200, "NAME|VALUE|DEFAULT", "batch|7|20", "full|90 %|90 %", "longest|12 hours|12 hours", "at|03:00|03:00", "all|no|no",
			"which|a|a", "word|x|x")

	e.ask("automations copy", termIn{"name": "zaentrum.set", "title": "Mine", "key": "mine"}).
		asks("automation: zaentrum.set", "title: set", "version: 1", "state: on", "parameters", "NAME|VALUE|DEFAULT",
			"batch|7|20", "full|90 %|90 %", "longest|12 hours|12 hours", "at|03:00|03:00", "all|no|no", "which|a|a", "word|x|x").
		yes(201, "automation: own.mine", "title: Mine", "state: draft", "copied from: set (zaentrum.set), version 1")

	gone := e.ask("automations remove", termIn{"name": "own.mine"}).asks("automation: own.mine", "title: Mine", "from: own",
		"version: —", "state: draft", "deleted: versions, draft, parameters")
	if gone.types != "own.mine" || gone.ends != "" {
		t.Errorf("typed %q, ends %q", gone.types, gone.ends)
	}
	gone.yes(200, "automation: own.mine", "state: removed")

	// One that ships ends at the question.
	kept := e.ask("automations remove", termIn{"name": "zaentrum.set"}).asks("automation: zaentrum.set", "title: set",
		"from: platform", "version: 1", "state: on", "from: not own")
	if kept.ends != "stop" {
		t.Errorf("ends %q", kept.ends)
	}
}

func TestATerminalResumes(t *testing.T) {
	e := newAutoEnv(t)
	_, copy := e.copied("a")
	e.draft("other", flowOf("other", "catalog failed"))
	e.publish("own.other")
	runSQL(t, e.st, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at) VALUES ('own.other', 'automation', 'zaentrum.a', '', now())`)
	question := []string{"automation: own.a", "state: paused", "paused by: admin", "original: a (zaentrum.a)", "pause original: yes",
		"paused by the original", "NAME|TITLE", "own.other|other"}
	e.ask("automations resume", termIn{"name": copy, "pauseOriginal": false}).
		asks(slices.Replace(slices.Clone(question), 4, 5, "pause original: no")...).
		yes(200, "automation: own.a", "state: on")
	if got := e.pausers("zaentrum.a"); got != "" {
		t.Errorf("the original: %q", got)
	}

	_, copy = e.copied("b")
	e.ask("automations resume", termIn{"name": copy}).
		asks("automation: own.b", "state: paused", "paused by: admin", "original: b (zaentrum.b)", "pause original: yes").
		yes(200, "automation: own.b", "state: on")
	if got := e.pausers("zaentrum.b"); got != "admin first" {
		t.Errorf("the original: %q", got)
	}
	// Of no copy nothing is asked beside. The yes is held to what was shown: one
	// that was withdrawn since is not resumed.
	e.draft("plain", flowOf("plain", "catalog failed"))
	e.publish("own.plain")
	e.must(200, "POST", "/automations/own.plain/pause", nil)
	shown := e.ask("automations resume", termIn{"name": "own.plain"}).asks("automation: own.plain", "state: paused", "paused by: admin")
	e.must(200, "POST", "/automations/own.plain/withdraw", nil)
	shown.yes(409, "question: outdated")
	e.ask("automations resume", termIn{"name": "zaentrum.b"}).asks("automation: zaentrum.b", "state: paused", "paused by: admin").
		yes(200, "automation: zaentrum.b", "state: on")

	// With the original off, what it paused and the copy can't lift is listed
	// afterwards.
	_, copy = e.copied("c")
	e.must(200, "POST", "/automations/zaentrum.c/pause", nil)
	e.draft("held", flowOf("held", "catalog failed"))
	e.publish("own.held")
	runSQL(t, e.st, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at) VALUES ('own.held', 'automation', 'zaentrum.c', '', now())`)
	e.ask("automations resume", termIn{"name": copy}).asks("automation: own.c", "state: paused", "paused by: admin").
		yes(200, "automation: own.c", "state: on", "paused by the original", "NAME|TITLE", "own.held|held")
}

func TestATerminalResumesWhatARestorePaused(t *testing.T) {
	e := newAutoEnv(t)
	e.kept("a", "first one")
	e.kept("b", "second one")
	none := e.ask("automations resume-restored", termIn{}).asks("automations paused: 0")
	if none.ends != "done" {
		t.Errorf("with none it ends %q", none.ends)
	}
	e.restored()
	e.must(200, "POST", "/automations/own.b/pause", nil)
	some := e.ask("automations resume-restored", termIn{}).asks("automations paused: 2",
		"NAME|TITLE|STATE|APPROVED BY|APPROVED ON|PAUSED BY",
		"own.a|first one|paused|first|2026-03-01T09:00:00Z|—",
		"own.b|second one|paused|first|2026-03-01T09:00:00Z|admin")
	if some.ends != "" {
		t.Errorf("ends %q", some.ends)
	}
	some.yes(200, "NAME|TITLE|STATE|PAUSED BY", "own.a|first one|on|—", "own.b|second one|paused|admin")
}

func TestATerminalImports(t *testing.T) {
	e := newAutoEnv(t)
	file := func(code string) termFile { return termFile{path: "./flow.yaml", text: code} }
	made := e.ask("automations import", termIn{"name": "own.new", "path": file(flowOf("x", "catalog failed")), "title": "New one"})
	made.asks("automation: own.new").yes(201, "draft of own.new: saved")

	again := e.ask("automations import", termIn{"name": "own.new", "path": file("flow: 1\n\ttitle: x\n")})
	if !strings.HasPrefix(again.shows, "automation: own.new\ndraft: 2026-03-01T09:00:00Z\ndraft saved by: first") {
		t.Errorf("the question: %q", again.shows)
	}
	again.yes(200, "./flow.yaml: line 2: tab: not allowed", "draft of own.new: saved")

	bad := "flow: 1\ntitle: x\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: only\n\nsteps:\n  - id: only\n    title: Do it\n    kind: action\n    command: catalog nothing\n"
	e.ask("automations import", termIn{"name": "own.new", "path": file(bad)}).
		yes(200, "problems: 1", "STEP|FIELD|LINE|PROBLEM", "Do it|command|13|not offered", "draft of own.new: saved")
}

func TestATerminalMarksNotices(t *testing.T) {
	e := newAutoEnv(t)
	none := e.ask("automations notices read-all", termIn{}).asks("unseen: 0")
	if none.ends != "done" {
		t.Errorf("with none it ends %q", none.ends)
	}
	for _, id := range []string{"11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"} {
		runSQL(t, e.st, `INSERT INTO automation_notices (id, automation, title, step, shows, path, since, at) VALUES
			('`+id+`', 'own.sweep', 'my sweep', 'found', '[]', '`+id+`', '2026-03-01T08:00:00Z', '2026-03-01T08:00:00Z')`)
	}
	e.ask("automations notices read", termIn{"id": "11111111-1111-1111-1111-111111111111"}).yes(200, "unseen: 1")
	all := e.ask("automations notices read-all", termIn{}).asks("unseen: 1")
	runSQL(t, e.st, `INSERT INTO automation_notices (id, automation, title, step, shows, path, since, at) VALUES
		('33333333-3333-3333-3333-333333333333', 'own.sweep', 'my sweep', 'found', '[]', 'later', '2026-03-01T08:00:01Z', '2026-03-01T08:00:01Z')`)
	all.yes(200, "read: 1", "unseen: 1")
	// One that arrived with an earlier time was not counted: none is marked.
	late := e.ask("automations notices read-all", termIn{}).asks("unseen: 1")
	runSQL(t, e.st, `INSERT INTO automation_notices (id, automation, title, step, shows, path, since, at) VALUES
		('44444444-4444-4444-4444-444444444444', 'own.sweep', 'my sweep', 'found', '[]', 'late', '2026-03-01T08:00:00Z', '2026-03-01T08:00:00Z')`)
	late.yes(409, "question: outdated")
	e.ask("automations notices read-all", termIn{}).asks("unseen: 2").yes(200, "read: 2", "unseen: 0")
}

// printsOf is what a command prints of its question, or of its answer.
func printsOf(t *testing.T, command string, asks bool) json.RawMessage {
	t.Helper()
	i := slices.IndexFunc(ownDescriptor().Commands, func(c Command) bool { return c.Name == command })
	if i < 0 {
		t.Fatalf("no command %s", command)
	}
	c := ownDescriptor().Commands[i]
	if !asks {
		return c.Output
	}
	var confirm struct {
		Plan struct {
			Output json.RawMessage `json:"output"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(c.Confirm, &confirm); err != nil {
		t.Fatal(err)
	}
	return confirm.Plan.Output
}

// What the routes can answer and a run of the tests above doesn't come to is
// printed here from the answers' own shapes: every part, each value under its
// head.
func TestATerminalPrintsEveryPart(t *testing.T) {
	prints := func(command string, asks bool, answer any, want ...string) {
		t.Helper()
		var v any
		if err := json.Unmarshal([]byte(asJSON(answer)), &v); err != nil {
			t.Fatal(err)
		}
		if got := printedBy(t, printsOf(t, command, asks), v, termIn{"path": termFile{path: "f.yaml"}}); got != strings.Join(want, "\n") {
			t.Errorf("%s prints\n%s\nwant\n%s", command, got, strings.Join(want, "\n"))
		}
	}

	look := againView{Run: "r1", Automation: "own.mine", Step: "each", Steps: []string{"first", "each"},
		Inside: []string{"each:1[3]/copy:1", "side:1/note:1"}, InsideTotal: 103,
		Beside: &besideView{ID: "x", State: "waiting", At: "at-beside"},
		Repeated: []repeatedView{
			{Automation: "own.mine", Path: "b:1", Command: "one do", At: "at-call", Result: "unknown"},
			{Automation: "own.other", Path: "each:1[2]/run:1", At: "at-cleared", Result: "unknown", Cleared: true}}}
	look.Missing = append(look.Missing, struct {
		Run        string `json:"run"`
		Automation string `json:"automation"`
		Step       string `json:"step"`
		Value      string `json:"value"`
	}{Automation: "own.mine", Step: "a", Value: "start.none"})
	chosen := chosenAgain{againView: look, Blocked: true, Text: againShown(look, func(step string) string { return "<" + step + ">" })}
	chosen.Text.Version = "1, old run"
	prints("automations again", true, chosen,
		"run: r1", "automation: own.mine", "step: <each>", "version: 1, old run",
		"steps: first, each",
		"inside: 103", "STEP|ITEM", "<copy>|3", "<note>|—", "more: 101",
		"beside: x", "time: at-beside", "state: waiting",
		"calls: 1", "unknown: 1",
		"AUTOMATION|STEP|COMMAND|TIME|RESULT", "own.mine|<b>|one do|at-call|unknown",
		"cleared", "AUTOMATION|STEP|ITEM|TIME|LOG|RESULT", "own.other|<run>|2|at-cleared|cleared|unknown",
		"missing", "AUTOMATION|STEP|NAME|VALUE", "own.mine|<a>|start.none|missing",
		"call again: --unknown")

	prints("automations import", false, draftDoc{Name: "own.x", Problems: []flow.Found{}, NoAnswer: []string{"catalog", "example"}},
		"service: catalog, example, no answer", "draft of own.x: saved")

	prints("automations resume", true, jsonMap{"name": "own.a", "text": jsonMap{"state": "paused"},
		"resumeAsks": resumeQuestion{Asks: true, Original: &namedOne{"zaentrum.a", "a"}, Pause: "no",
			Paused: []namedOne{{"own.b", "second"}}, Points: []string{"first point", "second point"}}},
		"automation: own.a", "state: paused",
		"original: a (zaentrum.a)", "pause original: no",
		"paused by the original", "NAME|TITLE", "own.b|second",
		"decision points: first point, second point")

	prints("automations resume-restored", false, restoredDoc{Resumed: []namedOne{}, Paused: []stillPaused{}}, "no automations")
}

func TestATerminalRunsDoneCallsAgain(t *testing.T) {
	e := newCallEnv(t)
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if strings.Contains(c.body, `"t2"`) {
			_, _ = w.Write([]byte(`{"errors":[{"message":"no"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
	})
	e.publishedCode("mine", handFlow("mine", held, silentStep))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); !strings.HasPrefix(got, "failed") {
		t.Fatal(got)
	}
	// Nothing is unknown, so nothing is asked beside the yes: the press says
	// that what was done is done again.
	said := e.ask("automations again", termIn{"id": id, "step": "s0"})
	if said.ends != "" || !strings.Contains(said.shows, "calls: 1\nAUTOMATION") || strings.Contains(said.shows, "unknown") ||
		!strings.Contains(said.shows, "own.mine|s0|catalog hold|") {
		t.Errorf("ends %q:\n%s", said.ends, said.shows)
	}
	if code, out, printed := said.send(); code != 201 {
		t.Errorf("%d %v\n%s", code, out, printed)
	}
}

func TestATerminalRunsAgain(t *testing.T) {
	e := newCallEnv(t)
	var lost atomic.Bool
	lost.Store(true)
	e.losing(&lost)
	e.publishedCode("mine", handFlow("mine", held, silentStep))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); got != "failed no-answer" {
		t.Fatal(got)
	}
	blocked := e.ask("automations again", termIn{"id": id, "step": "s0"})
	shows := strings.Split(blocked.shows, "\n")
	want := []string{"run: " + id, "automation: own.mine", "step: s0", "version: 1, old run", "steps: s0, s1", "calls: 2", "unknown: 1",
		"AUTOMATION|STEP|COMMAND|TIME|RESULT"}
	if len(shows) != 11 || !slices.Equal(shows[:8], want) || shows[10] != "call again: --unknown" || blocked.ends != "stop" ||
		!strings.HasPrefix(shows[8], "own.mine|s0|catalog hold|") || !strings.HasSuffix(shows[8], "|done") ||
		!strings.HasPrefix(shows[9], "own.mine|s1|catalog hold|") || !strings.HasSuffix(shows[9], "|unknown") {
		t.Errorf("ends %q:\n%s", blocked.ends, blocked.shows)
	}
	lost.Store(false)
	said := e.ask("automations again", termIn{"id": id, "step": "s0", "unknown": true})
	if said.ends != "" || strings.Contains(said.shows, "--unknown") {
		t.Errorf("ends %q:\n%s", said.ends, said.shows)
	}
	code, out, printed := said.send()
	if code != 201 || !strings.Contains(printed, "automation: own.mine\nversion: 1\n") || out["againOf"].(jsonMap)["step"] != "s0" {
		t.Fatalf("%d %v\n%s", code, out["againOf"], printed)
	}
	if got := e.ended(out["id"].(string)); got != "done" {
		t.Error(got)
	}
}
