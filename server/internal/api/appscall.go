package api

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/ratelimit"
)

// The calls portal-api makes at an addon for the apps (chapter 19, 19.4.1 and
// 19.4.7): only what a contribution declares — its read, a row's read, an
// action's call, a picture under its section's pictures — with the values it
// declares, typed and mapped as declared, each call with a pass (callAddon),
// within its bounds, and the refusals' codes.

// The bounds of a call (19.4.7).
const (
	readBound       = 5 * time.Second
	searchReadBound = 3 * time.Second
	actionBound     = 10 * time.Second
	answerBound     = 256 << 10
	readsAMinute    = 60
	actionsAMinute  = 10
	readKept        = 10 * time.Second
	// readKeptMoving is how long an answer that carries a progress in the
	// state active is kept (19.C21): a page that shows a bar that moves reads
	// again every 5 seconds, and is answered anew each time, but its addon is
	// asked at most once in 4 seconds for one person and one content.
	readKeptMoving   = 4 * time.Second
	maxSearchWords   = 200
	maxActionBody    = 16 << 10
	keptBytes        = 16 << 20
	maxPictureBytes  = 2 << 20
	pictureCallBound = readBound
	// A picture: at most so many fetched at once on one replica, and of one
	// person's; so many waiting for one to end, for so long at the most; so
	// many a minute of one address, and of one person's.
	picturesAtOnce         = 32
	picturesAPersonAtOnce  = 8
	picturesWaiting        = 128
	pictureWait            = 3 * time.Second
	picturesASealAMinute   = 10
	picturesAPersonAMinute = 300
)

// appsRefusal is a refusal of the routes for the apps: a status and a code,
// and no sentence (19.4.1).
type appsRefusal struct {
	status int
	code   string
}

func (e *appsRefusal) Error() string { return e.code }

var (
	errBadValue     = &appsRefusal{http.StatusBadRequest, "bad_value"}
	errNoSuch       = &appsRefusal{http.StatusNotFound, "no_such_contribution"}
	errAddonRefused = &appsRefusal{http.StatusConflict, "addon_refused"}
	errTooMany      = &appsRefusal{http.StatusTooManyRequests, "too_many"}
	errAddonFailed  = &appsRefusal{http.StatusBadGateway, "addon_failed"}
	errAddonTimeout = &appsRefusal{http.StatusGatewayTimeout, "addon_timeout"}
)

// refuseApps answers err as the routes for the apps do: its code, where it is
// one of theirs, and else that the addon failed.
func refuseApps(w http.ResponseWriter, err error) {
	var ref *appsRefusal
	if !errors.As(err, &ref) {
		ref = errAddonFailed
	}
	if ref == errTooMany {
		w.Header().Set("Retry-After", "60")
	}
	writeJSON(w, ref.status, map[string]string{"code": ref.code})
}

// appsCalls keeps the bounds of the calls for the apps across requests: how
// often one person calls one addon, how many pictures are fetched at once,
// and a read's answer for readKept.
type appsCalls struct {
	reads, actions *ratelimit.Limiter
	// pictureSeals and pictureSubjects bound how often one picture's address,
	// and one person's pictures, are fetched; pictures how many are fetched
	// at once (19.4.6).
	pictureSeals, pictureSubjects *ratelimit.Limiter
	pictures                      *slots
	now                           func() time.Time
	// The bounds of a call's time: a read's, a group in search's, an
	// action's, a picture's and a page's rows' (19.4.7).
	readBound, searchBound, actionBound, pictureBound, pageBound time.Duration
	// keptBytes is how many bytes of answers are kept at the most.
	keptBytes int

	mu     sync.Mutex
	kept   map[string]*list.Element // of *keptRead, oldest first in order
	order  *list.List
	size   int
	flight map[string]*flightRead
}

type keptRead struct {
	key  string
	body []byte
	at   time.Time
}

type flightRead struct {
	done chan struct{}
	body []byte
	err  error
	// forgotten: an action ran while it was read, so it is not kept.
	forgotten bool
}

