package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A question is answered by an admin's sign-in alone, once; the bell lists what
// is open.

const asksTwice = `flow: 1
title: x
starts:
  - id: by-hand
    kind: hand
    next: a
steps:
  - id: a
    kind: parallel
    branches:
      - name: one
        first: q
        steps:
          - id: q
            kind: ask
            title: first one
            show:
              n: "1"
            yes: t
            no: t
          - id: t
            kind: tell
            title: said
            show:
              by: "{q.by}"
      - name: two
        first: r
        steps:
          - id: r
            kind: ask
            title: second one
            show:
              n: "2"
`

func TestAnAdminAnswersAQuestion(t *testing.T) {
	e := newCallEnv(t)
	standing(t, e.autoEnv, "own.q", asksTwice)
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
	open := func() (questions []any, total float64) {
		out := e.must(200, "GET", "/automation-notices", nil)
		return out["questions"].([]any), out["questionsTotal"].(float64)
	}
	id := e.must(201, "POST", "/automations/own.q/start", nil)["id"].(string)
	until("two questions are open", func() bool { _, n := open(); return n == 2 })
	questions, _ := open()
	paths := []string{}
	for _, q := range questions {
		m := q.(map[string]any)
		paths = append(paths, m["path"].(string))
		if m["run"] != id || m["automation"] != "own.q" || !strings.Contains(fmt.Sprint(m["shows"]), "name:n") {
			t.Errorf("a question is %v", m)
		}
	}
	target := "/automation-runs/" + id + "/answer"

	// No automation answers.
	for _, command := range []string{"portal automations run", "portal automations answer"} {
		pass := e.signed(passFor(command, "POST", target, ""))
		if rec := sent(e.h, "POST", target, "", "Authorization", pass, keyHeader, "6f0c2a/s0:1/1"); rec.Code != 403 {
			t.Errorf("a pass of %q: %d %s", command, rec.Code, rec.Body)
		}
	}
	e.refused(400, "body", "POST", target, map[string]any{"step": paths[0], "yes": "perhaps"})
	e.refused(400, "body", "POST", target, map[string]any{"step": "a\x00", "yes": "yes"})
	if v := e.refused(409, "step-needed", "POST", target, map[string]any{"yes": "yes"}); fmt.Sprint(v["steps"]) != fmt.Sprint(paths) {
		t.Errorf("the steps to choose from are %v, want %v", v["steps"], paths)
	}
	e.refused(409, "not-asked", "POST", target, map[string]any{"step": "a:1/x:1", "yes": "yes"})
	e.refused(404, "no-run", "POST", "/automation-runs/0123456789abcdef/answer", map[string]any{"yes": "yes"})

	e.must(200, "POST", target, map[string]any{"step": paths[0], "yes": "yes"})
	// The same again is as the first time; anybody else is told who and what.
	e.must(200, "POST", target, map[string]any{"step": paths[0], "yes": true})
	v := e.as(adminTwo, 409, "POST", target, map[string]any{"step": paths[0], "yes": "yes"})
	if said, _ := v["values"].(jsonMap); v["error"] != "answered" || said["by"] != adminOne["preferred_username"] || said["answer"] != "yes" {
		t.Errorf("a second admin's answer: %v", v)
	}
	if v := e.refused(409, "answered", "POST", target, map[string]any{"step": paths[0], "yes": "no"}); v["answer"] != "yes" {
		t.Errorf("another answer: %v", v)
	}
	// One is left, and an answer says still which it is for.
	until("one question is open", func() bool { _, n := open(); return n == 1 })
	if v := e.refused(409, "step-needed", "POST", target, map[string]any{"yes": "no"}); fmt.Sprint(v["steps"]) != fmt.Sprint(paths[1:]) {
		t.Errorf("the step to name is %v, want %v", v["steps"], paths[1:])
	}
	e.must(200, "POST", target, map[string]any{"step": paths[1], "yes": "no"})
	until("the run ended", func() bool { return e.must(200, "GET", "/automation-runs/"+id, nil)["state"] == "done" })
	if _, n := open(); n != 0 {
		t.Errorf("%v questions are still open", n)
	}

	// A run that was stopped takes no answer.
	id = e.must(201, "POST", "/automations/own.q/start", nil)["id"].(string)
	until("two questions are open again", func() bool { _, n := open(); return n == 2 })
	e.must(200, "POST", "/automation-runs/"+id+"/stop", nil)
	e.refused(409, "run-ended", "POST", "/automation-runs/"+id+"/answer", map[string]any{"step": paths[0], "yes": "yes"})
}
