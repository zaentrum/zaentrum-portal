package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// ─── a deleted person's code ─────────────────────────────────────────────────
//
// An account's code is chino-api's. An admin's deletion of a person leaves it
// there, as the account may stay, and chino-api can't see that the account is
// gone: portal-api tells it, with DELETE /api/v1/admin/accounts/{sub}/lock,
// once the identity provider has deleted the account.
//
// chino-api takes that from an admin only, so the call carries the sign-in of
// the admin who deletes. No sign-in is kept: where chino-api doesn't clear
// the code, the account's id alone stays open (migration 024), and is tried
// again with the sign-in of the next admin who opens or changes people. The
// id is written before the account is deleted, so that a portal-api stopped
// in between leaves it open too. Whether the account is gone is looked up
// before every call: one the identity provider has is never named.
//
// All of it runs beside the request: no list and no change waits for it, and
// none fails with it. With an outside identity provider nobody is deleted
// here, and without chino-api's address there is nobody to tell. A person who
// deletes their own account does it through chino-api, which deletes the code
// with the rest: nothing is opened for them.

const (
	// codesTimeout bounds one run over the open ids; the store holds a
	// claimed id for longer.
	codesTimeout = 30 * time.Second
	// codesAtOnce is how many open ids one run takes.
	codesAtOnce = 20
	// deletionEnds is after how long a deletion begun has surely ended: an
	// account that is still there then was not deleted.
	deletionEnds = 10 * time.Minute
)

// codeStore is the accounts whose code is to be cleared. *store.Store
// implements it; tests substitute an in-memory one.
type codeStore interface {
	OpenCode(ctx context.Context, accountID string) (model.CodeToClear, error)
	ClaimCodes(ctx context.Context, limit int) ([]model.CodeToClear, error)
	ReleaseCode(ctx context.Context, c model.CodeToClear) error
	CloseCode(ctx context.Context, c model.CodeToClear) error
}

// openCode keeps the account id as one whose code is to be cleared, before
// the account is deleted. A store that does not take it stops no deletion.
func (a *API) openCode(r *http.Request, id string) {
	if a.lock == nil {
		return
	}
	ctx, cancel := afterChange(r)
	defer cancel()
	if _, err := a.codes.OpenCode(ctx, id); err != nil {
		log.Printf("people: the account %s is not kept as one whose code is to be cleared: %v", id, err)
	}
}

// codeGoes has chino-api clear the code of the account id, which the identity
// provider has deleted, with the admin's sign-in.
func (a *API) codeGoes(r *http.Request, id string) {
	if a.lock == nil {
		return
	}
	a.besideRequest(r, func(ctx context.Context, authorization string) {
		c, err := a.codes.OpenCode(ctx, id)
		if err != nil {
			log.Printf("people: the account %s is not kept as one whose code is to be cleared: %v", id, err)
			c = model.CodeToClear{AccountID: id}
		}
		a.clearGone(ctx, authorization, c)
	})
}

// openCodesGo tries the ids still open with the sign-in of an admin who opens
// or changes people, beside their request.
func (a *API) openCodesGo(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.lock != nil && a.peopleMode() == peopleBundled {
			a.besideRequest(r, a.clearOpen)
		}
		next.ServeHTTP(w, r)
	})
}

// besideRequest runs what with r's Authorization header, on a time of its
// own: r neither waits for it nor ends it. A fault in it is logged and never
// ends portal-api, as the router's recovery doesn't reach it.
func (a *API) besideRequest(r *http.Request, what func(ctx context.Context, authorization string)) {
	authorization := r.Header.Get("Authorization")
	a.codeRuns.Add(1)
	go func() {
		defer a.codeRuns.Done()
		defer func() {
			if fault := recover(); fault != nil {
				log.Printf("people: clearing the codes of deleted accounts stopped on a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), codesTimeout)
		defer cancel()
		what(ctx, authorization)
	}()
}

// clearOpen tries the open ids nobody else is trying. Where the identity
// provider or chino-api takes nothing from it, the rest is left to the next
// run.
func (a *API) clearOpen(ctx context.Context, authorization string) {
	open, err := a.codes.ClaimCodes(ctx, codesAtOnce)
	if err != nil {
		log.Printf("people: the accounts whose code is to be cleared could not be read: %v", err)
		return
	}
	for i, c := range open {
		if !a.clearGone(ctx, authorization, c) {
			for _, left := range open[i+1:] {
				a.endTry(ctx, left, false)
			}
			return
		}
	}
}

// clearGone has chino-api clear the code of one account, where the identity
// provider no longer has it, and says whether another is worth trying.
func (a *API) clearGone(ctx context.Context, authorization string, c model.CodeToClear) bool {
	look, cancel := context.WithTimeout(ctx, accountLookTimeout)
	_, err := a.people.Keycloak().User(look, c.AccountID)
	cancel()
	switch {
	case err == nil:
		// Not deleted, or there again. A deletion that may still run keeps
		// its id open.
		stays := a.clock().Sub(c.OpenedAt) > deletionEnds
		if stays {
			log.Printf("people: the identity provider has the account %s: its code stays", c.AccountID)
		}
		a.endTry(ctx, c, stays)
		return true
	case !errors.Is(err, keycloak.ErrNotFound):
		log.Printf("people: could not tell whether the account %s is gone (%v): its code is not cleared yet", c.AccountID, err)
		a.endTry(ctx, c, false)
		return false
	}
	err = a.lock.ClearLock(ctx, authorization, c.AccountID)
	switch {
	case err == nil:
		log.Printf("people: chino-api cleared the code of the deleted account %s", c.AccountID)
	case errors.Is(err, chino.ErrNoLock):
		log.Printf("people: chino-api keeps no codes: nothing to clear of the deleted account %s", c.AccountID)
	default:
		log.Printf("people: chino-api did not clear the code of the deleted account %s (%v): tried again when an admin next opens or changes people", c.AccountID, err)
		a.endTry(ctx, c, false)
		var refused *chino.Refused
		return errors.As(err, &refused) && refused.Status != http.StatusUnauthorized && refused.Status != http.StatusForbidden
	}
	a.endTry(ctx, c, true)
	return true
}

// endTry closes an id for which nothing is left to do, and releases any other
// for the next try, also where the run's time is up.
func (a *API) endTry(ctx context.Context, c model.CodeToClear, done bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	end := a.codes.ReleaseCode
	if done {
		end = a.codes.CloseCode
	}
	if err := end(ctx, c); err != nil {
		log.Printf("people: the account %s stays as one whose code is to be cleared: %v", c.AccountID, err)
	}
}
