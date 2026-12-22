package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/katalog"
	"github.com/zaentrum/zaentrum-portal/server/internal/operator"
)

// R.C21: the storage routes (spec/portal/operations.md, section Storage, The
// interface). The resource these tests seed has the fields the operator writes,
// and the catalog answers libraryStorage as katalog-manager does.

// storageCatalog is katalog-manager behind the routes, and what it was asked.
type storageCatalog struct {
	queries []string
	bearers []string
	vars    []map[string]any
	// answer is what it says instead of its figures, when set.
	answer string
}

const storageFigures = `{"data":{"libraryStorage":{"packagesBytes":100000,"originalsBytes":200000,"extrasBytes":3000,"titles":61,"unsized":2,
  "largest":[{"id":"m1","title":"A","type":"movie","year":2001,"packageBytes":4000,"originalBytes":5000,"totalBytes":9000,"unsized":0}]}}}`

// withCatalog puts a catalog behind the routes.
func (e *opEnv) withCatalog() *storageCatalog {
	c := &storageCatalog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.queries, c.vars = append(c.queries, body.Query), append(c.vars, body.Variables)
		c.bearers = append(c.bearers, r.Header.Get("Authorization"))
		if c.answer != "" {
			_, _ = w.Write([]byte(c.answer))
			return
		}
		_, _ = w.Write([]byte(storageFigures))
	}))
	e.t.Cleanup(srv.Close)
	e.api.katalog = katalog.New(srv.URL)
	return c
}

// volume is one of status.storage.volumes, measured where size is above 0.
func volume(name, claim, filesystem string, request, size, free int, at time.Time) map[string]any {
	v := map[string]any{"name": name, "claim": claim, "requestBytes": request, "filesystem": filesystem}
	if size > 0 {
		v["sizeBytes"], v["freeBytes"], v["measuredAt"] = size, free, at.UTC().Format(time.RFC3339)
	}
	return v
}

// storageNow is when the routes are asked.
var storageNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

type storageParts struct {
	spec, status map[string]any
}

// putStorage seeds the platform's resource with three volumes on one disk, the
// event broker's on its own, four databases and the backups' sets.
func (e *opEnv) putStorage(change func(p *storageParts)) {
	e.api.now = func() time.Time { return storageNow }
	older, newer := storageNow.Add(-2*time.Hour), storageNow.Add(-5*time.Minute)
	p := &storageParts{
		spec: map[string]any{},
		status: map[string]any{
			"phase": "Ready",
			"backup": map[string]any{"sets": []any{
				map[string]any{"name": setOK, "bytes": 1000}, map[string]any{"name": setNewer, "bytes": 900},
			}},
			"conditions": condition("StorageMeasured", "True", "Measured", "measured"),
			"storage": map[string]any{
				"request": "look-1",
				"volumes": []any{
					volume("media", "media", "node-1/a1", 111, 1_000_000, 410_000, older),
					volume("postgres-data", "postgres-data", "node-1/a1", 222, 1_000_000, 400_000, newer),
					volume("backups", "backups", "node-1/a1", 333, 1_000_000, 410_000, older),
					volume("kafka", "data-kafka-0", "node-2/b2", 444, 50_000, 20_000, older),
				},
				"databases": []any{
					map[string]any{"name": "portal", "bytes": 1000}, map[string]any{"name": "keycloak", "bytes": 5000},
					map[string]any{"name": "chino", "bytes": 20000}, map[string]any{"name": "katalog", "bytes": 10000},
				},
			},
		},
	}
	if change != nil {
		change(p)
	}
	e.kube.Put("zaentrums", map[string]any{"apiVersion": "zaentrum.io/v1alpha1", "kind": "Zaentrum",
		"metadata": map[string]any{"name": "zaentrum", "annotations": map[string]any{"example.org/kept": "yes"}}, "spec": p.spec})
	e.kube.SetStatus("zaentrums", "zaentrum", p.status)
}

