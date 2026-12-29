package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// ─── alerts ──────────────────────────────────────────────────────────────────
//
// portal-api reads the status of the platform's resource every 60 seconds,
// as itself, and starts and ends the platform's five alerts by the rules of
// package alerts; it keeps them in a table of its own for 90 days after they
// ended, and mails them (alertmail.go). A check writes every start and every
// end before any mail is sent, and the mails go on a loop of their own, so a
// mail server that does not answer delays no alert, and a check that fails
// stops no later one. The sixth, an automation stopped, is read from the run
// log at the same check, with the operator or without (automationstopped.go).
//
//	GET   /alerts               admin   the alerts of the last 90 days, what is watched, and how many are unseen
//	PATCH /alerts/settings      admin   writes spec.alerts
//	POST  /alerts/{id}/read     admin   one alert, seen by the admin who asks
//	POST  /alerts/read-all      admin   every alert, seen by the admin who asks
//
// Where portal-api runs more than once, one checks at a time, and the write
// that starts or ends an alert decides which sends its mail (package store).

// alertStore is where the alerts are kept. *store.Store implements it; tests
// substitute an in-memory one.
type alertStore interface {
	CheckAlerts(ctx context.Context, decide func(store.AlertCheck) (store.AlertWrites, error)) (store.AlertWritten, bool, error)
	AlertsMailDue(ctx context.Context, now time.Time, limit int) ([]store.Alert, error)
	UpdateAlertMail(ctx context.Context, id string, wait bool, fn func(store.Alert) store.AlertMailWrite) (bool, error)
	AlertMailedSince(ctx context.Context, kind, about, except string, since time.Time) (bool, error)
	Alerts(ctx context.Context, sub string, since time.Time, limit int) ([]store.Alert, bool, error)
	UnseenAlerts(ctx context.Context, sub string, since time.Time, kind string) (int, error)
	SeeAlert(ctx context.Context, sub, id string, at time.Time) error
	SeeAllAlerts(ctx context.Context, sub string, at time.Time) (int, error)
	SweepAlerts(ctx context.Context, cutoff time.Time) (int, error)
}

const (
	// alertsListed is how many alerts that ended the list holds.
	alertsListed = 500
	// alertsInBell is how long an alert that ended stays in the bell.
	alertsInBell = 7 * 24 * time.Hour
	// alertSweepEvery is how often the alerts past their keeping go.
	alertSweepEvery = time.Hour
	// alertMailEvery is how often the mails are looked at between checks.
	alertMailEvery = 30 * time.Second
	// alertsLearned is how long what was learned of the operator holds.
	alertsLearned = 10 * time.Minute
	// alertCheckReads bounds what a check reads of the cluster while it
	// holds its transaction.
	alertCheckReads = 30 * time.Second
	// alertStale is how long without a check before it is said.
	alertStale = 5 * time.Minute
)

// alertWatch is what the alerts' loop keeps between checks: the log line
// said once while it is so, and what was learned of the operator.
type alertWatch struct {
	mu   sync.Mutex
	said string
	// lastRun is when a check last ran, or found another portal-api
	// checking, or found none needed; stale that it was said that none has
	// run for alertStale.
	lastRun time.Time
	stale   bool
	learned struct {
		resource string
		at       time.Time
		known    bool
	}
	kick chan struct{}
	// unread is that it was said that a route could not read the resource,
	// checkUnread that it was said of a check.
	unread, checkUnread bool
}

// routeRead notes how a route's read of the platform's resource went: the
// page and the bell of every admin ask each minute.
func (w *alertWatch) routeRead(ctx context.Context, err error) {
	w.read(ctx, err, &w.unread, "alerts: the platform's resource could not be read")
}

// checkRead notes how a check's read of it went: one runs each minute.
func (w *alertWatch) checkRead(ctx context.Context, err error) {
	w.read(ctx, err, &w.checkUnread, "alerts: the platform's resource could not be read, so no alert starts or ends")
}

