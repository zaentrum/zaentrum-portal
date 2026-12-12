package pass

import (
	"context"
	"crypto/elliptic"
	"encoding/json"
	"os"
	"path/filepath"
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
