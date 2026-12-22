package api

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
)

// The pass (19.C5, chapter 19, section 19.4.2): for each call portal-api
// makes at an addon for a contribution — a read, an action or a picture — it
// signs a pass of its own and sends it as the call's bearer, in place of the
// person's token, which never reaches the addon on those calls (callAddon).
// The pass names the platform as its issuer, the addon as its audience, the
// person's subject and role, their limits where the token of the request says
// them, and when it was made and ends, 60 seconds on, and nothing else.
// GET /api/portal/pass/keys answers the public half of the key, without a
// sign-in, so that an addon checks a pass (passKeys).
//
// The portal's app proxy is as built (appproxy.go): an addon's console and
// its commands are still handed the person's token whole.

// passReread is how often a replica reads the key file again, so that a key
// replaced in the platform's Secret reaches it through its mounted volume.
const passReread = 30 * time.Second

// StartPass reads the key portal-api signs passes with, says in the log
// whether it has one, and reads it again every passReread until ctx ends.
func (a *API) StartPass(ctx context.Context) {
	if a.pass == nil {
		return
	}
	switch err := a.pass.Load(ctx); {
	case errors.Is(err, pass.ErrNoKey):
		log.Printf("pass: no key (PORTAL_PASS_KEY_FILE) — portal-api signs no pass, and calls no addon for the apps")
		return
	case err != nil && !a.pass.Has():
		log.Printf("pass: the key in %s can't be used: %v — portal-api signs no pass until it can", a.cfg.PassKeyFile, err)
	case err != nil:
		log.Printf("pass: the key is not recorded yet: %v — it is tried again", err)
	}
	go a.pass.Run(ctx, passReread)
}

// passKeys handles GET /api/portal/pass/keys, without a sign-in: the JWK Set
// an addon checks a pass against — the key in use, and one replaced within
// the last ten minutes. Where the registry can't be read it is this
// replica's key alone.
func (a *API) passKeys(w http.ResponseWriter, r *http.Request) {
	keys := []any{}
	if a.pass != nil {
		set, err := a.pass.Set(r.Context())
		if err != nil {
			log.Printf("pass: the keys replaced within ten minutes can't be read: %v — answering the key in use alone", err)
		}
		for _, k := range set {
			keys = append(keys, k)
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

// errNoIssuer is a pass asked for where PORTAL_PUBLIC_URL is given but is no
// public address: no pass is signed.
var errNoIssuer = errors.New("PORTAL_PUBLIC_URL is no public address (http or https, and a host): no pass is signed")

// passIssuer is a pass's iss: the platform's public origin, as portal-api
// knows it, followed by /api/portal. It is PORTAL_PUBLIC_URL's origin, which
// the operator always gives portal-api: where it is given, nothing of the
// request chooses it, its Host header least of all, and where it is given
// but is no address, no pass is signed. Only a portal-api run outside the
// operator, without it, takes the origin the request the call serves came
// to. Each says so in the log once.
func (a *API) passIssuer(r *http.Request) (string, error) {
	if u, ok := a.publicAddress(); ok {
		return u.Scheme + "://" + u.Host + "/api/portal", nil
	}
	if strings.TrimSpace(a.cfg.PublicURL) != "" {
		a.issuerFallback.Do(func() { log.Printf("pass: %v", errNoIssuer) })
		return "", errNoIssuer
	}
	a.issuerFallback.Do(func() {
		log.Printf("pass: no public address (PORTAL_PUBLIC_URL) — a pass names the origin each request came to as its issuer; the operator gives portal-api the platform's own")
	})
	return schemeOf(r) + "://" + r.Host + "/api/portal", nil
}

// passRole is the role a pass names: admin for a person who holds the
// platform's admin role, else user. It is the person's role, whichever app
// they signed in through.
func (a *API) passRole(p *auth.Principal) string {
	if p.HasRole(a.cfg.AdminRole) {
		return pass.RoleAdmin
	}
	return pass.RoleUser
}

// errNoPerson is a call for a contribution with nobody signed in to sign a
// pass for.
var errNoPerson = errors.New("no person is signed in to sign a pass for")

// passFor signs the pass of one call at addon, for who; r is the request the
// call serves, whose origin is the issuer's where portal-api is given no
// public address.
func (a *API) passFor(r *http.Request, addon string, who appsPerson) (string, error) {
	if who.sub == "" {
		return "", errNoPerson
	}
	if a.pass == nil {
		return "", pass.ErrNoKey
	}
	iss, err := a.passIssuer(r)
	if err != nil {
		return "", err
	}
	c := pass.For(iss, addon, who.sub, who.role, a.pass.Now())
	if who.limits != nil {
		c = c.WithLimits(who.limits.Libraries, who.limits.MaxRating)
	}
	return a.pass.Sign(c)
}

// addonCall is one call portal-api makes at an addon for a contribution: a
// read, a GET, or an action, a POST of a JSON body.
type addonCall struct {
	Method string
	// Path is the path at the addon, escaped, as a declared path is written
	// with its values filled.
	Path  string
	Query url.Values
	// Body is the JSON an action sends; nil for none.
	Body []byte
	// Language is the person's language, as personsLanguage cleaned it from
	// the app's request; "" for none.
	Language string
}

// addonHTTP makes the calls at addons: it follows no redirect, so an addon's
// answer is its own; how long one may take is its context's.
var addonHTTP = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// callAddon makes c at app, the addon's app, for the person r is signed in
// as, with a pass of its own as the call's bearer. The call is made anew:
// nothing of r reaches the addon — not its Authorization, not its cookies,
// not another of its headers. The addon is reached at its in-cluster address
// alone, as the app proxy reaches it.
func (a *API) callAddon(r *http.Request, app *model.App, c addonCall) (*http.Response, error) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p == nil {
		return nil, errNoPerson
	}
	return a.callAddonAs(r.Context(), r, app, a.personOf(p), c)
}

// callAddonAs is callAddon for who, within ctx: a picture's call is made for
// whom its seal names.
func (a *API) callAddonAs(ctx context.Context, r *http.Request, app *model.App, who appsPerson, c addonCall) (*http.Response, error) {
	target, err := embedTarget(app.ProxyURL)
	if err != nil {
		return nil, err
	}
	token, err := a.passFor(r, app.Key, who)
	if err != nil {
		return nil, err
	}
	escaped := singleSlash(strings.TrimRight(target.EscapedPath(), "/") + "/" + strings.TrimLeft(c.Path, "/"))
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: target.Scheme, Host: target.Host, Path: decoded, RawPath: escaped, RawQuery: c.Query.Encode()}
	req, err := http.NewRequestWithContext(ctx, c.Method, u.String(), bytes.NewReader(c.Body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if c.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Language != "" {
		req.Header.Set("Accept-Language", c.Language)
	}
	return addonHTTP.Do(req)
}
