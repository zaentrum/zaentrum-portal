package api

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// validSchedule says whether a CronJob takes s as its schedule: five fields —
// minute, hour, day of the month, month, day of the week — or one of the
// cluster's words for them. The cluster checks spec.backup.schedule only as
// the operator applies the CronJob, and one it refuses there stops the
// operator from applying anything, so it is checked before it is written.
func validSchedule(s string) bool {
	if every, ok := strings.CutPrefix(s, "@every "); ok {
		d, err := time.ParseDuration(every)
		return err == nil && d >= time.Second
	}
	if strings.HasPrefix(s, "@") {
		return slices.Contains([]string{"@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"}, s)
	}
	fields := strings.Split(s, " ")
	if len(fields) != 5 {
		return false
	}
	for i, f := range []struct {
		least, most int
		names       []string
	}{
		{0, 59, nil},
		{0, 23, nil},
		{1, 31, nil},
		{1, 12, []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
		{0, 6, []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
	} {
		for _, part := range strings.Split(fields[i], ",") {
			if !validCronPart(part, f.least, f.most, f.names) {
				return false
			}
		}
	}
	return true
}

// validCronPart is one part of a field: "*" or "?", a value, or two joined by
// "-", each with a step behind "/" or without. names are the values' names,
// the first of them for least.
func validCronPart(part string, least, most int, names []string) bool {
	number := func(s string) (int, bool) {
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return 0, false
		}
		n, err := strconv.Atoi(s)
		return n, err == nil
	}
	value := func(s string) (int, bool) {
		if i := slices.Index(names, strings.ToLower(s)); i >= 0 {
			return least + i, true
		}
		n, ok := number(s)
		return n, ok && n >= least && n <= most
	}
	span, step, stepped := strings.Cut(part, "/")
	if n, ok := number(step); stepped && (!ok || n < 1) {
		return false
	}
	if span == "*" || span == "?" {
		return true
	}
	from, to, ranged := strings.Cut(span, "-")
	low, ok := value(from)
	if !ok || !ranged {
		return ok
	}
	high, ok := value(to)
	return ok && low <= high
}
