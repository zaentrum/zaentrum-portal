package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The automations' routes (section The automations' interface), for admins:
// the list, one automation, its draft and its versions. What a definition is,
// what it may do and what is wrong with it is package flow's; what is kept is
// the store's.

const (
	// automationNamed is a full name in a route, so that an address that names
	// no automation, such as a route that is not there yet, is unknown.
	automationNamed = `{name:[a-z0-9-]+\.[a-z0-9-]+}`
	// runNamed is a run's id in a route.
	runNamed = `{id:[a-z0-9-]+}`
	// What a body that carries a definition or code may be, and every other.
	mostCodeBody       = 1 << 20
	mostAutomationBody = 64 << 10
	// versionsShown is how many versions one answer holds.
	versionsShown = 50
)

func (a *API) automationRoutes(r chi.Router) {
	r.Get("/automations", a.listAutomations)
	r.Post("/automations", a.createAutomation)
	r.Patch("/automations/settings", a.setAutomationSettings)
	r.Post("/automations/resume-restored", a.resumeRestored)
	const one = "/automations/" + automationNamed
	r.Get(one, a.getAutomation)
	r.Delete(one, a.removeAutomation)
	r.Get(one+"/draft", a.getDraft)
	r.Put(one+"/draft", a.putDraft)
	r.Delete(one+"/draft", a.dropDraft)
	r.Get(one+"/versions", a.listVersions)
	r.Get(one+"/versions/{number:[0-9]+}", a.getVersion)
	r.Get(one+"/changes", a.getChanges)
	r.Post(one+"/publish", a.publishAutomation)
	r.Post(one+"/approve", a.approveAutomation)
	r.Post(one+"/withdraw", a.withdrawAutomation)
	r.Post(one+"/pause", a.keyed("portal automations pause", a.pauseAutomation))
	r.Post(one+"/resume", a.keyed("portal automations resume", a.resumeAutomation))
	r.Patch(one+"/settings", a.setParameters)
	r.Post(one+"/copy", a.copyAutomation)
	r.Get("/automation-steps", a.automationSteps)
	// The runs (automationstart.go, automationrunread.go), and a script of one
	// once more (automationscripts.go).
	r.Post(one+"/start", a.keyed("portal automations start", a.startAutomation))
	r.Get(one+"/runs", a.listRuns)
	r.Post(one+"/try", a.tryScript)
	// A test of the flow (automationtest.go): its page is a run's.
	r.Post(one+"/test", a.testAutomation)
	const run = "/automation-runs/" + runNamed
	r.Get(run, a.getRun)
	r.Post(run+"/stop", a.keyed("portal automations stop", a.stopRun))
	r.Post(run+"/answer", a.answerQuestion)
	r.Get(run+"/again", a.lookAgain)
	r.Post(run+"/again", a.runAgain)
	r.Get("/automation-notices", a.listToldNotices)
	r.Post("/automation-notices/read-all", a.readAllToldNotices)
	r.Post("/automation-notices/{id}/read", a.readToldNotice)
}

// faultOf is the fault a reading of code came to, where it came to one.
func faultOf(err error) (fault flow.Fault, ok bool) {
	ok = errors.As(err, &fault)
	return fault, ok
}

// ─── refusals ────────────────────────────────────────────────────────────────

// automationRefusal is a refusal of an automations route: a code with its
// values, and the page writes the sentence.
type automationRefusal struct {
	status int
	Code   string         `json:"error"`
	Values map[string]any `json:"values,omitempty"`
	// word: the words where this route's page says another than the code's
	// (automationmessages.go).
	word string
}

func (r *automationRefusal) Error() string { return r.Code }

// saying is the refusal with the words its route's page says.
func (r *automationRefusal) saying(word string) *automationRefusal {
	r.word = word
	return r
}

// refusing is a refusal; pairs are its values, a name and a value each.
func refusing(status int, code string, pairs ...any) *automationRefusal {
	r := &automationRefusal{status: status, Code: code}
	for i := 0; i+1 < len(pairs); i += 2 {
		if r.Values == nil {
			r.Values = map[string]any{}
		}
		r.Values[pairs[i].(string)] = pairs[i+1]
	}
	return r
}

