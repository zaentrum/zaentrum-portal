package pass

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// A picture's address (chapter 19, 19.4.6): portal-api writes into the
// content an address of its own for each picture an addon's answer names,
// sealed. The seal holds the addon, the contribution, the path at the addon,
// whom it was made for and when it ends, 24 hours on.
//
// A seal is no token: no JWT, no JWS, nothing an addon could take for a
// pass. It is the seal's own fields, encrypted and authenticated with
// AES-256-GCM under a key of its own, which every replica derives from the
// pass key it signs with (HKDF-SHA256, its own label), so any replica opens
// it, and nobody who reads it learns whom it was made for. A seal made under
// a key since replaced is no seal: the app reads its content again, and gets
// new ones.
//
// One picture has one address for one person and one contribution, for an
// hour: its end is rounded down to the hour, and its nonce is an HMAC of
// what it seals under a key of its own (derived as the seal's), so sealing
// the same again is the same seal. A browser keeps it, and the bound of a
// seal's fetches counts it once.

// SealLifetime is how long a picture's address holds.
const SealLifetime = 24 * time.Hour

// sealType names what a seal is, inside it, and is what it is bound to;
// sealNonceLabel names the key its nonce is made with.
const (
	sealType       = "zaentrum-picture-seal"
	sealNonceLabel = "zaentrum-picture-seal-nonce"
)

// sealPrefix starts every seal: its version.
const sealPrefix = "s1."

// Seal is what a picture's address holds.
type Seal struct {
	Addon string
	// Key is the contribution's key, whose approval and switch the picture is
	// held to when it is fetched.
	Key string
	// Path is the picture's path at the addon, with its query, as the
	// addon's answer named it.
	Path string
	// Sub and Role are whom it was made for: the pass the picture is
	// fetched with names them.
	Sub, Role string
	Exp       int64
}

// sealed is a seal as it is encrypted: its fields under names of its own.
type sealed struct {
	Type  string `json:"t"`
	Addon string `json:"a"`
	Key   string `json:"k"`
	Path  string `json:"p"`
	Sub   string `json:"s"`
	Role  string `json:"r"`
	Exp   int64  `json:"e"`
}

// ErrSeal is an address that is no seal of portal-api's key in use, or one
// that ended.
var ErrSeal = errors.New("no seal of portal-api's that holds")

// SealFor is the seal of a picture at addon's path, for its contribution key,
// made for sub in role at now: it ends 24 hours on, rounded down to the hour.
func SealFor(addon, key, path, sub, role string, now time.Time) Seal {
	return Seal{Addon: addon, Key: key, Path: path, Sub: sub, Role: role,
		Exp: now.Add(SealLifetime).Truncate(time.Hour).Unix()}
}

// sealKeys are the seal's keys, derived from the pass key: AES-256-GCM, and
// the HMAC key its nonce is made with.
func sealKeys(k *Key) (cipher.AEAD, []byte, error) {
	priv, err := k.priv.ECDH()
	if err != nil {
		return nil, nil, err
	}
	key, err := hkdf.Key(sha256.New, priv.Bytes(), nil, sealType, 32)
	if err != nil {
		return nil, nil, err
	}
	nonceKey, err := hkdf.Key(sha256.New, priv.Bytes(), nil, sealNonceLabel, 32)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	aead, err := cipher.NewGCM(block)
	return aead, nonceKey, err
}

// SealPicture seals s under the key in use; ErrNoKey where there is none.
func (k *Keeper) SealPicture(s Seal) (string, error) {
	k.mu.RLock()
	key := k.key
	k.mu.RUnlock()
	if key == nil {
		return "", ErrNoKey
	}
	payload, err := json.Marshal(sealed{Type: sealType, Addon: s.Addon, Key: s.Key, Path: s.Path, Sub: s.Sub, Role: s.Role, Exp: s.Exp})
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key.sealNonce)
	mac.Write(payload)
	nonce := mac.Sum(nil)[:key.seal.NonceSize()]
	out := key.seal.Seal(nonce, nonce, payload, []byte(sealType))
	return sealPrefix + base64.RawURLEncoding.EncodeToString(out), nil
}

// OpenPicture opens a seal made under the key in use, and holds it to its
// end; ErrSeal for anything else.
func (k *Keeper) OpenPicture(token string) (Seal, error) {
	k.mu.RLock()
	key := k.key
	k.mu.RUnlock()
	raw, ok := strings.CutPrefix(token, sealPrefix)
	if key == nil || !ok {
		return Seal{}, ErrSeal
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	n := key.seal.NonceSize()
	if err != nil || len(data) < n {
		return Seal{}, ErrSeal
	}
	payload, err := key.seal.Open(nil, data[:n], data[n:], []byte(sealType))
	if err != nil {
		return Seal{}, ErrSeal
	}
	var s sealed
	if json.Unmarshal(payload, &s) != nil || s.Type != sealType || s.Addon == "" || s.Key == "" || s.Path == "" || s.Sub == "" {
		return Seal{}, ErrSeal
	}
	if !k.now().Before(time.Unix(s.Exp, 0)) {
		return Seal{}, ErrSeal
	}
	return Seal{Addon: s.Addon, Key: s.Key, Path: s.Path, Sub: s.Sub, Role: s.Role, Exp: s.Exp}, nil
}
