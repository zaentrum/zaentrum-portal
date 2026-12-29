package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s/k8sfake"
	"github.com/zaentrum/zaentrum-portal/server/internal/keycloak/kctest"
	zmail "github.com/zaentrum/zaentrum-portal/server/internal/mail"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// R.C8: portal-api reads the platform's status, starts and ends the five
// alerts, keeps them, mails them by the rules of By mail, and serves the
// alert routes (spec/portal/operations.md, Alerts).

// ─── an alert store in memory ────────────────────────────────────────────────

// fakeAlerts keeps the alerts as the store does: one check at a time, one
// active alert of a kind for one subject, each alert's mail changed under a
// lock. The store's own tests hold Postgres to the same.
type fakeAlerts struct {
	mu sync.Mutex
	// beforeLock, where a test sets it, runs as a check comes to the lock.
	beforeLock func()
	checking   bool
	n          int
	rows       []*store.Alert
	seen       map[string]map[string]time.Time
}

func newFakeAlerts() *fakeAlerts { return &fakeAlerts{seen: map[string]map[string]time.Time{}} }

func (f *fakeAlerts) copyOf(a *store.Alert) store.Alert {
	c := *a
	c.Values = slices.Clone(a.Values)
	c.Mail = slices.Clone(a.Mail)
	c.Memo = slices.Clone(a.Memo)
	return c
}

func (f *fakeAlerts) CheckAlerts(_ context.Context, decide func(store.AlertCheck) (store.AlertWrites, error)) (store.AlertWritten, bool, error) {
	if f.beforeLock != nil {
		f.beforeLock()
	}
	f.mu.Lock()
	if f.checking {
		f.mu.Unlock()
		return store.AlertWritten{}, false, nil
	}
	f.checking = true
	var active []store.Alert
	for _, a := range f.rows {
		if a.EndedAt == nil {
			active = append(active, f.copyOf(a))
		}
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.checking = false
		f.mu.Unlock()
	}()
	w, err := decide(store.AlertCheck{Active: active, MailedSince: func(kind, about string, since time.Time) (bool, error) {
		return f.AlertMailedSince(context.Background(), kind, about, "", since)
	}})
	if err != nil {
		return store.AlertWritten{}, true, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out store.AlertWritten
	at := w.At.UTC()
	for _, s := range w.Starts {
		if slices.ContainsFunc(f.rows, func(a *store.Alert) bool { return a.EndedAt == nil && a.Kind == s.Kind && a.About == s.About }) {
			continue
		}
		f.n++
		mail := s.Mail
		if len(mail) == 0 {
			mail = json.RawMessage(`{}`)
		}
		a := &store.Alert{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", f.n), Kind: s.Kind, About: s.About, Title: s.Title, Text: s.Text,
			Values: s.Values, Memo: s.Memo, Mail: mail, StartedAt: at, MailDue: &at}
		f.rows = append(f.rows, a)
		out.Started = append(out.Started, f.copyOf(a))
	}
	for _, e := range w.Ends {
		for _, a := range f.rows {
			if a.ID == e.ID && a.EndedAt == nil {
				a.EndedAt, a.EndText, a.EndValues, a.MailDue = &at, e.Text, e.Values, &at
				if e.NoEndMail {
					var m map[string]any
					_ = json.Unmarshal(a.Mail, &m)
					if m == nil {
						m = map[string]any{}
					}
					m["noEnd"] = true
					a.Mail, _ = json.Marshal(m)
				}
				out.Ended = append(out.Ended, f.copyOf(a))
			}
		}
	}
	for _, r := range w.Rewrites {
		for _, a := range f.rows {
			if a.ID == r.ID && a.EndedAt == nil {
				a.Title, a.Text, a.Values, a.Memo = r.Title, r.Text, r.Values, r.Memo
			}
		}
	}
	return out, true, nil
}

func (f *fakeAlerts) AlertsMailDue(_ context.Context, now time.Time, limit int) ([]store.Alert, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.Alert
	for _, a := range f.rows {
		if a.MailDue != nil && !a.MailDue.After(now) {
			out = append(out, f.copyOf(a))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].MailDue.Before(*out[j].MailDue) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeAlerts) UpdateAlertMail(ctx context.Context, id string, _ bool, fn func(store.Alert) store.AlertMailWrite) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.rows {
		if a.ID != id {
			continue
		}
		w := fn(f.copyOf(a))
		if w.Write {
			a.Mail, a.MailDue = slices.Clone(w.Mail), w.Due
			if a.MailedAt == nil && w.MailedAt != nil {
				t := *w.MailedAt
				a.MailedAt = &t
			}
		}
		return true, nil
	}
	return false, store.ErrNotFound
}

func (f *fakeAlerts) AlertMailedSince(_ context.Context, kind, about, except string, since time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.rows, func(a *store.Alert) bool {
		return a.Kind == kind && a.About == about && a.ID != except && a.MailedAt != nil && a.MailedAt.After(since)
	}), nil
}

func (f *fakeAlerts) withSeen(a *store.Alert, sub string) store.Alert {
	c := f.copyOf(a)
	if t, ok := f.seen[a.ID][sub]; ok {
		c.SeenAt = &t
	}
	return c
}

func (f *fakeAlerts) Alerts(_ context.Context, sub string, since time.Time, limit int) ([]store.Alert, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var active, ended []store.Alert
	for _, a := range f.rows {
		switch {
		case a.EndedAt == nil:
			active = append(active, f.withSeen(a, sub))
		case !a.EndedAt.Before(since):
			ended = append(ended, f.withSeen(a, sub))
		}
	}
	sort.SliceStable(active, func(i, j int) bool { return active[i].StartedAt.After(active[j].StartedAt) })
	sort.SliceStable(ended, func(i, j int) bool { return ended[i].EndedAt.After(*ended[j].EndedAt) })
	more := len(ended) > limit
	if more {
		ended = ended[:limit]
	}
	return append(active, ended...), more, nil
}

func (f *fakeAlerts) UnseenAlerts(_ context.Context, sub string, since time.Time, kind string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, a := range f.rows {
		if (kind == "" || a.Kind == kind) && (a.EndedAt == nil || !a.EndedAt.Before(since)) && !f.withSeen(a, sub).Seen() {
			n++
		}
	}
	return n, nil
}