// automationFailed answers what a route came to where it did not succeed.
func automationFailed(w http.ResponseWriter, err error) {
	var r *automationRefusal
	switch {
	case errors.As(err, &r):
		writeJSON(w, r.status, r)
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, refusing(http.StatusNotFound, "no-automation"))
	case errors.Is(err, store.ErrNameTaken):
		writeJSON(w, http.StatusConflict, refusing(http.StatusConflict, "name-taken"))
	case errors.Is(err, store.ErrRestored):
		writeJSON(w, http.StatusConflict, refusing(http.StatusConflict, "restored"))
	default:
		serverError(w, err)
	}
}

// automationBody reads a request's body of at most limit bytes into v: a field
// v does not have, a second value and a text that is no UTF-8 are refused.
func automationBody(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return refusing(http.StatusRequestEntityTooLarge, "too-large", "limit", limit)
	case err != nil || !utf8.Valid(raw):
		return refusing(http.StatusBadRequest, "body")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(&struct{}{}) != io.EOF {
		return refusing(http.StatusBadRequest, "body")
	}
	return nil
}

// newAutomation holds a title and a key an admin typed for a new one, and
// answers its full name.
func newAutomation(title, key string) (name string, err error) {
	if !oneLine(title, 40) || strings.TrimSpace(title) == "" {
		return "", refusing(http.StatusBadRequest, "title", "most", 40)
	}
	if !keyRule.MatchString(key) {
		return "", refusing(http.StatusBadRequest, "name", "most", 32)
	}
	return ownOwner + "." + key, nil
}

// oneLine says that s is one line of at most n characters that can be kept.
func oneLine(s string, n int) bool { return flow.OneLine(s, n) }

// ─── what an automation shows ────────────────────────────────────────────────

// automationView is one automation as its pages show it.
type automationView struct {
	row      store.Automation
	approval *store.AutomationApproval
	pauses   []store.AutomationPause
	// version is the one that runs, else the newest; nil for one that was
	// never published.
	version *store.AutomationVersion
	// def is that version's definition, else the draft's where it can be read.
	def     flow.Definition
	changed []commandChange
	// fault: that version's code can't be read, and it is not run.
	fault *flow.Fault
}

func automationViewOf(tx *store.AutomationTx, row store.Automation, pauses []store.AutomationPause, w automationWorld) (automationView, error) {
	v := automationView{row: row, pauses: pauses, changed: []commandChange{}}
	var err error
	if v.approval, err = tx.Approval(row.Name); err != nil {
		return v, err
	}
	number := row.LastNumber
	if v.approval != nil {
		number = v.approval.Number
	}
	if number > 0 {
		version, err := tx.Version(row.Name, number)
		if err != nil {
			return v, err
		}
		v.version = &version
		// One that can't be read says so in its own row; the others are shown.
		if v.def, _, err = flow.Parse(version.Code); err != nil {
			fault, ok := faultOf(err)
			if !ok {
				return v, err
			}
			v.def, v.fault = nil, &fault
		}
	} else if row.Draft != nil {
		v.def, _, _ = flow.Parse(*row.Draft) // nil where it has a fault
	}
	if v.approval != nil {
		v.changed = w.changedCommands(v.approval.Declared, v.def)
	}
	return v, nil
}

// state is draft, on, paused, waiting or removed.
func (v automationView) state() string {
	switch {
	case v.row.RemovedAt != nil:
		return "removed"
	case v.row.LastNumber == 0:
		return "draft"
	case v.approval == nil || len(v.changed) > 0 || v.fault != nil:
		return "waiting"
	case len(v.pauses) > 0:
		return "paused"
	}
	return "on"
}

// drafted says that there is a draft that differs from the version shown.
func (v automationView) drafted() bool {
	if v.row.Draft == nil {
		return false
	}
	if v.version == nil {
		return true
	}
	d, _, err := flow.Parse(*v.row.Draft)
	return err != nil || flow.Write(d) != v.version.Code
}

type pauseView struct {
	By   string `json:"by"`   // admin, automation or restore
	Name string `json:"name"` // the admin, or the automation
	At   string `json:"at"`
}

