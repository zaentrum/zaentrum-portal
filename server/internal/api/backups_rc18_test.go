package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// R.C18: the commands portal-api declares of the backups (spec/portal/
// operations.md, The backups' interface). zae shows their answers as the
// descriptor says, so these tests hold what it says to what the routes answer.

type declaredOutputWhen struct {
	Path string            `json:"path"`
	Is   []json.RawMessage `json:"is"`
	Not  []json.RawMessage `json:"not"`
	Set  *bool             `json:"set"`
}

type declaredOutput struct {
	When    *declaredOutputWhen `json:"when"`
	Items   string              `json:"items"`
	Columns []struct {
		Heading, Path, Format string
		Values                map[string]string
	} `json:"columns"`
	Lines []struct {
		Text   string                       `json:"text"`
		When   *declaredOutputWhen          `json:"when"`
		Values map[string]map[string]string `json:"values"`
	} `json:"lines"`
	Sections []declaredOutput `json:"sections"`
}

type waited struct {
	Read   struct{ Path string }
	Until  struct{ Path, Is string }
	Failed *struct {
		Path string
		Is   []string
	}
	As     string
	Limit  string
	Output json.RawMessage
}

func declaredBackups(t *testing.T) map[string]Command {
	t.Helper()
	out := map[string]Command{}
	for _, c := range ownDescriptor().Commands {
		if strings.HasPrefix(c.Path, "/backups") {
			out[c.Name] = c
		}
	}
	return out
}

func outputOf(t *testing.T, c Command) declaredOutput {
	t.Helper()
	var out declaredOutput
	if err := json.Unmarshal(c.Output, &out); err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	return out
}

func waitOf(t *testing.T, c Command) waited {
	t.Helper()
	var w waited
	if err := json.Unmarshal(c.Wait, &w); err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	return w
}

// pathIn is the value at a path of an answer, and whether the answer has it.
func pathIn(v any, path string) (any, bool) {
	for _, name := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[name]; !ok {
			return nil, false
		}
	}
	return v, true
}

var sentencePlace = regexp.MustCompile(`\{([^{}|]+)(?:\|[^{}]*)?\}`)

func TestRC18PortalDeclaresTheBackupCommands(t *testing.T) {
	declared := declaredBackups(t)
	if len(declared) != 4 {
		t.Errorf("four commands of the backups and no restore, which zae compiles in: %v", declared)
	}
	for _, want := range []struct {
		name, method, path string
		asks, waits        bool
	}{
		{"backups", "GET", "/backups", false, false},
		{"backups look", "POST", "/backups/look", false, true},
		{"backups now", "POST", "/backups", false, true},
		{"backups set", "PATCH", "/backups", true, false},
	} {
		c, ok := declared[want.name]
		if !ok || c.Method != want.method || c.Path != want.path || c.Role != "admin" ||
			(len(c.Confirm) > 0) != want.asks || (len(c.Wait) > 0) != want.waits {
			t.Errorf("portal-api declares %q as %s %s for admins, asking %v, with a wait %v: %+v",
				want.name, want.method, want.path, want.asks, want.waits, c)
		}
	}

	var inputs []string
	for _, p := range declared["backups set"].Params {
		inputs = append(inputs, flagName(p.Name)+" "+p.Type)
		if p.Required || p.Positional || p.Secret || len(p.Default) > 0 {
			t.Errorf("a setting not given is kept, so none is required or filled: %+v", p)
		}
	}
	if want := []string{"enabled bool", "schedule string", "keep int", "claim string"}; !slices.Equal(inputs, want) {
		t.Errorf("backups set takes %v, want %v", inputs, want)
	}

	look := waitOf(t, declared["backups look"])
	if look.Read.Path != "/backups" || look.Until.Path != "claim.request" || look.Until.Is != "{answer.request}" ||
		look.Failed != nil || look.As != "backups" || look.Limit != "2m" || look.Output != nil {
		t.Errorf("look waits 2 minutes for claim.request and prints what backups prints: %+v", look)
	}
	now := waitOf(t, declared["backups now"])
	if now.Read.Path != "/backups" || now.Until.Path != "request" || now.Until.Is != "{answer.request}" ||
		now.Failed == nil || now.Failed.Path != "state" || !slices.Equal(now.Failed.Is, []string{"failed"}) ||
		now.As != "" || now.Limit != "" || len(now.Output) == 0 {
		t.Errorf("now waits to the backup's end for request, and fails where state is failed: %+v", now)
	}
}

