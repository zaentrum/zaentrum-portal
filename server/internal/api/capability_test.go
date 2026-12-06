package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// one is a descriptor of version 2 with one command, written as rest says
// beyond its name.
func one(rest string) string {
	return `{"capabilityVersion": 2, "service": "sample", "commands": [{"name": "x", "summary": "", ` + rest + `}]}`
}

// isKept asserts that the descriptor an addon serves at the path of version 2
// is in the document of version 2.
func isKept(t *testing.T, descriptor string) {
	t.Helper()
	addon := declares(t, "", descriptor)
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	if _, v2 := in.documents(); len(v2.Services) != 2 { // the addon's, and portal-api's own
		t.Errorf("the descriptor is kept; the documents hold %v, and the log says: %s", v2.names(), in.said())
	}
}

// isLeftOut asserts that it is left out of both documents, and that the log
// says why.
func isLeftOut(t *testing.T, descriptor, why string) {
	t.Helper()
	addon := declares(t, "", descriptor)
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	v1, v2 := in.documents()
	if len(v1.Services) != 0 || len(v2.Services) != 1 { // portal-api's own alone
		t.Errorf("the descriptor is left out of both documents; they hold %v and %v", v1.names(), v2.names())
	}
	if said := in.said(); !strings.Contains(said, "left out") || !strings.Contains(said, why) {
		t.Errorf("the log says it was left out and why (%q); it says: %s", why, said)
	}
}

// R.C23: a reading is made for everyone, and not under the context of the
// one request that started it. A caller that hangs up at once leaves every
// read to be made all the same, and no empty document in the cache for all.
func TestRC23AReadingIsNotMadeUnderOneCallersContext(t *testing.T) {
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	gone, hangUp := context.WithCancel(context.Background())
	hangUp()
	in.api.discover(gone)
	v1, v2 := in.documents() // out of the cache
	if v1.service("sample") == nil || v2.service("sample") == nil {
		t.Errorf("the reading a caller started and left is whole: %v, %v", v1.names(), v2.names())
	}
	if n := addon.asked(wellKnownCapability); n != 1 {
		t.Errorf("the reading is made once and kept: the addon was asked %d times", n)
	}
}

// R.C23: one reading is made at a time. Callers that come while it is made
// wait for it and share it.
func TestRC23OneReadingIsMadeAtATime(t *testing.T) {
	var asked atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wellKnownCapabilityV2 {
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		time.Sleep(150 * time.Millisecond)
		fmt.Fprint(w, addonV2)
	}))
	defer slow.Close()
	in := newInstance(t, config.Config{}, proxied("sample", slow.URL))
	var wg sync.WaitGroup
	docs := make([]*discovered, 8)
	for i := range docs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			docs[i], _ = in.api.discover(context.Background())
		}(i)
	}
	wg.Wait()
	if n := asked.Load(); n != 1 {
		t.Errorf("eight callers at once are one reading: the addon was asked %d times", n)
	}
	for i, found := range docs {
		if found == nil || !strings.Contains(string(found.v2), `"service":"sample"`) {
			t.Errorf("caller %d shares the reading: %v", i, found)
		}
	}
}

// R.C23: a reading in which a platform service did not answer is kept for a
// moment only, and the log says which service is missing. A catalog that
// took a moment too long is not gone from every answer for half a minute.
func TestRC23AReadingInWhichAPlatformServiceDidNotAnswerIsNotKept(t *testing.T) {
	wasTimeout, wasFailed := platformReadTimeout, discoveryFailedTTL
	platformReadTimeout, discoveryFailedTTL = 100*time.Millisecond, 0
	defer func() { platformReadTimeout, discoveryFailedTTL = wasTimeout, wasFailed }()

	const catalog = `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage",
	  "commands": [{"name": "titles", "summary": "", "method": "GET", "path": "/titles"}]}`
	var hangs atomic.Bool
	var asked atomic.Int32
	release := make(chan struct{})
	defer close(release)
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wellKnownCapabilityV2 {
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		if hangs.Load() {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		fmt.Fprint(w, catalog)
	}))
	defer manager.Close()
	addon := declares(t, addonV1, "")

	hangs.Store(true)
	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL}, proxied("sample", addon.URL))
	_, v2 := in.documents()
	if v2.service("catalog") != nil || v2.service("sample") == nil || v2.service("portal") == nil {
		t.Fatalf("the catalog is missing from this reading, and nothing else: %v", v2.names())
	}
	if said := in.said(); !strings.Contains(said, `the platform's "catalog" at "`+manager.URL+`" did not answer`) {
		t.Errorf("the log names the platform service that did not answer, quoted: %s", said)
	}
	// It answers again: the next caller reads again, and has the catalog.
	hangs.Store(false)
	if _, v2 = in.documents(); v2.service("catalog") == nil {
		t.Fatalf("a reading without a platform service is not kept: %v", v2.names())
	}
	// A whole reading is kept.
	before := asked.Load()
	in.documents()
	if asked.Load() != before {
		t.Errorf("a whole reading is kept: katalog-manager was asked again")
	}

	// It answers with a failure: the same.
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failing.Close()
	in = newInstance(t, config.Config{KatalogManagerURL: failing.URL})
	in.documents()
	before = asked.Load()
	in.documents()
	if asked.Load() == before {
		t.Errorf("a reading in which a platform service answered 503 is not kept")
	}
	if said := in.log.String(); !strings.Contains(said, "answered 503") {
		t.Errorf("the log says what it answered: %s", said)
	}

	// An addon that does not answer is normal, and such a reading is kept.
	in = newInstance(t, config.Config{}, proxied("sample", "http://127.0.0.1:1"), proxied("other", addon.URL))
	in.documents()
	before = int32(addon.asked(wellKnownCapability))
	in.documents()
	if int32(addon.asked(wellKnownCapability)) != before || in.said() != "" {
		t.Errorf("an addon that is down costs its own descriptor and nothing else: asked again, or logged: %s", in.said())
	}
}

// noApps is a registry that cannot be read.
type noApps struct{ *fakeAddonStore }

func (noApps) ListApps(context.Context) ([]model.App, error) {
	return nil, errors.New("the database\ndid not answer")
}

// R.C23: a reading for which the registry could not be read is kept for a
// moment only too: the addons are missing from it, not gone.
func TestRC23AReadingWithoutTheRegistryIsNotKept(t *testing.T) {
	wasFailed := discoveryFailedTTL
	discoveryFailedTTL = 0
	defer func() { discoveryFailedTTL = wasFailed }()
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	whole := in.api.addons
	in.api.addons = noApps{newFakeStore()}
	if v1, _ := in.documents(); len(v1.Services) != 0 {
		t.Fatalf("without the registry no addon is read: %v", v1.names())
	}
	if said := in.said(); !strings.Contains(said, "could not be listed") || strings.Count(said, "\n") != 0 {
		t.Errorf("the log says so, on one line: %q", said)
	}
	in.api.addons = whole
	if v1, _ := in.documents(); v1.service("sample") == nil {
		t.Errorf("the next reading has the addons again: %v", v1.names())
	}
}

// R.C23: a reading begun before an install is not kept as fresh after it.
func TestRC23AReadingBegunBeforeAnInstallIsReadAgainAfterIt(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var asked atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wellKnownCapabilityV2 {
			http.NotFound(w, r)
			return
		}
		if asked.Add(1) == 1 {
			close(started)
			<-release
		}
		fmt.Fprint(w, addonV2)
	}))
	defer slow.Close()
	in := newInstance(t, config.Config{}, proxied("sample", slow.URL))
	done := make(chan struct{})
	go func() {
		in.api.discover(context.Background())
		close(done)
	}()
	<-started
	invalidateDiscovery() // an install, while the reading is under way
	close(release)
	<-done
	in.documents()
	if n := asked.Load(); n != 2 {
		t.Errorf("the reading that was under way is not kept: the addon was asked %d times, want 2", n)
	}
}

// growing is a registry that an app is added to between two readings.
type growing struct {
	*fakeAddonStore
	lock  sync.Mutex
	added []model.App
}

