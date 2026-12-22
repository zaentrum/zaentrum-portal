// Package people is the realm's people as the People page manages them: one
// account per person, a role — admin or user — and, for a user, what limits
// them: a rating cap and the other rights (rights.go). It works through the
// realm's people client (package keycloak), and keeps the rules that make the
// page safe to hand to more than one admin:
//
//   - The last enabled admin is never deleted, disabled or made a user: the
//     platform would have nobody left to administer it.
//   - Nobody changes their own role or switches themselves off, or deletes
//     themselves here (an account is deleted by its owner from the apps).
//   - An account that holds a role of realm-management — the first admin, or
//     anyone given one in Keycloak's admin console — is Keycloak's to change.
//     The people client could reset such an account's password or delete it
//     (manage-users reaches every user of the realm); the page does not, so
//     an admin of the platform cannot make themselves one of Keycloak's.
//   - Accounts of the platform's own (the self-test's) and the service
//     accounts of clients are not people and are neither listed nor changed.
//   - One change of an account runs at a time (alone, in rights.go), so that
//     none is lost and two admins cannot take the role from each other at once.
//   - Who becomes an admin is granted the role before their limits are lifted,
//     and a role is taken only once the limits sent with it are kept: a change
//     that stops part way leaves no user without the limits they had
//     (Unfinished).
//   - One address belongs to one account: an address another account of the
//     realm has — the platform's own too — is refused. The look before a
//     write finds one already there; the realm's own refusal at the write
//     holds against another write at the same moment where the realm lets no
//     two users have one address (the bundled realm's duplicateEmailsAllowed
//     false). In a realm that lets two users have one, two writes at once can
//     each find the address free and both keep it.
//
// A rating cap is the user attribute max_rating, an age from 0 to 21, which
// the viewers' access tokens carry as the claim max_rating (no attribute, no
// claim, no cap). Keycloak drops an attribute its user profile does not
// declare without saying so; every write that sets one reads it back.
package people

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak"
)

// The realm roles a person holds: everyone the user role, an admin the admin
// role besides.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	// RatingAttribute is the user attribute a rating cap is kept in, and
	// the access token's claim.
	RatingAttribute = "max_rating"
	// MaxRating is the highest cap: an age.
	MaxRating = 21

	// realmManagement is the client whose roles make a Keycloak administrator.
	realmManagement = "realm-management"
)

// Person is one account as the People page shows it.
type Person struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email,omitempty"`
	Enabled     bool   `json:"enabled"`
	// Role is admin or user.
	Role string `json:"role"`
	// MaxRating is the rating cap, an age; null for none.
	MaxRating *int `json:"maxRating"`
	Rights
	// CreatedAt is when the account was made; null for one Keycloak keeps no
	// time of (an imported one).
	CreatedAt *time.Time `json:"createdAt"`
	// Managed says where the account is changed: "" on the People page,
	// "keycloak" in Keycloak's admin console (it holds a realm-management
	// role).
	Managed string `json:"managed,omitempty"`
}

// Rules, broken.
var (
	ErrNotFound     = errors.New("no such person")
	ErrUsernameUsed = errors.New("that username is taken")
	// ErrEmailUsed: another account has the address.
	ErrEmailUsed = errors.New("another account has that address")
	// ErrBusy: the change before did not end within LockWait; this one did
	// nothing.
	ErrBusy = errors.New("another change of an account is still running")
)

// Unfinished is a change of a role that failed after writing had begun, with
// what the account is as read after the failure.
type Unfinished struct {
	ID string
	// Name is the person's, for the answer to the admin; never for the log.
	Name string
	// Role is admin or user, "" where the account could not be read.
	Role string
	// Limited: the account holds a rating cap or another limit.
	Limited bool
	Err     error
}

// Now says what the account is: its role, and whether it holds limits.
func (e *Unfinished) Now() string {
	role := ""
	switch e.Role {
	case RoleAdmin:
		role = "an admin"
	case RoleUser:
		role = "a user"
	default:
		return "not known"
	}
	if e.Limited {
		return role + " with limits"
	}
	return role + " without limits"
}

func (e *Unfinished) Error() string {
	return "the change stopped part way, the account is " + e.Now() + ": " + e.Err.Error()
}

func (e *Unfinished) Unwrap() error { return e.Err }

// unfinished reads what the account id is after a change that failed, on a
// deadline of its own: the change's may be what ran out.
func (s *Service) unfinished(ctx context.Context, id, name string, cause error) error {
	ctx, cancel := writing(ctx)
	defer cancel()
	out := &Unfinished{ID: id, Name: name, Err: cause}
	if a, err := s.one(ctx, id); err == nil {
		_, capped := a.user.Attribute(RatingAttribute)
		out.Role, out.Limited = s.person(a).Role, capped || len(rightsHeld(a.user)) > 0
	}
	return out
}

