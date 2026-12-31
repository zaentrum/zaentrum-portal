package script

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"testing"
)

// noneHere is why no script runs in this build, "" where they do.
func noneHere() string {
	switch {
	case runtime.GOOS != "linux" && !withoutLocks:
		return "lock: none on " + runtime.GOOS
	case runtime.GOOS == "linux" && withC:
		return "lock: built with cgo, whose calls the filter doesn't know"
	}
	return ""
}

// Where the locks can't be put on no script runs, whoever asks.
func TestWithoutItsLocksNoScriptRuns(t *testing.T) {
	why := noneHere()
	if said := os.Getenv("SCRIPT_TEST_NONE"); said != "" {
		why = said // the system refuses a lock: check-scripts.sh
	}
	if why == "" {
		t.Skip("scripts run here")
	}
	h := New()
	if said := h.Look(context.Background()); said != "scripts: none runs, "+why {
		t.Errorf("it looked and said %q, not %q", said, why)
	}
	for _, job := range []Job{{Code: body(`return {}`)}, {Code: body(`return {}`), Check: true}} {
		r, err := h.Run(context.Background(), job)
		if err != nil || r.Reason != ScriptError || r.Details != why || !r.Broken || r.None != (os.Getenv("SCRIPT_TEST_NONE") == "") || r.Answer != nil || r.Ask != nil {
			t.Errorf("%+v, %v", r, err)
		}
	}
	// The process itself reads nothing either.
	p := exec.Command(os.Args[0], word)
	p.Env = []string{}
	if out, err := p.Output(); err == nil || len(out) < 5 {
		t.Errorf("a process without its locks said %q and ended with %v", out, err)
	}
}

// Where the pod is too small for portal-api and a script, none runs.
func TestAPodTooSmall(t *testing.T) {
	why := os.Getenv("SCRIPT_TEST_SMALL")
	if why == "" {
		t.Skip("SCRIPT_TEST_SMALL not set — check-scripts.sh runs it in a smaller container")
	}
	h := New()
	if said := h.Look(context.Background()); said != "scripts: none runs, "+why {
		t.Errorf("it looked and said %q", said)
	}
	if r, err := h.Run(context.Background(), Job{Code: body(`return {}`), Check: true}); err != nil || !r.Broken || !r.None {
		t.Errorf("%+v, %v", r, err)
	}
}
