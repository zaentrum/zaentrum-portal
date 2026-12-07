package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// namedIn is a service of a document as it is written, compact: "" where the
// document does not name it.
func namedIn(t *testing.T, doc []byte, service string) string {
	t.Helper()
	var raw struct {
		Services []json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal(doc, &raw); err != nil {
		t.Fatalf("the document is not JSON: %v (%s)", err, doc)
	}
	for _, s := range raw.Services {
		var head struct {
			Service string `json:"service"`
		}
		if json.Unmarshal(s, &head) == nil && head.Service == service {
			var b bytes.Buffer
			_ = json.Compact(&b, s)
			return b.String()
		}
	}
	return ""
}

// discoveryOf answers one request of discovery, as a CLI of version 2 asks
// it or, with v1, as one of version 1 does.
func discoveryOf(ctx context.Context, a *API, v1 bool) *httptest.ResponseRecorder {
	target := "/api/portal/cli/discovery?capabilityVersion=2"
	if v1 {
		target = "/api/portal/cli/discovery"
	}
	rec := httptest.NewRecorder()
	a.cliDiscovery(rec, httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx))
	return rec
}

const catalogV2 = `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage",
  "commands": [{"name": "titles", "summary": "the titles", "method": "GET", "path": "/titles"}],
  "checks": [{"name": "database", "path": "/health/database"}], "topics": ["catalog.title.added"]}`

// R.C28: the document of version 2 names every platform service portal-api
// knows. One whose descriptor it could not read — katalog-manager down,
// slower than the reading's bound, answering a failure — is named with its
// service, its kind, answered false and why "no answer", and holds no
// command, check or topic. Every other service carries no answered key, and
// what a descriptor says of answered is never passed on. The document of
// version 1, which names no platform service, stays as it is.
func TestRC28APlatformServiceThatDoesNotAnswerIsNamedSo(t *testing.T) {
	was := platformReadTimeout
	platformReadTimeout = 100 * time.Millisecond
	defer func() { platformReadTimeout = was }()
	release := make(chan struct{})
	defer close(release)

	gone := httptest.NewServer(http.NotFoundHandler())
	down := gone.URL
	gone.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	failing := httptest.NewServer(status(http.StatusInternalServerError))
	defer failing.Close()
	unavailable := httptest.NewServer(status(http.StatusServiceUnavailable))
	defer unavailable.Close()
	// An addon that says of itself that it did not answer.
	claims := declares(t, "", strings.Replace(addonV2, `"kind": "addon",`, `"kind": "addon", "answered": false, "why": "no answer",`, 1))

	// The document of version 1 with no catalog at all, to compare with.
	plain := newInstance(t, config.Config{}, proxied("sample", claims.URL)).read().v1

	for name, at := range map[string]string{
		"down":                            down,
		"slower than the reading's bound": slow.URL,
		"answering 500":                   failing.URL,
		"answering 503":                   unavailable.URL,
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t, config.Config{KatalogManagerURL: at}, proxied("sample", claims.URL))
			found := in.read()
			const want = `{"service":"catalog","kind":"platform","answered":false,"why":"no answer"}`
			if got := namedIn(t, found.v2, "catalog"); got != want {
				t.Errorf("the catalog is named as not answered:\n got %s\nwant %s", got, want)
			}
			for _, service := range []string{"portal", "sample"} {
				got := namedIn(t, found.v2, service)
				if got == "" || strings.Contains(got, `"answered"`) || strings.Contains(got, `"why"`) {
					t.Errorf("%s answered, and carries no answered key, whatever its descriptor says: %s", service, got)
				}
			}
			if _, v2 := in.documents(); v2.service("sample") == nil || v2.service("sample").command("things add") == nil {
				t.Errorf("the addon's commands stay offered: %v", v2.names())
			}
			if !bytes.Equal(found.v1, plain) {
				t.Errorf("the document of version 1 stays as it is:\n got %s\nwant %s", found.v1, plain)
			}
			if said := in.said(); !strings.Contains(said, `the platform's "catalog"`) {
				t.Errorf("the log names the platform service that did not answer: %s", said)
			}
		})
	}
}

