package api

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/people"
)

// The words of a person's limits (P.C17) and of their second factor (P.C18)
// where portal-api writes them for zae: a declared command can't count a list,
// join values into one or name each of a list. They are the people page's
// (src/lib/peopleWords.ts).

// qualityWords name the highest qualities.
var qualityWords = map[int]string{2160: "Ultra (2160p)", 1080: "High (1080p)", 720: "Medium (720p)", 480: "Low (480p)"}

func countWords(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// factorWords name the kinds of a second factor. A security key is one of the
// kinds a passkey is kept as.
var factorWords = map[string]string{
	"otp": "authenticator app", "webauthn": "passkey", "webauthn-passwordless": "passkey",
	"recovery-authn-codes": "recovery codes",
}

// secondFactorText is the second factor's value on the security tab: which
// kinds are set, each named once; "on" for a kind without a word, "off" for
// none.
func secondFactorText(f people.SecondFactor) string {
	if !f.Set {
		return "off"
	}
	var out []string
	for _, kind := range f.Kinds {
		if w := factorWords[kind]; w != "" && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return "on"
	}
	return strings.Join(out, ", ")
}

// librariesText is a person's libraries as the question of `people set`
// writes them.
func librariesText(ids []string) string {
	if ids == nil {
		return "every library"
	}
	return countWords(len(ids), "library", "libraries")
}

// limitsOf is the column limits: what the rights tab limits, in its order. An
// admin has none, whatever the account still holds.
func limitsOf(p people.Person) string {
	var out []string
	if p.Role != people.RoleAdmin {
		if p.Libraries != nil {
			out = append(out, librariesText(p.Libraries))
		}
		if p.MaxRating != nil {
			out = append(out, fmt.Sprintf("up to %d", *p.MaxRating))
		}
		if !p.Downloads {
			out = append(out, "no downloads")
		}
		if p.MaxHeight != nil {
			out = append(out, qualityWords[*p.MaxHeight])
		}
		if p.MaxStreams != nil {
			out = append(out, countWords(*p.MaxStreams, "stream", "streams"))
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, " · ")
}
