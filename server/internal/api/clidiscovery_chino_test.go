package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
)

// chino-api is the third service of the platform that declares commands
// (zaentrum/chino-api#66): portal-api reads its descriptor where it reaches
// chino-api already, and names it `chino`, at /api.

// chinoDescriptor is what chino-api serves, byte for byte: its
// internal/http/capability.json.
func chinoDescriptor(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/chino-capability-v2.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// otherServices are the services of a document but chino, each as it is
// written.
func otherServices(t *testing.T, doc []byte) []string {
	t.Helper()
	var raw struct {
		Services []json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal(doc, &raw); err != nil {
		t.Fatalf("the document is not JSON: %v (%s)", err, doc)
	}
	var out []string
	for _, s := range raw.Services {
		var head struct {
			Service string `json:"service"`
		}
		if err := json.Unmarshal(s, &head); err != nil {
			t.Fatal(err)
		}
		if head.Service != "chino" {
			out = append(out, string(s))
		}
	}
	return out
}

// heads are the starts of services as they are written, for a failure to show.
func heads(services []string) string {
	out := make([]string, len(services))
	for i, s := range services {
		out[i] = s[:min(len(s), 90)]
	}
	return strings.Join(out, " | ")
}

// chino-api's descriptor is in the document of version 2 as the platform's,
// at /api: its two commands, each on a path of chino-api's. The document of
// version 1, which holds no platform service, stays as it is. Without an
// address for chino-api the platform knows no such service.
func Test66ChinosCommandsAreTheDocuments(t *testing.T) {
	chino := declares(t, "", chinoDescriptor(t))
	in := newInstance(t, config.Config{ChinoAPIURL: chino.URL})
	found := in.read()
	_, v2 := in.documents()
	got := v2.service("chino")
	if got == nil || got.Kind != "platform" || got.Base != "/api" || got.CapabilityVersion != 2 || got.ProxyKey != "" {
		t.Fatalf("chino is the platform's, at /api: %+v; the log says %s", got, in.said())
	}
	want := map[string]string{
		"accounts gone":        "GET /v1/admin/accounts/gone",
		"accounts gone delete": "DELETE /v1/admin/accounts/{account}/gone",
	}
	have := map[string]string{}
	for _, c := range got.Commands {
		have[c.Name] = c.Method + " " + c.Path
	}
	if !reflect.DeepEqual(have, want) {
		t.Errorf("chino's commands: %v, want %v", have, want)
	}
	if delete := got.command("accounts gone delete"); delete == nil || len(delete.Confirm) == 0 || len(delete.Params) != 1 {
		t.Errorf("the deletion keeps its question and its input: %+v", delete)
	}
	if chino.asked(wellKnownCapabilityV2) != 1 || chino.asked(wellKnownCapability) != 0 {
		t.Errorf("chino-api is asked once, for its descriptor: %s", chino.places())
	}

	without := newInstance(t, config.Config{}).read()
	if namedIn(t, without.v2, "chino") != "" {
		t.Errorf("without an address the document names no chino: %s", without.v2)
	}
	if string(found.v1) != string(without.v1) {
		t.Errorf("the document of version 1 stays as it is:\n got %s\nwant %s", found.v1, without.v1)
	}
}

// Whatever chino-api serves or fails to, every other service of the document
// is as it is on a platform that reads nothing of chino-api, and chino is
// named as its answer says: not at all where it serves no descriptor, as a
// chino-api from before it; as not answered; or as left out.
func Test66AChinoAPIThatIsAwayOldOrWrongLeavesTheOthersAsTheyAre(t *testing.T) {
	was := chinoReadTimeout
	chinoReadTimeout = 150 * time.Millisecond
	defer func() { chinoReadTimeout = was }()
	release := make(chan struct{})
	defer close(release)

	served := func(h http.HandlerFunc) string {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	down := gone.URL
	gone.Close()
	real := chinoDescriptor(t)
	changed := func(old, new string) string {
		if !strings.Contains(real, old) {
			t.Fatalf("the descriptor holds no %s", old)
		}
		return served(page(strings.Replace(real, old, new, 1)))
	}

	const (
		noAnswer = `{"service":"chino","kind":"platform","answered":false,"why":"no answer"}`
		leftOut  = `{"service":"chino","kind":"platform","answered":false,"why":"left out"}`
	)
	catalog := declares(t, "", catalogV2)
	addon := declares(t, "", addonV2)
	cfg := config.Config{KatalogManagerURL: catalog.URL}
	plain := newInstance(t, cfg, proxied("sample", addon.URL)).read()

	for name, c := range map[string]struct {
		at, want, said string
	}{
		"old: it knows no such path":    {at: served(http.NotFound)},
		"old: it takes no caller there": {at: served(status(http.StatusUnauthorized))},
		"a page for every path":         {at: served(page("<!doctype html><title>chino</title>"))},
		"nothing at all":                {at: served(status(http.StatusOK))},
		"an address without a host":     {at: "-"},
		"down":                          {at: down, want: noAnswer},
		"answering 500":                 {at: served(status(http.StatusInternalServerError)), want: noAnswer},
		"answering 503":                 {at: served(status(http.StatusServiceUnavailable)), want: noAnswer},
		"slow": {at: served(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}), want: noAnswer},
		"an object that is no descriptor": {at: served(page(`{"status":"UP"}`)), want: leftOut, said: "it names no service"},
		"JSON that does not end":          {at: served(page(`{"capabilityVersion": 2, "service": "chino", "commands": [`)), want: leftOut},
		"commands that are no list":       {at: served(page(`{"capabilityVersion": 2, "service": "chino", "commands": "all"}`)), want: leftOut},
		"past its bound":                  {at: served(page(`{"service": "chino", "version": "` + strings.Repeat("x", platformDescriptorLimit) + `"}`)), want: leftOut, said: "larger than"},
		"a redirect": {at: served(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, addon.URL+r.URL.Path, http.StatusFound)
		}), want: leftOut, said: "redirect"},
		"calls itself portal":       {at: changed(`"service": "chino"`, `"service": "portal"`), want: leftOut, said: "calls itself"},
		"calls itself catalog":      {at: changed(`"service": "chino"`, `"service": "catalog"`), want: leftOut, said: "calls itself"},
		"names the base of another": {at: changed(`"base": "/api"`, `"base": "/api/portal"`), want: leftOut, said: "another base than its own"},
	} {
		t.Run(name, func(t *testing.T) {
			with := cfg
			with.ChinoAPIURL = c.at
			in := newInstance(t, with, proxied("sample", addon.URL))
			found := in.read()
			if got := namedIn(t, found.v2, "chino"); got != c.want {
				t.Errorf("chino in the document:\n got %s\nwant %s\nthe log says %s", got, c.want, in.said())
			}
			if got, want := otherServices(t, found.v2), otherServices(t, plain.v2); !reflect.DeepEqual(got, want) {
				t.Errorf("the other services are as they were:\n got %s\nwant %s", heads(got), heads(want))
			}
			if string(found.v1) != string(plain.v1) {
				t.Errorf("the document of version 1 is as it was:\n got %s\nwant %s", found.v1, plain.v1)
			}
			if c.said != "" && !strings.Contains(in.said(), c.said) {
				t.Errorf("the log says why (%q): %s", c.said, in.said())
			}
		})
	}
}

