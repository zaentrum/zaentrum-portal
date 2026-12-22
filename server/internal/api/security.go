package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
)

// ─── one person, and their security (P.C14) ──────────────────────────────────
//
// The person's page shows one person, and its security tab what guards their
// account: whether their account has a code, which chino-api keeps (P.C13),
// and whether they have a second factor, which the identity provider keeps.
// An admin sees that a code is set and since when, never the code; clears
// it; and removes a lost second factor. Nothing else of either.
//
//	GET    /people/{id}                 admin   the person as the list has them, with security
//	DELETE /people/{id}/lock            admin   clears the person's code: chino-api's, with the admin's bearer
//	DELETE /people/{id}/second-factor   admin   removes every second factor of the account
//
// {id} is an account's id, or username: and a username (P.C17, people.go).
//
// The code is cleared by chino-api, which checks the admin's own bearer for
// the admin role; portal-api passes that bearer on, and no credential of its
// own. With an outside identity provider there is no people page, and an
// admin clears a code from the command line, naming the account by its id —
// the subject of its tokens — which portal-api passes to chino-api as it is;
// the other two routes answer as every people route does there.

// lockReadTimeout bounds the look at whether a code is set, for the person's
// page: the rest of the page does not wait longer for chino-api. A variable,
// so that a test can shorten it.
var lockReadTimeout = 5 * time.Second

// personDoc is GET /people/{id}: the person as the list has them, and their
// security.
type personDoc struct {
	personView
	Security securityView `json:"security"`
}

// securityView is what the security tab shows. Lock is null where chino-api
// did not answer whether a code is set (the tab says it couldn't ask); the
// rest of the answer stands.
type securityView struct {
	Lock         *chino.Lock      `json:"lock"`
	SecondFactor secondFactorView `json:"secondFactor"`
	Password     passwordView     `json:"password"`
}

// secondFactorView is the second factor, and the tab's value for it in words,
// for zae.
type secondFactorView struct {
	people.SecondFactor
	Text string `json:"text"`
}

// passwordView says whether the account has a password, and nothing of it: a
// person who has not used their invite link has none.
type passwordView struct {
	Set bool `json:"set"`
}

// getPerson handles GET /people/{id}.
func (a *API) getPerson(w http.ResponseWriter, r *http.Request) {
	if !a.peopleReady(w) {
		return
	}
	id, ok := a.personID(w, r)
	if !ok {
		return
	}
	p, sf, password, err := a.people.SecondFactor(r.Context(), id)
	if err != nil {
		peopleFailure(w, err)
		return
	}
	doc := personDoc{personView: viewPerson(p, p.ID == caller(r)), Security: securityView{SecondFactor: secondFactorView{sf, secondFactorText(sf)}, Password: passwordView{password}}}
	invites, err := a.invites.LatestInvites(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	if inv, ok := invites[p.ID]; ok {
		doc.Invite = viewInvite(inv, a.clock())
	}
	doc.Security.Lock = a.readLock(r, p)
	writeJSON(w, http.StatusOK, doc)
}

// readLock asks chino-api, with the admin's bearer, whether the person's
// account has a code; nil where it cannot tell.
func (a *API) readLock(r *http.Request, p people.Person) *chino.Lock {
	if a.lock == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), lockReadTimeout)
	defer cancel()
	l, err := a.lock.GetLock(ctx, r.Header.Get("Authorization"), p.ID)
	if err != nil {
		log.Printf("people: chino-api did not say whether the account %s has a code: %v", p.ID, err)
		return nil
	}
	return &l
}

// The words of clearing a code, where they are portal-api's.
const (
	noChinoForLock = "portal-api has no chino-api to ask: the code is chino-api's, and PORTAL_CHINO_API_URL is not set."
	chinoOlder     = "chino-api keeps no codes: it is older than the account lock."
	usernameNoID   = "With your identity provider portal-api knows no usernames: name the account by its id, the subject of its tokens."
)

