package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// shownRows are the rows of a log of those entries, of a run that goes on: each
// with its state, what its tries came to and its reason, "ended" where it has an
// end, "until" where it still waits for a time.
func shownRows(t *testing.T, entries ...Entry) []string {
	t.Helper()
	log := []store.RunEntry{}
	for i, e := range entries {
		e.Number, e.At = i+1, rigTime
		log = append(log, e.stored())
	}
	rows, err := Rows(log, NewFlow(flow.Definition{}, nil), store.RunRow{State: "waiting"}, func(TextAt) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range rows {
		came := []string{}
		for _, t := range r.Tries {
			came = append(came, t.Came)
		}
		line := fmt.Sprintf("%s %s %s %v", r.Path, r.Kind, r.State, came)
		if r.Reason != "" {
			line += " " + r.Reason
		}
		if r.Ended != nil {
			line += " ended"
		}
		if r.Until != nil {
			line += " until"
		}
		got = append(got, strings.Replace(line, "  ", " action ", 1))
	}
	return got
}

// A row ends as its step did: one that went on by late failed, what a plan
// waited for is over with it, and tries that brought nothing before the call of
// a command without a plan are the call's.
func TestRC33ARowEndsAsItsStepDid(t *testing.T) {
	later := rigTime.Add(time.Minute)
	for name, c := range map[string]struct {
		log  []Entry
		want []string
	}{
		"late": {[]Entry{
			{Kind: kindStep, Step: "a", Path: "a:1"}, {Kind: kindCall, Path: "a:1", Call: 1},
			{Kind: kindAnswer, Path: "a:1", Call: 1, Came: cameNothing, Until: &later},
			{Kind: kindExit, Path: "a:1", Exit: "late", Reason: noAnswer},
		}, []string{"a:1 action failed [no-answer] no-answer ended"}},
		"a plan that waits as the step is over": {[]Entry{
			{Kind: kindStep, Step: "a", Path: "a:1"}, {Kind: kindPlan, Path: "a:1", Came: cameNothing, Until: &later},
			{Kind: kindExit, Path: "a:1", Exit: "late", Reason: noAnswer},
		}, []string{"a:1 action failed [] no-answer ended", "a:1 plan failed [no-answer] no-answer ended"}},
		"a plan that waits": {[]Entry{
			{Kind: kindStep, Step: "a", Path: "a:1"}, {Kind: kindPlan, Path: "a:1", Came: cameNothing, Until: &later},
			// The step's row goes as the run does, which waits.
		}, []string{"a:1 action waiting []", "a:1 plan waiting [no-answer] until"}},
		"a command without a plan, silent first": {[]Entry{
			{Kind: kindStep, Step: "a", Path: "a:1"}, {Kind: kindPlan, Path: "a:1", Came: cameSilent, Until: &later},
			{Kind: kindCall, Path: "a:1", Call: 1}, {Kind: kindAnswer, Path: "a:1", Call: 1, Came: cameAnswered},
			{Kind: kindExit, Path: "a:1", Exit: "next"},
		}, []string{"a:1 action done [silent answered] ended"}},
	} {
		if got := shownRows(t, c.log...); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The rows of a run's page are its log's: a row is one step at one time, the
// newest first, the tries of one call one row and a refused call's next one
// another (R.C33).
func TestRC33TheRowsOfARun(t *testing.T) {
	b := newLab(t)
	b.svc.everything()
	a := approved(t, b.st, "own.a", flowText(everything))
	a.Settings = M{"n": 5}
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, b.log(id))
	}
	l.stop()
	ctx := context.Background()
	entries := []store.RunEntry{}
	if err := b.st.RunLog(ctx, id, func(e store.RunEntry) error {
		entries = append(entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	row, code, _, err := b.st.AutomationRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Rows(entries, NewFlow(parsed(t, code), nil), row.RunRow, func(at TextAt) bool {
		_, err := b.st.RunText(ctx, id, at.Entry, at.Part)
		return err == nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range rows {
		came := []string{}
		for _, t := range r.Tries {
			came = append(came, t.Came)
		}
		has := ""
		for name, at := range map[string]*TextAt{"given": r.Given, "request": r.Request, "answer": r.Answer, "followed": r.Followed} {
			if at != nil {
				has += name[:1]
			}
		}
		letters := []byte(has)
		slices.Sort(letters)
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s %s %s %d %s %v", r.Path, r.Kind, r.State, r.Number, letters, came)))
		if r.Ended == nil {
			t.Errorf("%s of a run that ended has no end", r.Path)
		}
	}
	// Newest first: a call's row, and before it in time the row of its plan.
	want := []string{
		"u:1 action done 1 afr [answered]",
		"u:1 plan done 1 a [answered]",
		"t:1 tell done 0 g []",
		"c:2 choose done 0 g []",
		"w:2 wait done 0 g []",
		"a:2 action done 1 agr [answered]",
		"a:2 plan done 1 a [answered]",
		"c:1 choose done 0 g []",
		"w:1 wait done 0 g []",
		"a:1 action done 2 agr [no-answer answered]",
		"a:1 plan done 2 a [answered]",
		"a:1 action failed 1 gr [refused]",
		"a:1 plan done 1 a [answered]",
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n%s\nwant:\n%s\nof the log:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), b.log(id))
	}
}
