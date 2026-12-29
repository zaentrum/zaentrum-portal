package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// No run of an automation that may not start, and none twice (R.C33): a start at
// the same moment as what forbids it, many at once, and a portal-api that is
// gone in the middle. And what a page of a long run takes.

// lockWaiters are how many statements wait for a lock.
func (e *autoEnv) lockWaiters() int {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`)
}

// meanwhile is a request that is answered when it is.
func (e *autoEnv) meanwhile(method, target string, headers ...string) <-chan *httptest.ResponseRecorder {
	out := make(chan *httptest.ResponseRecorder, 1)
	token := "Bearer " + e.iss.Token(e.t, adminOne)
	go func() {
		out <- sent(e.h, method, target, "", append([]string{"Authorization", token}, headers...)...)
	}()
	return out
}

func TestRC33AStartAtTheSameMomentAsItsCause(t *testing.T) {
	const name = "own.mine"
	for what, c := range map[string]struct {
		cause func(tx *store.AutomationTx) error
		code  int
		says  string
	}{
		"a pause": {func(tx *store.AutomationTx) error {
			return tx.Pause(store.AutomationPause{Name: name, Kind: "admin", Who: "second", At: time.Now()})
		}, 409, `"paused"`},
		"a withdrawal": {func(tx *store.AutomationTx) error { return tx.Withdraw(name, "second", time.Now()) }, 409, `"not-approved"`},
		"a removal":    {func(tx *store.AutomationTx) error { return tx.Remove(name, time.Now()) }, 409, `"removed"`},
		"a delete":     {func(tx *store.AutomationTx) error { return tx.Delete(name) }, 404, `"no-automation"`},
		"a new version": {func(tx *store.AutomationTx) error {
			n, err := tx.AddVersion(store.AutomationVersion{Name: name, Code: handFlow("newer", held, held), Hash: "h", CreatedAt: time.Now()})
			if err != nil {
				return err
			}
			return tx.Approve(store.AutomationApproval{Name: name, Number: n, Declared: "{}", DeclaredHash: "h", By: "second", At: time.Now()})
		}, 201, `"version":2`},
	} {
		t.Run(what, func(t *testing.T) {
			e := newCallEnv(t)
			e.publishedCode("mine", handFlow("mine", held))
			e.asleep = true
			// The cause holds the automation's row, and is not through.
			there, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			free := sync.OnceFunc(func() { close(release) })
			t.Cleanup(free)
			go func() {
				done <- e.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) error {
					if _, err := tx.Get(name); err != nil {
						return err
					}
					if err := c.cause(tx); err != nil {
						return err
					}
					close(there)
					<-release
					return nil
				})
			}()
			select {
			case <-there:
			case err := <-done:
				t.Fatal(err)
			}
			press := e.meanwhile("POST", "/automations/"+name+"/start")
			eventually(t, "the start waits for the row", func() bool {
				select {
				case rec := <-press:
					t.Fatalf("answered before the cause was through: %d %s", rec.Code, rec.Body)
				default:
				}
				return e.lockWaiters() > 0
			})
			free()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			rec := <-press
			if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.says) {
				t.Errorf("after %s: %d %s", what, rec.Code, rec.Body)
			}
			want := 0
			if c.code == 201 {
				want = 1
			}
			if n := e.runs(); n != want {
				t.Errorf("after %s: %d runs", what, n)
			}
		})
	}
}

// The other way round: a start that is under way is finished first, and the
// pause after it finds the run, which calls nothing.
func TestRC33APauseAfterAStartMeetsItsRun(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	e.asleep = true
	ctx := context.Background()
	conn, err := e.st.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The start stops as it writes the run, the automation's row held.
	if _, err := tx.Exec(ctx, `LOCK TABLE automation_run_flows IN EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	press := e.meanwhile("POST", "/automations/own.mine/start")
	eventually(t, "the start waits", func() bool { return e.lockWaiters() == 1 })
	pause := e.meanwhile("POST", "/automations/own.mine/pause")
	eventually(t, "the pause waits", func() bool { return e.lockWaiters() == 2 })
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := <-press; rec.Code != 201 {
		t.Fatalf("the start: %d %s", rec.Code, rec.Body)
	}
	if rec := <-pause; rec.Code != 200 {
		t.Fatalf("the pause: %d %s", rec.Code, rec.Body)
	}
	e.running()
	eventually(t, "the run is paused or waits", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE state IN ('paused', 'waiting') AND NOT begun`) == 1
	})
	time.Sleep(200 * time.Millisecond)
	if got := e.calls(); len(got) != 0 {
		t.Errorf("a paused automation's run called %v", got)
	}
}

// watchStarts has the database say, as each run is committed, whether it was one
// that may not be.
func (e *callEnv) watchStarts() {
	e.t.Helper()
	e.exec(`CREATE TABLE start_faults (what text)`)
	e.exec(`CREATE FUNCTION watch_start() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF EXISTS (SELECT 1 FROM automation_pauses WHERE name = NEW.automation) THEN
			INSERT INTO start_faults VALUES ('of a paused automation');
		END IF;
		IF NOT EXISTS (SELECT 1 FROM automations a WHERE a.name = NEW.automation AND a.removed_at IS NULL) THEN
			INSERT INTO start_faults VALUES ('of one that is removed');
		END IF;
		IF NEW.approval IS DISTINCT FROM (SELECT id FROM automation_approvals WHERE name = NEW.automation AND withdrawn_at IS NULL
			ORDER BY id DESC LIMIT 1) THEN
			INSERT INTO start_faults VALUES ('of an approval that does not stand');
		END IF;
		RETURN NEW;
	END $$`)
	e.exec(`CREATE CONSTRAINT TRIGGER watch_start AFTER INSERT ON automation_runs DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW EXECUTE FUNCTION watch_start()`)
}

// manyAtOnce sends 200 requests at once and has meanwhile done when 20 are
// answered.
func manyAtOnce(t *testing.T, send func(n int) *httptest.ResponseRecorder, meanwhile func()) []*httptest.ResponseRecorder {
	t.Helper()
	out := make([]*httptest.ResponseRecorder, 200)
	var wg sync.WaitGroup
	var answered atomic.Int64
	some := make(chan struct{})
	once := sync.OnceFunc(func() { close(some) })
	for n := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[n] = send(n)
			if answered.Add(1) == 20 {
				once()
			}
		}()
	}
	if meanwhile != nil {
		<-some
		meanwhile()
	}
	wg.Wait()
	return out
}

func TestRC33TwoHundredStartsAgainstWhatForbidsThem(t *testing.T) {
	const one = "/automations/own.mine"
	for what, c := range map[string]struct {
		cause   func(e *callEnv)
		refused string // "" where nothing is refused
	}{
		"a pause":      {func(e *callEnv) { e.must(200, "POST", one+"/pause", nil) }, `"paused"`},
		"a withdrawal": {func(e *callEnv) { e.must(200, "POST", one+"/withdraw", nil) }, `"not-approved"`},
		"a removal":    {func(e *callEnv) { e.must(204, "DELETE", one, nil) }, `"no-automation"`},
		"a publish": {func(e *callEnv) {
			e.save("own.mine", handFlow("newer", held, held))
			e.publish("own.mine")
		}, ""},
	} {
		t.Run(what, func(t *testing.T) {
			e := newCallEnv(t)
			e.publishedCode("mine", handFlow("mine", held))
			e.watchStarts()
			e.asleep = true
			token := "Bearer " + e.iss.Token(t, adminOne)
			answers := manyAtOnce(t, func(int) *httptest.ResponseRecorder {
				return sent(e.h, "POST", one+"/start", "", "Authorization", token)
			}, func() { c.cause(e) })
			started, refused := 0, 0
			for _, rec := range answers {
				switch {
				case rec.Code == 201:
					started++
				case c.refused != "" && (rec.Code == 409 || rec.Code == 404) && strings.Contains(rec.Body.String(), c.refused):
					refused++
				default:
					t.Errorf("%d %s", rec.Code, rec.Body)
				}
			}
			t.Logf("%s: %d started, %d refused", what, started, refused)
			if n := e.count(`SELECT count(*) FROM start_faults`); n != 0 {
				var of string
				_ = e.st.Pool().QueryRow(context.Background(), `SELECT string_agg(DISTINCT what, ', ') FROM start_faults`).Scan(&of)
				t.Errorf("%d runs %s", n, of)
			}
			if n := e.runs(); n != started {
				t.Errorf("%d answered as started, %d runs", started, n)
			}
			if started == 0 || c.refused != "" && refused == 0 {
				t.Errorf("%s came at no moment between the starts: %d started, %d refused", what, started, refused)
			}
			if c.refused == "" && e.count(`SELECT count(DISTINCT version) FROM automation_runs`) != 2 {
				t.Logf("all starts fell on one side of the publish")
			}
		})
	}
}

// The switch: a portal-api that is off starts nothing, while one that is on
// does, and it ends what goes on.
func TestRC33TwoHundredStartsAgainstTheSwitch(t *testing.T) {
	on := newCallEnv(t)
	on.publishedCode("mine", handFlow("mine", held))
	on.watchStarts()
	off := &callEnv{autoEnv: &autoEnv{t: t, st: on.st, iss: on.iss, catalog: on.catalog, addon: on.addon, shipped: on.shipped,
		now: on.now}, keyFile: on.keyFile}
	off.restart()
	off.api.cfg.AutomationsEnabled = false
	on.asleep, off.asleep = true, true
	every, again := endEvery, endAgain
	endEvery, endAgain = 5*time.Millisecond, 5*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		off.api.RunRuns(ctx)
	}()
	defer func() {
		cancel()
		<-ended
		endEvery, endAgain = every, again
	}()
	token := "Bearer " + on.iss.Token(t, adminOne)
	answers := manyAtOnce(t, func(n int) *httptest.ResponseRecorder {
		h := on.h
		if n%2 == 1 {
			h = off.h
		}
		return sent(h, "POST", "/automations/own.mine/start", "", "Authorization", token)
	}, nil)
	for n, rec := range answers {
		if n%2 == 0 && rec.Code != 201 || n%2 == 1 && (rec.Code != 409 || !strings.Contains(rec.Body.String(), `"automations-off"`)) {
			t.Errorf("%d: %d %s", n, rec.Code, rec.Body)
		}
	}
	if n := on.runs(); n != 100 {
		t.Errorf("%d runs of 100 starts where the switch is on", n)
	}
	eventually(t, "the runs are ended as switched off", func() bool {
		return on.count(`SELECT count(*) FROM automation_runs WHERE state = 'stopped' AND reason = 'switched-off'`) == 100
	})
}

// One press is one run, however often it arrives.
func TestRC33OnePressIsOneRun(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	e.asleep = true
	token := "Bearer " + e.iss.Token(t, adminOne)
	answers := manyAtOnce(t, func(int) *httptest.ResponseRecorder {
		return sent(e.h, "POST", "/automations/own.mine/start", "", "Authorization", token, keyHeader, "press-1")
	}, nil)
	ids := []string{}
	for _, rec := range answers {
		switch {
		case rec.Code == 201:
			var run runFacts
			if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(ids, run.ID) {
				ids = append(ids, run.ID)
			}
		case rec.Code != 409 || !strings.Contains(rec.Body.String(), `"key-running"`):
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	}
	if n := e.runs(); n != 1 || len(ids) != 1 {
		t.Errorf("%d runs, answered %d ways", n, len(ids))
	}
}

// ─── a portal-api that is gone ───────────────────────────────────────────────

// dbWay is the way to the database, which can be cut: who goes it says and hears
// no more.
type dbWay struct {
	mu    sync.Mutex
	down  bool
	conns []net.Conn
	dsn   string
}

func newDBWay(t *testing.T) *dbWay {
	t.Helper()
	u, err := url.Parse(autoDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	to := u.Host
	u.Host = listener.Addr().String()
	way := &dbWay{dsn: u.String()}
	t.Cleanup(func() {
		listener.Close()
		way.cut()
	})
	go func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			way.mu.Lock()
			if err != nil || way.down {
				way.mu.Unlock()
				in.Close()
				continue
			}
			way.conns = append(way.conns, in, out)
			way.mu.Unlock()
			go func() { _, _ = io.Copy(in, out); in.Close() }()
			go func() { _, _ = io.Copy(out, in); out.Close() }()
		}
	}()
	return way
}

func (w *dbWay) cut() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.down = true
	for _, c := range w.conns {
		c.Close()
	}
	w.conns = nil
}

// doomed is a portal-api beside e whose way to the database can be cut.
func (e *callEnv) doomed() (*callEnv, *dbWay) {
	e.t.Helper()
	way := newDBWay(e.t)
	st, err := store.New(context.Background(), way.dsn, "", "")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(st.Close)
	other := &callEnv{autoEnv: &autoEnv{t: e.t, st: st, iss: e.iss, catalog: e.catalog, addon: e.addon, shipped: e.shipped, now: e.now},
		keyFile: e.keyFile}
	other.restart()
	return other, way
}

// A run started by hand, and the portal-api that runs it gone at each call:
// another takes it up, calls again with the same key after a pause, and each
// call is done once.
func TestRC33ARunPressedOutlivesItsPortalApi(t *testing.T) {
	again := held + "retry:\n  times: 2\n  wait: 1s\n"
	for at := 1; at <= 2; at++ {
		t.Run("gone at call "+strconv.Itoa(at), func(t *testing.T) {
			e := newCallEnv(t)
			e.publishedCode("mine", handFlow("mine", again, again))
			gone, way := e.doomed()
			// A service that keeps keys does what a key names once.
			var mu sync.Mutex
			done, arrived := map[string]int{}, 0
			e.saying(func(w http.ResponseWriter, c tookCall) {
				mu.Lock()
				defer mu.Unlock()
				arrived++
				done[c.key] = 1
				if arrived == at {
					way.cut()
				}
				_, _ = w.Write([]byte(`{"data":{"done":{"hold":true}}}`))
			})
			stop := gone.running()
			id := gone.pressed("own.mine", nil)
			eventually(t, "the portal-api is gone", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return arrived >= at
			})
			stop()
			e.exec(`UPDATE automation_runs SET held_at = held_at - interval '2 minutes' WHERE id = $1`, id)
			e.running()
			if got := e.ended(id); got != "done" {
				t.Fatalf("ended %s", got)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(done) != 2 || arrived != 3 {
				t.Errorf("done %v, %d calls arrived", done, arrived)
			}
			rows := e.must(200, "GET", "/automation-runs/"+id, nil)["steps"].([]any)
			tries := len(rows[2-at].(jsonMap)["tries"].([]any))
			if len(rows) != 2 || tries != 2 || e.runs() != 1 {
				t.Errorf("%d rows, %d tries of the call, %d runs", len(rows), tries, e.runs())
			}
		})
	}
}

// The portal-api that takes a press is gone before the run is written, or after
// it: none, or one, and the same key never makes another.
func TestRC33APortalApiGoneAtTheStartItself(t *testing.T) {
	ctx := context.Background()
	t.Run("before it is written", func(t *testing.T) {
		e := newCallEnv(t)
		e.publishedCode("mine", handFlow("mine", held))
		gone, way := e.doomed()
		e.asleep, gone.asleep = true, true
		conn, err := e.st.Pool().Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Release()
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `LOCK TABLE automation_run_flows IN EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		press := gone.meanwhile("POST", "/automations/own.mine/start", keyHeader, "press-1")
		eventually(t, "the start waits", func() bool { return e.lockWaiters() == 1 })
		way.cut()
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		if rec := <-press; rec.Code == 201 {
			t.Fatalf("answered %s", rec.Body)
		}
		eventually(t, "its change is over", func() bool { return e.lockWaiters() == 0 })
		if n := e.runs(); n != 0 {
			t.Errorf("%d runs", n)
		}
		if rec := <-e.meanwhile("POST", "/automations/own.mine/start", keyHeader, "press-1"); rec.Code == 201 {
			t.Errorf("the same key again: %d %s", rec.Code, rec.Body)
		}
		if rec := <-e.meanwhile("POST", "/automations/own.mine/start", keyHeader, "press-2"); rec.Code != 201 || e.runs() != 1 {
			t.Errorf("a new press: %d %s", rec.Code, rec.Body)
		}
	})
	t.Run("written, and no answer", func(t *testing.T) {
		e := newCallEnv(t)
		e.publishedCode("mine", handFlow("mine", held))
		gone, way := e.doomed()
		e.asleep, gone.asleep = true, true
		logLines(t, func(line string) {
			if strings.Contains(line, "begins by") {
				way.cut()
			}
		})
		if rec := <-gone.meanwhile("POST", "/automations/own.mine/start", keyHeader, "press-1"); rec.Code == 201 {
			t.Fatalf("answered %s", rec.Body)
		}
		rec := <-e.meanwhile("POST", "/automations/own.mine/start", keyHeader, "press-1")
		if rec.Code == 201 || e.runs() != 1 {
			t.Errorf("the same key again: %d %s, %d runs", rec.Code, rec.Body, e.runs())
		}
		e.running()
		var id string
		if err := e.st.Pool().QueryRow(ctx, `SELECT id FROM automation_runs`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if got := e.ended(id); got != "done" || len(e.calls()) != 1 {
			t.Errorf("ended %s after %d calls", got, len(e.calls()))
		}
	})
}

