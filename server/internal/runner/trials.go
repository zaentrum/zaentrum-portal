package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The tests of flows as they are carried out. A test is no run and the loop
// never sees one: it takes no place, no day's limit and no hold, and it is not
// taken up again. One goroutine of the portal-api that was asked for it does its
// steps one after another, and with that process it is over: the others end it
// once nothing was heard of it for a minute.

// TrialLasts is how long a test may take, TrialBeat how often its portal-api says
// that it still has it.
const (
	TrialLasts = 10 * time.Minute
	trialBeat  = 5 * time.Second
)

// TrialConfig is what tests are carried out with.
type TrialConfig struct {
	Store   *store.Store
	Scripts Scripts
	Gate    Gate
	Zone    *time.Location
	// Long is the turn of what is long, shared with the loop.
	Long chan struct{}
	// Lasts is TrialLasts, but in a test of this.
	Lasts time.Duration
}

// TestAsked is a test as it is asked for.
type TestAsked struct {
	Automation     string
	Version        int   // 0: the draft
	Revision       int64 // of the draft
	Code, Declared string
	Def            flow.Definition // of Code
	Start          string
	Input          string // JSON
	Settings       map[string]any
	BySub, ByName  string
	// Services call what this test may call, and no other thing.
	Services Services
	// Answers are the typed ones, by the steps' ids.
	Answers map[string]Typed
	// Problems are the codes of the steps with a problem, by the steps' ids.
	Problems map[string]string
	// Clean takes the secrets of a command out of an answer that is none of its
	// service's.
	Clean func(command, answer string) string
	// Past is the run whose answers it takes, nil for none.
	Past *PastRun
}

// Typed is the answer an admin typed for a step: Answer, or how it ends without
// one, or for a script what each of its asks gets that isn't made, in their order.
type Typed struct {
	Answer       json.RawMessage
	Exit, Reason string
	Calls        []Typed
}

// PastRun is the run a test goes by: what it ran, what its commands declared as
// they were approved, and what the values may hold that it had itself.
type PastRun struct {
	ID, Declared string
	Def          flow.Definition
	Kept         flow.Kept
}

// Trials are the tests one portal-api carries out.
type Trials struct {
	TrialConfig
	by string

	mu     sync.Mutex
	going  map[string]context.CancelCauseFunc
	closed bool
	work   sync.WaitGroup
	// at stands between the steps; a test stops there. beats is trialBeat, but in a
	// test of this, which hears of each by beaten.
	at     func(point string)
	beats  time.Duration
	beaten func()
}

// Why a test's work ends before the flow does.
var (
	errTrialOver    = errors.New("its time is over")
	errTrialStopped = errors.New("the process stops")
	errTrialEnded   = errors.New("it was ended")
)

// EndText is the entry a test ends with where nobody carries it out any more.
func EndText(state, reason, by string) string { return End(state, reason, by).stored().Entry }

// ErrNoTrials: this portal-api stops, and begins none.
var ErrNoTrials = errors.New("no test begins here now")