// R.C28: a platform service whose descriptor the rules of whose descriptor
// it is leave out is named the same way, with why "left out". One that
// answers and serves no descriptor at all declares nothing, and is not named
// (as before).
func TestRC28APlatformServiceWhoseDescriptorIsLeftOutIsNamedSo(t *testing.T) {
	for name, serve := range map[string]http.HandlerFunc{
		"another base than its own":             page(strings.Replace(catalogV2, `"/api/manage"`, `"/api/portal"`, 1)),
		"a path that breaks the rule of a path": page(strings.Replace(catalogV2, `"/titles"`, `"/../portal/people"`, 1)),
		"it calls itself another name":          page(strings.Replace(catalogV2, `"service": "catalog"`, `"service": "portal"`, 1)),
		"a version to come":                     page(strings.Replace(catalogV2, `"capabilityVersion": 2`, `"capabilityVersion": 3`, 1)),
		"JSON that does not end":                page(`{"capabilityVersion": 2, "service": "catalog", "commands": [`),
		"a redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		},
	} {
		t.Run(name, func(t *testing.T) {
			manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != wellKnownCapabilityV2 {
					http.NotFound(w, r)
					return
				}
				serve(w, r)
			}))
			defer manager.Close()
			in := newInstance(t, config.Config{KatalogManagerURL: manager.URL})
			found := in.read()
			const want = `{"service":"catalog","kind":"platform","answered":false,"why":"left out"}`
			if got := namedIn(t, found.v2, "catalog"); got != want {
				t.Errorf("the catalog is named as left out:\n got %s\nwant %s (the log: %s)", got, want, in.said())
			}
			if strings.Contains(string(found.v1), "catalog") {
				t.Errorf("the document of version 1 names no platform service: %s", found.v1)
			}
		})
	}

	// It answers, and serves no descriptor: it declares nothing.
	in := newInstance(t, config.Config{KatalogManagerURL: declares(t, "", "").URL})
	if got := namedIn(t, in.read().v2, "catalog"); got != "" {
		t.Errorf("a platform service that serves no descriptor declares nothing, and is not named: %s", got)
	}
	// And one that answers is named as it declares itself, and carries no
	// answered key.
	in = newInstance(t, config.Config{KatalogManagerURL: declares(t, "", catalogV2).URL})
	if got := namedIn(t, in.read().v2, "catalog"); !strings.Contains(got, `"titles"`) || strings.Contains(got, `"answered"`) {
		t.Errorf("a platform service that answered: %s", got)
	}
}

// R.C28 with R.C29: a verification right after an update, with
// katalog-manager down, sees the catalog named as not answered — and so does
// a request that comes while a newer reading fails: the last complete reading
// is the one in which the catalog did not answer, never an older one in which
// it did.
func TestRC28AVerificationRightAfterAnUpdateSeesTheServiceNotAnswered(t *testing.T) {
	var down atomic.Bool
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case down.Load():
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == wellKnownCapabilityV2:
			fmt.Fprint(w, catalogV2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer manager.Close()
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL}, proxied("sample", addon.URL))
	ctx := context.Background()

	// Before the update: the catalog answered.
	if rec := discoveryOf(ctx, in.api, false); rec.Code != http.StatusOK || !strings.Contains(namedIn(t, rec.Body.Bytes(), "catalog"), `"titles"`) {
		t.Fatalf("before the update the catalog declares its commands: %d %s", rec.Code, rec.Body)
	}
	// The update: the cache is dropped, and katalog-manager is down.
	invalidateDiscovery()
	down.Store(true)
	const notAnswered = `{"service":"catalog","kind":"platform","answered":false,"why":"no answer"}`
	if rec := discoveryOf(ctx, in.api, false); rec.Code != http.StatusOK || namedIn(t, rec.Body.Bytes(), "catalog") != notAnswered {
		t.Fatalf("right after the update the catalog is named as not answered: %d %s", rec.Code, rec.Body)
	}
	// A newer reading fails: what is answered is still that the catalog did
	// not answer.
	invalidateDiscovery()
	whole := in.api.addons
	in.api.addons = brokenApps{newFakeStore()}
	rec := discoveryOf(ctx, in.api, false)
	in.api.addons = whole
	if rec.Code != http.StatusOK || namedIn(t, rec.Body.Bytes(), "catalog") != notAnswered {
		t.Errorf("a reading that fails answers the last complete one, in which the catalog did not answer: %d %s", rec.Code, rec.Body)
	}
}

