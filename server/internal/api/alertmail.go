package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail"
	"github.com/zaentrum/zaentrum-portal/server/internal/people"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// ─── an alert's mail ─────────────────────────────────────────────────────────
//
// When an alert starts, portal-api mails it once to every admin whose account
// is enabled and has an address, and to every further address of
// spec.mail.alertsTo that is no placeholder; when it ends, once more, to the
// addresses the start mail reached (spec/portal/operations.md, By mail).
//
// Whether it is mailed at all is decided once, when it starts: not while mail
// is not set up, while alert mail is off, when nobody has an address, nor
// when a start of the same alert about the same subject was mailed in the
// last 24 hours — and then never, its end neither. Where the admins cannot be
// read then, the further addresses get the mail, and the admins' are read
// again.
//
// What became of the mail is kept after each address, in the alert's row:
// each try of an address is claimed under a lock of the row before it is
// sent and written after, so an address gets a start mail once and an end
// mail once however many portal-apis run, and one that stops while it sends
// repeats the mail to one address at most; a try it left is made again by
// another once its claim has run out. A mail the server does not take is
// tried again after 5 minutes, three times in all; so is one held back while
// mail is set up and not ready, and one whose mail settings could not be
// read. An address the start mail has not reached when the alert ends gets
// neither mail. Once the end mail is done the addresses go, and their number
// stays.

const (
	// alertMailTries is how many tries a mail to an address has, and
	// alertMailRetry the time between two.
	alertMailTries = 3
	alertMailRetry = 5 * time.Minute
	// alertMailClaim is how long a try is another portal-api's before it is
	// made again: longer than a mail may take.
	alertMailClaim = mail.Timeout + 90*time.Second
	// alertMailBatch bounds the alerts one pass looks at.
	alertMailBatch = 50
	// alertMailRecent is how long after a start was mailed the same alert is
	// not mailed again.
	alertMailRecent = 24 * time.Hour
)

// The states of an alert's mail, one for each sentence of the column mail.
const (
	alertMailSent            = "sent"
	alertMailSending         = "sending"
	alertMailNotSetUp        = "not-set-up"
	alertMailOff             = "off"
	alertMailNoAddress       = "no-address"
	alertMailAdminsUnread    = "admins-unread"
	alertMailSentRecently    = "sent-recently"
	alertMailEndedBeforeMail = "ended-before-mail"
	alertMailFailed          = "failed"
)

// The states of one try.
const (
	tryPending = "pending"
	trySent    = "sent"
	tryFailed  = "failed"
	// tryDropped: the alert ended before the start mail reached the address.
	tryDropped = "dropped"
)

// refuseAlertMailOff is why nothing is sent while spec.alerts.mail is false.
var refuseAlertMailOff = refusal{Error: "alerts_mail_off", Message: "Alert mail is off."}

// alertMail is what became of an alert's mail, as its row keeps it.
type alertMail struct {
	// State is set where it was decided that nothing is mailed, or the
	// decision could not be made three times: not-set-up, off, no-address,
	// sent-recently, ended-before-mail, failed.
	State string `json:"state,omitempty"`
	// Allowed: when the check wrote the start, mail was set up, alert mail
	// on, and no start of the same alert mailed in the last 24 hours.
	Allowed bool `json:"allowed,omitempty"`
	// NoEnd: it ended into another alert, and no end mail goes for it.
	NoEnd bool `json:"noEnd,omitempty"`
	// Decided: whom it goes to is decided. Subject and Text are the title
	// and the text as they were then, which the start mail carries.
	Decided bool   `json:"decided,omitempty"`
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text,omitempty"`
	// Tries, Next and Reason are a decision that could not be made: the
	// mail settings could not be read.
	Tries  int        `json:"tries,omitempty"`
	Next   *time.Time `json:"next,omitempty"`
	Reason *refusal   `json:"reason,omitempty"`
	// AdminsUnread: the admins could not be read when it started; they are
	// read again at AdminsNext, AdminTries times in all.
	AdminsUnread bool       `json:"adminsUnread,omitempty"`
	AdminTries   int        `json:"adminTries,omitempty"`
	AdminsNext   *time.Time `json:"adminsNext,omitempty"`
	// To is each address, and what became of its mails.
	To []alertDelivery `json:"to,omitempty"`
	// Done: the end mail is done, and the addresses went; Kept is what the
	// column mail says of them since.
	Done bool           `json:"done,omitempty"`
	Kept *alertMailView `json:"kept,omitempty"`
}

