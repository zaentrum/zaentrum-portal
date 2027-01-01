package api

import (
	"encoding/json"
	"fmt"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// What a refusal of an automations route says in words, beside its code and its
// values: what a terminal prints, where the page writes its own. A code a page
// has a word for says that word (src/lib/automationsWords.ts, held by
// src/lib/automationsRefusals.test.ts), and any other says an attribute and its
// value or status in the terminal's own. No person's name stands in one, and
// nothing a cluster or a service said.

// The page's words of a flow's code that can't be read, and of a problem of a
// flow (words.fault and words.problem).
var (
	faultWords = map[string]string{
		"tab": "tab: not allowed", "open-quote": "quote: not closed", "text": "text: not readable", "number": "number: not readable",
		"quote": "quotes: missing", "not-taken": "notation: not allowed", "list": "list: not readable", "indent": "indent: not allowed",
		"key": "field: no name", "unknown-key": "field: unknown", "twice": "name: twice", "no-value": "value: missing",
		"one-value": "value: not a list", "name-first": "first field: id or name", "name": "name: not allowed", "reserved": "name: reserved",
		"position": "place: not readable", "version": "form: not allowed", "too-large": "flow: too large",
	}
	problemWords = map[string]string{
		"missing": "value: missing", "no-case": "case: missing", "form": "value: not allowed", "hidden-sign": "sign: hidden",
		"fixed": "value: not fixed", "range": "value: out of range", "several": "fields: more than one", "not-here": "field: not used",
		"name": "name: not allowed", "later": "value from: later step", "inside": "value from: loop", "no-item": "item: no loop",
		"no-such-input": "input: unknown", "no-setting": "parameter: unknown", "not-offered": "not offered", "not-open": "automations: not open",
		"not-a-read": "not a read", "no-point": "decision point: unknown", "no-outcome": "outcome: unknown",
		"no-automation": "automation: unknown", "goes-round": "automation: in a circle", "too-deep": "automation: over five deep",
		"no-step": "step: unknown", "level": "step: other frame", "other-service": "value for: other service", "secret": "value: secret",
		"model-text": "value from: model text", "lets-go": "lets go: model in the flow", "no-start": "start: missing",
		"no-steps": "steps: missing", "too-large": "flow: too large", "not-yet": "not available yet", "not-reached": "not reached",
		"short-limit": "limit: under first pause", "code": "code: not readable", "no-answer": "no answer",
	}
)

// codeWord is the word a list has for a code, the code itself where it has
// none.
func codeWord(list map[string]string, code string) string {
	if w, ok := list[code]; ok {
		return w
	}
	return code
}

// faultText is a fault as the page writes it: the line, then the word.
func faultText(f flow.Fault) string {
	return fmt.Sprintf("line %d: %s", f.Line, codeWord(faultWords, f.Code))
}

// refusalWords are the words of each code that says no more than itself.
var refusalWords = map[string]string{
	"answer-too-large":    "answer too large",
	"answered":            "question: answered",
	"automations-off":     "automations off",
	"body":                "request: not readable",
	"changed":             "run again: changed",
	"changed-meanwhile":   "question: outdated",
	"checksum":            "checksum: different",
	"cluster-failed":      "cluster: failed",
	"copy-asks":           "pause original: not said",
	"cut":                 "log: cleared",
	"definition":          "definition: not allowed",
	"enabled":             "automations: on or off",
	"goes-round":          "automation: in a circle",
	"key":                 "key: not allowed",
	"key-broken-off":      "call: broke off, outcome unknown",
	"key-running":         "call: running",
	"key-used":            "key: used with other inputs",
	"log-gone":            "log: cleared",
	"name":                "name: not allowed",
	"name-taken":          "name: taken",
	"no-answer":           "no answer",
	"no-automation":       "automation: unknown",
	"no-draft":            "draft: changed",
	"no-hand-start":       "start by hand: none",
	"no-input":            "input: none",
	"no-notice":           "notice: unknown",
	"no-parameter":        "parameter: unknown",
	"no-run":              "no such run",
	"no-start":            "start: missing",
	"no-step":             "step: unknown",
	"no-version":          "version: unknown",
	"not-approved":        "not approved",
	"not-asked":           "question: none",
	"not-copy":            "copied from: none",
	"not-declared":        "not declared",
	"not-failed":          "run: not failed",
	"not-own":             "from: not own",
	"not-run-by-operator": "automations: not run by the operator",
	"not-told":            "run again: changed",
	"not-waiting":         "question: outdated",
	"note":                "note: not allowed",
	"nul":                 "value: not allowed",
	"original-off":        "original: off",
	"over-limit":          "over its limit",
	"path":                "path: not allowed",
	"paused":              "paused",
	"person":              "data about a person: not confirmed",
	"problems":            "problems",
	"reason":              "reason: not allowed",
	"refused":             "refused",
	"removed":             "removed",
	"restored":            "restored",
	"resumed-before":      "pause original: asked at the first resume only",
	"run-again":           "run: run again already",
	"run-ended":           "run: ended",
	"runs-kept-days":      "runs kept: out of range",
	"selection-changed":   "selection changed",
	"settings-unknown":    "settings: unknown",
	"start-needed":        "start: missing",
	"step-needed":         "step: not named",
	"test-goes-on":        "test: running",
	"tests-full":          "tests: 3 running",
	"title":               "title: value: not allowed",
	"too-deep":            "automation: over five deep",
	"too-large":           "flow: too large",
	"twice":               "name: twice",
	"unavailable":         "server: not available",
	"value":               "value: not allowed",
	"value-missing":       "value: missing",
	"write-forbidden":     "change: not allowed",
	"write-refused":       "change: refused",
}

// questionOutdated is the page's word where the question of publishing or of
// approving is not the one that is answered now (words.approve.outdated).
const questionOutdated = "question: outdated"

// refusalSentence is a refusal in words: its code's, with those of its values
// that name no person.
func refusalSentence(code string, values map[string]any) string {
	said := codeWord(refusalWords, code)
	str := func(name string) string { s, _ := values[name].(string); return s }
	switch code {
	case "fault":
		line, _ := values["line"].(int)
		return faultText(flow.Fault{Line: line, Code: str("code")})
	case "problems":
		found, _ := values["problems"].([]flow.Found)
		if len(found) == 0 {
			return said
		}
		return fmt.Sprintf("problems: %d, line %d: %s", len(found), found[0].Line, codeWord(problemWords, found[0].Code))
	case "no-answer":
		if s := str("service"); s != "" {
			return "service: " + s + ", no answer"
		}
	case "value", "runs-kept-days":
		if values["least"] != nil && values["most"] != nil {
			allowed := fmt.Sprintf("allowed: %v to %v", values["least"], values["most"])
			if s := ofWhat(values, ""); s != "" {
				return s + ": " + allowed
			}
			return allowed
		}
	case "run-ended":
		if s := str("state"); s != "" {
			return said + ", " + s
		}
	// The page's word names the start itself.
	case "no-start", "start-needed":
		return said
	}
	if s := ofWhat(values, ""); s != "" {
		return s + ": " + said
	}
	return said
}

// ofWhat is the input, parameter, start or step a refusal is of, with what it
// is, else other.
func ofWhat(values map[string]any, other string) string {
	for _, name := range []string{"input", "parameter", "start", "step"} {
		if s, ok := values[name].(string); ok && s != "" {
			return name + " " + s
		}
	}
	return other
}

// MarshalJSON writes a refusal as its routes answer it: the code, its values,
// an empty object where it has none, and the same in words.
func (r automationRefusal) MarshalJSON() ([]byte, error) {
	values := r.Values
	if values == nil {
		values = map[string]any{}
	}
	word := r.word
	if word == "" {
		word = refusalSentence(r.Code, values)
	}
	return json.Marshal(struct {
		Code    string         `json:"error"`
		Values  map[string]any `json:"values"`
		Message string         `json:"message"`
	}{r.Code, values, word})
}
