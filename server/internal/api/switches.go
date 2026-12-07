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
// manifest's hash and the fingerprint of what waited, as the list showed
// them: where the addon was refreshed since, or what waits changed under the
// same manifest, nothing is approved, 409, so no admin approves more than
// they were shown.
// Removing the addon removes its contributions with their switches.

// contributionRow is one contribution as settings, addons and zae list it:
// the addon's key, the contribution as the install's check lists it — where
// it goes, its title, what it is handed, its role, and whether it waits for
// approval — its switch, and the fingerprint of what of it waits, which the
// portal's approve of it names (model.WaitingFingerprint).
type contributionRow struct {
	Addon string `json:"addon"`
	contributionView
	On            bool   `json:"on"`
	WaitingSHA256 string `json:"waitingSha256"`
}

// addonContributions is what an addon adds to the apps, as a list for one
// addon answers it: the addon's key, the hash of the manifest the
// contributions hold for and the fingerprint of what of them waits, which an
// approval names, and the contributions.
type addonContributions struct {
	Addon          string            `json:"addon"`
	ManifestSHA256 string            `json:"manifestSha256"`
	WaitingSHA256  string            `json:"waitingSha256"`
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
		out = append(out, contributionRow{Addon: ad.Key, contributionView: c, On: kept[c.Key].On,
			WaitingSHA256: model.WaitingFingerprint(ad.Contributions, c.Key)})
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
	return addonContributions{Addon: ad.Key, ManifestSHA256: ad.ManifestSHA256,
		WaitingSHA256: model.WaitingFingerprint(ad.Contributions, ""), Contributions: contributionRows(ad)}
}

