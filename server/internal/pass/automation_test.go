package pass

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// The pass of an automation (chapter 23, section What an automation acts as).

var autoNow = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// The one request these tests sign a pass for.
const (
	autoMethod = "POST"
	autoTarget = "/query"
	autoBody   = `{"query":"mutation Hold($id: ID!) { holdOriginal(id: $id, hold: true) { hold } }","variables":{"id":"01"}}`
)

func autoClaims(aud string) AutomationClaims {
	return AutomationClaims{Iss: "https://media.example/api/portal", Aud: aud, Sub: "own.mine",
		Run: "6f0c2a", Step: "keep:1", Call: 1, Command: "catalog hold",
		Request: RequestHash(autoMethod, autoTarget, []byte(autoBody))}
}

func autoPass(t *testing.T, k *Key, c AutomationClaims) string {
	t.Helper()
	token, err := k.SignAutomation(c.At(autoNow))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// addonTakes is the check an addon makes of its pass: the four of the
// extending documentation, and a person's role, as the sample addon asks.
func addonTakes(token string, keys jose.JSONWebKeySet, aud string, now time.Time) error {
	c, err := check(token, keys, aud, now)
	if err != nil {
		return err
	}
	if c.Role != RoleUser && c.Role != RoleAdmin {
		return errors.New("a pass names a person's role")
	}
	return nil
}

func TestAnAutomationsPassNamesItsClaimsAndNothingElse(t *testing.T) {
	k := mustKey(t)
	token := autoPass(t, k, autoClaims("catalog"))
	head, claims := part(t, token, 0), part(t, token, 1)
	if head["typ"] != "automation+jwt" || head["alg"] != "ES256" || head["kid"] != k.ID {
		t.Errorf("head %v", head)
	}
	if got, want := keysOf(claims), sorted("iss", "aud", "sub", "run", "step", "call", "command", "request", "iat", "exp"); !slices.Equal(got, want) {
		t.Errorf("claims %q, want %q", got, want)
	}
	if claims["exp"].(float64)-claims["iat"].(float64) != 60 {
		t.Errorf("good for %v", claims)
	}
	again := autoClaims("catalog")
	again.Again, again.Test = "7a", true
	claims = part(t, autoPass(t, k, again), 1)
	if claims["again"] != "7a" || claims["test"] != true {
		t.Errorf("claims %v", claims)
	}
}

// Neither pass is taken where the other is.
func TestTheTwoPassesCannotBeMixedUp(t *testing.T) {
	k := mustKey(t)
	keys := []json.RawMessage{k.Public()}
	held := set(t, keys)
	person, err := k.Sign(For("https://media.example/api/portal", "example", "a1b2", RoleAdmin, autoNow))
	if err != nil {
		t.Fatal(err)
	}
	automation := autoPass(t, k, autoClaims("example"))
	request := autoClaims("example").Request

	if err := addonTakes(person, held, "example", autoNow); err != nil {
		t.Fatalf("an addon refuses its own pass: %v", err)
	}
	if _, err := CheckAutomation(automation, keys, "example", request, autoNow); err != nil {
		t.Fatalf("the automation's pass is refused by its own check: %v", err)
	}
	if err := addonTakes(automation, held, "example", autoNow); err == nil {
		t.Error("an automation's pass is taken where the addons' pass is")
	}
	if _, err := CheckAutomation(person, keys, "example", request, autoNow); !errors.Is(err, ErrNotAutomation) {
		t.Errorf("an addons' pass is taken where an automation's is: %v", err)
	}
	if IsAutomation(person) || !IsAutomation(automation) {
		t.Error("the type does not tell them apart")
	}
}

func TestAnAutomationsPassIsForOneRequestForAMinute(t *testing.T) {
	k := mustKey(t)
	keys := []json.RawMessage{k.Public()}
	token := autoPass(t, k, autoClaims("catalog"))
	request := RequestHash(autoMethod, autoTarget, []byte(autoBody))
	got, err := CheckAutomation(token, keys, "catalog", request, autoNow.Add(59*time.Second))
	if err != nil || got != autoClaims("catalog").At(autoNow) {
		t.Fatalf("the pass: %v %+v", err, got)
	}
	// A role beside an automation's claims, signed with the same key.
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: jose.JSONWebKey{Key: k.priv, KeyID: k.ID}},
		(&jose.SignerOptions{}).WithType(AutomationType))
	if err != nil {
		t.Fatal(err)
	}
	roled, err := jwt.Signed(signer).Claims(autoClaims("catalog").At(autoNow)).Claims(map[string]any{"role": "admin"}).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	long := autoClaims("catalog").At(autoNow)
	long.Exp += 3600
	longer, err := k.SignAutomation(long)
	if err != nil {
		t.Fatal(err)
	}
	other, err := mustKey(t).SignAutomation(autoClaims("catalog").At(autoNow))
	if err != nil {
		t.Fatal(err)
	}
	// Every claim of an automation's pass, its key, and the type of another
	// token.
	plain, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: jose.JSONWebKey{Key: k.priv, KeyID: k.ID}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	typed, err := jwt.Signed(plain).Claims(autoClaims("catalog").At(autoNow)).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		token, aud, request string
		at                  time.Time
	}{
		"another body":    {token, "catalog", RequestHash(autoMethod, autoTarget, []byte(autoBody+" ")), autoNow},
		"another path":    {token, "catalog", RequestHash(autoMethod, "/api/manage/query", []byte(autoBody)), autoNow},
		"another method":  {token, "catalog", RequestHash("PUT", autoTarget, []byte(autoBody)), autoNow},
		"another service": {token, "portal", request, autoNow},
		"a minute later":  {token, "catalog", request, autoNow.Add(66 * time.Second)},
		"before its time": {token, "catalog", request, autoNow.Add(-time.Minute)},
		"a role":          {roled, "catalog", request, autoNow},
		"the type JWT":    {typed, "catalog", request, autoNow},
		"an hour's":       {longer, "catalog", request, autoNow},
		"another's key":   {other, "catalog", request, autoNow},
		"no token":        {"x.y.z", "catalog", request, autoNow},
	} {
		if _, err := CheckAutomation(c.token, keys, c.aud, c.request, c.at); !errors.Is(err, ErrNotAutomation) {
			t.Errorf("%s: taken (%v)", name, err)
		}
	}
}

