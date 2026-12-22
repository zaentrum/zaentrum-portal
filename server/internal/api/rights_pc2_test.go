package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/katalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
)

// fakeLibraries is the catalog's list of libraries.
type fakeLibraries struct {
	list    []katalog.Library
	err     error
	bearers []string
}

func (f *fakeLibraries) Libraries(_ context.Context, bearer string) ([]katalog.Library, error) {
	f.bearers = append(f.bearers, bearer)
	return f.list, f.err
}

func newRightsEnv(t *testing.T) (*peopleEnv, *fakeLibraries, string) {
	t.Helper()
	e := newPeopleEnv(t)
	libs := &fakeLibraries{list: []katalog.Library{{ID: "kids", Name: "Kids", Kind: "movies"}, {ID: "shows", Name: "Shows", Kind: "shows"}}}
	e.api.libraries = libs
	id := e.kc.Add(kctest.Seed{ID: "user-mia", Username: "mia", FirstName: "Mia", Email: "mia@example.org", MaxRating: "12", Roles: []string{kctest.UserRole}})
	return e, libs, id
}

// rightsOf are the four rights of an answer, as JSON has them.
func rightsOf(t *testing.T, raw []byte) string {
	t.Helper()
	var p struct {
		Libraries  json.RawMessage `json:"libraries"`
		Downloads  json.RawMessage `json:"downloads"`
		MaxHeight  json.RawMessage `json:"maxHeight"`
		MaxStreams json.RawMessage `json:"maxStreams"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("not JSON: %v %s", err, raw)
	}
	return string(p.Libraries) + " " + string(p.Downloads) + " " + string(p.MaxHeight) + " " + string(p.MaxStreams)
}

// The four rights are written to the account's attributes, answered by the
// change, the list and the one person, and removed again, the rest of the
// account as it was.
func TestPC2RightsAreSetAndRead(t *testing.T) {
	e, libs, id := newRightsEnv(t)
	const none = "null true null null"
	if got := rightsOf(t, e.do(adminPortal, http.MethodGet, "/api/portal/people/"+id, nil).Body.Bytes()); got != none {
		t.Errorf("without rights: %s", got)
	}
	const set = `["kids","shows"] false 1080 2`
	rec := e.patch(adminPortal, id, map[string]any{"libraries": []string{"shows", "kids", "shows"}, "downloads": false, "maxHeight": 1080, "maxStreams": 2})
	if rec.Code != http.StatusOK || rightsOf(t, rec.Body.Bytes()) != set {
		t.Fatalf("set: %d %s", rec.Code, rec.Body)
	}
	attrs, _ := json.Marshal(e.kc.User(id)["attributes"])
	if want := `{"downloads":["false"],"libraries":["shows","kids"],"max_height":["1080"],"max_rating":["12"],"max_streams":["2"]}`; string(attrs) != want {
		t.Errorf("in Keycloak: %s, want %s", attrs, want)
	}
	if got := rightsOf(t, e.do(adminPortal, http.MethodGet, "/api/portal/people/"+id, nil).Body.Bytes()); got != set {
		t.Errorf("one person: %s", got)
	}

	rec = e.do(adminPortal, http.MethodGet, "/api/portal/people", nil)
	var doc struct {
		People    []json.RawMessage `json:"people"`
		Libraries json.RawMessage   `json:"libraries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if want := `[{"id":"kids","name":"Kids","kind":"movies"},{"id":"shows","name":"Shows","kind":"shows"}]`; string(doc.Libraries) != want {
		t.Errorf("the catalog's libraries: %s", doc.Libraries)
	}
	i := slices.IndexFunc(doc.People, func(p json.RawMessage) bool { return strings.Contains(string(p), `"user-mia"`) })
	if i < 0 || rightsOf(t, doc.People[i]) != set {
		t.Errorf("listed: %s", rec.Body)
	}
	for _, b := range libs.bearers {
		if !strings.HasPrefix(b, "Bearer ") {
			t.Errorf("the catalog was asked with %q, not the admin's sign-in", b)
		}
	}

	// A change of something else leaves the rights; null and true remove them.
	if rec = e.patch(adminPortal, id, map[string]any{"displayName": "Mia Sophie"}); rightsOf(t, rec.Body.Bytes()) != set {
		t.Errorf("after a new name: %s", rec.Body)
	}
	rec = e.patch(adminPortal, id, map[string]any{"libraries": nil, "downloads": true, "maxHeight": nil, "maxStreams": nil})
	if rec.Code != http.StatusOK || rightsOf(t, rec.Body.Bytes()) != none {
		t.Errorf("removed: %d %s", rec.Code, rec.Body)
	}
	if attrs, _ := json.Marshal(e.kc.User(id)["attributes"]); string(attrs) != `{"max_rating":["12"]}` {
		t.Errorf("in Keycloak after: %s", attrs)
	}
}

