package script

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// portal-api's side against real processes: the test's own program, started as
// portal-api starts itself, with a word more for one that behaves badly.

func TestMain(m *testing.M) {
	if Started(os.Args) {
		Main()
	}
	if len(os.Args) > 2 && os.Args[1] == word {
		as[os.Args[2]](os.Args[3:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func forever() { time.Sleep(time.Hour) }

// begins is a process that has its locks and says so.
func begins() {
	if err := lock(); err != nil {
		_ = send(pipe(1), []byte(err.Error()), mostDetails)
		os.Exit(1)
	}
	_ = send(pipe(1), nil, 0)
}

// given is one that has read its job too.
func given() {
	begins()
	if _, err := receive(pipe(0), mostJob); err != nil {
		os.Exit(1)
	}
}

func says(b ...byte) { _, _ = pipe(1).Write(b) }

func length(n uint32) []byte { return binary.BigEndian.AppendUint32(nil, n) }

func pours() {
	for b := make([]byte, 64<<10); ; {
		if _, err := pipe(1).Write(b); err != nil {
			os.Exit(0)
		}
	}
}

func answers(text string) { _ = send(pipe(1), []byte(text), mostResult) }

// as are the processes that behave badly, by their word.
var as = map[string]func(args []string){
	"mute":           func([]string) { forever() },
	"gone":           func([]string) {},
	"gone-later":     func([]string) { given() },
	"a-lock":         func([]string) { answers("sample: not on"); forever() },
	"pours-at-start": func([]string) { says(length(1 << 30)...); pours() },
	"half-a-start":   func([]string) { says(0, 0); forever() },
	"deaf":           func([]string) { begins(); forever() },
	"half":           func([]string) { given(); says(append(length(100), "abc"...)...); forever() },
	"too-long":       func([]string) { given(); says(length(1<<32 - 1)...); pours() },
	"pours":          func([]string) { given(); says(length(mostResult)...); pours() },
	"two":            func([]string) { given(); answers(`{"answer":{}}`); answers(`{"answer":{}}`) },
	"stays":          func([]string) { given(); answers(`{"answer":{}}`); forever() },
	"nonsense":       func([]string) { given(); answers("\x00\xff{") },
	"asks-for-more":  func([]string) { given(); answers(`{"ask":{"kind":"call","command":"b","with":{}}}`) },
	"burns":          func([]string) { os.Exit(serve(func(Job) Result { return burns() })) },
	"sleeps":         func([]string) { os.Exit(serve(func(Job) Result { forever(); return Result{} })) },
	"faults":         func([]string) { os.Exit(serve(func(Job) Result { panic("sample") })) },
}

func burns() Result {
	for n := 0; ; n++ {
		if n < 0 {
			return Result{}
		}
	}
}

// host is one that starts the process of this word, "" for an ordinary one.
func host(t *testing.T, args ...string) *Host {
	t.Helper()
	if why := noneHere(); why != "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no script runs in CI: " + why)
		}
		t.Skip("no script runs here: " + why)
	}
	h := New()
	if h.none != "" {
		t.Fatal(h.none)
	}
	h.args = append(h.args, args...)
	return h
}

// logged is what this side logs until the test ends.
type logged struct {
	sync.Mutex
	bytes.Buffer
}

func (l *logged) Write(b []byte) (int, error) {
	l.Lock()
	defer l.Unlock()
	return l.Buffer.Write(b)
}

func (l *logged) String() string {
	l.Lock()
	defer l.Unlock()
	return l.Buffer.String()
}

func logs(t *testing.T) *logged {
	l := new(logged)
	before := log.Writer()
	log.SetOutput(l)
	t.Cleanup(func() { log.SetOutput(before) })
	return l
}

// secret is in what scripts are given and say, and in no log line.
const secret = "s3cr3t"

func runs(t *testing.T, h *Host, job Job) Result {
	t.Helper()
	r, err := h.Run(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAScriptRunsInAProcess(t *testing.T) {
	h, l := host(t), logs(t)
	if said := h.Look(context.Background()); said != "scripts: ready" {
		t.Fatalf("it looked and said %q", said)
	}
	job := Job{Code: body(`x = call("a", {"q": input["q"]})`, `return {"x": x["n"], "q": input["q"]}`), Input: json.RawMessage(`{"q":"` + secret + `"}`), Calls: []string{"a"}}
	r := runs(t, h, job)
	if r.Ask == nil || string(r.Ask.With) != `{"q":"`+secret+`"}` {
		t.Fatalf("%+v", r)
	}
	job.Asked = []Asked{{Ask: *r.Ask, Answer: json.RawMessage(`{"n":3}`)}}
	if r = runs(t, h, job); string(r.Answer) != `{"x":3,"q":"`+secret+`"}` || r.Steps == 0 {
		t.Fatalf("%+v", r)
	}
	if r = runs(t, h, Job{Code: "def run(input)\n", Check: true}); r.Reason != ScriptError || r.Line != 1 {
		t.Errorf("a code only read: %+v", r)
	}
	if r = runs(t, h, Job{Code: body(`fail(input["q"])`), Input: job.Input}); r.Reason != ScriptError || r.Details != "fail: "+secret {
		t.Errorf("%+v", r)
	}
	// The most it can be given: its size is past what a pipe holds.
	full := Job{Code: body(`return {"n": len(input["s"])}`), Input: json.RawMessage(`{"s":"` + strings.Repeat("x", mostInput-8) + `"}`)}
	for range 4 {
		full.Asked = append(full.Asked, Asked{Ask: Ask{Kind: Plan, Command: "a", With: json.RawMessage(`{}`)}, Answer: full.Input})
	}
	if r = runs(t, h, full); string(r.Answer) != fmt.Sprintf(`{"n":%d}`, mostInput-8) {
		t.Errorf("the largest job: %+v", r)
	}
	if r = runs(t, h, Job{Code: strings.Repeat("#", mostCode+1)}); r.Reason != OverLimit {
		t.Errorf("a code too long: %+v", r)
	}
	if l.String() != "" {
		t.Errorf("it logged %s", l)
	}
}

// Whatever a process does, it is ended, portal-api says why, and the next one
// runs as ever.
func TestAProcessThatBehavesBadly(t *testing.T) {
	const brief = 700 * time.Millisecond
	lost := failed(ScriptError, "process: no result")
	for _, c := range []struct {
		word string
		want Result
	}{
		{"mute", failed(OverLimit, "start: 700ms")},
		{"half-a-start", failed(OverLimit, "start: 700ms")},
		{"gone", lost},
		{"gone-later", lost},
		{"a-lock", failed(ScriptError, "lock: sample: not on")},
		{"pours-at-start", lost},
		{"deaf", failed(OverLimit, "time: 700ms")},
		{"half", failed(OverLimit, "time: 700ms")},
		{"too-long", lost},
		{"pours", lost},
		{"two", lost},
		{"stays", failed(OverLimit, "time: 700ms")},
		{"nonsense", lost},
		{"asks-for-more", lost},
		{"burns", failed(OverLimit, "time: 700ms")},
		{"sleeps", failed(OverLimit, "time: 700ms")},
		{"faults", failed(OverLimit, memoryFull)}, // Go's own end, as at the limit of memory
	} {
		h, l := host(t, c.word), logs(t)
		if h.own = brief; strings.HasPrefix(c.want.Details, "start") {
			h.start = brief
		}
		job := Job{Code: body(`return {}`), Calls: []string{"a"}, Input: json.RawMessage(`{"q":"` + secret + strings.Repeat("x", 200<<10) + `"}`)}
		began := time.Now()
		r := runs(t, h, job)
		if r.Reason != c.want.Reason || r.Details != c.want.Details || r.Answer != nil || r.Ask != nil {
			t.Errorf("%s: %+v, not %+v", c.word, r, c.want)
		}
		if took := time.Since(began); took > 8*time.Second {
			t.Errorf("%s: ended after %s", c.word, took)
		}
		if strings.Contains(l.String(), secret) {
			t.Errorf("%s: what the script was given is in the log", c.word)
		}
		h.args, h.own = []string{word}, mostTime
		h.start = mostStart
		if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != "" {
			t.Errorf("after %s: %+v", c.word, r)
		}
	}
}

// One at a time: the next begins when the one before is over, and who doesn't
// want to wait any more isn't kept.
func TestOneScriptAtATime(t *testing.T) {
	h := host(t)
	last, starts := 0, 0
	h.began = func(pid int) { // under the host's one place
		if last != 0 && syscall.Kill(last, 0) != syscall.ESRCH {
			t.Error("one began while another was there")
		}
		last, starts = pid, starts+1
	}
	var all sync.WaitGroup
	for range 6 {
		all.Add(1)
		go func() {
			defer all.Done()
			if r, err := h.Run(context.Background(), Job{Code: body(`return {}`)}); err != nil || r.Reason != "" {
				t.Errorf("%+v, %v", r, err)
			}
		}()
	}
	all.Wait()
	if starts != 6 {
		t.Errorf("%d processes for 6 scripts", starts)
	}

	h.args = []string{word, "burns"}
	began := make(chan int, 2)
	h.began = func(pid int) { began <- pid }
	ctx, cancel := context.WithCancel(context.Background())
	over := make(chan error)
	go func() {
		_, err := h.Run(ctx, Job{Code: body(`return {}`)})
		over <- err
	}()
	pid := <-began
	gone, leave := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer leave()
	if _, err := h.Run(gone, Job{Code: body(`return {}`)}); !errors.Is(err, context.DeadlineExceeded) || len(began) != 0 {
		t.Errorf("who waits is kept: %v", err)
	}
	cancel()
	if err := <-over; !errors.Is(err, context.Canceled) {
		t.Errorf("the one that ran: %v", err)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Errorf("its process is there: %v", err)
	}
	h.args = []string{word}
	if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != "" {
		t.Errorf("the place isn't free: %+v", r)
	}
}
