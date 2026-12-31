package script

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The locks against the kernel this runs on: check-scripts.sh runs these in
// portal-api's image, confined as its pod is.

const withoutLocks = false

func init() {
	for name, does := range map[string]func([]string){
		// lies says that it is locked, with one lock left out.
		"lies": func(args []string) {
			if err := lies[args[0]](); err != nil {
				_ = send(pipe(1), []byte("sample: "+err.Error()), mostDetails)
				os.Exit(1)
			}
			_ = send(pipe(1), nil, 0)
			if _, err := receive(pipe(0), mostJob); err == nil {
				answers(`{"answer":{"it":"got its job"}}`)
			}
			forever()
		},
		// heap grows the heap until the kernel gives no more.
		"heap": func([]string) {
			os.Exit(serve(func(Job) Result {
				var all [][]byte
				for {
					b := make([]byte, 1<<20)
					touch(b)
					all = append(all, b)
				}
			}))
		},
		// maps takes memory from the kernel itself, and says how much it got.
		"maps": func([]string) {
			os.Exit(serve(func(Job) Result {
				n := 0
				for mapped(1 << 20) {
					n++
				}
				return Result{Answer: fmt.Appendf(nil, `{"mib":%d}`, n)}
			}))
		},
		// table writes to all of the runtime's own table too, which is in the
		// kernel's count from the start.
		"table": func([]string) {
			table := largest()
			os.Exit(serve(func(Job) Result {
				for size := uintptr(1 << 20); size >= page; size /= 2 {
					for mapped(size) {
					}
				}
				touch(table)
				forever()
				return Result{}
			}))
		},
		// threads has each of 40 wait for the pipe by itself.
		"threads": func([]string) {
			os.Exit(serve(func(Job) Result {
				for range 40 {
					go func() { _, _ = unix.Read(0, make([]byte, 1)) }()
				}
				forever()
				return Result{}
			}))
		},
		// parent is a portal-api whose script burns.
		"parent": func([]string) {
			h := New()
			h.args = append(h.args, "burns")
			h.began = func(pid int) { fmt.Println(pid) }
			_, _ = h.Run(context.Background(), Job{Code: body(`return {}`)})
		},
	} {
		as[name] = does
	}
}

// touch writes what is there, page by page.
func touch(b []byte) {
	for i := 0; i < len(b); i += page {
		atomic.AddInt32((*int32)(unsafe.Pointer(&b[i])), 0)
	}
}

// at is the memory at an address the kernel gave.
func at(address, size uintptr) []byte {
	return unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&address))), size)
}

func mapped(size uintptr) bool {
	address, _, no := unix.RawSyscall6(unix.SYS_MMAP, 0, size, rw, own, noFD, 0)
	if no != 0 {
		return false
	}
	touch(at(address, size))
	return true
}

// largest is the largest piece of memory the process has at its start.
func largest() []byte {
	maps, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		panic(err)
	}
	var from, size uintptr
	for _, line := range strings.Split(string(maps), "\n") {
		var a, b uintptr
		var may string
		if n, _ := fmt.Sscanf(line, "%x-%x %s", &a, &b, &may); n == 3 && may == "rw-p" && b-a > size {
			from, size = a, b-a
		}
	}
	return at(from, size)
}

// noNewPrivileges is that lock alone, on every thread.
func noNewPrivileges() error {
	if _, _, no := syscall.AllThreadsSyscall(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0); no != 0 {
		return no
	}
	return nil
}

var lies = map[string]func() error{
	"all of them": func() error { return nil },
	"the filter": func() error {
		if err := closeOthers(); err != nil {
			return err
		}
		if err := putLimits(); err != nil {
			return err
		}
		return noNewPrivileges()
	},
	"the limits": func() error {
		if err := closeOthers(); err != nil {
			return err
		}
		return putFilter()
	},
	"the descriptors": func() error {
		if err := putLimits(); err != nil {
			return err
		}
		return putFilter()
	},
	// A filter on the thread that puts it, and on no other.
	"the other threads": func() error {
		runtime.LockOSThread()
		if err := closeOthers(); err != nil {
			return err
		}
		if err := putLimits(); err != nil {
			return err
		}
		if err := noNewPrivileges(); err != nil {
			return err
		}
		rules := filter(os.Getpid())
		program := unix.SockFprog{Len: uint16(len(rules)), Filter: &rules[0]}
		if _, _, no := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&program))); no != 0 {
			return no
		}
		return nil
	},
}

