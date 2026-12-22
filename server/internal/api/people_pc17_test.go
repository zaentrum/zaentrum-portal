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
		if rec := e.do(adminCLI, http.MethodDelete, path, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), miaID) {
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
		{"people set", "PATCH", "/people/username:{username}", "username name role rating-cap email enabled libraries downloads max-height max-streams", true},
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
	if c := string(declared["people remove"].Confirm); !strings.Contains(c, `"type":{"input":"username"}`) {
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

// P.C17: each person is answered with what limits them in the words of the
// column limits, and their libraries in the words of the question.
func TestPC17PeopleCarryTheirLimitsInWords(t *testing.T) {
	e, _, id := newRightsEnv(t)
	both := func(who string) (limits, libraries string) {
		t.Helper()
		var one struct {
			Limits        string `json:"limits"`
			LibrariesText string `json:"librariesText"`
		}
		rec := e.do(adminPortal, http.MethodGet, "/api/portal/people/"+who, nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		var list struct {
			People []struct {
				ID     string `json:"id"`
				Limits string `json:"limits"`
			} `json:"people"`
		}
		_ = json.Unmarshal(e.do(adminPortal, http.MethodGet, "/api/portal/people", nil).Body.Bytes(), &list)
		for _, p := range list.People {
			if p.ID == who && p.Limits != one.Limits {
				t.Errorf("listed %q, alone %q", p.Limits, one.Limits)
			}
		}
		return one.Limits, one.LibrariesText
	}
	for _, c := range []struct {
		body              map[string]any
		limits, libraries string
	}{
		{map[string]any{"maxRating": 12}, "up to 12", "every library"},
		{map[string]any{"maxRating": nil}, "none", "every library"},
		{map[string]any{"libraries": []string{"kids"}, "maxStreams": 1, "maxHeight": 480},
			"1 library · Low (480p) · 1 stream", "1 library"},
		{map[string]any{"libraries": []string{"kids", "shows"}, "maxRating": 12, "downloads": false, "maxHeight": 1080, "maxStreams": 2},
			"2 libraries · up to 12 · no downloads · High (1080p) · 2 streams", "2 libraries"},
	} {
		rec := e.patch(adminPortal, id, c.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%v: %d %s", c.body, rec.Code, rec.Body)
		}
		if limits, libraries := both(id); limits != c.limits || libraries != c.libraries {
			t.Errorf("%v: limits %q, libraries %q, want %q, %q", c.body, limits, libraries, c.limits, c.libraries)
		}
		if !strings.Contains(rec.Body.String(), `"limits":"`+c.limits+`"`) {
			t.Errorf("the change answers them too: %s", rec.Body)
		}
	}
	// An admin has none, whatever the account still holds.
	admin := e.kc.Add(kctest.Seed{Username: "lukas", FirstName: "Lukas", MaxRating: "12", Roles: []string{kctest.AdminRole, kctest.UserRole}})
	if limits, _ := both(admin); limits != "none" {
		t.Errorf("an admin: %q", limits)
	}
}

// P.C17: `people set` takes the four rights, sends them to PATCH and shows
// the person's own in its question; `people` has them in the column limits.
func TestPC17PeopleSetTakesTheRights(t *testing.T) {
	declared := map[string]Command{}
	for _, c := range ownDescriptor().Commands {
		declared[c.Name] = c
	}
	set := declared["people set"]
	params := map[string]string{}
	for _, p := range set.Params {
		params[p.Name] = p.Type + " " + string(p.Clear)
	}
	for name, want := range map[string]string{"libraries": "list ", "downloads": "bool ", "maxHeight": `int "none"`, "maxStreams": `int "none"`} {
		if params[name] != want {
			t.Errorf("%s is %q, want %q", name, params[name], want)
		}
	}
	var body map[string]string
	if err := json.Unmarshal(set.Body, &body); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{"onlyLibraries": "{libraries}", "downloads": "{downloads}", "maxHeight": "{maxHeight}", "maxStreams": "{maxStreams}"} {
		if body[field] != want {
			t.Errorf("the body's %s = %q, want %q", field, body[field], want)
		}
	}
	var confirm struct {
		Plan struct {
			Output struct {
				Sections []struct {
					Fields []struct {
						Label  string            `json:"label"`
						Path   string            `json:"path"`
						Values map[string]string `json:"values"`
					} `json:"fields"`
				} `json:"sections"`
			} `json:"output"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(set.Confirm, &confirm); err != nil {
		t.Fatal(err)
	}
	fields := confirm.Plan.Output.Sections[0].Fields
	var labels []string
	for _, f := range fields {
		labels = append(labels, f.Label)
	}
	if got := strings.Join(labels, ", "); got != "name, role, rating cap, status, libraries, downloads, highest quality, streams at once" {
		t.Fatalf("the question's fields: %s", got)
	}
	if fields[4].Path != "librariesText" {
		t.Errorf("libraries read %q", fields[4].Path)
	}
	for i, want := range map[int]map[string]string{
		5: {"true": "on", "false": "no downloads"},
		6: {"null": "no limit", "2160": "Ultra (2160p)", "1080": "High (1080p)", "720": "Medium (720p)", "480": "Low (480p)"},
		7: {"null": "no limit", "1": "1 stream", "2": "2 streams", "10": "10 streams"},
	} {
		for k, v := range want {
			if fields[i].Values[k] != v {
				t.Errorf("%s writes %s as %q, want %q", fields[i].Label, k, fields[i].Values[k], v)
			}
		}
	}
	if out := string(declared["people"].Output); !strings.Contains(out, `{"heading":"limits","path":"limits"}`) || strings.Contains(out, `"heading":"rating cap"`) {
		t.Errorf("the column limits, as the page has it: %s", out)
	}
}

// P.C17: `--libraries` given empty is every library. zae sends an empty list
// for it, which `libraries` refuses (P.C2), so the command sends
// onlyLibraries, where an empty list takes the limit off.
func TestPC17LibrariesGivenEmptyAreEveryLibrary(t *testing.T) {
	e, _, id := newRightsEnv(t)
	patch := func(body map[string]any) (int, string) {
		rec := e.patch(adminPortal, id, body)
		if rec.Code != http.StatusOK {
			return rec.Code, rec.Body.String()
		}
		return rec.Code, rightsOf(t, rec.Body.Bytes())
	}
	if code, got := patch(map[string]any{"onlyLibraries": []string{"kids"}}); got != `["kids"] true null null` {
		t.Errorf("one library: %d %s", code, got)
	}
	if code, got := patch(map[string]any{"onlyLibraries": []string{}}); got != "null true null null" {
		t.Errorf("given empty: %d %s", code, got)
	}
	for name, body := range map[string]map[string]any{
		"of no catalog": {"onlyLibraries": []string{"attic"}},
		"not a list":    {"onlyLibraries": "kids"},
		"null":          {"onlyLibraries": nil},
		"both":          {"onlyLibraries": []string{}, "libraries": []string{"kids"}},
	} {
		if code, got := patch(body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, got)
		}
	}
}
