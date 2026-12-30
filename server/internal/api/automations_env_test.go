package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/db"
	"github.com/zaentrum/zaentrum-portal/server/internal/auth"
	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
	"github.com/zaentrum/zaentrum-portal/server/internal/config"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The automations' tests run against a real database: one of their own beside
// the one PORTAL_TEST_DATABASE_URL names, as the packages' tests run side by
// side and the store's drop their tables. Without the variable they skip, unless
// CI is set: then they fail.

var autoDatabaseOnce sync.Once

// autoDSN names the database of these tests, made once.
func autoDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("PORTAL_TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("PORTAL_TEST_DATABASE_URL is not set in CI — the automations' tests would skip")
		}
		t.Skip("PORTAL_TEST_DATABASE_URL not set — skipping Postgres tests")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/") + "_api"
	autoDatabaseOnce.Do(func() {
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		var there bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&there); err != nil {
			t.Fatal(err)
		}
		if !there {
			if _, err := conn.Exec(ctx, `CREATE DATABASE `+pgx.Identifier{name}.Sanitize()); err != nil {
				t.Fatal(err)
			}
		}
	})
	u.Path = "/" + name
	return u.String()
}

// autoStore is a store on an empty database that the migrations made.
func autoStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	st, err := store.New(ctx, autoDSN(t), "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if _, err := st.Pool().Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	// The first start writes the database's numbers, as portal-api does.
	if _, met, err := runner.Meet(ctx, st); err != nil || met {
		t.Fatalf("the first start: %v %v", met, err)
	}
	// No app of the seed is read for a descriptor.
	if _, err := st.Pool().Exec(ctx, `UPDATE apps SET proxy_url = ''`); err != nil {
		t.Fatal(err)
	}
	return st
}

// autoFake is a service that serves a descriptor and files.
type autoFake struct {
	mu         sync.Mutex
	srv        *httptest.Server
	descriptor []byte
	files      map[string]string
	down       bool
	asked      map[string]int
	// gate, where it is set, keeps every answer back until it is closed.
	gate chan struct{}
	// call answers every other request, where it is set.
	call http.HandlerFunc
}

// hold keeps the service's answers back until release is called.
func (f *autoFake) hold() (release func()) {
	gate := make(chan struct{})
	f.mu.Lock()
	f.gate = gate
	f.mu.Unlock()
	return sync.OnceFunc(func() { close(gate) })
}

func newAutoFake(t *testing.T) *autoFake {
	f := &autoFake{files: map[string]string{}, asked: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		gate := f.gate
		f.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
			}
		}
		f.mu.Lock()
		f.asked[r.URL.Path]++
		file, ok := f.files[r.URL.Path]
		down, descriptor, call := f.down, f.descriptor, f.call
		f.mu.Unlock()
		switch {
		case down:
			http.Error(w, "down", http.StatusServiceUnavailable)
		case r.URL.Path == wellKnownCapabilityV2 && descriptor != nil:
			_, _ = w.Write(descriptor)
		case ok:
			_, _ = w.Write([]byte(file))
		case call != nil && !strings.HasPrefix(r.URL.Path, "/.well-known/"):
			call(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// serve sets what the service says, and has it read again.
func (f *autoFake) serve(descriptor any) {
	b, err := json.Marshal(descriptor)
	if err != nil {
		panic(err)
	}
	f.mu.Lock()
	f.descriptor = b
	f.mu.Unlock()
	invalidateDiscovery()
}

func (f *autoFake) set(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
	invalidateDiscovery()
}

func (f *autoFake) file(path, content string) {
	f.mu.Lock()
	f.files[path] = content
	f.mu.Unlock()
}

func (f *autoFake) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[path]
}

type jsonMap = map[string]any

// autoCommand is a command of a descriptor: a query or a mutation over GraphQL,
// open to automations as the fields given say.
func autoCommand(name, operation string, fields jsonMap) jsonMap {
	c := jsonMap{"name": name, "summary": name, "method": "POST", "path": "/query",
		"body": jsonMap{"query": operation + " { " + strings.ReplaceAll(name, " ", "_") + " }"}}
	for k, v := range fields {
		c[k] = v
	}
	return c
}

func openRead(data ...string) jsonMap {
	return jsonMap{"automation": true, "data": append([]string{}, data...), "letsGo": false, "secrets": []string{}}
}

func openChange(data ...string) jsonMap {
	f := openRead(data...)
	f["key"] = true
	return f
}

// catalogDescriptor is the catalog's, with the commands the samples call.
func catalogDescriptor(commands ...jsonMap) jsonMap {
	if commands == nil {
		commands = []jsonMap{
			autoCommand("failed", "query", openRead("title", "log")),
			autoCommand("retry all", "mutation", openChange()),
			autoCommand("rules", "query", nil),
		}
	}
	return jsonMap{"capabilityVersion": 2, "service": "catalog", "base": "/api/manage", "commands": commands}
}

// exampleDescriptor is an addon's, with one command and the automations it
// declares, each with its path and the checksum of the code.
func exampleDescriptor(automations ...jsonMap) jsonMap {
	d := jsonMap{"capabilityVersion": 2, "service": "example", "version": "1.2.0", "commands": []jsonMap{
		{"name": "items", "summary": "items", "method": "GET", "path": "/items", "automation": true, "data": []string{"title"}},
		{"name": "sweep", "summary": "sweep", "method": "POST", "path": "/sweep", "automation": true, "key": true, "data": []string{}},
	}}
	if automations != nil {
		d["extends"] = jsonMap{"automations": automations}
	}
	return d
}

func autoDeclares(key, code string) jsonMap {
	sum := sha256.Sum256([]byte(code))
	return jsonMap{"key": key, "path": "/automations/" + key + ".yaml", "sha256": hex.EncodeToString(sum[:])}
}

// flowOf is a flow that is in order: a hand's start and one action.
func flowOf(title, command string) string {
	return "flow: 1\ntitle: " + title + "\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: only\n\nsteps:\n  - id: only\n    kind: action\n    command: " +
		command + "\n"
}

type autoEnv struct {
	t              *testing.T
	st             *store.Store
	api            *API
	iss            *authtest.Issuer
	h              http.Handler
	catalog, addon *autoFake
	shipped        fstest.MapFS

	mu  sync.Mutex
	now time.Time
	// asleep: the loader has not caught up when a route is asked.
	asleep bool
	// release is the platform's version, "" where none is known.
	release string
	// on: the switch of each portal-api made from here on.
	on bool
}

func shippedFile(code string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(code)} }

