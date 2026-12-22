package api

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// with is claims with more beside them.
func with(claims map[string]any, more map[string]any) map[string]any {
	out := maps.Clone(claims)
	maps.Copy(out, more)
	return out
}

// forThePlatform is claims in a token as the clients that map a person's
// limits make them: for the platform's audience, with the time of the
// sign-in, which the realm Job maps after every limit.
func forThePlatform(claims map[string]any) map[string]any {
	return with(halfMapped(claims), map[string]any{"auth_time": 1_800_000_000})
}

// halfMapped is claims in a token of a client that has the platform's
// audience from an older realm, while the realm Job has not mapped every
// limit yet, or stopped on the way.
func halfMapped(claims map[string]any) map[string]any {
	return with(claims, map[string]any{"aud": []string{"chino", "account"}})
}

// limitsNamed is what a pass, checked against the set, names of its person's
// limits, as JSON: "{}" for nothing.
func (e *tokenEnv) limitsNamed(bearer string) string {
	e.t.Helper()
	tok, err := jwt.ParseSigned(strings.TrimPrefix(bearer, "Bearer "), []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		e.t.Fatalf("no pass: %v", err)
	}
	set := e.passSet()
	keys := set.Key(tok.Headers[0].KeyID)
	all := map[string]json.RawMessage{}
	if len(keys) != 1 || tok.Claims(keys[0].Key, &all) != nil {
		e.t.Fatal("the pass does not check against the set")
	}
	for _, name := range []string{"iss", "aud", "sub", "role", "iat", "exp"} {
		if _, ok := all[name]; !ok {
			e.t.Errorf("the pass names no %s", name)
		}
		delete(all, name)
	}
	out, _ := json.Marshal(all)
	return string(out)
}

