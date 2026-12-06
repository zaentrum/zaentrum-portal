package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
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
//     `portal`, and katalog-manager, `catalog`. These alone are marked
//     `platform` and reached at a base on the instance's own origin;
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

// discoveryCache: descriptors change on deploys, not per request, and zae may
// be invoked in tight succession (shell completion, scripts). A short TTL
// keeps the fan-out off the hot path without ever being meaningfully stale.
type discoveryCache struct {
	mu      sync.Mutex
	fetched time.Time
	found   *discovered
	// said is what the log already says was left out, so a descriptor that
	// stays broken is named once and not at every read.
	said map[string]bool
}

// discovered is one reading of the instance: the document in each version,
// and the addons' descriptors as they are served now, which settings
// compares the installed manifests against.
type discovered struct {
	v1, v2 []byte
	descs  []Descriptor
}

var discCache discoveryCache

const discoveryTTL = 30 * time.Second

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
	found := a.discover(r.Context())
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
// out of the cache while it is fresh.
func (a *API) discover(ctx context.Context) *discovered {
	discCache.mu.Lock()
	if time.Since(discCache.fetched) < discoveryTTL && discCache.found != nil {
		found := discCache.found
		discCache.mu.Unlock()
		return found
	}
	discCache.mu.Unlock()

	var notes discoveryNotes
	read := readDescriptors(ctx, a.capabilitySources(ctx), &notes)
	// portal-api's own descriptor is in its code: nothing is fetched for it.
	read = append(read, readDescriptor{
		capabilitySource: capabilitySource{platform: &platformService{name: portalServiceName, base: portalServiceBase}},
		d:                ownDescriptor(), version: capabilityVersion,
	})
	v1, v2 := assembleDocuments(read, &notes)

	found := &discovered{descs: []Descriptor{}}
	for _, rd := range read {
		if rd.platform == nil {
			found.descs = append(found.descs, rd.d)
		}
	}
	doc1 := map[string]any{"capabilityVersion": 1, "services": v1}
	// newer lists the commands a document leaves out because they need a
	// newer version than the one it is of. This portal-api knows no version
	// newer than 2, so the list is empty; version 1 has no such list.
	doc2 := map[string]any{"capabilityVersion": capabilityVersion, "services": v2, "newer": []string{}}
	// An added field, not a new schema: nothing a v1 client already reads
	// changed shape. A CLI that predates `auth` ignores it and keeps asking
	// for a bearer in the environment.
	if auth := a.cliAuth(); auth != nil {
		doc1["auth"], doc2["auth"] = auth, auth
	}
	found.v1, _ = json.Marshal(doc1)
	found.v2, _ = json.Marshal(doc2)

	discCache.mu.Lock()
	for _, line := range notes.lines {
		if !discCache.said[line] {
			log.Print(line)
		}
	}
	discCache.said = map[string]bool{}
	for _, line := range notes.lines {
		discCache.said[line] = true
	}
	discCache.fetched = time.Now()
	discCache.found = found
	discCache.mu.Unlock()
	return found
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
	discCache.fetched = time.Time{}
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
	// address is the base address its descriptor is read at, in the cluster.
	address string
	// platform is the platform's service the address is known as; nil for an
	// addon's.
	platform *platformService
	// apps are the keys of the registry's apps that are switched on and
	// carry this address as their proxy address, sorted. An addon's
	// descriptor is tied to one of them.
	apps []string
}

