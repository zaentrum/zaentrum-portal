package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// What stands below a run that is run again, as the interface tells it.

// failingInside has an automation fail in the one it runs at s1, at that one's
// second call, until good is set.
func (e *callEnv) failingInside() (id, inner string, good *atomic.Bool) {
	e.t.Helper()
	flowsOpen(e.t)
	good = &atomic.Bool{}
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if !good.Load() && strings.Contains(c.body, `"t2"`) {
			saidJSON(409, `{"code":"not-now"}`)(w, c)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
	})
	e.publishedCode("inner", innerFlow("inner", "", held, strings.Replace(held, "t1", "t2", 1)))
	e.publishedCode("outer", handFlow("outer", held, runsStep("own.inner", "")))
	e.running()
	id = e.pressed("own.outer", nil)
	if got := e.ended(id); got != "failed refused" {
		e.t.Fatal(got)
	}
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT id FROM automation_runs WHERE outer_run = $1`, id).Scan(&inner); err != nil {
		e.t.Fatal(err)
	}
	return id, inner, good
}

// The run inside is run again by itself and ends between the look the press makes
// and what it writes. The press has read what it told, and waits for the older
// run, which this test holds: then it is refused, and nothing is written.
func TestARunAgainIsHeldToWhatStandsBelow(t *testing.T) {
	for _, step := range []string{"s0", ""} {
		t.Run("from "+step, func(t *testing.T) {
			e := newCallEnv(t)
			id, inner, good := e.failingInside()
			of := "/automation-runs/" + id + "/again"
			look := e.must(200, "GET", of+"?step="+step, nil)
			good.Store(true)
			ctx := context.Background()
			tx, err := e.st.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, `SELECT 1 FROM automation_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
				t.Fatal(err)
			}
			answers := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				answers <- e.do(adminTwo, "POST", of, jsonMap{"step": step, "told": look["told"], "unknown": true})
			}()
			eventually(t, "the press waits", func() bool {
				return e.count(`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FOR SHARE%'`) == 1
			})
			alone := e.must(201, "POST", "/automation-runs/"+inner+"/again", nil)["id"].(string)
			if got := e.ended(alone); got != "done" {
				t.Fatal(got)
			}
			runs := e.runs()
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if rec := <-answers; rec.Code != 409 || !strings.Contains(rec.Body.String(), `"changed"`) {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
			if e.runs() != runs {
				t.Errorf("%d runs, there were %d", e.runs(), runs)
			}
			calls := len(e.calls())
			now := e.must(200, "GET", of+"?step="+step, nil)
			told, _ := json.Marshal(now["repeated"])
			if now["told"] == look["told"] || !strings.Contains(string(told), `"run":"`+alone+`"`) {
				t.Errorf("told %s", told)
			}
			next := e.must(201, "POST", of, jsonMap{"step": step, "told": now["told"], "unknown": true})["id"].(string)
			if got := e.ended(next); got != "done" {
				t.Error(got)
			}
			if n := len(e.calls()) - calls; n != len(now["repeated"].([]any)) {
				t.Errorf("%d calls, told %s", n, told)
			}
		})
	}
}

// The log of the run inside is gone: that stands among the calls nobody knows
// of, and needs the same yes.
func TestARunAgainTellsAClearedInnerRun(t *testing.T) {
	e := newCallEnv(t)
	id, inner, good := e.failingInside()
	of := "/automation-runs/" + id + "/again"
	before := e.must(200, "GET", of, nil)
	if len(before["repeated"].([]any)) != 0 {
		t.Errorf("%v", before)
	}
	e.exec(`UPDATE automation_runs SET swept = true WHERE id = $1`, inner)
	e.exec(`DELETE FROM automation_run_log WHERE run = $1`, inner)
	e.exec(`DELETE FROM automation_runs WHERE id = $1`, inner)
	look := e.must(200, "GET", of, nil)
	told := look["repeated"].([]any)
	if len(told) != 1 || look["told"] == before["told"] {
		t.Fatalf("%v", look)
	}
	at := told[0].(jsonMap)["at"]
	if b, _ := json.Marshal(told[0]); at == nil || string(b) != fmt.Sprintf(`{"at":%q,"automation":"own.inner","cleared":true,"path":"s1:1","result":"unknown","run":%q}`, at, inner) {
		t.Errorf("%s", b)
	}
	e.refused(409, "changed", "POST", of, jsonMap{"told": before["told"]})
	e.refused(409, "not-told", "POST", of, jsonMap{"told": look["told"]})
	good.Store(true)
	next := e.must(201, "POST", of, jsonMap{"told": look["told"], "unknown": true})["id"].(string)
	if got := e.ended(next); got != "done" {
		t.Error(got)
	}
}

// What started a run may name a person where the older one's flow says so: no
// automation's pass is given it, and an admin is.
func TestARunAgainSaysNoPassWhatStartedIt(t *testing.T) {
	e := newCallEnv(t)
	var good atomic.Bool
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if !good.Load() {
			saidJSON(409, `{"code":"not-now"}`)(w, c)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
	})
	e.publishedCode("mine", startingFlow("mine", "  - id: by-hand\n    kind: hand\n    next: s0\n    takes:\n      - name: who\n        label: who\n        type: text\n", held))
	e.publishedCode("reads", handFlow("reads", "kind: wait\nfor: 1d\n"))
	e.running()
	id := e.pressed("own.mine", jsonMap{"input": jsonMap{"who": "a-person"}})
	if got := e.ended(id); got != "failed refused" {
		t.Fatal(got)
	}
	good.Store(true)
	next := e.must(201, "POST", "/automation-runs/"+id+"/again", nil)["id"].(string)
	if got := e.ended(next); got != "done" {
		t.Fatal(got)
	}
	reader := e.pressed("own.reads", nil)
	target := "/automation-runs/" + next
	reads := func() string {
		t.Helper()
		claims := passFor("portal automations run", "GET", target, "")
		claims.Sub, claims.Run = "own.reads", reader
		rec := sent(e.h, "GET", target, "", "Authorization", e.signed(claims))
		if rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if got := reads(); !strings.Contains(got, "a-person") {
		t.Errorf("a pass isn't given what started it: %s", got)
	}
	// No start gives a person's name today: the log says so as a run would that has
	// it from one that did.
	holds, _ := json.Marshal(flow.Kept{flow.KeptStart: {Person: true}})
	e.exec(`ALTER TABLE automation_run_log DISABLE TRIGGER USER`)
	e.exec(`UPDATE automation_run_log SET entry = (entry::jsonb || jsonb_build_object('holds', $2::jsonb))::text WHERE run = $1 AND number = 1`, next, string(holds))
	if got := reads(); strings.Contains(got, "a-person") {
		t.Errorf("a pass is given who started it: %s", got)
	}
	if b, _ := json.Marshal(e.must(200, "GET", target, nil)); !strings.Contains(string(b), "a-person") {
		t.Errorf("an admin isn't: %s", b)
	}
}
