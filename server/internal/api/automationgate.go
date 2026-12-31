package api

// What portal-api takes an automation's pass for (chapter 23, section What an
// automation acts as): the five of its own commands that are open, and no
// other route. A pass acts as the automation and as nobody else.

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// passRequest is a request a pass may be for: the command it is, whether it
// changes something, and what answers it for the pass's claims.
type passRequest struct {
	command string
	changes bool
	answer  func(w http.ResponseWriter, r *http.Request, claims pass.AutomationClaims)
}

// pausingPath is the route of a pause and of a resume, runsPath that of an
// automation's runs, and runPath of one run.
var (
	pausingPath = regexp.MustCompile(`^/api/portal/automations/([a-z0-9-]+\.[a-z0-9-]+)/(pause|resume)$`)
	runsPath    = regexp.MustCompile(`^/api/portal/automations/([a-z0-9-]+\.[a-z0-9-]+)/runs$`)
	runPath     = regexp.MustCompile(`^/api/portal/automation-runs/([a-z0-9-]+)$`)
)

// automationName is the full name of an automation.
var automationName = regexp.MustCompile(`^[a-z0-9-]+\.[a-z0-9-]+$`)

// passRequestOf is what a request is to a pass; ok is false where no pass is
// taken for it.
func (a *API) passRequestOf(r *http.Request) (passRequest, bool) {
	path := r.URL.EscapedPath()
	if r.Method == http.MethodGet && path == "/api/portal/storage" {
		return passRequest{command: "portal storage", answer: a.storageForAutomation}, true
	}
	if m := runsPath.FindStringSubmatch(path); r.Method == http.MethodGet && m != nil {
		return passRequest{command: "portal automations runs", answer: a.whileItRuns(func(w http.ResponseWriter, r *http.Request) {
			a.answerRuns(w, r, m[1], false)
		})}, true
	}
	// drawing is the page's: the command a pass names doesn't have it.
	if m := runPath.FindStringSubmatch(path); r.Method == http.MethodGet && m != nil && !r.URL.Query().Has("drawing") {
		return passRequest{command: "portal automations run", answer: a.whileItRuns(func(w http.ResponseWriter, r *http.Request) {
			out, err := a.runOf(r, m[1], "", false)
			if err != nil {
				automationFailed(w, err)
				return
			}
			writeJSON(w, http.StatusOK, out)
		})}, true
	}
	m := pausingPath.FindStringSubmatch(path)
	if r.Method != http.MethodPost || m == nil || r.URL.RawQuery != "" {
		return passRequest{}, false
	}
	name, verb := m[1], m[2]
	return passRequest{command: "portal automations " + verb, changes: true,
		answer: func(w http.ResponseWriter, r *http.Request, claims pass.AutomationClaims) {
			a.pausingByAutomation(w, r, name, verb, claims)
		}}, true
}

