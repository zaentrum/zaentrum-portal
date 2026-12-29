package api

import (
	"context"
	"testing"
	"time"
)

// The log is kept while the runner is off too, by the days of the setting, at
// the first pass that is due.
func TestTheLogIsKeptWhileTheRunnerIsOff(t *testing.T) {
	e := newAutoEnv(t)
	if e.api.cfg.AutomationsEnabled {
		t.Fatal("the runner is on")
	}
	ctx := context.Background()
	if _, err := e.st.Pool().Exec(ctx, `
		INSERT INTO automation_run_flows (sum, code, declared) VALUES ('s', '', '{}');
		INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at)
			SELECT id, 'own.a', 1, 1, 's', 1, 'by-hand', now(), 1, 'done', now() - ago FROM (VALUES
			('old', interval '11 days'), ('young', interval '9 days')) x (id, ago)`); err != nil {
		t.Fatal(err)
	}
	e.api.cfg.RunsKeptDays = 10
	every, look := keepEvery, keepLook
	keepEvery, keepLook = time.Hour, time.Millisecond
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.RunKeeping(run)
	}()
	stop := func() {
		cancel()
		<-done
		keepEvery, keepLook = every, look
	}
	defer stop()
	left := func() (is string) {
		if err := e.st.Pool().QueryRow(ctx, `SELECT coalesce(string_agg(id, ' ' ORDER BY id), '') FROM automation_runs`).Scan(&is); err != nil {
			t.Fatal(err)
		}
		return is
	}
	for began := time.Now(); left() != "young"; time.Sleep(2 * time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatalf("after 10 seconds there are %q", left())
		}
	}
}

// A run that keeping has marked is on its way out: no page shows what is left
// of it.
func TestARunOnItsWayOutIsShownNoMore(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", "flow: 1\ntitle: mine\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: stop\n\nsteps:\n  - id: stop\n    kind: end\n    outcome: done\n")
	e.running()
	id := e.beginRun("own.mine")
	if got := e.ended(id); got != "done" {
		t.Fatal(got)
	}
	shown := func() (one int, listed float64, last any) {
		return e.do(adminOne, "GET", "/automation-runs/"+id, nil).Code,
			e.must(200, "GET", "/automations/own.mine/runs", nil)["total"].(float64), e.row("own.mine")["lastRun"]
	}
	if one, listed, last := shown(); one != 200 || listed != 1 || last == nil {
		t.Fatalf("an ended run: %d, %v listed, the last %v", one, listed, last)
	}
	if _, err := e.st.Pool().Exec(context.Background(), `UPDATE automation_runs SET swept = true`); err != nil {
		t.Fatal(err)
	}
	if one, listed, last := shown(); one != 404 || listed != 0 || last != nil {
		t.Errorf("a marked run: %d, %v listed, the last %v", one, listed, last)
	}
}

// Without a number of days nothing goes early: they are kept the longest there
// is.
func TestTheLogWithoutDaysIsKeptLongest(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	if _, err := e.st.Pool().Exec(ctx, `
		INSERT INTO automation_run_flows (sum, code, declared) VALUES ('s', '', '{}');
		INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at)
			VALUES ('young', 'own.a', 1, 1, 's', 1, 'by-hand', now(), 1, 'done', now() - interval '360 days')`); err != nil {
		t.Fatal(err)
	}
	e.api.keepLog(ctx)
	var n int
	if err := e.st.Pool().QueryRow(ctx, `SELECT count(*) FROM automation_runs`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
