package api

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The notices of the pages' answers: one of a step, and the further ones of an
// hour of another automation, with their number.
const toldRows = `
	INSERT INTO automation_run_flows (sum, code, declared) VALUES ('s', 'flow: 1', '{}');
	INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at)
		VALUES ('0123456789abcdef0123456789abcdef', 'own.sweep', 1, 1, 's', 1, 'by-hand', '2026-03-01T08:00:00Z', 1, 'done', '2026-03-01T08:00:00Z');
	INSERT INTO automation_notices (id, automation, title, step, shows, run, path, since, at) VALUES
		('11111111-1111-1111-1111-111111111111', 'own.sweep', 'my sweep', 'what was found',
		'[{"name":"found","value":12},{"name":"title","value":null,"reason":"value-missing"},{"name":"words","value":"aaaa","cut":true,"size":2048}]',
		'0123456789abcdef0123456789abcdef', 't:1', '2026-03-01T08:00:00Z', '2026-03-01T08:00:00Z');
	INSERT INTO automation_notices (id, automation, title, step, shows, path, since, at, count, more) VALUES
		('22222222-2222-2222-2222-222222222222', 'zaentrum.nightly-retry', 'nightly retry', '', '[]', '',
		'2026-03-01T08:30:00Z', '2026-03-01T08:59:00Z', 40, true)`

func toldPages(p *pages) {
	e := p.e
	t := e.t
	t.Helper()
	p.take("notices-none", 200, "GET", "/automation-notices", nil)
	if _, err := e.st.Pool().Exec(context.Background(), toldRows); err != nil {
		t.Fatal(err)
	}
	p.take("notices", 200, "GET", "/automation-notices", nil)
	p.take("notice-read", 200, "POST", "/automation-notices/22222222-2222-2222-2222-222222222222/read", nil)
	p.take("notice-none", 404, "POST", "/automation-notices/33333333-3333-3333-3333-333333333333/read", nil)
	p.take("notices-read-all", 200, "POST", "/automation-notices/read-all", nil)
}

// Each admin has a notice read or not for themselves, and unread again once
// more came; only admins read them, for 90 days.
func TestNoticesAreReadByEachAdmin(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	if _, err := e.st.Pool().Exec(ctx, toldRows); err != nil {
		t.Fatal(err)
	}
	// is is what an admin's list says: the unseen, then each notice's count and
	// whether it was seen.
	is := func(admin map[string]any) string {
		t.Helper()
		out := e.as(admin, 200, "GET", "/automation-notices", nil)
		s := fmt.Sprint(out["unseen"])
		for _, x := range out["notices"].([]any) {
			n := x.(jsonMap)
			s += fmt.Sprintf(" %v:%v", n["count"], n["seen"])
		}
		return s
	}
	want := func(admin map[string]any, what, w string) {
		t.Helper()
		if got := is(admin); got != w {
			t.Errorf("%s: %s, want %s", what, got, w)
		}
	}
	want(adminOne, "as they came", "2 40:false 1:false")
	const many = "/automation-notices/22222222-2222-2222-2222-222222222222/read"
	if got := e.as(adminOne, 200, "POST", many, nil); got["unseen"] != 1.0 {
		t.Errorf("read one: %v", got)
	}
	want(adminOne, "one read", "1 40:true 1:false")
	want(adminTwo, "the other admin", "2 40:false 1:false")
	if _, err := e.st.Pool().Exec(ctx, `UPDATE automation_notices SET count = 41 WHERE more`); err != nil {
		t.Fatal(err)
	}
	want(adminOne, "one more came", "2 41:false 1:false")
	if got := e.as(adminTwo, 200, "POST", "/automation-notices/read-all", nil); got["read"] != 2.0 {
		t.Errorf("read all: %v", got)
	}
	want(adminTwo, "all read", "0 41:true 1:true")
	want(adminOne, "the other one's", "2 41:false 1:false")

	// Only admins, with their own bearer.
	for _, route := range [][2]string{{"GET", "/automation-notices"}, {"POST", many}, {"POST", "/automation-notices/read-all"}} {
		for who, c := range map[string]struct {
			claims map[string]any
			status int
		}{"nobody": {nil, 401}, "a person": {viewerPortal, 403}, "an admin of the media app": {adminMedia, 403}} {
			if rec := e.do(c.claims, route[0], route[1], nil); rec.Code != c.status {
				t.Errorf("%s %s as %s = %d, want %d", route[0], route[1], who, rec.Code, c.status)
			}
		}
	}
	e.refused(404, "no-notice", "POST", "/automation-notices/nothing/read", nil)

	// 90 days after it was last told, and no longer.
	e.later(90*24*time.Hour - 30*time.Minute)
	want(adminOne, "90 days on", "1 41:false")
}
