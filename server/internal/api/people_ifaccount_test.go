package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
)

// otherMiaID is the account that has the username mia once Mia's is gone.
const otherMiaID = "user-mia-2"

// theChanges are the commands that change one person, each as zae sends it for
// mia.
var theChanges = []struct {
	command, method, path string
	body                  any
}{
	{"people set", http.MethodPatch, byMia, map[string]any{"displayName": "Mia Urban", "enabled": false}},
	{"people invite", http.MethodPost, byMia + "/invite", map[string]any{"send": true}},
	{"people remove", http.MethodDelete, byMia, nil},
	{"people clear-code", http.MethodDelete, byMia + "/lock", nil},
	{"people remove-second-factor", http.MethodDelete, byMia + "/second-factor", nil},
}

// movedEnv is lockEnv with mail that goes out, in which Mia's username can
// move: her account is deleted, and another person gets the username, with a
// code, a second factor, an address and an open invite.
type movedEnv struct {
	*lockEnv
	smtp *mailtest.Server
}

func newMovedEnv(t *testing.T) *movedEnv {
	t.Helper()
	m := newInviteEnv(t, mailtest.Options{})
	e := &peopleEnv{tokenEnv: m.tokenEnv, kc: m.kc, invites: m.api.invites.(*fakeInvites), chino: newFakeChino(t)}
	lock := newFakeLock(t)
	e.api.chino = chino.New(e.chino.URL, deletionToken)
	e.api.lock = chino.NewLock(lock.URL)
	e.api.codes = newFakeCodes()
	t.Cleanup(e.api.codeRuns.Wait)
	e.kc.Add(kctest.Seed{ID: miaID, Username: "mia", FirstName: "Mia", Roles: []string{kctest.UserRole}})
	return &movedEnv{lockEnv: &lockEnv{peopleEnv: e, lock: lock, mia: miaID}, smtp: m.smtp}
}

// move gives Mia's username to another account.
func (e *movedEnv) move() {
	e.t.Helper()
	if rec := e.do(adminPortal, http.MethodDelete, "/api/portal/people/"+miaID, nil); rec.Code != http.StatusOK {
		e.t.Fatalf("Mia deleted: %d %s", rec.Code, rec.Body)
	}
	e.api.codeRuns.Wait()
	e.kc.Add(kctest.Seed{ID: otherMiaID, Username: "mia", FirstName: "Mia", LastName: "Berg", Email: "mia@example.org", Roles: []string{kctest.UserRole}})
	e.kc.AddCredential(otherMiaID, "otp")
	e.lock.setCode(otherMiaID, time.Now())
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/people/"+otherMiaID+"/invite", nil); rec.Code != http.StatusCreated {
		e.t.Fatalf("the other's invite: %d %s", rec.Code, rec.Body)
	}
}

// kept is all a change could touch: the account, its credentials, its code,
// its invites, and the calls and mails that went out.
func (e *movedEnv) kept() map[string]any {
	e.t.Helper()
	e.api.codeRuns.Wait()
	e.invites.mu.Lock()
	invites := slices.Clone(e.invites.rows)
	e.invites.mu.Unlock()
	e.chino.mu.Lock()
	deletions := len(e.chino.calls)
	e.chino.mu.Unlock()
	var writes []string
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		writes = append(writes, e.kc.CallsMatching(method+" ")...)
	}
	return map[string]any{
		"account": e.kc.User(otherMiaID), "credentials": e.kc.CredentialTypes(otherMiaID), "code": e.lock.hasCode(otherMiaID),
		"invites": invites, "data deletions": deletions, "clearings": len(e.lock.clears()),
		"writes": writes, "mails": len(e.smtp.Mails()),
	}
}

