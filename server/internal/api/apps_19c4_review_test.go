package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/pass"
	"github.com/zaentrum/zaentrum-portal/server/internal/ratelimit"
)

// pathsExample is an addon whose values fill paths from each source: the
// words typed, a page for one thing's values, and an action's values, some
// of them from the addon's answer.
const pathsExample = `{
  "schema": 1, "pictures": "/api/pictures/",
  "contributions": [
    {"key": "find", "slot": "search.group", "title": "found",
     "params": [{"name": "q", "in": "path", "from": "search.words"}],
     "read": {"path": "/api/find/{q}"},
     "show": {"template": "cards", "card": {"title": "{title}", "open": {"key": "thing", "with": {"id": "{id}"}}}}},
    {"key": "thing", "slot": "detail",
     "params": [{"name": "id", "in": "path"}],
     "read": {"path": "/api/things/{id}"},
     "show": {"template": "detail", "title": "{title}", "picture": "{poster}",
       "actions": [
         {"key": "drop", "label": "drop", "params": [{"name": "id"}], "with": {"id": "{id}"},
          "call": {"method": "POST", "path": "/api/things/{id}"}},
         {"key": "ask", "label": "ask", "params": [{"name": "n", "type": "int"}], "with": {"n": "{n}"},
          "call": {"method": "POST", "path": "/api/asks", "body": {"n": "{n}"}}}]}}
  ]}`

func newPathsEnv(t *testing.T) *appsEnv {
	t.Helper()
	e := newAppsEnv(t)
	e.install("paths", pathsExample, time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), e.addon.srv.URL)
	return e
}

// 19.C4, after the review: a value that fills a segment of a path fills that
// one segment and nothing more. A value with a slash or a backslash — which
// a proxy that decodes would read as another route — a control character,
// or a dot segment (., .., ..;x) is bad_value, whatever it comes from: the
// words typed, a page for one thing's values or an action's values; and an
// action whose value from the addon's answer is such is not offered. The
// addon is called for none of them. Ordinary words fill one segment,
// escaped: a space, a percent sign, a letter of another script.
func TestRC19C4AValueFillsOneSegmentOfAPath(t *testing.T) {
	e := newPathsEnv(t)
	bad := []string{"x/../../admin/users", `a\..\b`, "..", ".", "..;x", ".;y", "x/y", "a\x01b", "a\u0085b"}
	for _, v := range bad {
		for _, target := range []string{
			"/api/portal/contributions/chino/paths/find?words=" + url.QueryEscape(v),
			"/api/portal/contributions/chino/paths/thing?id=" + url.QueryEscape(v),
		} {
			if rec := e.get(viewerMedia, target, nil); rec.Code != http.StatusBadRequest || code(t, rec) != "bad_value" {
				t.Errorf("%s: %d %s", target, rec.Code, rec.Body)
			}
		}
		body, _ := json.Marshal(map[string]string{"id": v})
		if rec := e.post(viewerMedia, "/api/portal/contributions/chino/paths/thing/actions/drop", string(body)); rec.Code != http.StatusBadRequest {
			t.Errorf("an action with %q: %d %s", v, rec.Code, rec.Body)
		}
	}
	if got := e.addon.seen(); len(got) != 0 {
		t.Fatalf("the addon was called: %+v", got)
	}
	// From the addon's answer: an action whose value would leave its segment
	// is not offered; one that fits is.
	e.addon.json("/api/things/1", map[string]any{"title": "t", "id": "../admin/purge"})
	var page map[string]any
	e.get(viewerMedia, "/api/portal/contributions/chino/paths/thing?id=1", &page)
	acts, _ := page["actions"].([]any)
	for _, a := range acts {
		if a.(map[string]any)["key"] == "drop" {
			t.Errorf("an action whose value from the answer leaves its segment is offered: %v", a)
		}
	}
	e.addon.json("/api/things/2", map[string]any{"title": "t", "id": "thing-2"})
	page = nil
	e.get(viewerMedia, "/api/portal/contributions/chino/paths/thing?id=2", &page)
	if fmt.Sprint(page["actions"]) != "[map[key:drop label:drop with:map[id:thing-2]]]" {
		t.Errorf("an action whose value fits: %v", page["actions"])
	}
	for words, escaped := range map[string]string{
		"ee": "/api/find/ee", "the matrix": "/api/find/the%20matrix", "Am\u00e9lie": "/api/find/Am%C3%A9lie",
		"100%": "/api/find/100%25", "a#b": "/api/find/a%23b", "...x": "/api/find/...x",
	} {
		decoded, _ := url.PathUnescape(escaped)
		e.addon.json(decoded, []any{})
		e.addon.seen()
		if rec := e.get(viewerMedia, "/api/portal/contributions/chino/paths/find?words="+url.QueryEscape(words), nil); rec.Code != http.StatusOK {
			t.Errorf("words %q: %d %s", words, rec.Code, rec.Body)
		}
		if got := e.addon.seen(); len(got) != 1 || got[0].Path != escaped {
			t.Errorf("words %q reached the addon as %+v", words, got)
		}
	}
}

