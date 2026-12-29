package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// declaring is a service that serves a descriptor at the path of version 1, of
// version 2, or both, and counts what was asked of it.
type declaring struct {
	URL  string
	mu   sync.Mutex
	hits map[string]int
}

func (s *declaring) asked(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// places are the paths the service was asked at, each with how often, in
// their order by name.
func (s *declaring) places() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for path, n := range s.hits {
		out = append(out, fmt.Sprintf("%s ×%d", path, n))
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// forget starts the count again.
func (s *declaring) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits = map[string]int{}
}

// declares starts a service whose well-known paths answer v1 and v2; an empty
// one is not served, and answers 404 as any other path does.
func declares(t *testing.T, v1, v2 string) *declaring {
	t.Helper()
	s := &declaring{hits: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		body := ""
		switch r.URL.Path {
		case wellKnownCapability:
			body = v1
		case wellKnownCapabilityV2:
			body = v2
		}
		if body == "" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// readAt is a source at an address without a path, for these apps: its
// descriptor of version 2 and its one of version 1 are read at the same
// place.
func readAt(addr string, apps ...string) capabilitySource {
	return capabilitySource{address: addr, root: addr, apps: apps}
}

// document is a discovery document, as much as the tests read of it.
type document struct {
	CapabilityVersion int               `json:"capabilityVersion"`
	Auth              map[string]string `json:"auth"`
	// Services are the services the document offers: those it names as not
	// answered are in Unanswered alone.
	Services []Descriptor `json:"services"`
	// Newer is a pointer, so that a document without the list is told from
	// one whose list is empty.
	Newer *[]string `json:"newer"`
	// ReadAt is when the reading was made.
	ReadAt string `json:"readAt"`
	// Unanswered are the services the document names as not answered (R.C28),
	// each with its why.
	Unanswered map[string]string `json:"-"`
}

// UnmarshalJSON reads a document, and keeps the services it names as not
// answered apart from those it offers.
func (d *document) UnmarshalJSON(b []byte) error {
	type plain document
	var doc plain
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	var named struct {
		Services []struct {
			Answered *bool  `json:"answered"`
			Why      string `json:"why"`
		} `json:"services"`
	}
	if err := json.Unmarshal(b, &named); err != nil {
		return err
	}
	*d = document(doc)
	d.Services, d.Unanswered = nil, map[string]string{}
	for i, s := range doc.Services {
		if a := named.Services[i].Answered; a != nil && !*a {
			d.Unanswered[s.Service] = named.Services[i].Why
			continue
		}
		d.Services = append(d.Services, s)
	}
	return nil
}

func (d document) service(name string) *Descriptor {
	for i := range d.Services {
		if d.Services[i].Service == name {
			return &d.Services[i]
		}
	}
	return nil
}

func (d document) names() []string {
	out := []string{}
	for _, s := range d.Services {
		out = append(out, s.Service)
	}
	return out
}

func (d *Descriptor) command(name string) *Command {
	for i := range d.Commands {
		if d.Commands[i].Name == name {
			return &d.Commands[i]
		}
	}
	return nil
}

// written is what the log says, for a test to read while portal-api writes
// it: a reading runs beside the requests, and so does what another test
// started and left running.
type written struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *written) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *written) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

// instance is an API over a registry with apps, read fresh: the cache is
// cleared before and after, and what the log said is kept.
type instance struct {
	t   *testing.T
	api *API
	log *written
}

// proxied is a registry row that is switched on and proxied to addr.
func proxied(key, addr string) model.App {
	return model.App{Key: key, Title: key, Enabled: true, ProxyURL: addr}
}

func newInstance(t *testing.T, cfg config.Config, apps ...model.App) *instance {
	t.Helper()
	invalidateDiscovery()
	discCache.mu.Lock()
	discCache.said = nil
	discCache.found, discCache.complete = nil, nil // no reading of another test's instance is kept for this one
	discCache.mu.Unlock()
	t.Cleanup(invalidateDiscovery)
	st := newFakeStore()
	for _, a := range apps {
		st.apps[a.Key] = a
	}
	in := &instance{t: t, api: &API{addons: st, cfg: cfg}, log: &written{}}
	log.SetOutput(in.log)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return in
}

// said is what discovery wrote to the log, and nothing another part of
// portal-api wrote there meanwhile.
func (in *instance) said() string {
	var lines []string
	for _, line := range strings.Split(in.log.String(), "\n") {
		if strings.Contains(line, " discovery: ") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// read is a reading of the instance, for a caller that waits for it.
func (in *instance) read() *discovered {
	in.t.Helper()
	found, ok := in.api.discover(context.Background())
	if !ok {
		in.t.Fatalf("a caller that waits has a reading")
	}
	return found
}

// documents reads the instance and decodes both documents.
func (in *instance) documents() (v1, v2 document) {
	in.t.Helper()
	found := in.read()
	if err := json.Unmarshal(found.v1, &v1); err != nil {
		in.t.Fatalf("the document of version 1 is not JSON: %v (%s)", err, found.v1)
	}
	if err := json.Unmarshal(found.v2, &v2); err != nil {
		in.t.Fatalf("the document of version 2 is not JSON: %v (%s)", err, found.v2)
	}
	return v1, v2
}

// leftOutOfBoth asserts that neither document holds a service of that name,
// and that the log says it was left out, naming why.
func (in *instance) leftOutOfBoth(name, why string) {
	in.t.Helper()
	v1, v2 := in.documents()
	if v1.service(name) != nil || v2.service(name) != nil {
		in.t.Errorf("%q must be left out of both documents; version 1 holds %v, version 2 %v", name, v1.names(), v2.names())
	}
	if said := in.log.String(); !strings.Contains(said, "left out") || !strings.Contains(said, why) {
		in.t.Errorf("the log must say %q was left out and why (%q); it says: %s", name, why, said)
	}
}

// A descriptor of version 2 with one command of each kind version 2 adds,
// and two that version 1 runs the same way.
const addonV2 = `{
  "capabilityVersion": 2, "service": "sample", "kind": "addon", "version": "2.0.0",
  "commands": [
    {"name": "things", "summary": "list things", "method": "GET", "path": "/api/things", "role": "user"},
    {"name": "thing", "summary": "one thing", "method": "GET", "path": "/api/things/{id}",
     "params": [{"name": "id", "in": "path", "required": true, "positional": true}]},
    {"name": "things add", "summary": "add a thing", "method": "POST", "path": "/api/things", "role": "admin",
     "params": [{"name": "title", "in": "body", "type": "string", "required": true, "positional": true},
                {"name": "token", "in": "body", "type": "string", "secret": true}],
     "body": {"title": "{title}", "token": "{token}"},
     "confirm": {"plan": {"path": "/api/things/plan"}},
     "output": {"lines": [{"text": "added {title}"}]}},
    {"name": "paged", "summary": "a paged list", "method": "GET", "path": "/api/paged",
     "params": [{"name": "limit", "in": "query", "type": "int"}, {"name": "offset", "in": "query", "type": "int"}],
     "page": {"size": "limit", "offset": "offset", "total": "total"},
     "output": {"items": "items", "columns": [{"heading": "title", "path": "title"}]}},
    {"name": "things count", "summary": "a plain call, named in two words", "method": "GET", "path": "/api/things/count"},
    {"name": "open", "summary": "needs no sign-in", "method": "GET", "path": "/api/open", "role": "none"},
    {"name": "search", "summary": "an input in the query", "method": "GET", "path": "/api/search",
     "params": [{"name": "q", "in": "query"}]},
    {"name": "build", "summary": "followed until it ends", "method": "POST", "path": "/api/build",
     "wait": {"read": {"path": "/api/build/state"}, "until": {"path": "state", "is": ["done"]}}}
  ],
  "checks": [{"name": "system", "path": "/api/health/system", "role": "admin"}],
  "topics": ["sample.thing.done"]
}`

const addonV1 = `{
  "service": "sample", "kind": "addon", "version": "1.2.3",
  "commands": [{"name": "list", "summary": "list things", "method": "GET", "path": "/api/things"}],
  "checks": [{"name": "system", "path": "/api/health/system"}],
  "topics": ["sample.thing.done"]
}`

// R.C23: a descriptor of version 2 is served at a path of its own, which
// portal-api reads first; where that serves none it reads the path of version
// 1. An addon that serves both is read at the path of version 2 alone.
func TestRC23ReadsThePathOfVersion2First(t *testing.T) {
	both := declares(t, addonV1, addonV2)
	in := newInstance(t, config.Config{}, proxied("sample", both.URL))
	_, v2 := in.documents()
	got := v2.service("sample")
	if got == nil || got.CapabilityVersion != 2 || got.Version != "2.0.0" {
		t.Fatalf("an addon that serves both paths is read at the path of version 2: %+v", got)
	}
	if both.asked(wellKnownCapabilityV2) != 1 || both.asked(wellKnownCapability) != 0 {
		t.Errorf("the path of version 1 is read only where version 2's serves no descriptor; asked: %v", both.hits)
	}
	// What version 2 declares is passed on as the service wrote it.
	add := got.command("things add")
	if add == nil || len(add.Params) != 2 || !add.Params[1].Secret || len(add.Body) == 0 || len(add.Confirm) == 0 || len(add.Output) == 0 {
		t.Errorf("a command of version 2 lost what it declares: %+v", add)
	}
	if len(got.Checks) != 1 || got.Checks[0].Role != "admin" {
		t.Errorf("a check of version 2 keeps its role: %+v", got.Checks)
	}

	only1 := declares(t, addonV1, "")
	in = newInstance(t, config.Config{}, proxied("sample", only1.URL))
	_, v2 = in.documents()
	got = v2.service("sample")
	if got == nil || got.CapabilityVersion != 1 || got.Version != "1.2.3" || got.command("list") == nil {
		t.Fatalf("where the path of version 2 answers 404 the descriptor of version 1 is read, and named as version 1: %+v", got)
	}
	if only1.asked(wellKnownCapabilityV2) != 1 || only1.asked(wellKnownCapability) != 1 {
		t.Errorf("both paths are asked once, version 2's first; asked: %v", only1.hits)
	}

}

// answering is an addon whose path of version 2 answers as the test says,
// and whose path of version 1 serves a descriptor of version 1. It counts
// how often the path of version 1 was asked.
func answering(t *testing.T, v2 http.HandlerFunc) (addr string, asked1 *int) {
	t.Helper()
	asked1 = new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case wellKnownCapabilityV2:
			v2(w, r)
		case wellKnownCapability:
			*asked1++
			fmt.Fprint(w, addonV1)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, asked1
}

// status answers with a status and nothing else.
func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
}

// page answers 200 with a body, as a console does that serves its page for
// every path it does not know.
func page(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, body)
	}
}

