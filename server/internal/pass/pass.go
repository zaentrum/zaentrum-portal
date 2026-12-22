// Package pass is the pass portal-api hands an addon in place of the person's
// token (chapter 19, section 19.4.2, change 19.C5).
//
// For each call portal-api makes at an addon for a contribution — a read, an
// action, a picture — it signs a pass of its own and sends it as the call's
// bearer. The person's token never reaches the addon on those calls. A pass is
// a JSON Web Token signed with ES256 by a key of portal-api's own, and names
// iss, aud, sub, role, iat and exp, 60 seconds apart, and, where they are
// known, the person's limits (Claims.WithLimits); nothing else: no name, no
// email address. An addon checks it against the public half of the key, which
// portal-api publishes as a JWK Set without a sign-in (GET
// /api/portal/pass/keys); after the key is replaced, the set holds the one
// before for ten minutes (Keeper).
//
// The pass is good for the addon's own API, for a minute. No service of the
// platform takes one: each checks tokens of the identity provider.
package pass

import (
	"crypto"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Lifetime is how long a pass is good for: exp is iat and this.
const Lifetime = 60 * time.Second

// Kept is how long the set holds a key after it was replaced, so that a pass
// signed with it just before is still checked: a pass lives a minute, and a
// replica reads the key again every half minute, so ten minutes cover a
// replica that reads it late; a key that was replaced because it leaked is
// not trusted any longer than that.
const Kept = 10 * time.Minute

// Roles a pass names.
const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

// Claims are what a pass names, and nothing else.
type Claims struct {
	// Iss is the platform's public origin followed by /api/portal.
	Iss string `json:"iss"`
	// Aud is the addon's key: a pass is good at that addon alone.
	Aud string `json:"aud"`
	// Sub is the person's subject, as their sign-in has it.
	Sub string `json:"sub"`
	// Role is user or admin.
	Role string `json:"role"`
	// Iat and Exp are seconds since the epoch, Lifetime apart.
	Iat int64 `json:"iat"`
	Exp int64 `json:"exp"`

	// Limited says whether the person is limited to some libraries or an age:
	// true, false, or left out where that is not known. Libraries and
	// MaxRating name the limits, in the form the person's own token has them,
	// and stand beside a Limited of true alone: there, one left out is no
	// limit of its kind. An empty list is no library.
	Limited   *bool    `json:"limited,omitempty"`
	Libraries []string `json:"libraries,omitzero"`
	MaxRating *int     `json:"max_rating,omitempty"`
}

// WithLimits is c for a person whose limits are known: the ids of the
// libraries they see, nil for every library, and the age they are capped at,
// nil for no cap. A pass without it says that they are not known.
func (c Claims) WithLimits(libraries []string, maxRating *int) Claims {
	limited := libraries != nil || maxRating != nil
	c.Limited, c.Libraries, c.MaxRating = &limited, libraries, maxRating
	return c
}

// For is the pass of one call: for the person sub, in role, at the addon aud,
// issued by iss at now and good for Lifetime. It says nothing of the person's
// limits (WithLimits).
func For(iss, aud, sub, role string, now time.Time) Claims {
	iat := now.Unix()
	return Claims{Iss: iss, Aud: aud, Sub: sub, Role: role, Iat: iat, Exp: iat + int64(Lifetime/time.Second)}
}

// Key is a key portal-api signs passes with: an ECDSA key on P-256, and its
// id, the RFC 7638 thumbprint of its public half.
type Key struct {
	ID   string
	priv *ecdsa.PrivateKey
	sign jose.Signer
	// seal is the key a picture's address is sealed with, and sealNonce the
	// key its nonce is made with (seal.go).
	seal      cipher.AEAD
	sealNonce []byte
}

// ErrNotAKey is a key file that holds no ECDSA key on P-256 in PEM.
var ErrNotAKey = errors.New("the pass key is no ECDSA key on P-256 in PEM (PRIVATE KEY or EC PRIVATE KEY)")

// ParseKey reads a key from PEM: PKCS #8 (PRIVATE KEY), as the operator makes
// it, or SEC 1 (EC PRIVATE KEY), as a plain Helm install makes it. It takes
// the first PEM block of either kind, and an ECDSA key on P-256 alone.
func ParseKey(data []byte) (*Key, error) {
	for rest := data; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, ErrNotAKey
		}
		var (
			k   any
			err error
		)
		switch block.Type {
		case "PRIVATE KEY":
			k, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			k, err = x509.ParseECPrivateKey(block.Bytes)
		default:
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotAKey, err)
		}
		priv, ok := k.(*ecdsa.PrivateKey)
		if !ok || priv.Curve != elliptic.P256() {
			return nil, ErrNotAKey
		}
		return newKey(priv)
	}
}

// newKey is priv with its id and its signer.
func newKey(priv *ecdsa.PrivateKey) (*Key, error) {
	pub := jose.JSONWebKey{Key: &priv.PublicKey, Algorithm: string(jose.ES256), Use: "sig"}
	sum, err := pub.Thumbprint(crypto.SHA256)
	if err != nil {
		return nil, err
	}
	id := base64.RawURLEncoding.EncodeToString(sum)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: jose.JSONWebKey{Key: priv, KeyID: id}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return nil, err
	}
	k := &Key{ID: id, priv: priv, sign: signer}
	if k.seal, k.sealNonce, err = sealKeys(k); err != nil {
		return nil, err
	}
	return k, nil
}

// Public is the key's public half as a JWK: kty, crv, x and y, its kid, alg
// ES256 and use sig.
func (k *Key) Public() json.RawMessage {
	b, _ := json.Marshal(jose.JSONWebKey{Key: &k.priv.PublicKey, KeyID: k.ID, Algorithm: string(jose.ES256), Use: "sig"})
	return b
}

// Sign signs a pass: a compact JWS, ES256, its header naming the key's id and
// the type JWT.
func (k *Key) Sign(c Claims) (string, error) {
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	obj, err := k.sign.Sign(payload)
	if err != nil {
		return "", err
	}
	return obj.CompactSerialize()
}