// A value that is no right's, a field that is no right, a library the catalog
// does not name and a limit on an admin are refused with 400, and nothing is
// written.
func TestPC2ValuesRefused(t *testing.T) {
	e, _, id := newRightsEnv(t)
	other := e.kc.Add(kctest.Seed{ID: "user-lukas", Username: "lukas", FirstName: "Lukas", Roles: []string{kctest.AdminRole, kctest.UserRole}})
	const (
		library = "The catalog has no library with that id."
		height  = "The highest quality is 480, 720, 1080 or 2160, or none."
		streams = "Streams at once is a whole number from 1 to 10, or none."
		admin   = "An admin has no limits: a limit is for a user."
	)
	for name, c := range map[string]struct {
		id   string
		body map[string]any
		want string
	}{
		"a library of no catalog":     {id, map[string]any{"libraries": []string{"kids", "attic"}}, library},
		"a library's name":            {id, map[string]any{"libraries": []string{"Kids"}}, library},
		"a null library":              {id, map[string]any{"libraries": []any{nil}}, library},
		"no library at all":           {id, map[string]any{"libraries": []string{}}, "at least one library"},
		"libraries as one string":     {id, map[string]any{"libraries": "kids"}, "a list of library ids"},
		"downloads null":              {id, map[string]any{"downloads": nil}, "true or false"},
		"downloads as a string":       {id, map[string]any{"downloads": "false"}, "true or false"},
		"a height between":            {id, map[string]any{"maxHeight": 1000}, height},
		"a height of 0":               {id, map[string]any{"maxHeight": 0}, height},
		"a height as a string":        {id, map[string]any{"maxHeight": "1080"}, height},
		"no streams":                  {id, map[string]any{"maxStreams": 0}, streams},
		"11 streams":                  {id, map[string]any{"maxStreams": 11}, streams},
		"half a stream":               {id, map[string]any{"maxStreams": 1.5}, streams},
		"a role of the realm":         {id, map[string]any{"role": "offline_access"}, `"admin" or "user"`},
		"roles by name":               {id, map[string]any{"realmRoles": []string{"zaentrum-admin"}}, "unknown field"},
		"a group":                     {id, map[string]any{"groups": []string{"admins"}}, "unknown field"},
		"attributes by name":          {id, map[string]any{"attributes": map[string]any{"x": "y"}}, "unknown field"},
		"a limit on an admin":         {other, map[string]any{"downloads": false}, admin},
		"a library on an admin":       {other, map[string]any{"libraries": []string{"kids"}}, admin},
		"an admin made with a limit":  {id, map[string]any{"role": "admin", "maxRating": nil, "maxStreams": 3}, admin},
		"an admin who keeps the caps": {id, map[string]any{"role": "admin"}, admin},
	} {
		if rec := e.patch(adminPortal, c.id, c.body); rec.Code != http.StatusBadRequest || !strings.Contains(cmp.Or(saidBy(rec), rec.Body.String()), c.want) {
			t.Errorf("%s: %d %s, want 400 with %q", name, rec.Code, rec.Body, c.want)
		}
	}
	if n := len(e.kc.CallsMatching("PUT")) + len(e.kc.CallsMatching("POST")) + len(e.kc.CallsMatching("DELETE")); n != 0 {
		t.Errorf("%d writes at the identity provider", n)
	}
	// Turning a limit off on an admin is no limit.
	if rec := e.patch(adminPortal, other, map[string]any{"libraries": nil, "downloads": true, "maxHeight": nil, "maxStreams": nil, "maxRating": nil}); rec.Code != http.StatusOK {
		t.Errorf("no limits on an admin: %d %s", rec.Code, rec.Body)
	}
	// An admin who got a limit elsewhere can still be switched off. A value no
	// right takes reads as the strictest.
	odd := e.kc.Add(kctest.Seed{ID: "user-odd", Username: "odd", FirstName: "Odd", Roles: []string{kctest.AdminRole, kctest.UserRole},
		Attributes: map[string][]string{"max_streams": {"3"}}})
	if rec := e.patch(adminPortal, odd, map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Errorf("switching off an admin with a limit: %d %s", rec.Code, rec.Body)
	}
	wrong := e.kc.Add(kctest.Seed{ID: "user-wrong", Username: "wrong", FirstName: "Wrong", Roles: []string{kctest.UserRole},
		Attributes: map[string][]string{"downloads": {"no"}, "max_height": {"tall"}, "max_streams": {"many"}}})
	if got := rightsOf(t, e.do(adminPortal, http.MethodGet, "/api/portal/people/"+wrong, nil).Body.Bytes()); got != "null false 480 1" {
		t.Errorf("values no right takes: %s", got)
	}
}