func (f *fakeAlerts) SeeAlert(_ context.Context, sub, id string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.rows {
		if a.ID == id {
			if f.seen[id] == nil {
				f.seen[id] = map[string]time.Time{}
			}
			f.seen[id][sub] = at
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeAlerts) SeeAllAlerts(_ context.Context, sub string, at time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, a := range f.rows {
		if !f.withSeen(a, sub).Seen() {
			n++
		}
		if f.seen[a.ID] == nil {
			f.seen[a.ID] = map[string]time.Time{}
		}
		f.seen[a.ID][sub] = at
	}
	return n, nil
}

func (f *fakeAlerts) SweepAlerts(_ context.Context, cutoff time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kept := f.rows[:0]
	n := 0
	for _, a := range f.rows {
		if a.EndedAt != nil && a.EndedAt.Before(cutoff) {
			n++
			continue
		}
		kept = append(kept, a)
	}
	f.rows = kept
	return n, nil
}

// ─── the platform ────────────────────────────────────────────────────────────

// alertEnv is portal-api with mail ready — the platform's resource, the
// realm's admins and an SMTP server — its alerts in memory, and a clock of
// its own.
type alertEnv struct {
	*mailEnv
	alerts *fakeAlerts
	mu     sync.Mutex
	now    time.Time
}

func newAlertEnv(t *testing.T, o mailtest.Options) *alertEnv {
	t.Helper()
	e := &alertEnv{mailEnv: newInviteEnv(t, o), alerts: newFakeAlerts(), now: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)}
	e.api.alerts = e.alerts
	e.api.alertWatch.kick = make(chan struct{}, 1)
	e.api.now = e.clock
	// The admins: the first admin (owner@example.org) and Anna, who has no
	// address, from the people env; Lea, who has one; Ben, whose account is
	// switched off; Max, with the import's placeholder; and Mia, who is no
	// admin.
	e.kc.Add(kctest.Seed{Username: "lea", FirstName: "Lea", Email: "lea@example.org", Roles: []string{kctest.AdminRole, kctest.UserRole}})
	e.kc.Add(kctest.Seed{Username: "ben", FirstName: "Ben", Email: "ben@example.org", Disabled: true, Roles: []string{kctest.AdminRole}})
	e.kc.Add(kctest.Seed{Username: "max", FirstName: "Max", Email: "max@zaentrum.local", Roles: []string{kctest.AdminRole}})
	e.kc.Add(kctest.Seed{Username: "mia", FirstName: "Mia", Email: "mia@example.org", Roles: []string{kctest.UserRole}})
	return e
}

func (e *alertEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *alertEnv) pass(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

// further are spec.mail.alertsTo: a further address, an admin's again in
// other letters, and a placeholder.
var further = []string{"ops@example.org", "LEA@example.org", "noc@zaentrum.local"}

// setFurther names the further addresses in the resource and in the settings
// portal-api runs with, as the operator gives them: mail stays ready.
func (e *alertEnv) setFurther(list []string) {
	obj := e.kube.Object("zaentrums", "zaentrum")
	if m, ok := obj["spec"].(map[string]any)["mail"].(map[string]any); ok {
		var raw []any
		for _, a := range list {
			raw = append(raw, a)
		}
		m["alertsTo"] = raw
	}
	e.kube.Put("zaentrums", obj)
	e.api.cfg.Mail.AlertsTo = list
}

// interceptUsers puts a stand-in in front of the fake Keycloak for every
// call on its users: answer says true where it answered one.
func (e *alertEnv) interceptUsers(answer func(w http.ResponseWriter, r *http.Request) bool) {
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/users") && answer(w, r) {
			return
		}
		e.kc.Config.Handler.ServeHTTP(w, r)
	}))
	e.t.Cleanup(front.Close)
	e.api.people = peopleAt(e.kc, front.URL+"/auth")
}

// status writes the platform's resource as an operator would, installed a
// month ago: spec.alerts as given, the mail as ready, and the status given,
// the condition Mail added.
func (e *alertEnv) status(alertSpec map[string]any, status map[string]any) {
	e.t.Helper()
	obj := e.kube.Object("zaentrums", "zaentrum")
	md := obj["metadata"].(map[string]any)
	md["creationTimestamp"] = e.clock().Add(-30 * 24 * time.Hour).Format(time.RFC3339)
	spec := obj["spec"].(map[string]any)
	delete(spec, "alerts")
	if alertSpec != nil {
		spec["alerts"] = alertSpec
	}
	delete(obj, "status")
	e.kube.Put("zaentrums", obj)
	// A backup an hour old, unless the status says otherwise.
	s := map[string]any{"phase": "Ready", "currentVersion": "1.4.0",
		"backup": map[string]any{"lastSuccess": e.clock().Add(-time.Hour).Format(time.RFC3339)}}
	for k, v := range status {
		s[k] = v
	}
	conds, _ := s["conditions"].([]any)
	s["conditions"] = append(slices.Clone(conds), map[string]any{"type": "Mail", "status": "True", "reason": "Configured", "observedGeneration": 0,
		"lastTransitionTime": "2026-11-15T10:00:00Z"})
	e.kube.SetStatus("zaentrums", "zaentrum", s)
	e.setFurther(further)
}

// notReady is a status in which chino-api has not been ready since since.
func (e *alertEnv) notReady(since time.Duration) map[string]any {
	return map[string]any{"phase": "Progressing", "components": []any{
		map[string]any{"name": "chino-api", "ready": false, "notReadySince": e.clock().Add(-since).Format(time.RFC3339)},
		map[string]any{"name": "katalog-manager", "ready": true},
	}}
}

func (e *alertEnv) allReady() map[string]any {
	return map[string]any{"components": []any{
		map[string]any{"name": "chino-api", "ready": true}, map[string]any{"name": "katalog-manager", "ready": true},
	}}
}

// round is a check and a pass of the mails, as the loops make them.
func (e *alertEnv) round() {
	ctx := context.Background()
	e.api.checkAlerts(ctx)
	e.api.mailAlerts(ctx)
}

// list is GET /alerts.
func (e *alertEnv) list() alertsDoc {
	e.t.Helper()
	rec := e.do(adminPortal, http.MethodGet, "/api/portal/alerts", nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET /alerts = %d %s", rec.Code, rec.Body)
	}
	return decodeAs[alertsDoc](e.t, rec)
}

