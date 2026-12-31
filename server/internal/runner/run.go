package runner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A run in the portal's database: begun, taken up and written.

// mostNotBegun is how many runs of one automation may wait for their turn.
const mostNotBegun = 10_000

// Asked is a run that is asked for.
type Asked struct {
	Automation string
	// The approval that stands, with the version's code and what its commands
	// declared as they were approved.
	Approval       int64
	Version        int
	Code, Declared string
	Def            flow.Definition // of Code
	// Start is the start's id, By the admin who pressed it, "" where none did.
	Start, By string
	// Input is what the start takes, Settings the parameters' values: as they
	// are, the run keeps both.
	Input, Settings map[string]any
	// Fact is the fact that begins the run, nil where none does: its body is the
	// input.
	Fact *Cause
	// Inside is set for a run inside another, Failure for one a failure begins:
	// what that was is its input.
	Inside  *Around
	Failure bool
	// Fails is why it is written as one that failed at once, "" where it begins.
	Fails string
}

// Begin begins a run, in the change that found it may: it waits for its place.
// One past those that may wait is written as a run that failed, and over is
// true. Began says either in the log, after the change. In a database that was
// restored none begins, ErrRestored, until that is dealt with (Meet).
func Begin(tx *store.AutomationTx, a Asked) (id string, over bool, err error) {
	waiting, err := tx.RunsNotBegun(a.Automation)
	if err != nil {
		return "", false, err
	}
	return beginWhere(tx, a, waiting)
}

// beginWhere begins a run where so many wait for their first place.
func beginWhere(tx *store.AutomationTx, a Asked, waiting int) (id string, over bool, err error) {
	if home, err := tx.AtHome(); err != nil {
		return "", false, err
	} else if !home {
		return "", false, store.ErrRestored
	}
	f := NewFlow(a.Def, nil)
	start, ok := f.starts[a.Start]
	if !ok {
		return "", false, fmt.Errorf("automation %s has no start %q", a.Automation, a.Start)
	}
	next, _ := start["next"].(string)
	now, err := tx.Now()
	if err != nil {
		return "", false, err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", false, err
	}
	id = hex.EncodeToString(random[:])
	first := Entry{Kind: kindStart, Start: a.Start, By: a.By, Next: next}
	input := written(orEmpty(a.Input))
	run := store.NewAutomationRun{ID: id, Automation: a.Automation, Version: a.Version, Approval: a.Approval,
		AtOnce: f.AtOnce(), Start: a.Start, StartedBy: a.By, Code: a.Code, Declared: a.Declared, Newer: f.newer(), Reads: f.reads()}
	end := a.Fails
	run.Limited, run.ByFailure = a.Fails == overLimit, a.Failure
	if in := a.Inside; in != nil {
		first.Outer = &OuterRef{in.Run, in.Path}
		run.InnerOf = store.InnerOf{OuterRun: in.Run, OuterPath: in.Path, OuterTry: in.Try, Depth: in.Depth}
		run.ByFailure = in.ByFailure
	}
	if fact := a.Fact; fact != nil {
		first.Fact = &FactRef{Name: fact.Name, Event: fact.Event, Number: fact.Number, Occurred: at(fact.Occurred)}
		input = fact.Body
		run.About, run.FactName, run.FactEvent, run.FactAt, run.FactNumber = fact.About, fact.Name, fact.Event, at(fact.Occurred), fact.Number
		end, run.Limited = fact.Fails, fact.Fails == overLimit
	}
	first.keep(map[string]string{partInput: input, partSettings: written(orEmpty(a.Settings))})
	entries := []Entry{first}
	if end == "" && waiting >= mostNotBegun {
		end = overLimit
	}
	if over = end != ""; over {
		entries = append(entries, End("failed", end, ""))
	}
	stored, row, err := NewRun(id, f, time.UTC).add(entries, now)
	if err != nil {
		return "", false, err
	}
	sum := sha256.Sum256([]byte(written([]string{a.Code, a.Declared})))
	run.Sum = hex.EncodeToString(sum[:])
	return id, over, tx.AddRun(run, stored, row)
}

// newer says that a step of the flow waits for a fact or for a person, is a
// script or runs another automation: an older portal-api can't read the log of
// such a run.
func (f *Flow) newer() bool {
	for _, step := range f.steps {
		if _, ok := step["fact"]; ok && step["kind"] == "wait" || slices.Contains([]any{"ask", "script", "flow"}, step["kind"]) {
			return true
		}
	}
	return false
}

