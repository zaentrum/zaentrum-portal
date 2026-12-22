package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/catalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
)

// What the addons add to the apps, served to a signed-in person (19.C4,
// chapter 19, sections 19.4.1 and 19.4.5 to 19.4.7) on three routes, and a
// picture's sealed address:
//
//	GET  /api/portal/contributions/chino?schema=1                       the person's contributions
//	GET  /api/portal/contributions/chino/{addon}/{key}                  one's content, prepared
//	POST /api/portal/contributions/chino/{addon}/{key}/actions/{action} a declared action
//	GET  /api/portal/contributions/chino/{addon}/pictures/{seal}        a picture, without a sign-in
//
// An app never holds an addon's path and never builds an address: it names a
// contribution and sends typed values, and portal-api makes the declared
// call, with a pass (pass.go), within its bounds (appscall.go), and maps the
// answer onto the template's fields (appsshow.go). Only what is approved and
// on, of an addon installed and switched on, is answered, and to whom its
// role says; an account with a rating cap or limited to some libraries is
// answered nothing.

// slotOrder is the order of the slots in the list; showLimit how many
// contributions to a slot an app shows of all addons, those of the addons
// installed first (19.3.5). A page for one thing is opened from a card of
// its own addon, and has no limit beyond the addon's.
var (
	slotOrder = map[string]int{"search.group": 0, "title.section": 1, "page": 2, "detail": 3}
	showLimit = map[string]int{"search.group": 2, "title.section": 3, "page": 4}
)

// personsContribution is one contribution the person is answered: the
// addon's, its section and its declaration.
type personsContribution struct {
	ad      *model.Addon
	section *AppsSection
	c       *Contribution
}

// appsPerson is who asks: their subject, their role, user or admin, and their
// limits; nil where those are not known.
type appsPerson struct {
	sub, role string
	limits    *auth.Limits
}

// personOf is p as the pass names them.
func (a *API) personOf(p *auth.Principal) appsPerson {
	return appsPerson{sub: p.Subject, role: a.passRole(p), limits: p.Limits}
}

// person is who r is signed in as, where the routes answer them anything: a
// signed-in person, not a client's service account, without a rating cap and
// not limited to some libraries — an addon's titles have no rating and are in
// no library — while portal-api has a key to sign a pass with. Both limits
// are read from the token of the request.
func (a *API) person(r *http.Request) (appsPerson, bool) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p == nil || p.Subject == "" || auth.IsServiceAccount(p) || p.RatingCapped || p.LibraryLimited {
		return appsPerson{}, false
	}
	if a.pass == nil || !a.pass.Has() {
		return appsPerson{}, false
	}
	return a.personOf(p), true
}

// contributionsFor are the contributions who is answered, in the order an
// app shows them: by slot, then the addons in the order they were installed,
// then each addon's by its ord and the order it declares them. Each is one
// that counts as approved for what the manifest declares of it now and is
// on (model.Answerable), of an addon installed and switched on, and for
// admins only where who is one; and of a slot, only as many as an app shows.
func (a *API) contributionsFor(ctx context.Context, who appsPerson) ([]personsContribution, error) {
	addons, err := a.addons.ListAddons(ctx)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(addons, func(i, j int) bool { return addons[i].InstalledAt.Before(addons[j].InstalledAt) })
	type ranked struct {
		personsContribution
		addon, ord, declared int
	}
	var all []ranked
	for i := range addons {
		ad := &addons[i]
		if !ad.AppEnabled || !keyHolds(ad.Key) {
			continue
		}
		section, ok := storedApps(ad.Manifest)
		if !ok {
			continue
		}
		now := map[string]model.AddonContribution{}
		for _, c := range model.ContributionsOf(ad.Manifest) {
			now[c.Key] = c
		}
		kept := map[string]model.AddonContribution{}
		for _, c := range ad.Contributions {
			kept[c.Key] = c
		}
		for j := range section.Contributions {
			c := &section.Contributions[j]
			declared, isDeclared := now[c.Key]
			if !isDeclared || !model.Answerable(kept[c.Key], declared) {
				continue
			}
			if model.ContributionRole(c.Role) == model.ContributionForAdmins && who.role != pass.RoleAdmin {
				continue
			}
			if c.Slot == "title.section" && a.catalog == nil {
				// Without a catalog to read a title at, no section is
				// answered.
				continue
			}
			all = append(all, ranked{personsContribution{ad: ad, section: section, c: c}, i, c.Ord, j})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		x, y := all[i], all[j]
		switch {
		case slotOrder[x.c.Slot] != slotOrder[y.c.Slot]:
			return slotOrder[x.c.Slot] < slotOrder[y.c.Slot]
		case x.addon != y.addon:
			return x.addon < y.addon
		case x.ord != y.ord:
			return x.ord < y.ord
		}
		return x.declared < y.declared
	})
	shown := map[string]int{}
	out := []personsContribution{}
	for _, c := range all {
		if limit, ok := showLimit[c.c.Slot]; ok && shown[c.c.Slot] >= limit {
			continue
		}
		shown[c.c.Slot]++
		out = append(out, c.personsContribution)
	}
	return out, nil
}