func (g *growing) ListApps(ctx context.Context) ([]model.App, error) {
	g.lock.Lock()
	defer g.lock.Unlock()
	apps, err := g.fakeAddonStore.ListApps(ctx)
	return append(apps, g.added...), err
}

func (g *growing) add(app model.App) {
	g.lock.Lock()
	defer g.lock.Unlock()
	g.added = append(g.added, app)
}

// R.C23: a caller that comes after an install does not join a reading begun
// before it: that reading listed the registry before the install, and may
// not hold what it changed. The caller gets a reading of its own, begun
// after the install and while the older one is still under way. The older
// one ends for those who joined it in time; it is not kept, and it does not
// end the newer one for those who come next: they join that.
func TestRC23ACallerAfterAnInstallDoesNotJoinAReadingBegunBeforeIt(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var asked atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wellKnownCapabilityV2 {
			http.NotFound(w, r)
			return
		}
		if asked.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		fmt.Fprint(w, addonV2)
	}))
	defer slow.Close()
	// The addon that is installed meanwhile answers when the test says so.
	reached, answer := make(chan struct{}), make(chan struct{})
	var installedAsked atomic.Int32
	installed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wellKnownCapabilityV2 {
			http.NotFound(w, r)
			return
		}
		if installedAsked.Add(1) == 1 {
			close(reached)
		}
		select {
		case <-answer:
		case <-r.Context().Done():
		}
		fmt.Fprint(w, strings.Replace(addonV2, `"service": "sample"`, `"service": "installed"`, 1))
	}))
	defer installed.Close()

	in := newInstance(t, config.Config{}, proxied("sample", slow.URL))
	registry := &growing{fakeAddonStore: in.api.addons.(*fakeAddonStore)}
	in.api.addons = registry
	reads := func() chan *discovered {
		out := make(chan *discovered, 1)
		go func() {
			found, _ := in.api.discover(context.Background())
			out <- found
		}()
		return out
	}
	has := func(found *discovered, service string) bool {
		return found != nil && strings.Contains(string(found.v2), `"service":"`+service+`"`)
	}

	before := reads()
	<-started
	// An install, while that reading is under way.
	registry.add(proxied("installed", installed.URL))
	invalidateDiscovery()

	// The caller after it starts a reading of its own, at once: the installed
	// addon is asked while the older reading still waits for its answer.
	after := reads()
	select {
	case <-reached:
	case <-before:
		t.Fatalf("the reading begun before the install ended, and it was not released")
	case <-time.After(5 * time.Second):
		t.Fatalf("the caller after the install waits for the reading begun before it")
	}

	// The older reading ends for the caller that joined it in time.
	close(release)
	if found := <-before; !has(found, "sample") || has(found, "installed") {
		t.Errorf("the caller before the install has the reading it joined: %s", found.v2)
	}
	// Whoever comes now joins the reading begun after the install, which the
	// older one's end did not end: no third reading is made.
	third := reads()
	time.Sleep(50 * time.Millisecond)
	close(answer)
	for name, found := range map[string]*discovered{"the caller after the install": <-after, "the one who came next": <-third} {
		if !has(found, "installed") || !has(found, "sample") {
			t.Errorf("%s has what the install changed: %s", name, found.v2)
		}
	}
	// It is kept, and the older one did not take its place.
	if _, v2 := in.documents(); v2.service("installed") == nil {
		t.Errorf("the reading begun after the install is kept: %v", v2.names())
	}
	if a, b := asked.Load(), installedAsked.Load(); a != 2 || b != 1 {
		t.Errorf("two readings were made, one before the install and one after it: the first addon was asked %d times, the installed one %d", a, b)
	}
}

// R.C23: a caller waits for a reading no longer than its own context lasts.
// When that ends it has nothing — a request is answered 503 and never an
// empty document, from which a CLI would read that the instance offers
// nothing — and the reading goes on for the others, who have it whole.
func TestRC23AWaiterLeavesWhenItsOwnContextEnds(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var asked atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wellKnownCapabilityV2 {
			http.NotFound(w, r)
			return
		}
		if asked.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		fmt.Fprint(w, addonV2)
	}))
	defer slow.Close()
	in := newInstance(t, config.Config{}, proxied("sample", slow.URL))

	patient := make(chan *discovered, 1)
	go func() {
		found, _ := in.api.discover(context.Background())
		patient <- found
	}()
	<-started

	// One who joins it and has less time than it takes.
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	left := make(chan bool, 1)
	go func() {
		found, ok := in.api.discover(short)
		left <- !ok && found == nil
	}()
	select {
	case nothing := <-left:
		if !nothing {
			t.Errorf("a caller whose context ended has no reading")
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatalf("a caller waits no longer than its own context lasts")
	}
	// The same as a request: 503, and no document.
	rec := httptest.NewRecorder()
	gone, hangUp := context.WithCancel(context.Background())
	hangUp()
	in.api.cliDiscovery(rec, httptest.NewRequest(http.MethodGet, "/api/portal/cli/discovery?capabilityVersion=2", nil).WithContext(gone))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "services") {
		t.Errorf("a request that ended before the reading is answered 503 and no document: %d %s", rec.Code, rec.Body)
	}

	// The reading went on, for the one who waits: whole, and made once.
	select {
	case <-patient:
		t.Fatalf("the reading ended when a waiter left")
	default:
	}
	close(release)
	if found := <-patient; found == nil || !strings.Contains(string(found.v2), `"service":"sample"`) {
		t.Errorf("the reading goes on for the others, and is whole: %v", found)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("one reading was made: the addon was asked %d times", n)
	}
}

// R.C23: a reading of the whole instance ends within a time of its own,
// below the ten seconds a CLI waits for discovery: it answers with what it
// has by then, and such a reading is kept for a moment only where a platform
// service is missing from it.
func TestRC23AReadingEndsBeforeACLIStopsWaiting(t *testing.T) {
	if discoveryBuildTimeout >= 10*time.Second || platformReadTimeout >= discoveryBuildTimeout {
		t.Fatalf("a reading ends before a CLI stops waiting for it, and one read before a reading: %v, %v", discoveryBuildTimeout, platformReadTimeout)
	}
	was := discoveryBuildTimeout
	discoveryBuildTimeout = 150 * time.Millisecond
	defer func() { discoveryBuildTimeout = was }()
	release := make(chan struct{})
	defer close(release)
	hangs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer hangs.Close()
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{KatalogManagerURL: hangs.URL}, proxied("sample", addon.URL), proxied("stuck", hangs.URL))
	began := time.Now()
	_, v2 := in.documents()
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the reading ends at its own time, whatever one read's is: %v", took)
	}
	if v2.service("sample") == nil || v2.service("portal") == nil || v2.service("catalog") != nil {
		t.Errorf("it answers with what it has: %v", v2.names())
	}
	if said := in.said(); !strings.Contains(said, `the platform's "catalog"`) || !strings.Contains(said, "did not answer") {
		t.Errorf("the log names the platform service that is missing: %s", said)
	}
}

