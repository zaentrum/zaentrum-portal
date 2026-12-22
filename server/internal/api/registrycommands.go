package api

import "net/http"

// registryCommands are what portal-api declares to zae of the registry
// (H.C20, the home page's section From a terminal): the apps, the spaces, the
// tiles with who sees them, the slot rows and each addon's notices, counted.
// Each calls the route the registry's console calls, so its rules hold.
//
// A slot row's address is --link, sent as the body's url: --url is zae's own
// flag for the instance's address.
func registryCommands() []Command {
	in := func(name, typ, summary string) Param {
		return Param{Name: name, In: "body", Type: typ, Summary: summary}
	}
	// The key: where the route's path holds it, and where a new row's body
	// does.
	key := Param{Name: "key", In: "path", Required: true, Positional: true, Summary: "the row's key"}
	newKey := key
	newKey.In = "body"
	// A new app or tile is switched on unless it is said otherwise.
	enabled := in("enabled", "bool", "false switches it off")
	newEnabled := enabled
	newEnabled.Default = raw(`true`)

	title := in("title", "string", "its name")
	description := in("description", "string", "what it is")
	icon := in("icon", "string", "a name of the portal's icons")
	order := in("order", "int", "lower shows first")
	audience := in("audience", "list", "a realm role that may see it, once for each; given once and empty, everyone signed in")

	app := []Param{title, description,
		in("baseUrl", "string", "the app's address, e.g. /katalog/"),
		in("kind", "string", "product, manage, tool or external"),
		icon,
		in("proxyUrl", "string", "the address the portal hosts it from, e.g. http://example"),
		in("healthUrl", "string", "where its health is read")}
	const appBody = `"title": "{title}", "description": "{description}", "baseUrl": "{baseUrl}", "kind": "{kind}",
		"icon": "{icon}", "proxyUrl": "{proxyUrl}", "healthUrl": "{healthUrl}", "enabled": "{enabled}"`
	space := []Param{title, order, audience}
	const spaceBody = `"title": "{title}", "order": "{order}", "audience": "{audience}"`
	tile := []Param{
		in("app", "string", "the key of the app it opens"), in("space", "string", "the key of the space it is in"),
		title, description, icon,
		in("target", "string", "a path within the app, or an address"), order,
		in("open", "string", "inline or newtab")}
	const tileBody = `"appKey": "{app}", "spaceKey": "{space}", "title": "{title}", "description": "{description}",
		"icon": "{icon}", "target": "{target}", "order": "{order}", "open": "{open}", "enabled": "{enabled}",
		"audience": "{audience}"`
	slot := []Param{
		in("addon", "string", "the addon that owns it"), in("slot", "string", "where it shows, e.g. search.empty"),
		in("kind", "string", "link or action"), in("label", "string", "the button's text"), icon,
		in("link", "string", "where the button leads, e.g. /portal/app/example?q={q}"),
		in("method", "string", "POST, for an action"), in("statusUrl", "string", "where its live status is read"), order,
	}
	const slotBody = `"addon": "{addon}", "slot": "{slot}", "kind": "{kind}", "label": "{label}", "icon": "{icon}",
		"url": "{link}",		"method": "{method}", "statusUrl": "{statusUrl}", "ord": "{order}", "enabled": "{enabled}"`

	// add, set and remove are the three writes of one kind of row: each asks
	// first, and a removal asks for the key to be typed.
	add := func(name, summary, path string, params []Param, body string) Command {
		return Command{
			Name: name, Summary: summary, Method: http.MethodPost, Path: path, Role: "admin",
			Params: append([]Param{newKey}, params...), Body: raw(`{"key": "{key}", ` + body + `}`),
			Confirm: raw(`{}`), Output: raw(`{"lines": [{"text": "created {input.key}"}]}`),
		}
	}
	set := func(name, summary, path string, params []Param, body string) Command {
		return Command{
			Name: name, Summary: summary, Method: http.MethodPatch, Path: path + "/{key}", Role: "admin",
			Params: append([]Param{key}, params...), Body: raw(`{` + body + `}`),
			Confirm: raw(`{}`), Output: raw(`{"lines": [{"text": "updated {input.key}"}]}`),
		}
	}
	remove := func(name, summary, path string) Command {
		return Command{
			Name: name, Summary: summary, Method: http.MethodDelete, Path: path + "/{key}", Role: "admin",
			Params: []Param{key}, Confirm: raw(`{"type": {"input": "key"}}`),
		}
	}
	list := func(name, summary, path, columns string, params ...Param) Command {
		return Command{
			Name: name, Summary: summary, Method: http.MethodGet, Path: path, Role: "admin",
			Params: params, Output: raw(`{"columns": [` + columns + `]}`),
		}
	}
	const (
		keyColumn  = `{"heading": "key", "path": "key"}`
		whoColumn  = `{"heading": "who sees it", "path": "audience", "values": {"[]": "everyone signed in"}}`
		onColumn   = `{"heading": "on or off", "path": "enabled", "values": {"true": "on", "false": "off"}}`
		nameColumn = `{"heading": "name", "path": "title"}`
		orderOf    = `{"heading": "order", "path": "order"}`
	)

	notices := Command{
		Name: "notices", Summary: "each addon's notices, counted; never what one says or whom it is for",
		Method: http.MethodGet, Path: "/notices", Role: "admin",
		Params: []Param{{Name: "addon", In: "query", Summary: "one addon's alone"}},
		Output: raw(`{"items": "addons", "columns": [{"heading": "addon", "path": "addon"},
			{"heading": "notices", "path": "notices"}, {"heading": "unread", "path": "unread"},
			{"heading": "people", "path": "people"}, {"heading": "newest", "path": "latest", "format": "date"}]}`),
	}

	return []Command{
		list("apps", "every app of the registry", "/apps",
			keyColumn+`, `+nameColumn+`, {"heading": "kind", "path": "kind"},
			{"heading": "address", "path": "baseUrl"}, {"heading": "proxy address", "path": "proxyUrl"}, `+onColumn),
		add("apps add", "registers an app", "/apps", append(withRequired(app, "title"), newEnabled), appBody),
		set("apps set", "changes what it is given of an app, and keeps the rest", "/apps", append(app, enabled), appBody),
		remove("apps remove", "removes the app, and its tiles", "/apps"),

		list("spaces", "every space", "/spaces", keyColumn+`, `+nameColumn+`, `+orderOf+`, `+whoColumn),
		add("spaces add", "adds a space", "/spaces", withRequired(space, "title"), spaceBody),
		set("spaces set", "changes what it is given of a space, and keeps the rest", "/spaces", space, spaceBody),
		remove("spaces remove", "removes the space, and its tiles", "/spaces"),

		list("tiles", "every tile, or a space's", "/tiles",
			keyColumn+`, {"heading": "space", "path": "spaceKey"}, {"heading": "app", "path": "appKey"}, `+nameColumn+`,
			{"heading": "target", "path": "target"}, `+orderOf+`, `+whoColumn+`, `+onColumn,
			Param{Name: "space", In: "query", Summary: "only the tiles of the space with this key"}),
		add("tiles add", "adds a tile", "/tiles", append(withRequired(tile, "app", "space", "title"), newEnabled, audience), tileBody),
		set("tiles set", "changes what it is given of a tile, and keeps the rest", "/tiles", append(tile, enabled, audience), tileBody),
		remove("tiles remove", "removes the tile", "/tiles"),

		list("slots", "every slot row", "/extensions",
			keyColumn+`, {"heading": "addon", "path": "addon"}, {"heading": "slot", "path": "slot"},
			{"heading": "kind", "path": "kind"}, {"heading": "label", "path": "label"},
			{"heading": "order", "path": "ord"}, `+onColumn),
		add("slots add", "adds a slot row", "/extensions", append(withRequired(slot, "slot", "link"), newEnabled), slotBody),
		set("slots set", "changes what it is given of a slot row, and keeps the rest", "/extensions", append(slot, enabled), slotBody),
		remove("slots remove", "removes the slot row", "/extensions"),

		notices,
	}
}

// withRequired are params with those named required, as a new row needs them.
func withRequired(params []Param, names ...string) []Param {
	out := append([]Param{}, params...)
	for i := range out {
		for _, name := range names {
			if out[i].Name == name {
				out[i].Required = true
			}
		}
	}
	return out
}
