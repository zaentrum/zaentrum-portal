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
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The loop: it takes runs, holds them, gives them their places, and does what
// Next says. A run is worked on by one goroutine at a time (work.go), and by
// none while it waits. The loop itself keeps nothing the log doesn't have: a run
// it drops is taken up again from there, by whichever portal-api comes first.

// Calling is what a service is called for.
type Calling struct {
	Automation string
	Version    int
	Approval   int64  // the approval the run began with
	Run, Step  string // the run, and the step's path
	Call       int
	Hold       int64
	Command    string
	// Script says that a script asks for it, and Seen is the plan it goes by, as
	// the script was given it: a script's call reads no plan of its own.
	Script bool
	// Stale says that the script has sent a change since it was given Seen.
	Stale bool
	Seen  string
	// Again is the run that calls, where it repeats a call of an older one: Run,
	// Step and Call are that one's then, and the hold is on this.
	Again string
}

// Prepared is a call before it is sent: its request as it is kept, its key where
// the command changes something, and what its plan answered, "" without one.
// Nothing: the plan said there is nothing to do, so nothing goes out for it.
type Prepared struct {
	Request, Key, Plan string
	Nothing            bool
	// Unsent, of a test alone: it may change something, so it is not sent.
	Unsent bool
}

// Services are the one way out of the runner. Each of them asks, right before a
// pass is signed, whether the run may go on and is still held. Of what a service
// answers they read no more than Long bytes before they TakeTurn.
type Services interface {
	// Prepare makes the request of a call and asks its plan; with are the inputs
	// as JSON. ok is false where there is none: the outcome says why.
	Prepare(ctx context.Context, c Calling, with string) (p Prepared, o Outcome, ok bool)
	// Plan asks a command's plan by itself, as a script does: Answered has it as
	// the script is given it. The number is that of the call that may follow.
	Plan(ctx context.Context, c Calling, with string) Outcome
	// Send sends a prepared request.
	Send(ctx context.Context, c Calling, request string) Outcome
	// Limit is how long the end of what the command begins is to be waited for,
	// asked before it is called; ok is false where the command has no such wait,
	// or none could be read.
	Limit(ctx context.Context, c Calling) (limit time.Duration, o Outcome, ok bool)
	// Look makes that wait's read once; answered is what stands at a path of the
	// call's own answer, nil where nothing does. more says that what is waited
	// for has not come.
	Look(ctx context.Context, c Calling, with string, answered AnsweredAt) (o Outcome, more bool)
}

// Scripts run the code of script steps, the runs in turn. RunMade makes the job
// once the script has its place, and an error says that nothing came of it: made's
// own, or that ctx ended.
type Scripts interface {
	RunMade(ctx context.Context, run string, made func() (script.Job, error)) (script.Result, error)
}

// AnsweredAt reads a value of a call's answer, by its path.
type AnsweredAt func(path string) (json.RawMessage, error)

// Gate is how many of the runner's statements are at the database at once: the
// others wait for each other here, and the portal's pages for none of them. A
// nil gate lets everything through.
type Gate chan struct{}

// NewGate is the runner's gate.
func NewGate() Gate { return make(Gate, 2) }

// longest is how long one use of the database may take.
const longest = 30 * time.Second

