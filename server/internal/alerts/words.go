package alerts

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The words of the alerts (spec/portal/operations.md, Words, The alerts). A
// title has at most MaxTitle characters and a text at most MaxText: a value
// that would take one past is cut, and ends with “…”. A control character in
// a value, a line break among them, is written as a space. A count of one is
// written in the singular.

const (
	MaxTitle = 80
	MaxText  = 280
)

// words are an alert's title and text, and the values that filled them in.
type words struct {
	title, text string
	values      map[string]any
}

// When is a time as a title, a text and a mail write it: in UTC, and saying
// so, “15 November 2026, 14:02 UTC”.
func When(t time.Time) string {
	return t.UTC().Format("2 January 2006, 15:04") + " UTC"
}

// Size is a size as the storage page writes it: in decimal units, in MB below
// 1 GB, then in GB with one decimal and no trailing zero, and in TB from
// 1,000 GB.
func Size(n int64) string {
	f := float64(n)
	oneDecimal := func(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }
	switch {
	case math.Round(f/1e6) < 1000:
		return strconv.FormatFloat(math.Round(f/1e6), 'f', 0, 64) + " MB"
	case math.Round(f/1e8)/10 < 1000:
		return oneDecimal(f/1e9) + " GB"
	}
	return oneDecimal(f/1e12) + " TB"
}

// Count is n of a unit, in the singular for one: “1 day”, “2 days”.
func Count(n int64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// Clean writes every control character of a value as a space.
func Clean(s string) string { return clean(s) }

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
}

// fit is before, the value and after, the value cut so that the whole has
// at most limit characters, ending with “…” where it is cut.
func fit(limit int, before, value, after string) string {
	value = clean(value)
	n := utf8.RuneCountInString(before) + utf8.RuneCountInString(after)
	if n+utf8.RuneCountInString(value) <= limit {
		return before + value + after
	}
	room := max(limit-n-1, 0)
	return before + string([]rune(value)[:min(room, utf8.RuneCountInString(value))]) + "…" + after
}

// joinAnd joins names with commas and “and”.
func joinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// ─── a part is not ready ─────────────────────────────────────────────────────

func partWords(part string, minutes int) words {
	return words{
		title:  fit(MaxTitle, "A part is not ready: ", part, ""),
		text:   fit(MaxText, "", part, " has not been ready for more than "+Count(int64(minutes), "minute")+". Open operator to see why."),
		values: map[string]any{"part": part, "minutes": minutes},
	}
}

// How a part's alert ends.
const (
	partReady = iota
	partStopped
	partGone
	partOlder
)

func partEnd(part string, how int) string {
	switch how {
	case partReady:
		return fit(MaxText, "", part, " is ready again.")
	case partStopped:
		return fit(MaxText, "", part, " was stopped, so it is not watched now.")
	case partOlder:
		return fit(MaxText, "", part, " is not watched now: the platform's operator is older than this check.")
	}
	return fit(MaxText, "", part, " is no longer a part of the platform.")
}

// ─── a volume is almost full ─────────────────────────────────────────────────

// VolumeName is a volume as an alert names it.
func VolumeName(name string) string {
	switch name {
	case "media":
		return "library"
	case "postgres-data":
		return "databases"
	case "kafka":
		return "event broker"
	}
	return name
}

func volumeNames(names []string) string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, VolumeName(n))
	}
	return joinAnd(out)
}

// volumeSentence is a volume's sentence: “The {volumes} volume {rest}” for
// one, “The disk of {volumes} {rest}” for several on one disk.
func volumeSentence(names []string, rest string) string {
	if len(names) > 1 {
		return fit(MaxText, "The disk of ", volumeNames(names), " "+rest)
	}
	return fit(MaxText, "The ", volumeNames(names), " volume "+rest)
}

// stale is how old a volume's figures are before its text says when they
// were measured.
const stale = 2 * time.Hour

func volumeWords(now time.Time, names []string, v Volume) words {
	pct := percentOf(v)
	measured := ""
	values := map[string]any{"volumes": names, "percent": pct, "freeBytes": *v.Free, "sizeBytes": *v.Size,
		"free": Size(*v.Free), "size": Size(*v.Size)}
	if v.MeasuredAt != nil && now.Sub(*v.MeasuredAt) > stale {
		measured = ", as measured on " + When(*v.MeasuredAt)
		values["measuredAt"] = v.MeasuredAt.UTC()
	}
	return words{
		title: fit(MaxTitle, "A volume is almost full: ", volumeNames(names), ""),
		text: volumeSentence(names, fmt.Sprintf("is %d %% full%s: %s of %s are free. Open storage to see what takes the room.",
			pct, measured, Size(*v.Free), Size(*v.Size))),
		values: values,
	}
}

func volumeBelow(names []string, v Volume) string {
	return volumeSentence(names, fmt.Sprintf("is at %d %%.", percentOf(v)))
}

// volumeMerged is the end of a disk's alert whose volumes came to be on the
// disk of another alert, which watches them from then on.
func volumeMerged(own, other []string) string {
	return fit(MaxText, "", volumeNames(own), " are on one disk with "+volumeNames(other)+"; one alert watches it now.")
}

func volumeGone(names []string) string {
	return volumeSentence(names, "is not measured any more.")
}

// ─── the certificate ends soon ───────────────────────────────────────────────

// How the certificate's alert ends where it is no longer watched.
const (
	certificateNone        = "The platform serves no certificate of its own now."
	certificateUnreadable  = "The platform's certificate cannot be read now, so it is not watched."
	certificateOldOperator = "The operator no longer says when the certificate ends, so it is not watched. Update the operator."
)

