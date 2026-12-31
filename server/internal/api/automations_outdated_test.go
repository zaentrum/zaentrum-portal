package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// wiping is a command of the catalog that its plan stops where there is nothing
// to wipe (confirm.stop).
func wiping() jsonMap {
	return gql("wipe", "mutation", "Wipe { done: wipe { wiped } }", jsonMap{}, openChange(), jsonMap{
		"confirm": jsonMap{
			"plan": jsonMap{"body": jsonMap{"query": "query Held { done: held { set } }", "result": "done"}},
			"stop": jsonMap{"path": "set", "is": []any{false}},
		}})
}

// outdating is a script's environment whose plans say that something is set
// only once "catalog hold" was called, or from the start where set says so.
func outdating(t *testing.T, set bool) *callEnv {
	e := newCallEnv(t)
	e.scripted()
	e.catalog.serve(callCatalog(clearing(), wiping()))
	var held atomic.Bool
	held.Store(set)
	e.saying(func(w http.ResponseWriter, c tookCall) {
		body := `{"data":{"done":{"hold":true}}}`
		switch {
		case strings.Contains(c.body, "query Held"):
			body = `{"data":{"done":{"set":false}}}`
			if held.Load() {
				body = `{"data":{"done":{"set":true}}}`
			}
		case strings.Contains(c.body, "holdOriginal"):
			held.Store(true)
		}
		_, _ = w.Write([]byte(body))
	})
	return e
}

var outdatedCalls = []string{"catalog clear", "catalog wipe", "catalog hold", "catalog find"}

// sent counts the changing calls of command.
func (e *callEnv) sent(command string) (n int) {
	for _, c := range e.calls() {
		if c.key != "" && c.claims.Command == command {
			n++
		}
	}
	return n
}

// notAsked says that the run ended as one that called without its plan.
func (e *callEnv) notAsked(id string) {
	e.t.Helper()
	if got := e.ended(id); got != "failed refused" {
		e.t.Fatalf("ended %s, want failed refused", got)
	}
	if steps, _ := json.Marshal(e.must(200, "GET", "/automation-runs/"+id, nil)["steps"]); !strings.Contains(string(steps), `"plan: not asked"`) {
		e.t.Errorf("it doesn't say the plan was not asked for: %s", steps)
	}
}

// R.C54: once a script has sent a change, a plan from before counts for no done
// and no stop: a call it would end is refused as one without a plan, and nothing
// is sent. Everything else goes by the plan as before.
func TestRC54AnEarlierPlanEndsNoCallAfterAChange(t *testing.T) {
	const (
		change = `  call("catalog hold", {"id": "t1"})` + "\n"
		read   = `  call("catalog find", {"search": "new"})` + "\n"
	)
	plan := func(of string) string { return `  plan("catalog ` + of + `", {})` + "\n" }
	call := func(of string) string { return `  call("catalog ` + of + `", {})` + "\n" }
	for name, row := range map[string]struct {
		set     bool // something is set before the script runs
		code    string
		ends    string // "" is refused as not asked for
		command string
		sent    int
	}{
		"done: planned before the change": {false, plan("clear") + change + call("clear"), "", "catalog clear", 0},
		"done: planned after the change":  {false, change + plan("clear") + call("clear"), "done", "catalog clear", 1},
		"done: planned again":             {false, plan("clear") + change + plan("clear") + call("clear"), "done", "catalog clear", 1},
		"done: a read between":            {false, plan("clear") + read + call("clear"), "done", "catalog clear", 0},
		"done: a change, then a read":     {false, plan("clear") + change + read + call("clear"), "", "catalog clear", 0},
		"done: the plan didn't say so":    {true, plan("clear") + change + call("clear"), "done", "catalog clear", 1},
		"done: a call with nothing to do": {false, plan("clear") + plan("clear") + call("clear") + call("clear"), "done", "catalog clear", 0},
		"stop: planned before the change": {false, plan("wipe") + change + call("wipe"), "", "catalog wipe", 0},
		"stop: planned after the change":  {false, change + plan("wipe") + call("wipe"), "done", "catalog wipe", 1},
		"stop: planned again":             {false, plan("wipe") + change + plan("wipe") + call("wipe"), "done", "catalog wipe", 1},
		"stop: the plan didn't say so":    {true, plan("wipe") + change + call("wipe"), "done", "catalog wipe", 1},
		"stop: the older of two plans":    {false, plan("wipe") + change + plan("wipe") + call("wipe") + call("wipe"), "", "catalog wipe", 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := outdating(t, row.set)
			e.publishedCode("mine", handFlow("mine", scriptOf("def run(input):\n"+row.code+"  return {}\n", outdatedCalls...)))
			e.running()
			id := e.pressed("own.mine", nil)
			if row.ends == "" {
				e.notAsked(id)
			} else if got := e.ended(id); got != row.ends {
				t.Fatalf("ended %s: %v", got, e.must(200, "GET", "/automation-runs/"+id, nil)["steps"])
			}
			if got := e.sent(row.command); got != row.sent {
				t.Errorf("%s was sent %d times, want %d: %+v", row.command, got, row.sent, e.calls())
			}
		})
	}
}

