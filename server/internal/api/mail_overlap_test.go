package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// ownMail is mail pointed at a server of one admin's own, with their password.
func ownMail() map[string]any {
	return changedMail(keptMail(), map[string]any{"host": "other.example.net", "secretName": "zaentrum-mail-own"})
}

// realMail is the platform's mail server, with the password another admin
// typed for it.
func realMail() map[string]any {
	return changedMail(keptMail(), map[string]any{"secretName": "zaentrum-mail-real"})
}

// atPatch runs meanwhile as a patch reaches the cluster, before the cluster
// sees it: the nth patch, or each one for n 0.
func (e *mailEnv) atPatch(n int, meanwhile func()) {
	next, seen := e.kube.Config.Handler, 0
	e.kube.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			if seen++; n == 0 || seen == n {
				meanwhile()
			}
		}
		next.ServeHTTP(w, r)
	})
}

// touch writes the platform's resource as it is, as the operator's status
// writes do: its resourceVersion moves.
func (e *mailEnv) touch() { e.kube.Put("zaentrums", e.kube.Object("zaentrums", "zaentrum")) }

// keptAs: the resource names want's server, sign-in and Secret.
func (e *mailEnv) keptAs(want map[string]any) {
	e.t.Helper()
	got := e.mailSpec()
	for _, k := range []string{"host", "port", "encryption", "user", "secretName", "fromName"} {
		if a, b := fmt.Sprint(got[k]), fmt.Sprint(want[k]); a != b {
			e.t.Errorf("spec.mail.%s = %s, want %s", k, a, b)
		}
	}
}

// A body may take as long as its sender likes. The settings a save is checked
// against are read once the body is in: what another admin saved meanwhile
// counts, their password with it.
func TestRC3ASaveHeldOpenCannotMoveTheKeptPassword(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			e.putPlatform(ownMail(), operator.MailConfigured)
			srv := httptest.NewServer(e.h)
			defer srv.Close()

			body, send := io.Pipe()
			req, err := http.NewRequest(method, srv.URL+"/api/portal/mail", body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, adminPortal))
			answer := make(chan string, 1)
			go func() {
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					answer <- "no answer: " + err.Error()
					return
				}
				defer res.Body.Close()
				b, _ := io.ReadAll(res.Body)
				answer <- res.Status + " " + string(b)
			}()
			calls := len(e.kube.Calls())
			_, _ = send.Write([]byte(`{"host":"other.example.net","port":2525,"encryption":"tls","from":"zaentrum@example.org",`))
			// Time for a request that reads the settings before its body to have
			// read them.
			for i := 0; i < 50 && len(e.kube.Calls()) == calls; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			e.putPlatform(realMail(), operator.MailConfigured)
			_, _ = send.Write([]byte(`"user":"zaentrum@example.org"}`))
			_ = send.Close()

			if got := <-answer; !strings.HasPrefix(got, "400 ") || !strings.Contains(got, passwordNeededCode) {
				t.Errorf("answer = %s, want the refusal %s", got, passwordNeededCode)
			}
			e.keptAs(realMail())
		})
	}
}

// Another admin's save between the read and the write: the write is refused by
// the cluster, and the check runs again on what stands now.
func TestRC3ASaveThatOverlapsAnotherIsCheckedAgain(t *testing.T) {
	for name, at := range map[string]int{"before the dry run": 1, "before the write": 2} {
		t.Run(name, func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			e.putPlatform(ownMail(), operator.MailConfigured)
			e.atPatch(at, func() { e.putPlatform(realMail(), operator.MailConfigured) })
			// A PATCH lays its fields over what stands: the name alone goes to
			// the server that is there now.
			rec := e.do(adminPortal, http.MethodPatch, "/api/portal/mail", map[string]any{"fromName": "Mine"})
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
			}
			e.keptAs(changedMail(realMail(), map[string]any{"fromName": "Mine"}))
		})
		t.Run(name+", the whole setting", func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			e.putPlatform(ownMail(), operator.MailConfigured)
			e.atPatch(at, func() { e.putPlatform(realMail(), operator.MailConfigured) })
			rec := e.do(adminPortal, http.MethodPut, "/api/portal/mail", pageBody(ownMail()))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), passwordNeededCode) {
				t.Errorf("PUT = %d %s, want the refusal %s", rec.Code, rec.Body, passwordNeededCode)
			}
			e.keptAs(realMail())
		})
	}
}

