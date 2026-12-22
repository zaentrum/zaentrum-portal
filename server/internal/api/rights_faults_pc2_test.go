package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
)

// P.C2 where a change does not run through: a call fails, the request is
// given up, or another change holds the turn.

// interceptAll puts a stand-in in front of the fake Keycloak that sees every
// call of the admin API: answer says true where it answered it.
func (e *peopleEnv) interceptAll(answer func(w http.ResponseWriter, r *http.Request) bool) {
	e.t.Helper()
	admin := "/auth/admin/"
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, admin) && answer(w, r) {
			return
		}
		e.kc.Config.Handler.ServeHTTP(w, r)
	}))
	e.t.Cleanup(front.Close)
	e.api.people = peopleAt(e.kc, front.URL+"/auth")
}

// The calls of a change.
func isWrite(r *http.Request) bool {
	return r.Method == http.MethodPut && !strings.Contains(r.URL.Path, "/reset-password")
}
func isPassword(r *http.Request) bool {
	return strings.HasSuffix(r.URL.Path, "/reset-password")
}
func isRoleChange(r *http.Request) bool {
	return strings.HasSuffix(r.URL.Path, "/role-mappings/realm") && (r.Method == http.MethodPost || r.Method == http.MethodDelete)
}

// send is a request whose context the test holds.
func (e *peopleEnv) send(ctx context.Context, claims map[string]any, method, target string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequestWithContext(ctx, method, target, bytes.NewReader(raw))
	req.Header.Set("X-Forwarded-For", "192.0.2.10")
	if claims != nil {
		req.Header.Set("Authorization", "Bearer "+e.iss.Token(e.t, claims))
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// held keeps the first call that matches until release, then lets the
// identity provider carry it out, whether or not the caller still waits.
// reached is closed when the call is there, landed once it is carried out.
func (e *peopleEnv) held(match func(r *http.Request) bool) (reached, landed <-chan struct{}, release func()) {
	in, out, let := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var first, once sync.Once
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		mine := false
		if match(r) {
			first.Do(func() { mine = true })
		}
		if !mine {
			return false
		}
		body, _ := io.ReadAll(r.Body)
		close(in)
		<-let
		later := r.Clone(context.Background())
		later.Body = io.NopCloser(bytes.NewReader(body))
		e.kc.Config.Handler.ServeHTTP(w, later)
		close(out)
		return true
	})
	return in, out, func() { once.Do(func() { close(let) }) }
}

// within fails the test where c is not closed or sent on in time.
func within[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("waited in vain for %s", what)
		panic("unreachable")
	}
}

func inBackground(send func() *httptest.ResponseRecorder) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- send() }()
	return done
}

const (
	// allLimits are a user's limits, as the identity provider holds them.
	allLimits = `{"downloads":["false"],"libraries":["kids"],"max_height":["720"],"max_rating":["12"],"max_streams":["2"]}`
)

// newLimitedEnv is mia, a user with every limit.
func newLimitedEnv(t *testing.T) (*peopleEnv, string) {
	t.Helper()
	e := newPeopleEnv(t)
	id := e.kc.Add(kctest.Seed{ID: "user-mia", Username: "mia", FirstName: "Mia", MaxRating: "12", Roles: []string{kctest.UserRole},
		Attributes: map[string][]string{"libraries": {"kids"}, "downloads": {"false"}, "max_height": {"720"}, "max_streams": {"2"}}})
	return e, id
}

func (e *peopleEnv) attrs(id string) string {
	raw, _ := json.Marshal(e.kc.User(id)["attributes"])
	return string(raw)
}

func (e *peopleEnv) isAdmin(id string) bool {
	return slices.Contains(e.kc.RealmRoles(id), kctest.AdminRole)
}

// promotion makes an admin of a user and lifts every limit, as it must.
func promotion() map[string]any {
	return map[string]any{"role": "admin", "maxRating": nil, "libraries": nil, "downloads": true, "maxHeight": nil, "maxStreams": nil}
}

