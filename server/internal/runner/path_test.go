package runner

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// An entry that has a path begins with it: the pages of a run and the index of
// migration 030 read it there, and no member may be written before it. Start
// and By stand before it, and are of the start and the end alone, which have
// none. TestTheLogSaysTheStateOfFrames holds every entry of its logs to it.
func TestAnEntryBeginsWithItsPath(t *testing.T) {
	var fill func(v reflect.Value)
	fill = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.String:
			v.SetString("x")
		case reflect.Int, reflect.Int64:
			v.SetInt(1)
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.Struct:
			if v.Type() == reflect.TypeFor[time.Time]() {
				v.Set(reflect.ValueOf(time.Unix(1, 0)))
				return
			}
			for i := range v.NumField() {
				if v.Field(i).CanSet() {
					fill(v.Field(i))
				}
			}
		case reflect.Slice:
			if v.Type() == reflect.TypeFor[json.RawMessage]() {
				v.Set(reflect.ValueOf(json.RawMessage(`{"path":"other"}`)))
			}
		}
	}
	var e Entry
	all := reflect.ValueOf(&e).Elem()
	for i := range all.NumField() {
		if name := all.Type().Field(i).Name; name != "Start" && name != "By" {
			fill(all.Field(i))
		}
	}
	e.Path = "batch:1[17]/encode:1"
	if got := e.stored().Entry; !strings.HasPrefix(got, `{"path":"batch:1[17]/encode:1",`) {
		t.Errorf("an entry with every member begins %s", got)
	}
}