func (e *opEnv) storage(query string) map[string]any {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/portal/storage"+query, nil)
	req.Header.Set("Authorization", "Bearer the-admins-own")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET storage%s = %d %s", query, rec.Code, rec.Body)
	}
	return e.decodeBody(rec)
}

// eachOf are the values at paths of each row of a list, for one comparison.
func eachOf(list any, paths ...string) []string {
	out := []string{}
	items, _ := list.([]any)
	for _, item := range items {
		values := make([]string, len(paths))
		for i, path := range paths {
			v, _ := pathIn(item, path)
			if n, ok := v.(float64); ok {
				values[i] = fmt.Sprintf("%.0f", n)
			} else {
				values[i] = fmt.Sprint(v)
			}
		}
		out = append(out, strings.Join(values, " | "))
	}
	return out
}

// Volumes that share a filesystem are one disk: its size and what is free on it
// are said once, as last measured, and never added up.
func TestRC21VolumesOfOneFilesystemAreOneDisk(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	e.withCatalog()
	got := e.storage("")
	want := []string{
		"one disk: library, databases, backups | 1000000 | 400000 | 1000000 | 5 minutes ago | <nil>",
		"event broker | 50000 | 20000 | 50000 | 2 hours ago | 444",
	}
	if have := eachOf(got["volumes"], "volume", "sizeBytes", "freeBytes", "listedBytes", "measured", "requestBytes"); !slices.Equal(have, want) {
		t.Errorf("volumes:\n%q\nwant\n%q", have, want)
	}
	disk := got["volumes"].([]any)[0].(map[string]any)
	if !jsonEqual(disk["names"], []string{"media", "postgres-data", "backups"}) || !jsonEqual(disk["claims"], []string{"media", "postgres-data", "backups"}) ||
		disk["measuredAt"] != "2026-11-20T11:55:00Z" || disk["filesystem"] != "node-1/a1" {
		t.Errorf("the disk: %v", disk)
	}
	if got["available"] != true || got["request"] != "look-1" || got["measuringError"] != "" || got["volumeFullPercent"] != 90.0 {
		t.Errorf("the answer: %v", got)
	}
}

// Without a filesystem id two volumes stay two rows.
func TestRC21VolumesWithoutAFilesystemIdAreNotJoined(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(func(p *storageParts) {
		p.status["storage"].(map[string]any)["volumes"] = []any{
			volume("media", "media", "", 111, 1000, 500, storageNow),
			volume("backups", "backups", "", 333, 1000, 500, storageNow),
		}
	})
	e.withCatalog()
	have := eachOf(e.storage("")["volumes"], "volume", "requestBytes", "measured")
	if want := []string{"library | 111 | 0 seconds ago", "backups | 333 | 0 seconds ago"}; !slices.Equal(have, want) {
		t.Errorf("volumes %q, want %q", have, want)
	}
}

func TestRC21TheLibraryAndEverythingElse(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(func(p *storageParts) { p.spec["alerts"] = map[string]any{"volumeFullPercent": 80} })
	c := e.withCatalog()
	got := e.storage("")
	if want := map[string]any{"packagesBytes": 100000, "originalsBytes": 200000, "extrasBytes": 3000, "titles": 61, "unsized": 2}; !jsonEqual(got["library"], want) {
		t.Errorf("library = %v", got["library"])
	}
	// Used on the library's disk is 600,000; the databases take 36,000 of it,
	// the backups' sets 1,900 and the three 303,000.
	if got["otherBytes"] != 259100.0 {
		t.Errorf("otherBytes = %v, want 259100", got["otherBytes"])
	}
	if have := eachOf(got["databases"], "name", "label", "bytes"); !slices.Equal(have, []string{
		"katalog | catalog | 10000", "chino | apps | 20000", "keycloak | identity | 5000", "portal | portal | 1000"}) {
		t.Errorf("databases = %q", have)
	}
	if have := eachOf(got["largest"], "id", "title", "type", "packageBytes", "originalBytes", "totalBytes"); !slices.Equal(have, []string{"m1 | A | movie | 4000 | 5000 | 9000"}) {
		t.Errorf("largest = %q", have)
	}
	if got["volumeFullPercent"] != 80.0 || got["libraryError"] != nil {
		t.Errorf("answer = %v", got)
	}
	if len(c.queries) != 1 || c.bearers[0] != "Bearer the-admins-own" || c.vars[0]["limit"] != 50.0 || c.vars[0]["offset"] != 0.0 ||
		!strings.Contains(c.queries[0], "packagesBytes") {
		t.Errorf("the catalog was asked %d times, as %q with %v: %v", len(c.queries), c.bearers, c.vars, c.queries)
	}
}

