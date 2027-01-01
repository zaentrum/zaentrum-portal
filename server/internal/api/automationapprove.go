package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What an admin is asked and says yes to (sections Approving one, When a
// command changes, Publishing and Versions and comparing): what changed,
// publish, approve and withdraw.

// mostNote is how long the note beside a version may be.
const mostNote = 120

// changeQuestion is what publish and approve ask about.
type changeQuestion struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Version is the one asked about, null for the draft, which Revision
	// names; Against the approved one it is held against, null where there is
	// none.
	Version    *int            `json:"version"`
	Revision   int64           `json:"revision"`
	Against    *int            `json:"against"`
	Definition flow.Definition `json:"definition"`
	Fault      *flow.Fault     `json:"fault"`
	MayDo      *flow.May       `json:"mayDo"`
	// Before is what the approved version may do, with what its commands
	// declared at its approval; null where nothing was approved.
	Before *flow.May `json:"before"`
	// Values holds each parameter's value once this version is approved, by the
	// parameter's name.
	Values map[string]any `json:"values"`
	// Hash and Declared are what a yes names: the meaning, and what the
	// commands declare.
	Hash     string `json:"hash"`
	Declared string `json:"declared"`
	// Person: it sends data about a person. Outside: what it sends leaves the
	// installation, which nothing does while no adapter is connected.
	Person   bool         `json:"person"`
	Outside  bool         `json:"outside"`
	Changes  []any        `json:"changes"`
	Problems []flow.Found `json:"problems"`
	NoAnswer []string     `json:"noAnswer"`
}

// commandLine is a line of the question for a command that is declared
// otherwise than when it was approved.
type commandLine struct {
	Path string      `json:"path"`
	Kind string      `json:"kind"`
	Old  keptCommand `json:"old"`
	New  keptCommand `json:"new"`
}

