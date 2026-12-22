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
// before every call: chino-api is named one only where the identity provider
// says it has it no more (keycloak.Client.Has), never where it cannot be
// told.
//
// All of it runs beside the request: no list and no change waits for it, and
// none fails with it. With an outside identity provider nobody is deleted
// here, and without chino-api's address there is nobody to tell. A person who
// deletes their own account does it through chino-api, which deletes the code
// with the rest: nothing is opened for them.

const (
	// codesTimeout bounds one run over the open ids, and cleanupTimeout past
	// it the ending of all its tries: the store holds a claimed id for longer
	// than both together.
	codesTimeout = 30 * time.Second
	// codesAtOnce is how many open ids one run takes.
	codesAtOnce = 20
	// codesPause is how long after a run that could not go on the next one
	// waits.
	codesPause = time.Minute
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
		done, _ := a.clearGone(ctx, authorization, c, new(bool))
		a.endTry(ctx, c, done)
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

// clearOpen tries the open ids nobody else is trying, the longest untried
// first. A failure that may be one account's alone holds up no other. After
// one that would meet the next account too, the rest is left to a later run,
// codesPause on at the earliest. The ids that stay open are released last,
// behind those not tried, so that none comes first for having failed.
func (a *API) clearOpen(ctx context.Context, authorization string) {
	if a.clock().UnixNano() < a.codesAfter.Load() {
		return
	}
	open, err := a.codes.ClaimCodes(ctx, codesAtOnce)
	if err != nil {
		log.Printf("people: the accounts whose code is to be cleared could not be read: %v", err)
		return
	}
	var stay []model.CodeToClear
	answers := false // chino-api has answered for itself in this run
	for i, c := range open {
		done, goOn := a.clearGone(ctx, authorization, c, &answers)
		if done {
			a.endTry(ctx, c, true)
		} else {
			stay = append(stay, c)
		}
		if !goOn {
			a.codesAfter.Store(a.clock().Add(codesPause).UnixNano())
			for _, left := range open[i+1:] {
				a.endTry(ctx, left, false)
			}
			break
		}
	}
	for _, c := range stay {
		a.endTry(ctx, c, false)
	}
}

// clearGone has chino-api clear the code of one account, where the identity
// provider no longer has it. done says that nothing is left to do for the id,
// goOn that another is worth trying now. answers is whether chino-api has
// answered for itself, which one look of a run does.
func (a *API) clearGone(ctx context.Context, authorization string, c model.CodeToClear, answers *bool) (done, goOn bool) {
	look, cancel := context.WithTimeout(ctx, accountLookTimeout)
	there, err := a.people.Keycloak().Has(look, c.AccountID)
	cancel()
	switch {
	case err != nil:
		log.Printf("people: could not tell whether the account %s is gone (%v): its code is not cleared yet", c.AccountID, err)
		return false, errors.Is(err, keycloak.ErrThatUser)
	case there:
		// Not deleted, or there again. A deletion that may still run keeps
		// its id open.
		stays := a.clock().Sub(c.OpenedAt) > deletionEnds
		if stays {
			log.Printf("people: the identity provider has the account %s: its code stays", c.AccountID)
		}
		return stays, true
	}
	err = a.lock.ClearLock(ctx, authorization, c.AccountID)
	switch {
	case err == nil:
		log.Printf("people: chino-api cleared the code of the deleted account %s", c.AccountID)
	case errors.Is(err, chino.ErrNoLock):
		// A 404 is chino-api's only where chino-api answers at that address.
		if !*answers {
			if err := a.lock.Answers(ctx); err != nil {
				log.Printf("people: chino-api's lock route answered 404 and its configuration did not answer (%v): the code of the deleted account %s is not cleared yet", err, c.AccountID)
				return false, false
			}
			*answers = true
		}
		log.Printf("people: chino-api keeps no codes: nothing to clear of the deleted account %s", c.AccountID)
	default:
		log.Printf("people: chino-api did not clear the code of the deleted account %s (%v): tried again when an admin next opens or changes people", c.AccountID, err)
		var refused *chino.Refused
		return false, errors.As(err, &refused) && !meetsAll(refused.Status)
	}
	return true, true
}

// meetsAll says whether chino-api, having answered status for one account,
// would answer it for the next too: it takes nothing from this sign-in, or
// nothing at all for now.
func meetsAll(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// endTry closes an id for which nothing is left to do, and releases any other
// for the next try, also where the run's time is up. All of a run's tries end
// within one limit, cleanupTimeout past the run's own, however many they are.
func (a *API) endTry(ctx context.Context, c model.CodeToClear, done bool) {
	by, ok := ctx.Deadline()
	if !ok {
		by = time.Now()
	}
	ctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), by.Add(cleanupTimeout))
	defer cancel()
	end := a.codes.ReleaseCode
	if done {
		end = a.codes.CloseCode
	}
	if err := end(ctx, c); err != nil {
		log.Printf("people: the account %s stays as one whose code is to be cleared: %v", c.AccountID, err)
	}
}
