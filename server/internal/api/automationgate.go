package api

// What portal-api takes an automation's pass for (chapter 23, section What an
// automation acts as): the three of its own commands that are open, and no
// other route. A pass acts as the automation and as nobody else.

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// passRequest is a request a pass may be for: the command it is, whether it
// changes something, and what answers it for the automation of the name by.
type passRequest struct {
	command string
	changes bool
	answer  func(w http.ResponseWriter, r *http.Request, by string)
}

// pausingPath is the route of a pause and of a resume.
var pausingPath = regexp.MustCompile(`^/api/portal/automations/([a-z0-9-]+\.[a-z0-9-]+)/(pause|resume)$`)

// automationName is the full name of an automation.
var automationName = regexp.MustCompile(`^[a-z0-9-]+\.[a-z0-9-]+$`)

// passRequestOf is what a request is to a pass; ok is false where no pass is
// taken for it.
func (a *API) passRequestOf(r *http.Request) (passRequest, bool) {
	path := r.URL.EscapedPath()
	if r.Method == http.MethodGet && path == "/api/portal/storage" {
		return passRequest{command: "portal storage", answer: a.storageForAutomation}, true
	}
	m := pausingPath.FindStringSubmatch(path)
	if r.Method != http.MethodPost || m == nil || r.URL.RawQuery != "" {
		return passRequest{}, false
	}
	name, verb := m[1], m[2]
	return passRequest{command: "portal automations " + verb, changes: true,
		answer: func(w http.ResponseWriter, r *http.Request, by string) { a.pausingByAutomation(w, r, name, verb, by) }}, true
}

// automationGate takes every request that carries an automation's pass, before
// any sign-in is looked at: one of the three commands is answered for the
// automation, and every other request is refused. With the switch off no pass
// is taken, and the request is the sign-in's to refuse.
func (a *API) automationGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := r.Header.Values("Authorization")
		token := ""
		for _, header := range headers {
			for _, word := range strings.Fields(header) {
				if pass.IsAutomation(word) {
					token = word
				}
			}
		}
		if token == "" || !a.cfg.AutomationsEnabled {
			next.ServeHTTP(w, r)
			return
		}
		a.takePass(w, r, token, len(headers))
	})
}

// takePass holds a request to its pass and answers it: the signature, the type,
// the audience and the time, the request's hash, the command the route is, and
// the key.
func (a *API) takePass(w http.ResponseWriter, r *http.Request, token string, headers int) {
	no := func(status int, why string) {
		log.Printf("automations: a pass refused at %s %s: %s", r.Method, strconv.Quote(r.URL.Path), why)
		writeJSON(w, status, refusing(status, codeRefused))
	}
	if headers != 1 {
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
		serverError(w, err)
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
			func(w http.ResponseWriter, r *http.Request) { asked.answer(w, r, claims.Sub) })
	default:
		asked.answer(w, r, claims.Sub)
	}
}

// storageForAutomation is the storage without what the catalog says, which is
// asked with an admin's own sign-in: an automation has none.
func (a *API) storageForAutomation(w http.ResponseWriter, r *http.Request, _ string) {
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

// pausingByAutomation pauses the automation of name for the automation by, or
// lifts the pause by set. Its own pause stands beside the others, and it lifts
// no other. Neither itself nor the free-space floor is its to change. Where
// there is nothing to do, it answers and changes nothing: one that is a draft,
// waits for its first approval or an admin paused is not paused.
func (a *API) pausingByAutomation(w http.ResponseWriter, r *http.Request, name, verb, by string) {
	if name == by || name == store.FreeSpaceFloor {
		writeJSON(w, http.StatusForbidden, refusing(http.StatusForbidden, codeRefused))
		return
	}
	world := a.automationInstallation(r.Context())
	out := pausedAs{Name: name}
	err := a.autos.ChangeAutomations(r.Context(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		switch {
		case err != nil:
			return err
		case row.RemovedAt != nil:
			return refusing(http.StatusConflict, "removed")
		}
		if verb == "resume" {
			err = tx.ResumeOwn(name, by)
		} else {
			err = a.pauseFor(tx, row, by)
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
	writeJSON(w, http.StatusOK, out)
}

// pauseFor sets the pause of the automation by, where there is one to set.
func (a *API) pauseFor(tx *store.AutomationTx, row store.Automation, by string) error {
	if row.LastNumber == 0 {
		return nil
	}
	approved, err := tx.ApprovedTo(row.Name)
	if err != nil || approved == 0 {
		return err
	}
	pauses, err := tx.Pauses(row.Name)
	if err != nil {
		return err
	}
	for _, p := range pauses {
		if p.Kind == "admin" {
			return nil
		}
	}
	return tx.Pause(store.AutomationPause{Name: row.Name, Kind: "automation", ByName: by, At: a.clock()})
}