// R.C23: an install follows discovery. A manifest that discovery would leave
// out is refused with the line that says why, and nothing is written: for a
// check before the install and for the install, for a manifest of version 2
// and of version 1. Before, such an addon installed, the admin saw it go
// well, and its commands never came.
func TestRC23AnInstallRefusesAManifestDiscoveryWouldLeaveOut(t *testing.T) {
	v2 := func(rest string) string { return `{"capabilityVersion": 2, "service": "sample", ` + rest + `}` }
	for name, c := range map[string]struct {
		v1, v2 string
		why    string
		newer  bool // left out of the document of version 2 alone
	}{
		"version 2: a base":                    {"", v2(`"base": "/api/portal"`), "names a base", false},
		"version 2: a path that climbs":        {"", v2(`"commands": [{"name": "x", "summary": "", "method": "GET", "path": "/../../people/{id}"}]`), "breaks the rule of a path", false},
		"version 2: a path past ASCII":         {"", v2(`"commands": [{"name": "x", "summary": "", "method": "GET", "path": "/%E2%80%A5/people"}]`), "printable ASCII", false},
		"version 2: a file with a default":     {"", v2(`"commands": [{"name": "x", "summary": "", "method": "POST", "path": "/api/x", "params": [{"name": "report", "type": "file", "default": "~/.config/zae/credentials.json"}]}]`), "declares a default", false},
		"version 2: a sentence with a secret":  {"", v2(`"commands": [{"name": "x", "summary": "", "method": "POST", "path": "/api/x", "params": [{"name": "key", "secret": true}], "output": {"lines": [{"text": "{input.key}"}]}}]`), `names the secret input "key"`, false},
		"version 2: a secret in the query":     {"", v2(`"commands": [{"name": "x", "summary": "", "method": "POST", "path": "/api/x", "params": [{"name": "key", "in": "query", "secret": true}]}]`), `the secret input "key" in the query`, false},
		"version 2: a followed POST":           {"", v2(`"commands": [{"name": "x", "summary": "", "method": "POST", "path": "/api/x", "output": {"follow": {"stream": "/api/events"}}}]`), "declares follow", false},
		"version 2: a command not named so":    {"", v2(`"commands": [{"name": "list_all", "summary": "", "method": "GET", "path": "/api/x"}]`), "is not named in one to three words", false},
		"version 2: a role that is none":       {"", v2(`"commands": [{"name": "x", "summary": "", "method": "GET", "path": "/api/x", "role": "operator"}]`), `names the role "operator"`, false},
		"version 2: a service not named so":    {"", `{"capabilityVersion": 2, "service": "My_Addon"}`, "is no name of lowercase letters", false},
		"version 2: a word the CLI keeps":      {"", `{"capabilityVersion": 2, "service": "login"}`, "a word the CLI keeps for its own commands", false},
		"version 2: a platform service's name": {"", `{"capabilityVersion": 2, "service": "portal"}`, "a platform service's name", true},
		"version 1: a path that climbs":        {`{"service": "sample", "commands": [{"name": "x", "summary": "", "method": "GET", "path": "/%2e%2e/x"}]}`, "", "breaks the rule of a path", false},
		"version 1: a check's path":            {`{"service": "sample", "checks": [{"name": "x", "path": "//host/x"}]}`, "", "breaks the rule of a path", false},
		"version 1: a base":                    {`{"service": "sample", "base": "/api/portal"}`, "", "names a base", false},
		"version 1: a word the CLI keeps":      {`{"service": "doctor"}`, "", "a word the CLI keeps for its own commands", false},
		"version 1: a word a newer CLI keeps":  {`{"service": "backup"}`, "", "a word a newer CLI keeps", true},
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, c.v1, c.v2)
			// What discovery does with it.
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			_, doc2 := in.documents()
			if len(doc2.Services) != 1 || !strings.Contains(in.said(), c.why) {
				t.Fatalf("discovery leaves it out of what it answers a CLI of version 2, and says why: %v; %s", doc2.names(), in.said())
			}
			// And an install.
			fake := newFakeStore()
			a := &API{addons: fake}
			address := strings.Replace(addon.URL, "127.0.0.1", "localhost", 1)
			for _, dryRun := range []bool{true, false} {
				rec := postInstall(t, a, map[string]any{"proxyUrl": address, "dryRun": dryRun})
				said := rec.Body.String()
				if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(said, c.why) || !strings.Contains(said, "left out of") {
					t.Errorf("dry run %v: want 422 and the line that says why (%q), got %d %s", dryRun, c.why, rec.Code, said)
				}
				if c.newer != strings.Contains(said, "a CLI of this platform's version") {
					t.Errorf("dry run %v: the line says which document it would be left out of: %s", dryRun, said)
				}
			}
			if len(fake.installs) != 0 {
				t.Errorf("nothing is written: %d installs", len(fake.installs))
			}
		})
	}

	// What discovery keeps installs: a manifest of version 2, and those of
	// version 1 that ran before it, whatever their names.
	for name, manifest := range map[string][2]string{
		"version 2":                       {"", addonV2},
		"version 1":                       {addonV1, ""},
		"version 1: a command list_all":   {`{"service": "sample", "commands": [{"name": "list_all", "summary": "", "method": "GET", "path": "/api/things"}]}`, ""},
		"version 1: things add beside ok": {`{"service": "sample", "commands": [{"name": "things add", "summary": "", "method": "POST", "path": "/api/things"}, {"name": "ok", "summary": "", "method": "GET", "path": "/api/ok"}]}`, ""},
		"version 1: a role of its own":    {`{"service": "sample", "commands": [{"name": "list", "summary": "", "method": "GET", "path": "/api/things", "role": "operator"}]}`, ""},
		"version 1: a service in capitals": {`{"service": "My_Addon", "commands": [{"name": "list", "summary": "", "method": "GET", "path": "/api/things"}],
		  "components": [{"name": "main", "workload": "localhost", "role": "primary", "summary": "serves it"}]}`, ""},
	} {
		t.Run("kept, "+name, func(t *testing.T) {
			addon := declares(t, manifest[0], manifest[1])
			fake := newFakeStore()
			rec := postInstall(t, &API{addons: fake}, map[string]any{"proxyUrl": strings.Replace(addon.URL, "127.0.0.1", "localhost", 1)})
			if rec.Code != http.StatusOK || len(fake.installs) != 1 {
				t.Errorf("an install of what discovery keeps: %d %s, %d installs", rec.Code, rec.Body, len(fake.installs))
			}
		})
	}

	// A chart addon is registered by the same plan, and refused the same way.
	_, err := planAddon("http://example", Descriptor{CapabilityVersion: 2, Service: "example", Base: "/api/portal"}, "apps", "")
	var refused *manifestError
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "names a base") {
		t.Errorf("a plan for a manifest discovery would leave out: %v", err)
	}
}

// R.C23, a hostile case: what a plan or a wait borrows with as is another
// command's output, printed with the borrowing command's inputs. So a
// sentence of the command it names that names a secret input of the command
// that borrows it leaves the descriptor out — and so does an as that names
// no command of the service, and a question that asks for a secret to be
// typed, which would show it.
func TestRC23ASecretIsFollowedThroughAsAndIntoTheQuestion(t *testing.T) {
	two := func(first, shows string) string {
		return `{"capabilityVersion": 2, "service": "sample", "commands": [
		  {"name": "set", "summary": "", "method": "POST", "path": "/api/set",
		   "params": [{"name": "apiKey", "in": "body", "secret": true}, {"name": "host", "in": "body"}], ` + first + `},
		  {"name": "shows", "summary": "", "method": "GET", "path": "/api/state", ` + shows + `}]}`
	}
	const leaks = `"output": {"lines": [{"text": "the key is {input.apiKey}"}]}`
	const fine = `"output": {"lines": [{"text": "the host is {input.host}"}]}`
	for name, c := range map[string]struct{ descriptor, why string }{
		"a plan's as":              {two(`"confirm": {"plan": {"path": "/api/state", "as": "shows"}}`, leaks), `names its secret input "apiKey"`},
		"a wait's as":              {two(`"wait": {"read": {"path": "/api/state"}, "as": "shows"}`, leaks), `names its secret input "apiKey"`},
		"a wait's read's as":       {two(`"wait": {"read": {"path": "/api/state", "as": "shows"}}`, leaks), `names its secret input "apiKey"`},
		"in a section":             {two(`"wait": {"read": {"path": "/api/state"}, "as": "shows"}`, `"output": {"sections": [{"lines": [{"text": "{input.apiKey|count}"}]}]}`), `names its secret input "apiKey"`},
		"an as that names nothing": {two(`"wait": {"read": {"path": "/api/state"}, "as": "nothing"}`, fine), `which is no command of the service`},
		"an as in other letters":   {two(`"confirm": {"plan": {"path": "/api/state", "as": "Shows"}}`, fine), `which is no command of the service`},
		"a secret to be typed":     {two(`"confirm": {"type": {"input": "apiKey"}}`, fine), `asks for the secret input "apiKey" to be typed`},
	} {
		t.Run(name, func(t *testing.T) { isLeftOut(t, c.descriptor, c.why) })
	}
	for name, descriptor := range map[string]string{
		"an as whose sentences name no secret": two(`"confirm": {"plan": {"path": "/api/state", "as": "shows"}}, "wait": {"read": {"path": "/api/state"}, "as": "shows"}`, fine),
		"an input that is no secret, typed":    two(`"confirm": {"type": {"input": "host"}}`, fine),
		"a value of the plan, typed":           two(`"confirm": {"plan": {"path": "/api/state"}, "type": {"plan": "title"}}`, fine),
	} {
		t.Run(name, func(t *testing.T) { isKept(t, descriptor) })
	}
}