// Refused is a change the rules do not allow, in words for the admin. Rule
// names the rule for the log, without naming the person; "" for one that has
// no name.
type Refused struct{ Message, Rule string }

func (e *Refused) Error() string { return e.Message }

func refused(format string, args ...any) error {
	return &Refused{Message: fmt.Sprintf(format, args...)}
}

// ruled is refused, with the rule's name.
func ruled(rule, format string, args ...any) error {
	return &Refused{Rule: rule, Message: fmt.Sprintf(format, args...)}
}

// Invalid is a value the page does not take, in words for the admin. Field is
// the member of a change that holds it, "" where no one member does.
type Invalid struct{ Message, Field string }

func (e *Invalid) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &Invalid{Message: fmt.Sprintf(format, args...)}
}

// invalidIn is invalid, of one field.
func invalidIn(field, format string, args ...any) error {
	return &Invalid{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Service is the realm's people.
type Service struct {
	kc *keycloak.Client
	// adminRole and userRole are the realm roles behind admin and user.
	adminRole, userRole string
	// hidden are usernames of the platform's own accounts.
	hidden []string
	// changing holds the one change that runs (alone).
	changing chan struct{}
}

// New is the realm's people through kc. hidden names the platform's own
// accounts, which are not people.
func New(kc *keycloak.Client, adminRole, userRole string, hidden []string) *Service {
	return &Service{kc: kc, adminRole: adminRole, userRole: userRole, hidden: hidden, changing: make(chan struct{}, 1)}
}

// Configured reports whether the people client has its credential.
func (s *Service) Configured() bool { return s != nil && s.kc.Configured() }

// Keycloak is the client the service works through.
func (s *Service) Keycloak() *keycloak.Client { return s.kc }

// account is a user and what decides their role: their realm roles, held
// in any way and held directly, and the roles of realm-management they hold
// in any way.
type account struct {
	user      *keycloak.User
	effective []string
	mappings  keycloak.Mappings
	managing  []string
}

func (a account) admin(role string) bool { return slices.Contains(a.effective, role) }

// keycloakAdmin: the account holds a role of realm-management, found by its
// effective roles: given directly, through a group or through a composite
// role.
func (a account) keycloakAdmin() bool { return len(a.managing) > 0 }

func (s *Service) isHidden(u *keycloak.User) bool {
	return slices.Contains(s.hidden, u.Username())
}

// person is how an account reads on the page.
func (s *Service) person(a account) Person {
	u := a.user
	p := Person{
		ID: u.ID(), Username: u.Username(), DisplayName: displayName(u), Email: u.Email(),
		Enabled: u.Enabled(), Role: RoleUser, Rights: rights(u),
	}
	if a.admin(s.adminRole) {
		p.Role = RoleAdmin
	}
	if v, ok := u.Attribute(RatingAttribute); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			p.MaxRating = &n
		}
	}
	if t := u.Created(); !t.IsZero() {
		p.CreatedAt = &t
	}
	if a.keycloakAdmin() {
		p.Managed = "keycloak"
	}
	return p
}

// displayName is a person's name as the page shows it: first and last name,
// else the username.
func displayName(u *keycloak.User) string {
	name := strings.TrimSpace(strings.TrimSpace(u.FirstName()) + " " + strings.TrimSpace(u.LastName()))
	if name == "" {
		return u.Username()
	}
	return name
}

// caught is deferred in a goroutine a request starts, where the router's
// recovery doesn't reach: a fault in reading what is ends that read, as its
// error, and is logged with where it was — it never ends portal-api.
func caught(what string, err *error) {
	if fault := recover(); fault != nil {
		log.Printf("people: the read of %s stopped on a fault: %q at %q", what, fmt.Sprint(fault), string(debug.Stack()))
		*err = fmt.Errorf("the read of %s stopped on a fault in portal-api: %v", what, fault)
	}
}

// The three reads of an account's roles, as variables so that a test can
// make one fault.
var (
	effectiveRolesOf = (*keycloak.Client).EffectiveRealmRoles
	mappingsOf       = (*keycloak.Client).Mappings
	managingRolesOf  = func(kc *keycloak.Client, ctx context.Context, id string) ([]string, error) {
		return kc.EffectiveClientRoles(ctx, id, realmManagement)
	}
)

