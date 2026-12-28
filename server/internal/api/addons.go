package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Addon installation is PULL, not push.
//
// An addon does not register itself. It DECLARES what it contributes — in
// the same capability descriptor the CLI reads — and an admin adds the addon
// in settings by its in-cluster address. portal-api fetches the descriptor
// and creates the app, the tile and the slot rows, all owned by the addon
// key. The addon needs no identity to appear, and removing it is one action:
// everything the platform created for it is deleted by that key.
//
// This is the socket/plug principle applied to installation: the platform
// pulls the plug in. The runtime self-registration API stays for addons that
// change their contributions dynamically; it is no longer the install path.
//
// An addon is a group of workloads: one primary component that serves the
// manifest, plus the components it declares. The platform records which
// workloads belong to which addon and shows their live state and the addon's
// setup state. It never stores the addon's configuration and never deploys
// anything — the installer's deployment channel runs the workloads.

// addonTilePrefix marks tiles the platform created for an addon: an addon owns
// the tile keyed addon.<key> and every tile keyed addon.<key>.<something>.
const addonTilePrefix = "addon."

// ownsTile answers whether a tile key belongs to an addon. The dot matters:
// "example" must not claim "addon.example2".
func ownsTile(tileKey, addonKey string) bool {
	base := addonTilePrefix + addonKey
	return tileKey == base || strings.HasPrefix(tileKey, base+".")
}

// ManifestUI is the optional `ui` section of a capability descriptor: what the
// addon contributes to the portal and the product apps. Everything here is
// data the platform materialises into registry rows.
type ManifestUI struct {
	App struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Icon        string `json:"icon"` // lucide name; defaults to "puzzle"
	} `json:"app"`
	// Console: the addon serves a federated console at embed/… and wants a
	// tile that opens it inside the portal. Ignored when Tiles is non-empty —
	// an addon that lists its own tiles has said what it wants.
	Console bool `json:"console"`
	// Space: an optional launchpad section for this addon's tiles. Without it
	// the tiles land in the space the admin chose at install.
	Space *struct {
		Key   string `json:"key"`
		Title string `json:"title"`
		Ord   int    `json:"ord"`
	} `json:"space,omitempty"`
	// Tiles: an addon with real internal structure (a queue, a backlog, a
	// settings area) can place several tiles instead of the single console
	// one. Each opens a path INSIDE the addon's own console, so this is a
	// curated set of entry points, not a mirror of the addon's whole nav.
	Tiles []struct {
		Key         string `json:"key"` // addon-local; stored as addon.<addon>.<key>
		Title       string `json:"title"`
		Description string `json:"description"`
		Icon        string `json:"icon"`
		Target      string `json:"target"` // e.g. "#/items"; relative to the addon's console
		Ord         int    `json:"ord"`
	} `json:"tiles,omitempty"`
	Slots []struct {
		Key   string `json:"key"` // addon-local; stored as <addon>.<key>
		Slot  string `json:"slot"`
		Kind  string `json:"kind"` // link | action (slots.go)
		Label string `json:"label"`
		Icon  string `json:"icon"`
		// URL is a path on the portal's origin, {q} etc. allowed — or an
		// absolute URL on that origin. An action's leads to the addon's own
		// API: /api/portal/apps/<addon>/….
		URL    string `json:"url"`
		Method string `json:"method,omitempty"` // POST, or empty
		Ord    int    `json:"ord"`
	} `json:"slots"`
}

// ManifestComponent is one entry of a descriptor's optional `components`: a
// workload the addon consists of. Workload is the Deployment and Service name
// in the addon's namespace — the one fact the console matches live state by.
type ManifestComponent struct {
	Name     string   `json:"name"`
	Workload string   `json:"workload"`
	Role     string   `json:"role"` // primary | required | optional
	Summary  string   `json:"summary,omitempty"`
	Topics   []string `json:"topics,omitempty"` // topics this component emits
}

// ManifestSetup is a descriptor's optional `setup`: the addon's own endpoint
// that reports whether it is configured, and the sections that report covers.
// The platform renders the answer and links to where each section is edited;
// it never sees a configuration value.
type ManifestSetup struct {
	Path     string                 `json:"path"` // service-relative GET, reached through the app proxy
	Sections []ManifestSetupSection `json:"sections,omitempty"`
}

// ManifestSetupSection is one checklist entry.
type ManifestSetupSection struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required"`
	Target      string `json:"target,omitempty"` // where it is configured, inside the addon's console
	Ord         int    `json:"ord"`
}

// Manifest limits. Generous for a real addon, small enough that a descriptor
// cannot turn a settings page into something unrenderable.
const (
	maxComponents       = 16
	maxSetupSections    = 16
	maxComponentSummary = 120
	maxSectionTitle     = 60
)

// Component roles.
const (
	rolePrimary  = "primary"
	roleRequired = "required"
	roleOptional = "optional"
)

// addonPlan is what installing a manifest produces. Pure data, so the
// transformation is testable without a database.
type addonPlan struct {
	App   model.App
	Space *model.Space // nil unless the addon asks for its own launchpad section
	// InstallSpace is the space the addon is installed into: where its tiles
	// go unless it asks for its own section. Recorded with the addon, so a
	// refresh that names none puts them back there.
	InstallSpace string
	Tiles        []model.Tile // empty when the addon contributes no launchpad entry
	Rows         []model.Extension
	Components   []model.AddonComponent // never empty: an addon has at least its primary
	Topics       map[string][]string    // component name → topics it declares
	Setup        *ManifestSetup         // normalised; nil when the addon reports no setup
	Version      string
	Manifest     []byte // the descriptor, canonically encoded
	SHA256       string // of Manifest
	// Apps is what the manifest adds to the apps people watch in, as its
	// section extends.chino was read; the manifest keeps what was accepted.
	Apps appsReading
}

// manifestError is a descriptor the platform refuses: the addon answered, but
// what it declared breaks the contract. The admin sees exactly which field.
type manifestError struct{ msg string }

func (e *manifestError) Error() string { return "the addon's manifest is invalid: " + e.msg }

func invalid(format string, args ...any) error {
	return &manifestError{msg: fmt.Sprintf(format, args...)}
}

var errNoService error = &manifestError{msg: "descriptor does not name a service"}

// dnsLabel is an RFC 1123 label: what a Deployment or Service name may be
// when it must also be a single DNS label (no dots).
var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func isDNSLabel(s string) bool { return len(s) <= 63 && dnsLabel.MatchString(s) }

