package runner

import "github.com/zaentrum/zaentrum-portal/server/internal/flow"

// What runs (the sections Every field and The run log, R.C33). The check of a
// draft, the palette and the runner go by this one list.

// NotYet are the kinds of start and of step the check says not-yet of.
var NotYet = flow.NotYet{
	Starts: []string{"measured", "point", "flow", "failed"},
	Steps:  []string{"script", "flow", "model", "answer"},
}

// The starts that are a person's press and a schedule's time; a fact's is
// ByFact.
const (
	ByHand     = "hand"
	BySchedule = "schedule"
)

// Starts are a definition's starts of one kind, as they are written.
func Starts(d flow.Definition, kind string) []flow.M {
	list, _ := d["starts"].([]any)
	out := []flow.M{}
	for _, x := range list {
		if start, ok := x.(flow.M); ok && start["kind"] == kind {
			out = append(out, start)
		}
	}
	return out
}
