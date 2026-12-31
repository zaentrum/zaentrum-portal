package api

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// The texts a terminal prints where the page composes its own of several
// members: a column or a line of a declared command reads one member (the
// specification's “Automations from a terminal”). They stand under text,
// beside the members the page reads, in the page's words
// (src/lib/automationsWords.ts) and as the page writes them
// (src/lib/automations.ts).

// pageText is what the page shows, as texts.
type pageText struct {
	// Of a row of the list, and of one left out.
	From    string `json:"from,omitempty"`
	Version string `json:"version,omitempty"`
	State   string `json:"state,omitempty"`
	LastRun string `json:"lastRun,omitempty"`
	Why     string `json:"why,omitempty"`
	// Of a version: whether it is the one that runs.
	Runs string `json:"runs,omitempty"`
	// Of an automation's page.
	Starts     string          `json:"starts,omitempty"`
	PausedBy   string          `json:"pausedBy,omitempty"`
	CopiedFrom string          `json:"copiedFrom,omitempty"`
	Steps      string          `json:"steps,omitempty"`
	Points     string          `json:"points,omitempty"`
	Sends      string          `json:"sends,omitempty"`
	Commands   []commandText   `json:"commands,omitempty"`
	Parameters []parameterText `json:"parameters,omitempty"`
}

// commandText is a row of may do: the action, its service and whether it
// changes something.
type commandText struct {
	Action  string `json:"action"`
	Service string `json:"service"`
	Changes string `json:"changes"`
}

// parameterText is a parameter's line: its label, its value and its default.
type parameterText struct {
	Label   string `json:"label"`
	Value   string `json:"value"`
	Default string `json:"default"`
}

var (
	stateWords = map[string]string{"draft": "draft", "on": "on", "paused": "paused", "waiting": "waits for approval", "removed": "removed"}
	// The words of a run's state (words.run.state).
	runStateWords = map[string]string{"running": "running", "waiting": "waiting", "paused": "paused", "done": "done",
		"stopped": "stopped", "failed": "failed", "kept": "kept"}
	startWords = map[string]string{"fact": "a fact", "schedule": "schedule", "point": "decision point", "measured": "each measuring",
		"hand": "by hand", "flow": "an automation", "failed": "a failed run"}
	kindWords = map[string]string{"title": "title facts", "file": "file facts", "log": "step log", "person": "data about a person"}
	// Why one that ships was left out, where the reason is no fault of its
	// code and no problem of its flow (words.leftOut).
	leftOutWords = map[string]string{"name": "name: not allowed", "twice": "name: twice", "path": "path: not allowed",
		"unreadable": "file: not readable", "unread": "code: not read", "checksum": "checksum: different", "too-large": "flow: too large"}
	unitWords = map[string]string{"s": "seconds", "m": "minutes", "h": "hours", "d": "days"}
	weekdays  = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
)

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// parted joins what stands beside each other in one text.
func parted(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// unseen says that c can't be seen, or turns the direction of what follows:
// control and format characters, line and paragraph separators, and every
// space but the plain one. The line break is left.
func unseen(c rune) bool {
	return c != ' ' && c != '\n' && unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Zs)
}

// visible writes what can't be seen as its number.
func visible(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case !unseen(c):
			b.WriteRune(c)
		case c > 0xffff:
			fmt.Fprintf(&b, `\u{%x}`, c)
		default:
			fmt.Fprintf(&b, `\u%04x`, c)
		}
	}
	return b.String()
}

