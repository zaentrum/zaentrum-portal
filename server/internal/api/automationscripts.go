package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The scripts of the automations beside their runs (section A script step): the
// code of a draft is read before it is published, and a script is tried on what
// an older run gave it. Both are done where the runs' scripts are, one at a time
// with them: portal-api itself reads no line of a code.

// scriptHost starts scripts, and reads their code (package script).
type scriptHost interface {
	runner.Scripts
	Run(ctx context.Context, job script.Job) (script.Result, error)
}

// UseScripts gives the API what runs its scripts, before it is asked anything.
// Without it none runs, and no code is read.
func (a *API) UseScripts(h scriptHost) { a.scripts = h }

// ─── reading the code of a draft ─────────────────────────────────────────────

// mostReading is how long the reading of a definition's codes is waited for: a
// script that runs has the place first. A variable, so that a test is short.
var mostReading = 10 * time.Second

// mostRead is how many codes are remembered.
const mostRead = 1000

// readCodes remembers what codes came to, by their sums: a draft is asked for
// again and again.
type readCodes struct {
	sync.Mutex
	came map[[sha256.Size]byte]script.Result
}

// codeRead is a code of a definition and what its reading came to, a Reason
// where it can't be read. unknown: it was not read, and nothing is said of it.
type codeRead struct {
	flow.Code
	came    script.Result
	unknown bool
}

// readCode reads a code, and runs nothing of it.
func (a *API) readCode(ctx context.Context, code string) (script.Result, error) {
	sum := sha256.Sum256([]byte(code))
	a.codesRead.Lock()
	r, ok := a.codesRead.came[sum]
	a.codesRead.Unlock()
	if ok {
		return r, nil
	}
	r, err := a.scripts.Run(ctx, script.Job{Code: code, Check: true})
	// Where no script runs, or a limit ended it, another try may come to
	// something else.
	if err != nil || r.Broken || r.Reason == script.OverLimit {
		return r, err
	}
	a.codesRead.Lock()
	defer a.codesRead.Unlock()
	if a.codesRead.came == nil || len(a.codesRead.came) >= mostRead {
		a.codesRead.came = map[[sha256.Size]byte]script.Result{}
	}
	a.codesRead.came[sum] = r
	return r, nil
}

// withCodes adds to the installation what the codes of a definition's scripts
// come to. It waits for the scripts' place, so no transaction is held then.
func (a *API) withCodes(ctx context.Context, w automationWorld, text string) automationWorld {
	if a.scripts == nil {
		return w
	}
	w.codes = map[string]codeRead{}
	d, lines, err := flow.Parse(text)
	if err != nil {
		return w // whoever asks says so
	}
	ctx, cancel := context.WithTimeout(ctx, mostReading)
	defer cancel()
	for _, c := range flow.Codes(d, lines, text) {
		r, err := a.readCode(ctx, c.Code)
		w.codes[c.Path] = codeRead{Code: c, came: r, unknown: err != nil || r.Broken && !r.None}
	}
	return w
}

// withCodesOf is withCodes for the version of that number, for 0 the draft. What
// can't be read here is told by whoever reads it next.
func (a *API) withCodesOf(ctx context.Context, w automationWorld, name string, number int) automationWorld {
	if a.scripts == nil {
		return w
	}
	text := ""
	_ = a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		if number > 0 {
			v, err := tx.Version(name, number)
			text = v.Code
			return err
		}
		row, err := tx.Get(name)
		if err == nil && row.Draft != nil {
			text = *row.Draft
		}
		return err
	})
	return a.withCodes(ctx, w, text)
}

// illegible are the problems of the codes that can't be read, as they stand in the
// definition now. Of one that was not read nothing is said: that is none of the
// definition's.
func (w automationWorld) illegible(d flow.Definition, lines flow.Lines) (out []flow.Found) {
	for _, c := range flow.Codes(d, nil, "") {
		r := w.codes[c.Path]
		if r.Code.Code == c.Code && r.came.Reason != "" && !r.came.Broken {
			out = append(out, r.Unread(lines, r.came.Line, r.came.Details))
		}
	}
	return out
}