func newAppsCalls() *appsCalls {
	return &appsCalls{
		reads:           ratelimit.New(readsAMinute, time.Minute/readsAMinute),
		actions:         ratelimit.New(actionsAMinute, time.Minute/actionsAMinute),
		pictureSeals:    ratelimit.New(picturesASealAMinute, time.Minute/picturesASealAMinute).Evicting(),
		pictureSubjects: ratelimit.New(picturesAPersonAMinute, time.Minute/picturesAPersonAMinute),
		pictures:        newSlots(picturesAtOnce, picturesAPersonAtOnce, picturesWaiting, pictureWait),
		now:             time.Now,

		readBound: readBound, searchBound: searchReadBound, actionBound: actionBound, pictureBound: pictureCallBound,
		pageBound: readBound, keptBytes: keptBytes,

		kept:   map[string]*list.Element{},
		order:  list.New(),
		flight: map[string]*flightRead{},
	}
}

// slots are how many of a thing are done at once: so many in all, and of
// one person's; one more waits for a slot, so many at the most and for so
// long at the most.
type slots struct {
	most, perPerson, waiting int
	wait                     time.Duration

	mu      sync.Mutex
	inUse   int
	byWho   map[string]int
	waiters int
	freed   chan struct{} // closed, and made anew, as a slot is freed
}

func newSlots(most, perPerson, waiting int, wait time.Duration) *slots {
	return &slots{most: most, perPerson: perPerson, waiting: waiting, wait: wait,
		byWho: map[string]int{}, freed: make(chan struct{})}
}

// take takes a slot for who: at once where one is free, of all and of
// theirs; else it waits for one, while fewer than waiting wait, for wait at
// the most or until ctx ends. false where it got none.
func (s *slots) take(ctx context.Context, who string) bool {
	timer := time.NewTimer(s.wait)
	defer timer.Stop()
	s.mu.Lock()
	queued := false
	for {
		if s.inUse < s.most && s.byWho[who] < s.perPerson {
			s.inUse++
			s.byWho[who]++
			if queued {
				s.waiters--
			}
			s.mu.Unlock()
			return true
		}
		if !queued {
			if s.waiters >= s.waiting {
				s.mu.Unlock()
				return false
			}
			s.waiters++
			queued = true
		}
		freed := s.freed
		s.mu.Unlock()
		select {
		case <-freed:
		case <-timer.C:
			s.mu.Lock()
			s.waiters--
			s.mu.Unlock()
			return false
		case <-ctx.Done():
			s.mu.Lock()
			s.waiters--
			s.mu.Unlock()
			return false
		}
		s.mu.Lock()
	}
}

// give gives back a slot of who's, and wakes those who wait.
func (s *slots) give(who string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inUse--
	if s.byWho[who]--; s.byWho[who] <= 0 {
		delete(s.byWho, who)
	}
	close(s.freed)
	s.freed = make(chan struct{})
}

// callsOf is the key of one person's calls at one addon.
func callsOf(sub, addon string) string { return sub + "\x00" + addon + "\x00" }

// read answers the read key names: as kept, where it was made less than its
// life ago, else from the call it is waiting for, else from call. Two
// contributions that name the same read with the same values, for one
// person, are so one call. Only an answer is kept, never a failure, and not
// one an action made old while it was read (forget). life says how long the
// one who asks takes a kept answer to hold, readKept at the most and where
// life is nil; it is asked of the answer kept, so that a contribution that
// shows a bar that moves takes a shorter one than another that shares its
// read. life reads the whole answer, so it is asked without mu held: the
// other reads, every person's, go on meanwhile.
func (c *appsCalls) read(key string, life func(body []byte) time.Duration, call func() ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	c.expire()
	for {
		e, ok := c.kept[key]
		if !ok {
			break
		}
		k := e.Value.(*keptRead)
		holds := readKept
		if life != nil {
			c.mu.Unlock()
			holds = min(life(k.body), readKept)
			c.mu.Lock()
			if c.kept[key] != e {
				continue // dropped, or kept anew, meanwhile
			}
		}
		if c.now().Sub(k.at) < holds {
			c.mu.Unlock()
			return k.body, nil
		}
		c.drop(e)
		break
	}
	if f, ok := c.flight[key]; ok {
		c.mu.Unlock()
		<-f.done
		return f.body, f.err
	}
	f := &flightRead{done: make(chan struct{})}
	c.flight[key] = f
	c.mu.Unlock()

	f.body, f.err = call()

	c.mu.Lock()
	if c.flight[key] == f {
		delete(c.flight, key)
	}
	if f.err == nil && !f.forgotten {
		c.keep(key, f.body)
	}
	c.mu.Unlock()
	close(f.done)
	return f.body, f.err
}