// valueText is a value of a definition as the page writes it, on one line: a
// list's entries stand one after another.
func valueText(v any) string {
	compact := func(x any) string {
		b, _ := json.Marshal(x) // a value of a definition
		return string(b)
	}
	switch x := v.(type) {
	case string:
		if x == "" {
			return `""`
		}
		return visible(x)
	case bool:
		return yesNo(x)
	case nil:
		return "null"
	case []any:
		if len(x) == 0 {
			return "none"
		}
		parts := make([]string, len(x))
		for i, e := range x {
			if m, ok := e.(map[string]any); ok {
				parts[i] = visible(compact(m))
				continue
			}
			parts[i] = valueText(e)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		if len(x) == 0 {
			return "none"
		}
		return visible(compact(x))
	}
	return visible(fmt.Sprint(v))
}

var durationForm = regexp.MustCompile(`^(\d+)([smhd])$`)

// parameterValue is a parameter's value by its type.
func parameterValue(kind string, v any) string {
	switch kind {
	case "percent":
		return valueText(v) + " %"
	case "duration":
		if m := durationForm.FindStringSubmatch(fmt.Sprint(v)); m != nil {
			return m[1] + " " + unitWords[m[2]]
		}
	}
	return valueText(v)
}

var scheduleForm = regexp.MustCompile(`^(\d{1,2}) (\d{1,2}) (\*|\d{1,2}) \* (\*|[0-6])$`)

// scheduleText is a schedule in words where it runs every day, week or month at
// one time, else its written form.
func scheduleText(cron string) string {
	m := scheduleForm.FindStringSubmatch(cron)
	if m == nil {
		return cron
	}
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }
	minute, hour, day, weekday := m[1], m[2], m[3], m[4]
	at := fmt.Sprintf("%02d:%02d", number(hour), number(minute))
	switch {
	case day == "*" && weekday == "*":
		return "every day, " + at
	case day == "*":
		return weekdays[number(weekday)] + ", " + at
	case weekday == "*":
		return fmt.Sprintf("day %d of the month, %s", number(day), at)
	}
	return cron
}

// startsText are a definition's starts, each as the page lists it: what it is
// held to, or its kind where it is held to nothing.
func startsText(d flow.Definition) string {
	list, _ := d["starts"].([]any)
	var out []string
	for _, x := range list {
		s, _ := x.(flow.M)
		str := func(name string) string { v, _ := s[name].(string); return v }
		held := ""
		switch str("kind") {
		case "schedule":
			held = scheduleText(str("cron"))
		case "point":
			held = str("point")
		case "failed":
			of, _ := s["of"].([]any)
			names := make([]string, len(of))
			for i, n := range of {
				names[i] = fmt.Sprint(n)
			}
			held = strings.Join(names, ", ")
		case "fact":
			parts := []string{str("fact")}
			where, _ := s["where"].(flow.M)
			for _, name := range sortedKeys(where) {
				parts = append(parts, name+": "+valueText(where[name]))
			}
			held = strings.Join(parts, ", ")
		}
		if held == "" {
			held = codeWord(startWords, str("kind"))
		}
		out = append(out, visible(held))
	}
	return strings.Join(out, "; ")
}

// agoText is how long ago a time was, or how long until then, in its largest
// whole unit, days from two days on.
func agoText(at, now time.Time) string {
	d := at.Sub(now)
	size := d.Abs()
	unit, of := "day", 24*time.Hour
	switch {
	case size < time.Minute:
		unit, of = "second", time.Second
	case size < time.Hour:
		unit, of = "minute", time.Minute
	case size < 48*time.Hour:
		unit, of = "hour", time.Hour
	}
	n := int64(size / of)
	if n != 1 {
		unit += "s"
	}
	if d > 0 {
		return fmt.Sprintf("in %d %s", n, unit)
	}
	return fmt.Sprintf("%d %s ago", n, unit)
}

func fromText(from, title string) string {
	switch {
	case from == "platform" || from == "own":
		return from
	case title != "":
		return title
	}
	return from
}

// pausedByText are those who paused it: an admin and a restore by what they
// are, never by name, and an automation by its full name.
func pausedByText(by []pauseView) string {
	out := make([]string, 0, len(by))
	for _, p := range by {
		who := p.By
		if p.By == "automation" {
			who = p.Name
		}
		out = append(out, who)
	}
	return strings.Join(out, ", ")
}

// rowText are a row's texts, once its last run is known.
func rowText(row automationRow, now time.Time) *pageText {
	out := &pageText{From: fromText(row.From, row.FromTitle), Version: "—", State: codeWord(stateWords, row.State), LastRun: "—"}
	if row.Version != nil {
		out.Version = strconv.Itoa(*row.Version)
	}
	newer, draft := "", ""
	if row.Newer != nil {
		newer = "new " + strconv.Itoa(*row.Newer)
	}
	if row.Draft && row.Version != nil {
		draft = "draft"
	}
	out.Version = parted(out.Version, newer, draft)
	fault := ""
	if row.Fault != nil {
		fault = faultText(*row.Fault)
	}
	by := ""
	if len(row.PausedBy) > 0 {
		by = "paused by " + pausedByText(row.PausedBy)
	}
	out.State = parted(out.State, fault, by)
	if row.LastRun != nil {
		state := codeWord(runStateWords, row.LastRun.State)
		if began, err := time.Parse(time.RFC3339, row.LastRun.Began); err == nil {
			state = parted(state, agoText(began, now))
		}
		out.LastRun = state
	}
	return out
}

