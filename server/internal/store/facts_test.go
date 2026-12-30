package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/db"
)

// factStore is a store with an empty table of facts.
func factStore(t *testing.T) *Store {
	t.Helper()
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `TRUNCATE automation_facts`); err != nil {
		t.Fatal(err)
	}
	return st
}

type factRow struct {
	Number int64
	Name   string
	Event  string
}

func factRows(t *testing.T, st *Store) []factRow {
	t.Helper()
	rows, err := st.pool.Query(context.Background(), `SELECT number, name, event FROM automation_facts ORDER BY number`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[factRow])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAFactIsWrittenOnceAndNumberedInItsOrder(t *testing.T) {
	st, ctx := factStore(t), context.Background()
	now := time.Now().UTC()
	of := func(name, event string, occurred time.Time) Fact {
		return Fact{Name: name, Event: event, Occurred: occurred, Coarse: occurred.Nanosecond() == 0, Subject: "item:i", Run: "r", Body: `{"a":"b"}`}
	}
	add := func(want int, facts ...Fact) {
		t.Helper()
		if n, err := st.AddFacts(ctx, facts); err != nil || n != want {
			t.Fatalf("%d written, want %d: %v", n, want, err)
		}
	}
	add(0)
	// Twice in one portion is once, too.
	add(3, of("a.b", "1", now), of("a.b", "2", now.Add(-time.Hour)), of("a.b", "1", now), of("c.d", "1", now.Add(time.Hour)))
	add(0, of("a.b", "1", now), of("a.b", "2", now))
	// Past the days it is kept, it is not written; just inside them it is.
	add(1, of("a.b", "old", now.Add(-FactDays*24*time.Hour-time.Minute)), of("a.b", "almost", now.Add(-FactDays*24*time.Hour+time.Minute)))

	got := factRows(t, st)
	want := []string{"a.b 1", "a.b 2", "c.d 1", "a.b almost"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i, r := range got {
		if r.Name+" "+r.Event != want[i] || i > 0 && r.Number <= got[i-1].Number {
			t.Errorf("%d: %+v, want %s", i, r, want[i])
		}
	}
	// One that came late is kept from when it happened.
	var late bool
	if err := st.pool.QueryRow(ctx, `SELECT keep_from = occurred_at AND keep_from < came_at - interval '59 minutes' FROM automation_facts
		WHERE name = 'a.b' AND event = '2'`).Scan(&late); err != nil || !late {
		t.Errorf("one that came late is not kept from when it happened: %v", err)
	}
	var (
		occurred, came, keep time.Time
		coarse               bool
		subject, run, body   string
	)
	if err := st.pool.QueryRow(ctx, `SELECT occurred_at, came_at, keep_from, coarse, subject, run_id, body FROM automation_facts
		WHERE name = 'c.d'`).Scan(&occurred, &came, &keep, &coarse, &subject, &run, &body); err != nil {
		t.Fatal(err)
	}
	// One that says it happens later is kept from when it came.
	if !occurred.Equal(now.Add(time.Hour).Truncate(time.Microsecond)) || !keep.Equal(came) || coarse || subject != "item:i" || run != "r" || body != `{"a":"b"}` {
		t.Errorf("%v %v %v %v %q %q %q", occurred, came, keep, coarse, subject, run, body)
	}
}

func TestTheIdsOfTheTopicsAreKept(t *testing.T) {
	st, ctx := factStore(t), context.Background()
	if _, err := st.pool.Exec(ctx, `TRUNCATE automation_fact_topics`); err != nil {
		t.Fatal(err)
	}
	if ids, err := st.FactTopics(ctx); err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("%v %v", ids, err)
	}
	for _, id := range []string{"1", "2"} {
		if err := errors.Join(st.KeepFactTopic(ctx, "p.a.b", id), st.KeepFactTopic(ctx, "p.c.d", "3")); err != nil {
			t.Fatal(err)
		}
		if ids, err := st.FactTopics(ctx); err != nil || len(ids) != 2 || ids["p.a.b"] != id || ids["p.c.d"] != "3" {
			t.Errorf("%v %v", ids, err)
		}
	}
}

// No number is seen after a higher one: who has read to a number has read all
// below it.
func TestNoFactAppearsBelowOneThatWasSeen(t *testing.T) {
	st, ctx := factStore(t), context.Background()
	const writers, each, portion = 6, 40, 5
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				facts := make([]Fact, portion)
				for j := range facts {
					facts[j] = Fact{Name: "a.b", Event: fmt.Sprintf("%d-%d-%d", w, i, j), Occurred: time.Now(), Body: "{}"}
				}
				if _, err := st.AddFacts(ctx, facts); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	var last int64
	seen := 0
	for over := false; !over; {
		select {
		case <-done:
			over = true
		default:
		}
		var n int
		var most *int64
		if err := st.pool.QueryRow(ctx, `SELECT count(*), max(number) FROM automation_facts WHERE number > $1`, last).Scan(&n, &most); err != nil {
			t.Fatal(err)
		}
		if most != nil {
			seen, last = seen+n, *most
		}
	}
	if seen != writers*each*portion {
		t.Errorf("a reader that goes on from the last number saw %d of %d", seen, writers*each*portion)
	}
}

func TestTheKeepingSweepsFactsPastTheirDays(t *testing.T) {
	st, ctx := factStore(t), context.Background()
	facts := make([]Fact, keepRows+3)
	for i := range facts {
		facts[i] = Fact{Name: "a.b", Event: fmt.Sprint(i), Occurred: time.Now(), Body: "{}"}
	}
	if _, err := st.AddFacts(ctx, facts); err != nil {
		t.Fatal(err)
	}
	// All but two are as old as that.
	if _, err := st.pool.Exec(ctx, `UPDATE automation_facts SET keep_from = clock_timestamp() - interval '7 days 1 minute'
		WHERE event NOT IN ('0', '1')`); err != nil {
		t.Fatal(err)
	}
	done, ran, err := st.KeepRunLog(ctx, 90, nil)
	if err != nil || !ran || done.Facts != keepRows+1 {
		t.Fatalf("%+v %v %v", done, ran, err)
	}
	if got := factRows(t, st); len(got) != 2 {
		t.Errorf("%d stay", len(got))
	}
}