// Databases and backups on other disks are not taken from what the library's
// disk has used, and what remains is never below 0.
func TestRC21EverythingElseCountsTheLibrarysDiskAlone(t *testing.T) {
	for name, c := range map[string]struct {
		free int
		want float64
	}{"apart": {410_000, 287_000}, "more recorded than used": {900_000, 0}} {
		e := newOpEnv(t)
		e.putStorage(func(p *storageParts) {
			p.status["storage"].(map[string]any)["volumes"] = []any{
				volume("media", "media", "node-1/a1", 111, 1_000_000, c.free, storageNow),
				volume("postgres-data", "postgres-data", "node-1/b1", 222, 1_000_000, 1, storageNow),
				volume("backups", "backups", "node-1/c1", 333, 1_000_000, 1, storageNow),
			}
		})
		e.withCatalog()
		if got := e.storage("")["otherBytes"]; got != c.want {
			t.Errorf("%s: otherBytes = %v, want %v", name, got, c.want)
		}
	}
}

func TestRC21ExternalDatabasesAreNotListed(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(func(p *storageParts) { p.spec["databases"] = map[string]any{"mode": "external"} })
	e.withCatalog()
	got := e.storage("")
	if !jsonEqual(got["databases"], []any{}) || got["otherBytes"] != 295100.0 {
		t.Errorf("databases %v, otherBytes %v", got["databases"], got["otherBytes"])
	}
}

// A further page asks the catalog for its titles alone; limit and offset are
// taken as the catalog takes them.
func TestRC21FurtherTitles(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	c := e.withCatalog()
	got := e.storage("?limit=10&offset=50")
	if got["library"] != nil || got["otherBytes"] != nil || len(got["largest"].([]any)) != 1 || len(got["volumes"].([]any)) != 2 {
		t.Errorf("a further page: %v", got)
	}
	if strings.Contains(c.queries[0], "packagesBytes") || c.vars[0]["limit"] != 10.0 || c.vars[0]["offset"] != 50.0 {
		t.Errorf("asked %v %v", c.queries, c.vars)
	}
	for _, bad := range []string{"?limit=0&offset=-1", "?limit=201&offset=x"} {
		e.storage(bad)
		if last := c.vars[len(c.vars)-1]; last["limit"] != 50.0 || last["offset"] != 0.0 {
			t.Errorf("%s asked with %v", bad, last)
		}
	}
	e.storage("?limit=200")
	if last := c.vars[len(c.vars)-1]; last["limit"] != 200.0 {
		t.Errorf("200 is the most the catalog takes: %v", last)
	}
}

// A page that waits for a measuring reads the volumes alone.
func TestRC21WithoutTheLibraryTheCatalogIsNotAsked(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	c := e.withCatalog()
	got := e.storage("?library=no")
	if len(c.queries) != 0 || got["library"] != nil || got["libraryError"] != nil || !jsonEqual(got["largest"], []any{}) || got["request"] != "look-1" {
		t.Errorf("asked %v, answered %v", c.queries, got)
	}
}

