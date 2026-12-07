package pass

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sync"
	"time"
)

// The key portal-api signs passes with is made by the operator at install and
// kept in a Secret of the platform, which every replica reads as a file
// (PORTAL_PASS_KEY_FILE): mounted, so that a replaced key reaches a running
// replica too, which reads the file again every half minute (Keeper.Run).
//
// Each replica records the public half of the key it signs with in the
// registry (Store), and the key that was in use before it is marked replaced
// then. The set an addon checks a pass against is every key in use and every
// one replaced within the last day (Kept), with the replica's own key always
// in it: a pass signed by a replica that has not read the new key yet, or by
// one a moment before the replacement, is still checked.

// Store keeps the public halves of the keys passes are signed with, for every
// replica of portal-api.
type Store interface {
	// RecordPassKey records kid, whose public half is jwk, as the key in use
	// at at, and marks every other key in use replaced at at.
	RecordPassKey(ctx context.Context, kid string, jwk json.RawMessage, at time.Time) error
	// PassKeys are the public halves of the keys in use and of those
	// replaced after replacedAfter.
	PassKeys(ctx context.Context, replacedAfter time.Time) ([]json.RawMessage, error)
}

// ErrNoKey is a pass asked for where portal-api has no key to sign it with:
// none is configured, or the file holds none.
var ErrNoKey = errors.New("portal-api has no key to sign a pass with (PORTAL_PASS_KEY_FILE)")

// Keeper is the key one replica signs passes with.
type Keeper struct {
	file  string
	store Store
	now   func() time.Time

	mu       sync.RWMutex
	key      *Key
	read     []byte // the file as last read
	recorded bool   // the key in use is in the store
}

// NewKeeper is a keeper of the key in file, which records it in st. An empty
// file is none: no pass is signed.
func NewKeeper(file string, st Store) *Keeper {
	return &Keeper{file: file, store: st, now: time.Now}
}

// WithClock is the keeper on a test's clock.
func (k *Keeper) WithClock(now func() time.Time) *Keeper {
	k.now = now
	return k
}

// Load reads the key file and takes the key it holds where the file changed.
// A file that can't be read, or holds no key, leaves the key in use as it
// was. The key in use is recorded in the store, and recorded again on the
// next Load where that failed.
func (k *Keeper) Load(ctx context.Context) error {
	if k.file == "" {
		return ErrNoKey
	}
	data, err := os.ReadFile(k.file)
	if err != nil {
		return err
	}
	k.mu.Lock()
	if !bytes.Equal(data, k.read) {
		next, err := ParseKey(data)
		if err != nil {
			k.mu.Unlock()
			return err
		}
		k.read = data
		if k.key == nil || k.key.ID != next.ID {
			log.Printf("pass: signing passes with the key %s", next.ID)
			k.key, k.recorded = next, false
		}
	}
	key, recorded := k.key, k.recorded
	k.mu.Unlock()
	if recorded || k.store == nil {
		return nil
	}
	if err := k.store.RecordPassKey(ctx, key.ID, key.Public(), k.now()); err != nil {
		return err
	}
	k.mu.Lock()
	if k.key != nil && k.key.ID == key.ID {
		k.recorded = true
	}
	k.mu.Unlock()
	return nil
}

// Run reads the key file again every interval until ctx ends, so that a key
// replaced in the Secret reaches this replica through its mounted volume.
func (k *Keeper) Run(ctx context.Context, every time.Duration) {
	if k.file == "" {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := k.Load(ctx); err != nil && ctx.Err() == nil {
				log.Printf("pass: reading the key again: %v", err)
			}
		}
	}
}

// Has reports whether the keeper has a key to sign passes with.
func (k *Keeper) Has() bool {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.key != nil
}

// Sign signs a pass with the key in use; ErrNoKey where there is none.
func (k *Keeper) Sign(c Claims) (string, error) {
	k.mu.RLock()
	key := k.key
	k.mu.RUnlock()
	if key == nil {
		return "", ErrNoKey
	}
	return key.Sign(c)
}

// Now is the keeper's clock.
func (k *Keeper) Now() time.Time { return k.now() }

// Set is the JWK Set an addon checks a pass against: the key this replica
// signs with, then every key the store holds in use or replaced within Kept,
// each once. Where the store can't be read it is this replica's key alone,
// with the store's error.
func (k *Keeper) Set(ctx context.Context) ([]json.RawMessage, error) {
	out := []json.RawMessage{}
	seen := map[string]bool{}
	k.mu.RLock()
	if k.key != nil {
		out = append(out, k.key.Public())
		seen[k.key.ID] = true
	}
	k.mu.RUnlock()
	if k.store == nil {
		return out, nil
	}
	kept, err := k.store.PassKeys(ctx, k.now().Add(-Kept))
	if err != nil {
		return out, err
	}
	for _, jwk := range kept {
		var head struct {
			Kid string `json:"kid"`
		}
		if json.Unmarshal(jwk, &head) != nil || head.Kid == "" || seen[head.Kid] {
			continue
		}
		seen[head.Kid] = true
		out = append(out, jwk)
	}
	return out, nil
}