// 19.C4, after the review: an action's values are offered typed as its
// params declare — a whole number as a number, even where the answer writes
// it as text — and sent back so, they are taken. One that can't be typed is
// not offered. A whole number given as text is one only as it is written:
// 7, never +7, 07 or 7.0.
func TestRC19C4AnActionsValuesAreOfferedTyped(t *testing.T) {
	e := newPathsEnv(t)
	e.addon.json("/api/things/1", map[string]any{"title": "t", "id": "1", "n": "7"})
	e.addon.json("/api/things/2", map[string]any{"title": "t", "id": "2", "n": "seven"})
	e.addon.json("/api/asks", map[string]any{})
	var page map[string]any
	e.get(viewerMedia, "/api/portal/contributions/chino/paths/thing?id=1", &page)
	var with map[string]any
	acts, _ := page["actions"].([]any)
	for _, a := range acts {
		if m := a.(map[string]any); m["key"] == "ask" {
			with = m["with"].(map[string]any)
		}
	}
	if n, ok := with["n"].(float64); !ok || n != 7 {
		t.Fatalf("n is offered as %#v", with["n"])
	}
	body, _ := json.Marshal(with)
	if rec := e.post(viewerMedia, "/api/portal/contributions/chino/paths/thing/actions/ask", string(body)); rec.Code != http.StatusOK {
		t.Errorf("sent back as offered: %d %s", rec.Code, rec.Body)
	}
	page = nil
	e.get(viewerMedia, "/api/portal/contributions/chino/paths/thing?id=2", &page)
	acts, _ = page["actions"].([]any)
	for _, a := range acts {
		if a.(map[string]any)["key"] == "ask" {
			t.Errorf("an action whose value can't be typed is offered: %v", a)
		}
	}
	for _, n := range []string{"+7", "07", "7.0", "-0", " 7"} {
		if rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/title?kind=movie&id="+url.QueryEscape(n), nil); rec.Code != http.StatusBadRequest {
			t.Errorf("id %q: %d", n, rec.Code)
		}
	}
	for _, n := range []string{"7.0", "07"} {
		if rec := e.post(viewerMedia, "/api/portal/contributions/chino/paths/thing/actions/ask", `{"n": `+n+`}`); rec.Code != http.StatusBadRequest {
			t.Errorf("n %s: %d", n, rec.Code)
		}
	}
}