// schemePrefix matches "javascript:", "https:" and the like at the start of a
// target — anything that would leave the addon's console.
var schemePrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// validTarget is the rule for anything that opens a place INSIDE an addon's
// console — tile targets and setup section targets alike: a hash route, a
// query, or a relative path. Never a scheme, never another host, never a
// path that climbs out of /portal/app/<key>.
func validTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	if hasControl(target) || strings.ContainsRune(target, '\\') {
		return errors.New("contains control characters or backslashes")
	}
	if strings.HasPrefix(target, "//") || strings.Contains(target, "://") || schemePrefix.MatchString(target) {
		return errors.New("must stay inside the addon's console (no scheme, no host)")
	}
	path := target
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	decoded, err := decodePath(path)
	if err != nil {
		return err
	}
	for _, seg := range strings.Split(decoded, "/") {
		if seg == ".." {
			return errors.New("must not contain '..'")
		}
	}
	return nil
}

// validSetupPath is the rule for setup.path: a relative GET path on the addon
// itself, which the browser reaches through the portal's app proxy. It is
// the rule of a path (capabilityPath), which every path a descriptor declares
// holds to: so a '.' segment, /./x, is refused too (R.C29).
func validSetupPath(p string) error { return capabilityPath(p) }

// decodePath is the path part of a target or setup path as a browser resolves
// it. A browser treats "%2e%2e", ".%2e" and "%2E." as "..", so a path that
// only spells its dots encoded still climbs out of /portal/app/<key> — or out
// of the app proxy, with the admin's bearer attached. Callers check the
// decoded form. An encoded '/' or '\' is refused outright: a proxy may turn
// it back into a separator.
func decodePath(path string) (string, error) {
	lower := strings.ToLower(path)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return "", errors.New("must not contain an encoded '/' or '\\'")
	}
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return "", errors.New("contains an invalid percent-escape")
	}
	return decoded, nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// installHost is the workload an install address names: the first DNS label
