package pass

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// An addon from before the limits reads a pass that names them as it read
// one that didn't, and a pass from before them says to an addon that knows
// them that they are not known. The limits change nothing else of a pass.
func TestLimitsAndAddonsFromBeforeThem(t *testing.T) {
	k := mustKey(t)
	now := time.Now()
	before := For("https://media.example.org/api/portal", "requests", "user-mia", RoleUser, now)
	age := 12
	named := before.WithLimits([]string{"kids"}, &age)

	old, _ := k.Sign(before)
	limited, _ := k.Sign(named)
	keys := set(t, []json.RawMessage{k.Public()})

	got, err := check(old, keys, "requests", now)
	if err != nil || got.Limited != nil || got.Libraries != nil || got.MaxRating != nil {
		t.Errorf("a pass from before the limits: %+v, %v", got, err)
	}
	got, err = check(limited, keys, "requests", now)
	if err != nil || got.Limited == nil || !*got.Limited || !slices.Equal(got.Libraries, []string{"kids"}) || got.MaxRating == nil || *got.MaxRating != 12 {
		t.Errorf("a pass that names the limits: %+v, %v", got, err)
	}
	if got.Iss != before.Iss || got.Aud != before.Aud || got.Sub != before.Sub || got.Role != before.Role || got.Iat != before.Iat || got.Exp != before.Exp {
		t.Errorf("the limits changed the pass: %+v, from %+v", got, before)
	}

	// What an addon from before them reads of a pass.
	var std jwt.Claims
	var p struct {
		Subject string `json:"sub"`
		Role    string `json:"role"`
	}
	tok, err := jwt.ParseSigned(limited, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatal(err)
	}
	if err := tok.Claims(keys.Key(k.ID)[0].Key, &std, &p); err != nil || p.Subject != "user-mia" || p.Role != RoleUser {
		t.Errorf("an addon from before the limits reads %+v, %v", p, err)
	}
	if err := std.Validate(jwt.Expected{AnyAudience: jwt.Audience{"requests"}, Time: now}); err != nil {
		t.Errorf("an addon from before the limits: %v", err)
	}
}