// R.C29: a reading that fails — it breaks off on a fault, or the caller's
// request ends before it — answers the last complete reading, in either
// version, and the document of version 2 says in readAt when that reading was
// made. The log says that the new one failed, and the next request reads
// again. Only where no complete reading is kept is the answer 503.
func TestRC29AReadingThatFailsAnswersTheLastCompleteOne(t *testing.T) {
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	ctx := context.Background()

	first2, first1 := discoveryOf(ctx, in.api, false), discoveryOf(ctx, in.api, true)
	if first2.Code != http.StatusOK || first1.Code != http.StatusOK {
		t.Fatalf("a first reading: %d, %d", first2.Code, first1.Code)
	}
	var doc document
	if err := json.Unmarshal(first2.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, doc.ReadAt)
	if err != nil || !strings.HasSuffix(doc.ReadAt, "Z") || time.Since(at) > time.Minute || time.Until(at) > time.Second {
		t.Errorf("the document of version 2 says when its reading was made, in RFC 3339 and UTC: %q, %v", doc.ReadAt, err)
	}
	if strings.Contains(first1.Body.String(), "readAt") {
		t.Errorf("the document of version 1 stays as it is, without readAt: %s", first1.Body)
	}

	// The reading is no longer fresh, and the next one breaks off.
	invalidateDiscovery()
	whole := in.api.addons
	in.api.addons = brokenApps{newFakeStore()}
	asked := addon.asked(wellKnownCapability)
	for _, v1 := range []bool{false, true} {
		want := first2
		if v1 {
			want = first1
		}
		rec := discoveryOf(ctx, in.api, v1)
		if rec.Code != http.StatusOK || rec.Body.String() != want.Body.String() {
			t.Errorf("version 1 %v: a reading that breaks off answers the last complete one as it was made:\n got %d %s\nwant %s", v1, rec.Code, rec.Body, want.Body)
		}
	}
	if said := in.said(); !strings.Contains(said, "a reading of the instance failed") {
		t.Errorf("the log says that the new reading failed: %s", said)
	}
	// A caller whose request ends before a reading does has it too.
	started, release := make(chan struct{}), make(chan struct{})
	in.api.addons = &waitingApps{fakeAddonStore: newFakeStore(), started: started, release: release}
	ended, end := context.WithCancel(ctx)
	go func() {
		<-started
		end()
	}()
	if rec := discoveryOf(ended, in.api, false); rec.Code != http.StatusOK || rec.Body.String() != first2.Body.String() {
		t.Errorf("a request that ends before the reading is answered with the last complete one: %d %s", rec.Code, rec.Body)
	}
	close(release)
	in.api.discover(ctx) // the reading goes on, and ends, before the registry is changed back

	// The next request reads again.
	in.api.addons = whole
	invalidateDiscovery()
	if rec := discoveryOf(ctx, in.api, true); rec.Code != http.StatusOK || addon.asked(wellKnownCapability) == asked {
		t.Errorf("the next request reads again: %d, the addon asked %d times", rec.Code, addon.asked(wellKnownCapability))
	}

	// Where no complete reading is kept, 503 and no document.
	in = newInstance(t, config.Config{}, proxied("sample", addon.URL))
	in.api.addons = brokenApps{newFakeStore()}
	if rec := discoveryOf(ctx, in.api, false); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "services") {
		t.Errorf("without a complete reading kept: %d %s", rec.Code, rec.Body)
	}
}

// waitingApps is a registry whose listing waits until the test releases it,
// and says when it started.
type waitingApps struct {
	*fakeAddonStore
	started, release chan struct{}
}

func (w *waitingApps) ListApps(ctx context.Context) ([]model.App, error) {
	close(w.started)
	<-w.release
	return w.fakeAddonStore.ListApps(ctx)
}

