package alerts

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var (
	lookedAt = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	firstAt  = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	endedAt  = time.Date(2026, 3, 1, 9, 1, 0, 0, time.UTC)
)

// said is one check's changes as lines: what starts, ends and is written again.
func said(c Changes) string {
	out := []string{}
	for _, s := range c.Starts {
		out = append(out, "start "+s.About+": "+s.Text)
	}
	for _, e := range c.Ends {
		out = append(out, "end "+e.About+": "+e.Text)
	}
	for _, r := range c.Rewrites {
		out = append(out, "again "+r.About+": "+r.Text)
	}
	return strings.Join(out, "\n")
}

func failedRuns(count int, reason string) *Failures {
	return &Failures{Count: count, Run: "r1", Began: firstAt, Ended: endedAt, Reason: reason}
}

// An automation's alert starts for a failed run, a run nobody writes or a pause
// by another, in that order, and for no automation that is removed, not
// approved or paused by an admin, nor while the runner is off.
func TestTheSixthAlertStarts(t *testing.T) {
	silent := &SilentRun{Run: "r2", Began: firstAt}
	pause := &OtherPause{Title: "the guard", At: endedAt}
	on := func(s Stopped) Stopped {
		s.Title, s.Approved = "sweeping", true
		return s
	}
	failed := "start own.a: A run of sweeping that started on " + When(firstAt) + " failed: no answer. Open automations to see why."
	for name, c := range map[string]struct {
		is   Stopped
		off  bool
		want string
	}{
		"a run failed": {is: on(Stopped{Failed: failedRuns(1, "no-answer")}), want: failed},
		"three did": {is: on(Stopped{Failed: failedRuns(3, "refused")}),
			want: "start own.a: 3 runs of sweeping failed since " + When(endedAt) + ", the last one: refused. Open automations to see why."},
		"for a reason not known here": {is: on(Stopped{Failed: failedRuns(1, "the words of a service")}),
			want: strings.Replace(failed, "no answer", "unknown", 1)},
		"nobody writes a run": {is: on(Stopped{Silent: silent}),
			want: "start own.a: A run of sweeping that started on " + When(firstAt) + " failed: runner stopped. Open automations to see why."},
		"another paused it": {is: on(Stopped{Pause: pause}),
			want: "start own.a: the guard paused sweeping on " + When(endedAt) + ". Open automations to see it."},
		"all three":          {is: on(Stopped{Failed: failedRuns(1, "no-answer"), Silent: silent, Pause: pause}), want: failed},
		"nothing stopped":    {is: on(Stopped{Done: firstAt})},
		"removed":            {is: Stopped{Title: "sweeping", Approved: true, Removed: true, Failed: failedRuns(1, "refused")}},
		"not approved":       {is: Stopped{Title: "sweeping", Failed: failedRuns(1, "refused")}},
		"paused by an admin": {is: on(Stopped{AdminPaused: true, Failed: failedRuns(1, "refused"), Pause: pause})},
		"switched off":       {is: on(Stopped{Failed: failedRuns(1, "refused")}), off: true},
	} {
		got := DecideAutomations(lookedAt, c.off, map[string]Stopped{"own.a": c.is}, nil)
		if said(got) != c.want {
			t.Errorf("%s: %q, want %q", name, said(got), c.want)
		}
		for _, s := range got.Starts {
			if s.Kind != AutomationStopped || s.Title != "An automation stopped: sweeping" {
				t.Errorf("%s: %s %q", name, s.Kind, s.Title)
			}
		}
	}
}