// NewTrials carries out no test yet.
func NewTrials(c TrialConfig) *Trials {
	if c.Scripts == nil {
		c.Scripts = noScripts{}
	}
	if c.Lasts == 0 {
		c.Lasts = TrialLasts
	}
	if c.Long == nil {
		c.Long = make(chan struct{}, 1)
	}
	return &Trials{TrialConfig: c, by: random(8), going: map[string]context.CancelCauseFunc{}, beats: trialBeat}
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// goingTrial is one that goes on. Only its own goroutine uses it.
type goingTrial struct {
	*Trials
	TestAsked
	run  *Run
	past *Flow
	// The database's clock as the test began, and ours then.
	said, heard time.Time

	staged []store.RunEntry // in the state, and not written yet
	size   int64
	// unmade is how many of a script's asks were not made, by the step's path, and
	// used which of the older run's its asks took.
	unmade map[string]int
	used   map[string][]bool

	turn   *turn
	loaded int64
}

// Begin begins a test, and answers its id: the store says why it does not.
func (t *Trials) Begin(ctx context.Context, a TestAsked) (id string, err error) {
	g := &goingTrial{Trials: t, TestAsked: a, unmade: map[string]int{}, used: map[string][]bool{}}
	f := NewFlow(a.Def, approvedCommands(a.Declared))
	start, ok := f.starts[a.Start]
	if !ok {
		return "", fmt.Errorf("automation %s has no start %q", a.Automation, a.Start)
	}
	id = random(16)
	g.run = NewRun(id, f, t.Zone)
	g.run.Automation, g.run.Version, g.run.test = a.Automation, a.Version, &trial{a.Problems}
	first := Entry{Kind: kindStart, Start: a.Start, By: a.ByName}
	first.Next, _ = start["next"].(string)
	if p := a.Past; p != nil {
		g.past = NewFlow(p.Def, approvedCommands(p.Declared))
		ids := slices.Clone(f.order)
		slices.Sort(ids)
		// Of a step it doesn't have nothing is taken.
		ids = slices.DeleteFunc(slices.Compact(ids), func(id string) bool { return g.past.steps[id] == nil })
		first.Holds = flow.Keeps(p.Def, g.past.Commands, p.Kept, ids)
	}
	first.keep(map[string]string{partInput: a.Input, partSettings: written(orEmpty(a.Settings))})
	n := store.NewTest{ID: id, Automation: a.Automation, Version: a.Version, Revision: a.Revision, Code: a.Code, Declared: a.Declared, Start: a.Start,
		BySub: a.BySub, ByName: a.ByName, HeldBy: t.by, Lasts: t.Lasts}
	if a.Past != nil {
		n.FromRun = a.Past.ID
	}
	n.First = func(at time.Time) store.RunEntry {
		first.Number, first.At = 1, clock(at)
		return first.stored()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return "", ErrNoTrials
	}
	if err := t.Gate.Do(ctx, func(ctx context.Context) (err error) {
		g.said, err = t.Store.BeginTest(ctx, n)
		return err
	}); err != nil {
		return "", err
	}
	g.heard = time.Now()
	if err := g.run.take(n.First(g.said)); err != nil {
		return "", err
	}
	work, cancel := context.WithCancelCause(context.Background())
	t.going[id] = cancel
	t.work.Add(1)
	go g.carryOut(work, cancel)
	return id, nil
}

// Let ends the work on a test that was ended, where it is here.
func (t *Trials) Let(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if cancel := t.going[id]; cancel != nil {
		cancel(errTrialEnded)
	}
}

// Close ends every test and waits for that; none begins after.
func (t *Trials) Close() {
	t.mu.Lock()
	t.closed = true
	for _, cancel := range t.going {
		cancel(errTrialStopped)
	}
	t.mu.Unlock()
	t.work.Wait()
}

func (g *goingTrial) now() time.Time { return g.said.Add(time.Since(g.heard)) }

// carryOut does the test and writes its end, whatever happens.
func (g *goingTrial) carryOut(ctx context.Context, cancel context.CancelCauseFunc) {
	id := g.run.ID
	defer g.work.Done()
	defer func() {
		cancel(nil)
		g.mu.Lock()
		delete(g.going, id)
		g.mu.Unlock()
	}()
	over := time.AfterFunc(g.Lasts, func() { cancel(errTrialOver) })
	defer over.Stop()
	go g.beat(ctx, cancel)
	err := func() (err error) {
		defer func() {
			if fault := recover(); fault != nil {
				// Of what kind it is and where, and nothing it says: it may name a value.
				err = fmt.Errorf("a fault: %T at %q", fault, string(debug.Stack()))
			}
		}()
		g.turn = newTurn(g.Long)
		defer func() { g.turn.done() }()
		return g.goOn(ctx)
	}()
	state, reason := "failed", runnerStopped
	switch cause := context.Cause(ctx); {
	case err == nil:
		log.Printf("automations: test %s of %s ended: %s", id, g.Automation, g.run.State.Ended)
		return
	case errors.Is(cause, errTrialEnded), errors.Is(err, store.ErrHoldLost):
		return
	case errors.Is(cause, errTrialOver):
		reason = overLimit
	case errors.Is(cause, errTrialStopped):
	default:
		var held heldTrial
		if errors.As(err, &held) && held.why != "" {
			reason = held.why
		}
		log.Printf("automations: test %s of %s could not go on: %v", id, g.Automation, err)
	}
	last, done := context.WithTimeout(context.Background(), longest)
	defer done()
	if err := g.Gate.Do(last, func(ctx context.Context) error {
		_, err := g.Store.EndTest(ctx, id, state, reason, "", EndText(state, reason, ""))
		return err
	}); err != nil {
		log.Printf("automations: the end of test %s of %s could not be written, and it is ended in a minute: %v", id, g.Automation, err)
	}
}

// beat says that the test goes on here, and hears where it was ended elsewhere.
func (g *goingTrial) beat(ctx context.Context, cancel context.CancelCauseFunc) {
	tick := time.NewTicker(g.beats)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		going := true
		if err := g.Gate.Do(ctx, func(ctx context.Context) (err error) {
			going, err = g.Store.KeepTest(ctx, g.run.ID, g.by)
			return err
		}); err == nil && !going {
			cancel(errTrialEnded)
			return
		}
		if g.beaten != nil {
			g.beaten()
		}
	}
}