// R.C29: a fault in the read of one descriptor is that descriptor's alone:
// portal-api goes on, the reading is made to its end, the descriptor counts
// as one that could not be read — a platform service's is named as not
// answered — and the log names the app.
func TestRC29AFaultInOneDescriptorsReadIsThatDescriptorsAlone(t *testing.T) {
	broken := declares(t, addonV1, "")
	sample := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "other"`, 1), "")
	manager := declares(t, "", catalogV2)
	under := served(t, map[string]string{wellKnownCapability: strings.Replace(addonV1, `"service": "sample"`, `"service": "under"`, 1)})
	wasAddress, wasOrigin := readAtAddress, readAtOrigin
	defer func() { readAtAddress, readAtOrigin = wasAddress, wasOrigin }()
	faulty := map[string]bool{broken.URL: true}
	readAtAddress = func(ctx context.Context, c *http.Client, v2, v1 string, limit int64) (Descriptor, int, error) {
		for addr := range faulty {
			if v2 == addr+wellKnownCapabilityV2 {
				var none map[string]int
				none["x"]++ // a fault, as a nil map written to is
			}
		}
		return fetchDescriptor(ctx, c, v2, v1, limit)
	}
	readAtOrigin = func(ctx context.Context, c *http.Client, root string, limit int64) (Descriptor, int, error) {
		if root == under.URL {
			panic("a fault at the origin")
		}
		return originDescriptor(ctx, c, root, limit)
	}

	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL},
		proxied("broken", broken.URL), proxied("other", sample.URL), proxied("under", under.URL+"/console"))
	found := in.read()
	_, v2 := in.documents()
	if v2.service("other") == nil || v2.service("catalog") == nil || v2.service("portal") == nil {
		t.Errorf("the other descriptors are read: %v", v2.names())
	}
	if v2.service("sample") != nil || v2.service("under") != nil {
		t.Errorf("a descriptor whose read stopped on a fault is not read: %v", v2.names())
	}
	said := in.said()
	for _, want := range []string{`the read of the descriptor of the app "broken"`, `the read of the descriptor of the app "under"`, "stopped on a fault"} {
		if !strings.Contains(said, want) {
			t.Errorf("the log names the app, %s: %s", want, said)
		}
	}
	if !strings.Contains(string(found.v2), `"readAt"`) {
		t.Errorf("the reading is made to its end: %s", found.v2)
	}

	// A platform service's read that stops on a fault: it did not answer.
	faulty = map[string]bool{manager.URL: true}
	in = newInstance(t, config.Config{KatalogManagerURL: manager.URL}, proxied("other", sample.URL))
	if got := namedIn(t, in.read().v2, "catalog"); got != `{"service":"catalog","kind":"platform","answered":false,"why":"no answer"}` {
		t.Errorf("a platform service whose read stopped on a fault is named as not answered: %s", got)
	}
	if said := in.said(); !strings.Contains(said, `the read of the descriptor of the platform's "catalog"`) {
		t.Errorf("the log names the platform service: %s", said)
	}
}

// badKeys are keys that are no one segment of a path.
var badKeys = []string{"a/b", "..", ".", "a b", "%2e", "a%2fb", "caf\u00e9", "a\u0001b", "a\\b", "a\u007fb", "a\u200bb", "a?b", "a#b", "a;b", "a;v=1", ""}

