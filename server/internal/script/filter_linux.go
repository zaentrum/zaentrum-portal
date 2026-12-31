package script

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The filter of a script's process: the calls to the kernel Go's runtime makes
// to go on, and no other. None of them opens, connects, starts a process or
// reaches another one. Any other call kills the process at once.

// probe is a harmless call the filter answers by itself, with a number nothing
// else answers: who gets it knows that the filter is on.
const (
	probe     = unix.SYS_GETPPID
	probeSays = unix.EDOTDOT
)

// aThread is how Go's runtime begins a thread: of this process, never a new one.
// On one machine it says in the same call where the thread's own data are.
const aThread = threadsData | unix.CLONE_VM | unix.CLONE_FS | unix.CLONE_FILES | unix.CLONE_SIGHAND | unix.CLONE_SYSVSEM | unix.CLONE_THREAD

// The two of the many things a futex can do that the runtime asks for.
const (
	waitOwn = 0 | 128 // FUTEX_WAIT, private
	wakeOwn = 1 | 128 // FUTEX_WAKE, private
)

// calls are those that may be made whatever they are given: only the pipe and
// the runtime's own two descriptors are open to read, write and wait for.
var calls = []uint32{
	unix.SYS_READ, unix.SYS_WRITE, unix.SYS_EPOLL_PWAIT,
	unix.SYS_NANOSLEEP, unix.SYS_CLOCK_GETTIME, unix.SYS_SCHED_YIELD, unix.SYS_RESTART_SYSCALL,
	unix.SYS_MUNMAP, unix.SYS_MADVISE,
	unix.SYS_RT_SIGPROCMASK, unix.SYS_RT_SIGACTION, unix.SYS_RT_SIGRETURN, unix.SYS_SIGALTSTACK,
	unix.SYS_GETPID, unix.SYS_GETTID,
	unix.SYS_EXIT, unix.SYS_EXIT_GROUP,
}

// The places in what the filter is shown of a call (struct seccomp_data).
const (
	atNumber = 0
	atArch   = 4
	atArgs   = 16
)

func is(code uint16, k uint32) unix.SockFilter { return unix.SockFilter{Code: code, K: k} }

func load(at uint32) unix.SockFilter { return is(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, at) }

func answer(what uint32) unix.SockFilter { return is(unix.BPF_RET|unix.BPF_K, what) }

// equal skips yes instructions where what was loaded is k, and no where not.
func equal(k uint32, yes, no int) unix.SockFilter {
	return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: uint8(yes), Jf: uint8(no), K: k}
}

// only goes on where the argument is one of values, all its 64 bits, and kills
// otherwise.
func only(argument uint32, values ...uint32) []unix.SockFilter {
	at := atArgs + 8*argument // both machines keep the low half first
	out := []unix.SockFilter{load(at + 4), equal(0, 1, 0), answer(unix.SECCOMP_RET_KILL_PROCESS), load(at)}
	for i, v := range values {
		out = append(out, equal(v, len(values)-i, 0))
	}
	return append(out, answer(unix.SECCOMP_RET_KILL_PROCESS))
}

// filter is the program for the process of this number.
func filter(pid int) []unix.SockFilter {
	out := []unix.SockFilter{load(atArch), equal(arch, 1, 0), answer(unix.SECCOMP_RET_KILL_PROCESS), load(atNumber)}
	when := func(number uint32, then []unix.SockFilter, end uint32) {
		out = append(out, equal(number, 0, len(then)+1))
		out = append(append(out, then...), answer(end))
	}
	for _, number := range calls {
		when(number, nil, unix.SECCOMP_RET_ALLOW)
	}
	when(probe, nil, unix.SECCOMP_RET_ERRNO|uint32(probeSays))
	// Its threads wait for and wake each other, within the process alone.
	when(unix.SYS_FUTEX, only(1, waitOwn, wakeOwn), unix.SECCOMP_RET_ALLOW)
	when(unix.SYS_CLONE, only(0, aThread), unix.SECCOMP_RET_ALLOW)
	// Memory of its own, never shared, of no file and never to be run.
	when(unix.SYS_MMAP, append(only(2, unix.PROT_NONE, unix.PROT_READ|unix.PROT_WRITE),
		only(3, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS|unix.MAP_FIXED)...), unix.SECCOMP_RET_ALLOW)
	// The runtime interrupts its own threads.
	when(unix.SYS_TGKILL, only(0, uint32(pid)), unix.SECCOMP_RET_ALLOW)
	return append(out, answer(unix.SECCOMP_RET_KILL_PROCESS))
}

// putFilter puts the filter on every thread of the process, and has each never
// gain a right again.
func putFilter() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	kill := uint32(unix.SECCOMP_RET_KILL_PROCESS)
	if _, _, no := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_GET_ACTION_AVAIL, 0, uintptr(unsafe.Pointer(&kill))); no != 0 {
		return fmt.Errorf("seccomp: %w", no)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no-new-privs: %w", err)
	}
	rules := filter(os.Getpid())
	program := unix.SockFprog{Len: uint16(len(rules)), Filter: &rules[0]}
	left, _, no := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(rules)
	switch {
	case no != 0:
		return fmt.Errorf("seccomp: %w", no)
	case left != 0:
		return errors.New("seccomp: a thread is without it")
	}
	if _, _, no := unix.RawSyscall(probe, 0, 0, 0); no != probeSays {
		return errors.New("seccomp: the filter does not answer")
	}
	return nil
}