// An active alert ends as the log and the automation say, and stays where
// nothing says that it is over.
func TestTheSixthAlertEnds(t *testing.T) {
	began := firstAt
	failedBefore := Memo{Cause: causeFailed, Run: "r1", Began: &began, Since: &began, Count: 1, Title: "sweeping"}
	silentBefore := Memo{Cause: causeSilent, Run: "r1", Began: &began, Title: "sweeping"}
	pausedBefore := Memo{Cause: causePaused, Title: "sweeping"}
	after := firstAt.Add(time.Hour)
	on := func(s Stopped) Stopped {
		s.Title, s.Approved = "sweeping", true
		return s
	}
	for name, c := range map[string]struct {
		was  Memo
		is   Stopped
		off  bool
		want string
	}{
		"switched off":  {was: failedBefore, is: on(Stopped{Failed: failedRuns(1, "refused")}), off: true, want: "end own.a: Automations are off, so sweeping is not watched now."},
		"removed":       {was: failedBefore, is: Stopped{Removed: true}, want: "end own.a: sweeping was removed."},
		"withdrawn":     {was: failedBefore, is: Stopped{Title: "sweeping"}, want: "end own.a: The approval of sweeping was withdrawn, so it is not watched now."},
		"an admin":      {was: failedBefore, is: on(Stopped{AdminPaused: true}), want: "end own.a: sweeping was paused by an admin, so it is not watched now."},
		"a later run":   {was: failedBefore, is: on(Stopped{Done: after}), want: "end own.a: sweeping ran to its end."},
		"nothing new":   {was: failedBefore, is: on(Stopped{}), want: ""},
		"an earlier":    {was: failedBefore, is: on(Stopped{Done: firstAt.Add(-time.Hour)}), want: ""},
		"silent, gone":  {was: silentBefore, is: on(Stopped{}), want: "end own.a: sweeping goes on."},
		"silent, done":  {was: silentBefore, is: on(Stopped{Done: firstAt}), want: "end own.a: sweeping ran to its end."},
		"pause lifted":  {was: pausedBefore, is: on(Stopped{Done: after}), want: "end own.a: sweeping goes on."},
		"it went on":    {was: failedBefore, is: on(Stopped{Done: after, Pause: &OtherPause{Title: "the guard", At: endedAt}}), want: "again own.a: the guard paused sweeping on " + When(endedAt) + ". Open automations to see it."},
		"still failing": {was: failedBefore, is: on(Stopped{Failed: failedRuns(2, "over-limit")}), want: "again own.a: 2 runs of sweeping failed since " + When(firstAt) + ", the last one: over its limit. Open automations to see why."},
	} {
		active := []Alert{{ID: "1", Kind: AutomationStopped, About: "own.a", Memo: c.was}, {ID: "2", Kind: "volume-full", About: "own.a"}}
		got := DecideAutomations(lookedAt, c.off, map[string]Stopped{"own.a": c.is}, active)
		if said(got) != c.want {
			t.Errorf("%s: %q, want %q", name, said(got), c.want)
		}
		for _, e := range got.Ends {
			if e.ID != "1" || e.NoMail || e.Values["through"] != lookedAt || e.Values["automation"] != "own.a" {
				t.Errorf("%s: %+v", name, e)
			}
		}
	}
}

// One alert stands for the runs that fail one after the other: the first run
// stays the one it links to, though the log has dropped it since.
func TestTheSixthAlertKeepsTheFirstRun(t *testing.T) {
	first := DecideAutomations(lookedAt, false, map[string]Stopped{"own.a": {Title: "sweeping", Approved: true, Failed: failedRuns(2, "refused")}}, nil)
	a := Alert{ID: "1", Kind: AutomationStopped, About: "own.a", Memo: first.Starts[0].Memo}
	later := Stopped{Title: "sweeping", Approved: true, Failed: &Failures{Count: 1, Run: "r9", Began: lookedAt, Ended: lookedAt, Reason: "no-answer"}}
	got := DecideAutomations(lookedAt, false, map[string]Stopped{"own.a": later}, []Alert{a})
	if len(got.Starts)+len(got.Ends) != 0 || len(got.Rewrites) != 1 {
		t.Fatalf("%q", said(got))
	}
	r := got.Rewrites[0]
	if r.Values["run"] != "r1" || r.Values["runs"] != 2 || r.Memo.Count != 2 ||
		LinkOf(r.Kind, r.Values) != "/portal/automations/own.a/runs/r1" || !strings.HasSuffix(r.Text, "the last one: no answer. Open automations to see why.") {
		t.Errorf("%+v", r)
	}
}

func TestTheSixthAlertsLinkAndWatched(t *testing.T) {
	for _, c := range []struct {
		values map[string]any
		want   string
	}{
		{nil, "/portal/automations"},
		{map[string]any{"automation": "own.a"}, "/portal/automations/own.a"},
		{map[string]any{"automation": "own.a", "run": "r1"}, "/portal/automations/own.a/runs/r1"},
	} {
		if got := LinkOf(AutomationStopped, c.values); got != c.want {
			t.Errorf("%v: %s, want %s", c.values, got, c.want)
		}
	}
	if LinkOf("volume-full", map[string]any{"automation": "own.a"}) != Link("volume-full") {
		t.Error("another kind's link")
	}
	for want, w := range map[string]Watched{"1 is on": WatchAutomations(false, 1), "3 are on": WatchAutomations(false, 3),
		"not watched: automations are off": WatchAutomations(true, 3)} {
		if w.Kind != AutomationStopped || w.Now.Message != want || fmt.Sprint(w.When) != "run: failed · pause: by an automation" {
			t.Errorf("%+v, want %s", w, want)
		}
	}
	// A title too long for a text is cut, and the sentence stays whole.
	long := strings.Repeat("x", 4000)
	got := DecideAutomations(lookedAt, false, map[string]Stopped{"own.a": {Title: long, Approved: true, Pause: &OtherPause{Title: long, At: endedAt}}}, nil)
	s := got.Starts[0]
	if utf8.RuneCountInString(s.Title) != MaxTitle || utf8.RuneCountInString(s.Text) > MaxText ||
		!strings.HasSuffix(s.Text, ". Open automations to see it.") {
		t.Errorf("%q and %q", s.Title, s.Text)
	}
}