// read says that the platform's resource could not be read once while it is
// so, whatever the cluster's words; said is whether it was.
func (w *alertWatch) read(ctx context.Context, err error, said *bool, line string) {
	if ctx.Err() != nil {
		// Whoever asked is gone: that says nothing of the cluster.
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	failed := err != nil && !errors.Is(err, operator.ErrNoResource)
	if failed && !*said {
		log.Printf("%s: %s", line, clusterWords(err))
	}
	*said = failed
}

// clusterWords are the words of a failed read for the log, without the
// cluster's address, which a call that got no answer names.
func clusterWords(err error) string {
	var call net.Error
	if !errors.As(err, &call) {
		return err.Error()
	}
	var no syscall.Errno
	switch {
	case call.Timeout():
		return "no answer in time"
	case errors.As(err, &no):
		return no.Error()
	}
	return "no answer"
}

// once logs line where it is not the line said last; "" forgets it.
func (w *alertWatch) once(line string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if line != "" && line != w.said {
		log.Print(line)
	}
	w.said = line
}

// checked notes a check that ended at now: err where it stopped at one.
// Where none has run for alertStale, that is said once.
func (w *alertWatch) checked(now time.Time, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case err == nil || w.lastRun.IsZero():
		w.lastRun, w.stale = now, false
	case !w.stale && now.Sub(w.lastRun) >= alertStale:
		w.stale = true
		log.Printf("alerts: no check has run for 5 minutes; the last stopped at: %v", err)
	}
}

// wake has the mail loop look at once.
func (w *alertWatch) wake() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// alertsSince is whether the operator says since when a part is not ready and
// when the certificate ends: learned from the cluster, and held for a while.
func (a *API) alertsSince(ctx context.Context, st *operator.AlertStatus) alerts.Knowledge {
	w := &a.alertWatch
	now := a.clock()
	w.mu.Lock()
	l := w.learned
	w.mu.Unlock()
	if l.resource == st.Resource && now.Sub(l.at) < alertsLearned && !l.at.After(now) {
		if l.known {
			return alerts.Known
		}
		return alerts.Older
	}
	known, err := a.op.AlertsKnown(ctx, st)
	if err != nil {
		return alerts.Unlearned
	}
	w.mu.Lock()
	w.learned.resource, w.learned.at, w.learned.known = st.Resource, now, known
	w.mu.Unlock()
	if known {
		return alerts.Known
	}
	return alerts.Older
}

// ─── the loop ────────────────────────────────────────────────────────────────

// RunAlerts checks the alerts at once and then every 60 seconds, mails them
// on a loop of its own, and sweeps those past their keeping every hour, until
// ctx ends.
func (a *API) RunAlerts(ctx context.Context) {
	if a.alerts == nil || a.op == nil && a.autos == nil {
		return
	}
	looked := "the platform's status is read"
	if a.op == nil {
		looked = "the run log is read"
	}
	log.Printf("alerts: %s every 60s; an alert is kept 90 days after it ends", looked)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.runAlertMail(ctx)
	}()
	defer func() { <-done }()
	a.checkAlerts(ctx)
	a.sweepAlerts(ctx)
	swept := time.Now()
	t := time.NewTicker(alerts.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.checkAlerts(ctx)
			if time.Since(swept) >= alertSweepEvery {
				a.sweepAlerts(ctx)
				swept = time.Now()
			}
		}
	}
}

// runAlertMail looks at the alerts' mails every 30 seconds, and at once when
// a check started or ended one.
func (a *API) runAlertMail(ctx context.Context) {
	t := time.NewTicker(alertMailEvery)
	defer t.Stop()
	for {
		a.mailAlerts(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-a.alertWatch.kick:
		}
	}
}

// statusUnread is a status that could not be read once the check held its
// lock.
type statusUnread struct{ err error }

func (e *statusUnread) Error() string { return clusterWords(e.err) }