// Where the catalog does not say which libraries it has, a list of them is
// not written, and the reason stays in the log; the people are listed, and the
// other rights still change.
func TestPC2ACatalogThatDoesNotAnswer(t *testing.T) {
	e, libs, id := newRightsEnv(t)
	libs.err = errors.New("dial tcp 192.0.2.7:80: refused")
	logged := captureLog(t)
	rec := e.patch(adminPortal, id, map[string]any{"libraries": []string{"kids"}, "maxStreams": 2})
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "192.0.2.7") || len(e.kc.CallsMatching("PUT")) != 0 {
		t.Errorf("libraries: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(logged.String(), "192.0.2.7") {
		t.Errorf("the log has no reason: %s", logged)
	}
	if rec = e.patch(adminPortal, id, map[string]any{"libraries": nil, "maxStreams": 2}); rec.Code != http.StatusOK {
		t.Errorf("without an id: %d %s", rec.Code, rec.Body)
	}
	listed := func() string {
		rec := e.do(adminPortal, http.MethodGet, "/api/portal/people", nil)
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("the list: %d %s", rec.Code, rec.Body)
		}
		return string(doc["libraries"])
	}
	if got := listed(); got != "null" {
		t.Errorf("libraries of a catalog that does not answer: %s", got)
	}
	libs.err, libs.list = nil, nil
	if got := listed(); got != "[]" {
		t.Errorf("libraries of a catalog that has none: %s", got)
	}
}

// A realm that does not declare an attribute drops it without a word: the
// change is answered 502, naming the attribute.
func TestPC2AValueTheIdentityProviderDrops(t *testing.T) {
	for attr, body := range map[string]map[string]any{
		"libraries":   {"libraries": []string{"kids"}},
		"downloads":   {"downloads": false},
		"max_height":  {"maxHeight": 480},
		"max_streams": {"maxStreams": 1},
	} {
		e, _, id := newRightsEnv(t)
		e.kc.UndeclaredRights = []string{attr}
		if rec := e.patch(adminPortal, id, body); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), attr) {
			t.Errorf("%s: %d %s", attr, rec.Code, rec.Body)
		}
	}
}