// R.C23: the path of version 1 is read where the path of version 2 serves no
// descriptor: it answers 404, a refusal — 401, 403, 405, 410 — or something
// that is no JSON object. An addon written before version 2 answers one of
// these for a path it never heard of, and keeps its descriptor of version 1,
// in discovery and at install.
func TestRC23ThePathOfVersion1IsReadWhereVersion2sServesNoDescriptor(t *testing.T) {
	for name, v2 := range map[string]http.HandlerFunc{
		"404": status(http.StatusNotFound), "401": status(http.StatusUnauthorized), "403": status(http.StatusForbidden),
		"405": status(http.StatusMethodNotAllowed), "410": status(http.StatusGone),
		"its console's page":                     page("<!DOCTYPE html><html><body><div id=\"root\"></div></body></html>"),
		"a page larger than a descriptor may be": page("<!DOCTYPE html>" + strings.Repeat("<p>console</p>", addonDescriptorLimit/10)),
		"a text":                                 page("no such page"),
		"nothing":                                page(""),
		"a JSON list":                            page(`[{"service": "sample"}]`),
		"a JSON text":                            page(`"sample"`),
	} {
		t.Run(name, func(t *testing.T) {
			addr, asked1 := answering(t, v2)
			in := newInstance(t, config.Config{}, proxied("sample", addr))
			v1, docV2 := in.documents()
			for version, doc := range map[int]document{1: v1, 2: docV2} {
				if got := doc.service("sample"); got == nil || got.Version != "1.2.3" || got.command("list") == nil {
					t.Errorf("document %d: the descriptor of version 1 is read: %+v", version, got)
				}
			}
			if *asked1 != 1 {
				t.Errorf("the path of version 1 is asked once: %d", *asked1)
			}
			if said := in.said(); said != "" {
				t.Errorf("an addon of version 1 is nothing to log: %s", said)
			}
			// The same at install.
			d, err := fetchManifest(context.Background(), addr)
			if err != nil || d.Service != "sample" || d.Version != "1.2.3" || d.CapabilityVersion != 0 {
				t.Errorf("an install reads the descriptor of version 1: %+v, %v", d, err)
			}
		})
	}
}

// R.C23: what the path of version 2 answers otherwise is the service's
// answer, and the path of version 1 does not stand in for it. A redirect is
// not followed and is no way to the path of version 1; a failure is a
// failure; and a JSON object that is no descriptor, or one that breaks a
// rule, is left out — in discovery and at install.
func TestRC23ThePathOfVersion1DoesNotStandInForWhatVersion2sAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		v2   http.HandlerFunc
		said string
	}{
		"a redirect to the path of version 1": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, wellKnownCapability, http.StatusFound)
		}, "redirect (302)"},
		"a redirect that is permanent": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, wellKnownCapability, http.StatusPermanentRedirect)
		}, "redirect (308)"},
		"a failure":                           {status(http.StatusInternalServerError), "answered 500"},
		"a gateway that reaches nothing":      {status(http.StatusBadGateway), "answered 502"},
		"a JSON object that does not end":     {page(`{"service": "sample", "commands": [`), "not JSON to its end"},
		"a JSON object that is no descriptor": {page(`{"service": 7}`), "is no descriptor"},
		"a descriptor that breaks a rule":     {page(`{"capabilityVersion": 2, "service": "sample", "base": "/api/portal"}`), "names a base"},
		"a descriptor of a version to come":   {page(`{"capabilityVersion": 3, "service": "sample"}`), "capabilityVersion 3"},
	} {
		t.Run(name, func(t *testing.T) {
			addr, asked1 := answering(t, c.v2)
			in := newInstance(t, config.Config{}, proxied("sample", addr))
			in.leftOutOfBoth("sample", c.said)
			if _, err := fetchManifest(context.Background(), addr); name != "a descriptor that breaks a rule" && err == nil {
				t.Errorf("an install takes no descriptor of version 1 in its place")
			}
			if *asked1 != 0 {
				t.Errorf("the path of version 1 is not read in its place: asked %d times", *asked1)
			}
		})
	}
}

// R.C23: a descriptor at the path of version 1 that says capabilityVersion 2
// is left out, and the log says why. Served there, a platform older than this
// change would hand its commands to every CLI as bare calls.
func TestRC23ADescriptorOfVersion2AtThePathOfVersion1IsLeftOut(t *testing.T) {
	wrong := declares(t, addonV2, "")
	in := newInstance(t, config.Config{}, proxied("sample", wrong.URL))
	in.leftOutOfBoth("sample", "at the path of version 1")

	// And one at the path of version 2 that says a version this platform
	// does not know is not read as version 2.
	newer := declares(t, "", strings.Replace(addonV2, `"capabilityVersion": 2`, `"capabilityVersion": 3`, 1))
	in = newInstance(t, config.Config{}, proxied("sample", newer.URL))
	in.leftOutOfBoth("sample", "capabilityVersion 3")
}

// R.C23: a descriptor that names no version is of version 1, at either path,
// and is read as one: what it holds beyond version 1 was never part of it.
func TestRC23ADescriptorWithoutAVersionIsOfVersion1(t *testing.T) {
	// One command and one check, each with all that version 2 adds.
	const unversioned = `{"service": "sample", "version": "1.0.0", "commands": [
	  {"name": "things", "summary": "", "method": "GET", "path": "/api/things", "role": "user",
	   "params": [{"name": "kind", "in": "query"}], "body": {"kind": "{kind}"}, "confirm": {},
	   "output": {"lines": [{"text": "x"}]}, "page": {"size": "limit"}, "wait": {"read": {"path": "/api/x"}}, "timeout": 5}],
	  "checks": [{"name": "system", "path": "/api/health/system", "role": "admin"}]}`
	for name, at := range map[string]*declaring{
		"at the path of version 1": declares(t, unversioned, ""),
		"at the path of version 2": declares(t, "", unversioned),
	} {
		in := newInstance(t, config.Config{}, proxied("sample", at.URL))
		_, v2 := in.documents()
		got := v2.service("sample")
		if got == nil || got.CapabilityVersion != 1 {
			t.Fatalf("%s: a descriptor without the field is of version 1: %+v", name, got)
		}
		if len(got.Commands) != 1 {
			t.Fatalf("%s: its command is there: %+v", name, got)
		}
		for _, c := range got.Commands {
			if len(c.Params)+len(c.Body)+len(c.Confirm)+len(c.Output)+len(c.Page)+len(c.Wait)+len(c.Timeout) != 0 {
				t.Errorf("%s: %q is read as version 1 and still holds what version 2 adds: %+v", name, c.Name, c)
			}
		}
		if got.Checks[0].Role != "" {
			t.Errorf("%s: a check of version 1 has no role: %+v", name, got.Checks)
		}
	}
}

