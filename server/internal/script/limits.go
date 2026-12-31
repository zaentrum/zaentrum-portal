// Package script runs the code of an automation's script step (the
// specification's section A script step, R.C35) in a process of its own: this
// same program, started with one word.
//
// The process puts its locks on, says so, is looked at from outside, gets one
// Job, answers one Result and ends. It never waits for a call: a script that
// asks for one has ended with that, and is started again from its beginning with
// the answer among those it got before (Job.Asked).
package script

import "time"

// The limits of one start of a script.
const (
	mostSteps   = 1_000_000       // of the language
	mostTime    = 5 * time.Second // of its own, a call's not counted
	mostMemory  = 64 << 20
	mostThreads = 16

	mostCode    = 64 << 10
	mostInput   = 256 << 10
	mostAnswer  = 256 << 10 // of one ask
	mostAnswers = 1 << 20   // of all asks together
	mostGiven   = 64 << 10  // of what it returns, and of the inputs of one ask
	mostAsks    = 20        // in one run of a script
	mostDeep    = 20        // levels of what it returns
	mostDetails = 4 << 10

	// What whoever makes a job holds it to before.
	MostInput   = mostInput
	MostAnswer  = mostAnswer
	MostAnswers = mostAnswers

	// mostData is what the kernel lets the process map to write to. Go maps 32
	// MiB for the table of its heap at its start and touches a page or two of it:
	// they are in the count of the kernel and in no memory. A process that writes to
	// all of it has this much, until portal-api looks.
	mostData = mostMemory + 32<<20
)