// R.C29: an app's key is one segment of a path, as the app proxy builds
// /api/portal/apps/<key>/ from it: printable ASCII, no '/', '\', '%', space
// or control character, no '?', '#' or ';', neither '.' nor '..'. The
// registry refuses another key with a 400 and a sentence; so does an
// install, whose service is its app's key.
func TestRC29AnAppsKeyIsOneSegmentOfAPath(t *testing.T) {
	e := audienceEnv(t)
	for _, key := range badKeys {
		rec := e.do(adminPortal, http.MethodPost, "/api/portal/apps", map[string]any{"key": key, "title": "x"})
		if rec.Code != http.StatusBadRequest || (key != "" && !strings.Contains(rec.Body.String(), "one segment of a path")) {
			t.Errorf("POST an app keyed %q: want 400 and the sentence, got %d %s", key, rec.Code, rec.Body)
		}
		if _, stored := e.store.apps[key]; stored {
			t.Errorf("an app keyed %q is stored", key)
		}
	}
	for _, escaped := range []string{"a%2Fb", "%2e", "%2E%2E", "a%20b", "caf%C3%A9", "a%01b", "a;b", "a%3Fb", "a%23b"} {
		rec := e.do(adminPortal, http.MethodPatch, "/api/portal/apps/"+escaped, map[string]any{"title": "x"})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "one segment of a path") {
			t.Errorf("PATCH the app %s: want 400 and the sentence, got %d %s", escaped, rec.Code, rec.Body)
		}
	}
	for _, key := range []string{"sample", "My_Addon", "a.b", "a~b", "media-requests-2", "a..b"} {
		if rec := e.do(adminPortal, http.MethodPost, "/api/portal/apps", map[string]any{"key": key, "title": "x"}); rec.Code != http.StatusOK {
			t.Errorf("POST an app keyed %q: %d %s", key, rec.Code, rec.Body)
		}
	}

	// An install keys its app by its manifest's service.
	for _, service := range []string{"a/b", "a b", "%2e", "caf\u00e9", "a?b", "a#b", "a;b"} {
		manifest := fmt.Sprintf(`{"service": %q, "components": [{"name": "main", "workload": "localhost", "role": "primary"}]}`, service)
		addon := declares(t, manifest, "")
		fake := newFakeStore()
		rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": strings.Replace(addon.URL, "127.0.0.1", "localhost", 1)})
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "one segment of a path") || len(fake.installs) != 0 {
			t.Errorf("an install of the service %q: want 422 and the sentence, got %d %s", service, rec.Code, rec.Body)
		}
	}
}

// R.C29: discovery reads no descriptor of an app whose key breaks the rule,
// an app kept from before included, and its log names the app.
func TestRC29DiscoveryReadsNoDescriptorOfAnAppWhoseKeyBreaksTheRule(t *testing.T) {
	good := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "good"`, 1), "")
	for _, key := range badKeys[:len(badKeys)-1] {
		t.Run(fmt.Sprintf("%q", key), func(t *testing.T) {
			kept := declares(t, addonV1, "")
			in := newInstance(t, config.Config{}, proxied(key, kept.URL), proxied("good", good.URL))
			_, v2 := in.documents()
			if v2.service("sample") != nil || kept.asked(wellKnownCapabilityV2)+kept.asked(wellKnownCapability) != 0 {
				t.Errorf("no descriptor of the app is read: %v, %s", v2.names(), kept.places())
			}
			if v2.service("good") == nil {
				t.Errorf("the other app's is: %v", v2.names())
			}
			if said := in.said(); !strings.Contains(said, fmt.Sprintf("no descriptor of the app %q is read", key)) || strings.Count(said, "\n") != 0 {
				t.Errorf("the log names the app, quoted, on one line: %q", said)
			}
		})
	}
}

// R.C29: an app's setup path holds to the rule of a path, so a '.' segment
// is refused as '..' is: at install, and for an addon kept from before, whose
// descriptor discovery then reads no more, and its log names the app.
func TestRC29ASetupPathHoldsToTheRuleOfAPath(t *testing.T) {
	for _, path := range []string{"/./x", "/a/./b", "/x/.", "/%2e/x", "/a/.;/b", "/caf\u00e9"} {
		if err := validSetupPath(path); err == nil {
			t.Errorf("the setup path %q breaks the rule of a path, and is taken", path)
		}
		manifest := fmt.Sprintf(`{"service": "sample", "setup": {"path": %q}}`, path)
		if _, err := planAddon("http://sample", decodeManifest(t, manifest), "apps", ""); err == nil || !strings.Contains(err.Error(), "setup.path") {
			t.Errorf("an install of the setup path %q is refused: %v", path, err)
		}
	}
	for _, path := range []string{"/api/setup", "/api/setup?x=1", "/a.b/c"} {
		if err := validSetupPath(path); err != nil {
			t.Errorf("the setup path %q holds to the rule: %v", path, err)
		}
	}

	// An addon kept from before with such a setup path.
	addon := declares(t, addonV1, "")
	good := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "good"`, 1), "")
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL), proxied("good", good.URL))
	store := in.api.addons.(*fakeAddonStore)
	store.addons["sample"] = model.Addon{Key: "sample", Address: addon.URL, Manifest: json.RawMessage(`{"service":"sample","kind":"addon","setup":{"path":"/./x"}}`)}
	store.addons["good"] = model.Addon{Key: "good", Address: good.URL, Manifest: json.RawMessage(`{"service":"good","kind":"addon","setup":{"path":"/api/setup"}}`)}
	_, v2 := in.documents()
	if v2.service("sample") != nil || addon.asked(wellKnownCapabilityV2) != 0 {
		t.Errorf("no descriptor of an app whose setup path breaks the rule is read: %v", v2.names())
	}
	if v2.service("good") == nil {
		t.Errorf("the other app's is: %v", v2.names())
	}
	if said := in.said(); !strings.Contains(said, `no descriptor of the app "sample" is read: its setup path "/./x"`) {
		t.Errorf("the log names the app: %s", said)
	}
}

