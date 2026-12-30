package api

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// A new start builds the index of migration 030 over a log written by the
// version before, and every step of it is found.
func TestFramesTheLogOfBefore(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	base := e.pressed("own.mine", nil)
	b, err := os.ReadFile("../runner/testdata/before-frames.json")
	if err != nil {
		t.Fatal(err)
	}
	var before struct {
		Runs []struct {
			Name, Code string
			Log        []struct {
				Number      int
				At          time.Time
				Kind, Entry string
				Texts       map[string]string
			}
		}
	}
	if err := json.Unmarshal(b, &before); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for i, run := range before.Runs {
		id := fmt.Sprintf("%032x", 500000+i)
		e.exec(`INSERT INTO automation_run_flows (sum, code, declared) VALUES ($1, $2, '{}')`, "before-"+run.Name, run.Code)
		e.exec(`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, begun)
			SELECT $2, automation, version, approval, $3, at_once, start, '2026-03-01T09:00:00Z', 1, 'waiting', true
			FROM automation_runs WHERE id = $1`, base, id, "before-"+run.Name)
		for _, x := range run.Log {
			e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, $2, $3, $4, 1, $5)`,
				id, x.Number, x.At, x.Kind, x.Entry)
			for part, text := range x.Texts {
				e.exec(`INSERT INTO automation_run_texts (run, number, part, size, body) VALUES ($1, $2, $3, $4, $5)`, id, x.Number, part, len(text), text)
			}
		}
		ids = append(ids, id)
	}
	e.newStart(true)
	if n := e.count(`SELECT count(*) FROM pg_indexes WHERE indexname = 'automation_run_log_level'`); n != 1 || len(ids) == 0 {
		t.Fatalf("%d indexes over %d runs", n, len(ids))
	}
	for _, id := range ids {
		page := e.shownAll("before", id, "")
		if len(page["steps"].([]any)) == 0 || len(page["marks"].([]any)) == 0 {
			t.Errorf("run %s shows %v", id, page)
		}
		e.oneByOne(id, page)
	}
}
