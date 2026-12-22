package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// fakeCodes is the accounts whose code is to be cleared, in memory, with the
// store's rules (TestCodes… there).
type fakeCodes struct {
	mu     sync.Mutex
	rows   map[string]model.CodeToClear
	held   map[string]bool
	claims int
	err    error
	// turn orders the ids for the next claim, as claimed_until does in the
	// store: the one released last comes last. turns counts the releases.
	turn  map[string]int
	turns int
	// ends are the limits the tries were ended under.
	ends []time.Time
}

func newFakeCodes() *fakeCodes {
	return &fakeCodes{rows: map[string]model.CodeToClear{}, held: map[string]bool{}, turn: map[string]int{}}
}

func (f *fakeCodes) OpenCode(_ context.Context, id string) (model.CodeToClear, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return model.CodeToClear{}, f.err
	}
	f.rows[id], f.held[id] = model.CodeToClear{AccountID: id, OpenedAt: time.Now()}, true
	return f.rows[id], nil
}

func (f *fakeCodes) ClaimCodes(_ context.Context, limit int) ([]model.CodeToClear, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claims++
	var out []model.CodeToClear
	for id, c := range f.rows {
		if !f.held[id] {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b model.CodeToClear) int {
		return cmp.Or(cmp.Compare(f.turn[a.AccountID], f.turn[b.AccountID]), strings.Compare(a.AccountID, b.AccountID))
	})
	out = out[:min(limit, len(out))]
	for _, c := range out {
		f.held[c.AccountID] = true
	}
	return out, f.err
}

func (f *fakeCodes) ReleaseCode(ctx context.Context, c model.CodeToClear) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.end(ctx)
	if f.rows[c.AccountID] == c {
		f.turns++
		f.held[c.AccountID], f.turn[c.AccountID] = false, f.turns
	}
	return f.err
}

// end keeps the limit a try was ended under.
func (f *fakeCodes) end(ctx context.Context) {
	by, _ := ctx.Deadline()
	f.ends = append(f.ends, by)
}

func (f *fakeCodes) ended() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ends)
}

func (f *fakeCodes) CloseCode(ctx context.Context, c model.CodeToClear) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.end(ctx)
	if f.rows[c.AccountID] == c {
		delete(f.rows, c.AccountID)
		delete(f.held, c.AccountID)
	}
	return f.err
}

// left puts an id there as a portal-api stopped at opened leaves it.
func (f *fakeCodes) left(id string, opened time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[id], f.held[id] = model.CodeToClear{AccountID: id, OpenedAt: opened}, false
}

func (f *fakeCodes) open() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for id := range f.rows {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func (f *fakeCodes) claimed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.claims
}

// annaPortal is an admin who isn't the one who deletes.
var annaPortal = authtest.Person("zaentrum-web", "anna", "zaentrum-admin", "zaentrum-user")

func (e *lockEnv) codes() *fakeCodes { return e.api.codes.(*fakeCodes) }

// as sends a request with a bearer of claims, and answers both; what runs
// beside the request has not ended.
func (e *lockEnv) as(claims map[string]any, method, path string, body string) (*httptest.ResponseRecorder, string) {
	e.t.Helper()
	req := httptest.NewRequest(method, "/api/portal"+path, strings.NewReader(body))
	bearer := "Bearer " + e.iss.Token(e.t, claims)
	req.Header.Set("Authorization", bearer)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec, bearer
}

// deleteMia is the admin deleting Mia, to the end of what runs beside it.
func (e *lockEnv) deleteMia(status int) (bearer string) {
	e.t.Helper()
	rec, bearer := e.as(adminPortal, http.MethodDelete, "/people/"+e.mia, "")
	if rec.Code != status {
		e.t.Fatalf("the deletion: %d %s, want %d", rec.Code, rec.Body, status)
	}
	e.api.codeRuns.Wait()
	return bearer
}

// opens is Anna opening the people, to the end of what runs beside it.
func (e *lockEnv) opens() (bearer string) {
	e.t.Helper()
	rec, bearer := e.as(annaPortal, http.MethodGet, "/people", "")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("the list: %d %s", rec.Code, rec.Body)
	}
	e.api.codeRuns.Wait()
	return bearer
}