// of its host, which is the Service name whether the admin typed
// http://example, http://example:8080 or http://example.ns.svc.cluster.local.
// An IP address names no Service, so it names no workload: "".
func installHost(proxyURL string) string {
	u, err := url.Parse(strings.TrimSpace(proxyURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if net.ParseIP(host) != nil {
		return ""
	}
	if i := strings.IndexByte(host, '.'); i >= 0 {
		host = host[:i]
	}
	return host
}

// installAddress says what is wrong with an install's address, "" when
// nothing is: an http(s) URL of the addon's primary Service in the cluster,
// whose host is a DNS-1123 label — http://example, or
// http://example.<namespace>.svc. It is checked before anything is read, so
// a malformed address is the request's fault (400), never a gateway's.
func installAddress(raw string) string {
	if why := proxyAddress(raw); why != "" {
		return why
	}
	if !isDNSLabel(installHost(raw)) {
		return fmt.Sprintf("proxyUrl %q must name the addon's primary Service — its host a DNS-1123 label, not an IP address", raw)
	}
	return ""
}

// proxyAddress says what is wrong with an address portal-api proxies to and
// reads descriptors at, "" when nothing is: an http(s) URL in the cluster, as
// embedTarget takes it. The registry holds an app's proxyUrl to it as an
// install holds its address, so an address the proxy would refuse is refused
// where it is written.
func proxyAddress(raw string) string {
	if _, err := embedTarget(raw); err != nil {
		var parse *url.Error
		switch {
		case errors.As(err, &parse):
			return fmt.Sprintf("proxyUrl %q is no URL portal-api can read: %v — the addon's in-cluster address, e.g. http://example", raw, parse.Err)
		case errors.Is(err, errBadProxyScheme):
			return fmt.Sprintf("proxyUrl %q is no http(s) URL: the addon's in-cluster address starts with http:// or https://, e.g. http://example", raw)
		case errors.Is(err, errBadProxyHost):
			return fmt.Sprintf("proxyUrl %q names no host: the addon's in-cluster address names its Service, e.g. http://example", raw)
		case errors.Is(err, errExternalProxyHost):
			return fmt.Sprintf("proxyUrl %q is no in-cluster address: it names the addon's Service, e.g. http://example or http://example.<namespace>.svc", raw)
		default:
			return fmt.Sprintf("proxyUrl %q: %v", raw, err)
		}
	}
	return ""
}

// sameAddress answers whether two install addresses reach the same place:
// scheme and host compared without case, an explicit default port equal to
// none, a trailing slash ignored.
func sameAddress(a, b string) bool { return normalAddress(a) == normalAddress(b) }

// normalAddress is an address as sameAddress compares it.
func normalAddress(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return strings.TrimRight(s, "/")
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	}
	return scheme + "://" + host + strings.TrimRight(u.Path, "/")
}

// planComponents validates the declared components, or synthesises the
// implicit one: an addon that declares none is exactly its primary workload,
// the one the admin typed the address of. The implicit component obeys the
// rules a declared one does — its name is the service, so the service must be
// a DNS-1123 label.
func planComponents(d Descriptor, service, host string) ([]model.AddonComponent, map[string][]string, error) {
	if len(d.Components) == 0 {
		if !isDNSLabel(service) {
			return nil, nil, invalid("service %q must be a DNS-1123 label when the manifest declares no components — it names the implicit primary component", service)
		}
		return []model.AddonComponent{{Name: service, Workload: host, Role: rolePrimary}}, nil, nil
	}
	if len(d.Components) > maxComponents {
		return nil, nil, invalid("components: at most %d, got %d", maxComponents, len(d.Components))
	}
	var (
		out       []model.AddonComponent
		names     = map[string]bool{}
		workloads = map[string]bool{}
		primaries []string
	)
	for i, c := range d.Components {
		name, workload, role := strings.TrimSpace(c.Name), strings.TrimSpace(c.Workload), strings.TrimSpace(c.Role)
		switch {
		case !isDNSLabel(name):
			return nil, nil, invalid("components[%d].name %q must be a DNS-1123 label", i, c.Name)
		case names[name]:
			return nil, nil, invalid("components[%d].name %q is declared twice", i, name)
		case !isDNSLabel(workload):
			return nil, nil, invalid("components[%d].workload %q must be a DNS-1123 label (a Deployment and Service name, no dots)", i, c.Workload)
		case workloads[workload]:
			return nil, nil, invalid("components[%d].workload %q is declared twice", i, workload)
		case role != rolePrimary && role != roleRequired && role != roleOptional:
			return nil, nil, invalid("components[%d].role %q must be primary, required or optional", i, c.Role)
		case utf8.RuneCountInString(c.Summary) > maxComponentSummary:
			return nil, nil, invalid("components[%d].summary is longer than %d characters", i, maxComponentSummary)
		}
		names[name], workloads[workload] = true, true
		if role == rolePrimary {
			primaries = append(primaries, workload)
		}
		out = append(out, model.AddonComponent{
			Name: name, Workload: workload, Role: role, Summary: strings.TrimSpace(c.Summary), Order: i,
		})
	}
	if len(primaries) != 1 {
		return nil, nil, invalid("components: exactly one primary is required, got %d", len(primaries))
	}
	// The primary is the workload that served this manifest. Anything else
	// would let an addon claim to be something the admin did not point at.
	if primaries[0] != host {
		return nil, nil, invalid("components: the primary workload %q is not the install address host %q", primaries[0], host)
	}
	return out, componentTopics(d), nil
}

// componentTopics maps component name → the topics it declares. Topics are
// not stored in rows; they are read back from the manifest.
func componentTopics(d Descriptor) map[string][]string {
	out := map[string][]string{}
	for _, c := range d.Components {
		for _, t := range c.Topics {
			if t = strings.TrimSpace(t); t != "" {
				name := strings.TrimSpace(c.Name)
				out[name] = append(out[name], t)
			}
		}
	}
	return out
}

// normaliseSetup validates setup and returns it with defaults applied and
// sections in display order. Nil in, nil out.
func normaliseSetup(s *ManifestSetup) (*ManifestSetup, error) {
	if s == nil {
		return nil, nil
	}
	out := &ManifestSetup{Path: strings.TrimSpace(s.Path)}
	if err := validSetupPath(out.Path); err != nil {
		return nil, invalid("setup.path %q %v", s.Path, err)
	}
	if len(s.Sections) > maxSetupSections {
		return nil, invalid("setup.sections: at most %d, got %d", maxSetupSections, len(s.Sections))
	}
	keys := map[string]bool{}
	for i, sec := range s.Sections {
		sec.Key, sec.Title, sec.Target = strings.TrimSpace(sec.Key), strings.TrimSpace(sec.Title), strings.TrimSpace(sec.Target)
		sec.Description = strings.TrimSpace(sec.Description)
		switch {
		case !isDNSLabel(sec.Key):
			return nil, invalid("setup.sections[%d].key %q must be a DNS-1123 label", i, sec.Key)
		case keys[sec.Key]:
			return nil, invalid("setup.sections[%d].key %q is declared twice", i, sec.Key)
		case utf8.RuneCountInString(sec.Title) > maxSectionTitle:
			return nil, invalid("setup.sections[%d].title is longer than %d characters", i, maxSectionTitle)
		}
		if err := validTarget(sec.Target); err != nil {
			return nil, invalid("setup.sections[%d].target %q %v", i, sec.Target, err)
		}
		keys[sec.Key] = true
		if sec.Title == "" {
			sec.Title = sec.Key
		}
		out.Sections = append(out.Sections, sec)
	}
	sort.SliceStable(out.Sections, func(i, j int) bool { return out.Sections[i].Ord < out.Sections[j].Ord })
	return out, nil
}

// canonicalManifest encodes a descriptor the same way wherever it was decoded,
// so the hash of what was installed is comparable with the hash of what the
// addon serves now. Its extends is what an install keeps of it (keptExtends).
func canonicalManifest(d Descriptor) ([]byte, string) {
	d.Extends = keptExtends(d)
	b, _ := json.Marshal(d)
	sum := sha256.Sum256(b)
	return b, hex.EncodeToString(sum[:])
}

// planAddon turns a fetched descriptor into registry rows. Ownership is by
// construction: the app key IS the addon key, the tile is addon.<key>, every
// slot row carries addon=<key> and a key under <key>. — so uninstall can be
// "everything with this key" and cannot miss.
//
// origin is the portal's public origin (scheme://host). Slot URLs in a manifest
// are relative to the portal ("/portal/app/<key>?q={q}") because an addon does
// not know where it is installed; product apps may live on other hosts and
// render rows as plain links, so the platform absolutises them here, at the
// one moment it knows both. A manifest's slot rows obey the slot rules
// (slots.go) — an absolute URL is accepted on origin only, and an action
// leads to the addon's own API — and one that breaks them refuses the
// manifest rather than being dropped, so the admin sees why.
func planAddon(proxyURL string, d Descriptor, spaceKey, origin string) (addonPlan, error) {
	key := strings.TrimSpace(d.Service)
	if key == "" {
		return addonPlan{}, errNoService
	}
	// Its service is its app's key, which is one segment of a path (R.C29).
	if err := appKey(key); err != nil {
		return addonPlan{}, invalid("its service is its app's key, and %s", badAppKey(key, err))
	}
	// An install follows discovery: a manifest that discovery would leave out
	// is refused here, with the reason discovery's log would give. Installed,
	// the addon's commands would be missing from every answer, with nothing
	// to tell the admin who saw the install go well.
	if why, all := d.leftOut(nil); why != "" {
		from := "its commands would be left out of discovery"
		if !all {
			from = "its commands would be left out of what discovery answers a CLI of this platform's version"
		}
		return addonPlan{}, invalid("%s: %s", from, why)
	}
	// The primary workload is the host of the address, so the host must be a
	// Service name. Otherwise http://[fe80::1] would record a workload no
	// Deployment can have, and http://localhost:8081 and :8082 one workload
	// two addons then fight over.
	host := installHost(proxyURL)
	if !isDNSLabel(host) {
		return addonPlan{}, fmt.Errorf(
			"the install address %q must name the addon's primary Service — its host a DNS-1123 label, not an IP address", proxyURL)
	}
	components, topics, err := planComponents(d, key, host)
	if err != nil {
		return addonPlan{}, err
	}
	setup, err := normaliseSetup(d.Setup)
	if err != nil {
		return addonPlan{}, err
	}
	// What it adds to the apps: a section that breaks a rule of schema 1
	// refuses the manifest, one of a schema this platform doesn't know is
	// set aside (19.C1).
	apps, err := readApps(d)
	if err != nil {
		return addonPlan{}, err
	}
	ui := d.UI
	title, desc, icon := key, "", "puzzle"
	console := false
	if ui != nil {
		if ui.App.Title != "" {
			title = ui.App.Title
		}
		desc = ui.App.Description
		if ui.App.Icon != "" {
			icon = ui.App.Icon
		}
		console = ui.Console
	}
	if desc == "" {
		desc = "addon"
	}
	manifest, sum := canonicalManifest(d)
	plan := addonPlan{
		App: model.App{
			Key: key, Title: title, Description: desc, Kind: "tool", Icon: icon, Enabled: true,
			BaseURL: "/portal/app/" + key, ProxyURL: proxyURL,
		},
		InstallSpace: spaceKey,
		Components:   components, Topics: topics, Setup: setup, Apps: apps,
		Version: d.Version, Manifest: manifest, SHA256: sum,
	}
	// An addon's own space, when it asks for one: a section of the launchpad
	// that belongs to it and goes away with it.
	if ui != nil && ui.Space != nil && strings.TrimSpace(ui.Space.Key) != "" {
		sp := model.Space{Key: strings.TrimSpace(ui.Space.Key), Title: ui.Space.Title, Order: ui.Space.Ord}
		if sp.Title == "" {
			sp.Title = sp.Key
		}
		plan.Space = &sp
		spaceKey = sp.Key
	}

	tile := func(k, t, d, ic, target string, ord int) model.Tile {
		return model.Tile{
			Key: k, AppKey: key, SpaceKey: spaceKey,
			Title: t, Description: d, Icon: ic,
			Target: target, Order: ord, Open: "inline", Enabled: true,
		}
	}
	switch {
	case ui != nil && len(ui.Tiles) > 0:
		// Explicit tiles: each opens a path inside the addon's own console.
		for i, t := range ui.Tiles {
			local := strings.TrimSpace(t.Key)
			if local == "" || t.Title == "" {
				continue // a tile with no identity or nothing to say
			}
			if err := validTarget(t.Target); err != nil {
				return addonPlan{}, invalid("ui.tiles[%d].target %q %v", i, t.Target, err)
			}
			ic := t.Icon
			if ic == "" {
				ic = icon
			}
			plan.Tiles = append(plan.Tiles, tile(
				addonTilePrefix+key+"."+local, t.Title, t.Description, ic,
				"/portal/app/"+key+trimLeadingSlash(t.Target), t.Ord))
		}
	case console:
		plan.Tiles = append(plan.Tiles, tile(addonTilePrefix+key, title, desc, icon, "/portal/app/"+key, 900))
	}
	if ui != nil {
		var origins []string
		if origin != "" {
			o, err := normaliseOrigin(origin)
			if err != nil {
				return addonPlan{}, fmt.Errorf("the portal's public origin: %w", err)
			}
			origin, origins = o, []string{o}
		}
		for i, s := range ui.Slots {
			if s.Slot == "" || s.Label == "" || strings.TrimSpace(s.URL) == "" {
				continue // a contribution with nowhere to go or nothing to say
			}
			local := s.Key
			if local == "" {
				local = s.Slot
			}
			row, err := checkSlot(model.Extension{
				Key: key + "." + local, Addon: key, Slot: s.Slot, Kind: s.Kind,
				Label: s.Label, Icon: s.Icon, URL: s.URL, Method: s.Method, Order: s.Ord, Enabled: true,
			}, origins, proxyPath(key))
			if err != nil {
				return addonPlan{}, invalid("ui.slots[%d]: %v", i, err)
			}
			if row.URL, err = withOrigin(origin, row.URL); err != nil {
				return addonPlan{}, invalid("ui.slots[%d]: %v", i, err)
			}
			plan.Rows = append(plan.Rows, row)
		}
	}
	return plan, nil
}

// install is the plan as the store writes it. What it adds to the apps is
// approved by nobody: an install the admin confirmed says so itself.
func (p addonPlan) install() store.AddonInstall {
	return store.AddonInstall{
		App: p.App, Space: p.Space, Tiles: p.Tiles, Rows: p.Rows,
		Addon: model.Addon{
			Key: p.App.Key, Address: p.App.ProxyURL, Version: p.Version,
			Manifest: p.Manifest, ManifestSHA256: p.SHA256, Space: p.InstallSpace,
		},
		Components:    p.Components,
		Contributions: p.Apps.kept(),
	}
}

// logSetAside says in the log, once the addon is installed, that its section
// for the apps was set aside: a chart addon's registration has no check that
// would say it. The schema is the addon's word, and quoted.
func (p addonPlan) logSetAside() {
	if p.Apps.setAside {
		log.Printf("addons: %q is installed without its section extends.chino, whose schema %q this platform doesn't know: nothing is added to the apps", p.App.Key, p.Apps.schema)
	}
}

// trimLeadingSlash joins a tile target to the addon's console base without
// doubling the separator. A target is a path or hash INSIDE the console
// ("#/items", "/items"), never somewhere else.
func trimLeadingSlash(target string) string {
	target = strings.TrimSpace(target)
	if target == "" || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "?") {
		return target
	}
	return "/" + strings.TrimLeft(target, "/")
}

