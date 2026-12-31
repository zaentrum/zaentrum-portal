package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// The one request a call of a declared command is, filled from the declaration
// alone, as zae fills it (chapter 23, section The runner, and the extending
// documentation's section The body), and what a command's answer holds of it.

// Why nothing was sent, as a run names it.
const (
	codeNotDeclared  = "not-declared"
	codeValueMissing = "value-missing"
	codeRefused      = "refused"
)

// inputType is an input's type: one that names none is a string.
func inputType(p Param) string {
	if p.Type == "" {
		return "string"
	}
	return p.Type
}

// inputValue is one of the values an input names: the word it is written as,
// and what is sent for it.
type inputValue struct {
	Word string
	Sent json.RawMessage
}

// inputValuesOf are the values an input names: a list of them, or an object
// of a word to what is sent for it, in the words' order. None where it names
// none.
func inputValuesOf(p Param) []inputValue {
	if !given(p.Values) {
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(p.Values, &list) == nil {
		out := []inputValue{}
		for _, v := range list {
			word := string(v)
			var s string
			if json.Unmarshal(v, &s) == nil {
				word = s
			}
			out = append(out, inputValue{Word: word, Sent: v})
		}
		return out
	}
	var words map[string]json.RawMessage
	if json.Unmarshal(p.Values, &words) != nil {
		return []inputValue{}
	}
	out := []inputValue{}
	for word, sent := range words {
		out = append(out, inputValue{Word: word, Sent: sent})
	}
	slices.SortFunc(out, func(a, b inputValue) int { return strings.Compare(a.Word, b.Word) })
	return out
}

// jsonValue is a value written as JSON.
func jsonValue(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// commandPage is a command's page: the input of its size, and how many a
// page holds where none is given.
type commandPage struct {
	Size    string `json:"size"`
	Default int    `json:"default"`
}

// pageSize is what a page holds where neither the call nor the declaration
// says, as zae asks.
const pageSize = 50

func (p commandPage) size() int {
	if p.Default > 0 {
		return p.Default
	}
	return pageSize
}

func commandPageOf(c Command) commandPage {
	var page commandPage
	if given(c.Page) && json.Unmarshal(c.Page, &page) != nil {
		return commandPage{}
	}
	return page
}

// callValue is one input of a call, as it was given or as its default has it.
type callValue struct {
	p Param
	// body is the value as JSON of its type, texts the value as a path and a
	// query hold it: one, or one for each entry of a list.
	body  json.RawMessage
	texts []string
}

// callValues holds what a step gives a command to its declaration: the values
// sent, by input, or the code that says why none is.
func callValues(c Command, given map[string]any) (map[string]callValue, string) {
	declared := map[string]Param{}
	for _, p := range c.Params {
		declared[p.Name] = p
	}
	for name := range given {
		if _, ok := declared[name]; !ok {
			return nil, codeNotDeclared
		}
	}
	page := commandPageOf(c)
	out := map[string]callValue{}
	for _, p := range c.Params {
		v, there := given[p.Name]
		var (
			sent json.RawMessage
			code string
		)
		switch {
		case there && emptyValue(v):
			return nil, codeValueMissing
		case there:
			if sent, code = sentValue(p, v); code != "" {
				return nil, code
			}
		case !jsonNull(p.Default):
			sent = p.Default
		case p.Name == page.Size:
			sent = jsonValue(page.size())
		case p.Required:
			return nil, codeValueMissing
		default:
			continue
		}
		out[p.Name] = callValue{p: p, body: sent, texts: textsOf(sent)}
	}
	return out, ""
}

// jsonNull says that a declared value is none.
func jsonNull(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s == "" || s == "null"
}

// emptyValue is a value that isn't there: null, an empty text, an empty list,
// or a list that holds one of those.
func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0 || slices.ContainsFunc(x, func(e any) bool { return e == nil || e == "" })
	}
	return false
}

