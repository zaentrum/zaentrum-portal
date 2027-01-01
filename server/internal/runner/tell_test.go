package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A tell's notice holds each name with its value, in the order of the names: as
// the answer has it, cut past 1 KiB with its size, and value-missing where it
// isn't there, which fails nothing.
func TestTellShowsValues(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	long := "a" + strings.Repeat("é", 700) // 1401 bytes
	b.svc.say = func(Calling) Outcome {
		return Outcome{Kind: Answered, Answer: `{"n":12345678901234567890,"word":"<b>","long":"` + long + `","list":[1,2],"token":"set",
			"many":[` + strings.Repeat(`"x",`, 400) + `"x"]}`}
	}
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction+`    next: t
  - id: t
    kind: tell
    title: what came
    show:
      number: "{a.n}"
      list: "{a.list}"
      word: "{a.word}"
      text: "it was {a.word}"
      missing: "{a.none}"
      partly: ["{a.word}", "{a.none}"]
      half: "x {a.none}"
      long: "{a.long}"
      many: "{a.many}"
      token: "{a.token}"
    next: e
  - id: e
    kind: end
`)))
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, b.log(id))
	}
	all, more, unseen, _, err := b.st.ToldNotices(context.Background(), "one", time.Time{}, 10, 1<<20)
	if err != nil || more || unseen != 1 || len(all) != 1 {
		t.Fatalf("%v %v %d %+v", err, more, unseen, all)
	}
	n := all[0]
	if n.Automation != "own.a" || n.Title != "sample" || n.Step != "what came" || n.Count != 1 || n.Seen || n.Run == nil || *n.Run != id {
		t.Errorf("the notice is %+v", n)
	}
	var shown []Shown
	if err := json.Unmarshal(n.Shows, &shown); err != nil {
		t.Fatal(err)
	}
	is := []string{}
	for _, s := range shown {
		value := string(s.Value)
		if len(value) > 40 {
			value = fmt.Sprintf("%s… of %d", string([]rune(value)[:8]), len(value))
		}
		is = append(is, strings.TrimSpace(fmt.Sprintf("%s=%s %s %v %d", s.Name, value, s.Reason, s.Cut, s.Size)))
	}
	want := []string{
		`half=null value-missing false 0`,
		`list=[1,2]  false 0`,
		// The 1024th byte is the first of a sign, which goes whole.
		`long="aéééééé… of 1025  true 1401`,
		`many="[\"x\",… of 1538  true 1605`,
		`missing=null value-missing false 0`,
		`number=12345678901234567890  false 0`,
		`partly=["<b>",null] value-missing false 0`,
		`text="it was <b>"  false 0`,
		`token="set"  false 0`,
		`word="<b>"  false 0`,
	}
	if fmt.Sprint(is) != fmt.Sprint(want) {
		t.Errorf("it shows\n%s\nwant\n%s", strings.Join(is, "\n"), strings.Join(want, "\n"))
	}
	// The step was given the same values, as the log shows them.
	var given string
	scan(t, b.st, &given, `SELECT body FROM automation_run_texts t JOIN automation_run_log l USING (run, number)
		WHERE run = $1 AND part = 'given' AND l.entry LIKE '%"step":"t"%'`, id)
	if !strings.Contains(given, `"number":12345678901234567890`) || !strings.Contains(given, `"missing":null`) || !strings.Contains(given, long) {
		t.Errorf("it was given %s", given)
	}
}

// A run stays a notice's where it is there; where it is gone the notice names
// none, and is read all the same.
func TestATellOfARunThatIsGone(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(tellOnce)))
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, b.log(id))
	}
	exec(t, b.st, `DELETE FROM automation_runs WHERE id = $1`, id)
	all, _, _, _, err := b.st.ToldNotices(context.Background(), "one", time.Time{}, 10, 1<<20)
	if err != nil || len(all) != 1 || all[0].Run != nil || all[0].Count != 1 {
		t.Fatalf("%v %+v", err, all)
	}
}

