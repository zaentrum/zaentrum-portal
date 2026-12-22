package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// R.C18: `zae portal backups now --wait` says how the backup asked for ended,
// and where the time is up where it stood. A wait has one output for both, so
// these tests hold its parts to the answers of GET /backups: the two sentences
// of the end are said only of the read that answers the request asked for.

// printedOf is what zae prints of an output for a read, the values put in as
// they are written: the sentences whose when holds, and each table's columns.
// call is the answer of the command's own call, which a zae that knows
// {answer.<path>} in a wait's output puts into each when; nil is a zae that
// compares the text as it is written.
func printedOf(t *testing.T, o declaredOutput, call, read map[string]any) []string {
	t.Helper()
	value := func(path string) any {
		v, _ := pathIn(read, path)
		return v
	}
	among := func(path string, values []json.RawMessage) bool {
		return slices.ContainsFunc(values, func(raw json.RawMessage) bool {
			var want any
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatal(err)
			}
			if text, ok := want.(string); ok && call != nil && strings.HasPrefix(text, "{answer.") {
				want, _ = pathIn(call, strings.TrimSuffix(strings.TrimPrefix(text, "{answer."), "}"))
			}
			return jsonEqual(value(path), want)
		})
	}
	holds := func(w *declaredOutputWhen) bool {
		switch {
		case w == nil:
			return true
		case w.Set != nil:
			v := value(w.Path)
			return (v != nil && v != "" && v != false && v != 0.0) == *w.Set
		case len(w.Is) > 0:
			return among(w.Path, w.Is)
		case len(w.Not) > 0:
			return !among(w.Path, w.Not)
		}
		return true
	}
	var out []string
	var part func(o declaredOutput)
	part = func(o declaredOutput) {
		if !holds(o.When) {
			return
		}
		for _, l := range o.Lines {
			if holds(l.When) {
				out = append(out, sentencePlace.ReplaceAllStringFunc(l.Text, func(m string) string {
					return fmt.Sprint(value(sentencePlace.FindStringSubmatch(m)[1]))
				}))
			}
		}
		if len(o.Columns) > 0 {
			table := "table of " + o.Items + ":"
			for _, c := range o.Columns {
				table += " " + c.Heading
			}
			out = append(out, table)
		}
		for _, s := range o.Sections {
			part(s)
		}
	}
	part(o)
	return out
}

func waitOutputOf(t *testing.T, c Command) declaredOutput {
	t.Helper()
	var out declaredOutput
	if raw := waitOf(t, c).Output; len(raw) == 0 {
		t.Fatalf("%s: its wait declares no output", c.Name)
	} else if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	return out
}