// clearCode handles DELETE /people/{id}/lock: chino-api clears the code of
// the account, asked with the admin's own Authorization header. With the
// bundled identity provider the person is looked up first, and an account
// that is no person's is 404 and chino-api is not asked; it is asked of the
// id the identity provider answered. With an outside one
// the id is the account's subject, passed on as one segment. ifAccount in the
// query holds it to one account.
func (a *API) clearCode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	whose := "the account's"
	switch a.peopleMode() {
	case peopleExternal:
		if strings.HasPrefix(id, "username:") {
			badRequest(w, usernameNoID)
			return
		}
		if !validSubject(id) {
			http.Error(w, "No such person.", http.StatusNotFound)
			return
		}
		if err := sameAccount(r, id); err != nil {
			peopleFailure(w, err)
			return
		}
	case peopleUnavailable:
		http.Error(w, notSetUp, http.StatusServiceUnavailable)
		return
	default:
		named, ok := a.changedPersonID(w, r)
		if !ok {
			return
		}
		p, err := a.people.Get(r.Context(), named)
		if err != nil {
			peopleFailure(w, err)
			return
		}
		whose = p.DisplayName + "'s"
		// chino-api is asked of the id the identity provider answered.
		id = p.ID
	}
	if a.lock == nil {
		http.Error(w, noChinoForLock, http.StatusServiceUnavailable)
		return
	}
	// Where no code is set nothing is changed, and the answer says so. Where
	// chino-api does not say, the clearing itself tells what it does.
	if a.noCode(r, id) {
		log.Printf("people: %s asked to clear the code of the account %s: it had none", caller(r), id)
		writeJSON(w, http.StatusOK, codeCleared{ID: id})
		return
	}
	err := a.lock.ClearLock(r.Context(), r.Header.Get("Authorization"), id)
	switch {
	case errors.Is(err, chino.ErrNoLock):
		log.Printf("people: %s asked to clear the code of the account %s: chino-api has no lock route", caller(r), id)
		http.Error(w, chinoOlder, http.StatusBadGateway)
		return
	case err != nil:
		log.Printf("people: chino-api did not clear the code of the account %s for %s: %v", id, caller(r), err)
		http.Error(w, fmt.Sprintf("chino-api did not clear %s code. Try again.", whose), http.StatusBadGateway)
		return
	}
	log.Printf("people: %s cleared the code of the account %s", caller(r), id)
	writeJSON(w, http.StatusOK, codeCleared{ID: id, Cleared: true})
}

// noCode: chino-api says that the account has no code.
func (a *API) noCode(r *http.Request, id string) bool {
	ctx, cancel := context.WithTimeout(r.Context(), lockReadTimeout)
	defer cancel()
	l, err := a.lock.GetLock(ctx, r.Header.Get("Authorization"), id)
	return err == nil && !l.Set
}

// codeCleared is what DELETE /people/{id}/lock answers: the account's id, and
// whether there was a code to clear.
type codeCleared struct {
	ID      string `json:"id"`
	Cleared bool   `json:"cleared"`
}

// factorRemoved is what DELETE /people/{id}/second-factor answers: the
// account's id, whether it had a second factor, and the kinds that went.
type factorRemoved struct {
	ID      string   `json:"id"`
	Removed bool     `json:"removed"`
	Kinds   []string `json:"kinds"`
}

// removeSecondFactor handles DELETE /people/{id}/second-factor: every second
// factor of the account goes, its password stays (people.RemoveSecondFactor
// has the rules). ifAccount in the query holds it to one account.
func (a *API) removeSecondFactor(w http.ResponseWriter, r *http.Request) {
	if !a.peopleReady(w) {
		return
	}
	id, ok := a.changedPersonID(w, r)
	if !ok {
		return
	}
	p, removed, err := a.people.RemoveSecondFactor(r.Context(), caller(r), id)
	if err != nil && len(removed) > 0 {
		log.Printf("people: %s removed a part of the second factor of the account %s (%s)", caller(r), p.ID, strings.Join(removed, ", "))
	}
	switch {
	case errors.Is(err, people.ErrSecondFactorStays):
		log.Printf("people: %v, of the account %s, for %s", err, p.ID, caller(r))
		http.Error(w, fmt.Sprintf("The identity provider did not remove %s's second factor. Try again.", p.DisplayName), http.StatusBadGateway)
		return
	case err != nil:
		peopleFailure(w, err)
		return
	}
	if len(removed) > 0 {
		log.Printf("people: %s removed the second factor of the account %s (%s)", caller(r), p.ID, strings.Join(removed, ", "))
	} else {
		log.Printf("people: %s asked to remove the second factor of the account %s: it had none", caller(r), p.ID)
	}
	writeJSON(w, http.StatusOK, factorRemoved{ID: p.ID, Removed: len(removed) > 0, Kinds: removed})
}

// validSubject is what an account's id, the subject of its tokens, may be
// to be passed on to chino-api as one segment of a path: 1 to 255 printable
// ASCII characters, none that ends, escapes or leaves a segment — no '/',
// '\', '%', '?' or '#' — and not "." or "..".
func validSubject(sub string) bool {
	if sub == "" || len(sub) > 255 || sub == "." || sub == ".." {
		return false
	}
	for i := 0; i < len(sub); i++ {
		c := sub[i]
		if c <= ' ' || c > '~' || strings.IndexByte(`/\%?#`, c) >= 0 {
			return false
		}
	}
	return true
}