// sent are the mails the server took, by subject, each with its addresses
// sorted.
func (e *alertEnv) sent() map[string][]string {
	e.t.Helper()
	out := map[string][]string{}
	for _, m := range e.smtp.Mails() {
		subject, _, _ := readMail(e.t, m)
		out[subject] = append(out[subject], m.To...)
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

var everyone = []string{"lea@example.org", "ops@example.org", "owner@example.org"}

// ─── the tests ───────────────────────────────────────────────────────────────

func TestRC8AnAlertIsRaisedFromTheStatusKeptAndListed(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	e.status(nil, e.notReady(9*time.Minute))
	e.round()
	if doc := e.list(); len(doc.Alerts) != 0 || doc.Unseen != 0 || !doc.Available {
		t.Fatalf("before its minutes = %+v", doc)
	}
	e.pass(time.Minute + time.Second)
	e.round()
	doc := e.list()
	if len(doc.Alerts) != 1 || doc.Unseen != 1 || doc.More {
		t.Fatalf("alerts = %+v", doc)
	}
	a := doc.Alerts[0]
	if a.Kind != "part-not-ready" || a.About != "chino-api" || a.Title != "A part is not ready: chino-api" ||
		a.Text != "chino-api has not been ready for more than 10 minutes. Open operator to see why." || a.Link != "/portal/operator" ||
		!a.StartedAt.Equal(e.clock()) || a.EndedAt != nil || a.Seen || string(a.Values) != `{"minutes":10,"part":"chino-api"}` {
		t.Errorf("alert = %+v", a)
	}
	if a.Mail.State != "sent" || a.Mail.Addresses != 3 || a.Mail.Message != "sent to 3 addresses" {
		t.Errorf("mail = %+v", a.Mail)
	}
	if len(doc.Watched) != 5 || doc.Watched[0].Now.Message != "1 part is not ready" || doc.Watched[0].Setting.Value != 10 {
		t.Errorf("watched = %+v", doc.Watched)
	}
	if !strings.Contains(logs.String(), "alerts: part-not-ready about chino-api started") {
		t.Errorf("log = %s", logs)
	}

	// Seen by the admin who opens it, not by another.
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/alerts/"+a.ID+"/read", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unseen":0`) {
		t.Errorf("read = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/alerts/00000000-0000-4000-8000-000000009999/read", nil); rec.Code != http.StatusNotFound {
		t.Errorf("read a missing alert = %d", rec.Code)
	}
	if doc := e.list(); doc.Unseen != 0 || !doc.Alerts[0].Seen {
		t.Errorf("after read = %+v", doc)
	}
	// It changes when it ends: unseen again, until read-all.
	e.pass(time.Minute)
	e.status(nil, e.allReady())
	e.round()
	doc = e.list()
	if doc.Unseen != 1 || doc.Alerts[0].EndedAt == nil || doc.Alerts[0].Title != "A part is not ready: chino-api" {
		t.Errorf("ended = %+v", doc)
	}
	if rec := e.do(adminPortal, http.MethodPost, "/api/portal/alerts/read-all", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"read":1`) {
		t.Errorf("read-all = %d %s", rec.Code, rec.Body)
	}
	// The routes are the admins'.
	for _, path := range []string{"/api/portal/alerts"} {
		if rec := e.do(viewerPortal, http.MethodGet, path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("a viewer's GET %s = %d", path, rec.Code)
		}
	}
	if rec := e.do(viewerPortal, http.MethodPatch, "/api/portal/alerts/settings", map[string]any{"partNotReadyMinutes": 5}); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer's PATCH = %d", rec.Code)
	}

	// Kept 90 days after it ended, then gone.
	e.pass(90 * 24 * time.Hour)
	e.api.sweepAlerts(context.Background())
	if doc := e.list(); len(doc.Alerts) != 1 {
		t.Errorf("after 90 days = %d alerts", len(doc.Alerts))
	}
	e.pass(time.Second)
	e.api.sweepAlerts(context.Background())
	if doc := e.list(); len(doc.Alerts) != 0 {
		t.Errorf("after 90 days and a second = %d alerts", len(doc.Alerts))
	}
	if !strings.Contains(logs.String(), "alerts: 1 that ended more than 90 days ago went") {
		t.Errorf("log = %s", logs)
	}
}

func TestRC8AnAlertIsMailedToTheAdminsAndTheFurtherAddresses(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	e.status(nil, e.notReady(time.Hour))
	e.round()
	sent := e.sent()
	// Every admin whose account is enabled and has an address, and the
	// further addresses that are no placeholder, each once.
	if got := sent["A part is not ready: chino-api"]; !slices.Equal(got, everyone) || len(sent) != 1 {
		t.Fatalf("sent = %v", sent)
	}
	_, header, text := readMail(t, e.smtp.Mails()[0])
	want := "chino-api has not been ready for more than 10 minutes. Open operator to see why.\n\n" +
		"See it: https://zaentrum.example.org/portal/operator\n\n" +
		"You get this mail because you are an admin of zaentrum.example.org, or your address is in its alert settings.\n"
	if text != want || header.Get("Auto-Submitted") != "auto-generated" {
		t.Errorf("text = %q", text)
	}
	if strings.Count(logs.String(), "mail: an alert was sent") != 3 || strings.Contains(logs.String(), "@") {
		t.Errorf("log = %s", logs)
	}
	// The mails are not sent again at the next check.
	e.pass(time.Minute)
	e.round()
	if n := len(e.smtp.Mails()); n != 3 {
		t.Fatalf("%d mails after another check", n)
	}

	// It ends: one more mail, to the addresses the first reached.
	e.pass(time.Minute)
	e.status(nil, e.allReady())
	e.round()
	sent = e.sent()
	if got := sent["Ended: A part is not ready: chino-api"]; !slices.Equal(got, everyone) {
		t.Fatalf("end sent = %v", sent)
	}
	var endText string
	for _, m := range e.smtp.Mails() {
		if s, _, txt := readMail(t, m); strings.HasPrefix(s, "Ended:") {
			endText = txt
		}
	}
	if endText != "chino-api is ready again.\n\nIt started on 20 November 2026, 12:00 UTC and ended on 20 November 2026, 12:02 UTC.\n\n"+
		"You get this mail because you are an admin of zaentrum.example.org, or your address is in its alert settings.\n" {
		t.Errorf("end text = %q", endText)
	}
	// Once the end mail is done, the addresses go and their number stays.
	e.alerts.mu.Lock()
	mailRow := string(e.alerts.rows[0].Mail)
	due := e.alerts.rows[0].MailDue
	e.alerts.mu.Unlock()
	if strings.Contains(mailRow, "@") || due != nil {
		t.Errorf("kept after the end = %s, due %v", mailRow, due)
	}
	if doc := e.list(); doc.Alerts[0].Mail.Message != "sent to 3 addresses" {
		t.Errorf("mail = %+v", doc.Alerts[0].Mail)
	}
}

// An alert that comes and goes is mailed when it starts at most once in 24
// hours; one that starts again sooner is in the list, and neither it nor its
// end is mailed.
func TestRC8AnAlertThatFlapsIsMailedOnceADay(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	flap := func() {
		e.status(nil, e.notReady(time.Hour))
		e.round()
		e.pass(time.Minute)
		e.status(nil, e.allReady())
		e.round()
		e.pass(time.Minute)
	}
	flap()
	if n := len(e.smtp.Mails()); n != 6 {
		t.Fatalf("first: %d mails", n)
	}
	flap()
	if n := len(e.smtp.Mails()); n != 6 {
		t.Fatalf("again within a day: %d mails", n)
	}
	doc := e.list()
	if len(doc.Alerts) != 2 || doc.Alerts[0].Mail.State != "sent-recently" || doc.Alerts[0].Mail.Message != "not sent: one was sent less than a day ago" {
		t.Errorf("alerts = %+v", doc.Alerts)
	}
	if !strings.Contains(logs.String(), "mail: an alert was not sent: one was sent less than a day ago") {
		t.Errorf("log = %s", logs)
	}
	// The 24 hours count from when the server first took the last start's.
	e.pass(24*time.Hour - 5*time.Minute)
	flap()
	if n := len(e.smtp.Mails()); n != 6 {
		t.Fatalf("a day less a minute: %d mails", n)
	}
	flap()
	if n := len(e.smtp.Mails()); n != 12 {
		t.Fatalf("after a day: %d mails", n)
	}
}

