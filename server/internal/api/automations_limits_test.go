package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What bounds the runner's calls, and what the runner is given.

// heldRun is a run of own.mine, which calls catalog hold, held by the test.
func (e *callEnv) heldRun() runner.Calling {
	e.t.Helper()
	id := e.beginRun("own.mine")
	hold, _, ok, err := e.st.TakePlace(context.Background(), "me", nil)
	if err != nil || !ok || hold.ID != id {
		e.t.Fatal(hold, ok, err)
	}
	row, _, _, err := e.st.AutomationRun(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return runner.Calling{Automation: "own.mine", Version: 1, Approval: row.Approval, Run: id, Step: "s0:1", Call: 1, Hold: hold.Hold, Command: "catalog hold"}
}

func (e *callEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.st.Pool().Exec(context.Background(), q, args...); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
}

// A run that is stopped or paused after its call was prepared, and after the
// first look at it, is held back right before the pass is signed.
func TestHeldBackBeforeThePass(t *testing.T) {
	e := newCallEnv(t)
	e.approved("catalog hold")
	c, s, ctx := e.heldRun(), runnerServices{a: e.api}, context.Background()
	p, o, ok := s.Prepare(ctx, c, `{"id":"x"}`)
	if !ok {
		t.Fatalf("%+v", o)
	}
	var request callRequest
	if err := json.Unmarshal([]byte(p.Request), &request); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		why, do, undo string
	}{
		{"paused", `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.mine', 'admin', now())`, `DELETE FROM automation_pauses`},
		{"stopped", `INSERT INTO automation_run_stops (run, by_name, at) SELECT id, 'second', now() FROM automation_runs`, `DELETE FROM automation_run_stops`},
	} {
		asked := 0
		end := e.api.sendCall(ctx, request, runOfCall(c), func(ctx context.Context, run automationRun, world automationWorld, command string) callEnd {
			asked++
			end := s.may(ctx, run, world, command)
			if asked == 1 {
				e.exec(x.do)
			}
			return end
		})
		if end != callEnd(callBlocked{x.why}) || asked != 2 || len(e.calls()) != 0 {
			t.Errorf("%s: %#v after %d looks, %d calls", x.why, end, asked, len(e.calls()))
		}
		e.exec(x.undo)
	}
	if o := s.Send(ctx, c, p.Request); o.Kind != runner.Answered || len(e.calls()) != 1 {
		t.Errorf("neither: %+v", o)
	}
}

// What the runner is made with: the gate the checks of its calls go through too,
// and the platform's time zone, or UTC and a word in the log.
func TestWhatTheRunnerIsGiven(t *testing.T) {
	e := newCallEnv(t)
	e.api.cfg.TimeZone = "Europe/Zurich"
	l := e.api.newRunner()
	if l.Zone.String() != "Europe/Zurich" || l.Gate == nil || l.Gate != e.api.runGate || cap(l.Gate) != 2 {
		t.Errorf("zone %s, gate for %d", l.Zone, cap(l.Gate))
	}
	said := logged(t)
	e.api.cfg.TimeZone = "Nowhere/None"
	if l = e.api.newRunner(); l.Zone != time.UTC || !strings.Contains(said.String(), `PORTAL_TIME_ZONE "Nowhere/None"`) {
		t.Errorf("a wrong name: zone %s, the log says %q", l.Zone, said)
	}

	// The values the admin set, and the defaults of the others.
	code := strings.Replace(flowOf("mine", "catalog hold"), "\nstarts:", "\nparameters:\n  - name: batch\n    label: batch\n    type: int\n    default: 20\n"+
		"  - name: full\n    label: full\n    type: percent\n    default: 90\n\nstarts:", 1) + "    with:\n      id: \"{setting.batch} {setting.full}\"\n"
	e.publishedCode("mine", code)
	e.must(200, "PATCH", "/automations/own.mine/settings", jsonMap{"parameters": jsonMap{"batch": 7}})
	e.running()
	if got := e.ended(e.beginRun("own.mine")); got != "done" {
		t.Fatal(got)
	}
	if c := e.last(); !strings.Contains(c.body, `{"id":"7 90"}`) {
		t.Errorf("called with %s", c.body)
	}
}

