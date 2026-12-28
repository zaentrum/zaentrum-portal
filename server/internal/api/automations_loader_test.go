package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What the loading of what ships keeps to: when it loads, from which reading,
// and what a route does not wait for.

// await waits for what happens beside the test.
func await(t *testing.T, what string, holds func() bool) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); !holds(); {
		if time.Now().After(until) {
			t.Fatal("never: " + what)
		}
		tick := time.NewTimer(20 * time.Millisecond)
		<-tick.C
	}
}

// running runs the loader until the test ends.
func (e *autoEnv) running() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a := e.api
	go func() { a.RunAutomations(ctx); close(done) }()
	e.t.Cleanup(func() { cancel(); <-done })
}

// short sets a variable for one test.
func short[T any](t *testing.T, v *T, to T) {
	was := *v
	*v = to
	t.Cleanup(func() { *v = was })
}

func (e *autoEnv) approveByHand(name string) {
	e.t.Helper()
	if err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		row, err := tx.Get(name)
		if err != nil {
			return err
		}
		return tx.Approve(store.AutomationApproval{Name: name, Number: row.LastNumber, Declared: "{}", DeclaredHash: "h", By: "first",
			At: e.clock()})
	}); err != nil {
		e.t.Fatal(err)
	}
}

// An approval does not outlive its addon: whatever removes the addon's row
// removes what it brought in the same change, so another under the same key
// has no approval of anybody's.
func TestAutomationsApprovalGoesWithTheAddon(t *testing.T) {
	for _, path := range []string{"/addons/example", "/apps/example"} {
		t.Run(path, func(t *testing.T) {
			e := newAutoEnv(t)
			sweep := flowOf("sweeping", "example sweep")
			e.install(e.code("sweep", sweep))
			if e.row("example.sweep") == nil {
				t.Fatal("not loaded")
			}
			e.approveByHand("example.sweep")
			if r := e.row("example.sweep"); r["state"] != "on" || r["approvedBy"] != "first" {
				t.Fatalf("approved: %v", r)
			}
			// Removed, and another installed before anything is loaded.
			e.asleep = true
			if rec := e.do(adminOne, "DELETE", path, nil); rec.Code >= 300 {
				t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
			}
			if r := e.row("example.sweep"); r["state"] != "removed" || r["approvedBy"] != nil {
				t.Errorf("right after: %v", r)
			}
			e.install(e.code("sweep", sweep))
			e.asleep = false
			if r := e.row("example.sweep"); r["state"] != "waiting" || r["approvedBy"] != nil {
				t.Errorf("another addon under the key: %v", r)
			}
		})
	}
}

// slow is an addon that answers its descriptor at once and its automations'
// files only when the test lets it.
type slow struct {
	release chan struct{}
	reads   atomic.Int32
	files   atomic.Int32
}

