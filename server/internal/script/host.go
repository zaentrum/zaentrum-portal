package script

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
)

// portal-api's side: it starts the process, looks whether it is locked, gives it
// its job, holds it to its time and its memory, and ends it hard.

const (
	// mostStart is how long a process may take to be locked: portal-api has a
	// fifth of a processor, and shares it.
	mostStart = 10 * time.Second
	// between is the time between two looks at a process's memory.
	between = 50 * time.Millisecond
	// mostPod is the room a pod needs: portal-api's own 256 MiB and all the kernel
	// lets a script's process write to. It may get to that between two looks.
	mostPod = 256<<20 + mostData
)

// Host runs scripts, one at a time: whoever comes waits for its turn.
type Host struct {
	turns      turns
	none       string // why no script runs here, "" where they do
	path       string // of this program
	args       []string
	start, own time.Duration // how long it may take to be locked, and then for its job
	between    time.Duration // two looks at its memory
	// said are the locks that were missing: the log says each once. Who has the
	// place has it.
	said map[string]bool
	// began is told of each process that was started, by a test.
	began func(pid int)
}

// New is the one Host of portal-api.
func New() *Host {
	h := &Host{args: []string{word}, start: mostStart, own: mostTime, between: between, said: map[string]bool{}}
	h.path, h.none = self()
	if room, held := container(cgroups); h.none == "" && held && room < mostPod {
		h.none = fmt.Sprintf("memory: %d MiB of %d MiB", room>>20, mostPod>>20)
	}
	return h
}

// Look runs an empty script and says in one line whether scripts run here.
func (h *Host) Look(ctx context.Context) string {
	r, err := h.Run(ctx, Job{Code: "def run(input):\n  return {}\n"})
	switch {
	case err != nil:
		return "scripts: not looked at, " + err.Error()
	case r.Reason != "":
		return "scripts: none runs, " + r.Details
	}
	return "scripts: ready"
}

// Run starts a script that is of no run, or reads a code, and waits for what comes
// of it. An error is that ctx ended before: nothing came of it. Whatever else goes
// wrong is a Result.
func (h *Host) Run(ctx context.Context, job Job) (Result, error) {
	if r, ok := job.fits(); h.none == "" && !ok {
		return r, nil
	}
	return h.inTurn(ctx, "", job.Check, func() (Job, error) { return job, nil })
}

// RunMade is Run for a script of a run, whose turn it waits for. Its job is made
// once it has its place: whoever waits for that holds nothing long. An error of
// made is the answer then.
func (h *Host) RunMade(ctx context.Context, run string, made func() (Job, error)) (Result, error) {
	return h.inTurn(ctx, run, false, made)
}

func (h *Host) inTurn(ctx context.Context, run string, reading bool, made func() (Job, error)) (Result, error) {
	if h.none != "" {
		r := broken(h.none)
		r.None = true
		return r, nil
	}
	leave, err := h.turns.take(ctx, run, reading)
	if err != nil {
		return Result{}, err
	}
	defer leave()
	job, err := made()
	if err != nil {
		return Result{}, err
	}
	if r, ok := job.fits(); !ok {
		return r, nil
	}
	message, err := encode(job)
	if err != nil {
		return failed(ScriptError, "input: no JSON"), nil
	}
	var r Result
	done := make(chan struct{})
	go func() {
		// The kernel ends the process with the thread that began it: that thread
		// is kept until the process is over.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		r, err = h.do(ctx, job, message)
	}()
	<-done
	return r, err
}

// process is a script's, as portal-api has it.
type process struct {
	cmd     *exec.Cmd
	in, out *os.File // portal-api's ends
	// locked says that it was locked in time: only then does it get its job, and what
	// happens before is none of the script's.
	locked bool
	// over is the limit portal-api ended it at.
	over atomic.Pointer[string]
}

// end ends it at a limit.
func (p *process) end(limit string) {
	p.over.CompareAndSwap(nil, &limit)
	_ = p.cmd.Process.Kill()
}

func (h *Host) do(ctx context.Context, job Job, message []byte) (r Result, err error) {
	p, err := h.begin()
	if err != nil {
		h.sayOnce("scripts: the process could not be started: " + err.Error())
		return broken("process: not started"), nil
	}
	cancelled := context.AfterFunc(ctx, func() { _ = p.cmd.Process.Kill() })
	watched := make(chan struct{})
	watching, unwatch := context.WithCancel(context.Background())
	go func() {
		defer close(watched)
		p.watch(watching, h.between)
	}()
	r, fault := p.talk(h, job, message)
	// It ends now, whatever it does: nobody asks it to.
	unwatch()
	<-watched
	cancelled()
	_ = p.cmd.Process.Kill()
	p.in.Close()
	p.out.Close()
	_ = p.cmd.Wait() // how it ended is in its state
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if fault != nil {
		return h.why(p, fault), nil
	}
	return r, nil
}

