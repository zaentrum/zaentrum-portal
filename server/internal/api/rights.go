package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/katalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
)

// ─── a person's rights (P.C2) ────────────────────────────────────────────────
//
// GET /people carries each person's libraries, downloads, maxHeight and
// maxStreams beside their cap, and the catalog's libraries; PATCH /people/{id}
// takes the four. package people has the rules and writes them; here a
// request is read, and the catalog is asked, with the admin's own sign-in,
// which libraries it names: an id it does not is taken only where the account
// holds it already.

// librariesAPI is katalog-manager as the people routes ask it.
type librariesAPI interface {
	Libraries(ctx context.Context, bearer string) ([]katalog.Library, error)
}

// librariesTimeout bounds the look at the catalog's libraries: the list of
// people does not wait longer for them. A variable, so that a test can shorten
// it.
var librariesTimeout = 3 * time.Second

// errLibrariesUnknown: the catalog did not say which libraries it has, so no
// id can be held to them, and none is written.
var errLibrariesUnknown = errors.New("the catalog did not say which libraries it has")

// catalogLibraries asks the catalog for its libraries; errLibrariesUnknown
// where it does not say, the reason in the log.
func (a *API) catalogLibraries(r *http.Request) ([]katalog.Library, error) {
	if a.libraries == nil {
		log.Printf("people: the catalog's libraries are not known: %s", noKatalog)
		return nil, errLibrariesUnknown
	}
	ctx, cancel := context.WithTimeout(r.Context(), librariesTimeout)
	defer cancel()
	list, err := a.libraries.Libraries(ctx, r.Header.Get("Authorization"))
	if err != nil {
		log.Printf("people: the catalog's libraries are not known: %v", err)
		return nil, errLibrariesUnknown
	}
	return list, nil
}

// listedLibraries are the catalog's libraries for GET /people: nil, answered
// as null, where the catalog did not say; the people are listed all the same.
func (a *API) listedLibraries(r *http.Request) []katalog.Library {
	list, err := a.catalogLibraries(r)
	if err != nil {
		return nil
	}
	return nonNil(list)
}

// unlistedLibraries are the ids of a change that the catalog does not name,
// which package people takes only where the account holds them already.
// Nothing is asked where no id is given; an error where the catalog does not
// say.
func (a *API) unlistedLibraries(r *http.Request, ids *[]string) ([]string, error) {
	if ids == nil || len(*ids) == 0 {
		return nil, nil
	}
	list, err := a.catalogLibraries(r)
	if err != nil {
		return nil, err
	}
	var unlisted []string
	for _, id := range *ids {
		if !slices.ContainsFunc(list, func(l katalog.Library) bool { return l.ID == id }) {
			unlisted = append(unlisted, id)
		}
	}
	return unlisted, nil
}

// rightsBody is the rights as PATCH /people/{id} takes them. Each is kept raw,
// since null says something else than a field left out.
type rightsBody struct {
	Libraries  json.RawMessage `json:"libraries"`
	Downloads  json.RawMessage `json:"downloads"`
	MaxHeight  json.RawMessage `json:"maxHeight"`
	MaxStreams json.RawMessage `json:"maxStreams"`
	// OnlyLibraries is libraries as `zae portal people set` sends it (P.C17):
	// given empty it is every library, where libraries takes null for that and
	// refuses an empty list. A declared command's list can't be sent as null.
	OnlyLibraries json.RawMessage `json:"onlyLibraries"`
}

// change reads the rights sent; an *people.Invalid where one is not of its
// type. package people checks the values.
func (b rightsBody) change() (people.RightsChange, error) {
	var ch people.RightsChange
	if len(b.Libraries) > 0 {
		var ids []string
		if json.Unmarshal(b.Libraries, &ids) != nil {
			return ch, &people.Invalid{Field: "libraries", Message: "libraries is a list of library ids, or null for every library"}
		}
		ch.Libraries = &ids
	}
	if len(b.OnlyLibraries) > 0 {
		var ids []string
		const only = "onlyLibraries is a list of library ids, empty for every library, and goes without libraries"
		if len(b.Libraries) > 0 {
			// Two members are refused together: neither is named.
			return ch, &people.Invalid{Message: only}
		}
		if json.Unmarshal(b.OnlyLibraries, &ids) != nil || ids == nil {
			return ch, &people.Invalid{Field: "onlyLibraries", Message: only}
		}
		if len(ids) == 0 {
			ids = nil
		}
		ch.Libraries = &ids
	}
	if len(b.Downloads) > 0 {
		var on *bool
		if json.Unmarshal(b.Downloads, &on) != nil || on == nil {
			return ch, &people.Invalid{Field: "downloads", Message: "downloads is true or false"}
		}
		ch.Downloads = on
	}
	if len(b.MaxHeight) > 0 {
		var l people.Limit
		if json.Unmarshal(b.MaxHeight, &l.N) != nil {
			return ch, people.BadHeight()
		}
		ch.MaxHeight = &l
	}
	if len(b.MaxStreams) > 0 {
		var l people.Limit
		if json.Unmarshal(b.MaxStreams, &l.N) != nil {
			return ch, people.BadStreams()
		}
		ch.MaxStreams = &l
	}
	return ch, nil
}

