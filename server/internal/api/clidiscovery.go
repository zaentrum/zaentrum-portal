package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CLI capability discovery: the aggregation point that makes the zae CLI
// dynamic. A service MAY serve a capability descriptor describing its
// commands, checks and topics; this endpoint reads the descriptors of
// everything that may declare, keeps those that hold to the rules, and
// returns them as one document. The CLI compiles in no service names — what
// it can do against this instance is exactly what this endpoint returns.
//
// Who may declare is the platform's own state, never the request's and never
// a descriptor's:
//
//   - the platform's own services, which portal-api knows in its code: itself,
//     `portal`, katalog-manager, `catalog`, and chino-api, `chino`, where the
//     platform gives its address. These alone are marked `platform` and
//     reached at a base on the instance's own origin;
//   - the apps of the registry that are switched on and carry a proxy
//     address. Each such address is read once, and what it serves is tied to
//     an app at that address: its commands go through that app's proxy and no
//     other's.
//
// No other workload is read: a Deployment that is neither is not asked.
//
// Descriptors are data, never code. Nothing here executes anything a service
// returns; the CLI renders HTTP calls from it and makes them with the user's
// own token against this same origin.

// Descriptors are bounded: a misbehaving service must not balloon the
// document. A platform service declares every command of its console, so its
// bound is the wider one.
const (
	addonDescriptorLimit    = 256 << 10
	platformDescriptorLimit = 1 << 20
)

// How long a read may take, and how long a reading is kept. Variables, so
// that a test of a service that does not answer is short.
var (
	// discoveryTTL: descriptors change on deploys, not per request, and zae
	// may be invoked in tight succession (shell completion, scripts). A short
	// TTL keeps the fan-out off the hot path without ever being meaningfully
	// stale.
	discoveryTTL = 30 * time.Second
	// discoveryFailedTTL is how long a reading is kept in which something
	// that must answer did not — a platform service, the registry. It is
	// short: a catalog that took a moment too long must not be missing from
	// every answer for half a minute, with `zae doctor` passing for want of
	// checks to run.
	discoveryFailedTTL = 3 * time.Second
	// addonReadTimeout and platformReadTimeout bound one read. An addon that
	// is down costs at most its own timeout; a platform service gets longer,
	// as its commands are the platform's own.
	addonReadTimeout    = 2 * time.Second
	platformReadTimeout = 4 * time.Second
	// chinoReadTimeout bounds the reading of chino-api's descriptor, both of
	// its paths together: no longer than an addon's read, so that a chino-api
	// that does not answer costs a reading no more than such an addon does.
	chinoReadTimeout = 2 * time.Second
	// discoveryBuildTimeout bounds one reading of the whole instance. It is
	// below the ten seconds a CLI waits for discovery, so that a reading ends
	// with what it has while the CLI that asked for it still listens.
	discoveryBuildTimeout = 8 * time.Second
)

// discoveryCache keeps the last reading of the instance, and sees to it that
// one reading is made at a time: callers that come while it is made wait for
// it and share it.
type discoveryCache struct {
	mu sync.Mutex
	// found is what a request is answered with while it is fresh: the last
	// reading made to its end or, where the registry could not be listed in
	// it, the complete reading kept.
	found *discovered
	// until is when found stops being fresh.
	until time.Time
	// unlisted: the reading that filed found could not list the registry, so
	// no call is held to it.
	unlisted bool
	// complete is the last complete reading: one made to its end with the
	// registry listed, whatever platform service answered in it (R.C28). A
	// reading that broke off or stopped on a fault is never kept, nor one
	// that could not list the registry, which would hold no addon: complete
	// is what a request is answered with while a new reading fails (R.C29),
	// and what a reading that could not list the registry gives way to.
	complete *discovered
	// invalidated counts the times the cache was dropped, so that a reading
	// begun before an install is not kept as fresh after it.
	invalidated int
	// building is the reading under way, nil when there is none.
	building *discoveryBuild
	// said is what the log already says was left out, so a descriptor that
	// stays broken is named once and not at every read.
	said map[string]bool
}

// discoveryBuild is one reading under way, for those who wait for it.
type discoveryBuild struct {
	done  chan struct{}
	found *discovered
	// started is how often the cache had been dropped when the reading
	// began. A reading begun under an older count may not hold what an
	// install or a removal changed since: whoever comes after that does not
	// join it.
	started int
	// failed: the reading broke off, and holds nothing to answer with.
	// listed: the registry could be listed in it.
	failed, listed bool
}

// discovered is one reading of the instance: the document in each version,
// and the addons' descriptors as they are served now, which settings
// compares the installed manifests against.
type discovered struct {
	v1, v2 []byte
	descs  []Descriptor
	// services are the descriptors as the document of version 2 holds them,
	// unread the platform's services it could take none of, and addons what
	// each addon's app served, by its key: what automations are held to, and
	// what an addon's are loaded from.
	services []Descriptor
	unread   map[string]string
	addons   map[string]addonServed
	// gaveNone are the apps that were read and gave no descriptor, by key.
	gaveNone []string
	// began is when the reading began, by the database's clock; zero where
	// there is none.
	began time.Time
}

// addonServed is the descriptor one app served, and where.
type addonServed struct {
	address string
	d       Descriptor
}

var discCache discoveryCache