type automationRow struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Titles any    `json:"titles,omitempty"`
	// From is platform, own or an addon's key, FromTitle that addon's title.
	From      string `json:"from"`
	FromTitle string `json:"fromTitle,omitempty"`
	// Version is the one that runs, else the newest; Newer a newer one that
	// waits.
	Version    *int        `json:"version"`
	Newer      *int        `json:"newer"`
	Draft      bool        `json:"draft"`
	State      string      `json:"state"`
	Fills      bool        `json:"fills"`
	PausedBy   []pauseView `json:"pausedBy"`
	ApprovedBy *string     `json:"approvedBy"`
	ApprovedOn *string     `json:"approvedOn"`
	// LastRun is null where none ran; NextRun is the next time its schedules
	// start it, null where nothing will.
	LastRun *lastRunView `json:"lastRun"`
	NextRun any          `json:"nextRun"`
	// Fault is there where the version's code can't be read.
	Fault *flow.Fault `json:"fault,omitempty"`
	// Text is what the page composes of these, for a terminal
	// (automationtext.go).
	Text *pageText `json:"text,omitempty"`
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// line is the automation as the list shows it; apps are the registry's apps by
// their keys.
func (v automationView) line(apps map[string]string) automationRow {
	owner, _, _ := strings.Cut(v.row.Name, ".")
	out := automationRow{Name: v.row.Name, Title: v.row.Title, From: v.row.Origin, Draft: v.drafted(), State: v.state(),
		PausedBy: []pauseView{}, Fault: v.fault}
	if v.row.Origin == "addon" {
		out.From, out.FromTitle = owner, apps[owner]
	}
	if title := titleOf(v.def); title != "" {
		out.Title = title
	}
	if v.def != nil {
		out.Titles, out.Fills = v.def["titles"], v.def["fills"] == true
	}
	if v.version != nil {
		out.Version = &v.version.Number
	}
	if v.approval != nil {
		out.ApprovedBy, out.ApprovedOn = &v.approval.By, ptr(stamp(v.approval.At))
		if v.row.LastNumber > v.approval.Number {
			out.Newer = &v.row.LastNumber
		}
	}
	for _, p := range v.pauses {
		who := p.Who
		if p.Kind == "automation" {
			who = p.ByName
		}
		out.PausedBy = append(out.PausedBy, pauseView{By: p.Kind, Name: who, At: stamp(p.At)})
	}
	return out
}

// rank orders the rows: what waits for an admin first, then paused, on, drafts
// and the removed.
func (r automationRow) rank() int {
	if r.Newer != nil || r.State == "waiting" {
		return 0
	}
	return map[string]int{"paused": 1, "on": 2, "draft": 3, "removed": 4}[r.State]
}

// appTitles are the registry's apps' titles by their keys.
func (a *API) appTitles(r *http.Request) map[string]string {
	out := map[string]string{}
	if apps, err := a.addons.ListApps(r.Context()); err == nil {
		for _, app := range apps {
			out[app.Key] = app.Title
		}
	}
	return out
}

type leftOutRow struct {
	Name    string          `json:"name"`
	From    string          `json:"from"`
	Release string          `json:"release"`
	Why     json.RawMessage `json:"why"`
	Text    *pageText       `json:"text,omitempty"`
}

type automationList struct {
	Enabled         bool            `json:"enabled"`
	Automations     []automationRow `json:"automations"`
	PausedByRestore int             `json:"pausedByRestore"`
	LeftOut         []leftOutRow    `json:"leftOut"`
	// TimeZone is the zone the schedules are read in; TimeZoneRefused the
	// name that was set and is no zone, so that UTC is used.
	TimeZone        string `json:"timeZone"`
	TimeZoneRefused string `json:"timeZoneRefused,omitempty"`
	// FactsAway are the facts that automations name and whose topic is not
	// there, by name.
	FactsAway []string `json:"factsAway"`
	// Restore are those a restore paused and Seen names what resume-restored
	// would lift, for the question of a terminal (automationchanging.go).
	Restore []restoredRow `json:"restore,omitempty"`
	Seen    string        `json:"seen,omitempty"`
}