// Do runs fn when it is its turn.
func (g Gate) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	if g != nil {
		select {
		case g <- struct{}{}:
			defer func() { <-g }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	return fn(ctx)
}

// Config is what a loop runs with.
type Config struct {
	Store    *store.Store
	Services Services
	Scripts  Scripts
	Gate     Gate
	Zone     *time.Location
	// Long is the turn of what is long where others share it, a channel for one;
	// nil gives the loop its own.
	Long chan struct{}
	// Settings are the parameters' values of a definition, by what is kept of
	// them.
	Settings func(d flow.Definition, kept string) map[string]any
	// Changed reads what the commands declare now, and answers what says of an
	// approval which of its commands are declared otherwise. A service that can't
	// be read has none that are.
	Changed func(ctx context.Context) func(declared string, d flow.Definition) []string
}

// pace is how often the loop does what it does.
type pace struct {
	look  time.Duration // at the words about each run, at runs to take, at the schedules
	keep  time.Duration // telling the holds again
	read  time.Duration // of the wait's read
	one   time.Duration // what one such read gets, whatever its command says
	calls time.Duration // what a call under way gets when the process stops
	end   time.Duration // and when the last hold is let go
}

var usual = pace{look: 5 * time.Second, keep: 20 * time.Second, read: 5 * time.Second, one: 30 * time.Second, calls: 12 * time.Second, end: 14 * time.Second}

// mostLooks is how many reads of waits are made at once.
const mostLooks = 10

// mostTaken is how many runs are taken up before the loop looks at the others
// again.
const mostTaken = 100

// readingNow is how long the commands' declarations may take before a schedule's
// start.
const readingNow = 5 * time.Second

// mostFaults is how often in a row the runner may fail on a run.
const mostFaults = 3

// Loop is the runner of one portal-api.
type Loop struct {
	Config
	by    string // names this one beside the runs it holds
	pace  pace
	wake  chan struct{}
	heed  chan struct{} // as wake, with a look at what was said about the runs
	looks chan struct{}
	long  chan struct{} // the turn of what is long (turn.go)
	pages chan struct{} // the turn of a page of facts (factwaits.go)
	// copies is the turn of a run again inside another: with one at a time the rest
	// of the gate is left to the other runs, however long its texts are.
	copies chan struct{}
	slots  slots // of the calls under way

	mu   sync.Mutex
	runs map[*holding]bool
	// The database's clock: what it said last, and when that was here.
	said, heard time.Time

	work sync.WaitGroup
	// stopped ends as the process is to stop: nothing new begins. calls ends when
	// the calls under way have to, last when everything has to.
	stopped, calls, last context.Context

	looked time.Time // only the loop's own goroutine uses these
	minute time.Time
	known  map[int64]*approval // those that stand
	stands string              // the database's numbers as they were seen last
	// standing are the versions that are approved, as the last full look read
	// them; fresh says that facts are to be looked at.
	standing []store.StandingVersion
	fresh    bool
	// between: this turn is none of the full looks, one in each pace.look.
	between bool
	arrived chan struct{} // facts were written

	// at stands between the steps; a test stops there, or has a write look lost.
	at func(point string) error
	// waits is told of each wait for what is under way in a run, by a test.
	waits func(h *holding)
}

// holding is a run this portal-api holds.
type holding struct {
	store.HeldRun
	run  *Run // nil until its log was read
	busy bool // a goroutine works on it; the loop leaves it alone
	// due is when there is something to do though nobody says a word.
	due time.Time

	// The rest is the goroutine's that works on it (work.go), but for mail, where
	// others put what came back, asks: it asks for a place itself, and heeds: what
	// was said about the run is to be looked at, though calls are under way.
	mail   mail
	asks   atomic.Bool
	heeds  atomic.Bool
	lanes  map[string]*lane // by the lines' keys
	under  int              // how many of them have something under way
	asked  *lane            // the one that is asked
	staged []store.RunEntry // in the state, and not written yet
	size   int64            // of their texts
	thens  []func()         // what begins once they are
	next   time.Time        // when a line has something to do though nothing comes back
	// awaits are the facts its lines waited for at the last look, seen the number
	// that look read to, and broke that it broke off before the last.
	awaits []string
	seen   int64
	broke  bool
	// fresh: how the runs inside it stand was not looked at since its log was
	// read. nudged: one ended since it was last handed on; mu guards it.
	fresh, nudged bool
	// ctx is that of the work on it, and ends with that. light is of what changes
	// nothing, a plan, a read and the wait for the turn before one: a stop, a pause
	// and the end of the process end it too, by cut.
	ctx, light context.Context
	cut        context.CancelFunc
}

// New is a loop that doesn't run yet.
func New(c Config) *Loop {
	var random [8]byte
	_, _ = rand.Read(random[:])
	if c.Scripts == nil {
		c.Scripts = noScripts{}
	}
	l := &Loop{Config: c, by: hex.EncodeToString(random[:]), pace: usual, wake: make(chan struct{}, 1), heed: make(chan struct{}, 1),
		arrived: make(chan struct{}, 1), looks: make(chan struct{}, mostLooks), long: make(chan struct{}, 1), pages: make(chan struct{}, 1), runs: map[*holding]bool{},
		copies: make(chan struct{}, 1), known: map[int64]*approval{},
		slots: slots{of: map[*holding]int{}}}
	if c.Long != nil {
		l.long = c.Long
	}
	l.stopped, l.calls, l.last = context.Background(), context.Background(), context.Background()
	return l
}

// Wake has the loop look for runs to begin now.
func (l *Loop) Wake() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Came has the loop look now at the facts, as new ones were written.
func (l *Loop) Came() {
	select {
	case l.arrived <- struct{}{}:
	default:
	}
}

// Heed has the loop look now at what was said about the runs it holds, as that
// one was stopped, and not at its next look.
func (l *Loop) Heed() {
	select {
	case l.heed <- struct{}{}:
	default:
	}
}

// Run runs until ctx ends. Then nothing new begins, a call under way gets some
// seconds more, and the holds are let go.
func (l *Loop) Run(ctx context.Context) {
	calls, endCalls := context.WithCancel(context.Background())
	last, endLast := context.WithCancel(context.Background())
	defer endCalls()
	defer endLast()
	l.stopped, l.calls, l.last = ctx, calls, last
	stop := context.AfterFunc(ctx, func() {
		time.AfterFunc(l.pace.calls, endCalls)
		time.AfterFunc(l.pace.end, endLast)
	})
	defer stop()

	var keeping sync.WaitGroup
	idle := make(chan struct{})
	keeping.Add(1)
	go func() {
		defer keeping.Done()
		l.keepOn(idle)
	}()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-timer.C:
			l.turn()
		case <-l.wake:
			l.turn()
		case <-l.arrived:
			l.fresh = true
			l.turn()
		case <-l.heed:
			l.looked = time.Time{} // a turn that looks at everything
			l.turn()
		}
		timer.Reset(l.rest())
	}
	l.work.Wait()
	close(idle)
	keeping.Wait()
	l.mu.Lock()
	all := []store.HeldRun{}
	for h := range l.runs {
		all = append(all, h.HeldRun)
	}
	clear(l.runs)
	l.mu.Unlock()
	if len(all) == 0 || l.point("let go") != nil {
		return
	}
	if err := l.db(func(ctx context.Context) error { return l.Store.LetRunsGo(ctx, all, false) }); err != nil {
		log.Printf("automations: %d runs could not be let go, and are taken up in a minute: %v", len(all), err)
	}
}

