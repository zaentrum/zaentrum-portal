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
			for _, at := range []string{"AUTH", "MAIL"} {
				srv := mailtest.Start(t, mailtest.Options{
					Auth: []string{"PLAIN"}, User: user, Password: password,
					Replies: map[string]string{at: "454 4.7.0 try later: " + quoted},
				})
				f := failure(t, send(t, sender(srv, None, user, password)))
				if f.Reason != Answered || !strings.HasPrefix(f.Words, "4.7.0 try later: ") {
					t.Fatalf("at %s: %s %q", at, f.Reason, f.Words)
				}
				for _, secret := range []string{password, bare(password), bare(plain), "sesame", b64(password)[:8], b64(plain)[:8]} {
					if strings.Contains(f.Words, secret) || strings.Contains(f.Sentence(), secret) {
						t.Errorf("at %s, the words hold %q: %q", at, secret, f.Words)
					}
				}
			}
		})
	}
}
