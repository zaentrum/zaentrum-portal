package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// H.C20: the registry from the CLI (the home page's section From a
// terminal). add never writes over what is there, and set changes what it is
// given, on the routes the registry console calls too.

// registryEnv is the seeded launchpad with one app, space, tile and slot row
// that hold a value in every field.
func registryEnv(t *testing.T) *tokenEnv {
	t.Helper()
	e := audienceEnv(t)
	// As the database keeps one: an app has a kind.
	e.store.apps["chino"] = model.App{Key: "chino", Title: "chino", Enabled: true, BaseURL: "/chino/", Kind: "product"}
	e.store.apps["sample"] = model.App{Key: "sample", Title: "Sample", Description: "a sample", BaseURL: "/sample/", Kind: "product",
		HealthURL: "/healthz", Icon: "globe", Enabled: true, ProxyURL: "http://sample"}
	e.store.spaces["lab"] = model.Space{Key: "lab", Title: "lab", Order: 40, Audience: []string{"ops"}}
	e.store.tiles["sample.open"] = model.Tile{Key: "sample.open", AppKey: "sample", SpaceKey: "lab", Title: "Sample", Description: "opens it",
		Icon: "globe", Target: "home", Order: 7, Badge: "new", BadgeTone: "info", Status: "online", External: true, Open: "newtab",
		Enabled: true, Audience: []string{"ops"}}
	e.store.extensions["sample.hint"] = model.Extension{Key: "sample.hint", Addon: "sample", Slot: "search.empty", Kind: "action", Label: "ask",
		Icon: "download", URL: "/api/portal/apps/sample/api/ask?q={q}", Method: "POST", StatusURL: "/api/portal/apps/sample/api/status", Order: 3, Enabled: true}
	return e
}