// listedContribution is one contribution as the list answers it.
type listedContribution struct {
	Addon      string `json:"addon"`
	AddonTitle string `json:"addonTitle"`
	Key        string `json:"key"`
	Slot       string `json:"slot"`
	Template   string `json:"template"`
	Title      string `json:"title"`
	Icon       string `json:"icon"`
}

// newerContribution names one left out of the list because it needs a newer
// schema than the app asked with.
type newerContribution struct {
	Addon string `json:"addon"`
	Key   string `json:"key"`
}

// listContributionsForApps handles GET
// /api/portal/contributions/chino?schema=1: the person's contributions, in
// the order an app shows them, with the schema it is answered with — the
// highest the app asked with that the platform knows — when it was read, and
// in newer those left out because they need a newer schema than the app
// asked with. It carries a tag, and answers 304 to a request that names it.
// An account the routes answer nothing gets an empty list.
func (a *API) listContributionsForApps(w http.ResponseWriter, r *http.Request) {
	asked, err := strconv.Atoi(r.URL.Query().Get("schema"))
	if err != nil || asked < 1 {
		refuseApps(w, errBadValue)
		return
	}
	schema := min(asked, appsSchema)
	list := []listedContribution{}
	if who, ok := a.person(r); ok {
		mine, err := a.contributionsFor(r.Context(), who)
		if err != nil {
			serverError(w, err)
			return
		}
		for _, c := range mine {
			list = append(list, listedContribution{Addon: c.ad.Key, AddonTitle: c.ad.Title, Key: c.c.Key, Slot: c.c.Slot,
				Template: c.c.Show.Template, Title: c.c.Title, Icon: c.c.Icon})
		}
	}
	// Every section kept is of schema 1, which every app that asks knows: no
	// contribution needs a newer one than an app asks with.
	newer := []newerContribution{}
	tagged, _ := json.Marshal(map[string]any{"schema": schema, "contributions": list, "newer": newer})
	sum := sha256.Sum256(tagged)
	tag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if inm := r.Header.Get("If-None-Match"); inm != "" && (slices.Contains(splitTags(inm), tag) || slices.Contains(splitTags(inm), "*")) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schema": schema, "readAt": a.clock().UTC().Format(time.RFC3339),
		"contributions": list, "newer": newer})
}

// splitTags are the tags an If-None-Match names.
func splitTags(header string) []string {
	var out []string
	for _, t := range strings.Split(header, ",") {
		out = append(out, strings.TrimPrefix(strings.TrimSpace(t), "W/"))
	}
	return out
}

// contributionAsked is the contribution a request names, of the person's
// own; errNoSuch where they have none of that addon and key.
func (a *API) contributionAsked(r *http.Request) (appsPerson, *personsContribution, *model.App, error) {
	who, ok := a.person(r)
	if !ok {
		return who, nil, nil, errNoSuch
	}
	mine, err := a.contributionsFor(r.Context(), who)
	if err != nil {
		return who, nil, nil, err
	}
	addon, key := chi.URLParam(r, "addon"), chi.URLParam(r, "key")
	for i := range mine {
		if mine[i].ad.Key == addon && mine[i].c.Key == key {
			app, err := a.addons.GetApp(r.Context(), addon)
			if err != nil || !app.Enabled {
				return who, nil, nil, errNoSuch
			}
			return who, &mine[i], app, nil
		}
	}
	return who, nil, nil, errNoSuch
}

