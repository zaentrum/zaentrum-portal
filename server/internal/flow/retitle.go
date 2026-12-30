package flow

import (
	"regexp"
	"slices"
	"strings"
)

// A line with its end, as it is written.
var endedRe = regexp.MustCompile(`[^\r\n]*(\r\n|\r|\n)|[^\r\n]+$`)

// Retitle is code with title as the value of its top-level title. No other sign
// of it changes; a title that isn't there is added behind the line of flow.
// Code with a fault is kept as it is.
func Retitle(code, title string) string {
	d, lines, err := Parse(code)
	if err != nil || d["title"] == title {
		return code
	}
	raws := endedRe.FindAllString(code, -1)
	if at, there := lines["title"]; there {
		body := strings.TrimRight(raws[at-1], "\r\n")
		end := raws[at-1][len(body):]
		bom := ""
		if rest, ok := strings.CutPrefix(body, "\ufeff"); ok && at == 1 {
			bom, body = "\ufeff", rest
		}
		l := split(body, at)
		_, value := keyOf(at, l.text)
		behind := body[l.indent+len(l.text):] // the remark, and the spaces before it
		// A text written with "|" goes with its lines; the empty ones behind it
		// stay.
		next := at
		if strings.HasPrefix(value, "|") {
			for i := at; i < len(raws); i++ {
				s := strings.TrimRight(raws[i], "\r\n")
				if tr(s) == "" {
					continue
				}
				if spaces(s) == 0 {
					break
				}
				next = i + 1
			}
		}
		raws[at-1] = bom + l.text[:len(l.text)-len(value)] + scalar(title) + behind + end
		raws = slices.Delete(raws, at, next)
	} else {
		at = lines["flow"]
		added := "title: " + scalar(title)
		if end := raws[at-1][len(strings.TrimRight(raws[at-1], "\r\n")):]; end != "" {
			added += end
		} else {
			raws[at-1] += "\n"
		}
		raws = slices.Insert(raws, at, added)
	}
	out := strings.Join(raws, "")
	// Where that would not read as meant, as with code at its size, it is kept.
	if now, _, err := Parse(out); err != nil || now["title"] != title {
		return code
	}
	return out
}