// The operator writes its status meanwhile: the save is checked again and goes
// through, with one Secret for its password.
func TestRC3ASaveGoesThroughAsTheStatusChanges(t *testing.T) {
	for name, at := range map[string]int{"before the dry run": 1, "before the write": 2} {
		t.Run(name, func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			e.putPlatform(keptMail(), operator.MailConfigured)
			e.atPatch(at, e.touch)
			body := pageBody(keptMail())
			body["password"] = "a-new-password"
			rec := e.do(adminPortal, http.MethodPut, "/api/portal/mail", body)
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
			}
			names := e.kube.SecretNames()
			if len(names) != 1 || e.mailSpec()["secretName"] != names[0] {
				t.Errorf("secretName %v, Secrets %v", e.mailSpec()["secretName"], names)
			}
		})
	}
}

// A password goes where its sender saw it go. A PATCH that brings one and does
// not name the whole sign-in takes the rest from what stands, so a try after
// another admin's save could lay the password over their server, port, user or
// encryption: it is refused instead. What changes nothing of that is tried
// again and goes through.
func TestRC3ARetryDoesNotMoveATypedPassword(t *testing.T) {
	alone := map[string]any{"password": "a-new-password"}
	for name, c := range map[string]struct {
		body  map[string]any
		other map[string]any
		moved bool
	}{
		"the server": {alone, map[string]any{"host": "other.example.net"}, true},
		"the port":   {alone, map[string]any{"port": 2526}, true},
		"the user":   {alone, map[string]any{"user": "other@example.org"}, true},
		"the encryption, the server named with the password": {
			map[string]any{"host": "smtp.example.org", "password": "a-new-password"}, map[string]any{"encryption": "none"}, true},
		"the sender alone": {alone, map[string]any{"fromName": "Theirs"}, false},
	} {
		for at, when := range map[int]string{1: "before the dry run", 2: "before the write"} {
			t.Run(name+", "+when, func(t *testing.T) {
				e := newMailEnv(t, false, mailtest.Options{})
				e.putPlatform(keptMail(), operator.MailConfigured)
				theirs := changedMail(keptMail(), c.other)
				done := false
				e.atPatch(at, func() {
					if !done {
						done = true
						e.putPlatform(theirs, operator.MailConfigured)
					}
				})
				rec := e.do(adminCLI, http.MethodPatch, "/api/portal/mail", c.body)
				if !c.moved {
					names := e.kube.SecretNames()
					if rec.Code != http.StatusOK || len(names) != 1 {
						t.Fatalf("PATCH = %d %s, Secrets %v", rec.Code, rec.Body, names)
					}
					e.keptAs(changedMail(theirs, map[string]any{"secretName": names[0]}))
					return
				}
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"error":"mail_resource_busy"`) {
					t.Errorf("PATCH = %d %s, want mail_resource_busy", rec.Code, rec.Body)
				}
				e.keptAs(theirs)
			})
		}
	}
}

// A resource that changes under every try is refused, as the portal refuses
// elsewhere, and nothing is written.
func TestRC3ASaveOfSettingsThatKeepChangingIsRefused(t *testing.T) {
	e := newMailEnv(t, false, mailtest.Options{})
	e.putPlatform(keptMail(), operator.MailConfigured)
	e.atPatch(0, e.touch)
	rec := e.do(adminPortal, http.MethodPatch, "/api/portal/mail", map[string]any{"fromName": "Mine"})
	want := `"error":"mail_resource_busy","message":"The platform's settings changed meanwhile. Try again."`
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("PATCH = %d %s", rec.Code, rec.Body)
	}
	e.keptAs(keptMail())
	patches := 0
	for _, c := range e.kube.Calls() {
		if c.Method == http.MethodPatch {
			patches++
		}
	}
	if patches != updateAttempts {
		t.Errorf("%d tries, want %d", patches, updateAttempts)
	}
}

// A write holds the Secret's name with the server it belongs to, on the
// version of the resource it was checked against. No Secret is deleted: one
// the resource stops naming is the operator's.
func TestRC3AWriteNamesTheSecretWithItsServer(t *testing.T) {
	e := newMailEnv(t, false, mailtest.Options{})
	e.putPlatform(keptMail(), operator.MailConfigured)
	version := e.kube.Object("zaentrums", "zaentrum")["metadata"].(map[string]any)["resourceVersion"].(string)
	rec := e.do(adminPortal, http.MethodPatch, "/api/portal/mail", map[string]any{"fromName": "Mine"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	writes := e.writes()
	if len(writes) != 2 {
		t.Fatalf("writes = %+v", writes)
	}
	for _, w := range writes {
		for _, part := range []string{
			`"resourceVersion":"` + version + `"`, `"secretName":"zaentrum-mail-kept1"`,
			`"host":"smtp.example.org"`, `"port":2525`, `"encryption":"tls"`, `"user":"zaentrum@example.org"`,
		} {
			if !strings.Contains(string(w.Body), part) {
				t.Errorf("the patch lacks %s: %s", part, w.Body)
			}
		}
	}

	// A new password, twice: the Secret of the first save stays.
	body := pageBody(keptMail())
	body["password"] = "a-new-password"
	for range 2 {
		if rec := e.do(adminPortal, http.MethodPut, "/api/portal/mail", body); rec.Code != http.StatusOK {
			t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
		}
	}
	names := e.kube.SecretNames()
	if len(names) != 2 || !slices.Contains(names, e.mailSpec()["secretName"].(string)) {
		t.Errorf("secretName %v, Secrets %v", e.mailSpec()["secretName"], names)
	}
	for _, w := range e.writes() {
		if w.Method == http.MethodDelete {
			t.Errorf("deleted: %s", w.Path)
		}
	}
}

// Single requests and pairs of requests: none leaves the kept password with
// another server than the one it was typed for, or with weaker encryption.
func TestRC3NoRequestMovesTheKeptPassword(t *testing.T) {
	type step struct{ method, body string }
	patch := func(body string) step { return step{http.MethodPatch, body} }
	put := func(host, encryption, port, user string) step {
		return step{http.MethodPut, `{"host":` + host + `,"port":` + port + `,"encryption":` + encryption + `,"from":"zaentrum@example.org","user":` + user + `}`}
	}
	for name, c := range map[string]struct {
		saved map[string]any
		steps []step
	}{
		"a key in capitals":             {nil, []step{patch(`{"HOST":"mail.example.net"}`)}},
		"a second key of the same name": {nil, []step{patch(`{"host":"smtp.example.org","Host":"mail.example.net"}`)}},
		"two last dots":                 {nil, []step{patch(`{"host":"smtp.example.org.."}`)}},
		"a port in the name":            {nil, []step{patch(`{"host":"smtp.example.org:25"}`)}},
		"brackets round another name":   {nil, []step{patch(`{"host":"[mail.example.net]"}`)}},
		"a kelvin sign":                 {nil, []step{patch("{\"host\":\"\u212Aost.example.org\"}")}},
		"the user removed, the server changed, the user back": {nil, []step{patch(`{"user":""}`), patch(`{"host":"mail.example.net"}`), patch(`{"user":"zaentrum@example.org"}`)}},
		"a user of null":                       {nil, []step{patch(`{"user":null,"host":"mail.example.net"}`)}},
		"a user of one space":                  {nil, []step{patch(`{"user":" ","host":"mail.example.net"}`), patch(`{"user":"zaentrum@example.org"}`)}},
		"stronger, then weaker than typed for": {map[string]any{"encryption": "starttls"}, []step{patch(`{"encryption":"tls"}`), patch(`{"encryption":"none"}`)}},
		"a saved encryption nobody knows":      {map[string]any{"encryption": "ssl"}, []step{patch(`{"encryption":"starttls"}`)}},
		"a saved port left out, then another":  {map[string]any{"port": nil}, []step{patch(`{"port":2526}`)}},
		"put without a user, then with one":    {nil, []step{put(`"mail.example.net"`, `"none"`, `25`, `""`), put(`"mail.example.net"`, `"none"`, `25`, `"zaentrum@example.org"`)}},
		"an IPv4 address mapped":               {map[string]any{"host": "192.0.2.7"}, []step{patch(`{"host":"::ffff:192.0.2.7"}`)}},
		"an IPv6 address written another way":  {map[string]any{"host": "2001:db8::1"}, []step{patch(`{"host":"2001:db8:0:0:0:0:0:1"}`)}},
		"the server changed, then back":        {nil, []step{patch(`{"host":"mail.example.net"}`), patch(`{"host":"smtp.example.org"}`)}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMailEnv(t, false, mailtest.Options{})
			saved := changedMail(keptMail(), c.saved)
			e.putPlatform(saved, operator.MailConfigured)
			for _, s := range c.steps {
				e.do(adminPortal, s.method, "/api/portal/mail", s.body)
			}
			got := e.mailSpec()
			if user, _ := got["user"].(string); user == "" || got["secretName"] == nil {
				return // nobody signs in with it
			}
			host, was := fmt.Sprint(got["host"]), fmt.Sprint(saved["host"])
			if !strings.EqualFold(strings.TrimRight(host, "."), was) {
				t.Errorf("the password of %s now goes to %s", was, host)
			}
			if saved["encryption"] == "starttls" && got["encryption"] == "none" {
				t.Errorf("the password now goes unencrypted")
			}
		})
	}
}
