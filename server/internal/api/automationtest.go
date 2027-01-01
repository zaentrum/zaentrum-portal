package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A test of a flow (section Testing a flow): the draft, or a version, carried out
// for an admin so that nothing changes (package runner, trials.go).
//
// Two locks hold that. Here nothing is signed for a test but a request that reads
// as it is built, whatever a definition, a value or a descriptor says of it
// (signAndSend); and the pass says test, so that the service refuses everything
// else. Only a service known to refuse it is asked at all: the catalog and
// portal-api itself, and an addon whose command says so.

// ─── what may be called ──────────────────────────────────────────────────────

// readsOnly says that the request, as it is sent, changes nothing: a GET without
// a body, or a POST of one GraphQL query, and in either an address that carries
// nothing a service could take for more than a query.
func (r callRequest) readsOnly() bool {
	switch r.Method {
	case http.MethodPost:
		if _, query := graphQLBody(json.RawMessage(r.Body)); !query {
			return false
		}
	case http.MethodGet:
		if r.Body != "" {
			return false
		}
	default:
		return false
	}
	u, err := url.ParseRequestURI(r.Target)
	if err != nil {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || slices.ContainsFunc(strings.Split(u.Path, "/"), mayMutate) {
		return false
	}
	for name, values := range query {
		if namesPersisted(name) || mayMutate(name) || slices.ContainsFunc(values, mayMutate) {
			return false
		}
	}
	return true
}

// persistedNames are how a request names a document its service keeps, in small
// letters without what stands between the words: what such a one does nobody
// knows here.
var persistedNames = []string{"persistedquery", "sha256hash", "queryid", "queryhash", "documentid", "docid", "operationid", "operationhash"}

func namesPersisted(name string) bool {
	letters := strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			return c
		}
		return -1
	}, strings.ToLower(name))
	return slices.ContainsFunc(persistedNames, func(is string) bool { return strings.Contains(letters, is) })
}

