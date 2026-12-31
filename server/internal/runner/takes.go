package runner

import (
	"encoding/json"
	"maps"
	"math"
	"slices"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// What a start takes (the table Every field, takes[]): a press gives it, and the
// step of another automation.

// TakeFault is why a start can't be given what it is given: a value it doesn't
// take, one that is needed and isn't there, one of another type, or one past its
// range.
type TakeFault struct {
	Why, Input string
	Take       flow.M // nil of one it doesn't take
}

const (
	TakeUnknown = "unknown"
	TakeMissing = "missing"
	TakeForm    = "form"
	TakeRange   = "range"
)

func (f *TakeFault) Error() string { return f.Why + ": " + f.Input }

// TakesOf are what a start takes, in their order.
func TakesOf(start flow.M) []flow.M {
	list, _ := start["takes"].([]any)
	out := []flow.M{}
	for _, x := range list {
		if take, ok := x.(flow.M); ok {
			out = append(out, take)
		}
	}
	return out
}

// Taken is what a start is given, by its takes: all of them, each with what was
// given or its default. A TakeFault says the first thing that is wrong, in the
// order of that type's words.
func Taken(start flow.M, given map[string]json.RawMessage) (map[string]any, error) {
	takes, order := map[string]flow.M{}, []string{}
	for _, take := range TakesOf(start) {
		name, _ := take["name"].(string)
		takes[name], order = take, append(order, name)
	}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		if takes[name] == nil {
			return nil, &TakeFault{TakeUnknown, name, nil}
		}
	}
	out, values := map[string]any{}, map[string]any{}
	for _, name := range order {
		raw, there := given[name]
		var v any
		if there && json.Unmarshal(raw, &v) != nil {
			// A number no parameter can be.
			return nil, &TakeFault{TakeForm, name, takes[name]}
		}
		if v == nil {
			def, has := takes[name]["default"]
			if !has {
				return nil, &TakeFault{TakeMissing, name, takes[name]}
			}
			out[name] = def
			continue
		}
		values[name] = v
	}
	for _, name := range order {
		if v, there := values[name]; there && flow.Setting(takes[name], v) == "form" {
			return nil, &TakeFault{TakeForm, name, takes[name]}
		}
	}
	for _, name := range order {
		v, there := values[name]
		if !there {
			continue
		}
		if !flow.MayBeSet(takes[name], v) {
			return nil, &TakeFault{TakeRange, name, takes[name]}
		}
		out[name] = v
		// A whole number is kept with all its digits, and one past those a
		// number is exact to is none.
		if n, ok := v.(float64); ok {
			if math.Abs(n) >= 1<<53 {
				return nil, &TakeFault{TakeRange, name, takes[name]}
			}
			out[name] = int64(n)
		}
	}
	return out, nil
}
