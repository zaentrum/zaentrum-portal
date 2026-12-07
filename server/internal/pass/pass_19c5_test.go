package pass

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// newPEM is a fresh key on curve, in PEM of kind: "PRIVATE KEY" (PKCS #8, as
// the operator makes it) or "EC PRIVATE KEY" (SEC 1, as Helm's genPrivateKey
// does).
func newPEM(t *testing.T, curve elliptic.Curve, kind string) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var der []byte
	if kind == "EC PRIVATE KEY" {
		der, err = x509.MarshalECPrivateKey(k)
	} else {
		der, err = x509.MarshalPKCS8PrivateKey(k)
	}
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

func mustKey(t *testing.T) *Key {
	t.Helper()
	k, err := ParseKey(newPEM(t, elliptic.P256(), "PRIVATE KEY"))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// part decodes one part of a compact JWS into a map.
func part(t *testing.T, token string, i int) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("a pass is a compact JWS of three parts: %q", token)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[i])
	if err != nil {
		t.Fatalf("part %d: %v", i, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("part %d: %v", i, err)
	}
	return out
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// set is a JWK Set as an addon reads it.
func set(t *testing.T, jwks []json.RawMessage) jose.JSONWebKeySet {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"keys": jwks})
	var s jose.JSONWebKeySet
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("the set is no JWK Set: %v\n%s", err, raw)
	}
	return s
}

// check is what an addon does with a pass: its signature against the set,
// ES256 alone, its aud its own key, and exp not passed at now.
func check(token string, keys jose.JSONWebKeySet, aud string, now time.Time) (Claims, error) {
	tok, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		return Claims{}, err
	}
	if len(tok.Headers) != 1 {
		return Claims{}, errors.New("one signature")
	}
	found := keys.Key(tok.Headers[0].KeyID)
	if len(found) == 0 {
		return Claims{}, errors.New("a key the set doesn't hold")
	}
	var std jwt.Claims
	var c Claims
	if err := tok.Claims(found[0].Key, &std, &c); err != nil {
		return Claims{}, err
	}
	if err := std.ValidateWithLeeway(jwt.Expected{AnyAudience: jwt.Audience{aud}, Time: now}, 0); err != nil {
		return Claims{}, err
	}
	return c, nil
}

// 19.C5: a pass is a JWT signed with ES256, its header naming the key, and
// names iss, aud, sub, role, iat and exp and nothing else: no name, no email
// address, no rating cap.
func TestRC19C5APassNamesItsClaimsAndNothingElse(t *testing.T) {
	k := mustKey(t)
	now := time.Unix(1_800_000_000, 0)
	token, err := k.Sign(For("https://media.example.org/api/portal", "requests", "user-mia", RoleUser, now))
	if err != nil {
		t.Fatal(err)
	}
	header := part(t, token, 0)
	if got := keysOf(header); !slices.Equal(got, []string{"alg", "kid", "typ"}) {
		t.Errorf("the header names %v", got)
	}
	if header["alg"] != "ES256" || header["kid"] != k.ID || header["typ"] != "JWT" {
		t.Errorf("the header is %v", header)
	}
	payload := part(t, token, 1)
	if got := keysOf(payload); !slices.Equal(got, []string{"aud", "exp", "iat", "iss", "role", "sub"}) {
		t.Errorf("a pass names %v, and iss, aud, sub, role, iat and exp alone", got)
	}
	want := map[string]any{"iss": "https://media.example.org/api/portal", "aud": "requests", "sub": "user-mia", "role": "user",
		"iat": float64(now.Unix()), "exp": float64(now.Unix() + 60)}
	for name, v := range want {
		if payload[name] != v {
			t.Errorf("%s = %v, want %v", name, payload[name], v)
		}
	}
	// The signature is ES256 over the two parts, by the key whose public half
	// the set holds: a JWS of 64 bytes, r and s.
	sig, _ := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[2])
	if len(sig) != 64 {
		t.Errorf("an ES256 signature is 64 bytes, this one %d", len(sig))
	}
	if _, err := check(token, set(t, []json.RawMessage{k.Public()}), "requests", now); err != nil {
		t.Errorf("the pass does not check against its key: %v", err)
	}
	// The public half names no private part.
	var pub map[string]any
	_ = json.Unmarshal(k.Public(), &pub)
	if got := keysOf(pub); !slices.Equal(got, []string{"alg", "crv", "kid", "kty", "use", "x", "y"}) {
		t.Errorf("the public half names %v", got)
	}
	if pub["kty"] != "EC" || pub["crv"] != "P-256" || pub["alg"] != "ES256" || pub["use"] != "sig" {
		t.Errorf("the public half is %v", pub)
	}
}

