package api

import (
	"bytes"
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
	readBound        = 5 * time.Second
	searchReadBound  = 3 * time.Second
	actionBound      = 10 * time.Second
	answerBound      = 256 << 10
	readsAMinute     = 60
	actionsAMinute   = 10
	readKept         = 10 * time.Second
	maxSearchWords   = 200
	maxActionBody    = 16 << 10
	maxKeptReads     = 10_000
	maxPictureBytes  = 2 << 20
	pictureCallBound = readBound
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
// often one person calls one addon, and a read's answer for readKept.
type appsCalls struct {
	reads, actions *ratelimit.Limiter
	now            func() time.Time
	// The bounds of a call's time: a read's, a group in search's, an
	// action's and a picture's (19.4.7).
	readBound, searchBound, actionBound, pictureBound time.Duration

	mu     sync.Mutex
	kept   map[string]keptRead
	flight map[string]*flightRead
}

type keptRead struct {
	body []byte
	at   time.Time
}

type flightRead struct {
	done chan struct{}
	body []byte
	err  error
}

func newAppsCalls() *appsCalls {
	return &appsCalls{
		reads:   ratelimit.New(readsAMinute, time.Minute/readsAMinute),
		actions: ratelimit.New(actionsAMinute, time.Minute/actionsAMinute),
		now:     time.Now,

		readBound: readBound, searchBound: searchReadBound, actionBound: actionBound, pictureBound: pictureCallBound,

		kept:   map[string]keptRead{},
		flight: map[string]*flightRead{},
	}
}

// callsOf is the key of one person's calls at one addon.
func callsOf(sub, addon string) string { return sub + "\x00" + addon + "\x00" }

// read answers the read key names: as kept, where it was made less than
// readKept ago, else from the call it is waiting for, else from call. Two
// contributions that name the same read with the same values, for one
// person, are so one call. Only an answer is kept, never a failure.
func (c *appsCalls) read(key string, call func() ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	if k, ok := c.kept[key]; ok && c.now().Sub(k.at) < readKept {
		c.mu.Unlock()
		return k.body, nil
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
	delete(c.flight, key)
	if f.err == nil {
		c.sweep()
		c.kept[key] = keptRead{body: f.body, at: c.now()}
	}
	c.mu.Unlock()
	close(f.done)
	return f.body, f.err
}

// sweep drops the answers kept longer than readKept, and all of them where
// there are too many. Called with mu held.
func (c *appsCalls) sweep() {
	if len(c.kept) < maxKeptReads/2 {
		return
	}
	for key, k := range c.kept {
		if c.now().Sub(k.at) >= readKept || len(c.kept) >= maxKeptReads {
			delete(c.kept, key)
		}
	}
}

// forget drops the answers kept for one person of one addon: after an
// action, the contribution is read again as it is now.
func (c *appsCalls) forget(sub, addon string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prefix := callsOf(sub, addon)
	for key := range c.kept {
		if strings.HasPrefix(key, prefix) {
			delete(c.kept, key)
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

// readAt makes a read at the addon app for the person sub, in their
// language lang, of the path and query its values filled, within bound: once
// in readKept for that person and that language, and within the person's
// reads a minute at that addon.
func (a *API) readAt(r *http.Request, app *model.App, sub, role, lang, path string, q url.Values, bound time.Duration) (any, error) {
	key := callsOf(sub, app.Key) + path + "?" + q.Encode() + "\x00" + lang
	body, err := a.calls.read(key, func() ([]byte, error) {
		if ok, _ := a.calls.reads.Allow(callsOf(sub, app.Key)); !ok {
			return nil, errTooMany
		}
		// The call is the read's, not the request's that asked first: a
		// request that goes away leaves it to the others that wait for it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), bound)
		defer cancel()
		resp, err := a.callAddonAs(ctx, r, app, sub, role, addonCall{Method: http.MethodGet, Path: path, Query: q, Language: lang})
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
	if p.Type == "int" {
		if _, err := strconv.ParseInt(text, 10, 64); err != nil {
			return nil, false
		}
	}
	if !given(p.Values) {
		if p.Type == "int" {
			return json.Number(text), true
		}
		return text, true
	}
	var mapped map[string]json.RawMessage
	if json.Unmarshal(p.Values, &mapped) != nil {
		return nil, false
	}
	sent, ok := mapped[text]
	if !ok {
		return nil, false
	}
	v, err := decodeAnswer(sent)
	if err != nil {
		return nil, false
	}
	return v, true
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
		if v == "" || v == "." || v == ".." {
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
