package api

import (
	"net/http"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// R.C3: the password kept belongs to the server it was typed for. Another
// server, port or user, or a weaker encryption, without a password is refused
// and writes nothing, on PUT and on PATCH.

// pageBody is what the mail page sends for a resource: every setting it has,
// and no password.
func pageBody(spec map[string]any) map[string]any {
	b := map[string]any{}
	for k, v := range spec {
		if k != "secretName" {
			b[k] = v
		}
	}
	return b
}

// asGiven is what a PATCH of change holds, a map of its own.
func asGiven(change map[string]any) map[string]any {
	b := map[string]any{}
	for k, v := range change {
		b[k] = v
	}
	return b
}

// changedMail is spec with change laid over it; nil takes a key away.
func changedMail(spec, change map[string]any) map[string]any {
	for k, v := range change {
		if v == nil {
			delete(spec, k)
		} else {
			spec[k] = v
		}
	}
	return spec
}

const (
	passwordNeededCode = "mail_password_needed"
	passwordNeeded     = "password: needed for a new server"
)

func TestRC3TheKeptPasswordStaysWithItsServer(t *testing.T) {
	starttls := func() map[string]any { return changedMail(keptMail(), map[string]any{"encryption": "starttls"}) }
	noPort := func() map[string]any { return changedMail(keptMail(), map[string]any{"port": nil}) }
	noUser := func() map[string]any { return changedMail(keptMail(), map[string]any{"user": nil}) }
	for name, c := range map[string]struct {
		kept   func() map[string]any
		change map[string]any
	}{
		"another server":                        {keptMail, map[string]any{"host": "mail.example.net"}},
		"a longer name that starts the same":    {keptMail, map[string]any{"host": "smtp.example.org.example.net"}},
		"an address instead of the name":        {keptMail, map[string]any{"host": "192.0.2.7"}},
		"another port":                          {keptMail, map[string]any{"port": 25}},
		"the port left to the encryption":       {keptMail, map[string]any{"port": nil}},
		"another encryption's own port":         {noPort, map[string]any{"encryption": "starttls"}},
		"another user":                          {keptMail, map[string]any{"user": "mia@example.org"}},
		"the user in other letters":             {keptMail, map[string]any{"user": "Zaentrum@example.org"}},
		"TLS from the start to STARTTLS":        {keptMail, map[string]any{"encryption": "starttls"}},
		"TLS from the start to none":            {keptMail, map[string]any{"encryption": "none"}},
		"TLS from the start to the default":     {keptMail, map[string]any{"encryption": nil}},
		"STARTTLS to none":                      {starttls, map[string]any{"encryption": "none"}},
		"a user added where a password is kept": {noUser, map[string]any{"user": "mia@example.org"}},
	} {
		for _, method := range []string{http.MethodPut, http.MethodPatch} {
			t.Run("R.C3 "+method+" "+name, func(t *testing.T) {
				e := newMailEnv(t, false, mailtest.Options{})
				e.putPlatform(c.kept(), operator.MailConfigured)
				body := asGiven(c.change)
				if method == http.MethodPut {
					body = changedMail(pageBody(c.kept()), c.change)
				}
				for _, password := range []any{"left out", nil, ""} {
					if password != "left out" {
						body["password"] = password
					}
					refused(t, e.do(adminPortal, method, "/api/portal/mail", body), http.StatusBadRequest, passwordNeededCode, passwordNeeded)
				}
				if len(e.writes()) != 0 || len(e.kube.SecretNames()) != 0 || !jsonEqual(e.mailSpec(), c.kept()) {
					t.Errorf("a refused %s wrote %v", method, e.writes())
				}
			})
			t.Run("R.C3 "+method+" "+name+", with the password", func(t *testing.T) {
				e := newMailEnv(t, false, mailtest.Options{})
				e.putPlatform(c.kept(), operator.MailConfigured)
				body := asGiven(c.change)
				if method == http.MethodPut {
					body = changedMail(pageBody(c.kept()), c.change)
				}
				body["password"] = "password-for-tests"
				rec := e.do(adminPortal, method, "/api/portal/mail", body)
				names := e.kube.SecretNames()
				if rec.Code != http.StatusOK || len(names) != 1 || e.mailSpec()["secretName"] != names[0] {
					t.Errorf("%s = %d %s, secrets %v, spec.mail %v", method, rec.Code, rec.Body, names, e.mailSpec())
				}
			})
		}
	}
}

func TestRC3TheKeptPasswordStaysWhereTheServerStays(t *testing.T) {
	starttls := func() map[string]any { return changedMail(keptMail(), map[string]any{"encryption": "starttls"}) }
	noPort := func() map[string]any { return changedMail(keptMail(), map[string]any{"port": nil}) }
	for name, c := range map[string]struct {
		kept   func() map[string]any
		change map[string]any
	}{
		"the server in other letters":              {keptMail, map[string]any{"host": "SMTP.Example.ORG"}},
		"the server with its last dot":             {keptMail, map[string]any{"host": "smtp.example.org."}},
		"the default port written out":             {noPort, map[string]any{"port": 465}},
		"a stronger encryption on the same port":   {starttls, map[string]any{"encryption": "tls"}},
		"the sender and the further addresses":     {keptMail, map[string]any{"from": "media@example.org", "fromName": "Media", "alertsTo": []any{"a@example.org"}}},
		"the user removed with another server":     {keptMail, map[string]any{"user": nil, "host": "mail.example.net"}},
		"the user removed with no encryption":      {keptMail, map[string]any{"user": nil, "encryption": "none", "port": 25}},
		"nothing changed, the password left empty": {keptMail, map[string]any{}},
	} {
		for _, method := range []string{http.MethodPut, http.MethodPatch} {
			t.Run("R.C3 "+method+" "+name, func(t *testing.T) {
				e := newMailEnv(t, false, mailtest.Options{})
				e.putPlatform(c.kept(), operator.MailConfigured)
				var body map[string]any
				if method == http.MethodPut {
					body = changedMail(pageBody(c.kept()), c.change)
				} else {
					body = map[string]any{}
					for k, v := range c.change {
						if v == nil && k == "user" {
							v = ""
						}
						body[k] = v
					}
				}
				rec := e.do(adminPortal, method, "/api/portal/mail", body)
				if rec.Code != http.StatusOK || len(e.kube.SecretNames()) != 0 || e.mailSpec()["secretName"] != "zaentrum-mail-kept1" {
					t.Errorf("%s = %d %s, spec.mail %v", method, rec.Code, rec.Body, e.mailSpec())
				}
			})
		}
	}
}

// Removing the user opens no way round: the user that comes back asks for the
// password again.
func TestRC3TheUserThatComesBackNeedsThePassword(t *testing.T) {
	e := newMailEnv(t, false, mailtest.Options{})
	e.putPlatform(keptMail(), operator.MailConfigured)
	if rec := e.do(adminPortal, http.MethodPatch, "/api/portal/mail", map[string]any{"user": "", "host": "mail.example.net"}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	refused(t, e.do(adminPortal, http.MethodPatch, "/api/portal/mail", map[string]any{"user": "zaentrum@example.org"}),
		http.StatusBadRequest, passwordNeededCode, passwordNeeded)
}