// load reads one account: the user and their roles.
func (s *Service) load(ctx context.Context, u *keycloak.User) (account, error) {
	a := account{user: u}
	var wg sync.WaitGroup
	var errEff, errMap, errMan error
	wg.Add(3)
	id := u.ID()
	go func() {
		defer wg.Done()
		defer caught("the effective roles of "+id, &errEff)
		a.effective, errEff = effectiveRolesOf(s.kc, ctx, id)
	}()
	go func() {
		defer wg.Done()
		defer caught("the role mappings of "+id, &errMap)
		a.mappings, errMap = mappingsOf(s.kc, ctx, id)
	}()
	go func() {
		defer wg.Done()
		defer caught("the roles of realm-management of "+id, &errMan)
		a.managing, errMan = managingRolesOf(s.kc, ctx, id)
	}()
	wg.Wait()
	for _, err := range []error{errEff, errMap, errMan} {
		if err != nil {
			return a, err
		}
	}
	return a, nil
}

// accounts reads every person's account, a few at a time.
func (s *Service) accounts(ctx context.Context) ([]account, error) {
	users, err := s.kc.Users(ctx)
	if err != nil {
		return nil, err
	}
	var kept []*keycloak.User
	for _, u := range users {
		if !s.isHidden(u) {
			kept = append(kept, u)
		}
	}
	out := make([]account, len(kept))
	errs := make([]error, len(kept))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, u := range kept {
		id := u.ID()
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			defer caught("the account "+id, &errs[i])
			out[i], errs[i] = s.load(ctx, u)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// one reads a person's account by id; a hidden or missing one, and a client's
// service account, is ErrNotFound.
func (s *Service) one(ctx context.Context, id string) (account, error) {
	u, err := s.kc.User(ctx, id)
	if errors.Is(err, keycloak.ErrNotFound) {
		return account{}, ErrNotFound
	}
	if err != nil {
		return account{}, err
	}
	if s.isHidden(u) {
		return account{}, ErrNotFound
	}
	service, err := s.isServiceAccount(ctx, u)
	if err != nil {
		return account{}, err
	}
	if service {
		return account{}, ErrNotFound
	}
	return s.load(ctx, u)
}

// List is everyone, by display name.
func (s *Service) List(ctx context.Context) ([]Person, error) {
	accts, err := s.accounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Person, 0, len(accts))
	for _, a := range accts {
		out = append(out, s.person(a))
	}
	slices.SortFunc(out, func(a, b Person) int {
		if c := strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); c != 0 {
			return c
		}
		return strings.Compare(a.Username, b.Username)
	})
	return out, nil
}

// Get is one person.
func (s *Service) Get(ctx context.Context, id string) (Person, error) {
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, err
	}
	return s.person(a), nil
}

// IDOf is the id of the person who signs in with username: as it is written,
// and only where nobody has that, in whatever letters, as two usernames can
// be one another's in other letters. ErrNotFound for one that is no person's,
// one of the platform's own accounts among them.
func (s *Service) IDOf(ctx context.Context, username string) (string, error) {
	users, err := s.kc.Users(ctx)
	if err != nil {
		return "", err
	}
	folded := ""
	for _, u := range users {
		if s.isHidden(u) {
			continue
		}
		if u.Username() == username {
			return u.ID(), nil
		}
		if folded == "" && strings.EqualFold(u.Username(), username) {
			folded = u.ID()
		}
	}
	if folded == "" {
		return "", ErrNotFound
	}
	return folded, nil
}

// ─── validation ──────────────────────────────────────────────────────────────

// Usernames: lower-case letters, digits, '.', '_' and '-', 3 to 64 of them,
// starting and ending with a letter or a digit. What a person types on a TV.
const (
	minUsername = 3
	maxUsername = 64
	maxName     = 100
)

// CleanUsername reads a username as typed: trimmed, lower-cased.
func CleanUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case u == "":
		return "", invalid("A username is needed: what the person signs in with.")
	case len(u) < minUsername || len(u) > maxUsername:
		return "", invalid("A username has %d to %d characters.", minUsername, maxUsername)
	}
	for i, r := range u {
		letter := r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
		if !letter && (i == 0 || i == len(u)-1 || !strings.ContainsRune("._-", r)) {
			return "", invalid("A username has letters a to z, digits, and . _ - between them.")
		}
	}
	return u, nil
}

// nameProhibited is what Keycloak's person-name validator refuses in a name.
const nameProhibited = `<>&"$%!#?§;*~/\|^=[]{}()`