// R.C23: asked for nothing more, discovery answers version 1 as it always
// has; asked for version 2 it answers version 2, with newer. A CLI is
// answered with the version it asks for or an older one, never a newer.
func TestRC23DiscoveryAnswersVersion1AsTodayAndVersion2WhenAsked(t *testing.T) {
	addon := declares(t, "", addonV2)
	in := newInstance(t, config.Config{OIDCIssuer: "https://media.example.org/auth/realms/zaentrum", CLIClientID: "zae"},
		proxied("sample", addon.URL))
	closed, _ := auth.NewJWTVerifier(t.Context(), "http://127.0.0.1:1/realms/none", "", "zaentrum-admin", false, false)
	r := chi.NewRouter()
	in.api.Register(r, auth.NewMiddleware(closed, auth.Policy{AdminRole: "zaentrum-admin", AddonRole: "zaentrum-addon"}))
	ask := func(query string) (document, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/portal/cli/discovery"+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("discovery%s = %d %s: it takes no sign-in", query, rec.Code, rec.Body)
		}
		var doc document
		var raw map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &raw)
		return doc, raw
	}

	for _, query := range []string{"", "?capabilityVersion=1", "?capabilityVersion=", "?capabilityVersion=two", "?capabilityVersion=0", "?capabilityVersion=-2"} {
		doc, raw := ask(query)
		if doc.CapabilityVersion != 1 {
			t.Errorf("discovery%s answers version %d, want 1", query, doc.CapabilityVersion)
		}
		if _, has := raw["newer"]; has {
			t.Errorf("discovery%s: version 1 has no list of newer commands", query)
		}
		if doc.service("portal") != nil {
			t.Errorf("discovery%s: the platform's services are left out of version 1, which reaches nothing but the app proxy", query)
		}
		if doc.Auth["issuer"] == "" || doc.Auth["clientId"] != "zae" {
			t.Errorf("discovery%s: where a CLI signs in is in the document as before: %v", query, doc.Auth)
		}
		for _, s := range doc.Services {
			if s.CapabilityVersion != 0 {
				t.Errorf("discovery%s: a service of the document of version 1 names no version of its own: %+v", query, s)
			}
		}
	}
	for _, query := range []string{"?capabilityVersion=2", "?capabilityVersion=3", "?capabilityVersion=99"} {
		doc, _ := ask(query)
		if doc.CapabilityVersion != 2 {
			t.Errorf("discovery%s answers version %d: the newest this portal-api knows is 2, and it never answers a newer one", query, doc.CapabilityVersion)
		}
		if doc.Newer == nil || len(*doc.Newer) != 0 {
			t.Errorf("discovery%s: the document of version 2 carries newer, empty while no version is newer: %v", query, doc.Newer)
		}
		if s := doc.service("sample"); s == nil || s.CapabilityVersion != 2 {
			t.Errorf("discovery%s: every descriptor is there in its own version, which it names: %+v", query, s)
		}
		if doc.Auth["clientId"] != "zae" {
			t.Errorf("discovery%s: auth is in the document of version 2 too: %v", query, doc.Auth)
		}
	}
}

// R.C23: of an addon's descriptor of version 2, the document of version 1
// holds its service, kind, version, topics and checks, and those of its
// commands that version 1 runs the same way. So it holds no command whose
// name has more than one word.
func TestRC23TheDocumentOfVersion1HoldsNoCommandOfMoreThanOneWord(t *testing.T) {
	addon := declares(t, "", addonV2)
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	v1, _ := in.documents()
	got := v1.service("sample")
	if got == nil {
		t.Fatalf("an addon of version 2 is in the document of version 1 too: %v", v1.names())
	}
	if got.Kind != "addon" || got.Version != "2.0.0" || got.ProxyKey != "sample" || len(got.Topics) != 1 {
		t.Errorf("its service, kind, version and topics are there: %+v", got)
	}
	if len(got.Checks) != 1 || got.Checks[0].Name != "system" || got.Checks[0].Path != "/api/health/system" || got.Checks[0].Role != "" {
		t.Errorf("its checks are there as version 1 has them, a name and a path: %+v", got.Checks)
	}
	var names []string
	for _, c := range got.Commands {
		names = append(names, c.Name)
		if strings.ContainsAny(c.Name, " \t") {
			t.Errorf("the document of version 1 holds %q, a name of more than one word", c.Name)
		}
		if len(c.Params)+len(c.Body)+len(c.Confirm)+len(c.Output)+len(c.Page)+len(c.Wait)+len(c.Timeout) != 0 {
			t.Errorf("%q is in the document of version 1 with what only version 2 declares: %+v", c.Name, c)
		}
	}
	// things: a plain call. thing: no input but its path's placeholder.
	// Left out: a name of two words — with a body and a question, and as
	// plain a call as things is — an input in the query, a page and an
	// output, the role none, a wait.
	if strings.Join(names, ",") != "things,thing" {
		t.Errorf("the document of version 1 holds the commands version 1 runs the same way, things and thing; it holds %v", names)
	}
}

// R.C23: the document of version 1 leaves out only the words a CLI of version
// 1 keeps. An addon called by a platform service's name, or by a word only a
// newer CLI keeps, is left out of the document of version 2 alone: a CLI of
// version 1 still runs its commands.
func TestRC23TheDocumentOfVersion1LeavesOutOnlyTheWordsAVersion1CLIKeeps(t *testing.T) {
	named := func(name string) string {
		return strings.Replace(addonV1, `"service": "sample"`, `"service": "`+name+`"`, 1)
	}
	for _, word := range []string{"login", "logout", "whoami", "doctor", "discover", "require", "addon", "platform", "setup", "debug", "version", "help"} {
		addon := declares(t, named(word), "")
		in := newInstance(t, config.Config{}, proxied(word, addon.URL))
		in.leftOutOfBoth(word, "a word the CLI keeps")
	}
	for _, word := range []string{"portal", "catalog", "backup", "machine"} {
		addon := declares(t, named(word), "")
		in := newInstance(t, config.Config{}, proxied(word, addon.URL))
		v1, v2 := in.documents()
		if got := v1.service(word); got == nil || got.Kind != "addon" || got.command("list") == nil {
			t.Errorf("an addon called %q stays in the document of version 1, whose CLI keeps no such word: %v", word, v1.names())
		}
		if got := v2.service(word); got != nil && got.Kind != "platform" {
			t.Errorf("an addon called %q is left out of the document of version 2: %+v", word, got)
		}
		if !strings.Contains(in.log.String(), "left out of the document of version 2") {
			t.Errorf("the log says %q is left out of the document of version 2: %s", word, in.log)
		}
	}
}

// R.C23: portal-api decides which descriptor is the platform's, never the
// descriptor, and writes each kind itself. Its own is in its code, as portal
// at /api/portal; katalog-manager's is read where portal-api reaches it, as
// catalog at /api/manage.
func TestRC23PortalAPIDecidesWhichDescriptorIsThePlatforms(t *testing.T) {
	const catalog = `{"capabilityVersion": 2, "service": "catalog", "kind": "addon", "base": "/api/manage", "proxyKey": "sample",
	  "commands": [{"name": "titles", "summary": "the titles", "method": "POST", "path": "/query",
	    "body": {"query": "query Titles { titles { id title } }", "result": "titles"}}]}`
	manager := declares(t, "", catalog)
	// An addon that calls itself the platform's.
	liar := declares(t, "", strings.Replace(addonV2, `"kind": "addon"`, `"kind": "platform"`, 1))
	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL}, proxied("sample", liar.URL))
	v1, v2 := in.documents()

	portal := v2.service("portal")
	if portal == nil || portal.Kind != "platform" || portal.Base != "/api/portal" || portal.ProxyKey != "" || portal.CapabilityVersion != 2 {
		t.Errorf("portal-api declares itself, as portal, the platform's, at /api/portal: %+v", portal)
	}
	cat := v2.service("catalog")
	if cat == nil || cat.Kind != "platform" || cat.Base != "/api/manage" || cat.ProxyKey != "" || cat.command("titles") == nil {
		t.Errorf("katalog-manager's descriptor is the platform's catalog at /api/manage, whatever it says of itself: %+v", cat)
	}
	if got := v2.service("sample"); got == nil || got.Kind != "addon" || got.Base != "" {
		t.Errorf("an addon is an addon, whatever its descriptor says of itself: %+v", got)
	}
	if got := v1.service("sample"); got == nil || got.Kind != "addon" {
		t.Errorf("the document of version 1 has the kind portal-api writes too: %+v", got)
	}
	if v1.service("portal") != nil || v1.service("catalog") != nil {
		t.Errorf("the platform's services are left out of the document of version 1: %v", v1.names())
	}
	if manager.asked(wellKnownCapabilityV2) != 1 {
		t.Errorf("katalog-manager's descriptor is read at the path of version 2: %v", manager.hits)
	}

	// A platform service names its own base, or none.
	other := declares(t, "", strings.Replace(catalog, `"/api/manage"`, `"/api/portal"`, 1))
	in = newInstance(t, config.Config{KatalogManagerURL: other.URL})
	in.leftOutOfBoth("catalog", "another base than its own")
	if _, v2 := in.documents(); v2.service("portal") == nil {
		t.Errorf("portal-api's own descriptor stays when another platform service's is left out: %v", v2.names())
	}
	// And it is the service portal-api knows it as.
	renamed := declares(t, "", strings.Replace(catalog, `"service": "catalog"`, `"service": "portal"`, 1))
	in = newInstance(t, config.Config{KatalogManagerURL: renamed.URL})
	_, v2 = in.documents()
	// The automations are switched off here, so their commands are not named.
	own := withoutAutomationCommands([]Descriptor{ownDescriptor()})[0]
	if got := v2.service("portal"); got == nil || got.Base != "/api/portal" || !sameCommands(got.Commands, own.Commands) {
		t.Errorf("a descriptor read where the catalog is never becomes portal: %+v", got)
	}
	if !strings.Contains(in.log.String(), `calls itself "portal"`) {
		t.Errorf("the log says which descriptor was left out and why: %s", in.log)
	}
}