// automationGate takes every request that carries an automation's pass, before
// any sign-in is looked at: one of the five commands is answered for the
// automation, and every other request is refused. With the switch off it looks
// at nothing: the request is as it was without automations, the sign-in's to
// take or refuse.
func (a *API) automationGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.cfg.AutomationsEnabled {
			if headers := r.Header.Values("Authorization"); slices.ContainsFunc(headers, pass.Carried) {
				a.takePass(w, r, headers)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// takePass holds a request that carries a pass to it and answers it: the pass
// stands alone, then the signature, the type, the audience and the time, the
// request's hash, the command the route is, and the key.
func (a *API) takePass(w http.ResponseWriter, r *http.Request, headers []string) {
	no := func(status int, why string) {
		log.Printf("automations: a pass refused at %s %s: %s", r.Method, strconv.Quote(r.URL.Path), why)
		writeJSON(w, status, refusing(status, codeRefused))
	}
	// One Authorization header, "Bearer " and the pass, and nothing else.
	token, bearer := strings.CutPrefix(headers[0], "Bearer ")
	if len(headers) != 1 || !bearer || token == "" || strings.ContainsAny(token, " \t,") {
		no(http.StatusForbidden, "a pass stands alone")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mostAutomationBody))
	if err != nil {
		no(http.StatusForbidden, "the request can't be read")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if a.pass == nil {
		no(http.StatusUnauthorized, pass.ErrNoKey.Error())
		return
	}
	keys, err := a.pass.Set(r.Context())
	if err != nil {
		// What went wrong is for the log: nobody is signed in yet.
		log.Printf("automations: the keys of passes can't be read: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, refusing(http.StatusServiceUnavailable, codeUnavailable))
		return
	}
	claims, err := pass.CheckAutomation(token, keys, portalServiceName,
		pass.RequestHash(r.Method, r.RequestURI, body), time.Now())
	if err != nil {
		no(http.StatusUnauthorized, err.Error())
		return
	}
	asked, ok := a.passRequestOf(r)
	key := claims.Run + "/" + claims.Step + "/" + strconv.Itoa(claims.Call)
	sent := r.Header.Values(keyHeader)
	switch {
	case !ok:
		no(http.StatusForbidden, "no command of portal-api that is open to automations")
	case claims.Command != asked.command:
		no(http.StatusForbidden, "the pass is for another command")
	case !automationName.MatchString(claims.Sub):
		no(http.StatusForbidden, "the pass names no automation")
	case len(body) != 0:
		no(http.StatusForbidden, "the command takes no body")
	case claims.Test && asked.changes:
		no(http.StatusForbidden, "a test changes nothing")
	case len(sent) > 1 || len(sent) == 1 && sent[0] != key || len(sent) == 0 && asked.changes:
		no(http.StatusForbidden, "the key is not the call's")
	case asked.changes:
		a.once(w, r, "automation:"+claims.Sub, key, asked.command,
			func(w http.ResponseWriter, r *http.Request) { asked.answer(w, r, claims) })
	default:
		asked.answer(w, r, claims)
	}
}

// whileItRuns answers a read for a pass of a run that goes on: the pass of one
// that was stopped or has ended reads nothing more, though it is still in its
// minute. The run is the one that makes the call: of a call repeated from an
// older run, the newer one.
func (a *API) whileItRuns(answer http.HandlerFunc) func(http.ResponseWriter, *http.Request, pass.AutomationClaims) {
	return func(w http.ResponseWriter, r *http.Request, claims pass.AutomationClaims) {
		run := claims.Again
		if run == "" {
			run = claims.Run
		}
		// The pass of a test is of a test, and that of a run of a run.
		is := a.autos.RunGoing
		if claims.Test {
			is = a.autos.TestGoing
		}
		going, err := is(r.Context(), run, claims.Sub)
		switch {
		case err != nil:
			serverError(w, err)
		case !going:
			log.Printf("automations: a pass refused at %s %s: its run does not go on", r.Method, strconv.Quote(r.URL.Path))
			writeJSON(w, http.StatusForbidden, refusing(http.StatusForbidden, codeRefused))
		default:
			answer(w, r)
		}
	}
}

// storageForAutomation is the storage without what the catalog says, which is
// asked with an admin's own sign-in: an automation has none.
func (a *API) storageForAutomation(w http.ResponseWriter, r *http.Request, _ pass.AutomationClaims) {
	q := r.URL.Query()
	q.Set("library", "no")
	without := r.Clone(r.Context())
	without.URL.RawQuery = q.Encode()
	without.Header.Del("Authorization")
	a.getStorage(w, without)
}

// pausedAs is what a pause and a resume answer an automation: no person's name
// is in it.
type pausedAs struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// pausingByAutomation pauses the automation of name for the automation of the
// claims, or lifts the pause that one set. Its own pause stands beside the
// others, and it lifts no other. Neither itself nor the free-space floor is its
// to change. Where there is nothing to do, it answers and changes nothing: one
// that is a draft, waits for its first approval or an admin paused is not
// paused. What it changed is written to the log with its run.
func (a *API) pausingByAutomation(w http.ResponseWriter, r *http.Request, name, verb string, claims pass.AutomationClaims) {
	by := claims.Sub
	if name == by || name == store.FreeSpaceFloor {
		writeJSON(w, http.StatusForbidden, refusing(http.StatusForbidden, codeRefused))
		return
	}
	world := a.automationInstallation(r.Context())
	out := pausedAs{Name: name}
	changed := false
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		switch {
		case err != nil:
			return err
		case row.RemovedAt != nil:
			return refusing(http.StatusConflict, "removed")
		}
		if verb == "resume" {
			changed, err = tx.ResumeOwn(name, by)
		} else {
			changed, err = a.pauseFor(tx, row, by, claims.Run)
		}
		if err != nil {
			return err
		}
		pauses, err := tx.Pauses(name)
		if err != nil {
			return err
		}
		v, err := automationViewOf(tx, row, pauses, world)
		out.State = v.state()
		return err
	})
	if err != nil {
		automationFailed(w, err)
		return
	}
	if changed {
		did, again := "paused", ""
		if verb == "resume" {
			did = "resumed"
		}
		if claims.Again != "" {
			again = ", again in " + strconv.Quote(claims.Again)
		}
		log.Printf("automations: %s %s %s in its run %q%s", by, did, name, claims.Run, again)
	}
	writeJSON(w, http.StatusOK, out)
}

// pauseFor sets the pause of the automation by, where there is one to set, and
// says whether it set one. The pause keeps the run that set it.
func (a *API) pauseFor(tx *store.AutomationTx, row store.Automation, by, run string) (bool, error) {
	if row.LastNumber == 0 {
		return false, nil
	}
	approved, err := tx.ApprovedTo(row.Name)
	if err != nil || approved == 0 {
		return false, err
	}
	pauses, err := tx.Pauses(row.Name)
	if err != nil {
		return false, err
	}
	for _, p := range pauses {
		if p.Kind == "admin" || p.Kind == "automation" && p.ByName == by {
			return false, nil
		}
	}
	return true, tx.Pause(store.AutomationPause{Name: row.Name, Kind: "automation", ByName: by, Who: run, At: a.clock()})
}
