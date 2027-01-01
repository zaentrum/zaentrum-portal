package api

import (
	"regexp"
	"slices"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// Where a problem of a flow stands, in the page's words: the step or the start
// by its title, the field by its word and the problem by its word. It is what
// the page does (src/lib/automations.ts placeOf, src/lib/flowList.ts marksOf),
// and both are held to the cases in testdata/places.json.

var (
	// fieldWords are the words of a definition's fields (words.fieldOf), and
	// exitWords those of a step's exits (words.exit).
	fieldWords = map[string]string{
		"id": "id", "title": "title", "kind": "kind", "command": "command", "until-done": "until done", "value": "value",
		"cases": "cases", "name": "name", "in": "list", "at-once": "at once", "most": "most", "on-failure": "after a failure",
		"stop": "stop", "go-on": "go on", "gives": "keeps", "for": "after", "until": "time of day", "waits": "until", "fact": "fact",
		"where": "where", "show": "shows", "calls": "commands", "code": "code", "question": "question", "answer": "answer",
		"adapter": "adapter", "outcome": "outcome", "reason": "reason", "progress": "progress", "done": "done", "of": "of",
		"retry": "try again", "times": "times", "wait": "first pause", "longest": "longest pause", "limit": "limit",
		"first": "first step", "branches": "branches", "flow": "automation", "automations": "automations", "point": "decision point",
		"takes": "takes", "page": "page", "campaign": "campaign", "fills": "fills the library", "runs": "runs at once",
		"parameters": "parameters", "with": "inputs", "label": "label", "type": "type", "default": "default", "least": "least",
		"values": "values", "cron": "written form", "remark": "remark", "titles": "titles", "labels": "labels",
	}
	exitWords = map[string]string{"next": "next", "failed": "failed", "late": "late", "yes": "yes", "no": "no",
		"otherwise": "otherwise"}
	// What holds names that data gave: what stands under one is that name.
	namedFields = map[string]bool{"with": true, "show": true, "where": true, "titles": true, "labels": true, "takes": true,
		"answer": true}
)

func wrapped(name string) bool { return namedFields[name] || name == "cases" || name == "branches" }

func fieldWord(name string) (string, bool) {
	if w, ok := fieldWords[name]; ok {
		return w, true
	}
	w, ok := exitWords[name]
	return w, ok
}

// placeOf is the entry a path of a definition is in, and the field's words.
// labels are those of the parameters by their names.
func placeOf(path string, labels map[string]string) (of string, field []string) {
	unseg := strings.NewReplacer("~1", "/", "~0", "~")
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = unseg.Replace(p)
	}
	at := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	i := 0
	// Through the frames to the innermost step.
	for i+1 < len(parts) && (parts[i] == "steps" || parts[i] == "starts") {
		of = parts[i+1]
		i += 2
		if at(i) == "branches" && at(i+2) == "steps" {
			i += 2
		}
	}
	if i == 0 && parts[0] == "parameters" && len(parts) > 1 {
		of = parts[1]
		if label, ok := labels[parts[1]]; ok {
			of = label
		}
		i = 2
	}
	rest := parts[min(i, len(parts)):]
	field = []string{}
	data := false
	for _, name := range rest {
		// A name data gave is never translated, and nothing under it is taken
		// for a holder of names.
		word := name
		if w, ok := fieldWord(name); ok && !data {
			word = w
		}
		field = append(field, word)
		data = !data && wrapped(name)
	}
	// The name of an input says more than the word “inputs” before it, unless it
	// is the name of a field too: then it would be taken for that field.
	if n := len(rest); n > 1 && namedFields[rest[n-2]] && !(n > 2 && wrapped(rest[n-3])) {
		if _, known := fieldWord(rest[n-1]); !known {
			field = slices.Delete(field, n-2, n-1)
		}
	}
	return of, field
}

// stepTitles are the steps' titles of a definition by their ids, "" for one
// without.
func stepTitles(d flow.Definition) map[string]string {
	out := map[string]string{}
	var walk func(v any)
	walk = func(v any) {
		list, _ := v.([]any)
		for _, x := range list {
			s, _ := x.(flow.M)
			id, _ := s["id"].(string)
			out[id], _ = s["title"].(string)
			walk(s["steps"])
			branches, _ := s["branches"].([]any)
			for _, b := range branches {
				branch, _ := b.(flow.M)
				walk(branch["steps"])
			}
		}
	}
	walk(d["starts"])
	walk(d["steps"])
	return out
}

// A choice without a case has a word of its own.
var casesPath = regexp.MustCompile(`(^|/)steps/[^/]+/cases$`)

// problemWord is the page's word for a problem, by its code and where it
// stands.
func problemWord(code, path string) string {
	if code == "missing" && casesPath.MatchString(path) {
		code = "no-case"
	}
	return codeWord(problemWords, code)
}

// problemText is a row of the problems: the step, the field, the line of the
// code and the problem.
type problemText struct {
	Step    string `json:"step"`
	Field   string `json:"field"`
	Line    int    `json:"line"`
	Problem string `json:"problem"`
}

// draftText is what an import from a terminal prints of a draft.
type draftText struct {
	// Fault is the word of the code's fault, whose line stands beside it.
	Fault    string        `json:"fault,omitempty"`
	Problems []problemText `json:"problems,omitempty"`
}

func textOfDraft(d draftDoc) *draftText {
	out := &draftText{}
	if d.Fault != nil {
		out.Fault = codeWord(faultWords, d.Fault.Code)
	}
	titles := stepTitles(d.Definition)
	labels := map[string]string{}
	for name, p := range parameterDefs(d.Definition) {
		labels[name], _ = p["label"].(string)
	}
	for _, p := range d.Problems {
		of, field := placeOf(p.Path, labels)
		if strings.HasPrefix(p.Path, "steps/") || strings.HasPrefix(p.Path, "starts/") {
			if title := titles[of]; title != "" {
				of = title
			}
		}
		out.Problems = append(out.Problems, problemText{Step: visible(of), Field: visible(strings.Join(field, " ")),
			Line: p.Line, Problem: problemWord(p.Code, p.Path)})
	}
	return out
}
