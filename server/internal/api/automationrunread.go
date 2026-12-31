package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The runs of an automation as they are read (sections A run's page, The run log
// and The automations' interface): the list of them, one with its steps, and
// what the list of automations says of the last one and the next.
//
// person is false for an automation's pass, whose answer names no person.

const (
	// runsShown and stepsShown are how many one answer holds where none is
	// given, mostRunsShown and mostStepsShown the most it holds.
	runsShown      = 50
	mostRunsShown  = 200
	stepsShown     = 50
	mostStepsShown = 100
	// mostShown is how much of one text of a run's log is answered, in bytes.
	mostShown = 64 << 10
	// shortShown is how much of one is answered where a page has many steps,
	// in bytes as the answer writes them.
	shortShown = 2 << 10
	// mostLine is how many letters the answer of a row has as one line.
	mostLine = 120
)

// shownText is a text of a run's log as far as it is shown: Size is how many
// bytes it has, Cut says that Text is not all of it.
type shownText struct {
	Text string `json:"text"`
	Size int64  `json:"size"`
	Cut  bool   `json:"cut"`
}

type progressView struct {
	Done json.RawMessage `json:"done"`
	Of   json.RawMessage `json:"of"`
}

// runFacts is what a run's page says of it, and a row of the list.
type runFacts struct {
	ID string `json:"id"`
	// Version is not there of a test of the draft alone.
	Version   int    `json:"version,omitempty"`
	Start     string `json:"start"`
	StartKind string `json:"startKind"`
	StartedBy string `json:"startedBy,omitempty"`
	// StartedByLine is the person, else what started it.
	StartedByLine string        `json:"startedByLine"`
	Began         string        `json:"began"`
	Ended         string        `json:"ended,omitempty"`
	State         string        `json:"state"`
	Reason        string        `json:"reason,omitempty"`
	WaitsFor      string        `json:"waitsFor,omitempty"`
	Until         string        `json:"until,omitempty"`
	Progress      *progressView `json:"progress,omitempty"`
	ProgressText  string        `json:"progressText,omitempty"`
	StoppedBy     string        `json:"stoppedBy,omitempty"`
	StoppedAt     string        `json:"stoppedAt,omitempty"`
	// Fact is the fact that began it, About the title or the extra it is about.
	Fact  *runFact  `json:"fact,omitempty"`
	About *runAbout `json:"about,omitempty"`
	// Outer is the run it is inside, FailedRun the one whose failure began it,
	// where that is kept.
	Outer     *otherRun `json:"outer,omitempty"`
	FailedRun *otherRun `json:"failedRun,omitempty"`
	// AgainOf is the failed run it goes on for, by which step, and WentOn the one
	// that goes on for this, with who asked for it and when.
	AgainOf *otherRun `json:"againOf,omitempty"`
	WentOn  *otherRun `json:"wentOn,omitempty"`
}

// otherRun is a run that another names. Automation is "" of one that is gone;
// Path is the step's in it, of an outer run.
type otherRun struct {
	ID         string `json:"id"`
	Automation string `json:"automation,omitempty"`
	Path       string `json:"path,omitempty"`
	Step       string `json:"step,omitempty"`
	State      string `json:"state,omitempty"`
	By         string `json:"by,omitempty"`
	At         string `json:"at,omitempty"`
}

// innerView is a run inside a step, as it is now: State is "" of one that is
// gone. One that waits says for what.
type innerView struct {
	ID         string `json:"id"`
	Automation string `json:"automation"`
	Version    int    `json:"version"`
	State      string `json:"state,omitempty"`
	Reason     string `json:"reason,omitempty"`
	WaitsFor   string `json:"waitsFor,omitempty"`
	Until      string `json:"until,omitempty"`
}

// innerOf is the run inside a step as it is now, nil of a step that has none.
func innerOf(run *runner.InnerRun, now map[string]store.InnerNow) *innerView {
	if run == nil {
		return nil
	}
	is := now[run.Run]
	return &innerView{ID: run.Run, Automation: run.Automation, Version: run.Version, State: is.State, Reason: is.Reason,
		WaitsFor: is.WaitsFor, Until: stampOf(is.Until)}
}

// startKind is the kind of the start of that id.
func startKind(d flow.Definition, id string) string {
	list, _ := d["starts"].([]any)
	for _, x := range list {
		if start, _ := x.(flow.M); start["id"] == id {
			kind, _ := start["kind"].(string)
			return kind
		}
	}
	return ""
}

func stampOf(t *time.Time) string {
	if t == nil {
		return ""
	}
	return stamp(*t)
}

func factsOf(run store.ShownRun, d flow.Definition, person bool) runFacts {
	out := runFacts{ID: run.ID, Version: run.Version, Start: run.Start, StartKind: startKind(d, run.Start), Began: stamp(run.BeganAt),
		Ended: stampOf(run.EndedAt), State: run.State, Reason: run.Reason, WaitsFor: run.WaitsFor, Until: stampOf(run.Until),
		StoppedAt: stampOf(run.StoppedAt)}
	out.Fact, out.About = causeOf(run)
	if run.OuterRun != "" {
		out.Outer = &otherRun{ID: run.OuterRun, Automation: run.OuterAutomation, Path: run.OuterPath}
	}
	if run.FailedRun != "" {
		out.FailedRun = &otherRun{ID: run.FailedRun, Automation: run.FailedAutomation}
	}
	if run.AgainOf.Run != "" {
		out.AgainOf = &otherRun{ID: run.AgainOf.Run, Automation: run.AgainAutomation, Step: run.AgainOf.Step}
	}
	if w := run.WentOn; w.ID != "" {
		if out.WentOn = (&otherRun{ID: w.ID, Automation: run.Automation, State: w.State, At: stamp(w.At)}); person {
			out.WentOn.By = w.By
		}
	}
	out.StartedByLine = out.StartKind
	if out.StartKind == runner.ByHand {
		out.StartedByLine = "by hand"
	}
	if person {
		out.StartedBy, out.StoppedBy = run.StartedBy, run.StoppedBy
		if run.StartedBy != "" {
			out.StartedByLine = run.StartedBy
		}
	}
	// A flow may say who answered in its progress: no pass reads that one.
	var p progressView
	if run.Progress != "" && (person || !flow.SaysWho(d, heldBy(run))) && json.Unmarshal([]byte(run.Progress), &p) == nil {
		out.Progress = &p
		word := func(raw json.RawMessage) string {
			v, err := decodedJSON(raw)
			if err != nil || v == nil {
				return ""
			}
			return fmt.Sprint(v)
		}
		if done, of := word(p.Done), word(p.Of); done != "" && of != "" {
			out.ProgressText = done + " of " + of
		}
	}
	return out
}

// heldBy is what the values may hold that a run again has from the one before it.
// One that can't be read may hold who answered.
func heldBy(run store.ShownRun) flow.Kept {
	if run.Holds == "" {
		return nil
	}
	var kept flow.Kept
	if err := json.Unmarshal([]byte(run.Holds), &kept); err != nil {
		return flow.Kept{flow.KeptRun: {Person: true}}
	}
	return kept
}

// noRun answers that there is no such run.
func noRun(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return refusing(http.StatusNotFound, "no-run")
	}
	return err
}