// ─── the database ────────────────────────────────────────────────────────────

// away is an error of the way to the database, and none of the run's: the run is
// taken up again when it is there.
type away struct{ error }

func (e away) Unwrap() error { return e.error }

// db uses the database, a turn at a time.
func (l *Loop) db(fn func(ctx context.Context) error) error {
	return sorted(l.Gate.Do(l.last, fn))
}

// sorted tells an error of the way to the database from one that would come
// again: the runner's own, or the database's word about a statement.
func sorted(err error) error {
	var own ownFault
	var said *pgconn.PgError
	switch {
	case err == nil, errors.As(err, &own), errors.Is(err, store.ErrHoldLost), errors.Is(err, store.ErrNotFound),
		errors.Is(err, store.ErrRestored):
		return err
	case errors.As(err, &said) && !slices.Contains([]string{"08", "25", "40", "53", "55", "57", "58"}, said.Code[:min(2, len(said.Code))]):
		return err
	}
	return away{err}
}

func isAway(err error) bool {
	var a away
	return errors.As(err, &a)
}

// hear keeps what the database's clock said.
func (l *Loop) hear(at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.said, l.heard = at, time.Now()
}

// now is the database's time, as far as it was heard.
func (l *Loop) now() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.heard.IsZero() {
		return time.Time{}
	}
	return l.said.Add(time.Since(l.heard))
}

