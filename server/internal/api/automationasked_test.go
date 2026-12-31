package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// What the page of a run says of its questions: an admin reads the open ones
// whole, and on a paused run's rows what is answered and not in the log yet.

// longShown is one value of a question's text, as much as one is kept of: three
// of them are over what a page of rows holds of a step's text.
var longShown = strings.Repeat("word ", 200) + "end"

func TestARunsPageCarriesItsQuestions(t *testing.T) {
	e := newCallEnv(t)
	standing(t, e.autoEnv, "own.q", strings.Replace(asksTwice, `n: "1"`, fmt.Sprintf("n: %q\n              o: %q\n              p: %q", longShown, longShown, longShown), 1))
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
	until("two questions are open", func() bool { return e.must(200, "GET", of, nil)["questionsTotal"] == float64(2) })

	// A page of one step holds neither ask's row, and both questions.
	page := e.must(200, "GET", of+"?limit=1", nil)
	questions := page["questions"].([]any)
	if rows := page["steps"].([]any); len(rows) != 1 || len(questions) != 2 {
		t.Fatalf("one row and two questions: %v", page)
	}
	paths := map[string]jsonMap{}
	for _, x := range questions {
		q := x.(jsonMap)
		paths[q["step"].(string)] = q
	}
	first, second := paths["first one"], paths["second one"]
	if first == nil || second == nil {
		t.Fatalf("the questions are %v", questions)
	}
	if got := fmt.Sprint(first["items"]); got != "[map[branch:one frame:a n:1 of:2 title:a]]" {
		t.Errorf("the first is asked in %s", got)
	}
	if got := fmt.Sprint(second["items"]); got != "[map[branch:two frame:a n:2 of:2 title:a]]" {
		t.Errorf("the second is asked in %s", got)
	}
	if shows := fmt.Sprint(first["shows"]); strings.Count(shows, longShown) != 3 {
		t.Errorf("the text isn't whole: %s", shows)
	}
	if first["since"] == nil || first["until"] == nil {
		t.Errorf("since and until: %v", first)
	}
	// The bell says which item in the same words.
	for _, x := range e.must(200, "GET", "/automation-notices", nil)["questions"].([]any) {
		q := x.(jsonMap)
		if want := paths[q["step"].(string)]["items"]; fmt.Sprint(q["items"]) != fmt.Sprint(want) {
			t.Errorf("the bell's items are %v, want %v", q["items"], want)
		}
	}

	// No automation reads them.
	pass := func(target string) jsonMap {
		t.Helper()
		claims := passFor("portal automations run", "GET", target, "")
		claims.Sub, claims.Run = "own.q", id
		rec := sent(e.h, "GET", target, "", "Authorization", e.signed(claims))
		got := jsonMap{}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
			t.Fatalf("a pass of %s: %d %s", target, rec.Code, rec.Body)
		}
		return got
	}
	if got := pass(of); got["questions"] != nil || got["questionsTotal"] != nil || got["steps"] == nil {
		t.Errorf("a pass reads %v", got)
	}

	// Answered while the run is paused: the row says it, and stays paused.
	e.must(200, "POST", "/automations/own.q/pause", nil)
	until("the run is paused", func() bool { return e.must(200, "GET", of, nil)["state"] == "paused" })
	path := first["path"].(string)
	answered := e.must(200, "POST", of+"/answer", map[string]any{"step": path, "yes": true})
	row := func(page jsonMap) jsonMap {
		t.Helper()
		for _, x := range page["steps"].([]any) {
			if r := x.(jsonMap); r["path"] == path {
				return r
			}
		}
		t.Fatalf("no row of %s in %v", path, page)
		return nil
	}
	for how, page := range map[string]jsonMap{"the answer": answered, "read again": e.must(200, "GET", of, nil),
		"one step": e.must(200, "GET", of+"?step="+path, nil)} {
		r := row(page)
		text, _ := r["answer"].(jsonMap)
		said := fmt.Sprint(text["text"])
		if r["state"] != "paused" || r["exit"] != "yes" || !strings.Contains(said, `"by":"`+adminOne["preferred_username"].(string)+`"`) || !strings.Contains(said, `"at":"`) {
			t.Errorf("%s: the row is %v", how, r)
		}
		if how != "one step" && page["questionsTotal"] != float64(1) {
			t.Errorf("%s: %v questions are open", how, page["questionsTotal"])
		}
	}
	if r := row(pass(of)); r["exit"] != nil || r["answer"] != nil {
		t.Errorf("a pass reads the answer: %v", r)
	}
	// The second admin is told who and when.
	v := e.as(adminTwo, 409, "POST", of+"/answer", map[string]any{"step": path, "yes": false})
	said, _ := v["values"].(jsonMap)
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(said["at"])); v["error"] != "answered" || said["by"] != adminOne["preferred_username"] || said["answer"] != "yes" || err != nil {
		t.Errorf("a second admin's answer: %v", v)
	}

	// 120 open in one run: the oldest hundred, and how many there are.
	if _, err := e.st.Pool().Exec(ctx, `INSERT INTO automation_questions (run, path, automation, step, title, shows, since, until)
		SELECT run, 'a:1/q:' || n, automation, step, title, '[]', since + n * interval '1 second', until
		FROM automation_questions, generate_series(2, 120) n WHERE run = $1 AND path = $2`, id, second["path"]); err != nil {
		t.Fatal(err)
	}
	page = e.must(200, "GET", of, nil)
	questions = page["questions"].([]any)
	if page["questionsTotal"] != float64(120) || len(questions) != 100 {
		t.Fatalf("%v open, %d shown", page["questionsTotal"], len(questions))
	}
	if questions[0].(jsonMap)["path"] != second["path"] || questions[99].(jsonMap)["path"] != "a:1/q:100" {
		t.Errorf("the oldest first: %v … %v", questions[0].(jsonMap)["path"], questions[99].(jsonMap)["path"])
	}
}