// heldTrial is that no pass is signed for the test any more.
type heldTrial struct{ why string }

func (h heldTrial) Error() string { return "nothing more is called for it: " + h.why }

// goOn does what comes next in the lines of the test, the first one that has
// something to do, until it ends.
func (g *goingTrial) goOn(ctx context.Context) error {
	s := &g.run.State
	for s.Ended == "" {
		did := false
		for _, key := range s.keys() {
			if err := ctx.Err(); err != nil {
				return err
			}
			if s.line(key) == nil {
				continue
			}
			a, err := g.run.NextOf(key, g.now(), g.load(ctx))
			if err != nil {
				return err
			}
			if a.Do == Inside {
				continue
			}
			if err := g.do(ctx, s.line(key), a); err != nil {
				return err
			}
			g.short()
			did = true
			break
		}
		if !did {
			return fmt.Errorf("nothing in it goes on")
		}
	}
	return g.flush(ctx)
}

// short gives the turn at what is long back.
func (g *goingTrial) short() {
	g.turn.done()
	g.turn, g.loaded = newTurn(g.Long), 0
}

func (g *goingTrial) point(name string) {
	if g.at != nil {
		g.at(name)
	}
}

// add takes entries as the log will have them. What they would tell or ask is
// written nowhere.
func (g *goingTrial) add(ctx context.Context, entries ...Entry) error {
	for i := range entries {
		entries[i].Told, entries[i].Ask, entries[i].IsLate = nil, nil, false
		g.size += entries[i].Size
	}
	now := g.now()
	if now.Before(g.run.State.At) {
		now = g.run.State.At
	}
	stored, _, err := g.run.add(entries, now)
	if g.staged = append(g.staged, stored...); err != nil {
		return err
	}
	if len(g.staged) >= 100 || g.size > Long {
		return g.flush(ctx)
	}
	return nil
}

// flush writes what is staged. Nothing is called before what came before it is
// written.
func (g *goingTrial) flush(ctx context.Context) error {
	if len(g.staged) == 0 {
		return nil
	}
	g.point("write")
	err := g.Gate.Do(ctx, func(ctx context.Context) error {
		return g.Store.WriteTest(ctx, g.run.ID, g.by, g.staged, g.run.State.Row(), g.run.State.NotCalled)
	})
	g.staged, g.size = nil, 0
	g.point("written")
	return err
}

// load reads the test's own texts, those that are long in their turn.
func (g *goingTrial) load(ctx context.Context) Load {
	return func(entry int, part string) (string, error) {
		if len(g.staged) > 0 && entry >= g.staged[0].Number {
			return g.staged[entry-g.staged[0].Number].Texts[part], nil
		}
		return g.text(ctx, func(ctx context.Context, most int64) (text string, all bool, err error) {
			return g.Store.TestText(ctx, g.run.ID, entry, part, most)
		})
	}
}

// text reads one, and again in the turn of what is long where it is that.
func (g *goingTrial) text(ctx context.Context, read func(ctx context.Context, most int64) (string, bool, error)) (text string, err error) {
	defer func() { g.loaded += int64(len(text)) }()
	all := false
	for most := Long - g.loaded; ; most = 1 << 40 {
		if err := g.Gate.Do(ctx, func(ctx context.Context) (err error) {
			text, all, err = read(ctx, most)
			return err
		}); err != nil || all {
			return text, err
		}
		if err := TakeTurn(g.turn.in(ctx)); err != nil {
			return "", err
		}
	}
}

// within is the time one call has, by its step's limit.
func (g *goingTrial) within(ctx context.Context, late time.Time) (context.Context, context.CancelFunc) {
	if ctx = g.turn.in(ctx); late.IsZero() {
		return context.WithCancel(ctx)
	}
	return Within(ctx, late.Sub(g.now()))
}

// do does one thing in a line, and writes it.
func (g *goingTrial) do(ctx context.Context, l *Line, a Action) error {
	switch a.Do {
	case Write:
		return g.add(ctx, a.Entries...)
	case AskPlace: // of which there are as many as are asked for
		return g.add(ctx, Entry{Kind: kindPlace})
	case Await, Person, Enter, Untold:
		return g.takes(ctx, l)
	case Call:
		return g.calls(ctx, l, a)
	case Follow:
		return g.looks(ctx, l, a)
	case Script:
		if err := g.flush(ctx); err != nil {
			return err
		}
		job := g.run.jobOf(l)
		is, err := g.Scripts.RunMade(ctx, g.run.ID, func() (script.Job, error) { return job(g.load(ctx)) })
		if err != nil {
			return err
		}
		entries, err := g.run.ScriptedOf(l, is, g.load(ctx))
		if err != nil {
			return err
		}
		return g.add(ctx, entries...)
	}
	return fmt.Errorf("a test does nothing of the kind %d", a.Do)
}

