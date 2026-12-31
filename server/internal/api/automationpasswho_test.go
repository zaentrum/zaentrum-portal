package api

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/script"
)

// An automation's pass reads no person: not who answered a question, in the
// answer's own row or where the flow says it on.

const saysWhoAnswered = `flow: 1
title: x
starts:
  - id: by-hand
    kind: hand
    next: q
steps:
  - id: q
    kind: ask
    title: one asked
    show:
      n: "1"
    yes: t
    no: t
  - id: t
    kind: tell
    title: said
    show:
      by: "{q.by}"
    next: w
  - id: w
    kind: script
    code: fails with who
    next: again
    failed: again
  - id: again
    kind: ask
    title: two asked
    show:
      whole: "{q}"
`

func TestAPassReadsNoPersonOfAnAnswer(t *testing.T) {
	e := newCallEnv(t)
	person := adminOne["preferred_username"].(string)
	e.api.UseScripts(&saidScripts{says: func(_ context.Context, job script.Job) (script.Result, error) {
		if job.Check {
			return script.Result{}, nil
		}
		return script.Result{Reason: script.ScriptError, Details: `fail: "` + person + `"`, Line: 1}, nil
	}})
	standing(t, e.autoEnv, "own.q", saysWhoAnswered)
	standing(t, e.autoEnv, "own.other", saysWhoAnswered)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.RunRuns(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("not %s", what)
			}
		}
	}
	id := e.must(201, "POST", "/automations/own.q/start", nil)["id"].(string)
	of := "/automation-runs/" + id
	open := func(n float64) func() bool {
		return func() bool { return e.must(200, "GET", of, nil)["questionsTotal"] == n }
	}
	until("asked", open(1))
	first := e.must(200, "GET", of, nil)["questions"].([]any)[0].(jsonMap)["path"].(string)
	e.must(200, "POST", of+"/answer", map[string]any{"step": first, "yes": true})
	until("asked again", func() bool {
		page := e.must(200, "GET", of, nil)
		q, _ := page["questions"].([]any)
		return len(q) == 1 && q[0].(jsonMap)["path"] != first
	})

	// An admin reads who, so the rows hold it.
	for _, target := range []string{of, of + "?step=" + first, of + "?step=t:1", of + "?step=w:1", of + "?step=again:1"} {
		if got := e.do(adminOne, "GET", target, nil).Body.String(); !strings.Contains(got, person) {
			t.Errorf("an admin's %s doesn't say who: %s", target, got)
		}
	}
	// Every answer a pass can read: a run, one step of it, the list of runs, and
	// what a pause and a resume say. The storage holds nothing of a run.
	read := func(command, method, target string) {
		t.Helper()
		claims := passFor(command, method, target, "")
		claims.Sub, claims.Run = "own.q", id
		headers := []string{"Authorization", e.signed(claims)}
		if method == "POST" {
			headers = append(headers, keyHeader, claims.Run+"/"+claims.Step+"/"+strconv.Itoa(claims.Call))
			claims.Call++
		}
		rec := sent(e.h, method, target, "", headers...)
		if got := rec.Body.String(); rec.Code != 200 || strings.Contains(got, `"`+person) || strings.Contains(got, `\"`+person) {
			t.Errorf("a pass of %s %s: %d %s", method, target, rec.Code, got)
		}
	}
	for _, target := range []string{of, of + "?step=" + first, of + "?step=t:1", of + "?step=w:1", of + "?step=again:1"} {
		read("portal automations run", "GET", target)
	}
	read("portal automations runs", "GET", "/automations/own.q/runs")
	read("portal automations pause", "POST", "/automations/own.other/pause")
	e.must(200, "POST", "/automations/own.q/pause", nil)
	until("paused", func() bool { return e.must(200, "GET", of, nil)["state"] == "paused" })
	second := e.must(200, "GET", of, nil)["questions"].([]any)[0].(jsonMap)["path"].(string)
	e.must(200, "POST", of+"/answer", map[string]any{"step": second, "yes": true})
	for _, target := range []string{of, of + "?step=" + second} {
		read("portal automations run", "GET", target)
	}
	read("portal automations runs", "GET", "/automations/own.q/runs")
}
