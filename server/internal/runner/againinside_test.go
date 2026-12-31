package runner

import (
	"fmt"
	"testing"
)

// R.C50: of the places a run again goes on at inside a frame, the first hundred
// are named and all of them counted.
func TestRunAgainNamesAHundredPlacesInsideAndCountsAll(t *testing.T) {
	frame := func(items int) *Line {
		later := []*Line{}
		for i := range items {
			later = append(later, &Line{Prefix: fmt.Sprintf("each:1[%d]/", i+1), Next: "copy", Visits: map[string]int{}})
		}
		return &Line{Cur: &Current{Step: "each", Path: "each:1", Frame: &Frame{Later: later}}}
	}
	for items, named := range map[int]int{0: 0, 7: 7, 100: 100, 130: 100} {
		a := &RunAgain{}
		a.goesInside(frame(items))
		if len(a.Inside) != named || a.InsideTotal != items {
			t.Errorf("of %d places: %d named and %d counted, not %d and %d", items, len(a.Inside), a.InsideTotal, named, items)
		}
		if named > 0 && a.Inside[named-1] != fmt.Sprintf("each:1[%d]/copy:1", named) {
			t.Errorf("of %d places the last named is %s", items, a.Inside[named-1])
		}
	}
}
