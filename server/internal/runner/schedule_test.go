package runner

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

func zoneOf(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, ok := Zone(name)
	if !ok {
		t.Fatalf("no zone %s", name)
	}
	return zone
}

func TestScheduleNext(t *testing.T) {
	for _, c := range []struct{ zone, cron, after, want string }{
		{"", "0 3 * * *", "2026-03-01T03:00:00Z", "2026-03-02T03:00:00Z"},
		{"", "0 3 * * *", "2026-03-01T02:59:59.999Z", "2026-03-01T03:00:00Z"},
		{"", "*/20 8-9 * * *", "2026-03-01T09:40:00Z", "2026-03-02T08:00:00Z"},
		{"", "0 0 29 2 *", "2096-03-01T00:00:00Z", "2104-02-29T00:00:00Z"},
		// Both days named: either. One of them "*": the other alone.
		{"", "0 0 13 * 5", "2026-03-01T00:00:00Z", "2026-03-06T00:00:00Z"},
		{"", "0 0 13 * 5", "2026-04-11T00:00:00Z", "2026-04-13T00:00:00Z"},
		{"", "0 0 * * 5", "2026-04-11T00:00:00Z", "2026-04-17T00:00:00Z"},
		{"", "0 0 13 * *", "2026-04-11T00:00:00Z", "2026-04-13T00:00:00Z"},
		// Zurich: 02:00 to 03:00 is skipped on 2026-03-29, and there twice on
		// 2026-10-25.
		{"Europe/Zurich", "30 2 * * *", "2026-03-28T02:00:00Z", "2026-03-29T01:00:00Z"},
		{"Europe/Zurich", "*/10 2 * * *", "2026-03-29T01:00:00Z", "2026-03-30T00:00:00Z"},
		{"Europe/Zurich", "30 2 * * *", "2026-10-24T12:00:00Z", "2026-10-25T00:30:00Z"},
		{"Europe/Zurich", "30 2 * * *", "2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"},
		{"Europe/Zurich", "0 * * * *", "2026-10-25T00:00:00Z", "2026-10-25T02:00:00Z"},
		// Lord Howe's clock changes by half an hour.
		{"Australia/Lord_Howe", "15 2 * * *", "2026-10-03T12:00:00Z", "2026-10-03T15:30:00Z"},
		{"Australia/Lord_Howe", "45 1 * * *", "2026-04-04T12:00:00Z", "2026-04-04T14:45:00Z"},
		{"Australia/Lord_Howe", "45 1 * * *", "2026-04-04T14:45:00Z", "2026-04-05T15:15:00Z"},
		// Cairo skips midnight, and Apia skipped a day.
		{"Africa/Cairo", "0 0 * * *", "2026-04-23T12:00:00Z", "2026-04-23T22:00:00Z"},
		{"Pacific/Apia", "0 12 * * *", "2011-12-30T09:00:00Z", "2011-12-30T10:00:00Z"},
		{"Pacific/Apia", "0 12 * * *", "2011-12-30T10:00:00Z", "2011-12-30T22:00:00Z"},
	} {
		s, err := ParseSchedule(c.cron)
		if err != nil {
			t.Fatalf("%s: %v", c.cron, err)
		}
		after, _ := time.Parse(time.RFC3339Nano, c.after)
		got, ok := s.Next(after, zoneOf(t, c.zone))
		if want, _ := time.Parse(time.RFC3339, c.want); !ok || !got.Equal(want) {
			t.Errorf("%s in %q after %s: %s, want %s", c.cron, c.zone, c.after, got.UTC().Format(time.RFC3339), c.want)
		}
	}
	for _, cron := range []string{"0 0 31 2 *", "0 0 30 2 *", "0 0 31 4,6,9,11 *"} {
		s, _ := ParseSchedule(cron)
		if at, ok := s.Next(time.Now(), time.UTC); ok {
			t.Errorf("%s comes at %s", cron, at)
		}
	}
}

func TestScheduleMeets(t *testing.T) {
	s, _ := ParseSchedule("0 3 * * *")
	three := time.Date(2026, 3, 1, 3, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		later time.Duration
		meets bool
	}{{-time.Microsecond, false}, {0, true}, {59*time.Second + 999*time.Millisecond, true}, {time.Minute, false}, {time.Hour, false}} {
		at, ok := s.Meets(three.Add(c.later), time.UTC)
		if ok != c.meets || ok && !at.Equal(three) {
			t.Errorf("%s after its time: %v at %s", c.later, ok, at)
		}
	}
}