func (a *API) getChanges(w http.ResponseWriter, r *http.Request) {
	name, number := chi.URLParam(r, "name"), 0
	if s := r.URL.Query().Get("version"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 1<<30 {
			automationFailed(w, refusing(http.StatusNotFound, "no-version"))
			return
		}
		number = n
	}
	world := a.withCodesOf(r.Context(), a.automationInstallation(r.Context()), name, number)
	out := changeQuestion{Name: name, Changes: []any{}, Problems: []flow.Found{}, NoAnswer: []string{}, Values: map[string]any{}}
	err := a.autos.ReadAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		out.Title, out.Revision = row.Title, row.Revision
		var code string
		switch {
		case number > 0:
			v, err := versionNamed(tx, name, number)
			if err != nil {
				return err
			}
			code, out.Version = v.Code, &number
		case row.Origin != "own":
			return refusing(http.StatusConflict, "not-own")
		case row.Draft == nil:
			return refusing(http.StatusConflict, "no-draft").saying(questionOutdated)
		default:
			code = *row.Draft
		}
		d, lines, err := flow.Parse(code)
		if fault, ok := faultOf(err); ok {
			out.Fault = &fault
			return nil
		} else if err != nil {
			return err
		}
		if world, err = a.withFlows(tx, world, name); err != nil {
			return err
		}
		may := flow.MayDo(d, world.inst)
		out.Definition, out.MayDo, out.Hash = d, &may, flow.Hash(d)
		_, out.Declared = world.declared(d)
		out.Person = slices.Contains(may.Sends, "person")
		out.Problems, out.NoAnswer = world.problems(d, lines), world.silent(d)
		if title := titleOf(d); title != "" {
			out.Title = title
		}
		for _, p := range parametersOf(d, row.Parameters) {
			if name, ok := p["name"].(string); ok {
				out.Values[name] = p["value"]
			}
		}
		approval, err := tx.Approval(name)
		if err != nil {
			return err
		}
		var older flow.Definition
		if approval != nil {
			out.Against = &approval.Number
			// One that can't be read is held against nothing.
			if older, err = definitionOf(tx, name, approval.Number); err != nil && !errors.Is(err, errUnreadable) {
				return err
			}
			// What a fact holds is as it is declared now: an approval keeps
			// commands alone.
			kept := keptInstallation(approval.Declared)
			kept.Facts = world.inst.Facts
			before := flow.MayDo(older, kept)
			out.Before = &before
		}
		for _, c := range flow.Changes(older, d) {
			out.Changes = append(out.Changes, c)
		}
		if approval != nil {
			for _, c := range world.changedCommands(approval.Declared, d) {
				if slices.ContainsFunc(may.Commands, func(x flow.Called) bool { return x.Name == c.Command }) {
					out.Changes = append(out.Changes, commandLine{Path: c.Command, Kind: "command", Old: c.Old, New: c.New})
				}
			}
		}
		return nil
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// shownAs is what the question showed, which a yes names.
type shownAs struct {
	Hash     string `json:"hash"`
	Declared string `json:"declared"`
	Outside  *bool  `json:"outside"`
	Person   bool   `json:"person"`
}

// asShown holds a definition to what the admin was shown, as it is now, and
// answers what an approval keeps of its commands. by and at are whose change it
// was where it is another now.
func (w automationWorld) asShown(d flow.Definition, lines flow.Lines, s shownAs, by string, at *time.Time) (declared, declaredHash string, err error) {
	if silent := w.silent(d); len(silent) > 0 {
		return "", "", refusing(http.StatusServiceUnavailable, "no-answer", "service", silent[0])
	}
	if found := blocking(w.problems(d, lines)); len(found) > 0 {
		return "", "", refusing(http.StatusUnprocessableEntity, "problems", "problems", found[:min(len(found), mostLeftProblems)])
	}
	if w.unsure(d) {
		return "", "", refusing(http.StatusServiceUnavailable, codeUnavailable)
	}
	declared, declaredHash = w.declared(d)
	may := flow.MayDo(d, w.inst)
	// No adapter is connected, so nothing leaves the installation. Where the
	// flow asks a model, the yes has to say so.
	outside := s.Outside != nil && *s.Outside || s.Outside == nil && len(may.Models) > 0
	if flow.Hash(d) != s.Hash || declaredHash != s.Declared || outside {
		return "", "", changedMeanwhile(by, at)
	}
	if slices.Contains(may.Sends, "person") && !s.Person {
		return "", "", refusing(http.StatusUnprocessableEntity, "person")
	}
	return declared, declaredHash, nil
}

// publishAutomation makes the draft the next version and approves it, in one.
func (a *API) publishAutomation(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var body struct {
		Revision int64  `json:"revision"`
		Note     string `json:"note"`
		shownAs
	}
	err := automationBody(w, r, mostAutomationBody, &body)
	if err == nil && !oneLine(body.Note, mostNote) {
		err = refusing(http.StatusBadRequest, "note", "most", mostNote)
	}
	if err != nil {
		automationFailed(w, err)
		return
	}
	world := a.withCodesOf(r.Context(), a.automationInstallation(r.Context()), name, 0)
	err = a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := ownAutomation(tx, name)
		switch {
		case err != nil:
			return err
		case row.Revision != body.Revision:
			return changedMeanwhile(row.DraftBy, row.DraftAt)
		case row.Draft == nil:
			return refusing(http.StatusConflict, "no-draft").saying(questionOutdated)
		}
		d, lines, err := flow.Parse(*row.Draft)
		if fault, ok := faultOf(err); ok {
			return refusing(http.StatusUnprocessableEntity, "fault", "line", fault.Line, "code", fault.Code)
		} else if err != nil {
			return err
		}
		if world, err = a.withFlows(tx, world, name); err != nil {
			return err
		}
		declared, declaredHash, err := world.asShown(d, lines, body.shownAs, row.DraftBy, row.DraftAt)
		if err != nil {
			return err
		}
		now, by := a.clock(), callerName(r)
		number, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: flow.Write(d), Hash: flow.Hash(d), Note: body.Note,
			CreatedBy: by, CreatedAt: now})
		if err != nil {
			return err
		}
		approved, err := a.approvedAt(tx)
		if err != nil {
			return err
		}
		if err := tx.Approve(store.AutomationApproval{Name: name, Number: number, Declared: declared, DeclaredHash: declaredHash,
			By: by, At: approved}); err != nil {
			return err
		}
		if err := tx.DropDraft(name, by, now); err != nil {
			return err
		}
		if err := tx.SetTitle(name, titleOf(d)); err != nil {
			return err
		}
		// The first version of a copy starts paused: its original goes on.
		if row.CopiedFrom != "" && row.LastNumber == 0 {
			if err := tx.Pause(store.AutomationPause{Name: name, Kind: "admin", Who: by, At: now}); err != nil {
				return err
			}
		}
		return pruneParameters(tx, row, d)
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerAutomation(w, r, name, http.StatusOK)
}