const tellOnce = `  - id: a
    kind: tell
    title: once
    show:
      n: "{setting.n}"
`

// teller is a run without a row of work, whose entries tell at the times asked.
type teller struct {
	t     *testing.T
	st    *store.Store
	name  string
	title string
	run   store.HeldRun
}

func newTeller(t *testing.T, st *store.Store, name string) *teller {
	t.Helper()
	id := begin(t, st, approved(t, st, name, flowText(tellOnce)))
	return &teller{t: t, st: st, name: name, title: "a title", run: store.HeldRun{ID: id}}
}

var toldPaths int

// at tells so often at that time, each the step of another visit.
func (x *teller) at(at time.Time, times int) {
	x.t.Helper()
	for range times {
		toldPaths++
		path := fmt.Sprintf("t:%d", toldPaths)
		if err := x.st.WriteRun(context.Background(), x.run, func(_ time.Time, last int) ([]store.RunEntry, store.RunRow, error) {
			told := &store.Told{Automation: x.name, Title: x.title, Step: "once", Path: path, Shows: `[]`}
			return []store.RunEntry{{Number: last + 1, At: at, Kind: "step", Entry: "{}", Told: told}},
				store.RunRow{State: "running", Begun: true}, nil
		}); err != nil {
			x.t.Fatal(err)
		}
	}
}

// is are the notices of the teller's automation, the oldest first: how many
// each holds, with "+" for one of the further ones.
func (x *teller) is() string {
	x.t.Helper()
	var is string
	scan(x.t, x.st, &is, `SELECT coalesce(string_agg(count::text || CASE WHEN more THEN '+' ELSE '' END, ' ' ORDER BY since, more, id), '')
		FROM (SELECT * FROM automation_notices WHERE automation = $1) n`, x.name)
	return is
}