// CleanName reads a display name: trimmed, 1 to 100 characters, none that
// Keycloak refuses in a name.
func CleanName(raw string) (string, error) {
	n := strings.TrimSpace(raw)
	switch {
	case n == "":
		return "", invalidIn("displayName", "A name is needed: what the page and the apps call the person.")
	case utf8.RuneCountInString(n) > maxName:
		return "", invalidIn("displayName", "A name has at most %d characters.", maxName)
	}
	for _, r := range n {
		if unicode.IsControl(r) || strings.ContainsRune(nameProhibited, r) {
			return "", invalidIn("displayName", "A name may not hold any of %s.", nameProhibited)
		}
	}
	return n, nil
}

// CheckRole is admin or user.
func CheckRole(role string) error {
	if role != RoleAdmin && role != RoleUser {
		return invalidIn("role", `A role is "admin" or "user".`)
	}
	return nil
}

// CheckRating is a cap from 0 to MaxRating.
func CheckRating(n int) error {
	if n < 0 || n > MaxRating {
		return invalidIn("maxRating", "A rating cap is an age from 0 to %d.", MaxRating)
	}
	return nil
}

// ─── changes ─────────────────────────────────────────────────────────────────

// NewPerson is a person to add. Email is their address, "" for none, as the
// caller read it: one address alone.
type NewPerson struct {
	Username    string
	DisplayName string
	Email       string
	Role        string
	MaxRating   *int
}

// Create adds a person: enabled, without a password — the invite sets it —
// holding the user role, and the admin role for an admin.
func (s *Service) Create(ctx context.Context, np NewPerson) (Person, error) {
	username, err := CleanUsername(np.Username)
	if err != nil {
		return Person{}, err
	}
	name, err := CleanName(np.DisplayName)
	if err != nil {
		return Person{}, err
	}
	if err := CheckRole(np.Role); err != nil {
		return Person{}, err
	}
	attrs := map[string]string{}
	if np.MaxRating != nil {
		if err := CheckRating(*np.MaxRating); err != nil {
			return Person{}, err
		}
		if np.Role == RoleAdmin {
			return Person{}, adminCapped()
		}
		attrs[RatingAttribute] = strconv.Itoa(*np.MaxRating)
	}
	if slices.Contains(s.hidden, username) {
		return Person{}, ErrUsernameUsed
	}
	if np.Email != "" {
		if err := s.addressFree(ctx, np.Email, ""); err != nil {
			return Person{}, err
		}
	}
	id, err := s.kc.Create(ctx, keycloak.NewUser{Username: username, FirstName: name, Email: np.Email, Attributes: attrs})
	switch {
	case errors.Is(err, keycloak.ErrConflict):
		return Person{}, ErrUsernameUsed
	case errors.Is(err, keycloak.ErrEmailConflict):
		return Person{}, ErrEmailUsed
	case err != nil:
		return Person{}, err
	}
	// A person half made — no role, or a cap Keycloak did not keep — is not
	// left behind.
	undo := func(cause error) (Person, error) {
		if derr := s.kc.Delete(context.WithoutCancel(ctx), id); derr != nil && !errors.Is(derr, keycloak.ErrNotFound) {
			return Person{}, fmt.Errorf("%w (and the account %s could not be removed again: %v)", cause, id, derr)
		}
		return Person{}, cause
	}
	want := []string{s.userRole}
	if np.Role == RoleAdmin {
		want = append(want, s.adminRole)
	}
	if err := s.grant(ctx, id, want); err != nil {
		return undo(err)
	}
	a, err := s.one(ctx, id)
	if err != nil {
		return undo(err)
	}
	if err := keptRating(a.user, np.MaxRating); err != nil {
		return undo(err)
	}
	return s.person(a), nil
}

// grant maps the named realm roles to a user, those they lack.
func (s *Service) grant(ctx context.Context, id string, names []string) error {
	available, err := s.kc.AvailableRealmRoles(ctx, id)
	if err != nil {
		return err
	}
	var add []keycloak.Role
	for _, name := range names {
		i := slices.IndexFunc(available, func(r keycloak.Role) bool { return r.Name == name })
		if i < 0 {
			continue // held already, or not a role of this realm (checked below)
		}
		add = append(add, available[i])
	}
	if err := s.kc.AddRealmRoles(ctx, id, add); err != nil {
		return err
	}
	effective, err := s.kc.EffectiveRealmRoles(ctx, id)
	if err != nil {
		return err
	}
	for _, name := range names {
		if !slices.Contains(effective, name) {
			return fmt.Errorf("the realm has no role %s to grant", name)
		}
	}
	return nil
}

// ErrRatingNotKept: Keycloak dropped the cap — its user profile does not
// declare max_rating (the realm Job declares it).
var ErrRatingNotKept = errors.New("keycloak did not keep the rating cap")