var loadingNow sync.Map // *API → *sync.Mutex

// loadNow loads as the loader does at a reading, and waits for the addons.
func (a *API) loadNow(ctx context.Context) {
	one, _ := loadingNow.LoadOrStore(a, &sync.Mutex{})
	mu := one.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	found, ok := a.discover(ctx)
	if !ok {
		found = nil
	}
	a.loadFrom(ctx, found)
	a.loads.running.Wait()
}

var (
	adminOne = authtest.Person("zaentrum-web", "first", "zaentrum-admin")
	adminTwo = authtest.Person("zaentrum-web", "second", "zaentrum-admin")
)

func newAutoEnv(t *testing.T) *autoEnv {
	t.Helper()
	st := autoStore(t)
	discCache.mu.Lock()
	discCache.found, discCache.complete, discCache.building, discCache.said = nil, nil, nil, nil
	discCache.until = time.Time{}
	discCache.invalidated++
	discCache.mu.Unlock()
	t.Cleanup(func() {
		discCache.mu.Lock()
		discCache.found, discCache.complete, discCache.until = nil, nil, time.Time{}
		discCache.invalidated++
		discCache.mu.Unlock()
	})
	e := &autoEnv{t: t, st: st, iss: authtest.New(t), catalog: newAutoFake(t), addon: newAutoFake(t), shipped: fstest.MapFS{},
		now: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
	e.catalog.serve(catalogDescriptor())
	e.start()
	return e
}

// start makes a portal-api on the environment's database, as a second replica
// or one started again is made.
func (e *autoEnv) start() {
	e.t.Helper()
	cfg := config.Config{AdminRole: "zaentrum-admin", AddonRole: "zaentrum-addon", AdminClients: []string{"zaentrum-web", "zae"},
		KatalogManagerURL: e.catalog.srv.URL}
	cfg.AutomationsEnabled = e.on
	a := New(e.st, cfg, nil, nil, nil)
	a.now = e.clock
	a.loads.shipped = e.shipped
	a.loads.release = func(context.Context) string { return e.release }
	jwt, err := auth.NewJWTVerifier(context.Background(), e.iss.URL, "chino", cfg.AdminRole, false, false)
	if err != nil {
		e.t.Fatal(err)
	}
	r := chi.NewRouter()
	a.Register(r, auth.NewMiddleware(jwt, auth.Policy{AdminRole: cfg.AdminRole, AddonRole: cfg.AddonRole, AdminClients: cfg.AdminClients}))
	e.api, e.h = a, r
}

func (e *autoEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *autoEnv) later(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// ship puts a file into the platform's folder, and starts portal-api again, as
// an update of the platform does.
func (e *autoEnv) ship(key, code string) {
	e.t.Helper()
	files := fstest.MapFS{}
	for k, v := range e.shipped {
		files[k] = v
	}
	if code == "" {
		delete(files, key+".yaml")
	} else {
		files[key+".yaml"] = &fstest.MapFile{Data: []byte(code)}
	}
	e.shipped = files
	e.start()
	e.api.loadNow(context.Background())
}

var _ fs.FS = fstest.MapFS{}

// install records the example addon as an install does, and has it serve.
func (e *autoEnv) install(automations ...jsonMap) {
	e.t.Helper()
	d := exampleDescriptor(automations...)
	e.addon.serve(d)
	manifest, _ := json.Marshal(exampleDescriptor())
	_, err := e.st.InstallAddon(context.Background(), store.AddonInstall{
		App:   model.App{Key: "example", Title: "Example", Kind: "tool", Enabled: true, ProxyURL: e.addon.srv.URL},
		Addon: model.Addon{Key: "example", Manifest: manifest, ManifestSHA256: "0"},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	invalidateDiscovery()
}

// extend has the installed addon declare these.
func (e *autoEnv) extend(automations ...jsonMap) { e.addon.serve(exampleDescriptor(automations...)) }

// code puts the code of an addon's automation at its path and answers its
// declaration.
func (e *autoEnv) code(key, code string) jsonMap {
	e.addon.file("/automations/"+key+".yaml", code)
	return autoDeclares(key, code)
}

// do sends a request as claims (nil: nobody). Before one of the automations'
// routes the loader has caught up, as it does in the background.
func (e *autoEnv) do(claims map[string]any, method, target string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	if !e.asleep && strings.HasPrefix(target, "/automation") {
		e.api.loadNow(context.Background())
	}
	var raw []byte
	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(b)
	}
	req := httptest.NewRequest(method, "/api/portal"+target, bytes.NewReader(raw))
	if claims != nil {
		req.Header.Set("Authorization", "Bearer "+e.iss.Token(e.t, claims))
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// must sends a request as the first admin and takes status alone.
func (e *autoEnv) must(status int, method, target string, body any) jsonMap {
	e.t.Helper()
	return e.as(adminOne, status, method, target, body)
}

func (e *autoEnv) as(claims map[string]any, status int, method, target string, body any) jsonMap {
	e.t.Helper()
	rec := e.do(claims, method, target, body)
	if rec.Code != status {
		e.t.Fatalf("%s %s = %d %s, want %d", method, target, rec.Code, rec.Body, status)
	}
	out := jsonMap{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, target, err, rec.Body)
		}
	}
	return out
}

// refused is a request that is refused with a code; it answers the values.
func (e *autoEnv) refused(status int, code, method, target string, body any) jsonMap {
	e.t.Helper()
	out := e.must(status, method, target, body)
	if out["error"] != code {
		e.t.Fatalf("%s %s refused with %v, want %s", method, target, out, code)
	}
	values, _ := out["values"].(jsonMap)
	return values
}

// row is the automation of that name in the list, nil where it is not there.
func (e *autoEnv) row(name string) jsonMap {
	e.t.Helper()
	for _, x := range e.must(200, "GET", "/automations", nil)["automations"].([]any) {
		if r := x.(jsonMap); r["name"] == name {
			return r
		}
	}
	return nil
}

// leftOut is why the one of that name is left out, "" where it is not.
func (e *autoEnv) leftOut(name string) string {
	e.t.Helper()
	for _, x := range e.must(200, "GET", "/automations", nil)["leftOut"].([]any) {
		if r := x.(jsonMap); r["name"] == name {
			b, _ := json.Marshal(r["why"])
			return string(b)
		}
	}
	return ""
}

func (e *autoEnv) versions(name string) int {
	e.t.Helper()
	var n int
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM automation_versions WHERE name = $1`, name).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// draft makes one of the installation's own with the code and answers its
// revision. The title sent is the code's, so that the code is kept as given.
func (e *autoEnv) draft(key, code string) float64 {
	e.t.Helper()
	title := key
	if d, _, err := flow.Parse(code); err == nil {
		if t, ok := d["title"].(string); ok {
			title = t
		}
	}
	return e.must(201, "POST", "/automations", jsonMap{"title": title, "key": key, "code": code})["revision"].(float64)
}