// keep keeps an answer, and drops the oldest where the answers kept would be
// more than keptBytes. Called with mu held.
func (c *appsCalls) keep(key string, body []byte) {
	if e, ok := c.kept[key]; ok {
		c.drop(e)
	}
	if len(body) > c.keptBytes {
		return
	}
	for c.size+len(body) > c.keptBytes && c.order.Len() > 0 {
		c.drop(c.order.Front())
	}
	c.kept[key] = c.order.PushBack(&keptRead{key: key, body: body, at: c.now()})
	c.size += len(body)
}

// expire drops every answer kept readKept or longer: they are oldest first.
// Called with mu held.
func (c *appsCalls) expire() {
	for e := c.order.Front(); e != nil; e = c.order.Front() {
		if c.now().Sub(e.Value.(*keptRead).at) < readKept {
			return
		}
		c.drop(e)
	}
}

func (c *appsCalls) drop(e *list.Element) {
	k := e.Value.(*keptRead)
	c.order.Remove(e)
	delete(c.kept, k.key)
	c.size -= len(k.body)
}

// forget drops the answers kept for one person of one addon, and any read of
// theirs at it in flight is kept nowhere and asked again by whoever asks
// next: after an action, the contribution is read again as it is now.
func (c *appsCalls) forget(sub, addon string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prefix := callsOf(sub, addon)
	for key, e := range c.kept {
		if strings.HasPrefix(key, prefix) {
			c.drop(e)
		}
	}
	for key, f := range c.flight {
		if strings.HasPrefix(key, prefix) {
			f.forgotten = true
			delete(c.flight, key)
		}
	}
}

// addonAnswer reads an addon's answer within its bound: 2xx and at most limit
// bytes, else that the addon failed; one cut off by the bound, that it took
// too long. refused, where it is not nil, is what a 4xx is.
func addonAnswer(ctx context.Context, resp *http.Response, err error, limit int64, refused error) ([]byte, error) {
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return nil, errAddonTimeout
		}
		var ref *appsRefusal
		if errors.As(err, &ref) {
			return nil, err
		}
		return nil, errAddonFailed
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	switch {
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, errAddonTimeout
	case err != nil, int64(len(body)) > limit:
		return nil, errAddonFailed
	case resp.StatusCode >= 400 && resp.StatusCode < 500 && refused != nil:
		return nil, refused
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, errAddonFailed
	}
	return body, nil
}

// decodeAnswer reads an answer as JSON, its numbers as they are written.
func decodeAnswer(body []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errAddonFailed
	}
	if dec.More() {
		return nil, errAddonFailed
	}
	return v, nil
}

// readAt makes a read at the addon app for who, in their language lang, of
// the path and query its values filled, within bound: once in readKept for
// that person, their role, their limits and that language — or in the shorter
// time life gives an answer (appsCalls.read) — and within the person's reads
// a minute at that addon.
func (a *API) readAt(r *http.Request, app *model.App, who appsPerson, lang, path string, q url.Values, bound time.Duration, life func([]byte) time.Duration) (any, error) {
	limits, err := json.Marshal(who.limits)
	if err != nil {
		return nil, err
	}
	key := callsOf(who.sub, app.Key) + who.role + "\x00" + string(limits) + "\x00" + lang + "\x00" + path + "?" + q.Encode()
	body, err := a.calls.read(key, life, func() ([]byte, error) {
		if ok, _ := a.calls.reads.Allow(callsOf(who.sub, app.Key)); !ok {
			return nil, errTooMany
		}
		// The call is the read's, not the request's that asked first: a
		// request that goes away leaves it to the others that wait for it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), bound)
		defer cancel()
		resp, err := a.callAddonAs(ctx, r, app, who, addonCall{Method: http.MethodGet, Path: path, Query: q, Language: lang})
		return addonAnswer(ctx, resp, err, answerBound, nil)
	})
	if err != nil {
		return nil, err
	}
	return decodeAnswer(body)
}

