package people

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
)

// ─── a person's rights (P.C2) ────────────────────────────────────────────────
//
// A right is a user attribute that the viewers' access tokens carry as a claim
// of the same name, as max_rating is; no attribute, no limit. These four and
// the cap are the only ones written here, and an admin has none of them. Every
// value is read back after a write, since Keycloak drops an attribute its user
// profile does not declare without saying so.

// The user attributes of the rights beside the cap.
const (
	LibrariesAttribute  = "libraries"
	DownloadsAttribute  = "downloads"
	MaxHeightAttribute  = "max_height"
	MaxStreamsAttribute = "max_streams"
)

// Heights are the highest qualities an account may be held to.
var Heights = []int{480, 720, 1080, 2160}

// MaxStreams is the highest limit of streams at once.
const MaxStreams = 10

// Rights are what limits a person beside their cap, as the page shows them.
type Rights struct {
	// Libraries are the ids of the libraries the person sees, sorted; null
	// for every library.
	Libraries []string `json:"libraries"`
	// Downloads is false where they are switched off.
	Downloads bool `json:"downloads"`
	// MaxHeight is one of Heights, MaxStreams 1 to 10; null for no limit.
	MaxHeight  *int `json:"maxHeight"`
	MaxStreams *int `json:"maxStreams"`
}

// Limit is a limit as a change sets it; a nil N removes it.
type Limit struct{ N *int }

// RightsChange is what a PATCH changes of the rights; nil leaves one as it is.
type RightsChange struct {
	// Libraries points at the ids, or at a nil list for every library.
	Libraries *[]string
	// Unlisted are the ids among Libraries that the catalog does not name. The
	// change is refused unless the account holds each of them already: a
	// library that was deleted stays on an account through a change of the
	// others, and is never newly given.
	Unlisted   []string
	Downloads  *bool
	MaxHeight  *Limit
	MaxStreams *Limit
}

// The refusals of a value.
const (
	adminHasNone   = "An admin has no limits: a limit is for a user."
	noSuchLibrary  = "The catalog has no library with that id."
	noLibraryNamed = "Name at least one library, or null for every library."
	badHeight      = "The highest quality is 480, 720, 1080 or 2160, or none."
	badStreams     = "Streams at once is a whole number from 1 to 10, or none."
)

// The refusals of a value, for a caller that reads one itself.
func NoSuchLibrary() error { return &Invalid{Field: "libraries", Message: noSuchLibrary} }
func BadHeight() error     { return &Invalid{Field: "maxHeight", Message: badHeight} }
func BadStreams() error    { return &Invalid{Field: "maxStreams", Message: badStreams} }

// libraryID is a library's id as the catalog gives them.
var libraryID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// attributes are the change as values of the user attributes, none for one
// that is removed; an Invalid where a value is not one a right takes.
func (ch RightsChange) attributes() (map[string][]string, error) {
	out := map[string][]string{}
	if ch.Libraries != nil {
		ids := *ch.Libraries
		if ids != nil && len(ids) == 0 {
			return nil, &Invalid{Field: "libraries", Message: noLibraryNamed}
		}
		for _, id := range ids {
			if !libraryID.MatchString(id) {
				return nil, NoSuchLibrary()
			}
		}
		out[LibrariesAttribute] = sorted(ids)
	}
	if ch.Downloads != nil {
		out[DownloadsAttribute] = nil
		if !*ch.Downloads {
			out[DownloadsAttribute] = []string{"false"}
		}
	}
	if ch.MaxHeight != nil {
		out[MaxHeightAttribute] = nil
		if n := ch.MaxHeight.N; n != nil {
			if !slices.Contains(Heights, *n) {
				return nil, BadHeight()
			}
			out[MaxHeightAttribute] = []string{strconv.Itoa(*n)}
		}
	}
	if ch.MaxStreams != nil {
		out[MaxStreamsAttribute] = nil
		if n := ch.MaxStreams.N; n != nil {
			if *n < 1 || *n > MaxStreams {
				return nil, BadStreams()
			}
			out[MaxStreamsAttribute] = []string{strconv.Itoa(*n)}
		}
	}
	return out, nil
}

