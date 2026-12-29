package store

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/db"
)

// R.C8: the alerts' table — one active alert of a kind for one subject
// however many portal-apis check, kept 90 days after it ended, its mail
// changed under a lock of its row, and seen by each admin on their own.

func alertStore(t *testing.T) *Store {
	t.Helper()
	st := testStore(t)
	for i := 0; i < 2; i++ { // every boot re-applies every migration
		if err := st.Migrate(context.Background(), db.Migrations, "zaentrum-admin"); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

var alertNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func partStart(part string) AlertStart {
	return AlertStart{Kind: "part-not-ready", About: part, Title: "A part is not ready: " + part,
		Text:   part + " has not been ready for more than 10 minutes. Open operator to see why.",
		Values: json.RawMessage(`{"part":"` + part + `","minutes":10}`), Memo: json.RawMessage(`{"minutes":10}`)}
}

// check is one check at at that starts starts and ends ends, whatever is
// active — as two portal-apis that read the status at once decide.
func check(t *testing.T, st *Store, at time.Time, w AlertWrites) (AlertWritten, bool) {
	t.Helper()
	w.At = at
	out, ran, err := st.CheckAlerts(context.Background(), func(AlertCheck) (AlertWrites, error) { return w, nil })
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	return out, ran
}

func TestRC8TwoPortalAPIsThatCheckAtOnceStartOneAlert(t *testing.T) {
	st := alertStore(t)
	ctx := context.Background()

	// Both decide to start it; the one that writes first starts it, and the
	// other's start is nothing — whether it ran at the same time or after.
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		started int
		gate    = make(chan struct{})
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			for {
				out, ran, err := st.CheckAlerts(ctx, func(AlertCheck) (AlertWrites, error) {
					time.Sleep(50 * time.Millisecond) // the other one comes meanwhile
					return AlertWrites{At: alertNow, Starts: []AlertStart{partStart("chino-api")}}, nil
				})
				if err != nil {
					t.Error(err)
					return
				}
				if ran {
					mu.Lock()
					started += len(out.Started)
					mu.Unlock()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
	}
	close(gate)
	wg.Wait()
	if started != 1 {
		t.Fatalf("started %d alerts, want 1", started)
	}
	// Without the lock between them, the table itself keeps it to one.
	out, ran := check(t, st, alertNow.Add(time.Minute), AlertWrites{Starts: []AlertStart{partStart("chino-api"), partStart("katalog-manager")}})
	if !ran || len(out.Started) != 1 || out.Started[0].About != "katalog-manager" || len(out.Failed) != 0 {
		t.Fatalf("second check = %+v, ran %v", out, ran)
	}
	list, _, err := st.Alerts(ctx, "admin", alertNow.Add(-time.Hour), 500)
	if err != nil || len(list) != 2 {
		t.Fatalf("alerts = %+v, %v", list, err)
	}

	// A check that another one holds leaves it to that one.
	held := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_, _, _ = st.CheckAlerts(ctx, func(AlertCheck) (AlertWrites, error) {
			close(held)
			<-release
			return AlertWrites{At: alertNow}, nil
		})
	}()
	<-held
	if _, ran := check(t, st, alertNow, AlertWrites{}); ran {
		t.Error("a check ran beside another")
	}
	close(release)

	// The end is written once: a second end of the same alert ends nothing.
	id := out.Started[0].ID
	end := AlertWrites{Ends: []AlertEnd{{ID: id, Kind: "part-not-ready", About: "katalog-manager", Text: "katalog-manager is ready again."}}}
	for {
		first, ran := check(t, st, alertNow.Add(2*time.Minute), end)
		if !ran {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if len(first.Ended) != 1 || first.Ended[0].EndText != "katalog-manager is ready again." || first.Ended[0].MailDue == nil {
			t.Fatalf("ended = %+v", first.Ended)
		}
		break
	}
	if again, _ := check(t, st, alertNow.Add(3*time.Minute), end); len(again.Ended) != 0 {
		t.Errorf("ended twice: %+v", again.Ended)
	}
	// An end with no end mail says so in its mail, in the same write, and
	// keeps what the mail said before.
	quiet, _ := check(t, st, alertNow.Add(3*time.Minute), AlertWrites{Starts: []AlertStart{{Kind: "volume-full", About: "backups",
		Title: "A volume is almost full: backups", Text: "The backups volume is 96 % full.", Mail: json.RawMessage(`{"allowed": true}`)}}})
	q := quiet.Started[0].ID
	gone, _ := check(t, st, alertNow.Add(4*time.Minute), AlertWrites{Ends: []AlertEnd{{ID: q, Text: "backups are on one disk with library; one alert watches it now.", NoEndMail: true}}})
	if len(gone.Ended) != 1 || string(gone.Ended[0].Mail) != `{"noEnd": true, "allowed": true}` {
		t.Errorf("quiet end = %+v", gone.Ended)
	}
	// And it can start again, as a new alert.
	if again, _ := check(t, st, alertNow.Add(4*time.Minute), AlertWrites{Starts: []AlertStart{partStart("katalog-manager")}}); len(again.Started) != 1 || again.Started[0].ID == id {
		t.Errorf("started again = %+v", again.Started)
	}

	// A check whose decision failed — the status could not be read once the
	// lock was held — writes nothing.
	failed := errors.New("the status could not be read")
	if _, ran, err := st.CheckAlerts(ctx, func(AlertCheck) (AlertWrites, error) {
		return AlertWrites{At: alertNow, Starts: []AlertStart{partStart("chino-stream")}}, failed
	}); !ran || !errors.Is(err, failed) {
		t.Errorf("failed decision = %v, %v", ran, err)
	}
	if list, _, _ := st.Alerts(ctx, "admin", alertNow.Add(-time.Hour), 500); len(list) != 4 {
		t.Errorf("after a failed decision: %d alerts", len(list))
	}

	// A write that fails is named, and keeps none of the others from being
	// written.
	bad := partStart("zaentrum-portal")
	bad.Title = ""
	out, _ = check(t, st, alertNow.Add(5*time.Minute), AlertWrites{Starts: []AlertStart{bad, partStart("chino-web")}})
	if len(out.Failed) != 1 || out.Failed[0].Op != "start" || out.Failed[0].About != "zaentrum-portal" || len(out.Started) != 1 || out.Started[0].About != "chino-web" {
		t.Errorf("failed = %+v, started = %+v", out.Failed, out.Started)
	}
}

func TestRC8AnAlertIsKeptNinetyDaysAfterItEnded(t *testing.T) {
	st := alertStore(t)
	ctx := context.Background()
	out, _ := check(t, st, alertNow, AlertWrites{Starts: []AlertStart{partStart("old"), partStart("recent"), partStart("active")}})
	ids := map[string]string{}
	for _, a := range out.Started {
		ids[a.About] = a.ID
	}
	check(t, st, alertNow.Add(time.Hour), AlertWrites{Ends: []AlertEnd{{ID: ids["old"], Text: "old is ready again."}}})
	check(t, st, alertNow.Add(48*time.Hour), AlertWrites{Ends: []AlertEnd{{ID: ids["recent"], Text: "recent is ready again."}}})

	// 90 days after the first ended, less a second: both kept.
	sweepAt := alertNow.Add(time.Hour + 90*24*time.Hour)
	if n, err := st.SweepAlerts(ctx, sweepAt.Add(-90*24*time.Hour-time.Second)); err != nil || n != 0 {
		t.Fatalf("swept %d, %v", n, err)
	}
	if n, err := st.SweepAlerts(ctx, sweepAt.Add(-90*24*time.Hour+time.Second)); err != nil || n != 1 {
		t.Fatalf("swept %d, %v, want the one that ended 90 days ago", n, err)
	}
	// An active alert is never swept, however old.
	if n, err := st.SweepAlerts(ctx, alertNow.Add(400*24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("swept %d, %v, want the other ended one alone", n, err)
	}
	list, _, err := st.Alerts(ctx, "admin", time.Time{}, 500)
	if err != nil || len(list) != 1 || list[0].About != "active" {
		t.Fatalf("left = %+v, %v", list, err)
	}

	// The list holds the newest 500 that ended, and says there are more.
	var starts []AlertStart
	for i := 0; i < 502; i++ {
		starts = append(starts, partStart("part-"+time.Duration(i).String()))
	}
	out, _ = check(t, st, alertNow, AlertWrites{Starts: starts})
	var ends []AlertEnd
	for _, a := range out.Started {
		ends = append(ends, AlertEnd{ID: a.ID, Text: "ready again."})
	}
	check(t, st, alertNow.Add(time.Hour), AlertWrites{Ends: ends})
	list, more, err := st.Alerts(ctx, "admin", alertNow, 500)
	if err != nil || len(list) != 501 || !more || list[0].About != "active" {
		t.Fatalf("list of %d, more %v, %v", len(list), more, err)
	}
}

func TestRC8AnAlertsMailIsChangedUnderALockOfItsRow(t *testing.T) {
	st := alertStore(t)
	ctx := context.Background()
	out, _ := check(t, st, alertNow, AlertWrites{Starts: []AlertStart{partStart("chino-api")}})
	id := out.Started[0].ID
	due, err := st.AlertsMailDue(ctx, alertNow, 50)
	if err != nil || len(due) != 1 || due[0].ID != id {
		t.Fatalf("due = %+v, %v", due, err)
	}

	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := st.UpdateAlertMail(ctx, id, false, func(Alert) AlertMailWrite {
			close(held)
			<-release
			return AlertMailWrite{Write: true, Mail: json.RawMessage(`{"decided":true}`), Due: nil, MailedAt: &alertNow}
		})
		if err != nil {
			t.Error(err)
		}
	}()
	<-held
	// Another portal-api leaves it while it is held.
	if ok, err := st.UpdateAlertMail(ctx, id, false, func(Alert) AlertMailWrite {
		t.Error("ran while the row was held")
		return AlertMailWrite{}
	}); ok || err != nil {
		t.Errorf("held row = %v, %v", ok, err)
	}
	close(release)
	<-done
	// One that waits gets it after, and sees what was written.
	if ok, err := st.UpdateAlertMail(ctx, id, true, func(a Alert) AlertMailWrite {
		if string(a.Mail) != `{"decided": true}` || a.MailedAt == nil || a.MailDue != nil {
			t.Errorf("after = %s, mailed %v, due %v", a.Mail, a.MailedAt, a.MailDue)
		}
		later := alertNow.Add(time.Hour)
		return AlertMailWrite{Write: true, Mail: a.Mail, MailedAt: &later}
	}); !ok || err != nil {
		t.Errorf("waited = %v, %v", ok, err)
	}
	// When the server first took its start mail stays the first.
	list, _, _ := st.Alerts(ctx, "admin", alertNow, 500)
	if list[0].MailedAt == nil || !list[0].MailedAt.Equal(alertNow) {
		t.Errorf("mailed at %v", list[0].MailedAt)
	}
	if due, _ := st.AlertsMailDue(ctx, alertNow.Add(time.Hour), 50); len(due) != 0 {
		t.Errorf("due = %+v", due)
	}

	// The check asks the same in its own transaction, and writes what it
	// decided of a start's mail with the start.
	var recent, later bool
	if _, err := st.UpdateAlertMail(ctx, id, true, func(a Alert) AlertMailWrite { return AlertMailWrite{} }); err != nil {
		t.Fatal(err)
	}
	check(t, st, alertNow.Add(time.Hour), AlertWrites{Ends: []AlertEnd{{ID: id, Text: "chino-api is ready again."}}})
	out2, _, err := st.CheckAlerts(ctx, func(c AlertCheck) (AlertWrites, error) {
		var err error
		if recent, err = c.MailedSince("part-not-ready", "chino-api", alertNow.Add(-time.Minute)); err != nil {
			return AlertWrites{}, err
		}
		later, err = c.MailedSince("part-not-ready", "chino-api", alertNow)
		start := partStart("chino-api")
		start.Mail = json.RawMessage(`{"state":"sent-recently"}`)
		return AlertWrites{At: alertNow.Add(2 * time.Hour), Starts: []AlertStart{start}}, err
	})
	if err != nil || !recent || later || len(out2.Started) != 1 || string(out2.Started[0].Mail) != `{"state": "sent-recently"}` {
		t.Errorf("mailed since in the check = %v, %v; started %+v, %v", recent, later, out2.Started, err)
	}

	// Whether a start of the same alert was mailed in the last 24 hours.
	for _, c := range []struct {
		except string
		since  time.Time
		want   bool
	}{{"", alertNow.Add(-time.Minute), true}, {"", alertNow.Add(time.Minute), false}, {id, alertNow.Add(-time.Minute), false}} {
		if got, err := st.AlertMailedSince(ctx, "part-not-ready", "chino-api", c.except, c.since); err != nil || got != c.want {
			t.Errorf("mailed since %v except %q = %v, %v", c.since, c.except, got, err)
		}
	}
	if _, err := st.UpdateAlertMail(ctx, "00000000-0000-0000-0000-000000000000", true, func(Alert) AlertMailWrite { return AlertMailWrite{} }); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing = %v", err)
	}
}

func TestRC8AnAlertIsSeenByEachAdminSinceItLastChanged(t *testing.T) {
	st := alertStore(t)
	ctx := context.Background()
	out, _ := check(t, st, alertNow, AlertWrites{Starts: []AlertStart{partStart("chino-api"), partStart("katalog-manager")}})
	a, b := out.Started[0].ID, out.Started[1].ID
	week := alertNow.Add(-7 * 24 * time.Hour)
	unseen := func(sub string) int {
		n, err := st.UnseenAlerts(ctx, sub, week, "")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if unseen("mia") != 2 || unseen("leo") != 2 {
		t.Fatalf("unseen = %d, %d", unseen("mia"), unseen("leo"))
	}
	if err := st.SeeAlert(ctx, "mia", a, alertNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if unseen("mia") != 1 || unseen("leo") != 2 {
		t.Errorf("after mia saw one: %d, %d", unseen("mia"), unseen("leo"))
	}
	// It changes when it ends: unseen again.
	check(t, st, alertNow.Add(time.Hour), AlertWrites{Ends: []AlertEnd{{ID: a, Text: "chino-api is ready again."}}})
	if unseen("mia") != 2 {
		t.Errorf("after it ended: %d", unseen("mia"))
	}
	if n, err := st.SeeAllAlerts(ctx, "mia", alertNow.Add(2*time.Hour)); err != nil || n != 2 || unseen("mia") != 0 {
		t.Errorf("see all = %d, %v; unseen %d", n, err, unseen("mia"))
	}
	list, _, _ := st.Alerts(ctx, "mia", week, 500)
	for _, al := range list {
		if !al.Seen() {
			t.Errorf("%s not seen", al.About)
		}
	}
	// One that ended more than 7 days ago is not in the bell.
	if n, _ := st.UnseenAlerts(ctx, "leo", alertNow.Add(8*24*time.Hour), ""); n != 1 {
		t.Errorf("leo's after a week = %d, want the active one", n)
	}
	if err := st.SeeAlert(ctx, "mia", "not-an-id", alertNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("not an id = %v", err)
	}
	if err := st.SeeAlert(ctx, "mia", "00000000-0000-0000-0000-000000000000", alertNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such alert = %v", err)
	}
	_ = b
}
