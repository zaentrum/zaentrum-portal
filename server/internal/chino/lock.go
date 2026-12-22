package chino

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

// ─── the account lock (P.C14) ────────────────────────────────────────────────
//
// An account's code is chino-api's: it keeps the code as a salted hash by the
// account's id and checks it (P.C13). What an admin may do of it is two
// calls of chino-api's admin routes, made with the admin's own bearer, which
// chino-api checks for the admin role: whether a code is set and since when,
// and clearing it. Neither carries a code, and neither answers one. They
// need no account deletion token: a code is not a person's data, and these
// calls delete nothing but it.

// ErrNoLock: chino-api answered 404 on its lock route, as a chino-api from
// before the account lock does: it keeps no codes. What stands at a wrong
// address answers 404 too: who acts on a code being none asks Answers as well.
var ErrNoLock = errors.New("chino-api keeps no account codes")

// Lock is what chino-api says of an account's code: whether one is set, and
// since when. Never the code.
type Lock struct {
	Set   bool       `json:"set"`
	SetAt *time.Time `json:"setAt,omitempty"`
}

// LockClient calls chino-api's lock routes as an admin.
type LockClient struct {
	base string
	http *http.Client
}

// NewLock is a client of chino-api's lock routes at base; nil without a base,
// then no code is read or cleared.
func NewLock(base string) *LockClient {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return nil
	}
	return &LockClient{base: base, http: &http.Client{
		Timeout:       callTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// lockPath is chino-api's lock route of the account sub, the id escaped as
// one segment.
func lockPath(sub string) string {
	return "/api/v1/admin/accounts/" + url.PathEscape(sub) + "/lock"
}

// GetLock asks chino-api whether the account sub has a code — GET
// /api/v1/admin/accounts/{sub}/lock — as the admin whose Authorization header
// authorization is.
func (c *LockClient) GetLock(ctx context.Context, authorization, sub string) (Lock, error) {
	status, raw, err := c.send(ctx, http.MethodGet, authorization, lockPath(sub))
	if err != nil {
		return Lock{}, err
	}
	switch {
	case status == http.StatusNotFound:
		return Lock{}, ErrNoLock
	case status != http.StatusOK:
		return Lock{}, &Refused{Status: status}
	}
	var answer struct {
		Set   *bool      `json:"set"`
		SetAt *time.Time `json:"setAt"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Set == nil {
		return Lock{}, fmt.Errorf("%w: an answer of its lock route without set", ErrUnreachable)
	}
	out := Lock{Set: *answer.Set}
	if out.Set && answer.SetAt != nil {
		t := answer.SetAt.UTC()
		out.SetAt = &t
	}
	return out, nil
}

// ClearLock has chino-api clear the account sub's code — DELETE
// /api/v1/admin/accounts/{sub}/lock — as the admin whose Authorization header
// authorization is. An account without a code is no error: chino-api answers
// 204 for it too, and ends the account's counts of wrong tries either way.
func (c *LockClient) ClearLock(ctx context.Context, authorization, sub string) error {
	status, _, err := c.send(ctx, http.MethodDelete, authorization, lockPath(sub))
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusNotFound:
		return ErrNoLock
	case status/100 != 2:
		return &Refused{Status: status}
	}
	return nil
}

// configPath is chino-api's public configuration, which every chino-api has,
// also one from before the account lock.
const configPath = "/api/config"

// Answers says whether chino-api itself answers at the address: nil where GET
// /api/config is 200 with chino-api's configuration. It tells a 404 of
// chino-api's own from one of a wrong address, or of whatever stands in front
// of it. It is asked without a sign-in, as anyone may.
func (c *LockClient) Answers(ctx context.Context) error {
	status, raw, err := c.send(ctx, http.MethodGet, "", configPath)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return &Refused{Status: status}
	}
	var doc struct {
		Product     string `json:"product"`
		APIBase     string `json:"apiBase"`
		OIDCEnabled *bool  `json:"oidcEnabled"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Product != "chino" || doc.APIBase == "" || doc.OIDCEnabled == nil {
		return fmt.Errorf("%w: an answer of %s that is not its configuration", ErrUnreachable, configPath)
	}
	return nil
}

// send makes one call with the admin's authorization, none for "", and no
// other credential, and answers the status and the start of the body.
func (c *LockClient) send(ctx context.Context, method, authorization, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, nil)
	if err != nil {
		return 0, nil, err
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	return resp.StatusCode, raw, nil
}