// alertDelivery is one address, and its start and end mail.
type alertDelivery struct {
	Address string   `json:"address"`
	Start   alertTry `json:"start"`
	End     alertTry `json:"end,omitzero"`
}

// alertTry is one mail to one address.
type alertTry struct {
	State string `json:"state,omitempty"`
	Tries int    `json:"tries,omitempty"`
	// Next is when it is tried next; Claim when a try that a portal-api
	// makes now is over.
	Next   *time.Time `json:"next,omitempty"`
	Claim  *time.Time `json:"claim,omitempty"`
	SentAt *time.Time `json:"sentAt,omitempty"`
	Reason *refusal   `json:"reason,omitempty"`
}

func readAlertMail(raw json.RawMessage) alertMail {
	var m alertMail
	_ = json.Unmarshal(raw, &m)
	return m
}

func ptrTime(t time.Time) *time.Time { return &t }

// due: a time that has come, or none.
func due(t *time.Time, now time.Time) bool { return t == nil || !t.After(now) }

// free: no portal-api makes a try of it now.
func (t alertTry) free(now time.Time) bool { return t.Claim == nil || !t.Claim.After(now) }

// ─── what a pass knows ───────────────────────────────────────────────────────

// alertMailEnv is what one pass of the alerts' mail reads, once.
type alertMailEnv struct {
	state      mailState
	stateErr   error
	stateRead  bool
	people     []people.Person
	adminsErr  error
	adminsRead bool
}

func (a *API) loadMailState(ctx context.Context, env *alertMailEnv) {
	if !env.stateRead {
		env.state, env.stateErr = a.mailState(ctx)
		env.stateRead = true
	}
}

// loadAdmins reads the realm's people, whose admins alert mail goes to.
// With an external identity provider there are none to read.
func (a *API) loadAdmins(ctx context.Context, env *alertMailEnv) {
	if env.adminsRead {
		return
	}
	env.adminsRead = true
	switch a.peopleMode() {
	case peopleExternal:
		return
	case peopleUnavailable:
		env.adminsErr = errors.New(notSetUp)
		return
	}
	env.people, env.adminsErr = a.people.List(ctx)
}

// addresses are the addresses alert mail goes to, as the mail page lists
// them (recipientsOf): the admins' where they could be read, with admins,
// and the further addresses.
func (env *alertMailEnv) addresses(admins bool) []string {
	var list []people.Person
	if admins && env.adminsErr == nil {
		list = env.people
	}
	var out []string
	for _, r := range recipientsOf(list, env.state.saved.AlertsTo) {
		if r.Address != "" {
			out = append(out, r.Address)
		}
	}
	return out
}

// ─── a pass ──────────────────────────────────────────────────────────────────

// mailAlerts makes one pass over the alerts whose mail has work: each is
// decided, its mails sent one address at a time, and its end's mails once it
// ended.
func (a *API) mailAlerts(ctx context.Context) {
	if a.alerts == nil {
		return
	}
	defer survived("alerts: a look at the alerts' mails")
	list, err := a.alerts.AlertsMailDue(ctx, a.clock(), alertMailBatch)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("alerts: the tries of the alerts' mails could not be read: %v", err)
		}
		return
	}
	env := &alertMailEnv{}
	for _, al := range list {
		if ctx.Err() != nil {
			return
		}
		// A fault in one alert's mail is that alert's alone.
		func() {
			defer survived(fmt.Sprintf("alerts: the mail of the alert %q", al.ID))
			a.mailAlert(ctx, env, al)
		}()
	}
}

// alertSend is a try claimed: one mail to one address.
type alertSend struct {
	address string
	end     bool
	alert   store.Alert
	subject string
	text    string
}