func (a *API) listAutomations(w http.ResponseWriter, r *http.Request) {
	world := a.automationInstallation(r.Context())
	apps := a.appTitles(r)
	out := automationList{Enabled: a.cfg.AutomationsEnabled, Automations: []automationRow{}, LeftOut: []leftOutRow{},
		FactsAway: a.bus.Load().Away()}
	zone, known := runner.Zone(a.cfg.TimeZone)
	out.TimeZone = zone.String()
	if !known {
		out.TimeZoneRefused = a.cfg.TimeZone
	}
	err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		rows, err := tx.All()
		if err != nil {
			return err
		}
		pauses, err := tx.Pauses("")
		if err != nil {
			return err
		}
		// A restore's pause on a removed one, removed since, is left out.
		removed := map[string]bool{}
		for _, row := range rows {
			removed[row.Name] = row.RemovedAt != nil
		}
		of := map[string][]store.AutomationPause{}
		for _, p := range pauses {
			if p.Kind == "restore" {
				if removed[p.Name] {
					continue
				}
				out.PausedByRestore++
			}
			of[p.Name] = append(of[p.Name], p)
		}
		last, err := tx.LastRuns("")
		if err != nil {
			return err
		}
		for _, row := range rows {
			v, err := automationViewOf(tx, row, of[row.Name], world)
			if err != nil {
				return err
			}
			line := v.line(apps)
			a.runsOfLine(&line, v.def, last)
			out.Automations = append(out.Automations, line)
		}
		left, err := tx.LeftOut()
		if err != nil {
			return err
		}
		for _, l := range left {
			from := l.Origin
			if from == "addon" {
				from = l.Addon
			}
			why := json.RawMessage(l.Why)
			out.LeftOut = append(out.LeftOut, leftOutRow{Name: l.Name, From: from, Release: l.Release, Why: why,
				Text: &pageText{From: from, Why: leftOutText(why)}})
		}
		if r.URL.Query().Get("for") == "resume-restored" {
			out.Seen, err = seenRestored(tx)
		}
		return err
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	slices.SortStableFunc(out.Automations, func(x, y automationRow) int {
		if d := x.rank() - y.rank(); d != 0 {
			return d
		}
		if d := strings.Compare(x.Title, y.Title); d != 0 {
			return d
		}
		return strings.Compare(x.Name, y.Name)
	})
	now := a.clock()
	for i := range out.Automations {
		out.Automations[i].Text = rowText(out.Automations[i], now)
	}
	if r.URL.Query().Get("for") == "resume-restored" {
		out.Restore = restoredRows(out.Automations)
	}
	writeJSON(w, http.StatusOK, out)
}

// ─── one automation ──────────────────────────────────────────────────────────

type versionRow struct {
	Number  int    `json:"number"`
	By      string `json:"by"` // "" for a loaded one
	At      string `json:"at"`
	Note    string `json:"note"`
	Release string `json:"release"`
	Hash    string `json:"hash"`
	// Text says of the list of versions which one runs.
	Text *pageText `json:"text,omitempty"`
}

func versionOf(v store.AutomationVersion) versionRow {
	return versionRow{Number: v.Number, By: v.CreatedBy, At: stamp(v.CreatedAt), Note: v.Note, Release: v.Release, Hash: v.Hash}
}

type copiedView struct {
	Name    string `json:"name"`
	Title   string `json:"title"` // "" where the original is gone
	Version int    `json:"version"`
	// OriginalNow is the original's version where it is newer than the one
	// copied.
	OriginalNow *int `json:"originalNow"`
}

type automationDoc struct {
	automationRow
	Release    string          `json:"release"`
	Definition flow.Definition `json:"definition"`
	Hash       string          `json:"hash"`
	MayDo      *flow.May       `json:"mayDo"`
	// Parameters are the definition's, each with its value.
	Parameters    []flow.M     `json:"parameters"`
	BackToDefault []string     `json:"backToDefault"`
	Versions      []versionRow `json:"versions"`
	VersionsTotal int          `json:"versionsTotal"`
	// Revision is what a save of the draft names; the draft's saving.
	Revision        int64           `json:"revision"`
	SavedBy         string          `json:"savedBy,omitempty"`
	SavedAt         string          `json:"savedAt,omitempty"`
	CommandsChanged []commandChange `json:"commandsChanged"`
	CopiedFrom      *copiedView     `json:"copiedFrom"`
	// PausedByOriginal answers a copy's first resume: what stays paused by its
	// original, which is off and which the copy can't lift.
	PausedByOriginal []namedOne `json:"pausedByOriginal,omitempty"`
	// What the question of a terminal's command shows beside these, and what its
	// call is held to (questionOf).
	Seen       string          `json:"seen,omitempty"`
	Copying    string          `json:"copying,omitempty"`
	ResumeAsks *resumeQuestion `json:"resumeAsks,omitempty"`
	Changes    []changedValue  `json:"changes,omitempty"`
}