// R.C29: an install reads the places discovery reads, and none it leaves
// out. Where an app is registered at the origin itself and serves a
// descriptor of version 2 there, discovery reads no descriptor of version 1
// at that origin for an address under a path of it: an install at such an
// address is refused, and says why, rather than record an addon whose
// commands discovery never lists. Where what the app at the origin reads is
// a descriptor of version 1, the address shares it, at install as in
// discovery.
func TestRC29AnInstallAtASharedOriginReadsWhatDiscoveryReads(t *testing.T) {
	console := strings.Replace(addonV1, `"service": "sample"`, `"service": "console"`, 1)
	install := func(t *testing.T, apps map[string]string, address string) (*httptest.ResponseRecorder, *fakeAddonStore) {
		t.Helper()
		fake := newFakeStore()
		for key, at := range apps {
			fake.apps[key] = proxied(key, at)
		}
		return postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": address}), fake
	}
	local := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost", 1) }

	// The app at the origin serves version 2, and version 1 beside it.
	origin := served(t, map[string]string{wellKnownCapabilityV2: addonV2, wellKnownCapability: console})
	rec, fake := install(t, map[string]string{"sample": local(origin.URL)}, local(origin.URL)+"/console")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `is the app "sample"'s`) || len(fake.installs) != 0 {
		t.Errorf("an install under a shared origin whose app serves version 2 is refused, saying why: %d %s", rec.Code, rec.Body)
	}
	// Discovery, with both apps, offers no command of that descriptor of
	// version 1 either.
	in := newInstance(t, config.Config{}, proxied("sample", origin.URL), proxied("console", origin.URL+"/console"))
	if _, v2 := in.documents(); v2.service("console") != nil {
		t.Errorf("discovery reads no descriptor of version 1 for the address under the origin: %v", v2.names())
	}

	// The app at the origin is the one installed again, moved under a path:
	// the origin is no other app's.
	moving := served(t, map[string]string{wellKnownCapabilityV2: strings.Replace(addonV2, `"service": "sample"`, `"service": "console"`, 1), wellKnownCapability: console})
	if rec, _ := install(t, map[string]string{"console": local(moving.URL)}, local(moving.URL)+"/console"); strings.Contains(rec.Body.String(), "is the app") {
		t.Errorf("the app that moves is not another's: %d %s", rec.Code, rec.Body)
	}

	// The app at the origin reads a descriptor of version 1: the address
	// shares it.
	shared := served(t, map[string]string{wellKnownCapability: console})
	rec, fake = install(t, map[string]string{"zeta": local(shared.URL)}, local(shared.URL)+"/console")
	if rec.Code != http.StatusOK || len(fake.installs) != 1 || fake.installs[0].App.Key != "console" {
		t.Errorf("an install under a shared origin whose app reads version 1 shares it, as discovery does: %d %s", rec.Code, rec.Body)
	}

	// No app at the origin: the origin's descriptor of version 1, as before.
	rec, fake = install(t, nil, local(origin.URL)+"/console")
	if rec.Code != http.StatusOK || len(fake.installs) != 1 || fake.installs[0].App.Key != "console" {
		t.Errorf("an install under an origin no app is registered at reads its descriptor of version 1: %d %s", rec.Code, rec.Body)
	}
}