// daysUntil is how many days are left until t, rounded up.
func daysUntil(now, t time.Time) int64 {
	return int64(math.Ceil(t.Sub(now).Hours() / 24))
}

// daysSince is how many days have gone since t, rounded down.
func daysSince(now, t time.Time) int64 {
	return int64(now.Sub(t) / (24 * time.Hour))
}

func certificateWords(now, notAfter time.Time) words {
	if !notAfter.After(now) {
		return words{
			title:  "The certificate has ended",
			text:   "The platform's certificate ended on " + When(notAfter) + ". Browsers warn and the apps do not connect. Renew it.",
			values: map[string]any{"notAfter": notAfter.UTC()},
		}
	}
	days := daysUntil(now, notAfter)
	return words{
		title:  "The certificate ends in " + Count(days, "day"),
		text:   "The platform's certificate ends on " + When(notAfter) + ". After that browsers warn and the apps stop connecting. Renew it.",
		values: map[string]any{"days": days, "notAfter": notAfter.UTC()},
	}
}

// ─── no good backup ──────────────────────────────────────────────────────────

// How the backups' alert ends where no start holds or they are not watched.
const (
	backupsWithin   = "The backups are within the setting again."
	backupsOff      = "Backups are off, so they are not watched now."
	backupsExternal = "The databases run outside the platform now, so their backups are not watched here."
)

func backupWords(now time.Time, f Facts, failed bool) words {
	if failed {
		at := now
		switch {
		case f.LastFailure != nil:
			at = *f.LastFailure
		case f.Backup != nil && f.Backup.Since != nil:
			at = *f.Backup.Since
		}
		w := words{title: "The last backup failed", values: map[string]any{"failedAt": at.UTC()}}
		if f.LastSuccess == nil {
			w.text = "The backup of " + When(at) + " failed. There is no good backup yet. Open backups to see why."
			return w
		}
		w.text = "The backup of " + When(at) + " failed. The newest good one is from " + When(*f.LastSuccess) + ". Open backups to see why."
		w.values["newestAt"] = f.LastSuccess.UTC()
		return w
	}
	if f.LastSuccess != nil {
		days := daysSince(now, *f.LastSuccess)
		return words{
			title:  "No backup for " + Count(days, "day"),
			text:   "The newest backup is from " + When(*f.LastSuccess) + ". Open backups to see why none was made since.",
			values: map[string]any{"days": days, "newestAt": f.LastSuccess.UTC()},
		}
	}
	days := daysSince(now, f.Created)
	return words{
		title:  "No backup for " + Count(days, "day"),
		text:   "No backup has been made since the platform was installed on " + When(f.Created) + ". Open backups to see why.",
		values: map[string]any{"days": days, "installedAt": f.Created.UTC()},
	}
}

// ─── an update failed ────────────────────────────────────────────────────────

// updatePassed is how the update's alert ends after a failed check.
const updatePassed = "The check has passed."

// stalledTail follows the parts whose rollout has given up.
const stalledTail = ". What ran before keeps running where it can. Open operator to see why."

func stalledWords(f Facts, rollout bool) words {
	var parts []string
	for _, p := range f.Parts {
		if p.Stalled {
			parts = append(parts, clean(p.Name))
		}
	}
	w := words{values: map[string]any{"version": f.Version, "parts": nonNil(parts)}}
	if rollout {
		w.title = fit(MaxTitle, "The rollout of ", f.Version, " did not finish")
	} else {
		w.title = fit(MaxTitle, "The update to ", f.Version, " did not finish")
	}
	switch len(parts) {
	case 0:
		w.text = "The rollout did not finish" + stalledTail
		return w
	case 1:
		w.text = fit(MaxText, "This part could not start: ", parts[0], stalledTail)
		return w
	}
	if all := "These parts could not start: " + strings.Join(parts, ", ") + stalledTail; utf8.RuneCountInString(all) <= MaxText {
		w.text = all
		return w
	}
	// More parts than fit: as many as fit, and how many more.
	for shown := len(parts) - 1; shown >= 1; shown-- {
		more := len(parts) - shown
		text := fmt.Sprintf("These parts could not start: %s and %d more%s", strings.Join(parts[:shown], ", "), more, stalledTail)
		if utf8.RuneCountInString(text) <= MaxText || shown == 1 {
			w.text = fit(MaxText, "These parts could not start: ", strings.Join(parts[:shown], ", "), fmt.Sprintf(" and %d more%s", more, stalledTail))
			w.values["more"] = more
			w.values["parts"] = parts[:shown]
			return w
		}
	}
	return w
}

func checkWords(ch Check) words {
	w := words{
		title:  fit(MaxTitle, "The check after the update to ", ch.Version, " failed"),
		values: map[string]any{"version": ch.Version},
	}
	if ch.Result == "Error" {
		w.text = "The check could not reach a result. Open operator to see why."
		return w
	}
	head := fmt.Sprintf("%d of %s failed", ch.Failed, Count(int64(ch.Total), "check"))
	w.values["failed"], w.values["total"], w.values["checks"] = ch.Failed, ch.Total, nonNil(ch.FailedChecks)
	if len(ch.FailedChecks) == 0 {
		w.text = head + ". Open operator to see the checks."
		return w
	}
	names := make([]string, 0, len(ch.FailedChecks))
	for _, n := range ch.FailedChecks {
		names = append(names, clean(n))
	}
	w.text = fit(MaxText, head+": ", strings.Join(names, ", "), ". Open operator to see the checks.")
	return w
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