// A catalog that does not answer, has no such query yet or is not there leaves
// the volumes and the databases.
func TestRC21TheCatalogDidNotAnswer(t *testing.T) {
	const said = "The catalog did not answer, so the library's figures are missing."
	for name, without := range map[string]func(e *opEnv){
		"no such query": func(e *opEnv) {
			e.withCatalog().answer = `{"errors":[{"message":"Cannot query field \"libraryStorage\" on type \"Query\"."}],"data":null}`
		},
		"not configured": func(*opEnv) {},
	} {
		e := newOpEnv(t)
		e.putStorage(nil)
		without(e)
		logs := logged(t)
		got := e.storage("")
		if got["libraryError"] != said || got["library"] != nil || got["otherBytes"] != nil || !jsonEqual(got["largest"], []any{}) {
			t.Errorf("%s: %v", name, got)
		}
		if len(got["volumes"].([]any)) != 2 || len(got["databases"].([]any)) != 4 {
			t.Errorf("%s: the rest is missing: %v", name, got)
		}
		if name == "no such query" && !strings.Contains(logs.String(), "Cannot query field") {
			t.Errorf("the log says why: %q", logs)
		}
	}
}

// A further page the catalog does not answer is refused: an empty page would be
// taken for the last one.
func TestRC21AFurtherPageTheCatalogDidNotAnswerIsRefused(t *testing.T) {
	for name, without := range map[string]func(e *opEnv){
		"it fails":       func(e *opEnv) { e.withCatalog().answer = `{"errors":[{"message":"no"}],"data":null}` },
		"not configured": func(*opEnv) {},
	} {
		e := newOpEnv(t)
		e.putStorage(nil)
		without(e)
		rec := e.do(http.MethodGet, "/api/portal/storage?limit=10&offset=50", nil)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("%s: a further page = %d %s, want 502", name, rec.Code, rec.Body)
		}
		if got := e.decodeBody(rec); got["error"] != "storage_catalog_unanswered" ||
			got["message"] != "The catalog did not answer, so the library's figures are missing." {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// storageAs is GET /storage with a sign-in of its own.
func (e *opEnv) storageAs(bearer, query string) map[string]any {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/portal/storage"+query, nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return e.decodeBody(rec)
}

// The catalog reads every recorded size for its answer, so an answer is given
// again for a minute: to another tab, to a renewed sign-in. A failure is given
// again for ten seconds, so that a wait does not ask a catalog that is down
// every time it reads.
func TestRC21TheCatalogsAnswerIsGivenAgainForAMinute(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	c := e.withCatalog()
	at := func(since time.Duration) { e.api.now = func() time.Time { return storageNow.Add(since) } }
	asked := func(since time.Duration, bearer, query string, want int) map[string]any {
		t.Helper()
		at(since)
		got := e.storageAs(bearer, query)
		if len(c.queries) != want {
			t.Errorf("after %v, %q: the catalog was asked %d times, want %d", since, query, len(c.queries), want)
		}
		return got
	}
	asked(0, "first", "", 1)
	if got := asked(59*time.Second, "renewed", "?limit=50", 1); got["library"] == nil || got["otherBytes"] != 259100.0 || len(got["largest"].([]any)) != 1 {
		t.Errorf("the answer given again: %v", got)
	}
	// Another page is another question.
	asked(59*time.Second, "renewed", "?offset=50", 2)
	asked(time.Minute, "renewed", "", 3)

	c.answer = `{"errors":[{"message":"no"}],"data":null}`
	if got := asked(3*time.Minute, "renewed", "", 4); got["libraryError"] == nil {
		t.Errorf("a catalog that failed: %v", got)
	}
	c.answer = ""
	if got := asked(3*time.Minute+9*time.Second, "renewed", "", 4); got["libraryError"] == nil {
		t.Errorf("within ten seconds of a failure: %v", got)
	}
	if got := asked(3*time.Minute+10*time.Second, "renewed", "", 5); got["libraryError"] != nil || got["library"] == nil {
		t.Errorf("asked again after a failure: %v", got)
	}
}

// Who leaves while waiting for a turn does not have the catalog asked.
func TestRC21WhoLeftWhileWaitingDoesNotAskTheCatalog(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	var (
		mu      sync.Mutex
		asked   int
		release = make(chan struct{})
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked++
		mu.Unlock()
		<-release
		_, _ = w.Write([]byte(storageFigures))
	}))
	t.Cleanup(srv.Close)
	e.api.katalog = katalog.New(srv.URL)

	var wg sync.WaitGroup
	ask := func(ctx context.Context, query string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/portal/storage"+query, nil).WithContext(ctx)
			e.h.ServeHTTP(httptest.NewRecorder(), req)
		}()
	}
	leaving, leave := context.WithCancel(context.Background())
	ask(context.Background(), "")
	time.Sleep(200 * time.Millisecond)
	// Another page, so that no answer of the first serves it.
	ask(leaving, "?offset=50")
	time.Sleep(200 * time.Millisecond)
	leave()
	close(release)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if asked != 1 {
		t.Errorf("the catalog was asked %d times, want 1", asked)
	}
}

