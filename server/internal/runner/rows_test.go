package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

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