// checkAlerts makes one check: once it holds the check's lock it reads the
// status, and starts, ends and writes again the alerts as the rules say,
// with what is decided of each start's mail.
func (a *API) checkAlerts(ctx context.Context) {
	if a.alerts == nil || a.op == nil && a.autos == nil {
		return
	}
	var err error
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
			a.alertSound = soundness{}
			log.Printf("alerts: a check stopped at an error, and the next one runs: %v", r)
		}
		a.alertWatch.checked(a.clock(), err)
	}()
	var said string
	// A status that cannot be read stops the five and not the sixth, whose
	// fact is not the operator's.
	var statusFailed *statusUnread
	written, ran, err := a.alerts.CheckAlerts(ctx, func(c store.AlertCheck) (store.AlertWrites, error) {
		rctx, cancel := context.WithTimeout(ctx, alertCheckReads)
		defer cancel()
		statusFailed = nil
		var changes alerts.Changes
		young := false
		if a.op == nil {
			said = noOperator(a.autos != nil)
		} else {
			st, err := a.op.AlertStatus(rctx)
			a.alertWatch.checkRead(ctx, err)
			now := a.clock()
			switch {
			case errors.Is(err, operator.ErrNoResource):
				said = noOperator(a.autos != nil)
			case err != nil:
				statusFailed = &statusUnread{err}
				if a.autos == nil {
					return store.AlertWrites{}, statusFailed
				}
			case now.Sub(st.Facts.Created) < alerts.Grace:
				young = true
				said = "alerts: the resource is younger than 1 hour, so no alert is raised yet"
			default:
				st.Facts.Since = a.alertsSince(rctx, st)
				changes = alerts.Decide(now, st.Facts, st.Spec.Settings(), activeOf(c.Active))
			}
		}
		if a.autos != nil && !young {
			six, err := a.stopped(rctx, c.Active)
			if err != nil {
				log.Printf("alerts: the run log could not be read, so no alert of an automation starts or ends: %v", err)
			} else {
				changes.Starts = append(changes.Starts, six.Starts...)
				changes.Ends = append(changes.Ends, six.Ends...)
				changes.Rewrites = append(changes.Rewrites, six.Rewrites...)
			}
		}
		w := unchanged(c.Active, writesOf(changes))
		w.At = a.clock()
		a.mailAtStart(rctx, c, w.Starts, w.At)
		return w, nil
	})
	var unread *statusUnread
	switch {
	case errors.As(err, &unread):
		if ctx.Err() == nil {
			a.alertWatch.once("")
		}
		return
	case errors.Is(err, store.ErrAlertsUnread):
		a.alertSound = soundness{}
		log.Printf("alerts: the active alerts could not be read, so none starts or ends: %v", err)
		return
	case err != nil:
		a.alertSound = soundness{}
		if ctx.Err() == nil {
			log.Printf("alerts: a check stopped at an error, and the next one runs: %v", err)
		}
		return
	case !ran:
		// Another portal-api checks now.
		return
	}
	if statusFailed != nil {
		err, said = statusFailed, "" // the five made no check
	}
	a.alertWatch.once(said)
	for _, al := range written.Started {
		log.Printf("alerts: %s about %s started", al.Kind, alerts.Clean(al.About))
		if readAlertMail(al.Mail).State == alertMailSentRecently {
			log.Printf("mail: an alert was not sent: one was sent less than a day ago")
		}
	}
	for _, al := range written.Ended {
		log.Printf("alerts: %s about %s ended", al.Kind, alerts.Clean(al.About))
	}
	for _, f := range written.Failed {
		what := map[string]string{"start": "started", "end": "ended", "rewrite": "written again"}[f.Op]
		log.Printf("alerts: %s about %s could not be %s: %v", f.Kind, alerts.Clean(f.About), what, f.Err)
	}
	if len(written.Started)+len(written.Ended) > 0 {
		a.alertWatch.wake()
	}
}

// noOperator is what a check says once of a platform the operator does not run;
// there the sixth alert alone is raised.
func noOperator(automations bool) string {
	const line = "alerts: the platform is not run by the operator, so no alert is raised"
	if automations {
		return line + " but the automations'"
	}
	return line
}