// automationVector is one pass and the one request it is for, to be taken by
// the check of a service that takes such passes: the same file stands in its
// repository.
type automationVector struct {
	// Key is the public key, a JWK; Now the second it is checked at.
	Key    json.RawMessage  `json:"key"`
	Now    int64            `json:"now"`
	Method string           `json:"method"`
	Target string           `json:"target"`
	Body   string           `json:"body"`
	Claims AutomationClaims `json:"claims"`
	Pass   string           `json:"pass"`
}

const vectorFile = "testdata/automation-vector.json"

// With PORTAL_TEST_WRITE_VECTOR set it makes the file anew, with a key that is
// thrown away.
func TestTheAutomationPassVector(t *testing.T) {
	if os.Getenv("PORTAL_TEST_WRITE_VECTOR") != "" {
		k := mustKey(t)
		claims := autoClaims("catalog").At(autoNow)
		token, err := k.SignAutomation(claims)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(automationVector{k.Public(), autoNow.Unix(), autoMethod, autoTarget, autoBody, claims, token}); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(vectorFile, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(vectorFile)
	if err != nil {
		t.Fatal(err)
	}
	var v automationVector
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	// The request claim is the SHA-256 of the three, a line break between.
	if got := RequestHash(v.Method, v.Target, []byte(v.Body)); got != v.Claims.Request {
		t.Errorf("the request hashes to %s, the pass names %s", got, v.Claims.Request)
	}
	var key bytes.Buffer
	if err := json.Compact(&key, v.Key); err != nil {
		t.Fatal(err)
	}
	got, err := CheckAutomation(v.Pass, []json.RawMessage{key.Bytes()}, "catalog", v.Claims.Request, time.Unix(v.Now, 0))
	if err != nil || got != v.Claims {
		t.Errorf("the vector's pass: %v %+v", err, got)
	}
}
