package script

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A test's process is the test's own program with a word of its own.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "script" {
		as[os.Args[2]]()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func say(format string, a ...any) {
	_, _ = unix.Write(1, []byte(fmt.Sprintf(format, a...)+"\n"))
}

var as = map[string]func(){
	// heap grows its heap by one MiB after the other and says each.
	"heap": func() {
		runtime.GOMAXPROCS(1)
		debug.SetMemoryLimit(48 << 20)
		if err := lock(); err != nil {
			say("lock: %v", err)
			return
		}
		say("locked")
		var one [1]byte
		_, _ = unix.Read(0, one[:])
		var all [][]byte
		for {
			b := make([]byte, 1<<20)
			for i := range b {
				b[i] = 1
			}
			all = append(all, b)
			say("%d", len(all))
		}
	},
}

// How much a heap gets under the locks, and what the kernel counts for it.
func TestTheHeapUnderTheLocks(t *testing.T) {
	in, w, _ := os.Pipe()
	r, out, _ := os.Pipe()
	p := exec.Command("/proc/self/exe", "script", "heap")
	p.Env, p.Dir, p.Stdin, p.Stdout, p.SysProcAttr = []string{}, "/", in, out, attributes()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	began := time.Now()
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	in.Close()
	out.Close()
	lines := bufio.NewReader(r)
	first, _ := lines.ReadString('\n')
	t.Logf("%s after %s", strings.TrimSpace(first), time.Since(began))
	if first != "locked\n" {
		_ = p.Wait()
		t.Fatalf("it said %q, %v", first, p.ProcessState)
	}
	if err := locked(p.Process.Pid); err != nil {
		t.Errorf("from outside: %v", err)
	}
	s, err := statusOf(fmt.Sprintf("/proc/%d", p.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"VmData", "VmSize", "VmPTE", "RssAnon", "RssFile", "Threads", "Seccomp_filters"} {
		t.Logf("%s %s", name, s[name])
	}
	_, _ = w.Write([]byte{1})
	last := ""
	for {
		line, err := lines.ReadString('\n')
		if err == io.EOF {
			break
		}
		last = strings.TrimSpace(line)
	}
	_ = p.Wait()
	t.Logf("%s MiB of heap, then %v", last, p.ProcessState)
}
