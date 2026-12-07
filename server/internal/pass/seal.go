package pass

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// A picture's address (chapter 19, 19.4.6): portal-api writes into the
// content an address of its own for each picture an addon's answer names,
// sealed. The seal holds the addon, the path at the addon, whom it was made
// for and when it ends, 24 hours on, signed with the key passes are signed
// with, so that any replica opens it, and one made before the key was
// replaced too, for as long as the set holds that key. A seal names no
// audience, so an addon takes none for a pass; and a pass names no use, so
// none opens as a seal.

// SealLifetime is how long a picture's address holds.
const SealLifetime = 24 * time.Hour

// sealUse is what a seal names as its use.
const sealUse = "picture"

// Seal is what a picture's address holds.
type Seal struct {
	Use   string `json:"use"`
	Addon string `json:"addon"`
	// Path is the picture's path at the addon, with its query, as the
	// addon's answer named it.
	Path string `json:"path"`
	// Sub and Role are whom it was made for: the pass the picture is
	// fetched with names them.
	Sub  string `json:"sub"`
	Role string `json:"role"`
	Exp  int64  `json:"exp"`
}

// ErrSeal is an address that is no seal of portal-api's, or one that ended.
var ErrSeal = errors.New("no seal of portal-api's that holds")

// SealFor is the seal of a picture at addon's path, made for sub in role at
// now.
func SealFor(addon, path, sub, role string, now time.Time) Seal {
	return Seal{Use: sealUse, Addon: addon, Path: path, Sub: sub, Role: role, Exp: now.Add(SealLifetime).Unix()}
}

// SignSeal signs a seal with the key in use; ErrNoKey where there is none.
func (k *Keeper) SignSeal(s Seal) (string, error) {
	k.mu.RLock()
	key := k.key
	k.mu.RUnlock()
	if key == nil {
		return "", ErrNoKey
	}
	payload, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	obj, err := key.sign.Sign(payload)
	if err != nil {
		return "", err
	}
	return obj.CompactSerialize()
}

// OpenSeal checks a seal: its signature, ES256, by the key in use or one the
// set holds; that it is a picture's; and that it has not ended.
func (k *Keeper) OpenSeal(ctx context.Context, token string) (Seal, error) {
	obj, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil || len(obj.Signatures) != 1 {
		return Seal{}, ErrSeal
	}
	kid := obj.Signatures[0].Header.KeyID
	var verifyWith any
	k.mu.RLock()
	if k.key != nil && k.key.ID == kid {
		verifyWith = &k.key.priv.PublicKey
	}
	k.mu.RUnlock()
	if verifyWith == nil && k.store != nil {
		kept, err := k.store.PassKeys(ctx, k.now().Add(-Kept))
		if err != nil {
			return Seal{}, err
		}
		for _, raw := range kept {
			var jwk jose.JSONWebKey
			if json.Unmarshal(raw, &jwk) == nil && jwk.KeyID == kid && jwk.IsPublic() {
				verifyWith = jwk.Key
				break
			}
		}
	}
	if verifyWith == nil {
		return Seal{}, ErrSeal
	}
	payload, err := obj.Verify(verifyWith)
	if err != nil {
		return Seal{}, ErrSeal
	}
	var s Seal
	if json.Unmarshal(payload, &s) != nil || s.Use != sealUse || s.Addon == "" || s.Path == "" || s.Sub == "" {
		return Seal{}, ErrSeal
	}
	if !k.now().Before(time.Unix(s.Exp, 0)) {
		return Seal{}, ErrSeal
	}
	return s, nil
}
