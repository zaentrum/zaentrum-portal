package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// restored has the numbers say another database, and the restore dealt with.
func (e *autoEnv) restored() {
	e.t.Helper()
	runSQL(e.t, e.st, `UPDATE automation_home SET database_oid = '1'`)
	if err := e.api.MeetRestore(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// named are the names in a list of the answer.
func named(list any) string {
	var out []string
	for _, x := range list.([]any) {
		out = append(out, x.(jsonMap)["name"].(string))
	}
	return strings.Join(out, " ")
}

// A restore that was not dealt with yet is dealt with before anything is
// resumed.
func TestResumingAfterARestoreMeetsItFirst(t *testing.T) {
	e := newAutoEnv(t)
	name := e.kept("sweep", "sweeping")
	id := begunRun(t, e.st, name)
	runSQL(t, e.st, `UPDATE automation_home SET database_oid = '1'`)
	out := e.must(200, "POST", "/automations/resume-restored", nil)
	if named(out["resumed"]) != name {
		t.Errorf("resumed %v", out["resumed"])
	}
	var state, reason string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT state, reason FROM automation_runs WHERE id = $1`, id).Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	if state != "stopped" || reason != "restored" {
		t.Errorf("the run is %s, %s", state, reason)
	}
}

// A removed one is in neither list and in no count, also where it was removed
// after the restore; one that waits for an approval is not said to go on.
func TestRemovedAndWaitingOnesAfterARestore(t *testing.T) {
	e := newAutoEnv(t)
	on, removed, held := e.kept("on", "on"), e.kept("removed", "removed"), e.kept("held", "held")
	e.draft("waits", flowOf("waits", "catalog failed"))
	e.must(200, "POST", "/automations/"+held+"/pause", nil)
	e.restored()
	if got := e.must(200, "GET", "/automations", nil)["pausedByRestore"]; got != 4.0 {
		t.Fatalf("paused by the restore: %v", got)
	}
	e.must(204, "DELETE", "/automations/"+removed, nil)
	runSQL(t, e.st, `UPDATE automations SET removed_at = now() WHERE name = $1`, held)
	list := e.must(200, "GET", "/automations", nil)
	if list["pausedByRestore"] != 2.0 {
		t.Errorf("paused by the restore, two removed since: %v", list["pausedByRestore"])
	}
	for _, x := range list["automations"].([]any) {
		row := x.(jsonMap)
		if row["state"] != "removed" {
			continue
		}
		for _, p := range row["pausedBy"].([]any) {
			if p.(jsonMap)["by"] == "restore" {
				t.Errorf("a removed one is listed with the restore's pause: %v", row)
			}
		}
	}
	out := e.must(200, "POST", "/automations/resume-restored", nil)
	if named(out["resumed"]) != on || named(out["paused"]) != "" {
		t.Errorf("resumed %v, paused %v", out["resumed"], out["paused"])
	}
}

// held holds the automations against a change until it is let go, and answers
// the transaction that holds them.
func (e *autoEnv) held() pgx.Tx {
	e.t.Helper()
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, e.st.Pool().Config().ConnConfig)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close(context.Background()) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return tx
}

// lockWaited returns once a transaction waits for a lock.
func (e *autoEnv) lockWaited() {
	e.t.Helper()
	for began, waiting := time.Now(), 0; waiting == 0; time.Sleep(5 * time.Millisecond) {
		if err := e.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			e.t.Fatal(err)
		}
		if time.Since(began) > 10*time.Second {
			e.t.Fatal("nothing waits")
		}
	}
}

// Resuming takes the automations before their pauses, as every change of the
// two does.
func TestResumingAfterARestoreTakesTheAutomationsFirst(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	name := e.kept("sweep", "sweeping")
	e.restored()
	e.asleep = true
	hold := e.held()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM automations FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	answered := make(chan string, 1)
	go func() { answered <- e.do(adminOne, "POST", "/automations/resume-restored", nil).Body.String() }()
	e.lockWaited()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM automation_pauses FOR UPDATE NOWAIT`); err != nil {
		t.Errorf("resuming holds pauses before it has the automations: %v", err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-answered; !strings.Contains(got, name) {
		t.Errorf("answered %s", got)
	}
}

// One that is removed while the pauses are lifted is passed over, and the
// others are answered.
func TestResumingPassesOverOneThatIsGone(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	gone, stays := e.kept("gone", "gone"), e.kept("stays", "stays")
	e.restored()
	e.asleep = true
	hold := e.held()
	if _, err := hold.Exec(ctx, `DELETE FROM automations WHERE name = $1`, gone); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		code int
		body string
	}
	got := make(chan answer, 1)
	go func() {
		rec := e.do(adminOne, "POST", "/automations/resume-restored", nil)
		got <- answer{rec.Code, rec.Body.String()}
	}()
	e.lockWaited()
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if a := <-got; a.code != 200 || !strings.Contains(a.body, stays) || strings.Contains(a.body, gone) {
		t.Errorf("%d %s", a.code, a.body)
	}
}
