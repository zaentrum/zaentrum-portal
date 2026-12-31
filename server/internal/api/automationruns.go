package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The runner of the automations as portal-api runs it (chapter 23, section The
// runner): package runner carries the runs out, and what it calls goes through
// here, to prepareCall and sendCall (automationcall.go).

// RunRuns runs the runner until ctx ends. Switched off, it ends every run that
// goes on, now and once a minute, and does nothing else: another portal-api that
// has not stopped yet may begin one still.
func (a *API) RunRuns(ctx context.Context) {
	switch {
	case a.autos == nil:
	case a.cfg.AutomationsEnabled:
		loop := a.newRunner()
		a.loop.Store(loop)
		defer a.loop.Store(nil)
		bus := a.newFactBus(loop.Came)
		a.bus.Store(bus)
		defer a.bus.Store(nil)
		trials := a.newTrials()
		a.trials.Store(trials)
		defer a.trials.Store(nil)
		var beside sync.WaitGroup
		beside.Add(2)
		go func() {
			defer beside.Done()
			bus.Run(ctx)
		}()
		go func() {
			defer beside.Done()
			<-ctx.Done()
			trials.Close()
		}()
		loop.Run(ctx)
		beside.Wait()
	default:
		a.endRuns(ctx, endEvery, endAgain)
	}
}

// How often the runs that go on are ended while the runner is off, and how soon
// again where that failed. Variables, so that a test is short.
var endEvery, endAgain = time.Minute, 5 * time.Second

// endRuns ends the runs that go on, each time in one statement: every so often,
// and again sooner where it failed.
func (a *API) endRuns(ctx context.Context, every, again time.Duration) {
	for {
		wait := every
		use, cancel := context.WithTimeout(ctx, 30*time.Second)
		// A restore is dealt with while the runner is off too.
		err := a.MeetRestore(use)
		if err == nil {
			_, err = runner.EndAll(use, a.autos, "switched-off")
			_, tests := a.autos.EndAllTests(use, "stopped", "switched-off", runner.EndText("stopped", "switched-off", ""))
			err = errors.Join(err, tests)
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			log.Printf("automations: switched off, and the runs that go on could not be ended, again in %s: %v", again, err)
			wait = again
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// MeetRestore deals with a restore of the database, where there was one
// (runner.Meet). portal-api does it as it starts, before anything may begin.
func (a *API) MeetRestore(ctx context.Context) error {
	if a.autos == nil {
		return nil
	}
	_, _, err := runner.Meet(ctx, a.autos)
	return err
}

func (a *API) newRunner() *runner.Loop {
	zone, ok := runner.Zone(a.cfg.TimeZone)
	if !ok {
		log.Printf("automations: PORTAL_TIME_ZONE %q is no zone of the time zone database: the schedules go by UTC", a.cfg.TimeZone)
	}
	return runner.New(runner.Config{Store: a.autos, Services: runnerServices{a: a}, Gate: a.runGate, Zone: zone, Settings: settingsOf,
		Changed: a.changedNow, Scripts: a.scripts, Long: a.runLong})
}

// newTrials carries out the tests of flows, beside the runner and with its
// bounds.
func (a *API) newTrials() *runner.Trials {
	zone, _ := runner.Zone(a.cfg.TimeZone)
	c := runner.TrialConfig{Store: a.autos, Gate: a.runGate, Zone: zone, Long: a.runLong}
	if a.scripts != nil {
		c.Scripts = a.scripts
	}
	return runner.NewTrials(c)
}

// changedNow reads the installation, and answers what says of an approval which
// of its commands are declared otherwise now, as the check of a call says it.
func (a *API) changedNow(ctx context.Context) func(declared string, d flow.Definition) []string {
	world := a.callWorld(ctx)
	return func(declared string, d flow.Definition) (names []string) {
		for _, c := range world.changedCommands(declared, d) {
			names = append(names, c.Command)
		}
		return names
	}
}

// settingsOf are the parameters' values of a definition, by their names.
func settingsOf(d flow.Definition, kept string) map[string]any {
	out := map[string]any{}
	for _, p := range parametersOf(d, kept) {
		name, _ := p["name"].(string)
		out[name] = p["value"]
	}
	return out
}

// runnerServices are the services as the runner calls them.
type runnerServices struct {
	a *API
	// test is set for the calls of a test of a flow (automationtest.go), and
	// holds them to what one may call.
	test *testCalls
}

var _ runner.Services = runnerServices{}

func (s runnerServices) runOf(c runner.Calling) automationRun {
	run := runOfCall(c)
	run.Test = s.test != nil
	return run
}

func runOfCall(c runner.Calling) automationRun {
	return automationRun{Automation: c.Automation, Version: c.Version, Approval: c.Approval, Run: c.Run, Step: c.Step, Call: c.Call, Again: c.Again,
		Hold: c.Hold}
}

// may is portal-api's check, which sees a pause, and the runner's own beside it:
// the run is still held under the number the call names, and nothing ended it.
func (s runnerServices) may(ctx context.Context, run automationRun, world automationWorld, command string) callEnd {
	if s.test != nil {
		return s.test.may(ctx, run, world, command)
	}
	var end callEnd
	if err := s.a.runGate.Do(ctx, func(ctx context.Context) error {
		// The run that calls is held: of a call repeated from an older one, the newer.
		calls := run.Run
		if run.Again != "" {
			calls = run.Again
		}
		words, _, err := s.a.autos.RunWords(ctx, []store.HeldRun{{ID: calls, Hold: run.Hold}})
		if err != nil {
			return err
		}
		if w, held := words[calls]; !held || w.Over != "" {
			end = callBlocked{"stopped"}
		} else {
			end = s.a.automationMayCall(ctx, run, world, command)
		}
		return nil
	}); err != nil {
		return callNotMade{err}
	}
	return end
}

// outcomeOf is what the runner makes of how a call ended. ours says that a code
// may be portal-api's own, of a request it doesn't make.
func outcomeOf(run automationRun, end callEnd, ours bool) runner.Outcome {
	switch end := end.(type) {
	case callAnswered:
		if end.TooLarge {
			return runner.Outcome{Kind: runner.TooLarge}
		}
		return runner.Outcome{Kind: runner.Answered, Answer: string(end.Answer), Page: end.Page}
	case callRefused:
		if ours {
			switch end.Code {
			case "answer-too-large":
				return runner.Outcome{Kind: runner.TooLarge}
			case codeNotDeclared, codeValueMissing:
				return runner.Outcome{Kind: runner.Never, Reason: end.Code, Details: end.Said}
			}
		}
		return runner.Outcome{Kind: runner.Refused, Code: end.Code, Details: end.Said}
	case callBlocked:
		switch end.Why {
		case "command-changed", codeRefused:
			return runner.Outcome{Kind: runner.Never, Reason: end.Why}
		}
		if run.Test && end.Why != "stopped" {
			return runner.Outcome{Kind: runner.Held, Reason: end.Why} // a test ends by that
		}
		return runner.Outcome{Kind: runner.Held}
	case callUnasked:
		return runner.Outcome{Kind: runner.Unasked}
	case callUnread:
		return runner.Outcome{Kind: runner.Silent}
	case callNotMade:
		// It was not sent, and it may be another time.
		log.Printf("automations: the call %s could not be made: %v", run.key(), end.Err)
		return runner.Outcome{Kind: runner.Silent}
	}
	return runner.Outcome{Kind: runner.NoAnswer}
}

func (s runnerServices) Prepare(ctx context.Context, c runner.Calling, with string) (runner.Prepared, runner.Outcome, bool) {
	run := s.runOf(c)
	var prepared *preparedCall
	var end callEnd
	if c.Script {
		prepared, end = s.a.prepareSeen(ctx, run, c.Command, inputsOf(with), c.Seen, c.Stale, s.may)
	} else {
		prepared, end = s.a.prepareCall(ctx, run, c.Command, inputsOf(with), s.may)
	}
	if end != nil {
		return runner.Prepared{}, outcomeOf(run, end, true), false
	}
	if s.test != nil {
		prepared.Request.Key = "" // it has none, as nothing with one is sent
	}
	request, err := json.Marshal(prepared.Request)
	if err != nil {
		return runner.Prepared{}, outcomeOf(run, callNotMade{err}, true), false
	}
	out := runner.Prepared{Request: string(request), Key: prepared.Request.Key, Plan: string(prepared.Plan), Nothing: prepared.Request.Done}
	out.Unsent = s.test != nil && !prepared.Request.Done && !prepared.Request.readsOnly()
	return out, runner.Outcome{}, true
}

func (s runnerServices) Plan(ctx context.Context, c runner.Calling, with string) runner.Outcome {
	run := s.runOf(c)
	plan, end := s.a.planAlone(ctx, run, c.Command, inputsOf(with), s.may)
	if end != nil {
		return outcomeOf(run, end, true)
	}
	return runner.Outcome{Kind: runner.Answered, Answer: string(plan)}
}

func (s runnerServices) Send(ctx context.Context, c runner.Calling, request string) runner.Outcome {
	run := s.runOf(c)
	var r callRequest
	if err := json.Unmarshal([]byte(request), &r); err != nil {
		return outcomeOf(run, callNotMade{err}, false)
	}
	return outcomeOf(run, s.a.sendCall(ctx, r, run, s.may), false)
}

// inputsOf are a step's inputs as they are kept, their numbers as they were
// written.
func inputsOf(with string) map[string]any {
	v, _ := decodedJSON([]byte(with))
	inputs, _ := v.(map[string]any)
	return inputs
}

// ─── waiting for the end of what a command began ─────────────────────────────

// declaredWait is commands[].wait: a read, the condition on its answer that ends
// the wait, the one that ends it as failed, and how long it lasts.
type declaredWait struct {
	Read   *declaredCall   `json:"read"`
	Until  *planStop       `json:"until"`
	Failed *planStop       `json:"failed"`
	Limit  json.RawMessage `json:"limit"`
}

// waitOf is the wait of a command as it is declared now, with the command; end
// says why there is none.
func (s runnerServices) waitOf(ctx context.Context, run automationRun, command string) (world automationWorld, c automationCommand, wait declaredWait, end callEnd) {
	world = s.a.callWorld(ctx)
	if end = s.may(ctx, run, world, command); end != nil {
		return world, c, wait, end
	}
	if c, end = callCommand(world, command); end != nil {
		return world, c, wait, end
	}
	if !given(c.Command.Wait) || json.Unmarshal(c.Command.Wait, &wait) != nil || wait.Read == nil {
		return world, c, wait, callRefused{Code: codeNotDeclared}
	}
	return world, c, wait, nil
}

func (s runnerServices) Limit(ctx context.Context, c runner.Calling) (time.Duration, runner.Outcome, bool) {
	run := s.runOf(c)
	_, _, wait, end := s.waitOf(ctx, run, c.Command)
	if end != nil {
		return 0, outcomeOf(run, end, true), false
	}
	var seconds float64
	var text string
	limit := runner.MostFollow
	switch {
	case !given(wait.Limit):
	case json.Unmarshal(wait.Limit, &seconds) == nil && seconds > 0:
		limit = time.Duration(min(seconds, limit.Seconds()) * float64(time.Second))
	case json.Unmarshal(wait.Limit, &text) == nil:
		if d, err := time.ParseDuration(text); err == nil && d > 0 {
			limit = min(d, limit)
		}
	}
	return limit, runner.Outcome{}, true
}

// Look makes the wait's read once, with a pass of its own, and judges it as zae
// does: failed is asked only where until holds.
func (s runnerServices) Look(ctx context.Context, c runner.Calling, with string, answered runner.AnsweredAt) (o runner.Outcome, more bool) {
	run := s.runOf(c)
	world, command, wait, end := s.waitOf(ctx, run, c.Command)
	if end != nil {
		return outcomeOf(run, end, true), false
	}
	values, code := callValues(command.Command, inputsOf(with))
	if code != "" {
		return outcomeOf(run, callRefused{Code: code}, true), false
	}
	prefix, ok := s.a.servicePrefix(command)
	if !ok {
		return outcomeOf(run, callUnread{command.Service}, true), false
	}
	read, end := s.a.readPlan(ctx, run, world, command, *wait.Read, values, prefix, s.may)
	if end != nil {
		return outcomeOf(run, end, true), false
	}
	if !json.Valid(read) {
		return runner.Outcome{Kind: runner.NoAnswer}, false
	}
	holds := func(w planStop) bool {
		filled, err := ofAnswer(w, answered)
		if err != nil {
			return false // the runner knows, and reads again
		}
		return filled.holds(read, values)
	}
	o = runner.Outcome{Kind: runner.Answered}
	switch {
	case wait.Until != nil && !holds(*wait.Until):
		more = true
	case wait.Failed != nil && (wait.Failed.Set != nil || len(wait.Failed.Is) > 0 || len(wait.Failed.Not) > 0) && holds(*wait.Failed):
		o.Kind = runner.Refused
	}
	o.Answer = string(withoutSecrets(read, command.Command.Auto.Secrets))
	return o, more
}

// ofAnswer puts the values of the call's own answer into a condition: a value
// "{answer.<path>}" stands for what the answer holds there.
func ofAnswer(w planStop, answered runner.AnsweredAt) (planStop, error) {
	var failed error
	put := func(raw json.RawMessage) json.RawMessage {
		if len(raw) == 0 {
			return raw
		}
		v, err := decodedJSON(raw)
		if err != nil {
			return raw
		}
		list, many := v.([]any)
		if !many {
			list = []any{v}
		}
		for i, e := range list {
			text, _ := e.(string)
			if path, ok := strings.CutPrefix(text, "{answer."); ok && strings.HasSuffix(path, "}") {
				is, err := answered(strings.TrimSuffix(path, "}"))
				failed = errors.Join(failed, err)
				list[i], _ = decodedJSON(is)
			}
		}
		return jsonValue(list)
	}
	w.Is, w.Not = put(w.Is), put(w.Not)
	return w, failed
}