// readValues are the values a contribution's read takes, from the request's
// query: what its slot hands over — the words typed, as words; the title, by
// its catalog id as title, read at the catalog with the person's token — or,
// for a page for one thing, each value by its name. Each held to its type
// and its values. skip is true where the read is not asked for: a title that
// lacks an identity the contribution takes.
func (a *API) readValues(r *http.Request, c *Contribution) (values map[string]any, skip bool, err error) {
	q := r.URL.Query()
	handed := map[string]string{}
	switch c.Slot {
	case "search.group":
		words, ok := searchWords(q.Get("words"))
		if !ok {
			return nil, false, errBadValue
		}
		handed["search.words"] = words
	case "title.section":
		id := q.Get("title")
		if strings.TrimSpace(id) == "" {
			return nil, false, errBadValue
		}
		if a.catalog == nil {
			return nil, false, errNoSuch
		}
		title, err := a.catalog.Title(r.Context(), r.Header.Get("Authorization"), id)
		switch {
		case errors.Is(err, catalog.ErrNoTitle):
			return nil, false, errNoSuch
		case err != nil:
			log.Printf("apps: the catalog didn't answer the title of a section: %v", err)
			return nil, false, errAddonFailed
		}
		handed["title.kind"], handed["title.id"] = title.Kind, title.ID
		for source, v := range title.IDs {
			handed["title."+source] = v
		}
	}
	values = map[string]any{}
	for _, p := range c.Params {
		var given string
		switch {
		case p.From != "":
			v, ok := handed[p.From]
			if !ok {
				return nil, true, nil
			}
			given = v
		case !q.Has(p.Name):
			return nil, false, errBadValue
		default:
			given = q.Get(p.Name)
		}
		v, ok := typed(p, given)
		if !ok {
			return nil, false, errBadValue
		}
		values[p.Name] = v
	}
	return values, false, nil
}

