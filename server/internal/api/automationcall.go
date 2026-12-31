package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/redact"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A call of a declared command that an automation makes (chapter 23, sections
// The runner and What an automation acts as). It is made in two parts, so that
// what is sent can be written down before it is: prepareCall holds the values
// to the declaration, reads the plan and answers the exact request, and
// sendCall signs a pass for that request and sends it. What comes back is one
// of the callEnds, told apart by its type. The runner is the one caller
// (automationruns.go).

// automationRun is what a call is made for.
type automationRun struct {
	// Automation is its full name, Version the number the run began with,
	// Approval the id of the approval it began with.
	Automation string
	Version    int
	Approval   int64
	// Run, Step and Call are the run, the step's path and the call's number
	// within it, which the pass and the key name.
	Run, Step string
	Call      int
	// Again is the run that makes the call, where it repeats one of an older
	// run with its key: Run, Step and Call are the older run's then.
	Again string
	// Hold is the number of the hold the runner has on the run: for its
	// check.
	Hold int64
	// Test: Run is a test of the flow (automationtest.go). Its pass says so, and
	// is signed for a request that reads and for no other.
	Test bool
}

// key is the key of the call, which a service keeps.
func (r automationRun) key() string { return r.Run + "/" + r.Step + "/" + strconv.Itoa(r.Call) }

// callRequest is the one request of a call, as it can be written down and
// read again.
type callRequest struct {
	// Service is the service by its key, which the pass is for; Command what
	// the flow names.
	Service string `json:"service"`
	Command string `json:"command"`
	Method  string `json:"method"`
	// Target is the path with its query, as the service receives it.
	Target string `json:"target"`
	Body   string `json:"body,omitempty"`
	// Key is the call's key, for a command that changes something.
	Key string `json:"key,omitempty"`
	// Timeout is how long one call may take, in seconds.
	Timeout int `json:"timeout"`
	// Done: the plan said there is nothing to do (confirm.done), so nothing is
	// sent and the call is answered null.
	Done bool `json:"done,omitempty"`
	// GraphQL, Result and Secrets are how the answer is read, as the
	// declaration said when the request was written.
	GraphQL bool     `json:"graphql,omitempty"`
	Result  string   `json:"result,omitempty"`
	Secrets []string `json:"secrets,omitempty"`
}

// form is how the answer to the request is read.
func (r callRequest) form() answerForm {
	return answerForm{graphQL: r.GraphQL, result: r.Result, secrets: r.Secrets, secretive: len(r.Secrets) > 0}
}

// preparedCall is a call that is ready to be sent, and what its plan answered,
// without its secrets.
type preparedCall struct {
	Request callRequest     `json:"request"`
	Plan    json.RawMessage `json:"plan,omitempty"`
}

// callEnd is how a call ended.
type callEnd interface{ callEnded() }

// callAnswered: the service answered, with Answer as the command declares it,
// without its secrets. TooLarge: it answered past what is read; the command
// was done, and Answer is nothing.
type callAnswered struct {
	Answer   json.RawMessage
	TooLarge bool
	// Page counts the answer of a command with pages.
	Page *runner.Paged
}

// callRefused: nothing was done. Code is the service's, or why portal-api
// sends no such request. Said is the service's own sentence, for the run log
// alone: no value of a flow reads it, no code is taken from it, and it stands
// in no answer to a service. It is empty of a command with secrets, and where
// portal-api refuses before anything is sent, but for a script, whose plan it
// names.
type callRefused struct{ Code, Said string }

// callNoAnswer: nobody knows whether it was done. The same request may be sent
// again with its key.
type callNoAnswer struct{}

// callBlocked: nothing was signed or sent, by the check: stopped, paused,
// command-changed or refused.
type callBlocked struct{ Why string }

// callUnread: nothing was signed or sent, as the service's descriptor was not
// read. It is read again.
type callUnread struct{ Service string }

// callNotMade: nothing was sent, by a fault of portal-api's own: its database,
// its key.
type callNotMade struct{ Err error }

// callUnasked, of a test alone: nothing was signed or sent, as the request may
// change something, or as nothing says that the service would refuse that.
type callUnasked struct{}

func (callAnswered) callEnded() {}
func (callRefused) callEnded()  {}
func (callNoAnswer) callEnded() {}
func (callBlocked) callEnded()  {}
func (callUnread) callEnded()   {}
func (callNotMade) callEnded()  {}
func (callUnasked) callEnded()  {}

