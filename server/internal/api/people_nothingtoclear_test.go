package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// P.C18, portal#135: each clearing says when there is nothing to clear, by
// the person's document its plan reads: then zae asks nothing. A state nobody
// can tell is none that says so.
func TestPC18NothingToClearIsKnownFromThePlan(t *testing.T) {
	e := newLockEnv(t)
	nothing := func(command string) bool {
		t.Helper()
		for _, c := range ownDescriptor().Commands {
			if c.Name != command {
				continue
			}
			var confirm struct {
				Done *planStop `json:"done"`
			}
			if err := json.Unmarshal(c.Confirm, &confirm); err != nil {
				t.Fatal(err)
			}
			rec := e.do(adminCLI, http.MethodGet, "/api/portal/people/username:mia", nil)
			plan, err := decodedJSON(rec.Body.Bytes())
			if rec.Code != http.StatusOK || err != nil {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			return confirm.Done != nil && confirm.Done.holds(plan, nil)
		}
		t.Fatalf("no command %q", command)
		return false
	}
	is := func(code, factor bool) {
		t.Helper()
		if got := nothing("people clear-code"); got != code {
			t.Errorf("clear-code: nothing to do %v, want %v", got, code)
		}
		if got := nothing("people remove-second-factor"); got != factor {
			t.Errorf("remove-second-factor: nothing to do %v, want %v", got, factor)
		}
	}

	is(true, true)
	e.lock.setCode(e.mia, time.Now())
	e.kc.AddCredential(e.mia, "otp")
	is(false, false)
	// chino-api does not say: a clearing can succeed then, so it is asked.
	e.lock.answer(http.StatusServiceUnavailable, "")
	is(false, false)
}
