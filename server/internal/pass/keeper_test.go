package pass

import (
	"context"
	"crypto/elliptic"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// faultingStore faults on every record of a key.
type faultingStore struct {
	Store
	tries atomic.Int32
}

func (f *faultingStore) RecordPassKey(context.Context, string, json.RawMessage, time.Time) error {
	f.tries.Add(1)
	panic("the record faulted")
}

// #27, beside it: Run reads the key again beside the requests; a fault in a
// read ends that read — the key in use stays — and the next read comes.
func TestAFaultInRereadingTheKeyEndsThatReadOnly(t *testing.T) {
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, newPEM(t, elliptic.P256(), "PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := &faultingStore{}
	k := NewKeeper(file, st)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); k.Run(ctx, time.Millisecond) }()
	for deadline := time.Now().Add(3 * time.Second); st.tries.Load() < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the reads stopped")
		}
	}
	cancel()
	<-done
	if !k.Has() {
		t.Error("the key read stays in use")
	}
}

// #46: a fault while the set reads this replica's key lets the lock go too.
func TestAFaultWhileTheSetIsReadLetsTheLockGo(t *testing.T) {
	k := NewKeeper("", nil)
	// A key with no private half faults where its public half is read.
	k.key = &Key{ID: "no-key"}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the read did not fault")
			}
		}()
		_, _ = k.Set(context.Background())
	}()
	if !k.mu.TryLock() {
		t.Fatal("the lock is still held")
	}
	k.mu.Unlock()
}

// #27, after the review: a fault while the keeper holds its lock — reading a
// key file that changed — lets the lock go, so the read that caught it ends
// and the keeper still signs: a lock held for good would stop every pass.
func TestAFaultWhileTheKeyIsTakenLetsTheLockGo(t *testing.T) {
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, newPEM(t, elliptic.P256(), "PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	k := NewKeeper(file, newMemStore())
	if err := k.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, newPEM(t, elliptic.P256(), "PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	was := parseKey
	parseKey = func([]byte) (*Key, error) { panic("the parse faulted") }
	t.Cleanup(func() { parseKey = was })
	if err := k.reload(context.Background()); err == nil || !strings.Contains(err.Error(), "the parse faulted") {
		t.Fatalf("the read that faulted = %v", err)
	}
	signed := make(chan error, 1)
	go func() {
		_, err := k.Sign(For("i", "requests", "user-mia", RoleUser, time.Now()))
		signed <- err
	}()
	select {
	case err := <-signed:
		if err != nil {
			t.Errorf("the key in use signs: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("signing hangs: the lock is still held")
	}
	parseKey = was
	if err := k.reload(context.Background()); err != nil {
		t.Errorf("the next read takes the new key: %v", err)
	}
}