// The username moves to another account between the question of a command and
// its change: the change is refused, and nothing of the other account is
// touched.
func TestAChangeIsNotMadeToTheAccountThatHasTheUsernameNow(t *testing.T) {
	for _, c := range theChanges {
		t.Run(c.command, func(t *testing.T) {
			e := newMovedEnv(t)
			// The question reads the person, and with them the id.
			asked := decodeAs[personDoc](t, e.do(adminCLI, http.MethodGet, byMia, nil)).ID
			e.move()
			before := e.kept()
			said := captureLog(t)
			rec := e.do(adminCLI, c.method, c.path+"?ifAccount="+url.QueryEscape(asked), c.body)
			var got refusal
			_ = json.Unmarshal(rec.Body.Bytes(), &got)
			if asked != miaID || rec.Code != http.StatusConflict || got.Error != "account_changed" ||
				got.Message != "This is another account than the one the change was meant for. Nothing was changed." {
				t.Errorf("asked about %q: %d %s, want 409 account_changed", asked, rec.Code, rec.Body)
			}
			if after := e.kept(); !reflect.DeepEqual(before, after) {
				t.Errorf("something changed:\n%v\n%v", before, after)
			}
			// No username, and not the id that was sent.
			if strings.Contains(said.String(), "username:mia") || strings.Contains(said.String(), `"`+miaID+`"`) {
				t.Errorf("logged: %s", said)
			}

			// Without it the username alone decides, as the page and an older
			// zae send it.
			if rec := e.do(adminCLI, c.method, c.path, c.body); rec.Code/100 != 2 {
				t.Errorf("without ifAccount: %d %s", rec.Code, rec.Body)
			}
			if after := e.kept(); reflect.DeepEqual(before, after) {
				t.Error("without ifAccount the change is made")
			}
		})
	}
}

// The username moves while the change is under way: after it was looked up and
// before anything is written. The change stays with the account that was
// compared, which is gone, and nothing of the other account is touched.
func TestAUsernameThatMovesDuringAChangeDoesNotMoveTheChange(t *testing.T) {
	for _, c := range theChanges {
		t.Run(c.command, func(t *testing.T) {
			e := newMovedEnv(t)
			var before map[string]any
			e.afterNextLookup(func() {
				e.move()
				before = e.kept()
			})
			rec := e.do(adminCLI, c.method, c.path+"?ifAccount="+miaID, c.body)
			if before == nil {
				t.Fatal("the username was not looked up")
			}
			if rec.Code != http.StatusNotFound {
				t.Errorf("%d %s, want 404", rec.Code, rec.Body)
			}
			if after := e.kept(); !reflect.DeepEqual(before, after) {
				t.Errorf("something changed:\n%v\n%v", before, after)
			}
		})
	}
}

// afterNextLookup runs then once: when the identity provider has listed its
// accounts, which is how a username is looked up, and before portal-api has
// the list.
func (e *movedEnv) afterNextLookup(then func()) {
	e.t.Helper()
	target, err := url.Parse(e.kc.URL)
	if err != nil {
		e.t.Fatal(err)
	}
	var done atomic.Bool
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(res *http.Response) error {
		if res.Request.Method != http.MethodGet || !strings.HasSuffix(res.Request.URL.Path, "/users") || !done.CompareAndSwap(false, true) {
			return nil
		}
		list, err := io.ReadAll(res.Body)
		if err != nil {
			return err
		}
		res.Body = io.NopCloser(bytes.NewReader(list))
		then()
		return nil
	}
	front := httptest.NewServer(proxy)
	e.t.Cleanup(front.Close)
	e.api.people = peopleAt(e.kc, front.URL+"/auth")
}

// The account the change was meant for is changed, named by its username or by
// its id.
func TestAChangeWithTheIdOfTheAccountItIsMeantForIsMade(t *testing.T) {
	for _, c := range theChanges {
		for _, path := range []string{c.path, strings.Replace(c.path, "username:mia", otherMiaID, 1)} {
			e := newMovedEnv(t)
			e.move()
			before := e.kept()
			if rec := e.do(adminCLI, c.method, path+"?ifAccount="+otherMiaID, c.body); rec.Code/100 != 2 {
				t.Errorf("%s at %s: %d %s", c.command, path, rec.Code, rec.Body)
			}
			if reflect.DeepEqual(before, e.kept()) {
				t.Errorf("%s at %s changed nothing", c.command, path)
			}
		}
	}
}