// mailAtStart decides, as the check writes the starts, what is decided of
// their mail then: none while mail is not set up or alert mail is off, nor
// where a start of the same alert was mailed in the last 24 hours; else it
// may be mailed, and the mail loop decides to whom. Where the mail settings
// cannot be read, the mail loop decides it all, and tries again.
func (a *API) mailAtStart(ctx context.Context, c store.AlertCheck, starts []store.AlertStart, now time.Time) {
	if len(starts) == 0 {
		return
	}
	st, err := a.mailState(ctx)
	for i := range starts {
		var m alertMail
		switch {
		case err != nil:
		case !st.setUp:
			m.State = alertMailNotSetUp
		case !st.alertMail:
			m.State = alertMailOff
		default:
			recent, err := c.MailedSince(starts[i].Kind, starts[i].About, now.Add(-alertMailRecent))
			if err != nil {
				log.Printf("alerts: whether a start was mailed in the last 24 hours could not be read, so it is mailed: %v", err)
			}
			if recent {
				m.State = alertMailSentRecently
			} else {
				m.Allowed = true
			}
		}
		starts[i].Mail, _ = json.Marshal(m)
	}
}

// sweepAlerts deletes the alerts that ended more than 90 days ago.
func (a *API) sweepAlerts(ctx context.Context) {
	if a.alerts == nil {
		return
	}
	defer survived("alerts: a sweep of the alerts past their keeping")
	n, err := a.alerts.SweepAlerts(ctx, a.clock().Add(-alerts.Kept))
	switch {
	case err != nil && ctx.Err() == nil:
		log.Printf("alerts: the alerts past their keeping stay for now: %v", err)
	case n > 0:
		log.Printf("alerts: %d that ended more than 90 days ago went", n)
	}
}

// activeOf are the active alerts as the rules read them.
func activeOf(list []store.Alert) []alerts.Alert {
	out := make([]alerts.Alert, 0, len(list))
	for _, al := range list {
		x := alerts.Alert{ID: al.ID, Kind: al.Kind, About: al.About, Title: al.Title, Text: al.Text, StartedAt: al.StartedAt}
		_ = json.Unmarshal(al.Values, &x.Values)
		_ = json.Unmarshal(al.Memo, &x.Memo)
		out = append(out, x)
	}
	return out
}

// writesOf are the changes as the store writes them.
func writesOf(c alerts.Changes) store.AlertWrites {
	enc := func(v any) json.RawMessage {
		raw, err := json.Marshal(v)
		if err != nil || string(raw) == "null" {
			return json.RawMessage(`{}`)
		}
		return raw
	}
	var w store.AlertWrites
	for _, s := range c.Starts {
		w.Starts = append(w.Starts, store.AlertStart{Kind: s.Kind, About: s.About, Title: s.Title, Text: s.Text, Values: enc(s.Values), Memo: enc(s.Memo)})
	}
	for _, e := range c.Ends {
		w.Ends = append(w.Ends, store.AlertEnd{ID: e.ID, Kind: e.Kind, About: e.About, Text: e.Text, Values: enc(e.Values), NoEndMail: e.NoMail})
	}
	for _, r := range c.Rewrites {
		w.Rewrites = append(w.Rewrites, store.AlertRewrite{ID: r.ID, Kind: r.Kind, About: r.About, Title: r.Title, Text: r.Text, Values: enc(r.Values), Memo: enc(r.Memo)})
	}
	return w
}

// unchanged leaves out the rewrites of alerts whose title, text, values and
// memo are as they are kept: an alert changes when it starts and when it
// ends, not when its figures do, and figures that stay are not written again.
func unchanged(active []store.Alert, w store.AlertWrites) store.AlertWrites {
	kept := map[string]store.Alert{}
	for _, al := range active {
		kept[al.ID] = al
	}
	same := func(a, b json.RawMessage) bool {
		var x, y any
		return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
	}
	rewrites := w.Rewrites[:0]
	for _, r := range w.Rewrites {
		al, ok := kept[r.ID]
		if ok && al.Title == r.Title && al.Text == r.Text && same(al.Values, r.Values) && same(al.Memo, r.Memo) {
			continue
		}
		rewrites = append(rewrites, r)
	}
	w.Rewrites = rewrites
	return w
}