// automationCheck says whether a pass may be signed for command now: nil where
// it may, else how the call ends. It is asked right before each pass is
// signed, the plan's too.
type automationCheck func(ctx context.Context, run automationRun, world automationWorld, command string) callEnd

// automationMayCall is portal-api's check (section What an automation acts
// as): the runner is on; the automation is installed and not paused; the
// approval the run began with is still there, of this version, and not
// withdrawn; and the command is one the version's newest approval names,
// declared as it was approved. That the runner still holds the run is its own
// to add.
func (a *API) automationMayCall(ctx context.Context, run automationRun, world automationWorld, command string) callEnd {
	stopped, changed, refused := callBlocked{"stopped"}, callBlocked{"command-changed"}, callBlocked{codeRefused}
	if !a.cfg.AutomationsEnabled {
		return stopped
	}
	var end callEnd
	err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		row, err := tx.Get(run.Automation)
		switch {
		case errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil:
			end = stopped
			return nil
		case err != nil:
			return err
		}
		// One removed and made anew under its name has other approvals: no
		// run of the old one goes on under them.
		stands, err := tx.ApprovalStands(run.Approval, run.Automation, run.Version)
		if err != nil {
			return err
		}
		var approval *store.AutomationApproval
		if stands {
			if approval, err = tx.ApprovalOf(run.Automation, run.Version); err != nil {
				return err
			}
		}
		if approval == nil {
			end = stopped
			return nil
		}
		pauses, err := tx.Pauses(run.Automation)
		if err != nil {
			return err
		}
		if len(pauses) > 0 {
			end = callBlocked{"paused"}
			return nil
		}
		var kept map[string]keptCommand
		if err := json.Unmarshal([]byte(approval.Declared), &kept); err != nil {
			log.Printf("automations: what an approval of %s kept of its commands can't be read: %v", run.Automation, err)
			end = changed
			return nil
		}
		old, named := kept[command]
		if !named {
			end = refused
			return nil
		}
		now, there := world.kept[command]
		switch {
		case !there && (world.unread || world.unanswered[old.Service]):
			end = callUnread{old.Service}
		case !there:
			end = refused
		case !sameDeclaration(old, now):
			end = changed
		case world.commands[command].Closed != "":
			end = refused
		}
		return nil
	})
	if err != nil {
		return callNotMade{err}
	}
	return end
}