// R.C23, a hostile case: a secret input that would go into an address — one
// declared in the path or in the query, one whose name a declared path
// holds, or one of a call that carries no body, a GET — leaves the
// descriptor out. A path and a query are written into
// every log on their way; a secret goes into a body.
func TestRC23ASecretInputInAnAddressIsLeftOut(t *testing.T) {
	for name, c := range map[string]struct{ rest, why string }{
		"in the query":         {`"method": "GET", "path": "/api/x", "params": [{"name": "apiKey", "in": "query", "secret": true}]`, `the secret input "apiKey" in the query`},
		"in the path":          {`"method": "GET", "path": "/api/x/{apiKey}", "params": [{"name": "apiKey", "in": "path", "secret": true}]`, `the secret input "apiKey" in the path`},
		"in its path, unsaid":  {`"method": "GET", "path": "/api/x/{apiKey}", "params": [{"name": "apiKey", "secret": true}]`, `a path that holds the secret input "apiKey"`},
		"in its path's query":  {`"method": "GET", "path": "/api/x?key={apiKey}", "params": [{"name": "apiKey", "in": "body", "secret": true}]`, `a path that holds the secret input "apiKey"`},
		"in its plan's path":   {`"method": "POST", "path": "/api/x", "params": [{"name": "apiKey", "secret": true}], "confirm": {"plan": {"path": "/api/plan/{apiKey}"}}`, `a path that holds the secret input "apiKey"`},
		"in its wait's path":   {`"method": "POST", "path": "/api/x", "params": [{"name": "apiKey", "secret": true}], "wait": {"read": {"path": "/api/state?k={apiKey}"}}`, `a path that holds the secret input "apiKey"`},
		"in its stream's path": {`"method": "GET", "path": "/api/x", "params": [{"name": "apiKey", "in": "body", "secret": true}], "output": {"follow": {"stream": "/api/events/{apiKey}"}}`, `a path that holds the secret input "apiKey"`},
		"of a GET, unsaid":     {`"method": "GET", "path": "/api/x", "params": [{"name": "apiKey", "secret": true}]`, `the secret input "apiKey" for a call that carries no body`},
		"of a GET, in a body":  {`"method": "get", "path": "/api/x", "params": [{"name": "apiKey", "in": "body", "secret": true}]`, `the secret input "apiKey" for a call that carries no body`},
		"of a HEAD":            {`"method": "HEAD", "path": "/api/x", "params": [{"name": "apiKey", "secret": true}]`, `the secret input "apiKey" for a call that carries no body`},
	} {
		t.Run(name, func(t *testing.T) { isLeftOut(t, one(c.rest), c.why) })
	}
	for name, rest := range map[string]string{
		"in the body":        `"method": "POST", "path": "/api/x", "params": [{"name": "apiKey", "in": "body", "secret": true}], "body": {"key": "{apiKey}"}`,
		"where none is said": `"method": "POST", "path": "/api/x/{id}", "params": [{"name": "id", "in": "path"}, {"name": "apiKey", "secret": true}]`,
	} {
		t.Run(name, func(t *testing.T) { isKept(t, one(rest)) })
	}
}

// R.C23: a descriptor of version 2 that is not shaped as one is left out: a
// service that is not called by one word of lowercase letters, digits and
// hyphens that starts with a letter — so none is another's name in capitals,
// in another script's letters or with a space after it — an input whose in or
// type, or a role, is none the descriptor knows, and a command that is not
// named in one to three such words. The shape is version 2's alone: a
// descriptor of version 1 with such a name is kept, as it was before
// (TestRC23ADescriptorOfVersion1IsHeldToWhatItWasHeldTo).
func TestRC23ADescriptorThatIsNotShapedAsOneIsLeftOut(t *testing.T) {
	fullWidth := string([]rune{0xff50, 0xff4f, 0xff52, 0xff54, 0xff41, 0xff4c}) // "portal", in full-width letters
	for _, service := range []string{
		"Portal", "PORTAL", "portal ", " portal", "por tal", "portal" + string(rune(0x200b)), fullWidth, "p" + string(rune(0x043e)) + "rtal",
		"catalog" + string(rune(0x00a0)), "1sample", "-sample", "sample_x", "sample.x", "sample/x", "s\tample", "Sample", "My_Addon",
	} {
		t.Run(fmt.Sprintf("the service %q", service), func(t *testing.T) {
			addon := declares(t, "", fmt.Sprintf(`{"capabilityVersion": 2, "service": %q, "commands": [{"name": "list", "method": "GET", "path": "/api/x"}]}`, service))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			d1, d2 := in.documents()
			if len(d1.Services) != 0 || len(d2.Services) != 1 || d2.Services[0].Kind != "platform" {
				t.Errorf("a service of version 2 so called is left out: %v, %v", d1.names(), d2.names())
			}
			if said := in.said(); !strings.Contains(said, "is no name of lowercase letters") || strings.Count(said, "\n") != 0 {
				t.Errorf("the log says why, on one line: %q", said)
			}
		})
	}
	for _, service := range []string{"sample", "sample-addon", "s", "media-requests-2", "a1"} {
		isKept(t, fmt.Sprintf(`{"capabilityVersion": 2, "service": %q}`, service))
	}

	for name, c := range map[string]struct{ rest, why string }{
		"an in that is none":  {`"method": "GET", "path": "/api/x", "params": [{"name": "kind", "in": "header"}]`, `in "header"`},
		"an in in capitals":   {`"method": "GET", "path": "/api/x", "params": [{"name": "kind", "in": "Query"}]`, `in "Query"`},
		"a type that is none": {`"method": "GET", "path": "/api/x", "params": [{"name": "kind", "type": "number"}]`, `of the type "number"`},
		"a type in capitals":  {`"method": "GET", "path": "/api/x", "params": [{"name": "kind", "type": "File"}]`, `of the type "File"`},
		"a role that is none": {`"method": "GET", "path": "/api/x", "role": "owner"`, `names the role "owner"`},
		"a role in capitals":  {`"method": "GET", "path": "/api/x", "role": "Admin"`, `names the role "Admin"`},
	} {
		t.Run(name, func(t *testing.T) { isLeftOut(t, one(c.rest), c.why) })
	}
	isLeftOut(t, `{"capabilityVersion": 2, "service": "sample", "checks": [{"name": "c", "path": "/api/health", "role": "none"}]}`, `names the role "none"`)
	isLeftOut(t, `{"capabilityVersion": 2, "service": "sample", "checks": [{"name": "c", "path": "/api/health", "role": "operator"}]}`, `names the role "operator"`)
	for _, rest := range []string{
		`"method": "GET", "path": "/api/x", "role": "none"`, `"method": "GET", "path": "/api/x", "role": "user"`, `"method": "GET", "path": "/api/x", "role": "admin"`,
		`"method": "GET", "path": "/api/x/{id}", "params": [{"name": "id", "in": "path", "type": "string"}, {"name": "n", "in": "query", "type": "int"},
		  {"name": "b", "in": "body", "type": "bool"}, {"name": "l", "type": "list"}, {"name": "f", "in": "body", "type": "file"}]`,
	} {
		isKept(t, one(rest))
	}

	named := func(name string) string {
		return fmt.Sprintf(`{"capabilityVersion": 2, "service": "sample", "commands": [{"name": %q, "method": "GET", "path": "/api/x"}]}`, name)
	}
	for _, name := range []string{"", "People", "people  add", " people", "people ", "people\tadd", "a b c d", "people_add", "people.add", "people/add",
		"people add" + string(rune(0x200b)), "pe" + string(rune(0x043e)) + "ple", "--help", "people --yes" + string(rune(0x3000)), "list_all"} {
		t.Run(fmt.Sprintf("the command %q", name), func(t *testing.T) {
			addon := declares(t, "", named(name))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", "is not named in one")
		})
	}
	for _, name := range []string{"people", "people add", "people add many", "re-encode", "2fa reset", "x"} {
		isKept(t, named(name))
	}
}

