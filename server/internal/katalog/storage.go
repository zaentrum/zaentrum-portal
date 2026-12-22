package katalog

import (
	"context"
	"time"
)

// What the library takes (R.C21, spec/portal/operations.md, section Storage,
// The library): katalog-manager adds it up when it is asked, from what the
// catalog has recorded.

// storageTimeout bounds this one call. The catalog reads every recorded size
// for it, about 1.5 s at 50,000 titles, so it takes longer than the other
// calls may.
const storageTimeout = 20 * time.Second

// LibraryStorage is what the library takes: the three sums, how many movies
// and shows have a file or a package, how many files and packages have no size
// recorded and are in no sum, and a page of the largest titles.
type LibraryStorage struct {
	PackagesBytes  int64
	OriginalsBytes int64
	ExtrasBytes    int64
	Titles         int
	Unsized        int
	Largest        []StorageTitle
}

// StorageTitle is a movie or a show by what it takes.
type StorageTitle struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Type          string `json:"type"` // movie | series
	Year          *int   `json:"year"`
	PackageBytes  int64  `json:"packageBytes"`
	OriginalBytes int64  `json:"originalBytes"`
	TotalBytes    int64  `json:"totalBytes"`
	Unsized       int    `json:"unsized"`
}

const (
	storageSumFields   = `packagesBytes originalsBytes extrasBytes titles unsized`
	storageTitleFields = `largest(limit: $limit, offset: $offset) { id title type year packageBytes originalBytes totalBytes unsized }`
)

// LibraryStorage asks for a page of the largest titles, and with sums for the
// three sums and the counts too. The catalog adds those up only where one of
// them is asked, so a further page asks without.
func (c *Client) LibraryStorage(ctx context.Context, bearer string, limit, offset int, sums bool) (LibraryStorage, error) {
	fields := storageTitleFields
	if sums {
		fields = storageSumFields + " " + fields
	}
	// The sizes are GraphQL Floats, which may be written with an exponent: no
	// whole number of Go's decodes that.
	var data struct {
		LibraryStorage struct {
			PackagesBytes  float64 `json:"packagesBytes"`
			OriginalsBytes float64 `json:"originalsBytes"`
			ExtrasBytes    float64 `json:"extrasBytes"`
			Titles         int     `json:"titles"`
			Unsized        int     `json:"unsized"`
			Largest        []struct {
				ID            string  `json:"id"`
				Title         string  `json:"title"`
				Type          string  `json:"type"`
				Year          *int    `json:"year"`
				PackageBytes  float64 `json:"packageBytes"`
				OriginalBytes float64 `json:"originalBytes"`
				TotalBytes    float64 `json:"totalBytes"`
				Unsized       int     `json:"unsized"`
			} `json:"largest"`
		} `json:"libraryStorage"`
	}
	err := c.doWithin(ctx, storageTimeout, bearer,
		`query($limit: Int, $offset: Int) { libraryStorage { `+fields+` } }`,
		map[string]any{"limit": limit, "offset": offset}, &data)
	if err != nil {
		return LibraryStorage{}, err
	}
	s := data.LibraryStorage
	out := LibraryStorage{
		PackagesBytes: int64(s.PackagesBytes), OriginalsBytes: int64(s.OriginalsBytes), ExtrasBytes: int64(s.ExtrasBytes),
		Titles: s.Titles, Unsized: s.Unsized, Largest: make([]StorageTitle, 0, len(s.Largest)),
	}
	for _, t := range s.Largest {
		out.Largest = append(out.Largest, StorageTitle{ID: t.ID, Title: t.Title, Type: t.Type, Year: t.Year,
			PackageBytes: int64(t.PackageBytes), OriginalBytes: int64(t.OriginalBytes), TotalBytes: int64(t.TotalBytes), Unsized: t.Unsized})
	}
	return out, nil
}