func (g *goingTrial) calling(a Action) Calling {
	return Calling{Automation: g.Automation, Version: g.Version, Run: g.run.ID, Step: a.Path, Call: a.Number, Command: a.Command, Script: a.Wants != "", Seen: a.Seen, Stale: a.Stale}
}

// calls makes a call that only reads, and of any other its request alone.
func (g *goingTrial) calls(ctx context.Context, l *Line, a Action) error {
	if err := g.flush(ctx); err != nil {
		return err
	}
	within, cancel := g.within(ctx, a.Late)
	defer cancel()
	c := g.calling(a)
	came := func(o Outcome) error {
		if o.Kind == Held {
			if err := ctx.Err(); err != nil {
				return err
			}
			return heldTrial{o.Reason}
		}
		entries, err := g.run.CameOf(l, o, g.now(), g.load(ctx))
		if err != nil {
			return err
		}
		return g.add(ctx, entries...)
	}
	asked := g.now()
	var p Prepared
	var o Outcome
	ok := false
	if a.Wants == wantsPlan {
		o = g.Services.Plan(within, c, a.With)
	} else {
		p, o, ok = g.Services.Prepare(within, c, a.With)
	}
	switch {
	case !ok && o.Kind == Unasked:
		return g.takes(ctx, l)
	case !ok:
		o.Plan, o.Sent = true, asked
		return came(o)
	}
	e, fits := g.run.ReadyOf(l, "", p.Plan, p.Request)
	if !fits {
		return g.add(ctx, e)
	}
	if e.Unsent = p.Unsent; p.Unsent {
		return g.takes(ctx, l, e)
	}
	e.Nothing = p.Nothing
	if err := g.add(ctx, e); err != nil {
		return err
	}
	if err := g.flush(ctx); err != nil {
		return err
	}
	g.point("send")
	o = g.Services.Send(within, c, p.Request)
	g.point("sent")
	if o.Kind == Unasked {
		// What the service declares changed since the request was made.
		return g.takes(ctx, l, Entry{Kind: kindAnswer, Path: a.Path, Call: a.Number, Came: cameHeld})
	}
	return came(o)
}

// looks reads once what a call that reads began, and waits for nothing: how far
// that is changes nothing.
func (g *goingTrial) looks(ctx context.Context, l *Line, a Action) error {
	if err := g.flush(ctx); err != nil {
		return err
	}
	within, cancel := g.within(ctx, a.Late)
	defer cancel()
	with, load := "{}", g.load(ctx)
	if given, _ := g.run.Flow.steps[l.Cur.Step]["with"].(flow.M); len(given) > 0 {
		var err error
		if with, err = load(l.Cur.Entry, partGiven); err != nil {
			return err
		}
	}
	var lost error
	o, more := g.Services.Look(within, g.calling(a), with, func(path string) (is json.RawMessage, err error) {
		var text string
		if text, lost = load(l.Answers[l.Cur.Step], partAnswer); lost != nil {
			return nil, lost
		}
		var names []string
		if path != "" {
			names = strings.Split(path, ".")
		}
		return pick(text, names), nil
	})
	switch {
	case lost != nil:
		return lost
	case o.Kind == Held:
		return heldTrial{o.Reason}
	case o.Kind == Unasked:
		o = Outcome{Kind: Answered}
	case more, o.Kind == Silent:
		o.Kind = Answered
	}
	entries, err := g.run.FollowedOf(l, o, g.load(ctx))
	if err != nil {
		return err
	}
	return g.add(ctx, entries...)
}

// takes ends what is not called: with the answer that was typed for it, else with
// that of the run the test goes by, else the path. before is what is written of it
// first.
func (g *goingTrial) takes(ctx context.Context, l *Line, before ...Entry) error {
	is, err := g.answerOf(ctx, l)
	if err != nil {
		return err
	}
	entries, err := g.run.takenOf(l, is, before, g.load(ctx))
	if err != nil {
		return err
	}
	return g.add(ctx, entries...)
}