// Two portal-apis that check the same status raise one alert, and every
// address gets one start mail and one end mail.
func TestRC8TwoReplicasRaiseOneAlertAndMailItOnce(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.notReady(time.Hour))
	// Two portal-apis with the same settings and one table.
	a := e.api
	other := &API{reg: a.reg, addons: a.addons, notices: a.notices, cfg: a.cfg, op: a.op, people: a.people, alerts: a.alerts, now: a.now}
	other.alertWatch.kick = make(chan struct{}, 1)
	both := func() {
		var wg sync.WaitGroup
		for _, r := range []*API{a, other} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 3; i++ {
					r.checkAlerts(context.Background())
					r.mailAlerts(context.Background())
				}
			}()
		}
		wg.Wait()
	}
	both()
	if doc := e.list(); len(doc.Alerts) != 1 {
		t.Fatalf("alerts = %d", len(doc.Alerts))
	}
	if got := e.sent()["A part is not ready: chino-api"]; !slices.Equal(got, everyone) {
		t.Fatalf("start mails = %v", got)
	}
	e.pass(time.Minute)
	e.status(nil, e.allReady())
	both()
	if got := e.sent()["Ended: A part is not ready: chino-api"]; !slices.Equal(got, everyone) {
		t.Fatalf("end mails = %v", got)
	}
	if n := len(e.smtp.Mails()); n != 6 {
		t.Errorf("%d mails, want 6", n)
	}
}

func TestRC8NoMailWhenMailIsNotSetUpOffOrNobodyHasAnAddress(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(e *alertEnv)
		spec    map[string]any
		state   string
		message string
	}{
		{"alert mail off", nil, map[string]any{"mail": false}, "off", "not sent: alert mail is off"},
		{"not set up", func(e *alertEnv) {
			obj := e.kube.Object("zaentrums", "zaentrum")
			delete(obj["spec"].(map[string]any), "mail")
			e.kube.Put("zaentrums", obj)
		}, nil, "not-set-up", "not sent: mail is not set up"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newAlertEnv(t, mailtest.Options{})
			e.status(c.spec, e.notReady(time.Hour))
			if c.prepare != nil {
				c.prepare(e)
			}
			e.round()
			// Not later either: mail that comes back mails no alert that
			// started without it, nor its end.
			e.mailEnv.ready(zmail.None)
			e.status(nil, e.notReady(time.Hour))
			e.pass(10 * time.Minute)
			e.round()
			e.status(nil, e.allReady())
			e.round()
			if n := len(e.smtp.Mails()); n != 0 {
				t.Errorf("%d mails", n)
			}
			if m := e.list().Alerts[0].Mail; m.State != c.state || m.Message != c.message {
				t.Errorf("mail = %+v", m)
			}
		})
	}

	// Nobody has an address: an external identity provider, and no further
	// address.
	e := newAlertEnv(t, mailtest.Options{})
	e.api.people = nil
	e.status(nil, e.notReady(time.Hour))
	e.setFurther([]string{"noc@zaentrum.local"})
	e.round()
	if m := e.list().Alerts[0].Mail; m.State != "no-address" || m.Message != "not sent: nobody has an address" || len(e.smtp.Mails()) != 0 {
		t.Errorf("mail = %+v", m)
	}
}

func TestRC8AMailTheServerRefusesIsTriedThreeTimes(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{Replies: map[string]string{".": "451 4.3.0 try again later"}})
	logs := captureLog(t)
	e.status(nil, e.notReady(time.Hour))
	e.round()
	m := e.list().Alerts[0].Mail
	if m.State != "sending" || m.Message != "not sent yet: tried again within 5 minutes" {
		t.Errorf("first try = %+v", m)
	}
	if !strings.Contains(logs.String(), "mail: an alert was refused (answered); it is tried again in 5 minutes") {
		t.Errorf("log = %s", logs)
	}
	tries := func() int {
		return len(e.smtp.Mails()) + strings.Count(logs.String(), "was refused") + strings.Count(logs.String(), "was given up")
	}
	before := tries()
	// Not before 5 minutes.
	e.pass(4 * time.Minute)
	e.round()
	if tries() != before {
		t.Errorf("tried again within 5 minutes")
	}
	e.pass(time.Minute)
	e.round()
	e.pass(5 * time.Minute)
	e.round()
	if n := strings.Count(logs.String(), "mail: an alert was given up after 3 tries (answered)"); n != 3 {
		t.Errorf("given up %d times: %s", n, logs)
	}
	m = e.list().Alerts[0].Mail
	if m.State != "failed" || m.Reason == nil || m.Reason.Error != "mail_server_answered" ||
		m.Message != "could not be sent: The mail server answered: 4.3.0 try again later" {
		t.Errorf("given up = %+v", m)
	}
	// Nothing more is tried, and it ending sends no end mail to an address
	// the start never reached.
	e.pass(time.Hour)
	e.status(nil, e.allReady())
	e.round()
	if strings.Count(logs.String(), "was refused")+strings.Count(logs.String(), "was given up") != 9 {
		t.Errorf("tried again: %s", logs)
	}
}

func TestRC8AnAlertThatEndsBeforeItsMailWentSendsNeither(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.notReady(time.Hour))
	e.api.checkAlerts(context.Background())
	e.pass(time.Minute)
	e.status(nil, e.allReady())
	e.api.checkAlerts(context.Background())
	e.api.mailAlerts(context.Background())
	if n := len(e.smtp.Mails()); n != 0 {
		t.Errorf("%d mails", n)
	}
	if m := e.list().Alerts[0].Mail; m.State != "ended-before-mail" || m.Message != "not sent: it ended before its mail went" {
		t.Errorf("mail = %+v", m)
	}

	// Mail set up and not ready yet: held back and tried again; an address
	// the start mail has not reached when the alert ends gets neither.
	e = newAlertEnv(t, mailtest.Options{})
	e.api.cfg.MailSecret = "zaentrum-mail-older"
	e.status(nil, e.notReady(time.Hour))
	e.round()
	if m := e.list().Alerts[0].Mail; m.State != "sending" || len(e.smtp.Mails()) != 0 {
		t.Errorf("held back = %+v", m)
	}
	e.pass(time.Minute)
	e.status(nil, e.allReady())
	e.round()
	e.pass(time.Hour)
	e.api.cfg.MailSecret = "zaentrum-mail-kept1"
	e.round()
	if n := len(e.smtp.Mails()); n != 0 {
		t.Errorf("%d mails", n)
	}
	if m := e.list().Alerts[0].Mail; m.State != "ended-before-mail" {
		t.Errorf("mail = %+v", m)
	}
}