// contributionContent handles GET
// /api/portal/contributions/chino/{addon}/{key}: the contribution's content,
// prepared — the declared read made at the addon with the values the request
// gives, and its answer mapped as show says onto the template's fields.
func (a *API) contributionContent(w http.ResponseWriter, r *http.Request) {
	who, pc, app, err := a.contributionAsked(r)
	if err != nil {
		refuseApps(w, err)
		return
	}
	c := pc.c
	values, skip, err := a.readValues(r, c)
	if err != nil {
		refuseApps(w, err)
		return
	}
	bound := a.calls.readBound
	if c.Slot == "search.group" {
		bound = a.calls.searchBound
	}
	s := &shower{picture: a.sealer(r, pc, who), details: map[string]*Contribution{}}
	for i := range pc.section.Contributions {
		if d := &pc.section.Contributions[i]; d.Slot == "detail" {
			s.details[d.Key] = d
		}
	}
	out := map[string]any{"template": c.Show.Template, "addon": pc.ad.Key, "key": c.Key}
	if c.Title != "" {
		out["title"] = c.Title
	}
	lang := personsLanguage(r)
	readFor := func(rd *ContributionRead, life func([]byte) time.Duration) (any, error) {
		path, q, err := filled(rd.Path, c.Params, values, nil)
		if err != nil {
			return nil, err
		}
		return a.readAt(r, app, who, lang, path, q, bound, life)
	}
	// A row's own read shows cards, and no progress.
	read := func(rd *ContributionRead) (any, error) { return readFor(rd, nil) }
	var answer any
	if c.Read != nil && !skip {
		if answer, err = readFor(c.Read, keptFor(&c.Show)); err != nil {
			refuseApps(w, err)
			return
		}
	}
	show := &c.Show
	switch show.Template {
	case "cards":
		out["items"] = []map[string]any{}
		if !skip {
			rows, ok := rowsOf(answer, show.Items)
			if !ok {
				refuseApps(w, errAddonFailed)
				return
			}
			out["items"] = s.cards(rows, show.When, show.Card)
		}
	case "facts":
		out["facts"] = []map[string]any{}
		if !skip {
			out["facts"] = s.facts(show.Facts, answer, maxFactText)
		}
	case "list":
		rows, ok := rowsOf(answer, show.Items)
		if !ok {
			refuseApps(w, errAddonFailed)
			return
		}
		items := []map[string]any{}
		for _, row := range rows {
			if len(items) == maxListRows {
				break
			}
			if holds(show.When, row) {
				items = append(items, s.listRow(show.Row, row))
			}
		}
		out["items"] = items
		if show.Empty != "" {
			out["empty"] = plain(show.Empty, maxEmpty)
		}
	case "rows":
		rows, err := a.pageRows(show, answer, read, s)
		if err != nil {
			refuseApps(w, err)
			return
		}
		out["rows"] = rows
		if show.Empty != "" {
			out["empty"] = plain(show.Empty, maxEmpty)
		}
	case "detail":
		detail, err := s.detail(show, answer)
		if err != nil {
			refuseApps(w, err)
			return
		}
		for k, v := range detail {
			out[k] = v
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, out)
}

// pageRows are a page's rows of cards: each from a read of its own or from
// items in the page's answer, those whose when holds, with something in
// them. The rows' reads are made at once, and the page waits for them for
// pageBound at the most: a row that failed, or is not read by then, is left
// out, as one with nothing in it; where every row failed, the page did.
func (a *API) pageRows(show *ContributionShow, answer any, read func(*ContributionRead) (any, error), s *shower) ([]map[string]any, error) {
	type rowRead struct {
		v   any
		err error
	}
	reads := make([]chan rowRead, len(show.Rows))
	for i := range show.Rows {
		row := &show.Rows[i]
		reads[i] = make(chan rowRead, 1)
		if row.Read == nil {
			reads[i] <- rowRead{v: answer}
			continue
		}
		go func(ch chan rowRead) {
			// It runs beside the request, where the router's recovery
			// doesn't reach: a fault in a row's read — in what an addon
			// answered — is that row's failure.
			defer func() {
				if fault := recover(); fault != nil {
					sayFault(fmt.Sprintf("apps: the read of the row %q of a page", row.Title), "the row is left out", fault)
					ch <- rowRead{err: errAddonFailed}
				}
			}()
			v, err := read(row.Read)
			ch <- rowRead{v, err}
		}(reads[i])
	}
	budget, cancel := context.WithTimeout(context.Background(), a.calls.pageBound)
	defer cancel()
	out := []map[string]any{}
	var failed error
	failures := 0
	for i := range show.Rows {
		row := &show.Rows[i]
		var got rowRead
		select {
		case got = <-reads[i]:
		default:
			select {
			case got = <-reads[i]:
			case <-budget.Done():
				got = rowRead{err: errAddonTimeout}
			}
		}
		if got.err != nil {
			failed, failures = got.err, failures+1
			continue
		}
		if !holds(row.When, got.v) {
			continue
		}
		list, ok := rowsOf(got.v, row.Items)
		if !ok {
			failed, failures = errAddonFailed, failures+1
			continue
		}
		cards := s.cards(list, nil, row.Card)
		if len(cards) == 0 {
			continue
		}
		out = append(out, map[string]any{"title": plain(row.Title, maxTitle), "items": cards})
	}
	if len(show.Rows) > 0 && failures == len(show.Rows) {
		return nil, failed
	}
	return out, nil
}

// actionOf is the action key declares among a contribution's: on its page
// for one thing, or on its list's rows.
func actionOf(c *Contribution, key string) *ContributionAction {
	var all []ContributionAction
	all = append(all, c.Show.Actions...)
	if c.Show.Row != nil {
		all = append(all, c.Show.Row.Actions...)
	}
	for i := range all {
		if all[i].Key == key {
			return &all[i]
		}
	}
	return nil
}

// runAction handles POST
// /api/portal/contributions/chino/{addon}/{key}/actions/{action}: the
// declared action, its call a POST at the addon with the values of its with,
// which the body gives, typed and mapped as declared. It answers what done
// declares, its sentence filled; 409 where the addon refused it.
func (a *API) runAction(w http.ResponseWriter, r *http.Request) {
	who, pc, app, err := a.contributionAsked(r)
	if err != nil {
		refuseApps(w, err)
		return
	}
	action := actionOf(pc.c, chi.URLParam(r, "action"))
	if action == nil || action.Call == nil {
		refuseApps(w, errNoSuch)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxActionBody))
	if err != nil {
		refuseApps(w, errBadValue)
		return
	}
	given := map[string]any{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		v, err := decodeAnswer(raw)
		obj, isObject := v.(map[string]any)
		if err != nil || !isObject {
			refuseApps(w, errBadValue)
			return
		}
		given = obj
	}
	values := map[string]any{}
	for _, p := range action.Params {
		in, ok := given[p.Name]
		if _, isText := in.(string); !ok || (p.Type == "int" && isText) {
			// What with gave is sent back as it was given: a whole number
			// as a number.
			refuseApps(w, errBadValue)
			return
		}
		v, ok := typed(p, in)
		if !ok {
			refuseApps(w, errBadValue)
			return
		}
		values[p.Name] = v
	}
	bodyNames := bodyPlaceholders(action.Call.Body)
	path, q, err := filled(action.Call.Path, action.Params, values, bodyNames)
	if err != nil {
		refuseApps(w, err)
		return
	}
	body, err := bodyFilled(action.Call.Body, values)
	if err != nil {
		refuseApps(w, errAddonFailed)
		return
	}
	if ok, _ := a.calls.actions.Allow(callsOf(who.sub, app.Key)); !ok {
		refuseApps(w, errTooMany)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.calls.actionBound)
	defer cancel()
	resp, err := a.callAddonAs(ctx, r, app, who, addonCall{Method: http.MethodPost, Path: path, Query: q, Body: body,
		Language: personsLanguage(r)})
	answerBody, err := addonAnswer(ctx, resp, err, answerBound, errAddonRefused)
	// What the person read of the addon is read again: the page shows what
	// is true now.
	a.calls.forget(who.sub, app.Key)
	if err != nil {
		refuseApps(w, err)
		return
	}
	out := map[string]any{}
	if action.Done != nil {
		fill := map[string]any{}
		if answer, err := decodeAnswer(answerBody); err == nil {
			if obj, ok := answer.(map[string]any); ok {
				fill = obj
			}
		}
		for name, v := range values {
			fill[name] = v
		}
		if toast, ok := text(action.Done.Toast, fill, nil, maxActionToast); ok {
			out["done"] = map[string]any{"toast": toast}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// sealer seals the pictures of one contribution's content for who: a path
// the answer names that lies under the section's pictures becomes an
// address of portal-api's own, under the content route; any other is left
// out, and the card shows the app's stand-in.
func (a *API) sealer(r *http.Request, pc *personsContribution, who appsPerson) func(string) string {
	pictures := pc.section.Pictures
	return func(p string) string {
		if pictures == "" || !underPictures(p, pictures) {
			return ""
		}
		token, err := a.pass.SealPicture(pass.SealFor(pc.ad.Key, pc.c.Key, p, who.sub, who.role, a.pass.Now()))
		if err != nil {
			return ""
		}
		return "/api/portal/contributions/chino/" + url.PathEscape(pc.ad.Key) + "/pictures/" + token
	}
}

// underPictures reports whether a picture an answer names is a path under
// the section's pictures, as it is decoded: no scheme, no host, none of
// another host's.
func underPictures(p, pictures string) bool {
	if namesAddress(p) || capabilityPath(p) != nil {
		return false
	}
	path, _, _ := strings.Cut(p, "?")
	decoded, err := decodePath(path)
	if err != nil {
		return false
	}
	under, err := decodePath(strings.TrimSuffix(pictures, "/") + "/")
	return err == nil && strings.HasPrefix(decoded, under)
}

// picture handles GET
// /api/portal/contributions/chino/{addon}/pictures/{seal}, without a
// sign-in: the picture its seal names, fetched at the addon with a pass for
// whom the seal was made, while the seal holds, the contribution it was made
// for is still answered — approved for what the manifest declares of it now,
// on, and to whom it was made for — and the addon's section still covers it;
// and passed on as it comes, a JPEG, PNG or WebP of 2 MiB at the most. One
// address and one person's are fetched only so often; one replica fetches
// only so many at once, and so many of one person's, and one more waits for
// a slot a while: past the queue or the wait, 503 and when to ask again.
func (a *API) picture(w http.ResponseWriter, r *http.Request) {
	if a.pass == nil {
		refuseApps(w, errNoSuch)
		return
	}
	token := chi.URLParam(r, "seal")
	seal, err := a.pass.OpenPicture(token)
	if err != nil || seal.Addon != chi.URLParam(r, "addon") {
		refuseApps(w, errNoSuch)
		return
	}
	if ok, _ := a.calls.pictureSeals.Allow(token); !ok {
		refuseApps(w, errTooMany)
		return
	}
	if ok, _ := a.calls.pictureSubjects.Allow(seal.Sub); !ok {
		refuseApps(w, errTooMany)
		return
	}
	app, ok := a.pictureAllowed(r.Context(), seal)
	if !ok {
		refuseApps(w, errNoSuch)
		return
	}
	if !a.calls.pictures.take(r.Context(), seal.Sub) {
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "too_many"})
		return
	}
	defer a.calls.pictures.give(seal.Sub)
	path, rawQuery, _ := strings.Cut(seal.Path, "?")
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		refuseApps(w, errNoSuch)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), a.calls.pictureBound)
	defer cancel()
	// Nobody is signed in here, and the seal may be a day old: the person's
	// limits are not known, and the pass says so.
	resp, err := a.callAddonAs(ctx, r, app, appsPerson{sub: seal.Sub, role: seal.Role}, addonCall{Method: http.MethodGet, Path: path, Query: q})
	if err != nil {
		refuseApps(w, callFailed(ctx, err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 || resp.ContentLength > maxPictureBytes {
		refuseApps(w, errAddonFailed)
		return
	}
	// The first bytes say what it is; the rest is passed on as it comes,
	// never held whole.
	head := make([]byte, 512)
	n, err := io.ReadFull(resp.Body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		refuseApps(w, callFailed(ctx, err))
		return
	}
	head = head[:n]
	kind := http.DetectContentType(head)
	if kind != "image/jpeg" && kind != "image/png" && kind != "image/webp" {
		refuseApps(w, errAddonFailed)
		return
	}
	left := time.Unix(seal.Exp, 0).Sub(a.clock()) / time.Second
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age="+strconv.FormatInt(int64(max(left, 0)), 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	if resp.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	if _, err := w.Write(head); err != nil {
		return
	}
	rest := maxPictureBytes - int64(len(head))
	copied, err := io.Copy(w, io.LimitReader(resp.Body, rest+1))
	if err != nil || copied > rest {
		// Larger than it may be, or cut off: the picture the app has is
		// broken, and it is told so by a connection that ends, not by bytes
		// that look whole.
		panic(http.ErrAbortHandler)
	}
}

// callFailed is what a call that failed is: too late, else the addon's
// failure.
func callFailed(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return errAddonTimeout
	}
	return errAddonFailed
}