func (g *goingTrial) answerOf(ctx context.Context, l *Line) (InPlace, error) {
	c := l.Cur
	step := g.run.Flow.steps[c.Step]
	command, _ := step["command"].(string)
	typed, want := g.Answers[c.Step], c.wanted()
	if want != nil {
		command = want.Command
		n := g.unmade[c.Path]
		g.unmade[c.Path]++
		if typed = (Typed{}); n < len(g.Answers[c.Step].Calls) {
			typed = g.Answers[c.Step].Calls[n]
		}
	}
	is := InPlace{From: TakenTyped, Answer: string(typed.Answer), Exit: typed.Exit, Reason: typed.Reason}
	var err error
	switch {
	case step["kind"] == "answer":
		return InPlace{}, nil // nothing comes after it
	case typed.Exit == "yes" || typed.Exit == "no":
		is.Answer = AnswerText(store.AskedQuestion{By: g.ByName, At: at(g.now())})
	case typed.Exit != "" || len(typed.Answer) > 0:
	case want != nil:
		is, err = g.pastAsk(ctx, l, want)
	default:
		is, err = g.pastAnswer(ctx, l, step)
	}
	if err != nil || is.From == "" {
		return is, err
	}
	if is.Answer != "" && command != "" {
		is.Answer = g.Clean(command, is.Answer)
	}
	if is.Answer != "" && step["kind"] == "wait" {
		given, err := g.load(ctx)(c.Entry, partGiven)
		if err != nil {
			return is, err
		}
		if met, err := metWith(given, is.Answer); err != nil || !met {
			return InPlace{}, err
		}
	}
	return is, nil
}

// pastEntries are the entries of the time a step began at that path in the run the
// test goes by: none where it did not, or was another step.
func (g *goingTrial) pastEntries(ctx context.Context, path string, step flow.M) (entries []store.RunEntry, err error) {
	id, _ := step["id"].(string)
	if g.past == nil || !sameStep(step, g.past.steps[id]) {
		return nil, nil
	}
	err = g.Gate.Do(ctx, func(ctx context.Context) error {
		return g.Store.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
			part, err := tx.RunStep(g.Past.ID, path)
			entries = part.Entries
			return err
		})
	})
	return entries, err
}

// pastText reads a text of that run; whole is false where it is gone or cut.
func (g *goingTrial) pastText(ctx context.Context, at TextAt) (text string, whole bool, err error) {
	text, err = g.text(ctx, func(ctx context.Context, most int64) (text string, all bool, err error) {
		text, all, whole, err = g.Store.PastText(ctx, g.Past.ID, at.Entry, at.Part, most)
		return text, all, err
	})
	return text, whole, err
}

func (g *goingTrial) pastAnswer(ctx context.Context, l *Line, step flow.M) (InPlace, error) {
	entries, err := g.pastEntries(ctx, l.Cur.Path, step)
	if err != nil || len(entries) == 0 {
		return InPlace{}, err
	}
	kind, _ := step["kind"].(string)
	p, ok, err := pastOf(kind, entries)
	if err != nil || !ok {
		return InPlace{}, err
	}
	if p.At != nil {
		text, whole, err := g.pastText(ctx, *p.At)
		if err != nil || !whole {
			return InPlace{Cut: err == nil}, err
		}
		p.Answer = text
	}
	return p.InPlace, nil
}

// pastAsk is what the same script got in that run at the same place: the first it
// asked for alike, of the same command with the same inputs, that no ask took yet.
func (g *goingTrial) pastAsk(ctx context.Context, l *Line, want *Want) (InPlace, error) {
	entries, err := g.pastEntries(ctx, l.Cur.Path, g.run.Flow.steps[l.Cur.Step])
	if err != nil || len(entries) == 0 {
		return InPlace{}, err
	}
	p, _, err := PastOf(entries)
	if err != nil {
		return InPlace{}, err
	}
	used := g.used[l.Cur.Path]
	if used == nil {
		used = make([]bool, len(p.Asked))
		g.used[l.Cur.Path] = used
	}
	with, err := g.load(ctx)(want.Entry, partGiven)
	if err != nil {
		return InPlace{}, err
	}
	cut := false
	for i, ask := range p.Asked {
		if used[i] || ask.Kind != want.Kind || ask.Command != want.Command {
			continue
		}
		was, whole, err := g.pastText(ctx, ask.With)
		if err != nil {
			return InPlace{}, err
		}
		if !whole || was != with {
			cut = cut || !whole
			continue
		}
		answer, whole, err := g.pastText(ctx, ask.Answer)
		if err != nil {
			return InPlace{}, err
		}
		if used[i] = true; whole {
			return InPlace{From: TakenRun, Answer: answer}, nil
		}
		return InPlace{Cut: true}, nil
	}
	return InPlace{Cut: cut}, nil
}