// R.C29: a reading in which the registry could not be listed holds no addon,
// and counts as failed. Where a complete reading is kept, that one is
// answered, with its readAt, and is not replaced: a blip of the database
// does not take every addon's commands away, nor keep them away through a
// failure after it. Where none is kept, the reading without the registry is
// answered as it is, for a moment, and never kept as the complete one.
func TestRC29AReadingWithoutTheRegistryGivesWayToTheLastCompleteOne(t *testing.T) {
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	ctx := context.Background()
	first := discoveryOf(ctx, in.api, false)
	if first.Code != http.StatusOK || namedIn(t, first.Body.Bytes(), "sample") == "" {
		t.Fatalf("a first reading holds the addon: %d %s", first.Code, first.Body)
	}
	whole := in.api.addons

	// The registry cannot be listed.
	invalidateDiscovery()
	in.api.addons = noApps{newFakeStore()}
	if rec := discoveryOf(ctx, in.api, false); rec.Code != http.StatusOK || rec.Body.String() != first.Body.String() {
		t.Errorf("a reading without the registry answers the complete one kept, as it was made:\n got %d %s\nwant %s", rec.Code, rec.Body, first.Body)
	}
	if rec := discoveryOf(ctx, in.api, true); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"service":"sample"`) {
		t.Errorf("in either version: %d %s", rec.Code, rec.Body)
	}
	// And then a reading breaks off: still the complete one.
	invalidateDiscovery()
	in.api.addons = brokenApps{newFakeStore()}
	if rec := discoveryOf(ctx, in.api, false); rec.Code != http.StatusOK || rec.Body.String() != first.Body.String() {
		t.Errorf("a reading that breaks off after it still answers the complete one: %d %s", rec.Code, rec.Body)
	}

	// No complete reading kept: the reading without the registry is answered
	// as it is, and is not kept for a failure after it.
	in = newInstance(t, config.Config{}, proxied("sample", addon.URL))
	in.api.addons = noApps{newFakeStore()}
	if rec := discoveryOf(ctx, in.api, false); rec.Code != http.StatusOK || namedIn(t, rec.Body.Bytes(), "portal") == "" || namedIn(t, rec.Body.Bytes(), "sample") != "" {
		t.Errorf("without a complete reading kept, the reading without the registry is answered as it is: %d %s", rec.Code, rec.Body)
	}
	invalidateDiscovery()
	in.api.addons = brokenApps{newFakeStore()}
	if rec := discoveryOf(ctx, in.api, false); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a reading without the registry is never kept as the complete one: %d %s", rec.Code, rec.Body)
	}
	in.api.addons = whole
}

// panicky is an error that stops whoever asks what it is on a fault.
type panicky struct{}

func (panicky) Error() string { panic("a fault in what a read came to") }
func (panicky) As(any) bool   { panic("a fault in what a read came to") }

// faultLines are the lines of the log that say a fault stopped something;
// each holds the stack where it was, on the line itself.
func faultLines(t *testing.T, said string) []string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(said, "\n") {
		if strings.Contains(line, "stopped on a fault") {
			if !strings.Contains(line, "goroutine ") || !strings.Contains(line, `\n`) {
				t.Errorf("a fault is logged with its stack, quoted on its line: %q", line)
			}
			out = append(out, line)
		}
	}
	return out
}

// R.C29: a fault in the rules of one descriptor, or in filing what its read
// came to, is that descriptor's alone, as a fault in its read is: an addon's
// is left out, a platform service's is named as not answered, the reading is
// made to its end, and the log names whose it is, with the fault and its
// stack.
func TestRC29AFaultInTheRulesOfOneDescriptorIsThatDescriptorsAlone(t *testing.T) {
	sample := declares(t, addonV1, "")
	other := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "other"`, 1), "")
	manager := declares(t, "", catalogV2)
	was := beforeRules
	defer func() { beforeRules = was }()
	beforeRules = func(rd *readDescriptor) {
		if rd.d.Service == "sample" || rd.d.Service == "catalog" {
			panic("a fault in the rules")
		}
	}
	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL}, proxied("sample", sample.URL), proxied("other", other.URL))
	found := in.read()
	_, v2 := in.documents()
	if v2.service("sample") != nil || v2.service("other") == nil || v2.service("portal") == nil {
		t.Errorf("an addon whose rules stopped on a fault is left out, and nothing else: %v", v2.names())
	}
	if got := namedIn(t, found.v2, "catalog"); got != `{"service":"catalog","kind":"platform","answered":false,"why":"no answer"}` {
		t.Errorf("a platform service whose rules stopped on a fault is named as not answered: %s", got)
	}
	lines := faultLines(t, in.said())
	if len(lines) != 2 || !strings.Contains(strings.Join(lines, " "), `the rules of the descriptor of the app "sample"`) ||
		!strings.Contains(strings.Join(lines, " "), `the rules of the descriptor of the platform's "catalog"`) {
		t.Errorf("the log names whose rules stopped on a fault: %q", lines)
	}

	// A fault in filing what a read came to: at an address, and at an origin.
	beforeRules = was
	under := served(t, map[string]string{})
	wasAddress, wasOrigin := readAtAddress, readAtOrigin
	defer func() { readAtAddress, readAtOrigin = wasAddress, wasOrigin }()
	readAtAddress = func(ctx context.Context, c *http.Client, v2, v1 string, limit int64) (Descriptor, int, error) {
		if v2 == sample.URL+wellKnownCapabilityV2 {
			return Descriptor{}, 0, panicky{}
		}
		return fetchDescriptor(ctx, c, v2, v1, limit)
	}
	readAtOrigin = func(ctx context.Context, c *http.Client, root string, limit int64) (Descriptor, int, error) {
		if root == under.URL {
			return Descriptor{}, 0, panicky{}
		}
		return originDescriptor(ctx, c, root, limit)
	}
	in = newInstance(t, config.Config{}, proxied("sample", sample.URL), proxied("other", other.URL), proxied("under", under.URL+"/console"))
	if _, v2 = in.documents(); v2.service("sample") != nil || v2.service("other") == nil {
		t.Errorf("a descriptor whose filing stopped on a fault counts as not read: %v", v2.names())
	}
	lines = faultLines(t, in.said())
	if len(lines) != 2 || !strings.Contains(strings.Join(lines, " "), `of the app "sample"`) || !strings.Contains(strings.Join(lines, " "), `of the app "under"`) {
		t.Errorf("the log names whose descriptor it was: %q", lines)
	}
}

