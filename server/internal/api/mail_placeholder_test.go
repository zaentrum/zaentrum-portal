package api

import (
	"net/http"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// R.C3: a placeholder address is refused for the sender and for a further
// address, as the test mail refuses one.
func TestRC3SaveRefusesPlaceholderAddresses(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"the sender":        {"from": "admin@zaentrum.local"},
		"a further address": {"alertsTo": []any{"ops@example.org", "Admin@ZAENTRUM.Local"}},
	} {
		for _, method := range []string{http.MethodPut, http.MethodPatch} {
			t.Run("R.C3 "+method+" "+name, func(t *testing.T) {
				e := newMailEnv(t, false, mailtest.Options{})
				e.putPlatform(keptMail(), operator.MailConfigured)
				body := asGiven(change)
				if method == http.MethodPut {
					body = changedMail(pageBody(keptMail()), change)
				}
				refused(t, e.do(adminPortal, method, "/api/portal/mail", body), http.StatusBadRequest, "address_placeholder",
					"This address is a placeholder: nothing is sent to it. Type another.")
				if len(e.writes()) != 0 {
					t.Errorf("a refused %s wrote %v", method, e.writes())
				}
			})
		}
	}
}
