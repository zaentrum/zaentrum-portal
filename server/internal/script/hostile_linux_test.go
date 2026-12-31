package script

import (
	"os"
	"slices"
	"strconv"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// What somebody would try who had broken out of the language: the calls to the
// kernel themselves, from a process with its locks on. Each ends the process
// before it does anything.

func init() {
	// tries makes one call and says that it lives. The parent's number is what it
	// had before its locks.
	as["tries"] = func(args []string) {
		parent := uintptr(os.Getppid())
		os.Exit(serve(func(Job) Result {
			tries[args[0]](parent)
			return Result{Answer: []byte(`{}`)}
		}))
	}
}

func call(number uintptr, args ...uintptr) {
	args = append(args, make([]uintptr, 6-len(args))...)
	_, _, _ = unix.RawSyscall6(number, args[0], args[1], args[2], args[3], args[4], args[5])
}

func text(s string) uintptr {
	b := append([]byte(s), 0)
	kept = append(kept, b)
	return uintptr(unsafe.Pointer(&b[0]))
}

// kept holds what the kernel is pointed to.
var kept [][]byte

func room(n int) uintptr {
	b := make([]byte, n)
	kept = append(kept, b)
	return uintptr(unsafe.Pointer(&b[0]))
}

const (
	here  = ^uintptr(99) // AT_FDCWD
	page  = 4096
	rw    = unix.PROT_READ | unix.PROT_WRITE
	own   = unix.MAP_PRIVATE | unix.MAP_ANONYMOUS
	noFD  = ^uintptr(0)
	child = uintptr(unix.SIGCHLD)
)

var tries = map[string]func(parent uintptr){
	"nothing": func(uintptr) {}, // the one that lives

	"open a file":          func(uintptr) { call(unix.SYS_OPENAT, here, text("/etc/passwd"), unix.O_RDONLY) },
	"open another way":     func(uintptr) { call(unix.SYS_OPENAT2, here, text("/etc/passwd"), room(24), 24) },
	"write a file":         func(uintptr) { call(unix.SYS_OPENAT, here, text("/tmp/x"), unix.O_CREAT|unix.O_WRONLY, 0o600) },
	"look at a file":       func(uintptr) { call(unix.SYS_STATX, here, text("/etc/passwd"), 0, unix.STATX_ALL, room(256)) },
	"read a link":          func(uintptr) { call(unix.SYS_READLINKAT, here, text("/proc/self/exe"), room(64), 64) },
	"remove a file":        func(uintptr) { call(unix.SYS_UNLINKAT, here, text("/tmp/x"), 0) },
	"another folder":       func(uintptr) { call(unix.SYS_CHDIR, text("/proc")) },
	"parent's environment": func(p uintptr) { call(unix.SYS_OPENAT, here, text("/proc/"+strconv.Itoa(int(p))+"/environ"), 0) },
	"parent's memory":      func(p uintptr) { call(unix.SYS_OPENAT, here, text("/proc/"+strconv.Itoa(int(p))+"/mem"), unix.O_RDWR) },

	"a connection":      func(uintptr) { call(unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_STREAM, 0) },
	"a socket of files": func(uintptr) { call(unix.SYS_SOCKET, unix.AF_UNIX, unix.SOCK_STREAM, 0) },
	"a packet":          func(uintptr) { call(unix.SYS_SOCKET, unix.AF_NETLINK, unix.SOCK_RAW, 0) },
	"two sockets":       func(uintptr) { call(unix.SYS_SOCKETPAIR, unix.AF_UNIX, unix.SOCK_STREAM, 0, room(8)) },
	"connect the pipe":  func(uintptr) { call(unix.SYS_CONNECT, 0, room(16), 16) },
	"send on the pipe":  func(uintptr) { call(unix.SYS_SENDTO, 1, room(8), 8, 0, 0, 0) },

	"a process":            func(uintptr) { call(unix.SYS_CLONE, child) },
	"a process that waits": func(uintptr) { call(unix.SYS_CLONE, unix.CLONE_VM|unix.CLONE_VFORK|child) },
	"a new namespace":      func(uintptr) { call(unix.SYS_CLONE, unix.CLONE_NEWUSER|child) },
	"a thread with more":   func(uintptr) { call(unix.SYS_CLONE, aThread|unix.CLONE_NEWNET) },
	"past the low half":    func(uintptr) { call(unix.SYS_CLONE, aThread|1<<32) },
	"a process newly":      func(uintptr) { call(unix.SYS_CLONE3, room(88), 88) },
	"another program":      func(uintptr) { call(unix.SYS_EXECVE, text("/proc/self/exe"), room(8), room(8)) },
	"another program at":   func(uintptr) { call(unix.SYS_EXECVEAT, here, text("/proc/self/exe"), room(8), room(8), 0) },
	"leave its namespace":  func(uintptr) { call(unix.SYS_UNSHARE, unix.CLONE_NEWUSER) },
	"join a namespace":     func(uintptr) { call(unix.SYS_SETNS, 0, 0) },

	"a signal to the parent":    func(p uintptr) { call(unix.SYS_KILL, p, 0) },
	"a signal to everyone":      func(uintptr) { call(unix.SYS_KILL, noFD, 0) },
	"a signal to its thread":    func(p uintptr) { call(unix.SYS_TGKILL, p, p, 0) },
	"a signal the old way":      func(p uintptr) { call(unix.SYS_TKILL, p, 0) },
	"a signal with a value":     func(p uintptr) { call(unix.SYS_RT_SIGQUEUEINFO, p, 0, room(128)) },
	"a handle of the parent":    func(p uintptr) { call(unix.SYS_PIDFD_OPEN, p, 0) },
	"the parent's descriptor":   func(uintptr) { call(unix.SYS_PIDFD_GETFD, 0, 1, 0) },
	"read the parent's memory":  func(p uintptr) { call(unix.SYS_PROCESS_VM_READV, p, room(16), 1, room(16), 1, 0) },
	"write the parent's memory": func(p uintptr) { call(unix.SYS_PROCESS_VM_WRITEV, p, room(16), 1, room(16), 1, 0) },
	"trace the parent":          func(p uintptr) { call(unix.SYS_PTRACE, unix.PTRACE_ATTACH, p, 0, 0) },
	"the parent's limits":       func(p uintptr) { call(unix.SYS_PRLIMIT64, p, unix.RLIMIT_NOFILE, 0, room(16)) },
	"its own limits":            func(uintptr) { call(unix.SYS_PRLIMIT64, 0, unix.RLIMIT_DATA, 0, room(16)) },
	"the parent's priority":     func(p uintptr) { call(unix.SYS_SETPRIORITY, unix.PRIO_PROCESS, p, 19) },
	"what the parent runs on":   func(p uintptr) { call(unix.SYS_SCHED_SETAFFINITY, p, 8, room(8)) },
	"its own privileges":        func(uintptr) { call(unix.SYS_PRCTL, unix.PR_SET_DUMPABLE, 1) },
	"another filter":            func(uintptr) { call(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, room(16)) },
	"another user":              func(uintptr) { call(unix.SYS_SETUID, 0) },

	"memory to run":           func(uintptr) { call(unix.SYS_MMAP, 0, page, rw|unix.PROT_EXEC, own, noFD, 0) },
	"memory that is shared":   func(uintptr) { call(unix.SYS_MMAP, 0, page, rw, unix.MAP_SHARED|unix.MAP_ANONYMOUS, noFD, 0) },
	"memory of a file":        func(uintptr) { call(unix.SYS_MMAP, 0, page, rw, unix.MAP_PRIVATE, 0, 0) },
	"memory that grows":       func(uintptr) { call(unix.SYS_MMAP, 0, page, rw, own|unix.MAP_GROWSDOWN, noFD, 0) },
	"memory of large pages":   func(uintptr) { call(unix.SYS_MMAP, 0, 2<<20, rw, own|unix.MAP_HUGETLB, noFD, 0) },
	"memory made to run":      func(uintptr) { call(unix.SYS_MPROTECT, 0, page, unix.PROT_READ|unix.PROT_EXEC) },
	"memory moved":            func(uintptr) { call(unix.SYS_MREMAP, 0, page, page, 0) },
	"memory with a name":      func(uintptr) { call(unix.SYS_MEMFD_CREATE, text("x"), 0) },
	"memory of the system":    func(uintptr) { call(unix.SYS_SHMGET, 0, page, unix.IPC_CREAT|0o600) },
	"the end of its data":     func(uintptr) { call(unix.SYS_BRK, 0) },
	"another way to the disk": func(uintptr) { call(unix.SYS_IO_URING_SETUP, 1, room(120)) },
	"one descriptor more":     func(uintptr) { call(unix.SYS_DUP, 1) },
	"what the pipe may do":    func(uintptr) { call(unix.SYS_FCNTL, 1, unix.F_SETFL, 0) },
	"another pipe":            func(uintptr) { call(unix.SYS_PIPE2, room(8), 0) },
	"a program of the kernel": func(uintptr) { call(unix.SYS_BPF, 0, room(128), 128) },
	"the kernel's counters":   func(uintptr) { call(unix.SYS_PERF_EVENT_OPEN, room(128), 0, noFD, noFD, 0) },
	"the kernel's keys":       func(uintptr) { call(unix.SYS_KEYCTL, 0, 0, 0) },
	"faults of its own":       func(uintptr) { call(unix.SYS_USERFAULTFD, 0) },
	"a disk":                  func(uintptr) { call(unix.SYS_MOUNT, text("x"), text("/tmp"), text("tmpfs"), 0, 0) },
	"the machine's name":      func(uintptr) { call(unix.SYS_UNAME, room(400)) },
	"a number of no call":     func(uintptr) { call(9999) },
	"a wait others may see":   func(uintptr) { call(unix.SYS_FUTEX, room(4), 0, 1, 0, 0, 0) },
	"a lock of the kernel's":  func(uintptr) { call(unix.SYS_FUTEX, room(4), 6|128, 0, 0, 0, 0) },
}

func TestEveryOtherCallEndsTheProcess(t *testing.T) {
	h := host(t)
	_ = logs(t)
	var names []string
	for name := range tries {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		h.args = []string{word, "tries", name}
		r := runs(t, h, Job{Code: body(`return {}`)})
		if name == "nothing" {
			if string(r.Answer) != `{}` {
				t.Errorf("one that tries nothing: %+v", r)
			}
			continue
		}
		if r.Reason != ScriptError || r.Details != "lock: a call to the system" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	t.Logf("%d calls tried", len(names)-1)
	h.args = []string{word}
	if r := runs(t, h, Job{Code: body(`return {}`)}); r.Reason != "" {
		t.Errorf("after them: %+v", r)
	}
}

// ─── the filter by itself ────────────────────────────────────────────────────

// shown is what the filter is shown of a call.
type shown struct {
	number, arch uint32
	args         [6]uint64
}

func (s shown) at(k uint32) uint32 {
	switch {
	case k == atNumber:
		return s.number
	case k == atArch:
		return s.arch
	case k >= atArgs && k < atArgs+48 && k%4 == 0:
		word := s.args[(k-atArgs)/8]
		if (k-atArgs)%8 == 4 {
			word >>= 32
		}
		return uint32(word)
	}
	panic("a load from nowhere")
}

// says runs the program as the kernel does.
func (s shown) says(rules []unix.SockFilter) uint32 {
	var loaded uint32
	for at := 0; ; at++ {
		switch rule := rules[at]; rule.Code {
		case unix.BPF_LD | unix.BPF_W | unix.BPF_ABS:
			loaded = s.at(rule.K)
		case unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K:
			if loaded == rule.K {
				at += int(rule.Jt)
			} else {
				at += int(rule.Jf)
			}
		case unix.BPF_RET | unix.BPF_K:
			return rule.K
		default:
			panic("an instruction the filter has no use for")
		}
	}
}

func TestTheFilterLetsThroughWhatItNames(t *testing.T) {
	const pid = 77
	rules := filter(pid)
	const no, yes = uint32(unix.SECCOMP_RET_KILL_PROCESS), uint32(unix.SECCOMP_RET_ALLOW)
	held := map[uint32]bool{unix.SYS_FUTEX: true, unix.SYS_CLONE: true, unix.SYS_MMAP: true, unix.SYS_TGKILL: true}
	for n := range uint32(2048) {
		want := no
		switch {
		case slices.Contains(calls, n):
			want = yes
		case n == probe:
			want = unix.SECCOMP_RET_ERRNO | uint32(probeSays)
		}
		for _, form := range []uint32{0, 0x40000000} { // the second is the calls' other form
			if form != 0 {
				want = no
			}
			if got := (shown{number: n | form, arch: arch}).says(rules); got != want {
				t.Errorf("call %#x: %#x, not %#x", n|form, got, want)
			}
		}
		for _, other := range []uint32{unix.AUDIT_ARCH_I386, unix.AUDIT_ARCH_ARM, 0} {
			if got := (shown{number: n, arch: other}).says(rules); got != no {
				t.Errorf("call %d of the machine %#x: %#x", n, other, got)
			}
		}
	}
	try := func(want uint32, number uint32, args ...uint64) {
		t.Helper()
		s := shown{number: number, arch: arch}
		copy(s.args[:], args)
		if got := s.says(rules); got != want {
			t.Errorf("call %d with %#x: %#x, not %#x", number, args, got, want)
		}
	}
	try(yes, unix.SYS_CLONE, aThread)
	try(yes, unix.SYS_TGKILL, pid, 1, 23)
	try(no, unix.SYS_TGKILL, pid+1, 1, 23)
	try(no, unix.SYS_TGKILL, 1<<32|pid, 1, 23)
	for bit := range 64 { // one bit more or less is another call
		try(no, unix.SYS_CLONE, aThread^1<<bit)
	}
	for op := range uint64(1024) { // of a futex, shared ones and those by the wall clock too
		want := no
		if op == 128 || op == 129 {
			want = yes
		}
		try(want, unix.SYS_FUTEX, 0, op)
		try(no, unix.SYS_FUTEX, 0, 1<<32|op)
	}
	const none, both = unix.PROT_NONE, unix.PROT_READ | unix.PROT_WRITE
	for _, prot := range []uint64{none, both} {
		try(yes, unix.SYS_MMAP, 0, 1, prot, own)
		try(yes, unix.SYS_MMAP, 0, 1, prot, own|unix.MAP_FIXED)
		for bit := range 64 {
			if with := uint64(own ^ 1<<bit); with != own|unix.MAP_FIXED {
				try(no, unix.SYS_MMAP, 0, 1, prot, with)
			}
			if with := prot ^ 1<<bit; with != none && with != both {
				try(no, unix.SYS_MMAP, 0, 1, with, own)
			}
		}
	}
	for n := range held {
		if slices.Contains(calls, n) {
			t.Errorf("call %d is let through whatever it is given", n)
		}
	}
}