// A promotion that stops at any of its calls leaves no user without the
// limits they had, not for a moment, and says what the account is; sent
// again, it is made.
func TestPC2APromotionThatStopsKeepsTheLimits(t *testing.T) {
	fail := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusInternalServerError)
	}
	for name, c := range map[string]struct {
		// breaks answers a call, or leaves it to the identity provider.
		breaks func(e *peopleEnv, w http.ResponseWriter, r *http.Request, tried *bool) bool
		now    string
		admin  bool
	}{
		"the role is not granted": {func(_ *peopleEnv, w http.ResponseWriter, r *http.Request, _ *bool) bool {
			if !isRoleChange(r) {
				return false
			}
			fail(w)
			return true
		}, "Mia Sophie is a user with limits now", false},
		"the answer to the grant is lost": {func(e *peopleEnv, w http.ResponseWriter, r *http.Request, _ *bool) bool {
			if !isRoleChange(r) {
				return false
			}
			e.kc.Config.Handler.ServeHTTP(httptest.NewRecorder(), r)
			fail(w)
			return true
		}, "Mia Sophie is an admin with limits now", true},
		"the limits are not lifted": {func(e *peopleEnv, w http.ResponseWriter, r *http.Request, tried *bool) bool {
			// The second write of the account: the first takes the name.
			if !isWrite(r) {
				return false
			}
			if !*tried {
				*tried = true
				return false
			}
			fail(w)
			return true
		}, "Mia Sophie is an admin with limits now", true},
		"nothing is read after": {func(_ *peopleEnv, w http.ResponseWriter, r *http.Request, tried *bool) bool {
			switch {
			case isRoleChange(r):
				*tried = true
			case !*tried || r.Method != http.MethodGet:
				return false
			}
			fail(w)
			return true
		}, "what Mia Sophie is now could not be read", false},
	} {
		t.Run(name, func(t *testing.T) {
			e, id := newLimitedEnv(t)
			logged := captureLog(t)
			var mu sync.Mutex
			broken, tried := true, false
			e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
				mu.Lock()
				defer mu.Unlock()
				answered := broken && c.breaks(e, w, r, &tried)
				if !answered {
					e.kc.Config.Handler.ServeHTTP(w, r)
				}
				if !e.isAdmin(id) && e.attrs(id) != allLimits {
					t.Errorf("after %s %s a user holds %s", r.Method, r.URL.Path, e.attrs(id))
				}
				return true
			})
			body := promotion()
			body["displayName"] = "Mia Sophie"
			rec := e.patch(adminPortal, id, body)
			if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), c.now) {
				t.Errorf("%d %s, want 502 with %q", rec.Code, rec.Body, c.now)
			}
			if e.attrs(id) != allLimits || e.isAdmin(id) != c.admin {
				t.Errorf("the account: admin %v, %s", e.isAdmin(id), e.attrs(id))
			}
			said := logged.String()
			if !strings.Contains(said, "people: user-admin changed the account user-mia in part only, it is ") || strings.Contains(said, "Mia") {
				t.Errorf("the log: %s", said)
			}
			mu.Lock()
			broken = false
			mu.Unlock()
			if rec = e.patch(adminPortal, id, body); rec.Code != http.StatusOK || !e.isAdmin(id) || e.attrs(id) != `{}` {
				t.Errorf("sent again: %d %s, %s", rec.Code, rec.Body, e.attrs(id))
			}
		})
	}
}