// R.C29: a name of version 1 is held to printable ASCII without a space
// before or after it, and the words the CLI keeps are compared with it
// trimmed, in discovery and at install alike: "catalog " is not listed beside
// the platform's catalog, nor installed as it.
func TestRC29AServiceOfVersion1IsOneNameWithoutASpaceAroundIt(t *testing.T) {
	for _, service := range []string{"catalog ", " catalog", "portal\t", "sample ", "café"} {
		t.Run(fmt.Sprintf("%q", service), func(t *testing.T) {
			addon := declares(t, fmt.Sprintf(`{"service": %q, "commands": [{"name": "list", "summary": "", "method": "GET", "path": "/api/things"}]}`, service), "")
			in := newInstance(t, config.Config{KatalogManagerURL: declares(t, "", catalogV2).URL}, proxied("sample", addon.URL))
			found := in.read()
			if got := namedIn(t, found.v1, service) + namedIn(t, found.v2, service); got != "" {
				t.Errorf("a service so called is listed in neither document: %s", got)
			}
			if got := namedIn(t, found.v2, "catalog"); !strings.Contains(got, `"titles"`) {
				t.Errorf("the platform's catalog is the only catalog: %s", got)
			}
			if said := in.said(); !strings.Contains(said, "no name of printable ASCII without a space before or after it") {
				t.Errorf("the log says why: %s", said)
			}
			fake := newFakeStore()
			rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": strings.Replace(addon.URL, "127.0.0.1", "localhost", 1)})
			// A letter past ASCII is no app's key either, and the install
			// says that first.
			why := rec.Body.String()
			if rec.Code != http.StatusUnprocessableEntity || len(fake.installs) != 0 ||
				!strings.Contains(why, "without a space before or after it") && !strings.Contains(why, "one segment of a path") {
				t.Errorf("an install refuses it, saying why: %d %s", rec.Code, rec.Body)
			}
		})
	}
}
