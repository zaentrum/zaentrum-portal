package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/chino"
	"github.com/zaentrum/zaentrum-portal/server/internal/katalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
	"github.com/zaentrum/zaentrum-portal/server/internal/ratelimit"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// ─── people ──────────────────────────────────────────────────────────────────
//
// One account per person. An admin adds people on the People page, gives a
// child a rating cap, and sends each an invite link; the person opens it —
// without signing in, there is nothing to sign in with yet — and chooses their
// own password. portal-api does it through the platform realm's people client
// (package people, package keycloak), which may view, query and manage the
// realm's users and nothing else, and keeps the invites (store, migration
// 014): their tokens' SHA-256, never the tokens.
//
//	GET    /people               admin   everyone, with their invite's state
//	POST   /people               admin   add a person; answers their invite link, mailed on request
//	PATCH  /people/{id}          admin   name, address, role, rights, switched on or off (rights.go)
//	DELETE /people/{id}          admin   delete a person, chino's data of them first, their notices after
//	POST   /people/{id}/invite   admin   a new invite link, mailed on request; older ones stop working
//	GET    /people/{id}          admin   one person, with their code and second factor (security.go)
//	GET    /invites/{token}      public  whose invite it is, while it is open
//	POST   /invites/{token}      public  set the password, once
//	DELETE /me                   chino-api, for the signed-in person: their account
//
// With an external identity provider people live there: the page says so and
// links there, and nothing here changes anyone — nor keeps or mails to an
// address: invites and password resets are the provider's own.
//
// A person's address is their account's in the identity provider, optional,
// and one address belongs to one account (people.ErrEmailUsed). The invite by
// mail is invitemail.go's.

// The people page's refusal of an address another account has. Its others —
// no address, a placeholder, accented or non-Latin letters — are worded as
// the mail page's are, and share their codes. An account the people page
// does not list, such as one of the platform's own, can have it.
var refuseAddressTaken = refusal{Error: "address_taken", Message: "Another account already has this address."}

// personAddress reads a person's address as the page sends it: "" for none,
// else one address alone, trimmed (mail.ReadAddress), in ASCII letters, and
// no placeholder. A refusal with a code where it is not one.
func personAddress(raw string) (string, refusal) {
	if strings.TrimSpace(raw) == "" {
		return "", refusal{}
	}
	address, err := mail.ReadAddress(raw)
	switch {
	case err != nil:
		return "", addressRefusal(err, refuseNotAnAddress)
	case placeholder(address):
		return "", refusePlaceholder
	}
	return address, refusal{}
}

// shown is a person as the people routes answer them: an address at the
// placeholder domain is no address, and is not in the answer.
func shown(p people.Person) people.Person {
	if placeholder(p.Email) {
		p.Email = ""
	}
	return p
}

// inviteStore is the invites as the People page uses them. *store.Store
// implements it; tests substitute an in-memory one.
type inviteStore interface {
	CreateInvite(ctx context.Context, userID, createdBy string, hash []byte, expires time.Time) (model.Invite, error)
	LatestInvites(ctx context.Context) (map[string]model.Invite, error)
	OpenInvite(ctx context.Context, hash []byte, now time.Time) (model.Invite, error)
	UseInvite(ctx context.Context, hash []byte, now time.Time, use func(model.Invite) error) error
	RevokeInvites(ctx context.Context, userID string) error
	DeleteInvites(ctx context.Context, userID string) error
}

// The public invite endpoints' limits: per client address, and per token. A
// person opens their link and sets a password in a request or three; a guess
// at a token is hopeless — 32 random bytes — and the limits keep a flood of
// them off the database and Keycloak.
const (
	inviteIPBurst    = 20
	inviteIPEvery    = 15 * time.Second
	inviteTokenBurst = 10
	inviteTokenEvery = time.Minute
	// maxInviteBody bounds the one field a password POST sends.
	maxInviteBody = 4 << 10
)

// newInviteLimits are the two limiters of the public invite endpoints.
func newInviteLimits() (ip, token *ratelimit.Limiter) {
	return ratelimit.New(inviteIPBurst, inviteIPEvery), ratelimit.New(inviteTokenBurst, inviteTokenEvery)
}

// The statuses GET /people narrows by.
const (
	statusEnabled  = "enabled"
	statusDisabled = "disabled"
)

// People modes, as GET /people says them.
const (
	peopleBundled     = "bundled"     // managed here
	peopleExternal    = "external"    // in an identity provider the platform does not manage
	peopleUnavailable = "unavailable" // managed here, but the people client has no secret
)

// notSetUp says what the People page needs, when its client has no secret.
const notSetUp = "The People page is not set up: it needs Secret zaentrum-people (key client-secret). The operator makes it; where Secrets are made by hand, make it with a random value, and the realm Job sets it in the realm."

func (a *API) peopleMode() string {
	switch {
	case a.people == nil:
		return peopleExternal
	case !a.people.Configured():
		return peopleUnavailable
	}
	return peopleBundled
}

// peopleReady guards a change: only where people are managed here.
func (a *API) peopleReady(w http.ResponseWriter) bool {
	status, f, ok := a.peopleManaged()
	if !ok {
		http.Error(w, f.Message, status)
	}
	return ok
}

