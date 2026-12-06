package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
			docs[i] = in.api.discover(context.Background())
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

// R.C23: a descriptor that is not shaped as one is left out: a service that
// is not called by one word of lowercase letters, digits and hyphens that
// starts with a letter — so none is another's name in capitals, in another
// script's letters or with a space after it — an input whose in or type, or
// a role, is none the descriptor knows, and a command that is not named in
// one to three such words. A command of version 1 is named in one.
func TestRC23ADescriptorThatIsNotShapedAsOneIsLeftOut(t *testing.T) {
	fullWidth := string([]rune{0xff50, 0xff4f, 0xff52, 0xff54, 0xff41, 0xff4c}) // "portal", in full-width letters
	for _, service := range []string{
		"Portal", "PORTAL", "portal ", " portal", "por tal", "portal" + string(rune(0x200b)), fullWidth, "p" + string(rune(0x043e)) + "rtal",
		"catalog" + string(rune(0x00a0)), "1sample", "-sample", "sample_x", "sample.x", "sample/x", "s\tample", "Sample",
	} {
		t.Run(fmt.Sprintf("the service %q", service), func(t *testing.T) {
			for version, descriptor := range map[int]string{
				1: fmt.Sprintf(`{"service": %q, "commands": [{"name": "list", "method": "GET", "path": "/api/x"}]}`, service),
				2: fmt.Sprintf(`{"capabilityVersion": 2, "service": %q, "commands": [{"name": "list", "method": "GET", "path": "/api/x"}]}`, service),
			} {
				v1, v2 := descriptor, ""
				if version == 2 {
					v1, v2 = "", descriptor
				}
				addon := declares(t, v1, v2)
				in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
				d1, d2 := in.documents()
				if len(d1.Services) != 0 || len(d2.Services) != 1 || d2.Services[0].Kind != "platform" {
					t.Errorf("version %d: a service so called is left out: %v, %v", version, d1.names(), d2.names())
				}
				if said := in.said(); !strings.Contains(said, "is no name of lowercase letters") || strings.Count(said, "\n") != 0 {
					t.Errorf("version %d: the log says why, on one line: %q", version, said)
				}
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

	named := func(version int, name string) (v1, v2 string) {
		if version == 1 {
			return fmt.Sprintf(`{"service": "sample", "commands": [{"name": %q, "method": "GET", "path": "/api/x"}]}`, name), ""
		}
		return "", fmt.Sprintf(`{"capabilityVersion": 2, "service": "sample", "commands": [{"name": %q, "method": "GET", "path": "/api/x"}]}`, name)
	}
	for _, name := range []string{"", "People", "people  add", " people", "people ", "people\tadd", "a b c d", "people_add", "people.add", "people/add",
		"people add" + string(rune(0x200b)), "pe" + string(rune(0x043e)) + "ple", "--help", "people --yes" + string(rune(0x3000))} {
		for _, version := range []int{1, 2} {
			t.Run(fmt.Sprintf("the command %q of version %d", name, version), func(t *testing.T) {
				v1, v2 := named(version, name)
				addon := declares(t, v1, v2)
				in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
				in.leftOutOfBoth("sample", "is not named in one")
			})
		}
	}
	for _, name := range []string{"people", "people add", "people add many", "re-encode", "2fa reset", "x"} {
		_, v2 := named(2, name)
		isKept(t, v2)
	}
}

// R.C23: the document of version 1 holds no command whose name has more than
// one word, whichever descriptor it comes from. A command of version 1 is
// one word, as its CLI takes one: a descriptor of version 1 that names a
// command in two is left out, and its other commands with it.
func TestRC23ADescriptorOfVersion1NamesACommandInOneWord(t *testing.T) {
	const descriptor = `{"service": "sample", "commands": [
	  {"name": "list", "summary": "", "method": "GET", "path": "/api/things"},
	  {"name": "things add", "summary": "", "method": "POST", "path": "/api/things"}]}`
	for name, at := range map[string]*declaring{
		"at the path of version 1": declares(t, descriptor, ""),
		"at the path of version 2": declares(t, "", descriptor),
	} {
		in := newInstance(t, config.Config{}, proxied("sample", at.URL))
		in.leftOutOfBoth("sample", `its command "things add" is not named in one word`)
		v1, _ := in.documents()
		for _, s := range v1.Services {
			for _, c := range s.Commands {
				if strings.ContainsAny(c.Name, " \t") {
					t.Errorf("%s: the document of version 1 holds %q", name, c.Name)
				}
			}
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
// query, no fragment, no user. One of version 2 is read under that path,
// where the app's commands go; one of version 1 at the origin, where it was
// always read, once for the apps that share it.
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
	want := map[string]bool{
		"/two" + wellKnownCapabilityV2: true, "/a" + wellKnownCapabilityV2: true, "/b" + wellKnownCapabilityV2: true, wellKnownCapabilityV2: true,
		wellKnownCapability: true,
	}
	asked := got.all()
	if len(asked) != len(want) {
		t.Errorf("each address is asked once for version 2, and the origin once for version 1: %v", asked)
	}
	for _, uri := range asked {
		if !want[uri] {
			t.Errorf("a read at %q: an address is a scheme, a host and a path, and no query", uri)
		}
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

	// An install reads both paths under the address as it was typed, its
	// scheme, host and path — the path of version 1 too, as it always did.
	got.mu.Lock()
	got.requests = nil
	got.mu.Unlock()
	if _, err := fetchManifest(context.Background(), strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)+"/two?token=not-a-real-one#part"); err != nil {
		t.Errorf("an install at an address with a path: %v", err)
	}
	if _, err := fetchManifest(context.Background(), srv.URL+"/a/?x=1"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("an install reads the path of version 1 under the address typed, where this service serves none: %v", err)
	}
	for _, uri := range got.all() {
		if strings.ContainsAny(uri, "?#") {
			t.Errorf("an install's read at %q carries a query", uri)
		}
	}
	if asked := strings.Join(got.all(), " "); asked != "/two"+wellKnownCapabilityV2+" /a"+wellKnownCapabilityV2+" /a"+wellKnownCapability {
		t.Errorf("an install's reads: %s", asked)
	}
}
