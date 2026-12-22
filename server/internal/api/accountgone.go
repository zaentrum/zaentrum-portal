package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
)

// ─── whether an account is gone (zaentrum/chino-api#64) ──────────────────────
//
// chino-api deletes what it keeps of a person who deleted their own account
// once the account is gone. Where it could not then, it does later, by
// itself: the person can't sign in any more, and nobody else's sign-in is at
// hand. So it asks here, with the account deletion token alone. The answer
// takes a person's data, so it is "gone" only where the identity provider
// says so for certain (keycloak.Client.Has).

// The states of an account GET /accounts/{sub} answers.
const (
	accountGone  = "gone"
	accountThere = "there"
)

// accountState handles GET /accounts/{sub}, for chino-api: 200
// {"account": sub, "state": "gone" | "there"}. Where it can't be told it is
// an error and names no state: 502 where the fault may be that one account's,
// 503 where the next account would meet it too, as with an outside identity
// provider, whose accounts are not deleted here.
func (a *API) accountState(w http.ResponseWriter, r *http.Request) {
	if !a.fromChino(w, r, "forbidden: chino-api asks this") {
		return
	}
	if a.peopleMode() != peopleBundled {
		http.Error(w, "accounts are not managed here", http.StatusServiceUnavailable)
		return
	}
	sub, err := url.PathUnescape(chi.URLParam(r, "sub"))
	if err != nil {
		badRequest(w, "not an account's id")
		return
	}
	there, err := a.hasAccount(r.Context(), sub)
	switch {
	case errors.Is(err, keycloak.ErrThatUser):
		http.Error(w, "the identity provider did not answer of this account", http.StatusBadGateway)
	case err != nil:
		http.Error(w, "the identity provider did not answer", http.StatusServiceUnavailable)
	case there:
		writeJSON(w, http.StatusOK, map[string]any{"account": sub, "state": accountThere})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"account": sub, "state": accountGone})
	}
}

// hasAccount is whether the identity provider has the account id; an error,
// logged, where it can't be told.
func (a *API) hasAccount(ctx context.Context, id string) (bool, error) {
	look, cancel := context.WithTimeout(ctx, accountLookTimeout)
	defer cancel()
	there, err := a.people.Keycloak().Has(look, id)
	if err != nil {
		log.Printf("people: could not tell whether the account %s is gone: %v", id, err)
	}
	return there, err
}

// ownAccountGone reports whether the account id, which a deletion of the
// person's own did not find, is gone for certain; else it has answered w:
// chino-api deletes the person's data on "gone", and an account the People
// API hides, or one the identity provider only failed to answer of, is still
// there with its data. listed says that the People API had just found it: it
// is not hidden, so one still there was not deleted for now.
func (a *API) ownAccountGone(w http.ResponseWriter, r *http.Request, id string, listed bool) bool {
	there, err := a.hasAccount(r.Context(), id)
	switch {
	case err != nil || there && listed:
		http.Error(w, "Accounts cannot be deleted right now. Try again in a few minutes.", http.StatusServiceUnavailable)
	case there:
		http.Error(w, "This account cannot be deleted from the apps.", http.StatusConflict)
	default:
		return true
	}
	return false
}