func TestRC8TheFurtherAddressesGetItWhereTheAdminsCannotBeRead(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	broken := true
	e.interceptUsers(func(w http.ResponseWriter, r *http.Request) bool {
		if broken {
			http.Error(w, "down", http.StatusBadGateway)
			return true
		}
		return false
	})
	e.status(nil, e.notReady(time.Hour))
	e.round()
	if got := e.sent()["A part is not ready: chino-api"]; !slices.Equal(got, []string{"LEA@example.org", "ops@example.org"}) {
		t.Fatalf("sent = %v", got)
	}
	if m := e.list().Alerts[0].Mail; m.Message != "sent to 2 addresses" {
		t.Errorf("mail = %+v", m)
	}
	if !strings.Contains(logs.String(), "mail: the admins could not be read, so an alert went to the further addresses alone") {
		t.Errorf("log = %s", logs)
	}
	// The admins' are tried again.
	broken = false
	e.pass(5 * time.Minute)
	e.round()
	// Lea's address is one address, whoever named it: she is not mailed
	// twice.
	if got := e.sent()["A part is not ready: chino-api"]; !slices.Equal(got, []string{"LEA@example.org", "ops@example.org", "owner@example.org"}) {
		t.Fatalf("sent = %v", got)
	}
}

func TestRC8ThePlatformIsWatchedOnlyOnceItIsAnHourOldAndRunByTheOperator(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	e.status(nil, e.notReady(time.Hour))
	obj := e.kube.Object("zaentrums", "zaentrum")
	obj["metadata"].(map[string]any)["creationTimestamp"] = e.clock().Add(-59 * time.Minute).Format(time.RFC3339)
	e.kube.Put("zaentrums", obj)
	e.round()
	e.round()
	if doc := e.list(); len(doc.Alerts) != 0 {
		t.Fatalf("a resource younger than 1 hour raised %d", len(doc.Alerts))
	}
	if n := strings.Count(logs.String(), "alerts: the resource is younger than 1 hour, so no alert is raised yet"); n != 1 {
		t.Errorf("said %d times", n)
	}
	e.pass(time.Minute)
	e.round()
	if doc := e.list(); len(doc.Alerts) != 1 {
		t.Fatalf("an hour old: %d", len(doc.Alerts))
	}

	e.kube.Remove("zaentrums", "zaentrum")
	e.round()
	e.round()
	if n := strings.Count(logs.String(), "alerts: the platform is not run by the operator, so no alert is raised"); n != 1 {
		t.Errorf("said %d times", n)
	}
	rec := e.do(adminPortal, http.MethodGet, "/api/portal/alerts", nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"available":false,"reason":"no-operator"}` {
		t.Errorf("GET = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(adminPortal, http.MethodPatch, "/api/portal/alerts/settings", map[string]any{"partNotReadyMinutes": 5}); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "alerts_not_run_by_operator") {
		t.Errorf("PATCH = %d %s", rec.Code, rec.Body)
	}
}

// Under an operator older than spec.alerts, no part is watched, and the
// alerts page says to update it.
func TestRC8UnderAnOlderOperatorAPartIsNotWatched(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.kube.Unknown = func(_ string, obj map[string]any) []string {
		if spec, _ := obj["spec"].(map[string]any); spec != nil && spec["alerts"] != nil {
			return []string{"spec.alerts"}
		}
		return nil
	}
	e.status(nil, e.notReady(time.Hour))
	e.round()
	doc := e.list()
	if len(doc.Alerts) != 0 || doc.Watched[0].Now.State != "operator-older" ||
		doc.Watched[0].Now.Message != "not watched: update the operator, which says since when a part is not ready" {
		t.Errorf("doc = %+v", doc)
	}
	rec := e.do(adminPortal, http.MethodPatch, "/api/portal/alerts/settings", map[string]any{"partNotReadyMinutes": 5})
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "alerts_settings_unknown") ||
		!strings.Contains(rec.Body.String(), "The cluster does not know alert settings. Update the operator, which brings them.") {
		t.Errorf("PATCH = %d %s", rec.Code, rec.Body)
	}
}

func TestRC8TheThresholdsAreCheckedAndWritten(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	e.status(map[string]any{"certificateDays": 30}, e.allReady())
	for body, want := range map[string]string{
		`{"partNotReadyMinutes": 0}`:    "A number from 1 to 1440.",
		`{"volumeFullPercent": 100}`:    "A number from 50 to 99.",
		`{"certificateDays": 1.5}`:      "A number from 1 to 90.",
		`{"backupAgeDays": "2"}`:        "A number from 1 to 30.",
		`{"mail": "yes"}`:               "mail has a value of the wrong kind.",
		`{"volumeFullPercent": 49}`:     "A number from 50 to 99.",
		`{"backupAgeDays": 31}`:         "A number from 1 to 30.",
		`{"partNotReadyMinutes": 1441}`: "A number from 1 to 1440.",
		`{"certificateDays": 91}`:       "A number from 1 to 90.",
	} {
		rec := e.do(adminPortal, http.MethodPatch, "/api/portal/alerts/settings", body)
		var got refusal
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if rec.Code != http.StatusBadRequest || got.Message != want {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	gen := e.kube.Generation("zaentrums", "zaentrum")
	rec := e.do(adminPortal, http.MethodPatch, "/api/portal/alerts/settings",
		`{"partNotReadyMinutes": 1440, "volumeFullPercent": 50, "backupAgeDays": 30, "mail": false}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fmt.Sprintf(`"generation":%d`, gen+1)) {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	spec := e.kube.Object("zaentrums", "zaentrum")["spec"].(map[string]any)["alerts"].(map[string]any)
	if fmt.Sprint(spec) != "map[backupAgeDays:30 certificateDays:30 mail:false partNotReadyMinutes:1440 volumeFullPercent:50]" {
		t.Errorf("spec.alerts = %v", spec)
	}
	if !strings.Contains(logs.String(), "alerts: admin saved the alert settings") {
		t.Errorf("log = %s", logs)
	}
	if w := e.list().Watched; w[0].Setting.Value != 1440 || w[1].Setting.Value != 50 || w[2].Setting.Value != 30 || w[3].Setting.Value != 30 {
		t.Errorf("watched = %+v", w)
	}
}