// The ids are compared as they are written. Every ifAccount counts, an empty
// one too, and a query that can't be read is not taken for one without it.
func TestIfAccountIsComparedLetterByLetter(t *testing.T) {
	for query, want := range map[string]int{
		"ifAccount=USER-MIA":                      http.StatusConflict,
		"ifAccount=user-mi":                       http.StatusConflict,
		"ifAccount=user-mia%20":                   http.StatusConflict,
		"ifAccount=username:mia":                  http.StatusConflict,
		"ifAccount=":                              http.StatusConflict,
		"ifAccount=user-mia&ifAccount=user-other": http.StatusConflict,
		"ifAccount=user-mia%zz":                   http.StatusBadRequest,
		"a=1;ifAccount=user-other":                http.StatusBadRequest,
		"ifAccount=user-mia&other=1":              http.StatusOK,
	} {
		for _, id := range []string{"username:mia", miaID} {
			e := newLockEnv(t)
			e.kc.AddCredential(miaID, "otp")
			rec := e.do(adminCLI, http.MethodDelete, "/api/portal/people/"+id+"/second-factor?"+query, nil)
			if gone := len(e.kc.CredentialTypes(miaID)) == 0; rec.Code != want || gone != (want == http.StatusOK) {
				t.Errorf("%s?%s: %d %s, gone %v, want %d", id, query, rec.Code, rec.Body, gone, want)
			}
		}
	}
}

// With an outside identity provider a code is cleared by the account's
// subject, and ifAccount holds there too.
func TestIfAccountHoldsWithAnOutsideIdentityProvider(t *testing.T) {
	e := newLockEnv(t)
	e.api.people = nil
	e.lock.setCode("subject-1", time.Now())
	const lock = "/api/portal/people/subject-1/lock?ifAccount="
	if rec := e.do(adminPortal, http.MethodDelete, lock+"subject-2", nil); rec.Code != http.StatusConflict || !e.lock.hasCode("subject-1") {
		t.Errorf("another: %d %s, code %v", rec.Code, rec.Body, e.lock.hasCode("subject-1"))
	}
	if rec := e.do(adminPortal, http.MethodDelete, lock+"subject-1", nil); rec.Code != http.StatusOK || e.lock.hasCode("subject-1") {
		t.Errorf("the same: %d %s, code %v", rec.Code, rec.Body, e.lock.hasCode("subject-1"))
	}
}

// Each command that changes a person named by username declares that the id its
// plan read goes with the change: one added later without it fails here. zae
// runs no bind whose parameter an input or the path's query has too.
func TestEveryChangeOfAPersonIsBoundToItsQuestion(t *testing.T) {
	const one = "/people/username:{username}"
	var bound []string
	for _, c := range ownDescriptor().Commands {
		if !strings.HasPrefix(c.Path, one) || c.Method == http.MethodGet {
			continue
		}
		var confirm struct {
			Plan struct{ Path string }
			Bind struct{ Plan, Query string }
		}
		if err := json.Unmarshal(c.Confirm, &confirm); err != nil {
			t.Fatal(err)
		}
		if confirm.Plan.Path != one || confirm.Bind.Plan != "id" || confirm.Bind.Query != ifAccount {
			t.Errorf("%q is not bound to the person it asks about: %s", c.Name, c.Confirm)
		}
		if strings.Contains(c.Path, "?") || slices.ContainsFunc(c.Params, func(p Param) bool { return strings.EqualFold(p.Name, ifAccount) }) {
			t.Errorf("%q could send a second %s", c.Name, ifAccount)
		}
		bound = append(bound, c.Name)
	}
	var want []string
	for _, c := range theChanges {
		want = append(want, c.command)
	}
	slices.Sort(bound)
	slices.Sort(want)
	if !slices.Equal(bound, want) {
		t.Errorf("tested above are %v, declared %v", want, bound)
	}
}