// Only an admin changes a right, only a person's account is changed — not a
// client's service account, which the identity provider answers by its id —
// and what the identity provider says of a failure is not passed on.
func TestPC2WhoAndWhose(t *testing.T) {
	e, _, id := newRightsEnv(t)
	body := map[string]any{"maxStreams": 2}
	for name, c := range map[string]struct {
		claims map[string]any
		code   int
	}{
		"no bearer":                      {nil, http.StatusUnauthorized},
		"a viewer":                       {viewerPortal, http.StatusForbidden},
		"an admin through the media app": {adminMedia, http.StatusForbidden},
		"an addon's service account":     {addonSample, http.StatusForbidden},
	} {
		if rec := e.patch(c.claims, id, body); rec.Code != c.code {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	service := e.kc.Add(kctest.Seed{ID: "service-1", Username: "service-account-sample", ServiceAccount: true})
	for _, whose := range []string{service, "nobody"} {
		for _, b := range []map[string]any{body, {"role": "admin"}} {
			if rec := e.patch(adminPortal, whose, b); rec.Code != http.StatusNotFound {
				t.Errorf("%s %v: %d %s", whose, b, rec.Code, rec.Body)
			}
		}
	}
	if slices.Contains(e.kc.RealmRoles(service), kctest.AdminRole) || len(e.kc.CallsMatching("PUT")) != 0 {
		t.Error("something was written")
	}
	// A person whose username only starts like one is a person.
	named := e.kc.Add(kctest.Seed{ID: "user-named", Username: "service-account-kim", FirstName: "Kim", Roles: []string{kctest.UserRole}})
	if rec := e.patch(adminPortal, named, body); rec.Code != http.StatusOK {
		t.Errorf("a person of that name: %d %s", rec.Code, rec.Body)
	}
	e.kc.Fail = http.StatusInternalServerError
	if rec := e.patch(adminPortal, id, body); rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "java") {
		t.Errorf("failing: %d %s", rec.Code, rec.Body)
	}
}

// The last admin stays one, however the request spells their id: the rules
// compare the id the identity provider answers.
func TestPC2TheLastAdminByAnotherSpelling(t *testing.T) {
	e := newPeopleEnv(t)
	e.kc.CaseInsensitiveIDs = true
	if err := e.api.people.Delete(context.Background(), e.owner); err != nil {
		t.Fatal(err)
	}
	other := authtest.Person("zaentrum-web", "other", "zaentrum-admin", "zaentrum-user")
	for name, claims := range map[string]map[string]any{"themself": adminPortal, "another": other} {
		if rec := e.patch(claims, "USER-ADMIN", map[string]any{"role": "user"}); rec.Code != http.StatusConflict {
			t.Errorf("demoted by %s: %d %s", name, rec.Code, rec.Body)
		}
		if rec := e.do(claims, http.MethodDelete, "/api/portal/people/USER-ADMIN", nil); rec.Code != http.StatusConflict {
			t.Errorf("deleted by %s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if !slices.Contains(e.kc.RealmRoles(e.admin), kctest.AdminRole) {
		t.Error("the last admin lost the role")
	}
}

// meet has the first two calls that match wait for each other, or for a
// moment: two changes that may run at once then both read before either
// writes.
func (e *peopleEnv) meet(match func(r *http.Request) bool) {
	var mu sync.Mutex
	n, both := 0, make(chan struct{})
	e.interceptAccountCalls(func(_ http.ResponseWriter, r *http.Request) bool {
		if !match(r) {
			return false
		}
		mu.Lock()
		n++
		mine := n
		mu.Unlock()
		switch mine {
		case 1:
			select {
			case <-both:
			case <-time.After(300 * time.Millisecond):
			}
		case 2:
			close(both)
		}
		return false
	})
}

// atOnce sends the requests side by side and answers their status codes.
func atOnce(send ...func() *httptest.ResponseRecorder) []int {
	codes := make([]int, len(send))
	var wg sync.WaitGroup
	for i, f := range send {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = f().Code
		}()
	}
	wg.Wait()
	return codes
}

// Two changes of one person at once are both kept: the identity provider
// replaces an account whole, so the second reads only after the first wrote.
func TestPC2TwoChangesAtOnce(t *testing.T) {
	e, _, id := newRightsEnv(t)
	e.meet(func(r *http.Request) bool { return r.Method == http.MethodPut })
	codes := atOnce(
		func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, map[string]any{"maxStreams": 2}) },
		func() *httptest.ResponseRecorder { return e.patch(adminPortal, id, map[string]any{"maxHeight": 720}) },
	)
	attrs, _ := json.Marshal(e.kc.User(id)["attributes"])
	if want := `{"max_height":["720"],"max_rating":["12"],"max_streams":["2"]}`; codes[0] != 200 || codes[1] != 200 || string(attrs) != want {
		t.Errorf("%v %s, want both kept: %s", codes, attrs, want)
	}
}