// 19.C4, after the review: an answer is kept for its ten seconds and not one
// longer — an hour on, nothing that ended is held — and the answers kept are
// 16 MiB at the most, the oldest dropped first. A read is kept for one
// person in one role.
func TestRC19C4KeptAnswersEndAndHoldToTheirBytes(t *testing.T) {
	if newAppsCalls().keptBytes != 16<<20 {
		t.Errorf("the answers kept are bounded at %d bytes", newAppsCalls().keptBytes)
	}
	e := newAppsEnv(t)
	e.addon.json("/api/titles/find", []any{map[string]any{"title": strings.Repeat("x", 20<<10), "held": false}})
	now := time.Now()
	e.api.calls.now = func() time.Time { return now }
	for i := 0; i < 50; i++ {
		e.get(viewerMedia, fmt.Sprintf("/api/portal/contributions/chino/requests/find?words=w%d", i), nil)
	}
	kept := func() (n, size int) {
		e.api.calls.mu.Lock()
		defer e.api.calls.mu.Unlock()
		for _, el := range e.api.calls.kept {
			size += len(el.Value.(*keptRead).body)
		}
		return len(e.api.calls.kept), size
	}
	if n, _ := kept(); n != 50 {
		t.Fatalf("%d answers kept", n)
	}
	now = now.Add(time.Hour)
	e.get(adminMedia, "/api/portal/contributions/chino/requests/find?words=later", nil)
	if n, size := kept(); n != 1 || size != e.api.calls.size {
		t.Errorf("an hour on, %d answers are kept (%d bytes, counted %d): the one just read", n, size, e.api.calls.size)
	}

	e.api.calls = newAppsCalls()
	e.api.calls.keptBytes = 100 << 10
	e.api.calls.now = func() time.Time { return now }
	for i := 0; i < 20; i++ {
		e.get(viewerMedia, fmt.Sprintf("/api/portal/contributions/chino/requests/find?words=v%d", i), nil)
		if _, size := kept(); size > 100<<10 {
			t.Fatalf("after %d reads %d bytes are kept", i+1, size)
		}
	}
	e.addon.seen()
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=v19", nil)
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=v0", nil)
	if got := e.addon.seen(); len(got) != 1 || got[0].RawQuery != "q=v0" {
		t.Errorf("the newest is kept, the oldest dropped: %+v", got)
	}

	// One person in two roles: two reads.
	e.api.calls = newAppsCalls()
	admin := map[string]any{}
	for k, v := range viewerMedia {
		admin[k] = v
	}
	admin["realm_access"] = map[string]any{"roles": []string{"zaentrum-user", "zaentrum-admin"}}
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=role", nil)
	e.get(admin, "/api/portal/contributions/chino/requests/find?words=role", nil)
	if got := e.addon.seen(); len(got) != 2 {
		t.Errorf("one person, two roles: %d calls", len(got))
	}
}