// conflictError is an install the registry refuses although the manifest is
// valid: something by that name already exists and is not the addon's.
type conflictError struct{ msg string }

func (e *conflictError) Error() string { return e.msg }

// registered is what the registry already holds under a plan's key.
type registered struct {
	app   *model.App   // nil when no app has the key
	addon *model.Addon // nil when the key was never installed as an addon
}

// adopts answers whether an install takes over an existing app that has no
// addon record: an addon installed before the addons table that left no tile
// and no slot row to backfill it by. It is recognisable by what an install
// wrote — the same proxy address and the addon base URL — so installing it
// again at that address refreshes it, as it always did. Any other app of that
// key was registered by hand and stays a conflict.
func (r registered) adopts(p addonPlan) bool {
	return r.app != nil && r.addon == nil &&
		sameAddress(r.app.ProxyURL, p.App.ProxyURL) && r.app.BaseURL == p.App.BaseURL
}

// movedFrom is the address an installed addon is recorded at when the plan
// installs it from a different one; "" when nothing moves.
func (r registered) movedFrom(p addonPlan) string {
	if r.addon == nil || r.addon.Address == "" || sameAddress(r.addon.Address, p.App.ProxyURL) {
		return ""
	}
	return r.addon.Address
}

// installConflict checks the four things an install must never take:
//
//   - an app of the same key that was not installed as an addon — installing
//     would silently turn a hand-registered app into an addon and let removal
//     delete it;
//   - an installed addon's address, unless the admin confirmed the move — any
//     address serving a manifest with the same service would otherwise
//     redirect the addon's proxy, and every bearer it forwards, elsewhere;
//   - a platform workload — an addon declaring the platform's own Deployment
//     as its component would make the console, and its removal notice, lie;
//   - a workload another addon already declared — one Deployment cannot be
//     two addons' component.
//
// platform is the set of platform-owned workload names (empty when the
// platform cannot see workloads); claims maps workload → owning addon key.
func installConflict(p addonPlan, reg registered, replaceAddress bool, platform map[string]bool, claims map[string]string) error {
	if reg.app != nil && reg.addon == nil && !reg.adopts(p) {
		return &conflictError{msg: fmt.Sprintf(
			"an app with key %q is already registered and was not installed as an addon — remove or rename that app first", p.App.Key)}
	}
	if from := reg.movedFrom(p); from != "" && !replaceAddress {
		return &conflictError{msg: fmt.Sprintf(
			"addon %q is installed from %s — installing it from %s moves it there; check shows the move, and installing must confirm it with replaceAddress",
			p.App.Key, from, p.App.ProxyURL)}
	}
	for _, c := range p.Components {
		if platform[c.Workload] {
			return &conflictError{msg: fmt.Sprintf(
				"component %q names workload %q, which is a platform deployment", c.Name, c.Workload)}
		}
		if owner, ok := claims[c.Workload]; ok && owner != p.App.Key {
			return &conflictError{msg: fmt.Sprintf(
				"component %q names workload %q, which addon %q already declares", c.Name, c.Workload, owner)}
		}
	}
	return nil
}