// ─── the list ────────────────────────────────────────────────────────────────

type runList struct {
	Runs  []runFacts `json:"runs"`
	Total int        `json:"total"`
}

func (a *API) listRuns(w http.ResponseWriter, r *http.Request) {
	a.answerRuns(w, r, chi.URLParam(r, "name"), true)
}

// answerRuns answers the runs of the automation of a name, newest first: of one
// that was removed, those that are kept.
func (a *API) answerRuns(w http.ResponseWriter, r *http.Request, name string, person bool) {
	q := r.URL.Query()
	limit := pageNumber(q.Get("limit"), 1, mostRunsShown, runsShown)
	offset := pageNumber(q.Get("offset"), 0, math.MaxInt32, 0)
	out := runList{Runs: []runFacts{}}
	err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		_, err := tx.Get(name)
		standing := err == nil
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		runs, total, err := tx.ShownRuns(name, standing, limit, offset)
		if err != nil {
			return err
		}
		if !standing && total == 0 {
			return store.ErrNotFound
		}
		out.Total = total
		defs := map[string]flow.Definition{}
		for _, run := range runs {
			d, read := defs[run.Flow]
			if !read {
				code, err := tx.RunFlow(run.Flow)
				if err != nil {
					return err
				}
				d, _, _ = flow.Parse(code) // nil where it can't be read any more
				defs[run.Flow] = d
			}
			out.Runs = append(out.Runs, factsOf(run, d, person))
		}
		return nil
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ─── one run ─────────────────────────────────────────────────────────────────

type tryView struct {
	At      string `json:"at"`
	Ended   string `json:"ended,omitempty"`
	Came    string `json:"came,omitempty"`
	Code    string `json:"code,omitempty"`
	Details string `json:"details,omitempty"`
}

// itemView is one item of an each, or one branch of a parallel: the frame's id,
// which one, from 1, and how many there are. n is not there of a branch where
// the run's code can't be read any more.
type itemView struct {
	Frame string `json:"frame"`
	N     int    `json:"n,omitempty"`
	Of    int    `json:"of"`
	// Of a question alone, as the bell has no flow to say it from: the frame's
	// title, its id where it has none, and of a parallel the branch's name.
	Title  string `json:"title,omitempty"`
	Branch string `json:"branch,omitempty"`
}

type stepRow struct {
	Path  string `json:"path"`
	Step  string `json:"step"`
	Visit int    `json:"visit"`
	Kind  string `json:"kind"`
	// Items are the items and the branches it stands in, from the outside in.
	Items []itemView `json:"items,omitempty"`
	// Name is the step's title, else its command, else its id.
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Command string `json:"command,omitempty"`
	State   string `json:"state"`
	Began   string `json:"began"`
	Ended   string `json:"ended,omitempty"`
	Until   string `json:"until,omitempty"`
	Exit    string `json:"exit,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Field   string `json:"field,omitempty"`
	Code    string `json:"code,omitempty"`
	Details string `json:"details,omitempty"`
	// Line is where in the code of a script its error is. Asked says that a
	// script asked for this plan or this call, whose own row stands behind it.
	Line  int  `json:"line,omitempty"`
	Asked bool `json:"asked,omitempty"`
	// Kept says that it began in the older run this one goes on for: its times and
	// its key are of there.
	Kept    bool       `json:"kept,omitempty"`
	Number  int        `json:"number,omitempty"`
	Key     string     `json:"key,omitempty"`
	Tries   []tryView  `json:"tries,omitempty"`
	Given   *shownText `json:"given,omitempty"`
	Request *shownText `json:"request,omitempty"`
	Answer  *shownText `json:"answer,omitempty"`
	// Followed is the last answer of the wait for the end of what the call
	// began.
	Followed *shownText `json:"followed,omitempty"`
	// AnswerLine is the service's sentence, else its answer, in one line.
	AnswerLine string `json:"answerLine,omitempty"`
	// Page counts the answer of a command with pages, taken as it came: a run
	// from before has none.
	Page *runner.Paged `json:"page,omitempty"`
	// Automation is the one the step runs, and Inner its run: each try has one,
	// and a row.
	Automation string     `json:"automation,omitempty"`
	Inner      *innerView `json:"inner,omitempty"`
	*ofTest
}

// ofTest is what a step of a test has beside, and its mark.
type ofTest struct {
	// AnswerFrom says that it was not called, and where its answer is from
	// instead: typed or run.
	AnswerFrom string `json:"answerFrom,omitempty"`
	// Cut: it was not called, and of the answer the run had only the beginning is
	// kept.
	Cut bool `json:"cut,omitempty"`
	// Problem is the code of why the step was not begun.
	Problem string `json:"problem,omitempty"`
}

func testedOf(r runner.Row) *ofTest {
	if out := (ofTest{AnswerFrom: r.Taken, Cut: r.Cut, Problem: r.Problem}); out != (ofTest{}) {
		return &out
	}
	return nil
}

// testFacts are what the page of a test has beside a run's.
type testFacts struct {
	Test bool `json:"test"`
	// Revision is the draft's that is tested, where no version is.
	Revision int64 `json:"revision,omitempty"`
	// FromRun is the run whose input and answers it has.
	FromRun string `json:"fromRun,omitempty"`
	// NotCalled is how often a path ended as nothing was called.
	NotCalled int `json:"notCalled"`
}

type runPage struct {
	Automation string `json:"automation"`
	Title      string `json:"title"`
	runFacts
	*testFacts
	Input *shownText `json:"input,omitempty"`
	// Steps are a page of the rows, newest first; Total is how often a step
	// began in the run, which the page's limit and offset count. Next is the
	// offset of the page after this one, where there is one.
	Steps []stepRow `json:"steps"`
	Total int       `json:"total"`
	Next  int       `json:"next,omitempty"`
	// Definition and Marks are there where the drawing is asked for: the flow
	// this run runs, nil in it where its code can't be read any more, and a
	// mark for each step of it the run came to.
	Definition *flow.Definition `json:"definition,omitempty"`
	Marks      *[]markView      `json:"marks,omitempty"`
	// Questions are the open ones of the run, the oldest first, at most
	// questionsShown, and QuestionsTotal how many there are: for an admin
	// alone, so neither is there for an automation's pass.
	Questions      []askedView `json:"questions,omitempty"`
	QuestionsTotal int         `json:"questionsTotal,omitempty"`
}

// askedView is an open question as the page of its run holds it: its text
// whole, with the values.
type askedView struct {
	// Path is what an answer names as its step, Step the step's title.
	Path  string          `json:"path"`
	Step  string          `json:"step"`
	Items []itemView      `json:"items,omitempty"`
	Shows json.RawMessage `json:"shows"`
	Since time.Time       `json:"since"`
	Until time.Time       `json:"until"`
}

func itemViews(in []runner.InItem) (out []itemView) {
	for _, i := range in {
		out = append(out, itemView{Frame: i.Frame, N: i.N, Of: i.Of})
	}
	return out
}

// askedIn are the items and branches a question is asked in, each with what
// names it.
func askedIn(f *runner.Flow, in []runner.InItem) []itemView {
	out := itemViews(in)
	for i := range out {
		out[i].Title, out[i].Branch = f.Named(in[i])
	}
	return out
}

// getRun answers a run's page, and with drawing what its drawing is made from.
// An automation's pass is not taken with it.
func (a *API) getRun(w http.ResponseWriter, r *http.Request) {
	q, drawing := r.URL.Query(), ""
	if q.Has("drawing") {
		drawing = q.Get("drawing")
		// One step alone has no drawing beside it.
		if (drawing != drawingWhole && drawing != drawingMarks) || q.Get("step") != "" {
			automationFailed(w, refusing(http.StatusBadRequest, "body"))
			return
		}
	}
	if _, ok := itemsAsked(q["item"]); !ok || q.Has("item") && drawing == "" {
		automationFailed(w, refusing(http.StatusBadRequest, "body"))
		return
	}
	out, err := a.runOf(r, chi.URLParam(r, "id"), drawing, true)
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// cutText is a text as it is answered: no more than mostShown bytes, and whole
// letters.
func cutText(t store.ShownText) *shownText {
	text := t.Text
	if len(text) > mostShown {
		n := mostShown
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n]
	}
	return &shownText{Text: text, Size: t.Size, Cut: int64(len(text)) < t.Size}
}

// shortText is a text as a page of many steps answers it: whole letters, no
// more than shortShown bytes as they are written there, where a quote takes two
// and "<" six. So a page stays under its size whatever its texts hold.
func shortText(t store.ShownText) *shownText {
	n, written := 0, 0
	for i, r := range t.Text {
		size := utf8.RuneLen(r)
		if written += writtenSize(r); written > shortShown {
			break
		}
		n = i + size
	}
	return &shownText{Text: t.Text[:n], Size: t.Size, Cut: int64(n) < t.Size}
}

// writtenSize is how many bytes a letter takes in a JSON string as
// encoding/json writes it.
func writtenSize(r rune) int {
	switch r {
	case '"', '\\', '\n', '\r', '\t', '\b', '\f':
		return 2
	case '<', '>', '&', '\u2028', '\u2029':
		return 6
	}
	if r < 0x20 {
		return 6
	}
	return utf8.RuneLen(r)
}

// oneLineOf is a text as one line of mostLine letters, "…" where there was more:
// fewer letters where they would take more than three bytes each as the answer
// writes them.
func oneLineOf(s string) string {
	read := s[:min(len(s), 4*mostLine)]
	line := strings.Join(strings.Fields(strings.ToValidUTF8(read, "")), " ")
	n, written := 0, 0
	for i, r := range line {
		if written += writtenSize(r); n == mostLine || written > 3*mostLine {
			return line[:i] + "…"
		}
		n++
	}
	if len(read) < len(s) {
		line += "…"
	}
	return line
}

// runOf reads the page of a run: its row, and the part of its log the rows of
// the page are in. With step, a row's path, the rows are those of that one time
// the step began, with their texts as far as one is shown; without it, a page of
// them, with the beginnings of their texts. drawing is "" for the page alone,
// else one of its values, and the marks are of the same moment as the rows.
func (a *API) runOf(r *http.Request, id, drawing string, person bool) (runPage, error) {
	q := r.URL.Query()
	limit := pageNumber(q.Get("limit"), 1, mostStepsShown, stepsShown)
	offset := pageNumber(q.Get("offset"), 0, math.MaxInt32, 0)
	step := q.Get("step")
	most, shown := shortShown, shortText
	if step != "" {
		most, shown = mostShown, cutText
	}
	var run store.ShownRun
	var code string
	var part store.ShownSteps
	var texts []store.ShownText
	var marks marksRead
	var changed []store.RunEntry // the exit that ended the run as its command was changed
	var d flow.Definition        // nil where it can't be read any more
	var f *runner.Flow
	var open, unwritten []store.AskedQuestion
	var openTotal int
	var around []store.RunEntry // the frames the open questions stand in
	var inner map[string]store.InnerNow
	var tested *store.ShownTest
	err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) (err error) {
		run, err = tx.ShownRun(id)
		switch {
		case err == nil:
			if code, err = tx.RunFlow(run.Flow); err != nil {
				return err
			}
		case person && errors.Is(err, store.ErrNotFound):
			// A test of a flow, which an admin reads as they read a run.
			is, err := tx.ShownTest(id)
			if err != nil {
				return noRun(err)
			}
			tested, run, code, tx = &is, is.ShownRun, is.Code, tx.OfTests()
			if is.Dead {
				return nil
			}
		default:
			return noRun(err)
		}
		d, _, _ = flow.Parse(code)
		f = runner.NewFlow(d, nil)
		if step != "" {
			part, err = tx.RunStep(id, step)
		} else {
			part, err = tx.RunSteps(id, limit, offset)
		}
		if err != nil {
			return err
		}
		if run.Reason == "command-changed" {
			if changed, err = tx.RunChanged(id); err != nil {
				return err
			}
		}
		runs, err := runner.InnerOf(part.Entries)
		if err != nil {
			return err
		}
		if inner, err = tx.InnerNow(runs); err != nil {
			return err
		}
		numbers := []int{1} // the start, with the input
		for _, e := range part.Entries {
			numbers = append(numbers, e.Number)
		}
		if person {
			paths, err := runner.PathsOf(part.Entries)
			if err != nil {
				return err
			}
			if open, openTotal, unwritten, err = tx.RunAsked(id, questionsShown, paths); err != nil {
				return err
			}
			asking := []string{}
			for _, q := range open {
				asking = append(asking, q.Path)
			}
			if around, err = tx.FramesAround(id, asking); err != nil {
				return err
			}
		}
		if texts, err = tx.RunTexts(id, numbers, most, mostShown); err != nil || drawing == "" {
			return err
		}
		asked, _ := itemsAsked(q["item"])
		at, err := f.ChangedAt(changed)
		if err != nil {
			return err
		}
		if marks, err = readMarks(tx, id, f, asked, at); err != nil {
			return err
		}
		// A mark says its step's inner run too: the step's row may be older
		// than those of the page.
		if runs, err = runner.InnerOf(marks.entries); err != nil {
			return err
		}
		of, err := tx.InnerNow(runs)
		maps.Copy(inner, of)
		return err
	})
	if err != nil {
		return runPage{}, err
	}
	if tested != nil && tested.Dead {
		// Nobody carries it out any more: it is ended, and read as that.
		if err := a.autos.EndDeadTests(r.Context()); err != nil {
			return runPage{}, err
		}
		return a.runOf(r, id, drawing, person)
	}
	out := runPage{Automation: run.Automation, Title: titleOf(d), runFacts: factsOf(run, d, person), Steps: []stepRow{}, Total: part.Total}
	if tested != nil {
		out.testFacts = &testFacts{Test: true, Revision: tested.Revision, FromRun: tested.FromRun, NotCalled: tested.NotCalled}
	}
	if step == "" && offset+limit < part.Total {
		out.Next = offset + limit
	}
	held := map[runner.TextAt]store.ShownText{}
	for _, t := range texts {
		held[runner.TextAt{Entry: t.Number, Part: t.Part}] = t
	}
	kept := heldBy(run)
	if t, ok := held[runner.TextAt{Entry: 1, Part: "input"}]; ok && (person || !kept[flow.KeptStart].Person) {
		out.Input = cutText(t)
	}
	rows, err := runner.Rows(part.Entries, f, run.RunRow, func(at runner.TextAt) bool { _, ok := held[at]; return ok },
		slices.Concat(part.Around, changed)...)
	if err != nil {
		return runPage{}, fmt.Errorf("run %s: %w", id, err)
	}
	text := func(at *runner.TextAt) *shownText {
		if at == nil {
			return nil
		}
		return shown(held[*at])
	}
	saysWho := !person && flow.SaysWho(d, kept)
	for _, x := range rows {
		row := stepRow{Path: x.Path, Step: x.Step, Visit: x.Visit, Kind: x.Kind, Name: x.Title, Title: x.Title, Command: x.Command,
			State: x.State, Began: stamp(x.Began), Ended: stampOf(x.Ended), Until: stampOf(x.Until), Exit: x.Exit, Reason: x.Reason,
			Field: x.Field, Code: x.Code, Details: x.Details, Line: x.Line, Asked: x.Asked, Kept: x.Kept, Number: x.Number, Key: x.Key,
			Given: text(x.Given), Request: text(x.Request), Answer: text(x.Answer), Followed: text(x.Followed), Page: x.Page}
		row.Items, row.Automation = itemViews(x.Items), x.Automation
		row.Inner, row.ofTest = innerOf(x.Inner, inner), testedOf(x)
		// What is answered and not in the log yet, as that of a paused run,
		// stands on its row as the log will say it; the row's state stays.
		if i := slices.IndexFunc(unwritten, func(q store.AskedQuestion) bool { return q.Path == x.Path }); i >= 0 && x.Kind == "ask" {
			said := runner.AnswerText(unwritten[i])
			row.Exit, row.Answer = unwritten[i].Answer, shown(store.ShownText{Text: said, Size: int64(len(said))})
		}
		if row.Name == "" {
			row.Name = x.Command
		}
		if row.Name == "" {
			row.Name = x.Automation
		}
		if row.Name == "" {
			row.Name = x.Step
		}
		for _, t := range x.Tries {
			row.Tries = append(row.Tries, tryView{At: stamp(t.At), Ended: stampOf(t.Ended), Came: t.Came, Code: t.Code, Details: t.Details})
		}
		switch {
		case row.Details != "":
			row.AnswerLine = oneLineOf(row.Details)
		case row.Answer != nil:
			row.AnswerLine = oneLineOf(row.Answer.Text)
		case row.Code != "":
			row.AnswerLine = oneLineOf(row.Code)
		}
		if !person {
			withoutWho(&row, saysWho)
			// What it was in the older run, whose flow may have had another step there.
			if x.Kept && kept[x.Step].Person {
				row.Answer, row.AnswerLine, row.Given, row.Request, row.Followed, row.Details = nil, "", nil, nil, nil, ""
			}
		}
		out.Steps = append(out.Steps, row)
	}
	out.QuestionsTotal = openTotal
	for _, q := range open {
		items, err := f.ItemsOf(q.Path, around)
		if err != nil {
			return runPage{}, fmt.Errorf("run %s: %w", id, err)
		}
		out.Questions = append(out.Questions, askedView{Path: q.Path, Step: q.Step, Items: askedIn(f, items),
			Shows: json.RawMessage(q.Shows), Since: q.Since, Until: q.Until})
	}
	if drawing != "" {
		of, err := marksOf(marks, f, run.RunRow, changed, inner)
		if err != nil {
			return runPage{}, fmt.Errorf("run %s: %w", id, err)
		}
		out.Marks = &of
	}
	if drawing == drawingWhole {
		out.Definition = &d
	}
	return out, nil
}

// withoutWho leaves of a row what an automation's pass reads, which names no
// person: an ask's answer says who gave it, and where the flow says that on
// elsewhere, the texts of every step that is no action may. No action is given
// it, as who answered goes into no service's command.
func withoutWho(row *stepRow, saysWho bool) {
	if row.Kind == "ask" || saysWho && row.Kind != "action" {
		row.Answer, row.AnswerLine = nil, ""
	}
	if saysWho && row.Kind != "action" {
		row.Given, row.Request, row.Followed = nil, nil, nil
	}
	// A script says in its error what it likes.
	if saysWho && row.Kind == "script" {
		row.Details = ""
	}
}

// answerRun answers the page of a run.
func (a *API) answerRun(w http.ResponseWriter, r *http.Request, id string, status int, person bool) {
	out, err := a.runOf(r, id, "", person)
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, status, out)
}

// ─── in the list of automations ──────────────────────────────────────────────

type lastRunView struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Began  string `json:"began"`
	Ended  string `json:"ended,omitempty"`
}

// runsOfLine says of an automation's line its last run, and when its schedules
// start it next: not at all where nothing will, as it is paused, waits for an
// approval or is removed, or the switch is off.
func (a *API) runsOfLine(line *automationRow, d flow.Definition, last map[string]store.AutomationRun) {
	if r, ok := last[line.Name]; ok {
		line.LastRun = &lastRunView{ID: r.ID, State: r.State, Reason: r.Reason, Began: stamp(r.BeganAt), Ended: stampOf(r.EndedAt)}
	}
	if !a.cfg.AutomationsEnabled || line.State != "on" {
		return
	}
	zone, _ := runner.Zone(a.cfg.TimeZone)
	now := a.clock()
	var next time.Time
	for _, start := range runner.Starts(d, runner.BySchedule) {
		cron, _ := start["cron"].(string)
		schedule, err := runner.ParseSchedule(cron)
		if err != nil {
			continue
		}
		if at, ok := schedule.Next(now, zone); ok && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	if !next.IsZero() {
		line.NextRun = stamp(next)
	}
}