// 19.C4, after the review: a read in flight when the person runs an action
// at that addon is kept nowhere, and whoever asks after the action reads
// again.
func TestRC19C4AReadInFlightWhenAnActionRunsIsNotKept(t *testing.T) {
	e := newAppsEnv(t)
	release := make(chan struct{})
	var once sync.Once
	e.addon.answer("/api/titles/find", func(w http.ResponseWriter, _ *http.Request) {
		once.Do(func() { <-release })
		_, _ = w.Write([]byte(`[]`))
	})
	e.addon.json("/api/requests/7/withdraw", map[string]any{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", nil)
	}()
	time.Sleep(100 * time.Millisecond)
	if rec := e.post(viewerMedia, "/api/portal/contributions/chino/requests/mine/actions/withdraw", `{"id": 7}`); rec.Code != http.StatusOK {
		t.Fatalf("the action: %d", rec.Code)
	}
	close(release)
	<-done
	e.addon.seen()
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", nil)
	if got := e.addon.seen(); len(got) != 1 {
		t.Errorf("after the action the read is made again: %d calls", len(got))
	}
}

// 19.C4, after the review: a seal is no token an addon could take for a
// pass — no JWS, nothing a JWT reader opens, the person it was made for not
// readable in it — and opens only under the key it was made with, whole.
func TestRC19C4ASealIsNoPass(t *testing.T) {
	e := newAppsEnv(t)
	e.addon.json("/api/titles/find", []any{map[string]any{"title": "x", "held": false, "poster": "/api/pictures/a.png"}})
	var out struct{ Items []map[string]any }
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", &out)
	addr := out.Items[0]["picture"].(string)
	seal := addr[strings.LastIndex(addr, "/")+1:]
	if !strings.HasPrefix(seal, "s1.") || strings.Count(seal, ".") != 1 {
		t.Errorf("the seal is %q", seal)
	}
	if _, err := jwt.ParseSigned(seal, []jose.SignatureAlgorithm{jose.ES256, jose.HS256}); err == nil {
		t.Error("a JWT reader opens the seal")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(seal, "s1."))
	for _, said := range []string{"user-viewer", "requests", "/api/pictures/a.png", `"sub"`, `"aud"`} {
		if strings.Contains(string(raw), said) {
			t.Errorf("the seal shows %q", said)
		}
	}
	if s, err := e.api.pass.OpenPicture(seal); err != nil || s.Sub != "user-viewer" || s.Key != "find" || s.Addon != "requests" {
		t.Errorf("opened: %+v %v", s, err)
	}
	flipped := []byte(seal)
	flipped[len(flipped)-3] ^= 1
	other := newTokenEnv(t)
	withPassKey(t, other)
	for name, k := range map[string]*pass.Keeper{"another key": other.api.pass} {
		if _, err := k.OpenPicture(seal); err == nil {
			t.Errorf("%s opens it", name)
		}
	}
	if _, err := e.api.pass.OpenPicture(string(flipped)); err == nil {
		t.Error("a changed seal opens")
	}
}

// 19.C4, after the review: a picture is fetched only while the contribution
// it was sealed for is still answered — approved for what the manifest
// declares of it now and on — and the addon is not called otherwise.
func TestRC19C4APictureIsHeldToItsContributionsApprovalAndSwitch(t *testing.T) {
	img := pngOf(t)
	for name, change := range map[string]func(c *model.AddonContribution){
		"switched off":      func(c *model.AddonContribution) { c.On = false },
		"waiting":           func(c *model.AddonContribution) { c.Approved, c.ApprovedSlot = false, "" },
		"approved for less": func(c *model.AddonContribution) { c.ApprovedSlot = "page" },
	} {
		e := newAppsEnv(t)
		e.addon.answer("/api/pictures/a.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(img) })
		e.addon.json("/api/titles/find", []any{map[string]any{"title": "x", "held": false, "poster": "/api/pictures/a.png"}})
		var out struct{ Items []map[string]any }
		e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", &out)
		addr := out.Items[0]["picture"].(string)
		e.change("requests", "like", func(c *model.AddonContribution) { c.On = false })
		if resp := fetchPicture(t, e, addr); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: another contribution switched off: %d", name, resp.StatusCode)
		}
		e.addon.seen()
		e.change("requests", "find", change)
		if resp := fetchPicture(t, e, addr); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
		if got := e.addon.seen(); len(got) != 0 {
			t.Errorf("%s: the addon was called", name)
		}
	}
}

// 19.C4, after the review: a replica fetches 32 pictures at once at the most,
// eight of one person's, and one more waits for a slot, 128 of them for 3
// seconds at the most: only past the queue or the wait, 503 with when to ask
// again. One address is fetched ten times a minute, one person's pictures
// 300 times. A picture is passed on as it comes, never held whole: one that
// says it is larger than 2 MiB is refused before anything is sent, one that
// turns out so is cut off. Its lifetime in the app's cache is the API's
// clock's.
func TestRC19C4PicturesAreBounded(t *testing.T) {
	c := newAppsCalls()
	if c.pictures.most != 32 || c.pictures.perPerson != 8 || c.pictures.waiting != 128 || c.pictures.wait != 3*time.Second ||
		c.pictureSeals.Burst != 10 || c.pictureSeals.Every != 6*time.Second ||
		c.pictureSubjects.Burst != 300 || c.pictureSubjects.Every != 200*time.Millisecond {
		t.Errorf("the bounds are %d, %d a person, %d waiting %s; %d/%s a seal, %d/%s a person", c.pictures.most, c.pictures.perPerson,
			c.pictures.waiting, c.pictures.wait, c.pictureSeals.Burst, c.pictureSeals.Every, c.pictureSubjects.Burst, c.pictureSubjects.Every)
	}
	e := newAppsEnv(t)
	e.api.calls.pictureSeals = ratelimit.New(1000, time.Millisecond)
	img := pngOf(t)
	gate := make(chan struct{})
	var inFlight, most atomic.Int32
	e.addon.answer("/api/pictures/a.png", func(w http.ResponseWriter, _ *http.Request) {
		n := inFlight.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		_, _ = w.Write(img)
		<-gate
		inFlight.Add(-1)
	})
	e.addon.json("/api/titles/find", []any{map[string]any{"title": "x", "held": false, "poster": "/api/pictures/a.png"}})
	var out struct{ Items []map[string]any }
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", &out)
	addr := out.Items[0]["picture"].(string)
	burst := func(n int) (ok, busy int, retry bool) {
		var wg sync.WaitGroup
		codes := make([]int, n)
		retries := make([]string, n)
		for i := range codes {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				resp := fetchPicture(t, e, addr)
				codes[i], retries[i] = resp.StatusCode, resp.Header.Get("Retry-After")
			}(i)
		}
		time.Sleep(500 * time.Millisecond)
		close(gate)
		wg.Wait()
		retry = true
		for i, c := range codes {
			switch c {
			case http.StatusOK:
				ok++
			case http.StatusServiceUnavailable:
				busy++
				retry = retry && retries[i] != ""
			}
		}
		return ok, busy, retry
	}
	// 64 of one person's at once: eight fetched at a time, the rest wait,
	// and every one is answered.
	if ok, busy, _ := burst(64); most.Load() > 8 || ok != 64 || busy != 0 {
		t.Errorf("64 of one person's: %d at once at the most, %d answered, %d told to wait", most.Load(), ok, busy)
	}
	// Past the queue, and past the wait: 503 with Retry-After.
	gate = make(chan struct{})
	most.Store(0)
	e.api.calls.pictures = newSlots(2, 2, 3, 200*time.Millisecond)
	if ok, busy, retry := burst(10); most.Load() > 2 || ok != 2 || busy != 8 || !retry {
		t.Errorf("two at once, three waiting 200 ms: %d at once at the most, %d answered, %d told to wait (Retry-After %v)", most.Load(), ok, busy, retry)
	}

	// One address ten times a minute; one person's pictures 300.
	e.api.calls = newAppsCalls()
	for i := 1; i <= 11; i++ {
		resp := fetchPicture(t, e, addr)
		if (i <= 10) != (resp.StatusCode == http.StatusOK) {
			t.Errorf("fetch %d of one address: %d", i, resp.StatusCode)
		}
	}
	e.api.calls = newAppsCalls()
	e.api.calls.pictureSubjects = ratelimit.New(3, time.Minute)
	for i := 1; i <= 4; i++ {
		var again struct{ Items []map[string]any }
		e.get(viewerMedia, fmt.Sprintf("/api/portal/contributions/chino/requests/find?words=n%d", i), &again)
		resp := fetchPicture(t, e, again.Items[0]["picture"].(string))
		if (i <= 3) != (resp.StatusCode == http.StatusOK) {
			t.Errorf("picture %d of one person: %d", i, resp.StatusCode)
		}
	}

	// Larger than it may be: said, refused before anything is sent; found
	// out, cut off.
	e.api.calls = newAppsCalls()
	big := append(append([]byte{}, img...), make([]byte, 2<<20)...)
	e.addon.answer("/api/pictures/a.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(big)))
		_, _ = w.Write(big)
	})
	if resp := fetchPicture(t, e, addr); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("a picture that says it is larger: %d", resp.StatusCode)
	}
	e.addon.answer("/api/pictures/a.png", func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		_, _ = w.Write(big)
	})
	if resp := fetchPicture(t, e, addr); resp.StatusCode != aborted {
		t.Errorf("a picture found larger: %d", resp.StatusCode)
	}

	// The app keeps it until the seal ends, by the API's clock.
	e.addon.answer("/api/pictures/a.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(img) })
	sealed, err := e.api.pass.OpenPicture(addr[strings.LastIndex(addr, "/")+1:])
	if err != nil {
		t.Fatal(err)
	}
	later := time.Unix(sealed.Exp, 0).Add(-1500 * time.Second)
	e.api.now = func() time.Time { return later }
	resp := fetchPicture(t, e, addr)
	maxAge, _ := strconv.Atoi(strings.TrimPrefix(resp.Header.Get("Cache-Control"), "private, max-age="))
	if resp.StatusCode != http.StatusOK || maxAge != 1500 {
		t.Errorf("25 minutes before the seal ends: %d, %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
}

// 19.C4, after the review: a page's rows are read at once, and the page waits
// for them five seconds at the most: a row read later is left out, the rest
// shown.
func TestRC19C4APagesRowsAreReadAtOnce(t *testing.T) {
	if newAppsCalls().pageBound != 5*time.Second {
		t.Errorf("a page waits %s", newAppsCalls().pageBound)
	}
	e := newAppsEnv(t)
	slow := func(d time.Duration, title string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(d):
			case <-r.Context().Done():
			}
			_, _ = w.Write([]byte(`[{"title": "` + title + `"}]`))
		}
	}
	e.addon.answer("/api/discover/popular", slow(300*time.Millisecond, "Spring"))
	e.addon.answer("/api/discover/new", slow(300*time.Millisecond, "Sprite"))
	var out struct{ Rows []map[string]any }
	start := time.Now()
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/discover", &out)
	if took := time.Since(start); len(out.Rows) != 2 || took >= 600*time.Millisecond {
		t.Errorf("two rows of 300 ms: %d rows in %s", len(out.Rows), took)
	}
	e.api.calls = newAppsCalls()
	e.api.calls.pageBound = 200 * time.Millisecond
	e.addon.answer("/api/discover/popular", slow(10*time.Millisecond, "Spring"))
	e.addon.answer("/api/discover/new", slow(time.Second, "Sprite"))
	out.Rows = nil
	rec := e.get(viewerMedia, "/api/portal/contributions/chino/requests/discover", &out)
	if rec.Code != http.StatusOK || len(out.Rows) != 1 || out.Rows[0]["title"] != "popular" {
		t.Errorf("a row read late: %d %s", rec.Code, rec.Body)
	}
}

