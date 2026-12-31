package flow

import (
	"slices"
	"strings"
	"time"
)

// What the runner reads of a definition by the same rules the check holds it to:
// the values in a text, a duration, a time of day, and which service's data a
// value holds.

// Ref is a value in braces: what it begins with and the path behind.
type Ref struct {
	Head string
	Path []string
}

// Piece is a part of a text: words as they are, or a value where Ref is set.
type Piece struct {
	Text string
	Ref  *Ref
}

// Pieces are the parts of a text, with {{ and }} as the braces they stand for,
// and false where a brace stands alone. A value that stands alone is one piece.
func Pieces(s string) ([]Piece, bool) {
	out, words, at := []Piece{}, strings.Builder{}, 0
	flush := func() {
		if words.Len() > 0 {
			out = append(out, Piece{Text: words.String()})
			words.Reset()
		}
	}
	for _, m := range tokenRe.FindAllStringSubmatchIndex(s, -1) {
		words.WriteString(s[at:m[0]])
		at = m[1]
		switch {
		case m[2] >= 0:
			flush()
			r := Ref{Head: s[m[2]:m[3]]}
			if m[4] < m[5] {
				r.Path = strings.Split(s[m[4]+1:m[5]], ".")
			}
			out = append(out, Piece{Ref: &r})
		case m[1]-m[0] == 2:
			words.WriteByte(s[m[0]])
		default:
			return nil, false
		}
	}
	words.WriteString(s[at:])
	flush()
	return out, true
}

// longest is as long as a duration is taken for: a hundred years.
const longest = 36500 * 24 * time.Hour

// Duration is how long a duration of the form is, and false for what is none.
func Duration(v any) (time.Duration, bool) {
	s, ok := v.(string)
	if !ok || !durationRe.MatchString(s) {
		return 0, false
	}
	return time.Duration(min(int64(seconds(s)), int64(longest/time.Second))) * time.Second, true
}

// TimeOfDay is the hour and the minute of a time of the form.
func TimeOfDay(v any) (hour, minute int, ok bool) {
	s, ok := v.(string)
	if !ok || !timeRe.MatchString(s) {
		return 0, 0, false
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), int(s[3]-'0')*10 + int(s[4]-'0'), true
}

// Strays says that a value of the step holds data that stays with another
// service than the one of the step's command, or is an admin's name who answered
// (section Where a value comes from).
// commands are the flow's as they were approved: one that is not among them is
// held to as one that says nothing of its data. kept is what the run has from an
// older one.
func Strays(d Definition, commands map[string]Command, kept Kept, step string, value any) bool {
	g := newGraph(d)
	at, ok := g.at[step]
	if !ok {
		return true
	}
	known := g.known(commands)
	return strays(g.tracer(known, false).keeps(kept).value(value, at.each).from, known, str(at.step["command"]))
}

// StraysToCall is Strays for a script's call of command: what the script is
// handed and what its calls answer may be in every input of it.
func StraysToCall(d Definition, commands map[string]Command, kept Kept, step, command string) bool {
	g := newGraph(d)
	at, ok := g.at[step]
	if !ok || at.step["kind"] != "script" {
		return true
	}
	known := g.known(commands)
	t := g.tracer(known, false).keeps(kept)
	from := t.of(t.given(step)).from
	for _, call := range items(at.step["calls"]) {
		t.command(from, str(call))
	}
	return strays(from, known, command)
}

// known are the commands of the flow's steps, each as commands has it: one that
// is not among them says nothing of its data.
func (g *graph) known(commands map[string]Command) map[string]Command {
	known := map[string]Command{}
	for _, s := range g.at {
		for _, name := range append([]any{s.step["command"]}, items(s.step["calls"])...) {
			known[str(name)] = commands[str(name)]
		}
	}
	return known
}

// strays says that data among from may not go to the command.
func strays(from map[origin]bool, known map[string]Command, command string) bool {
	for from := range from {
		if from.person || from.stays && from.name != service(command) {
			return true
		}
		if from.stays {
			continue
		}
		data := known[from.name].Data
		if !from.fact && (data == nil || slices.Contains(data, "person")) && service(from.name) != service(command) {
			return true
		}
	}
	return false
}
