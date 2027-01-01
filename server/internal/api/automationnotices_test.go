package api

import (
	"context"
	"encoding/json"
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

// An answer holds 500 notices and ends before 1 MiB, as it is written; more
// says that there are older ones, and one notice is always answered.
func TestAnAnswerOfNoticesEndsAtItsBounds(t *testing.T) {
	e := newAutoEnv(t)
	ctx := context.Background()
	// there leaves so many notices, each showing a value of so many of a
	// letter; "<" takes six bytes in JSON.
	there := func(notices int, letter string, size int) {
		t.Helper()
		if _, err := e.st.Pool().Exec(ctx, `DELETE FROM automation_notices`); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.Pool().Exec(ctx, `INSERT INTO automation_notices (automation, title, step, shows, path, since, at)
			SELECT 'own.a', 'a', 's', '[{"name":"v","value":"' || repeat($2, $3) || '"}]', 't:' || i,
				'2026-03-01T08:00:00Z'::timestamptz + make_interval(secs => i), '2026-03-01T08:00:00Z'::timestamptz + make_interval(secs => i)
			FROM generate_series(1, $1) i`, notices, letter, size); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		notices int
		letter  string
		size    int
		shown   int
		more    bool
		// within says that the answer holds to 1 MiB: not the one that has a
		// single notice past it.
		within bool
	}{
		{500, "a", 1, 500, false, true},
		{501, "a", 1, 500, true, true},
		{20, "a", 100 << 10, 10, true, true},
		{5, "<", 40 << 10, 4, true, true},
		{4, "<", 40 << 10, 4, false, true},
		{1, "<", 300 << 10, 1, false, false},
		{2, "<", 300 << 10, 1, true, false},
	} {
		there(c.notices, c.letter, c.size)
		rec := e.do(adminOne, "GET", "/automation-notices", nil)
		var out struct {
			Notices []jsonMap
			More    bool
			Unseen  int
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
			t.Fatal(rec.Code, err)
		}
		if len(out.Notices) != c.shown || out.More != c.more || out.Unseen != c.notices || (rec.Body.Len() <= 1<<20) != c.within {
			t.Errorf("%d of %d %q: %d shown, more %v, %d unseen, %d bytes", c.notices, c.size, c.letter,
				len(out.Notices), out.More, out.Unseen, rec.Body.Len())
		}
	}
	// What the database reads ends with the values' bytes too, not after all of
	// them.
	there(20, "a", 100<<10)
	all, more, _, _, err := e.st.ToldNotices(ctx, "one", time.Time{}, 500, 1<<20)
	if err != nil || len(all) != 11 || !more {
		t.Errorf("read %d, more %v, %v", len(all), more, err)
	}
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
	e.as(adminOne, 200, "POST", many, nil)
	want(adminOne, "read again", "1 41:true 1:false")
	// A mark never goes down: one read with fewer, after one read with more.
	if _, err := e.st.Pool().Exec(ctx, `UPDATE automation_notice_seen SET count = 50`); err != nil {
		t.Fatal(err)
	}
	e.as(adminOne, 200, "POST", many, nil)
	var mark int
	if err := e.st.Pool().QueryRow(ctx, `SELECT count FROM automation_notice_seen`).Scan(&mark); err != nil || mark != 50 {
		t.Errorf("the mark is %d, %v", mark, err)
	}
	if _, err := e.st.Pool().Exec(ctx, `UPDATE automation_notice_seen SET count = 40`); err != nil {
		t.Fatal(err)
	}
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
