package script

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"syscall"
)

// The script's process.

// word is the one argument this program is started with to be it.
const word = "script"

// Started says that this program was started to run a script.
func Started(args []string) bool { return len(args) == 2 && args[1] == word }

// Main runs one script and ends the program. It comes before anything else in
// main: what the program does otherwise needs what this process doesn't have.
func Main() { os.Exit(serve(run)) }

// pipe is the end of a pipe, by its number. An os.File would ask the kernel for
// more than the filter lets through.
type pipe int

func (p pipe) Read(b []byte) (int, error) {
	for {
		n, err := syscall.Read(int(p), b)
		switch {
		case errors.Is(err, syscall.EINTR):
		case err != nil:
			return 0, err
		case n == 0 && len(b) > 0:
			return 0, io.EOF
		default:
			return n, nil
		}
	}
}

func (p pipe) Write(b []byte) (int, error) {
	for done := 0; ; {
		n, err := syscall.Write(int(p), b[done:])
		switch {
		case errors.Is(err, syscall.EINTR):
		case err != nil:
			return done, err
		default:
			if done += n; done == len(b) {
				return done, nil
			}
		}
	}
}

// serve puts the locks on, says so, reads its job, does it and answers. The
// first message is empty where they are on, else why they aren't.
func serve(do func(Job) Result) int {
	// One thread of it computes at a time, and the collector works harder before
	// the kernel's limit ends the process.
	runtime.GOMAXPROCS(1)
	debug.SetMemoryLimit(mostMemory * 3 / 4)
	debug.SetMaxStack(mostMemory / 4)
	in, out := pipe(0), pipe(1)
	if err := lock(); err != nil {
		_ = send(out, []byte(clip(err.Error())), mostDetails)
		return 1
	}
	if err := send(out, nil, 0); err != nil {
		return 1
	}
	message, err := receive(in, mostJob)
	if err != nil {
		return 1
	}
	var job Job
	if err := json.Unmarshal(message, &job); err != nil {
		return 1
	}
	message = nil
	answer, err := encode(do(job))
	if err == nil {
		err = send(out, answer, mostResult)
	}
	if err != nil {
		return 1
	}
	return 0
}