// docOf is one automation's page.
func docOf(tx *store.AutomationTx, name string, world automationWorld, apps map[string]string) (automationDoc, error) {
	var out automationDoc
	row, err := tx.Get(name)
	if err != nil {
		return out, err
	}
	pauses, err := tx.Pauses(name)
	if err != nil {
		return out, err
	}
	v, err := automationViewOf(tx, row, pauses, world)
	if err != nil {
		return out, err
	}
	out = automationDoc{automationRow: v.line(apps), Definition: v.def, Revision: row.Revision, CommandsChanged: v.changed,
		Parameters: parametersOf(v.def, row.Parameters), BackToDefault: row.BackToDefault, Versions: []versionRow{}}
	if v.version != nil {
		out.Release, out.Hash = v.version.Release, v.version.Hash
	}
	if v.def != nil {
		may := flow.MayDo(v.def, world.inst)
		out.MayDo = &may
	}
	if row.Draft != nil && row.DraftAt != nil {
		out.SavedBy, out.SavedAt = row.DraftBy, stamp(*row.DraftAt)
	}
	versions, total, err := tx.Versions(name, versionsShown, 0)
	if err != nil {
		return out, err
	}
	for _, x := range versions {
		out.Versions = append(out.Versions, versionOf(x))
	}
	out.VersionsTotal = total
	if row.CopiedFrom != "" {
		out.CopiedFrom, err = copiedOf(tx, row, world)
	}
	return out, err
}

func copiedOf(tx *store.AutomationTx, row store.Automation, world automationWorld) (*copiedView, error) {
	out := &copiedView{Name: row.CopiedFrom, Version: row.CopiedVersion}
	original, err := tx.Get(row.CopiedFrom)
	if errors.Is(err, store.ErrNotFound) || err == nil && !isOriginalOf(original, row) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := automationViewOf(tx, original, nil, world)
	if err != nil {
		return nil, err
	}
	out.Title = v.line(nil).Title
	if original.LastNumber > row.CopiedVersion {
		out.OriginalNow = &original.LastNumber
	}
	return out, nil
}

// parameterShape is what a value was set for: a new version keeps it where its
// parameter has the same type and range.
func parameterShape(p flow.M) string {
	b, _ := json.Marshal([]any{p["type"], p["least"], p["most"], p["values"]})
	return string(b)
}

// keptValue is one parameter's value as it is kept.
type keptValue struct {
	Value any    `json:"value"`
	Shape string `json:"shape"`
}

func keptValues(kept string) map[string]keptValue {
	out := map[string]keptValue{}
	_ = json.Unmarshal([]byte(kept), &out) // a text portal-api wrote
	return out
}

// stillSet says that a kept value is still its parameter's: the parameter of
// that name is there with the type and the range the value was set for.
func stillSet(p flow.M, kept keptValue) bool { return p != nil && parameterShape(p) == kept.Shape }

// parametersOf are the definition's parameters, each with its value: the one
// kept where the parameter keeps it, else its default.
func parametersOf(d flow.Definition, kept string) []flow.M {
	out, values := []flow.M{}, keptValues(kept)
	list, _ := d["parameters"].([]any)
	for _, x := range list {
		p, _ := x.(flow.M)
		q := flow.M{}
		for k, v := range p {
			q[k] = v
		}
		name, _ := p["name"].(string)
		q["value"] = p["default"]
		if v, ok := values[name]; ok && stillSet(p, v) {
			q["value"] = v.Value
		}
		out = append(out, q)
	}
	return out
}

func (a *API) getAutomation(w http.ResponseWriter, r *http.Request) {
	a.answerAutomation(w, r, chi.URLParam(r, "name"), http.StatusOK)
}

// answerAutomation answers the automation's page.
func (a *API) answerAutomation(w http.ResponseWriter, r *http.Request, name string, status int, more ...func(*automationDoc)) {
	world := a.automationInstallation(r.Context())
	apps := a.appTitles(r)
	var out automationDoc
	if err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) (err error) {
		if out, err = docOf(tx, name, world, apps); err != nil {
			return err
		}
		last, err := tx.LastRuns(name)
		a.runsOfLine(&out.automationRow, out.Definition, last)
		if command := r.URL.Query().Get("for"); err == nil && r.Method == http.MethodGet && command != "" {
			err = questionOf(tx, command, r.URL.Query(), world, &out)
		}
		return err
	}); err != nil {
		automationFailed(w, err)
		return
	}
	for _, add := range more {
		add(&out)
	}
	out.Text = docText(out, a.clock())
	writeJSON(w, status, out)
}