// ─── the log ─────────────────────────────────────────────────────────────────
//
// Every change a signed-in caller asks of a person, made, refused or stopped
// part way, is a line with who asked and the account, each by its id, and the
// fields or the reason: no name, no address and no value of the change.

// changedFields names what a change was asked to set.
func changedFields(ch people.Change) string {
	var out []string
	for _, f := range []struct {
		name string
		sent bool
	}{
		{"name", ch.DisplayName != nil}, {"address", ch.Email != nil}, {"role", ch.Role != nil}, {"enabled", ch.Enabled != nil},
		{"rating cap", ch.MaxRating != nil || ch.ClearRating}, {"libraries", ch.Libraries != nil}, {"downloads", ch.Downloads != nil},
		{"highest quality", ch.MaxHeight != nil}, {"streams at once", ch.MaxStreams != nil},
	} {
		if f.sent {
			out = append(out, f.name)
		}
	}
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, ", ")
}

// logRefusal logs a change that did not happen. id is as the request has it,
// so it is quoted, and cut.
func logRefusal(r *http.Request, id, reason string) {
	// An account nobody looked up, named by username: the log names none.
	if _, byName := usernameIn(id); byName {
		id = "named by its username"
	}
	if len(id) > 64 {
		id = id[:64]
	}
	log.Printf("people: %s did not change the account %q: %s", caller(r), id, reason)
}

// logUnfinished logs a change that stopped part way, what the account is now,
// and why.
func logUnfinished(r *http.Request, u *people.Unfinished) {
	log.Printf("people: %s changed the account %s in part only, it is %s: %v", caller(r), u.ID, u.Now(), u.Err)
}

// unfinishedWords answers a change that stopped part way: what the person is
// now, and what Keycloak did not keep, where that is why.
func unfinishedWords(u *people.Unfinished) string {
	why := ""
	var notKept *people.NotKept
	switch {
	case errors.As(u.Err, &notKept):
		why = "Keycloak did not keep " + strings.Join(notKept.Attributes, ", ") + ". "
	case errors.Is(u.Err, people.ErrRatingNotKept):
		why = "Keycloak did not keep the rating cap. "
	}
	if u.Role == "" {
		return why + "The change did not finish, and what " + u.Name + " is now could not be read. Look at the account, then send the change again."
	}
	return why + "The change did not finish: " + u.Name + " is " + u.Now() + " now. Send the change again."
}

// refusalReason is why a change did not happen, for the log.
func refusalReason(err error) string {
	var refused *people.Refused
	var inv *people.Invalid
	var kcInvalid *keycloak.Invalid
	var notKept *people.NotKept
	var roleChanged *people.RoleChanged
	var librariesChanged *people.LibrariesChanged
	switch {
	case errors.Is(err, errOtherAccount):
		return errOtherAccount.Error()
	case errors.As(err, &roleChanged):
		return "their role has changed"
	case errors.As(err, &librariesChanged):
		return "their libraries have changed"
	case errors.Is(err, people.ErrNotFound) || errors.Is(err, keycloak.ErrNotFound):
		return "no such person"
	case errors.As(err, &refused):
		if refused.Rule != "" {
			return refused.Rule
		}
		return "a rule"
	case errors.As(err, &inv), errors.As(err, &kcInvalid):
		return "a value that is not taken"
	case errors.Is(err, people.ErrEmailUsed):
		return "another account's address"
	case errors.Is(err, errLibrariesUnknown):
		return errLibrariesUnknown.Error()
	case errors.Is(err, people.ErrBusy):
		return people.ErrBusy.Error()
	case errors.Is(err, people.ErrRatingNotKept), errors.As(err, &notKept):
		return "the identity provider did not keep a value"
	}
	return "the change failed"
}

// noteRefusedChange logs a change of a person asked by a caller who is no
// admin, before RequireAdmin refuses it.
func noteRefusedChange(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/portal/people/"); ok && r.Method == http.MethodPatch {
			if p, _ := auth.PrincipalFrom(r.Context()); p == nil || !p.Admin {
				logRefusal(r, id, "not an admin")
			}
		}
		next.ServeHTTP(w, r)
	})
}
