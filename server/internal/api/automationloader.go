package api

import (
	"context"
	"io/fs"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// When what ships is loaded. It happens here alone, in the background: a route
// reads the database and never waits for a loading or an addon. Each reading of
// the descriptors wakes the loader, which loads from that reading and asks for
// no other while it does. Nothing is read over the network while a lock is held
// or a transaction is open. Each addon is loaded by itself, so that one that is
// slow holds up no other.

// automationAddons is how many addons are loaded at once.
const automationAddons = 4

// How long all of one addon's files may take together, and how long until what
// failed is tried again, by how often it was, the last from then on. Variables,
// so that a test is short.
var (
	automationFilesTimeout = 10 * time.Second
	automationAgain        = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}
)

// automationLoads is what the loading keeps.
type automationLoads struct {
	// kick says that a reading was made or is wanted, changed that what is
	// tried again changed.
	kick, changed chan struct{}
	// shipped is the platform's folder, and release the platform's version, ""
	// where none is known; a test sets its own.
	shipped fs.FS
	release func(context.Context) string
	// platform: one loading of the platform's own at a time.
	platform struct {
		sync.Mutex
		loaded bool
		left   map[string]leftShipped
	}
	// slots bounds how many addons are loaded at once, running is those that
	// are.
	slots   chan struct{}
	running sync.WaitGroup

	// mu guards what follows.
	mu sync.Mutex
	// woke is the reading that woke the loader last; anew that one is wanted.
	woke *discovered
	anew bool
	// busy are the addons being loaded, each with what waits for that to end.
	busy map[string]*addonLoad
	// again is what is tried again, by automation: a file that could not be had, a
	// code that was not read, and one of the platform's that was left out for its
	// problems.
	again map[string]*triedAgain
}

func (l *automationLoads) init() {
	l.kick, l.changed = make(chan struct{}, 1), make(chan struct{}, 1)
	l.slots = make(chan struct{}, automationAddons)
	l.busy, l.again = map[string]*addonLoad{}, map[string]*triedAgain{}
}

// addonLoad is one addon to load, from one reading.
type addonLoad struct {
	found *discovered
	ad    model.Addon
	w     automationWorld
}

// triedAgain is one that is tried again: after how many times, when next, and
// whether it is due at the next loading. why is what it was left out for; sum and
// installed are what was declared and when the addon was installed, for an
// addon's: another of either is asked at once.
type triedAgain struct {
	why       string
	sum       string
	installed time.Time
	tries     int
	due       time.Time
	now       bool
}

func (t *triedAgain) next(now time.Time) {
	t.due = now.Add(automationAgain[min(t.tries, len(automationAgain)-1)])
	t.tries++
}

// waits is why the one declared so was left out, where it isn't due yet; "" where
// it is to be loaded.
func (l *automationLoads) waits(name, sum string, installed time.Time) (why string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.again[name]
	if t == nil || t.sum != sum || !t.installed.Equal(installed) || t.now {
		return ""
	}
	return t.why
}

// failed keeps that it did not come about, and why, to be tried again.
func (l *automationLoads) failed(name, why, sum string, installed, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.again[name]
	if t == nil || t.sum != sum || !t.installed.Equal(installed) {
		t = &triedAgain{sum: sum, installed: installed}
		l.again[name] = t
	}
	t.now, t.why = false, why
	if !now.Before(t.due) {
		t.next(now)
	}
}

// fine keeps that nothing of the name is tried again.
func (l *automationLoads) fine(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.again, name)
}

// forget drops what gone says is.
func (l *automationLoads) forget(gone func(name string) bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for name := range l.again {
		if gone(name) {
			delete(l.again, name)
		}
	}
}

// ripen marks what is due by now, and sets when it is due after that: so an
// addon that doesn't answer at a try is tried again all the same.
func (l *automationLoads) ripen(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, t := range l.again {
		if !now.Before(t.due) {
			t.now = true
			t.next(now)
		}
	}
}

// due is when the next try is due; ok is false where nothing is tried again.
func (l *automationLoads) due() (first time.Time, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, t := range l.again {
		if !ok || t.due.Before(first) {
			first, ok = t.due, true
		}
	}
	return first, ok
}