// An admin who is made a user with limits keeps the role until the limits are
// there: where the role is not taken, or a limit is not kept, the answer says
// so.
func TestPC2ADemotionThatStops(t *testing.T) {
	body := map[string]any{"role": "user", "maxHeight": 720, "maxStreams": 2}
	newEnv := func(t *testing.T) (*peopleEnv, string) {
		e := newPeopleEnv(t)
		return e, e.kc.Add(kctest.Seed{ID: "user-lukas", Username: "lukas", FirstName: "Lukas", Roles: []string{kctest.AdminRole, kctest.UserRole}})
	}
	t.Run("the role is not taken", func(t *testing.T) {
		e, id := newEnv(t)
		e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
			if !isRoleChange(r) {
				return false
			}
			w.WriteHeader(http.StatusInternalServerError)
			return true
		})
		rec := e.patch(adminPortal, id, body)
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "Lukas is an admin with limits now") {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
		if !e.isAdmin(id) || e.attrs(id) != `{"max_height":["720"],"max_streams":["2"]}` {
			t.Errorf("the account: admin %v, %s", e.isAdmin(id), e.attrs(id))
		}
	})
	t.Run("a limit is not kept", func(t *testing.T) {
		e, id := newEnv(t)
		e.kc.UndeclaredRights = []string{"max_streams"}
		rec := e.patch(adminPortal, id, body)
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "Keycloak did not keep max_streams.") ||
			!strings.Contains(rec.Body.String(), "Lukas is an admin with limits now") {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
		if !e.isAdmin(id) {
			t.Error("the role went, and a limit sent with it is not there")
		}
	})
}

// A request given up between two calls of a change does not end it there.
func TestPC2ARequestGivenUpBetweenTheCalls(t *testing.T) {
	after := func(e *peopleEnv, match func(r *http.Request) bool, cancel func()) {
		e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
			if !match(r) {
				return false
			}
			rec := httptest.NewRecorder()
			e.kc.Config.Handler.ServeHTTP(rec, r)
			cancel()
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return true
		})
	}
	named := promotion()
	named["displayName"] = "Mia Sophie"
	for name, c := range map[string]struct {
		body  map[string]any
		match func(r *http.Request) bool
	}{
		"after the name is written": {named, isWrite},
		"after the role is granted": {promotion(), isRoleChange},
	} {
		t.Run(name, func(t *testing.T) {
			e, id := newLimitedEnv(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			after(e, c.match, cancel)
			rec := e.send(ctx, adminPortal, http.MethodPatch, "/api/portal/people/"+id, c.body)
			if rec.Code != http.StatusOK || !e.isAdmin(id) || e.attrs(id) != `{}` {
				t.Errorf("%d %s: admin %v, %s", rec.Code, rec.Body, e.isAdmin(id), e.attrs(id))
			}
		})
	}
	t.Run("after the limits of a demotion", func(t *testing.T) {
		e := newPeopleEnv(t)
		id := e.kc.Add(kctest.Seed{ID: "user-lukas", Username: "lukas", FirstName: "Lukas", Roles: []string{kctest.AdminRole, kctest.UserRole}})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		after(e, isWrite, cancel)
		rec := e.send(ctx, adminPortal, http.MethodPatch, "/api/portal/people/"+id, map[string]any{"role": "user", "maxStreams": 2})
		if rec.Code != http.StatusOK || e.isAdmin(id) || e.attrs(id) != `{"max_streams":["2"]}` {
			t.Errorf("%d %s: admin %v, %s", rec.Code, rec.Body, e.isAdmin(id), e.attrs(id))
		}
	})
	t.Run("after a switch off, the invite", func(t *testing.T) {
		e := newPeopleEnv(t)
		made := e.add(map[string]any{"username": "leo", "displayName": "Leo", "role": "user"})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		after(e, isWrite, cancel)
		e.send(ctx, adminPortal, http.MethodPatch, "/api/portal/people/"+made.Person.ID, map[string]any{"enabled": false})
		if e.invites.rows[0].RevokedAt == nil {
			t.Error("the invite of a person switched off stays open")
		}
	})
	for name, match := range map[string]func(r *http.Request) bool{
		"after an invited person's actions are cleared": isWrite,
		"after an invited person's password":            isPassword,
	} {
		t.Run(name, func(t *testing.T) {
			e := newPeopleEnv(t)
			made := e.add(map[string]any{"username": "leo", "displayName": "Leo", "role": "user"})
			e.kc.SetRequiredActions(made.Person.ID, "UPDATE_PASSWORD")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			after(e, match, cancel)
			path := "/api/portal/invites/" + made.Invite.Token
			rec := e.send(ctx, nil, http.MethodPost, path, map[string]any{"password": "a-long-enough-one"})
			if actions, _ := json.Marshal(e.kc.User(made.Person.ID)["requiredActions"]); rec.Code != http.StatusOK || string(actions) != `[]` {
				t.Errorf("%d %s: still asked %s", rec.Code, rec.Body, actions)
			}
			if rec := e.public("192.0.2.11", http.MethodPost, path, map[string]any{"password": "another-long-one"}); rec.Code != http.StatusNotFound {
				t.Errorf("the link again: %d %s", rec.Code, rec.Body)
			}
			if e.kc.Password(made.Person.ID) != "a-long-enough-one" {
				t.Error("the first password is not the one kept")
			}
		})
	}
}