// fetchManifest reads an addon's descriptor from its in-cluster address: the
// one of version 2 where the addon serves one, else the one of version 1, by
// the rule discovery reads by and at the places discovery reads at — under
// the address as it was typed, its scheme, host and path, and for version 1
// at its origin too, where the address has a path and serves no descriptor
// under it (fetchDescriptor, originDescriptor). The address is validated
// exactly like the embed proxy's target — the request never decides where
// portal-api connects to — and a redirect is not followed: the address a
// chart's author names answers for itself, or not at all.
func fetchManifest(ctx context.Context, proxyURL string) (Descriptor, error) {
	return readManifest(ctx, proxyURL, nil)
}

// installManifest is the manifest an install by address reads: at the places
// discovery reads, and none it leaves out (R.C29). Where an app whose
// descriptor discovery reads is registered at the origin itself of an address
// that has a path and serves no descriptor under it, what that app's read
// comes to is the origin's answer, as it is in discovery: a descriptor of
// version 1 there is the one the address shares, and for anything else
// discovery reads none for the address — so the install is refused, and says
// why, rather than record an addon whose commands are never offered.
func (a *API) installManifest(ctx context.Context, proxyURL string) (Descriptor, error) {
	return readManifest(ctx, proxyURL, func(root string) ([]string, error) {
		apps, err := a.readableApps(ctx, &discoveryNotes{})
		var at []string
		for _, app := range apps {
			if address, _ := readAddresses(app.target); sameAddress(address, root) {
				at = append(at, app.key)
			}
		}
		sort.Strings(at)
		return at, err
	})
}