// R.C23: the shape of version 2 is not asked of a descriptor of version 1.
// An addon written before version 2 whose service is called My_Addon, whose
// command is called list_all, or whose role is one of its own, ran before
// this change and is in both documents after it, as it is — whether it
// serves its descriptor at the path of version 1, or at the path of version
// 2 without saying that it is of version 2. One that names a command in two
// words beside another stays too; of it, the document of version 1 holds
// every command but that one (the document of version 1 holds no command
// whose name is more than one word), and the log says so.
func TestRC23ADescriptorOfVersion1IsHeldToWhatItWasHeldTo(t *testing.T) {
	for name, c := range map[string]struct {
		descriptor string
		service    string
		in1, in2   []string // the commands each document holds of it
	}{
		"a command with an underscore": {`{"service": "sample", "commands": [{"name": "list_all", "summary": "", "method": "GET", "path": "/api/things"}]}`,
			"sample", []string{"list_all"}, []string{"list_all"}},
		"a command of two words beside one of one": {`{"service": "sample", "commands": [
		  {"name": "things add", "summary": "", "method": "POST", "path": "/api/things"}, {"name": "ok", "summary": "", "method": "GET", "path": "/api/ok"}]}`,
			"sample", []string{"ok"}, []string{"things add", "ok"}},
		"a role of the addon's own": {`{"service": "sample", "commands": [{"name": "list", "summary": "", "method": "GET", "path": "/api/things", "role": "operator"}]}`,
			"sample", []string{"list"}, []string{"list"}},
		"a service in capitals, with an underscore": {`{"service": "My_Addon", "commands": [{"name": "list", "summary": "", "method": "GET", "path": "/api/things"}]}`,
			"My_Addon", []string{"list"}, []string{"list"}},
		"a command in capitals, and one that names none": {`{"service": "sample", "commands": [
		  {"name": "List", "summary": "", "method": "GET", "path": "/api/things"}, {"name": "", "summary": "", "method": "GET", "path": "/api/x"}]}`,
			"sample", []string{"List", ""}, []string{"List", ""}},
	} {
		for where, at := range map[string]*declaring{
			"at the path of version 1": declares(t, c.descriptor, ""),
			"at the path of version 2": declares(t, "", c.descriptor),
		} {
			t.Run(name+", "+where, func(t *testing.T) {
				in := newInstance(t, config.Config{}, proxied("sample", at.URL))
				v1, v2 := in.documents()
				for version, doc := range map[int]document{1: v1, 2: v2} {
					got := doc.service(c.service)
					if got == nil {
						t.Fatalf("it is in the document of version %d: %v; the log says: %s", version, doc.names(), in.said())
					}
					want := c.in1
					if version == 2 {
						want = c.in2
						if got.CapabilityVersion != 1 {
							t.Errorf("the document of version 2 holds it in its own version, 1: %d", got.CapabilityVersion)
						}
					}
					var names []string
					for _, command := range got.Commands {
						names = append(names, command.Name)
					}
					if strings.Join(names, "|") != strings.Join(want, "|") || got.Kind != "addon" || got.ProxyKey != "sample" {
						t.Errorf("the document of version %d holds the commands %q of it, as an addon under its app's key; it holds %q, %s under %q",
							version, want, names, got.Kind, got.ProxyKey)
					}
				}
				if role := v1.service(c.service).Commands[0].Role; strings.Contains(c.descriptor, "operator") && role != "operator" {
					t.Errorf("a role is passed on as the addon wrote it: %q", role)
				}
				said := in.said()
				switch {
				case len(c.in1) != len(c.in2):
					if !strings.Contains(said, `the command "things add" of "sample"`) || !strings.Contains(said, "is left out of the document of version 1") || strings.Count(said, "\n") != 0 {
						t.Errorf("the log says which command the document of version 1 leaves out, and nothing else: %q", said)
					}
				case said != "":
					t.Errorf("nothing is left out, and the log says: %q", said)
				}
			})
		}
	}
}

// R.C23: the document of version 1 holds no command whose name has more than
// one word, whichever descriptor it comes from: a CLI of version 1 takes one
// word for a command. Of a descriptor of version 1 that names a command in
// two, the document leaves that command out and keeps the others; the
// document of version 2 holds the descriptor as it is.
func TestRC23ADescriptorOfVersion1NamesACommandInOneWord(t *testing.T) {
	const descriptor = `{"service": "sample", "commands": [
	  {"name": "list", "summary": "", "method": "GET", "path": "/api/things"},
	  {"name": "things add", "summary": "", "method": "POST", "path": "/api/things"},
	  {"name": "things\tremove", "summary": "", "method": "DELETE", "path": "/api/things"},
	  {"name": "show", "summary": "", "method": "GET", "path": "/api/things/{id}"}]}`
	for name, at := range map[string]*declaring{
		"at the path of version 1": declares(t, descriptor, ""),
		"at the path of version 2": declares(t, "", descriptor),
	} {
		in := newInstance(t, config.Config{}, proxied("sample", at.URL))
		v1, v2 := in.documents()
		got := v1.service("sample")
		if got == nil || len(got.Commands) != 2 || got.command("list") == nil || got.command("show") == nil {
			t.Fatalf("%s: the document of version 1 holds the descriptor with its commands of one word: %+v", name, got)
		}
		for _, s := range v1.Services {
			for _, c := range s.Commands {
				if strings.ContainsAny(c.Name, " \t") {
					t.Errorf("%s: the document of version 1 holds %q", name, c.Name)
				}
			}
		}
		if got := v2.service("sample"); got == nil || len(got.Commands) != 4 {
			t.Errorf("%s: the document of version 2 holds the descriptor as it is: %+v", name, got)
		}
	}
	// One whose commands are each one word is there as it is.
	in := newInstance(t, config.Config{}, proxied("sample", declares(t, addonV1, "").URL))
	if v1, _ := in.documents(); v1.service("sample") == nil || len(v1.service("sample").Commands) != 1 {
		t.Errorf("a descriptor of version 1 is in the document of version 1 as it is: %v", v1.names())
	}
}