// leftOutText is why one was left out, each reason with its line where it has
// one.
func leftOutText(why json.RawMessage) string {
	var w struct {
		Code     string       `json:"code"`
		Fault    string       `json:"fault"`
		Line     int          `json:"line"`
		Problems []flow.Found `json:"problems"`
	}
	if json.Unmarshal(why, &w) != nil {
		return ""
	}
	switch w.Code {
	case "fault":
		return faultText(flow.Fault{Line: w.Line, Code: w.Fault})
	case "problems":
		out := make([]string, len(w.Problems))
		for i, p := range w.Problems {
			out[i] = fmt.Sprintf("line %d: %s", p.Line, codeWord(problemWords, p.Code))
		}
		return strings.Join(out, "; ")
	}
	if s, ok := leftOutWords[w.Code]; ok {
		return s
	}
	return codeWord(faultWords, w.Code)
}

// docText are the texts of an automation's page, beside those of its row.
func docText(doc automationDoc, now time.Time) *pageText {
	out := rowText(doc.automationRow, now)
	out.State = codeWord(stateWords, doc.State)
	if doc.Fault != nil {
		out.State = parted(out.State, faultText(*doc.Fault))
	}
	out.PausedBy = pausedByText(doc.PausedBy)
	if c := doc.CopiedFrom; c != nil {
		of := c.Name
		if c.Title != "" {
			of = c.Title + " (" + c.Name + ")"
		}
		out.CopiedFrom = fmt.Sprintf("%s, version %d", of, c.Version)
	}
	if doc.Definition != nil {
		out.Starts = startsText(doc.Definition)
		out.Steps = strconv.Itoa(flow.StepCount(doc.Definition))
	}
	if may := doc.MayDo; may != nil {
		for _, c := range may.Commands {
			action := strings.TrimPrefix(c.Name, c.Service+" ")
			if !c.Offered {
				action = parted(action, problemWords["not-offered"])
			}
			service := c.Service
			if service == doc.From && doc.FromTitle != "" {
				service = doc.FromTitle
			}
			out.Commands = append(out.Commands, commandText{Action: action, Service: service, Changes: yesNo(c.Changes)})
		}
		out.Points = strings.Join(may.Points, ", ")
		sends := make([]string, len(may.Sends))
		for i, k := range may.Sends {
			sends[i] = codeWord(kindWords, k)
		}
		out.Sends = strings.Join(sends, ", ")
		if out.Sends == "" {
			out.Sends = "none"
		}
	}
	for _, p := range doc.Parameters {
		kind, _ := p["type"].(string)
		label, _ := p["label"].(string)
		if label == "" {
			label, _ = p["name"].(string)
		}
		out.Parameters = append(out.Parameters, parameterText{Label: visible(label),
			Value: parameterValue(kind, p["value"]), Default: parameterValue(kind, p["default"])})
	}
	return out
}

// shows is one value a tell or a question shows (runner.Shown) as a text.
func showsValue(v runner.Shown) string {
	var x any
	d := json.NewDecoder(strings.NewReader(string(v.Value)))
	d.UseNumber()
	if len(v.Value) == 0 || d.Decode(&x) != nil || x == nil {
		return "—"
	}
	flat := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")
	var out string
	switch y := x.(type) {
	case string:
		out = valueText(flat.Replace(y))
	default:
		out = flat.Replace(valueText(y))
	}
	if v.Cut {
		out = parted(out, "cut")
	}
	return out
}

// mostShownLine is how many letters of what is shown stand on its line: the
// whole values are beside it, and a line repeats none of a long one.
const mostShownLine = 240

// showsLine is what a notice or a question shows, on one line: each name with
// its value.
func showsLine(raw json.RawMessage) string {
	var list []runner.Shown
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	out := make([]string, len(list))
	for i, v := range list {
		said := showsValue(v)
		if v.Reason == "value-missing" {
			said = parted(said, "value missing")
		}
		out[i] = visible(v.Name) + ": " + said
	}
	line := []rune(strings.Join(out, "; "))
	if len(line) <= mostShownLine {
		return string(line)
	}
	return parted(string(line[:mostShownLine])+"…", "cut")
}