// pictureAllowed is the addon's app a seal's picture is fetched at, while the
// contribution it was made for is still answered to whom it was made for —
// approved for what the manifest declares of it now and on, of an addon
// installed and switched on, for admins only where they are one — and the
// section still covers the picture's path.
func (a *API) pictureAllowed(ctx context.Context, seal pass.Seal) (*model.App, bool) {
	ad, err := a.addons.GetAddon(ctx, seal.Addon)
	if err != nil || !ad.AppEnabled || !keyHolds(ad.Key) {
		return nil, false
	}
	section, ok := storedApps(ad.Manifest)
	if !ok || section.Pictures == "" || !underPictures(seal.Path, section.Pictures) {
		return nil, false
	}
	var c *Contribution
	for i := range section.Contributions {
		if section.Contributions[i].Key == seal.Key {
			c = &section.Contributions[i]
		}
	}
	if c == nil {
		return nil, false
	}
	var kept, now model.AddonContribution
	for _, k := range ad.Contributions {
		if k.Key == seal.Key {
			kept = k
		}
	}
	for _, d := range model.ContributionsOf(ad.Manifest) {
		if d.Key == seal.Key {
			now = d
		}
	}
	if !model.Answerable(kept, now) || (model.ContributionRole(c.Role) == model.ContributionForAdmins && seal.Role != pass.RoleAdmin) {
		return nil, false
	}
	app, err := a.addons.GetApp(ctx, seal.Addon)
	if err != nil || !app.Enabled {
		return nil, false
	}
	return app, true
}