// An addon tells three states apart by the pass alone: the person is limited,
// and to what, in the form their own token has it; they have no limit; or
// that is not known. A claim the token leaves out is no limit only where the
// token was made for the platform's audience and carries auth_time.
func TestAPassNamesThePersonsLimits(t *testing.T) {
	const (
		notKnown = `{}`
		none     = `{"limited":false}`
	)
	e := newTokenEnv(t)
	withPassKey(t, e)
	received := passAddon(t, e)
	kids := map[string]any{"libraries": []string{"kids", "shows"}}
	twelve := map[string]any{"max_rating": 12}
	for name, c := range map[string]struct {
		claims map[string]any
		want   string
	}{
		"libraries":           {with(forThePlatform(viewerMedia), kids), `{"libraries":["kids","shows"],"limited":true}`},
		"an age":              {with(forThePlatform(viewerMedia), twelve), `{"limited":true,"max_rating":12}`},
		"an age of 0":         {with(forThePlatform(viewerMedia), map[string]any{"max_rating": 0}), `{"limited":true,"max_rating":0}`},
		"both":                {with(with(forThePlatform(viewerMedia), kids), twelve), `{"libraries":["kids","shows"],"limited":true,"max_rating":12}`},
		"no limit":            {forThePlatform(viewerMedia), none},
		"an admin":            {forThePlatform(adminPortal), none},
		"an admin with a cap": {with(forThePlatform(adminPortal), twelve), `{"limited":true,"max_rating":12}`},

		// Claims gone wrong count as the strictest value.
		"libraries that are no list": {with(forThePlatform(viewerMedia), map[string]any{"libraries": "kids"}), `{"libraries":[],"limited":true}`},
		"an age that is none":        {with(forThePlatform(viewerMedia), map[string]any{"max_rating": "twelve"}), `{"limited":true,"max_rating":0}`},

		// A token that doesn't say.
		"no audience":                 {viewerMedia, notKnown},
		"another audience":            {with(forThePlatform(viewerMedia), map[string]any{"aud": "account"}), notKnown},
		"an admin without audience":   {adminMedia, notKnown},
		"one limit, without audience": {with(viewerMedia, kids), notKnown},
		"both, without audience":      {with(with(viewerMedia, kids), twelve), `{"libraries":["kids","shows"],"limited":true,"max_rating":12}`},

		// A realm whose Job has not come to its end: the audience is there
		// from before, and a limit the person has may not be mapped yet.
		"a half-finished realm":                    {halfMapped(viewerMedia), notKnown},
		"a half-finished realm, the age mapped":    {with(halfMapped(viewerMedia), twelve), notKnown},
		"a half-finished realm, an admin":          {halfMapped(adminPortal), notKnown},
		"a half-finished realm, both limits there": {with(with(halfMapped(viewerMedia), kids), twelve), `{"libraries":["kids","shows"],"limited":true,"max_rating":12}`},
		"a time of the sign-in that is null":       {with(halfMapped(viewerMedia), map[string]any{"auth_time": nil}), notKnown},

		// The pass's own words in a token are no claim of the realm's.
		"a foreign claim":              {with(viewerMedia, map[string]any{"limited": false}), notKnown},
		"a foreign claim beside a cap": {with(with(forThePlatform(viewerMedia), twelve), map[string]any{"limited": false}), `{"limited":true,"max_rating":12}`},

		// Other claims gone wrong cost the person nothing of their limits.
		"beside roles gone wrong": {with(with(forThePlatform(viewerMedia), twelve), map[string]any{"realm_access": "none"}), `{"limited":true,"max_rating":12}`},
	} {
		if _, _, err := e.callAs(c.claims, addonCall{Method: http.MethodGet, Path: "/api/titles/find"}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := e.limitsNamed(received()[0].header.Get("Authorization")); got != c.want {
			t.Errorf("%s: the pass names %s, want %s", name, got, c.want)
		}
	}
}

// rewritten is a signed token with its payload changed and its signature as
// it was.
func rewritten(t *testing.T, token string, change map[string]any) string {
	t.Helper()
	parts := strings.Split(token, ".")
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	maps.Copy(payload, change)
	raw, _ = json.Marshal(payload)
	parts[1] = base64.RawURLEncoding.EncodeToString(raw)
	return strings.Join(parts, ".")
}

// Limits written into a token or a pass by hand are refused with it: a token
// given the platform's audience reaches no addon, and a pass whose limits
// were changed doesn't check against the set.
func TestForgedLimitsAreRefused(t *testing.T) {
	e := doorsEnv(t)
	const mine = "/api/portal/contributions/chino/requests/mine"
	req := mustRequest(t, mine)
	req.Header.Set("Authorization", "Bearer "+rewritten(t, e.iss.Token(t, viewerMedia), map[string]any{"aud": "chino"}))
	rec := newRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || len(e.addon.seen()) != 0 {
		t.Errorf("a forged token: %d %s", rec.Code, rec.Body)
	}

	e.get(viewerMedia, mine, nil)
	token := strings.TrimPrefix(e.addon.seen()[0].Auth, "Bearer ")
	tok, err := jwt.ParseSigned(rewritten(t, token, map[string]any{"limited": false}), []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatal(err)
	}
	set := e.passSet()
	var claims map[string]any
	if tok.Claims(set.Key(tok.Headers[0].KeyID)[0].Key, &claims) == nil {
		t.Error("a pass whose limits were changed checks against the set")
	}
}

// On the apps' routes the limits are those of each request's token: a content
// read with one pass is not answered to the same person once their token says
// something else of their limits. A read and an action both name them.
func TestAChangeOfLimitsIsInTheNextPass(t *testing.T) {
	e := doorsEnv(t)
	const mine = "/api/portal/contributions/chino/requests/mine"
	for _, c := range []struct {
		claims map[string]any
		want   string
	}{{viewerMedia, `{}`}, {forThePlatform(viewerMedia), `{"limited":false}`}} {
		for range 2 {
			if rec := e.get(c.claims, mine, nil); rec.Code != http.StatusOK {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
		}
		calls := e.addon.seen()
		if len(calls) != 1 {
			t.Fatalf("%s: the addon was asked %d times, and once for one state", c.want, len(calls))
		}
		if got := e.limitsNamed(calls[0].Auth); got != c.want {
			t.Errorf("a read's pass names %s, want %s", got, c.want)
		}
	}
	if rec := e.post(forThePlatform(viewerMedia), mine+"/actions/withdraw", `{"id": 7}`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := e.limitsNamed(e.addon.seen()[0].Auth); got != `{"limited":false}` {
		t.Errorf("an action's pass names %s", got)
	}
}

// A picture is fetched without a sign-in, up to a day after its address was
// made: its pass says that the person's limits are not known, whatever they
// were when the content was read.
func TestAPicturesPassSaysTheLimitsAreNotKnown(t *testing.T) {
	e := newAppsEnv(t)
	e.addon.json("/api/titles/find", []any{map[string]any{"id": 1, "kind": "movie", "title": "x", "poster": "/api/pictures/1.png", "held": false}})
	var out struct{ Items []map[string]any }
	e.get(forThePlatform(viewerMedia), "/api/portal/contributions/chino/requests/find?words=x", &out)
	if len(out.Items) != 1 {
		t.Fatalf("the content holds %d cards", len(out.Items))
	}
	if got := e.limitsNamed(e.addon.seen()[0].Auth); got != `{"limited":false}` {
		t.Errorf("the content's pass names %s", got)
	}
	fetchPicture(t, e, out.Items[0]["picture"].(string))
	calls := e.addon.seen()
	if len(calls) != 1 {
		t.Fatalf("the picture was fetched %d times", len(calls))
	}
	if got := e.limitsNamed(calls[0].Auth); got != `{}` {
		t.Errorf("the picture's pass names %s", got)
	}
}