// A chino-api that does not answer costs a reading no more than an addon that
// does not: the two paths of its descriptor are read within one bound, which
// is not past an addon's.
func Test66AChinoAPIThatDoesNotAnswerCostsNoMoreThanAnAddon(t *testing.T) {
	if chinoReadTimeout > addonReadTimeout {
		t.Errorf("chino-api's read is bounded by %s, past an addon's %s", chinoReadTimeout, addonReadTimeout)
	}
	was := chinoReadTimeout
	chinoReadTimeout = 300 * time.Millisecond
	defer func() { chinoReadTimeout = was }()
	release := make(chan struct{})
	defer close(release)

	// slow answers each of its paths after delay, with no descriptor at the
	// first.
	slow := func(delay time.Duration) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
				return
			case <-r.Context().Done():
				return
			case <-time.After(delay):
			}
			http.NotFound(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for name, delay := range map[string]time.Duration{
		"no answer":                            time.Hour,
		"each path in time, both together not": 200 * time.Millisecond,
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t, config.Config{ChinoAPIURL: slow(delay)})
			began := time.Now()
			found := in.read()
			if took := time.Since(began); took > 2*time.Second {
				t.Errorf("the reading took %s with a bound of %s", took, chinoReadTimeout)
			}
			if got := namedIn(t, found.v2, "chino"); !strings.Contains(got, `"why":"no answer"`) {
				t.Errorf("chino is named as not answered: %q", got)
			}
		})
	}
}

// keeping is a service that keeps every request made to it.
type keeping struct {
	URL  string
	mu   sync.Mutex
	seen []*http.Request
}

func keeps(t *testing.T, v2 string) *keeping {
	t.Helper()
	s := &keeping{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Clone(r.Context()))
		s.mu.Unlock()
		if r.URL.Path != wellKnownCapabilityV2 || v2 == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(v2))
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// requests are those made so far.
func (s *keeping) requests() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*http.Request(nil), s.seen...)
}

