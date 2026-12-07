package mail

import "time"

// The kinds of an alert's mail, as the log names them: “an alert”, “an
// alert's end”.
const (
	KindAlert    = "alert"
	KindAlertEnd = "alert's end"
)

// alertFooter says why the mail came, for the platform at host.
func alertFooter(host string) string {
	return "You get this mail because you are an admin of " + host + ", or your address is in its alert settings."
}

// AlertStart is what the mail of an alert that started says: its title and
// its text as they were then, and the page that explains it, whole.
type AlertStart struct {
	To, Title, Text, Link, Host string
}

// AlertMail is the mail of an alert that started.
func AlertMail(a AlertStart) Message {
	return Message{
		Kind:    KindAlert,
		To:      a.To,
		Subject: a.Title,
		Text:    paragraphs(a.Text, "See it: "+a.Link, alertFooter(a.Host)),
	}
}

// AlertEnd is what the mail of an alert that ended says: its last title, the
// sentence of its end, and when it started and ended.
type AlertEnd struct {
	To, Title, Text, Host string
	Started, Ended        time.Time
}

// AlertEndMail is the mail of an alert that ended.
func AlertEndMail(e AlertEnd) Message {
	return Message{
		Kind:    KindAlertEnd,
		To:      e.To,
		Subject: "Ended: " + e.Title,
		Text: paragraphs(e.Text, "It started on "+When(e.Started)+" and ended on "+When(e.Ended)+".",
			alertFooter(e.Host)),
	}
}