// cliDiscovery handles GET /api/portal/cli/discovery. Unauthenticated by the
// same reasoning as the app proxy: zae probes it before any login flow exists,
// and it exposes route metadata of an open-source platform, not data. Every
// endpoint a descriptor names still authenticates itself.
//
// Asked for nothing more it answers version 1, as it always has; with
// ?capabilityVersion=2 it answers version 2. A CLI asks for the newest
// version it knows and is answered with that one or an older one, never a
// newer.
func (a *API) cliDiscovery(w http.ResponseWriter, r *http.Request) {
	found, ok := a.discover(r.Context())
	if !ok {
		// No complete reading is kept, and the request ended before a
		// reading did, or the reading broke off. Never an empty document: a
		// CLI would read from it that the instance offers nothing.
		http.Error(w, "the instance is being read; ask again", http.StatusServiceUnavailable)
		return
	}
	doc := found.v1
	if askedVersion(r) >= 2 {
		doc = found.v2
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(doc)
}

// askedVersion is the version of the document a request asks for: 1 where it
// names none, or none that is a version.
func askedVersion(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("capabilityVersion"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// discover returns the documents and the descriptors they were built from,
// out of the cache while it is fresh. Where the reading breaks off, or the
// caller's own context ends before it does, the caller has the last complete
// reading the cache keeps, which says in its document of version 2 when it
// was made (R.C29); the reading goes on for the others, and one that broke
// off is not kept, so the next caller reads again. ok is false only where no
// complete reading is kept: there is nothing to answer with then, and an
// empty document would say that the instance offers nothing.
//
// A reading is everybody's: it is cached, and whoever asks while it is made
// waits for it. So it is not made under the context of the one request that
// started it — a caller that hangs up at once would leave every read
// unanswered and an empty document in the cache for all — but under a
// context of its own, with its own deadline, and beside the request that
// started it, which waits for it as every other does and no longer than its
// own context lasts.
//
// One reading is made at a time, but for this: a reading begun before the
// cache was dropped is not one a later caller joins. An install answered,
// and the caller that asks next must see what it changed, which a reading
// that listed the registry before it may not hold. That caller starts a
// reading of its own, and the older one ends for those who joined it in time.
func (a *API) discover(ctx context.Context) (found *discovered, ok bool) {
	c := &discCache
	c.mu.Lock()
	if c.found != nil && time.Now().Before(c.until) {
		found := c.found
		c.mu.Unlock()
		return found, true
	}
	b := a.building(ctx)
	c.mu.Unlock()
	select {
	case <-b.done:
		if b.failed {
			return c.kept()
		}
		return b.found, true
	case <-ctx.Done():
		return c.kept()
	}
}

// currentReading is a reading a call may be held to: one that is still fresh,
// or is made now, and in which the registry could be listed. ok is false where
// there is none. A page may be answered from an older one, a call may not: its
// command may be declared otherwise by now.
func (a *API) currentReading(ctx context.Context) (found *discovered, ok bool) {
	c := &discCache
	c.mu.Lock()
	if c.found != nil && time.Now().Before(c.until) {
		found, ok = c.found, !c.unlisted
		c.mu.Unlock()
		return found, ok
	}
	b := a.building(ctx)
	c.mu.Unlock()
	select {
	case <-b.done:
		return b.found, !b.failed && b.listed
	case <-ctx.Done():
		return nil, false
	}
}

// building is the reading under way, which it begins where none is or the one
// under way began before the cache was dropped; discCache.mu is held.
func (a *API) building(ctx context.Context) *discoveryBuild {
	c := &discCache
	b := c.building
	if b == nil || b.started != c.invalidated {
		b = &discoveryBuild{done: make(chan struct{}), started: c.invalidated}
		c.building = b
		go a.read(context.WithoutCancel(ctx), b)
	}
	return b
}

// lastReading is the last reading of the instance, without waiting for one:
// where it is no longer fresh, the next is begun beside. It is nil where none
// was made yet.
func (a *API) lastReading(ctx context.Context) *discovered {
	c := &discCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.found == nil || !time.Now().Before(c.until) {
		a.building(ctx)
	}
	if c.found != nil {
		return c.found
	}
	return c.complete
}

// kept is the last complete reading, fresh or not; ok is false where there is
// none.
func (c *discoveryCache) kept() (found *discovered, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.complete, c.complete != nil
}

// read makes one reading of the instance and files it: in the cache, unless
// the cache was dropped since it began, and for those who wait for it.
func (a *API) read(parent context.Context, b *discoveryBuild) {
	c := &discCache
	var notes discoveryNotes
	// whole: everything that must answer did. A reading that is complete but
	// not whole is kept for a moment only. listed: the registry was listed.
	whole, listed := false, false
	defer func() {
		// Whatever became of the reading, nobody waits for it for ever — and
		// it runs beside the requests, where nothing else would catch it.
		if failed := recover(); failed != nil {
			log.Printf("discovery: a reading of the instance failed, so the last complete one is answered and the next request reads again: %q", fmt.Sprint(failed))
			b.failed = true
		}
		c.mu.Lock()
		for _, line := range notes.lines {
			if !c.said[line] {
				log.Print(line)
			}
		}
		c.said = map[string]bool{}
		for _, line := range notes.lines {
			c.said[line] = true
		}
		// A reading that could not list the registry holds no addon: where a
		// complete reading is kept, that one is answered, with its readAt, and
		// stays; where none is, this one is answered as it is, for a moment,
		// and is never kept as the complete one.
		if !b.failed && !listed && c.complete != nil {
			b.found = c.complete
		}
		b.listed = listed
		if c.invalidated == b.started && !b.failed {
			c.found, c.unlisted = b.found, !listed
			if listed {
				c.complete = b.found
			}
			if whole {
				c.until = time.Now().Add(discoveryTTL)
			} else {
				c.until = time.Now().Add(discoveryFailedTTL)
			}
		}
		if c.building == b {
			c.building = nil
		}
		c.mu.Unlock()
		close(b.done)
	}()

	ctx, cancel := context.WithTimeout(parent, discoveryBuildTimeout)
	defer cancel()
	// The database's clock, before anything is listed or read: the loading of
	// automations goes by which reading is the older.
	var began time.Time
	if a.autos != nil {
		var err error
		if began, err = a.autos.Clock(ctx); err != nil {
			notes.addf("the database's time could not be read, so no addon's automations are loaded from this reading: %q", err.Error())
		}
	}
	found, registry, answered := a.readInstance(ctx, &notes)
	found.began = began
	b.found, whole, listed = found, registry && answered, registry
	a.kickAutomations(found)
}

// readInstance reads every descriptor and writes both documents. listed is
// false where the registry could not be listed, and answered where a
// platform service did not answer: a reading that is not both is kept for a
// moment only.
func (a *API) readInstance(ctx context.Context, notes *discoveryNotes) (found *discovered, listed, answered bool) {
	sources, listed := a.capabilitySources(ctx, notes)
	read, unread := readDescriptors(ctx, sources, notes)
	// portal-api's own descriptor is in its code: nothing is fetched for it.
	read = append(read, readDescriptor{
		capabilitySource: capabilitySource{platform: &platformService{name: portalServiceName, base: portalServiceBase}},
		d:                ownDescriptor(), version: capabilityVersion,
	})
	v1, v2 := assembleDocuments(read, notes, unread)
	readFactSchemas(ctx, v2, read, notes)
	if _, twice := offeredFacts(v2); len(twice) > 0 {
		notes.addf("facts that two services declare are offered by neither: %s", strings.Join(twice, ", "))
	}

	found = &discovered{descs: []Descriptor{}, services: v2, unread: unread, addons: map[string]addonServed{}}
	for _, rd := range read {
		if rd.platform == nil {
			found.descs = append(found.descs, rd.d)
			found.addons[rd.app()] = addonServed{address: rd.address, d: rd.d}
		}
	}
	found.gaveNone = appsWithout(sources, read)
	doc1 := map[string]any{"capabilityVersion": 1, "services": v1}
	// newer lists the commands a document leaves out because they need a
	// newer version than the one it is of. This portal-api knows no version
	// newer than 2, so the list is empty; version 1 has no such list. readAt
	// is when this reading was made, which says how old it is where it is
	// answered while a newer reading fails (R.C29).
	doc2 := map[string]any{"capabilityVersion": capabilityVersion, "services": platformNamed(v2, read, sources, unread), "newer": []string{},
		"readAt": time.Now().UTC().Format(time.RFC3339)}
	// An added field, not a new schema: nothing a v1 client already reads
	// changed shape. A CLI that predates `auth` ignores it and keeps asking
	// for a bearer in the environment.
	if auth := a.cliAuth(); auth != nil {
		doc1["auth"], doc2["auth"] = auth, auth
	}
	found.v1, _ = json.Marshal(doc1)
	found.v2, _ = json.Marshal(doc2)
	answered = true
	for _, why := range unread {
		answered = answered && why != whyNoAnswer
	}
	return found, listed, answered
}

// What the document of version 2 says of a platform service portal-api could
// take no descriptor of (R.C28), in its why.
const (
	// whyNoAnswer: its descriptor could not be read — it did not answer, not
	// in time, or with a failure, or its read stopped on a fault.
	whyNoAnswer = "no answer"
	// whyLeftOut: what it serves is left out by the rules of whose descriptor
	// it is.
	whyLeftOut = "left out"
)

// serviceEntry is a service as the document of version 2 holds it: its
// descriptor and, for a platform service portal-api could take no descriptor
// of, that it did not answer and why (R.C28). Both are portal-api's words, never a
// descriptor's, and a service that answered carries neither: so the document
// of a service that answered is as it was, and a CLI that reads one without
// answered, as from a portal-api before R.C28, reads it as answered.
type serviceEntry struct {
	Descriptor
	Answered *bool  `json:"answered,omitempty"`
	Why      string `json:"why,omitempty"`
}

// platformNamed are the services of the document of version 2: every
// descriptor it holds, and every platform service portal-api knows that it
// holds none of, named so, sorted by name (R.C28). Such a service is named
// with its service, its kind, answered false and why, and with no command,
// check or topic: no answer, where its descriptor could not be read; left
// out, where the rules left out what it serves. One that answered and serves
// no descriptor at all declares nothing, and is not named.
func platformNamed(v2 []Descriptor, read []readDescriptor, sources []capabilitySource, unread map[string]string) []serviceEntry {
	out := make([]serviceEntry, 0, len(v2)+len(unread))
	named := map[string]bool{}
	for _, d := range v2 {
		out = append(out, serviceEntry{Descriptor: d})
		if d.Kind == "platform" {
			named[d.Service] = true
		}
	}
	why := map[string]string{}
	var known []string
	for _, rd := range read {
		if rd.platform != nil {
			why[rd.platform.name] = whyLeftOut // read, and not in the document: the rules left it out
			known = append(known, rd.platform.name)
		}
	}
	for _, src := range sources {
		if src.platform != nil {
			known = append(known, src.platform.name)
		}
	}
	for name, w := range unread {
		why[name] = w
	}
	no := false
	for _, name := range known {
		if w := why[name]; w != "" && !named[name] {
			named[name] = true
			out = append(out, serviceEntry{Descriptor: Descriptor{Service: name, Kind: "platform"}, Answered: &no, Why: w})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Service < out[j].Service })
	return out
}

// cliAuth is how a CLI signs in to THIS instance: the issuer whose tokens the
// API validates, and the client id a CLI should use for the device grant. The
// CLI cannot guess either — a shared realm registers per-instance clients, and
// the issuer may live under a path prefix on this very origin — so the
// instance says both, the way it already tells its own SPA which client it is.
//
// Absent when there is nothing to sign in to: no issuer configured, or auth
// disabled (the dev profile authorizes everyone). A CLI then sees no `auth`
// field, which is exactly what an older portal looks like, and says so rather
// than sending an operator into a login flow that authorizes nothing.
//
// Only public configuration: an issuer URL and a public client id, both of
// which every browser that signs in here already sees.
func (a *API) cliAuth() map[string]string {
	if a.cfg.AuthDisabled || a.cfg.OIDCIssuer == "" {
		return nil
	}
	clientID := a.cfg.CLIClientID
	if clientID == "" {
		clientID = "zae" // config defaults it; a blank override is not a reason to advertise nothing
	}
	return map[string]string{
		"issuer":   a.cfg.OIDCIssuer,
		"clientId": clientID,
	}
}

// invalidateDiscovery drops the cache: an install or removal changed which
// services exist, and the next read must see it.
func invalidateDiscovery() {
	discCache.mu.Lock()
	discCache.until = time.Time{}
	discCache.invalidated++
	discCache.mu.Unlock()
}

// discoveryNotes collects why descriptors are left out, each reason once, for the
// log. A service name and an address in a line are quoted: a descriptor's own
// words never write a log line of their own.
type discoveryNotes struct {
	mu    sync.Mutex
	lines []string
}

func (l *discoveryNotes) addf(format string, args ...any) {
	line := "discovery: " + fmt.Sprintf(format, args...)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, have := range l.lines {
		if have == line {
			return
		}
	}
	l.lines = append(l.lines, line)
}

// capabilitySource is one place a descriptor is read at.
type capabilitySource struct {
	// address is where a descriptor is read, in the cluster, of either
	// version: the scheme, the host and the path of the service's address,
	// and nothing else of it.
	address string
	// root is the address's origin, its scheme and its host alone. Where the
	// address has a path and serves no descriptor under it, the origin's
	// descriptor of version 1 is read, as it was before version 2.
	root string
	// platform is the platform's service the address is known as; nil for an
	// addon's.
	platform *platformService
	// apps are the keys of the registry's apps that are switched on and
	// carry this address as their proxy address, sorted. An addon's
	// descriptor is tied to one of them.
	apps []string
}

// readAddresses are the two addresses a service's descriptor is read at, for
// discovery and for an install alike: its address with its path, for either
// version, and its origin alone, for version 1 where the address has a path
// and serves no descriptor under it. Both are built from the scheme, the host
// and the path — never a query, a fragment or a user, which an address in the
// registry may carry and a read must not.
func readAddresses(u *url.URL) (address, root string) {
	origin := &url.URL{Scheme: u.Scheme, Host: u.Host}
	root = origin.String()
	return strings.TrimRight(origin.JoinPath(u.Path).String(), "/"), root
}

// capabilitySources enumerates every address a descriptor is read at. All of
// it is the platform's own state — its configuration and its registry —
// which is what keeps this endpoint SSRF-proof despite fanning out. listed is
// false where the registry could not be read: the addons are then missing
// from the reading, not gone.
func (a *API) capabilitySources(ctx context.Context, notes *discoveryNotes) (out []capabilitySource, listed bool) {
	// The platform's own services, each where portal-api reaches it: its
	// address is the platform's to give, and a service without one is none
	// portal-api knows of.
	for _, p := range []struct {
		at      string
		service platformService
	}{
		{a.cfg.KatalogManagerURL, platformService{name: catalogServiceName, base: catalogServiceBase}},
		{a.cfg.ChinoAPIURL, platformService{name: chinoServiceName, base: chinoServiceBase, within: chinoReadTimeout}},
	} {
		if u, err := url.Parse(strings.TrimSpace(p.at)); err == nil && u.Host != "" {
			address, root := readAddresses(u)
			service := p.service
			service.address = address
			out = append(out, capabilitySource{address: address, root: root, platform: &service})
		}
	}

	// Addons: every app whose descriptor is read, at the address the app
	// proxy would forward to.
	apps, err := a.readableApps(ctx, notes)
	if err != nil {
		notes.addf("the registry's apps could not be listed, so no addon's descriptor is read: %q", err.Error())
		return out, false
	}
	byAddress := map[string]*capabilitySource{}
	var order []string
	for _, app := range apps {
		address, root := readAddresses(app.target)
		same := normalAddress(address)
		src, ok := byAddress[same]
		if !ok {
			src = &capabilitySource{address: address, root: root}
			byAddress[same] = src
			order = append(order, same)
		}
		src.apps = append(src.apps, app.key)
	}
	sort.Strings(order)
	for _, same := range order {
		src := byAddress[same]
		sort.Strings(src.apps)
		out = append(out, *src)
	}
	return out, true
}

// readableApp is an app of the registry whose descriptor is read, and where.
type readableApp struct {
	key    string
	target *url.URL
}

// readableApps are the apps of the registry whose descriptors discovery
// reads, and at whose origins an install goes by what discovery reads: every
// app that is switched on and carries a proxy address the app proxy's own
// guard takes, so a descriptor is read only where its commands can go — and
// whose key and setup path hold to the rule of a path (R.C29), an app kept
// from before included. notes names each app left out for its key or its
// setup path.
func (a *API) readableApps(ctx context.Context, notes *discoveryNotes) ([]readableApp, error) {
	apps, err := a.addons.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	// The setup path of each app installed as an addon, as its manifest was
	// recorded.
	addons, err := a.addons.ListAddons(ctx)
	if err != nil {
		return nil, err
	}
	setup := map[string]string{}
	for _, ad := range addons {
		if d, ok := storedManifest(ad); ok && d.Setup != nil {
			setup[ad.Key] = strings.TrimSpace(d.Setup.Path)
		}
	}
	var out []readableApp
	for _, app := range apps {
		if !app.Enabled || app.ProxyURL == "" {
			continue
		}
		target, err := embedTarget(app.ProxyURL)
		if err != nil {
			continue
		}
		if err := appKey(app.Key); err != nil {
			notes.addf("no descriptor of the app %q is read: its key %v, and an app's key is one segment of a path", app.Key, err)
			continue
		}
		if path, ok := setup[app.Key]; ok {
			if err := validSetupPath(path); err != nil {
				notes.addf("no descriptor of the app %q is read: its setup path %q breaks the rule of a path: %v", app.Key, path, err)
				continue
			}
		}
		out = append(out, readableApp{key: app.Key, target: target})
	}
	return out, nil
}

// appsWithout are the apps of the sources that no descriptor was read for, by
// key. Apps at one address share what it serves.
func appsWithout(sources []capabilitySource, read []readDescriptor) []string {
	gave := map[string]bool{}
	for _, rd := range read {
		for _, app := range rd.apps {
			gave[app] = true
		}
	}
	out := []string{}
	for _, src := range sources {
		for _, app := range src.apps {
			if !gave[app] {
				out = append(out, app)
			}
		}
	}
	return out
}

// readDescriptor is a descriptor as it was read, with where it was read.
type readDescriptor struct {
	capabilitySource
	d Descriptor
	// version is the version the descriptor is of: 1 or 2.
	version int
}

// app is the app an addon's descriptor is tied to: among the apps at its
// address the one its own proxyKey names, or else its service, and otherwise
// the first of them by key. A proxyKey naming an app at another address
// names none of them, and so is never kept.
func (rd *readDescriptor) app() string {
	for _, name := range []string{rd.d.ProxyKey, rd.d.Service} {
		for _, key := range rd.apps {
			if name != "" && key == name {
				return key
			}
		}
	}
	if len(rd.apps) == 0 {
		return ""
	}
	return rd.apps[0]
}

// where names the place a descriptor was read at, for the log.
func (rd *readDescriptor) where() string {
	if rd.address == "" {
		return "portal-api itself"
	}
	return rd.address
}

// readDescriptors fans out to every source and keeps what can be read.
// Absence is normal — most apps declare nothing — and an addon that is down
// costs at most its own timeout, never the endpoint's availability. unread
// names each platform service whose descriptor is not among those read, and
// why (R.C28): no answer, where it could not be read — its commands are then
// missing from the reading, not gone, and the log says so — or left out,
// where what it serves is no descriptor portal-api takes. A platform service
// that serves no descriptor is in neither.
//
// A fault in one read is that read's alone (R.C29): it is recovered, counts
// as a descriptor that could not be read, and the log names the app.
//
// Where a descriptor is read is the same for discovery and for an install
// (fetchManifest): at the address, the path of version 2 and then the path
// of version 1 (fetchDescriptor); and, for an address that has a path and
// serves no descriptor under it, the path of version 1 at its origin
// (originDescriptor), where a platform before version 2 read every
// descriptor. No place is read twice: the addresses of one origin share what
// it serves, and where an app is registered at the origin itself, what that
// app's address came to is the origin's answer.
func readDescriptors(ctx context.Context, sources []capabilitySource, notes *discoveryNotes) (out []readDescriptor, unread map[string]string) {
	var mu sync.Mutex
	unread = map[string]string{}
	// keep files what one read came to. kept is where in out the descriptor
	// is, -1 for none; none says that the place serves no descriptor.
	keep := func(src capabilitySource, at string, d Descriptor, version int, err error) (kept int, none bool) {
		var (
			noneThere   *descriptorNone
			unreachable *descriptorUnreachable
			refused     *descriptorRefused
			fault       *descriptorFault
		)
		mu.Lock()
		defer mu.Unlock()
		// what a platform service came to: the last read of it says.
		came := func(why string) {
			if src.platform != nil {
				unread[src.platform.name] = why
			}
		}
		switch {
		case errors.As(err, &noneThere):
			return -1, true
		case errors.As(err, &fault):
			came(whyNoAnswer)
			notes.addf("the read of the descriptor of %s at %q stopped on a fault, so it counts as not read: %q at %q", whose(src), at, fault.fault, fault.stack)
		case errors.As(err, &unreachable) && src.platform == nil:
			// Nobody home: normal for an addon.
		case errors.As(err, &unreachable):
			came(whyNoAnswer)
			notes.addf("the platform's %q at %q did not answer, so its commands are missing: %q", src.platform.name, at, unreachable.err.Error())
		case errors.As(err, &refused) && src.platform != nil && refused.status >= 400:
			// An answer that is a failure brings no descriptor: it could not
			// be read.
			came(whyNoAnswer)
			notes.addf("the platform's %q at %q did not answer with its descriptor, so its commands are missing: %s", src.platform.name, at, refused.msg)
		case errors.As(err, &refused):
			came(whyLeftOut)
			notes.addf("the descriptor at %q is left out: %s", at, refused.msg)
		case d.Service == "":
			// A descriptor that cannot say who it is describes nothing.
			came(whyLeftOut)
			notes.addf("the descriptor at %q is left out: it names no service", at)
		default:
			if src.platform != nil {
				delete(unread, src.platform.name)
			}
			src.address = at
			out = append(out, readDescriptor{capabilitySource: src, d: d, version: version})
			return len(out) - 1, false
		}
		return -1, false
	}
	// file is keep, with a fault in it that descriptor's alone (R.C29): it
	// counts as not read, and the log names whose it is.
	file := func(src capabilitySource, at string, d Descriptor, version int, err error) (kept int, none bool) {
		defer func() {
			if fault := recover(); fault != nil {
				kept, none = -1, false
				mu.Lock() // keep's own lock is let go as the fault leaves it
				defer mu.Unlock()
				if src.platform != nil {
					unread[src.platform.name] = whyNoAnswer
				}
				notes.addf("what the read of the descriptor of %s at %q came to stopped on a fault, so it counts as not read: %q at %q",
					whose(src), at, fmt.Sprint(fault), string(debug.Stack()))
			}
		}()
		return keep(src, at, d, version, err)
	}
	client := func(src capabilitySource) (*http.Client, int64) {
		if src.platform != nil {
			return &http.Client{Timeout: platformReadTimeout, CheckRedirect: noRedirects}, platformDescriptorLimit
		}
		return &http.Client{Timeout: addonReadTimeout, CheckRedirect: noRedirects}, addonDescriptorLimit
	}

	// A platform service with a bound of its own has it for all its reads
	// together, whatever paths they are.
	bounded := map[string]context.Context{}
	for _, src := range sources {
		if p := src.platform; p != nil && p.within > 0 {
			limited, cancel := context.WithTimeout(ctx, p.within)
			defer cancel()
			bounded[p.name] = limited
		}
	}
	under := func(src capabilitySource) context.Context {
		if src.platform != nil {
			if limited, ok := bounded[src.platform.name]; ok {
				return limited
			}
		}
		return ctx
	}

	// Every address, for its own descriptor.
	type reading struct {
		d       Descriptor
		version int
		err     error
	}
	readings := make([]reading, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Add(1)
		go func(i int, src capabilitySource) {
			defer wg.Done()
			r := &readings[i]
			defer recovered(&r.err)
			c, limit := client(src)
			r.d, r.version, r.err = readAtAddress(under(src), c, src.address+wellKnownCapabilityV2, src.address+wellKnownCapability, limit)
		}(i, src)
	}
	wg.Wait()

	// What each came to; and, of those that have a path and serve nothing
	// under it, which origin to ask.
	origins := map[string]int{} // an origin an app is registered at → where in out its descriptor is, -1 for none
	groups := map[string]*capabilitySource{}
	var order []string
	for i, src := range sources {
		r := readings[i]
		kept, none := file(src, src.address, r.d, r.version, r.err)
		atOrigin := sameAddress(src.address, src.root)
		switch {
		case atOrigin && src.platform == nil:
			origins[normalAddress(src.root)] = kept
		case none && !atOrigin:
			key := normalAddress(src.root)
			if src.platform != nil {
				key = "platform " + src.platform.name
			}
			group, ok := groups[key]
			if !ok {
				group = &capabilitySource{root: src.root, platform: src.platform}
				groups[key] = group
				order = append(order, key)
			}
			group.apps = append(group.apps, src.apps...)
		}
	}
	for _, key := range order {
		group := *groups[key]
		sort.Strings(group.apps)
		if kept, known := origins[key]; known && group.platform == nil {
			// An app is registered at the origin itself, and what its address
			// came to is the origin's answer. A descriptor of version 1 there
			// is the one these apps share. Anything else stays what it is: a
			// descriptor of version 2 is that app's, with the one of version
			// 1 beside it not read in its place.
			if kept >= 0 && out[kept].version == 1 {
				apps := append(append([]string{}, out[kept].apps...), group.apps...)
				sort.Strings(apps)
				out[kept].apps = apps
			}
			continue
		}
		wg.Add(1)
		go func(src capabilitySource) {
			defer wg.Done()
			var (
				d       Descriptor
				version int
				err     error
			)
			func() {
				defer recovered(&err)
				c, limit := client(src)
				d, version, err = readAtOrigin(under(src), c, src.root, limit)
			}()
			file(src, src.root, d, version, err)
		}(group)
	}
	wg.Wait()
	sort.SliceStable(out, func(i, j int) bool { return out[i].address < out[j].address })
	return out, unread
}

// The two reads discovery makes, as variables so that a test can make one
// stop on a fault: at an address, and at an origin.
var (
	readAtAddress = fetchDescriptor
	readAtOrigin  = originDescriptor
)

// recovered turns a fault in one read into what that read came to: a
// descriptor that could not be read. It is deferred where the read runs.
func recovered(err *error) {
	if fault := recover(); fault != nil {
		*err = &descriptorFault{fault: fmt.Sprint(fault), stack: string(debug.Stack())}
	}
}

// whose names, for the log, whose descriptor is read at a source: the
// platform's service, or the app or apps of the registry at its address.
func whose(src capabilitySource) string {
	if src.platform != nil {
		return fmt.Sprintf("the platform's %q", src.platform.name)
	}
	apps := make([]string, len(src.apps))
	for i, key := range src.apps {
		apps[i] = strconv.Quote(key)
	}
	if len(apps) == 1 {
		return "the app " + apps[0]
	}
	return "the apps " + strings.Join(apps, ", ")
}

// What a read comes to where it brings no descriptor.

// descriptorNone: the address answered, and serves no descriptor at this
// path: it knows no such path, or keeps it to itself, or answers something
// that is no JSON object, as a console does that serves its page for every
// path it does not know.
type descriptorNone struct{ status int }

func (e *descriptorNone) Error() string {
	if e.status == http.StatusOK {
		return "what it answers for its capability descriptor is no JSON object"
	}
	return fmt.Sprintf("it answered %d for its capability descriptor", e.status)
}

// descriptorFault: the read stopped on a fault, which was recovered. It is
// that descriptor's alone, and counts as one that could not be read.
type descriptorFault struct{ fault, stack string }

func (e *descriptorFault) Error() string { return "its read stopped on a fault: " + e.fault }

// descriptorUnreachable: the address did not answer.
type descriptorUnreachable struct{ err error }

func (e *descriptorUnreachable) Error() string { return e.err.Error() }

// descriptorRefused: the address answered, and what it serves is not a
// descriptor portal-api takes.
type descriptorRefused struct {
	status int // what it answered where that is why: a redirect, a failure
	msg    string
}

func (e *descriptorRefused) Error() string { return e.msg }

// servesNone are the answers of an address that serves no descriptor at a
// path: it knows no such path, it takes no caller there without a sign-in,
// it takes no GET there, the path is gone.
var servesNone = map[int]bool{
	http.StatusNotFound: true, http.StatusUnauthorized: true, http.StatusForbidden: true,
	http.StatusMethodNotAllowed: true, http.StatusGone: true,
}

// fetchDescriptor reads the descriptor a service serves: the path of version
// 2 first, at v2, and the path of version 1, at v1, where the first serves no
// descriptor — it answers 404, a refusal (401, 403, 405, 410), or something
// that is no JSON object. An addon written before version 2 answers one of
// these for a path it never heard of, and is read as it always was.
//
// What the path of version 2 answers otherwise is the service's answer, and
// the path of version 1 does not stand in for it: a JSON object that breaks
// a rule is left out, a failure is a failure, and a redirect is not followed
// — an address answers for itself, or not at all.
//
// The version a descriptor is of is decided by where it is served and what
// it says, together (atVersion2Path, atVersion1Path).
func fetchDescriptor(ctx context.Context, client *http.Client, v2, v1 string, limit int64) (Descriptor, int, error) {
	d, err := getDescriptor(ctx, client, v2, limit)
	var none *descriptorNone
	switch {
	case err == nil:
		return atVersion2Path(d)
	case !errors.As(err, &none):
		return Descriptor{}, 0, err
	}
	if d, err = getDescriptor(ctx, client, v1, limit); err != nil {
		return Descriptor{}, 0, err
	}
	return atVersion1Path(d)
}

// originDescriptor reads the descriptor of version 1 an origin serves: for an
// address that has a path and serves no descriptor under it. A platform
// before version 2 read every descriptor at the origin, so an addon written
// for it serves its own there, whatever path its console is registered at.
func originDescriptor(ctx context.Context, client *http.Client, root string, limit int64) (Descriptor, int, error) {
	d, err := getDescriptor(ctx, client, root+wellKnownCapability, limit)
	if err != nil {
		return Descriptor{}, 0, err
	}
	return atVersion1Path(d)
}

// atVersion2Path settles the version of what the path of version 2 serves:
// one that says capabilityVersion 2 is of version 2; one that says nothing,
// or 1, is of version 1; one that says more is of a version this platform
// does not know, and is left out.
func atVersion2Path(d Descriptor) (Descriptor, int, error) {
	switch {
	case d.CapabilityVersion > capabilityVersion:
		return Descriptor{}, 0, &descriptorRefused{msg: fmt.Sprintf(
			"it says capabilityVersion %d, and this platform knows none newer than %d", d.CapabilityVersion, capabilityVersion)}
	case d.CapabilityVersion == capabilityVersion:
		d.dropNulls()
		return d, 2, nil
	}
	d.asVersion1()
	return d, 1, nil
}

// atVersion1Path settles the version of what the path of version 1 serves:
// every descriptor there is of version 1 — and one that says
// capabilityVersion 2 is left out: served where an older platform reads it,
// its commands would run as bare calls.
func atVersion1Path(d Descriptor) (Descriptor, int, error) {
	if d.CapabilityVersion >= 2 {
		return Descriptor{}, 0, &descriptorRefused{msg: fmt.Sprintf(
			"it says capabilityVersion %d at the path of version 1 — a descriptor of version 2 is served at %s, beside one of version 1",
			d.CapabilityVersion, wellKnownCapabilityV2)}
	}
	d.asVersion1()
	return d, 1, nil
}

// getDescriptor makes one read, and decodes a descriptor from a JSON object
// that holds to what a descriptor must be (checkJSON).
func getDescriptor(ctx context.Context, client *http.Client, address string, limit int64) (Descriptor, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Descriptor{}, &descriptorUnreachable{err: err}
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the cause, without the address a second time
		}
		return Descriptor{}, &descriptorUnreachable{err: err}
	}
	defer resp.Body.Close()
	switch status := resp.StatusCode; {
	case status == http.StatusOK:
	case servesNone[status]:
		return Descriptor{}, &descriptorNone{status: status}
	case status >= 300 && status < 400:
		return Descriptor{}, &descriptorRefused{status: status, msg: fmt.Sprintf("the address answered with a redirect (%d), which is not followed", status)}
	default:
		return Descriptor{}, &descriptorRefused{status: status, msg: fmt.Sprintf("the address answered %d", status)}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return Descriptor{}, &descriptorUnreachable{err: fmt.Errorf("its answer broke off: %w", err)}
	}
	object, err := checkJSON(raw)
	switch {
	case !object:
		return Descriptor{}, &descriptorNone{status: http.StatusOK}
	case int64(len(raw)) > limit:
		return Descriptor{}, &descriptorRefused{msg: fmt.Sprintf("it is larger than %d KiB", limit>>10)}
	case err != nil:
		return Descriptor{}, &descriptorRefused{msg: err.Error()}
	}
	var d Descriptor
	if err := json.Unmarshal(raw, &d); err != nil {
		return Descriptor{}, &descriptorRefused{msg: "it is no descriptor: a field of it is not what a descriptor declares"}
	}
	readAutomationDecls(raw, &d)
	readFactDecls(raw, &d)
	return d, nil
}

// assembleDocuments holds what was read to the rules of whose descriptor it
// is and writes the services of both documents, each sorted by name.
//
// The document of version 1 holds the addons alone, as version 1 reaches
// nothing but the app proxy: a descriptor of version 1 as it is, and of one
// of version 2 what version 1 runs the same way. The document of version 2
// holds every descriptor in its own version, which it names.
//
// In both, kind and proxyKey are written here, whatever a descriptor says of
// itself: platform for the services portal-api knows, addon for every other,
// and for an addon the key of the app it was read at.
//
// A fault in the rules of one descriptor is that descriptor's alone (R.C29):
// an addon's is left out, and a platform service's is named in unread as one
// that did not answer.
func assembleDocuments(read []readDescriptor, notes *discoveryNotes, unread map[string]string) (v1, v2 []Descriptor) {
	ruled := make([]ruling, 0, len(read))
	for i := range read {
		rd := &read[i]
		r, ok := rd.rule(notes)
		if !ok {
			if rd.platform != nil {
				unread[rd.platform.name] = whyNoAnswer
			}
			continue
		}
		ruled = append(ruled, r)
	}
	var keep1, keep2 []*ruling
	for i := range ruled {
		r := &ruled[i]
		svc := r.rd.d.Service
		if r.why != "" && r.all {
			notes.addf("the descriptor of %q at %q is left out: %s", svc, r.rd.where(), r.why)
			continue
		}
		// The document of version 1 holds the addons alone.
		if r.rd.platform == nil {
			keep1 = append(keep1, r)
		}
		if r.why != "" {
			notes.addf("the descriptor of %q at %q is left out of the document of version 2: %s", svc, r.rd.where(), r.why)
			continue
		}
		keep2 = append(keep2, r)
	}
	v1, v2 = []Descriptor{}, []Descriptor{}
	for _, r := range oneName(keep1, notes) {
		for _, name := range r.left {
			notes.addf("the command %q of %q at %q is left out of the document of version 1: its name is more than one word, and a CLI of version 1 takes one",
				name, r.rd.d.Service, r.rd.where())
		}
		v1 = append(v1, r.v1)
	}
	for _, r := range oneName(keep2, notes) {
		v2 = append(v2, r.v2)
	}
	sort.Slice(v1, func(i, j int) bool { return v1[i].Service < v1[j].Service })
	sort.Slice(v2, func(i, j int) bool { return v2[i].Service < v2[j].Service })
	return v1, v2
}

// ruling is what the rules make of one descriptor: why it is left out, of
// both documents or of the one of version 2 alone, and its entries.
type ruling struct {
	rd     *readDescriptor
	why    string
	all    bool
	v1, v2 Descriptor
	// left are the commands the document of version 1 leaves out of it.
	left []string
}

// beforeRules is called as the rules begin on a descriptor: a test makes
// them stop on a fault there.
var beforeRules = func(*readDescriptor) {}

// rule holds one descriptor to the rules and writes its entries. A fault in
// it is that descriptor's alone (R.C29): ok is false, and the log names
// whose it is, with the fault and where it was.
func (rd *readDescriptor) rule(notes *discoveryNotes) (r ruling, ok bool) {
	defer func() {
		if fault := recover(); fault != nil {
			r, ok = ruling{}, false
			notes.addf("the rules of the descriptor of %s at %q stopped on a fault, so it is left out: %q at %q",
				whose(rd.capabilitySource), rd.where(), fmt.Sprint(fault), string(debug.Stack()))
		}
	}()
	beforeRules(rd)
	r.rd = rd
	r.why, r.all = rd.d.leftOut(rd.platform)
	if r.why != "" && r.all {
		return r, true
	}
	if rd.platform == nil {
		r.v1, r.left = rd.version1Entry()
	}
	if r.why == "" {
		r.v2 = rd.version2Entry()
	}
	return r, true
}

// oneName leaves out every descriptor whose name another one claims too: a
// name is one service's, and neither shadows the other.
func oneName(kept []*ruling, notes *discoveryNotes) []*ruling {
	claims := map[string][]string{}
	for _, r := range kept {
		claims[r.rd.d.Service] = append(claims[r.rd.d.Service], strconv.Quote(r.rd.where()))
	}
	var out []*ruling
	for _, r := range kept {
		if at := claims[r.rd.d.Service]; len(at) > 1 {
			sort.Strings(at)
			notes.addf("the name %q is claimed by the descriptors at %s; all of them are left out", r.rd.d.Service, strings.Join(at, " and "))
			continue
		}
		out = append(out, r)
	}
	return out
}

// version2Entry is a descriptor as the document of version 2 holds it: in its
// own version, which it names. What an addon adds to the apps is no part of
// it: it is read at install, and a CLI ignores it (19.C1).
func (rd *readDescriptor) version2Entry() Descriptor {
	d := rd.d
	d.CapabilityVersion = rd.version
	d.Extends = nil
	// A command that takes a key says so (R.C31): the CLI sends one.
	d.Commands = slices.Clone(d.Commands)
	for i := range d.Commands {
		c := &d.Commands[i]
		c.Key = c.Auto != nil && passedKey(c.Auto.Key)
	}
	if rd.platform != nil {
		d.Kind, d.ProxyKey, d.Base = "platform", "", rd.platform.base
		return d
	}
	d.Kind, d.ProxyKey, d.Base = "addon", rd.app(), ""
	return d
}

// version1Entry is an addon's descriptor as the document of version 1 holds
// it. One of version 1 is there as it is, but for a command whose name is
// more than one word: the document of version 1 holds none, as a CLI of
// version 1 takes one word for a command, and left names those it leaves out
// so. Of one of version 2 the document holds its service, kind, version,
// topics and checks, and those of its commands that version 1 runs the same
// way.
func (rd *readDescriptor) version1Entry() (entry Descriptor, left []string) {
	if rd.version == 1 {
		d := rd.d
		d.Kind, d.ProxyKey = "addon", rd.app()
		d.Extends = nil
		d.Commands = nil
		for _, c := range rd.d.Commands {
			if !oneWord(c.Name) && c.Name != "" {
				left = append(left, c.Name)
				continue
			}
			d.Commands = append(d.Commands, c)
		}
		return d, left
	}
	d := Descriptor{Service: rd.d.Service, Kind: "addon", Version: rd.d.Version, ProxyKey: rd.app(), Topics: rd.d.Topics}
	for _, c := range rd.d.Checks {
		d.Checks = append(d.Checks, Check{Name: c.Name, Path: c.Path})
	}
	for i := range rd.d.Commands {
		if c := &rd.d.Commands[i]; c.version1Runs() {
			d.Commands = append(d.Commands, c.version1())
		}
	}
	return d, nil
}

// noRedirects answers a redirect with the redirect itself. Candidates are
// validated where they come from; a redirect would take portal-api somewhere
// nobody validated.
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