// 19.C5: a pass is good for 60 seconds from when it is made, and an addon
// refuses it after.
func TestRC19C5APassIsGoodForSixtySeconds(t *testing.T) {
	k := mustKey(t)
	keys := set(t, []json.RawMessage{k.Public()})
	now := time.Unix(1_800_000_000, 0)
	c := For("https://media.example.org/api/portal", "requests", "user-mia", RoleAdmin, now)
	if c.Exp-c.Iat != 60 || c.Iat != now.Unix() {
		t.Fatalf("iat %d, exp %d: 60 seconds apart, from now", c.Iat, c.Exp)
	}
	token, _ := k.Sign(c)
	for _, at := range []time.Duration{0, 30 * time.Second, 59 * time.Second} {
		if _, err := check(token, keys, "requests", now.Add(at)); err != nil {
			t.Errorf("%s on: %v", at, err)
		}
	}
	for _, at := range []time.Duration{61 * time.Second, time.Hour} {
		if _, err := check(token, keys, "requests", now.Add(at)); !errors.Is(err, jwt.ErrExpired) {
			t.Errorf("%s on, the pass is taken: %v", at, err)
		}
	}
}

// 19.C5: a pass is for one addon: another addon, checking that aud is its own
// key, refuses it; and a pass signed by a key the set doesn't hold is
// refused.
func TestRC19C5APassIsForOneAddon(t *testing.T) {
	k, other := mustKey(t), mustKey(t)
	keys := set(t, []json.RawMessage{k.Public()})
	now := time.Now()
	token, _ := k.Sign(For("https://media.example.org/api/portal", "requests", "user-mia", RoleUser, now))
	if _, err := check(token, keys, "requests", now); err != nil {
		t.Fatalf("its own addon: %v", err)
	}
	if _, err := check(token, keys, "sample", now); !errors.Is(err, jwt.ErrInvalidAudience) {
		t.Errorf("another addon takes it: %v", err)
	}
	forged, _ := other.Sign(For("https://media.example.org/api/portal", "requests", "user-mia", RoleAdmin, now))
	if _, err := check(forged, keys, "requests", now); err == nil {
		t.Error("a pass of a key the set doesn't hold is taken")
	}
}