// Two admins who take the role from each other, or delete each other, at once:
// one of them stays an admin.
func TestPC2TwoAdminsAtOnce(t *testing.T) {
	for _, how := range []string{"demote", "delete"} {
		e := newPeopleEnv(t)
		if err := e.api.people.Delete(context.Background(), e.owner); err != nil {
			t.Fatal(err)
		}
		lukas := e.kc.Add(kctest.Seed{ID: "user-lukas", Username: "lukas", FirstName: "Lukas", Roles: []string{kctest.AdminRole, kctest.UserRole}})
		claims := authtest.Person("zaentrum-web", "lukas", "zaentrum-admin", "zaentrum-user")
		claims["sub"] = lukas
		e.meet(func(r *http.Request) bool {
			return r.Method == http.MethodDelete || how == "demote" && r.Method == http.MethodGet
		})
		take := func(by map[string]any, from string) func() *httptest.ResponseRecorder {
			return func() *httptest.ResponseRecorder {
				if how == "delete" {
					return e.do(by, http.MethodDelete, "/api/portal/people/"+from, nil)
				}
				return e.patch(by, from, map[string]any{"role": "user"})
			}
		}
		codes := atOnce(take(adminPortal, lukas), take(claims, e.admin))
		left := 0
		for _, id := range []string{e.admin, lukas} {
			if e.kc.User(id) != nil && slices.Contains(e.kc.RealmRoles(id), kctest.AdminRole) {
				left++
			}
		}
		if left != 1 {
			t.Errorf("%s: %d admins left (%v), want 1", how, left, codes)
		}
	}
}

// Every change and every refusal is in the log with who asked and the
// account's id — and no name, address or value of the person.
func TestPC2TheLog(t *testing.T) {
	e, _, id := newRightsEnv(t)
	logged := captureLog(t)
	for _, c := range []struct {
		claims map[string]any
		id     string
		body   map[string]any
		want   string
	}{
		{adminPortal, id, map[string]any{"libraries": []string{"kids"}, "maxStreams": 7}, "people: user-admin changed the account user-mia: libraries, streams at once"},
		{adminPortal, id, map[string]any{"maxStreams": 11}, `people: user-admin did not change the account "user-mia": a value that is not taken`},
		{adminPortal, id, map[string]any{"groups": "x"}, `people: user-admin did not change the account "user-mia": a body that is not taken`},
		{adminPortal, e.admin, map[string]any{"role": "user"}, `people: user-admin did not change the account "user-admin": their own role or switch`},
		{adminPortal, e.owner, map[string]any{"role": "user"}, `did not change the account "user-owner": an administrator of the identity provider`},
		{adminPortal, "nobody%0Apeople:", map[string]any{"role": "user"}, "people: user-admin did not change the account"},
		{viewerPortal, id, map[string]any{"role": "admin"}, `people: user-viewer did not change the account "user-mia": not an admin`},
	} {
		logged.Reset()
		e.patch(c.claims, c.id, c.body)
		said := logged.String()
		if !strings.Contains(said, c.want) || strings.Count(said, "\n") != 1 {
			t.Errorf("%s %v: logged %q, want one line with %q", c.id, c.body, said, c.want)
		}
		for _, private := range []string{"Mia", "mia@example.org", "kids"} {
			if strings.Contains(said, private) {
				t.Errorf("%s %v: the log holds %q: %q", c.id, c.body, private, said)
			}
		}
	}
}