// readManifest reads a manifest as fetchManifest says. atOrigin, where it is
// given, names the apps discovery reads at an origin itself.
func readManifest(ctx context.Context, proxyURL string, atOrigin func(root string) ([]string, error)) (Descriptor, error) {
	target, err := embedTarget(proxyURL)
	if err != nil {
		return Descriptor{}, fmt.Errorf("proxy url: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: noRedirects}
	address, root := readAddresses(target)
	d, _, err := fetchDescriptor(ctx, client, address+wellKnownCapabilityV2, address+wellKnownCapability, addonDescriptorLimit)
	var (
		none        *descriptorNone
		unreachable *descriptorUnreachable
		refused     *descriptorRefused
	)
	if errors.As(err, &none) && !sameAddress(address, root) {
		d, _, err = originDescriptor(ctx, client, root, addonDescriptorLimit)
		if err == nil && atOrigin != nil {
			apps, listErr := atOrigin(root)
			if listErr != nil {
				return Descriptor{}, fmt.Errorf("the registry could not be read to tell whose descriptor the origin %s serves: %w", root, listErr)
			}
			// The app an install writes is keyed by its service: one of that
			// key at the origin is the app that moves, and not another's.
			if others := slices.DeleteFunc(apps, func(key string) bool { return key == strings.TrimSpace(d.Service) }); len(others) > 0 {
				shared, version, sharedErr := fetchDescriptor(ctx, client, root+wellKnownCapabilityV2, root+wellKnownCapability, addonDescriptorLimit)
				switch {
				case errors.As(sharedErr, &unreachable):
					err = sharedErr
				case sharedErr != nil || version != 1:
					return Descriptor{}, &conflictError{msg: fmt.Sprintf(
						"the addon serves no capability descriptor under %s, and its origin %s is the app %q's, which is read there for itself, not for an address under it: discovery would offer none of this addon's commands — serve the descriptor under the address, or remove that app first",
						address, root, others[0])}
				default:
					d = shared
				}
			}
		}
	}
	switch {
	case errors.As(err, &unreachable):
		return Descriptor{}, fmt.Errorf("the addon did not answer at %s: %w", proxyURL, unreachable.err)
	case errors.As(err, &none) && none.status != http.StatusOK:
		return Descriptor{}, fmt.Errorf("the addon answered %d for its capability descriptor — is it a zaentrum addon?", none.status)
	case errors.As(err, &none):
		return Descriptor{}, errors.New("the addon serves no capability descriptor: what it answers is no JSON object — is it a zaentrum addon?")
	case errors.As(err, &refused) && refused.status != 0:
		return Descriptor{}, fmt.Errorf("the addon answered %d for its capability descriptor — is it a zaentrum addon?", refused.status)
	case errors.As(err, &refused):
		// The addon answered, and its answer breaks a rule of a descriptor:
		// refused with the reason, not a gateway's failure (#24).
		return Descriptor{}, invalid("its capability descriptor is not one the platform takes: %s", refused.msg)
	case err != nil:
		return Descriptor{}, fmt.Errorf("the addon's descriptor is not one the platform takes: %w", err)
	}
	return d, nil
}

// requestOrigin is the public origin the install request arrived on — the
// portal's own, since the settings console is what sends it. Behind the
// cluster's router the forwarded headers carry it; a direct call falls back to
// the request host. publicBase in the body overrides both for scripted
// installs made from inside the cluster.
func requestOrigin(r *http.Request) string {
	scheme := r.Header.Get("X-Forwarded-Proto")
	if scheme == "" {
		scheme = "http"
		if r.TLS != nil {
			scheme = "https"
		}
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	if i := strings.IndexByte(host, ','); i >= 0 {
		host = strings.TrimSpace(host[:i])
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

// ─── live state ──────────────────────────────────────────────────────────────

// componentView is one declared component with the live state of its workload.
// The state fields are null when the workload is not deployed; phase is
// "unknown" (the rest null) when the platform cannot see workloads at all —
// "not deployed" and "cannot tell" are different facts.
type componentView struct {
	Name     string   `json:"name"`
	Workload string   `json:"workload"`
	Role     string   `json:"role"`
	Summary  string   `json:"summary"`
	Topics   []string `json:"topics,omitempty"`
	Phase    *string  `json:"phase"`
	Ready    *int     `json:"ready"`
	Desired  *int     `json:"desired"`
	Restarts *int     `json:"restarts"`
	Reason   *string  `json:"reason"`
}

const phaseUnknown = "unknown"

// componentViews matches components to live workloads by name: workload ==
// operator Instance name. known is false when the operator service is
// unavailable.
func componentViews(cs []model.AddonComponent, topics map[string][]string, live map[string]operator.Instance, known bool) []componentView {
	out := make([]componentView, 0, len(cs))
	for _, c := range cs {
		v := componentView{Name: c.Name, Workload: c.Workload, Role: c.Role, Summary: c.Summary, Topics: topics[c.Name]}
		switch in, ok := live[c.Workload]; {
		case !known:
			v.Phase = ptr(phaseUnknown)
		case ok:
			v.Phase, v.Reason = ptr(in.Phase), ptr(in.Reason)
			v.Ready, v.Desired, v.Restarts = ptr(in.ReadyReplicas), ptr(in.DesiredReplicas), in.Restarts
		}
		out = append(out, v)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

// workloadSource is the operator service as the addon endpoints use it: is
// there a cluster, and what runs in it. *operator.Service implements it; tests
// substitute a fake.
type workloadSource interface {
	Available() bool
	Instances(ctx context.Context) ([]operator.Instance, error)
}

// inCluster: the platform runs where workloads exist to be seen.
func (a *API) inCluster() bool { return a.workloads != nil && a.workloads.Available() }

// liveWorkloads reads the namespace's workloads once for a request. known is
// false when the platform cannot see them (not in a cluster, or the apiserver
// refused).
func (a *API) liveWorkloads(ctx context.Context) (live map[string]operator.Instance, known bool) {
	if !a.inCluster() {
		return nil, false
	}
	instances, err := a.workloads.Instances(ctx)
	if err != nil {
		return nil, false
	}
	live = make(map[string]operator.Instance, len(instances))
	for _, in := range instances {
		live[in.Name] = in
	}
	return live, true
}

// platformWorkloads is the set of workload names the platform itself owns.
func platformWorkloads(live map[string]operator.Instance) map[string]bool {
	out := map[string]bool{}
	for name, in := range live {
		if in.Group == "platform" {
			out[name] = true
		}
	}
	return out
}

// ─── handlers ────────────────────────────────────────────────────────────────

// installAddon handles POST /api/portal/addons {proxyUrl, space?, publicBase?, dryRun?, replaceAddress?, approveContributions?, manifestSha256?}.
//
// dryRun answers "what would installing this do" — the plan, the live state of
// each declared workload and any conflict — and writes nothing. A move to
// another address is not refused by a dry run but reported as previousAddress,
// so the admin sees it before confirming it with replaceAddress. A real
// install writes the app, space, tiles, rows, the addon and its components in
// one transaction.
//
// adds lists what the addon adds to the apps, each contribution in the words
// of chapter 19, and whether it waits for an admin's approval; manifestSha256
// is the hash of the manifest read. approveContributions approves what the
// check listed, as confirming the install does, and names that check's
// manifestSha256: an install that reads another manifest is refused, 409, and
// approves nothing. Without approveContributions nothing is approved: a
// contribution that is new, moved, handed more or answered to more people
// waits, and what was approved stays (approval.go).
func (a *API) installAddon(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProxyURL             string `json:"proxyUrl"`
		Space                string `json:"space"`
		PublicBase           string `json:"publicBase"`
		DryRun               bool   `json:"dryRun"`
		ReplaceAddress       bool   `json:"replaceAddress"`
		ApproveContributions bool   `json:"approveContributions"`
		ManifestSHA256       string `json:"manifestSha256"`
	}
	if status, why := readInstallBody(w, r, &body); why != "" {
		http.Error(w, why, status)
		return
	}
	if strings.TrimSpace(body.ProxyURL) == "" {
		http.Error(w, "proxyUrl is required (the addon's in-cluster address, e.g. http://example)", http.StatusBadRequest)
		return
	}
	body.ManifestSHA256 = strings.TrimSpace(body.ManifestSHA256)
	if why := badHash(body.ManifestSHA256); why != "" {
		badRequest(w, why)
		return
	}
	ctx := r.Context()
	proxyURL := strings.TrimSpace(body.ProxyURL)
	// An address portal-api cannot read is the request's fault: refused
	// before anything is read (#24).
	if why := installAddress(proxyURL); why != "" {
		badRequest(w, why)
		return
	}
	d, err := a.installManifest(ctx, proxyURL)
	var (
		conflict *conflictError
		refused  *manifestError
	)
	switch {
	case errors.As(err, &conflict):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case errors.As(err, &refused):
		// The addon answered; what it answered is refused, with the reason.
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	case err != nil:
		// The addon was not reached, or answered with a failure.
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// The space the tiles go to: the one the request names, else — a refresh
	// names none — the one the addon was installed into.
	space := strings.TrimSpace(body.Space)
	if space != "" {
		switch ok, err := a.spaceExists(ctx, space); {
		case err != nil:
			serverError(w, err)
			return
		case !ok:
			badRequest(w, fmt.Sprintf("space %q does not exist — add it in settings → spaces, or install into another", space))
			return
		}
	} else {
		space = a.installSpace(ctx, strings.TrimSpace(d.Service))
	}
	// The origin slot URLs are made absolute with is the instance's own: the
	// one this request came in on, or publicBase for a scripted install from
	// inside the cluster — which, when the platform names its hostname, must
	// be that one.
	origin := strings.TrimSpace(body.PublicBase)
	if origin != "" {
		o, err := normaliseOrigin(origin)
		if err != nil {
			badRequest(w, "publicBase: "+err.Error())
			return
		}
		if own := a.platformOrigin(ctx); own != "" && o != own {
			badRequest(w, fmt.Sprintf("publicBase %s is not this platform's origin, %s", o, own))
			return
		}
		origin = o
	} else {
		origin = requestOrigin(r)
	}
	plan, err := planAddon(proxyURL, d, space, origin)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}

	var reg registered
	if reg.app, err = a.addons.GetApp(ctx, plan.App.Key); errors.Is(err, store.ErrNotFound) {
		reg.app = nil
	} else if err != nil {
		serverError(w, err)
		return
	}
	if reg.addon, err = a.addons.GetAddon(ctx, plan.App.Key); errors.Is(err, store.ErrNotFound) {
		reg.addon = nil
	} else if err != nil {
		serverError(w, err)
		return
	}
	if reg.addon != nil && reg.addon.ChartRef != "" {
		// The platform keeps a chart addon registered from its chart; an
		// install by address would make it an addon nobody upgrades.
		http.Error(w, fmt.Sprintf("addon %q is installed from the chart %s — upgrade or reconfigure it as a chart addon", plan.App.Key, reg.addon.ChartRef),
			http.StatusConflict)
		return
	}
	claims, err := a.addons.WorkloadClaims(ctx)
	if err != nil {
		serverError(w, err)
		return
	}
	live, known := a.liveWorkloads(ctx)
	if err := installConflict(plan, reg, body.ReplaceAddress || body.DryRun, platformWorkloads(live), claims); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	// In a cluster whose workloads cannot be listed right now, nothing proves
	// that no component names a platform Deployment. A check may still show
	// the plan — its components read "unknown" — but an install waits. Outside
	// a cluster there are no workloads to take.
	if !known && !body.DryRun && a.inCluster() {
		http.Error(w, "the platform cannot list its workloads right now, so it cannot verify that no component is a platform deployment — try again shortly",
			http.StatusServiceUnavailable)
		return
	}

	// The space it brings, if it brings one, is held to the registry's rules
	// for spaces (H.C12), at a check as at an install.
	switch why, err := a.addonSpaceRefusal(ctx, plan.Space); {
	case err != nil:
		serverError(w, err)
		return
	case why != "":
		http.Error(w, why, http.StatusUnprocessableEntity)
		return
	}

	// What it would add, for a check: decided as an install would, over what
	// the registry holds. An install answers what the store decided.
	var before []model.AddonContribution
	if reg.addon != nil {
		before = reg.addon.Contributions
	}
	out := map[string]any{
		"key": plan.App.Key, "app": plan.App, "space": plan.Space, "installSpace": plan.InstallSpace,
		"tiles": len(plan.Tiles), "slots": len(plan.Rows),
		"commands": len(d.Commands), "checks": len(d.Checks),
		"contributions":   plan.Apps.contributions(),
		"adds":            plan.Apps.adds(model.ApproveContributions(before, plan.Apps.kept(), body.ApproveContributions)),
		"manifestSha256":  plan.SHA256,
		"version":         plan.Version,
		"components":      componentViews(plan.Components, plan.Topics, live, known),
		"setup":           plan.Setup,
		"refresh":         reg.addon != nil || reg.adopts(plan),
		"adopt":           reg.adopts(plan),
		"previousAddress": reg.movedFrom(plan),
		"dryRun":          body.DryRun,
	}
	// The check says that a section of a schema this platform doesn't know
	// adds nothing.
	if plan.Apps.setAside {
		out["contributionsNote"] = appsSetAside
	}
	if body.DryRun {
		writeJSON(w, http.StatusOK, out)
		return
	}
	// What is approved is what a check listed: the manifest it read.
	if status, why := approvedUnseen(body.ApproveContributions, body.ManifestSHA256, plan.SHA256); why != "" {
		http.Error(w, why, status)
		return
	}
	in := plan.install()
	in.ApproveContributions = body.ApproveContributions
	decided, err := a.addons.InstallAddon(ctx, in)
	if err != nil {
		if errors.Is(err, store.ErrWorkloadClaimed) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		serverError(w, err)
		return
	}
	out["adds"] = plan.Apps.adds(decided)
	plan.logSetAside()
	invalidateDiscovery() // the CLI surface changed
	a.kickAutomations(nil)
	writeJSON(w, http.StatusOK, out)
}

// installedAddon is one row of settings → addons.
type installedAddon struct {
	Key         string    `json:"key"`
	Title       string    `json:"title"`
	ProxyURL    string    `json:"proxyUrl"`
	Version     string    `json:"version"`
	InstalledAt time.Time `json:"installedAt"`
	RefreshedAt time.Time `json:"refreshedAt"`
	Tiles       int       `json:"tiles"`
	Slots       int       `json:"slots"`
	// Space is the space the addon was installed into, which a refresh
	// keeps; "" when it is not recorded.
	Space      string          `json:"space"`
	Components []componentView `json:"components"`
	Setup      *ManifestSetup  `json:"setup"`
	// RefreshAvailable: the addon now serves a different manifest than the
	// one installed — it was redeployed and its contributions may have moved.
	RefreshAvailable bool `json:"refreshAvailable"`

	// Chart is the Helm chart the operator installs the addon from; nil for
	// an addon added by its address. Phase and Suspended are its
	// ZaentrumAddon's (addoncharts.go).
	Chart     *chartInfo `json:"chart"`
	Phase     string     `json:"phase,omitempty"`
	Suspended bool       `json:"suspended"`
	// Registered: the registry holds the addon. A chart addon the operator
	// has not made ready yet is listed with nothing registered.
	Registered        bool   `json:"registered"`
	RegistrationError string `json:"registrationError,omitempty"`

	// Contributions are what the addon adds to the apps, each with where it
	// goes, its title, whether it waits for approval and its switch (19.C3);
	// ManifestSHA256 is the hash of the manifest they hold for, which an
	// approval from this list names (switches.go).
	Contributions  []contributionRow `json:"contributions"`
	ManifestSHA256 string            `json:"manifestSha256,omitempty"`
}

// listAddons handles GET /api/portal/addons: what the addons table records,
// with each component's live state and whether a refresh would change
// anything — merged with the ZaentrumAddons, so a chart addon shows its chart,
// phase and components, and one not registered yet is listed too.
func (a *API) listAddons(w http.ResponseWriter, r *http.Request) {
	rows, err := a.addonRows(r.Context(), "")
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// getAddon handles GET /api/portal/addons/{key}: the addon's row of the list,
// exactly as the list has it — a chart addon not registered yet included — or
// 404 when there is no addon by that key.
func (a *API) getAddon(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	rows, err := a.addonRows(r.Context(), key)
	switch {
	case err != nil:
		serverError(w, err)
	case len(rows) == 0:
		http.Error(w, "no such addon", http.StatusNotFound)
	default:
		writeJSON(w, http.StatusOK, rows[0])
	}
}

// addonRows are the rows of settings → addons: every addon, or with key only
// the one by that key (none when there is no such addon).
func (a *API) addonRows(ctx context.Context, key string) ([]installedAddon, error) {
	var addons []model.Addon
	if key == "" {
		list, err := a.addons.ListAddons(ctx)
		if err != nil {
			return nil, err
		}
		addons = list
	} else {
		switch ad, err := a.addons.GetAddon(ctx, key); {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return nil, err
		default:
			addons = []model.Addon{*ad}
		}
	}
	live, known := a.liveWorkloads(ctx)
	charts := a.chartAddonsByName(ctx)
	if key != "" && charts != nil {
		only := map[string]operator.ChartAddon{}
		if ca, ok := charts[key]; ok {
			only[key] = ca
		}
		charts = only
	}
	var regErrors map[string]string
	if charts != nil {
		regErrors = a.registrationErrors(ctx)
	}
	served := map[string]string{} // service → sha256 of the manifest it serves now
	if len(addons) > 0 {
		if found, ok := a.discover(ctx); ok {
			for _, d := range found.descs {
				_, sum := canonicalManifest(d)
				served[d.Service] = sum
			}
		}
	}
	out := make([]installedAddon, 0, len(addons))
	for _, ad := range addons {
		row := installedAddon{
			Key: ad.Key, Title: ad.Title, ProxyURL: ad.Address, Version: ad.Version,
			InstalledAt: ad.InstalledAt, RefreshedAt: ad.RefreshedAt,
			Tiles: ad.Tiles, Slots: ad.Rows, Space: ad.Space, Registered: true,
			Contributions: contributionRows(ad), ManifestSHA256: ad.ManifestSHA256,
		}
		if row.Title == "" {
			row.Title = ad.Key
		}
		var topics, byWorkload map[string][]string
		if d, ok := storedManifest(ad); ok {
			// Stored manifests were valid when installed; a failure here can
			// only mean a newer contract and is not worth hiding the row for.
			row.Setup, _ = normaliseSetup(d.Setup)
			topics, byWorkload = componentTopics(d), workloadTopics(d)
		}
		if ad.ChartRef != "" {
			topics = byWorkload // a chart addon's components are named by workload
		}
		row.Components = componentViews(ad.Components, topics, live, known)
		if sum, ok := served[ad.Key]; ok && sum != ad.ManifestSHA256 {
			row.RefreshAvailable = true
		}
		if ca, ok := charts[ad.Key]; ok {
			if len(ca.Components) > 0 {
				row.Components = chartComponentViews(ca, ad.Components, byWorkload, live, known)
			}
			row.withChart(ca)
			row.RegistrationError = regErrors[ad.Key]
			delete(charts, ad.Key)
		} else if ad.ChartRef != "" {
			// Its resource is gone; the registration loop unregisters it.
			row.Chart = &chartInfo{Ref: ad.ChartRef, Version: ad.ChartVersion}
			row.RefreshAvailable = false
		}
		out = append(out, row)
	}
	names := make([]string, 0, len(charts))
	for name := range charts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, chartOnlyRow(charts[name], live, known, regErrors))
	}
	return out, nil
}

// storedManifest decodes what an install recorded. False for an addon
// backfilled from rows that predate the addons table.
func storedManifest(ad model.Addon) (Descriptor, bool) {
	if len(ad.Manifest) == 0 {
		return Descriptor{}, false
	}
	var d Descriptor
	if err := json.Unmarshal(ad.Manifest, &d); err != nil {
		return Descriptor{}, false
	}
	return d, true
}

// removeAddon handles DELETE /api/portal/addons/{key}: everything the platform
// created for it, by key. Subtraction; the core shows no trace afterwards.
// The workloads are not the platform's to delete — the answer names the ones
// still running so the admin can remove them through their deployment channel.
func (a *API) removeAddon(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "key required", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	// A space goes with the addon only if the addon brought it. Without a
	// stored manifest (installed before the addons table) the older rule
	// applies: whatever space its tiles leave empty.
	declaredSpace := ""
	if ad, err := a.addons.GetAddon(ctx, key); err == nil {
		if ad.ChartRef != "" {
			// Its rows alone would be registered again within seconds: a
			// chart addon is removed with its resource.
			http.Error(w, fmt.Sprintf("addon %q is installed from the chart %s — remove it as a chart addon (DELETE /api/portal/addon-charts/%s)", key, ad.ChartRef, key),
				http.StatusConflict)
			return
		}
		if d, ok := storedManifest(*ad); ok && d.UI != nil && d.UI.Space != nil {
			declaredSpace = strings.TrimSpace(d.UI.Space.Key)
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		serverError(w, err)
		return
	}
	removed, err := a.addons.RemoveAddon(ctx, key, declaredSpace)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "no such addon", http.StatusNotFound)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	invalidateDiscovery()
	writeJSON(w, http.StatusOK, map[string]any{
		"removed": map[string]any{
			"tiles": removed.Tiles, "rows": removed.Rows, "space": strings.Join(removed.Spaces, ","),
		},
		"remainingWorkloads": remainingWorkloads(removed.Workloads, a.liveWorkloadsOrNil(ctx)),
	})
}

// remainingWorkloads is what the admin still has to remove: the declared
// workloads that are running, or all of them when the platform cannot tell.
func remainingWorkloads(declared []string, live map[string]operator.Instance) []string {
	out := []string{}
	for _, wl := range declared {
		if live == nil {
			out = append(out, wl)
			continue
		}
		if _, ok := live[wl]; ok {
			out = append(out, wl)
		}
	}
	return out
}

func (a *API) liveWorkloadsOrNil(ctx context.Context) map[string]operator.Instance {
	live, known := a.liveWorkloads(ctx)
	if !known {
		return nil
	}
	return live
}

// defaultSpace: the first space by order, so a manifest need not know how an
// instance named its launchpad sections.
func (a *API) defaultSpace(ctx context.Context) string {
	if spaces, err := a.addons.ListSpaces(ctx); err == nil && len(spaces) > 0 {
		return spaces[0].Key
	}
	return "apps"
}

// installSpace is the space an install that names none puts the addon's tiles
// in: the one it was installed into, while that space exists — a refresh
// leaves them where they were — else the first.
func (a *API) installSpace(ctx context.Context, key string) string {
	if ad, err := a.addons.GetAddon(ctx, key); err == nil && ad.Space != "" {
		if ok, err := a.spaceExists(ctx, ad.Space); err == nil && ok {
			return ad.Space
		}
	}
	return a.defaultSpace(ctx)
}

// spaceExists answers whether the registry holds a space of that key.
func (a *API) spaceExists(ctx context.Context, key string) (bool, error) {
	spaces, err := a.addons.ListSpaces(ctx)
	if err != nil {
		return false, err
	}
	for _, sp := range spaces {
		if sp.Key == key {
			return true, nil
		}
	}
	return false, nil
}
