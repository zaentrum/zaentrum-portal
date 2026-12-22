package api

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// #82: an account is gone only where the identity provider itself answers that
// it has no such user and answers a read of the realm's users too, and there
// only where the read of it answers that very account. After every other
// answer the code stays and the id stays open.
func TestOnlyTheProviderSaysAnAccountIsGone(t *testing.T) {
	const noUser = `{"error":"User not found"}`
	type answer struct {
		status int
		body   string
	}
	for name, tc := range map[string]struct{ read, list answer }{
		"an empty 404":  {read: answer{404, ""}},
		"a 404 page":    {read: answer{404, "<html><body><h1>404 Not Found</h1></body></html>"}},
		"no such realm": {read: answer{404, `{"error":"Realm not found.  Did you type in a bad URL?"}`}},

		"the realm's users are not found":    {read: answer{404, noUser}, list: answer{404, ""}},
		"the realm's users are answered not": {read: answer{404, noUser}, list: answer{200, ""}},
		"the realm lists nobody":             {read: answer{404, noUser}, list: answer{200, "[]"}},

		"a 200 without a body": {read: answer{200, ""}},
		"a 200 with no user":   {read: answer{200, "{}"}},
		"another account":      {read: answer{200, `{"id":"another-account","username":"mia"}`}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			e.lock.setCode(e.mia, time.Now())
			e.codes().left(e.mia, time.Now().Add(-time.Hour))
			e.interceptAll(func(w http.ResponseWriter, r *http.Request) bool {
				var say answer
				switch {
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/users/"+e.mia):
					say = tc.read
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/users") && r.URL.Query().Get("max") == "1":
					say = tc.list
				}
				if say.status == 0 {
					return false
				}
				w.WriteHeader(say.status)
				_, _ = io.WriteString(w, say.body)
				return true
			})
			e.opens()
			if n := len(e.lock.seen()); n != 0 || !e.lock.hasCode(e.mia) {
				t.Errorf("chino-api was asked %d times to clear the code of an account that may be there", n)
			}
			if open := e.codes().open(); !slices.Equal(open, []string{e.mia}) {
				t.Errorf("open: %v", open)
			}
		})
	}
}
