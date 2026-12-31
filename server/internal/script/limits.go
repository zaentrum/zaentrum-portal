// Package script runs the code of an automation's script step (the
// specification's section A script step, R.C35) in a process of its own: this
// same program, started with one word.
package script

import "time"

// The limits of one start of a script.
const (
	mostTime    = 5 * time.Second // of its own, a call's not counted
	mostMemory  = 64 << 20
	mostThreads = 16

	// mostData is what the kernel lets the process map to write to. Go maps 32
	// MiB for the table of its heap at its start and touches a page or two of it:
	// they are in the count of the kernel and in no memory.
	mostData = mostMemory + 32<<20
)