// typed is a value as it is given, held to its declared type and its values:
// an int is a whole number, sent as a number; a value with values is one of
// those given, sent as it maps; ok false where it is none of these.
func typed(p ContributionValue, in any) (any, bool) {
	mapped, ok := valuesOf(p)
	if !ok {
		return nil, false
	}
	return typedBy(p, mapped, in)
}

// valuesOf is p's values decoded: the value given to the value sent; nil
// where p has none, ok false where they are no such map.
func valuesOf(p ContributionValue) (map[string]json.RawMessage, bool) {
	if !given(p.Values) {
		return nil, true
	}
	var mapped map[string]json.RawMessage
	if json.Unmarshal(p.Values, &mapped) != nil || mapped == nil {
		return nil, false
	}
	return mapped, true
}

// typedBy is typed with p's values decoded already (valuesOf), for a caller
// that holds many values to them.
func typedBy(p ContributionValue, mapped map[string]json.RawMessage, in any) (any, bool) {
	v, ok := givenAs(p, in)
	if !ok {
		return nil, false
	}
	if mapped == nil {
		return v, true
	}
	sent, ok := mapped[sentText(v)]
	if !ok {
		return nil, false
	}
	out, err := decodeAnswer(sent)
	if err != nil {
		return nil, false
	}
	return out, true
}

// givenAs is a value as it is given, held to its declared type alone: an
// int a whole number written as one is (7, never +7, 07 or 7.0), as a
// number; a string a text. ok false for anything else. It is what with gives
// an app to send back.
func givenAs(p ContributionValue, in any) (any, bool) {
	var text string
	switch v := in.(type) {
	case string:
		text = v
	case json.Number:
		if p.Type != "int" {
			return nil, false
		}
		text = v.String()
	default:
		return nil, false
	}
	if p.Type != "int" {
		return text, true
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != text {
		return nil, false
	}
	return json.Number(text), true
}

// fitsSegment reports whether a value fills one segment of a path and
// nothing more: not empty, no / or \ — which a proxy that decodes would read
// as another route — no control character, and no dot segment, ., .. or the
// ..;x form. Anything else is a word of the segment, which url.PathEscape
// escapes: "the matrix", "100%" and a letter of any script fill one.
func fitsSegment(v string) bool {
	if v == "" || strings.ContainsAny(v, "/\\") {
		return false
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return false
		}
	}
	name, _, _ := strings.Cut(v, ";")
	return name != "." && name != ".."
}

// pathValue reports whether a declared value goes into a segment of path:
// wherever path names it, whatever its in says, as filled fills every
// placeholder of a path — a value declared in the query whose name the path
// also holds fills that segment too.
func pathValue(p ContributionValue, path string) bool {
	path, _, _ = strings.Cut(path, "?")
	for _, m := range pathPlaceholder.FindAllStringSubmatch(path, -1) {
		if m[1] == p.Name {
			return true
		}
	}
	return false
}

// sentText is a value sent as text: in a path's segment or a query.
func sentText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}