// unsure says that a code of the definition was not read, though it could be:
// where no script runs on this system none is ever read.
func (w automationWorld) unsure(d flow.Definition) bool {
	return w.codes != nil && slices.ContainsFunc(flow.Codes(d, nil, ""), func(c flow.Code) bool {
		r, ok := w.codes[c.Path]
		return !ok || r.unknown || r.Code.Code != c.Code
	})
}

// ─── trying a script ─────────────────────────────────────────────────────────

// mostTrying is how long a try is waited for, its place among it. A variable, so
// that a test is short.
var mostTrying = 30 * time.Second

// tryBody names a script's step in a run: by its path, or by its id for the last
// time it began. Text is another code to try there, "" the one that ran: it may
// ask for the calls of that step in the draft, or in the run where the draft has
// no such script.
type tryBody struct {
	Run  string `json:"run"`
	Step string `json:"step"`
	Text string `json:"text"`
}

// triedView is what came of a script. Of a failure Reason is there, of an ask
// that the run has no answer to Ask, and nothing where the step has not ended.
type triedView struct {
	Answer  json.RawMessage `json:"answer,omitempty"`
	Reason  string          `json:"reason,omitempty"`
	Details string          `json:"details,omitempty"`
	Line    int             `json:"line,omitempty"`
	Ask     *script.Ask     `json:"ask,omitempty"`
	Steps   uint64          `json:"steps,omitempty"` // of the language
}

// tried is the answer to a try. Result says whether both came to the same, and is
// not there where one of them came to nothing yet.
type tried struct {
	Run    string    `json:"run"`
	Step   string    `json:"step"`
	Result string    `json:"result,omitempty"` // same or different
	Past   triedView `json:"past"`
	Now    triedView `json:"now"`
}

// tryScript starts a script once more with what it was given in a run. It calls
// nothing: what it asks for is answered as it was then, and what it did not ask
// for then ends the try.
func (a *API) tryScript(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var body tryBody
	err := automationBody(w, r, mostCodeBody, &body)
	switch {
	case err != nil:
	case body.Run == "" || body.Step == "":
		err = refusing(http.StatusBadRequest, "body")
	case strings.ContainsRune(body.Run+body.Step+body.Text, 0):
		err = refusing(http.StatusBadRequest, "nul")
	case a.scripts == nil:
		err = refusing(http.StatusServiceUnavailable, codeUnavailable)
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mostTrying)
	defer cancel()
	out, err := a.tryOf(ctx, name, body)
	if err != nil {
		if ctx.Err() != nil {
			err = refusing(http.StatusServiceUnavailable, codeUnavailable)
		}
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) tryOf(ctx context.Context, name string, body tryBody) (out tried, err error) {
	var past runner.Past
	var job script.Job
	var answer []store.ShownText
	out.Run = body.Run
	if err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		if body.Text != "" && row.Origin != "own" {
			return refusing(http.StatusConflict, "not-own")
		}
		run, err := tx.ShownRun(body.Run)
		if err != nil {
			return noRun(err)
		}
		if run.Automation != name {
			return refusing(http.StatusNotFound, "no-run")
		}
		if out.Step = body.Step; !strings.Contains(body.Step, ":") {
			if out.Step, err = tx.LastPath(run.ID, body.Step); err != nil {
				return err
			}
		}
		text, err := tx.RunFlow(run.Flow)
		if err != nil {
			return err
		}
		d, _, _ := flow.Parse(text) // nil where it can't be read any more
		var ok bool
		if job, ok = runner.NewFlow(d, nil).ScriptAt(out.Step); !ok {
			return refusing(http.StatusNotFound, "no-step")
		}
		if body.Text != "" {
			job.Code = body.Text
			// Another text is the draft's: it may ask for what the draft's step names.
			if row.Draft != nil {
				d, _, _ := flow.Parse(*row.Draft)
				if drafted, ok := runner.NewFlow(d, nil).ScriptAt(out.Step); ok {
					job.Calls = drafted.Calls
				}
			}
		}
		part, err := tx.RunStep(run.ID, out.Step)
		if err != nil {
			return err
		}
		if len(part.Entries) == 0 {
			return refusing(http.StatusNotFound, "no-step")
		}
		if past, ok, err = runner.PastOf(part.Entries); err != nil {
			return err
		} else if !ok {
			// What it was to be given was past its limit.
			return refusing(http.StatusConflict, "no-input")
		}
		if past.Answer != nil {
			answer, err = tx.RunTexts(run.ID, []int{past.Answer.Entry}, math.MaxInt32, math.MaxInt32)
		}
		return err
	}); err != nil {
		return out, err
	}
	out.Past = triedView{Reason: past.Reason, Details: past.Details, Line: past.Line}
	if past.Answer != nil {
		texts, err := wholeTexts(answer)
		if err != nil {
			return out, err
		}
		out.Past.Answer = json.RawMessage(texts[*past.Answer])
	}
	// What it is given is read once it has the place, which it waits for as a run of
	// its own.
	is, err := a.scripts.RunMade(ctx, "", func() (script.Job, error) { return a.jobAgain(ctx, body.Run, job, past) })
	if err != nil {
		return out, err
	}
	if is.Broken {
		return out, refusing(http.StatusServiceUnavailable, codeUnavailable, "details", is.Details)
	}
	out.Now = triedView{Answer: is.Answer, Reason: is.Reason, Details: is.Details, Line: is.Line, Ask: is.Ask, Steps: is.Steps}
	out.Result = resultOf(out.Past, out.Now)
	return out, nil
}