// cleared checks that chino-api was asked, of all it was asked, to clear the
// code of id once, last, with bearer and no other credential.
func (e *lockEnv) cleared(id, bearer string) {
	e.t.Helper()
	calls := e.lock.seen()
	if len(calls) == 0 {
		e.t.Fatal("chino-api was not asked")
	}
	c := calls[len(calls)-1]
	if c.method != http.MethodDelete || c.path != lockPrefix+id+"/lock" {
		e.t.Errorf("chino-api was asked %s %s", c.method, c.path)
	}
	if c.header.Get("Authorization") != bearer || c.header.Get(chino.DeletionHeader) != "" {
		e.t.Errorf("chino-api was not asked with the admin's bearer alone: %v", c.header)
	}
	if e.lock.hasCode(id) {
		e.t.Error("the code stays")
	}
	if open := e.codes().open(); len(open) != 0 {
		e.t.Errorf("still open: %v", open)
	}
}

// chinoWith has answer stand in for chino-api's lock route, and answers how
// often each account was named.
func (e *lockEnv) chinoWith(answer func(w http.ResponseWriter, sub string)) func(sub string) int {
	e.t.Helper()
	var mu sync.Mutex
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, lockPrefix), "/lock")
		mu.Lock()
		asked[sub]++
		mu.Unlock()
		answer(w, sub)
	}))
	e.t.Cleanup(srv.Close)
	e.t.Cleanup(e.api.codeRuns.Wait)
	e.api.lock = chino.NewLock(srv.URL)
	return func(sub string) int {
		mu.Lock()
		defer mu.Unlock()
		return asked[sub]
	}
}

// #82: once the identity provider has deleted the account, chino-api is asked
// to clear its code, with the sign-in of the admin who deletes; the id is
// open before the account goes, and closed after.
func TestADeletedPersonsCodeGoes(t *testing.T) {
	e := newLockEnv(t)
	logged := captureLog(t)
	e.lock.setCode(e.mia, time.Now())
	var openThen []string
	var askedThen int
	e.interceptAccountCalls(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodDelete {
			openThen, askedThen = e.codes().open(), len(e.lock.seen())
		}
		return false
	})
	bearer := e.deleteMia(http.StatusOK)
	if !slices.Equal(openThen, []string{e.mia}) || askedThen != 0 {
		t.Errorf("as the account went: open %v, chino-api asked %d times", openThen, askedThen)
	}
	if e.kc.User(e.mia) != nil {
		t.Fatal("the account stays")
	}
	e.cleared(e.mia, bearer)
	if n := len(e.lock.seen()); n != 1 {
		t.Errorf("chino-api was asked %d times", n)
	}
	if !strings.Contains(logged.String(), "people: chino-api cleared the code of the deleted account "+e.mia) {
		t.Errorf("the log: %s", logged)
	}
}

// #82: where chino-api does not clear the code, the deletion is done all the
// same and the log says so; the id stays open, and the next admin who opens
// or changes people clears it with a sign-in of their own.
func TestACodeChinoAPIDidNotClearIsTriedAgain(t *testing.T) {
	for name, away := range map[string]func(e *lockEnv){
		"no answer": func(e *lockEnv) {
			gone := httptest.NewServer(http.NotFoundHandler())
			gone.Close()
			e.api.lock = chino.NewLock(gone.URL)
		},
		"fails":   func(e *lockEnv) { e.lock.answer(http.StatusServiceUnavailable, "") },
		"refuses": func(e *lockEnv) { e.lock.answer(http.StatusForbidden, "") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			logged := captureLog(t)
			e.lock.setCode(e.mia, time.Now())
			away(e)
			e.deleteMia(http.StatusOK)
			if open := e.codes().open(); !slices.Equal(open, []string{e.mia}) || !e.lock.hasCode(e.mia) {
				t.Fatalf("open: %v", open)
			}
			if !strings.Contains(logged.String(), "did not clear the code of the deleted account "+e.mia) {
				t.Errorf("the log: %s", logged)
			}
			e.api.lock = chino.NewLock(e.lock.URL)
			e.lock.answer(0, "")
			// Past any pause a run beside the deletion began.
			e.later(2 * time.Minute)
			e.cleared(e.mia, e.opens())
		})
	}
	for _, rt := range []struct{ method, path, body string }{
		{http.MethodGet, "/people/user-admin", ""},
		{http.MethodPost, "/people", `{"username":"leo","displayName":"Leo"}`},
		{http.MethodPatch, "/people/user-admin", `{"displayName":"Anna"}`},
	} {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			e := newLockEnv(t)
			e.codes().left("user-gone", time.Now())
			e.lock.setCode("user-gone", time.Now())
			// Not with the sign-in of one who is no admin.
			if rec, _ := e.as(viewerPortal, rt.method, rt.path, rt.body); rec.Code != http.StatusForbidden {
				t.Fatalf("a viewer: %d", rec.Code)
			}
			e.api.codeRuns.Wait()
			if n := len(e.lock.seen()); n != 0 {
				t.Fatalf("chino-api was asked with a viewer's sign-in %d times", n)
			}
			if rec, _ := e.as(annaPortal, rt.method, rt.path, rt.body); rec.Code/100 != 2 {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			e.api.codeRuns.Wait()
			if e.lock.hasCode("user-gone") || len(e.codes().open()) != 0 {
				t.Error("the code stays")
			}
		})
	}
}

