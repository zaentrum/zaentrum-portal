package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// keptMail is a resource with every field of spec.mail set, as the operator
// keeps it.
func keptMail() map[string]any {
	return map[string]any{
		"host": "smtp.example.org", "port": 2525, "encryption": "tls", "from": "zaentrum@example.org",
		"fromName": "Our server", "user": "zaentrum@example.org", "alertsTo": []any{"ops@example.org"},
		"secretName": "zaentrum-mail-kept1",
	}
}

// R.C24: PATCH /mail changes the fields its body holds and keeps the rest.
func TestRC24PatchMailChangesOnlyWhatItIsGiven(t *testing.T) {
	for name, c := range map[string]struct {
		body   map[string]any
		change map[string]any // what differs after; nil takes the key away
		// noUser: the resource names no user, so that another server takes
		// no password (R.C3).
		noUser bool
	}{
		"the server alone":            {body: map[string]any{"host": "mail.example.org"}, change: map[string]any{"host": "mail.example.org"}, noUser: true},
		"nothing":                     {body: map[string]any{}},
		"port null is the default":    {body: map[string]any{"port": nil}, change: map[string]any{"port": nil}, noUser: true},
		"an empty user":               {body: map[string]any{"user": ""}, change: map[string]any{"user": nil}},
		"an empty sender's name":      {body: map[string]any{"fromName": ""}, change: map[string]any{"fromName": nil}},
		"no further addresses":        {body: map[string]any{"alertsTo": []string{}}, change: map[string]any{"alertsTo": nil}},
		"an empty password keeps it":  {body: map[string]any{"password": ""}},
		"a null password keeps it":    {body: map[string]any{"password": nil}},
		"the encryption and the port": {body: map[string]any{"encryption": "starttls", "port": 587}, change: map[string]any{"encryption": "starttls", "port": 587}, noUser: true},
	} {
		t.Run("R.C24 "+name, func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			kept := func() map[string]any {
				m := keptMail()
				if c.noUser {
					delete(m, "user")
				}
				return m
			}
			e.putPlatform(kept(), operator.MailConfigured)
			rec := e.do(adminCLI, http.MethodPatch, "/api/portal/mail", c.body)
			if rec.Code != http.StatusOK || e.decodeGeneration(rec) == 0 {
				t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
			}
			want := kept()
			for k, v := range c.change {
				if v == nil {
					delete(want, k)
				} else {
					want[k] = v
				}
			}
			if got := e.mailSpec(); !jsonEqual(got, want) {
				t.Errorf("spec.mail = %v, want %v", got, want)
			}
			if n := len(e.kube.SecretNames()); n != 0 {
				t.Errorf("no new password, %d Secrets made", n)
			}
		})
	}
}

// R.C24: a port that was never set stays unset, so it follows the encryption.
func TestRC24PatchMailLeavesAPortNeverSet(t *testing.T) {
	e := newMailEnv(t, false, mailtest.Options{})
	e.putPlatform(map[string]any{"host": "smtp.example.org", "from": "zaentrum@example.org"}, operator.MailConfigured)
	rec := e.do(adminCLI, http.MethodPatch, "/api/portal/mail", map[string]any{"encryption": "tls"})
	want := map[string]any{"host": "smtp.example.org", "from": "zaentrum@example.org", "encryption": "tls"}
	if rec.Code != http.StatusOK || !jsonEqual(e.mailSpec(), want) {
		t.Errorf("PATCH = %d %s, spec.mail = %v", rec.Code, rec.Body, e.mailSpec())
	}
}

// R.C24: a new password goes into a new Secret, as with PUT.
func TestRC24PatchMailWithANewPassword(t *testing.T) {
	e := newMailEnv(t, false, mailtest.Options{})
	e.putPlatform(keptMail(), operator.MailConfigured)
	rec := e.do(adminCLI, http.MethodPatch, "/api/portal/mail", map[string]any{"password": "password-for-tests"})
	names := e.kube.SecretNames()
	if rec.Code != http.StatusOK || len(names) != 1 || e.mailSpec()["secretName"] != names[0] || e.mailSpec()["host"] != "smtp.example.org" {
		t.Errorf("PATCH = %d %s, secrets %v, spec.mail = %v", rec.Code, rec.Body, names, e.mailSpec())
	}
}