func keptRating(u *keycloak.User, want *int) error {
	v, ok := u.Attribute(RatingAttribute)
	switch {
	case want == nil && !ok:
		return nil
	case want != nil && ok && v == strconv.Itoa(*want):
		return nil
	}
	return ErrRatingNotKept
}

func adminCapped() error {
	return &Invalid{Message: adminHasNone}
}

// addressFree refuses an address that an account of the realm other than
// except has, compared without regard to case, as Keycloak keeps an address
// in lower case. It is asked in every realm, one that lets two users have one
// address too. It looks at the realm as it is: nothing holds the address
// between this look and the write, where the realm's own refusal — in a realm
// that lets no two users have one — is the guard (ErrEmailUsed either way).
func (s *Service) addressFree(ctx context.Context, address, except string) error {
	users, err := s.kc.Users(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		if u.ID() != except && strings.EqualFold(strings.TrimSpace(u.Email()), address) {
			return ErrEmailUsed
		}
	}
	return nil
}

// Change is what a PATCH changes; nil leaves it as it is. ClearRating removes
// the cap. Email is an address as the caller read it — one address alone —
// and "" removes the person's.
type Change struct {
	DisplayName *string
	Email       *string
	Role        *string
	MaxRating   *int
	ClearRating bool
	Enabled     *bool
	// IfRole, where it is set, is the role the change was made for: of a
	// person who has another by now, nothing is written.
	IfRole *string
	// IfLibraries, where it is set, is the list the change was made over, nil
	// for none: of a person whose list is another by now, nothing is written.
	// It is compared as a set.
	IfLibraries *[]string
	RightsChange
}

// RoleChanged is a change that was made for a role the person no longer has.
type RoleChanged struct{ Name string }

func (e *RoleChanged) Error() string { return "the role of " + e.Name + " has changed" }

// LibrariesChanged is a change that was made over a list of libraries the
// person no longer has.
type LibrariesChanged struct{ Name string }

func (e *LibrariesChanged) Error() string { return "the libraries of " + e.Name + " have changed" }