// ─── the routes ──────────────────────────────────────────────────────────────

// The refusals of the alert routes: a case worded as on the mail page keeps
// its code there (mail.go).
var (
	refuseAlertsNotRunByOperator = refusal{Error: "alerts_not_run_by_operator", Message: "This platform is not run by the operator, so nothing watches it from here."}
	refuseAlertsMayNotChange     = refusal{Error: "alerts_write_forbidden", Message: "The portal is not allowed to change the alert settings. Update the operator, which gives the portal that right."}
	refuseAlertsClusterRefused   = refusal{Error: "alerts_write_refused", Message: "The cluster refused the alert settings."}
	refuseAlertsUnknown          = refusal{Error: "alerts_settings_unknown", Message: "The cluster does not know alert settings. Update the operator, which brings them."}
)

// refuseThreshold is a threshold outside its range, or no whole number.
func refuseThreshold(r alerts.Range) refusal {
	return refusal{Error: "alerts_threshold_invalid", Values: map[string]any{"field": r.Field, "least": r.Least, "most": r.Most},
		Message: "A number from " + strconv.Itoa(r.Least) + " to " + strconv.Itoa(r.Most) + "."}
}

// refuseAlertValueKind is a value of the wrong kind in a field without a
// sentence of its own: mail.
func refuseAlertValueKind(field string) refusal {
	return refusal{Error: "alerts_value_invalid", Values: map[string]any{"field": field}, Message: field + " has a value of the wrong kind."}
}

// alertsDoc is GET /alerts.
type alertsDoc struct {
	Available bool `json:"available"`
	// Reason says why not where it is not: no-operator.
	Reason string `json:"reason,omitempty"`
	// Alerts are every active alert and the newest 500 that ended in the
	// last 90 days; More where older ones are kept.
	Alerts []alertView `json:"alerts"`
	More   bool        `json:"more"`
	// Unseen counts what the bell shows that the admin has not seen since it
	// last changed.
	Unseen  int              `json:"unseen"`
	Watched []alerts.Watched `json:"watched"`
}

// alertView is one alert as the routes answer it.
type alertView struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	About     string          `json:"about"`
	Title     string          `json:"title"`
	Text      string          `json:"text"`
	Values    json.RawMessage `json:"values"`
	Link      string          `json:"link"`
	StartedAt time.Time       `json:"startedAt"`
	EndedAt   *time.Time      `json:"endedAt"`
	// State is active or ended: whether EndedAt is set, as a word.
	State string        `json:"state"`
	Mail  alertMailView `json:"mail"`
	Seen  bool          `json:"seen"`
}

func viewOf(al store.Alert) alertView {
	m := readAlertMail(al.Mail)
	values := al.Values
	if len(bytes.TrimSpace(values)) == 0 {
		values = json.RawMessage(`{}`)
	}
	state := "active"
	if al.EndedAt != nil {
		state = "ended"
	}
	return alertView{ID: al.ID, Kind: al.Kind, About: al.About, Title: al.Title, Text: al.Text, Values: values,
		Link: linkOf(al), StartedAt: al.StartedAt, EndedAt: al.EndedAt, State: state, Mail: m.view(), Seen: al.Seen()}
}

// linkOf is the page of the portal that explains an alert.
func linkOf(al store.Alert) string {
	var values map[string]any
	_ = json.Unmarshal(al.Values, &values)
	return alerts.LinkOf(al.Kind, values)
}

// alertStatus reads the platform's resource for a route; false once it
// answered that there is none, or that it could not be read.
func (a *API) alertStatus(w http.ResponseWriter, r *http.Request, write bool) (*operator.AlertStatus, bool) {
	if a.op == nil || a.alerts == nil {
		a.notRunByOperator(w, write)
		return nil, false
	}
	st, err := a.op.AlertStatus(r.Context())
	a.alertWatch.routeRead(r.Context(), err)
	switch {
	case errors.Is(err, operator.ErrNoResource):
		a.notRunByOperator(w, write)
	case err != nil:
		status, f := unreadable(err)
		refuse(w, status, f)
	default:
		return st, true
	}
	return nil, false
}