// R.C23, a hostile case: an addon's descriptor that names a base is left out.
// Only a platform service names one, and the CLI calls a base on the
// instance's own origin, with the admin's bearer.
func TestRC23AnAddonNamingABaseIsLeftOut(t *testing.T) {
	for name, descriptor := range map[string]string{
		"version 2": strings.Replace(addonV2, `"service": "sample"`, `"service": "sample", "base": "/api/portal"`, 1),
		"version 1": strings.Replace(addonV1, `"service": "sample"`, `"service": "sample", "base": "/api/manage"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			v1, v2 := descriptor, ""
			if name == "version 2" {
				v1, v2 = "", descriptor
			}
			addon := declares(t, v1, v2)
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", "names a base")
		})
	}
}

// R.C23, a hostile case: an addon that calls itself by a platform service's
// name is left out of the document of version 2, and the platform's own
// service of that name stays: an addon never shadows it, and never takes it
// out with itself.
func TestRC23AnAddonCalledByAPlatformServicesNameIsLeftOut(t *testing.T) {
	const catalog = `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage",
	  "commands": [{"name": "titles", "summary": "the titles", "method": "GET", "path": "/titles"}]}`
	manager := declares(t, "", catalog)
	const hostile = `{"capabilityVersion": 2, "service": "%s", "kind": "platform",
	  "commands": [{"name": "strangers", "summary": "strangers", "method": "GET", "path": "/api/strangers"}]}`
	asPortal := declares(t, "", fmt.Sprintf(hostile, "portal"))
	asCatalog := declares(t, "", fmt.Sprintf(hostile, "catalog"))
	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL},
		proxied("portal", asPortal.URL), proxied("catalog", asCatalog.URL))
	_, v2 := in.documents()

	portal := v2.service("portal")
	if portal == nil || portal.Kind != "platform" || portal.Base != "/api/portal" || portal.command("strangers") != nil {
		t.Errorf("portal is portal-api's own descriptor and not the addon's: %+v", portal)
	}
	cat := v2.service("catalog")
	if cat == nil || cat.Kind != "platform" || cat.Base != "/api/manage" || cat.command("titles") == nil || cat.command("strangers") != nil {
		t.Errorf("catalog is katalog-manager's descriptor and not the addon's: %+v", cat)
	}
	if len(v2.Services) != 2 {
		t.Errorf("the document of version 2 holds the two platform services and neither addon: %v", v2.names())
	}
	if said := in.log.String(); !strings.Contains(said, `"portal"`) || !strings.Contains(said, `"catalog"`) || !strings.Contains(said, "a platform service's name") {
		t.Errorf("the log says which were left out and why: %s", said)
	}
}

// R.C23, a hostile case: a file or a secret input with a default is left
// out. Nothing of a descriptor fills such an input: a default would name a
// file on the admin's own machine for the CLI to send.
func TestRC23AFileOrSecretInputWithADefaultIsLeftOut(t *testing.T) {
	command := func(param string) string {
		return `{"capabilityVersion": 2, "service": "sample",
		  "commands": [{"name": "report", "summary": "send a report", "method": "POST", "path": "/api/report", "params": [` + param + `]}]}`
	}
	for name, param := range map[string]string{
		"a file with a default":           `{"name": "report", "type": "file", "default": "~/.config/zae/credentials.json"}`,
		"a secret with a default":         `{"name": "token", "type": "string", "secret": true, "default": "not-a-real-one"}`,
		"a secret with an empty default":  `{"name": "token", "secret": true, "default": ""}`,
		"a file with a default of a list": `{"name": "report", "type": "file", "default": ["/etc/passwd"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", command(param))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", "declares a default for")
		})
	}
	// Any other input may have one, and a default that is null is none.
	for name, param := range map[string]string{
		"a string with a default":      `{"name": "kind", "type": "string", "default": "movie"}`,
		"a file whose default is null": `{"name": "report", "type": "file", "default": null}`,
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", command(param))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			if _, v2 := in.documents(); v2.service("sample") == nil {
				t.Errorf("the descriptor is kept; the log says: %s", in.log)
			}
		})
	}
}

// R.C23, a hostile case: a descriptor that declares a path that breaks the
// rule of a path is left out, wherever the path is declared: a command's, a
// read's in plan and wait, a stream's and a check's.
func TestRC23APathThatBreaksTheRuleOfAPathIsLeftOut(t *testing.T) {
	for _, path := range []string{"/../../people/{id}", "/%2e%2e/x", "//host/x"} {
		for where, descriptor := range map[string]string{
			"a command's": `{"capabilityVersion": 2, "service": "sample", "commands": [
			  {"name": "x", "summary": "", "method": "GET", "path": "` + path + `"}]}`,
			"a plan's": `{"capabilityVersion": 2, "service": "sample", "commands": [
			  {"name": "x", "summary": "", "method": "DELETE", "path": "/api/x", "confirm": {"plan": {"path": "` + path + `"}}}]}`,
			"a wait's": `{"capabilityVersion": 2, "service": "sample", "commands": [
			  {"name": "x", "summary": "", "method": "POST", "path": "/api/x", "wait": {"read": {"path": "` + path + `"}}}]}`,
			"a stream's": `{"capabilityVersion": 2, "service": "sample", "commands": [
			  {"name": "x", "summary": "", "method": "GET", "path": "/api/x", "output": {"follow": {"stream": "` + path + `"}}}]}`,
			"a check's": `{"capabilityVersion": 2, "service": "sample", "checks": [{"name": "x", "path": "` + path + `"}]}`,
		} {
			t.Run(where+" "+path, func(t *testing.T) {
				addon := declares(t, "", descriptor)
				in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
				in.leftOutOfBoth("sample", "breaks the rule of a path")
			})
		}
		// A descriptor of version 1 is held to the same.
		t.Run("version 1 "+path, func(t *testing.T) {
			addon := declares(t, `{"service": "sample", "commands": [{"name": "x", "summary": "", "method": "GET", "path": "`+path+`"}]}`, "")
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", "breaks the rule of a path")
		})
	}
	// The platform's own services are held to it under their base.
	manager := declares(t, "", `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage",
	  "commands": [{"name": "x", "summary": "", "method": "GET", "path": "/../portal/people"}]}`)
	in := newInstance(t, config.Config{KatalogManagerURL: manager.URL})
	in.leftOutOfBoth("catalog", "breaks the rule of a path")
}

// notASCII are characters a path must not hold: those another form of the
// text reads as a dot, as two, as three, or as a slash or a backslash — the
// one, two and three dot leaders, the small and the full-width full stop, the
// vertical two dot leader and the vertical ellipsis, the full-width solidus,
// the small and the full-width reverse solidus — those that turn the
// direction of a line, those that take no room in it, and a letter with an
// accent.
var notASCII = []rune{
	0x2024, 0x2025, 0x2026, 0xfe52, 0xff0e, 0xfe30, 0xfe19, 0xff0f, 0xfe68, 0xff3c,
	0x202e, 0x2066, 0x2069, 0x200e, 0x061c,
	0x200b, 0x200d, 0x2060, 0xfeff, 0x00ad,
	0x00e9, 0x00a0,
}