// sent are the names of the headers of every request, sorted.
func (s *keeping) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := map[string]bool{}
	for _, r := range s.seen {
		for name := range r.Header {
			names[name] = true
		}
	}
	out := []string{}
	for name := range names {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// chino-api's descriptor is read as katalog-manager's is: a GET with no
// bearer, no cookie and not the account deletion token, whatever the request
// that asks for the document carries and whatever the address holds beside
// its host.
func Test66ReadingChinosDescriptorSendsNoSecretAndNobodysToken(t *testing.T) {
	chino, catalog := keeps(t, chinoDescriptor(t)), keeps(t, catalogV2)
	address := strings.Replace(chino.URL, "http://", "http://someone:secret-word@", 1) + "?token=secret-query#secret-fragment"
	in := newInstance(t, config.Config{ChinoAPIURL: address, KatalogManagerURL: catalog.URL, AccountDeletionToken: "secret-deletion"})
	r := httptest.NewRequest(http.MethodGet, "/api/portal/cli/discovery?capabilityVersion=2&token=secret-of-the-caller", nil)
	r.Header.Set("Authorization", "Bearer secret-bearer")
	r.Header.Set("Cookie", "session=secret-cookie")
	r.Header.Set("X-Account-Deletion-Token", "secret-deletion")
	rec := httptest.NewRecorder()
	in.api.cliDiscovery(rec, r)
	if namedIn(t, rec.Body.Bytes(), "chino") == "" {
		t.Fatalf("chino was read: %s", rec.Body)
	}
	asked := chino.requests()
	if len(asked) == 0 {
		t.Fatal("chino-api was asked nothing")
	}
	for _, q := range asked {
		if q.Method != http.MethodGet || q.URL.Path != wellKnownCapabilityV2 || q.URL.RawQuery != "" || q.ContentLength != 0 {
			t.Errorf("chino-api is asked for its descriptor and nothing else: %s %s", q.Method, q.URL)
		}
		for name, values := range q.Header {
			if name == "Authorization" || name == "Cookie" || strings.Contains(strings.Join(values, " "), "secret") {
				t.Errorf("chino-api was sent %s: %v", name, values)
			}
		}
		if q.Header.Get("X-Account-Deletion-Token") != "" {
			t.Errorf("chino-api was sent the account deletion token")
		}
	}
	if got, want := chino.sent(), catalog.sent(); !reflect.DeepEqual(got, want) {
		t.Errorf("chino-api is sent the headers katalog-manager is: %v, want %v", got, want)
	}
}

// The name chino is the platform service's: an addon whose descriptor calls
// itself so is left out of the document of version 2, whether or not the
// platform reads a chino-api of its own, and never stands in for one that did
// not answer. The document of version 1, whose CLI keeps no such word, holds
// it as before. The log says why, and an install refuses it with the reason.
func Test66TheNameChinoIsThePlatformServices(t *testing.T) {
	for _, version := range []struct{ name, v1, v2, command string }{
		{name: "version 1", v1: strings.Replace(addonV1, `"service": "sample"`, `"service": "chino"`, 1), command: "list"},
		{name: "version 2", v2: strings.Replace(addonV2, `"service": "sample"`, `"service": "chino"`, 1), command: "things"},
	} {
		addon := declares(t, version.v1, version.v2)
		for platform, at := range map[string]string{
			"no chino-api":                "",
			"chino-api with its own":      declares(t, "", chinoDescriptor(t)).URL,
			"chino-api from before":       declares(t, "", "").URL,
			"chino-api that is not there": "http://127.0.0.1:1",
		} {
			t.Run(version.name+", "+platform, func(t *testing.T) {
				in := newInstance(t, config.Config{ChinoAPIURL: at}, proxied("helper", addon.URL))
				v1, v2 := in.documents()
				for _, s := range v2.Services {
					if s.Service == "chino" && (s.Kind != "platform" || s.command(version.command) != nil) {
						t.Errorf("the addon takes the platform's name: %+v", s)
					}
				}
				if platform == "chino-api with its own" {
					if got := v2.service("chino"); got == nil || got.command("accounts gone") == nil {
						t.Errorf("the platform's chino keeps its commands beside an addon of its name: %v; %s", v2.names(), in.said())
					}
				}
				if want := "no answer"; platform == "chino-api that is not there" && v2.Unanswered["chino"] != want {
					t.Errorf("the platform's chino is named as not answered, not replaced: %v", v2.Unanswered)
				}
				if got := v1.service("chino"); got == nil || got.Kind != "addon" || got.ProxyKey != "helper" || got.command(version.command) == nil {
					t.Errorf("a CLI of version 1 still runs the addon's commands: %v", v1.names())
				}
				if said := in.said(); !strings.Contains(said, `"chino"`) || !strings.Contains(said, "left out of the document of version 2: it calls itself by a platform service's name") {
					t.Errorf("the log says the addon is left out, and why: %s", said)
				}
			})
		}
		var d Descriptor
		if err := json.Unmarshal([]byte(version.v1+version.v2), &d); err != nil {
			t.Fatal(err)
		}
		d.CapabilityVersion = 0
		if version.v2 != "" {
			d.CapabilityVersion = 2
		}
		if _, err := planAddon("http://chino:8080", d, "apps", ""); err == nil || !strings.Contains(err.Error(), "a platform service's name") {
			t.Errorf("%s: an install of an addon called chino is refused with the reason: %v", version.name, err)
		}
	}
}

// chino-api's base holds the bases of the other two platform services under
// it. A descriptor of chino-api that declares a path there, or one whose first
// segment an input could fill, is left out whole: zae would send an admin's
// bearer to another service than the one that declared the command.
func Test66ChinosPathsStayWithChinoAPI(t *testing.T) {
	const command = `{"capabilityVersion": 2, "service": "chino", "commands": [
	  {"name": "one", "summary": "one", "method": "GET", "path": "PATH"}]}`
	for name, document := range map[string]string{
		"portal-api's":               strings.Replace(command, "PATH", "/portal/people", 1),
		"portal-api's base itself":   strings.Replace(command, "PATH", "/portal", 1),
		"portal-api's, with a query": strings.Replace(command, "PATH", "/portal?limit=1", 1),
		"katalog-manager's":          strings.Replace(command, "PATH", "/manage/graphql", 1),
		"spelled percent-encoded":    strings.Replace(command, "PATH", "/%70ortal/people", 1),
		"with a parameter after it":  strings.Replace(command, "PATH", "/portal;x/people", 1),
		"filled by an input":         strings.Replace(command, "PATH", "/{where}/people", 1),
		"begun by an input":          strings.Replace(command, "PATH", "/por{rest}/people", 1),
		"a command of version 1":     strings.Replace(strings.Replace(command, "PATH", "/portal/people", 1), `"capabilityVersion": 2,`, "", 1),
		"the path of a plan":         strings.Replace(command, `"path": "PATH"`, `"path": "/v1/x", "confirm": {"plan": {"path": "/portal/people"}}`, 1),
		"the path of a wait":         strings.Replace(command, `"path": "PATH"`, `"path": "/v1/x", "wait": {"read": {"path": "/manage/x"}, "until": {"path": "state", "is": ["done"]}}`, 1),
		"the path of a stream":       strings.Replace(command, `"path": "PATH"`, `"path": "/v1/x", "output": {"follow": {"stream": "/portal/events"}}`, 1),
		"the path of a check":        `{"capabilityVersion": 2, "service": "chino", "checks": [{"name": "x", "path": "/portal/people"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			// A descriptor of version 1 is served at its own path.
			chino := declares(t, "", document)
			if !strings.Contains(document, "capabilityVersion") {
				chino = declares(t, document, "")
			}
			in := newInstance(t, config.Config{ChinoAPIURL: chino.URL})
			found := in.read()
			if got := namedIn(t, found.v2, "chino"); got != `{"service":"chino","kind":"platform","answered":false,"why":"left out"}` {
				t.Errorf("chino's descriptor is left out: %s", got)
			}
			if !strings.Contains(in.said(), "not held to chino-api") {
				t.Errorf("the log says why: %s", in.said())
			}
		})
	}
	// Its own stay: a segment that only starts like another's, an input later
	// in the path, the root.
	for _, path := range []string{"/v1/admin/accounts/{account}/gone", "/portals", "/managed/x", "/v1/portal", "/config", "/"} {
		chino := declares(t, "", strings.Replace(command, "PATH", path, 1))
		_, v2 := newInstance(t, config.Config{ChinoAPIURL: chino.URL}).documents()
		if v2.service("chino") == nil {
			t.Errorf("%s is chino-api's own, and stays", path)
		}
	}
	// The rule is chino-api's alone: under /api/manage there is nobody else.
	catalog := declares(t, "", strings.Replace(strings.Replace(command, "chino", "catalog", 1), "PATH", "/portal/x", 1))
	if _, v2 := newInstance(t, config.Config{KatalogManagerURL: catalog.URL}).documents(); v2.service("catalog") == nil {
		t.Errorf("katalog-manager's paths are held to the rule of a path alone")
	}
}
