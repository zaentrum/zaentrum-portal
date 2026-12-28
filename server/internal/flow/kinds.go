package flow

import (
	"slices"
	"strings"
)

// Kinds are the kinds of start and of step a flow is written with, in the order
// of the table Every field, but those of not: what an installation that runs no
// kind of not offers.
func Kinds(not NotYet) (starts, steps []string) {
	of := func(typ string, without []string) []string {
		out := []string{}
		for _, f := range shape[typ] {
			if f.name != "kind" {
				continue
			}
			for _, kind := range strings.Split(strings.TrimPrefix(f.form, "word:"), "|") {
				if !slices.Contains(without, kind) {
					out = append(out, kind)
				}
			}
		}
		return out
	}
	return of("start", not.Starts), of("step", not.Steps)
}
