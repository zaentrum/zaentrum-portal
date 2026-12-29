package api

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"net/url"
	"slices"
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
// stand after operator (H.C19), and automations after storage, whatever the
// automations' switch says (R.C38): its page is where it is switched on. Each
// stands in one of the space's groups, platform or diagnostics (H.C6).
var settingsTiles = []model.LaunchTile{
	{Key: "settings.registry", Title: "registry", Description: "Apps, spaces, tiles and addons", Icon: "settings", Href: "/portal/settings", Group: "platform"},
	{Key: "settings.people", Title: "people", Description: "Accounts, invites and rating caps", Icon: "users", Href: "/portal/people", Group: "platform"},
	{Key: "settings.operator", Title: "operator", Description: "Instances, scaling and updates", Icon: "boxes", Href: "/portal/operator", Group: "platform"},
	{Key: "settings.mail", Title: "mail", Description: "Mail server, and what is sent", Icon: "mail", Href: "/portal/mail", Group: "platform"},
	{Key: "settings.alerts", Title: "alerts", Description: "What is watched, and what is wrong", Icon: "bell", Href: "/portal/alerts", Group: "platform"},
	{Key: "settings.backups", Title: "backups", Description: "Backups of the databases, and restoring", Icon: "database-backup", Href: "/portal/backups", Group: "platform"},
	{Key: "settings.storage", Title: "storage", Description: "Volumes, and what takes the room", Icon: "hard-drive", Href: "/portal/storage", Group: "platform"},
	{Key: "settings.automations", Title: "automations", Description: "Flows, runs, decision points", Icon: "workflow", Href: "/portal/automations", Group: "platform"},
	{Key: "settings.logs", Title: "logs", Description: "Every container's logs, redacted", Icon: "scroll-text", Href: "/portal/logs", Group: "diagnostics"},
	{Key: "settings.events", Title: "events", Description: "The event bus and a live tail", Icon: "radio", Href: "/portal/events", Group: "diagnostics"},
	{Key: "settings.database", Title: "database", Description: "Chosen tables, read-only", Icon: "database", Href: "/portal/database", Group: "diagnostics"},
	{Key: "settings.export", Title: "export", Description: "A support bundle, redacted", Icon: "life-buoy", Href: "/portal/export", Group: "diagnostics"},
}

// isSettingsKey reports whether key names the settings space, in any case.
func isSettingsKey(key string) bool {
	return strings.EqualFold(strings.TrimSpace(key), settingsSpace)
}

// addonSetupTiles are the tiles of the group addons (H.C17): one for each
// installed addon whose manifest declares setup sections, by name. It opens
// the addon's checklist. Its state is the addon's to report and the browser's
// to ask (ADR-0010), so the tile holds none here. A registry that can't be
// read costs these tiles, not the launchpad.
func (a *API) addonSetupTiles(ctx context.Context) []model.LaunchTile {
	addons, err := a.addons.ListAddons(ctx)
	if err != nil {
		log.Printf("launchpad: the addons' setup tiles are left out: %v", err)
		return nil
	}
	apps, err := a.addons.ListApps(ctx)
	if err != nil {
		log.Printf("launchpad: the addons' setup tiles are left out: %v", err)
		return nil
	}
	byKey := map[string]model.App{}
	for _, app := range apps {
		byKey[app.Key] = app
	}
	var out []model.LaunchTile
	for _, ad := range addons {
		var d Descriptor
		if len(ad.Manifest) == 0 || json.Unmarshal(ad.Manifest, &d) != nil {
			continue
		}
		setup, err := normaliseSetup(d.Setup)
		if err != nil || setup == nil || len(setup.Sections) == 0 {
			continue
		}
		sections := make([]string, len(setup.Sections))
		for i, sec := range setup.Sections {
			sections[i] = sec.Key
		}
		app := byKey[ad.Key]
		title := app.Title
		if title == "" {
			title = ad.Key
		}
		out = append(out, model.LaunchTile{
			Key: "settings.addon." + ad.Key, Title: title, Icon: app.Icon,
			Href: "/portal/settings/addons/" + url.PathEscape(ad.Key), Group: "addons",
			Setup: &model.LaunchSetup{Addon: ad.Key, Path: setup.Path, Sections: sections},
		})
	}
	slices.SortFunc(out, func(x, y model.LaunchTile) int {
		return cmp.Or(strings.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title)), strings.Compare(x.Key, y.Key))
	})
	return out
}

// withSettings is lp as an admin is answered it: the registry's spaces in
// their order, but one keyed settings, then settings, last, with the
// consoles, the addons' setup tiles and after them the tiles of the registry's
// space settings.
func withSettings(lp model.Launchpad, addons []model.LaunchTile) model.Launchpad {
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
	own := append(slices.Clone(settingsTiles), addons...)
	tiles := make([]model.LaunchTile, 0, len(own)+len(joined))
	for i, t := range own {
		t.Order = (i + 1) * 10
		t.Open = "inline"
		tiles = append(tiles, t)
	}
	tiles = append(tiles, joined...)
	out.Spaces = append(out.Spaces, model.LaunchSpace{Key: settingsSpace, Title: settingsSpace, Order: last + 10, Tiles: tiles})
	return out
}