// ─── a long run ──────────────────────────────────────────────────────────────

// taken is what one answer takes: its time, and what is allocated for it.
func (e *autoEnv) taken(target string) (out jsonMap, took time.Duration, allocated uint64) {
	e.t.Helper()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	began := time.Now()
	out = e.must(200, "GET", target, nil)
	took = time.Since(began)
	runtime.ReadMemStats(&after)
	return out, took, after.TotalAlloc - before.TotalAlloc
}

// A run of 100,000 entries: a page reads its own part of the log, and a long
// text no more than is shown of it.
func TestRC33APageOfALongRun(t *testing.T) {
	e := newCallEnv(t)
	e.publishedCode("mine", handFlow("mine", held))
	id := e.pressed("own.mine", nil)
	e.asleep = true
	// 25,000 times the step, four entries each, with what it was given, asked
	// and answered.
	e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		SELECT $1, 1 + (v - 1) * 4 + k, now(), (ARRAY['step', 'call', 'answer', 'exit'])[k], 0,
			json_build_object('path', 's0:' || v, 'step', CASE k WHEN 1 THEN 's0' END, 'call', CASE WHEN k IN (2, 3) THEN 1 END,
				'came', CASE k WHEN 3 THEN 'answered' END, 'exit', CASE k WHEN 4 THEN 'next' END)::text
		FROM generate_series(1, 25000) v, generate_series(1, 4) k`, id)
	e.exec(`INSERT INTO automation_run_texts (run, number, part, size, body)
		SELECT $1, 1 + (v - 1) * 4 + k, (ARRAY['given', 'request', 'answer'])[k], 200, repeat('x', 200)
		FROM generate_series(1, 25000) v, generate_series(1, 3) k`, id)
	e.exec(`ANALYZE automation_run_log; ANALYZE automation_run_texts`)
	if n := e.count(`SELECT count(*) FROM automation_run_log WHERE run = $1`, id); n < 100_000 {
		t.Fatalf("%d entries", n)
	}
	for name, c := range map[string]struct {
		query       string
		first, last string
		rows        int
	}{
		"the first page":    {"", "s0:25000", "s0:24951", 50},
		"one in the middle": {"?offset=12500", "s0:12500", "s0:12451", 50},
		"the last":          {"?offset=24999", "s0:1", "s0:1", 1},
		"past the end":      {"?offset=25000", "", "", 0},
	} {
		out, took, allocated := e.taken("/automation-runs/" + id + c.query)
		rows := out["steps"].([]any)
		t.Logf("%s of 100,001 entries: %s, %.1f MB allocated, %d rows", name, took, float64(allocated)/(1<<20), len(rows))
		if out["total"] != 25000.0 || len(rows) != c.rows {
			t.Fatalf("%s: %d rows of %v", name, len(rows), out["total"])
		}
		if c.rows > 0 {
			first, last := rows[0].(jsonMap), rows[len(rows)-1].(jsonMap)
			if first["path"] != c.first || last["path"] != c.last || first["state"] != "done" || first["answer"] == nil || last["given"] == nil {
				t.Errorf("%s: from %v to %v", name, first, last["path"])
			}
		}
		if allocated > 8<<20 {
			t.Errorf("%s allocates %d bytes: more than its part of the log is read", name, allocated)
		}
	}

	// An answer of 8 MiB is cut to 64 KiB, between two letters, and is not
	// read whole.
	long := e.pressed("own.mine", nil)
	e.exec(`INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES
		($1, 2, now(), 'step', 0, '{"path":"s0:1","step":"s0"}'), ($1, 3, now(), 'call', 0, '{"path":"s0:1","call":1}'),
		($1, 4, now(), 'answer', 0, '{"path":"s0:1","call":1,"came":"answered"}')`, long)
	e.exec(`INSERT INTO automation_run_texts (run, number, part, size, body)
		VALUES ($1, 4, 'answer', 8388609, 'a' || repeat('é', 4194304))`, long)
	for query, most := range map[string]int{"": 2 << 10, "?step=s0:1": 64 << 10} {
		out, took, allocated := e.taken("/automation-runs/" + long + query)
		answer := out["steps"].([]any)[0].(jsonMap)["answer"].(jsonMap)
		text := answer["text"].(string)
		t.Logf("%q of a run with an answer of 8 MiB: %s, %.1f MB allocated", query, took, float64(allocated)/(1<<20))
		if answer["cut"] != true || answer["size"] != 8388609.0 || len(text) != most-1 || !strings.HasSuffix(text, "é") {
			t.Errorf("%q: cut %v, size %v, %d bytes", query, answer["cut"], answer["size"], len(text))
		}
		if allocated > 5<<20 {
			t.Errorf("%q: %d bytes allocated for a page with a long answer", query, allocated)
		}
	}

	// One step of the run of 100,000 entries, found by its path.
	for _, path := range []string{"s0:1", "s0:12500", "s0:25000", "s0:25001"} {
		out, took, allocated := e.taken("/automation-runs/" + id + "?step=" + path)
		rows := len(out["steps"].([]any))
		t.Logf("step %s of 100,001 entries: %s, %.1f MB allocated, %d rows", path, took, float64(allocated)/(1<<20), rows)
		if want := map[bool]int{true: 0, false: 1}[path == "s0:25001"]; rows != want || out["total"] != 25000.0 {
			t.Errorf("%s: %d rows of %v", path, rows, out["total"])
		}
	}

	// 100 times a step, each with four long texts: the page stays small in
	// what it answers and in what it holds, whatever the texts are made of.
	for _, letter := range []string{"a", "é", `"`, "語", "<"} {
		heavy := e.pressed("own.mine", nil)
		e.stepsOf(heavy, 100, strings.Repeat(letter, 64<<10))
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		done, peak := make(chan struct{}), make(chan uint64)
		go func() {
			var top uint64
			for {
				runtime.ReadMemStats(&after)
				top = max(top, after.HeapAlloc)
				select {
				case <-done:
					peak <- top
					return
				case <-time.After(2 * time.Millisecond):
				}
			}
		}()
		rec := e.do(adminOne, "GET", "/automation-runs/"+heavy+"?limit=100", nil)
		close(done)
		held := float64(<-peak-before.HeapAlloc) / 1e6
		t.Logf("100 times four texts of 64 KiB of %q: %.2f MB answered, the heap at most %.1f MB over", letter, float64(rec.Body.Len())/1e6, held)
		if rec.Code != 200 || rec.Body.Len() >= 1e6 || held > 10 {
			t.Errorf("%q: %d, %d bytes answered, the heap %.1f MB over", letter, rec.Code, rec.Body.Len(), held)
		}
	}
}