// However many ask at once, the catalog is asked one question at a time; who
// waits for the same page takes its answer, a failure too.
func TestRC21TheCatalogIsAskedOneQuestionAtATime(t *testing.T) {
	for name, c := range map[string]struct {
		answer string
		failed bool
	}{"answered": {answer: storageFigures}, "failed": {answer: `{"errors":[{"message":"no"}],"data":null}`, failed: true}} {
		e := newOpEnv(t)
		e.putStorage(nil)
		var (
			mu               sync.Mutex
			now, most, asked int
			release          = make(chan struct{})
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			now, asked = now+1, asked+1
			most = max(most, now)
			mu.Unlock()
			<-release
			mu.Lock()
			now--
			mu.Unlock()
			_, _ = w.Write([]byte(c.answer))
		}))
		t.Cleanup(srv.Close)
		e.api.katalog = katalog.New(srv.URL)

		queries := []string{"", "", ""}
		if !c.failed {
			queries = append(queries, "?offset=50")
		}
		recs := make([]*httptest.ResponseRecorder, len(queries))
		var wg sync.WaitGroup
		for i, query := range queries {
			recs[i] = httptest.NewRecorder()
			wg.Add(1)
			go func() {
				defer wg.Done()
				e.h.ServeHTTP(recs[i], httptest.NewRequest(http.MethodGet, "/api/portal/storage"+query, nil))
			}()
		}
		// Long enough for every request to have arrived while the first waits.
		time.Sleep(300 * time.Millisecond)
		close(release)
		wg.Wait()

		if want := len(queries) - 2; most != 1 || asked != want {
			t.Errorf("%s: %d at once and %d asks, want 1 and %d", name, most, asked, want)
		}
		for i := range 3 {
			got := e.decodeBody(recs[i])
			if (got["libraryError"] != nil) != c.failed || (got["library"] != nil) == c.failed {
				t.Errorf("%s: request %d was answered %v", name, i, got)
			}
		}
	}
}

func TestRC21NothingMeasuredYet(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(func(p *storageParts) {
		p.status["conditions"] = condition("StorageMeasured", "False", "NotMeasured", "nothing was measured yet")
		p.status["storage"] = map[string]any{"volumes": []any{
			volume("media", "media", "", 111, 0, 0, storageNow), volume("kafka", "data-kafka-0", "", 444, 0, 0, storageNow),
		}}
	})
	e.withCatalog()
	got := e.storage("")
	want := []string{"library | <nil> | <nil> | 111 | not measured", "event broker | <nil> | <nil> | 444 | not measured"}
	if have := eachOf(got["volumes"], "volume", "sizeBytes", "freeBytes", "listedBytes", "measured"); !slices.Equal(have, want) {
		t.Errorf("volumes %q, want %q", have, want)
	}
	// Nothing says what is used, so there is no everything else; not yet
	// measured is no failure.
	if got["otherBytes"] != nil || got["library"] == nil || got["measuringError"] != "" {
		t.Errorf("answer = %v", got)
	}
}

func TestRC21AMeasuringThatFailedKeepsTheFigures(t *testing.T) {
	const why = "zaentrum-storage-1 failed: no node could run it; the figures of 2026-11-20 10:00 stay"
	e := newOpEnv(t)
	e.putStorage(func(p *storageParts) { p.status["conditions"] = condition("StorageMeasured", "False", "Failed", why) })
	e.withCatalog()
	got := e.storage("")
	if got["measuringError"] != why || len(got["volumes"].([]any)) != 2 || got["otherBytes"] != 259100.0 {
		t.Errorf("answer = %v", got)
	}
}

