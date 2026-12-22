package store

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// ids are the accounts of claimed, each once.
func ids(t *testing.T, claimed []model.CodeToClear) map[string]model.CodeToClear {
	t.Helper()
	out := map[string]model.CodeToClear{}
	for _, c := range claimed {
		if _, twice := out[c.AccountID]; twice {
			t.Errorf("%s claimed twice", c.AccountID)
		}
		out[c.AccountID] = c
	}
	return out
}

func claim(t *testing.T, st *Store, limit int) map[string]model.CodeToClear {
	t.Helper()
	got, err := st.ClaimCodes(context.Background(), limit)
	if err != nil {
		t.Fatal(err)
	}
	return ids(t, got)
}

// #82: an account opened is its opener's until released; then it is the next
// caller's, and nobody else's until that one releases it or the claim runs
// out. Closed, it is gone.
func TestCodesAreClaimedByOne(t *testing.T) {
	st := inviteStore(t)
	ctx := context.Background()
	opened, err := st.OpenCode(ctx, "user-mia")
	if err != nil || opened.AccountID != "user-mia" || time.Since(opened.OpenedAt).Abs() > time.Minute {
		t.Fatalf("%+v, %v", opened, err)
	}
	if got := claim(t, st, 20); len(got) != 0 {
		t.Fatalf("claimed from its opener: %v", got)
	}
	if err := st.ReleaseCode(ctx, opened); err != nil {
		t.Fatal(err)
	}
	got := claim(t, st, 20)
	if c, ok := got["user-mia"]; !ok || !c.OpenedAt.Equal(opened.OpenedAt) {
		t.Fatalf("after the release: %v", got)
	}
	if got := claim(t, st, 20); len(got) != 0 {
		t.Fatalf("claimed twice: %v", got)
	}
	// A claim whose portal-api was stopped runs out.
	if _, err := st.pool.Exec(ctx, `UPDATE codes_to_clear SET claimed_until = claimed_until - make_interval(secs => $1)`, codeClaim.Seconds()); err != nil {
		t.Fatal(err)
	}
	if got := claim(t, st, 20); len(got) != 1 {
		t.Fatalf("after the claim ran out: %v", got)
	}
	if err := st.CloseCode(ctx, opened); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM codes_to_clear`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows after the close, %v", n, err)
	}
	if _, err := st.OpenCode(ctx, ""); err == nil {
		t.Error("an account without an id was taken")
	}
}

// #82: callers at once share the open accounts, the longest untried first.
func TestCodesClaimedAtOnce(t *testing.T) {
	st := inviteStore(t)
	ctx := context.Background()
	for _, id := range []string{"c", "a", "d", "b"} {
		c, err := st.OpenCode(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.ReleaseCode(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if got := claim(t, st, 1); len(got) != 1 || got["c"].AccountID == "" {
		t.Errorf("the first: %v", got)
	}
	var mu sync.Mutex
	var all []model.CodeToClear
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := st.ClaimCodes(ctx, 20)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			all = append(all, got...)
		}()
	}
	wg.Wait()
	if got := ids(t, all); len(got) != 3 {
		t.Errorf("claimed: %v", got)
	}
}

// #82: the claimed come in the order of their turns, the longest untried
// first, whatever order the database keeps them in: a run that stops at one
// leaves the others for the next.
func TestCodesComeInTheOrderOfTheirTurns(t *testing.T) {
	st := inviteStore(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		if _, err := st.OpenCode(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.pool.Exec(ctx, `UPDATE codes_to_clear SET claimed_until = now() -
		make_interval(secs => CASE account_id WHEN 'c' THEN 30 WHEN 'a' THEN 20 ELSE 10 END)`); err != nil {
		t.Fatal(err)
	}
	got, err := st.ClaimCodes(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, c := range got {
		order = append(order, c.AccountID)
	}
	if !slices.Equal(order, []string{"c", "a", "b"}) {
		t.Errorf("claimed in the order %v", order)
	}
}

// #82: an account deleted, there again and deleted once more is opened anew:
// the end of the older try neither closes nor releases it.
func TestCodesOpenedAnew(t *testing.T) {
	st := inviteStore(t)
	ctx := context.Background()
	older, err := st.OpenCode(ctx, "user-mia")
	if err != nil {
		t.Fatal(err)
	}
	newer, err := st.OpenCode(ctx, "user-mia")
	if err != nil || !newer.OpenedAt.After(older.OpenedAt) {
		t.Fatalf("%v then %v, %v", older, newer, err)
	}
	if err := st.CloseCode(ctx, older); err != nil {
		t.Fatal(err)
	}
	if err := st.ReleaseCode(ctx, older); err != nil {
		t.Fatal(err)
	}
	if got := claim(t, st, 20); len(got) != 0 {
		t.Errorf("the older try released it: %v", got)
	}
	if err := st.ReleaseCode(ctx, newer); err != nil {
		t.Fatal(err)
	}
	if got := claim(t, st, 20); len(got) != 1 {
		t.Errorf("the older try closed it: %v", got)
	}
}

// #82: the migration on a registry in use, applied at every boot, keeps what
// is there; an older portal-api beside it works on, as none of its tables
// changes.
func TestCodesMigrationOnARegistryInUse(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	older := migrationsBefore(t, "024")
	if err := st.Migrate(ctx, older, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateInvite(ctx, "user-mia", "admin", hashOf("mia-1"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OpenCode(ctx, "user-gone"); err != nil {
		t.Fatal(err)
	}
	// The older one starts again, then the newer.
	if err := st.Migrate(ctx, older, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM codes_to_clear WHERE account_id = 'user-gone'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d rows, %v", n, err)
	}
	if inv, err := st.LatestInvites(ctx); err != nil || len(inv) != 1 {
		t.Errorf("invites: %v, %v", inv, err)
	}
}