// mailAlert brings one alert's mail up to now and sends what is due, one
// address at a time, each claimed before it is sent and written after.
func (a *API) mailAlert(ctx context.Context, env *alertMailEnv, snapshot store.Alert) {
	m := readAlertMail(snapshot.Mail)
	// What deciding needs is read before the row is locked.
	recent := false
	if snapshot.EndedAt == nil && (!m.Decided && m.State == "" || m.AdminsUnread && m.AdminTries < alertMailTries) {
		a.loadMailState(ctx, env)
		a.loadAdmins(ctx, env)
		if !m.Decided && !m.Allowed {
			since := a.clock().Add(-alertMailRecent)
			var err error
			if recent, err = a.alerts.AlertMailedSince(ctx, snapshot.Kind, snapshot.About, snapshot.ID, since); err != nil {
				log.Printf("alerts: whether a start was mailed in the last 24 hours could not be read, so it is mailed: %v", err)
				recent = false
			}
		}
	}
	for {
		if ctx.Err() != nil {
			return
		}
		var send *alertSend
		now := a.clock()
		held, err := a.alerts.UpdateAlertMail(ctx, snapshot.ID, false, func(al store.Alert) store.AlertMailWrite {
			m := readAlertMail(al.Mail)
			m.step(al, env, recent, now)
			send = m.claim(al, now)
			return m.write(al, now, nil)
		})
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
				log.Printf("alerts: what became of an alert's mail could not be kept: %v", err)
			}
			return
		}
		if !held || send == nil || !a.sendAndRecord(ctx, env, snapshot.ID, send) {
			return
		}
	}
}

// alertMailRecord bounds the write of what became of a try.
const alertMailRecord = 10 * time.Second

// sendAndRecord sends a try claimed and writes what became of it — on a
// context of its own once the mail went, so that a portal-api that stops
// after the server took a mail still writes that it did. false where it
// stopped, or the write failed.
func (a *API) sendAndRecord(ctx context.Context, env *alertMailEnv, id string, send *alertSend) bool {
	why := a.sendAlertMail(ctx, env, send)
	if ctx.Err() != nil && why != nil {
		// Stopped while it sent: the claim runs out, and another
		// portal-api tries again.
		return false
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertMailRecord)
	defer cancel()
	now := a.clock()
	var sentAt *time.Time
	if why == nil && !send.end {
		sentAt = ptrTime(now)
	}
	if _, err := a.alerts.UpdateAlertMail(rctx, id, true, func(al store.Alert) store.AlertMailWrite {
		m := readAlertMail(al.Mail)
		m.record(al, send, why, now)
		return m.write(al, now, sentAt)
	}); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.Printf("alerts: what became of an alert's mail could not be kept: %v", err)
		}
		return false
	}
	return ctx.Err() == nil
}

// step brings the mail up to now: it decides whom it goes to where that is
// not decided, reads the admins again where it waits for them, and, once
// the alert ended, drops the start mails that have not gone and asks for
// the end's.
func (m *alertMail) step(al store.Alert, env *alertMailEnv, recent bool, now time.Time) {
	if m.Done || m.State != "" {
		return
	}
	ended := al.EndedAt != nil
	if !m.Decided {
		if ended {
			m.State = alertMailEndedBeforeMail
			return
		}
		if !env.stateRead || !due(m.Next, now) {
			return
		}
		m.decide(al, env, recent, now)
		return
	}
	if m.AdminsUnread && !ended && env.adminsRead && m.AdminTries < alertMailTries && due(m.AdminsNext, now) {
		if env.adminsErr != nil {
			m.AdminTries++
			m.AdminsNext = nil
			if m.AdminTries < alertMailTries {
				m.AdminsNext = ptrTime(now.Add(alertMailRetry))
			}
		} else {
			m.AdminsUnread, m.AdminsNext = false, nil
			m.add(env.addresses(true), now)
		}
	}
	if ended {
		for i := range m.To {
			d := &m.To[i]
			switch {
			case d.Start.State == trySent && d.End.State == "" && !m.NoEnd:
				d.End = alertTry{State: tryPending, Next: ptrTime(now)}
			case d.Start.State == tryPending && d.Start.free(now):
				// The start mail has not reached it: neither goes. A try
				// that another portal-api makes now stays pending until it
				// writes what became of it, or its claim runs out.
				d.Start.State, d.Start.Next = tryDropped, nil
			}
		}
		// The admins are not read again for an alert that ended.
		m.AdminsNext = nil
		m.AdminTries = max(m.AdminTries, alertMailTries)
	}
}