// mayMutate says that a service could read a text as more than a GraphQL query:
// it is a document with something else, or JSON that holds one, or names one its
// service keeps, by a name or a value and however deep. So is a text that has a
// brace or an escape and can be read as neither.
func mayMutate(s string) bool {
	_, others, document := graphQLOperations(s)
	if document && others > 0 {
		return true
	}
	// Token by token: of two members of one name each counts, and of a text
	// that goes on behind its JSON what stands before.
	text := strings.TrimPrefix(s, byteOrderMark)
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	for {
		token, err := dec.Token()
		if err != nil {
			break
		}
		// One inside is shorter than the text, so this comes to an end.
		if is, ok := token.(string); ok && (namesPersisted(is) || mayMutate(is)) {
			return true
		}
	}
	return !json.Valid([]byte(text)) && (strings.Contains(s, `\`) || !document && strings.Contains(s, "{"))
}

// refusesTests says that the service of a command is known to refuse a pass that
// says test for whatever changes something. The catalog and portal-api
// (takePass) do; of an addon its descriptor says so, of nobody else anything
// does.
func (c automationCommand) refusesTests() bool {
	if c.Addon {
		return c.Command.Auto != nil && !c.Command.Auto.Bad && c.Command.Auto.Test
	}
	return c.Service == portalServiceName || c.Service == catalogServiceName
}

// testCalls is what the calls of one test are held to.
type testCalls struct {
	a *API
	// commands are those the tested text names.
	commands map[string]bool

	mu sync.Mutex
	// held is how each of them is declared: as the test began, or as it was read
	// first where its service didn't answer then.
	held map[string]string
}

func (a *API) testCallsOf(d flow.Definition, world automationWorld) *testCalls {
	t := &testCalls{a: a, commands: map[string]bool{}}
	for _, c := range flow.MayDo(d, nil).Commands {
		t.commands[c.Name] = true
	}
	t.changed(world)
	return t
}

// changed says that one of the commands is declared otherwise than it was held to
// be. It asks for all of them and not for the one that is called: what another
// one answered is given on by what that one's data was said to be.
func (t *testCalls) changed(world automationWorld) (changed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held == nil {
		t.held = map[string]string{}
	}
	for name := range t.commands {
		c, there := world.commands[name]
		if !there {
			continue // gone, or its service doesn't answer: the call says so
		}
		now := c.judged()
		if was, met := t.held[name]; met && was != now {
			changed = true
		} else {
			t.held[name] = now
		}
	}
	return changed
}

// judged is all of a declaration that decides what a test may do with the
// command: what is sent and where, what its plan and its wait are, and what it
// says for automations. What it is called is no part of it.
func (c automationCommand) judged() string {
	is := struct {
		Service, Address, Closed, Method, Path string
		Addon                                  bool
		Inputs                                 []keptInput
		Secret                                 []string
		Body, Plan, Wait, Page                 json.RawMessage
		Auto                                   *automationDecl
	}{c.Service, c.Address, c.Closed, c.Command.Method, c.Command.Path, c.Addon, keptInputs(c.Command), nil,
		canonicalJSON(c.Command.Body), keptPlan(c.Command), canonicalJSON(c.Command.Wait), canonicalJSON(c.Command.Page), c.Command.Auto}
	for _, p := range c.Command.Params {
		if p.Secret {
			is.Secret = append(is.Secret, p.Name)
		}
	}
	slices.Sort(is.Secret)
	return string(jsonValue(is))
}

// may is the check before each pass of a test: the switch is on, the automation
// is there, the text that is tested names the command, which is offered and
// open; no command is declared otherwise than as the test began; its service
// refuses what a test may not do; and the test goes on.
func (t *testCalls) may(ctx context.Context, run automationRun, world automationWorld, command string) callEnd {
	if !t.a.cfg.AutomationsEnabled {
		return callBlocked{"switched-off"}
	}
	if !t.commands[command] {
		return callBlocked{codeRefused}
	}
	if t.changed(world) {
		return callBlocked{"command-changed"}
	}
	c, end := callCommand(world, command)
	if end != nil {
		return end
	}
	if !c.refusesTests() {
		return callUnasked{}
	}
	if err := t.a.runGate.Do(ctx, func(ctx context.Context) error {
		if err := t.a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
			row, err := tx.Get(run.Automation)
			if errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil {
				end, err = callBlocked{"removed"}, nil
			}
			return err
		}); err != nil || end != nil {
			return err
		}
		going, err := t.a.autos.TestGoing(ctx, run.Run, run.Automation)
		if err == nil && !going {
			end = callBlocked{"stopped"}
		}
		return err
	}); err != nil {
		return callNotMade{err}
	}
	return end
}

// ─── asking for one ──────────────────────────────────────────────────────────

// testBody asks for a test: of the version of that number, or of the draft, whose
// revision is the one the page shows. The input is that of a run, or typed. What
// a step answers that isn't called is typed by its id, before the run's.
type testBody struct {
	Version  int                        `json:"version"`
	Revision *int64                     `json:"revision"`
	Start    string                     `json:"start"`
	Input    map[string]json.RawMessage `json:"input"`
	Run      string                     `json:"run"`
	Answers  map[string]typedAnswer     `json:"answers"`
}

// typedAnswer is the answer typed for a step, or by which exit it ends in place
// of one: yes and no of a question, late, and failed with its reason. Of a script
// Calls are those of what it asks for and isn't called, in their order.
type typedAnswer struct {
	Answer json.RawMessage `json:"answer"`
	Exit   string          `json:"exit"`
	Reason string          `json:"reason"`
	Calls  []typedAnswer   `json:"calls"`
}

// failedReasons are why a call fails that its service answered, or didn't: a
// typed failure of one has no other.
var failedReasons = []string{codeRefused, "no-answer", "selection-changed", "answer-too-large"}

// of holds a typed answer to a step of that kind; ok is false where the step
// can't end so.
func (t typedAnswer) of(kind string) (out runner.Typed, ok bool) {
	exits := map[string][]string{"action": {"failed", "late"}, "flow": {"failed", "late"}, "ask": {"yes", "no", "late"}, "wait": {"late"},
		"model": {"failed"}, "script": {}, "call": {"failed", "late"}}[kind]
	if exits == nil || (kind != "script") != (t.Calls == nil) {
		return out, false
	}
	if kind == "script" {
		for _, c := range t.Calls {
			call, ok := c.of("call")
			if !ok {
				return out, false
			}
			out.Calls = append(out.Calls, call)
		}
		return out, t.Answer == nil && t.Exit == "" && t.Reason == ""
	}
	out = runner.Typed{Answer: t.Answer, Exit: t.Exit, Reason: t.Reason}
	switch {
	case t.Exit == "":
		// Who answers a question is the admin who tests.
		return out, t.Answer != nil && t.Reason == "" && kind != "ask"
	case t.Answer != nil || !slices.Contains(exits, t.Exit):
		return out, false
	case t.Exit != "failed":
		return out, t.Reason == ""
	case t.Reason == "":
		out.Reason = codeRefused
	case kind == "flow":
		// An automation names its own.
		return out, codeForm.MatchString(t.Reason) && t.Reason != "command-changed"
	default:
		return out, slices.Contains(failedReasons, t.Reason)
	}
	return out, true
}

// testAnswers holds the typed answers to the steps of a definition.
func testAnswers(f *runner.Flow, typed map[string]typedAnswer) (map[string]runner.Typed, error) {
	out := map[string]runner.Typed{}
	for id, t := range typed {
		kind := f.Kind(id)
		if kind == "" {
			return nil, refusing(http.StatusBadRequest, "not-declared", "step", clip(id, 64))
		}
		is, ok := t.of(kind)
		if !ok {
			return nil, refusing(http.StatusBadRequest, "value", "step", clip(id, 64))
		}
		out[id] = is
	}
	return out, nil
}

// testStart is the start a test begins with: the one named, else that of the run
// it takes its input from, else the one there is. Those of a kind that isn't
// carried out yet are none.
func testStart(d flow.Definition, named, ofRun string) (flow.M, error) {
	starts := []flow.M{}
	list, _ := d["starts"].([]any)
	for _, x := range list {
		s, _ := x.(flow.M)
		if kind, _ := s["kind"].(string); kind != "" && !slices.Contains(runner.NotYet.Starts, kind) {
			starts = append(starts, s)
		}
	}
	for _, id := range []string{named, ofRun} {
		for _, s := range starts {
			if id != "" && s["id"] == id {
				return s, nil
			}
		}
		if named != "" {
			break
		}
	}
	if named != "" || len(starts) == 0 {
		return nil, refusing(http.StatusBadRequest, "no-start", "start", clip(named, 64))
	}
	if len(starts) == 1 {
		return starts[0], nil
	}
	said := []map[string]any{}
	for _, s := range starts {
		title, _ := s["title"].(string)
		said = append(said, map[string]any{"id": s["id"], "title": title, "kind": s["kind"]})
	}
	return nil, refusing(http.StatusBadRequest, "start-needed", "starts", said)
}

// failureFields are what a failure gives the start it makes.
var failureFields = []string{"run", "automation", "reason", "step", "ended"}

// testInput is a typed input as the start gives it to the run, as JSON: by its
// takes, a fact's body, or what a failure says.
func testInput(start flow.M, given map[string]json.RawMessage) (string, error) {
	switch start["kind"] {
	case runner.ByHand, runner.ByFlow:
		input, err := startInput(start, startBody{Input: given})
		if err != nil {
			return "", err
		}
		return string(jsonValue(input)), nil
	case runner.ByFact:
		body := "{}"
		if given != nil {
			body = string(jsonValue(given))
		}
		if !runner.FactMeets(start, body) {
			return "", refusing(http.StatusBadRequest, "value", "input", "where").saying("where: not met")
		}
		return body, nil
	}
	fields := []string{} // a schedule gives nothing
	if start["kind"] == runner.ByFailure {
		fields = failureFields
	}
	for name, is := range given {
		if !slices.Contains(fields, name) {
			return "", refusing(http.StatusBadRequest, "not-declared", "input", clip(name, 64))
		}
		var text string
		if json.Unmarshal(is, &text) != nil {
			return "", refusing(http.StatusBadRequest, "value", "input", name)
		}
	}
	if given == nil {
		return "{}", nil
	}
	return string(jsonValue(given)), nil
}

// stepProblems are the problems of a definition that keep a step from being
// begun, by the steps' ids, the first of each. What a step of a kind that isn't
// carried out would ask is shown all the same, and a service that did not answer
// may do so when it is called.
func stepProblems(found []flow.Found) map[string]string {
	out := map[string]string{}
	for _, p := range blocking(found) {
		if _, has := out[p.Step]; p.Step != "" && !has && p.Code != "not-yet" && p.Code != "no-answer" {
			out[p.Step] = p.Code
		}
	}
	return out
}

func (a *API) testAutomation(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var body testBody
	if r.ContentLength != 0 {
		if err := automationBody(w, r, mostCodeBody, &body); err != nil {
			var no *automationRefusal
			if errors.As(err, &no) && no.Code == "too-large" {
				err = no.saying("input: too large")
			}
			automationFailed(w, err)
			return
		}
	}
	id, err := a.beginTest(r, name, body)
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerRun(w, r, id, http.StatusCreated, true)
}

// beginTest reads what is tested and begins it: the text as it stands now, and
// no later one.
func (a *API) beginTest(r *http.Request, name string, body testBody) (string, error) {
	ctx := r.Context()
	if body.Version < 0 || body.Version > 1<<30 || body.Version > 0 && body.Revision != nil || body.Run != "" && body.Input != nil ||
		strings.ContainsRune(body.Run+body.Start, 0) {
		return "", refusing(http.StatusBadRequest, "body")
	}
	if !a.cfg.AutomationsEnabled {
		return "", refusing(http.StatusConflict, "automations-off")
	}
	trials := a.trials.Load()
	if trials == nil {
		return "", refusing(http.StatusServiceUnavailable, codeUnavailable)
	}
	reading, cancel := context.WithTimeout(ctx, startReading)
	world := a.withCodesOf(ctx, a.callWorld(reading), name, body.Version)
	cancel()
	asked := runner.TestAsked{Automation: name, Version: body.Version, ByName: callerName(r)}
	if p, _ := auth.PrincipalFrom(ctx); p != nil {
		asked.BySub = p.Subject
	}
	if asked.BySub == "" {
		asked.BySub = asked.ByName
	}
	var lines flow.Lines
	ofRun := "" // the start of the run
	if err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		if row.RemovedAt != nil {
			return refusing(http.StatusConflict, "removed")
		}
		if body.Version > 0 {
			v, err := versionNamed(tx, name, body.Version)
			if err != nil {
				return err
			}
			asked.Code = v.Code
		} else {
			if row.Draft == nil {
				return refusing(http.StatusConflict, "no-draft")
			}
			if body.Revision != nil && *body.Revision != int64(row.Revision) {
				return changedMeanwhile(row.DraftBy, row.DraftAt)
			}
			asked.Code, asked.Revision = *row.Draft, int64(row.Revision)
		}
		if asked.Def, lines, err = flow.Parse(asked.Code); err != nil {
			if fault, ok := faultOf(err); ok {
				return refusing(http.StatusUnprocessableEntity, "fault", "line", fault.Line, "code", fault.Code)
			}
			return err
		}
		asked.Settings = settingsOf(asked.Def, row.Parameters)
		if world, err = a.withFlows(tx, world, name); err != nil {
			return err
		}
		if body.Run == "" {
			return nil
		}
		run, err := tx.ShownRun(body.Run)
		if err != nil {
			return noRun(err)
		}
		if run.Automation != name {
			return refusing(http.StatusNotFound, "no-run")
		}
		asked.Past = &runner.PastRun{ID: run.ID, Kept: heldBy(run)}
		ofRun = run.Start
		return nil
	}); err != nil {
		return "", err
	}
	start, err := testStart(asked.Def, body.Start, ofRun)
	if err != nil {
		return "", err
	}
	asked.Start, _ = start["id"].(string)
	if asked.Past == nil {
		if asked.Input, err = testInput(start, body.Input); err != nil {
			return "", err
		}
	} else {
		_, code, declared, err := a.autos.AutomationRun(ctx, asked.Past.ID)
		if err != nil {
			return "", noRun(err)
		}
		asked.Past.Def, _, _ = flow.Parse(code) // nil where it can't be read any more
		asked.Past.Declared = declared
		whole := false
		if asked.Input, _, whole, err = a.autos.PastText(ctx, asked.Past.ID, 1, "input", mostAnswer); err != nil {
			return "", err
		}
		if !whole || asked.Input == "" {
			return "", refusing(http.StatusConflict, "cut")
		}
	}
	if asked.Answers, err = testAnswers(runner.NewFlow(asked.Def, nil), body.Answers); err != nil {
		return "", err
	}
	asked.Declared, _ = world.declared(asked.Def)
	asked.Problems = stepProblems(world.problems(asked.Def, lines))
	asked.Services = runnerServices{a: a, test: a.testCallsOf(asked.Def, world)}
	asked.Clean = func(command, answer string) string {
		if c, ok := world.commands[command]; ok && c.Command.Auto != nil && len(c.Command.Auto.Secrets) > 0 {
			return string(withoutSecrets(json.RawMessage(answer), c.Command.Auto.Secrets))
		}
		return answer
	}
	id, err := trials.Begin(ctx, asked)
	var goes *store.TestGoesOnError
	switch {
	case errors.As(err, &goes):
		return "", refusing(http.StatusConflict, "test-goes-on", "id", goes.ID)
	case errors.Is(err, store.ErrTestsFull):
		return "", refusing(http.StatusConflict, "tests-full")
	case errors.Is(err, runner.ErrNoTrials):
		return "", refusing(http.StatusServiceUnavailable, codeUnavailable)
	}
	return id, err
}

// ─── its end ─────────────────────────────────────────────────────────────────

// stopTest ends a test an admin stops; an id that is none is no-run.
func (a *API) stopTest(w http.ResponseWriter, r *http.Request, id string) {
	by := callerName(r)
	ended, err := a.autos.EndTest(r.Context(), id, "stopped", "by-admin", by, runner.EndText("stopped", "by-admin", by))
	if err != nil {
		automationFailed(w, err)
		return
	}
	if trials := a.trials.Load(); ended && trials != nil {
		trials.Let(id)
	}
	if ended {
		a.answerRun(w, r, id, http.StatusOK, true)
		return
	}
	out, err := a.runOf(r, id, "", true)
	if err == nil {
		err = refusing(http.StatusConflict, "run-ended", "state", out.State, "reason", out.Reason)
	}
	automationFailed(w, err)
}
