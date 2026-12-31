package script

import "golang.org/x/sys/unix"

// arch is the one machine whose calls the filter knows. The calls of its second
// form, with a bit of their own in the number, are none of those that may be made.
const arch = unix.AUDIT_ARCH_X86_64

const threadsData = unix.CLONE_SETTLS