// sameDeclaration says that a command is declared as it was kept.
func sameDeclaration(old, now keptCommand) bool {
	a, errA := json.Marshal(old)
	b, errB := json.Marshal(now)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

// callWorld is the installation a call is held to: its reading is waited for,
// where the last is no longer fresh. Where no current one can be had, or the
// installed addons can't be listed, the installation is unread, and nothing is
// signed: a command is not gone for that.
func (a *API) callWorld(ctx context.Context) automationWorld {
	found, ok := a.currentReading(ctx)
	if !ok {
		return installationOf(nil, nil)
	}
	var installed []model.Addon
	if err := a.runGate.Do(ctx, func(ctx context.Context) (err error) {
		installed, err = a.addons.ListAddons(ctx)
		return err
	}); err != nil {
		log.Printf("automations: the installed addons could not be listed: %v", err)
		return installationOf(nil, nil)
	}
	return installationOf(found, installed)
}

// callCommand is the command of a call as it was read, or how the call ends
// without it.
func callCommand(world automationWorld, command string) (automationCommand, callEnd) {
	c, there := world.commands[command]
	service, _, _ := strings.Cut(command, " ")
	switch {
	case !there && (world.unread || world.unanswered[service]):
		return c, callUnread{service}
	case !there || c.Closed != "":
		return c, callBlocked{codeRefused}
	}
	return c, nil
}

// openedCall is a call whose command and inputs were held to the declaration,
// before anything is read for it.
type openedCall struct {
	world   automationWorld
	command automationCommand
	values  map[string]callValue
	prefix  string
	confirm declaredConfirm
}

// declaredConfirm is commands[].confirm as a call goes by it.
type declaredConfirm struct {
	Plan *declaredCall `json:"plan"`
	Stop *planStop     `json:"stop"`
	Done *planStop     `json:"done"`
	Bind *struct {
		Plan  string `json:"plan"`
		Query string `json:"query"`
	} `json:"bind"`
}

// openCall holds a call to the check and to its declaration.
func (a *API) openCall(ctx context.Context, run automationRun, command string, inputs map[string]any,
	may automationCheck) (o openedCall, end callEnd) {
	o.world = a.callWorld(ctx)
	if end := may(ctx, run, o.world, command); end != nil {
		return o, end
	}
	if o.command, end = callCommand(o.world, command); end != nil {
		return o, end
	}
	c := o.command.Command
	var code string
	if o.values, code = callValues(c, inputs); code != "" {
		return o, callRefused{Code: code}
	}
	var ok bool
	if o.prefix, ok = a.servicePrefix(o.command); !ok {
		return o, callUnread{o.command.Service}
	}
	if given(c.Confirm) && json.Unmarshal(c.Confirm, &o.confirm) != nil {
		return o, callRefused{Code: codeRefused}
	}
	// A done that can't be held to is none: the call is sent. A descriptor that
	// declares one is left out when it is read.
	if d := o.confirm.Done; d != nil && (!d.namesValues() || given(c.Wait)) {
		o.confirm.Done = nil
	}
	return o, nil
}

// planOf reads the declared plan of a call, and holds it to what goes by it.
func (a *API) planOf(ctx context.Context, run automationRun, o openedCall, may automationCheck) (json.RawMessage, callEnd) {
	answer, end := a.readPlan(ctx, run, o.world, o.command, *o.confirm.Plan, o.values, o.prefix, may)
	if end != nil {
		return nil, end
	}
	if !json.Valid(answer) {
		return nil, callNoAnswer{}
	}
	answer = bytes.TrimSpace(answer)
	return answer, o.goesBy(answer)
}

// goesBy says whether a plan gives something to go by, nil where it does.
// Without that the command ends: nothing is sent. To stop or to bind by it, it
// has to be an object.
func (o openedCall) goesBy(plan json.RawMessage) callEnd {
	if !given(plan) || (o.confirm.Stop != nil || o.confirm.Done != nil || o.confirm.Bind != nil) && plan[0] != '{' {
		return callRefused{Code: codeRefused}
	}
	return nil
}

// prepareCall makes the call of command with inputs, each value of its type: it
// holds them to the declaration, reads the plan where one is declared, and
// answers the request to send. Exactly one of the two answers is nil.
func (a *API) prepareCall(ctx context.Context, run automationRun, command string, inputs map[string]any,
	may automationCheck) (*preparedCall, callEnd) {
	o, end := a.openCall(ctx, run, command, inputs, may)
	if end != nil {
		return nil, end
	}
	var plan, shown json.RawMessage
	if o.confirm.Plan != nil {
		if plan, end = a.planOf(ctx, run, o, may); end != nil {
			return nil, end
		}
		shown = withoutSecrets(plan, o.command.Command.Auto.Secrets)
	}
	request, end := o.requestBy(run, plan)
	if end != nil {
		return nil, end
	}
	return &preparedCall{Request: request, Plan: shown}, nil
}

// planAlone reads the plan of a command for a script, without its secrets.
func (a *API) planAlone(ctx context.Context, run automationRun, command string, inputs map[string]any,
	may automationCheck) (json.RawMessage, callEnd) {
	o, end := a.openCall(ctx, run, command, inputs, may)
	if end != nil {
		return nil, end
	}
	if o.confirm.Plan == nil {
		return nil, callRefused{Code: codeNotDeclared, Said: "plan: not declared"}
	}
	plan, end := a.planOf(ctx, run, o, may)
	if end != nil {
		return nil, end
	}
	return withoutSecrets(plan, o.command.Command.Auto.Secrets), nil
}

// prepareSeen is prepareCall for a script: the call goes by the plan the script
// was given, "" for none, and no other is read. A command that declares one is
// not called without it. stale says that the script has sent a change since it
// was given that plan.
func (a *API) prepareSeen(ctx context.Context, run automationRun, command string, inputs map[string]any, seen string,
	stale bool, may automationCheck) (*preparedCall, callEnd) {
	o, end := a.openCall(ctx, run, command, inputs, may)
	if end != nil {
		return nil, end
	}
	var plan json.RawMessage
	if o.confirm.Plan != nil {
		if seen == "" {
			return nil, callRefused{Code: codeRefused, Said: "plan: not asked"}
		}
		plan = json.RawMessage(seen)
		if end := o.goesBy(plan); end != nil {
			return nil, end
		}
		// It has no secrets any more: what would stop by one can't be known.
		if s := o.confirm.Stop; s != nil && underSecret(s.Path, o.command.Command.Auto.Secrets) {
			return nil, callRefused{Code: codeRefused, Said: "plan: secret"}
		}
		if d := o.confirm.Done; d != nil && underSecret(d.Path, o.command.Command.Auto.Secrets) {
			return nil, callRefused{Code: codeRefused, Said: "plan: secret"}
		}
		// Nothing is sent on the say of a plan from before the script's own
		// change: what it would end is a call without its plan.
		if stale && (o.stops(plan) || o.saysDone(plan)) {
			return nil, callRefused{Code: codeRefused, Said: "plan: not asked"}
		}
	}
	request, end := o.requestBy(run, plan)
	if end != nil {
		return nil, end
	}
	return &preparedCall{Request: request}, nil
}

// stops says that the call is refused by what plan says (confirm.stop).
func (o openedCall) stops(plan json.RawMessage) bool {
	return o.confirm.Stop != nil && o.confirm.Stop.holds(plan, o.values)
}

// saysDone says that plan says there is nothing to do (confirm.done).
func (o openedCall) saysDone(plan json.RawMessage) bool {
	d := o.confirm.Done
	return d != nil && atPath(plan, d.Path) != nil && d.holds(plan, o.values)
}

// requestBy is the request of a call that goes by plan, nil without one.
func (o openedCall) requestBy(run automationRun, answer json.RawMessage) (callRequest, callEnd) {
	c, confirm := o.command, o.confirm
	var plan any
	if answer != nil {
		plan = answer
	} else if confirm.Stop != nil || confirm.Done != nil || confirm.Bind != nil {
		return callRequest{}, callRefused{Code: codeRefused}
	}
	if o.stops(answer) {
		return callRequest{}, callRefused{Code: codeRefused}
	}
	if o.saysDone(answer) {
		request := callRequest{Service: c.Service, Command: c.Name, Done: true}
		if !reads(c.Command.Method, c.Command.Body) {
			request.Key = run.key()
		}
		return request, nil
	}
	own := declaredRequest{method: c.Command.Method, path: c.Command.Path, body: c.Command.Body}
	if confirm.Bind != nil {
		bound, ok := boundValue(atPath(plan, confirm.Bind.Plan))
		if !ok {
			return callRequest{}, callRefused{Code: codeValueMissing}
		}
		own.bind, own.bound = confirm.Bind.Query, bound
	}
	built, code := buildRequest(c.Command, own, o.values, plan)
	if code != "" {
		return callRequest{}, callRefused{Code: code}
	}
	request, err := c.request(o.prefix, built)
	if err != nil {
		return callRequest{}, callRefused{Code: codeRefused}
	}
	if !reads(c.Command.Method, c.Command.Body) {
		request.Key = run.key()
	}
	secrets := c.Command.Auto.Secrets
	form := answerOf(c.Command.Body, secrets)
	request.GraphQL, request.Result = form.graphQL, form.result
	if len(secrets) > 0 {
		request.Secrets = secrets
	}
	return request, nil
}

// request is the call as it is sent: the service's own place before the
// command's path, and how long it may take.
func (c automationCommand) request(prefix string, built builtRequest) (callRequest, error) {
	u, err := url.Parse(prefix + built.path)
	if err == nil {
		err = targetPath(u.EscapedPath())
	}
	if err != nil || u.Host != "" || u.Scheme != "" {
		return callRequest{}, errors.New("the call's path is none of the service's")
	}
	return callRequest{Service: c.Service, Command: c.Name, Method: built.method, Target: u.RequestURI(),
		Body: string(built.body), Timeout: int(callTimeout(c.Command.Timeout) / time.Second)}, nil
}

// The most a command's timeout may say, and what a command without one has.
const (
	defaultCallTimeout = time.Minute
	mostCallTimeout    = 10 * time.Minute
)

// callTimeout is how long one call of a command may take: its timeout, a
// number of seconds or a duration, as zae reads it.
func callTimeout(declared json.RawMessage) time.Duration {
	var (
		d       time.Duration
		seconds float64
		text    string
	)
	switch {
	case !given(declared):
	case json.Unmarshal(declared, &seconds) == nil:
		d = time.Duration(min(seconds, mostCallTimeout.Seconds()) * float64(time.Second))
	case json.Unmarshal(declared, &text) == nil:
		d, _ = time.ParseDuration(text)
	}
	switch {
	case d < time.Second:
		return defaultCallTimeout
	case d > mostCallTimeout:
		return mostCallTimeout
	}
	return d
}

// readPlan reads a command's plan with the call's values, those of its page
// left out, with a pass of its own.
func (a *API) readPlan(ctx context.Context, run automationRun, world automationWorld, c automationCommand,
	plan declaredCall, values map[string]callValue, prefix string, may automationCheck) (json.RawMessage, callEnd) {
	page := commandPageOf(c.Command)
	var paged struct{ Size, Offset, Cursor string }
	if given(c.Command.Page) {
		_ = json.Unmarshal(c.Command.Page, &paged)
	}
	with := map[string]callValue{}
	for name, value := range values {
		if name != page.Size && name != paged.Offset && name != paged.Cursor {
			with[name] = value
		}
	}
	read := declaredRequest{method: "GET", path: plan.Path}
	if given(plan.Body) {
		read.method, read.body = "POST", plan.Body
		if read.path == "" {
			read.path = c.Command.Path
		}
	}
	built, code := buildRequest(c.Command, read, with, nil)
	if code != "" {
		return nil, callRefused{Code: code}
	}
	request, err := c.request(prefix, built)
	if err != nil {
		return nil, callRefused{Code: codeRefused}
	}
	// The plan's answer is read as its own declaration says; its secrets are
	// the command's, taken out after what goes by it was read.
	shape := answerOf(read.body, nil)
	shape.secretive, shape.ofPlan = len(c.Command.Auto.Secrets) > 0, true
	switch end := a.signAndSend(ctx, run, world, c, request, shape, may).(type) {
	case callAnswered:
		if end.TooLarge {
			return nil, callRefused{Code: "answer-too-large"}
		}
		return end.Answer, nil
	default:
		return nil, end
	}
}

// sendCall sends a prepared request, with a pass signed for it now, and reads
// the answer as the request was written. The same request with the same key may
// be sent again, by any portal-api of the installation, and with run.Again for a
// later run.
func (a *API) sendCall(ctx context.Context, request callRequest, run automationRun, may automationCheck) callEnd {
	world := a.callWorld(ctx)
	if end := may(ctx, run, world, request.Command); end != nil {
		return end
	}
	c, end := callCommand(world, request.Command)
	if end != nil {
		return end
	}
	changes := !reads(c.Command.Method, c.Command.Body)
	if run.Test {
		changes = false // no key goes out, and what is sent is judged by itself
	}
	if request.Service != c.Service || changes && request.Key != run.key() {
		return callNotMade{fmt.Errorf("the request is not one of %s of %s", request.Command, run.key())}
	}
	if request.Done {
		// As a service's answer without a body: a script is given that too.
		return callAnswered{Answer: json.RawMessage("null")}
	}
	end = a.signAndSend(ctx, run, world, c, request, request.form(), may)
	if answered, ok := end.(callAnswered); ok && !answered.TooLarge {
		answered.Page = pagedOf(c.Command, answered.Answer)
		return answered
	}
	return end
}

// callHTTP sends the calls of automations, each on a connection of its own: on
// one that was used before, Go sends a request with a key a second time by
// itself where the connection closes without an answer.
var callHTTP = &http.Client{Transport: unkept(addonHTTP.Transport), CheckRedirect: addonHTTP.CheckRedirect}

// unkept is t, or Go's own, with no connection kept for a next request.
func unkept(t http.RoundTripper) http.RoundTripper {
	if t == nil {
		t = http.DefaultTransport
	}
	own := t.(*http.Transport).Clone()
	own.DisableKeepAlives = true
	return own
}

// automationIssuer is the iss of an automation's pass: the platform's public
// address followed by /api/portal, as in the addons' pass. A call no request
// asks for has no origin to take in its place.
func (a *API) automationIssuer() (string, error) {
	if u, ok := a.publicAddress(); ok {
		return u.Scheme + "://" + u.Host + "/api/portal", nil
	}
	if strings.TrimSpace(a.cfg.PublicURL) != "" {
		return "", errNoIssuer
	}
	return "/api/portal", nil
}

// signAndSend asks the check, signs a pass for exactly this request, and sends
// it.
func (a *API) signAndSend(ctx context.Context, run automationRun, world automationWorld, c automationCommand,
	request callRequest, shape answerForm, may automationCheck) callEnd {
	// The one place a pass is signed: whatever asked for this, a test sends
	// nothing that is no read as it stands here.
	if run.Test && !request.readsOnly() {
		return callUnasked{}
	}
	origin, ok := a.serviceOrigin(c)
	if !ok {
		return callUnread{c.Service}
	}
	timeout := time.Duration(request.Timeout) * time.Second
	if timeout <= 0 || timeout > mostCallTimeout {
		timeout = defaultCallTimeout
	}
	// Without the time a long answer waits for its turn.
	ctx, cancel := runner.Within(ctx, timeout)
	defer cancel()
	// The address is put together from its parts, the service's scheme and
	// host and the request's path and query: a written target can name no
	// other host.
	if err := targetPath(request.Target); err != nil {
		return callNotMade{fmt.Errorf("the request of %s has no path of its service: %w", request.Command, err)}
	}
	target, err := url.ParseRequestURI(request.Target)
	if err != nil {
		return callNotMade{err}
	}
	target.Scheme, target.Host = origin.Scheme, origin.Host
	out, err := http.NewRequestWithContext(ctx, request.Method, origin.String(), strings.NewReader(request.Body))
	if err != nil {
		return callNotMade{err}
	}
	out.URL = target
	iss, err := a.automationIssuer()
	if err != nil {
		return callNotMade{err}
	}
	if a.pass == nil {
		return callNotMade{pass.ErrNoKey}
	}
	// Right before the pass is signed.
	if end := may(ctx, run, world, request.Command); end != nil {
		return end
	}
	token, err := a.pass.SignAutomation(pass.AutomationClaims{
		Iss: iss, Aud: c.Service, Sub: run.Automation, Run: run.Run, Step: run.Step, Call: run.Call,
		Command: request.Command, Again: run.Again, Test: run.Test,
		Request: pass.RequestHash(out.Method, out.URL.RequestURI(), []byte(request.Body)),
	})
	if err != nil {
		return callNotMade{err}
	}
	out.Header.Set("Authorization", "Bearer "+token)
	out.Header.Set("Accept", "application/json")
	if request.Body != "" {
		out.Header.Set("Content-Type", "application/json")
	}
	if request.Key != "" && !run.Test {
		out.Header.Set("Idempotency-Key", request.Key)
	}
	if c.Service == portalServiceName && !c.Addon {
		return a.callSelf(out, shape)
	}
	resp, err := callHTTP.Do(out)
	if err != nil {
		return callNoAnswer{}
	}
	defer resp.Body.Close()
	body, err := readAnswer(ctx, resp.Body, resp.ContentLength)
	if err != nil {
		return callNoAnswer{}
	}
	return shape.end(resp.StatusCode, body)
}

// readAnswer reads an answer of the size it is said to have, -1 where that isn't
// known, to one byte past mostAnswer. A long one is read in the run's turn, into
// one piece.
func readAnswer(ctx context.Context, answer io.Reader, size int64) ([]byte, error) {
	head, err := io.ReadAll(io.LimitReader(answer, runner.Long+1))
	if err != nil || len(head) <= runner.Long {
		return head, err
	}
	if err := runner.TakeTurn(ctx); err != nil {
		return nil, err
	}
	if size < 0 || size > mostAnswer {
		size = mostAnswer + 1
	}
	body := make([]byte, size)
	n := copy(body, head)
	for n < len(body) {
		more, err := answer.Read(body[n:])
		if n += more; err == io.EOF {
			break
		}
		if err != nil {
			return nil, err // cut off: not what the service said
		}
	}
	return body[:n], nil
}

// servicePrefix is what stands before a command's path at its service: the
// path of the address it is reached at, and for chino and portal-api their
// base. ok is false where the service's address is not known.
func (a *API) servicePrefix(c automationCommand) (string, bool) {
	if c.Service == portalServiceName && !c.Addon {
		return portalServiceBase, true
	}
	u, ok := a.serviceAddress(c)
	if !ok {
		return "", false
	}
	prefix := strings.TrimRight(u.EscapedPath(), "/")
	if c.Service == chinoServiceName && !c.Addon {
		prefix += chinoServiceBase
	}
	return prefix, true
}

// serviceOrigin is the scheme and the host a command's service is reached at
// inside the platform: never the app proxy. portal-api's own calls go to no
// host.
func (a *API) serviceOrigin(c automationCommand) (*url.URL, bool) {
	if c.Service == portalServiceName && !c.Addon {
		return &url.URL{Scheme: "http", Host: "portal-api"}, true
	}
	u, ok := a.serviceAddress(c)
	if !ok {
		return nil, false
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, true
}

// serviceAddress is where a service is reached inside the platform: where its
// descriptor is read.
func (a *API) serviceAddress(c automationCommand) (*url.URL, bool) {
	address := c.Address
	if !c.Addon {
		address = map[string]string{catalogServiceName: a.cfg.KatalogManagerURL, chinoServiceName: a.cfg.ChinoAPIURL}[c.Service]
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https"}, u.Scheme) {
		return nil, false
	}
	return u, true
}

// callSelf has portal-api answer its own call through its handler, with the
// pass and every check of it, without leaving the process. The route is asked
// afresh: of the caller's context it has the deadline and the end, and nothing
// else, as a router goes on from what an outer one left in it.
func (a *API) callSelf(out *http.Request, shape answerForm) callEnd {
	if a.self == nil {
		return callNotMade{errors.New("portal-api serves no route")}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer context.AfterFunc(out.Context(), cancel)()
	answer := &ownAnswer{heldAnswer: heldAnswer{header: http.Header{}}, ctx: out.Context()}
	out = out.WithContext(endsWith{ctx, out.Context()})
	out.RequestURI = out.URL.RequestURI()
	done := make(chan bool, 1)
	go func() {
		ok := false
		defer func() {
			if fault := recover(); fault != nil {
				log.Printf("automations: a call of portal-api's own stopped on a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))
			}
			done <- ok
		}()
		a.self.ServeHTTP(answer, out)
		ok = true
	}()
	select {
	case ok := <-done:
		if !ok {
			return callNoAnswer{}
		}
	case <-out.Context().Done():
		return callNoAnswer{}
	}
	return shape.end(answer.status(), answer.body.Bytes())
}

// endsWith says of's deadline, which may move while the run waits for its turn.
type endsWith struct {
	context.Context
	of context.Context
}

func (c endsWith) Deadline() (time.Time, bool) { return c.of.Deadline() }

// ownAnswer keeps what a handler writes for a run, to one byte past mostAnswer,
// and what is long of it in the run's turn.
type ownAnswer struct {
	heldAnswer
	ctx context.Context
}

func (o *ownAnswer) Write(b []byte) (int, error) {
	if o.body.Len()+len(b) > runner.Long {
		if err := runner.TakeTurn(o.ctx); err != nil {
			return 0, err
		}
	}
	if _, err := o.heldAnswer.Write(b[:min(len(b), mostAnswer+1-o.body.Len())]); err != nil {
		return 0, err
	}
	return len(b), nil
}

// heldAnswer keeps what a handler writes.
type heldAnswer struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (h *heldAnswer) Header() http.Header { return h.header }

func (h *heldAnswer) WriteHeader(code int) {
	if h.code == 0 {
		h.code = code
	}
}

func (h *heldAnswer) Write(b []byte) (int, error) {
	h.WriteHeader(http.StatusOK)
	return h.body.Write(b)
}

func (h *heldAnswer) status() int {
	if h.code == 0 {
		return http.StatusOK
	}
	return h.code
}

// mostAnswer is the most that is read of an answer.
const mostAnswer = 8 << 20

// answerForm is how a call's answer is read: a GraphQL operation's under its
// result, without its secrets.
type answerForm struct {
	graphQL bool
	result  string
	secrets []string
	// secretive: the command has secrets, so no answer of it is quoted.
	secretive bool
	// ofPlan: the answer is a plan's, where a result of null is an answer
	// that says nothing.
	ofPlan bool
}

// answerOf is the form of the answer to a call with the declared body.
func answerOf(body json.RawMessage, secrets []string) answerForm {
	out := answerForm{secrets: secrets, secretive: len(secrets) > 0}
	if operation, _ := graphQLBody(body); operation {
		out.graphQL = true
		var declared struct {
			Result string `json:"result"`
		}
		_ = json.Unmarshal(body, &declared)
		out.result = declared.Result
	}
	return out
}

// codeForm is the form of a service's code; a refusal that names none, or no
// such one, is refused.
var codeForm = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// saidCode is the code a refusal names, as a JSON answer holds one.
func saidCode(body []byte) string {
	var said struct {
		Code   any `json:"code"`
		Error  any `json:"error"`
		Errors []struct {
			Extensions struct {
				Code any `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	// A member of another type leaves the others readable, so the error is not
	// asked for: of what is no JSON nothing is read.
	_ = json.Unmarshal(body, &said)
	codes := []any{said.Code, said.Error}
	if len(said.Errors) > 0 {
		codes = append(codes, said.Errors[0].Extensions.Code)
	}
	for _, c := range codes {
		if s, ok := c.(string); ok && codeForm.MatchString(s) {
			return s
		}
	}
	return codeRefused
}

// mostSaid is how much of a refusal's sentence is kept.
const mostSaid = 4 << 10

// said is the sentence of a refusal, as the run log keeps it: the answer's
// error, or a GraphQL error's message, or else the answer itself where it is
// text. Credentials and control characters are taken out of it. Of a command
// with secrets nothing is quoted: one may stand in any form of a refusal,
// under a name that no pattern knows.
func (f answerForm) said(body []byte) string {
	if f.secretive {
		return ""
	}
	var answer struct {
		Error  any `json:"error"`
		Errors []struct {
			Message any `json:"message"`
		} `json:"errors"`
	}
	sentence := ""
	// A member of another type leaves the others readable, so the error is
	// not asked for.
	_ = json.Unmarshal(body, &answer)
	if s, ok := answer.Error.(string); ok {
		sentence = s
	}
	if sentence == "" && len(answer.Errors) > 0 {
		sentence, _ = answer.Errors[0].Message.(string)
	}
	if sentence == "" {
		// Far more than is kept, so that no credential is cut before it is
		// found.
		sentence = cutAtLetter(string(body), 16*mostSaid)
		if !utf8.ValidString(sentence) || strings.ContainsRune(sentence, 0) {
			return ""
		}
	}
	sentence = strings.Map(func(r rune) rune {
		switch {
		case !unicode.IsControl(r):
			return r
		case unicode.IsSpace(r):
			return ' '
		}
		return -1
	}, redact.Secrets(sentence))
	return strings.TrimSpace(cutAtLetter(sentence, mostSaid))
}

// cutAtLetter is s in at most n bytes, with no letter cut in two.
func cutAtLetter(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// keyRunning is what a service says while the first call with a key still
// runs.
const keyRunning = "key-running"

// dataBesideErrors says that a GraphQL answer holds errors and, under data,
// something that is not null: something was done, and nobody knows what.
func dataBesideErrors(body []byte) bool {
	var said struct {
		Data   json.RawMessage   `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(body, &said) != nil || len(said.Errors) == 0 || !given(said.Data) {
		return false
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(said.Data, &members) != nil {
		return true
	}
	for _, member := range members {
		if given(member) {
			return true
		}
	}
	return false
}

// end is how a call ended that was answered with status and body. Only what
// says that nothing was done is a refusal; an answer that can't be read as
// what the command declares is none.
func (f answerForm) end(status int, body []byte) callEnd {
	tooLarge := len(body) > mostAnswer
	switch {
	case f.graphQL && dataBesideErrors(body):
		return callNoAnswer{}
	case status >= 500:
		return callNoAnswer{}
	case status >= 400 && status != http.StatusRequestTimeout:
		code := saidCode(body)
		if code == keyRunning {
			return callNoAnswer{}
		}
		return callRefused{Code: code, Said: f.said(body)}
	case status < 200 || status >= 300:
		return callNoAnswer{}
	case tooLarge:
		return callAnswered{TooLarge: true}
	}
	if !f.graphQL {
		if status == http.StatusNoContent || len(bytes.TrimSpace(body)) == 0 {
			return callAnswered{Answer: json.RawMessage("null")}
		}
		if !json.Valid(body) {
			return callNoAnswer{}
		}
		return callAnswered{Answer: withoutSecrets(body, f.secrets)}
	}
	var said struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Extensions struct {
				Code any `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &said) != nil {
		return callNoAnswer{}
	}
	if len(said.Errors) > 0 {
		code, ok := said.Errors[0].Extensions.Code.(string)
		switch {
		case code == keyRunning:
			return callNoAnswer{}
		case !ok || !codeForm.MatchString(code):
			return callRefused{Code: codeRefused, Said: f.said(body)}
		}
		return callRefused{Code: code, Said: f.said(body)}
	}
	if said.Data == nil {
		return callNoAnswer{}
	}
	at := said.Data
	if f.result != "" {
		for _, name := range strings.Split(f.result, ".") {
			if f.ofPlan && !given(at) {
				break
			}
			var members map[string]json.RawMessage
			if json.Unmarshal(at, &members) != nil {
				return callNoAnswer{}
			}
			next, there := members[name]
			if !there {
				return callNoAnswer{}
			}
			at = next
		}
	}
	return callAnswered{Answer: withoutSecrets(at, f.secrets)}
}
