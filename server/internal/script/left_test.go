package script

import (
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
)

// open is how many descriptors this process has.
func open(t *testing.T) int {
	t.Helper()
	dir := "/dev/fd"
	if runtime.GOOS == "linux" {
		dir = "/proc/self/fd"
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(names)
}

// After 200 starts, good ones and bad ones, nothing is left of them: no
// goroutine, no descriptor and no process.
func TestNothingIsLeftOf200Starts(t *testing.T) {
	h := host(t)
	_ = logs(t)
	h.own = 300 * time.Millisecond
	round := func(i int) time.Duration {
		h.args = []string{word}
		if i%10 == 9 {
			h.args = append(h.args, []string{"gone", "pours", "stays", "two"}[i/10%4])
		}
		began := time.Now()
		r := runs(t, h, Job{Code: body(`return {}`)})
		if (r.Reason == "") != (len(h.args) == 1) {
			t.Fatalf("%v: %+v", h.args, r)
		}
		return time.Since(began)
	}
	for i := range 20 {
		round(i) // what is made once is there
	}
	goroutines, descriptors := runtime.NumGoroutine(), open(t)
	var took []time.Duration
	for i := range 200 {
		if d := round(i); len(h.args) == 1 {
			took = append(took, d)
		}
	}
	slices.Sort(took)
	t.Logf("measured: a start with an empty script, median %s, longest %s", took[len(took)/2], took[len(took)-1])
	for began := time.Now(); runtime.NumGoroutine() > goroutines && time.Since(began) < 5*time.Second; {
		time.Sleep(10 * time.Millisecond) // one that has said it is done may still be ending
	}
	if n := runtime.NumGoroutine(); n > goroutines {
		t.Errorf("%d goroutines, before %d", n, goroutines)
	}
	if n := open(t); n > descriptors {
		t.Errorf("%d descriptors, before %d", n, descriptors)
	}
	var is syscall.WaitStatus
	if pid, err := syscall.Wait4(-1, &is, syscall.WNOHANG, nil); err != syscall.ECHILD {
		t.Errorf("a process is left: %d, %v", pid, err)
	}
}