func (l *Loop) point(name string) error {
	if l.at == nil {
		return nil
	}
	return l.at(name)
}

// ─── holding ─────────────────────────────────────────────────────────────────

// keepOn tells all holds again, in one statement, until idle says that nothing
// is worked on any more.
func (l *Loop) keepOn(idle <-chan struct{}) {
	every := l.pace.keep
	for {
		select {
		case <-idle:
			return
		case <-time.After(every):
		}
		if every = l.pace.keep; !l.keep() {
			every = min(l.pace.look, l.pace.keep)
		}
	}
}

// keep is false where the holds could not be told; a fault in it ends nothing.
func (l *Loop) keep() (told bool) {
	defer func() {
		if fault := recover(); fault != nil {
			told = false
			log.Printf("automations: the holds could not be told again, for a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))
		}
	}()
	if l.point("keep") != nil {
		return false
	}
	l.mu.Lock()
	all, runs := []*holding{}, []store.HeldRun{}
	for h := range l.runs {
		all, runs = append(all, h), append(runs, h.HeldRun)
	}
	l.mu.Unlock()
	if len(all) == 0 {
		return true
	}
	var kept map[string]bool
	if err := l.db(func(ctx context.Context) (err error) {
		kept, err = l.Store.KeepRuns(ctx, runs)
		return err
	}); err != nil {
		log.Printf("automations: %d holds could not be told again: %v", len(all), err)
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, h := range all {
		// One that is worked on finds out by itself: it can write nothing.
		if !kept[h.ID] && !h.busy {
			delete(l.runs, h)
		}
	}
	return true
}

// ─── the loop's turn ─────────────────────────────────────────────────────────

// rest is how long there is nothing to do.
func (l *Loop) rest() time.Duration {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	rest := l.pace.look - time.Since(l.looked)
	for h := range l.runs {
		if !h.busy && !h.due.IsZero() {
			rest = min(rest, h.due.Sub(now))
		}
	}
	return max(rest, time.Millisecond)
}

// turn looks at the runs held, and for more.
func (l *Loop) turn() {
	defer func() {
		if fault := recover(); fault != nil {
			l.looked = time.Now()
			log.Printf("automations: the runner's loop stopped on a fault and goes on: %q at %q", fmt.Sprint(fault), string(debug.Stack()))
		}
	}()
	if l.point("turn") != nil {
		return
	}
	l.nudged()
	var err error
	full := time.Since(l.looked) >= l.pace.look
	l.between = !full
	if full {
		l.looked, l.fresh = time.Now(), true
		if err = l.home(); err == nil {
			err = errors.Join(l.words(), l.times(), l.takeUp())
		}
	} else {
		now := l.now()
		l.begin(func(h *holding) bool { return !h.due.IsZero() && !now.Before(h.due) })
	}
	if err == nil && l.fresh {
		l.fresh = false
		err = errors.Join(l.dealFacts(), l.dealFailures(), l.awaited())
	}
	if err == nil {
		err = l.places()
	}
	if err != nil && l.stopped.Err() == nil {
		log.Printf("automations: the runner looks again in %s: %v", l.pace.look, err)
	}
}

// home deals with a restore. After one, whoever met it, what was known of the
// database is read again; the runs held here are of before, and none can be
// written.
func (l *Loop) home() error {
	var stands string
	if err := l.db(func(ctx context.Context) (err error) {
		stands, _, err = Meet(ctx, l.Store)
		return err
	}); err != nil {
		return err
	}
	if l.stands != "" && !store.SameHome(l.stands, stands) {
		clear(l.known)
		l.minute = time.Time{}
		l.mu.Lock()
		for h := range l.runs {
			if !h.busy {
				delete(l.runs, h)
			}
		}
		l.mu.Unlock()
	}
	l.stands = stands
	return nil
}

// begin has the runs that wait and that there is something to do for worked on.
func (l *Loop) begin(is func(*holding) bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for h := range l.runs {
		if !h.busy && is(h) {
			l.hand(h)
		}
	}
}

// hand has a run worked on; mu is held.
func (l *Loop) hand(h *holding) {
	if l.stopped.Err() != nil {
		return
	}
	h.busy = true
	l.work.Add(1)
	go l.workOn(h)
}

func (l *Loop) take(run store.HeldRun) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := &holding{HeldRun: run, mail: mail{there: make(chan struct{}, 1)}, lanes: map[string]*lane{}}
	l.runs[h] = true
	l.hand(h)
}

// waiting are the runs nobody works on, that is holds for.
func (l *Loop) waiting(is func(*holding) bool) (all []*holding, runs []store.HeldRun) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for h := range l.runs {
		if !h.busy && is(h) {
			all, runs = append(all, h), append(runs, h.HeldRun)
		}
	}
	return all, runs
}