// #82: a portal-api stopped after the account's deletion leaves the id; the
// one after it clears the code.
func TestACodeLeftOverARestartIsCleared(t *testing.T) {
	e := newLockEnv(t)
	e.lock.setCode("user-gone", time.Now())
	e.codes().left("user-gone", time.Now().Add(-24*time.Hour))
	e.cleared("user-gone", e.opens())
}

// #82: an account whose deletion failed keeps its code: chino-api is never
// asked, and the id is dropped once the deletion can't be running any more.
// Where the account went although its deletion was answered with a failure,
// the code goes.
func TestAFailedDeletionKeepsTheCode(t *testing.T) {
	e := newLockEnv(t)
	e.lock.setCode(e.mia, time.Now())
	e.failAccountDeletions(http.StatusInternalServerError)
	e.deleteMia(http.StatusBadGateway)
	if len(e.chino.undos()) != 1 {
		t.Error("the deletion of the data was not undone")
	}
	e.codes().left(e.mia, time.Now())
	e.opens()
	if open := e.codes().open(); !slices.Equal(open, []string{e.mia}) {
		t.Errorf("a deletion that may still run: open %v", open)
	}
	e.api.now = func() time.Time { return time.Now().Add(deletionEnds + time.Minute) }
	e.opens()
	if open := e.codes().open(); len(open) != 0 {
		t.Errorf("a deletion that ended: open %v", open)
	}
	if n := len(e.lock.seen()); n != 0 || !e.lock.hasCode(e.mia) {
		t.Errorf("chino-api was asked %d times for an account that stays", n)
	}

	t.Run("answered as failed", func(t *testing.T) {
		e := newLockEnv(t)
		e.lock.setCode(e.mia, time.Now())
		e.interceptAccountDeletions(func(w http.ResponseWriter, r *http.Request) {
			e.kc.Config.Handler.ServeHTTP(httptest.NewRecorder(), r)
			w.WriteHeader(http.StatusInternalServerError)
		})
		e.deleteMia(http.StatusBadGateway)
		if e.kc.User(e.mia) != nil {
			t.Fatal("the account stays")
		}
		// The claim of the deletion ends by itself in the store.
		e.codes().left(e.mia, time.Now())
		e.cleared(e.mia, e.opens())
	})
}

// #82: an account the identity provider has again is never named to
// chino-api, and one it does not tell of is not either.
func TestAnAccountThatIsThereIsNeverNamed(t *testing.T) {
	e := newLockEnv(t)
	e.lock.setCode(e.mia, time.Now())
	e.codes().left(e.mia, time.Now().Add(-time.Hour))
	e.opens()
	if n := len(e.lock.seen()); n != 0 || !e.lock.hasCode(e.mia) {
		t.Errorf("chino-api was asked %d times", n)
	}
	if open := e.codes().open(); len(open) != 0 {
		t.Errorf("open: %v", open)
	}

	e.codes().left("user-gone", time.Now().Add(-time.Hour))
	e.interceptAccountCalls(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/user-gone") {
			return false
		}
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})
	e.opens()
	if n := len(e.lock.seen()); n != 0 {
		t.Errorf("chino-api was asked %d times while the identity provider did not tell", n)
	}
	if open := e.codes().open(); !slices.Equal(open, []string{"user-gone"}) {
		t.Errorf("open: %v", open)
	}
}