// kickAutomations says that the descriptors were read, as found, or with nil
// that they are to be read: an install changed what they hold.
func (a *API) kickAutomations(found *discovered) {
	l := &a.loads
	l.mu.Lock()
	if found == nil {
		l.anew = true
	} else {
		l.woke = found
	}
	l.mu.Unlock()
	select {
	case l.kick <- struct{}{}:
	default: // one is waiting already, or nothing loads
	}
}

// woken is the reading to load from after a kick, nil where one is to be made.
func (l *automationLoads) woken() *discovered {
	l.mu.Lock()
	defer l.mu.Unlock()
	found := l.woke
	if l.anew {
		found = nil
	}
	l.woke, l.anew = nil, false
	return found
}

// RunAutomations loads what ships: at start, whenever the descriptors were
// read, and when something is due to be tried again, for which they are read.
func (a *API) RunAutomations(ctx context.Context) {
	if a.autos == nil {
		return
	}
	defer a.loads.running.Wait()
	read := func() *discovered {
		found, ok := a.discover(ctx)
		if !ok {
			return nil
		}
		return found
	}
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	a.loadFrom(ctx, read())
	for {
		timer.Stop()
		if due, ok := a.loads.due(); ok {
			timer.Reset(max(due.Sub(a.clock()), 0))
		}
		select {
		case <-ctx.Done():
			return
		case <-a.loads.changed:
		case <-a.loads.kick:
			found := a.loads.woken()
			if found == nil {
				found = read()
			}
			a.loadFrom(ctx, found)
		case <-timer.C:
			a.loadFrom(ctx, read())
		}
	}
}

// loadFrom loads from one reading, nil where none could be made: the
// platform's own, and then each installed addon's, which it does not wait for.
func (a *API) loadFrom(ctx context.Context, found *discovered) {
	listing, cancel := context.WithTimeout(ctx, automationLoadTimeout)
	defer cancel()
	installed, err := a.addons.ListAddons(listing)
	if err != nil {
		log.Printf("automations: the installed addons could not be listed, so nothing is loaded: %v", err)
		return
	}
	w := installationOf(found, installed)
	a.loads.forget(func(name string) bool {
		owner, _, _ := strings.Cut(name, ".")
		return owner != platformOwner && !slices.ContainsFunc(installed, func(ad model.Addon) bool { return ad.Key == owner })
	})
	a.loads.ripen(a.clock())
	if err := a.loadPlatform(ctx, found, w); err != nil {
		log.Printf("automations: the platform's own could not be loaded: %v", err)
	}
	if found != nil {
		for _, ad := range installed {
			a.startAddon(ctx, addonLoad{found: found, ad: ad, w: w})
		}
	}
	a.loads.signal()
}

func (l *automationLoads) signal() {
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// startAddon has one addon loaded beside the others. One that is being loaded
// is loaded again after that, from the newest reading that came meanwhile.
func (a *API) startAddon(ctx context.Context, job addonLoad) {
	l := &a.loads
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, busy := l.busy[job.ad.Key]; busy {
		l.busy[job.ad.Key] = &job
		return
	}
	l.busy[job.ad.Key] = nil
	l.running.Add(1)
	go func() {
		defer l.running.Done()
		for next := &job; next != nil; next = l.after(job.ad.Key) {
			l.slots <- struct{}{}
			a.tryAddon(ctx, *next)
			<-l.slots
			l.signal()
		}
	}()
}

// after is the loading that waited for the addon's last one to end; with none
// the addon is free again.
func (l *automationLoads) after(addon string) *addonLoad {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.busy[addon]
	if next == nil {
		delete(l.busy, addon)
		return nil
	}
	l.busy[addon] = nil
	return next
}

// tryAddon loads one addon and says in the log where that failed. It runs
// beside the requests, where nothing else would catch a fault.
func (a *API) tryAddon(ctx context.Context, job addonLoad) {
	defer func() {
		if fault := recover(); fault != nil {
			log.Printf("automations: loading the addon %q stopped on a fault: %v", job.ad.Key, fault)
		}
	}()
	if err := a.loadAddon(ctx, job); err != nil {
		log.Printf("automations: the addon %q could not be loaded: %v", job.ad.Key, err)
	}
}

// operatorRelease is the platform's version as the operator's resource has it
// applied, "" where the platform isn't run by the operator or it says none.
func (a *API) operatorRelease(ctx context.Context) string {
	if a.op == nil {
		return ""
	}
	p, _ := a.op.Platform(ctx)
	if p == nil {
		return ""
	}
	return clip(p.Version, 64)
}