// jobAgain is the job of a try: what the step was given, and what it was answered
// for whatever it asks again.
func (a *API) jobAgain(ctx context.Context, run string, job script.Job, past runner.Past) (script.Job, error) {
	numbers := []int{past.Given.Entry}
	for _, x := range past.Asked {
		numbers = append(numbers, x.With.Entry, x.Answer.Entry)
	}
	var read []store.ShownText
	if err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) (err error) {
		read, err = tx.RunTexts(run, numbers, math.MaxInt32, math.MaxInt32)
		return err
	}); err != nil {
		return job, err
	}
	texts, err := wholeTexts(read)
	if err != nil {
		return job, err
	}
	job.Loose, job.Input = true, json.RawMessage(texts[past.Given])
	for _, x := range past.Asked {
		job.Asked = append(job.Asked, script.Asked{Ask: script.Ask{Kind: x.Kind, Command: x.Command, With: json.RawMessage(texts[x.With])},
			Answer: json.RawMessage(texts[x.Answer])})
	}
	return job, nil
}

// wholeTexts are texts of a run's log, refused where the log has cut one since.
func wholeTexts(read []store.ShownText) (map[runner.TextAt]string, error) {
	out := map[runner.TextAt]string{}
	for _, t := range read {
		if int64(len(t.Text)) < t.Size {
			return nil, refusing(http.StatusConflict, "cut")
		}
		out[runner.TextAt{Entry: t.Number, Part: t.Part}] = t.Text
	}
	return out, nil
}

// resultOf holds what came of a try to what came of the run: the line of a reason
// may be another one.
func resultOf(past, now triedView) string {
	ended := func(v triedView) bool { return v.Answer != nil || v.Reason != "" }
	if !ended(past) || !ended(now) {
		return ""
	}
	same := past.Reason == now.Reason && past.Details == now.Details && (past.Answer == nil) == (now.Answer == nil)
	if same && past.Answer != nil {
		a, errA := decodedJSON(past.Answer)
		b, errB := decodedJSON(now.Answer)
		same = errA == nil && errB == nil && reflect.DeepEqual(a, b)
	}
	if same {
		return "same"
	}
	return "different"
}
