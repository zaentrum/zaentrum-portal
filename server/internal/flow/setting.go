package flow

import (
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Setting says what is wrong with a value an admin sets for a parameter of a
// definition that is in order: "form" where it is none of the parameter's type,
// "range" where it is outside what the parameter takes, "" where it may be set.
// It is held to as the parameter's own default is. value is as JSON gives it.
func Setting(parameter M, value any) string {
	if value == nil {
		return "form"
	}
	p := maps.Clone(parameter)
	p["default"] = value
	c := &checker{}
	c.typed("", p)
	for _, x := range c.out {
		if x.Path == "/default" {
			return x.Code
		}
	}
	return ""
}

// MostText is how many characters the value of a text parameter has.
const MostText = 200

// MayBeSet says that a value is one the parameter takes.
func MayBeSet(parameter M, value any) bool {
	if s, ok := value.(string); ok && parameter["type"] == "text" && !OneLine(s, MostText) {
		return false
	}
	return Setting(parameter, value) == ""
}

// OneLine says that a text is one line of no more than n characters.
func OneLine(s string, n int) bool {
	return utf8.RuneCountInString(s) <= n && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}