// ─── the draft ───────────────────────────────────────────────────────────────

type draftDoc struct {
	Name string `json:"name"`
	// Revision is what the next save names.
	Revision int64   `json:"revision"`
	SavedBy  string  `json:"savedBy,omitempty"`
	SavedAt  string  `json:"savedAt,omitempty"`
	Code     *string `json:"code"`
	// Definition is null where there is no draft or the code has a fault.
	Definition flow.Definition `json:"definition"`
	Fault      *flow.Fault     `json:"fault"`
	Problems   []flow.Found    `json:"problems"`
	// NoAnswer are the services it calls that didn't answer.
	NoAnswer []string `json:"noAnswer"`
	// Same: nothing differs from the version that runs.
	Same bool `json:"same"`
	// Next are the next three times of each start by a schedule, by the
	// start's id; none for one with a problem, or one that never comes.
	Next map[string][]time.Time `json:"next"`
	// Text is the fault and the problems in the page's words, for an import from
	// a terminal.
	Text *draftText `json:"text,omitempty"`
}

// shownTimes is how many of a schedule's next times an editor shows.
const shownTimes = 3

// nextTimes are those of the draft's starts after now, in the platform's zone.
func (a *API) nextTimes(d draftDoc) map[string][]time.Time {
	out := map[string][]time.Time{}
	if d.Definition == nil {
		return out
	}
	zone, _ := runner.Zone(a.cfg.TimeZone)
	starts, _ := d.Definition["starts"].([]any)
	for _, x := range starts {
		start, _ := x.(flow.M)
		id, _ := start["id"].(string)
		cron, _ := start["cron"].(string)
		at := "starts/" + id
		if start["kind"] != "schedule" || slices.ContainsFunc(d.Problems, func(p flow.Found) bool {
			return p.Path == at || strings.HasPrefix(p.Path, at+"/")
		}) {
			continue
		}
		s, err := runner.ParseSchedule(cron)
		if err != nil {
			continue
		}
		t := a.clock()
		for len(out[id]) < shownTimes {
			next, ok := s.Next(t, zone)
			if !ok {
				break
			}
			// Written as the zone's clock says it: the pages show it so.
			out[id], t = append(out[id], next.In(zone)), next
		}
	}
	return out
}

// readDraft is what a draft's code comes to.
func readDraft(code string, world automationWorld) draftDoc {
	out := draftDoc{Code: &code, Problems: []flow.Found{}, NoAnswer: []string{}}
	d, lines, err := flow.Parse(code)
	var fault flow.Fault
	if errors.As(err, &fault) {
		out.Fault = &fault
		return out
	}
	out.Definition = d
	out.Problems = world.problems(d, lines)
	out.NoAnswer = world.silent(d)
	return out
}

func (a *API) answerDraft(w http.ResponseWriter, r *http.Request, name string, status int) {
	world := a.withCodesOf(r.Context(), a.automationInstallation(r.Context()), name, 0)
	var out draftDoc
	err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := ownAutomation(tx, name)
		if err != nil {
			return err
		}
		out = draftDoc{Problems: []flow.Found{}, NoAnswer: []string{}}
		if row.Draft != nil {
			if world, err = a.withFlows(tx, world, name); err != nil {
				return err
			}
			out = readDraft(*row.Draft, world)
			if row.DraftAt != nil {
				out.SavedBy, out.SavedAt = row.DraftBy, stamp(*row.DraftAt)
			}
		}
		out.Name, out.Revision = row.Name, row.Revision
		approval, err := tx.Approval(name)
		if err != nil || approval == nil || out.Definition == nil {
			return err
		}
		version, err := tx.Version(name, approval.Number)
		out.Same = err == nil && flow.Write(out.Definition) == version.Code
		return err
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	out.Next = a.nextTimes(out)
	if imports(r) {
		out.Text = textOfDraft(out)
	}
	writeJSON(w, status, out)
}

// imports says that a request is of automations import.
func imports(r *http.Request) bool { return r.URL.Query().Get("for") == "import" }

// ownAutomation is one of the installation's own: what only such a one has, a
// draft, is refused for another.
func ownAutomation(tx *store.AutomationTx, name string) (store.Automation, error) {
	row, err := tx.Get(name)
	if err == nil && row.Origin != "own" {
		err = refusing(http.StatusConflict, "not-own")
	}
	return row, err
}