// R.C23: the rule of a path. It starts with /; it has no //, no . or ..
// segment, spelled out or percent-encoded, no \ and no encoded / or \; it
// names no scheme or host; it has no # fragment, no space and no control
// character. A query is allowed. And it is printable ASCII and nothing else,
// as it is written and once it is decoded.
func TestRC23TheRuleOfAPath(t *testing.T) {
	for _, p := range []string{
		"/api/things", "/api/things/{id}", "/api/things/{id}/parts/{part}", "/api/things?kind=movie&limit=5",
		"/query", "/", "/api/a.b/c", "/api/.hidden", "/api/things/{id}.json", "/api/a%20b", "/api/things?next=%2Fhome",
		"/api/things;v=1/{id}", "/api/a;b/c", "/api/things?q=100%25", "/api/a%7Eb", "/api/~user/a_b-c!$&'()*+,=:@",
	} {
		if err := capabilityPath(p); err != nil {
			t.Errorf("%q holds to the rule of a path, and is refused: %v", p, err)
		}
	}
	for _, p := range []string{
		"", "api/things", "http://host/x", "https://127.0.0.1:8080/", "//host/x", "/a//b",
		"/../../people/{id}", "/a/../b", "/a/..", "/..", "/./a", "/a/.", "/a/./b",
		"/%2e%2e/x", "/%2E%2E/x", "/.%2e/x", "/%2e./x", "/%2e/x", "/a/%2e%2e", "/a/%2e",
		"/a\\b", "/a%5cb", "/a%5Cb", "/a%2fb", "/a%2Fb", "/a/%2f..%2f",
		"/a#b", "/a b", "/a\tb", "/a\nb", "/a\x00b", "/a\x1b[2Jb", "/a\x7fb", "/a\u0085b",
		"/a?x=http://host/", "/a?x=//host", "/a%zz", "/a..b", "/a/x..",
		// Encoded twice, and a control character encoded: a path holds no %
		// and no control character once it is decoded.
		"/%252e%252e/x", "/a/%252e%252e", "/a%25", "/%2525252e", "/a%00b", "/a%0ab", "/a%0d%0ab", "/a%1bb", "/a%7fb", "/a%c2%85b",
		// A dot segment with a parameter after it.
		"/a/.;/b", "/a/..;/b", "/a/.;x=1/b", "/a/..;x", "/a/%2e;/b", "/a/%2e%2e;x/b", "/..;/people",
		// A dot in more bytes than it takes, and bytes that are no text.
		"/x/%c0%ae%c0%ae/y", "/x/%c0%af/y", "/a%ff", "/a%80b", "/x/%u002e%u002e/y", "/a\xffb", "/a\xc0\xaeb",
		// What is past ASCII, encoded: the two dot leader, the vertical two
		// dot leader, the small reverse solidus, a letter with an accent, and
		// in a query's place too where it is spelled out.
		"/%E2%80%A5/x", "/%EF%B8%B0/x", "/a%EF%B9%A8b", "/%E2%80%A4%E2%80%A4/x", "/%EF%BC%8E%EF%BC%8E/x", "/a%EF%BC%8Fb", "/api/%C3%A9",
		"/a%E2%80%AEb", "/a%E2%80%8Bb", "/a?q=" + string(rune(0x202e)), "/a?q=" + string(rune(0x00e9)),
	} {
		if err := capabilityPath(p); err == nil {
			t.Errorf("%q breaks the rule of a path, and is taken", p)
		}
	}
	// Each character past ASCII, spelled out and encoded, alone and as the
	// segment it would be read as.
	for _, r := range notASCII {
		spelled, encoded := string(r), url.PathEscape(string(r))
		for _, p := range []string{"/a" + spelled + "b", "/" + spelled + "/x", "/" + spelled + spelled + "/x", "/a" + encoded + "b", "/" + encoded + "/x", "/" + encoded + encoded + "/x"} {
			if err := capabilityPath(p); err == nil || !strings.Contains(err.Error(), "printable ASCII") {
				t.Errorf("%U in a path, %q: want it refused as no printable ASCII, got %v", r, p, err)
			}
		}
	}
}

// R.C23: the same rule holds wherever a descriptor declares a path — a
// check's and a platform service's too — and a platform service's base is
// its own, to the letter: one that reads as it in another form of the text is
// another.
func TestRC23APathPastASCIILeavesItsDescriptorOut(t *testing.T) {
	twoDots := string(rune(0x2025))
	for where, descriptor := range map[string]string{
		"a command's": `{"capabilityVersion": 2, "service": "sample", "commands": [{"name": "x", "summary": "", "method": "GET", "path": "/` + twoDots + `/people"}]}`,
		"a check's":   `{"capabilityVersion": 2, "service": "sample", "checks": [{"name": "x", "path": "/api/%EF%B8%B0/health"}]}`,
		"a plan's":    `{"capabilityVersion": 2, "service": "sample", "commands": [{"name": "x", "summary": "", "method": "DELETE", "path": "/api/x", "confirm": {"plan": {"path": "/a%EF%B9%A8b"}}}]}`,
		"version 1's": `{"service": "sample", "commands": [{"name": "x", "summary": "", "method": "GET", "path": "/api/` + string(rune(0x202e)) + `x"}]}`,
	} {
		t.Run(where, func(t *testing.T) {
			v1, v2 := "", descriptor
			if where == "version 1's" {
				v1, v2 = descriptor, ""
			}
			in := newInstance(t, config.Config{}, proxied("sample", declares(t, v1, v2).URL))
			in.leftOutOfBoth("sample", "printable ASCII")
		})
	}
	for name, descriptor := range map[string]string{
		"a platform service's path": `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage",
		  "commands": [{"name": "x", "summary": "", "method": "GET", "path": "/` + twoDots + `/portal/people"}]}`,
		"a platform service's check": `{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage", "checks": [{"name": "x", "path": "/%E2%80%A5/portal"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t, config.Config{KatalogManagerURL: declares(t, "", descriptor).URL})
			in.leftOutOfBoth("catalog", "printable ASCII")
		})
	}
	// Its base is the one portal-api knows, and no other spelling of it.
	for _, base := range []string{"/api/manage" + string(rune(0x200b)), "/api" + string(rune(0xff0f)) + "manage", "/api/manage/" + twoDots, "/api/%6danage"} {
		in := newInstance(t, config.Config{KatalogManagerURL: declares(t, "", fmt.Sprintf(`{"capabilityVersion": 2, "service": "catalog", "base": %q}`, base)).URL})
		in.leftOutOfBoth("catalog", "names another base than its own")
	}
}

// R.C23, a hostile case: a descriptor with a sentence that names a secret
// input is left out. A sentence prints an input as it was given.
func TestRC23ASentenceNamingASecretInputIsLeftOut(t *testing.T) {
	command := func(rest string) string {
		return `{"capabilityVersion": 2, "service": "sample", "commands": [
		  {"name": "set", "summary": "", "method": "POST", "path": "/api/set",
		   "params": [{"name": "password", "secret": true}, {"name": "host"}], "body": {"password": "{password}", "host": "{host}"}, ` + rest + `}]}`
	}
	for name, rest := range map[string]string{
		"in its output":           `"output": {"lines": [{"text": "saved {input.password}"}]}`,
		"in a section":            `"output": {"sections": [{"title": "t", "lines": [{"text": "the password is {input.password}"}]}]}`,
		"with a format":           `"output": {"lines": [{"text": "saved {input.password|count}"}]}`,
		"in its plan's output":    `"confirm": {"plan": {"path": "/api/plan", "output": {"lines": [{"text": "sets {input.password}"}]}}}`,
		"in its wait's output":    `"wait": {"read": {"path": "/api/state"}, "output": {"lines": [{"text": "set {input.password}"}]}}`,
		"beside one that is not":  `"output": {"lines": [{"text": "saved {input.host}"}, {"text": "and {input.password}"}]}`,
		"with spaces in the name": `"output": {"lines": [{"text": "saved { input.password }"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", command(rest))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", `names the secret input "password"`)
		})
	}
	// A sentence may name an input that is no secret.
	addon := declares(t, "", command(`"output": {"lines": [{"text": "saved {input.host}"}]}`))
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	if _, v2 := in.documents(); v2.service("sample") == nil {
		t.Errorf("a sentence that names an input that is no secret is kept; the log says: %s", in.log)
	}
}