// The words are the chapter's (section Words of the CLI).
func TestRC18TheBackupCommandsSayTheSpecificationsWords(t *testing.T) {
	declared := declaredBackups(t)
	var said []string
	var headings []string
	words := map[string]map[string]string{}
	var walk func(o declaredOutput)
	walk = func(o declaredOutput) {
		for _, l := range o.Lines {
			said = append(said, l.Text)
			for path, v := range l.Values {
				words[path] = v
			}
		}
		for _, c := range o.Columns {
			headings = append(headings, c.Heading)
			if c.Values != nil {
				words[c.Path] = c.Values
			}
		}
		for _, s := range o.Sections {
			walk(s)
		}
	}
	for _, name := range []string{"backups", "backups look", "backups now", "backups set"} {
		walk(outputOf(t, declared[name]))
	}
	want := []string{
		"This platform is not run by the operator, so its backups cannot be read from here.",
		"The databases run outside the platform. Back them up where they run.",
		"backups of {platform} · {scheduleText} · the newest {retention} kept · claim {claim.name}, {claim.freeBytes|bytes} free",
		"backups of {platform} · {scheduleText} · the newest {retention} kept · claim {claim.name}",
		"a backup runs",
		"the last backup failed: {failure.reason}",
		"backups are off",
		"last backup: {last.name}, {last.at|age} ago",
		"no backup yet: the first runs on the schedule",
		"next backup: {nextRun|date}",
		"time zone refused: {timeZoneRefused}",
		"waiting schedule: {waitingScheduleText}",
		"the backups' claim is being read",
		"a backup was asked for",
		"backups: {enabled} · {schedule} · the newest {retention} kept · claim {claimName}",
	}
	if !slices.Equal(said, want) {
		t.Errorf("the sentences:\n%q\nwant\n%q", said, want)
	}
	if want := []string{"name", "made", "size", "version", "state", "restore"}; !slices.Equal(headings, want) {
		t.Errorf("the columns %v, want %v", headings, want)
	}
	wantWords := map[string]map[string]string{
		"version":    {"": "version unknown"},
		"whole":      {"true": "whole", "false": "incomplete"},
		"restorable": {"not-comparable": "not comparable"},
		"enabled":    {"true": "on", "false": "off"},
		"claimName":  {"": "the platform's own"},
	}
	if !jsonEqual(words, wantWords) {
		t.Errorf("the words of the values %v, want %v", words, wantWords)
	}
}

// Every path `backups` prints or decides by is one GET /backups answers.
func TestRC18BackupsReadsWhatTheRouteAnswers(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(func(p *backupParts) {
		p.backup["lastFailure"] = "2026-11-20T10:00:00Z"
		p.status["conditions"] = condition("Backup", "False", "Failed", "job failed: the claim is full; no backup has succeeded yet")
	})
	answer := e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
	row, _ := answer["backups"].([]any)[0].(map[string]any)

	has := func(v map[string]any, path string) {
		t.Helper()
		if _, ok := pathIn(v, path); !ok {
			t.Errorf("GET /backups answers no %q: %v", path, v)
		}
	}
	for _, s := range outputOf(t, declaredBackups(t)["backups"]).Sections {
		if s.When.Path == "reason" {
			// Said only where there is nothing to say of backups.
			continue
		}
		has(answer, s.When.Path)
		for _, l := range s.Lines {
			for _, m := range sentencePlace.FindAllStringSubmatch(l.Text, -1) {
				has(answer, m[1])
			}
			if l.When != nil {
				has(answer, l.When.Path)
			}
		}
		has(answer, s.Items)
		for _, c := range s.Columns {
			has(row, c.Path)
		}
	}

	e = newOpEnv(t)
	gone := e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
	has(gone, "available")
	has(gone, "reason")
	if gone["reason"] != "no-operator" {
		t.Errorf("without a resource: %v", gone)
	}
}