// Update changes a person, as caller (the subject of the admin's token).
func (s *Service) Update(ctx context.Context, caller, id string, ch Change) (Person, error) {
	changed, err := ch.attributes()
	if err != nil {
		return Person{}, err
	}
	done, err := s.alone(ctx)
	if err != nil {
		return Person{}, err
	}
	defer done()
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, err
	}
	p := s.person(a)
	// From here on the account is named by the id the identity provider
	// answered, not as the request spelled it: the rules compare it.
	id = p.ID
	// Before anything else, and on the account as it was read just now, alone:
	// what was decided for another role is not written in part either.
	if ch.IfRole != nil {
		if err := CheckRole(*ch.IfRole); err != nil {
			var inv *Invalid
			if errors.As(err, &inv) {
				inv.Field = "ifRole"
			}
			return Person{}, err
		}
		if p.Role != *ch.IfRole {
			return Person{}, &RoleChanged{Name: p.DisplayName}
		}
	}
	// The same of the libraries: a list sent from a page that is older than a
	// narrowing would give back what was taken off.
	if ch.IfLibraries != nil && !slices.Equal(sorted(*ch.IfLibraries), sorted(a.user.Values(LibrariesAttribute))) {
		return Person{}, &LibrariesChanged{Name: p.DisplayName}
	}
	if a.keycloakAdmin() {
		return Person{}, keycloakManaged(p)
	}
	// An id the catalog does not name is kept, not given: on the account as it
	// was read just now.
	for _, id := range ch.Unlisted {
		if !slices.Contains(a.user.Values(LibrariesAttribute), id) {
			return Person{}, NoSuchLibrary()
		}
	}
	name := p.DisplayName
	if ch.DisplayName != nil {
		if name, err = CleanName(*ch.DisplayName); err != nil {
			return Person{}, err
		}
	}
	role := p.Role
	if ch.Role != nil {
		if err := CheckRole(*ch.Role); err != nil {
			return Person{}, err
		}
		role = *ch.Role
	}
	enabled := p.Enabled
	if ch.Enabled != nil {
		enabled = *ch.Enabled
	}
	email := p.Email
	if ch.Email != nil {
		email = *ch.Email
	}
	// Keycloak keeps an address in lower case: the same one in other letters
	// changes nothing.
	emailChanged := !strings.EqualFold(email, p.Email)
	rating := p.MaxRating
	switch {
	case ch.ClearRating:
		rating = nil
	case ch.MaxRating != nil:
		if err := CheckRating(*ch.MaxRating); err != nil {
			return Person{}, err
		}
		rating = ch.MaxRating
	}
	held := rightsHeld(a.user)
	limits, limitsChanged, limiting := maps.Clone(held), false, ch.MaxRating != nil
	for name, vals := range changed {
		limitsChanged = limitsChanged || !slices.Equal(vals, held[name])
		if len(vals) == 0 {
			delete(limits, name)
		} else {
			limits[name], limiting = vals, true
		}
	}
	// No limit is set on an admin, and nobody becomes one who keeps some. An
	// admin who holds one from elsewhere can still be changed: switched off,
	// above all.
	if role == RoleAdmin && (limiting || p.Role != RoleAdmin && (rating != nil || len(limits) > 0)) {
		return Person{}, adminCapped()
	}
	// One's own account is told by the id the identity provider answered,
	// however the request spelled it.
	if p.ID == caller && (role != p.Role || enabled != p.Enabled) {
		return Person{}, s.ownRefusal(ctx, p, ruled("their own role or switch", "You cannot change your own role or switch yourself off: another admin can."))
	}
	if p.Role == RoleAdmin && p.Enabled && (role != RoleAdmin || !enabled) {
		if err := s.notLastAdmin(ctx, p.ID, p); err != nil {
			return Person{}, err
		}
	}
	if emailChanged && email != "" {
		if err := s.addressFree(ctx, email, p.ID); err != nil {
			return Person{}, err
		}
	}

	u := a.user
	if name != p.DisplayName {
		u.SetName(name)
	}
	if enabled != p.Enabled {
		u.SetEnabled(enabled)
	}
	if emailChanged {
		u.SetEmail(email)
	}
	profileChanged := name != p.DisplayName || enabled != p.Enabled || emailChanged
	limitsWritten := limitsChanged || !sameRating(rating, p.MaxRating)
	setLimits := func() {
		if !sameRating(rating, p.MaxRating) {
			v := ""
			if rating != nil {
				v = strconv.Itoa(*rating)
			}
			u.SetAttribute(RatingAttribute, v)
		}
		if limitsChanged {
			for name := range changed {
				u.SetValues(name, limits[name])
			}
		}
	}

	// From here on the request's end no longer ends what is written (alone).
	ctx, cancel := writing(ctx)
	defer cancel()
	write := func() error {
		err := s.kc.Update(ctx, u)
		// An update never changes the username: a conflict is the address.
		if emailChanged && (errors.Is(err, keycloak.ErrEmailConflict) || errors.Is(err, keycloak.ErrConflict)) {
			return ErrEmailUsed
		}
		return err
	}
	// failed is a failure once writing has begun: with a change of the role,
	// the answer says what the account is now.
	failed := func(err error) (Person, error) {
		if role != p.Role {
			return Person{}, s.unfinished(ctx, id, name, err)
		}
		return Person{}, err
	}

	// Who becomes an admin keeps their limits until the role is theirs: the
	// other way round, a role that is then not granted leaves a user with
	// none. Everyone else's limits are written first, so that who stops being
	// an admin has them before the role goes.
	promoted := role == RoleAdmin && p.Role != RoleAdmin
	if !promoted {
		setLimits()
	}
	if profileChanged || limitsWritten && !promoted {
		if err := write(); err != nil {
			// Nothing but this write was asked of the identity provider.
			return Person{}, err
		}
	}
	if role != p.Role {
		if !promoted && limitsWritten {
			back, err := s.kc.User(ctx, id)
			if err == nil {
				err = kept(back, rating, limits)
			}
			if err != nil {
				return failed(err)
			}
		}
		if err := s.setRole(ctx, a, role); err != nil {
			return failed(err)
		}
		if promoted && limitsWritten {
			setLimits()
			if err := write(); err != nil {
				return failed(err)
			}
		}
	}
	after, err := s.one(ctx, id)
	if err != nil {
		return failed(err)
	}
	if err := kept(after.user, rating, limits); err != nil {
		return failed(err)
	}
	np := s.person(after)
	if np.Role != role {
		// The admin role through a group or a composite stays, whatever is
		// unmapped here.
		return np, refused("%s holds the admin role through a group or a composite role in Keycloak: change it in Keycloak's admin console.", np.DisplayName)
	}
	return np, nil
}

// kept is whether the account holds the cap and the rights as written.
func kept(u *keycloak.User, rating *int, limits map[string][]string) error {
	if err := keptRating(u, rating); err != nil {
		return err
	}
	return keptRights(u, limits)
}

