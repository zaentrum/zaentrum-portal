package alerts

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The sixth alert, an automation stopped (spec/portal/operations.md, Alerts,
// The sixth alert). Its fact is the run log in portal-api's own database, not
// the resource's status, so it is decided on its own, by DecideAutomations, and
// is raised without the operator too.
//
// Every start and end is read from the log: from the failed runs, the runs that
// nobody writes, the pauses and the automations as they are. What an alert
// keeps beside is what it was raised for, so that one raised while portal-api
// was down reads as one raised at once.

// AutomationStopped is the sixth alert's kind. An alert of it is about an
// automation, by its full name.
const AutomationStopped = "automation-stopped"

// Silent is how long a run that should go on may be written by nobody.
const Silent = 3 * time.Minute

// Why an alert of an automation stands.
const (
	causeFailed = "failed"
	causeSilent = "silent"
	causePaused = "paused"
)

// reasons are the words of a failed run's reason. Never a script's, a
// service's or a model's words.
var reasons = map[string]string{
	"refused": "refused", "no-answer": "no answer", "value-missing": "value missing", "command-changed": "command changed",
	"selection-changed": "selection changed", "answer-too-large": "answer too large", "not-declared": "not declared",
	"not-approved": "not approved", "no-adapter": "no adapter", "script-error": "script error", "over-limit": "over its limit",
	"ended-early": "ended early", "runner-stopped": "runner stopped",
}

func reasonWord(code string) string {
	if w, ok := reasons[code]; ok {
		return w
	}
	return "unknown"
}

// Stopped is what the run log and the automations say of one automation.
type Stopped struct {
	Title string
	// Removed, Approved and AdminPaused are the automation as it is now.
	Removed, Approved, AdminPaused bool
	// Failed are the runs that failed since the automation last ran to its end
	// and since its alert last ended; nil without one.
	Failed *Failures
	// Silent is the oldest run that should go on and that nobody has written
	// for Silent; nil without one.
	Silent *SilentRun
	// Pause is the first pause another automation set on it; nil without one.
	Pause *OtherPause
	// Done is when the newest run that ended as done began.
	Done time.Time
}

// Failures are the failed runs of an automation.
type Failures struct {
	Count int
	// Run failed first; Began and Ended are its own.
	Run          string
	Began, Ended time.Time
	// Reason is the reason's code of the one that failed last.
	Reason string
}

// SilentRun is a run that nobody writes. Unproven says that the checks have not
// held long enough to tell it: it keeps an alert that stands for a silent run
// and starts none.
type SilentRun struct {
	Run      string
	Began    time.Time
	Unproven bool
}

// OtherPause is a pause by another automation.
type OtherPause struct {
	Title string
	At    time.Time
}

// DecideAutomations decides the sixth alert at one check: all holds what is
// said of every automation that has a failed run, a silent one, a pause by
// another or an active alert, by its full name; off that the runner is switched
// off; at is the database's time of the look.
func DecideAutomations(at time.Time, off bool, all map[string]Stopped, active []Alert) Changes {
	var c Changes
	open := map[string]bool{}
	for _, a := range active {
		if a.Kind != AutomationStopped {
			continue
		}
		open[a.About] = true
		s, there := all[a.About]
		title := s.Title
		if title == "" {
			title = a.Memo.Title
		}
		// Through is up to when the log was looked at: what failed before is
		// this alert's, and raises none again.
		end := func(before, after string) {
			c.end(a, fit(MaxText, before, title, after), map[string]any{"automation": a.About, "through": at.UTC()})
		}
		switch {
		case off:
			end("Automations are off, so ", " is not watched now.")
		case !there || s.Removed:
			end("", " was removed.")
		case !s.Approved:
			end("The approval of ", " was withdrawn, so it is not watched now.")
		case s.AdminPaused:
			end("", " was paused by an admin, so it is not watched now.")
		default:
			// A run that began after the one the alert is for ran to its end;
			// a silent run may have done so itself.
			ran := a.Memo.Began != nil && (s.Done.After(*a.Memo.Began) || a.Memo.Cause == causeSilent && s.Done.Equal(*a.Memo.Began))
			switch {
			case s.Failed != nil:
				var before *Memo
				if a.Memo.Cause == causeFailed && !ran {
					before = &a.Memo
				}
				w, m := failedAlert(a.About, title, *s.Failed, before)
				c.rewrite(a, w, m)
			case a.Memo.Cause == causeFailed && !ran:
				// The log may hold the run no longer, and nothing says that
				// one ran to its end since: the alert stands as it is.
			case s.Silent != nil && (!s.Silent.Unproven || a.Memo.Cause == causeSilent):
				w, m := silentAlert(a.About, title, *s.Silent)
				c.rewrite(a, w, m)
			case s.Pause != nil:
				w, m := pausedAlert(a.About, title, *s.Pause)
				c.rewrite(a, w, m)
			case ran:
				end("", " ran to its end.")
			default:
				end("", " goes on.")
			}
		}
	}
	if off {
		return c
	}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		s := all[name]
		if open[name] || s.Removed || !s.Approved || s.AdminPaused {
			continue
		}
		switch {
		case s.Failed != nil:
			w, m := failedAlert(name, s.Title, *s.Failed, nil)
			c.start(AutomationStopped, name, w, m)
		case s.Silent != nil && !s.Silent.Unproven:
			w, m := silentAlert(name, s.Title, *s.Silent)
			c.start(AutomationStopped, name, w, m)
		case s.Pause != nil:
			w, m := pausedAlert(name, s.Title, *s.Pause)
			c.start(AutomationStopped, name, w, m)
		}
	}
	return c
}