// The tries of a mail that the server refused are each claimed: a try that a
// portal-api left when it stopped is made again by another once its claim
// ran out, and an address it sent to is not mailed again.
func TestRC8ATryAPortalAPILeftIsMadeAgainByAnother(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.notReady(time.Hour))
	e.api.checkAlerts(context.Background())
	// The first claims a try and stops before it sends.
	id := e.alerts.rows[0].ID
	env := &alertMailEnv{}
	e.api.loadMailState(context.Background(), env)
	e.api.loadAdmins(context.Background(), env)
	var claimed string
	if _, err := e.alerts.UpdateAlertMail(context.Background(), id, false, func(al store.Alert) store.AlertMailWrite {
		m := readAlertMail(al.Mail)
		m.step(al, env, false, e.clock())
		s := m.claim(al, e.clock())
		if s == nil {
			t.Fatal("nothing claimed")
		}
		claimed = s.address
		return m.write(al, e.clock(), nil)
	}); err != nil {
		t.Fatal(err)
	}
	// Another sends to the rest at once, and to that one once the claim ran
	// out — not before.
	e.api.mailAlerts(context.Background())
	rest := slices.DeleteFunc(slices.Clone(everyone), func(s string) bool { return s == claimed })
	if got := e.sent()["A part is not ready: chino-api"]; !slices.Equal(got, rest) {
		t.Fatalf("sent = %v, claimed %s", got, claimed)
	}
	e.pass(alertMailClaim - time.Second)
	e.api.mailAlerts(context.Background())
	if got := e.sent()["A part is not ready: chino-api"]; !slices.Equal(got, rest) {
		t.Fatalf("before the claim ran out: %v", got)
	}
	e.pass(time.Second)
	e.pass(alertMailClaim)
	e.api.mailAlerts(context.Background())
	if got := e.sent()["A part is not ready: chino-api"]; !slices.Equal(got, everyone) {
		t.Fatalf("sent = %v", got)
	}
}

// The mails' words: the time in UTC, and a value a mail carries cut as the
// title is.
func TestRC8TheAlertMailsWords(t *testing.T) {
	start := zmail.AlertMail(zmail.AlertStart{To: "ops@example.org", Title: "The certificate ends in 3 days", Text: "The platform's certificate ends on 1 March 2027, 00:00 UTC.",
		Link: "https://zaentrum.example.org/portal/alerts", Host: "zaentrum.example.org"})
	if start.Kind != "alert" || start.Subject != "The certificate ends in 3 days" || !strings.Contains(start.Text, "See it: https://zaentrum.example.org/portal/alerts\n\n") {
		t.Errorf("start = %+v", start)
	}
	end := zmail.AlertEndMail(zmail.AlertEnd{To: "ops@example.org", Title: "The certificate ends in 3 days", Text: "The certificate now ends on 1 March 2027, 00:00 UTC.",
		Host: "zaentrum.example.org", Started: time.Date(2026, 11, 15, 14, 2, 0, 0, time.FixedZone("CET", 3600)), Ended: time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)})
	if end.Kind != "alert's end" || end.Subject != "Ended: The certificate ends in 3 days" ||
		!strings.Contains(end.Text, "It started on 15 November 2026, 13:02 UTC and ended on 16 November 2026, 08:00 UTC.") {
		t.Errorf("end = %+v", end)
	}
	if withArticle(end.Kind) != "an alert's end" || withArticle(start.Kind) != "an alert" {
		t.Errorf("articles")
	}
}

// ─── the review's fixes ──────────────────────────────────────────────────────

// claimStart claims, as a portal-api would, the first start mail that is
// due, and answers it.
func (e *alertEnv) claimStart(id string) (*alertSend, *alertMailEnv) {
	e.t.Helper()
	env := &alertMailEnv{}
	e.api.loadMailState(context.Background(), env)
	e.api.loadAdmins(context.Background(), env)
	var send *alertSend
	if _, err := e.alerts.UpdateAlertMail(context.Background(), id, false, func(al store.Alert) store.AlertMailWrite {
		m := readAlertMail(al.Mail)
		m.step(al, env, false, e.clock())
		send = m.claim(al, e.clock())
		return m.write(al, e.clock(), nil)
	}); err != nil || send == nil {
		e.t.Fatalf("claim = %+v, %v", send, err)
	}
	return send, env
}

// A start mail one portal-api is sending as the alert ends is not dropped by
// another: once the server took it, its address gets the end mail too, and
// the column says it was sent.
func TestRC8AStartBeingSentAsTheAlertEndsGetsItsEndMail(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.notReady(time.Hour))
	a := e.api
	other := &API{reg: a.reg, addons: a.addons, notices: a.notices, cfg: a.cfg, op: a.op, people: a.people, alerts: a.alerts, now: a.now}
	other.alertWatch.kick = make(chan struct{}, 1)
	a.checkAlerts(context.Background())
	id := e.alerts.rows[0].ID
	// The first claims a start, and sends it while the alert ends and the
	// other portal-api looks at its mail.
	send, env := e.claimStart(id)
	e.pass(time.Minute)
	e.status(nil, e.allReady())
	other.checkAlerts(context.Background())
	other.mailAlerts(context.Background())
	if n := len(e.smtp.Mails()); n != 0 {
		t.Fatalf("%d mails while the first one sends", n)
	}
	if !a.sendAndRecord(context.Background(), env, id, send) {
		t.Fatal("not recorded")
	}
	other.mailAlerts(context.Background())
	sent := e.sent()
	if got := sent["A part is not ready: chino-api"]; !slices.Equal(got, []string{send.address}) {
		t.Errorf("start = %v, want %s alone", got, send.address)
	}
	if got := sent["Ended: A part is not ready: chino-api"]; !slices.Equal(got, []string{send.address}) {
		t.Errorf("end = %v, want %s alone", got, send.address)
	}
	if m := e.list().Alerts[0].Mail; m.State != "sent" || m.Message != "sent to 1 address" {
		t.Errorf("mail = %+v", m)
	}
}

// The mail page lists whom alert mail goes to, and the alert mail goes to
// those addresses and no other: enabled admins with an address that is one
// and no placeholder, then the further addresses, each address once.
func TestRC8TheMailPageAndTheAlertMailAgreeOnWhomItGoesTo(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.kc.Add(kctest.Seed{Username: "ida", FirstName: "Ida", Email: "not an address", Roles: []string{kctest.AdminRole}})
	e.status(nil, e.notReady(time.Hour))
	e.setFurther([]string{"ops@example.org", "LEA@example.org", "noc@zaentrum.local", "no address", "OPS@example.org"})
	doc := e.getMail()
	var listed []string
	names := map[string]string{}
	for _, adm := range doc.Recipients.Admins {
		names[adm.Name] = adm.Address
		if adm.Address != "" {
			listed = append(listed, adm.Address)
		}
	}
	listed = append(listed, doc.Recipients.Further...)
	sort.Strings(listed)
	if _, ok := names["Ben"]; ok || names["Ida"] != "" || names["Max"] != "" || !slices.Equal(doc.Recipients.Further, []string{"ops@example.org"}) {
		t.Errorf("recipients = %+v", doc.Recipients)
	}
	e.round()
	if got := e.sent()["A part is not ready: chino-api"]; !slices.Equal(got, listed) || !slices.Equal(listed, everyone) {
		t.Errorf("mailed %v, listed %v", got, listed)
	}
}