func sameRating(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// setRole maps the admin role to an account, or unmaps it; the user role
// either way.
func (s *Service) setRole(ctx context.Context, a account, role string) error {
	if role == RoleAdmin {
		return s.grant(ctx, a.user.ID(), []string{s.userRole, s.adminRole})
	}
	var drop []keycloak.Role
	for _, r := range a.mappings.Realm {
		if r.Name == s.adminRole {
			drop = append(drop, r)
		}
	}
	if err := s.kc.RemoveRealmRoles(ctx, a.user.ID(), drop); err != nil {
		return err
	}
	return s.grant(ctx, a.user.ID(), []string{s.userRole})
}

// notLastAdmin refuses a change that would leave no enabled admin but p.
func (s *Service) notLastAdmin(ctx context.Context, id string, p Person) error {
	accts, err := s.accounts(ctx)
	if err != nil {
		return err
	}
	for _, a := range accts {
		if a.user.ID() != id && a.user.Enabled() && a.admin(s.adminRole) {
			return nil
		}
	}
	return ruled("the last admin", "%s is the last admin: make someone else an admin first.", p.DisplayName)
}

// ownRefusal is the refusal of a change of one's own account: otherwise, which
// sends to another admin, where there is one.
func (s *Service) ownRefusal(ctx context.Context, p Person, otherwise error) error {
	if p.Role != RoleAdmin || !p.Enabled {
		return otherwise
	}
	var last *Refused
	switch err := s.notLastAdmin(ctx, p.ID, p); {
	case errors.As(err, &last):
		return ruled("the last admin", "You are the last admin: make someone else an admin first.")
	case err != nil:
		return err
	}
	return otherwise
}

func keycloakManaged(p Person) error {
	return ruled("an administrator of the identity provider", "%s administers Keycloak itself: change this account in Keycloak's admin console.", p.DisplayName)
}

// CanDelete says whether caller may delete the person id, and answers them.
func (s *Service) CanDelete(ctx context.Context, caller, id string) (Person, error) {
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, err
	}
	p := s.person(a)
	id = p.ID
	switch {
	case a.keycloakAdmin():
		return p, keycloakManaged(p)
	case p.ID == caller:
		return p, s.ownRefusal(ctx, p, refused("You cannot delete your own account here: another admin can, or you delete it from the apps."))
	case p.Role == RoleAdmin && p.Enabled:
		if err := s.notLastAdmin(ctx, p.ID, p); err != nil {
			return p, err
		}
	}
	return p, nil
}

// Delete deletes a person's account. Gone already is no error. That it is not
// the last admin's is looked at again here, where no other change runs:
// another admin may have lost the role since CanDelete said yes.
//
// nil is what the identity provider answered, not yet that the account is
// gone: that is keycloak.Client.Has's to say.
func (s *Service) Delete(ctx context.Context, id string) error {
	done, err := s.alone(ctx)
	if err != nil {
		return err
	}
	defer done()
	a, err := s.one(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if p := s.person(a); p.Role == RoleAdmin && p.Enabled {
		if err := s.notLastAdmin(ctx, p.ID, p); err != nil {
			return err
		}
	}
	ctx, cancel := writing(ctx)
	defer cancel()
	err = s.kc.Delete(ctx, id)
	if errors.Is(err, keycloak.ErrNotFound) {
		return nil
	}
	return err
}

// CanDeleteOwn says whether the person id may delete their own account: not
// the last admin, not a Keycloak administrator, not one of the platform's own
// accounts. A person already gone is ErrNotFound.
func (s *Service) CanDeleteOwn(ctx context.Context, id string) (Person, error) {
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, err
	}
	p := s.person(a)
	switch {
	case a.keycloakAdmin():
		return p, refused("Your account administers Keycloak itself: it is removed in Keycloak's admin console.")
	case p.Role == RoleAdmin && p.Enabled:
		if err := s.notLastAdmin(ctx, p.ID, p); err != nil {
			return p, refused("You are the last admin: make someone else an admin first.")
		}
	}
	return p, nil
}

// CanInvite says whether caller may send person id an invite.
func (s *Service) CanInvite(ctx context.Context, caller, id string) (Person, error) {
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, err
	}
	p := s.person(a)
	switch {
	case a.keycloakAdmin():
		return p, keycloakManaged(p)
	case p.ID == caller:
		return p, refused("You are signed in already: change your own password in your account settings.")
	case !p.Enabled:
		return p, refused("%s is switched off: switch them on first, or the invite leads nowhere.", p.DisplayName)
	}
	return p, nil
}

// ─── a second factor (P.C14) ─────────────────────────────────────────────────

// SecondFactorKinds are the credential types of the identity provider that
// are a second factor: an authenticator app (otp), a security key or a
// passkey (webauthn, webauthn-passwordless), and the recovery codes that
// stand in for one (recovery-authn-codes). A password is none of them, and
// is never removed here; a type not named here is neither shown nor removed.
var SecondFactorKinds = []string{"otp", "webauthn", "webauthn-passwordless", "recovery-authn-codes"}

