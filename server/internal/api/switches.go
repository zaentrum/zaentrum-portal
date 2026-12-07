package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The switch of each contribution an addon adds to the apps, and an admin's
// approval of one that waits (19.C3, chapter 19, section 19.4.4).
//
// Settings, addons lists an addon's contributions, each with where it goes,
// its title, whether it waits for approval and its switch; portal-api declares
// the same to zae, as `zae portal contributions`, `contributions on`, `off`
// and `approve` (contributionCommands). A contribution is on once it is
// approved, and an admin switches it off and on again; off, no app is
// answered it, approved or not (model.Answerable). An approval approves what
// waits as the manifest the registry keeps declares it now, and names that
// manifest's hash as the list showed it: where the addon was refreshed since,
// nothing is approved, 409, so no admin approves more than they were shown.
// Removing the addon removes its contributions with their switches.

// contributionRow is one contribution as settings, addons and zae list it:
// the addon's key, the contribution as the install's check lists it — where
// it goes, its title, what it is handed, its role, and whether it waits for
// approval — and its switch.
type contributionRow struct {
	Addon string `json:"addon"`
	contributionView
	On bool `json:"on"`
}

// addonContributions is what an addon adds to the apps, as a list for one
// addon answers it: the addon's key, the hash of the manifest the
// contributions hold for, which an approval names, and the contributions.
type addonContributions struct {
	Addon          string            `json:"addon"`
	ManifestSHA256 string            `json:"manifestSha256"`
	Contributions  []contributionRow `json:"contributions"`
}

// contributionRows are what an addon adds to the apps, in the order its
// manifest declares them, as they hold for the manifest the registry keeps:
// the section the install accepted, and what the registry keeps of each.
func contributionRows(ad model.Addon) []contributionRow {
	out := []contributionRow{}
	section, ok := storedApps(ad.Manifest)
	if !ok {
		return out
	}
	kept := make(map[string]model.AddonContribution, len(ad.Contributions))
	for _, c := range ad.Contributions {
		kept[c.Key] = c
	}
	for _, c := range (appsReading{section: section}).adds(ad.Contributions) {
		out = append(out, contributionRow{Addon: ad.Key, contributionView: c, On: kept[c.Key].On})
	}
	return out
}

// listContributions handles GET /api/portal/contributions: every addon's
// contributions to the apps, the addons in the order they were installed.
func (a *API) listContributions(w http.ResponseWriter, r *http.Request) {
	addons, err := a.addons.ListAddons(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	out := []contributionRow{}
	for _, ad := range addons {
		out = append(out, contributionRows(ad)...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"contributions": out})
}

// getAddonContributions handles GET /api/portal/addons/{addon}/contributions:
// what one addon adds to the apps, with the hash of the manifest it holds
// for; with waits=true only what waits for approval, as zae shows it before
// it approves.
func (a *API) getAddonContributions(w http.ResponseWriter, r *http.Request) {
	ad, ok := a.contributingAddon(w, r)
	if !ok {
		return
	}
	out := addonContributionsOf(*ad)
	if r.URL.Query().Get("waits") == "true" {
		waiting := []contributionRow{}
		for _, c := range out.Contributions {
			if c.Waits {
				waiting = append(waiting, c)
			}
		}
		out.Contributions = waiting
	}
	writeJSON(w, http.StatusOK, out)
}

func addonContributionsOf(ad model.Addon) addonContributions {
	return addonContributions{Addon: ad.Key, ManifestSHA256: ad.ManifestSHA256, Contributions: contributionRows(ad)}
}

// contributingAddon is the addon the route names, or a 404 where the registry
// holds none of that key.
func (a *API) contributingAddon(w http.ResponseWriter, r *http.Request) (*model.Addon, bool) {
	key := chi.URLParam(r, "addon")
	ad, err := a.addons.GetAddon(r.Context(), key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, fmt.Sprintf("no addon %q is installed", key), http.StatusNotFound)
		return nil, false
	case err != nil:
		serverError(w, err)
		return nil, false
	}
	return ad, true
}

// maxContributionBody bounds the body of a switch and of an approval.
const maxContributionBody = 4 << 10

