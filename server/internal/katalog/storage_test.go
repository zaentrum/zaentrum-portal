package katalog

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// R.C21: what the library takes, as the catalog adds it up.

func TestRC21LibraryStorageAsksTheSumsAndTheTitles(t *testing.T) {
	// A Float may come with an exponent.
	f := newFakeManager(t, func(string, map[string]any) (int, string) {
		return 200, `{"data":{"libraryStorage":{"packagesBytes":1.5e12,"originalsBytes":2000000000000,"extrasBytes":3000,
		  "titles":12,"unsized":2,"largest":[
		  {"id":"m1","title":"A","type":"movie","year":2001,"packageBytes":4.0e9,"originalBytes":5000000000,"totalBytes":9000000000,"unsized":0},
		  {"id":"s1","title":"B","type":"series","year":null,"packageBytes":1,"originalBytes":0,"totalBytes":1,"unsized":3}]}}}`
	})
	got, err := New(f.URL).LibraryStorage(context.Background(), "Bearer admin", 50, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.PackagesBytes != 1_500_000_000_000 || got.OriginalsBytes != 2_000_000_000_000 || got.ExtrasBytes != 3000 || got.Titles != 12 || got.Unsized != 2 {
		t.Errorf("sums = %+v", got)
	}
	if len(got.Largest) != 2 || got.Largest[0].TotalBytes != 9_000_000_000 || got.Largest[0].PackageBytes != 4_000_000_000 ||
		*got.Largest[0].Year != 2001 || got.Largest[1].Year != nil || got.Largest[1].Type != "series" || got.Largest[1].Unsized != 3 {
		t.Errorf("titles = %+v", got.Largest)
	}
	if f.bearers[0] != "Bearer admin" || f.vars[0]["limit"] != 50.0 || f.vars[0]["offset"] != 0.0 {
		t.Errorf("asked as %q with %v", f.bearers, f.vars)
	}
	// The library's unsized and each title's: two fields of one name.
	for _, part := range []string{
		"libraryStorage { packagesBytes originalsBytes extrasBytes titles unsized largest(limit: $limit, offset: $offset) {",
		"totalBytes unsized }",
	} {
		if !strings.Contains(f.queries[0], part) {
			t.Errorf("the query does not ask %q: %s", part, f.queries[0])
		}
	}
}

// The catalog adds the sums up only where one is asked, so a further page asks
// for none of them.
func TestRC21AFurtherPageAsksForTheTitlesAlone(t *testing.T) {
	f := newFakeManager(t, func(string, map[string]any) (int, string) {
		return 200, `{"data":{"libraryStorage":{"largest":[]}}}`
	})
	got, err := New(f.URL).LibraryStorage(context.Background(), "", 50, 100, false)
	if err != nil || got.Largest == nil || len(got.Largest) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, field := range []string{"packagesBytes", "originalsBytes", "extrasBytes", "titles"} {
		if strings.Contains(f.queries[0], field) {
			t.Errorf("a further page asks for %s: %s", field, f.queries[0])
		}
	}
	if f.vars[0]["offset"] != 100.0 {
		t.Errorf("vars = %v", f.vars[0])
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Adding up takes about 1.5 s at 50,000 titles, so this call may take longer
// than the others, and no other does.
func TestRC21LibraryStorageMayTakeLongerThanTheOtherCalls(t *testing.T) {
	c := New("http://catalog")
	var left []time.Duration
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		var d time.Duration
		if until, ok := r.Context().Deadline(); ok {
			d = time.Until(until)
		}
		left = append(left, d)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{}}`))}, nil
	})
	if _, err := c.LibraryStorage(context.Background(), "", 50, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TriggerScan(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if len(left) != 2 || left[0] <= 15*time.Second || left[0] > storageTimeout || left[1] <= 0 || left[1] > callTimeout {
		t.Errorf("the calls had %v, want about %v and %v", left, storageTimeout, callTimeout)
	}
	if c.http.Timeout != 0 && c.http.Timeout < storageTimeout {
		t.Errorf("the client gives up after %v", c.http.Timeout)
	}
}

// A catalog from before the query answers that it cannot: an error like any
// other, which the storage page says.
func TestRC21ACatalogWithoutTheQueryAnswersAnError(t *testing.T) {
	for _, status := range []int{200, 422} {
		f := newFakeManager(t, func(string, map[string]any) (int, string) {
			return status, `{"errors":[{"message":"Cannot query field \"libraryStorage\" on type \"Query\"."}],"data":null}`
		})
		if got, err := New(f.URL).LibraryStorage(context.Background(), "", 50, 0, true); err == nil {
			t.Errorf("%d: %+v, want an error", status, got)
		}
	}
}