// Accepting an invite, with each of its calls failing in turn, never leaves a
// password set and the invite open: either nothing is set and the link works
// again, or the password is set and the link is used.
func TestAnInviteWhoseAcceptanceStops(t *testing.T) {
	// accept fails the call number fail of an acceptance; -1 fails none.
	accept := func(fail int) (e *peopleEnv, id, path string, calls []string, rec *httptest.ResponseRecorder) {
		e = newPeopleEnv(t)
		made := e.add(map[string]any{"username": "leo", "displayName": "Leo", "role": "user"})
		id, path = made.Person.ID, "/api/portal/invites/"+made.Invite.Token
		var mu sync.Mutex
		counting := false
		e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
			mu.Lock()
			defer mu.Unlock()
			if !counting {
				return false
			}
			calls = append(calls, r.Method+" "+r.URL.Path)
			if len(calls)-1 != fail {
				return false
			}
			w.WriteHeader(http.StatusInternalServerError)
			return true
		})
		// The page's own read comes first: it learns what the client keeps,
		// a failure to learn it too, which would fail the next try as well.
		if rec := e.public("192.0.2.10", http.MethodGet, path, nil); rec.Code != http.StatusOK {
			t.Fatalf("the invite's page: %d %s", rec.Code, rec.Body)
		}
		mu.Lock()
		counting = true
		mu.Unlock()
		rec = e.public("192.0.2.10", http.MethodPost, path, map[string]any{"password": "a-long-enough-one"})
		mu.Lock()
		defer mu.Unlock()
		return e, id, path, slices.Clone(calls), rec
	}
	// The calls of an acceptance that nothing stops.
	_, _, _, all, rec := accept(-1)
	if rec.Code != http.StatusOK || !strings.HasSuffix(all[len(all)-1], "/reset-password") {
		t.Fatalf("%d %s: the password is not the last call of %q", rec.Code, rec.Body, all)
	}
	for i := range all {
		e, id, path, calls, rec := accept(i)
		call := calls[i] // reads side by side come in any order
		set, used := e.kc.Password(id) != "", e.invites.rows[0].UsedAt != nil
		if set != used || set != (rec.Code == http.StatusOK) {
			t.Errorf("call %d, %s, fails: %d %s, a password %v, the invite used %v", i, call, rec.Code, rec.Body, set, used)
		}
		if !strings.Contains(call, "/attack-detection/") && set {
			t.Errorf("call %d, %s, fails, and the password is set", i, call)
		}
		want := http.StatusOK
		if used {
			want = http.StatusNotFound
		}
		if rec := e.public("192.0.2.10", http.MethodPost, path, map[string]any{"password": "another-long-one"}); rec.Code != want {
			t.Errorf("the link again after call %d, %s: %d, want %d", i, call, rec.Code, want)
		}
	}
}

// A write still on its way when its request is given up holds the turn: the
// next change reads after it, and is not replaced by it.
func TestPC2AWriteStillOnItsWayHoldsTheTurn(t *testing.T) {
	e, id := newLimitedEnv(t)
	reached, landed, release := e.held(isWrite)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := inBackground(func() *httptest.ResponseRecorder {
		return e.send(ctx, adminPortal, http.MethodPatch, "/api/portal/people/"+id, map[string]any{"maxStreams": 3})
	})
	within(t, reached, "the first write")
	cancel()
	next := inBackground(func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, map[string]any{"maxHeight": 480}) })
	var done *httptest.ResponseRecorder
	select {
	case done = <-next:
		t.Errorf("the next change ran while a write was on its way: %d %s", done.Code, done.Body)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	within(t, landed, "the held write to land")
	within(t, first, "the first change")
	if done == nil {
		done = within(t, next, "the next change")
	}
	if got := e.attrs(id); done.Code != http.StatusOK || !strings.Contains(got, `"max_height":["480"]`) || !strings.Contains(got, `"max_streams":["3"]`) {
		t.Errorf("%d: %s, want both changes", done.Code, got)
	}
}