// A process's word that it is locked is not taken for it.
func TestPortalAPILooksForItself(t *testing.T) {
	none := "lock: no-new-privs: not on"
	if own, err := statusOf("/proc/self"); err != nil {
		t.Fatal(err)
	} else if own["NoNewPrivs"] == "1" { // a container's, which every process of it has
		none = "lock: seccomp: not on"
	}
	for left, want := range map[string]string{
		"all of them":       none,
		"the filter":        "lock: seccomp: not on",
		"the other threads": "lock: seccomp: not on",
		"the limits":        "lock: limit of memory: not on",
		"the descriptors":   "lock: descriptors: more than the pipe",
	} {
		h, l := host(t, "lies", left), logs(t)
		r := runs(t, h, Job{Code: body(`return {}`), Input: []byte(`{"q":"` + secret + `"}`)})
		if r.Reason != ScriptError || r.Details != want {
			t.Errorf("without %s: %+v %s", left, r, r.Answer)
		}
		_ = runs(t, h, Job{Code: body(`return {}`)}) // the log says it once
		if said := l.String(); strings.Count(said, "scripts: none ran, "+r.Details) != 1 || strings.Contains(said, secret) {
			t.Errorf("without %s it logged %q", left, said)
		}
	}
}

// Each of the kernel's limits that is another than it says is seen.
func TestEachLimitIsLookedAt(t *testing.T) {
	if noneHere() != "" {
		t.Skip(noneHere())
	}
	for i, l := range limits {
		limits[i].most++
		h := host(t)
		_ = logs(t)
		// The process is the same program, whose numbers are as they were.
		if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != ScriptError || r.Details != "lock: limit of "+l.name+": not on" {
			t.Errorf("limit of %s: %+v", l.name, r)
		}
		limits[i] = l
	}
}

func TestTheMemoryAProcessGets(t *testing.T) {
	h := host(t, "heap")
	_ = logs(t)
	if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != OverLimit || r.Details != memoryFull && r.Details != "memory or depth" {
		t.Errorf("a heap that grows: %+v", r)
	}
	h.args = []string{word, "maps"}
	r := runs(t, h, Job{Code: body(`return {}`)})
	got, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(string(r.Answer), `{"mib":`), "}"))
	t.Logf("measured: %d MiB from the kernel itself", got)
	if got < 40 || got > 64 {
		t.Errorf("memory from the kernel itself: %+v %s", r, r.Answer)
	}
	h.args = []string{word, "table"}
	if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != OverLimit || r.Details != memoryFull {
		t.Errorf("all it can write to: %+v", r)
	}
	h.args = []string{word, "threads"}
	if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != OverLimit || r.Details != "threads: 16" {
		t.Errorf("threads: %+v", r)
	}
	// The language's own way to much memory in one step.
	h.args = []string{word}
	for _, code := range []string{`return {"n": len(list(range(100000000)))}`, `return {"n": len("x" * 100000000)}`, `return {"n": len([0] * 100000000)}`} {
		if r := runs(t, h, Job{Code: body(code)}); r.Answer != nil || r.Reason != OverLimit && r.Reason != ScriptError {
			t.Errorf("%s: %+v", code, r)
		} else {
			t.Logf("%s: %s, %s", code, r.Reason, r.Details)
		}
	}
	if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != "" {
		t.Errorf("after them: %+v", r)
	}
}

