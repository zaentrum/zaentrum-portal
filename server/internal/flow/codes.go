package flow

import (
	"regexp"
	"strings"
)

// Code is the code of one script step.
type Code struct {
	Path string // of the field, as a problem names it
	Code string
	// block: it is written with "|", so its lines are lines of the definition's.
	block bool
}

var blockRe = regexp.MustCompile(`^[ -]*code:[ \t]*\|`)

// Codes are the codes of a definition's scripts, those in frames too. src is what
// the definition was read from, with its lines: without it the codes stand on no
// line of their own.
func Codes(d Definition, lines Lines, src string) []Code {
	out := []Code{}
	raws := strings.Split(src, "\n")
	var walk func(steps any, path string)
	walk = func(steps any, path string) {
		for _, x := range items(steps) {
			s, _ := x.(M)
			at := path + "/" + seg(str(s["id"]))
			if code := str(s["code"]); s["kind"] == "script" && code != "" {
				c := Code{Path: at + "/code", Code: code}
				if n := lines[c.Path]; n > 0 && n <= len(raws) {
					c.block = blockRe.MatchString(raws[n-1])
				}
				out = append(out, c)
			}
			walk(s["steps"], at+"/steps")
			for _, b := range items(s["branches"]) {
				branch, _ := b.(M)
				walk(branch["steps"], at+"/branches/"+seg(str(branch["name"]))+"/steps")
			}
		}
	}
	walk(d["steps"], "steps")
	return out
}

// Unread is the problem of a code that its language can't read: at is the line of
// the code, 0 where that is nowhere, and details what the language says.
func (c Code) Unread(lines Lines, at int, details string) Found {
	line := lines.Near(c.Path)
	if c.block && at > 0 {
		line += at
	}
	return Found{Line: line, Step: stepOf(c.Path), Path: c.Path, Code: "code", At: at, Details: details}
}
