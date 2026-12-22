package api

import "net/http"

// alertCommands are what portal-api declares to zae of the platform's alerts
// (R.C25, the chapter's section The alerts page), in the words of its section
// Words. A threshold's sentence, what the status says now, whether an alert is
// active and what became of its mail come ready in the answer, as zae puts
// together no words of its own.
func alertCommands() []Command {
	in := func(name, typ, summary string) Param {
		return Param{Name: name, In: "body", Type: typ, Summary: summary}
	}
	return []Command{
		{
			Name: "alerts", Summary: "what is watched, and the alerts of the last 90 days, the active ones first",
			Method: http.MethodGet, Path: "/alerts", Role: "admin",
			Output: raw(`{"sections": [
				{"when": {"path": "reason", "is": ["no-operator"]}, "lines": [{"text": "This platform is not run by the operator, so nothing watches it from here."}]},
				{"title": "what is watched", "when": {"path": "available", "is": [true]}, "items": "watched",
					"columns": [
						{"heading": "alert", "path": "kind", "values": {
							"part-not-ready": "A part is not ready", "volume-full": "A volume is almost full",
							"certificate-ends": "The certificate ends soon", "no-good-backup": "No good backup",
							"update-failed": "An update failed"}},
						{"heading": "when", "path": "when"},
						{"heading": "now", "path": "now.message"}]},
				{"title": "alerts", "when": {"path": "available", "is": [true]},
					"lines": [{"text": "No alert is active.", "when": {"path": "alerts", "set": false}}],
					"items": "alerts",
					"columns": [
						{"heading": "id", "path": "id"},
						{"heading": "state", "path": "state"},
						{"heading": "title", "path": "title"},
						{"heading": "started", "path": "startedAt", "format": "date"},
						{"heading": "ended", "path": "endedAt", "format": "date"},
						{"heading": "mail", "path": "mail.message"}]}]}`),
		},
		{
			Name: "alerts set", Summary: "changes what it is given of the thresholds and of alert mail, and keeps the rest",
			Method: http.MethodPatch, Path: "/alerts/settings", Role: "admin",
			Params: []Param{
				in("partNotReadyMinutes", "int", "after how many minutes a part that is not ready is an alert, 1 to 1440"),
				in("volumeFullPercent", "int", "at how many percent full a volume is an alert, 50 to 99"),
				in("certificateDays", "int", "within how many days of its end the certificate is an alert, 1 to 90"),
				in("backupAgeDays", "int", "after how many days without a good backup there is an alert, 1 to 30"),
				in("mail", "bool", "whether alerts are mailed"),
			},
			Body: raw(`{"partNotReadyMinutes": "{partNotReadyMinutes}", "volumeFullPercent": "{volumeFullPercent}",
				"certificateDays": "{certificateDays}", "backupAgeDays": "{backupAgeDays}", "mail": "{mail}"}`),
			Confirm: raw(`{}`), Output: raw(`{"lines": [{"text": "Saved."}]}`),
		},
		{
			Name: "alerts read", Summary: "marks an alert as seen by you, as the bell does",
			Method: http.MethodPost, Path: "/alerts/{id}/read", Role: "admin",
			Params: []Param{{Name: "id", In: "path", Required: true, Positional: true, Summary: "the alert's id, as alerts lists it"}},
		},
		{
			Name: "alerts read-all", Summary: "marks every alert as seen by you, as the bell does",
			Method: http.MethodPost, Path: "/alerts/read-all", Role: "admin",
		},
	}
}