func TestZone(t *testing.T) {
	for name, good := range map[string]bool{"": true, "UTC": true, "Europe/Zurich": true, "Local": false, "Mars/Base": false, "../etc/passwd": false} {
		zone, ok := Zone(name)
		if ok != good || !good && zone != time.UTC {
			t.Errorf("%q: %v %v", name, zone, ok)
		}
	}
}

// randomCron is a schedule of the form.
func randomCron(r *rand.Rand) string {
	field := func(least, most, every int) string {
		if r.IntN(every) > 0 {
			return "*"
		}
		parts := []string{}
		for range 1 + r.IntN(2) {
			a := least + r.IntN(most-least+1)
			b := a + r.IntN(most-a+1)
			parts = append(parts, []string{fmt.Sprint(a), fmt.Sprintf("%d-%d", a, b), fmt.Sprintf("%d-%d/%d", a, b, 1+r.IntN(9)),
				fmt.Sprintf("*/%d", 2+r.IntN(20))}[r.IntN(4)])
		}
		return strings.Join(parts, ",")
	}
	return strings.Join([]string{field(0, 59, 1), field(0, 23, 2), field(1, 31, 3), field(1, 12, 4), field(0, 6, 3)}, " ")
}

// The next 1,000 times of 500 random schedules against a slow count: every
// minute of two years, held against what the clock showed. A minute starts a run
// where the clock shows a time of the schedule for the first time, or where it
// skipped one just before.
func TestScheduleAgainstTheClock(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 20261229))
	const minutes = 2 * 365 * 24 * 60
	type shown struct {
		wall time.Time
		day  int // since the first
		// skipped are the times the clock jumped over before this one.
		skipped []time.Time
		again   bool
	}
	for i, name := range []string{"Europe/Zurich", "Australia/Lord_Howe", "Africa/Cairo", "America/St_Johns"} {
		zone := zoneOf(t, name)
		begin := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		clock, seen := make([]shown, minutes), map[time.Time]bool{}
		var before time.Time
		for m := range minutes {
			at := begin.Add(time.Duration(m) * time.Minute).In(zone)
			wall := time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), 0, 0, time.UTC)
			s := shown{wall: wall}
			if m > 0 && !wall.Equal(before.Add(time.Minute)) {
				for w := before.Add(time.Minute); w.Before(wall); w = w.Add(time.Minute) {
					s.skipped = append(s.skipped, w)
				}
				if wall.Before(before) { // set back
					for w := wall; !w.After(before); w = w.Add(time.Minute) {
						seen[w] = true
					}
				}
			}
			s.again = seen[wall]
			clock[m], before = s, wall
		}
		for n := range 125 {
			cron := randomCron(r)
			if d := (flow.M{"flow": 1.0, "title": "x", "starts": []any{flow.M{"id": "a", "kind": "schedule", "cron": cron, "next": "e"}},
				"steps": []any{flow.M{"id": "e", "kind": "end", "outcome": "done"}}}); len(flow.Check(d, nil)) > 0 {
				t.Fatalf("%q is none of the form", cron)
			}
			s, err := ParseSchedule(cron)
			if err != nil {
				t.Fatalf("%q: %v", cron, err)
			}
			on := func(w time.Time) bool {
				return has(s.minute, w.Minute()) && has(s.hour, w.Hour()) && s.onDay(w.Month(), w.Day(), w.Weekday())
			}
			at, count := begin.Add(-time.Nanosecond), 0
			next, ok := s.Next(at, zone)
			for m := 0; m < minutes && count < 1000; m++ {
				c := clock[m]
				hit := !c.again && on(c.wall)
				for _, w := range c.skipped {
					hit = hit || on(w)
				}
				if !hit {
					continue
				}
				now := begin.Add(time.Duration(m) * time.Minute)
				if !ok || !next.Equal(now) {
					t.Fatalf("%d.%d %q in %s after %s: %s (%v), the clock says %s", i, n, cron, name, at, next, ok, now)
				}
				at, count = now, count+1
				next, ok = s.Next(at, zone)
			}
			if count < 1000 && ok && next.Before(begin.Add(minutes*time.Minute)) {
				t.Fatalf("%q in %s after %s: %s, the clock says none", cron, name, at, next)
			}
		}
	}
}

func TestScheduleRefusesOtherForms(t *testing.T) {
	for _, s := range []string{"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 7", "5/2 * * * *",
		"9-3 * * * *", "*/0 * * * *", "@daily", "? * * * *", "* * * jan *", "1, * * * *", "-1 * * * *", "+1 * * * *", "1-2-3 * * * *"} {
		if _, err := ParseSchedule(s); err == nil {
			t.Errorf("%q is taken", s)
		}
	}
}