// The same of a deletion.
func TestPC2ADeletionStillOnItsWayHoldsTheTurn(t *testing.T) {
	e, id := newLimitedEnv(t)
	reached, _, release := e.held(func(r *http.Request) bool { return r.Method == http.MethodDelete })
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := inBackground(func() *httptest.ResponseRecorder {
		return e.send(ctx, adminPortal, http.MethodDelete, "/api/portal/people/"+id, nil)
	})
	within(t, reached, "the deletion")
	cancel()
	next := inBackground(func() *httptest.ResponseRecorder {
		return e.patch(adminPortal, e.admin, map[string]any{"displayName": "Anne"})
	})
	select {
	case rec := <-next:
		t.Errorf("the next change ran while a deletion was on its way: %d", rec.Code)
		next = nil
	case <-time.After(300 * time.Millisecond):
	}
	release()
	if rec := within(t, first, "the deletion"); rec.Code != http.StatusOK || e.kc.User(id) != nil {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if next != nil {
		within(t, next, "the next change")
	}
}

// A change waits only so long for the one before, and says to try again; an
// invite answered so sets nothing and stays open.
func TestPC2AnotherChangeHoldsTheTurnTooLong(t *testing.T) {
	wait := people.LockWait
	people.LockWait = 100 * time.Millisecond
	t.Cleanup(func() { people.LockWait = wait })
	e, id := newLimitedEnv(t)
	made := e.add(map[string]any{"username": "leo", "displayName": "Leo", "role": "user"})
	reached, _, release := e.held(isWrite)
	defer release()
	first := inBackground(func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, map[string]any{"maxStreams": 3}) })
	within(t, reached, "the first write")

	logged := captureLog(t)
	rec := within(t, inBackground(func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, map[string]any{"maxHeight": 480}) }), "an answer to the second change")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Try again") || rec.Header().Get("Retry-After") == "" {
		t.Errorf("a change: %d %s", rec.Code, rec.Body)
	}
	if want := `people: user-admin did not change the account "user-mia": another change of an account is still running`; !strings.Contains(logged.String(), want) {
		t.Errorf("the log: %s", logged)
	}
	accept := func() *httptest.ResponseRecorder {
		return e.public("192.0.2.10", http.MethodPost, "/api/portal/invites/"+made.Invite.Token, map[string]any{"password": "a-long-enough-one"})
	}
	rec = within(t, inBackground(accept), "an answer to the invite")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Try again") {
		t.Errorf("an invite: %d %s", rec.Code, rec.Body)
	}
	if e.kc.Password(made.Person.ID) != "" || e.invites.rows[0].UsedAt != nil {
		t.Errorf("an invite that was not taken: a password %v, used %v", e.kc.Password(made.Person.ID) != "", e.invites.rows[0].UsedAt)
	}
	release()
	within(t, first, "the first change")
	if rec = accept(); rec.Code != http.StatusOK || e.kc.Password(made.Person.ID) == "" {
		t.Errorf("the invite after: %d %s", rec.Code, rec.Body)
	}
}

// A write that is never answered ends by the change's own deadline, and the
// next change takes its turn.
func TestPC2AWriteHasADeadline(t *testing.T) {
	limit := people.WriteTimeout
	people.WriteTimeout = 200 * time.Millisecond
	t.Cleanup(func() { people.WriteTimeout = limit })
	e, id := newLimitedEnv(t)
	_, _, release := e.held(isWrite)
	defer release()
	body := map[string]any{"maxStreams": 3}
	rec := within(t, inBackground(func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, body) }), "the change to end")
	if rec.Code != http.StatusBadGateway {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if rec = e.patch(adminPortal, id, body); rec.Code != http.StatusOK {
		t.Errorf("the next: %d %s", rec.Code, rec.Body)
	}
}