// 19.C4, after the review: a list asked with If-None-Match: * is answered 304,
// and without a catalog to read a title at, the list holds no section.
func TestRC19C4TheListHonoursAnyTagAndNeedsACatalogForSections(t *testing.T) {
	e := newAppsEnv(t)
	req := mustRequest(t, listRoute)
	req.Header.Set("Authorization", "Bearer "+e.iss.Token(t, viewerMedia))
	req.Header.Set("If-None-Match", "*")
	rec := newRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: *: %d", rec.Code)
	}
	e.api.catalog = nil
	var l listed
	e.get(adminMedia, listRoute, &l)
	for _, c := range l.Contributions {
		if c.Slot == "title.section" {
			t.Errorf("without a catalog the list holds %s", c.Key)
		}
	}
	if len(l.Contributions) != 4 {
		t.Errorf("the list holds %v", l.keys())
	}
}

// 19.C4, after the second look: one person's twenty pictures of a group in
// search, asked for at once from an addon that takes 100 ms for each, all
// load: those past the eight a person has at once wait for a slot. Another
// person's picture doesn't wait for them.
func TestRC19C4AGroupsTwentyPicturesAllLoad(t *testing.T) {
	e := newAppsEnv(t)
	img := pngOf(t)
	rows := []any{}
	for i := 0; i < 20; i++ {
		p := fmt.Sprintf("/api/pictures/%d.png", i)
		e.addon.answer(p, func(w http.ResponseWriter, _ *http.Request) { time.Sleep(100 * time.Millisecond); _, _ = w.Write(img) })
		rows = append(rows, map[string]any{"title": p, "held": false, "poster": p})
	}
	e.addon.json("/api/titles/find", rows)
	var out, theirs struct{ Items []map[string]any }
	e.get(viewerMedia, "/api/portal/contributions/chino/requests/find?words=ee", &out)
	e.get(adminMedia, "/api/portal/contributions/chino/requests/find?words=ee", &theirs)
	var wg sync.WaitGroup
	codes := make([]int, len(out.Items))
	for i, it := range out.Items {
		wg.Add(1)
		go func(i int, p string) {
			defer wg.Done()
			codes[i] = fetchPicture(t, e, p).StatusCode
		}(i, it["picture"].(string))
	}
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	if code := fetchPicture(t, e, theirs.Items[0]["picture"].(string)).StatusCode; code != http.StatusOK || time.Since(start) > 250*time.Millisecond {
		t.Errorf("another person's picture: %d after %s", code, time.Since(start))
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("picture %d: %d", i, c)
		}
	}
}

