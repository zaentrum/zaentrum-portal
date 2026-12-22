package api

import (
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// The settings space (H.C4, spec/portal/home.md): the portal's own, last in
// the launchpad's answer and for admins alone, with the consoles the portal
// opens inside the shell as its tiles. A space of the registry that took the
// key settings before the registry refused it gives its tiles to this one,
// after the consoles, so nothing an admin could open is lost.
const settingsSpace = "settings"

// settingsRefusal is the sentence a write of the space settings is refused
// with.
const settingsRefusal = "settings is the portal's own space. Choose another key."

// settingsTiles are the consoles, in the specification's order and words: a
// name as the tile shows it, in lowercase, and a description in sentence
// case. None has a badge or a status (H.C9). mail, alerts, backups and storage
// stand after operator (H.C19).
var settingsTiles = []model.LaunchTile{
	{Key: "settings.registry", Title: "registry", Description: "Apps, spaces, tiles and addons", Icon: "settings", Href: "/portal/settings"},
	{Key: "settings.people", Title: "people", Description: "Accounts, invites and rating caps", Icon: "users", Href: "/portal/people"},
	{Key: "settings.operator", Title: "operator", Description: "Instances, scaling and updates", Icon: "boxes", Href: "/portal/operator"},
	{Key: "settings.mail", Title: "mail", Description: "Mail server, and what is sent", Icon: "mail", Href: "/portal/mail"},
	{Key: "settings.alerts", Title: "alerts", Description: "What is watched, and what is wrong", Icon: "bell", Href: "/portal/alerts"},
	{Key: "settings.backups", Title: "backups", Description: "Backups of the databases, and restoring", Icon: "database-backup", Href: "/portal/backups"},
	{Key: "settings.storage", Title: "storage", Description: "Volumes, and what takes the room", Icon: "hard-drive", Href: "/portal/storage"},
	{Key: "settings.logs", Title: "logs", Description: "Every container's logs, redacted", Icon: "scroll-text", Href: "/portal/logs"},
	{Key: "settings.events", Title: "events", Description: "The event bus and a live tail", Icon: "radio", Href: "/portal/events"},
	{Key: "settings.database", Title: "database", Description: "Chosen tables, read-only", Icon: "database", Href: "/portal/database"},
	{Key: "settings.export", Title: "export", Description: "A support bundle, redacted", Icon: "life-buoy", Href: "/portal/export"},
}

// isSettingsKey reports whether key names the settings space, in any case.
func isSettingsKey(key string) bool {
	return strings.EqualFold(strings.TrimSpace(key), settingsSpace)
}

// withSettings is lp as an admin is answered it: the registry's spaces in
// their order, but one keyed settings, then settings, last, with the
// consoles and after them the tiles of the registry's space settings.
func withSettings(lp model.Launchpad) model.Launchpad {
	out := model.Launchpad{Spaces: []model.LaunchSpace{}}
	var joined []model.LaunchTile
	last := 0
	for _, sp := range lp.Spaces {
		if isSettingsKey(sp.Key) {
			joined = append(joined, sp.Tiles...)
			continue
		}
		out.Spaces = append(out.Spaces, sp)
		last = max(last, sp.Order)
	}
	tiles := make([]model.LaunchTile, 0, len(settingsTiles)+len(joined))
	for i, t := range settingsTiles {
		t.Order = (i + 1) * 10
		t.Open = "inline"
		tiles = append(tiles, t)
	}
	tiles = append(tiles, joined...)
	out.Spaces = append(out.Spaces, model.LaunchSpace{Key: settingsSpace, Title: settingsSpace, Order: last + 10, Tiles: tiles})
	return out
}
