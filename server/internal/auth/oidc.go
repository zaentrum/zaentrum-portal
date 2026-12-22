// Package auth provides bearer-JWT authentication for the portal-api: a lazy,
// self-healing OIDC verifier (so the service boots even while the bundled
// Keycloak is still starting), and the policy that decides what a verified
// token may do — admin requests, an addon's own rows (policy.go).
package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Principal identifies an authenticated caller.
type Principal struct {
	Subject  string
	Username string
	Roles    []string // realm_access.roles
	// Client is the OIDC client the token was issued to: its authorized party
	// (azp), else its client_id claim. A realm signs tokens for every client
	// it serves, so who a person is says nothing about which application they
	// are using. This does.
	Client string
	// Expiry is when the token stops being accepted (its exp claim); zero for
	// the synthetic dev principal, which no token stands behind.
	Expiry time.Time

	// Admin and Addon are decided by the middleware's Policy once the token is
	// verified, never by a caller (see Policy.grant).
	//
	// Admin: the admin role, on a token issued to one of the portal's own
	// clients.
	Admin bool
	// Addon is the key of the addon whose rows this caller may write — set
	// for an addon's service account only, "" for everyone else.
	Addon string

	// addonClaim is the token's zaentrum_addon claim, which binds a service
	// account to an addon whose key is not its client id.
	addonClaim string
	// anonymous: authentication is disabled and this is the synthetic dev
	// principal, which no token stands behind.
	anonymous bool

	// RatingCapped: the token carries a rating cap, the max_rating claim,
	// whatever its value; a token without it is not capped.
	RatingCapped bool
	// LibraryLimited: the token carries a list of libraries, the libraries
	// claim, whatever its value; a token without it sees every library.
	LibraryLimited bool
	// Limits are the values of the two, as the token says them; nil where it
	// doesn't say whether the person has any (limitsOf).
	Limits *Limits
}

// HasRole reports whether the principal carries the named realm role.
func (p *Principal) HasRole(role string) bool {
	if p == nil || role == "" {
		return false
	}
	for _, r := range p.Roles {
		if r == role {
			return true
		}
	}
	return false
}

type ctxKey int

const principalKey ctxKey = 0

// WithPrincipal stores p on the context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey, p)
}

// PrincipalFrom returns the principal stored on the context, if any.
func PrincipalFrom(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey).(*Principal)
	return p, ok
}

// claims is the subset of the access-token payload we read.
type claims struct {
	PreferredUsername string `json:"preferred_username"`
	AuthorizedParty   string `json:"azp"`
	ClientID          string `json:"client_id"`
	// AddonKey is kept raw and read on its own: a realm admin who maps it
	// with another type than string must cost the addon its binding, not
	// every caller their roles.
	AddonKey    json.RawMessage `json:"zaentrum_addon"`
	RealmAccess struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
	limitClaims
}

// limitClaims are the claims that limit which titles a person is served: the
// rating cap and the list of libraries. Each is kept raw: its presence is
// what counts, and one that is not what the realm puts there limits all the
// same.
type limitClaims struct {
	MaxRating json.RawMessage `json:"max_rating"`
	Libraries json.RawMessage `json:"libraries"`
}

// limitsAlone reads the limits of a token whose claims did not decode as a
// whole, with read. Where they can't be read either, the account counts as
// limited.
func limitsAlone(read func(any) error) (capped, listed bool) {
	var l limitClaims
	if err := read(&l); err != nil {
		return true, true
	}
	return len(l.MaxRating) > 0, len(l.Libraries) > 0
}

// principalOf reads a verified token's claims.
func principalOf(subject string, c claims) *Principal {
	p := &Principal{Subject: subject, Username: c.PreferredUsername, Roles: c.RealmAccess.Roles,
		RatingCapped: len(c.MaxRating) > 0, LibraryLimited: len(c.Libraries) > 0}
	p.Client = strings.TrimSpace(c.AuthorizedParty)
	if p.Client == "" {
		p.Client = strings.TrimSpace(c.ClientID)
	}
	var key string
	if len(c.AddonKey) > 0 && json.Unmarshal(c.AddonKey, &key) == nil {
		p.addonClaim = strings.TrimSpace(key)
	}
	return p
}

// JWTVerifier validates bearer access tokens against an OIDC issuer's JWKS.
// Issuer + signature + expiry (audience optional). A disabled verifier (no
// issuer, or AuthDisabled) authorizes everything as an anonymous admin so the
// service is usable without an IdP in local/dev.
//
// Discovery is LAZY: attempted once at construction (bounded); on failure the
// constructor does NOT error — it returns a verifier that fails closed (401 on
// protected routes) and retries discovery in the background until the issuer is
// reachable. This survives a simultaneous rollout where Keycloak is still
// booting; an eager, fatal init would crash-loop the service until Keycloak up.
type JWTVerifier struct {
	disabled  bool
	adminRole string // synthetic role granted in disabled (no-IdP) mode

	issuer string
	cfg    *oidc.Config
	// audience is the platform's: a token made for it says a person's limits
	// (limitsOf), whether or not the audience is required.
	audience string

	mu       sync.RWMutex
	verifier *oidc.IDTokenVerifier // nil until discovery succeeds
}

