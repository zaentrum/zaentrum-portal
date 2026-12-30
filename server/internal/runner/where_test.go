package runner

import (
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

func TestWhereMeets(t *testing.T) {
	const body = `{"title":"a","year":2001,"big":10000000000000000001,"done":true,"none":null,"empty":"",
		"tags":["x","y"],"file":{"codec":"one","streams":[1,2],"deep":{"n":1.0}},"list":[{"a":1}]}`
	var read any
	if err := decodeInto(body, &read); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		where M
		want  bool
	}{
		{nil, true},
		{M{}, true},
		{M{"title": "a"}, true},
		{M{"title": "b"}, false},
		{M{"title": "A"}, false},
		{M{"year": 2001.0}, true},
		{M{"year": "2001"}, false},
		{M{"done": true}, true},
		{M{"done": "true"}, false},
		{M{"empty": ""}, true},
		{M{"none": nil}, false},
		{M{"none": "null"}, false},
		{M{"missing": ""}, false},
		{M{"title.more": "a"}, false},
		{M{"tags": "y"}, true},
		{M{"tags": "z"}, false},
		{M{"tags": []any{"z", "x"}}, true},
		{M{"title": []any{"z", "a"}}, true},
		{M{"title": []any{}}, false},
		{M{"file.codec": "one"}, true},
		{M{"file.codec": "one", "file.deep.n": 1.0}, true},
		{M{"file.codec": "one", "file.deep.n": 2.0}, false},
		{M{"file.streams": 2.0}, true},
		{M{"file": "one"}, false},
		{M{"list.a": 1.0}, false}, // a path goes through maps alone
		{M{"list": 1.0}, false},
	} {
		if got := meets(read, c.where); got != c.want {
			t.Errorf("%v meets: %v, want %v", c.where, got, c.want)
		}
	}
}

func TestBefore(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 600_000_000, time.UTC)
	for _, c := range []struct {
		occurred time.Time
		coarse   bool
		want     bool
	}{
		{at, false, false},
		{at.Add(-time.Microsecond), false, true},
		{at.Add(time.Microsecond), false, false},
		{at.Truncate(time.Second), true, false},
		{at.Truncate(time.Second), false, true},
		{at.Truncate(time.Second).Add(-time.Second), true, true},
	} {
		if got := before(store.StoredFact{Fact: store.Fact{Occurred: c.occurred, Coarse: c.coarse}}, at); got != c.want {
			t.Errorf("%s, coarse %v, before: %v, want %v", c.occurred, c.coarse, got, c.want)
		}
	}
}
