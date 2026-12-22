package auth

import (
	"encoding/json"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Limits are what a person is limited to, as their token's claims libraries
// and max_rating say it, each read as chino-api reads it. A claim that is not
// what the realm puts there counts as the strictest value, so a claim gone
// wrong shows less, never more. The zero value is no limit.
type Limits struct {
	// Libraries are the ids of the libraries the person sees: nil for every
	// library, empty for none.
	Libraries []string
	// MaxRating is the age the person is capped at; nil for no cap.
	MaxRating *int
}

// limitsOf reads the limits of a verified token from its claims, with read;
// nil where they are not known.
//
// The realm leaves out the claim of a limit a person doesn't have, and so
// does a token of a client that maps no limits. Two things together tell them
// apart: the token is made for the platform's audience (platform), as those
// of the clients that map a person's limits are, and it carries auth_time,
// which the realm Job maps last, after every limit. The audience alone
// doesn't: a client of an older realm has it before the Job maps the limits,
// and keeps it where the Job stops half way. In a token with both, a claim
// left out is no limit; in any other it says nothing.
func limitsOf(read func(any) error, platform bool) *Limits {
	var c map[string]json.RawMessage
	if read(&c) != nil {
		return nil
	}
	libraries, listed := c["libraries"]
	age, capped := c["max_rating"]
	signedIn, timed := c["auth_time"]
	mapped := platform && timed && string(signedIn) != "null"
	if !mapped && !(listed && capped) {
		return nil
	}
	l := &Limits{}
	if listed {
		l.Libraries = libraryIDs(libraries)
	}
	if capped {
		n := wholeYears(age)
		l.MaxRating = &n
	}
	return l
}

// limits are the limits of a token made for the audiences aud (limitsOf).
func (j *JWTVerifier) limits(read func(any) error, aud []string) *Limits {
	return limitsOf(read, j.audience != "" && slices.Contains(aud, j.audience))
}

// libraryID is a library's id as the catalog gives it.
var libraryID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// libraryIDs reads a list of library ids, at least one; anything else is no
// library: empty, never nil.
func libraryIDs(raw json.RawMessage) []string {
	var ids []string
	// A null in the list reads as "", which is no library's id.
	if json.Unmarshal(raw, &ids) != nil || len(ids) == 0 {
		return []string{}
	}
	for _, id := range ids {
		if !libraryID.MatchString(id) {
			return []string{}
		}
	}
	return ids
}

// wholeYears reads an age: a number without a fraction, from 0 to
// math.MaxInt32, read from its text exactly (12.0 and 1.2e1 are 12); anything
// else is 0.
func wholeYears(raw json.RawMessage) int {
	var n json.Number
	if len(raw) == 0 || raw[0] == '"' || json.Unmarshal(raw, &n) != nil {
		return 0
	}
	// An exponent far from any age is not worked out.
	if _, exp, ok := strings.Cut(strings.ToLower(n.String()), "e"); ok {
		if e, err := strconv.Atoi(exp); err != nil || e < -64 || e > 64 {
			return 0
		}
	}
	v, ok := new(big.Rat).SetString(n.String())
	if !ok || !v.IsInt() || v.Sign() < 0 || v.Num().Cmp(big.NewInt(math.MaxInt32)) > 0 {
		return 0
	}
	return int(v.Num().Int64())
}