// capabilitySources enumerates every address a descriptor is read at. All of
// it is the platform's own state — its configuration and its registry —
// which is what keeps this endpoint SSRF-proof despite fanning out.
func (a *API) capabilitySources(ctx context.Context) []capabilitySource {
	var out []capabilitySource

	// The platform's own services, each where portal-api reaches it.
	if addr := strings.TrimRight(strings.TrimSpace(a.cfg.KatalogManagerURL), "/"); addr != "" {
		out = append(out, capabilitySource{
			address:  addr,
			platform: &platformService{name: catalogServiceName, base: catalogServiceBase, address: addr},
		})
	}

	// Addons: every app that is switched on and carries a proxy address, at
	// the address the app proxy would forward to — validated by the proxy's
	// own guard, so a descriptor is read only where its commands can go.
	apps, err := a.addons.ListApps(ctx)
	if err != nil {
		return out
	}
	byAddress := map[string]*capabilitySource{}
	var order []string
	for _, app := range apps {
		if !app.Enabled || app.ProxyURL == "" {
			continue
		}
		target, err := embedTarget(app.ProxyURL)
		if err != nil {
			continue
		}
		addr := strings.TrimRight(target.String(), "/")
		same := normalAddress(addr)
		src, ok := byAddress[same]
		if !ok {
			src = &capabilitySource{address: addr}
			byAddress[same] = src
			order = append(order, same)
		}
		src.apps = append(src.apps, app.Key)
	}
	sort.Strings(order)
	for _, same := range order {
		src := byAddress[same]
		sort.Strings(src.apps)
		out = append(out, *src)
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
// Absence is normal — most apps declare nothing — and a source that is down
// must cost at most its own timeout, never the endpoint's availability.
func readDescriptors(ctx context.Context, sources []capabilitySource, notes *discoveryNotes) []readDescriptor {
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: noRedirects}
	read := make([]*readDescriptor, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		wg.Add(1)
		go func(i int, src capabilitySource) {
			defer wg.Done()
			limit := int64(addonDescriptorLimit)
			if src.platform != nil {
				limit = platformDescriptorLimit
			}
			d, version, err := fetchDescriptor(ctx, client, src.address, limit)
			var quiet *descriptorAbsent
			switch {
			case errors.As(err, &quiet):
				return // nothing declared, or nobody home: normal
			case err != nil:
				notes.addf("the descriptor at %q is left out: %v", src.address, err)
				return
			case d.Service == "":
				// A descriptor that cannot say who it is describes nothing.
				notes.addf("the descriptor at %q is left out: it names no service", src.address)
				return
			}
			read[i] = &readDescriptor{capabilitySource: src, d: d, version: version}
		}(i, src)
	}
	wg.Wait()
	out := make([]readDescriptor, 0, len(sources)+1)
	for _, rd := range read {
		if rd != nil {
			out = append(out, *rd)
		}
	}
	return out
}

// descriptorAbsent: the address serves no descriptor, or did not answer.
type descriptorAbsent struct {
	status int   // what it answered, 0 when it did not
	err    error // why it did not
}

func (e *descriptorAbsent) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("answered %d for its capability descriptor", e.status)
}

// descriptorRefused: the address answered, and what it serves is not a
// descriptor portal-api takes.
type descriptorRefused struct {
	status int // an answer that is neither a descriptor nor "none here"
	msg    string
}

func (e *descriptorRefused) Error() string { return e.msg }

// fetchDescriptor reads the descriptor a service serves at base: the path of
// version 2 first, and the path of version 1 where that answers 404. The
// version a descriptor is of is decided by where it is served and what it
// says, together:
//
//   - at the path of version 2, one that says capabilityVersion 2 is of
//     version 2; one that says nothing, or 1, is of version 1; one that says
//     more is of a version this platform does not know, and is left out;
//   - at the path of version 1, every descriptor is of version 1 — and one
//     that says capabilityVersion 2 there is left out: served where an older
//     platform reads it, its commands would run as bare calls.
//
// A redirect is not followed: an address answers for itself, or not at all.
func fetchDescriptor(ctx context.Context, client *http.Client, base string, limit int64) (Descriptor, int, error) {
	d, status, err := getDescriptor(ctx, client, base+wellKnownCapabilityV2, limit)
	switch {
	case err != nil:
		return Descriptor{}, 0, err
	case status == http.StatusOK:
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
	case status != http.StatusNotFound:
		return Descriptor{}, 0, &descriptorRefused{status: status, msg: fmt.Sprintf("the address answered %d at %s", status, wellKnownCapabilityV2)}
	}

	d, status, err = getDescriptor(ctx, client, base+wellKnownCapability, limit)
	switch {
	case err != nil:
		return Descriptor{}, 0, err
	case status == http.StatusNotFound:
		return Descriptor{}, 0, &descriptorAbsent{status: status}
	case status != http.StatusOK:
		return Descriptor{}, 0, &descriptorRefused{status: status, msg: fmt.Sprintf("the address answered %d at %s", status, wellKnownCapability)}
	case d.CapabilityVersion >= 2:
		return Descriptor{}, 0, &descriptorRefused{msg: fmt.Sprintf(
			"it says capabilityVersion %d at the path of version 1 — a descriptor of version 2 is served at %s, beside one of version 1",
			d.CapabilityVersion, wellKnownCapabilityV2)}
	}
	d.asVersion1()
	return d, 1, nil
}

