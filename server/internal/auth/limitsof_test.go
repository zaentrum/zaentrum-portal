package auth

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Each limit is read as chino-api reads it, a claim gone wrong as the
// strictest value; claims that can't be read say nothing, whatever the
// token was made for.
func TestLimitsOfAToken(t *testing.T) {
	if l := limitsOf(func(any) error { return errors.New("the claims can't be read") }, true); l != nil {
		t.Errorf("claims that can't be read: %+v, and not known", l)
	}
	for payload, want := range map[string]string{
		`{}`:                                 `{"Libraries":null,"MaxRating":null}`,
		`{"libraries":["kids","shows-2"]}`:   `{"Libraries":["kids","shows-2"],"MaxRating":null}`,
		`{"libraries":[]}`:                   `{"Libraries":[],"MaxRating":null}`,
		`{"libraries":null}`:                 `{"Libraries":[],"MaxRating":null}`,
		`{"libraries":["kids",null]}`:        `{"Libraries":[],"MaxRating":null}`,
		`{"libraries":["kids","No Id"]}`:     `{"Libraries":[],"MaxRating":null}`,
		`{"max_rating":12}`:                  `{"Libraries":null,"MaxRating":12}`,
		`{"max_rating":12.0}`:                `{"Libraries":null,"MaxRating":12}`,
		`{"max_rating":1.2e1}`:               `{"Libraries":null,"MaxRating":12}`,
		`{"max_rating":12.0000000000000001}`: `{"Libraries":null,"MaxRating":0}`,
		`{"max_rating":-1}`:                  `{"Libraries":null,"MaxRating":0}`,
		`{"max_rating":"12"}`:                `{"Libraries":null,"MaxRating":0}`,
		`{"max_rating":null}`:                `{"Libraries":null,"MaxRating":0}`,
		`{"max_rating":1e999999999}`:         `{"Libraries":null,"MaxRating":0}`,
		`{"max_rating":4294967296}`:          `{"Libraries":null,"MaxRating":0}`,
	} {
		token := strings.Replace(`{"auth_time":1800000000,`+payload[1:], ",}", "}", 1)
		got, _ := json.Marshal(limitsOf(func(v any) error { return json.Unmarshal([]byte(token), v) }, true))
		if string(got) != want {
			t.Errorf("%s: %s, want %s", payload, got, want)
		}
	}
}

// Without the platform's audience set, no token is taken to say that its
// person has no limit.
func TestWithoutAnAudienceNoLimitIsNotKnown(t *testing.T) {
	read := func(v any) error { return json.Unmarshal([]byte(`{"auth_time":1800000000}`), v) }
	if l := (&JWTVerifier{}).limits(read, []string{""}); l != nil {
		t.Errorf("no audience is set: %+v", l)
	}
	if l := (&JWTVerifier{audience: "chino"}).limits(read, []string{"account", "chino"}); l == nil {
		t.Error("a token for the platform's audience says nothing")
	}
}
