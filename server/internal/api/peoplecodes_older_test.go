package api

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// #82: a 404 of the lock route says that chino-api keeps no codes only where
// chino-api itself answers at that address, with its configuration. Elsewise
// it cannot be told: the ids stay open and the run stops, as for a chino-api
// that is away.
func TestOnlyChinoAPIsOwn404SaysItKeepsNoCodes(t *testing.T) {
	for name, config := range map[string]configAnswer{
		"no configuration":       {http.StatusNotFound, "404 page not found"},
		"a page":                 {http.StatusOK, "<!doctype html><title>welcome</title>"},
		"an empty answer":        {http.StatusOK, ""},
		"an empty document":      {http.StatusOK, "{}"},
		"another's document":     {http.StatusOK, `{"product":"other","apiBase":"https://media.test/api","oidcEnabled":true}`},
		"a document cut short":   {http.StatusOK, `{"product":"chino"}`},
		"the service is away":    {http.StatusServiceUnavailable, ""},
		"the document elsewhere": {http.StatusFound, chinoConfig},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLockEnv(t)
			for _, id := range []string{"user-a", "user-b", "user-c"} {
				e.codes().left(id, time.Now())
			}
			e.lock.answer(http.StatusNotFound, "404 page not found")
			e.lock.answerConfig(config.status, config.body)
			e.opens()
			e.opens()
			if open := e.codes().open(); !slices.Equal(open, []string{"user-a", "user-b", "user-c"}) {
				t.Errorf("open: %v", open)
			}
			if calls, reads := len(e.lock.seen()), len(e.lock.configReads()); calls != 1 || reads != 1 {
				t.Errorf("%d calls of the lock route and %d reads of the configuration", calls, reads)
			}
		})
	}
}

// #82: one read of the configuration does for a run, made without a sign-in.
func TestARunLooksOnceWhetherChinoAPIAnswers(t *testing.T) {
	e := newLockEnv(t)
	for _, id := range []string{"user-a", "user-b", "user-c"} {
		e.codes().left(id, time.Now())
	}
	e.lock.answer(http.StatusNotFound, "404 page not found")
	e.opens()
	if open := e.codes().open(); len(open) != 0 {
		t.Errorf("open: %v", open)
	}
	reads := e.lock.configReads()
	if calls := len(e.lock.seen()); calls != 3 || len(reads) != 1 {
		t.Fatalf("%d calls of the lock route and %d reads of the configuration", calls, len(reads))
	}
	if got := reads[0].Values("Authorization"); len(got) != 0 {
		t.Errorf("the configuration was read with a sign-in: %v", got)
	}
}
