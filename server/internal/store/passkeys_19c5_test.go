package store

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/db"
)

// kidsOf are the key ids of the public halves the registry answers.
func kidsOf(t *testing.T, jwks []json.RawMessage) []string {
	t.Helper()
	out := []string{}
	for _, raw := range jwks {
		var k struct {
			Kid string `json:"kid"`
		}
		if err := json.Unmarshal(raw, &k); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		out = append(out, k.Kid)
	}
	sort.Strings(out)
	return out
}

func jwk(kid string) json.RawMessage {
	return json.RawMessage(`{"kty":"EC","crv":"P-256","kid":"` + kid + `","x":"x","y":"y","alg":"ES256","use":"sig"}`)
}

// 19.C5: every replica records the key it signs passes with. The key recorded
// last is in use, and the one before is marked replaced then: the set holds
// it for ten minutes after, and not after that. A replica that records the key
// before again — the Secret put back — makes it the one in use, and the other
// replaced. Recording one key twice changes nothing.
func TestRC19C5ARecordedKeyReplacesTheOneBefore(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	day := 10 * time.Minute // what the set holds a replaced key for
	t0 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	set := func(at time.Time) []string {
		t.Helper()
		got, err := st.PassKeys(ctx, at.Add(-day))
		if err != nil {
			t.Fatal(err)
		}
		return kidsOf(t, got)
	}
	for _, at := range []time.Time{t0, t0.Add(time.Second)} {
		if err := st.RecordPassKey(ctx, "one", jwk("one"), at); err != nil {
			t.Fatal(err)
		}
	}
	if got := set(t0); !slices.Equal(got, []string{"one"}) {
		t.Fatalf("one key: %v", got)
	}
	t1 := t0.Add(time.Hour)
	if err := st.RecordPassKey(ctx, "two", jwk("two"), t1); err != nil {
		t.Fatal(err)
	}
	// The second replica, which reads the new key a minute later, records it
	// too: the one before stays replaced when it was.
	if err := st.RecordPassKey(ctx, "two", jwk("two"), t1.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[time.Time][]string{
		t1:                        {"one", "two"},
		t1.Add(day - time.Second): {"one", "two"},
		t1.Add(day + time.Second): {"two"},
		t1.Add(30 * day):          {"two"},
	} {
		if got := set(at); !slices.Equal(got, want) {
			t.Errorf("%s after the replacement: the set holds %v, want %v", at.Sub(t1), got, want)
		}
	}
	t2 := t1.Add(2 * time.Hour)
	if err := st.RecordPassKey(ctx, "one", jwk("one"), t2); err != nil {
		t.Fatal(err)
	}
	if got := set(t2.Add(day + time.Second)); !slices.Equal(got, []string{"one"}) {
		t.Errorf("the key before, put back: the set holds %v ten minutes on", got)
	}
	// A key replaced more than a week before is deleted.
	if err := st.RecordPassKey(ctx, "three", jwk("three"), t2.Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM pass_keys`).Scan(&n); err != nil || n != 2 {
		t.Errorf("the registry keeps %d keys (%v): the one in use and the one it replaced, not the one replaced more than a week before", n, err)
	}
}