// rowsOfTheRegistry is every row of the four kinds, to tell that nothing was
// written.
func rowsOfTheRegistry(t *testing.T, e *tokenEnv) string {
	t.Helper()
	b, err := json.Marshal([]any{e.store.apps, e.store.spaces, e.store.tiles, e.store.extensions})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestH_C20PatchChangesOnlyWhatItIsGiven(t *testing.T) {
	e := registryEnv(t)
	app, space, tile, slot := e.store.apps["sample"], e.store.spaces["lab"], e.store.tiles["sample.open"], e.store.extensions["sample.hint"]
	patch := func(path string, body any) string {
		t.Helper()
		rec := e.do(adminPortal, http.MethodPatch, "/api/portal/"+path, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH %s %v = %d %s", path, body, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}

	patch("apps/sample", map[string]any{"title": "Renamed"})
	app.Title = "Renamed"
	patch("spaces/lab", map[string]any{"order": 41})
	space.Order = 41
	answered := patch("tiles/sample.open", map[string]any{"order": 3})
	tile.Order = 3
	patch("extensions/sample.hint", map[string]any{"label": "ask for it"})
	slot.Label = "ask for it"
	check := func(when string) {
		t.Helper()
		for _, c := range []struct{ got, want any }{
			{e.store.apps["sample"], app}, {e.store.spaces["lab"], space},
			{e.store.tiles["sample.open"], tile}, {e.store.extensions["sample.hint"], slot},
		} {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Errorf("%s:\n stored %+v\n want   %+v", when, c.got, c.want)
			}
		}
	}
	check("one field each")
	var got model.Tile
	if err := json.Unmarshal([]byte(answered), &got); err != nil || !reflect.DeepEqual(got, tile) {
		t.Errorf("the answer is the row as stored: %s (%v)", answered, err)
	}

	// Nothing given changes nothing, and a null is kept, as the audience is.
	for _, path := range []string{"apps/sample", "spaces/lab", "tiles/sample.open", "extensions/sample.hint"} {
		patch(path, map[string]any{})
	}
	patch("apps/sample", map[string]any{"title": nil, "enabled": nil})
	patch("spaces/lab", map[string]any{"audience": nil, "title": nil})
	patch("tiles/sample.open", map[string]any{"audience": nil, "appKey": nil, "spaceKey": nil, "description": nil})
	patch("extensions/sample.hint", map[string]any{"enabled": nil, "slot": nil})
	check("nothing and nulls")

	// A field given empty is emptied; false and 0 are given.
	patch("apps/sample", map[string]any{"description": "", "enabled": false})
	app.Description, app.Enabled = "", false
	patch("spaces/lab", map[string]any{"audience": []string{}, "order": 0})
	space.Audience, space.Order = []string{}, 0
	patch("tiles/sample.open", map[string]any{"description": "", "audience": []string{}, "enabled": false})
	tile.Description, tile.Audience, tile.Enabled = "", []string{}, false
	patch("extensions/sample.hint", map[string]any{"statusUrl": "", "ord": 0})
	slot.StatusURL, slot.Order = "", 0
	check("emptied")
}

// A key that isn't there is answered 404 with the sentence, and no row is
// made of the body.
func TestH_C20PatchOfAKeyThatIsNotThereIs404(t *testing.T) {
	e := registryEnv(t)
	before := rowsOfTheRegistry(t, e)
	for path, c := range map[string]struct {
		body map[string]any
		want string
	}{
		"apps/none":   {map[string]any{"title": "x"}, "There is no app none."},
		"spaces/none": {map[string]any{"title": "x"}, "There is no space none."},
		"tiles/none":  {map[string]any{"title": "x", "appKey": "sample", "spaceKey": "lab"}, "There is no tile none."},
		"extensions/none": {map[string]any{"slot": "search.empty", "kind": "link", "url": "/portal/app/sample"},
			"There is no slot row none."},
	} {
		rec := e.do(adminPortal, http.MethodPatch, "/api/portal/"+path, c.body)
		if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != c.want {
			t.Errorf("PATCH %s = %d %q, want 404 %q", path, rec.Code, rec.Body, c.want)
		}
	}
	if after := rowsOfTheRegistry(t, e); after != before {
		t.Errorf("a refused change wrote:\n%s\n%s", before, after)
	}
}

// The row is checked as it will be stored, by the rules of a new one.
func TestH_C20PatchChecksTheRowAsItWillBeStored(t *testing.T) {
	e := registryEnv(t)
	before := rowsOfTheRegistry(t, e)
	for _, c := range []struct {
		path string
		body any
		want string
	}{
		{"apps/sample", map[string]any{"title": ""}, "app requires title"},
		{"apps/sample", map[string]any{"proxyUrl": "example"}, "is no http(s) URL"},
		{"apps/sample", map[string]any{"colour": "red"}, "invalid json"},
		{"apps/sample", `{"title": 3}`, "invalid json"},
		{"spaces/lab", map[string]any{"title": " "}, "space requires title"},
		{"spaces/lab", map[string]any{"audience": []string{"two words"}}, "no realm role name"},
		{"tiles/sample.open", map[string]any{"appKey": ""}, "tile requires title, appKey and spaceKey"},
		{"tiles/sample.open", map[string]any{"open": "popup"}, "tile open must be"},
		{"tiles/sample.open", map[string]any{"spaceKey": "none"}, "does not exist"},
		{"extensions/sample.hint", map[string]any{"slot": ""}, "extension requires slot"},
		{"extensions/sample.hint", map[string]any{"url": "https://elsewhere.example.org/"}, "extension url"},
	} {
		rec := e.do(adminPortal, http.MethodPatch, "/api/portal/"+c.path, c.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("PATCH %s %v = %d %q, want 400 %q", c.path, c.body, rec.Code, rec.Body, c.want)
		}
	}
	if after := rowsOfTheRegistry(t, e); after != before {
		t.Errorf("a refused change wrote:\n%s\n%s", before, after)
	}
}

// A core entry stays core through a change, and is answered as core whatever
// the body says.
func TestH_C20PatchKeepsCore(t *testing.T) {
	e := registryEnv(t)
	e.store.apps["chino"] = model.App{Key: "chino", Title: "chino", Enabled: true, Core: true}
	rec := e.do(adminPortal, http.MethodPatch, "/api/portal/apps/chino", map[string]any{"title": "media", "core": false})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"core":true`) || !e.store.apps["chino"].Core {
		t.Errorf("PATCH = %d %s, stored %+v", rec.Code, rec.Body, e.store.apps["chino"])
	}
}

// POST adds: a key that is there is refused, and nothing is written.
func TestH_C20PostRefusesAKeyThatIsThere(t *testing.T) {
	e := registryEnv(t)
	before := rowsOfTheRegistry(t, e)
	for path, c := range map[string]struct {
		body map[string]any
		want string
	}{
		"apps":   {map[string]any{"key": "sample", "title": "other"}, "There is an app sample already."},
		"spaces": {map[string]any{"key": "lab", "title": "other"}, "There is a space lab already."},
		"tiles": {map[string]any{"key": "sample.open", "title": "other", "appKey": "sample", "spaceKey": "lab"},
			"There is a tile sample.open already."},
		"extensions": {map[string]any{"key": "sample.hint", "slot": "search.empty", "kind": "link", "url": "/portal/app/sample"},
			"There is a slot row sample.hint already."},
	} {
		rec := e.do(adminPortal, http.MethodPost, "/api/portal/"+path, c.body)
		if rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != c.want {
			t.Errorf("POST %s = %d %q, want 409 %q", path, rec.Code, rec.Body, c.want)
		}
	}
	if after := rowsOfTheRegistry(t, e); after != before {
		t.Errorf("a refused add wrote:\n%s\n%s", before, after)
	}
}

// An addon keeps its own slot rows by their keys: it writes over its own with
// POST, whole, changes what it gives of its own with PATCH, and is told
// nothing of another's.
func TestH_C20AnAddonKeepsItsSlotRowsByKey(t *testing.T) {
	e := registryEnv(t)
	e.store.extensions["other.hint"] = model.Extension{Key: "other.hint", Addon: "other", Slot: "search.empty", Kind: "link", URL: "/portal/app/other"}
	row := map[string]any{"key": "sample.hint", "slot": "search.empty", "kind": "link", "label": "again", "url": "/portal/app/sample", "enabled": true}
	for i := 0; i < 2; i++ {
		if rec := e.do(addonSample, http.MethodPost, "/api/portal/extensions", row); rec.Code != http.StatusOK {
			t.Fatalf("an addon's POST of its own row = %d %s", rec.Code, rec.Body)
		}
	}
	if got := e.store.extensions["sample.hint"]; got.Label != "again" || got.Kind != "link" || got.Order != 0 {
		t.Errorf("the addon's row is the one it sent: %+v", got)
	}

	if rec := e.do(addonSample, http.MethodPatch, "/api/portal/extensions/sample.hint", map[string]any{"label": "ask"}); rec.Code != http.StatusOK {
		t.Fatalf("an addon's PATCH of its own row = %d %s", rec.Code, rec.Body)
	}
	if got := e.store.extensions["sample.hint"]; got.Label != "ask" || got.URL != "/portal/app/sample" || !got.Enabled || got.Addon != "sample" {
		t.Errorf("the addon's change kept the rest: %+v", got)
	}
	// An addon's action still leads to its own API, on the row as stored.
	if rec := e.do(addonSample, http.MethodPatch, "/api/portal/extensions/sample.hint", map[string]any{"kind": "action"}); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "its own API") {
		t.Errorf("an action elsewhere = %d %s", rec.Code, rec.Body)
	}

	for _, c := range []struct {
		path string
		code int
		want string
	}{
		{"sample.none", http.StatusNotFound, "There is no slot row sample.none."},
		{"other.hint", http.StatusForbidden, "keyed sample.<name>"},
		{"other.none", http.StatusForbidden, "keyed sample.<name>"},
	} {
		rec := e.do(addonSample, http.MethodPatch, "/api/portal/extensions/"+c.path, map[string]any{"label": "x"})
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("an addon's PATCH of %s = %d %q, want %d %q", c.path, rec.Code, rec.Body, c.code, c.want)
		}
	}
	// A row keyed under the addon that an admin made is not its own.
	e.store.extensions["sample.handmade"] = model.Extension{Key: "sample.handmade", Slot: "search.empty", Kind: "link", URL: "/portal/"}
	if rec := e.do(addonSample, http.MethodPatch, "/api/portal/extensions/sample.handmade", map[string]any{"label": "x"}); rec.Code != http.StatusForbidden {
		t.Errorf("an admin's row = %d %s", rec.Code, rec.Body)
	}
}

// The registry console sends the whole row it read with PATCH, and works as
// before.
func TestH_C20TheConsolesWholeRowStillSaves(t *testing.T) {
	e := registryEnv(t)
	for _, path := range []string{"apps", "spaces", "tiles", "extensions"} {
		rec := e.do(adminPortal, http.MethodGet, "/api/portal/"+path, nil)
		var rows []map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil || len(rows) == 0 {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
		before := rowsOfTheRegistry(t, e)
		for _, row := range rows {
			key := row["key"].(string)
			if rec := e.do(adminPortal, http.MethodPatch, "/api/portal/"+path+"/"+key, row); rec.Code != http.StatusOK {
				t.Errorf("PATCH %s/%s with the row as read = %d %s", path, key, rec.Code, rec.Body)
			}
		}
		if after := rowsOfTheRegistry(t, e); after != before {
			t.Errorf("%s saved as read changed something:\n%s\n%s", path, before, after)
		}
	}
}

func TestH_C20TilesTakeASpace(t *testing.T) {
	e := registryEnv(t)
	keys := func(path string) []string {
		t.Helper()
		rec := e.do(adminPortal, http.MethodGet, path, nil)
		var tiles []model.Tile
		if err := json.Unmarshal(rec.Body.Bytes(), &tiles); err != nil || tiles == nil {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
		out := []string{}
		for _, tl := range tiles {
			out = append(out, tl.Key)
		}
		slices.Sort(out)
		return out
	}
	if got := keys("/api/portal/tiles?space=manage"); !slices.Equal(got, []string{"katalog-manage.open", "katalog.catalog"}) {
		t.Errorf("manage's tiles = %v", got)
	}
	if got := keys("/api/portal/tiles?space=none"); len(got) != 0 {
		t.Errorf("a space that isn't there has %v", got)
	}
	if got := keys("/api/portal/tiles"); len(got) != len(e.store.tiles) {
		t.Errorf("every tile = %v", got)
	}
}

// The commands portal-api declares (H.C20), each with the call it makes.
var registryCalls = map[string]string{
	"apps": "GET /apps", "apps add": "POST /apps", "apps set": "PATCH /apps/{key}", "apps remove": "DELETE /apps/{key}",
	"spaces": "GET /spaces", "spaces add": "POST /spaces", "spaces set": "PATCH /spaces/{key}", "spaces remove": "DELETE /spaces/{key}",
	"tiles": "GET /tiles", "tiles add": "POST /tiles", "tiles set": "PATCH /tiles/{key}", "tiles remove": "DELETE /tiles/{key}",
	"slots": "GET /extensions", "slots add": "POST /extensions", "slots set": "PATCH /extensions/{key}", "slots remove": "DELETE /extensions/{key}",
	"notices": "GET /notices",
}

func declaredRegistry(t *testing.T) map[string]Command {
	t.Helper()
	d := ownDescriptor()
	if why := d.breaks(&platformService{name: portalServiceName, base: portalServiceBase}); why != "" {
		t.Fatalf("portal-api's own descriptor is left out: %s", why)
	}
	out := map[string]Command{}
	for _, c := range d.Commands {
		if _, ok := registryCalls[c.Name]; ok {
			out[c.Name] = c
		}
	}
	return out
}

// Every command is an admin's, a write asks first, a removal asks for the key
// to be typed, and each takes the flags of the section.
func TestH_C20PortalDeclaresTheRegistryCommands(t *testing.T) {
	declared := declaredRegistry(t)
	flags := map[string]string{
		"apps add":   "--base-url --description --enabled --health-url --icon --kind --proxy-url --title",
		"apps set":   "--base-url --description --enabled --health-url --icon --kind --proxy-url --title",
		"spaces add": "--audience --order --title",
		"spaces set": "--audience --order --title",
		"tiles":      "--space",
		"tiles add":  "--app --audience --description --enabled --icon --open --order --space --target --title",
		"tiles set":  "--app --audience --description --enabled --icon --open --order --space --target --title",
		// A row's address is --link: --url is zae's own flag.
		"slots add": "--addon --enabled --icon --kind --label --link --method --order --slot --status-url",
		"slots set": "--addon --enabled --icon --kind --label --link --method --order --slot --status-url",
		"notices":   "--addon",
	}
	for name, call := range registryCalls {
		c, ok := declared[name]
		if !ok {
			t.Errorf("%q is not declared", name)
			continue
		}
		if got := c.Method + " " + c.Path; got != call || c.Role != "admin" {
			t.Errorf("%q calls %q as %q, want %q as admin", name, got, c.Role, call)
		}
		if asks := len(c.Confirm) > 0; asks != (c.Method != http.MethodGet) {
			t.Errorf("%q asks first: %v", name, asks)
		}
		if typed := strings.Contains(string(c.Confirm), `"type"`); typed != (c.Method == http.MethodDelete) {
			t.Errorf("%q asks for the key to be typed: %v", name, typed)
		}
		var got []string
		for _, p := range c.Params {
			if !p.Positional {
				got = append(got, "--"+flagName(p.Name))
			} else if p.Name != "key" || !p.Required {
				t.Errorf("%q takes %q as an argument", name, p.Name)
			}
		}
		slices.Sort(got)
		if strings.Join(got, " ") != flags[name] {
			t.Errorf("%q takes %q, want %q", name, strings.Join(got, " "), flags[name])
		}
	}
}

// What each command sends is what its route takes: the body as zae fills it,
// with every input given and with none but the required ones, is accepted.
func TestH_C20TheDeclaredBodiesAreTakenByTheirRoutes(t *testing.T) {
	declared := declaredRegistry(t)
	values := map[string]any{
		"key": "new.row", "title": "new", "description": "d", "baseUrl": "/new/", "kind": "tool", "icon": "globe",
		"proxyUrl": "http://example", "healthUrl": "/healthz", "enabled": true, "order": 4, "audience": []string{"ops"},
		"app": "sample", "space": "lab", "target": "x", "open": "inline", "addon": "sample", "slot": "search.empty",
		"label": "l", "method": "POST", "statusUrl": "/portal/status", "link": "/portal/app/sample",
	}
	// body fills a declared body as zae does: an input that is not given
	// leaves it.
	body := func(c Command, given func(Param) bool, values map[string]any) map[string]any {
		var tmpl map[string]any
		if err := json.Unmarshal(c.Body, &tmpl); err != nil {
			t.Fatalf("%q: %v", c.Name, err)
		}
		out := map[string]any{}
		for field, v := range tmpl {
			name := strings.Trim(v.(string), "{}")
			i := slices.IndexFunc(c.Params, func(p Param) bool { return p.Name == name })
			if i < 0 {
				t.Fatalf("%q: the body's %s names %q, no input", c.Name, field, name)
			}
			switch {
			case given(c.Params[i]):
				out[field] = values[name]
			case len(c.Params[i].Default) > 0:
				out[field] = c.Params[i].Default
			}
		}
		return out
	}
	all := func(Param) bool { return true }
	required := func(p Param) bool { return p.Required }
	with := func(key string) map[string]any {
		v := map[string]any{}
		for k, x := range values {
			v[k] = x
		}
		v["key"] = key
		return v
	}
	for _, c := range []struct {
		name, key string
		given     func(Param) bool
	}{
		{"apps add", "new.all", all}, {"apps add", "new.least", required},
		{"spaces add", "all", all}, {"spaces add", "least", required},
		{"tiles add", "new.all", all}, {"tiles add", "new.least", required},
		{"slots add", "new.all", all}, {"slots add", "new.least", required},
	} {
		e := registryEnv(t)
		delete(e.store.spaces, "ops") // room for a space (H.C12)
		cmd := declared[c.name]
		v := with(c.key)
		if c.name == "slots add" {
			v["kind"] = "link"
		}
		b := body(cmd, c.given, v)
		if rec := e.do(adminPortal, cmd.Method, portalServiceBase+cmd.Path, b); rec.Code != http.StatusOK {
			t.Errorf("%s %v = %d %s", c.name, b, rec.Code, rec.Body)
		}
	}
	// add switches the new one on unless it is given.
	for _, name := range []string{"apps add", "tiles add", "slots add"} {
		e := registryEnv(t)
		cmd := declared[name]
		e.do(adminPortal, cmd.Method, portalServiceBase+cmd.Path, body(cmd, required, with("new.row")))
		if !e.store.apps["new.row"].Enabled && !e.store.tiles["new.row"].Enabled && !e.store.extensions["new.row"].Enabled {
			t.Errorf("%s: the new row is off", name)
		}
	}
	for name, key := range map[string]string{"apps set": "sample", "spaces set": "lab", "tiles set": "sample.open", "slots set": "sample.hint"} {
		e := registryEnv(t)
		cmd := declared[name]
		path := portalServiceBase + strings.Replace(cmd.Path, "{key}", key, 1)
		before := rowsOfTheRegistry(t, e)
		if rec := e.do(adminPortal, cmd.Method, path, body(cmd, required, values)); rec.Code != http.StatusOK || rowsOfTheRegistry(t, e) != before {
			t.Errorf("%s with no flag = %d %s, and changes nothing", name, rec.Code, rec.Body)
		}
		v := with(key)
		if name == "slots set" {
			v["kind"] = "link"
		}
		if rec := e.do(adminPortal, cmd.Method, path, body(cmd, all, v)); rec.Code != http.StatusOK {
			t.Errorf("%s with every flag = %d %s", name, rec.Code, rec.Body)
		}
	}
}

// Every column a list declares is a value its route answers with, and the
// notices are counted without what one says or whom it is for.
func TestH_C20TheDeclaredColumnsAreAnswered(t *testing.T) {
	declared := declaredRegistry(t)
	e := registryEnv(t)
	e.notices.rows = append(e.notices.rows, fakeNotice{sub: "user-mia",
		Notice: model.Notice{ID: "1", Addon: "sample", CreatedAt: time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)}})
	for _, name := range []string{"apps", "spaces", "tiles", "slots", "notices"} {
		c := declared[name]
		var out struct {
			Items   string
			Columns []struct{ Heading, Path string }
		}
		if err := json.Unmarshal(c.Output, &out); err != nil || len(out.Columns) == 0 {
			t.Fatalf("%q: %s (%v)", name, c.Output, err)
		}
		rec := e.do(adminPortal, c.Method, portalServiceBase+c.Path, nil)
		var answer any
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatalf("%q = %d %s", name, rec.Code, rec.Body)
		}
		if out.Items != "" {
			answer = answer.(map[string]any)[out.Items]
		}
		row := answer.([]any)[0].(map[string]any)
		for _, col := range out.Columns {
			if _, ok := row[col.Path]; !ok {
				t.Errorf("%q: the column %q reads %q, which the answer doesn't hold: %v", name, col.Heading, col.Path, row)
			}
		}
	}
}

// The address of a slot row is given as --link and stored as the row's url,
// by add and by set, and set without it keeps the address.
func TestH_C20ASlotRowsAddressIsItsLink(t *testing.T) {
	declared := declaredRegistry(t)
	e := registryEnv(t)
	send := func(name, key string, values map[string]any) {
		t.Helper()
		cmd, ok := declared[name]
		if !ok {
			t.Fatalf("%q is not declared", name)
		}
		var tmpl map[string]any
		if err := json.Unmarshal(cmd.Body, &tmpl); err != nil {
			t.Fatal(err)
		}
		body := map[string]any{}
		for field, v := range tmpl {
			if value, ok := values[strings.Trim(v.(string), "{}")]; ok {
				body[field] = value
			}
		}
		path := portalServiceBase + strings.Replace(cmd.Path, "{key}", key, 1)
		if rec := e.do(adminPortal, cmd.Method, path, body); rec.Code != http.StatusOK {
			t.Fatalf("%s %v = %d %s", name, body, rec.Code, rec.Body)
		}
	}
	send("slots add", "new.row", map[string]any{"key": "new.row", "slot": "search.empty", "link": "/portal/app/sample?q={q}"})
	if got := e.store.extensions["new.row"].URL; got != "/portal/app/sample?q={q}" {
		t.Errorf("added with the address %q", got)
	}
	send("slots set", "new.row", map[string]any{"link": "/portal/app/other"})
	send("slots set", "new.row", map[string]any{"label": "ask"})
	if got := e.store.extensions["new.row"]; got.URL != "/portal/app/other" || got.Label != "ask" {
		t.Errorf("changed: %+v", got)
	}
}
