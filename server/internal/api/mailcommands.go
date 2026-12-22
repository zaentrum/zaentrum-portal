package api

import "net/http"

// mailCommands are what portal-api declares to zae of the platform's mail
// (R.C24, the chapter's section Mail from a terminal), in the words of the
// mail page. The password is a secret input that is not required: zae asks
// for it only when its flag is given, and leaves it out of the body
// otherwise, so that the one kept stays.
func mailCommands() []Command {
	in := func(name, typ, summary string) Param {
		return Param{Name: name, In: "body", Type: typ, Summary: summary}
	}
	port := in("port", "int", "the server's port; none for the encryption's own")
	port.Clear = raw(`"none"`)
	password := in("password", "string", "the user's password, asked for when the flag is given; left out, the one kept stays; needed for another server, port or user, or a weaker encryption")
	password.Secret = true
	return []Command{
		{
			Name: "mail", Summary: "the mail server and the sender, whether mail is set up and ready, and whom alerts are mailed to",
			Method: http.MethodGet, Path: "/mail", Role: "admin",
			Output: raw(`{"fields": [{"label": "server", "path": "host"}, {"label": "port", "path": "port"},
				{"label": "encryption", "path": "encryption", "values": {"starttls": "STARTTLS", "tls": "TLS from the start"}},
				{"label": "address", "path": "from"}, {"label": "name", "path": "fromName"}, {"label": "user", "path": "user"},
				{"label": "password", "path": "passwordSet", "values": {"true": "kept", "false": "none"},
					"when": {"path": "secretMissing", "is": [false]}},
				{"label": "set up", "path": "setUp", "values": {"true": "yes", "false": "no"}},
				{"label": "ready", "path": "ready", "values": {"true": "yes", "false": "no"}},
				{"label": "mail alerts", "path": "alertMail", "values": {"true": "yes", "false": "no"}},
				{"label": "further addresses", "path": "alertsTo"}],
				"sections": [
					{"when": {"path": "secretMissing", "is": [true]}, "lines": [{"text": "The mail server's password is missing. Type it again."}]},
					{"title": "alerts go to", "when": {"path": "recipients.admins", "set": true}, "items": "recipients.admins", "columns": [
						{"heading": "who", "path": "name"}, {"heading": "address", "path": "address", "values": {"": "no address"}}]},
					{"when": {"path": "identity", "is": ["external"]}, "lines": [{"text": "The platform cannot see who the admins are with your identity provider. Alert mail goes to the further addresses."}]}]}`),
		},
		{
			Name: "mail set", Summary: "changes what it is given of the mail server and the sender, and keeps the rest",
			Method: http.MethodPatch, Path: "/mail", Role: "admin",
			Params: []Param{
				in("host", "string", "the mail server's name or address"), port,
				in("encryption", "string", "starttls, tls or none"), in("from", "string", "the sender's address"),
				in("fromName", "string", "the sender's name"), in("user", "string", "the user to sign in with; empty for none"),
				password,
				in("alertsTo", "list", "a further address alerts go to, once for each; given once and empty for none"),
			},
			Body: raw(`{"host": "{host}", "port": "{port}", "encryption": "{encryption}", "from": "{from}",
				"fromName": "{fromName}", "user": "{user}", "password": "{password}", "alertsTo": "{alertsTo}"}`),
			Confirm: raw(`{}`), Output: raw(`{"lines": [{"text": "Saved."}]}`),
		},
		{
			Name: "mail test", Summary: "sends the test mail to an address",
			Method: http.MethodPost, Path: "/mail/test", Role: "admin",
			Params: []Param{{Name: "address", In: "body", Required: true, Positional: true, Summary: "where the test mail goes"}},
			Body:   raw(`{"to": "{address}"}`), Output: raw(`{"lines": [{"text": "{message}"}]}`),
		},
		{
			Name: "mail remove", Summary: "removes the mail settings: the platform stops sending mail, and the settings and the password are deleted",
			Method: http.MethodDelete, Path: "/mail", Role: "admin", Confirm: raw(`{}`),
		},
	}
}