// askedBackupNow is a platform whose last backup went as earlier says, asked
// for a backup now: the call's answer, and a read of GET /backups once the
// operator has done what then says, nil for a request it has not answered.
func askedBackupNow(t *testing.T, earlier, then func(p *backupParts)) (call, read map[string]any) {
	t.Helper()
	e := newOpEnv(t)
	e.putBackups(earlier)
	rec := e.do(http.MethodPost, "/api/portal/backups", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	call = e.decodeBody(rec)
	request, _ := call["request"].(string)
	if then != nil {
		e.putBackups(func(p *backupParts) {
			p.backup["request"] = request
			then(p)
		})
	}
	return call, e.decodeBody(e.do(http.MethodGet, "/api/portal/backups", nil))
}

func earlierFailure(p *backupParts) {
	p.backup["lastFailure"] = "2026-11-20T10:00:00Z"
	p.status["conditions"] = condition("Backup", "False", "Failed", "job failed: the claim was full; no backup has succeeded yet")
}

// The sentences of the end, of the chapter's section Words.
func saysAnEnd(printed []string) bool {
	return slices.ContainsFunc(printed, func(s string) bool {
		return strings.HasPrefix(s, "a backup was made: ") || strings.HasPrefix(s, "the backup failed: ")
	})
}

func TestRC18BackupsNowSaysHowTheBackupAskedForEnded(t *testing.T) {
	wait := waitOutputOf(t, declaredBackups(t)["backups now"])
	const made = "2026-11-21T03-00-00Z"

	t.Run("R.C18 an earlier good backup, then the time is up", func(t *testing.T) {
		call, read := askedBackupNow(t, nil, nil)
		printed := printedOf(t, wait, call, read)
		if saysAnEnd(printed) || !slices.ContainsFunc(printed, func(s string) bool { return strings.HasPrefix(s, "last backup: "+setOK+", ") }) {
			t.Errorf("where it stood, and no sentence of an end: %q", printed)
		}
	})
	t.Run("R.C18 an earlier failure, then the time is up", func(t *testing.T) {
		call, read := askedBackupNow(t, earlierFailure, nil)
		printed := printedOf(t, wait, call, read)
		if saysAnEnd(printed) || !slices.Contains(printed, "the last backup failed: the claim was full") {
			t.Errorf("where it stood, and no sentence of an end: %q", printed)
		}
	})
	t.Run("R.C18 the backup asked for was made", func(t *testing.T) {
		call, read := askedBackupNow(t, earlierFailure, func(p *backupParts) {
			p.backup["lastDump"] = made
			p.backup["sets"] = []any{map[string]any{"name": made, "bytes": 1200, "version": "v0.6.9", "whole": true, "own": true, "versionRule": "ok"}}
		})
		if printed, want := printedOf(t, wait, call, read), []string{"a backup was made: " + made + ", 1200"}; !slices.Equal(printed, want) {
			t.Errorf("printed %q, want %q", printed, want)
		}
	})
	t.Run("R.C18 the backup asked for failed", func(t *testing.T) {
		call, read := askedBackupNow(t, nil, func(p *backupParts) {
			p.backup["lastFailure"] = "2026-11-21T03:00:00Z"
			p.status["conditions"] = condition("Backup", "False", "Failed", "job failed: the claim is full; no backup has succeeded yet")
		})
		if printed, want := printedOf(t, wait, call, read), []string{"the backup failed: the claim is full"}; !slices.Equal(printed, want) {
			t.Errorf("printed %q, want %q", printed, want)
		}
	})
	// The request answered and the state another's: the wait ends with what
	// `backups` says of that state, and never silent.
	t.Run("R.C18 answered with the last good backup old", func(t *testing.T) {
		const at = "2020-01-01T00:00:00Z"
		call, read := askedBackupNow(t, nil, func(p *backupParts) { p.backup["lastSuccess"] = at })
		if printed, want := printedOf(t, wait, call, read), []string{"last backup: " + setOK + ", " + at + " ago"}; !slices.Equal(printed, want) {
			t.Errorf("printed %q, want %q", printed, want)
		}
	})
	t.Run("R.C18 answered with no good backup yet", func(t *testing.T) {
		call, read := askedBackupNow(t, nil, func(p *backupParts) { delete(p.backup, "lastSuccess") })
		if printed, want := printedOf(t, wait, call, read), []string{"no backup yet: the first runs on the schedule"}; !slices.Equal(printed, want) {
			t.Errorf("printed %q, want %q", printed, want)
		}
	})
	t.Run("R.C18 answered while another backup runs", func(t *testing.T) {
		call, read := askedBackupNow(t, nil, func(p *backupParts) { p.backup["running"] = "zaentrum-backup-2" })
		if printed, want := printedOf(t, wait, call, read), []string{"a backup runs"}; !slices.Equal(printed, want) {
			t.Errorf("printed %q, want %q", printed, want)
		}
	})
	t.Run("R.C18 answered as refused because backups are off", func(t *testing.T) {
		call, read := askedBackupNow(t, nil, func(p *backupParts) { p.spec["backup"] = map[string]any{"enabled": false} })
		if printed, want := printedOf(t, wait, call, read), []string{"backups are off"}; !slices.Equal(printed, want) {
			t.Errorf("printed %q, want %q", printed, want)
		}
	})
}

// Where the request is not answered, the wait prints what `backups` prints.
// A zae that compares {answer.request} as it is written prints that of every
// read, and neither sentence of an end.
func TestRC18BackupsNowStoodAsBackupsPrintsIt(t *testing.T) {
	declared := declaredBackups(t)
	wait, backups := waitOutputOf(t, declared["backups now"]), outputOf(t, declared["backups"])

	call, read := askedBackupNow(t, earlierFailure, nil)
	stood := printedOf(t, backups, call, read)
	if len(stood) < 3 {
		t.Fatalf("backups prints its sentences and its table: %q", stood)
	}
	if printed := printedOf(t, wait, call, read); !slices.Equal(printed, stood) {
		t.Errorf("where the time is up:\n%q\nwant what backups prints\n%q", printed, stood)
	}

	for name, then := range map[string]func(p *backupParts){
		"not answered": nil,
		"made":         func(p *backupParts) {},
		"failed":       earlierFailure,
	} {
		_, read := askedBackupNow(t, nil, then)
		if printed, want := printedOf(t, wait, nil, read), printedOf(t, backups, nil, read); !slices.Equal(printed, want) {
			t.Errorf("an older zae, %s:\n%q\nwant what backups prints\n%q", name, printed, want)
		}
	}
}

// The sentences of the end are the chapter's, and every path the wait's output
// reads is one GET /backups answers.
func TestRC18BackupsNowWaitSaysTheSpecificationsWords(t *testing.T) {
	wait := waitOutputOf(t, declaredBackups(t)["backups now"])
	_, read := askedBackupNow(t, earlierFailure, nil)
	var ends []string
	for _, s := range wait.Sections {
		if s.When.Path != "request" || len(s.When.Is) == 0 {
			continue
		}
		for _, l := range s.Lines {
			ends = append(ends, l.Text)
			for _, m := range sentencePlace.FindAllStringSubmatch(l.Text, -1) {
				if m[1] == "last.bytes" || m[1] == "last.name" || m[1] == "last.at" || m[1] == "failure.reason" {
					if _, ok := pathIn(read, strings.Split(m[1], ".")[0]); !ok {
						t.Errorf("GET /backups answers no %q: %v", m[1], read)
					}
					continue
				}
				t.Errorf("%q reads %q", l.Text, m[1])
			}
		}
	}
	want := []string{"a backup was made: {last.name}, {last.bytes|bytes}", "the backup failed: {failure.reason}", "a backup runs", "backups are off",
		"last backup: {last.name}, {last.at|age} ago", "no backup yet: the first runs on the schedule"}
	if !slices.Equal(ends, want) {
		t.Errorf("the sentences of the end:\n%q\nwant\n%q", ends, want)
	}
}
