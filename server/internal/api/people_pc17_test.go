package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

const byMia = "/api/portal/people/username:mia"

// P.C17: the people routes take username: and a username in the place of an
// account's id.
func TestPC17PeopleRoutesTakeAUsername(t *testing.T) {
	e := newLockEnv(t)

	rec := e.do(adminCLI, http.MethodGet, byMia, nil)
	if rec.Code != http.StatusOK || decodeAs[personDoc](t, rec).ID != miaID {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	if byID := e.do(adminCLI, http.MethodGet, "/api/portal/people/"+miaID, nil); byID.Body.String() != rec.Body.String() {
		t.Errorf("by username and by id answer alike: %s / %s", rec.Body, byID.Body)
	}
	// An escaped colon is the same path.
	if rec := e.do(adminCLI, http.MethodGet, "/api/portal/people/username%3Amia", nil); rec.Code != http.StatusOK {
		t.Errorf("username%%3Amia = %d %s", rec.Code, rec.Body)
	}
	rec = e.do(adminCLI, http.MethodPatch, byMia, map[string]any{"displayName": "Mia Urban"})
	if rec.Code != http.StatusOK || decodeAs[personView](t, rec).DisplayName != "Mia Urban" {
		t.Errorf("PATCH = %d %s", rec.Code, rec.Body)
	}
	rec = e.do(adminCLI, http.MethodPost, byMia+"/invite", nil)
	if rec.Code != http.StatusCreated || decodeAs[inviteLink](t, rec).Token == "" {
		t.Errorf("invite = %d %s", rec.Code, rec.Body)
	}
	if latest, _ := e.invites.LatestInvites(t.Context()); latest[miaID].UserID != miaID {
		t.Errorf("the invite is the account's, by its id: %v", latest)
	}
	for _, path := range []string{byMia + "/lock", byMia + "/second-factor"} {
		if rec := e.do(adminCLI, http.MethodDelete, path, nil); rec.Code != http.StatusNoContent {
			t.Errorf("DELETE %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, c := range e.lock.seen() {
		if strings.Contains(c.path, "username") {
			t.Errorf("chino-api is asked of the account's id: %s", c.path)
		}
	}
	rec = e.do(adminCLI, http.MethodDelete, byMia, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), miaID) {
		t.Errorf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(adminCLI, http.MethodGet, byMia, nil); rec.Code != http.StatusNotFound {
		t.Errorf("gone = %d", rec.Code)
	}
}

// P.C17: a username that is no person's is no such person, a value without
// the start is an id, and the rules hold by username as by id.
func TestPC17AUsernameThatIsNobodysAndTheRules(t *testing.T) {
	e := newPeopleEnv(t)
	e.kc.Add(kctest.Seed{Username: "mia", FirstName: "Mia", Roles: []string{kctest.UserRole}})
	for _, path := range []string{"username:alex", "username:", "username:zaentrum-verify", "mia"} {
		for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
			var body any
			if method == http.MethodPatch {
				body = map[string]any{"enabled": false}
			}
			if rec := e.do(adminCLI, method, "/api/portal/people/"+path, body); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "No such person.") {
				t.Errorf("%s %s = %d %s", method, path, rec.Code, rec.Body)
			}
		}
	}
	// adminCLI is the account user-admin, whose username is admin.
	for name, rec := range map[string]int{
		"switching oneself off": e.do(adminCLI, http.MethodPatch, "/api/portal/people/username:admin", map[string]any{"enabled": false}).Code,
		"deleting oneself":      e.do(adminCLI, http.MethodDelete, "/api/portal/people/username:admin", nil).Code,
		"inviting oneself":      e.do(adminCLI, http.MethodPost, "/api/portal/people/username:admin/invite", nil).Code,
		"the realm's admin":     e.do(adminCLI, http.MethodDelete, "/api/portal/people/username:owner", nil).Code,
	} {
		if rec != http.StatusConflict {
			t.Errorf("%s = %d, want 409", name, rec)
		}
	}
}

// P.C17: GET /people narrows the list by role and by status.
func TestPC17ThePeopleListTakesRoleAndStatus(t *testing.T) {
	e := newPeopleEnv(t)
	e.kc.Add(kctest.Seed{Username: "mia", FirstName: "Mia", Roles: []string{kctest.UserRole}})
	e.kc.Add(kctest.Seed{Username: "alex", FirstName: "Alex", Disabled: true, Roles: []string{kctest.UserRole}})
	for query, want := range map[string][]string{
		"":                            {"alex", "admin", "mia", "owner"},
		"?role=user":                  {"alex", "mia"},
		"?role=admin":                 {"admin", "owner"},
		"?status=disabled":            {"alex"},
		"?status=enabled&role=user":   {"mia"},
		"?status=disabled&role=admin": {},
		"?role=&status=":              {"alex", "admin", "mia", "owner"},
	} {
		rec := e.do(adminCLI, http.MethodGet, "/api/portal/people"+query, nil)
		var got []string
		for _, p := range decodeAs[peopleDoc](t, rec).People {
			got = append(got, p.Username)
		}
		if rec.Code != http.StatusOK || !slices.Equal(got, want) && len(got)+len(want) > 0 {
			t.Errorf("GET /people%s = %d %v, want %v", query, rec.Code, got, want)
		}
	}
	for _, query := range []string{"?role=owner", "?status=on"} {
		if rec := e.do(adminCLI, http.MethodGet, "/api/portal/people"+query, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("GET /people%s = %d %s", query, rec.Code, rec.Body)
		}
	}
}

// P.C17: portal-api declares the five commands, each at the route the page
// calls, a person named by username, and the words of the dialog.
func TestPC17PortalDeclaresThePeopleCommands(t *testing.T) {
	declared := map[string]Command{}
	for _, c := range ownDescriptor().Commands {
		declared[c.Name] = c
	}
	for _, want := range []struct {
		name, method, path, inputs string
		asks                       bool
	}{
		{"people", "GET", "/people", "role status", false},
		{"people add", "POST", "/people", "username name role rating-cap email send", true},
		{"people invite", "POST", "/people/username:{username}/invite", "username send", true},
		{"people set", "PATCH", "/people/username:{username}", "username name role rating-cap email enabled", true},
		{"people remove", "DELETE", "/people/username:{username}", "username", true},
	} {
		c, ok := declared[want.name]
		if !ok || c.Method != want.method || c.Path != want.path || c.Role != "admin" || (len(c.Confirm) > 0) != want.asks {
			t.Errorf("portal-api declares %q as %s %s for admins, asking %v: %+v", want.name, want.method, want.path, want.asks, c)
			continue
		}
		var inputs []string
		for _, p := range c.Params {
			inputs = append(inputs, flagName(p.Name))
		}
		if got := strings.Join(inputs, " "); got != want.inputs {
			t.Errorf("%q takes %q, want %q", want.name, got, want.inputs)
		}
	}
	if c := string(declared["people remove"].Confirm); c != `{"type":{"input":"username"}}` {
		t.Errorf("remove asks for the username to be typed: %s", c)
	}
	if c := string(declared["people set"].Confirm); !strings.Contains(c, `"path":"/people/username:{username}"`) || !strings.Contains(c, `"title":"now"`) {
		t.Errorf("set's plan reads the person: %s", c)
	}
	for name, who := range map[string]string{"people add": "{person.username}", "people invite": "{input.username}"} {
		out := string(declared[name].Output)
		for _, want := range []string{
			"invite link for " + who + ":",
			"Send " + who + " this link. With it they choose their own password, then sign in on any app with their username.",
			"Works once, until {invite",
			"It is shown only now; a new one replaces it.",
			"The link was sent to {person.email}. It is also here, and shown only now.",
			"The mail to {person.email} could not be sent. {mailError.message} Hand the link over yourself.",
			"Mail is not set up, so the link is not sent. Hand it over yourself.",
			who + " has no address, so the link is not sent. Hand it over yourself.",
		} {
			if name == "people invite" {
				want = strings.Replace(want, "{invite", "{expiresAt", 1)
				want = strings.Replace(want, "{person.email}", "{email}", 1)
			}
			if !strings.Contains(out, want) {
				t.Errorf("%q prints %q: %s", name, want, out)
			}
		}
	}
}

// P.C17: a mail that failed says why, after `people add` and `people invite`
// alike, so that a failed send does not read as one that worked.
func TestPC17AFailedMailSaysWhy(t *testing.T) {
	for _, c := range ownDescriptor().Commands {
		if c.Name != "people add" && c.Name != "people invite" {
			continue
		}
		var out struct {
			Lines []struct {
				Text string          `json:"text"`
				When json.RawMessage `json:"when"`
			} `json:"lines"`
		}
		if err := json.Unmarshal(c.Output, &out); err != nil {
			t.Fatal(err)
		}
		said := 0
		for _, l := range out.Lines {
			if strings.Contains(l.Text, "{mailError.message}") && string(l.When) == `{"is":["failed"],"path":"mail"}` {
				said++
			}
		}
		if said != 1 {
			t.Errorf("%q prints why a mail failed, once: %d", c.Name, said)
		}
	}
}

// P.C17: a new link that is to be sent answers the person's address, which
// the dialog's sentences of a mail sent or failed name; one that is not to be
// sent, and a person with none, answer no address.
func TestPC17TheInviteAnswersTheAddressWhereItSends(t *testing.T) {
	refused := mailtest.Options{Replies: map[string]string{"RCPT": "550 5.1.1 no such user"}}
	for name, c := range map[string]struct {
		o      mailtest.Options
		email  string
		send   bool
		notSet bool
		mail   string
		want   string
	}{
		"sent":            {email: "mia@example.org", send: true, mail: "sent", want: "mia@example.org"},
		"refused":         {o: refused, email: "mia@example.org", send: true, mail: "failed", want: "mia@example.org"},
		"not set up":      {email: "mia@example.org", send: true, notSet: true, mail: "not-set-up", want: "mia@example.org"},
		"no address":      {send: true, mail: "no-address"},
		"the placeholder": {email: "mia@zaentrum.local", send: true, mail: "no-address"},
		"not to be sent":  {email: "mia@example.org"},
	} {
		e := newInviteEnv(t, c.o)
		e.kc.Add(kctest.Seed{Username: "mia", FirstName: "Mia", Email: c.email, Roles: []string{kctest.UserRole}})
		if c.notSet {
			e.putPlatform(nil, operator.MailNotSetUp)
		}
		rec := e.do(adminPortal, http.MethodPost, byMia+"/invite", map[string]any{"send": c.send})
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		raw := fieldsOf(t, rec)
		var mail, email string
		_ = json.Unmarshal(raw["mail"], &mail)
		_ = json.Unmarshal(raw["email"], &email)
		if _, there := raw["email"]; mail != c.mail || email != c.want || there != (c.want != "") {
			t.Errorf("%s: mail %q, email %s, want %q, %q", name, mail, raw["email"], c.mail, c.want)
		}
	}
}

// P.C17: what is logged of a change refused to a person named by username
// names the account by its id, as for one named by id (P.C2), and never by
// the username.
func TestPC17ARefusedChangeByUsernameIsLoggedByTheId(t *testing.T) {
	e := newPeopleEnv(t)
	id := e.kc.Add(kctest.Seed{Username: "mia", FirstName: "Mia", Roles: []string{kctest.UserRole}})
	said := captureLog(t)
	for _, body := range []map[string]any{{"maxStreams": 11}, {"groups": "x"}} {
		if rec := e.do(adminCLI, http.MethodPatch, byMia, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %v = %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := e.do(viewerPortal, http.MethodPatch, byMia, map[string]any{"role": "admin"}); rec.Code != http.StatusForbidden {
		t.Fatalf("a viewer: %d", rec.Code)
	}
	if rec := e.do(adminCLI, http.MethodPatch, "/api/portal/people/username:alex", map[string]any{"enabled": false}); rec.Code != http.StatusNotFound {
		t.Fatalf("nobody: %d", rec.Code)
	}
	got := said.String()
	if n := strings.Count(got, `did not change the account "`+id+`"`); n != 2 {
		t.Errorf("the two refused of mia name her id: %d\n%s", n, got)
	}
	if strings.Contains(got, "username:mia") || strings.Contains(got, "alex") {
		t.Errorf("a username is logged:\n%s", got)
	}
}