// What is decided of a start's mail is decided as the check writes it: alert
// mail switched on before the mail loop came to it mails it no more.
func TestRC8TheMailIsDecidedWhenTheCheckWritesTheStart(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(map[string]any{"mail": false}, e.notReady(time.Hour))
	e.api.checkAlerts(context.Background())
	e.status(nil, e.notReady(time.Hour))
	e.api.mailAlerts(context.Background())
	if n := len(e.smtp.Mails()); n != 0 {
		t.Errorf("%d mails", n)
	}
	if m := e.list().Alerts[0].Mail; m.State != "off" {
		t.Errorf("mail = %+v", m)
	}
}

// A check reads the status once it holds the lock: one read before another
// portal-api's check cannot undo that check.
func TestRC8TheStatusIsReadOnceTheCheckHoldsItsLock(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.notReady(time.Hour))
	arrived, release := make(chan struct{}), make(chan struct{})
	e.alerts.beforeLock = func() {
		close(arrived)
		<-release
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.checkAlerts(context.Background())
	}()
	<-arrived
	// Meanwhile the part is ready again.
	e.status(nil, e.allReady())
	e.alerts.beforeLock = nil
	close(release)
	<-done
	if doc := e.list(); len(doc.Alerts) != 0 {
		t.Errorf("a check started %+v from the status it would have read before the lock", doc.Alerts)
	}
}

// Where no check has run for 5 minutes, the log says so, once.
func TestRC8NoCheckForFiveMinutesIsSaidOnce(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	e.status(nil, e.allReady())
	e.api.checkAlerts(context.Background())
	e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
		return http.StatusServiceUnavailable, "unavailable", c.Method == http.MethodGet
	}
	for i := 0; i < 7; i++ {
		e.pass(time.Minute)
		e.api.checkAlerts(context.Background())
	}
	if n := strings.Count(logs.String(), "alerts: no check has run for 5 minutes; the last stopped at: "); n != 1 {
		t.Errorf("said %d times: %s", n, logs)
	}
	e.kube.Fail = nil
	e.pass(time.Minute)
	e.api.checkAlerts(context.Background())
	e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
		return http.StatusServiceUnavailable, "unavailable", c.Method == http.MethodGet
	}
	for i := 0; i < 6; i++ {
		e.pass(time.Minute)
		e.api.checkAlerts(context.Background())
	}
	if n := strings.Count(logs.String(), "alerts: no check has run for 5 minutes"); n != 2 {
		t.Errorf("said %d times after a check ran again", n)
	}

	// The alerts kept are answered while the cluster cannot be read, and
	// what is watched says the status cannot be read.
	rec := e.do(adminPortal, http.MethodGet, "/api/portal/alerts", nil)
	doc := decodeAs[alertsDoc](t, rec)
	if rec.Code != http.StatusOK || !doc.Available || len(doc.Watched) != 5 || doc.Watched[0].Now.State != "status-unreadable" || doc.Watched[0].Setting != nil {
		t.Errorf("GET = %d %+v", rec.Code, doc)
	}
}

// Every admin's page and bell ask each minute: that the cluster can't be read
// is in the log once while it is so, and again after it could be read.
func TestRC9ARouteSaysOnceThatTheClusterCannotBeRead(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	e.status(nil, e.allReady())
	said := func(want int, when string) {
		t.Helper()
		if n := strings.Count(logs.String(), "alerts: the platform's resource could not be read: "); n != want {
			t.Errorf("%s: said %d times, not %d: %s", when, n, want, logs)
		}
	}
	for outage := 1; outage <= 2; outage++ {
		e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
			return http.StatusServiceUnavailable, "unavailable", c.Method == http.MethodGet
		}
		for i := 0; i < 3; i++ {
			e.list()
			if rec := e.do(adminPortal, http.MethodPatch, "/api/portal/alerts/settings", map[string]any{"volumeFullPercent": 80}); rec.Code < 500 {
				t.Fatalf("PATCH = %d", rec.Code)
			}
		}
		said(outage, "while it lasts")
		e.kube.Fail = nil
		e.list()
	}

	// A request whose caller has gone says nothing of the cluster.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	e.api.alertWatch.routeRead(gone, context.Canceled)
	said(2, "after a caller who has gone")
}

// A check runs each minute: that it could not read the cluster is in the log
// once while it is so, whatever the cluster's words, and again after a check
// could read it.
func TestRC8ACheckSaysOnceThatTheClusterCannotBeRead(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	e.status(nil, e.allReady())
	line := "alerts: the platform's resource could not be read, so no alert starts or ends: "
	for outage := 1; outage <= 2; outage++ {
		for _, code := range []int{http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusInternalServerError, http.StatusServiceUnavailable} {
			e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
				return code, "unavailable", c.Method == http.MethodGet
			}
			e.pass(time.Minute)
			e.api.checkAlerts(context.Background())
			// What a route could not read is said by its own line.
			e.list()
		}
		if n := strings.Count(logs.String(), line); n != outage {
			t.Errorf("outage %d: said %d times: %s", outage, n, logs)
		}
		e.kube.Fail = nil
		e.pass(time.Minute)
		e.api.checkAlerts(context.Background())
	}

	// A check that ends as portal-api stops says nothing of the cluster.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	e.api.alertWatch.checkRead(gone, context.Canceled)
	if n := strings.Count(logs.String(), line); n != 2 {
		t.Errorf("said %d times after portal-api stopped", n)
	}
}

// The log's words for a cluster that gives no answer hold no address, neither
// the route's nor the check's.
func TestRC9TheLogHasNoAddressOfTheCluster(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	logs := captureLog(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	at := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	e.api.op = operator.New(k8s.NewAt(closed.URL, "zaentrum", "token", nil), e.api.cfg)
	e.list()
	for i := 0; i < 6; i++ {
		e.pass(time.Minute)
		e.api.checkAlerts(context.Background())
	}
	for _, line := range []string{
		"alerts: the platform's resource could not be read: connection refused",
		"so no alert starts or ends: connection refused",
		"alerts: no check has run for 5 minutes; the last stopped at: connection refused",
	} {
		if !strings.Contains(logs.String(), line) {
			t.Errorf("not said: %s", line)
		}
	}
	if strings.Contains(logs.String(), at) || strings.Contains(logs.String(), "127.0.0.1") {
		t.Errorf("an address in the log: %s", logs)
	}

	for want, err := range map[string]error{
		"no answer in time":                &url.Error{Op: "Get", URL: "https://192.0.2.1/apis", Err: context.DeadlineExceeded},
		"no answer":                        &url.Error{Op: "Get", URL: "https://192.0.2.1/apis", Err: errors.New("certificate is valid for 192.0.2.2")},
		"connection reset by peer":         &net.OpError{Op: "read", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1)}, Err: syscall.ECONNRESET},
		"k8s 503 Unavailable: unavailable": &k8s.APIError{Code: 503, Reason: "Unavailable", Message: "unavailable"},
	} {
		if got := clusterWords(fmt.Errorf("read: %w", err)); !strings.HasSuffix(got, want) || strings.Contains(got, "192.0.2") {
			t.Errorf("%v = %q, not %q", err, got, want)
		}
	}
}