// What counts for a process's memory: what it wrote to and its page tables
// together, and a size that isn't said is past every limit.
func TestWhatCountsForAProcess(t *testing.T) {
	kib := func(n int) string { return fmt.Sprintf("%d kB", n) }
	for _, c := range []struct {
		own, tables, threads, want string
	}{
		{kib(60 << 10), kib(4 << 10), "16", ""},
		{kib(60 << 10), kib(4<<10 + 4), "16", memoryFull},
		{kib(1 << 10), kib(64 << 10), "1", memoryFull},
		{kib(64<<10 + 4), kib(0), "1", memoryFull},
		{kib(1), "", "1", memoryFull},
		{kib(1), kib(1), "17", "threads: 16"},
		{kib(1), kib(1), "", "threads: 16"},
		{"", "", "", ""},
	} {
		if got := (status{"RssAnon": c.own, "VmPTE": c.tables, "Threads": c.threads}).overfull(); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

// In a pod of the size that is asked for, portal-api at the most it may have and
// a process that writes to all it can get, which nobody looks at in time: the
// kernel never runs out, which could end the whole container.
func TestThePodHasRoomForBoth(t *testing.T) {
	if os.Getenv("SCRIPT_TEST_HOLDS") == "" {
		t.Skip("SCRIPT_TEST_HOLDS not set — check-scripts.sh runs it in a container of its own")
	}
	events := func() string {
		said, err := os.ReadFile("/sys/fs/cgroup/memory.events")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(string(said)), " ")
	}
	s, err := statusOf("/proc/self")
	if err != nil {
		t.Fatal(err)
	}
	portal, err := unix.Mmap(-1, 0, 250<<20-int(s.kib("RssAnon")), rw, own)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Munmap(portal) }()
	touch(portal)
	h := host(t, "table")
	_ = logs(t)
	h.own, h.between = 500*time.Millisecond, time.Hour
	for range 10 {
		if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != OverLimit || r.Details != "time: 500ms" {
			t.Errorf("%+v", r)
		}
	}
	peak, _ := os.ReadFile("/sys/fs/cgroup/memory.peak")
	t.Logf("measured: peak %s, %s", strings.TrimSpace(string(peak)), events())
	if said := events(); !strings.Contains(said, " oom 0 oom_kill 0") {
		t.Errorf("the kernel ran out: %s", said)
	}
}

// The kernel ends a process that burns, where portal-api doesn't come to it.
func TestTheKernelsLimitOfTime(t *testing.T) {
	h := host(t, "burns")
	_ = logs(t)
	h.own = 3 * time.Minute
	began := time.Now()
	if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != OverLimit || r.Details != "time: 5s" {
		t.Errorf("%+v", r)
	}
	t.Logf("ended after %s", time.Since(began))
}

// isLocked waits until the process of this number has its locks.
func isLocked(t *testing.T, pid int) {
	t.Helper()
	for began := time.Now(); locked(pid) != nil; time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatalf("not locked: %v", locked(pid))
		}
	}
}

