package script

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The locks of a script's process. It puts them on itself before it reads
// anything, and portal-api looks from outside whether they are on before it
// sends anything. Where one can't be put on or can't be seen, no script runs.

// limit is what the kernel holds the process to. It can't raise any again.
type limit struct {
	name  string
	which int
	most  uint64
}

var limits = []limit{
	{"memory", unix.RLIMIT_DATA, mostData},
	{"files", unix.RLIMIT_NOFILE, 0},
	{"file size", unix.RLIMIT_FSIZE, 0},
	{"processor time", unix.RLIMIT_CPU, uint64(mostTime/time.Second) + 1},
	// 1 and not 0: a kernel that hands its dumps to a program writes one at 0,
	// and none at 1. A dump would hold what the script was given.
	{"dump", unix.RLIMIT_CORE, 1},
}

// self is this program, whatever became of its file.
func self() (path, none string) { return "/proc/self/exe", "" }

// lock puts all of them on.
func lock() error {
	if withC {
		return errors.New("built with cgo, whose calls the filter doesn't know")
	}
	// The runtime opens two descriptors of its own with its first timer, which
	// may come at any time: they are there before the others are closed.
	time.AfterFunc(time.Hour, func() {}).Stop()
	if err := closeOthers(); err != nil {
		return fmt.Errorf("descriptors: %w", err)
	}
	// Where the pod's memory runs out all the same and the kernel ends one process,
	// it is this one; a container set to end as a whole goes with portal-api, which
	// is why the pod has room for both (mostPod). And portal-api goes before it to
	// the processor. Neither is a lock.
	_ = writeTo("/proc/self/oom_score_adj", "1000")
	_ = unix.Setpriority(unix.PRIO_PGRP, 0, 19)
	if err := putLimits(); err != nil {
		return err
	}
	if err := putFilter(); err != nil {
		return err
	}
	return memoryIsHeld()
}

func putLimits() error {
	for _, l := range limits {
		if err := unix.Setrlimit(l.which, &unix.Rlimit{Cur: l.most, Max: l.most}); err != nil {
			return fmt.Errorf("limit of %s: %w", l.name, err)
		}
	}
	return nil
}

// memoryIsHeld asks for more than the limit: a kernel may be told to only warn of it.
func memoryIsHeld() error {
	if at, _, no := unix.Syscall6(unix.SYS_MMAP, 0, mostData, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS, ^uintptr(0), 0); no != unix.ENOMEM {
		if no == 0 {
			_, _, _ = unix.Syscall(unix.SYS_MUNMAP, at, mostData, 0)
		}
		return errors.New("limit of memory: the kernel does not hold it")
	}
	return nil
}

// ours says that a descriptor's link is one of the runtime's own two.
func ours(link string) bool {
	return link == "anon_inode:[eventpoll]" || link == "anon_inode:[eventfd]"
}

// closeOthers leaves the pipe and the runtime's own open. The calls are the
// kernel's own: an os.File would open one more.
func closeOthers() error {
	const dir = "/proc/self/fd"
	at, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(at)
	var names []string
	for buf := make([]byte, 4<<10); ; {
		n, err := unix.ReadDirent(at, buf)
		if err != nil {
			return err
		}
		if n <= 0 {
			break
		}
		_, _, names = unix.ParseDirent(buf[:n], -1, names)
	}
	for _, name := range names {
		n, err := strconv.Atoi(name)
		if err != nil {
			return err
		}
		if n == 0 || n == 1 || n == at {
			continue
		}
		link := make([]byte, 64)
		size, err := unix.Readlinkat(at, name, link)
		if err != nil {
			return err
		}
		if !ours(string(link[:size])) {
			if err := unix.Close(n); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeTo(path, text string) error {
	at, err := unix.Open(path, unix.O_WRONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(at)
	_, err = unix.Write(at, []byte(text))
	return err
}

// ─── from outside ────────────────────────────────────────────────────────────

// status is a process's or a thread's, as the kernel tells it.
type status map[string]string

func statusOf(path string) (status, error) {
	text, err := os.ReadFile(path + "/status")
	if err != nil {
		return nil, err
	}
	out := status{}
	for line := range bytes.Lines(text) {
		name, value, _ := strings.Cut(string(line), ":")
		out[name] = strings.TrimSpace(value)
	}
	return out, nil
}

// kib is a size the status says in kB, in bytes; one it doesn't say is past every
// limit.
func (s status) kib(name string) uint64 {
	n, err := strconv.ParseUint(strings.TrimSuffix(s[name], " kB"), 10, 40)
	if err != nil {
		return 1 << 50
	}
	return n << 10
}

// locked looks from outside whether every lock of the process is on.
func locked(pid int) error {
	own, err := statusOf("/proc/self")
	if err != nil {
		return err
	}
	// A container's filter is on every process of it: the script's is one more.
	filters, err := strconv.Atoi(own["Seccomp_filters"])
	if err != nil {
		return errors.New("seccomp: the kernel doesn't say how many filters there are")
	}
	proc := "/proc/" + strconv.Itoa(pid)
	threads, err := os.ReadDir(proc + "/task")
	if err != nil {
		return err
	}
	for _, thread := range threads {
		s, err := statusOf(proc + "/task/" + thread.Name())
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue // it has ended
		}
		switch {
		case err != nil:
			return err
		case s["NoNewPrivs"] != "1":
			return errors.New("no-new-privs: not on")
		case s["Seccomp"] != "2" || s["Seccomp_filters"] != strconv.Itoa(filters+1):
			return errors.New("seccomp: not on")
		}
	}
	for _, l := range limits {
		var is unix.Rlimit
		if err := unix.Prlimit(pid, l.which, nil, &is); err != nil {
			return fmt.Errorf("limit of %s: %w", l.name, err)
		}
		if is.Cur != l.most || is.Max != l.most {
			return fmt.Errorf("limit of %s: not on", l.name)
		}
	}
	open, err := os.ReadDir(proc + "/fd")
	if err != nil {
		return fmt.Errorf("descriptors: %w", err)
	}
	for _, one := range open {
		link, err := os.Readlink(proc + "/fd/" + one.Name())
		if err != nil {
			return fmt.Errorf("descriptors: %w", err)
		}
		if one.Name() != "0" && one.Name() != "1" && !ours(link) {
			return errors.New("descriptors: more than the pipe")
		}
	}
	return nil
}

// overfull is the limit the process is past, memory or threads, and "" where it is
// past none. The kernel holds what it writes to; its page tables, its threads and
// what it touches of the runtime's table it doesn't.
func overfull(pid int) string {
	s, err := statusOf("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return unseen
	}
	return s.overfull()
}

func (s status) overfull() string {
	if s["RssAnon"] == "" {
		return "" // it has ended, and nobody took note yet
	}
	own, tables := s.kib("RssAnon"), s.kib("VmPTE")
	if own+tables > mostMemory {
		return memoryFull
	}
	if threads, err := strconv.Atoi(s["Threads"]); err != nil || threads > mostThreads {
		return fmt.Sprintf("threads: %d", mostThreads)
	}
	return ""
}

// attributes are of a process that ends with portal-api, or rather with the
// thread that began it, and is a group of its own, which its priority is set for.
func attributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL, Setpgid: true}
}