// sentValue is what is sent for one value of an input: the value of its type,
// or, where it names values, what the word stands for.
func sentValue(p Param, v any) (json.RawMessage, string) {
	// The word that empties the input.
	var clear string
	if !jsonNull(p.Clear) && json.Unmarshal(p.Clear, &clear) == nil {
		switch x := v.(type) {
		case string:
			if x == clear && p.Type != "list" {
				return json.RawMessage("null"), ""
			}
		case []any:
			if p.Type == "list" && len(x) == 1 && x[0] == clear {
				return json.RawMessage("[]"), ""
			}
		}
	}
	values := inputValuesOf(p)
	one := func(v any, typ string) (json.RawMessage, string) {
		if values != nil {
			written := jsonValue(v)
			for _, value := range values {
				// A word of an object's is written; one of a list's is the
				// value itself.
				if word, ok := v.(string); ok && value.Word == word || string(written) == string(canonicalJSON(value.Sent)) && value.Word == string(value.Sent) {
					return value.Sent, ""
				}
			}
			return nil, codeNotDeclared
		}
		switch typ {
		case "int":
			if n, ok := integerOf(v); ok {
				return json.RawMessage(strconv.FormatInt(n, 10)), ""
			}
		case "bool":
			if b, ok := v.(bool); ok {
				return jsonValue(b), ""
			}
		default:
			if s, ok := v.(string); ok {
				return jsonValue(s), ""
			}
		}
		return nil, codeNotDeclared
	}
	typ := inputType(p)
	if typ != "list" {
		return one(v, typ)
	}
	list, ok := v.([]any)
	if !ok {
		return nil, codeNotDeclared
	}
	out := make([]json.RawMessage, len(list))
	for i, e := range list {
		sent, code := one(e, "string")
		if code != "" {
			return nil, code
		}
		out[i] = sent
	}
	return jsonValue(out), ""
}

// integerOf is a number without a fraction, as far as one is written
// exactly.
func integerOf(v any) (int64, bool) {
	const exact = 1 << 53
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if x == math.Trunc(x) && math.Abs(x) <= exact {
			return int64(x), true
		}
	case json.Number:
		n, err := strconv.ParseInt(x.String(), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// textsOf is a sent value as a path and a query hold it.
func textsOf(sent json.RawMessage) []string {
	v, err := decodedJSON(sent)
	if err != nil || v == nil {
		// The empty value: a query holds it as an empty text.
		return []string{""}
	}
	if list, ok := v.([]any); ok {
		out := []string{}
		for _, e := range list {
			out = append(out, wordOf(e))
		}
		return out
	}
	return []string{wordOf(v)}
}

// wordOf is a value as a path, a query and a condition name it.
func wordOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	return string(jsonValue(v))
}

// decodedJSON reads one JSON value, its numbers as they are written.
func decodedJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

// atPath is what stands at a dotted path of a value, nil where nothing does. Of
// an answer as it was read, a json.RawMessage, no more than that is decoded.
func atPath(v any, path string) any {
	if raw, ok := v.(json.RawMessage); ok {
		var names []string
		if path != "" {
			names = strings.Split(path, ".")
		}
		at, _ := decodedJSON(runner.At(raw, names))
		return at
	}
	if path == "" {
		return v
	}
	for _, name := range strings.Split(path, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[name]
	}
	return v
}

// inputPlaceholder is an input's place in a command's path.
var inputPlaceholder = regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)

// wholePlaceholder is a string of a body that stands for a value: an input's,
// "{name}", or one of the plan's answer, "{plan.<path>}".
var wholePlaceholder = regexp.MustCompile(`^\{([A-Za-z0-9_]+(?:\.[A-Za-z0-9_.]+)?)\}$`)

// declaredRequest is a call a command declares, its own or its plan's: the
// method, the path and the body, and what its plan's answer binds.
type declaredRequest struct {
	method, path string
	body         json.RawMessage
	bind, bound  string
}

// builtRequest is a declared call with its values filled.
type builtRequest struct {
	method string
	// path is the command's path at the service, with its query.
	path string
	body []byte
}