// R.C54: a run that another portal-api goes on with knows from its log what the
// script changed since its plan.
func TestRC54AfterARestartAnEarlierPlanEndsNoCall(t *testing.T) {
	e := outdating(t, false)
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	said := e.say
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if strings.Contains(c.body, "holdOriginal") {
			once.Do(func() { close(reached) })
			<-release
		}
		said(w, c)
	})
	e.publishedCode("mine", handFlow("mine", scriptOf("def run(input):\n"+
		`  plan("catalog clear", {})`+"\n"+`  call("catalog hold", {"id": "t1"})`+"\n"+`  call("catalog clear", {})`+"\n  return {}\n", outdatedCalls...)))
	stop := e.running()
	id := e.pressed("own.mine", nil)
	<-reached
	e.must(200, "POST", "/automations/own.mine/pause", jsonMap{})
	close(release)
	stop()
	if n := len(e.calls()); n != 2 {
		t.Fatalf("%d calls before the restart: %+v", n, e.calls())
	}
	e.restart()
	e.scripted()
	e.running()
	e.must(200, "POST", "/automations/own.mine/resume", jsonMap{})
	e.notAsked(id)
	if got := e.sent("catalog clear"); got != 0 {
		t.Errorf("catalog clear was sent %d times", got)
	}
}

// R.C54: a run again from the step keeps what the script had got, and with it
// that its plan is from before a change.
func TestRC54ARunAgainGoesByNoEarlierPlan(t *testing.T) {
	e := outdating(t, false)
	var down atomic.Bool
	down.Store(true)
	said := e.say
	e.saying(func(w http.ResponseWriter, c tookCall) {
		if down.Load() && strings.Contains(c.body, `"t2"`) {
			http.Error(w, `{"code":"busy"}`, http.StatusConflict)
			return
		}
		said(w, c)
	})
	e.publishedCode("mine", handFlow("mine", scriptOf("def run(input):\n"+
		`  plan("catalog clear", {})`+"\n"+`  call("catalog hold", {"id": "t1"})`+"\n"+`  call("catalog hold", {"id": "t2"})`+"\n"+
		`  call("catalog clear", {})`+"\n  return {}\n", outdatedCalls...)))
	e.running()
	id := e.pressed("own.mine", nil)
	if got := e.ended(id); !strings.HasPrefix(got, "failed ") {
		t.Fatalf("ended %s", got)
	}
	down.Store(false)
	of := "/automation-runs/" + id + "/again"
	page := e.as(adminTwo, 201, "POST", of, jsonMap{"told": e.must(200, "GET", of, nil)["told"]})
	next, _ := page["id"].(string)
	e.notAsked(next)
	if got := e.sent("catalog clear"); got != 0 {
		t.Errorf("catalog clear was sent %d times", got)
	}
}

// R.C54: a test of the flow gives the verdict of the run. A change that the test
// doesn't send counts as one, as the run would send it; a call with nothing to do
// counts as none.
func TestRC54ATestOfAFlowRefusesAsARunDoes(t *testing.T) {
	const (
		plan  = `  plan("catalog clear", {})` + "\n"
		hold  = `  call("catalog hold", {"id": "t1"})` + "\n"
		clear = `  call("catalog clear", {})` + "\n"
	)
	// What the test doesn't send has the answer that was typed for it.
	typed := answers("s0", jsonMap{"calls": []any{saying(jsonMap{"hold": true})}})
	for name, row := range map[string]struct {
		code, ends string
	}{
		"a change between":          {plan + hold + clear, "failed refused"},
		"planned after the change":  {hold + plan + clear, "done"},
		"a call with nothing to do": {plan + plan + clear + clear, "done"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCallEnv(t)
			e.scripted()
			e.tries()
			e.saying(func(w http.ResponseWriter, c tookCall) {
				body := `{"data":{"done":{"hold":true}}}`
				if strings.Contains(c.body, "query Held") {
					body = `{"data":{"done":{"set":false}}}`
				}
				_, _ = w.Write([]byte(body))
			})
			e.draft("mine", handFlow("mine", scriptOf("def run(input):\n"+row.code+"  return {}\n", "catalog clear", "catalog hold")))
			page := e.tested("mine", typed)
			state := page["state"].(string)
			if reason, ok := page["reason"].(string); ok {
				state += " " + reason
			}
			steps, _ := json.Marshal(page["steps"])
			if state != row.ends || strings.Contains(string(steps), `"plan: not asked"`) != (row.ends != "done") {
				t.Errorf("the test ended %s, want %s: %s", state, row.ends, steps)
			}
			e.onlyRead(0)
			e.publish("own.mine")
			e.running()
			if got := e.ended(e.pressed("own.mine", nil)); got != row.ends {
				t.Errorf("the run ended %s, the test %s", got, state)
			}
		})
	}
}