// peopleManaged is true where people are managed here, else the status and the
// refusal of a change.
func (a *API) peopleManaged() (int, refusal, bool) {
	switch a.peopleMode() {
	case peopleExternal:
		return http.StatusConflict, refusal{Error: "people_external", Message: "People live in your identity provider: add and change them there."}, false
	case peopleUnavailable:
		return http.StatusServiceUnavailable, refusal{Error: "people_not_set_up", Message: notSetUp}, false
	}
	return 0, refusal{}, true
}

// manageURL is where people are managed with an external provider: the one
// configured, else — for an issuer that is a Keycloak realm — that realm's
// admin console, else the issuer's origin.
func manageURL(configured, issuer string) string {
	if configured != "" {
		return configured
	}
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return ""
	}
	if base, realm := issuerRealm(issuer); realm != "" {
		return base + "/admin/" + realm + "/console/"
	}
	return u.Scheme + "://" + u.Host + "/"
}

// usernamePrefix starts a person's name in the place of an account's id
// (P.C17). A value without it is an id, so that a username shaped like an id
// is never taken for one.
const usernamePrefix = "username:"

// accountID is the account a people route names in {id}: an id, or username:
// and a username, looked up here, so that every rule holds for the account's
// id. With an error it answers {id} as it came.
func (a *API) accountID(r *http.Request) (string, error) {
	id := chi.URLParam(r, "id")
	name, byName := usernameIn(id)
	if !byName {
		return id, nil
	}
	found, err := a.people.IDOf(r.Context(), name)
	if err != nil {
		return id, err
	}
	return found, nil
}

// usernameIn is the username a path's {id} names, if it names one.
func usernameIn(id string) (string, bool) {
	// The router hands an escaped path's segment on as it was sent.
	unescaped, err := url.PathUnescape(id)
	if err != nil {
		return "", false
	}
	return strings.CutPrefix(unescaped, usernamePrefix)
}

// personID is accountID for a route that answers a failure and no more: false
// once it answered.
func (a *API) personID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, err := a.accountID(r)
	if err != nil {
		peopleFailure(w, err)
		return "", false
	}
	return id, true
}

// ifAccount is the query parameter that holds a change to one account: the id
// of the account its caller decided on, as `zae` sends the one its question
// was about. A username can stand for another account by the time of the
// change. A call without it goes by {id} alone.
const ifAccount = "ifAccount"

// errOtherAccount: {id} is another account than ifAccount.
var errOtherAccount = errors.New("another account than the one the change was meant for")

// sameAccount holds a change of the account id to every ifAccount the request
// carries, letter by letter. A query that can't be read may hold one, so it is
// refused.
func sameAccount(r *http.Request, id string) error {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return &people.Invalid{Message: "The parameters of the address cannot be read. Nothing was changed."}
	}
	for _, meant := range query[ifAccount] {
		if meant != id {
			return errOtherAccount
		}
	}
	return nil
}

// changedID is accountID for a change, held to ifAccount. A username is looked
// up here once, and the change goes to the id that was compared: from here on
// it no longer matters whose the username is.
func (a *API) changedID(r *http.Request) (string, error) {
	id, err := a.accountID(r)
	if err != nil {
		return id, err
	}
	return id, sameAccount(r, id)
}

// changedPersonID is changedID for a route that answers a failure and no
// more: false once it answered.
func (a *API) changedPersonID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, err := a.changedID(r)
	if err != nil {
		peopleFailure(w, err)
		return "", false
	}
	return id, true
}

// peopleDoc is GET /people.
type peopleDoc struct {
	// Mode: bundled (managed here), external (manageUrl says where), or
	// unavailable (note says why).
	Mode      string       `json:"mode"`
	ManageURL string       `json:"manageUrl,omitempty"`
	Note      string       `json:"note,omitempty"`
	People    []personView `json:"people"`
	// Libraries are the catalog's, for setting a person's; empty while the
	// catalog has none, null where it was not asked or did not answer.
	Libraries []katalog.Library `json:"libraries"`
	// DeletesData: deleting a person also deletes chino's data of them.
	DeletesData bool `json:"deletesData"`
	// InviteDays is how many days an invite link holds.
	InviteDays int `json:"inviteDays"`
}

// personView is a person as the page lists them.
type personView struct {
	people.Person
	// Invite is the person's newest invite, never its token; null when none
	// was sent from here.
	Invite *inviteView `json:"invite"`
	// Self: the person is the caller.
	Self bool `json:"self"`
	// Limits and LibrariesText are what limits the person, in the words
	// `zae` prints (P.C17, peoplewords.go).
	Limits        string `json:"limits"`
	LibrariesText string `json:"librariesText"`
}

// viewPerson is person p as an answer has them; self: the caller.
func viewPerson(p people.Person, self bool) personView {
	p = shown(p)
	return personView{Person: p, Self: self, Limits: limitsOf(p), LibrariesText: librariesText(p.Libraries)}
}

type inviteView struct {
	Status    string     `json:"status"` // pending | expired | used | revoked
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	UsedAt    *time.Time `json:"usedAt,omitempty"`
}

func viewInvite(i model.Invite, now time.Time) *inviteView {
	return &inviteView{Status: i.Status(now), CreatedAt: i.CreatedAt, ExpiresAt: i.ExpiresAt, UsedAt: i.UsedAt}
}

