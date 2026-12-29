package api

// The keys of the calls of portal-api's own commands (section The runner,
// Calling): pausing an automation and resuming it are done once for a
// caller's key.

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"runtime/debug"
	"time"
	"unicode"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// keyHeader names a call's key.
const keyHeader = "Idempotency-Key"

// codeUnavailable answers a request portal-api can't take now: why is in its
// log.
const codeUnavailable = "unavailable"

// The longest key, how long a call with one may take, and how often its run
// says that it still does.
const (
	mostKey     = 600
	mostKeyed   = time.Minute
	keyBeatEach = 10 * time.Second
)

// commandKeySweepEvery is how often the expired keys go.
const commandKeySweepEvery = time.Hour

// RunCommandKeySweep drops the expired keys at once, and then every hour,
// until ctx ends: they go also where no call names a key again, and whatever
// the automations' switch says.
func (a *API) RunCommandKeySweep(ctx context.Context) {
	if a.autos == nil {
		return
	}
	a.sweepCommandKeys(ctx)
	t := time.NewTicker(commandKeySweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.sweepCommandKeys(ctx)
		}
	}
}

// sweepCommandKeys drops the expired keys, once.
func (a *API) sweepCommandKeys(ctx context.Context) {
	defer survived("command keys: a sweep of the expired keys")
	if _, err := a.autos.ExpireCommandKeys(ctx); err != nil && ctx.Err() == nil {
		log.Printf("command keys: the expired keys stay for now: %v", err)
	}
}

// keyed has next, a command of portal-api's own, done once for a person's key,
// where the request names one.
func (a *API) keyed(command string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values(keyHeader)
		p, _ := auth.PrincipalFrom(r.Context())
		if len(values) == 0 || p == nil {
			next(w, r)
			return
		}
		a.once(w, r, "person:"+p.Subject, values[0], command, next)
	}
}

// once does next once for caller's key. The key is written before the work
// begins; a second call with it gets the first one's answer, key-running
// while the first runs and key-broken-off where it broke off: it is never done
// again. A call that ends in a failure of portal-api or in a fault broke off:
// it too is answered key-broken-off, and what went wrong is for the log. The
// same key for another request is key-used. The key itself is the caller's text
// and stands in no log.
func (a *API) once(w http.ResponseWriter, r *http.Request, caller, key, command string, next http.HandlerFunc) {
	said := func(status int, code string) { writeJSON(w, status, refusing(status, code)) }
	if key == "" || len(key) > mostKey || !printable(key) {
		said(http.StatusBadRequest, "key")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mostAutomationBody))
	if err != nil {
		said(http.StatusBadRequest, "body")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	holder := rand.Text()
	state, kept, err := a.autos.TakeCommandKey(r.Context(), store.CommandKey{
		Caller: caller, Key: key, Command: command, Request: pass.RequestHash(r.Method, r.URL.RequestURI(), body),
	}, holder)
	if err != nil {
		log.Printf("command keys: the key of a call of %q by %q could not be taken: %v", command, caller, err)
		said(http.StatusServiceUnavailable, codeUnavailable)
		return
	}
	switch state {
	case store.KeyUsed:
		said(http.StatusConflict, "key-used")
		return
	case store.KeyRunning:
		said(http.StatusConflict, keyRunning)
		return
	case store.KeyBrokenOff:
		said(http.StatusInternalServerError, "key-broken-off")
		return
	case store.KeyAnswered:
		w.Header().Set("Content-Type", kept.ContentType)
		w.WriteHeader(kept.Status)
		_, _ = w.Write(kept.Body)
		return
	}

	// The work goes on where whoever asked for it leaves.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), mostKeyed)
	defer cancel()
	done := make(chan struct{})
	go a.beatCommandKey(ctx, caller, key, holder, done)
	held := &heldAnswer{header: http.Header{}}
	ended := carriedOut(next, held, r.WithContext(ctx))
	close(done)

	// What a fault or a failure left is not known: the key stays broken off.
	after, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer stop()
	if !ended || held.status() >= http.StatusInternalServerError {
		if err := a.autos.BreakCommandKey(after, caller, key, holder); err != nil {
			log.Printf("command keys: a call of %q by %q could not be marked as broken off: %v", command, caller, err)
		}
		if ended {
			log.Printf("command keys: a call of %q by %q ended with %d: %.1000q", command, caller, held.status(), held.body.String())
		}
		said(http.StatusInternalServerError, "key-broken-off")
		return
	} else if err := a.autos.AnswerCommandKey(after, caller, key, holder, store.KeyedAnswer{
		Status: held.status(), ContentType: held.header.Get("Content-Type"), Body: held.body.Bytes(),
	}); err != nil {
		log.Printf("command keys: the answer of a call of %q by %q could not be kept: %v", command, caller, err)
	}
	maps.Copy(w.Header(), held.header)
	w.WriteHeader(held.status())
	_, _ = w.Write(held.body.Bytes())
}

// beatCommandKey says until done is closed that the holder's work runs.
func (a *API) beatCommandKey(ctx context.Context, caller, key, holder string, done <-chan struct{}) {
	tick := time.NewTicker(keyBeatEach)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := a.autos.BeatCommandKey(ctx, caller, key, holder); err != nil {
				log.Printf("command keys: a running call by %q could not say that it still runs: %v", caller, err)
			}
		}
	}
}

// carriedOut runs next and says whether it ended on its own.
func carriedOut(next http.HandlerFunc, w http.ResponseWriter, r *http.Request) (ended bool) {
	defer func() {
		if fault := recover(); fault != nil {
			log.Printf("command keys: a call stopped on a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))
		}
	}()
	next(w, r)
	return true
}

// printable says that s holds no control character.
func printable(s string) bool {
	for _, c := range s {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}