// 19.C4, after the second look: one picture has one address for one person
// and one contribution within the hour — sealing it again is the same seal —
// so the bound of an address's fetches counts it once; another person's, or
// the next hour's, is another. A limiter full of addresses drops the old
// ones rather than refuse another person's first picture.
func TestRC19C4OnePictureHasOneAddress(t *testing.T) {
	e := newAppsEnv(t)
	img := pngOf(t)
	e.addon.answer("/api/pictures/a.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(img) })
	at := time.Date(2026, 12, 7, 15, 10, 0, 0, time.UTC)
	seal := func(sub string, now time.Time) string {
		tok, err := e.api.pass.SealPicture(pass.SealFor("requests", "find", "/api/pictures/a.png", sub, "user", now))
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	one := seal("user-viewer", at)
	if again := seal("user-viewer", at.Add(40*time.Minute)); again != one {
		t.Error("the same picture, person and contribution within the hour is another address")
	}
	if seal("user-other", at) == one || seal("user-viewer", at.Add(time.Hour)) == one {
		t.Error("another person's, or the next hour's, is the same address")
	}
	// The seals are opened on the test's clock, not the day the test runs: on
	// the real clock this one ended on 8 December 2026.
	e.api.pass.WithClock(func() time.Time { return at })
	if s, err := e.api.pass.OpenPicture(one); err != nil || time.Unix(s.Exp, 0).UTC() != time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC) {
		t.Errorf("it ends %v (%v), 24 hours on rounded down to the hour", time.Unix(s.Exp, 0).UTC(), err)
	}

	// The reviewer's probe: one viewer's 100,000 seals of one picture are one
	// address, refused past its ten; another person's first picture loads.
	// The limiters on the same still clock: however long the fetches take,
	// no bucket refills.
	still := func() time.Time { return at }
	e.api.calls.pictureSeals = ratelimit.New(picturesASealAMinute, time.Minute/picturesASealAMinute).WithClock(still).Evicting()
	e.api.calls.pictureSubjects = ratelimit.New(picturesAPersonAMinute, time.Minute/picturesAPersonAMinute).WithClock(still)
	codes := map[int]int{}
	for i := 0; i < 100_000; i++ {
		tok := seal("user-viewer", at)
		codes[fetchPicture(t, e, "/api/portal/contributions/chino/requests/pictures/"+tok).StatusCode]++
	}
	if codes[http.StatusOK] != 10 {
		t.Errorf("one address fetched 100,000 times: %v", codes)
	}
	if code := fetchPicture(t, e, "/api/portal/contributions/chino/requests/pictures/"+seal("user-admin", at)).StatusCode; code != http.StatusOK {
		t.Errorf("then another person's first picture: %d", code)
	}
	// Addresses enough to fill the limiter: the old ones are dropped.
	for i := 0; i < 100_000; i++ {
		e.api.calls.pictureSeals.Allow(fmt.Sprintf("filler-%d", i))
	}
	if code := fetchPicture(t, e, "/api/portal/contributions/chino/requests/pictures/"+seal("user-third", at)).StatusCode; code != http.StatusOK {
		t.Errorf("a full limiter refuses another person's picture: %d", code)
	}
}

// 19.C4, after the second look: a card whose open names a page for one thing
// with a value that page couldn't take — one that leaves its segment, or not
// of its type — opens nothing, never a page that refuses it with 400.
func TestRC19C4ACardOpensOnlyAPageThatTakesItsValues(t *testing.T) {
	e := newPathsEnv(t)
	e.addon.json("/api/find/ee", []any{
		map[string]any{"title": "fits", "id": "thing-1"},
		map[string]any{"title": "leaves", "id": "../admin"},
		map[string]any{"title": "dots", "id": ".."},
		map[string]any{"title": "words", "id": "the thing"},
	})
	var out struct{ Items []map[string]any }
	e.get(viewerMedia, "/api/portal/contributions/chino/paths/find?words=ee", &out)
	opens := map[string]bool{}
	for _, it := range out.Items {
		_, ok := it["open"]
		opens[it["title"].(string)] = ok
	}
	if fmt.Sprint(opens) != "map[dots:false fits:true leaves:false words:true]" {
		t.Errorf("what opens: %v", opens)
	}
}