// sorted is the values in order, each once: Keycloak promises no order of an
// attribute's values.
func sorted(vals []string) []string {
	out := slices.Clone(vals)
	slices.Sort(out)
	return slices.Compact(out)
}

// rightsHeld are the values of the four attributes an account has.
func rightsHeld(u *keycloak.User) map[string][]string {
	out := map[string][]string{}
	for _, name := range []string{LibrariesAttribute, DownloadsAttribute, MaxHeightAttribute, MaxStreamsAttribute} {
		if vals := sorted(u.Values(name)); len(vals) > 0 {
			out[name] = vals
		}
	}
	return out
}

// rights reads an account's rights. A value that is none a right takes, which
// only the identity provider's console can have set, reads as the strictest,
// as every service counts it.
func rights(u *keycloak.User) Rights {
	held := rightsHeld(u)
	out := Rights{Libraries: held[LibrariesAttribute], Downloads: true}
	if v, ok := held[DownloadsAttribute]; ok {
		out.Downloads = len(v) == 1 && v[0] == "true"
	}
	if v, ok := held[MaxHeightAttribute]; ok {
		n, err := strconv.Atoi(strings.TrimSpace(v[0]))
		if err != nil || !slices.Contains(Heights, n) {
			n = Heights[0]
		}
		out.MaxHeight = &n
	}
	if v, ok := held[MaxStreamsAttribute]; ok {
		n, err := strconv.Atoi(strings.TrimSpace(v[0]))
		if err != nil || n < 1 {
			n = 1
		}
		out.MaxStreams = &n
	}
	return out
}

// NotKept: Keycloak answered a write and did not keep these attributes as
// they were written.
type NotKept struct{ Attributes []string }

func (e *NotKept) Error() string {
	return "keycloak did not keep " + strings.Join(e.Attributes, ", ")
}

// keptRights compares what an account holds with what it should.
func keptRights(u *keycloak.User, want map[string][]string) error {
	held := rightsHeld(u)
	var lost []string
	for _, name := range []string{LibrariesAttribute, DownloadsAttribute, MaxHeightAttribute, MaxStreamsAttribute} {
		if !slices.Equal(held[name], want[name]) {
			lost = append(lost, name)
		}
	}
	if len(lost) > 0 {
		return &NotKept{Attributes: lost}
	}
	return nil
}

// ─── one change at a time ────────────────────────────────────────────────────

// LockWait bounds the wait for the change before, WriteTimeout all that one
// change writes and reads back. Variables, so that a test can shorten them.
var (
	LockWait     = 10 * time.Second
	WriteTimeout = 30 * time.Second
)

// alone waits until no other change of an account runs here, LockWait at
// most (ErrBusy), and answers what ends the wait of the next. Keycloak
// replaces a user whole on an update, so of two changes that both read before
// either wrote, the first would be lost; and two admins who each make the
// other a user would each find the other still an admin. It holds within one
// portal-api, of which the platform runs one.
//
// What is written under it does not end with the request (writing), so a
// caller who gives up does not let the next change in while a write of theirs
// is on its way. What remains: a call that portal-api itself gives up on —
// after the client's own limit for one call, or WriteTimeout — or one in
// flight when portal-api stops, may still be carried out by the identity
// provider after the next change has written, and replace what that wrote.
func (s *Service) alone(ctx context.Context) (func(), error) {
	wait := time.NewTimer(LockWait)
	defer wait.Stop()
	select {
	case s.changing <- struct{}{}:
		return func() { <-s.changing }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-wait.C:
		return nil, ErrBusy
	}
}

// writing is the context of a change's writes and their read-back: the
// request's values, not its end, and WriteTimeout for all of them.
func writing(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), WriteTimeout)
}

// serviceAccountPrefix starts the username of a client's service account.
const serviceAccountPrefix = "service-account-"

// isServiceAccount reports whether u is a client's service account, which is
// no person. Keycloak leaves those out of its list of users and answers them
// by id; a person whose username only starts like one is in the list.
func (s *Service) isServiceAccount(ctx context.Context, u *keycloak.User) (bool, error) {
	if !strings.HasPrefix(strings.ToLower(u.Username()), serviceAccountPrefix) {
		return false, nil
	}
	users, err := s.kc.Users(ctx)
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(users, func(o *keycloak.User) bool { return o.ID() == u.ID() }), nil
}