// buildRequest fills a declared call: a path's placeholders from the inputs,
// an input of the query as a parameter, and the declared body with "{name}"
// where an input's value goes, as JSON of its type, and "{plan.<path>}" where
// a value of the plan's answer goes. An input that is not given leaves it. The
// code says why there is no request.
func buildRequest(c Command, d declaredRequest, values map[string]callValue, plan any) (builtRequest, string) {
	out := builtRequest{method: strings.ToUpper(d.method)}
	if out.method == "" {
		out.method = "GET"
	}
	bodyNames := map[string]bool{}
	var template any
	if given(d.body) {
		var err error
		if template, err = decodedJSON(d.body); err != nil {
			return out, codeRefused
		}
		for name := range placeholders(template) {
			bodyNames[name] = true
		}
	}
	inPath := map[string]bool{}
	for _, m := range inputPlaceholder.FindAllStringSubmatch(d.path, -1) {
		inPath[m[1]] = true
	}
	where := func(p Param) string {
		switch {
		case p.In != "":
			return p.In
		case inPath[p.Name]:
			return "path"
		case bodyNames[p.Name]:
			return "body"
		}
		return "query"
	}

	bad := ""
	fill := func(escape func(string) string, segment bool) func(string) string {
		return func(m string) string {
			value, ok := values[m[1:len(m)-1]]
			switch {
			case !ok || len(value.texts) != 1 || segment && value.texts[0] == "":
				bad = codeValueMissing
			case segment && !onePathPart(value.texts[0]):
				bad = codeNotDeclared
			default:
				return escape(value.texts[0])
			}
			return m
		}
	}
	pathPart, queryPart, _ := strings.Cut(d.path, "?")
	pathPart = inputPlaceholder.ReplaceAllStringFunc(pathPart, fill(url.PathEscape, true))
	queryPart = inputPlaceholder.ReplaceAllStringFunc(queryPart, fill(url.QueryEscape, false))
	if bad != "" {
		return out, bad
	}
	query := url.Values{}
	for _, p := range c.Params {
		value, ok := values[p.Name]
		if !ok || inPath[p.Name] || where(p) != "query" {
			continue
		}
		if len(value.texts) == 0 {
			query.Add(p.Name, "")
		}
		for _, text := range value.texts {
			query.Add(p.Name, text)
		}
	}
	if d.bind != "" {
		query.Set(d.bind, d.bound)
	}
	out.path = pathPart
	switch {
	case queryPart != "" && len(query) > 0:
		out.path += "?" + queryPart + "&" + query.Encode()
	case queryPart != "":
		out.path += "?" + queryPart
	case len(query) > 0:
		out.path += "?" + query.Encode()
	}

	switch {
	case given(d.body):
		if obj, ok := template.(map[string]any); ok {
			if operation, _ := graphQLBody(d.body); operation {
				delete(obj, "result")
			}
		}
		filled, keep, code := fillBody(template, c, values, plan)
		if code != "" {
			return out, code
		}
		if keep {
			out.body = encodedBody(filled)
		}
	case d.method != "" && (out.method == "GET" || out.method == "HEAD"):
	default:
		members := map[string]any{}
		for _, p := range c.Params {
			if value, ok := values[p.Name]; ok && where(p) == "body" {
				members[p.Name] = value.body
			}
		}
		if len(members) > 0 {
			out.body = encodedBody(members)
		}
	}
	return out, ""
}

// onePathPart holds a value that goes into a path to the rule of a path: one
// segment of it, and none that walks it.
func onePathPart(s string) bool {
	return s != "." && !strings.Contains(s, "..") && !strings.ContainsAny(s, `/\%`) && !strings.ContainsFunc(s, unicode.IsControl)
}

