package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// later puts portal-api's clock d ahead.
func (e *lockEnv) later(d time.Duration) {
	e.api.now = func() time.Time { return time.Now().Add(d) }
}

// #82: an id chino-api fails for in a way that stops the run goes to the back:
// the next run tries the others first.
func TestAnIDThatStopsARunHoldsUpNoOther(t *testing.T) {
	for name, fail := range map[string]func(w http.ResponseWriter){
		"503":       func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) },
		"no answer": func(http.ResponseWriter) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			e.codes().left("user-a", time.Now())
			e.codes().left("user-b", time.Now())
			named := e.chinoWith(func(w http.ResponseWriter, sub string) {
				if sub == "user-a" {
					fail(w)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			})
			e.opens()
			e.later(2 * time.Minute)
			e.opens()
			if open := e.codes().open(); !slices.Equal(open, []string{"user-a"}) || named("user-b") != 1 {
				t.Errorf("open: %v, chino-api asked %d times for the other", open, named("user-b"))
			}
		})
	}
}

// #82: where the identity provider fails for one account, the run goes on to
// the next.
func TestAnAccountTheProviderFailsForHoldsUpNoOther(t *testing.T) {
	e := newLockEnv(t)
	e.codes().left("user-a", time.Now())
	e.codes().left("user-b", time.Now())
	e.lock.setCode("user-b", time.Now())
	e.interceptAccountCalls(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/user-a") {
			return false
		}
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})
	e.opens()
	if open := e.codes().open(); !slices.Equal(open, []string{"user-a"}) || e.lock.hasCode("user-b") {
		t.Errorf("open: %v", open)
	}
}

// #82: a chino-api that answers 503 is asked once by a run, which says so once;
// the next run that asks is one a minute later, and asks of the next account.
func TestAChinoAPIThatIsAwayIsAskedOnceAMinute(t *testing.T) {
	e := newLockEnv(t)
	for _, id := range []string{"user-a", "user-b", "user-c"} {
		e.codes().left(id, time.Now())
	}
	e.lock.answer(http.StatusServiceUnavailable, "")
	logged := captureLog(t)
	for range 3 {
		e.opens()
	}
	// Of the lines about a code, as the list logs lines of its own.
	if n, said := len(e.lock.seen()), strings.Count(logged.String(), "code of the deleted account"); n != 1 || said != 1 {
		t.Fatalf("chino-api was asked %d times, the log says %d times of a code: %s", n, said, logged)
	}
	e.later(time.Minute + time.Second)
	e.opens()
	calls := e.lock.seen()
	if len(calls) != 2 || calls[0].path == calls[1].path {
		t.Errorf("a minute later: %d calls, the last of %s", len(calls), calls[len(calls)-1].path)
	}
}

// #82: all of a run's tries are ended within one limit, so that the run ends
// while it still holds what it claimed (45 s in the store).
func TestARunEndsWithinItsClaim(t *testing.T) {
	e := newLockEnv(t)
	for _, id := range []string{"user-a", "user-b", "user-c"} {
		e.codes().left(id, time.Now())
	}
	e.lock.answer(http.StatusInternalServerError, "")
	start := time.Now()
	e.opens()
	ends := e.codes().ended()
	if len(ends) != 3 {
		t.Fatalf("%d tries ended", len(ends))
	}
	for _, by := range ends {
		if !by.Equal(ends[0]) || by.After(start.Add(codesTimeout+cleanupTimeout+time.Second)) {
			t.Errorf("a limit of its own: %v after the run began", by.Sub(start))
		}
	}
}