// Without the operator there are no volumes, and the library's figures are
// still the catalog's.
func TestRC21NotRunByTheOperator(t *testing.T) {
	for name, without := range map[string]func(e *opEnv){
		"no resource": func(*opEnv) {},
		"no operator": func(e *opEnv) { e.api.op = nil },
	} {
		e := newOpEnv(t)
		e.withCatalog()
		without(e)
		got := e.storage("")
		if got["available"] != false || got["reason"] != "no-operator" || !jsonEqual(got["volumes"], []any{}) ||
			!jsonEqual(got["databases"], []any{}) || got["library"] == nil || len(got["largest"].([]any)) != 1 || got["otherBytes"] != nil {
			t.Errorf("%s: %v", name, got)
		}
		e.refusedWith(e.do(http.MethodPost, "/api/portal/storage/measure", nil), http.StatusConflict, "storage_not_run_by_operator")
	}
}

// A cluster that refuses the read is said, not taken for a platform without
// the operator.
func TestRC21AReadThatFailsIsSaid(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	c := e.withCatalog()
	e.kube.Forbidden["zaentrums"] = true
	e.refusedWith(e.do(http.MethodGet, "/api/portal/storage", nil), http.StatusServiceUnavailable, "platform_read_forbidden")
	e.refusedWith(e.do(http.MethodPost, "/api/portal/storage/measure", nil), http.StatusServiceUnavailable, "platform_read_forbidden")
	if len(c.queries) != 0 {
		t.Errorf("the catalog was asked: %v", c.queries)
	}
}

func TestRC21MeasureNow(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	logs := logged(t)
	rec := e.do(http.MethodPost, "/api/portal/storage/measure", nil)
	request, _ := e.decodeBody(rec)["request"].(string)
	if rec.Code != http.StatusAccepted || request == "" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if ann := e.annotations(); ann[operator.AnnotationStorageRequest] != request || ann["example.org/kept"] != "yes" {
		t.Errorf("annotations = %v", ann)
	}
	patches := e.patches()
	if len(patches) != 1 || !jsonEqual(json.RawMessage(patches[0].Body), map[string]any{"metadata": map[string]any{
		"annotations": map[string]string{"zaentrum.io/storage-request": request}}}) {
		t.Errorf("one annotation is written and nothing else: %v", patches)
	}
	if !strings.Contains(logs.String(), "asked for a measuring of the volumes: request "+request) {
		t.Errorf("the log says who asked: %q", logs)
	}
	second, _ := e.decodeBody(e.do(http.MethodPost, "/api/portal/storage/measure", nil))["request"].(string)
	if second == "" || second == request {
		t.Errorf("each request has a value of its own: %q then %q", request, second)
	}
}

func TestRC21AMeasuringThatIsRefusedIsSaid(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	logs := logged(t)
	e.beforeAPatch(func() { e.kube.Forbidden["zaentrums"] = true })
	rec := e.do(http.MethodPost, "/api/portal/storage/measure", nil)
	if rec.Code != http.StatusServiceUnavailable || e.decodeBody(rec)["error"] != "storage_write_forbidden" {
		t.Errorf("POST = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "not asked, storage_write_forbidden") {
		t.Errorf("the log says who asked and what came of it: %q", logs)
	}
}

func TestRC21StorageIsAdminsOnly(t *testing.T) {
	e := newOpEnvAs(t, "zaentrum-user")
	e.putStorage(nil)
	c := e.withCatalog()
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/portal/storage"},
		{http.MethodPost, "/api/portal/storage/measure"},
	} {
		if rec := e.do(r.method, r.path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s by a person who is no admin = %d %s", r.method, r.path, rec.Code, rec.Body)
		}
	}
	if len(e.kube.Calls()) != 0 || len(c.queries) != 0 {
		t.Errorf("the cluster %v and the catalog %v were asked", e.kube.Calls(), c.queries)
	}
}