// getDescriptor makes one read. status is the answer's; the descriptor is
// decoded only from a 200.
func getDescriptor(ctx context.Context, client *http.Client, url string, limit int64) (Descriptor, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Descriptor{}, 0, &descriptorAbsent{err: err}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Descriptor{}, 0, &descriptorAbsent{err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Descriptor{}, resp.StatusCode, nil
	}
	var d Descriptor
	if err := json.NewDecoder(&limitedReader{r: resp.Body, n: limit}).Decode(&d); err != nil {
		return Descriptor{}, 0, &descriptorRefused{msg: fmt.Sprintf("what it serves is not a descriptor, or is larger than %d KiB", limit>>10)}
	}
	return d, http.StatusOK, nil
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
func assembleDocuments(read []readDescriptor, notes *discoveryNotes) (v1, v2 []Descriptor) {
	var keep1, keep2 []*readDescriptor
	for i := range read {
		rd := &read[i]
		svc := rd.d.Service
		if why := rd.d.breaks(rd.platform); why != "" {
			notes.addf("the descriptor of %q at %q is left out: %s", svc, rd.where(), why)
			continue
		}
		if rd.platform != nil {
			keep2 = append(keep2, rd)
			continue
		}
		if reservedV1[svc] {
			notes.addf("the descriptor of %q at %q is left out: it calls itself by a word the CLI keeps for its own commands", svc, rd.where())
			continue
		}
		keep1 = append(keep1, rd)
		if reservedV2[svc] {
			notes.addf("the descriptor of %q at %q is left out of the document of version 2: "+
				"it calls itself by a platform service's name, or by a word a newer CLI keeps for its own commands", svc, rd.where())
			continue
		}
		keep2 = append(keep2, rd)
	}
	v1, v2 = []Descriptor{}, []Descriptor{}
	for _, rd := range oneName(keep1, notes) {
		v1 = append(v1, rd.version1Entry())
	}
	for _, rd := range oneName(keep2, notes) {
		v2 = append(v2, rd.version2Entry())
	}
	sort.Slice(v1, func(i, j int) bool { return v1[i].Service < v1[j].Service })
	sort.Slice(v2, func(i, j int) bool { return v2[i].Service < v2[j].Service })
	return v1, v2
}

// oneName leaves out every descriptor whose name another one claims too: a
// name is one service's, and neither shadows the other.
func oneName(kept []*readDescriptor, notes *discoveryNotes) []*readDescriptor {
	claims := map[string][]string{}
	for _, rd := range kept {
		claims[rd.d.Service] = append(claims[rd.d.Service], strconv.Quote(rd.where()))
	}
	var out []*readDescriptor
	for _, rd := range kept {
		if at := claims[rd.d.Service]; len(at) > 1 {
			sort.Strings(at)
			notes.addf("the name %q is claimed by the descriptors at %s; all of them are left out", rd.d.Service, strings.Join(at, " and "))
			continue
		}
		out = append(out, rd)
	}
	return out
}

// version2Entry is a descriptor as the document of version 2 holds it: in its
// own version, which it names.
func (rd *readDescriptor) version2Entry() Descriptor {
	d := rd.d
	d.CapabilityVersion = rd.version
	if rd.platform != nil {
		d.Kind, d.ProxyKey, d.Base = "platform", "", rd.platform.base
		return d
	}
	d.Kind, d.ProxyKey, d.Base = "addon", rd.app(), ""
	return d
}

// version1Entry is an addon's descriptor as the document of version 1 holds
// it. One of version 1 is there as it is. Of one of version 2 the document
// holds its service, kind, version, topics and checks, and those of its
// commands that version 1 runs the same way.
func (rd *readDescriptor) version1Entry() Descriptor {
	if rd.version == 1 {
		d := rd.d
		d.Kind, d.ProxyKey = "addon", rd.app()
		return d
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
	return d
}

// noRedirects answers a redirect with the redirect itself. Candidates are
// validated where they come from; a redirect would take portal-api somewhere
// nobody validated.
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// limitedReader caps how much of a descriptor we will read: a misbehaving
// service must not be able to balloon the aggregate document.
type limitedReader struct {
	r interface{ Read([]byte) (int, error) }
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, http.ErrBodyReadAfterClose
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}
