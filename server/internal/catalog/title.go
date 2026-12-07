// Package catalog reads a library title at katalog-api, as the person who asks
// may see it: what an addon's section on a title's page is handed (chapter 19,
// 19.4.1). It has no identity of its own: every call carries the person's own
// token, so katalog-api leaves out a title the person may not see, as it does
// for the apps.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// callTimeout bounds one read: a section's read has its own bound after it.
const callTimeout = 3 * time.Second

// ErrNoTitle is a title the catalog doesn't answer to the person: there is
// none of that id, or the person may not see it, or it is no movie or series.
var ErrNoTitle = errors.New("no such title for this person")

// Title is a library title as a section is handed it: its kind, movie or
// series, and its identities outside the library (tmdb, imdb, tvdb), where
// the catalog has them.
type Title struct {
	ID   string
	Kind string
	IDs  map[string]string
}

// Client reads titles at katalog-api.
type Client struct {
	base string
	http *http.Client
}

// New is a client of katalog-api at base (its in-cluster address); nil where
// base is empty.
func New(base string) *Client {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return nil
	}
	return &Client{base: base, http: &http.Client{
		Timeout:       callTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Title reads the title id with the person's bearer (the Authorization header
// as they sent it). ErrNoTitle where katalog-api answers none, or one that is
// neither a movie nor a series.
func (c *Client) Title(ctx context.Context, bearer, id string) (*Title, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1/items/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", bearer)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("katalog-api did not answer: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNoTitle
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("katalog-api answered %d", resp.StatusCode)
	}
	var item struct {
		ID          string            `json:"id"`
		Type        string            `json:"type"`
		ExternalIDs map[string]string `json:"externalIds"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&item); err != nil {
		return nil, fmt.Errorf("katalog-api answered no title: %w", err)
	}
	if item.ID == "" || (item.Type != "movie" && item.Type != "series") {
		return nil, ErrNoTitle
	}
	out := &Title{ID: item.ID, Kind: item.Type, IDs: map[string]string{}}
	for _, source := range []string{"tmdb", "imdb", "tvdb"} {
		if v := strings.TrimSpace(item.ExternalIDs[source]); v != "" {
			out.IDs[source] = v
		}
	}
	return out, nil
}
