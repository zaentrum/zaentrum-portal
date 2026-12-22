package mail

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
)

// R.C3: a server that quotes what it was sent quotes a password. The words it
// refuses with, which the admin who sends the test mail is shown, hold none:
// neither as it is nor in the base64 forms it travels in.
func TestRC3TheServersWordsHoldNoPassword(t *testing.T) {
	const user, password = "zaentrum@example.org", "open sesame 42?>"
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	bare := func(s string) string { return base64.RawStdEncoding.EncodeToString([]byte(s)) }
	plain := "\x00" + user + "\x00" + password
	for name, quoted := range map[string]string{
		"as it is":                    password,
		"in base64, as LOGIN":         b64(password),
		"in base64 without padding":   bare(password),
		"in base64, as PLAIN":         b64(plain),
		"PLAIN's without padding":     bare(plain),
		"twice, among other words":    password + " and " + b64(plain),
		"at the end of what is shown": strings.Repeat("x", maxServerWords-50) + " " + b64(plain),
	} {
		t.Run(name, func(t *testing.T) {
			srv := mailtest.Start(t, mailtest.Options{
				Auth: []string{"PLAIN"}, User: user, Password: password,
				Replies: map[string]string{"MAIL": "454 4.7.0 try later: " + quoted},
			})
			f := failure(t, send(t, sender(srv, None, user, password)))
			if f.Reason != Answered || !strings.HasPrefix(f.Words, "4.7.0 try later: ") {
				t.Fatalf("%s %q", f.Reason, f.Words)
			}
			for _, secret := range []string{password, bare(password), bare(plain), "sesame", b64(password)[:8], b64(plain)[:8]} {
				if strings.Contains(f.Words, secret) || strings.Contains(f.Sentence(), secret) {
					t.Errorf("the words hold %q: %q", secret, f.Words)
				}
			}
		})
	}
}

// R.C3: replacing is not enough everywhere. A server that refuses the sign-in
// has just been sent the password and may quote it cut, over two lines or in
// capitals; and a short password turns harmless words into “[password]”, which
// tells what it is. There the words are the reply's code alone.
func TestRC3AFailedSignInOrAShortPasswordShowsTheCodeAlone(t *testing.T) {
	const user = "zaentrum@example.org"
	const long = "correct-horse-battery-staple-0123456789"
	plain := base64.StdEncoding.EncodeToString([]byte("\x00" + user + "\x00" + long))
	for name, c := range map[string]struct{ password, at, reply string }{
		"sign-in, one letter, not quoted":    {"e", "AUTH", "454 4.7.0 Temporary authentication failure, please try later"},
		"sign-in, a word of the reply":       {"password", "AUTH", "454 4.7.0 password check unavailable"},
		"sign-in, PLAIN's line cut":          {long, "AUTH", "454 4.7.0 rejected: AUTH PLAIN " + plain[:60] + "..."},
		"sign-in, PLAIN's over two lines":    {long, "AUTH", "454-4.7.0 rejected: " + plain[:40] + "\r\n454 4.7.0 " + plain[40:]},
		"sign-in, the password cut":          {long, "AUTH", "454 4.7.0 rejected: " + long[:20] + "..."},
		"sign-in, the password in capitals":  {long, "AUTH", "454 4.7.0 rejected: " + strings.ToUpper(long)},
		"sign-in, the password as it is":     {long, "AUTH", "454 4.7.0 rejected: " + long},
		"later, a short password":            {"later", "MAIL", "454 4.7.0 please try later"},
		"later, seven characters":            {"sevench", "MAIL", "454 4.7.0 rejected: sevench"},
		"later, seven characters, two bytes": {"üüüüüüü", "MAIL", "454 4.7.0 rejected: üüüüüüü"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := mailtest.Start(t, mailtest.Options{
				Auth: []string{"PLAIN"}, User: user, Password: c.password,
				Replies: map[string]string{c.at: c.reply},
			})
			f := failure(t, send(t, sender(srv, None, user, c.password)))
			if f.Reason != Answered || f.Words != "454" || f.Sentence() != "The mail server answered: 454" {
				t.Errorf("%s %q, %q", f.Reason, f.Words, f.Sentence())
			}
		})
	}
}

// R.C3: eight characters, or a server that asks for no sign-in: the server's
// words stand, the password replaced where there is one.
func TestRC3TheServersWordsStandOtherwise(t *testing.T) {
	for name, c := range map[string]struct{ user, password, want string }{
		"eight characters": {"zaentrum@example.org", "eight-ch", "4.7.0 no room for [password]"},
		"no user":          {"", "", "4.7.0 no room for eight-ch"},
	} {
		t.Run(name, func(t *testing.T) {
			o := mailtest.Options{Replies: map[string]string{"MAIL": "454 4.7.0 no room for eight-ch"}}
			if c.user != "" {
				o.Auth, o.User, o.Password = []string{"PLAIN"}, c.user, c.password
			}
			srv := mailtest.Start(t, o)
			if f := failure(t, send(t, sender(srv, None, c.user, c.password))); f.Words != c.want {
				t.Errorf("words = %q, want %q", f.Words, c.want)
			}
		})
	}
}