// decide decides whom the start mail goes to, or that none is sent.
func (m *alertMail) decide(al store.Alert, env *alertMailEnv, recent bool, now time.Time) {
	if env.stateErr != nil {
		_, why := unreadable(env.stateErr)
		m.Tries++
		m.Reason, m.Next = &why, nil
		if m.Tries >= alertMailTries {
			log.Printf("mail: an alert was given up after %d tries (%s)", alertMailTries, why.Error)
			m.State = alertMailFailed
			return
		}
		log.Printf("mail: an alert was refused (%s); it is tried again in 5 minutes", why.Error)
		m.Next = ptrTime(now.Add(alertMailRetry))
		return
	}
	m.Tries, m.Next, m.Reason = 0, nil, nil
	// What the check decided when it wrote the start stands; where it could
	// not read the mail settings, it is decided now.
	switch {
	case m.Allowed:
	case !env.state.setUp:
		m.State = alertMailNotSetUp
		return
	case !env.state.alertMail:
		m.State = alertMailOff
		return
	case recent:
		log.Printf("mail: an alert was not sent: one was sent less than a day ago")
		m.State = alertMailSentRecently
		return
	}
	if env.adminsErr != nil {
		log.Printf("mail: the admins could not be read, so an alert went to the further addresses alone: %v", env.adminsErr)
		m.AdminsUnread, m.AdminTries, m.AdminsNext = true, 1, ptrTime(now.Add(alertMailRetry))
	}
	m.add(env.addresses(true), now)
	if len(m.To) == 0 && !m.AdminsUnread {
		m.State = alertMailNoAddress
		return
	}
	m.Decided, m.Subject, m.Text = true, al.Title, al.Text
}

// add adds the addresses not there yet, each with its start mail to send.
func (m *alertMail) add(addresses []string, now time.Time) {
	for _, address := range addresses {
		if slices.ContainsFunc(m.To, func(d alertDelivery) bool { return strings.EqualFold(d.Address, address) }) {
			continue
		}
		m.To = append(m.To, alertDelivery{Address: address, Start: alertTry{State: tryPending, Next: ptrTime(now)}})
	}
}

// claim claims the first try that is due — a start mail while the alert is
// active, an end mail once it ended — for this portal-api; nil for none.
func (m *alertMail) claim(al store.Alert, now time.Time) *alertSend {
	if !m.Decided || m.Done || m.State != "" {
		return nil
	}
	ended := al.EndedAt != nil
	for i := range m.To {
		d := &m.To[i]
		t, end := &d.Start, false
		if ended {
			t, end = &d.End, true
		}
		if t.State != tryPending || !due(t.Next, now) || !t.free(now) {
			continue
		}
		t.Tries++
		t.Claim = ptrTime(now.Add(alertMailClaim))
		return &alertSend{address: d.Address, end: end, alert: al, subject: m.Subject, text: m.Text}
	}
	return nil
}

// record writes what became of a try: sent, or why not.
func (m *alertMail) record(al store.Alert, s *alertSend, why *refusal, now time.Time) {
	i := slices.IndexFunc(m.To, func(d alertDelivery) bool { return d.Address == s.address })
	if i < 0 {
		return
	}
	d := &m.To[i]
	t := &d.Start
	if s.end {
		t = &d.End
	}
	t.Claim = nil
	kind := mail.KindAlert
	if s.end {
		kind = mail.KindAlertEnd
	}
	if why == nil {
		t.State, t.SentAt, t.Reason, t.Next = trySent, ptrTime(now), nil, nil
		if !s.end && al.EndedAt != nil && d.End.State == "" && !m.NoEnd {
			// It reached the address after all, as the alert ended.
			d.End = alertTry{State: tryPending, Next: ptrTime(now)}
		}
		log.Printf("mail: %s was sent", withArticle(kind))
		return
	}
	if t.State == tryDropped || !s.end && al.EndedAt != nil {
		// The alert ended before the start mail reached the address: it
		// is not tried again, and no end mail goes there.
		t.State, t.Next = tryDropped, nil
		return
	}
	t.Reason, t.Next = why, nil
	switch {
	case t.Tries >= alertMailTries:
		t.State = tryFailed
		log.Printf("mail: %s was given up after %d tries (%s)", withArticle(kind), alertMailTries, logReason(why))
	default:
		t.Next = ptrTime(now.Add(alertMailRetry))
		log.Printf("mail: %s was refused (%s); it is tried again in 5 minutes", withArticle(kind), logReason(why))
	}
}