// R.C24: the result is checked as a body of PUT is, with the same refusals,
// and nothing is written.
func TestRC24PatchMailIsCheckedAsPutIs(t *testing.T) {
	for name, c := range map[string]struct {
		kept          map[string]any
		body          any
		code, message string
	}{
		"not set up, no sender": {nil, map[string]any{"host": "smtp.example.org"}, "mail_sender_missing", "Type the sender's address."},
		"not set up, no server": {nil, map[string]any{"from": "zaentrum@example.org"}, "mail_server_missing", "Type the name of the mail server."},
		"the server emptied":    {keptMail(), map[string]any{"host": ""}, "mail_server_missing", "Type the name of the mail server."},
		"a port that is none":   {keptMail(), map[string]any{"port": 0}, "mail_port_invalid", "The port is a number from 1 to 65535."},
		"a user with no password": {map[string]any{"host": "smtp.example.org", "from": "zaentrum@example.org"},
			map[string]any{"user": "mia"}, "mail_user_needs_password", "Type the password of this user."},
	} {
		t.Run("R.C24 "+name, func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			e.putPlatform(c.kept, operator.MailConfigured)
			refused(t, e.do(adminCLI, http.MethodPatch, "/api/portal/mail", c.body), http.StatusBadRequest, c.code, c.message)
			if n := len(e.writes()); n != 0 {
				t.Errorf("a refused PATCH wrote %d times", n)
			}
		})
	}
	t.Run("R.C24 a field PATCH does not know", func(t *testing.T) {
		e := newMailEnv(t, false, mailtest.Options{})
		e.putPlatform(keptMail(), operator.MailConfigured)
		if rec := e.do(adminCLI, http.MethodPatch, "/api/portal/mail", `{"secretName": "x"}`); rec.Code != http.StatusBadRequest || len(e.writes()) != 0 {
			t.Errorf("PATCH = %d %s", rec.Code, rec.Body)
		}
	})
	t.Run("R.C24 the admins' alone", func(t *testing.T) {
		e := newMailEnv(t, false, mailtest.Options{})
		e.putPlatform(keptMail(), operator.MailConfigured)
		if rec := e.do(viewerPortal, http.MethodPatch, "/api/portal/mail", map[string]any{}); rec.Code != http.StatusForbidden {
			t.Errorf("a viewer: %d", rec.Code)
		}
	})
}

// R.C24: portal-api declares the four commands, `mail set` calling PATCH, the
// password a secret input that is not required.
func TestRC24PortalDeclaresTheMailCommands(t *testing.T) {
	declared := map[string]Command{}
	for _, c := range ownDescriptor().Commands {
		declared[c.Name] = c
	}
	for _, want := range []struct {
		name, method, path string
		asks               bool
	}{
		{"mail", "GET", "/mail", false},
		{"mail set", "PATCH", "/mail", true},
		{"mail test", "POST", "/mail/test", false},
		{"mail remove", "DELETE", "/mail", true},
	} {
		c, ok := declared[want.name]
		if !ok || c.Method != want.method || c.Path != want.path || c.Role != "admin" || (len(c.Confirm) > 0) != want.asks {
			t.Errorf("portal-api declares %q as %s %s for admins, asking %v: %+v", want.name, want.method, want.path, want.asks, c)
		}
	}
	var inputs []string
	for _, p := range declared["mail set"].Params {
		inputs = append(inputs, flagName(p.Name))
		if secret := p.Name == "password"; p.Secret != secret || p.Required || len(p.Default) > 0 {
			t.Errorf("the password alone is a secret, and nothing is required or filled: %+v", p)
		}
	}
	if want := []string{"host", "port", "encryption", "from", "from-name", "user", "password", "alerts-to"}; !slices.Equal(inputs, want) {
		t.Errorf("mail set takes %v, want %v", inputs, want)
	}
	var body map[string]string
	if err := json.Unmarshal(declared["mail set"].Body, &body); err != nil || len(body) != len(inputs) {
		t.Errorf("each input goes into the body: %s", declared["mail set"].Body)
	}
	for _, p := range declared["mail set"].Params {
		if body[p.Name] != "{"+p.Name+"}" {
			t.Errorf("%s: %q", p.Name, body[p.Name])
		}
		if p.Name == "port" && string(p.Clear) != `"none"` {
			t.Errorf("--port none is the encryption's own port: %s", p.Clear)
		}
	}
	test := declared["mail test"]
	if len(test.Params) != 1 || !test.Params[0].Positional || !test.Params[0].Required || !strings.Contains(string(test.Output), "{message}") {
		t.Errorf("mail test takes the address as its argument and prints the answer: %+v", test)
	}
}

// R.C24: where the password's Secret is missing, `mail` says so in the mail
// page's words, and does not say that a password is kept.
func TestRC24MailSaysThePasswordIsMissing(t *testing.T) {
	var out struct {
		Fields []struct {
			Label string          `json:"label"`
			When  json.RawMessage `json:"when"`
		} `json:"fields"`
		Sections []json.RawMessage `json:"sections"`
	}
	for _, c := range ownDescriptor().Commands {
		if c.Name == "mail" {
			if err := json.Unmarshal(c.Output, &out); err != nil {
				t.Fatal(err)
			}
		}
	}
	kept := ""
	for _, f := range out.Fields {
		if f.Label == "password" {
			kept = string(f.When)
		}
	}
	if kept != `{"is":[false],"path":"secretMissing"}` {
		t.Errorf("the password is said to be kept only where its Secret is there: %q", kept)
	}
	want := `{"lines":[{"text":"The mail server's password is missing. Type it again."}],"when":{"is":[true],"path":"secretMissing"}}`
	if !slices.ContainsFunc(out.Sections, func(s json.RawMessage) bool { return string(s) == want }) {
		t.Errorf("mail prints %s: %s", want, out.Sections)
	}
}