// Before a schedule's start the approval is held to a current reading: what is
// declared otherwise is named, and a service that can't be read holds up nothing.
func TestWhatChangedSinceTheApproval(t *testing.T) {
	e := newCallEnv(t)
	e.approved("catalog find")
	var declared string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT declared FROM automation_approvals`).Scan(&declared); err != nil {
		t.Fatal(err)
	}
	d, _, err := flow.Parse(flowOf("mine", "catalog find"))
	if err != nil {
		t.Fatal(err)
	}
	now := func() []string { return e.api.newRunner().Changed(context.Background())(declared, d) }
	if got := now(); len(got) != 0 {
		t.Errorf("as it was: %q", got)
	}
	changed := callCatalog()
	for _, c := range changed["commands"].([]jsonMap) {
		if c["name"] == "find" {
			c["letsGo"] = true
		}
	}
	e.catalog.serve(changed)
	if got := now(); !reflect.DeepEqual(got, []string{"catalog find"}) {
		t.Errorf("changed: %q", got)
	}
	e.unlisted().apps.Store(true)
	e.catalog.serve(changed)
	if got := now(); len(got) != 0 {
		t.Errorf("not read: %q", got)
	}
}

// An approval has its time by the database's clock, as a schedule's minute has:
// published, and approved again.
func TestAnApprovalsTimeIsTheDatabases(t *testing.T) {
	e := newCallEnv(t)
	u, err := url.Parse(autoDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", "public,pg_catalog")
	u.RawQuery = q.Encode()
	st, err := store.New(context.Background(), u.String(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	e.exec(`CREATE FUNCTION public.clock_timestamp() RETURNS timestamptz LANGUAGE sql AS $$ SELECT '2031-05-06 07:08:09Z'::timestamptz $$`)
	e.api.autos, e.api.now = st, nil
	e.approved("catalog find")
	changed := callCatalog()
	for _, c := range changed["commands"].([]jsonMap) {
		if c["name"] == "find" {
			c["letsGo"] = true
		}
	}
	e.catalog.serve(changed)
	e.approve("own.mine", 1)
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM automation_approvals WHERE approved_at = '2031-05-06 07:08:09Z'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d of 2 approvals have the database's time, %v", n, err)
	}
}

// A long answer waits for its turn, and not at the cost of its call; a service
// that sends one slowly has the turn no longer than its timeout.
func TestALongAnswerHasItsTurn(t *testing.T) {
	e := newCallEnv(t)
	run := e.approved("catalog slow") // one second
	turn := make(chan struct{}, 1)
	call := func() (callEnd, func()) {
		t.Helper()
		ctx, done := runner.WithTurn(context.Background(), turn)
		p, end := e.api.prepareCall(ctx, run, "catalog slow", nil, e.api.automationMayCall)
		if end != nil {
			t.Fatalf("%#v", end)
		}
		return e.api.sendCall(ctx, p.Request, run, e.api.automationMayCall), done
	}
	turn <- struct{}{} // another run's
	e.saying(saidJSON(200, `{"data":{"done":1}}`))
	end, done := call()
	answeredAs(t, end, `1`)
	done()

	long := `"` + strings.Repeat("x", 2*runner.Long) + `"`
	e.saying(saidJSON(200, `{"data":{"done":`+long+`}}`))
	time.AfterFunc(1300*time.Millisecond, func() { <-turn })
	end, done = call()
	if got, ok := end.(callAnswered); !ok || string(got.Answer) != long || len(turn) != 1 {
		t.Errorf("after it waited: %T, %d have the turn", end, len(turn))
	}
	if done(); len(turn) != 0 {
		t.Error("the turn stays taken")
	}

	over := make(chan struct{})
	defer close(over)
	e.saying(func(w http.ResponseWriter, _ tookCall) {
		_, _ = io.WriteString(w, `{"data":{"done":`+long)
		w.(http.Flusher).Flush()
		<-over
	})
	began := time.Now()
	end, done = call()
	if took := time.Since(began); end != callEnd(callNoAnswer{}) || took > 10*time.Second || len(turn) != 1 {
		t.Errorf("a slow one: %T after %s", end, took)
	}
	done()
}

// An answer is read where it lies, and says what a decoder makes of it: at a
// path, and without its secrets.
func TestWhatAnAnswerHolds(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	names := []string{"a", "b", "c", `q"}`, `s\`, "é"}
	space := func() string { return []string{"", "", " ", "\n\t"}[r.IntN(4)] }
	var write func(depth int) string
	write = func(depth int) string {
		out := ""
		switch n := r.IntN(8); {
		case n < 3 && depth < 5:
			for range r.IntN(4) {
				name, _ := json.Marshal(names[r.IntN(len(names))])
				if r.IntN(4) == 0 {
					name = []byte(`"\u0061"`) // a
				}
				if out != "" {
					out += ","
				}
				out += space() + string(name) + space() + ":" + write(depth+1)
			}
			out = "{" + out + space() + "}"
		case n < 5 && depth < 5:
			for range r.IntN(4) {
				if out != "" {
					out += ","
				}
				out += write(depth + 1)
			}
			out = "[" + out + space() + "]"
		default:
			out = []string{"1", "-2.50e3", "12345678901234567890", "true", "null", `""`, `"x"`, `"a\\\"]},{"`, `"\u00e9:"`}[r.IntN(9)]
		}
		return space() + out + space()
	}
	var drop func(v any, path []string)
	drop = func(v any, path []string) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				drop(e, path)
			}
		case map[string]any:
			if len(path) == 1 {
				delete(x, path[0])
			} else {
				drop(x[path[0]], path[1:])
			}
		}
	}
	there := 0
	for range 20000 {
		text, paths := write(0), []string{}
		for range 1 + r.IntN(3) {
			path := []string{}
			for range 1 + r.IntN(3) {
				path = append(path, names[r.IntN(3)])
			}
			paths = append(paths, strings.Join(path, "."))
		}
		whole, err := decodedJSON([]byte(text))
		if err != nil {
			t.Fatal(text, err)
		}
		if is, want := atPath(json.RawMessage(text), paths[0]), atPath(whole, paths[0]); !reflect.DeepEqual(is, want) {
			t.Fatalf("%s at %s: %v, want %v", text, paths[0], is, want)
		} else if is != nil {
			there++
		}
		got, err := decodedJSON(withoutSecrets(json.RawMessage(text), paths))
		for _, path := range paths {
			drop(whole, strings.Split(path, "."))
		}
		if err != nil || !reflect.DeepEqual(got, whole) {
			t.Fatalf("%s without %q: %v %v, want %v", text, paths, got, err, whole)
		}
	}
	if there < 500 {
		t.Errorf("%d of the paths led to something", there)
	}
	for _, text := range []string{`{"a":1`, `{"a":1} {}`, ``, `{"a" 1}`} {
		if got := withoutSecrets(json.RawMessage(text), []string{"b"}); string(got) != "null" {
			t.Errorf("%s: %s", text, got)
		}
	}
	// A name that is there twice is a secret both times.
	if got := withoutSecrets(json.RawMessage(`{"token":"x","n":1,"token":"y"}`), []string{"token"}); string(got) != `{"n":1}` {
		t.Errorf("twice: %s", got)
	}
}