// NewJWTVerifier builds a verifier. When disabled is true or issuer is blank,
// every request authorizes as an anonymous admin (a no-IdP dev convenience —
// callers MUST NOT set this in a cluster). Otherwise it attempts OIDC discovery
// once; failure is non-fatal (self-heals in the background). adminRole is the
// realm role used both for gating and for the disabled-mode synthetic principal.
func NewJWTVerifier(ctx context.Context, issuer, audience, adminRole string, audienceRequired, disabled bool) (*JWTVerifier, error) {
	if disabled || issuer == "" {
		return &JWTVerifier{disabled: true, adminRole: adminRole}, nil
	}
	cfg := &oidc.Config{SkipClientIDCheck: !audienceRequired}
	if audienceRequired {
		cfg.ClientID = audience
	}
	j := &JWTVerifier{issuer: issuer, cfg: cfg, audience: audience}

	if !j.discover(ctx) {
		log.Printf("auth: OIDC issuer %s not reachable yet — serving with auth fail-closed, retrying discovery in the background", issuer)
		go j.retryDiscovery(ctx)
	}
	return j, nil
}

// newProvider reads the issuer's discovery document; oidc.NewProvider,
// unless a test makes it fault.
var newProvider = oidc.NewProvider

// discover attempts a single bounded OIDC discovery. On success it installs the
// token verifier and returns true. Safe to call concurrently. A fault in it
// is a discovery that failed: the retry runs beside the requests, where
// nothing else would catch it, and tries again.
func (j *JWTVerifier) discover(ctx context.Context) (ok bool) {
	defer func() {
		if fault := recover(); fault != nil {
			log.Printf("auth: OIDC discovery for %s stopped on a fault, and counts as failed: %q at %q", j.issuer, fmt.Sprint(fault), string(debug.Stack()))
			ok = false
		}
	}()
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	provider, err := newProvider(dctx, j.issuer)
	if err != nil {
		return false
	}
	v := provider.Verifier(j.cfg)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.verifier = v
	return true
}

// retryDiscovery re-attempts discovery with capped exponential backoff until it
// succeeds or ctx is cancelled. Failures are logged (throttled) so a permanent
// misconfig — every bearer request rejected — stays visible in the logs.
func (j *JWTVerifier) retryDiscovery(ctx context.Context) {
	backoff := 2 * time.Second
	const maxBackoff = 30 * time.Second
	attempts := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		attempts++
		if j.discover(ctx) {
			log.Printf("auth: OIDC discovery for %s succeeded after %d retry attempt(s) — bearer authentication active", j.issuer, attempts)
			return
		}
		if attempts <= 3 || backoff >= maxBackoff {
			log.Printf("auth: OIDC discovery for %s still failing (attempt %d) — bearer auth remains fail-closed, retrying", j.issuer, attempts)
		}
		if backoff < maxBackoff {
			if backoff *= 2; backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

func (j *JWTVerifier) tokenVerifier() *oidc.IDTokenVerifier {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.verifier
}

// Disabled reports whether the verifier authorizes everything (no IdP).
func (j *JWTVerifier) Disabled() bool { return j.disabled }

// verifyBearer extracts and validates the Authorization bearer token, returning
// the principal (with realm roles). Before discovery completes it fails closed.
func (j *JWTVerifier) verifyBearer(ctx context.Context, r *http.Request) (*Principal, bool) {
	if j.disabled {
		return &Principal{Subject: "anonymous", Username: "anonymous", Roles: []string{j.adminRole}, anonymous: true}, true
	}
	verifier := j.tokenVerifier()
	if verifier == nil {
		return nil, false // discovery not ready — fail closed
	}
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return nil, false
	}
	raw := strings.TrimSpace(h[len("Bearer "):])
	if raw == "" {
		return nil, false
	}
	tok, err := verifier.Verify(ctx, raw)
	if err != nil {
		return nil, false
	}
	var c claims
	if err := tok.Claims(&c); err != nil {
		// The limits are read on their own: claims gone wrong show less,
		// never more.
		p := &Principal{Subject: tok.Subject, Expiry: tok.Expiry}
		p.RatingCapped, p.LibraryLimited = limitsAlone(tok.Claims)
		p.Limits = j.limits(tok.Claims, tok.Audience)
		return p, true
	}
	p := principalOf(tok.Subject, c)
	p.Expiry = tok.Expiry
	p.Limits = j.limits(tok.Claims, tok.Audience)
	return p, true
}