// #82: neither the list nor a deletion waits for chino-api, and of admins at
// the same moment one asks it.
func TestNoAdminWaitsForChinoAPIAndOneAsks(t *testing.T) {
	e := newLockEnv(t)
	e.codes().left("user-gone", time.Now())
	asked, release := make(chan string, 8), make(chan struct{})
	named := e.chinoWith(func(w http.ResponseWriter, sub string) {
		asked <- sub
		<-release
		w.WriteHeader(http.StatusNoContent)
	})
	letGo := sync.OnceFunc(func() { close(release) })
	defer letGo()
	isAsked := func(of string) {
		t.Helper()
		select {
		case <-asked:
		case <-time.After(10 * time.Second):
			t.Fatalf("chino-api was not asked of %s", of)
		}
	}
	if rec, _ := e.as(annaPortal, http.MethodGet, "/people", ""); rec.Code != http.StatusOK {
		t.Fatalf("the list: %d", rec.Code)
	}
	isAsked("the one left")
	// chino-api holds the first call: every answer below comes all the same.
	for i := 0; i < 4; i++ {
		if rec, _ := e.as(adminPortal, http.MethodGet, "/people", ""); rec.Code != http.StatusOK {
			t.Fatalf("the list: %d", rec.Code)
		}
	}
	if rec, _ := e.as(adminPortal, http.MethodDelete, "/people/"+e.mia, ""); rec.Code != http.StatusOK {
		t.Fatalf("the deletion: %d %s", rec.Code, rec.Body)
	}
	for end := time.Now().Add(10 * time.Second); e.codes().claimed() < 6; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the runs did not start")
		}
	}
	isAsked("the one deleted")
	letGo()
	e.api.codeRuns.Wait()
	if named("user-gone") != 1 || named(e.mia) != 1 {
		t.Errorf("chino-api was asked %d times for the one, %d for the other", named("user-gone"), named(e.mia))
	}
	if open := e.codes().open(); len(open) != 0 {
		t.Errorf("open: %v", open)
	}
}

// #82: one account chino-api fails for holds up no other.
func TestOneCodeThatStaysHoldsUpNoOther(t *testing.T) {
	e := newLockEnv(t)
	e.codes().left("user-a", time.Now())
	e.codes().left("user-b", time.Now())
	named := e.chinoWith(func(w http.ResponseWriter, sub string) {
		if sub == "user-a" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	e.opens()
	if open := e.codes().open(); !slices.Equal(open, []string{"user-a"}) || named("user-b") != 1 {
		t.Errorf("open: %v, chino-api asked %d times for the other", open, named("user-b"))
	}
	e.opens()
	if named("user-a") != 2 {
		t.Errorf("asked %d times for the one that stays", named("user-a"))
	}
}

// #82: a chino-api from before the account lock has no such route and keeps
// no codes: it is asked once, and the deletion is as ever.
func TestAnOlderChinoAPIIsAskedOnce(t *testing.T) {
	e := newLockEnv(t)
	e.lock.answer(http.StatusNotFound, "404 page not found")
	e.deleteMia(http.StatusOK)
	e.opens()
	if n := len(e.lock.seen()); n != 1 {
		t.Errorf("asked %d times", n)
	}
	if open := e.codes().open(); len(open) != 0 {
		t.Errorf("open: %v", open)
	}
}

// #82: without chino-api's address nothing is called or kept; with an outside
// identity provider, which can't be asked, nothing is called.
func TestNoCodeIsClearedWhereNothingIsSetUp(t *testing.T) {
	e := newLockEnv(t)
	e.api.lock = nil
	e.deleteMia(http.StatusOK)
	e.opens()
	if n := len(e.lock.seen()); n != 0 || len(e.codes().open()) != 0 || e.codes().claimed() != 0 {
		t.Errorf("without chino-api: asked %d times, open %v", n, e.codes().open())
	}

	e = newLockEnv(t)
	e.codes().left("user-gone", time.Now())
	e.api.people = nil
	e.opens()
	if n := len(e.lock.seen()); n != 0 || len(e.codes().open()) != 1 {
		t.Errorf("with an outside identity provider: asked %d times, open %v", n, e.codes().open())
	}
}

// #82: a person's own deletion opens nothing: chino-api, which asks for it,
// deletes the code itself.
func TestAPersonsOwnDeletionOpensNoCode(t *testing.T) {
	e := newLockEnv(t)
	req := httptest.NewRequest(http.MethodDelete, "/api/portal/me", nil)
	req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, miaMedia))
	req.Header.Set(chino.DeletionHeader, deletionToken)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	e.api.codeRuns.Wait()
	if rec.Code != http.StatusNoContent || e.kc.User(e.mia) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if n := len(e.lock.seen()); n != 0 || len(e.codes().open()) != 0 {
		t.Errorf("asked %d times, open %v", n, e.codes().open())
	}
}

// #82: a store that takes no id stops neither the deletion nor the call, and
// a fault beside the request ends no portal-api.
func TestACodeGoesWithoutTheStore(t *testing.T) {
	e := newLockEnv(t)
	logged := captureLog(t)
	e.lock.setCode(e.mia, time.Now())
	e.codes().err = errors.New("the database is away")
	e.cleared(e.mia, e.deleteMia(http.StatusOK))
	if want := fmt.Sprintf("the account %s is not kept as one whose code is to be cleared: the database is away", e.mia); !strings.Contains(logged.String(), want) {
		t.Errorf("the log: %s", logged)
	}
	e.api.codes = nil
	e.opens()
	if !strings.Contains(logged.String(), "stopped on a fault") {
		t.Errorf("the log: %s", logged)
	}
}