// Where the dry run that tells what the operator says is refused, a part long
// not ready raises no alert, and what is watched says that it isn't known.
func TestRC9WhatCouldNotBeLearnedIsSaid(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.notReady(time.Hour))
	e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
		return http.StatusForbidden, "forbidden", c.Method == http.MethodPatch
	}
	for i := 0; i < 3; i++ {
		e.round()
		e.pass(time.Minute)
	}
	doc := e.list()
	if now := doc.Watched[0].Now; len(doc.Alerts) != 0 || now.State != "not-learned" || !strings.HasSuffix(now.Message, "could not be learned") {
		t.Errorf("%d alerts, now %+v", len(doc.Alerts), now)
	}
}

// What the server took is written even where the portal-api stops right
// after.
func TestRC8WhatBecameOfAMailIsWrittenAsPortalAPIStops(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.notReady(time.Hour))
	e.api.checkAlerts(context.Background())
	id := e.alerts.rows[0].ID
	send, env := e.claimStart(id)
	ctx, cancel := context.WithCancel(context.Background())
	clock := e.api.now
	e.api.now = func() time.Time { cancel(); return clock() } // it stops once the mail went
	e.api.sendAndRecord(ctx, env, id, send)
	e.api.now = clock
	if len(e.smtp.Mails()) != 1 {
		t.Fatalf("%d mails", len(e.smtp.Mails()))
	}
	m := readAlertMail(e.alerts.rows[0].Mail)
	i := slices.IndexFunc(m.To, func(d alertDelivery) bool { return d.Address == send.address })
	if i < 0 || m.To[i].Start.State != trySent || e.alerts.rows[0].MailedAt == nil {
		t.Errorf("kept = %+v", m.To)
	}
}

// The server's own words keep no address once the addresses go.
func TestRC8TheServersWordsKeepNoAddressOnceTheAddressesGo(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{Replies: map[string]string{".": "554 5.7.1 <ops@example.org> rejected"}})
	e.status(nil, e.notReady(time.Hour))
	for i := 0; i < 3; i++ {
		e.round()
		e.pass(5 * time.Minute)
	}
	if m := e.list().Alerts[0].Mail; m.State != "failed" || !strings.Contains(m.Message, "<ops@example.org>") {
		t.Fatalf("while kept = %+v", m)
	}
	e.status(nil, e.allReady())
	e.round()
	m := e.list().Alerts[0].Mail
	if m.Message != "could not be sent: The mail server answered: 5.7.1 <an address> rejected" || m.Reason == nil ||
		fmt.Sprint(m.Reason.Values["words"]) != "5.7.1 <an address> rejected" {
		t.Errorf("after = %+v", m)
	}
	e.alerts.mu.Lock()
	row := string(e.alerts.rows[0].Mail)
	e.alerts.mu.Unlock()
	if strings.Contains(row, "@") {
		t.Errorf("kept = %s", row)
	}
}

// A disk's alert that ended into another's sends no end mail; the other
// goes on.
func TestRC8AVolumeAlertThatEndsIntoAnotherSendsNoEndMail(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	volumes := func(backupsFS string) map[string]any {
		at := e.clock().Add(-time.Minute).Format(time.RFC3339)
		return map[string]any{"storage": map[string]any{"volumes": []any{
			map[string]any{"name": "media", "claim": "media", "sizeBytes": 1000, "freeBytes": 40, "filesystem": "n1:a", "measuredAt": at},
			map[string]any{"name": "backups", "claim": "backups", "sizeBytes": 1000, "freeBytes": 40, "filesystem": backupsFS, "measuredAt": at},
		}}}
	}
	e.status(nil, volumes("n1:b"))
	e.round()
	if n := len(e.smtp.Mails()); n != 6 {
		t.Fatalf("%d start mails, want 3 for each of two alerts", n)
	}
	e.pass(time.Minute)
	e.status(nil, volumes("n1:a"))
	e.round()
	e.pass(10 * time.Minute)
	e.round()
	if n := len(e.smtp.Mails()); n != 6 {
		t.Errorf("%d mails: a merged alert's end was mailed", n)
	}
	doc := e.list()
	var merged, survivor *alertView
	for i := range doc.Alerts {
		switch doc.Alerts[i].About {
		case "backups":
			merged = &doc.Alerts[i]
		case "media":
			survivor = &doc.Alerts[i]
		}
	}
	if merged == nil || merged.EndedAt == nil || survivor == nil || survivor.EndedAt != nil ||
		survivor.Title != "A volume is almost full: library and backups" || merged.Mail.Message != "sent to 3 addresses" {
		t.Errorf("alerts = %+v", doc.Alerts)
	}
	e.alerts.mu.Lock()
	defer e.alerts.mu.Unlock()
	for _, a := range e.alerts.rows {
		if a.About == "backups" && a.EndText != "backups are on one disk with library; one alert watches it now." {
			t.Errorf("end = %q", a.EndText)
		}
	}
}

// The same through the status as the operator writes it: an operator that
// runs from latest, chino-api's alert active, the part stopped, nothing else
// not ready.
func TestRC8AStoppedPartEndsUnderAnOperatorFromLatest(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	controller := map[string]any{"image": "registry.example.org/zaentrum-operator:latest", "version": "latest"}
	st := e.notReady(time.Hour)
	st["controller"] = controller
	e.status(nil, st)
	e.round()
	e.pass(time.Minute)
	e.status(nil, map[string]any{"controller": controller, "components": []any{
		map[string]any{"name": "chino-api", "ready": false}, map[string]any{"name": "katalog-manager", "ready": true},
	}})
	e.round()
	if doc := e.list(); len(doc.Alerts) != 1 || doc.Alerts[0].EndedAt == nil {
		t.Fatalf("alerts = %+v", doc.Alerts)
	}
	e.alerts.mu.Lock()
	end := e.alerts.rows[0].EndText
	e.alerts.mu.Unlock()
	if end != "chino-api was stopped, so it is not watched now." {
		t.Errorf("end = %q", end)
	}
}