// notRunByOperator answers a platform the operator does not run: a read
// with available false and nothing else, a write with its refusal.
func (a *API) notRunByOperator(w http.ResponseWriter, write bool) {
	if write {
		refuse(w, http.StatusConflict, refuseAlertsNotRunByOperator)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": "no-operator"})
}

// getAlerts handles GET /alerts. Where the cluster cannot be read, the
// alerts kept are answered all the same, and what is watched says that the
// status cannot be read. A platform the operator does not run answers that it
// is not available, with the sixth alert alone beside.
func (a *API) getAlerts(w http.ResponseWriter, r *http.Request) {
	if a.alerts == nil {
		a.notRunByOperator(w, false)
		return
	}
	ctx, sub := r.Context(), caller(r)
	var st *operator.AlertStatus
	operated := a.op != nil
	if operated {
		var err error
		st, err = a.op.AlertStatus(ctx)
		a.alertWatch.routeRead(ctx, err)
		switch {
		case errors.Is(err, operator.ErrNoResource):
			st, operated = nil, false
		case err != nil:
			st = nil
		}
	}
	if !operated && a.autos == nil {
		a.notRunByOperator(w, false)
		return
	}
	now := a.clock()
	list, more, err := a.alerts.Alerts(ctx, sub, now.Add(-alerts.Kept), alertsListed)
	if err != nil {
		serverError(w, err)
		return
	}
	unseen, err := a.alerts.UnseenAlerts(ctx, sub, now.Add(-alertsInBell), unseenKind(operated))
	if err != nil {
		serverError(w, err)
		return
	}
	doc := alertsDoc{Available: operated, Alerts: []alertView{}, More: more, Unseen: unseen, Watched: alerts.Unwatched()}
	switch {
	case !operated:
		doc.Reason, doc.Watched = "no-operator", []alerts.Watched{}
	case st != nil:
		st.Facts.Since = a.alertsSince(ctx, st)
		doc.Watched = alerts.Watch(now, st.Facts, st.Spec.Settings())
	}
	if a.autos != nil {
		on, err := a.autos.AutomationsOn(ctx)
		if err != nil {
			serverError(w, err)
			return
		}
		doc.Watched = append(doc.Watched, alerts.WatchAutomations(!a.cfg.AutomationsEnabled, on))
	}
	for _, al := range list {
		if operated || al.Kind == alerts.AutomationStopped {
			doc.Alerts = append(doc.Alerts, viewOf(al))
		}
	}
	writeJSON(w, http.StatusOK, doc)
}

// alertSettingsBody is what PATCH /alerts/settings takes, each field as it
// came, so that a value of the wrong kind is refused with its field's
// sentence.
type alertSettingsBody struct {
	PartNotReadyMinutes json.RawMessage `json:"partNotReadyMinutes"`
	VolumeFullPercent   json.RawMessage `json:"volumeFullPercent"`
	CertificateDays     json.RawMessage `json:"certificateDays"`
	BackupAgeDays       json.RawMessage `json:"backupAgeDays"`
	Mail                json.RawMessage `json:"mail"`
}

// wholeNumber reads a whole number; false for anything else.
func wholeNumber(raw json.RawMessage) (int, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return 0, false
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(n.String(), 64)
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1e9 {
		return 0, false
	}
	return int(f), true
}

// spec is spec.alerts as the merge patch writes it: the settings given,
// each checked against its range; a setting left out is kept.
func (b alertSettingsBody) spec() (map[string]any, refusal) {
	spec := map[string]any{}
	for _, f := range []struct {
		raw json.RawMessage
		r   alerts.Range
	}{
		{b.PartNotReadyMinutes, alerts.PartNotReadyMinutes},
		{b.VolumeFullPercent, alerts.VolumeFullPercent},
		{b.CertificateDays, alerts.CertificateDays},
		{b.BackupAgeDays, alerts.BackupAgeDays},
	} {
		if leftOut(f.raw) {
			continue
		}
		n, ok := wholeNumber(f.raw)
		if !ok || !f.r.Holds(n) {
			return nil, refuseThreshold(f.r)
		}
		spec[f.r.Field] = n
	}
	if !leftOut(b.Mail) {
		var on bool
		if json.Unmarshal(b.Mail, &on) != nil {
			return nil, refuseAlertValueKind("mail")
		}
		spec["mail"] = on
	}
	return spec, refusal{}
}

// patchAlertSettings handles PATCH /alerts/settings: the thresholds and mail
// given, written into spec.alerts, and the generation that write made.
func (a *API) patchAlertSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMailBody)
	var body alertSettingsBody
	if !decode(w, r, &body) {
		return
	}
	spec, refused := body.spec()
	if refused.Error != "" {
		refuse(w, http.StatusBadRequest, refused)
		return
	}
	st, ok := a.alertStatus(w, r, true)
	if !ok {
		return
	}
	if len(spec) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"generation": st.Generation})
		return
	}
	generation, err := a.op.SetAlerts(r.Context(), st.Resource, spec, false)
	if err != nil {
		log.Printf("alerts: the settings were not saved: %v", err)
		var ae *k8s.APIError
		switch {
		case errors.Is(err, operator.ErrAlertsUnknown):
			refuse(w, http.StatusServiceUnavailable, refuseAlertsUnknown.with(err.Error()))
		case k8s.IsNotFound(err):
			refuse(w, http.StatusConflict, refuseAlertsNotRunByOperator)
		case k8s.IsForbidden(err):
			refuse(w, http.StatusServiceUnavailable, refuseAlertsMayNotChange.with(err.Error()))
		case errors.As(err, &ae) && (ae.Code == http.StatusBadRequest || ae.Code == http.StatusUnprocessableEntity):
			refuse(w, http.StatusUnprocessableEntity, refuseAlertsClusterRefused.with(err.Error()))
		default:
			refuse(w, http.StatusBadGateway, refuseClusterFailed.with(err.Error()))
		}
		return
	}
	log.Printf("alerts: %s saved the alert settings", requester(r))
	writeJSON(w, http.StatusOK, map[string]any{"generation": generation})
}