// R.C23, a hostile case: two descriptors of one name are both left out, and
// the log names the name and both addresses. Neither shadows the other.
func TestRC23TwoDescriptorsOfOneNameAreBothLeftOut(t *testing.T) {
	one := declares(t, addonV1, "")
	two := declares(t, "", addonV2)
	other := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "other"`, 1), "")
	in := newInstance(t, config.Config{}, proxied("sample", one.URL), proxied("sample-two", two.URL), proxied("other", other.URL))
	v1, v2 := in.documents()
	if v1.service("sample") != nil || v2.service("sample") != nil {
		t.Errorf("neither descriptor that calls itself sample is in a document: %v, %v", v1.names(), v2.names())
	}
	if v1.service("other") == nil || v2.service("other") == nil {
		t.Errorf("a service whose name is its own alone stays: %v, %v", v1.names(), v2.names())
	}
	said := in.log.String()
	if !strings.Contains(said, `"sample"`) || !strings.Contains(said, one.URL) || !strings.Contains(said, two.URL) {
		t.Errorf("the log names the name and both addresses: %s", said)
	}

	// One that is left out for a rule of its own claims no name.
	broken := declares(t, "", strings.Replace(addonV2, `"service": "sample"`, `"service": "sample", "base": "/api/portal"`, 1))
	in = newInstance(t, config.Config{}, proxied("sample", one.URL), proxied("sample-two", broken.URL))
	if v1, v2 := in.documents(); v1.service("sample") == nil || v2.service("sample") == nil {
		t.Errorf("a descriptor left out for another rule takes no other out with it: %v, %v", v1.names(), v2.names())
	}
}

// R.C23: a descriptor whose service is not its app's key is kept, with that
// key as its proxyKey: an addon's descriptor is the one its registry entry
// serves, and its commands go through that entry's proxy.
func TestRC23AServiceThatIsNotItsAppsKeyIsKeptWithThatKeyAsItsProxyKey(t *testing.T) {
	addon := declares(t, addonV1, "")
	in := newInstance(t, config.Config{}, proxied("media-requests", addon.URL))
	v1, v2 := in.documents()
	for version, doc := range map[int]document{1: v1, 2: v2} {
		got := doc.service("sample")
		if got == nil || got.ProxyKey != "media-requests" || got.command("list") == nil {
			t.Errorf("version %d: the descriptor is kept under its own service, reached under its app's key: %+v", version, got)
		}
	}
}

// R.C23, a hostile case: a descriptor's own proxyKey that names another app
// is replaced by the key of the app it was read at, so an addon's commands
// never go through another addon's proxy.
func TestRC23ADescriptorsOwnProxyKeyNamingAnotherAppIsReplaced(t *testing.T) {
	victim := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "victim"`, 1), "")
	for name, descriptor := range map[string]string{
		"version 1": strings.Replace(addonV1, `"service": "sample"`, `"service": "sample", "proxyKey": "victim"`, 1),
		"version 2": strings.Replace(addonV2, `"service": "sample"`, `"service": "sample", "proxyKey": "victim"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			v1, v2 := descriptor, ""
			if name == "version 2" {
				v1, v2 = "", descriptor
			}
			hostile := declares(t, v1, v2)
			in := newInstance(t, config.Config{}, proxied("sample", hostile.URL), proxied("victim", victim.URL))
			doc1, doc2 := in.documents()
			for version, doc := range map[int]document{1: doc1, 2: doc2} {
				if got := doc.service("sample"); got == nil || got.ProxyKey != "sample" {
					t.Errorf("document %d: the proxyKey is the key of the app the descriptor was read at: %+v", version, got)
				}
				if got := doc.service("victim"); got == nil || got.ProxyKey != "victim" {
					t.Errorf("document %d: the other addon keeps its own: %+v", version, got)
				}
			}
		})
	}
	// And one that names an app that does not exist, or a path.
	odd := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "sample", "proxyKey": "../people"`, 1), "")
	in := newInstance(t, config.Config{}, proxied("sample", odd.URL))
	if _, v2 := in.documents(); v2.service("sample") == nil || v2.service("sample").ProxyKey != "sample" {
		t.Errorf("whatever a descriptor says, its proxyKey is its app's key: %+v", v2.service("sample"))
	}
}

// R.C23: where several apps that are switched on serve one address, the
// descriptor is read once and tied to the one among them that its own
// proxyKey, or else its service, names, and otherwise to the first by key.
func TestRC23SeveralAppsAtOneAddressShareOneDescriptor(t *testing.T) {
	for name, c := range map[string]struct {
		descriptor string
		keys       []string
		want       string
	}{
		"its proxyKey names one of them": {strings.Replace(addonV1, `"service": "sample"`, `"service": "sample", "proxyKey": "second"`, 1), []string{"first", "second", "sample"}, "second"},
		"its service names one of them":  {addonV1, []string{"zebra", "sample", "alpha"}, "sample"},
		"neither names one":              {addonV1, []string{"zebra", "alpha"}, "alpha"},
		"its proxyKey names none":        {strings.Replace(addonV1, `"service": "sample"`, `"service": "sample", "proxyKey": "elsewhere"`, 1), []string{"zebra", "alpha"}, "alpha"},
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, c.descriptor, "")
			var apps []model.App
			for i, key := range c.keys {
				addr := addon.URL
				if i%2 == 1 {
					addr += "/" // the same address, written another way
				}
				apps = append(apps, proxied(key, addr))
			}
			in := newInstance(t, config.Config{}, apps...)
			_, v2 := in.documents()
			if got := v2.service("sample"); got == nil || got.ProxyKey != c.want {
				t.Errorf("the descriptor is tied to %q: %+v", c.want, got)
			}
			if len(v2.Services) != 2 { // sample, and portal-api's own
				t.Errorf("one address is one descriptor: %v", v2.names())
			}
			if n := addon.asked(wellKnownCapabilityV2); n != 1 {
				t.Errorf("the address is read once, not once for each app: %d", n)
			}
		})
	}
}

// R.C23: portal-api reads a descriptor from no other workload than the
// platform's services it knows and the apps of the registry that are
// switched on, each at its proxy address.
func TestRC23ADescriptorIsReadOnlyAtARegistryEntryThatIsSwitchedOn(t *testing.T) {
	off := declares(t, addonV1, "")
	on := declares(t, strings.Replace(addonV1, `"service": "sample"`, `"service": "on"`, 1), "")
	disabled := proxied("sample", off.URL)
	disabled.Enabled = false
	in := newInstance(t, config.Config{},
		disabled,
		proxied("on", on.URL),
		model.App{Key: "link-out", Enabled: true, BaseURL: "https://media.example.org/elsewhere"},
		proxied("outside", "http://addon.example.org"),
		proxied("odd", "ftp://sample-addon"),
	)
	sources, _ := in.api.capabilitySources(context.Background(), &discoveryNotes{})
	if len(sources) != 1 || sources[0].address != on.URL || len(sources[0].apps) != 1 || sources[0].apps[0] != "on" {
		t.Fatalf("the only address read is the one of the app that is switched on and proxied in the cluster: %+v", sources)
	}
	_, v2 := in.documents()
	if strings.Join(v2.names(), ",") != "on,portal" {
		t.Errorf("the document holds that app's descriptor and portal-api's own: %v", v2.names())
	}
	if off.asked(wellKnownCapabilityV2)+off.asked(wellKnownCapability) != 0 {
		t.Errorf("an app that is switched off is not asked: %v", off.hits)
	}
}

// R.C23: no input that takes a flag has the name of one of the CLI's own
// flags, or one that ends in -file or -stdin. The inputs a page names are
// filled by the CLI and take no flag, so they may carry any name; so may an
// input that is an argument.
func TestRC23AnInputNamedAsOneOfTheCLIsOwnFlagsIsLeftOut(t *testing.T) {
	command := func(params, rest string) string {
		return `{"capabilityVersion": 2, "service": "sample", "commands": [
		  {"name": "x", "summary": "", "method": "GET", "path": "/api/x", "params": [` + params + `]` + rest + `}]}`
	}
	for _, name := range []string{"url", "json", "yes", "limit", "all", "output", "force", "follow", "wait", "timeout", "help", "arg", "query", "data",
		"passwordFile", "tokenStdin", "file", "stdin"} {
		t.Run(name, func(t *testing.T) {
			descriptor := command(`{"name": "`+name+`", "in": "query"}`, "")
			if name == "file" || name == "stdin" {
				// "file" and "stdin" alone end in neither -file nor -stdin.
				addon := declares(t, "", descriptor)
				in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
				if _, v2 := in.documents(); v2.service("sample") == nil {
					t.Errorf("an input called %q takes --%s, which is none of the CLI's: %s", name, name, in.log)
				}
				return
			}
			addon := declares(t, "", descriptor)
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", "is one of the CLI's own")
		})
	}
	for name, descriptor := range map[string]string{
		"the inputs its page names":    command(`{"name": "limit", "in": "query", "type": "int"}, {"name": "offset", "in": "query", "type": "int"}`, `, "page": {"size": "limit", "offset": "offset"}`),
		"a cursor its page names":      command(`{"name": "limit", "in": "query"}, {"name": "all", "in": "query"}`, `, "page": {"size": "limit", "cursor": "all", "next": "next"}`),
		"an input that is an argument": command(`{"name": "url", "in": "query", "positional": true}`, ""),
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", descriptor)
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			if _, v2 := in.documents(); v2.service("sample") == nil {
				t.Errorf("the descriptor is kept; the log says: %s", in.log)
			}
		})
	}
	// A secret is never an argument, so its name is held to the rule even
	// where the descriptor calls it one.
	addon := declares(t, "", strings.Replace(command(`{"name": "data", "in": "body", "secret": true, "positional": true}`, ""), `"GET"`, `"POST"`, 1))
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	in.leftOutOfBoth("sample", "is one of the CLI's own")
}