// reads is what a portal-api has to read for a run of the flow (store.ReadsInner).
func (f *Flow) reads() int {
	for _, start := range f.starts {
		if slices.Contains([]any{"flow", "failed"}, start["kind"]) {
			return store.ReadsInner
		}
	}
	if f.runsOthers() {
		return store.ReadsInner
	}
	return 0
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// approvedCommands reads what an approval kept of the commands: whether each
// changes something and the kinds of data it answers. What can't be read is held
// to as saying nothing.
func approvedCommands(declared string) map[string]flow.Command {
	var kept map[string]struct {
		Changes bool     `json:"changes"`
		Data    []string `json:"data"`
	}
	_ = json.Unmarshal([]byte(declared), &kept)
	out := map[string]flow.Command{}
	for name, c := range kept {
		out[name] = flow.Command{Changes: c.Changes, Data: c.Data}
	}
	return out
}

// Open reads a run as its log has it.
func Open(ctx context.Context, st *store.Store, id string, zone *time.Location) (*Run, error) {
	row, code, declared, err := st.AutomationRun(ctx, id)
	if err != nil {
		return nil, err
	}
	d, _, err := flow.Parse(code)
	if err != nil {
		return nil, ownFault{fmt.Errorf("run %s: its code can't be read: %w", id, err)}
	}
	r := NewRun(id, NewFlow(d, approvedCommands(declared)), zone)
	r.Automation, r.Version, r.Approval, r.Outer = row.Automation, row.Version, row.Approval, row.OuterRun
	if err := st.RunLog(ctx, id, func(x store.RunEntry) error { return own(r.take(x)) }); err != nil {
		return nil, err
	}
	return r, nil
}

// take applies an entry that is in the log.
func (r *Run) take(x store.RunEntry) error {
	e, err := entryOf(x)
	if err != nil {
		return err
	}
	return r.Apply(e)
}

// add numbers entries, takes them as the log will have them, and answers them
// with what stands beside the log then.
func (r *Run) add(entries []Entry, now time.Time) ([]store.RunEntry, store.RunRow, error) {
	out := make([]store.RunEntry, len(entries))
	for i, e := range entries {
		e.Number, e.At = r.State.Last+1, clock(now)
		out[i] = e.stored()
		if err := r.take(out[i]); err != nil {
			return nil, store.RunRow{}, err
		}
	}
	return out, r.row(), nil
}

// row is what stands beside the log now.
func (r *Run) row() store.RunRow {
	row := r.State.Row()
	if r.Flow.asksPeople() {
		row.Asks = r.State.askedPaths()
	}
	row.Inner = r.Flow.runsOthers()
	if s := &r.State; r.Outer != "" && (s.Ended == "done" || s.Ended == "failed") {
		row.OrStopped = func() string {
			s.Ended, s.Reason = "stopped", outerEnded
			return End(s.Ended, s.Reason, "").stored().Entry
		}
	}
	return row
}

// Write writes entries under a hold, and takes them. After an error the run is
// not gone on with: what the log has is not known, and it is opened again.
func (r *Run) Write(ctx context.Context, st *store.Store, hold store.HeldRun, entries []Entry) error {
	return st.WriteRun(ctx, hold, func(now time.Time, last int) ([]store.RunEntry, store.RunRow, error) {
		if last != r.State.Last {
			return nil, store.RunRow{}, own(fmt.Errorf("run %s: its log ends at %d and not at %d", r.ID, last, r.State.Last))
		}
		stored, row, err := r.add(entries, now)
		return stored, row, own(err)
	})
}

// mostNamed is how many runs that ended at once are named in the process's log.
const mostNamed = 20

// EndAll ends every run that has not ended, as stopped, and answers how many.
func EndAll(ctx context.Context, st *store.Store, reason string) (int64, error) {
	runs, err := st.EndRuns(ctx, reason, End("stopped", reason, "").stored().Entry, saidEntry)
	named(runs, reason)
	return int64(len(runs)), err
}

// named says in the process's log which runs ended at once, stopped.
func named(runs []store.HeldRun, reason string) {
	for i, r := range runs {
		if i == mostNamed {
			log.Printf("automations: %d runs ended in all: stopped, %s", len(runs), reason)
			break
		}
		ended(r.ID, r.Automation, "stopped", reason)
	}
}

// restored is the reason of a run that a restore ended.
const restored = "restored"

// Meet deals with a restore, where there was one since the database was written
// last: every run that has not ended is stopped and every automation paused,
// once, whoever looks first. It is looked at as portal-api starts and as long
// as it runs, whether the runner is on or off.
func Meet(ctx context.Context, st *store.Store) (home string, met bool, err error) {
	out, met, err := st.MeetRestore(ctx, End("stopped", restored, "").stored().Entry, saidEntry)
	if err == nil && met {
		named(out.Runs, restored)
		log.Printf("automations: the database was restored: %d runs stopped, %d automations paused until an admin resumes them", len(out.Runs), out.Paused)
	}
	return out.Home, met, err
}

// saidEntry is the entry of an answer that no runner wrote before every run was
// ended.
func saidEntry(q store.AskedQuestion) store.RunEntry { return answeredBy(q).stored() }

// Texts reads the run's long texts.
func (r *Run) Texts(ctx context.Context, st *store.Store) Load {
	return func(entry int, part string) (string, error) { return st.RunText(ctx, r.ID, entry, part) }
}