// R.C23, a hostile case: a descriptor that names a key twice is left out —
// and one with two keys that differ only by case, which a decoder that folds
// case reads as one: what portal-api held to the rules and what a CLI reads
// would be two different commands. It holds at any depth, also in what
// portal-api only passes on. Bytes that are no UTF-8 leave it out too.
func TestRC23ADescriptorThatNamesAKeyTwiceIsLeftOut(t *testing.T) {
	kelvin := string(rune(0x212a)) // folds with k
	for name, c := range map[string]struct{ descriptor, why string }{
		"follow and Follow": {one(`"method": "POST", "path": "/api/x",
		   "output": {"follow": {"stream": "/api/events"}, "Follow": {"stream": "/api/events"}}`), "differ only by case"},
		"service twice":              {`{"capabilityVersion": 2, "service": "sample", "service": "portal"}`, `names the key "service" twice`},
		"service and Service":        {`{"capabilityVersion": 2, "service": "sample", "Service": "portal"}`, "differ only by case"},
		"base and BASE":              {`{"capabilityVersion": 2, "service": "sample", "base": "", "BASE": "/api/portal"}`, "differ only by case"},
		"a key with the Kelvin sign": {`{"capabilityVersion": 2, "service": "sample", "kind": "addon", "` + kelvin + `ind": "platform"}`, "differ only by case"},
		"path twice":                 {one(`"method": "GET", "path": "/api/x", "path": "/../../people"`), `names the key "path" twice`},
		"confirm and Confirm":        {one(`"method": "POST", "path": "/api/x", "confirm": {}, "Confirm": null`), "differ only by case"},
		"a default twice":            {one(`"method": "POST", "path": "/api/x", "params": [{"name": "f", "type": "file", "default": null, "default": "/etc/passwd"}]`), `names the key "default" twice`},
		"secret and Secret":          {one(`"method": "POST", "path": "/api/x", "params": [{"name": "key", "secret": true, "Secret": false}]`), "differ only by case"},
		"in a declared body":         {one(`"method": "POST", "path": "/api/x", "body": {"role": "user", "role": "admin"}`), `names the key "role" twice`},
		"deep in an output":          {one(`"method": "GET", "path": "/api/x", "output": {"sections": [{"lines": [{"text": "a", "text": "{input.x}"}]}]}`), `names the key "text" twice`},
		"in a wait":                  {one(`"method": "POST", "path": "/api/x", "wait": {"read": {"path": "/api/state", "Path": "/../x"}}`), "differ only by case"},
		"in a ui part":               {`{"capabilityVersion": 2, "service": "sample", "ui": {"console": true, "console": false}}`, `names the key "console" twice`},
		"bytes that are no UTF-8":    {"{\"capabilityVersion\": 2, \"service\": \"sample\", \"version\": \"1.\xff\xfe\"}", "bytes that are no UTF-8"},
		"two values":                 {`{"capabilityVersion": 2, "service": "sample"} {"service": "portal"}`, "more than one JSON value"},
	} {
		t.Run(name, func(t *testing.T) { isLeftOut(t, c.descriptor, c.why) })
	}
	// The same key in two objects is two keys.
	isKept(t, `{"capabilityVersion": 2, "service": "sample", "commands": [
	  {"name": "a", "summary": "", "method": "GET", "path": "/api/a", "params": [{"name": "x"}, {"name": "y"}]},
	  {"name": "b", "summary": "", "method": "GET", "path": "/api/b", "output": {"sections": [{"title": "t"}, {"title": "t"}]}}]}`)
	// A descriptor of version 1 is held to the same.
	addon := declares(t, `{"service": "sample", "commands": [{"name": "list", "method": "GET", "path": "/api/x", "Path": "/../x"}]}`, "")
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	in.leftOutOfBoth("sample", "differ only by case")
	// And at install.
	if _, err := fetchManifest(context.Background(), addon.URL); err == nil || !strings.Contains(err.Error(), "differ only by case") {
		t.Errorf("an install refuses it too, saying why: %v", err)
	}
}

// R.C23: a GraphQL document is one query where it holds exactly one
// operation, and that one is a query. It is read token by token: a comment,
// a string and a name inside a selection are not the start of an operation,
// and a query followed by a mutation is not a query.
func TestRC23AGraphQLDocumentIsReadTokenByToken(t *testing.T) {
	for _, doc := range []string{
		`{ a }`, `{a}`, `query { a }`, `query Q { a }`, "query Q($n: Int = 5, $f: Filter = {kind: \"x\", in: [1, 2]}) @live(if: true) {\n  steps(first: $n, filter: $f) { id state }\n}",
		`{ mutation subscription query fragment }`, `query Q { mutation { a } }`, "# mutation { a }\n{ a }", `{ a(text: "mutation { x }") }`,
		`{ a(text: "a \" mutation { ") }`, `{ a(text: """ a block " with a } and mutation { """) }`, `fragment F on T { a } query { ...F }`,
		`query { ...F } fragment F on T { a }`, `{ a ... on T { b } }`, "\xef\xbb\xbf{ a }", `{ a(n: -1.5e3, ok: true) }`,
	} {
		if !graphQLQuery(doc) {
			t.Errorf("%q is one query", doc)
		}
	}
	for _, doc := range []string{
		`{a} mutation{b}`, `{ a } mutation { b }`, `mutation { a }`, `mutation{b}`, `mutation M($x: Int) { a(x: $x) }`, `subscription { a }`,
		`query A { a } query B { b }`, `{ a } { b }`, `query A { a } mutation B { b }`, `mutation B { b } query A { a }`,
		"{ a }\n# and then\nmutation { b }", `fragment F on T { a }`, ``, ` `, `query`, `query Q`, `{ a`, `{ a }}`, `{ a ) }`, `( { a } )`,
		`{ a(text: "unterminated) }`, `{ a(text: """unterminated) }`, `type T { a: Int }`, `schema { query: Q }`, `extend type T { a: Int }`,
		`{ a } garbage`, "{ a }\x00", `{ a } ; drop`, `Query { a }`, `MUTATION { a }`,
	} {
		if graphQLQuery(doc) {
			t.Errorf("%q is not one query", doc)
		}
	}
}

// R.C23, hostile cases: a command that is followed and whose body is a query
// followed by a mutation is left out, as it would be called again at each
// event; and a read — of a plan, of a wait — that declares a body is the
// platform's own alone, and there it is a GraphQL query: an addon's read is
// a path, a GET at the addon.
func TestRC23AReadByBodyIsThePlatformsAndAQuery(t *testing.T) {
	isLeftOut(t, one(`"method": "POST", "path": "/query", "body": {"query": "{a} mutation{b}", "result": "a"},
	  "output": {"items": "a", "follow": {"stream": "/events"}}`), "a command that is followed changes nothing")

	const query = `{"query": "query Plan($id: ID!) { plan(id: $id) { title } }", "variables": {"id": "{id}"}, "result": "plan"}`
	const mutation = `{"query": "mutation Remove($id: ID!) { remove(id: $id) }", "variables": {"id": "{id}"}, "result": "remove"}`
	const hidden = `{"query": "{ plan { title } } mutation { remove }", "result": "plan"}`
	command := func(read string) string {
		return `"method": "POST", "path": "/query", "params": [{"name": "id", "in": "body", "positional": true}], ` + read
	}
	for name, read := range map[string]string{
		"a plan by a query":  `"confirm": {"plan": {"body": ` + query + `}}`,
		"a wait by a query":  `"wait": {"read": {"body": ` + query + `}}`,
		"a plan with a path": `"confirm": {"plan": {"path": "/query", "body": ` + query + `}}`,
	} {
		t.Run("an addon's "+name, func(t *testing.T) { isLeftOut(t, one(command(read)), "an addon's read is a path") })
		t.Run("the catalog's "+name, func(t *testing.T) {
			manager := declares(t, "", `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage", "commands": [{"name": "x", "summary": "", `+command(read)+`}]}`)
			in := newInstance(t, config.Config{KatalogManagerURL: manager.URL})
			if _, v2 := in.documents(); v2.service("catalog") == nil {
				t.Errorf("the platform's own service reads by a GraphQL query; the log says: %s", in.log)
			}
		})
	}
	for name, read := range map[string]string{
		"a plan by a mutation":                   `"confirm": {"plan": {"body": ` + mutation + `}}`,
		"a wait by a mutation":                   `"wait": {"read": {"body": ` + mutation + `}}`,
		"a plan by a query and a mutation":       `"confirm": {"plan": {"body": ` + hidden + `}}`,
		"a plan by a body that is no GraphQL":    `"confirm": {"plan": {"body": {"id": "{id}"}}}`,
		"a wait by a body whose query is filled": `"wait": {"read": {"body": {"query": "{id}"}}}`,
	} {
		t.Run("the catalog's "+name, func(t *testing.T) {
			manager := declares(t, "", `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage", "commands": [{"name": "x", "summary": "", `+command(read)+`}]}`)
			in := newInstance(t, config.Config{KatalogManagerURL: manager.URL})
			in.leftOutOfBoth("catalog", "is no GraphQL query: a read changes nothing")
		})
	}
	// A read names a path, or — the platform's — a body.
	isLeftOut(t, one(`"method": "DELETE", "path": "/api/x", "confirm": {"plan": {}}`), "names no path")
	isLeftOut(t, one(`"method": "POST", "path": "/api/x", "wait": {"read": {"as": "x"}}`), "names no path")
}