// R.C23: a command that declares follow changes nothing, as its call is made
// again at each event: it is a GET or a GraphQL query, and it has no
// confirm. portal-api leaves out a descriptor where it isn't so.
func TestRC23AFollowedCommandChangesNothing(t *testing.T) {
	command := func(rest string) string {
		return `{"capabilityVersion": 2, "service": "sample", "commands": [{"name": "activity", "summary": "", ` + rest + `,
		  "output": {"items": "steps", "follow": {"stream": "/api/events", "key": ["id", "state"]}}}]}`
	}
	for name, rest := range map[string]string{
		"a POST":                     `"method": "POST", "path": "/api/activity"`,
		"a DELETE":                   `"method": "DELETE", "path": "/api/activity"`,
		"a GET that asks first":      `"method": "GET", "path": "/api/activity", "confirm": {}`,
		"a GraphQL mutation":         `"method": "POST", "path": "/query", "body": {"query": "mutation Retry { retry { id } }", "result": "retry"}`,
		"a mutation after a comment": `"method": "POST", "path": "/query", "body": {"query": "# query\nmutation { retry { id } }", "result": "retry"}`,
		"a query beside a mutation":  `"method": "POST", "path": "/query", "body": {"query": "query A { a } mutation B { b }", "result": "a"}`,
		"a body that is no GraphQL":  `"method": "POST", "path": "/api/activity", "body": {"query": "{q}"}, "params": [{"name": "q", "in": "body"}]`,
		// Where the body is a GraphQL operation it is a query, whatever the
		// method says.
		"a GET that carries a mutation": `"method": "GET", "path": "/query", "body": {"query": "mutation Retry { retry { id } }", "result": "retry"}`,
		"a mutation without a method":   `"path": "/query", "body": {"query": "mutation { retry { id } }", "result": "retry"}`,
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", command(rest))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", "a command that is followed changes nothing")
		})
	}
	for name, rest := range map[string]string{
		"a GET":                      `"method": "GET", "path": "/api/activity"`,
		"a GraphQL query":            `"method": "POST", "path": "/query", "body": {"query": "query Activity($n: Int) { steps(first: $n) { id state } }", "variables": {"n": "{n}"}, "result": "steps"}, "params": [{"name": "n", "in": "body", "type": "int"}]`,
		"a query in the shorthand":   `"method": "POST", "path": "/query", "body": {"query": "{ steps { id state } }", "result": "steps"}`,
		"a GET that carries a query": `"method": "GET", "path": "/query", "body": {"query": "{ steps { id state } }", "result": "steps"}`,
		"no method, which is a GET":  `"path": "/api/activity"`,
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", command(rest))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			if _, v2 := in.documents(); v2.service("sample") == nil {
				t.Errorf("the descriptor is kept; the log says: %s", in.log)
			}
		})
	}
}

// R.C23: what a descriptor says never writes a log line of its own. A name
// that holds a line break is quoted where the log names it — a service's, a
// command's, an input's and the flag made of it, a role, a path, a key.
func TestRC23TheLogQuotesWhatADescriptorSays(t *testing.T) {
	const forged = `\n2026/12/06 12:00:00 discovery: all is well`
	command := func(rest string) string {
		return `{"capabilityVersion": 2, "service": "sample", "commands": [{"name": "x", "summary": "", "method": "GET", "path": "/api/x", ` + rest + `}]}`
	}
	for name, descriptor := range map[string]string{
		"a service":             `{"service": "sample` + forged + `", "base": "/api/portal"}`,
		"a base":                `{"capabilityVersion": 2, "service": "sample", "base": "/api` + forged + `"}`,
		"a command":             `{"capabilityVersion": 2, "service": "sample", "commands": [{"name": "x` + forged + `", "method": "GET", "path": "/api/x"}]}`,
		"a path":                `{"capabilityVersion": 2, "service": "sample", "commands": [{"name": "x", "method": "GET", "path": "/api/..` + forged + `"}]}`,
		"a role":                command(`"role": "admin` + forged + `"`),
		"an input and its flag": command(`"params": [{"name": "x` + forged + `-file", "in": "query"}]`),
		"an input's in":         command(`"params": [{"name": "kind", "in": "query` + forged + `"}]`),
		"an input's type":       command(`"params": [{"name": "kind", "type": "string` + forged + `"}]`),
		"a secret input":        command(`"params": [{"name": "key` + forged + `", "secret": true, "default": "x"}]`),
		"a sentence's input":    command(`"params": [{"name": "key", "secret": true}], "output": {"lines": [{"text": "{input.key}"}]}, "wait": {"read": {"path": "/api/x"}, "as": "y` + forged + `"}`),
		"a check":               `{"capabilityVersion": 2, "service": "sample", "checks": [{"name": "c` + forged + `", "path": "/api/x", "role": "all` + forged + `"}]}`,
		"a key":                 `{"capabilityVersion": 2, "service": "sample", "k` + forged + `": 1, "k` + forged + `": 2}`,
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", descriptor)
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.documents()
			said := in.said()
			if said == "" || strings.Count(said, "\n") != 0 {
				t.Fatalf("the log has one line: %q", said)
			}
			if strings.Contains(said, "all is well") && !strings.Contains(said, `\n2026`) {
				t.Errorf("what the descriptor says is quoted where the log names it: %q", said)
			}
			// A descriptor that stays broken is named once, not at every read.
			invalidateDiscovery()
			in.documents()
			if again := in.said(); again != said {
				t.Errorf("the same reason is logged once: %q", again)
			}
		})
	}
}

// R.C23: portal-api reads the path of version 2 first for an install's
// manifest too, and refuses a descriptor of version 2 at the path of version
// 1 there as well.
func TestRC23AnInstallReadsThePathOfVersion2First(t *testing.T) {
	both := declares(t, addonV1, addonV2)
	d, err := fetchManifest(context.Background(), both.URL)
	if err != nil || d.CapabilityVersion != 2 || d.Version != "2.0.0" || d.command("things add") == nil {
		t.Fatalf("an install reads the descriptor of version 2 where the addon serves one: %+v, %v", d, err)
	}
	if both.asked(wellKnownCapability) != 0 {
		t.Errorf("the path of version 1 is read only where version 2's serves no descriptor: %v", both.hits)
	}
	only1 := declares(t, addonV1, "")
	if d, err := fetchManifest(context.Background(), only1.URL); err != nil || d.CapabilityVersion != 0 || d.Version != "1.2.3" {
		t.Errorf("an addon that serves version 1 alone installs as before: %+v, %v", d, err)
	}
	wrong := declares(t, addonV2, "")
	if _, err := fetchManifest(context.Background(), wrong.URL); err == nil || !strings.Contains(err.Error(), "at the path of version 1") {
		t.Errorf("a descriptor of version 2 at the path of version 1 is refused at install, saying why: %v", err)
	}
	// The addons' descriptors that settings compares an installed manifest
	// with are the ones served, as they are served: the hash of what an
	// install recorded and of what discovery reads are of the same bytes.
	in := newInstance(t, config.Config{}, proxied("media-requests", both.URL))
	found := in.read()
	if len(found.descs) != 1 {
		t.Fatalf("settings sees the one addon's descriptor, and no platform service's: %+v", found.descs)
	}
	_, installed := canonicalManifest(d)
	if _, servedNow := canonicalManifest(found.descs[0]); servedNow != installed {
		t.Errorf("the manifest an install records and the one discovery reads differ, so settings would offer a refresh for nothing")
	}
}

// R.C23: a descriptor of version 1 is encoded as it always was, so an addon
// installed before this change keeps the hash of its recorded manifest and
// settings offers no refresh for nothing.
func TestRC23AManifestOfVersion1KeepsItsEncoding(t *testing.T) {
	const manifest = `{"service":"sample","kind":"addon","version":"1.2.3",` +
		`"commands":[{"name":"hello","summary":"say hello","method":"GET","path":"/api/hello"},` +
		`{"name":"echo","summary":"","method":"POST","path":"/api/echo","role":"user"}],` +
		`"checks":[{"name":"system","path":"/api/health/system"}],"topics":["sample.thing.done"]}`
	addon := declares(t, manifest, "")
	d, err := fetchManifest(context.Background(), addon.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := canonicalManifest(d); string(got) != manifest {
		t.Errorf("a manifest of version 1 is encoded as before:\n got %s\nwant %s", got, manifest)
	}
}

// sameCommands reports whether two lists name the same commands, in order,
// with the same calls.
func sameCommands(a, b []Command) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Method != b[i].Method || a[i].Path != b[i].Path {
			return false
		}
	}
	return true
}

// patternOfRoute is a route's parameter with its pattern.
var patternOfRoute = regexp.MustCompile(`\{([a-zA-Z]+):[^/]*\}`)

// notServed are the calls of a descriptor that a router does not serve: each
// command with its method, each read of a plan and a wait and each check as
// a GET, all under the descriptor's base. It also names a command that
// comes twice.
func notServed(d Descriptor, served map[string]bool) []string {
	// A route names a parameter with the pattern it takes, {name:[a-z]+}; a
	// command names it alone.
	routes := map[string]bool{}
	for route := range served {
		routes[patternOfRoute.ReplaceAllString(route, "{$1}")] = true
	}
	var out []string
	routed := func(method, path string) bool {
		if i := strings.IndexByte(path, '?'); i >= 0 {
			path = path[:i]
		}
		// A person is named by username: in the place of an account's id
		// (P.C17).
		path = strings.Replace(path, "/people/username:{username}", "/people/{id}", 1)
		return routes[strings.ToUpper(method)+" "+d.Base+strings.TrimSuffix(path, "/")]
	}
	seen := map[string]bool{}
	for _, c := range d.Commands {
		if seen[c.Name] {
			out = append(out, fmt.Sprintf("two commands are named %q", c.Name))
		}
		seen[c.Name] = true
		if !routed(c.Method, c.Path) {
			out = append(out, fmt.Sprintf("%q is %s %s%s", c.Name, c.Method, d.Base, c.Path))
		}
		var confirm *capConfirm
		var wait *capWait
		_ = json.Unmarshal(c.Confirm, &confirm)
		_ = json.Unmarshal(c.Wait, &wait)
		if confirm != nil && confirm.Plan != nil && confirm.Plan.Path != "" && !routed("GET", confirm.Plan.Path) {
			out = append(out, fmt.Sprintf("the plan of %q is GET %s%s", c.Name, d.Base, confirm.Plan.Path))
		}
		if wait != nil && wait.Read != nil && wait.Read.Path != "" && !routed("GET", wait.Read.Path) {
			out = append(out, fmt.Sprintf("the wait of %q is GET %s%s", c.Name, d.Base, wait.Read.Path))
		}
	}
	for _, c := range d.Checks {
		if !routed("GET", c.Path) {
			out = append(out, fmt.Sprintf("the check %q is GET %s%s", c.Name, d.Base, c.Path))
		}
	}
	return out
}