func (a *API) getDraft(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	// With a title it is read of a new one, which is not there yet.
	if q := r.URL.Query(); q.Has("title") {
		a.noDraftYet(w, r, name, q.Get("title"))
		return
	}
	a.answerDraft(w, r, name, http.StatusOK)
}

// newNamed holds a new automation's title and its full name as createAutomation
// holds a title and a key.
func newNamed(name, title string) error {
	owner, key, _ := strings.Cut(name, ".")
	if owner != ownOwner {
		return refusing(http.StatusConflict, "not-own")
	}
	_, err := newAutomation(title, key)
	return err
}

// noDraftYet answers the empty draft of a new automation whose title and name
// may be used, at revision 0.
func (a *API) noDraftYet(w http.ResponseWriter, r *http.Request, name, title string) {
	err := newNamed(name, title)
	if err == nil {
		err = a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
			_, err := tx.Get(name)
			switch {
			case errors.Is(err, store.ErrNotFound):
				return nil
			case err == nil:
				return store.ErrNameTaken
			}
			return err
		})
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, draftDoc{Name: name, Problems: []flow.Found{}, NoAnswer: []string{}, Next: map[string][]time.Time{}})
}

// changedMeanwhile is the refusal of what began from a state that another
// admin's change has passed: who saved, and when.
func changedMeanwhile(by string, at *time.Time) *automationRefusal {
	when := ""
	if at != nil {
		when = stamp(*at)
	}
	return refusing(http.StatusConflict, "changed-meanwhile", "by", by, "at", when)
}

// codeOf is the code a draft is kept as: what was typed, or the writer's text
// of a definition that was drawn.
func codeOf(definition json.RawMessage, code *string) (string, error) {
	switch {
	case given(definition) == (code != nil):
		return "", refusing(http.StatusBadRequest, "body")
	case code != nil:
		if strings.ContainsRune(*code, 0) {
			return "", refusing(http.StatusBadRequest, "nul")
		}
		return *code, nil
	}
	d, err := flow.Decode(definition)
	if err != nil {
		return "", refusing(http.StatusBadRequest, "definition")
	}
	return flow.Write(d), nil
}

func (a *API) putDraft(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var body struct {
		Revision   int64           `json:"revision"`
		Definition json.RawMessage `json:"definition"`
		Code       *string         `json:"code"`
		// Title makes a new automation of the code, as an import does.
		Title *string `json:"title"`
	}
	if err := automationBody(w, r, mostCodeBody, &body); err != nil {
		automationFailed(w, err)
		return
	}
	code, err := codeOf(body.Definition, body.Code)
	var no *automationRefusal
	if errors.As(err, &no) && no.Code == "nul" && imports(r) {
		no.saying("file: not readable") // words.leftOut.unreadable
	}
	status := http.StatusOK
	switch {
	case err != nil:
	case body.Title == nil:
		err = a.saveDraft(r, name, body.Revision, code)
	case body.Code == nil || body.Revision != 0:
		err = refusing(http.StatusBadRequest, "body")
	default:
		status, err = http.StatusCreated, newNamed(name, *body.Title)
		if err == nil {
			// The title typed is the flow's title, not the file's.
			err = a.createDraft(r, name, *body.Title, flow.Retitle(code, *body.Title))
		}
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerDraft(w, r, name, status)
}

// createDraft makes one of the installation's own with code as its draft.
func (a *API) createDraft(r *http.Request, name, title, code string) error {
	return a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		now, by := a.clock(), callerName(r)
		return tx.Create(store.Automation{Name: name, Origin: "own", Title: title, Draft: &code, DraftBy: by, DraftAt: &now,
			CreatedBy: by, CreatedAt: now})
	})
}

// saveDraft keeps the draft where the revision is still the one it began from.
func (a *API) saveDraft(r *http.Request, name string, revision int64, code string) error {
	_, saved, err := a.autos.SaveDraft(r.Context(), name, revision, code, callerName(r), a.clock())
	if err != nil || saved {
		return err
	}
	// Why not.
	return a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := ownAutomation(tx, name)
		if err != nil {
			return err
		}
		return changedMeanwhile(row.DraftBy, row.DraftAt).saying("draft: changed")
	})
}

