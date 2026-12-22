package api

import "net/http"

// backupCommands are what portal-api declares to zae of the platform's backups
// (R.C18, the chapter's section The backups' interface), in the words of its
// section Words. A restore is not among them: it stops portal-api, so zae
// compiles it in (ADR-0025).
//
// `backups now --wait` prints what `backups` prints, not the chapter's two
// sentences for how it ended: a wait has one output, printed where it ends and
// where its time is up alike, and a sentence's when holds one path, so it
// cannot tell the backup asked for from the one before it.
func backupCommands() []Command {
	in := func(name, typ, summary string) Param {
		return Param{Name: name, In: "body", Type: typ, Summary: summary}
	}
	return []Command{
		{
			Name: "backups", Summary: "where the backups stand, and the backups on the claim, the newest first",
			Method: http.MethodGet, Path: "/backups", Role: "admin",
			Output: raw(`{"sections": [
				{"when": {"path": "reason", "is": ["no-operator"]}, "lines": [{"text": "This platform is not run by the operator, so its backups cannot be read from here."}]},
				{"when": {"path": "reason", "is": ["external-databases"]}, "lines": [{"text": "The databases run outside the platform. Back them up where they run."}]},
				{"when": {"path": "available", "is": [true]},
					"lines": [
						{"text": "backups of {platform} · {schedule}, the cluster's time · the newest {retention} kept · claim {claim.name}, {claim.freeBytes|bytes} free",
							"when": {"path": "claim.freeBytes", "not": [null]}},
						{"text": "backups of {platform} · {schedule}, the cluster's time · the newest {retention} kept · claim {claim.name}",
							"when": {"path": "claim.freeBytes", "is": [null]}},
						{"text": "a backup runs", "when": {"path": "state", "is": ["running"]}},
						{"text": "the last backup failed: {failure.reason}", "when": {"path": "state", "is": ["failed"]}},
						{"text": "backups are off", "when": {"path": "state", "is": ["off"]}},
						{"text": "last backup: {last.name}, {last.at|age} ago", "when": {"path": "last", "set": true}},
						{"text": "no backup yet: the first runs on the schedule", "when": {"path": "last", "set": false}}],
					"items": "backups",
					"columns": [
						{"heading": "name", "path": "name"},
						{"heading": "made", "path": "madeAt", "format": "date"},
						{"heading": "size", "path": "bytes", "format": "bytes"},
						{"heading": "version", "path": "version", "values": {"": "version unknown"}},
						{"heading": "state", "path": "whole", "values": {"true": "whole", "false": "incomplete"}},
						{"heading": "restore", "path": "restorable", "values": {"not-comparable": "not comparable"}}]}]}`),
		},
		{
			Name: "backups look", Summary: "has the operator read what the backups' claim holds",
			Method: http.MethodPost, Path: "/backups/look", Role: "admin",
			Output: raw(`{"lines": [{"text": "the backups' claim is being read"}]}`),
			Wait: raw(`{"read": {"path": "/backups"}, "until": {"path": "claim.request", "is": "{answer.request}"},
				"as": "backups", "limit": "2m"}`),
		},
		{
			Name: "backups now", Summary: "makes a backup now",
			Method: http.MethodPost, Path: "/backups", Role: "admin",
			Output: raw(`{"lines": [{"text": "a backup was asked for"}]}`),
			Wait: raw(`{"read": {"path": "/backups"}, "until": {"path": "request", "is": "{answer.request}"},
				"failed": {"path": "state", "is": ["failed"]}, "as": "backups"}`),
		},
		{
			Name: "backups set", Summary: "changes what it is given of the backups' settings, and keeps the rest",
			Method: http.MethodPatch, Path: "/backups", Role: "admin",
			Params: []Param{
				in("enabled", "bool", "whether backups are made on the schedule"),
				in("schedule", "string", "when a backup is made, as a cron schedule in the cluster's time; empty for every day"),
				in("keep", "int", "how many of the newest backups are kept, 1 to 365"),
				in("claim", "string", "the claim that holds the backups; empty for the platform's own"),
			},
			Body:    raw(`{"enabled": "{enabled}", "schedule": "{schedule}", "retention": "{keep}", "claimName": "{claim}"}`),
			Confirm: raw(`{}`),
			Output: raw(`{"lines": [{"text": "backups: {enabled} · {schedule} · the newest {retention} kept · claim {claimName}",
				"values": {"enabled": {"true": "on", "false": "off"}, "claimName": {"": "the platform's own"}}}]}`),
		},
	}
}
