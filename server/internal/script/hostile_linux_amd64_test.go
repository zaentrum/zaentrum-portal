package script

import "golang.org/x/sys/unix"

// The calls only this machine has: the older forms, and those with a bit in
// their number that means another form of them all.
func init() {
	const other = 0x40000000
	for name, try := range map[string]func(uintptr){
		"open the old way":           func(uintptr) { call(unix.SYS_OPEN, text("/etc/passwd"), 0) },
		"a process the old way":      func(uintptr) { call(unix.SYS_FORK) },
		"a process that waits, old":  func(uintptr) { call(unix.SYS_VFORK) },
		"its own thread's registers": func(uintptr) { call(unix.SYS_ARCH_PRCTL, 0x1003, room(8)) },
		"the other form of a call":   func(uintptr) { call(other|unix.SYS_GETPID, 0) },
		"the other form of an open":  func(uintptr) { call(other|unix.SYS_OPENAT, here, text("/etc/passwd"), 0) },
	} {
		tries[name] = try
	}
}
