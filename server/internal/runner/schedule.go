package runner

import (
	"errors"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the zones are in the binary: the image has none
)

// When a schedule starts a run (sections What starts a run, Every field and The
// runner, Starting): five fields, in the platform's time zone.

// ErrSchedule is a text that is no schedule.
var ErrSchedule = errors.New("no schedule")

// Schedule is a schedule as it is held against the clock: a bit for each value
// of a field.
type Schedule struct {
	minute, hour, day, month, weekday uint64
	// Whether the field names days, and is not "*" alone.
	days, weekdays bool
}

// ParseSchedule reads one in the form of the table Every field.
func ParseSchedule(s string) (Schedule, error) {
	fields := strings.Split(s, " ")
	if len(fields) != 5 {
		return Schedule{}, ErrSchedule
	}
	var bits [5]uint64
	var every [5]bool
	for i, bounds := range [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 6}} {
		for _, part := range strings.Split(fields[i], ",") {
			span, by, stepped := strings.Cut(part, "/")
			step := 1
			if stepped {
				n, ok := digits(by)
				if !ok || n == 0 {
					return Schedule{}, ErrSchedule
				}
				step = n
			}
			least, most := bounds[0], bounds[1]
			if span == "*" {
				every[i] = every[i] || step == 1
			} else {
				from, to, ranged := strings.Cut(span, "-")
				a, ok := digits(from)
				b := a
				if ranged && ok {
					b, ok = digits(to)
				}
				if !ok || a < least || b > most || a > b || stepped && !ranged {
					return Schedule{}, ErrSchedule
				}
				least, most = a, b
			}
			for v := least; v <= most; v += step {
				bits[i] |= 1 << v
			}
		}
	}
	return Schedule{minute: bits[0], hour: bits[1], day: bits[2], month: bits[3], weekday: bits[4],
		days: !every[2], weekdays: !every[4]}, nil
}

func digits(s string) (int, bool) {
	if s == "" || len(s) > 2 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func has(bits uint64, v int) bool { return bits&(1<<v) != 0 }

// onDay says that it starts a run on this day. Where both days are named,
// either does.
func (s Schedule) onDay(month time.Month, day int, weekday time.Weekday) bool {
	if !has(s.month, int(month)) {
		return false
	}
	d, w := has(s.day, day), has(s.weekday, int(weekday))
	if s.days && s.weekdays {
		return d || w
	}
	return d && w
}

// The longest a schedule that ever comes can take: 29 February, over a year
// that is a hundred and no leap year.
const mostDaysAhead = 8*366 + 2

// Next is the first time after a given one, and false where none ever comes.
//
// A time of the clock is one minute. One the clock skips is the first minute
// after what it skipped, and one it has twice is the first of the two.
func (s Schedule) Next(after time.Time, zone *time.Location) (time.Time, bool) {
	y, m, d := after.In(zone).Date()
	for i := -1; i < mostDaysAhead; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, time.UTC)
		if !s.onDay(day.Month(), day.Day(), day.Weekday()) {
			continue
		}
		for hour := range 24 {
			if !has(s.hour, hour) {
				continue
			}
			for minute := range 60 {
				if !has(s.minute, minute) {
					continue
				}
				// In the order of the clock no time is before the one before it.
				at := onClock(day.Add(time.Duration(hour)*time.Hour+time.Duration(minute)*time.Minute), zone)
				if at.After(after) {
					return at, true
				}
			}
		}
	}
	return time.Time{}, false
}

// Meets is the time of the schedule that now is in the minute of, and false
// where there is none: a time counts for its whole minute.
func (s Schedule) Meets(now time.Time, zone *time.Location) (time.Time, bool) {
	at, ok := s.Next(now.Add(-time.Minute), zone)
	return at, ok && !at.After(now)
}

// onClock is when the zone's clock shows a time, which is given as if it were
// UTC's.
func onClock(shown time.Time, zone *time.Location) time.Time {
	at := time.Date(shown.Year(), shown.Month(), shown.Day(), shown.Hour(), shown.Minute(), 0, 0, zone)
	offset := func(t time.Time) time.Duration {
		_, seconds := t.In(zone).Zone()
		return time.Duration(seconds) * time.Second
	}
	from, to := at.ZoneBounds()
	if shown.Equal(at.UTC().Add(offset(at))) {
		// The clock may have shown it before it was set back, too.
		if !from.IsZero() {
			if first := shown.Add(-offset(from.Add(-1))); first.Before(from) {
				return first.UTC()
			}
		}
		return at.UTC()
	}
	// It is skipped: the clock was set forward at one end of the bounds.
	change := to
	if !from.IsZero() && !shown.Before(from.UTC().Add(offset(from.Add(-1)))) && shown.Before(from.UTC().Add(offset(from))) {
		change = from
	}
	change = change.UTC()
	if whole := change.Truncate(time.Minute); whole.Before(change) {
		return whole.Add(time.Minute)
	}
	return change
}

// Zone is the time zone of that name, UTC for "", and false where the time zone
// database has none of it.
func Zone(name string) (*time.Location, bool) {
	if name == "" {
		return time.UTC, true
	}
	// "Local" is Go's name for the machine's own zone, and no zone's.
	zone, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		return time.UTC, false
	}
	return zone, true
}