// words looks at what was said about the runs that wait: whether they are over,
// or paused, or go on again. Those that are worked on look themselves.
func (l *Loop) words() error {
	l.mu.Lock()
	for h := range l.runs {
		if h.busy {
			h.heeds.Store(true)
			h.mail.poke()
		}
	}
	l.mu.Unlock()
	all, runs := l.waiting(func(*holding) bool { return true })
	if len(all) == 0 {
		return nil
	}
	var words map[string]store.RunWord
	var now time.Time
	if err := l.db(func(ctx context.Context) (err error) {
		words, now, err = l.Store.RunWords(ctx, runs)
		return err
	}); err != nil {
		return err
	}
	if len(words) > 0 {
		l.hear(now)
	}
	l.mu.Lock()
	for _, h := range all {
		if _, ok := words[h.ID]; !ok {
			delete(l.runs, h)
		}
	}
	l.mu.Unlock()
	l.begin(func(h *holding) bool {
		w, ok := words[h.ID]
		return ok && (h.run == nil || w.Over != "" || w.Paused != h.run.State.Paused || (w.Answered || w.InnerEnded) && !w.Paused ||
			!h.due.IsZero() && !now.Before(h.due))
	})
	return nil
}

// takeUp takes the runs nobody holds, but none that is worked on here: with the
// database away for a while its hold is old, and its call still under way. After
// so many the turn goes on, and the next one comes at once.
func (l *Loop) takeUp() error {
	mine := []string{}
	l.mu.Lock()
	for h := range l.runs {
		mine = append(mine, h.ID)
	}
	l.mu.Unlock()
	for n := 0; l.stopped.Err() == nil; n++ {
		if n == mostTaken {
			l.looked = time.Time{}
			return nil
		}
		var run store.HeldRun
		var ok bool
		err := l.point("take up")
		if err == nil {
			err = l.db(func(ctx context.Context) (err error) {
				run, ok, err = l.Store.TakeUp(ctx, l.by, mine)
				return err
			})
		}
		if err != nil || !ok {
			return err
		}
		l.take(run)
	}
	return nil
}

// places gives out the places there are: to the runs held here that wait for
// one, and to those that have not begun.
func (l *Loop) places() error {
	for l.stopped.Err() == nil {
		asking, runs := l.waiting(func(h *holding) bool { return h.run != nil && h.run.State.For == forPlace })
		var got store.HeldRun
		var entry store.RunEntry
		var ok bool
		err := l.point("place")
		if err == nil {
			err = l.db(func(ctx context.Context) (err error) {
				got, entry, ok, err = l.Store.TakePlace(ctx, l.by, runs)
				return err
			})
		}
		if err == nil && ok {
			err = l.point("placed")
		}
		if err != nil {
			// One of them may have a place now, and nobody knows which.
			l.mu.Lock()
			for _, h := range asking {
				delete(l.runs, h)
			}
			l.mu.Unlock()
			l.letGo(runs, false)
			return err
		}
		if !ok {
			// One that is worked on and asks for its place itself may get it now.
			l.mu.Lock()
			for h := range l.runs {
				if h.busy && h.asks.Load() {
					h.mail.poke()
				}
			}
			l.mu.Unlock()
			return nil
		}
		i := slices.IndexFunc(asking, func(h *holding) bool { return h.ID == got.ID && h.Hold == got.Hold })
		if i < 0 {
			l.take(got)
			continue
		}
		h := asking[i]
		if err := h.run.take(entry); err != nil {
			h.run = nil // read again
		}
		l.mu.Lock()
		if l.runs[h] {
			l.hand(h)
		}
		l.mu.Unlock()
	}
	return nil
}