// begin starts the process: this program with one word, nothing in its
// environment and two pipes, one each way.
func (h *Host) begin() (*process, error) {
	theirIn, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer theirIn.Close()
	out, theirOut, err := os.Pipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	defer theirOut.Close()
	p := &process{in: in, out: out, cmd: &exec.Cmd{Path: h.path, Args: append([]string{"portal-api"}, h.args...),
		Env: []string{}, Dir: "/", Stdin: theirIn, Stdout: theirOut, SysProcAttr: attributes()}}
	if err := p.cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	if h.began != nil {
		h.began(p.cmd.Process.Pid)
	}
	return p, nil
}

// lockFault is that a lock isn't on: which one.
type lockFault string

func (e lockFault) Error() string { return "lock: " + string(e) }

// talk is all that is said with the process.
func (p *process) talk(h *Host, job Job, message []byte) (Result, error) {
	late := time.AfterFunc(h.start, func() { p.end("start: " + h.start.String()) })
	defer late.Stop()
	said, err := receive(p.out, mostDetails)
	if err != nil {
		return Result{}, err
	}
	if len(said) > 0 {
		return Result{}, lockFault(clip(string(said)))
	}
	if err := locked(p.cmd.Process.Pid); err != nil {
		return Result{}, lockFault(err.Error())
	}
	if !late.Stop() {
		return Result{}, errors.New("late")
	}
	p.locked = true
	own := time.AfterFunc(h.own, func() { p.end("time: " + h.own.String()) })
	defer own.Stop()
	if err := send(p.in, message, mostJob); err != nil {
		return Result{}, err
	}
	answer, err := receive(p.out, mostResult)
	if err != nil {
		return Result{}, err
	}
	// It says one thing, and ends.
	if n, err := p.out.Read(make([]byte, 1)); n > 0 {
		return Result{}, errors.New("more than one message")
	} else if err != io.EOF || p.over.Load() != nil {
		return Result{}, errors.New("no end")
	}
	return resultOf(answer, job)
}

// watch holds the process to its memory and its threads.
func (p *process) watch(ctx context.Context, between time.Duration) {
	look := time.NewTicker(between)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
		}
		if limit := overfull(p.cmd.Process.Pid); limit != "" {
			p.end(limit)
			return
		}
	}
}

// What a process is ended at beside its times.
const (
	memoryFull = "memory: 64 MiB"
	unseen     = "process: not seen"
)

// sayOnce logs what is missing for scripts to run: each thing once, not at every
// run.
func (h *Host) sayOnce(line string) {
	if !h.said[line] {
		h.said[line] = true
		log.Print(line)
	}
}

// why is what a process that gave no result ended by. What it said is in no log
// line.
func (h *Host) why(p *process, fault error) Result {
	var lock lockFault
	if errors.As(fault, &lock) {
		h.sayOnce("scripts: none ran, " + lock.Error())
		return broken(lock.Error())
	}
	if over := p.over.Load(); over != nil {
		if *over == unseen {
			log.Print("scripts: a process was ended, " + unseen)
			return broken(unseen)
		}
		if !p.locked {
			log.Print("scripts: a process was ended before its script began, " + *over)
			return broken(*over)
		}
		return failed(OverLimit, *over)
	}
	state := p.cmd.ProcessState
	if state == nil {
		return broken("process: lost")
	}
	is, _ := state.Sys().(syscall.WaitStatus)
	switch own := state.UserTime() + state.SystemTime(); {
	case is.Signaled() && is.Signal() == syscall.SIGSYS:
		log.Print("scripts: a process was ended at a call to the system it may not make")
		return broken("lock: a call to the system")
	case !p.locked: // it had no script yet
	case is.Signaled() && own >= mostTime:
		return failed(OverLimit, "time: "+mostTime.String())
	case is.Exited() && is.ExitStatus() == 2:
		// Go's runtime ends so where the kernel gives it no more memory, and where a
		// code is nested deeper than its reader's stack: it doesn't say which.
		return failed(OverLimit, "memory or depth")
	case is.Signaled() && is.Signal() == syscall.SIGKILL && gone(fault):
		// Neither this side nor the limit of time: the kernel had no more memory.
		return failed(OverLimit, "memory")
	}
	log.Printf("scripts: a process gave no result: %v, %v", fault, state)
	return broken("process: no result")
}

// gone says that the other side was over before this side ended it: its end of a
// pipe was closed, which it can't do itself.
func gone(fault error) bool {
	return errors.Is(fault, io.EOF) || errors.Is(fault, io.ErrUnexpectedEOF) || errors.Is(fault, syscall.EPIPE)
}