// switchContribution handles PATCH
// /api/portal/addons/{addon}/contributions/{key} {"on": true|false}: the
// switch of one contribution, and nothing else of it or of another. It
// answers the contribution as it is then.
func (a *API) switchContribution(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On *bool `json:"on"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxContributionBody)
	if !decode(w, r, &body) {
		return
	}
	if body.On == nil {
		badRequest(w, "on is the contribution's switch: true or false")
		return
	}
	addon, key := chi.URLParam(r, "addon"), chi.URLParam(r, "key")
	if _, err := a.addons.SetContributionOn(r.Context(), addon, key, *body.On); err != nil {
		contributionRefused(w, addon, key, err)
		return
	}
	ad, ok := a.contributingAddon(w, r)
	if !ok {
		return
	}
	for _, c := range contributionRows(*ad) {
		if c.Key == key {
			writeJSON(w, http.StatusOK, c)
			return
		}
	}
	contributionRefused(w, addon, key, store.ErrNoContribution)
}

// changedSinceListed is what an approval answers where the addon adds to the
// apps from another manifest than the one the list it approves from showed.
const changedSinceListed = "what the addon adds to the apps changed since it was listed: its manifest is not the one the list showed, so nothing is approved — list it again, and approve what that list shows"

// approveContributions handles POST
// /api/portal/addons/{addon}/contributions/approve {"manifestSha256": …,
// "key"?: …}: an admin's approval of the addon's contributions that wait —
// every one, or with key that one alone — in their slot, with what they are
// handed and for whom they are answered, as the manifest declares them now.
// manifestSha256 is the hash the list answered of the manifest it showed;
// where the registry keeps another, nothing is approved, 409. It answers the
// addon's contributions as they are then.
func (a *API) approveContributions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ManifestSHA256 string `json:"manifestSha256"`
		Key            string `json:"key"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxContributionBody)
	if !decode(w, r, &body) {
		return
	}
	body.ManifestSHA256 = strings.TrimSpace(body.ManifestSHA256)
	switch {
	case body.ManifestSHA256 == "":
		badRequest(w, "an approval approves what a list showed: send the manifestSha256 that list answered")
		return
	case badHash(body.ManifestSHA256) != "":
		badRequest(w, "manifestSha256 is no hash a list answers: 64 lowercase hexadecimal digits")
		return
	}
	addon := chi.URLParam(r, "addon")
	if _, err := a.addons.ApproveWaiting(r.Context(), addon, body.ManifestSHA256, body.Key); err != nil {
		contributionRefused(w, addon, body.Key, err)
		return
	}
	ad, ok := a.contributingAddon(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, addonContributionsOf(*ad))
}

// contributionRefused answers why a switch or an approval changed nothing.
func contributionRefused(w http.ResponseWriter, addon, key string, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, fmt.Sprintf("no addon %q is installed", addon), http.StatusNotFound)
	case errors.Is(err, store.ErrNoContribution):
		http.Error(w, fmt.Sprintf("the addon %q adds no contribution %q to the apps", addon, key), http.StatusNotFound)
	case errors.Is(err, store.ErrManifestChanged):
		http.Error(w, changedSinceListed, http.StatusConflict)
	default:
		serverError(w, err)
	}
}

// contributionCommands are what portal-api declares to zae of the switches
// and approval (19.4.4, ADR-0025), in the words of chapter 19, section 19.13:
// the list's columns, where a contribution goes, whether it is approved or
// waits, whether it is on, and the question an approval asks.
func contributionCommands() []Command {
	addon := Param{Name: "addon", In: "path", Required: true, Positional: true, Summary: "the addon's key"}
	key := Param{Name: "key", In: "path", Required: true, Positional: true, Summary: "the contribution's key"}
	const (
		approved = `{"heading": "approved", "path": "waits", "values": {"false": "approved", "true": "waiting"}}`
		on       = `{"heading": "on", "path": "on", "values": {"true": "on", "false": "off"}}`
	)
	row := `{"fields": [{"label": "addon", "path": "addon"}, {"label": "key", "path": "key"},
		{"label": "where", "path": "where"}, {"label": "title", "path": "title"},
		{"label": "approved", "path": "waits", "values": {"false": "approved", "true": "waiting"}},
		{"label": "on", "path": "on", "values": {"true": "on", "false": "off"}}]}`
	return []Command{
		{
			Name: "contributions", Summary: "every addon's contributions to the apps: where each goes, its title, whether it is approved or waits, and whether it is on",
			Method: http.MethodGet, Path: "/contributions", Role: "admin",
			Output: raw(`{"items": "contributions", "columns": [{"heading": "addon", "path": "addon"}, {"heading": "key", "path": "key"},
				{"heading": "where", "path": "where"}, {"heading": "title", "path": "title"}, ` + approved + `, ` + on + `]}`),
		},
		{
			Name: "contributions on", Summary: "switches a contribution on: once it is approved, the apps are answered it",
			Method: http.MethodPatch, Path: "/addons/{addon}/contributions/{key}", Role: "admin",
			Params: []Param{addon, key}, Body: raw(`{"on": true}`), Output: raw(row),
		},
		{
			Name: "contributions off", Summary: "switches a contribution off: no app is answered it",
			Method: http.MethodPatch, Path: "/addons/{addon}/contributions/{key}", Role: "admin",
			Params: []Param{addon, key}, Body: raw(`{"on": false}`), Output: raw(row),
		},
		{
			Name: "contributions approve", Summary: "approves the contributions of one addon that wait, after showing what each is handed",
			Method: http.MethodPost, Path: "/addons/{addon}/contributions/approve", Role: "admin",
			Params: []Param{addon},
			Body:   raw(`{"manifestSha256": "{plan.manifestSha256}"}`),
			Confirm: raw(`{"plan": {"path": "/addons/{addon}/contributions?waits=true", "output": {"sections": [
				{"title": "waits for your approval", "when": {"path": "contributions", "set": true}, "items": "contributions", "columns": [
					{"heading": "key", "path": "key"}, {"heading": "where", "path": "where"}, {"heading": "title", "path": "title"},
					{"heading": "handed", "path": "handed"}, {"heading": "", "path": "role", "values": {"admin": "admins only", "user": ""}}]},
				{"lines": [{"text": "approve what {addon} adds to the apps?"}]}]}}}`),
			Output: raw(`{"items": "contributions", "columns": [{"heading": "key", "path": "key"}, {"heading": "where", "path": "where"},
				{"heading": "title", "path": "title"}, ` + approved + `, ` + on + `]}`),
		},
	}
}

// raw is a part of a declared command, written as JSON in the code: compact,
// as a descriptor is served.
func raw(s string) json.RawMessage {
	return canonicalJSON(json.RawMessage(s))
}