// filled is a declared path with its placeholders filled from values, each
// escaped as one segment, and its query, the declared one's with the values
// in place and those of the values that go into the query: a value goes
// where its in says, and where it says nothing into the path where the path
// names it, else into the query (else into the body, for an action, where
// its body names it — bodyNames). A value for a segment that is empty, . or
// .. is no value.
func filled(declared string, params []ContributionValue, values map[string]any, bodyNames map[string]bool) (string, url.Values, error) {
	path, rawQuery, _ := strings.Cut(declared, "?")
	inPath := map[string]bool{}
	for _, m := range pathPlaceholder.FindAllStringSubmatch(path, -1) {
		inPath[m[1]] = true
	}
	var bad bool
	path = pathPlaceholder.ReplaceAllStringFunc(path, func(m string) string {
		v := sentText(values[m[1:len(m)-1]])
		if !fitsSegment(v) {
			bad = true
		}
		return url.PathEscape(v)
	})
	if bad {
		return "", nil, errBadValue
	}
	q := url.Values{}
	if rawQuery != "" {
		fixed, err := url.ParseQuery(rawQuery)
		if err != nil {
			return "", nil, errAddonFailed
		}
		for name, vs := range fixed {
			for _, v := range vs {
				q.Add(name, pathPlaceholder.ReplaceAllStringFunc(v, func(m string) string { return sentText(values[m[1:len(m)-1]]) }))
			}
		}
	}
	for _, p := range params {
		v, ok := values[p.Name]
		if !ok {
			continue
		}
		switch {
		case p.In == "query", p.In == "" && !inPath[p.Name] && !bodyNames[p.Name]:
			q.Set(p.Name, sentText(v))
		}
	}
	return path, q, nil
}

// bodyFilled is an action's declared body with "{name}" in place of each of
// values, as JSON of its type; a placeholder whose value is not given is
// left out with its key.
func bodyFilled(declared json.RawMessage, values map[string]any) ([]byte, error) {
	if !given(declared) {
		return nil, nil
	}
	tpl, err := decodeAnswer(declared)
	if err != nil {
		return nil, err
	}
	var fill func(v any) (any, bool)
	fill = func(v any) (any, bool) {
		switch x := v.(type) {
		case string:
			if m := pathPlaceholder.FindStringSubmatch(x); m != nil && m[0] == x {
				got, ok := values[m[1]]
				return got, ok
			}
			return x, true
		case map[string]any:
			out := map[string]any{}
			for k, e := range x {
				if f, ok := fill(e); ok {
					out[k] = f
				}
			}
			return out, true
		case []any:
			out := []any{}
			for _, e := range x {
				if f, ok := fill(e); ok {
					out = append(out, f)
				}
			}
			return out, true
		}
		return v, true
	}
	body, _ := fill(tpl)
	return json.Marshal(body)
}

// bodyValue is a "{name}" in a declared body, where a value goes.
var bodyValue = regexp.MustCompile(`"\{([^{}"]*)\}"`)

// bodyPlaceholders are the names a declared body holds as "{name}".
func bodyPlaceholders(declared json.RawMessage) map[string]bool {
	out := map[string]bool{}
	for _, m := range bodyValue.FindAllStringSubmatch(string(declared), -1) {
		out[m[1]] = true
	}
	return out
}

// The person's language, as the app sends it with every call and portal-api
// passes it on to the addon's reads and actions (19.9): the first
// maxLanguages ranges of the request's Accept-Language, each a language
// range of its own syntax, with its weight where that is one; anything else
// of the header is left out.
const maxLanguages = 5

var (
	languageRange  = regexp.MustCompile(`^(?:\*|[A-Za-z]{1,8}(?:-[A-Za-z0-9]{1,8}){0,7})$`)
	languageWeight = regexp.MustCompile(`^[qQ]=(?:0(?:\.[0-9]{0,3})?|1(?:\.0{0,3})?)$`)
)

// personsLanguage is the request's Accept-Language as it goes on to an
// addon: "" where it names no language.
func personsLanguage(r *http.Request) string {
	var out []string
	for _, header := range r.Header.Values("Accept-Language") {
		for _, part := range strings.Split(header, ",") {
			if len(out) == maxLanguages {
				return strings.Join(out, ", ")
			}
			tag, params, _ := strings.Cut(part, ";")
			tag = strings.TrimSpace(tag)
			if !languageRange.MatchString(tag) {
				continue
			}
			if w := strings.ReplaceAll(params, " ", ""); languageWeight.MatchString(w) {
				tag += ";" + strings.ToLower(w)
			}
			out = append(out, tag)
		}
	}
	return strings.Join(out, ", ")
}

// searchWords is what a group in search is handed: the words as typed, 200
// characters at the most, and some.
func searchWords(s string) (string, bool) {
	n := utf8.RuneCountInString(s)
	return s, n > 0 && n <= maxSearchWords && utf8.ValidString(s)
}