func stoppedTitle(title string) string { return fit(MaxTitle, "An automation stopped: ", title, "") }

// failedAlert are the words of an alert for failed runs; before is the memo of
// the alert that stands for the same trouble, whose first run stays.
func failedAlert(name, title string, f Failures, before *Memo) (words, Memo) {
	first, began, since, count := f.Run, f.Began.UTC(), f.Ended.UTC(), f.Count
	if before != nil && before.Run != "" && before.Began != nil && before.Since != nil {
		first, began, since, count = before.Run, *before.Began, *before.Since, max(count, before.Count)
	}
	reason := reasonWord(f.Reason)
	w := words{title: stoppedTitle(title), values: map[string]any{"automation": name, "title": title, "cause": causeFailed,
		"run": first, "runs": count, "reason": f.Reason, "startedAt": began}}
	if count > 1 {
		w.text = fit(MaxText, strconv.Itoa(count)+" runs of ", title,
			" failed since "+When(since)+", the last one: "+reason+". Open automations to see why.")
		w.values["since"] = since
	} else {
		w.text = fit(MaxText, "A run of ", title, " that started on "+When(began)+" failed: "+reason+". Open automations to see why.")
	}
	return w, Memo{Cause: causeFailed, Run: first, Began: &began, Since: &since, Count: count, Title: title}
}

// silentAlert are the words of an alert for a run that nobody writes: the run
// failed, as far as anyone can see, because the runner stopped.
func silentAlert(name, title string, r SilentRun) (words, Memo) {
	began := r.Began.UTC()
	w := words{title: stoppedTitle(title), values: map[string]any{"automation": name, "title": title, "cause": causeSilent,
		"run": r.Run, "reason": "runner-stopped", "startedAt": began},
		text: fit(MaxText, "A run of ", title, " that started on "+When(began)+" failed: "+reasonWord("runner-stopped")+
			". Open automations to see why.")}
	return w, Memo{Cause: causeSilent, Run: r.Run, Began: &began, Title: title}
}

// otherMost is how long the title of the automation that paused may be in a
// text, so that the paused one's stays readable.
const otherMost = 100

func pausedAlert(name, title string, p OtherPause) (words, Memo) {
	other := strings.TrimSpace(fit(otherMost, "", p.Title, ""))
	w := words{title: stoppedTitle(title), values: map[string]any{"automation": name, "title": title, "cause": causePaused,
		"other": p.Title, "pausedAt": p.At.UTC()},
		text: fit(MaxText, other+" paused ", title, " on "+When(p.At)+". Open automations to see it.")}
	return w, Memo{Cause: causePaused, Title: title}
}

// LinkOf is the page of the portal that explains an alert: for an automation's
// the run that failed first, or its page after a pause.
func LinkOf(kind string, values map[string]any) string {
	if kind != AutomationStopped {
		return Link(kind)
	}
	name, _ := values["automation"].(string)
	if name == "" {
		return "/portal/automations"
	}
	run, _ := values["run"].(string)
	if run == "" {
		return "/portal/automations/" + name
	}
	return "/portal/automations/" + name + "/runs/" + run
}

// WatchAutomations is the sixth of what is watched: on are the automations that
// are approved and go on.
func WatchAutomations(off bool, on int) Watched {
	w := Watched{Kind: AutomationStopped, When: "run: failed · pause: by an automation",
		Now: Now{State: NowAutomations, Values: map[string]any{"on": on}, Message: strconv.Itoa(on) + " are on"}}
	if on == 1 {
		w.Now.Message = "1 is on"
	}
	if off {
		w.Now = Now{State: NowAutomationsOff, Message: "not watched: automations are off"}
	}
	return w
}

// The states of now of the sixth.
const (
	NowAutomations    = "automations"
	NowAutomationsOff = "automations-off"
)