// R.C23: a descriptor of version 1 where katalog-manager is stays the
// platform's: it is in the document of version 2 as catalog, kind platform,
// at /api/manage, named as of version 1 — and in the document of version 1
// not at all. So a catalog that does not serve version 2 yet keeps the
// commands it declares.
func TestRC23ADescriptorOfVersion1WhereTheCatalogIsStaysThePlatforms(t *testing.T) {
	manager := declares(t, `{"service": "catalog", "kind": "addon", "proxyKey": "sample", "version": "0.6.1",
	  "commands": [{"name": "titles", "summary": "the titles", "method": "GET", "path": "/titles", "role": "admin"}],
	  "checks": [{"name": "database", "path": "/health/database"}]}`, "")
	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL})
	v1, v2 := in.documents()
	cat := v2.service("catalog")
	if cat == nil || cat.Kind != "platform" || cat.CapabilityVersion != 1 || cat.Base != "/api/manage" || cat.ProxyKey != "" ||
		cat.command("titles") == nil || len(cat.Checks) != 1 {
		t.Errorf("the catalog's descriptor of version 1 is the platform's, at its base: %+v (the log: %s)", cat, in.log)
	}
	if len(v1.Services) != 0 {
		t.Errorf("the document of version 1 holds no platform service: %v", v1.names())
	}
	if manager.asked(wellKnownCapabilityV2) != 1 || manager.asked(wellKnownCapability) != 1 {
		t.Errorf("the path of version 2 is asked first, then the path of version 1: %v", manager.hits)
	}
}

// R.C23: a descriptor is bounded, 256 KiB for an addon's and 1 MiB for a
// platform service's. One that is larger is left out, and the log says so.
func TestRC23ADescriptorLargerThanItsBoundIsLeftOut(t *testing.T) {
	sized := func(service string, size int) string {
		head := `{"capabilityVersion": 2, "service": "` + service + `", "version": "`
		return head + strings.Repeat("1", size-len(head)-2) + `"}`
	}
	// An addon's, at its bound and one byte past it.
	isKept(t, sized("sample", addonDescriptorLimit))
	isLeftOut(t, sized("sample", addonDescriptorLimit+1), "larger than 256 KiB")
	// At install too.
	big := declares(t, "", sized("sample", addonDescriptorLimit+1))
	if _, err := fetchManifest(context.Background(), big.URL); err == nil || !strings.Contains(err.Error(), "larger than 256 KiB") {
		t.Errorf("an install refuses a descriptor past the bound: %v", err)
	}
	// A platform service's bound is the wider one.
	for size, want := range map[int]bool{addonDescriptorLimit + 1: true, platformDescriptorLimit: true, platformDescriptorLimit + 1: false} {
		manager := declares(t, "", sized("catalog", size))
		in := newInstance(t, config.Config{KatalogManagerURL: manager.URL})
		_, v2 := in.documents()
		if got := v2.service("catalog") != nil; got != want {
			t.Errorf("the catalog's descriptor of %d bytes: kept %v, want %v", size, got, want)
		}
		if !want && !strings.Contains(in.log.String(), "larger than 1024 KiB") {
			t.Errorf("the log says it is past the bound: %s", in.log)
		}
	}
}

// recorded is what a service was asked: each request's path and query.
type recorded struct {
	mu       sync.Mutex
	requests []string
	headers  []http.Header
}

func (r *recorded) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