// inviteLink is a new invite, as it is shown once: the link and its token
// are in no other answer, and nowhere in portal-api's store.
type inviteLink struct {
	URL       string    `json:"url"`
	Path      string    `json:"path"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (a *API) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// caller is the subject of the request's token: the person's Keycloak id.
func caller(r *http.Request) string {
	if p, _ := auth.PrincipalFrom(r.Context()); p != nil {
		return p.Subject
	}
	return ""
}

// listPeople handles GET /people. role, admin or user, and status, enabled
// or disabled, narrow the list (P.C17).
func (a *API) listPeople(w http.ResponseWriter, r *http.Request) {
	role, status := r.URL.Query().Get("role"), r.URL.Query().Get("status")
	if role != "" {
		if err := people.CheckRole(role); err != nil {
			peopleFailure(w, err)
			return
		}
	}
	if status != "" && status != statusEnabled && status != statusDisabled {
		badRequest(w, `A status is "enabled" or "disabled".`)
		return
	}
	doc := peopleDoc{Mode: a.peopleMode(), People: []personView{}, DeletesData: a.chino != nil,
		InviteDays: int(a.cfg.InviteTTL.Round(24*time.Hour) / (24 * time.Hour))}
	switch doc.Mode {
	case peopleExternal:
		doc.ManageURL = manageURL(a.cfg.PeopleManageURL, a.cfg.OIDCIssuer)
		writeJSON(w, http.StatusOK, doc)
		return
	case peopleUnavailable:
		doc.Note = notSetUp
		writeJSON(w, http.StatusOK, doc)
		return
	}
	list, err := a.people.List(r.Context())
	if err != nil {
		peopleFailure(w, err)
		return
	}
	invites, err := a.invites.LatestInvites(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	now, me := a.clock(), caller(r)
	for _, p := range list {
		if role != "" && p.Role != role || status != "" && p.Enabled != (status == statusEnabled) {
			continue
		}
		v := viewPerson(p, p.ID == me)
		if inv, ok := invites[p.ID]; ok {
			v.Invite = viewInvite(inv, now)
		}
		doc.People = append(doc.People, v)
	}
	doc.Libraries = a.listedLibraries(r)
	writeJSON(w, http.StatusOK, doc)
}

// createPerson handles POST /people {username, displayName, email, role,
// maxRating, sendInvite}: the person, enabled and without a password, and
// their invite link; with sendInvite, mailed to their address while the admin
// waits, and mail says what became of it (invitemail.go).
func (a *API) createPerson(w http.ResponseWriter, r *http.Request) {
	if !a.peopleReady(w) {
		return
	}
	var body struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Email       string `json:"email"`
		Role        string `json:"role"`
		MaxRating   *int   `json:"maxRating"`
		SendInvite  bool   `json:"sendInvite"`
	}
	if !decode(w, r, &body) {
		return
	}
	email, refused := personAddress(body.Email)
	if refused.Error != "" {
		refuse(w, http.StatusBadRequest, refused)
		return
	}
	if body.Role == "" {
		body.Role = people.RoleUser
	}
	p, err := a.people.Create(r.Context(), people.NewPerson{
		Username: body.Username, DisplayName: body.DisplayName, Email: email, Role: body.Role, MaxRating: body.MaxRating,
	})
	if err != nil {
		peopleFailure(w, err)
		return
	}
	log.Printf("people: %s added the account %s (%s%s)", caller(r), p.ID, p.Role, ratingNote(p.MaxRating))
	out := map[string]any{"person": viewPerson(p, false), "invite": nil}
	link, err := a.issueInvite(r, p.ID)
	if err != nil {
		log.Printf("people: no invite for the account %s: %v", p.ID, err)
		out["note"] = "The person is added, but no invite could be made: send one from the list."
	} else {
		out["invite"] = link
		added := viewPerson(p, false)
		added.Invite = &inviteView{Status: model.InvitePending, CreatedAt: a.clock(), ExpiresAt: link.ExpiresAt}
		out["person"] = added
		if body.SendInvite {
			mailed := a.mailInvite(r, p, link, false)
			out["mail"] = mailed.Mail
			if mailed.MailError != nil {
				out["mailError"] = mailed.MailError
			}
		}
	}
	writeJSON(w, http.StatusCreated, out)
}

func ratingNote(n *int) string {
	if n == nil {
		return ""
	}
	return ", rating cap " + strconv.Itoa(*n)
}

// patchPerson handles PATCH /people/{id} {displayName, email, role,
// maxRating, libraries (or onlyLibraries), downloads, maxHeight, maxStreams, enabled}: what is
// sent changes, an empty email removes the address, null removes the cap or
// another limit. With ifRole, admin or user, the change holds only while the
// person has that role: else nothing is written and the answer is 409
// role_changed. With ifLibraries, a list of library ids or null for none, it
// holds only while that is the person's list, compared as a set: else nothing
// is written and the answer is 409 libraries_changed. Without it there is no
// such condition: `zae portal people set` sends the whole list it was typed.
// Nothing else of the account can be named. A body that names none of them,
// the two conditions alone too, is answered 400 "Nothing to change.". Each
// change, made, refused or stopped part way, is logged (rights.go). ifAccount
// in the query holds it to one account.
func (a *API) patchPerson(w http.ResponseWriter, r *http.Request) {
	if status, f, ok := a.peopleManaged(); !ok {
		refuse(w, status, f)
		logRefusal(r, chi.URLParam(r, "id"), "people are not changed here: "+a.peopleMode())
		return
	}
	var body struct {
		DisplayName *string         `json:"displayName"`
		Email       *string         `json:"email"`
		Role        *string         `json:"role"`
		MaxRating   json.RawMessage `json:"maxRating"`
		Enabled     *bool           `json:"enabled"`
		IfRole      *string         `json:"ifRole"`
		IfLibraries json.RawMessage `json:"ifLibraries"`
		rightsBody
	}
	// Who is named is looked up first, so that what is logged of a change
	// that is refused names the account by its id.
	id, err := a.changedID(r)
	if err != nil {
		logRefusal(r, id, refusalReason(err))
		patchFailure(w, err, false)
		return
	}
	if !decode(w, r, &body) {
		logRefusal(r, id, "a body that is not taken")
		return
	}
	ch := people.Change{DisplayName: body.DisplayName, Role: body.Role, Enabled: body.Enabled, IfRole: body.IfRole}
	if body.Email != nil {
		email, refused := personAddress(*body.Email)
		if refused.Error != "" {
			logRefusal(r, id, "a value that is not taken")
			refuse(w, http.StatusBadRequest, refused)
			return
		}
		ch.Email = &email
	}
	switch raw := strings.TrimSpace(string(body.MaxRating)); {
	case raw == "":
	case raw == "null":
		ch.ClearRating = true
	default:
		var n int
		if err := json.Unmarshal(body.MaxRating, &n); err != nil {
			logRefusal(r, id, "a value that is not taken")
			refuseValue(w, "maxRating", "maxRating is an age from 0 to 21, or null for no cap")
			return
		}
		ch.MaxRating = &n
	}
	// null is a condition too, that the person has no list, so it is kept apart
	// from a body without the field.
	if len(body.IfLibraries) > 0 {
		var ids []string
		if err := json.Unmarshal(body.IfLibraries, &ids); err != nil {
			logRefusal(r, id, "a value that is not taken")
			refuseValue(w, "ifLibraries", "ifLibraries is a list of library ids, or null for none")
			return
		}
		ch.IfLibraries = &ids
	}
	if ch.RightsChange, err = body.change(); err == nil {
		ch.Unlisted, err = a.unlistedLibraries(r, ch.Libraries)
	}
	// A body that names no value changes nothing, and is not answered as a
	// change made: `zae portal people set` with none given sends ifRole alone.
	if err == nil && changedFields(ch) == "nothing" {
		logRefusal(r, id, "nothing to change")
		refuse(w, http.StatusBadRequest, refusal{Error: "people_nothing_to_change", Message: "Nothing to change."})
		return
	}
	var p people.Person
	if err == nil {
		p, err = a.people.Update(r.Context(), caller(r), id, ch)
	}
	off := ch.Enabled != nil && !*ch.Enabled
	var unfinished *people.Unfinished
	if errors.As(err, &unfinished) {
		// What is written before the role stays: a switch off with it.
		if off {
			a.revokeInvites(r, unfinished.ID)
		}
		logUnfinished(r, unfinished)
		patchFailure(w, err, len(body.OnlyLibraries) > 0)
		return
	}
	if err != nil {
		logRefusal(r, id, refusalReason(err))
		patchFailure(w, err, len(body.OnlyLibraries) > 0)
		return
	}
	// Switched off, the person's open invite leads nowhere: by the id the
	// identity provider answered, not as the path spells it.
	if off {
		a.revokeInvites(r, p.ID)
	}
	log.Printf("people: %s changed the account %s: %s", caller(r), p.ID, changedFields(ch))
	v := viewPerson(p, p.ID == caller(r))
	if invites, err := a.invites.LatestInvites(r.Context()); err == nil {
		if inv, ok := invites[p.ID]; ok {
			v.Invite = viewInvite(inv, a.clock())
		}
	}
	writeJSON(w, http.StatusOK, v)
}

// cleanupTimeout bounds what follows a change of an account that is made: it
// does not end with the request, as the change does not.
const cleanupTimeout = 5 * time.Second

func afterChange(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), cleanupTimeout)
}

// revokeInvites closes the open invites of an account switched off.
func (a *API) revokeInvites(r *http.Request, id string) {
	ctx, cancel := afterChange(r)
	defer cancel()
	if err := a.invites.RevokeInvites(ctx, id); err != nil {
		log.Printf("people: the invites of the account %s stay open: %v", id, err)
	}
}

// deletePerson handles DELETE /people/{id}: chino's data of the person first
// (with the admin's bearer), then their account, then their invites and the
// notices addons left them. A refusal of chino-api's deletes nothing. Where
// the account's deletion fails after chino-api deleted the data, or the
// account is not gone for certain after it (goneAfterDeletion), it is looked
// for once more (goneAfterAll): gone, it is deleted as any other; else the
// admin is answered the failure. A person not found because an earlier try
// deleted them leaves nothing here either. ifAccount in the query holds the
// deletion to one account.
func (a *API) deletePerson(w http.ResponseWriter, r *http.Request) {
	if !a.peopleReady(w) {
		return
	}
	id, ok := a.changedPersonID(w, r)
	if !ok {
		return
	}
	p, err := a.people.CanDelete(r.Context(), caller(r), id)
	if errors.Is(err, people.ErrNotFound) {
		if there, look := a.hasAccount(r.Context(), id); look == nil && !there {
			a.forgetPerson(r, id)
		}
	}
	if err != nil {
		peopleFailure(w, err)
		return
	}
	id = p.ID // the data, the invites and the notices are kept under this one
	data, deletion := "kept", ""
	if a.chino != nil {
		deletion, err = a.chino.DeleteData(r.Context(), r.Header.Get("Authorization"), id)
		if err != nil {
			log.Printf("people: chino-api did not delete the data of the account %s: %v", id, err)
			http.Error(w, fmt.Sprintf("chino-api did not delete %s's watch history and lists, so nothing was deleted. Try again.", p.DisplayName),
				http.StatusBadGateway)
			return
		}
		data = "deleted"
	}
	a.openCode(r, id)
	err = a.people.Delete(r.Context(), id)
	taken := err == nil
	if taken {
		err = a.goneAfterDeletion(r, id)
	}
	if err != nil && !a.goneAfterAll(r, id, data == "deleted", deletion, taken) {
		peopleFailure(w, err)
		return
	}
	a.codeGoes(r, id) // peoplecodes.go
	a.forgetPerson(r, id)
	log.Printf("people: %s deleted the account %s (chino's data: %s)", caller(r), id, data)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id, "data": data})
}

// forgetPerson deletes what is kept here of the account id, which is gone:
// its invites and its notices.
func (a *API) forgetPerson(r *http.Request, id string) {
	ctx, cancel := afterChange(r)
	defer cancel()
	if err := a.invites.DeleteInvites(ctx, id); err != nil {
		log.Printf("people: the invites of the account %s stay: %v", id, err)
	}
	a.dropNotices(ctx, id, "the account "+id)
}

// The bounds of what follows a failed deletion of an account whose data
// chino-api deleted: the look at whether the account stays, and chino-api's
// undo. Each has its own, apart from the request's.
const (
	accountLookTimeout = 5 * time.Second
	undoTimeout        = 10 * time.Second
)

// goneAfterAll looks for the account id once more where its deletion failed
// or was not confirmed, and says whether it is gone (keycloak.Client.Has):
// then it is deleted, and chino-api keeps its deletion of the data, so that a
// bearer of the account still valid writes nothing there.
//
// Else, where chino-api deleted the data (dataGone), it is asked to forget
// that deletion — the value its answer named, with the admin's bearer and the
// deletion token — so that the person, who keeps their account, writes again
// at once and not after an hour. Nothing is asked where chino-api named no
// deletion, as a chino-api from before it named them answers.
//
// Where the look cannot tell, it depends on taken, whether the identity
// provider took the deletion. One it took is most likely done: nothing is
// undone, as rows written with a bearer still valid would be deleted by
// nobody, and an account that is there after all cannot write for up to an
// hour, or until it is deleted again. After one it did not take the account
// most likely stays, and the undo is asked.
//
// It runs apart from the request, which neither ends nor cancels it, and logs
// what became of the look and the undo.
func (a *API) goneAfterAll(r *http.Request, id string, dataGone bool, deletion string, taken bool) bool {
	detached := context.WithoutCancel(r.Context())
	look, cancel := context.WithTimeout(detached, accountLookTimeout)
	there, err := a.people.Keycloak().Has(look, id)
	cancel()
	switch {
	case err == nil && !there:
		log.Printf("people: the account %s is gone after all: chino-api keeps its deletion of their data", id)
		return true
	case !dataGone:
		return false
	case deletion == "":
		log.Printf("people: chino-api named no deletion of the data of the account %s: nothing to undo", id)
		return false
	case err != nil && taken:
		log.Printf("people: could not tell whether the account %s is gone (%v): its deletion was taken, so chino-api keeps its deletion of their data; an account that stays cannot write there for up to an hour, or until it is deleted again", id, err)
		return false
	case err != nil:
		log.Printf("people: could not tell whether the account %s is gone (%v): chino-api is asked to undo its deletion of their data, as the account may stay", id, err)
	}
	undo, cancel := context.WithTimeout(detached, undoTimeout)
	defer cancel()
	err = a.chino.ForgetDeletion(undo, r.Header.Get("Authorization"), id, deletion)
	switch {
	case err == nil:
		log.Printf("people: chino-api undid its deletion of the data of the account %s: they write again, and their data stays deleted", id)
	case errors.Is(err, chino.ErrNotKept):
		log.Printf("people: chino-api keeps no id of its deletion of the data of the account %s: nothing to undo", id)
	default:
		log.Printf("people: chino-api did not undo its deletion of the data of the account %s (%v): they cannot write there for up to an hour", id, err)
	}
	return false
}

// invitePerson handles POST /people/{id}/invite {send}, the body optional: a
// new invite link; every older one of the person's stops working. With send,
// the link is mailed to the person's address while the admin waits, and mail
// says what became of it (invitemail.go), email where to (P.C17). ifAccount in
// the query holds it to one account.
func (a *API) invitePerson(w http.ResponseWriter, r *http.Request) {
	if !a.peopleReady(w) {
		return
	}
	var body struct {
		Send bool `json:"send"`
	}
	if !decodeOptional(w, r, &body) {
		return
	}
	id, ok := a.changedPersonID(w, r)
	if !ok {
		return
	}
	p, err := a.people.CanInvite(r.Context(), caller(r), id)
	if err != nil {
		peopleFailure(w, err)
		return
	}
	id = p.ID // the invite is kept under the id the identity provider answered
	link, err := a.issueInvite(r, id)
	if err != nil {
		serverError(w, err)
		return
	}
	log.Printf("people: %s invited the account %s again", caller(r), id)
	out := invited{inviteLink: link}
	if body.Send {
		out.mailedInvite = a.mailInvite(r, p, link, true)
		out.Email = shown(p).Email
	}
	writeJSON(w, http.StatusCreated, out)
}

// invited is POST /people/{id}/invite: the link, and with send what became of
// its mail and the person's address, where they have one.
type invited struct {
	inviteLink
	mailedInvite
	Email string `json:"email,omitempty"`
}

// issueInvite makes an invite for the account id: 32 random bytes as the
// token, its SHA-256 stored.
func (a *API) issueInvite(r *http.Request, id string) (inviteLink, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return inviteLink{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256(raw)
	expires := a.clock().Add(a.cfg.InviteTTL).UTC().Truncate(time.Second)
	if _, err := a.invites.CreateInvite(r.Context(), id, callerName(r), sum[:], expires); err != nil {
		return inviteLink{}, err
	}
	path := "/portal/invite/" + token
	link := inviteLink{Path: path, Token: token, ExpiresAt: expires}
	if origin := requestOrigin(r); origin != "" {
		link.URL = origin + path
	}
	return link, nil
}

// inviteHash is the SHA-256 of a token as a link carries it: 32 bytes,
// base64url without padding. Anything else is no token.
func inviteHash(token string) ([]byte, bool) {
	if len(token) != 43 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, false
	}
	sum := sha256.Sum256(raw)
	return sum[:], true
}

// closedInvite answers every invite that does not open — a token of none, a
// used, revoked or expired one, one whose account is gone or switched off —
// the same way.
func closedInvite(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"valid":   false,
		"message": "This invite link does not work: it was used, it expired, or a newer one replaced it. Ask whoever invited you for a new link.",
	})
}

// clientIP is the address a request came from as the nearest proxy saw it:
// the last entry of X-Forwarded-For, which a client cannot write — what it
// sends comes before — else the connection's peer.
func clientIP(r *http.Request) string {
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		last := xff[len(xff)-1]
		if i := strings.LastIndexByte(last, ','); i >= 0 {
			last = last[i+1:]
		}
		if ip := strings.TrimSpace(last); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// inviteAllowed takes a request from the client address's bucket and, for a
// token of the right form, from the token's; false once it answered 429.
func (a *API) inviteAllowed(w http.ResponseWriter, r *http.Request, hash []byte) bool {
	ok, wait := a.inviteIP.Allow(clientIP(r))
	if ok && hash != nil {
		ok, wait = a.inviteToken.Allow(string(hash))
	}
	if ok {
		return true
	}
	secs := int(wait.Round(time.Second) / time.Second)
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	http.Error(w, "Too many tries: wait a moment, then try again.", http.StatusTooManyRequests)
	return false
}

// unavailableInvite answers an invite endpoint that cannot be served now.
func unavailableInvite(w http.ResponseWriter, err error) {
	log.Printf("people: an invite could not be served: %v", err)
	http.Error(w, "Accounts cannot be set up right now. Try again in a few minutes.", http.StatusServiceUnavailable)
}

// invitesServed: invites are made here. With an external provider there are
// none, and a link is one that does not work; without the people client's
// secret none can be served now.
func (a *API) invitesServed(w http.ResponseWriter) bool {
	switch a.peopleMode() {
	case peopleExternal:
		closedInvite(w)
		return false
	case peopleUnavailable:
		unavailableInvite(w, errors.New("the people client has no secret"))
		return false
	}
	return true
}

// getInvite handles GET /invites/{token}: whose invite it is and the
// password rules, while it is open; else closedInvite.
func (a *API) getInvite(w http.ResponseWriter, r *http.Request) {
	hash, ok := inviteHash(chi.URLParam(r, "token"))
	if !a.inviteAllowed(w, r, hash) {
		return
	}
	if !ok {
		closedInvite(w)
		return
	}
	if !a.invitesServed(w) {
		return
	}
	inv, err := a.invites.OpenInvite(r.Context(), hash, a.clock())
	if errors.Is(err, store.ErrInviteClosed) {
		closedInvite(w)
		return
	}
	if err != nil {
		unavailableInvite(w, err)
		return
	}
	p, err := a.people.Invitee(r.Context(), inv.UserID)
	if errors.Is(err, people.ErrNotFound) {
		closedInvite(w)
		return
	}
	if err != nil {
		unavailableInvite(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid": true, "username": p.Username, "displayName": p.DisplayName, "expiresAt": inv.ExpiresAt,
		"passwordPolicy": people.ParsePolicy(a.cfg.PasswordPolicy),
	})
}

// acceptInvite handles POST /invites/{token} {password}: the password is set
// — never temporary — what Keycloak would ask at the first sign-in is
// cleared, and the invite is used, all or nothing. The answer says where to
// sign in.
func (a *API) acceptInvite(w http.ResponseWriter, r *http.Request) {
	hash, ok := inviteHash(chi.URLParam(r, "token"))
	if !a.inviteAllowed(w, r, hash) {
		return
	}
	if !ok {
		closedInvite(w)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxInviteBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		badRequest(w, `send {"password": "…"}`)
		return
	}
	if !a.invitesServed(w) {
		return
	}
	policy := people.ParsePolicy(a.cfg.PasswordPolicy)
	var who people.Person
	err := a.invites.UseInvite(r.Context(), hash, a.clock(), func(inv model.Invite) error {
		p, err := a.people.Invitee(r.Context(), inv.UserID)
		if errors.Is(err, people.ErrNotFound) {
			return store.ErrInviteClosed
		}
		if err != nil {
			return err
		}
		if err := policy.Check(body.Password, p); err != nil {
			return err
		}
		if err := a.people.Accept(r.Context(), inv.UserID, body.Password); err != nil {
			return people.PasswordError(err)
		}
		who = p
		return nil
	})
	var refused *people.PasswordRefused
	switch {
	case errors.Is(err, store.ErrInviteClosed):
		closedInvite(w)
	case errors.As(err, &refused):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "password", "message": refused.Message})
	case err != nil:
		unavailableInvite(w, err)
	default:
		log.Printf("people: the account %s chose a password with their invite", who.ID)
		writeJSON(w, http.StatusOK, map[string]any{"username": who.Username, "signIn": "/portal/"})
	}
}

// fromChino reports whether r shows the account deletion token
// (chino.DeletionHeader); else it has answered r: 503 where none is set up,
// 403 with refused where it is missing or wrong. Anybody can call without a
// sign-in: of those calls one a minute is logged.
func (a *API) fromChino(w http.ResponseWriter, r *http.Request, refused string) bool {
	want := a.cfg.AccountDeletionToken
	if want == "" {
		http.Error(w, "account deletion is not set up here", http.StatusServiceUnavailable)
		return false
	}
	got := r.Header.Get(chino.DeletionHeader)
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		who, now, last := caller(r), a.clock().UnixNano(), a.tokenless.Load()
		if who != "" || now-last >= int64(time.Minute) && a.tokenless.CompareAndSwap(last, now) {
			log.Printf("people: %s without the deletion token was refused (%q)", r.Method, who)
		}
		http.Error(w, refused, http.StatusForbidden)
		return false
	}
	return true
}

// deleteMe handles DELETE /me, which chino-api calls for the signed-in
// person, whose data it deletes once the account is gone: the account
// deletion token (chino.DeletionHeader) and the person's own bearer. The
// account deleted is the token's subject, never one the request names; the
// last admin and a Keycloak administrator are refused. Their invites and
// notices go with it, also where it was gone already. 204, and 404
// {"account":"gone"}, are answered only for an account that is gone for
// certain, whatever the identity provider answered its deletion.
func (a *API) deleteMe(w http.ResponseWriter, r *http.Request) {
	if !a.fromChino(w, r, "forbidden: an account is deleted through chino-api's DELETE /api/v1/me, which deletes its data too") {
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if p == nil || p.Subject == "" || auth.IsServiceAccount(p) {
		http.Error(w, "forbidden: a person deletes their own account", http.StatusForbidden)
		return
	}
	if !a.peopleReady(w) || !a.managesSignIns(w) {
		return
	}
	_, err := a.people.CanDeleteOwn(r.Context(), p.Subject)
	already := errors.Is(err, people.ErrNotFound)
	if already {
		if !a.ownAccountGone(w, r, p.Subject) {
			return
		}
	} else {
		if err == nil {
			err = a.people.Delete(r.Context(), p.Subject)
		}
		// Not found by one of the reads after the first: it went meanwhile, as
		// where an admin deletes it at the same moment.
		if err == nil || errors.Is(err, keycloak.ErrNotFound) {
			err = a.goneAfterDeletion(r, p.Subject)
		}
		if err != nil {
			peopleFailure(w, err)
			return
		}
	}
	a.forgetPerson(r, p.Subject)
	if already {
		writeJSON(w, http.StatusNotFound, map[string]any{"account": accountGone})
		return
	}
	log.Printf("people: %s deleted their own account", p.Subject)
	w.WriteHeader(http.StatusNoContent)
}

// peopleFailure answers a change that did not happen, in words for the admin
// — never Keycloak's. A case that has had its code is answered as a refusal,
// every other one as its sentence alone.
func peopleFailure(w http.ResponseWriter, err error) {
	status, f, text := peopleRefusal(w, err)
	if text {
		http.Error(w, f.Message, status)
		return
	}
	refuse(w, status, f)
}

// patchFailure is peopleFailure for PATCH /people/{id}, which answers every
// case as a refusal, for `zae portal people set`: a value's with the member of
// the body that holds it. onlyLibraries: the libraries were sent under that
// name.
func patchFailure(w http.ResponseWriter, err error, onlyLibraries bool) {
	status, f, _ := peopleRefusal(w, err)
	if onlyLibraries && f.Values["field"] == "libraries" {
		f = f.of("onlyLibraries")
	}
	refuse(w, status, f)
}

// refuseValue answers a value of a change that is not taken.
func refuseValue(w http.ResponseWriter, field, message string) {
	refuse(w, http.StatusBadRequest, valueRefusal(message, field))
}

// valueRefusal is the refusal of a value, of the field that holds it where one
// does.
func valueRefusal(message, field string) refusal {
	f := refusal{Error: "people_value_invalid", Message: message}
	if field != "" {
		f = f.of(field)
	}
	return f
}

// ruleCodes are the codes of the rules that have a name (people.Refused); a
// rule without one is people_change_not_allowed.
var ruleCodes = map[string]string{
	"the last admin":                            "people_last_admin",
	"their own role or switch":                  "people_own_account",
	"an administrator of the identity provider": "people_provider_admin",
}

// invalidFields are the members of a change that Keycloak's names of a value
// stand for.
var invalidFields = map[string]string{people.RatingAttribute: "maxRating", "firstName": "displayName", "lastName": "displayName"}

// peopleRefusal is the status and the refusal for err; text where the routes
// other than PATCH answer its sentence alone. It logs what the answer does not
// say.
func peopleRefusal(w http.ResponseWriter, err error) (status int, f refusal, text bool) {
	plain := func(status int, code, message string) (int, refusal, bool) {
		return status, refusal{Error: code, Message: message}, true
	}
	var refused *people.Refused
	var inv *people.Invalid
	var kcInvalid *keycloak.Invalid
	var kcFailed *keycloak.Failed
	var notKept *people.NotKept
	var unfinished *people.Unfinished
	var roleChanged *people.RoleChanged
	var librariesChanged *people.LibrariesChanged
	switch {
	// First: its cause is one of the errors below, its answer is not theirs.
	case errors.As(err, &unfinished):
		return plain(http.StatusBadGateway, "people_change_unfinished", unfinishedWords(unfinished))
	case errors.As(err, &roleChanged):
		return http.StatusConflict, refusal{Error: "role_changed", Values: map[string]any{"name": roleChanged.Name},
			Message: "The role of " + roleChanged.Name + " has changed. Nothing was saved."}, false
	case errors.As(err, &librariesChanged):
		return http.StatusConflict, refusal{Error: "libraries_changed", Values: map[string]any{"name": librariesChanged.Name},
			Message: "The libraries of " + librariesChanged.Name + " have changed. Nothing was saved."}, false
	case errors.Is(err, errOtherAccount):
		return http.StatusConflict, refusal{Error: "account_changed",
			Message: "This is another account than the one the change was meant for. Nothing was changed."}, false
	case errors.Is(err, errNotGone):
		return plain(http.StatusServiceUnavailable, "people_delete_unavailable", "Accounts cannot be deleted right now. Try again in a few minutes.")
	case errors.Is(err, people.ErrBusy):
		w.Header().Set("Retry-After", "10")
		return plain(http.StatusServiceUnavailable, "people_busy", "Another change of an account is still running. Try again in a moment.")
	case errors.Is(err, errLibrariesUnknown):
		return plain(http.StatusBadGateway, "people_libraries_unknown", "The catalog did not say which libraries it has, so nothing was changed. Try again in a moment.")
	case errors.As(err, &notKept):
		log.Printf("people: %v", err)
		return plain(http.StatusBadGateway, "people_value_not_kept", fmt.Sprintf("Keycloak did not keep %s: the realm's user profile does not declare it yet, or another change came between. The realm Job declares it (see the RealmConfigured condition); then try again.",
			strings.Join(notKept.Attributes, ", ")))
	case errors.Is(err, people.ErrNotFound) || errors.Is(err, keycloak.ErrNotFound):
		return plain(http.StatusNotFound, "person_not_found", "No such person.")
	case errors.Is(err, people.ErrUsernameUsed):
		return plain(http.StatusConflict, "username_taken", "That username is taken: choose another.")
	case errors.Is(err, people.ErrEmailUsed):
		return http.StatusConflict, refuseAddressTaken, false
	case errors.As(err, &kcInvalid) && kcInvalid.Field == "email":
		// An address Keycloak's own check declines, such as one with a
		// local part over 64 characters.
		log.Printf("people: keycloak declined %s (%s)", kcInvalid.Field, kcInvalid.Code)
		return http.StatusBadRequest, refuseNotAnAddress, false
	case errors.As(err, &refused):
		code, named := ruleCodes[refused.Rule]
		if !named {
			code = "people_change_not_allowed"
		}
		return plain(http.StatusConflict, code, refused.Message)
	case errors.As(err, &inv):
		return http.StatusBadRequest, valueRefusal(inv.Message, inv.Field), true
	case errors.Is(err, people.ErrRatingNotKept):
		log.Printf("people: %v", err)
		return plain(http.StatusBadGateway, "people_value_not_kept", "Keycloak did not keep the rating cap: the realm's user profile does not declare max_rating yet. The realm Job declares it (see the RealmConfigured condition); then try again.")
	case errors.As(err, &kcInvalid):
		log.Printf("people: keycloak declined %s (%s)", kcInvalid.Field, kcInvalid.Code)
		return http.StatusBadRequest, valueRefusal(invalidWords(kcInvalid), invalidFields[kcInvalid.Field]), true
	case errors.Is(err, keycloak.ErrRefused):
		log.Printf("people: %v", err)
		return plain(http.StatusServiceUnavailable, "people_client_refused", "Keycloak refused the People page's client: its secret, or the roles the realm Job gives it. See the RealmConfigured condition of the platform.")
	case errors.Is(err, keycloak.ErrUnreachable):
		log.Printf("people: %v", err)
		return plain(http.StatusBadGateway, "people_provider_unanswered", "Keycloak did not answer. Try again in a moment.")
	case errors.As(err, &kcFailed):
		log.Printf("people: %v", err)
		return plain(http.StatusBadGateway, "people_provider_failed", fmt.Sprintf("Keycloak refused the change (HTTP %d).", kcFailed.Status))
	default:
		log.Printf("people: %v", err)
		return plain(http.StatusInternalServerError, "people_change_failed", "The change failed; the log of portal-api says why.")
	}
}

// invalidWords says which value Keycloak declined.
func invalidWords(e *keycloak.Invalid) string {
	switch e.Field {
	case people.RatingAttribute:
		return fmt.Sprintf("A rating cap is an age from 0 to %d.", people.MaxRating)
	case "username":
		return "Keycloak does not take that username: use letters a to z, digits, and . _ -"
	case "firstName", "lastName":
		return "Keycloak does not take that name."
	}
	return "Keycloak does not take one of the values."
}
