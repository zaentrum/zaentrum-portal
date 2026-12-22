package api

import "net/http"

// What `backups` prints: a sentence where there is nothing to say of backups,
// else where they stand and the backups on the claim.
const (
	backupsUnreadable = `{"when": {"path": "reason", "is": ["no-operator"]}, "lines": [{"text": "This platform is not run by the operator, so its backups cannot be read from here."}]},
		{"when": {"path": "reason", "is": ["external-databases"]}, "lines": [{"text": "The databases run outside the platform. Back them up where they run."}]}`
	backupsStand = `"lines": [
			{"text": "backups of {platform} · {scheduleText} · the newest {retention} kept · claim {claim.name}, {claim.freeBytes|bytes} free",
				"when": {"path": "claim.freeBytes", "not": [null]}},
			{"text": "backups of {platform} · {scheduleText} · the newest {retention} kept · claim {claim.name}",
				"when": {"path": "claim.freeBytes", "is": [null]}},
			{"text": "a backup runs", "when": {"path": "state", "is": ["running"]}},
			{"text": "the last backup failed: {failure.reason}", "when": {"path": "state", "is": ["failed"]}},
			{"text": "backups are off", "when": {"path": "state", "is": ["off"]}},
			{"text": "last backup: {last.name}, {last.at|age} ago", "when": {"path": "last", "set": true}},
			{"text": "no backup yet: the first runs on the schedule", "when": {"path": "last", "set": false}},
			{"text": "next backup: {nextRun|date}", "when": {"path": "nextRun", "set": true}},
			{"text": "time zone refused: {timeZoneRefused}", "when": {"path": "timeZoneRefused", "set": true}},
			{"text": "waiting schedule: {waitingScheduleText}", "when": {"path": "waitingScheduleText", "set": true}}],
		"items": "backups",
		"columns": [
			{"heading": "name", "path": "name"},
			{"heading": "made", "path": "madeAt", "format": "date"},
			{"heading": "size", "path": "bytes", "format": "bytes"},
			{"heading": "version", "path": "version", "values": {"": "version unknown"}},
			{"heading": "state", "path": "whole", "values": {"true": "whole", "false": "incomplete"}},
			{"heading": "restore", "path": "restorable", "values": {"not-comparable": "not comparable"}}]`
)

// backupNowOutput is what `backups now --wait` prints of GET /backups. How the
// backup ended is said only of the read that answers the request asked for.
// Every other read, the last one where the time is up, prints what `backups`
// prints. A zae that compares "{answer.request}" as it is written prints that
// of every read.
const backupNowOutput = `{"sections": [` + backupsUnreadable + `,
	{"when": {"path": "request", "not": ["{answer.request}", null]}, ` + backupsStand + `},
	{"when": {"path": "request", "is": ["{answer.request}"]}, "lines": [
		{"text": "a backup was made: {last.name}, {last.bytes|bytes}", "when": {"path": "state", "is": ["ok"]}},
		{"text": "the backup failed: {failure.reason}", "when": {"path": "state", "is": ["failed"]}},
		{"text": "a backup runs", "when": {"path": "state", "is": ["running"]}},
		{"text": "backups are off", "when": {"path": "state", "is": ["off"]}},
		{"text": "last backup: {last.name}, {last.at|age} ago", "when": {"path": "state", "is": ["old"]}},
		{"text": "no backup yet: the first runs on the schedule", "when": {"path": "state", "is": ["none-yet"]}}]}]}`

// backupCommands are what portal-api declares to zae of the platform's backups
// (R.C18, the chapter's section The backups' interface), in the words of its
// section Words. A restore is not among them: it stops portal-api, so zae
// compiles it in (ADR-0025).
func backupCommands() []Command {
	in := func(name, typ, summary string) Param {
		return Param{Name: name, In: "body", Type: typ, Summary: summary}
	}
	return []Command{
		{
			Name: "backups", Summary: "where the backups stand, and the backups on the claim, the newest first",
			Method: http.MethodGet, Path: "/backups", Role: "admin",
			Output: raw(`{"sections": [` + backupsUnreadable + `,
				{"when": {"path": "available", "is": [true]}, ` + backupsStand + `}]}`),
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
				"failed": {"path": "state", "is": ["failed"]}, "output": ` + backupNowOutput + `}`),
		},
		{
			Name: "backups set", Summary: "changes what it is given of the backups' settings, and keeps the rest",
			Method: http.MethodPatch, Path: "/backups", Role: "admin",
			Params: []Param{
				in("enabled", "bool", "whether backups are made on the schedule"),
				in("schedule", "string", "when a backup is made, as a cron schedule in the schedule's time zone, else the cluster's; empty for every day"),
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