// approvedAt is the time of an approval, by the database's clock: the runner
// holds a schedule's minute to it, whichever portal-api took the approval.
func (a *API) approvedAt(tx *store.AutomationTx) (time.Time, error) {
	if a.now != nil {
		return a.now(), nil
	}
	return tx.Now()
}

// approveAutomation approves a version that waits for an approval: the newest,
// or the approved one of which a command is declared otherwise.
func (a *API) approveAutomation(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var body struct {
		Version int `json:"version"`
		shownAs
	}
	if err := automationBody(w, r, mostAutomationBody, &body); err != nil {
		automationFailed(w, err)
		return
	}
	world := a.withCodesOf(r.Context(), a.automationInstallation(r.Context()), name, max(body.Version, 0))
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		if row.RemovedAt != nil {
			return refusing(http.StatusConflict, "removed")
		}
		approval, err := tx.Approval(name)
		if err != nil {
			return err
		}
		newestWaits := row.LastNumber > 0 && (approval == nil || approval.Number != row.LastNumber)
		// The approved one waits for another yes where a command is declared
		// otherwise.
		again := false
		if approval != nil && body.Version == approval.Number {
			approved, err := definitionOf(tx, name, approval.Number)
			if err != nil && !errors.Is(err, errUnreadable) {
				return err
			}
			again = len(world.changedCommands(approval.Declared, approved)) > 0
		}
		switch {
		case newestWaits && body.Version == row.LastNumber:
		case again:
		case newestWaits:
			// Another version waits than the one the question showed.
			return changedMeanwhile("", nil)
		default:
			return refusing(http.StatusConflict, "not-waiting")
		}
		v, err := tx.Version(name, body.Version)
		if err != nil {
			return err
		}
		d, lines, err := flow.Parse(v.Code)
		if fault, ok := faultOf(err); ok {
			return refusing(http.StatusUnprocessableEntity, "fault", "line", fault.Line, "code", fault.Code)
		} else if err != nil {
			return err
		}
		if world, err = a.withFlows(tx, world, name); err != nil {
			return err
		}
		declared, declaredHash, err := world.asShown(d, lines, body.shownAs, "", nil)
		if err != nil {
			return err
		}
		approved, err := a.approvedAt(tx)
		if err != nil {
			return err
		}
		if err := tx.Approve(store.AutomationApproval{Name: name, Number: v.Number, Declared: declared, DeclaredHash: declaredHash,
			By: callerName(r), At: approved}); err != nil {
			return err
		}
		return pruneParameters(tx, row, d)
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerAutomation(w, r, name, http.StatusOK)
}

// withdrawAutomation takes back the approval, of every version.
func (a *API) withdrawAutomation(w http.ResponseWriter, r *http.Request) {
	a.changeAutomation(w, r, func(tx *store.AutomationTx, row store.Automation) error {
		if err := stillSeen(r, func() (string, error) { return seenWithdraw(tx, row.Name) }); err != nil {
			return err
		}
		approval, err := tx.Approval(row.Name)
		if err != nil {
			return err
		}
		if approval == nil {
			return refusing(http.StatusConflict, "not-approved")
		}
		return tx.Withdraw(row.Name, callerName(r), a.clock())
	})
}

// changeAutomation runs change on the automation the route names, holding its
// row, and answers its page.
func (a *API) changeAutomation(w http.ResponseWriter, r *http.Request, change func(*store.AutomationTx, store.Automation) error) {
	name := chi.URLParam(r, "name")
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		return change(tx, row)
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	a.answerAutomation(w, r, name, http.StatusOK)
}