// 19.C5: the key is an ECDSA key on P-256, read as the operator makes it
// (PKCS #8) and as a plain Helm install makes it (SEC 1); any other key, or
// none, is refused.
func TestRC19C5TheKeyIsAnECDSAKeyOnP256(t *testing.T) {
	for _, kind := range []string{"PRIVATE KEY", "EC PRIVATE KEY"} {
		data := newPEM(t, elliptic.P256(), kind)
		k, err := ParseKey(data)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		again, _ := ParseKey(data)
		if k.ID == "" || again.ID != k.ID {
			t.Errorf("%s: the key's id is its thumbprint, the same each time: %q, %q", kind, k.ID, again.ID)
		}
	}
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	rsaDER, _ := x509.MarshalPKCS8PrivateKey(rsaKey)
	for name, data := range map[string][]byte{
		"P-384":   newPEM(t, elliptic.P384(), "PRIVATE KEY"),
		"RSA":     pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rsaDER}),
		"nothing": nil,
		"text":    []byte("not a key"),
		"broken":  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte("broken")}),
	} {
		if _, err := ParseKey(data); !errors.Is(err, ErrNotAKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// memStore keeps the public halves as the registry does (migration 022):
// recording a key makes it the one in use and marks the others replaced.
type memStore struct {
	mu   sync.Mutex
	keys map[string]*memKey
}

type memKey struct {
	jwk      json.RawMessage
	replaced *time.Time
}

func newMemStore() *memStore { return &memStore{keys: map[string]*memKey{}} }

func (m *memStore) RecordPassKey(_ context.Context, kid string, jwk json.RawMessage, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[kid] = &memKey{jwk: jwk}
	for id, k := range m.keys {
		if id != kid && k.replaced == nil {
			when := at
			k.replaced = &when
		}
	}
	return nil
}

func (m *memStore) PassKeys(_ context.Context, after time.Time) ([]json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []json.RawMessage
	for _, k := range m.keys {
		if k.replaced == nil || k.replaced.After(after) {
			out = append(out, k.jwk)
		}
	}
	return out, nil
}

func kids(t *testing.T, jwks []json.RawMessage) []string {
	t.Helper()
	var out []string
	for _, k := range set(t, jwks).Keys {
		out = append(out, k.KeyID)
	}
	sort.Strings(out)
	return out
}

func sorted(s ...string) []string {
	sort.Strings(s)
	return s
}

// 19.C5: the key is replaced in its Secret, and the file every replica reads
// changes. A replica takes the new key up when it reads the file again, and
// signs with it from then; the set holds the key before for ten minutes, so a pass
// signed with it — by a replica that has not read the new key yet, or just
// before — is still checked, and after the ten minutes it is gone.
func TestRC19C5AReplacedKeyStaysInTheSetForTenMinutes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	file := filepath.Join(dir, "key")
	first, second := newPEM(t, elliptic.P256(), "PRIVATE KEY"), newPEM(t, elliptic.P256(), "EC PRIVATE KEY")
	k1, _ := ParseKey(first)
	k2, _ := ParseKey(second)
	if err := os.WriteFile(file, first, 0o600); err != nil {
		t.Fatal(err)
	}
	st := newMemStore()
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	a := NewKeeper(file, st).WithClock(clock)
	b := NewKeeper(file, st).WithClock(clock) // a second replica
	for _, k := range []*Keeper{a, b} {
		if err := k.Load(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := a.Set(ctx); !slices.Equal(kids(t, got), []string{k1.ID}) {
		t.Fatalf("before: the set holds %v", kids(t, got))
	}

	// The key is replaced; replica a reads the file again, b not yet.
	now = now.Add(time.Minute)
	if err := os.WriteFile(file, second, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.Load(ctx); err != nil {
		t.Fatal(err)
	}
	byA, _ := a.Sign(For("i", "requests", "user-mia", RoleUser, now))
	byB, _ := b.Sign(For("i", "requests", "user-mia", RoleUser, now))
	if h := part(t, byA, 0); h["kid"] != k2.ID {
		t.Errorf("a signs with %v after it read the new key, not %s", h["kid"], k2.ID)
	}
	if h := part(t, byB, 0); h["kid"] != k1.ID {
		t.Errorf("b signs with %v before it read the new key", h["kid"])
	}
	for name, k := range map[string]*Keeper{"a": a, "b": b} {
		got, err := k.Set(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kids(t, got), sorted(k1.ID, k2.ID)) {
			t.Errorf("%s: the set holds %v, the new key and the one before", name, kids(t, got))
		}
		for signer, token := range map[string]string{"a": byA, "b": byB} {
			if _, err := check(token, set(t, got), "requests", now); err != nil {
				t.Errorf("a pass of %s does not check against the set %s answers: %v", signer, name, err)
			}
		}
	}

	// b reads the new key too; nine minutes on, the key before is still
	// there, and after ten it is gone.
	if err := b.Load(ctx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(9*time.Minute + 59*time.Second)
	if got, _ := b.Set(ctx); !slices.Equal(kids(t, got), sorted(k1.ID, k2.ID)) {
		t.Errorf("within ten minutes the set holds %v", kids(t, got))
	}
	now = now.Add(2 * time.Second)
	for name, k := range map[string]*Keeper{"a": a, "b": b} {
		if got, _ := k.Set(ctx); !slices.Equal(kids(t, got), []string{k2.ID}) {
			t.Errorf("%s: after ten minutes the set holds %v", name, kids(t, got))
		}
	}
}

// 19.C5: a key file that holds no key leaves the key in use as it is; with no
// key at all, no pass is signed and the set names none.
func TestRC19C5AKeyFileWithoutAKeySignsNothingNew(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "key")
	data := newPEM(t, elliptic.P256(), "PRIVATE KEY")
	k1, _ := ParseKey(data)
	_ = os.WriteFile(file, data, 0o600)
	k := NewKeeper(file, newMemStore())
	if err := k.Load(ctx); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(file, []byte("not a key"), 0o600)
	if err := k.Load(ctx); !errors.Is(err, ErrNotAKey) {
		t.Errorf("a file without a key: %v", err)
	}
	token, err := k.Sign(For("i", "requests", "user-mia", RoleUser, time.Now()))
	if err != nil || part(t, token, 0)["kid"] != k1.ID {
		t.Errorf("the key in use stays: %v", err)
	}

	none := NewKeeper("", newMemStore())
	if err := none.Load(ctx); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key file: %v", err)
	}
	if _, err := none.Sign(For("i", "requests", "user-mia", RoleUser, time.Now())); !errors.Is(err, ErrNoKey) {
		t.Errorf("a pass signed without a key: %v", err)
	}
	if got, _ := none.Set(ctx); len(got) != 0 {
		t.Errorf("the set without a key: %s", got)
	}
}

// 19.C5: the set serves a key the registry holds only as what it is read to
// be: a public ECDSA key on P-256 for ES256, named by its own thumbprint, and
// only its public fields. A row that holds a private key, a key of another
// kind or curve, another algorithm, a kid that is not its thumbprint, or no
// key at all, is not served.
func TestRC19C5TheSetServesOnlyPublicKeysNamedByTheirThumbprint(t *testing.T) {
	ctx := context.Background()
	good, other := mustKey(t), mustKey(t)
	withExtra := map[string]any{}
	_ = json.Unmarshal(good.Public(), &withExtra)
	withExtra["x5u"] = "https://elsewhere.example.org/certs"
	withExtra["key_ops"] = []string{"verify"}
	extra, _ := json.Marshal(withExtra)
	with := func(change func(m map[string]any)) json.RawMessage {
		m := map[string]any{}
		_ = json.Unmarshal(other.Public(), &m)
		change(m)
		b, _ := json.Marshal(m)
		return b
	}
	privateJWK, _ := json.Marshal(jose.JSONWebKey{Key: other.priv, KeyID: other.ID, Algorithm: "ES256", Use: "sig"})
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	rsaJWK, _ := json.Marshal(jose.JSONWebKey{Key: &rsaKey.PublicKey, KeyID: "rsa", Algorithm: "RS256", Use: "sig"})
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	p384JWK, _ := json.Marshal(jose.JSONWebKey{Key: &p384.PublicKey, KeyID: "p384", Algorithm: "ES384", Use: "sig"})
	rows := []json.RawMessage{
		extra,
		privateJWK,
		rsaJWK,
		p384JWK,
		with(func(m map[string]any) { m["kid"] = good.ID }),
		with(func(m map[string]any) { m["kid"] = "not-its-thumbprint" }),
		with(func(m map[string]any) { m["alg"] = "ES384" }),
		with(func(m map[string]any) { delete(m, "alg") }),
		json.RawMessage(`{"kid": "x"}`),
		json.RawMessage(`"no key"`),
	}
	st := &rowsStore{rows: rows}
	k := NewKeeper("", st)
	got, err := k.Set(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("the set serves %d keys: %s", len(got), got)
	}
	var served map[string]any
	_ = json.Unmarshal(got[0], &served)
	if served["kid"] != good.ID || !slices.Equal(keysOf(served), []string{"alg", "crv", "kid", "kty", "use", "x", "y"}) {
		t.Errorf("the key served is %s", got[0])
	}
}

// rowsStore holds rows as they are, whatever they hold.
type rowsStore struct{ rows []json.RawMessage }

func (s *rowsStore) RecordPassKey(context.Context, string, json.RawMessage, time.Time) error {
	return nil
}
func (s *rowsStore) PassKeys(context.Context, time.Time) ([]json.RawMessage, error) {
	return s.rows, nil
}