// An answer is read to one byte past the most, whatever it says of its size; one
// that is cut off is none.
func TestHowAnAnswerIsRead(t *testing.T) {
	turn := make(chan struct{}, 1)
	for _, x := range []struct{ is, said, want, turns int }{
		{0, -1, 0, 0},
		{runner.Long, runner.Long, runner.Long, 0},
		{runner.Long + 1, -1, runner.Long + 1, 1},
		{3 * runner.Long, 3 * runner.Long, 3 * runner.Long, 1},
		{mostAnswer, mostAnswer, mostAnswer, 1},
		{mostAnswer + 9, mostAnswer + 9, mostAnswer + 1, 1},
		{mostAnswer + 9, -1, mostAnswer + 1, 1},
	} {
		is := bytes.Repeat([]byte("12345"), x.is/5+1)[:x.is]
		ctx, done := runner.WithTurn(context.Background(), turn)
		got, err := readAnswer(ctx, iotest.HalfReader(bytes.NewReader(is)), int64(x.said))
		if err != nil || !bytes.Equal(got, is[:x.want]) || len(turn) != x.turns {
			t.Errorf("%d bytes, said to be %d: %d read, %v, %d have the turn", x.is, x.said, len(got), err, len(turn))
		}
		done()
		// And what portal-api answers itself.
		ctx, done = runner.WithTurn(context.Background(), turn)
		own := &ownAnswer{heldAnswer: heldAnswer{header: http.Header{}}, ctx: ctx}
		if n, err := io.Copy(own, bytes.NewReader(is)); err != nil || int(n) != x.is || !bytes.Equal(own.body.Bytes(), is[:x.want]) || len(turn) != x.turns {
			t.Errorf("%d bytes of its own: %d kept, %v, %d have the turn", x.is, own.body.Len(), err, len(turn))
		}
		done()
	}
	for _, n := range []int{10, 2 * runner.Long} {
		cut := io.MultiReader(strings.NewReader(strings.Repeat("x", n)), iotest.ErrReader(io.ErrUnexpectedEOF))
		if got, err := readAnswer(context.Background(), cut, 4*runner.Long); err == nil {
			t.Errorf("cut off after %d bytes: %d read", n, len(got))
		}
	}
}
