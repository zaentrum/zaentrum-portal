package auth

import (
	"encoding/json"
	"errors"
	"testing"
)

// The limits of a token whose claims did not decode as a whole are read on
// their own; where that read fails too, nothing says the account has no
// limit, so it counts as limited by both.
func TestLimitsThatCannotBeReadCount(t *testing.T) {
	capped, listed := limitsAlone(func(any) error { return errors.New("the claims can't be read") })
	if !capped || !listed {
		t.Errorf("unreadable claims: capped %v, listed %v", capped, listed)
	}
	for payload, want := range map[string][2]bool{
		`{}`:                                  {false, false},
		`{"max_rating": 12}`:                  {true, false},
		`{"libraries": ["kids"]}`:             {false, true},
		`{"libraries": null}`:                 {false, true},
		`{"max_rating": 0, "libraries": []}`:  {true, true},
		`{"realm_access": 1, "libraries": 1}`: {false, true},
	} {
		capped, listed := limitsAlone(func(v any) error { return json.Unmarshal([]byte(payload), v) })
		if got := [2]bool{capped, listed}; got != want {
			t.Errorf("%s: capped and listed %v, want %v", payload, got, want)
		}
		var c claims
		_ = json.Unmarshal([]byte(payload), &c)
		p := principalOf("s", c)
		if got := [2]bool{p.RatingCapped, p.LibraryLimited}; got != want {
			t.Errorf("%s: the principal is capped and listed %v, want %v", payload, got, want)
		}
	}
}