// A change that stops part way goes by the id the identity provider answered,
// however the path spells it: the invite of who was switched off closes, and
// the log names the account so.
func TestPC2AStoppedChangeByAnotherSpelling(t *testing.T) {
	e := newPeopleEnv(t)
	made := e.add(map[string]any{"username": "leo", "displayName": "Leo", "role": "user"})
	e.kc.CaseInsensitiveIDs = true
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if !isRoleChange(r) {
			return false
		}
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})
	logged := captureLog(t)
	rec := e.patch(adminPortal, strings.ToUpper(made.Person.ID), map[string]any{"role": "admin", "enabled": false})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if e.invites.rows[0].RevokedAt == nil {
		t.Error("the invite of a person switched off stays open")
	}
	if !strings.Contains(logged.String(), "changed the account "+made.Person.ID+" in part only") {
		t.Errorf("the log: %s", logged)
	}
}

// Adding, inviting, an accepted invite and a deletion are logged by the ids of
// the account and of who asked, without a username, where they fail too.
func TestPC2TheLogNamesAccountsByID(t *testing.T) {
	e := newPeopleEnv(t)
	logged := captureLog(t)
	made := e.add(map[string]any{"username": "leopold", "displayName": "Leopold", "role": "user"})
	id := made.Person.ID
	again := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+id+"/invite", nil)
	link := decodeAs[inviteLink](t, again)
	if rec := e.public("192.0.2.10", http.MethodPost, "/api/portal/invites/"+link.Token, map[string]any{"password": "a-long-enough-one"}); rec.Code != http.StatusOK {
		t.Fatalf("the invite: %d %s", rec.Code, rec.Body)
	}
	e.chino.status = http.StatusInternalServerError
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+id, nil); rec.Code != http.StatusBadGateway {
		t.Fatalf("the deletion without the data's: %d %s", rec.Code, rec.Body)
	}
	e.chino.status = http.StatusOK
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+id, nil); rec.Code != http.StatusOK {
		t.Fatalf("the deletion: %d %s", rec.Code, rec.Body)
	}
	// An account half made that can't be removed again.
	e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
		if !isRoleChange(r) && r.Method != http.MethodDelete {
			return false
		}
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/people", map[string]any{"username": "leopoldine", "displayName": "Leopoldine", "role": "user"}); rec.Code != http.StatusBadGateway {
		t.Fatalf("an account half made: %d %s", rec.Code, rec.Body)
	}
	said := logged.String()
	for _, want := range []string{
		"people: user-admin added the account " + id + " (user)",
		"people: user-admin invited the account " + id + " again",
		"people: the account " + id + " chose a password with their invite",
		"people: chino-api did not delete the data of the account " + id,
		"people: user-admin deleted the account " + id + " (chino's data: deleted)",
		"could not be removed again",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q in the log: %s", want, said)
		}
	}
	if strings.Contains(strings.ToLower(said), "leopold") || strings.Contains(said, "people: admin ") {
		t.Errorf("a username in the log: %s", said)
	}
}

// Where people are not changed here, a change asked is in the log too; an
// invite that stays open is named by its account.
func TestPC2TheLogOfWhatDidNotHappen(t *testing.T) {
	e, id := newLimitedEnv(t)
	e.invites.revokeErr = errors.New("the database is away")
	logged := captureLog(t)
	if rec := e.patch(adminPortal, id, map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if said := logged.String(); !strings.Contains(said, "people: the invites of the account user-mia stay open: the database is away") || strings.Contains(said, "of mia") {
		t.Errorf("the log: %s", said)
	}
	e.api.people = nil
	logged.Reset()
	if rec := e.patch(adminPortal, id, map[string]any{"enabled": true}); rec.Code != http.StatusConflict {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if want := `people: user-admin did not change the account "user-mia": people are not changed here: external`; !strings.Contains(logged.String(), want) {
		t.Errorf("the log: %s", logged)
	}
}