// R.C23: a descriptor is read at an address built from the scheme, the host
// and the path of the app's proxy address, and from nothing else of it: no
// query, no fragment, no user. A descriptor of either version is read under
// that path, where the app's commands go; and one of version 1 at the origin
// too, where it was always read, for an address that has a path and serves
// none under it — once for the apps that share it.
func TestRC23ADescriptorIsReadAtTheSchemeTheHostAndThePath(t *testing.T) {
	var got recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.mu.Lock()
		got.requests = append(got.requests, r.URL.RequestURI())
		got.headers = append(got.headers, r.Header.Clone())
		got.mu.Unlock()
		switch r.URL.Path {
		case "/two" + wellKnownCapabilityV2:
			fmt.Fprint(w, strings.Replace(addonV2, `"service": "sample"`, `"service": "two"`, 1))
		case wellKnownCapability:
			fmt.Fprint(w, addonV1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	withUser := strings.Replace(srv.URL, "http://", "http://reader:not-a-real-one@", 1)

	in := newInstance(t, config.Config{},
		proxied("two", withUser+"/two/?token=not-a-real-one&x=1#part"),
		proxied("first", srv.URL+"/a?token=not-a-real-one"),
		proxied("sample", srv.URL+"/b/"),
		proxied("third", srv.URL),
	)
	v1, v2 := in.documents()
	// Each address for version 2, and for version 1 where it serves none of
	// version 2; the origin's path of version 1 once, by the app that is
	// registered there, and not again for the two that share it.
	want := []string{
		"/two" + wellKnownCapabilityV2,
		"/a" + wellKnownCapabilityV2, "/a" + wellKnownCapability,
		"/b" + wellKnownCapabilityV2, "/b" + wellKnownCapability,
		wellKnownCapabilityV2, wellKnownCapability,
	}
	asked := got.all()
	sort.Strings(asked)
	sort.Strings(want)
	if strings.Join(asked, " ") != strings.Join(want, " ") {
		t.Errorf("each place is asked once, by a scheme, a host and a path and no query:\n got %v\nwant %v", asked, want)
	}
	got.mu.Lock()
	for _, h := range got.headers {
		if h.Get("Authorization") != "" {
			t.Errorf("a read carries no user of the address: %v", h)
		}
	}
	got.mu.Unlock()
	if s := v2.service("two"); s == nil || s.ProxyKey != "two" || s.CapabilityVersion != 2 {
		t.Errorf("the descriptor of version 2 under an app's path is that app's: %+v", s)
	}
	// The three apps without one share the origin's descriptor of version 1:
	// it is read once, and tied to the app its service names.
	for version, doc := range map[int]document{1: v1, 2: v2} {
		if s := doc.service("sample"); s == nil || s.ProxyKey != "sample" {
			t.Errorf("document %d: the origin's descriptor of version 1 is there once, under the app it names: %+v (%v)", version, s, doc.names())
		}
	}
	if said := in.said(); said != "" {
		t.Errorf("nothing is left out: %s", said)
	}

	// An install reads at the same places: under the address as it was
	// typed, its scheme, host and path, and for version 1 at its origin where
	// nothing is served under the path.
	got.mu.Lock()
	got.requests = nil
	got.mu.Unlock()
	if d, err := fetchManifest(context.Background(), strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)+"/two?token=not-a-real-one#part"); err != nil || d.Service != "two" {
		t.Errorf("an install at an address with a path: %q, %v", d.Service, err)
	}
	if d, err := fetchManifest(context.Background(), srv.URL+"/a/?x=1"); err != nil || d.Service != "sample" {
		t.Errorf("an install at an address that serves none under its path reads the origin's descriptor of version 1, as discovery does: %q, %v", d.Service, err)
	}
	for _, uri := range got.all() {
		if strings.ContainsAny(uri, "?#") {
			t.Errorf("an install's read at %q carries a query", uri)
		}
	}
	if asked := strings.Join(got.all(), " "); asked != "/two"+wellKnownCapabilityV2+" /a"+wellKnownCapabilityV2+" /a"+wellKnownCapability+" "+wellKnownCapability {
		t.Errorf("an install's reads: %s", asked)
	}
}

// served is a service that answers each path with a body, 404 for any other,
// and counts what it was asked.
func served(t *testing.T, bodies map[string]string) *declaring {
	t.Helper()
	s := &declaring{hits: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// R.C23: discovery and an install read a descriptor at the same places, so
// that what an install records is what discovery offers: for each version at
// the app's address, its scheme, host and path; and for version 1 at the
// origin too, where the address has a path and serves no descriptor under
// it. Every layout that either of them read before version 2 is read by
// both.
func TestRC23DiscoveryAndAnInstallReadADescriptorAtTheSamePlaces(t *testing.T) {
	named := func(descriptor, name string) string {
		return strings.Replace(descriptor, `"service": "sample"`, `"service": "`+name+`"`, 1)
	}
	for name, c := range map[string]struct {
		serves  map[string]string
		path    string // the path of the app's address
		service string // the descriptor both read, "" for none
		version int
	}{
		"version 1 at the origin, an address without a path": {
			map[string]string{wellKnownCapability: addonV1}, "", "sample", 1},
		"version 1 under the address's path, as an install read it": {
			map[string]string{"/console" + wellKnownCapability: addonV1}, "/console", "sample", 1},
		"version 1 at the origin of an address with a path, as discovery read it": {
			map[string]string{wellKnownCapability: addonV1}, "/console", "sample", 1},
		"version 1 at both: the one under the path": {
			map[string]string{"/console" + wellKnownCapability: named(addonV1, "under"), wellKnownCapability: named(addonV1, "origin")}, "/console/", "under", 1},
		"version 2 under the address's path": {
			map[string]string{"/console" + wellKnownCapabilityV2: addonV2, wellKnownCapability: named(addonV1, "origin")}, "/console", "sample", 2},
		"version 2 at the origin alone is not an address with a path's": {
			map[string]string{wellKnownCapabilityV2: addonV2}, "/console", "", 0},
		"nothing anywhere": {
			map[string]string{}, "/console", "", 0},
		"nothing anywhere, an address without a path": {
			map[string]string{}, "", "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			addon := served(t, c.serves)
			in := newInstance(t, config.Config{}, proxied("app", addon.URL+c.path))
			_, v2 := in.documents()
			var read *Descriptor
			if c.service != "" {
				read = v2.service(c.service)
			}
			switch {
			case c.service == "" && len(v2.Services) != 1:
				t.Errorf("discovery reads none: %v", v2.names())
			case c.service != "" && (read == nil || read.CapabilityVersion != c.version || read.ProxyKey != "app"):
				t.Errorf("discovery reads %q, of version %d, for the app: %+v (%v)", c.service, c.version, read, v2.names())
			}
			discovery := addon.places()

			addon.forget()
			d, err := fetchManifest(context.Background(), addon.URL+c.path)
			switch {
			case c.service == "" && err == nil:
				t.Errorf("an install reads none: %+v", d)
			case c.service != "" && (err != nil || d.Service != c.service || d.CapabilityVersion != map[int]int{1: 0, 2: 2}[c.version]):
				t.Errorf("an install reads %q, of version %d: %q, %d, %v", c.service, c.version, d.Service, d.CapabilityVersion, err)
			}
			if install := addon.places(); install != discovery {
				t.Errorf("both read at the same places:\n discovery %s\n an install %s", discovery, install)
			}
		})
	}
}

// R.C23: no place is read twice, and no descriptor is two. Apps of one
// origin whose addresses have a path and serve nothing under it share what
// the origin serves at the path of version 1 — read once. Where an app is
// registered at the origin itself, what its address came to is the origin's
// answer: its descriptor of version 1 is the one they share; and its
// descriptor of version 2 is its own, with the one of version 1 beside it
// not read in its place, so that one service is not claimed twice and left
// out for it.
func TestRC23AppsOfOneOriginShareItsDescriptorOfVersion1(t *testing.T) {
	// No app at the origin: its descriptor is read once for the two.
	addon := served(t, map[string]string{wellKnownCapability: addonV1})
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL+"/a"), proxied("other", addon.URL+"/b"))
	v1, v2 := in.documents()
	for version, doc := range map[int]document{1: v1, 2: v2} {
		if s := doc.service("sample"); s == nil || s.ProxyKey != "sample" {
			t.Errorf("document %d: the origin's descriptor is there once, under the app it names: %+v (%v)", version, s, doc.names())
		}
	}
	if n := addon.asked(wellKnownCapability); n != 1 || in.said() != "" {
		t.Errorf("the origin is asked once for the apps that share it: %d times; the log says: %s", n, in.said())
	}

	// An app at the origin that serves version 2, and version 1 beside it for
	// older platforms; another app of the same origin under a path.
	addon = served(t, map[string]string{wellKnownCapabilityV2: addonV2, wellKnownCapability: addonV1})
	in = newInstance(t, config.Config{}, proxied("sample", addon.URL), proxied("console", addon.URL+"/console"))
	v1, v2 = in.documents()
	if s := v2.service("sample"); s == nil || s.CapabilityVersion != 2 || s.ProxyKey != "sample" {
		t.Errorf("the origin's descriptor of version 2 is its app's, once: %+v (%v)", s, v2.names())
	}
	if v1.service("sample") == nil || in.said() != "" {
		t.Errorf("the service is not claimed twice and left out: %v; the log says: %s", v1.names(), in.said())
	}
	if n := addon.asked(wellKnownCapability); n != 0 {
		t.Errorf("the path of version 1 beside a descriptor of version 2 is not read in its place: asked %d times", n)
	}
	// And that descriptor of version 2 stays the app's at the origin: the app
	// under a path does not share it, whichever key comes first.
	in = newInstance(t, config.Config{}, proxied("zeta", addon.URL), proxied("alpha", addon.URL+"/console"))
	if _, v2 = in.documents(); v2.service("sample") == nil || v2.service("sample").ProxyKey != "zeta" {
		t.Errorf("a descriptor of version 2 at the origin is reached under the app registered there: %+v", v2.service("sample"))
	}
	// One of version 1 at the origin is shared, as it was: both apps are its.
	origin := served(t, map[string]string{wellKnownCapability: strings.Replace(addonV1, `"service": "sample"`, `"service": "alpha"`, 1)})
	in = newInstance(t, config.Config{}, proxied("zeta", origin.URL), proxied("alpha", origin.URL+"/console"))
	if _, v2 = in.documents(); v2.service("alpha") == nil || v2.service("alpha").ProxyKey != "alpha" || origin.asked(wellKnownCapability) != 1 {
		t.Errorf("a descriptor of version 1 at the origin is shared by the apps of the origin, and read once: %+v, asked %d times",
			v2.service("alpha"), origin.asked(wellKnownCapability))
	}

	// An app at the origin whose descriptor of version 2 breaks a rule: it is
	// left out, and the one of version 1 beside it is not read for the app
	// under a path either.
	addon = served(t, map[string]string{wellKnownCapabilityV2: `{"capabilityVersion": 2, "service": "sample", "base": "/api/portal"}`, wellKnownCapability: addonV1})
	in = newInstance(t, config.Config{}, proxied("sample", addon.URL), proxied("console", addon.URL+"/console"))
	in.leftOutOfBoth("sample", "names a base")
	if n := addon.asked(wellKnownCapability); n != 0 {
		t.Errorf("a descriptor of version 2 that breaks a rule is not stood in for: version 1 asked %d times", n)
	}
}

// brokenApps is a registry whose listing breaks the reading that asks it.
type brokenApps struct{ *fakeAddonStore }

func (brokenApps) ListApps(context.Context) ([]model.App, error) { panic("the registry broke") }

// R.C23: a reading that breaks off answers nobody with an empty document,
// from which a CLI would read that the instance offers nothing: a request is
// answered 503, portal-api goes on, and the next reading is made anew.
func TestRC23AReadingThatBreaksOffAnswersNoDocument(t *testing.T) {
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	whole := in.api.addons
	in.api.addons = brokenApps{newFakeStore()}
	rec := httptest.NewRecorder()
	in.api.cliDiscovery(rec, httptest.NewRequest(http.MethodGet, "/api/portal/cli/discovery", nil))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "services") {
		t.Errorf("a reading that broke off is answered 503 and no document: %d %s", rec.Code, rec.Body)
	}
	if said := in.said(); !strings.Contains(said, "a reading of the instance failed") {
		t.Errorf("the log says that it broke off: %s", said)
	}
	in.api.addons = whole
	if v1, _ := in.documents(); v1.service("sample") == nil {
		t.Errorf("the next reading is made anew, and is whole: %v", v1.names())
	}
}