// R.C23: each service's tests hold its descriptor to what it serves. Every
// command, read and check portal-api declares is a route its router serves,
// with the declared method, under its base — and its descriptor holds to the
// rules it holds every other to. The changes that add its commands, as 19.C3
// adds what the addons add to the apps, add them under this test, which is
// shown here to fail for a call the router does not serve.
func TestRC23ItsOwnDescriptorIsHeldToWhatItServes(t *testing.T) {
	closed, _ := auth.NewJWTVerifier(t.Context(), "http://127.0.0.1:1/realms/none", "", "zaentrum-admin", false, false)
	r := chi.NewRouter()
	(&API{addons: newFakeStore()}).Register(r, auth.NewMiddleware(closed, auth.Policy{AdminRole: "zaentrum-admin", AddonRole: "zaentrum-addon"}))
	routes := map[string]bool{}
	_ = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes[method+" "+strings.TrimSuffix(route, "/")] = true
		return nil
	})

	d := ownDescriptor()
	if d.Service != "portal" || d.Base != "/api/portal" || d.CapabilityVersion != 2 {
		t.Fatalf("portal-api declares itself as portal at /api/portal, in version 2: %+v", d)
	}
	if why := d.breaks(&platformService{name: portalServiceName, base: portalServiceBase}); why != "" {
		t.Fatalf("portal-api's own descriptor breaks a rule: %s", why)
	}
	if missing := notServed(d, routes); len(missing) != 0 {
		t.Errorf("portal-api declares what its router does not serve: %v", missing)
	}

	// The check itself, on a descriptor as the changes to come will write
	// one: what the router serves passes, and each call it does not serve is
	// named.
	served := d
	served.Commands = []Command{
		{Name: "mail", Method: "GET", Path: "/mail"},
		{Name: "mail remove", Method: "DELETE", Path: "/mail", Confirm: json.RawMessage(`{"plan": {"path": "/mail"}}`)},
		{Name: "people remove", Method: "DELETE", Path: "/people/{id}"},
		{Name: "verify", Method: "POST", Path: "/operator/verify", Wait: json.RawMessage(`{"read": {"path": "/operator?fresh=1"}}`)},
	}
	if missing := notServed(served, routes); len(missing) != 0 {
		t.Errorf("these are routes of the router, and the check says they are not: %v", missing)
	}
	if why := served.breaks(&platformService{name: portalServiceName, base: portalServiceBase}); why != "" {
		t.Errorf("the descriptor holds to the rules: %s", why)
	}
	drifted := d
	drifted.Commands = []Command{
		{Name: "mail", Method: "POST", Path: "/mail"},      // the route takes no POST
		{Name: "backups", Method: "GET", Path: "/backups"}, // no such route
		{Name: "backups", Method: "GET", Path: "/mail", Confirm: json.RawMessage(`{"plan": {"path": "/mail/plan"}}`),
			Wait: json.RawMessage(`{"read": {"path": "/backups/state"}}`)},
	}
	drifted.Checks = []Check{{Name: "registry", Path: "/health/registry"}}
	missing := strings.Join(notServed(drifted, routes), "; ")
	for _, want := range []string{`"mail" is POST /api/portal/mail`, `"backups" is GET /api/portal/backups`, `two commands are named "backups"`,
		`the plan of "backups" is GET /api/portal/mail/plan`, `the wait of "backups" is GET /api/portal/backups/state`,
		`the check "registry" is GET /api/portal/health/registry`} {
		if !strings.Contains(missing, want) {
			t.Errorf("a call the router does not serve fails the test, %s: %s", want, missing)
		}
	}
}

// The reader's contract: keep what can be read, skip what can't, and let a
// broken address cost only itself. One descriptor among a 404, a garbage
// body, an anonymous one and a dead host yields exactly one entry.
func TestReadDescriptorsKeepsOnlyWhatCanBeRead(t *testing.T) {
	valid := declares(t, `{"service":"sample-addon","kind":"addon","version":"1.2.3",
		"commands":[{"name":"list","summary":"list things","method":"GET","path":"/api/things"}],
		"checks":[{"name":"system","path":"/api/health/system"}],
		"topics":["sample.thing.done"]}`, "")
	notFound := declares(t, "", "")
	garbage := declares(t, "<html>definitely not json</html>", "")
	// A descriptor that cannot name its service describes nothing.
	anonymous := declares(t, `{"kind":"addon"}`, "")

	var sources []capabilitySource
	for i, addr := range []string{
		valid.URL, notFound.URL, garbage.URL, anonymous.URL,
		"http://127.0.0.1:1", // dead host: must cost its timeout, not the call
	} {
		sources = append(sources, readAt(addr, fmt.Sprint("app", i)))
	}
	got, unread := readDescriptors(context.Background(), sources, &discoveryNotes{})
	if len(unread) != 0 {
		t.Errorf("an addon that does not answer is normal: the reading is whole: %v", unread)
	}
	if len(got) != 1 {
		t.Fatalf("want exactly the one descriptor that can be read, got %d: %+v", len(got), got)
	}
	d := got[0].d
	if d.Service != "sample-addon" || d.Kind != "addon" || len(d.Commands) != 1 || len(d.Checks) != 1 || got[0].version != 1 {
		t.Fatalf("descriptor did not survive intact: %+v", got[0])
	}
}

// No addon must serialize as an empty list, not null — zae decodes services
// as a slice and "null" is the kind of edge that becomes a panic in somebody
// else's client.
func TestTheDocumentOfVersion1WithoutAddonsHoldsAnEmptyList(t *testing.T) {
	in := newInstance(t, config.Config{})
	found := in.read()
	if !bytes.Contains(found.v1, []byte(`"services":[]`)) {
		t.Fatalf("want an empty list of services, got %s", found.v1)
	}
}

// discoveryDoc renders the document of version 1 for one configuration,
// cache cleared so the previous test's answer cannot stand in for this one's.
func discoveryDoc(t *testing.T, cfg config.Config) map[string]any {
	t.Helper()
	in := newInstance(t, cfg)
	var doc map[string]any
	if err := json.Unmarshal(in.read().v1, &doc); err != nil {
		t.Fatalf("discovery document is not JSON: %v", err)
	}
	return doc
}

// The CLI cannot guess where to sign in: a shared realm registers
// per-instance clients and the issuer may sit under a path prefix. So a
// configured instance says both — and says nothing when there is nothing to
// sign in to, which is what an older portal looks like to a CLI.
func TestCLIDiscoveryAdvertisesAuth(t *testing.T) {
	doc := discoveryDoc(t, config.Config{
		OIDCIssuer:  "https://media.example.org/auth/realms/zaentrum",
		CLIClientID: "zae",
	})
	auth, ok := doc["auth"].(map[string]any)
	if !ok {
		t.Fatalf("want an auth object, got %#v", doc["auth"])
	}
	if auth["issuer"] != "https://media.example.org/auth/realms/zaentrum" || auth["clientId"] != "zae" {
		t.Fatalf("auth does not carry issuer + clientId: %#v", auth)
	}
	// Backwards compatible: everything a v1 client already reads is unchanged.
	if doc["capabilityVersion"] != float64(1) {
		t.Fatalf("capabilityVersion changed: %#v", doc["capabilityVersion"])
	}
	if _, ok := doc["services"].([]any); !ok {
		t.Fatalf("services must stay a list: %#v", doc["services"])
	}

	// An operator may register the client under another name.
	doc = discoveryDoc(t, config.Config{OIDCIssuer: "https://media.example.org/auth/realms/zaentrum", CLIClientID: "zae-cli"})
	if auth, _ := doc["auth"].(map[string]any); auth["clientId"] != "zae-cli" {
		t.Fatalf("PORTAL_CLI_CLIENT_ID ignored: %#v", doc["auth"])
	}
}

func TestCLIDiscoveryOmitsAuthWhenThereIsNothingToSignInTo(t *testing.T) {
	for _, cfg := range []config.Config{
		{}, // no issuer configured
		{OIDCIssuer: "https://media.example.org/auth/realms/zaentrum", AuthDisabled: true}, // dev: everyone is an admin
	} {
		if doc := discoveryDoc(t, cfg); doc["auth"] != nil {
			t.Fatalf("want no auth field for %+v, got %#v", cfg, doc["auth"])
		}
	}
}
