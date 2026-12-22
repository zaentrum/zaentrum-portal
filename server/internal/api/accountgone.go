package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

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
// provider, whose accounts are not deleted here, or where people sign in to
// another realm than the managed one (managesSignIns).
func (a *API) accountState(w http.ResponseWriter, r *http.Request) {
	if !a.fromChino(w, r, "forbidden: chino-api asks this") {
		return
	}
	if a.peopleMode() != peopleBundled {
		http.Error(w, "accounts are not managed here", http.StatusServiceUnavailable)
		return
	}
	if !a.managesSignIns(w) {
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
		log.Printf("people: could not tell whether the account %q is gone: %v", id, err)
	}
	return there, err
}

// managesSignIns reports whether the realm people sign in to is the one
// managed here; else it has answered w. An account of another realm is
// unknown to the managed one, which would call it gone. The issuer of every
// bearer taken is the configured one, so its realm is theirs.
func (a *API) managesSignIns(w http.ResponseWriter) bool {
	_, realm := issuerRealm(a.cfg.OIDCIssuer)
	if realm != "" && realm == a.cfg.PeopleRealm {
		return true
	}
	log.Printf("people: people sign in at %q, and the realm managed here is %q: no account is deleted from the apps or called gone", a.cfg.OIDCIssuer, a.cfg.PeopleRealm)
	http.Error(w, "The accounts people sign in with are not managed here.", http.StatusServiceUnavailable)
	return false
}

// issuerRealm is the Keycloak realm an issuer names, and the address of that
// Keycloak before it (with its relative path): "" for an issuer that is no
// realm.
func issuerRealm(issuer string) (base, realm string) {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return "", ""
	}
	i := strings.LastIndex(u.Path, "/realms/")
	if i < 0 {
		return "", ""
	}
	realm = strings.Trim(u.Path[i+len("/realms/"):], "/")
	if realm == "" || strings.Contains(realm, "/") {
		return "", ""
	}
	return u.Scheme + "://" + u.Host + u.Path[:i], realm
}

// errNotGone is a deletion the identity provider took, or had no account for,
// after which the account is not gone for certain.
var errNotGone = errors.New("the account is not gone for certain")

// goneAfterDeletion is nil where the account id is gone for certain once its
// deletion was answered, whatever the answer was: a 2xx or a 404 may come of
// something in front of the identity provider. Else errNotGone. It does not
// end with the request, as the deletion does not.
func (a *API) goneAfterDeletion(r *http.Request, id string) error {
	there, err := a.hasAccount(context.WithoutCancel(r.Context()), id)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %v", errNotGone, err)
	case there:
		log.Printf("people: the identity provider took the deletion of the account %q and still has it", id)
		return errNotGone
	}
	return nil
}

// ownAccountGone reports whether the account id, which the People API does
// not find for a deletion of the person's own, is gone for certain; else it
// has answered w: chino-api deletes the person's data on "gone", and an
// account the People API hides, or one the identity provider only failed to
// answer of, is still there with its data.
func (a *API) ownAccountGone(w http.ResponseWriter, r *http.Request, id string) bool {
	there, err := a.hasAccount(r.Context(), id)
	switch {
	case err != nil:
		peopleFailure(w, errNotGone)
	case there:
		http.Error(w, "This account cannot be deleted from the apps.", http.StatusConflict)
	default:
		return true
	}
	return false
}