func (a *API) dropDraft(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := ownAutomation(tx, name)
		if err != nil {
			return err
		}
		// A drop that names a revision is held to it, as a save is.
		if rev := r.URL.Query().Get("revision"); rev != "" && rev != strconv.FormatInt(row.Revision, 10) {
			return changedMeanwhile(row.DraftBy, row.DraftAt).saying("draft: changed")
		}
		if row.Draft == nil {
			return nil
		}
		return tx.DropDraft(name, callerName(r), a.clock())
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerDraft(w, r, name, http.StatusOK)
}

// ─── making and removing ─────────────────────────────────────────────────────

// createAutomation makes one of the installation's own, empty or with the code
// of a file, as its draft.
func (a *API) createAutomation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string  `json:"title"`
		Key   string  `json:"key"`
		Code  *string `json:"code"`
	}
	if err := automationBody(w, r, mostCodeBody, &body); err != nil {
		automationFailed(w, err)
		return
	}
	name, err := newAutomation(body.Title, body.Key)
	code := ""
	switch {
	case err != nil:
	case body.Code != nil:
		// The title typed is the flow's title, not the file's.
		if code, err = codeOf(nil, body.Code); err == nil {
			code = flow.Retitle(code, body.Title)
		}
	default:
		code = flow.Write(flow.Definition{"flow": 1.0, "title": body.Title, "starts": []any{}, "steps": []any{}})
	}
	if err == nil {
		err = a.createDraft(r, name, body.Title, code)
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerDraft(w, r, name, http.StatusCreated)
}

func (a *API) removeAutomation(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		if _, err := ownAutomation(tx, name); err != nil {
			return err
		}
		if err := stillSeen(r, func() (string, error) { return seenRemove(tx, name) }); err != nil {
			return err
		}
		return tx.Delete(name)
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	// A terminal prints what was removed; a page is answered nothing.
	if r.URL.Query().Get("seen") != "" {
		writeJSON(w, http.StatusOK, map[string]any{"name": name, "state": "removed"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ─── versions ────────────────────────────────────────────────────────────────

func (a *API) listVersions(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	// limit is how many of them, versionsShown where none is asked for and at
	// most; offset how many to leave out.
	limit, offset := versionsShown, 0
	for param, into := range map[string]*int{"limit": &limit, "offset": &offset} {
		s := r.URL.Query().Get(param)
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || param == "limit" && (n < 1 || n > versionsShown) {
			automationFailed(w, refusing(http.StatusBadRequest, "body"))
			return
		}
		*into = n
	}
	out := struct {
		Versions []versionRow `json:"versions"`
		Total    int          `json:"total"`
	}{Versions: []versionRow{}}
	world := a.automationInstallation(r.Context())
	err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		// The one that runs is the approved one, while it is on or paused.
		pauses, err := tx.Pauses(name)
		if err != nil {
			return err
		}
		view, err := automationViewOf(tx, row, pauses, world)
		if err != nil {
			return err
		}
		runs := 0
		if state := view.state(); state == "on" || state == "paused" {
			runs = view.approval.Number
		}
		versions, total, err := tx.Versions(name, limit, offset)
		for _, v := range versions {
			one := versionOf(v)
			one.Text = &pageText{Runs: "—"}
			if v.Number == runs {
				one.Text.Runs = "yes"
			}
			out.Versions = append(out.Versions, one)
		}
		out.Total = total
		return err
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// versionNamed is the version of that number, no-version where there is none.
func versionNamed(tx *store.AutomationTx, name string, number int) (store.AutomationVersion, error) {
	if _, err := tx.Get(name); err != nil {
		return store.AutomationVersion{}, err
	}
	v, err := tx.Version(name, number)
	if errors.Is(err, store.ErrNotFound) {
		err = refusing(http.StatusNotFound, "no-version")
	}
	return v, err
}

func (a *API) getVersion(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || number > 1<<30 {
		automationFailed(w, refusing(http.StatusNotFound, "no-version"))
		return
	}
	var out struct {
		versionRow
		Code       string          `json:"code"`
		Definition flow.Definition `json:"definition"`
		// Fault is there where the code can't be read, and Definition null.
		Fault *flow.Fault `json:"fault,omitempty"`
	}
	err = a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		v, err := versionNamed(tx, name, number)
		if err != nil {
			return err
		}
		out.versionRow, out.Code = versionOf(v), v.Code
		out.Definition, _, err = flow.Parse(v.Code)
		if fault, ok := faultOf(err); ok {
			out.Definition, out.Fault, err = nil, &fault, nil
		}
		return err
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