// placeholders are the names a body's whole strings stand for.
func placeholders(v any) map[string]bool {
	out := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if m := wholePlaceholder.FindStringSubmatch(x); m != nil {
				out[m[1]] = true
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

// fillBody puts the values into a declared body. keep is false where the
// value stands for an input that was not given: it leaves what holds it.
func fillBody(v any, c Command, values map[string]callValue, plan any) (out any, keep bool, code string) {
	switch x := v.(type) {
	case string:
		m := wholePlaceholder.FindStringSubmatch(x)
		if m == nil {
			return x, true, ""
		}
		if path, ok := strings.CutPrefix(m[1], "plan."); ok {
			at := atPath(plan, path)
			if emptyValue(at) {
				return nil, false, codeValueMissing
			}
			return at, true, ""
		}
		if value, ok := values[m[1]]; ok {
			return value.body, true, ""
		}
		// An input that is not given leaves; a name of no input is text.
		if slices.ContainsFunc(c.Params, func(p Param) bool { return p.Name == m[1] }) {
			return nil, false, ""
		}
		return x, true, ""
	case []any:
		list := []any{}
		for _, e := range x {
			filled, keep, code := fillBody(e, c, values, plan)
			if code != "" {
				return nil, false, code
			}
			if keep {
				list = append(list, filled)
			}
		}
		return list, true, ""
	case map[string]any:
		obj := map[string]any{}
		for k, e := range x {
			filled, keep, code := fillBody(e, c, values, plan)
			if code != "" {
				return nil, false, code
			}
			if keep {
				obj[k] = filled
			}
		}
		return obj, true, ""
	}
	return v, true, ""
}

// encodedBody writes a body as JSON, its text as it is.
func encodedBody(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return nil
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// planStop is a condition on a plan's answer that ends the command.
type planStop struct {
	Path string          `json:"path"`
	Is   json.RawMessage `json:"is"`
	Not  json.RawMessage `json:"not"`
	Set  *bool           `json:"set"`
	With string          `json:"with"`
}

// holds says whether the condition holds for the plan's answer and the values
// sent, as zae holds it.
func (s planStop) holds(plan any, values map[string]callValue) bool {
	if s.With != "" && string(values[s.With].body) != "true" {
		return false
	}
	got := atPath(plan, s.Path)
	among := func(raw json.RawMessage) bool {
		v, err := decodedJSON(raw)
		if err != nil {
			return false
		}
		list, many := v.([]any)
		if !many {
			list = []any{v}
		}
		return slices.ContainsFunc(list, func(e any) bool { return wordOf(e) == wordOf(got) })
	}
	switch {
	case s.Set != nil:
		return somethingThere(got) == *s.Set
	case len(s.Is) > 0:
		return among(s.Is)
	case len(s.Not) > 0:
		return !among(s.Not)
	}
	return true
}

// namesValues says that the condition has a path and goes by is alone, with at
// least one value and none of them null: what a done has to be, as with not or
// set an answer that doesn't say would end a call as done.
func (s planStop) namesValues() bool {
	v, err := decodedJSON(s.Is)
	if err != nil {
		return false
	}
	list, many := v.([]any)
	if !many {
		list = []any{v}
	}
	return strings.TrimSpace(s.Path) != "" && len(list) > 0 && !slices.Contains(list, nil) && !given(s.Not) && s.Set == nil
}

// somethingThere says that a value is not null, empty, 0 or false.
func somethingThere(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// boundID is the form of an id a plan's answer binds a call with, and
// boundNumber that of one that is a number.
var (
	boundID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@=+-]{0,199}$`)
	boundNumber = regexp.MustCompile(`^[0-9]{1,200}$`)
)

// boundValue is what a plan's answer binds a call with.
func boundValue(at any) (string, bool) {
	switch id := at.(type) {
	case string:
		return id, boundID.MatchString(id)
	case json.Number:
		return id.String(), boundNumber.MatchString(id.String())
	}
	return "", false
}

// withoutSecrets is an answer without its secret paths, through every list on
// the way; an empty path is the whole answer.
func withoutSecrets(answer json.RawMessage, secrets []string) json.RawMessage {
	if len(secrets) == 0 {
		return answer
	}
	if !json.Valid(answer) || slices.Contains(secrets, "") {
		return json.RawMessage("null")
	}
	paths := [][]string{}
	for _, s := range secrets {
		paths = append(paths, strings.Split(s, "."))
	}
	return appendWithout(make([]byte, 0, len(answer)), answer, paths)
}

// appendWithout writes a JSON value without what stands at the paths.
func appendWithout(out, value []byte, paths [][]string) []byte {
	value = bytes.TrimSpace(value)
	if len(paths) == 0 || value[0] != '{' && value[0] != '[' {
		return append(out, value...)
	}
	first := true
	next := func() {
		if !first {
			out = append(out, ',')
		}
		first = false
	}
	out = append(out, value[0])
	runner.Parts(value, func(name, part []byte) {
		if name == nil {
			next()
			out = appendWithout(out, part, paths)
			return
		}
		var under [][]string
		is := runner.Name(name)
		for _, path := range paths {
			switch {
			case path[0] != is:
			case len(path) == 1:
				return
			default:
				under = append(under, path[1:])
			}
		}
		next()
		out = append(append(out, name...), ':')
		out = appendWithout(out, part, under)
	})
	return append(out, value[len(value)-1])
}
