package pass

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// The pass of an automation (chapter 23, section What an automation acts as):
// an automation acts as itself, never as a person. For each call portal-api
// signs a pass with the key of the addons' pass, of a type of its own, good for
// one request at one service. It names no role, so that what takes the addons'
// pass refuses it.

// AutomationType is the typ of an automation's pass, in its head, where the
// addons' pass has JWT.
const AutomationType = "automation+jwt"

// automationLeeway is how far the signer's clock and the checker's may differ.
const automationLeeway = 5 * time.Second

// AutomationClaims are what an automation's pass names, and nothing else.
type AutomationClaims struct {
	// Iss, Iat and Exp are as in the addons' pass.
	Iss string `json:"iss"`
	// Aud is the one service the pass is for: portal, catalog or an addon's
	// key.
	Aud string `json:"aud"`
	// Sub is the automation's full name.
	Sub string `json:"sub"`
	// Run, Step and Call are the run, the step's path and the call's number
	// within that.
	Run  string `json:"run"`
	Step string `json:"step"`
	Call int    `json:"call"`
	// Command is the one command the pass is for, "<service> <name>".
	Command string `json:"command"`
	// Again is the run that makes the call, where it repeats one of an older
	// run with its key: Run, Step and Call are the older run's then.
	Again string `json:"again,omitempty"`
	// Test is true in a test of a flow, and nothing otherwise.
	Test bool `json:"test,omitempty"`
	// Request is RequestHash of the one request the pass is for.
	Request string `json:"request"`
	Iat     int64  `json:"iat"`
	Exp     int64  `json:"exp"`
}

// At is c made at now, good for Lifetime.
func (c AutomationClaims) At(now time.Time) AutomationClaims {
	c.Iat = now.Unix()
	c.Exp = c.Iat + int64(Lifetime/time.Second)
	return c
}

// RequestHash is what the request claim names: the SHA-256, in hex, of the
// method, the path with its query as the service receives it, and the body,
// with a line break between them.
func RequestHash(method, target string, body []byte) string {
	h := sha256.New()
	h.Write([]byte(method + "\n" + target + "\n"))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// SignAutomation signs an automation's pass: a compact JWS, ES256, its header
// naming the key's id and the type automation+jwt.
func (k *Key) SignAutomation(c AutomationClaims) (string, error) {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: jose.JSONWebKey{Key: k.priv, KeyID: k.ID}},
		(&jose.SignerOptions{}).WithType(AutomationType))
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	obj, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	return obj.CompactSerialize()
}

// SignAutomation signs an automation's pass with the key in use, made now by
// the keeper's clock; ErrNoKey where there is none.
func (k *Keeper) SignAutomation(c AutomationClaims) (string, error) {
	k.mu.RLock()
	key := k.key
	k.mu.RUnlock()
	if key == nil {
		return "", ErrNoKey
	}
	return key.SignAutomation(c.At(k.now()))
}

// IsAutomation says that a token names itself an automation's pass. It checks
// nothing: what takes such a token checks it with CheckAutomation.
func IsAutomation(token string) bool {
	tok, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil || len(tok.Headers) != 1 {
		return false
	}
	typ, _ := tok.Headers[0].ExtraHeaders[jose.HeaderType].(string)
	return typ == AutomationType
}

// Carried says that a word of an Authorization header, split at spaces, tabs
// and commas, has a head that names the type of an automation's pass, in any
// writing of it. A request that carries one is the pass's alone: no sign-in is
// looked for beside it. It checks nothing. The services that take these passes
// recognise one the same way.
func Carried(header string) bool {
	words := strings.FieldsFunc(header, func(c rune) bool { return c == ' ' || c == '\t' || c == ',' })
	return slices.ContainsFunc(words, func(word string) bool {
		head, _, ok := strings.Cut(word, ".")
		if !ok {
			return false
		}
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(head, "="))
		var fields map[string]any
		if err != nil || json.Unmarshal(raw, &fields) != nil {
			return false
		}
		for name, v := range fields {
			typ, _ := v.(string)
			if strings.EqualFold(name, "typ") &&
				strings.TrimPrefix(strings.ToLower(typ), "application/") == AutomationType {
				return true
			}
		}
		return false
	})
}

// ErrNotAutomation is a token that is no automation's pass for the request.
var ErrNotAutomation = errors.New("no automation's pass for this request")

// CheckAutomation checks an automation's pass as the service it is for does: a
// signature of ES256 with a key of keys, the type, that it is for aud and
// still holds, that it names no role, and that request is its request claim. It
// answers what the pass names; which command and which key that is, is the
// route's to hold.
func CheckAutomation(token string, keys []json.RawMessage, aud, request string, now time.Time) (AutomationClaims, error) {
	refuse := func(why string) (AutomationClaims, error) {
		return AutomationClaims{}, fmt.Errorf("%w: %s", ErrNotAutomation, why)
	}
	if !IsAutomation(token) {
		return refuse("its type")
	}
	tok, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		return refuse("no token")
	}
	var set jose.JSONWebKeySet
	for _, raw := range keys {
		if key, ok := publicKey(raw); ok {
			set.Keys = append(set.Keys, key)
		}
	}
	found := set.Key(tok.Headers[0].KeyID)
	if len(found) == 0 {
		return refuse("a key the set doesn't hold")
	}
	var (
		c   AutomationClaims
		all map[string]any
	)
	if err := tok.Claims(found[0].Key, &c, &all); err != nil {
		return refuse("its signature")
	}
	iat, exp := time.Unix(c.Iat, 0), time.Unix(c.Exp, 0)
	_, role := all["role"]
	switch {
	case c.Aud != aud:
		return refuse("it is for another service")
	case c.Iat == 0 || c.Exp == 0 || exp.Sub(iat) > Lifetime:
		return refuse("how long it is good for")
	case !now.Before(exp.Add(automationLeeway)) || now.Before(iat.Add(-automationLeeway)):
		return refuse("it doesn't hold now")
	case role:
		return refuse("it names a role")
	case c.Request == "" || c.Request != request:
		return refuse("it is for another request")
	}
	return c, nil
}