// operated says whether the operator runs the platform: without it the alerts
// of automations are the only ones shown. Where that can't be read it does.
func (a *API) operated(ctx context.Context) bool {
	if a.op == nil {
		return false
	}
	_, err := a.op.AlertStatus(ctx)
	a.alertWatch.routeRead(ctx, err)
	return !errors.Is(err, operator.ErrNoResource)
}

// unseenKind is the kind whose alerts alone the bell counts, "" for every kind.
func unseenKind(operated bool) string {
	if operated {
		return ""
	}
	return alerts.AutomationStopped
}

// readAlert handles POST /alerts/{id}/read: one alert, seen by the admin who
// asks, and how many they have not seen.
func (a *API) readAlert(w http.ResponseWriter, r *http.Request) {
	if a.alerts == nil {
		http.Error(w, "no such alert", http.StatusNotFound)
		return
	}
	ctx, sub, now := r.Context(), caller(r), a.clock()
	err := a.alerts.SeeAlert(ctx, sub, chi.URLParam(r, "id"), now)
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, "no such alert", http.StatusNotFound)
		return
	case err != nil:
		serverError(w, err)
		return
	}
	unseen, err := a.alerts.UnseenAlerts(ctx, sub, now.Add(-alertsInBell), unseenKind(a.operated(ctx)))
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unseen": unseen})
}

// readAllAlerts handles POST /alerts/read-all: every alert, seen by the admin
// who asks.
func (a *API) readAllAlerts(w http.ResponseWriter, r *http.Request) {
	if a.alerts == nil {
		writeJSON(w, http.StatusOK, map[string]any{"read": 0, "unseen": 0})
		return
	}
	n, err := a.alerts.SeeAllAlerts(r.Context(), caller(r), a.clock())
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"read": n, "unseen": 0})
}