func (l *Loop) letGo(runs []store.HeldRun, fault bool) {
	if len(runs) == 0 {
		return
	}
	if err := l.db(func(ctx context.Context) error { return l.Store.LetRunsGo(ctx, runs, fault) }); err != nil {
		log.Printf("automations: %d runs could not be let go, and are taken up in a minute: %v", len(runs), err)
	}
}

// ─── schedules ───────────────────────────────────────────────────────────────

// timed is a start that comes by a schedule.
type timed struct {
	start    string
	schedule Schedule
}

// errAgain is a start that is looked at again within its minute.
var errAgain = errors.New("the approval changed meanwhile")

// approval is one that stands, as far as its schedules and facts need it.
type approval struct {
	declared string
	def      flow.Definition
	starts   []timed
	facts    []factStart
	failures []failedStart
	// failing: a fact could not be dealt with at the last look.
	failing bool
	// waits: the log says that its automation waits for another.
	waits bool
	// failed is how often in a row a failure, by its run, could not be given;
	// stuck: one couldn't at the last look.
	failed map[string]int
	stuck  bool
}

// times starts the runs whose time is in this minute. A minute that could not
// be looked at whole is looked at again while it lasts, by another portal-api
// where this one stops.
func (l *Loop) times() error {
	var approved []store.StandingVersion
	var now time.Time
	if err := l.db(func(ctx context.Context) (err error) {
		approved, now, err = l.Store.StandingVersions(ctx)
		return err
	}); err != nil {
		return err
	}
	l.hear(now)
	l.standing = approved
	minute := now.Truncate(time.Minute)
	if minute.Equal(l.minute) {
		return nil
	}
	standing, again := map[int64]bool{}, false
	changed := sync.OnceValue(func() func(string, flow.Definition) []string {
		ctx, cancel := context.WithTimeout(l.stopped, readingNow)
		defer cancel()
		return l.Changed(ctx)
	})
	for _, v := range approved {
		standing[v.Approval] = true
		if err := l.timesOf(v, now, changed); isAway(err) {
			return err
		} else if errors.Is(err, errAgain) || errors.Is(err, store.ErrRestored) {
			again = true // after a restore, once it is dealt with
		} else if err != nil {
			log.Printf("automations: %s, version %d, could not be started by its schedules: %v", v.Name, v.Number, err)
		}
	}
	for id := range l.known {
		if !standing[id] {
			delete(l.known, id)
		}
	}
	if !again && l.stopped.Err() == nil {
		l.minute = minute
	}
	return nil
}

// timesOf starts the runs of one automation. A fault in it holds up no other.
func (l *Loop) timesOf(v store.StandingVersion, now time.Time, changed func() func(string, flow.Definition) []string) (err error) {
	defer func() {
		if fault := recover(); fault != nil {
			err = ownFault{fmt.Errorf("a fault: %q at %q", fmt.Sprint(fault), string(debug.Stack()))}
		}
	}()
	a, err := l.read(v)
	if a == nil || err != nil {
		return err
	}
	if v.Paused {
		return nil
	}
	looked := false
	for _, s := range a.starts {
		at, ok := s.schedule.Meets(now, l.Zone)
		// One approved within a minute starts with the next, whenever the minute
		// is looked at.
		if !ok || !v.ApprovedAt.Before(at) {
			continue
		}
		if !looked {
			looked = true
			if names := changed()(a.declared, a.def); len(names) > 0 {
				if !a.waits {
					log.Printf("automations: %s, version %d, waits for an approval and starts nothing: declared otherwise than when it was approved: %s",
						v.Name, v.Number, strings.Join(names, ", "))
				}
				a.waits = true
				return nil
			}
			a.waits = false
		}
		if l.stopped.Err() != nil {
			return nil
		}
		if came := l.start(v, s.start, at); isAway(came) {
			return came
		} else if came != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", s.start, came))
		}
	}
	return err
}