// logReason is why the mail server did not take a mail, as the log names
// it — unreachable, encryption, certificate, sign-in, sender, recipient,
// timeout or answered — or the code of why mail is not ready.
func logReason(why *refusal) string {
	for _, r := range []mail.Reason{mail.Unreachable, mail.NoEncryption, mail.Certificate, mail.SignIn, mail.SenderRefused,
		mail.RecipientRefused, mail.TimedOut, mail.Answered} {
		if (&mail.Failure{Reason: r}).Code() == why.Error {
			return string(r)
		}
	}
	return why.Error
}

// write is the mail as its row keeps it, and when it has work next. Once the
// alert ended and nothing is left to send, the addresses go and their
// number stays.
func (m *alertMail) write(al store.Alert, now time.Time, mailedAt *time.Time) store.AlertMailWrite {
	if al.EndedAt != nil && !m.Done && m.pending() == nil {
		// The addresses go: a refusal that named one no longer does, and
		// the server's own words keep none.
		for i := range m.To {
			for _, t := range []*alertTry{&m.To[i].Start, &m.To[i].End} {
				t.Reason = scrubbed(t.Reason)
			}
		}
		v := m.view()
		m.Kept, m.Done, m.To = &v, true, nil
		m.AdminsNext, m.Next = nil, nil
	}
	raw, _ := json.Marshal(m)
	return store.AlertMailWrite{Write: true, Mail: raw, Due: m.pending(), MailedAt: mailedAt}
}

// pending is when the mail has work next; nil where it has none.
func (m *alertMail) pending() *time.Time {
	if m.Done || m.State != "" {
		return nil
	}
	var next *time.Time
	soonest := func(t *time.Time) {
		if t != nil && (next == nil || t.Before(*next)) {
			next = t
		}
	}
	if !m.Decided {
		if m.Next != nil {
			return m.Next
		}
		return ptrTime(time.Time{})
	}
	if m.AdminsUnread && m.AdminTries < alertMailTries {
		soonest(m.AdminsNext)
	}
	for _, d := range m.To {
		for _, t := range []alertTry{d.Start, d.End} {
			if t.State != tryPending {
				continue
			}
			switch {
			case t.Claim != nil:
				soonest(t.Claim)
			case t.Next != nil:
				soonest(t.Next)
			default:
				soonest(ptrTime(time.Time{}))
			}
		}
	}
	return next
}

// ─── sending ─────────────────────────────────────────────────────────────────

// sendAlertMail sends a try claimed, with the settings portal-api runs with:
// nil once the server took it, else why not. A mail held back — mail is not
// ready, its settings could not be read, or since the alert started mail was
// removed or alert mail switched off — is a try like one the server refused.
func (a *API) sendAlertMail(ctx context.Context, env *alertMailEnv, s *alertSend) *refusal {
	a.loadMailState(ctx, env)
	switch {
	case env.stateErr != nil:
		_, why := unreadable(env.stateErr)
		return &why
	case !env.state.setUp:
		return &refuseNotSetUp
	case !env.state.alertMail:
		return &refuseAlertMailOff
	case !env.state.ready:
		why := env.state.notReady()
		return &why
	}
	host := a.mailPlatformHost()
	var m mail.Message
	if s.end {
		m = mail.AlertEndMail(mail.AlertEnd{To: s.address, Title: s.alert.Title, Text: s.alert.EndText, Host: host,
			Started: s.alert.StartedAt, Ended: *s.alert.EndedAt})
	} else {
		link := strings.TrimRight(strings.TrimSpace(a.cfg.PublicURL), "/") + alerts.Link(s.alert.Kind)
		m = mail.AlertMail(mail.AlertStart{To: s.address, Title: s.subject, Text: s.text, Link: link, Host: host})
	}
	err := mail.New(a.cfg.Mail, a.mailLocalName()).Send(ctx, m)
	var f *mail.Failure
	switch {
	case err == nil:
		return nil
	case errors.As(err, &f):
		why := failedSend(f)
		return &why
	}
	// The settings portal-api runs with name no server or no sender,
	// whatever the resource says.
	return &refuseNotSetUp
}

// refusedAddress is a refused address's sentence once the address is no
// longer kept.
var refusedAddress = refusal{Error: (&mail.Failure{Reason: mail.RecipientRefused}).Code(), Message: "The mail server refused an address."}