// A step's entry and its notice are written in one transaction, under the run's
// hold: where either cannot be, neither is, and nothing is counted.
func TestANoticeIsWrittenWithItsStepOrNotAtAll(t *testing.T) {
	b := newLab(t)
	x := newTeller(t, b.st, "own.a")
	is := func() (s string) {
		t.Helper()
		scan(t, b.st, &s, `SELECT format('%s entries, %s notices, %s counted', (SELECT count(*) FROM automation_run_log WHERE run = $1),
			(SELECT count(*) FROM automation_notices), (SELECT count(*) FROM automation_told))`, x.run.ID)
		return s
	}
	before := is()
	write := func(hold int64) error {
		run := x.run
		run.Hold = hold
		return b.st.WriteRun(context.Background(), run, func(at time.Time, last int) ([]store.RunEntry, store.RunRow, error) {
			told := &store.Told{Automation: x.name, Title: "a title", Step: "once", Path: "t:1", Shows: `[]`}
			return []store.RunEntry{{Number: last + 1, At: at, Kind: "step", Entry: "{}", Told: told}},
				store.RunRow{State: "running", Begun: true}, nil
		})
	}
	exec(t, b.st, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$`)
	for _, table := range []string{"automation_notices", "automation_run_log"} {
		exec(t, b.st, `CREATE TRIGGER refuse BEFORE INSERT ON `+table+` FOR EACH ROW EXECUTE FUNCTION refuse()`)
		if err := write(x.run.Hold); err == nil {
			t.Errorf("%s refuses, and the write went through", table)
		}
		if got := is(); got != before {
			t.Errorf("%s refuses: %s, was %s", table, got, before)
		}
		exec(t, b.st, `DROP TRIGGER refuse ON `+table)
	}
	if err := write(x.run.Hold + 1); !errors.Is(err, store.ErrHoldLost) {
		t.Errorf("under another hold: %v", err)
	}
	if got := is(); got != before {
		t.Errorf("under another hold: %s, was %s", got, before)
	}
}

// Past 20 in 60 minutes one automation's further ones are one notice with their
// number; another automation counts for itself, and so does the next hour.
func TestTheHourOfTelling(t *testing.T) {
	st := runnerStore(t)
	a, other := newTeller(t, st, "own.a"), newTeller(t, st, "own.b")
	began := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	ones := strings.TrimSpace(strings.Repeat("1 ", 20))
	a.at(began, 20)
	if is := a.is(); is != ones {
		t.Fatalf("20 are %s", is)
	}
	a.at(began.Add(time.Minute), 40)
	if is := a.is(); is != ones+" 40+" {
		t.Errorf("the 21st to the 60th are %s", is)
	}
	other.at(began.Add(time.Minute), 1)
	if is := other.is(); is != "1" {
		t.Errorf("another automation's is %s", is)
	}
	// 1 µs before the hour is over the first 20 still count. The one of the
	// further ones says when the last was told, and what the automation was
	// called then.
	a.title = "a new title"
	a.at(began.Add(time.Hour-time.Microsecond), 1)
	if is := a.is(); is != ones+" 41+" {
		t.Errorf("before the hour's edge: %s", is)
	}
	var last string
	var at, since time.Time
	if err := st.Pool().QueryRow(context.Background(), `SELECT title, at, since FROM automation_notices WHERE more`).Scan(&last, &at, &since); err != nil {
		t.Fatal(err)
	}
	if last != "a new title" || !at.Equal(began.Add(time.Hour-time.Microsecond)) || !since.Equal(began.Add(time.Minute)) {
		t.Errorf("the further ones are %q, told %s to %s", last, since.UTC(), at.UTC())
	}
	// At the hour they don't: 41 of the last 60 minutes are left, so it is one
	// of the further ones all the same.
	a.at(began.Add(time.Hour), 1)
	if is := a.is(); is != ones+" 42+" {
		t.Errorf("at the hour's edge: %s", is)
	}
	// An hour after the further ones began, they are one anew.
	a.at(began.Add(time.Hour+time.Minute), 20)
	if is := a.is(); is != ones+" 42+ "+strings.TrimSpace(strings.Repeat("1 ", 18))+" 2+" {
		t.Errorf("after an hour: %s", is)
	}
	// And after a quiet hour each is one of its own.
	a.at(began.Add(3*time.Hour), 2)
	if is := a.is(); !strings.HasSuffix(is, " 2+ 1 1") {
		t.Errorf("after a quiet hour: %s", is)
	}
	var told int
	if scan(t, st, &told, `SELECT count(*) FROM automation_told WHERE automation = 'own.a'`); told != 2 {
		t.Errorf("%d times are still counted", told)
	}
}

// Two portal-apis that tell for one automation at once count one after another.
func TestTwoTellAtOnce(t *testing.T) {
	st := runnerStore(t)
	all := []*teller{}
	for range 8 {
		x := newTeller(t, st, "own.a")
		all = append(all, x)
	}
	began := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	done := make(chan struct{})
	paths := []int{}
	for i := range all {
		paths = append(paths, i)
	}
	for i, x := range all {
		go func() {
			defer func() { done <- struct{}{} }()
			for n := range 10 {
				path := fmt.Sprintf("t:%d-%d", i, n)
				if err := x.st.WriteRun(context.Background(), x.run, func(_ time.Time, last int) ([]store.RunEntry, store.RunRow, error) {
					told := &store.Told{Automation: x.name, Title: "a title", Step: "once", Path: path, Shows: `[]`}
					return []store.RunEntry{{Number: last + 1, At: began, Kind: "step", Entry: "{}", Told: told}},
						store.RunRow{State: "running", Begun: true}, nil
				}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for range all {
		<-done
	}
	var is string
	scan(t, st, &is, `SELECT format('%s %s %s', count(*) FILTER (WHERE NOT more), count(*) FILTER (WHERE more), sum(count)) FROM automation_notices`)
	if is != "20 1 80" {
		t.Errorf("of 80 told at once: %s", is)
	}
}