func (e *autoEnv) slowAddon(key string, files int) *slow {
	e.t.Helper()
	s := &slow{release: make(chan struct{})}
	list := []jsonMap{}
	for i := range files {
		list = append(list, jsonMap{"key": fmt.Sprintf("a%d", i), "path": fmt.Sprintf("/slow/%d", i), "sha256": "00"})
	}
	d := jsonMap{"capabilityVersion": 2, "service": key, "version": "1", "extends": jsonMap{"automations": list},
		"commands": []jsonMap{{"name": "items", "summary": "items", "method": "GET", "path": "/items"}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == wellKnownCapabilityV2:
			s.reads.Add(1)
			writeJSON(w, http.StatusOK, d)
		case strings.HasPrefix(r.URL.Path, "/slow/"):
			s.files.Add(1)
			select {
			case <-r.Context().Done():
			case <-s.release:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	var once sync.Once
	free := func() { once.Do(func() { close(s.release) }) }
	e.t.Cleanup(func() { free(); srv.Close() })
	if _, err := e.st.InstallAddon(context.Background(), store.AddonInstall{
		App:   model.App{Key: key, Title: key, Kind: "tool", Enabled: true, ProxyURL: srv.URL},
		Addon: model.Addon{Key: key, Manifest: []byte(`{"service":"` + key + `"}`), ManifestSHA256: "0"}}); err != nil {
		e.t.Fatal(err)
	}
	invalidateDiscovery()
	return s
}

// One slow addon holds up no page and no other addon.
func TestAutomationsOneSlowAddonHoldsUpNothing(t *testing.T) {
	e := newAutoEnv(t)
	short(t, &addonReadTimeout, 8*time.Second)
	short(t, &discoveryBuildTimeout, 20*time.Second)
	held := e.slowAddon("aslow", 3)
	e.install(e.code("sweep", flowOf("sweeping", "example sweep")))
	e.asleep = true
	e.running()
	await(t, "the file of the slow one is asked", func() bool { return held.files.Load() > 0 })
	at := time.Now()
	await(t, "the other addon is loaded", func() bool { return e.row("example.sweep") != nil })
	if took := time.Since(at); took > 4*time.Second {
		t.Errorf("behind the slow one: %s", took)
	}
}

// The files of one addon have one limit together, and those past it are read
// another time.
func TestAutomationsAllFilesOfOneAddonHaveOneLimit(t *testing.T) {
	e := newAutoEnv(t)
	short(t, &automationFilesTimeout, 400*time.Millisecond)
	held := e.slowAddon("aslow", 6)
	at := time.Now()
	e.api.loadNow(context.Background())
	if took := time.Since(at); took > 4*time.Second || held.files.Load() != 1 {
		t.Errorf("six slow files took %s, %d asked", took, held.files.Load())
	}
	e.asleep = true
	for i := range 6 {
		if got := e.leftOut(fmt.Sprintf("aslow.a%d", i)); got != `{"code":"unreadable"}` {
			t.Errorf("file %d: %q", i, got)
		}
	}
}

// A route reads the database and waits for no reading of the descriptors.
func TestAutomationsRoutesWaitForNoReading(t *testing.T) {
	e := newAutoEnv(t)
	short(t, &addonReadTimeout, 6*time.Second)
	short(t, &discoveryBuildTimeout, 7*time.Second)
	e.draft("mine", flowOf("mine", "catalog failed"))
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	if err := e.st.InsertApp(context.Background(), model.App{Key: "hand", Title: "hand", Kind: "tool", Enabled: true, ProxyURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	e.asleep = true
	for _, path := range []string{"/automations", "/automations/own.mine/draft"} {
		at := time.Now()
		e.must(200, "GET", path, nil)
		if took := time.Since(at); took > 3*time.Second {
			t.Errorf("%s waited %s", path, took)
		}
	}
}

// The loader loads from the reading that woke it and asks for no other while it
// does, however long it takes.
func TestAutomationsLoadingAsksForNoReading(t *testing.T) {
	e := newAutoEnv(t)
	short(t, &discoveryTTL, 100*time.Millisecond)
	short(t, &automationFilesTimeout, 700*time.Millisecond)
	held := e.slowAddon("aslow", 2)
	e.api.now = time.Now
	e.running()
	await(t, "the file of the slow one is asked", func() bool { return held.files.Load() > 0 })
	tick := time.NewTimer(1500 * time.Millisecond)
	<-tick.C
	if n := held.reads.Load(); n != 1 {
		t.Errorf("%d readings with nobody asking", n)
	}
}

// A file that could not be read is asked again after 1, 2, 5 and then every 10
// minutes, not at the next reading; one declared otherwise at once.
func TestAutomationsUnreadableFileIsAskedAgain(t *testing.T) {
	e := newAutoEnv(t)
	sweep := flowOf("sweeping", "example sweep")
	e.install(autoDeclares("sweep", sweep))
	asked := func() int {
		e.t.Helper()
		invalidateDiscovery()
		e.api.loadNow(context.Background())
		return e.addon.count("/automations/sweep.yaml")
	}
	e.asleep = true
	for i, step := range []struct {
		after time.Duration
		asked int
	}{
		{0, 1}, {0, 1}, {59 * time.Second, 1}, {time.Second, 2}, {119 * time.Second, 2}, {time.Second, 3},
		{299 * time.Second, 3}, {time.Second, 4}, {599 * time.Second, 4}, {time.Second, 5}, {599 * time.Second, 5}, {time.Second, 6},
	} {
		e.later(step.after)
		if got := asked(); got != step.asked {
			t.Fatalf("step %d, %s on: asked %d times, want %d", i, step.after, got, step.asked)
		}
	}
	if got := e.leftOut("example.sweep"); got != `{"code":"unreadable"}` {
		t.Errorf("left out: %q", got)
	}
	// Declared otherwise, it is asked at once.
	e.extend(autoDeclares("sweep", sweep+"# 2\n"))
	if got := asked(); got != 7 {
		t.Errorf("declared otherwise: %d", got)
	}
	// And once it is there, the next try loads it.
	e.addon.file("/automations/sweep.yaml", sweep+"# 2\n")
	if got := asked(); got != 7 {
		t.Errorf("before it is due: %d", got)
	}
	e.later(time.Minute)
	if got := asked(); got != 8 || e.row("example.sweep") == nil || e.leftOut("example.sweep") != "" {
		t.Errorf("the next try: asked %d, left out %q", got, e.leftOut("example.sweep"))
	}
}

// The next try is made with nobody asking: what is awaited is read from the
// database, as a route would have the descriptors read again.
func TestAutomationsTriesAgainByItself(t *testing.T) {
	e := newAutoEnv(t)
	short(t, &discoveryTTL, 50*time.Millisecond)
	short(t, &automationAgain, []time.Duration{200 * time.Millisecond})
	sweep := flowOf("sweeping", "example sweep")
	e.install(autoDeclares("sweep", sweep))
	e.asleep, e.api.now = true, time.Now
	e.running()
	await(t, "the file is asked", func() bool { return e.addon.count("/automations/sweep.yaml") > 0 })
	e.addon.file("/automations/sweep.yaml", sweep)
	await(t, "it is loaded", func() bool { return e.versions("example.sweep") == 1 })
}

// keptAsLeftOut says that the database has the one of that name as left out.
func (e *autoEnv) keptAsLeftOut(name string) bool {
	e.t.Helper()
	var n int
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM automation_left_out WHERE name = $1`, name).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n == 1
}

// One of the platform's that was left out for its problems is loaded again at
// each reading, and the descriptors are read for it with nobody asking; one
// with a fault waits for the next image.
func TestAutomationsLeftOutOfThePlatformIsLoadedAgain(t *testing.T) {
	newest := autoCommand("newest", "query", openRead("title"))
	t.Run("at a reading", func(t *testing.T) {
		e := newAutoEnv(t)
		e.shipped["faulty.yaml"] = shippedFile("flow: 1\n  title: x\n")
		e.ship("fresh", flowOf("fresh", "catalog newest"))
		if !strings.Contains(e.leftOut("zaentrum.fresh"), "not-offered") {
			t.Fatalf("left out: %q", e.leftOut("zaentrum.fresh"))
		}
		// A catalog that is silent says nothing of the command.
		e.catalog.set(true)
		if e.row("zaentrum.fresh") != nil {
			t.Fatal("loaded while the catalog was silent")
		}
		e.catalog.set(false)
		e.catalog.serve(catalogDescriptor(newest))
		if r := e.row("zaentrum.fresh"); r == nil || r["state"] != "waiting" || e.leftOut("zaentrum.fresh") != "" {
			t.Errorf("once the catalog has it: %v %q", r, e.leftOut("zaentrum.fresh"))
		}
		if e.leftOut("zaentrum.faulty") == "" || e.row("zaentrum.faulty") != nil {
			t.Error("the faulty one")
		}
	})
	t.Run("with nobody asking", func(t *testing.T) {
		e := newAutoEnv(t)
		short(t, &discoveryTTL, 50*time.Millisecond)
		short(t, &automationAgain, []time.Duration{200 * time.Millisecond})
		e.shipped["fresh.yaml"] = shippedFile(flowOf("fresh", "catalog newest"))
		e.start()
		e.asleep, e.api.now = true, time.Now
		e.running()
		await(t, "it is left out", func() bool { return e.keptAsLeftOut("zaentrum.fresh") })
		e.catalog.serve(catalogDescriptor(newest))
		await(t, "it is loaded", func() bool { return e.versions("zaentrum.fresh") == 1 })
	})
	t.Run("not over a newer one", func(t *testing.T) {
		e := newAutoEnv(t)
		e.ship("fresh", flowOf("fresh", "catalog newest"))
		old := e.api
		e.ship("fresh", flowOf("fresher", "catalog failed"))
		e.catalog.serve(catalogDescriptor(append([]jsonMap{newest}, autoCommand("failed", "query", openRead()))...))
		old.loadNow(context.Background())
		if n := e.versions("zaentrum.fresh"); n != 1 {
			t.Errorf("%d versions: the older portal-api loaded its own again", n)
		}
	})
}

// A start beside changes of the automations takes no lock on their tables: it
// waits for none of them and none deadlocks with it.
func TestAutomationsStartBesideChanges(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("mine", flowOf("mine", "catalog failed"))
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, autoDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	// A publish that is under way: the automation's row is written, its version
	// not yet.
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE automations SET last_number = last_number + 1 WHERE name = 'own.mine'`); err != nil {
		t.Fatal(err)
	}
	start := func() error {
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return e.st.Migrate(bounded, db.Migrations, "zaentrum-admin")
	}
	if err := start(); err != nil {
		t.Fatalf("a start beside an open change: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO automation_versions (name, number, code, hash, created_at) VALUES ('own.mine', 1, 'x', 'h', now())`); err != nil {
		t.Fatal(err)
	}
	if err := start(); err != nil {
		t.Fatalf("beside an open insert: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var changes atomic.Int32
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if err := e.st.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
					if _, err := tx.Get("own.mine"); err != nil {
						return err
					}
					_, err := tx.AddVersion(store.AutomationVersion{Name: "own.mine", Code: "x", Hash: "h", CreatedAt: e.clock()})
					return err
				}); err != nil {
					t.Errorf("a change beside a start: %v", err)
					return
				}
				changes.Add(1)
			}
		}()
	}
	await(t, "changes run", func() bool { return changes.Load() > 0 })
	for range 10 {
		if err := start(); err != nil {
			t.Errorf("a start under writes: %v", err)
		}
	}
	close(stop)
	wg.Wait()
}

// A reading that began before the addon was loaded last, or before it was
// installed, changes nothing.
func TestAutomationsAnOlderReadingChangesNothing(t *testing.T) {
	e := newAutoEnv(t)
	from := func(found *discovered) {
		e.api.loadFrom(context.Background(), found)
		e.api.loads.running.Wait()
	}
	sweep := flowOf("sweeping", "example sweep")
	e.install()
	e.api.loadNow(context.Background())
	nothing, _ := e.api.discover(context.Background())
	e.extend(e.code("sweep", sweep))
	e.row("example.sweep")
	e.approveByHand("example.sweep")
	e.asleep = true
	// One that knows of no automation yet.
	from(nothing)
	if r := e.row("example.sweep"); r["state"] != "on" {
		t.Fatalf("an older reading took it away: %v", r)
	}
	// One of the addon as it was before it was removed and installed again.
	one, _ := e.api.discover(context.Background())
	if _, err := e.st.RemoveAddon(context.Background(), "example", ""); err != nil {
		t.Fatal(err)
	}
	e.install()
	from(one)
	if r := e.row("example.sweep"); r["state"] != "removed" {
		t.Errorf("a reading from before the install brought it back: %v", r)
	}
}

// An app that was read and said nothing is silent: none of its commands is
// gone, whether an admin added it by hand or an addon declared no command when
// it was installed, or declared some.
func TestAutomationsSilentAppIsNoCommandGone(t *testing.T) {
	e := newAutoEnv(t)
	silent := func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", http.StatusServiceUnavailable) }
	app := func(key string) model.App {
		srv := httptest.NewServer(http.HandlerFunc(silent))
		t.Cleanup(srv.Close)
		return model.App{Key: key, Title: key, Kind: "tool", Enabled: true, ProxyURL: srv.URL}
	}
	if err := e.st.InsertApp(context.Background(), app("hand")); err != nil {
		t.Fatal(err)
	}
	for key, manifest := range map[string]string{"older": `{"service":"older"}`,
		"newer": `{"service":"newer","commands":[{"name":"x","summary":"x","method":"GET","path":"/x"}]}`} {
		if _, err := e.st.InstallAddon(context.Background(), store.AddonInstall{App: app(key),
			Addon: model.Addon{Key: key, Manifest: []byte(manifest), ManifestSHA256: "0"}}); err != nil {
			t.Fatal(err)
		}
	}
	// One whose app is switched off is not read at all.
	off := app("off")
	off.Enabled = false
	if _, err := e.st.InstallAddon(context.Background(), store.AddonInstall{App: off, Addon: model.Addon{Key: "off",
		Manifest: []byte(`{"service":"off","commands":[{"name":"x","summary":"x","method":"GET","path":"/x"}]}`), ManifestSHA256: "0"}}); err != nil {
		t.Fatal(err)
	}
	invalidateDiscovery()
	for _, key := range []string{"hand", "older", "newer", "off"} {
		e.draft(key, flowOf(key, key+" x"))
		if got := problemCodes(e.must(200, "GET", "/automations/own."+key+"/draft", nil)); got != "no-answer" {
			t.Errorf("%s: %q", key, got)
		}
	}
	// One of an addon's that calls it is loaded all the same.
	e.install(e.code("sweep", flowOf("sweeping", "hand x")))
	if e.row("example.sweep") == nil {
		t.Errorf("left out: %q", e.leftOut("example.sweep"))
	}
}

// What the platform ships carries the platform's version.
func TestAutomationsPlatformRelease(t *testing.T) {
	e := newAutoEnv(t)
	e.release = "v1.4.0"
	e.ship("sweep", flowOf("sweep", "catalog failed"))
	if doc := e.must(200, "GET", "/automations/zaentrum.sweep", nil); doc["release"] != "v1.4.0" {
		t.Errorf("release: %v", doc["release"])
	}
}

// A version whose code can't be read says so in its own row and pages; the
// others are as they are.
func TestAutomationsOneUnreadableVersion(t *testing.T) {
	e := newAutoEnv(t)
	e.draft("good", flowOf("good", "catalog failed"))
	e.draft("bad", flowOf("bad", "catalog failed"))
	if err := e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
		_, err := tx.AddVersion(store.AutomationVersion{Name: "own.bad", Code: "flow: 1\n  x: y\n", Hash: "h", CreatedAt: e.clock()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.approveByHand("own.bad")
	if r := e.row("own.bad"); r == nil || r["state"] != "waiting" || r["fault"] == nil {
		t.Fatalf("its row: %v", r)
	}
	if e.row("own.good") == nil {
		t.Error("the other one")
	}
	if doc := e.must(200, "GET", "/automations/own.bad", nil); doc["fault"] == nil || doc["definition"] != nil {
		t.Errorf("its page: %v", doc)
	}
	if v := e.must(200, "GET", "/automations/own.bad/versions/1", nil); v["fault"] == nil || v["code"] != "flow: 1\n  x: y\n" {
		t.Errorf("its version: %v", v)
	}
}

// Only an addon's own name declares, and only its app's; what a command says
// for automations is held to.
func TestAutomationsWhoDeclaresAndWhatIsOpen(t *testing.T) {
	e := newAutoEnv(t)
	// A descriptor that calls itself otherwise than its app brings nothing.
	d := exampleDescriptor(e.code("sweep", flowOf("sweeping", "other sweep")))
	d["service"] = "other"
	e.install()
	e.addon.serve(d)
	if e.row("example.sweep") != nil || e.row("other.sweep") != nil {
		t.Error("another service's name brought automations")
	}

	mutation := []byte(`{"query":"mutation { x }"}`)
	auto := &automationDecl{Automation: true, Key: true}
	w := installationOf(&discovered{services: []Descriptor{
		{Service: "portal", Kind: "platform", Commands: []Command{
			{Name: "automations pause", Method: "POST", Auto: auto},
			{Name: "automations resume", Method: "POST", Auto: auto},
			{Name: "mail set", Method: "PATCH", Auto: auto},
			{Name: "storage", Method: "GET", Auto: auto},
			{Name: "backups list", Method: "GET", Auto: auto},
		}},
		{Service: "catalog", Kind: "platform", Commands: []Command{
			{Name: "keyed", Method: "POST", Body: mutation, Auto: auto},
			{Name: "unkeyed", Method: "POST", Body: mutation, Auto: &automationDecl{Automation: true}},
			{Name: "planned", Method: "GET", Auto: auto, Confirm: []byte(`{"plan":{"method":"POST","path":"/p"}}`)},
			{Name: "waited", Method: "GET", Auto: auto, Wait: []byte(`{"read":{"method":"POST","path":"/w"}}`)},
			{Name: "read", Method: "GET", Auto: auto, Confirm: []byte(`{"plan":{"path":"/p"}}`)},
			{Name: "filed", Method: "GET", Auto: auto, Params: []Param{{Name: "from", Type: "file"}}},
			{Name: "hidden", Method: "GET", Auto: auto, Params: []Param{{Name: "word", Secret: true}}},
			{Name: "tokened", Method: "POST", Body: []byte(`{"query":"mutation { x }","variables":{"t":"{plan.link.token}"}}`),
				Auto: &automationDecl{Automation: true, Key: true, Secrets: []string{"link"}}},
			{Name: "bound", Method: "POST", Confirm: []byte(`{"plan":{"path":"/p"},"bind":{"plan":"ids.of","query":"of"}}`),
				Auto: &automationDecl{Automation: true, Key: true, Secrets: []string{"ids.of"}}},
			{Name: "counted", Method: "POST", Body: []byte(`{"query":"mutation { x }","variables":{"n":"{plan.count}"}}`),
				Auto: &automationDecl{Automation: true, Key: true, Secrets: []string{"countless"}}},
			{Name: "garbled", Method: "GET", Auto: &automationDecl{Bad: true, Said: true}},
		}},
	}}, nil)
	for name, want := range map[string][2]string{
		"portal automations pause": {}, "portal automations resume": {}, "portal storage": {},
		"portal mail set": {"not-open", closedNotOpen}, "portal backups list": {"not-open", closedNotOpen},
		"catalog keyed": {}, "catalog unkeyed": {"not-open", closedNoKey}, "catalog planned": {"not-a-read", closedNotARead},
		"catalog waited": {"not-a-read", closedNotARead}, "catalog read": {}, "catalog counted": {},
		"catalog filed": {"not-open", closedFileInput}, "catalog hidden": {"not-open", closedSecretInput},
		"catalog tokened": {"not-open", closedTakesSecret}, "catalog bound": {"not-open", closedTakesSecret},
		"catalog garbled": {"not-open", closedDeclaration},
	} {
		if got := [2]string{w.inst.Commands[name].Closed, w.commands[name].Closed}; got != want {
			t.Errorf("%s: closed %q, want %q", name, got, want)
		}
	}
}