// getContribution handles GET /api/portal/addons/{addon}/contributions/{key}:
// one contribution as the list has it, which zae shows before it switches one
// on.
func (a *API) getContribution(w http.ResponseWriter, r *http.Request) {
	ad, ok := a.contributingAddon(w, r)
	if !ok {
		return
	}
	key := chi.URLParam(r, "key")
	for _, c := range contributionRows(*ad) {
		if c.Key == key {
			writeJSON(w, http.StatusOK, c)
			return
		}
	}
	contributionRefused(w, ad.Key, key, store.ErrNoContribution)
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
// apps from another manifest than the one the list it approves from showed;
// waitingChangedSinceListed, where what waits is not what that list showed,
// under the same manifest.
const (
	changedSinceListed        = "what the addon adds to the apps changed since it was listed: its manifest is not the one the list showed, so nothing is approved — list it again, and approve what that list shows"
	waitingChangedSinceListed = "what waits for your approval changed since it was listed: it is not what the list showed, so nothing is approved — list it again, and approve what that list shows"
)

// approvedAnswer is what an approval answers: the addon's contributions as
// they are then, and the keys it approved, none where nothing waited.
type approvedAnswer struct {
	addonContributions
	Approved []string `json:"approved"`
}

// approveContributions handles POST
// /api/portal/addons/{addon}/contributions/approve {"manifestSha256": …,
// "waitingSha256": …, "key"?: …}: an admin's approval of the addon's
// contributions that wait — every one, or with key that one alone — in their
// slot, with what they are handed and for whom they are answered, as the
// manifest declares them now. manifestSha256 is the hash the list answered of
// the manifest it showed, and waitingSha256 the fingerprint it answered of
// what waited, of key's alone where it names one: where the registry keeps
// another manifest, or what waits is not what the fingerprint names, nothing
// is approved, 409. It answers the addon's contributions as they are then,
// and in approved the keys it approved: none where nothing waited.
func (a *API) approveContributions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ManifestSHA256 string `json:"manifestSha256"`
		WaitingSHA256  string `json:"waitingSha256"`
		Key            string `json:"key"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxContributionBody)
	if !decode(w, r, &body) {
		return
	}
	body.ManifestSHA256, body.WaitingSHA256 = strings.TrimSpace(body.ManifestSHA256), strings.TrimSpace(body.WaitingSHA256)
	switch {
	case body.ManifestSHA256 == "" || body.WaitingSHA256 == "":
		badRequest(w, "an approval approves what a list showed: send the manifestSha256 and the waitingSha256 that list answered")
		return
	case badHash(body.ManifestSHA256) != "" || badHash(body.WaitingSHA256) != "":
		badRequest(w, "manifestSha256 and waitingSha256 are hashes a list answers: 64 lowercase hexadecimal digits each")
		return
	}
	addon := chi.URLParam(r, "addon")
	_, approved, err := a.addons.ApproveWaiting(r.Context(), addon, body.ManifestSHA256, body.WaitingSHA256, body.Key)
	if err != nil {
		contributionRefused(w, addon, body.Key, err)
		return
	}
	ad, ok := a.contributingAddon(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, approvedAnswer{addonContributions: addonContributionsOf(*ad), Approved: approved})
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
	case errors.Is(err, store.ErrWaitingChanged):
		http.Error(w, waitingChangedSinceListed, http.StatusConflict)
	default:
		serverError(w, err)
	}
}

// contributionCommands are what portal-api declares to zae of the switches
// and approval (19.4.4, ADR-0025), in the words of chapter 19, section 19.13:
// the list's columns, where a contribution goes, whether it is approved or
// waits, whether it is on, and the question an approval asks. Each that
// changes something asks first: on after showing the contribution it hands
// the addon's data to again, off without a plan, and approve after showing
// what waits, naming in its call the manifest and what waited as its plan
// showed them.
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
			Confirm: raw(`{"plan": {"path": "/addons/{addon}/contributions/{key}", "output": {"fields": [
				{"label": "where", "path": "where"}, {"label": "title", "path": "title"}, {"label": "handed", "path": "handed"},
				{"label": "", "path": "role", "values": {"admin": "admins only"}, "when": {"path": "role", "is": ["admin"]}}]}}}`),
		},
		{
			Name: "contributions off", Summary: "switches a contribution off: no app is answered it",
			Method: http.MethodPatch, Path: "/addons/{addon}/contributions/{key}", Role: "admin",
			Params: []Param{addon, key}, Body: raw(`{"on": false}`), Output: raw(row), Confirm: raw(`{}`),
		},
		{
			Name: "contributions approve", Summary: "approves the contributions of one addon that wait, after showing what each is handed",
			Method: http.MethodPost, Path: "/addons/{addon}/contributions/approve", Role: "admin",
			Params: []Param{addon},
			Body:   raw(`{"manifestSha256": "{plan.manifestSha256}", "waitingSha256": "{plan.waitingSha256}"}`),
			Confirm: raw(`{"plan": {"path": "/addons/{addon}/contributions?waits=true", "output": {"sections": [
				{"title": "waits for your approval", "when": {"path": "contributions", "set": true}, "items": "contributions", "columns": [
					{"heading": "key", "path": "key"}, {"heading": "where", "path": "where"}, {"heading": "title", "path": "title"},
					{"heading": "handed", "path": "handed"}, {"heading": "", "path": "role", "values": {"admin": "admins only", "user": ""}}]},
				{"lines": [{"text": "` + nothingWaits + `", "when": {"path": "contributions", "set": false}},
					{"text": "approve what {addon} adds to the apps?", "when": {"path": "contributions", "set": true}}]}]}}}`),
			Output: raw(`{"lines": [{"text": "` + nothingApproved + `", "when": {"path": "approved", "set": false}}],
				"items": "contributions", "columns": [{"heading": "key", "path": "key"}, {"heading": "where", "path": "where"},
				{"heading": "title", "path": "title"}, ` + approved + `, ` + on + `]}`),
		},
	}
}

// nothingWaits is what approve's plan says where nothing of the addon waits
// for approval, and nothingApproved what its answer says where it approved
// nothing (19.13).
const (
	nothingWaits    = "nothing waits for your approval"
	nothingApproved = "nothing was approved"
)

// raw is a part of a declared command, written as JSON in the code: compact,
// as a descriptor is served.
func raw(s string) json.RawMessage {
	return canonicalJSON(json.RawMessage(s))
}