// The body `backups set` declares is one PATCH takes, and its sentence reads
// PATCH's answer.
func TestRC18BackupsSetSendsWhatPatchTakes(t *testing.T) {
	e := newOpEnv(t)
	e.putBackups(nil)
	c := declaredBackups(t)["backups set"]
	var body map[string]string
	if err := json.Unmarshal(c.Body, &body); err != nil {
		t.Fatal(err)
	}
	given := map[string]any{"{enabled}": false, "{schedule}": "0 3 * * *", "{keep}": 3, "{claim}": "elsewhere"}
	sent := map[string]any{}
	for key, place := range body {
		if _, ok := given[place]; !ok {
			t.Fatalf("%s: %q is no input", key, place)
		}
		sent[key] = given[place]
	}
	rec := e.do(http.MethodPatch, "/api/portal/backups", sent)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH %v = %d %s", sent, rec.Code, rec.Body)
	}
	got := e.decodeBody(rec)
	want := map[string]any{"enabled": false, "schedule": "0 3 * * *", "retention": 3, "claimName": "elsewhere"}
	if !jsonEqual(got, want) {
		t.Errorf("PATCH answered %v, want %v", got, want)
	}
	for _, m := range sentencePlace.FindAllStringSubmatch(outputOf(t, c).Lines[0].Text, -1) {
		if _, ok := got[m[1]]; !ok {
			t.Errorf("PATCH answers no %q", m[1])
		}
	}
}

// Each wait ends on the read where the operator has answered what the call
// asked for, and not before; `backups now` fails where that backup did.
func TestRC18TheWaitsEndOnTheOperatorsAnswer(t *testing.T) {
	declared := declaredBackups(t)
	for name, c := range map[string]struct {
		path     string
		answered func(p *backupParts, request string)
	}{
		"backups look": {"/api/portal/backups/look", func(p *backupParts, request string) { p.storage["request"] = request }},
		"backups now": {"/api/portal/backups", func(p *backupParts, request string) {
			p.backup["request"] = request
			p.backup["lastFailure"] = "2026-11-20T10:00:00Z"
			p.status["conditions"] = condition("Backup", "False", "Failed", "job failed: the claim is full; no backup has succeeded yet")
		}},
	} {
		t.Run("R.C18 "+name, func(t *testing.T) {
			e := newOpEnv(t)
			e.putBackups(nil)
			rec := e.do(http.MethodPost, c.path, nil)
			request, _ := e.decodeBody(rec)["request"].(string)
			if rec.Code != http.StatusAccepted || request == "" {
				t.Fatalf("POST = %d %s", rec.Code, rec.Body)
			}
			wait := waitOf(t, declared[name])
			read := func() map[string]any {
				return e.decodeBody(e.do(http.MethodGet, "/api/portal"+wait.Read.Path, nil))
			}
			if v, ok := pathIn(read(), wait.Until.Path); !ok || v == request {
				t.Errorf("before the answer, %s = %v", wait.Until.Path, v)
			}
			e.putBackups(func(p *backupParts) { c.answered(p, request) })
			after := read()
			if v, _ := pathIn(after, wait.Until.Path); v != request {
				t.Errorf("after the answer, %s = %v, want %s", wait.Until.Path, v, request)
			}
			if wait.Failed != nil {
				if v, _ := pathIn(after, wait.Failed.Path); v != wait.Failed.Is[0] {
					t.Errorf("a backup that failed: %s = %v", wait.Failed.Path, v)
				}
			}
		})
	}
}