// anAddress is an address in the mail server's own words.
var anAddress = regexp.MustCompile(`[^\s<>()\[\],;:"@]+@[^\s<>()\[\],;:"@]+`)

// scrubbed is a refusal as it is kept once the addresses go: a refused
// address's sentence names none, and the server's own words keep none — each
// written as “an address”.
func scrubbed(why *refusal) *refusal {
	if why == nil {
		return nil
	}
	answered := (&mail.Failure{Reason: mail.Answered}).Code()
	switch why.Error {
	case refusedAddress.Error:
		return &refusedAddress
	case answered:
		words, _ := why.Values["words"].(string)
		words = anAddress.ReplaceAllString(words, "an address")
		return &refusal{Error: answered, Values: map[string]any{"words": words}, Message: "The mail server answered: " + words}
	}
	return why
}

// ─── the column mail ─────────────────────────────────────────────────────────

// alertMailView is what the column mail says of an alert's mail: a state
// for each of its sentences, how many addresses it is for and how many it
// was sent to, with failed the reason as a refusal, and the sentence.
type alertMailView struct {
	State     string   `json:"state"`
	Addresses int      `json:"addresses"`
	Sent      int      `json:"sent"`
	Reason    *refusal `json:"reason,omitempty"`
	Message   string   `json:"message"`
}

// addresses is n addresses, in the singular for one.
func addresses(n int) string {
	if n == 1 {
		return "1 address"
	}
	return fmt.Sprintf("%d addresses", n)
}

// view is what the column mail says.
func (m *alertMail) view() alertMailView {
	if m.Kept != nil {
		return *m.Kept
	}
	switch m.State {
	case alertMailNotSetUp:
		return alertMailView{State: m.State, Message: "not sent: mail is not set up"}
	case alertMailOff:
		return alertMailView{State: m.State, Message: "not sent: alert mail is off"}
	case alertMailNoAddress:
		return alertMailView{State: m.State, Message: "not sent: nobody has an address"}
	case alertMailSentRecently:
		return alertMailView{State: m.State, Message: "not sent: one was sent less than a day ago"}
	case alertMailEndedBeforeMail:
		return alertMailView{State: m.State, Message: "not sent: it ended before its mail went"}
	case alertMailFailed:
		return alertMailView{State: m.State, Reason: m.Reason, Message: "could not be sent: " + reasonOf(m.Reason)}
	}
	if !m.Decided {
		return alertMailView{State: alertMailSending, Message: "not sent yet: tried again within 5 minutes"}
	}
	var sent, pending, failed, dropped int
	var why *refusal
	for _, d := range m.To {
		switch d.Start.State {
		case trySent:
			sent++
		case tryPending:
			pending++
		case tryFailed:
			failed++
			why = d.Start.Reason
		case tryDropped:
			dropped++
		}
	}
	total := sent + pending + failed
	switch {
	case total == 0 && m.AdminsUnread:
		return alertMailView{State: alertMailAdminsUnread, Message: "not sent: the admins could not be read"}
	case total == 0 && dropped > 0:
		return alertMailView{State: alertMailEndedBeforeMail, Message: "not sent: it ended before its mail went"}
	case pending > 0 && sent == 0:
		return alertMailView{State: alertMailSending, Addresses: total, Message: "not sent yet: tried again within 5 minutes"}
	case pending > 0:
		return alertMailView{State: alertMailSending, Addresses: total, Sent: sent,
			Message: fmt.Sprintf("sent to %d of %s; the others are tried again within 5 minutes", sent, addresses(total))}
	case failed > 0 && sent == 0:
		return alertMailView{State: alertMailFailed, Addresses: total, Reason: why, Message: "could not be sent: " + reasonOf(why)}
	case failed > 0:
		return alertMailView{State: alertMailFailed, Addresses: total, Sent: sent, Reason: why,
			Message: fmt.Sprintf("sent to %d of %s; could not be sent to the others: %s", sent, addresses(total), reasonOf(why))}
	}
	return alertMailView{State: alertMailSent, Addresses: sent, Sent: sent, Message: "sent to " + addresses(sent)}
}

// reasonOf is a refusal's sentence.
func reasonOf(why *refusal) string {
	if why == nil {
		return ""
	}
	return why.Message
}