// What a process has, seen from outside: no environment, two words, two pipes
// and nothing of the job.
func TestWhatAProcessHas(t *testing.T) {
	t.Setenv("PORTAL_SAMPLE", secret)
	h := host(t, "sleeps")
	_ = logs(t)
	pids := make(chan int, 1)
	h.began = func(pid int) { pids <- pid }
	ctx, cancel := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() {
		defer close(over)
		_, _ = h.Run(ctx, Job{Code: body(`return "` + secret + `"`), Input: []byte(`{"q":"` + secret + `"}`), Calls: []string{secret}})
	}()
	pid := <-pids
	isLocked(t, pid)
	proc := "/proc/" + strconv.Itoa(pid)
	if env, err := os.ReadFile(proc + "/environ"); err != nil || len(env) != 0 {
		t.Errorf("its environment: %q, %v", env, err)
	}
	if line, err := os.ReadFile(proc + "/cmdline"); err != nil || string(line) != "portal-api\x00script\x00sleeps\x00" {
		t.Errorf("its words: %q, %v", line, err)
	}
	if dir, err := os.Readlink(proc + "/cwd"); err != nil || dir != "/" {
		t.Errorf("its folder: %q, %v", dir, err)
	}
	fds, err := os.ReadDir(proc + "/fd")
	if err != nil {
		t.Fatal(err)
	}
	pipes := 0
	for _, fd := range fds {
		if link, _ := os.Readlink(proc + "/fd/" + fd.Name()); strings.HasPrefix(link, "pipe:") {
			pipes++
		} else if !ours(link) {
			t.Errorf("it has %s open", link)
		}
	}
	if pipes != 2 {
		t.Errorf("%d pipes", pipes)
	}
	s, err := statusOf(proc)
	if err != nil {
		t.Fatal(err)
	}
	if nice, err := unix.Getpriority(unix.PRIO_PROCESS, pid); err != nil || nice != 1 { // as the kernel says 19
		t.Errorf("its priority: %d, %v", nice, err)
	}
	if first, err := os.ReadFile(proc + "/oom_score_adj"); err != nil || strings.TrimSpace(string(first)) != "1000" {
		t.Errorf("it doesn't go first: %q, %v", first, err)
	}
	var said []string
	for _, name := range []string{"VmData", "VmPTE", "RssAnon", "RssFile", "Threads", "Seccomp_filters"} {
		said = append(said, name+" "+s[name])
	}
	t.Logf("measured: a locked process that waits: %s", strings.Join(said, ", "))
	cancel()
	<-over
}

// Where portal-api dies its script's process does too, at once.
func TestTheProcessEndsWithPortalAPI(t *testing.T) {
	_ = host(t)
	p := exec.Command("/proc/self/exe", word, "parent")
	out, err := p.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	isLocked(t, pid)
	if err := p.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()
	for began := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		s, err := statusOf("/proc/" + strconv.Itoa(pid))
		if err != nil || strings.HasPrefix(s["State"], "Z") {
			t.Logf("gone after %s", time.Since(began))
			break
		}
		if time.Since(began) > 2*time.Second { // it would burn for 5
			_ = unix.Kill(pid, unix.SIGKILL)
			t.Fatalf("it goes on: %s", s["State"])
		}
	}
	// In a container it is this process's to bury.
	var is unix.WaitStatus
	_, _ = unix.Wait4(pid, &is, 0, nil)
}

// While a script burns portal-api answers. The two share the container's part of
// a processor: how long a request waits is what is measured.
func TestPortalAPIAnswersWhileAScriptBurns(t *testing.T) {
	h := host(t, "burns")
	_ = logs(t)
	on, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"status":"UP"}`) })}
	go func() { _ = server.Serve(on) }()
	defer server.Close()
	client := &http.Client{Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()
	ask := func(until <-chan struct{}) []time.Duration {
		var took []time.Duration
		for {
			select {
			case <-until:
				slices.Sort(took)
				return took
			case <-time.After(10 * time.Millisecond):
			}
			began := time.Now()
			r, err := client.Get("http://" + on.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, r.Body)
			r.Body.Close()
			took = append(took, time.Since(began))
		}
	}
	quiet, enough := context.WithTimeout(context.Background(), 5*time.Second)
	defer enough()
	before := ask(quiet.Done())
	over := make(chan struct{})
	go func() {
		defer close(over)
		if r, err := h.Run(context.Background(), Job{Code: body(`return {}`)}); err != nil || r.Details != "time: 5s" {
			t.Errorf("%+v, %v", r, err)
		}
	}()
	during := ask(over)
	for _, c := range []struct {
		name string
		took []time.Duration
	}{{"without a script", before}, {"while one burns", during}} {
		n := len(c.took)
		if n < 10 {
			t.Fatalf("%s: %d requests", c.name, n)
		}
		t.Logf("measured: %s: %d requests, median %s, 95 of 100 within %s, longest %s", c.name, n, c.took[n/2], c.took[n*95/100], c.took[n-1])
	}
	if longest := during[len(during)-1]; longest > 2*time.Second {
		t.Errorf("a request waited %s", longest)
	}
}
