package runner

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The step tell (section Asking and telling): names with their values, for all
// admins, written with the step's entry, so once or not at all. The values are
// the run's, as the log has them: a secret is "set" there already.

// mostTold is how much of one value a notice keeps, in bytes.
const mostTold = 1 << 10

// Shown is one name of a notice with its value: null, with value-missing as its
// reason, where it isn't there. A value past mostTold is cut, to a text, and
// Size is how long it was.
type Shown struct {
	Name   string          `json:"name"`
	Value  json.RawMessage `json:"value"`
	Reason string          `json:"reason,omitempty"`
	Cut    bool            `json:"cut,omitempty"`
	Size   int64           `json:"size,omitempty"`
}

// shows reads what a step shows, by its names in order: what the step is given,
// as the log keeps it, and what the notice says of it. One that isn't there is
// said as such, and fails nothing: it is only shown.
func (v *values) shows(step flow.M) (given M, shown []Shown, err error) {
	show, _ := step["show"].(flow.M)
	names := make([]string, 0, len(show))
	for name := range show {
		names = append(names, name)
	}
	slices.Sort(names)
	given, shown = M{}, make([]Shown, 0, len(names))
	for _, name := range names {
		field, x := "show/"+name, show[name]
		var is any
		missing := false
		if list, ok := x.([]any); ok {
			all := make([]any, len(list))
			for i, y := range list {
				if all[i], err = v.value(field, y); err != nil {
					return nil, nil, err
				}
				missing = missing || all[i] == nil
			}
			is = all
		} else {
			if is, err = v.value(field, x); err != nil {
				return nil, nil, err
			}
			missing = is == nil
		}
		given[name] = is
		one := told(name, is)
		if missing {
			one.Reason = "value-missing"
		}
		shown = append(shown, one)
	}
	return given, shown, nil
}

// told is a name with its value, cut where it is long.
func told(name string, is any) Shown {
	text, isText := is.(string)
	if !isText {
		text = written(is)
	}
	if len(text) <= mostTold {
		return Shown{Name: name, Value: json.RawMessage(written(is))}
	}
	return Shown{Name: name, Value: json.RawMessage(written(strings.ToValidUTF8(text[:mostTold], ""))), Cut: true, Size: int64(len(text))}
}

// tells is what the step tells, as it is written with its entry.
func (r *Run) tells(step flow.M, path string, shown []Shown) *store.Told {
	title, _ := r.Flow.Def["title"].(string)
	name, _ := step["title"].(string)
	if name == "" {
		name, _ = step["id"].(string)
	}
	return &store.Told{Automation: r.Automation, Title: kept(title), Step: kept(name), Path: path, Shows: kept(written(shown))}
}