// read is what is known of the approval that stands, read once. It is nil where
// it could not be read now: the database is away, or the approval changed
// meanwhile. One that can't be read has no starts.
func (l *Loop) read(v store.StandingVersion) (*approval, error) {
	if a := l.known[v.Approval]; a != nil {
		return a, nil
	}
	a, err := l.schedules(v)
	if isAway(err) || errors.Is(err, errAgain) {
		return nil, err
	}
	l.known[v.Approval] = a
	return a, err
}

// schedules reads the starts of a version that come by a schedule or by a
// fact. After an error the approval has none.
func (l *Loop) schedules(v store.StandingVersion) (*approval, error) {
	var version store.AutomationVersion
	a := &approval{}
	if err := l.db(func(ctx context.Context) error {
		return l.Store.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
			id, p, err := tx.StandingApproval(v.Name)
			if err != nil {
				return err
			}
			if id != v.Approval {
				return ownFault{errAgain}
			}
			a.declared = p.Declared
			version, err = tx.Version(v.Name, v.Number)
			return err
		})
	}); err != nil {
		return a, err
	}
	d, _, err := flow.Parse(version.Code)
	if err != nil {
		return a, err
	}
	starts := []timed{}
	for _, start := range Starts(d, BySchedule) {
		id, _ := start["id"].(string)
		cron, _ := start["cron"].(string)
		s, err := ParseSchedule(cron)
		if err != nil {
			return a, err
		}
		starts = append(starts, timed{id, s})
	}
	slices.SortFunc(starts, func(a, b timed) int { return strings.Compare(a.start, b.start) })
	a.def, a.starts, a.facts, a.failures = d, starts, factStarts(d), failedStarts(d)
	return a, nil
}

// start makes the run of a schedule's time, in one change with the time's row:
// none where another portal-api made it, where the last one goes on, or where the
// automation may not start.
func (l *Loop) start(v store.StandingVersion, start string, at time.Time) error {
	if err := l.point("start"); err != nil {
		return sorted(err)
	}
	var id string
	var over bool
	var a Asked
	err := l.db(func(ctx context.Context) error {
		id = ""
		return l.Store.ChangeAutomations(ctx, func(tx *store.AutomationTx) error {
			row, err := tx.Get(v.Name)
			if errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil {
				return nil
			}
			if err != nil {
				return err
			}
			approval, p, err := tx.StandingApproval(v.Name)
			if err != nil {
				return err
			}
			if approval != v.Approval {
				return ownFault{errAgain}
			}
			pauses, err := tx.Pauses(v.Name)
			if err != nil || len(pauses) > 0 {
				return err
			}
			mine, err := tx.TakeTime(v.Name, start, at)
			if err != nil || !mine {
				return err
			}
			if goesOn, err := tx.StartGoesOn(v.Name, start); err != nil || goesOn {
				return err
			}
			version, err := tx.Version(v.Name, p.Number)
			if err != nil {
				return err
			}
			d, _, err := flow.Parse(version.Code)
			if err != nil {
				return ownFault{err}
			}
			a = Asked{Automation: v.Name, Approval: approval, Version: p.Number, Code: version.Code, Declared: p.Declared, Def: d,
				Start: start, Settings: l.Settings(d, row.Parameters)}
			if id, over, err = Begin(tx, a); err != nil {
				return err
			}
			return tx.TimeMade(v.Name, start, at, id)
		})
	})
	if err == nil && id != "" {
		Began(a, id, over)
	}
	return err
}

// Began says in the process's own log that a run begins, and, of one past those
// that may wait, that it ended with that.
func Began(a Asked, id string, over bool) {
	log.Printf("automations: run %s of %s, version %d, begins by %s", id, a.Automation, a.Version, a.Start)
	if over {
		reason := overLimit
		if a.Fails != "" {
			reason = a.Fails
		}
		if a.Fact != nil && a.Fact.Fails != "" {
			reason = a.Fact.Fails
		}
		ended(id, a.Automation, "failed", reason)
	}
}