// SecondFactor is what the security tab says of an account's second factor:
// whether it has one, and of which kinds (SecondFactorKinds), each once, in
// that order.
type SecondFactor struct {
	Set   bool     `json:"set"`
	Kinds []string `json:"kinds"`
}

// ErrSecondFactorStays: the identity provider answered the removal of a
// second factor, and still lists one.
var ErrSecondFactorStays = errors.New("the identity provider kept a second factor")

// secondFactor reads which second factors the credentials hold.
func secondFactor(creds []keycloak.Credential) SecondFactor {
	out := SecondFactor{Kinds: []string{}}
	for _, kind := range SecondFactorKinds {
		if slices.ContainsFunc(creds, func(c keycloak.Credential) bool { return c.Type == kind }) {
			out.Kinds = append(out.Kinds, kind)
		}
	}
	out.Set = len(out.Kinds) > 0
	return out
}

// SecondFactor is the person id, their second factor, and whether the account
// has a password; ErrNotFound for an account that is no person's.
func (s *Service) SecondFactor(ctx context.Context, id string) (Person, SecondFactor, bool, error) {
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, SecondFactor{}, false, err
	}
	creds, err := s.kc.Credentials(ctx, a.user.ID())
	if err != nil {
		return Person{}, SecondFactor{}, false, err
	}
	password := slices.ContainsFunc(creds, func(c keycloak.Credential) bool { return c.Type == "password" })
	return s.person(a), secondFactor(creds), password, nil
}

// RemoveSecondFactor removes every second factor of the person id, as caller
// (the subject of the admin's token), and answers the person and the kinds it
// removed. Nobody removes their own here — another admin can, or they change
// it under sign-in and security — and an account that administers the
// identity provider is changed in its console. A password stays. What is
// removed is read back: ErrSecondFactorStays where one is still listed. With
// an error, the kinds are those that went before it.
func (s *Service) RemoveSecondFactor(ctx context.Context, caller, id string) (Person, []string, error) {
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, nil, err
	}
	// From here on the account is named by the id the identity provider
	// answered, not as the request spelled it.
	p := s.person(a)
	id = p.ID
	switch {
	case a.keycloakAdmin():
		return p, nil, keycloakManaged(p)
	case id == caller:
		return p, nil, refused("Your own second factor is changed under sign-in and security, not here.")
	}
	creds, err := s.kc.Credentials(ctx, id)
	if err != nil {
		return p, nil, err
	}
	removed := []string{}
	for _, c := range creds {
		if !slices.Contains(SecondFactorKinds, c.Type) {
			continue
		}
		if err := s.kc.DeleteCredential(ctx, id, c.ID); err != nil && !errors.Is(err, keycloak.ErrNotFound) {
			return p, removed, err
		}
		if !slices.Contains(removed, c.Type) {
			removed = append(removed, c.Type)
		}
	}
	after, err := s.kc.Credentials(ctx, id)
	if err != nil {
		return p, removed, err
	}
	if left := secondFactor(after); left.Set {
		removed = slices.DeleteFunc(removed, func(kind string) bool { return slices.Contains(left.Kinds, kind) })
		return p, removed, fmt.Errorf("%w: %s", ErrSecondFactorStays, strings.Join(left.Kinds, ", "))
	}
	return p, removed, nil
}

// Invitee is the account an invite is for, as its page shows it; ErrNotFound
// for one that is gone, switched off or not a person's.
func (s *Service) Invitee(ctx context.Context, id string) (Person, error) {
	a, err := s.one(ctx, id)
	if err != nil {
		return Person{}, err
	}
	p := s.person(a)
	if !p.Enabled || a.keycloakAdmin() {
		return Person{}, ErrNotFound
	}
	return p, nil
}

// Accept clears whatever Keycloak would ask an invited person at their first
// sign-in (and a lockout of failed attempts before it), and sets the password
// they chose. The password comes last: an error of a step before it means that
// none was set, and no step after it can fail and leave the invite open for a
// second one. Where the password is refused, the rest stays cleared. It waits
// for its turn before it changes anything: where that takes too long
// (ErrBusy) nothing is set, and the invite stays open.
func (s *Service) Accept(ctx context.Context, id, password string) error {
	done, err := s.alone(ctx)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := writing(ctx)
	defer cancel()
	u, err := s.kc.User(ctx, id)
	if err != nil {
		return err
	}
	u.ClearRequiredActions()
	if err := s.kc.Update(ctx, u); err != nil {
		return err
	}
	_ = s.kc.ClearLockout(ctx, id)
	return s.kc.SetPassword(ctx, id, password)
}
