package api

import (
	"context"
	"sync"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/katalog"
)

// The catalog's library answers (R.C21). For one, the catalog reads every size
// it has recorded, and several tabs, a page read again, a renewed sign-in and a
// wait for a measuring ask for the same: so it is asked one question at a time,
// and an answer is given again, to whoever is an admin, for a minute. A failure
// is given again for ten seconds, so that a catalog that is down is not asked
// at every read.

// libraryKeptFor is how long an answer is given again, libraryFailureKeptFor
// how long a failure is.
const (
	libraryKeptFor        = time.Minute
	libraryFailureKeptFor = 10 * time.Second
)

// libraryPage is one question: a page of the largest titles, the first of
// which carries the sums.
type libraryPage struct{ limit, offset int }

// libraryRead is what the catalog answered to one; nth counts the answers.
type libraryRead struct {
	lib katalog.LibraryStorage
	err error
	at  time.Time
	nth int
}

type libraryReads struct {
	turn sync.Mutex // held while the catalog is asked
	mu   sync.Mutex // guards what follows
	kept map[libraryPage]libraryRead
	nth  int
}

// last is what was answered to a question last, and whether it is given again.
func (l *libraryReads) last(page libraryPage, now time.Time) (libraryRead, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.kept[page]
	keptFor := libraryKeptFor
	if r.err != nil {
		keptFor = libraryFailureKeptFor
	}
	return r, r.nth > 0 && now.Sub(r.at) < keptFor
}

func (l *libraryReads) keep(page libraryPage, lib katalog.LibraryStorage, err error, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kept == nil {
		l.kept = map[libraryPage]libraryRead{}
	}
	for p, r := range l.kept {
		if now.Sub(r.at) >= libraryKeptFor {
			delete(l.kept, p)
		}
	}
	l.nth++
	l.kept[page] = libraryRead{lib: lib, err: err, at: now, nth: l.nth}
}

// read answers a question: with what is still given again, else with what ask
// brings, one ask at a time. Who waited its turn while the same was asked takes
// that answer, a failure too; who left while waiting asks nothing.
func (l *libraryReads) read(ctx context.Context, page libraryPage, now func() time.Time, ask func() (katalog.LibraryStorage, error)) (katalog.LibraryStorage, error) {
	before, again := l.last(page, now())
	if again {
		return before.lib, before.err
	}
	l.turn.Lock()
	defer l.turn.Unlock()
	if after, again := l.last(page, now()); again || after.nth > before.nth {
		return after.lib, after.err
	}
	if err := ctx.Err(); err != nil {
		return katalog.LibraryStorage{}, err
	}
	lib, err := ask()
	l.keep(page, lib, err, now())
	return lib, err
}
