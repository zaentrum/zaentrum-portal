package flow

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Problem is one thing about a flow that can be read but must not run as it
// stands: where it is and its code. A hint is a problem that keeps nothing from
// being published.
type Problem struct {
	Path string `json:"path"`
	Code string `json:"code"`
}

// Hint says that a code is a hint's.
func Hint(code string) bool { return code == "not-reached" || code == "short-limit" }

// Command is what a flow is held to of a command's declaration.
type Command struct {
	Inputs  map[string]bool `json:"inputs"` // by name, true where one is required
	Changes bool            `json:"changes"`
	Closed  string          `json:"closed"` // "not-open" or "not-a-read": not open to automations
	LetsGo  bool            `json:"letsGo"`
	Data    []string        `json:"data"`    // of title, file, log, person; nil: the command says nothing
	Secrets []string        `json:"secrets"` // paths of its answer
}

// Automation is what a flow that runs another is held to.
type Automation struct {
	Takes map[string]bool `json:"takes"` // by name, true where one is required
	// Declared is the line of takes[] of each, what a value written out for it
	// is held to; one that isn't there is held to nothing.
	Declared map[string]M `json:"declared,omitempty"`
	LetsGo   bool         `json:"letsGo"`
}

// NotYet are the kinds of start and step the platform does not run yet.
type NotYet struct {
	Starts []string `json:"starts"`
	Steps  []string `json:"steps"`
}

// Fact is what a flow is held to of a fact's declaration.
type Fact struct {
	Data []string `json:"data"` // as a command's
	// Fields are the paths its schema has, nil where there is none or it can't
	// be followed to its end: nothing is said of fields then. Open are the
	// paths under which any name may stand.
	Fields map[string]bool `json:"fields"`
	Open   []string        `json:"open"`
}

// has says that a path is one of the fact's.
func (f Fact) has(path string) bool {
	return f.Fields[path] || slices.ContainsFunc(f.Open, func(open string) bool {
		return open == "" || path == open || strings.HasPrefix(path, open+".")
	})
}

// Installation is what an installation offers, handed to the check. A list that
// is nil is not known, and nothing is held to it.
type Installation struct {
	Commands    map[string]Command    `json:"commands"`
	Automations map[string]Automation `json:"automations"`
	Points      map[string][]string   `json:"points"` // the decision points, each with its outcomes
	Facts       map[string]Fact       `json:"facts,omitempty"`
	// FactsUnsure: a service that may offer facts didn't answer, so a fact
	// that is not among them may be offered all the same.
	FactsUnsure bool   `json:"factsUnsure,omitempty"`
	NotYet      NotYet `json:"notYet"`
}

var (
	durationRe   = regexp.MustCompile(`^[1-9][0-9]{0,5}[smhd]$`)
	timeRe       = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	commandRe    = regexp.MustCompile(`^[a-z][a-z0-9-]*( [a-z][a-z0-9-]*){1,3}$`)
	factRe       = regexp.MustCompile(`^(\*|[a-z][a-z0-9-]*)(\.[a-z0-9-]+)+$`)
	automationRe = regexp.MustCompile(`^[a-z0-9-]+\.[a-z0-9-]+$`)
	// Why a run failed: an end says one of them.
	reasonRe   = regexp.MustCompile(`^(refused|no-answer|no-adapter|not-approved|command-changed|selection-changed|value-missing|answer-too-large|script-error|over-limit|not-declared|ended-early|runner-stopped)$`)
	languageRe = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?$`)
	tokenRe    = regexp.MustCompile(`\{\{|\}\}|\{([a-z0-9][a-z0-9-]*)((?:\.[A-Za-z0-9_-]+)*)\}|[{}]`)
	aloneRe    = regexp.MustCompile(`^\{[^{}]*\}$`)
	partRe     = regexp.MustCompile(`^(?:\*|([0-9]{1,2})(?:-([0-9]{1,2}))?)(?:/([1-9][0-9]?))?$`)
)

// The size a flow may have: its steps, how deep its frames stand and its code.
const (
	mostSteps   = 200
	mostDeep    = 4
	mostWritten = 256 * 1024
)

func schedule(s string) bool {
	f := strings.Split(s, " ")
	least, most := []int{0, 0, 1, 1, 0}, []int{59, 23, 31, 12, 6}
	if len(f) != 5 {
		return false
	}
	for i, x := range f {
		for _, p := range strings.Split(x, ",") {
			m := partRe.FindStringSubmatch(p)
			if m == nil {
				return false
			}
			if m[1] == "" {
				continue
			}
			a, _ := strconv.Atoi(m[1])
			b := a
			if m[2] != "" {
				b, _ = strconv.Atoi(m[2])
			}
			if a < least[i] || b > most[i] || a > b || (m[3] != "" && m[2] == "") {
				return false
			}
		}
	}
	return true
}

// ref is one value in braces: what it begins with and the path behind.
type ref struct {
	head string
	rest []string
}

// refs are the values a text names, and false where a brace stands alone.
func refs(s string) ([]ref, bool) {
	// By their places, and the list made once: a text may name values by the
	// ten thousand.
	all := tokenRe.FindAllStringSubmatchIndex(s, -1)
	out := make([]ref, 0, len(all))
	for _, m := range all {
		if m[2] >= 0 {
			var rest []string
			if m[4] < m[5] {
				rest = strings.Split(s[m[4]+1:m[5]], ".")
			}
			out = append(out, ref{s[m[2]:m[3]], rest})
		} else if m[1]-m[0] == 1 {
			return nil, false
		}
	}
	return out, true
}

// refs reads each text of a flow once, however often it is looked at.
func (g *graph) refs(s string) ([]ref, bool) {
	p, ok := g.parsed[s]
	if !ok {
		p.refs, p.ok = refs(s)
		g.parsed[s] = p
	}
	return p.refs, p.ok
}

func whole(v any) (int, bool) { f, ok := v.(float64); return int(f), ok && f == math.Trunc(f) }
func isText(v any) bool       { _, ok := v.(string); return ok }

func seconds(s string) int {
	n, _ := strconv.Atoi(s[:len(s)-1])
	return n * map[byte]int{'s': 1, 'm': 60, 'h': 3600, 'd': 86400}[s[len(s)-1]]
}

// inList says that x is one of the words of a list, "*" for every one.
func inList(list string, x any) bool {
	if list == "*" {
		return true
	}
	for _, w := range strings.FieldsFunc(list, func(r rune) bool { return r == ' ' || r == '|' }) {
		if x == any(w) {
			return true
		}
	}
	return false
}

// lineBreaks end a line for some reader.
const lineBreaks = "\n\r\v\f\u0085\u2028\u2029"

type checker struct {
	graph
	inst     *Installation
	out      []Problem
	settings map[string]bool
	data     *tracer               // where the data of a value comes from
	wrote    *tracer               // whether a model wrote it
	asked    []asking              // the decision points that start the flow, read at the first answer
	secrets  map[string][][]string // the paths each command declares secret, in their parts
	reach    int                   // the parts of the longest of them
	walked   map[string]part       // what an item of an each is, followed once
}

// asking is a decision point that starts the flow: the steps of the top level it
// leads to, its outcomes and the services it is of.
type asking struct {
	leads    map[string]bool
	outcomes []string
	services []string
}

func (c *checker) say(path, code string) { c.out = append(c.out, Problem{path, code}) }

// goal holds an exit, and where a frame begins, to a step of the same level.
func (c *checker) goal(path, to string, l *level) {
	if l.has[to] {
		return
	}
	if _, ok := c.at[to]; ok {
		c.say(path, "level")
	} else {
		c.say(path, "no-step")
	}
}

// source holds one value to Where a value comes from, read at here.
func (c *checker) source(path string, r ref, here []place) {
	switch r.head {
	case "start":
		return
	case "setting":
		if len(r.rest) != 1 || !c.settings[r.rest[0]] {
			c.say(path, "no-setting")
		}
		return
	case "run":
		if len(r.rest) != 1 || (r.rest[0] != "id" && r.rest[0] != "began") {
			c.say(path, "form")
		}
		return
	}
	frames := map[string]bool{} // the eaches the value is read in
	for _, p := range here {
		if f := p.level.frame; f != "" && c.at[f].step["kind"] == "each" {
			frames[f] = true
		}
	}
	if r.head == "item" || r.head == "index" {
		if len(frames) == 0 || (r.head == "index" && len(r.rest) > 0) {
			c.say(path, "no-item")
		}
		return
	}
	s, ok := c.at[r.head]
	if !ok {
		c.say(path, "no-step")
		return
	}
	if frames[r.head] && len(r.rest) > 0 && (r.rest[0] == "item" || r.rest[0] == "index") {
		return
	}
	// Outside its frame an each answers these alone: anything else is of one of
	// its items.
	if s.step["kind"] == "each" && !frames[r.head] && (len(r.rest) == 0 || !inList("results done failed left reason", r.rest[0])) {
		c.say(path, "inside")
		return
	}
	if !here[0].self || here[0].at != r.head {
		if why := c.unread(r.head, here); why != "" {
			c.say(path, why)
			return
		}
	}
	// Nothing stands under why a step failed, and a flow step answers the run
	// and how it ended alone.
	n := len(r.rest)
	if (n > 1 && r.rest[0] == "reason") || (s.step["kind"] == "flow" && n > 0 && (n > 1 || !inList("run state reason", r.rest[0]))) {
		c.say(path, "missing")
	}
}

// part is a place in a command's answer: the command, and the path into the
// answer as far as a secret of any command reaches.
type part struct {
	command string
	path    []string
}

// items is what an item of an each is, through the lists it walks. Each each is
// followed once: values may name each other in a circle, which is of no answer.
func (c *checker) items(each string) part {
	if p, ok := c.walked[each]; ok {
		return p
	}
	c.walked[each] = part{}
	list := str(c.at[each].step["in"])
	rs, ok := c.refs(list)
	if !ok || len(rs) != 1 || !aloneRe.MatchString(list) {
		return part{}
	}
	p, rest := c.named(rs[0].head, rs[0].rest, c.at[each].each)
	p.path = append(slices.Clip(p.path), rest...)
	if len(p.path) > c.reach {
		p.path = p.path[:c.reach]
	}
	c.walked[each] = p
	return p
}

// named is the part of a command's answer a value begins at, and the path behind
// it; no command where it names none.
func (c *checker) named(head string, rest []string, each string) (part, []string) {
	if head == "item" {
		if each == "" {
			return part{}, nil
		}
		return c.items(each), rest
	}
	s, ok := c.at[head]
	if !ok {
		return part{}, nil
	}
	switch s.step["kind"] {
	case "each":
		if len(rest) > 0 && rest[0] == "item" {
			return c.items(head), rest[1:]
		}
	case "action":
		return part{command: str(s.step["command"])}, rest
	}
	return part{}, nil
}

// secret says that a value names what its command declares secret, itself or
// through the list an each walks.
func (c *checker) secret(head string, rest []string, each string) bool {
	if c.reach == 0 {
		return false
	}
	p, rest := c.named(head, rest, each)
	return slices.ContainsFunc(c.secrets[p.command], func(secret []string) bool {
		if len(secret) > len(p.path)+len(rest) {
			return false
		}
		for i, x := range secret {
			if i < len(p.path) && p.path[i] != x || i >= len(p.path) && rest[i-len(p.path)] != x {
				return false
			}
		}
		return true
	})
}

// value holds the values a text names; here is nil where the value is fixed.
func (c *checker) value(path string, v any, here []place) {
	if !isText(v) {
		return
	}
	rs, ok := c.refs(str(v))
	if !ok {
		c.say(path, "form")
		return
	}
	for _, r := range rs {
		if here == nil {
			c.say(path, "fixed")
			return
		}
		c.source(path, r, here)
		each := ""
		for _, p := range here {
			if f := p.level.frame; f != "" && c.at[f].step["kind"] == "each" {
				each = f
				break
			}
		}
		if c.secret(r.head, r.rest, each) {
			c.say(path, "secret")
		}
	}
}

// form holds a value to the form the table gives its field.
func (c *checker) form(path, name string, v any, here []place, kind string) {
	s, text := v.(string)
	if n, ok := strings.CutSuffix(name, "+"); ok {
		if text && strings.Contains(s, "{") {
			if aloneRe.MatchString(s) {
				c.value(path, v, here)
			} else {
				c.say(path, "form")
			}
			return
		}
		name = n
	}
	// Where data leaves the platform is fixed, or what an admin set.
	if n, ok := strings.CutSuffix(name, "+setting"); ok {
		if text && strings.Contains(s, "{") {
			switch rs, ok := c.refs(s); {
			case ok && len(rs) == 1 && rs[0].head == "setting" && aloneRe.MatchString(s):
				c.value(path, v, here)
			case ok && len(rs) > 0:
				c.say(path, "fixed")
			default:
				c.say(path, "form")
			}
			return
		}
		name = n
	}
	// Behind a text's length, or a duration's longest, a kind of step may stand:
	// a text is a value in it, a duration has a longest of its own.
	k := append(strings.Split(name, ":"), "", "")
	yes := func(ok bool, code string) {
		if !ok {
			c.say(path, code)
		}
	}
	a, _ := strconv.Atoi(k[1])
	b, _ := strconv.Atoi(k[2])
	switch k[0] {
	case "text", "long":
		if !text || s == "" || (k[0] == "text" && strings.ContainsAny(s, lineBreaks)) {
			c.say(path, "form")
		} else if k[0] == "long" { // a script
			yes(len(s) <= a, "range") // in bytes
			yes(!hasHidden(s), "hidden-sign")
		} else {
			yes(utf8.RuneCountInString(s) <= a, "range")
			if kind != "" && k[2] == kind {
				c.value(path, v, here)
			}
		}
	case "word":
		yes(text && slices.Contains(strings.Split(k[1], "|"), s), "form")
	case "bool":
		_, ok := v.(bool)
		yes(ok, "form")
	case "number":
		_, ok := v.(float64)
		yes(ok, "form")
	case "int":
		if n, ok := whole(v); !ok {
			c.say(path, "form")
		} else {
			yes(n >= a && n <= b, "range")
		}
	case "duration":
		if !text || !durationRe.MatchString(s) {
			c.say(path, "form")
		} else if k[1] != "" {
			longest := k[1]
			if kind == k[2] {
				longest = k[3]
			}
			yes(seconds(s) <= seconds(longest), "range")
		}
	case "time":
		yes(text && timeRe.MatchString(s), "form")
	case "schedule":
		yes(text && schedule(s), "form")
	case "command":
		yes(text && commandRe.MatchString(s), "form")
	case "fact":
		yes(text && factRe.MatchString(s), "form")
	case "automation":
		yes(text && automationRe.MatchString(s), "form")
	case "setting":
		yes(v != nil, "form")
	case "step", "first":
		yes(text, "form")
	case "value":
		c.value(path, v, here)
	case "fixed":
		c.value(path, v, nil)
	default:
		panic("flow: shape.json names a form nothing holds a value to: " + name)
	}
}

// called holds a command to what the installation offers, and to nothing that
// lets something go beside a model step.
func (c *checker) called(path string, v any) {
	name, ok := v.(string)
	if !ok || !commandRe.MatchString(name) || c.inst == nil || c.inst.Commands == nil {
		return
	}
	d, ok := c.inst.Commands[name]
	switch {
	case !ok:
		c.say(path, "not-offered")
	case d.Closed != "":
		c.say(path, d.Closed)
	case d.LetsGo && c.models:
		c.say(path, "lets-go")
	}
}

// published holds a fact to one the installation offers.
func (c *checker) published(path string, v any) {
	name, ok := v.(string)
	if !ok || !factRe.MatchString(name) || c.inst.Facts == nil || c.inst.FactsUnsure {
		return
	}
	if _, offered := c.inst.Facts[name]; !offered {
		c.say(path, "not-offered")
	}
}

// field holds a key of where to a path of names with dots, and to one the
// fact's schema has.
func (c *checker) field(path, fact, key string) {
	if slices.Contains(strings.Split(key, "."), "") {
		c.say(path, "form")
		return
	}
	if c.inst == nil {
		return
	}
	if f, offered := c.inst.Facts[fact]; offered && f.Fields != nil && !f.has(key) {
		c.say(path, "not-offered")
	}
}

// typed holds a parameter's or an input's limits and default to its type.
func (c *checker) typed(path string, p M) {
	typ := str(p["type"])
	is := func(v any) bool {
		s, text := v.(string)
		switch typ {
		case "int":
			_, ok := whole(v)
			return ok
		case "percent":
			n, ok := whole(v)
			return ok && n >= 0 && n <= 100
		case "bool":
			_, ok := v.(bool)
			return ok
		case "duration":
			return text && durationRe.MatchString(s)
		case "time":
			return text && timeRe.MatchString(s)
		}
		return text
	}
	number := func(v any) float64 {
		if s, ok := v.(string); ok {
			return float64(seconds(s))
		}
		f, _ := v.(float64)
		return f
	}
	ranged := typ == "int" || typ == "percent" || typ == "duration"
	for _, k := range []string{"least", "most"} {
		v, ok := p[k]
		switch {
		case !ok:
		case typ == "text" && k == "most":
			if n, ok := whole(v); !ok {
				c.say(path+"/"+k, "form")
			} else if n < 1 {
				c.say(path+"/"+k, "range")
			}
		case !ranged:
			c.say(path+"/"+k, "not-here")
		case !is(v):
			c.say(path+"/"+k, "form")
		}
	}
	if l, h := p["least"], p["most"]; ranged && l != nil && h != nil && is(l) && is(h) && number(l) > number(h) {
		c.say(path+"/least", "range")
	}
	vs, has := p["values"]
	if has && typ != "choice" {
		c.say(path+"/values", "not-here")
	}
	if typ == "choice" && len(items(vs)) == 0 {
		c.say(path+"/values", "missing")
	}
	d := p["default"]
	if d == nil {
		return
	}
	if !is(d) {
		c.say(path+"/default", "form")
		return
	}
	switch {
	case ranged:
		l, lok := p["least"]
		h, hok := p["most"]
		if (lok && is(l) && number(d) < number(l)) || (hok && is(h) && number(d) > number(h)) {
			c.say(path+"/default", "range")
		}
	case typ == "choice" && has:
		if !slices.Contains(items(vs), d) {
			c.say(path+"/default", "range")
		}
	case typ == "text":
		if n, ok := whole(p["most"]); ok && n > 0 && utf8.RuneCountInString(str(d)) > n {
			c.say(path+"/default", "range")
		}
	}
}

// held are the services of the data among from that stays with its service: of a
// command that says nothing of its data, or holds a person. Who answered an ask
// is of none, "", and so goes into no service's command.
func (c *checker) held(from map[origin]bool) []string {
	out := []string{}
	for o := range from {
		if o.fact {
			continue
		}
		if o.person {
			out = append(out, "")
			continue
		}
		if d := c.inst.Commands[o.name]; d.Data == nil || slices.Contains(d.Data, "person") {
			out = append(out, service(o.name))
		}
	}
	return out
}

// foreign says that data of from may not go into one of the commands: what
// stays with its service goes into no command of another.
func (c *checker) foreign(from map[origin]bool, commands []string) bool {
	if c.inst == nil {
		return false
	}
	services := c.held(from)
	for _, command := range commands {
		if _, offered := c.inst.Commands[command]; !offered {
			continue
		}
		if slices.ContainsFunc(services, func(s string) bool { return s != service(command) }) {
			return true
		}
	}
	return false
}

// wroteIn says that a text a model wrote is among the values in v, itself or as
// a script made of it.
func (c *checker) wroteIn(step M, v any) bool {
	return c.wrote.value(v, c.at[str(step["id"])].each).text
}

// input holds an entry of "with": where its values come from. Another
// automation is given nothing that stays with its service, so that its run has
// nothing to remember; a command is given nothing of another service's. Neither
// is given a text a model wrote.
func (c *checker) input(path string, step M, v any) {
	each := c.at[str(step["id"])].each
	switch step["kind"] {
	case "flow":
		if c.inst != nil && len(c.held(c.data.value(v, each).from)) > 0 {
			c.say(path, "other-service")
		}
	case "action":
		if c.foreign(c.data.value(v, each).from, []string{str(step["command"])}) {
			c.say(path, "other-service")
		}
	default:
		return
	}
	if c.wroteIn(step, v) {
		c.say(path, "model-text")
	}
}

// handed holds a script's calls to what the script holds: the answers of the
// steps before it, and of its own calls, go into no command they may not go
// into, and no text of a model is handed to a script that calls.
func (c *checker) handed(path string, step M) {
	calls := []string{}
	for _, call := range items(step["calls"]) {
		calls = append(calls, str(call))
	}
	if step["kind"] != "script" || len(calls) == 0 {
		return
	}
	id := str(step["id"])
	if c.inst != nil {
		from := c.data.of(c.data.given(id)).from
		for _, call := range calls {
			c.data.command(from, call)
		}
		if c.foreign(from, calls) {
			c.say(path, "other-service")
		}
	}
	if c.wrote.of(c.wrote.given(id)).text {
		c.say(path, "model-text")
	}
}

// answered holds what an answer step gives a decision point: the reason carries
// nothing that stays with another service than the point's, the outcome is one of
// the point's, and no text of a model is in either.
func (c *checker) answered(path, key string, step M, v any) {
	if step["kind"] != "answer" {
		return
	}
	id := str(step["id"])
	if key == "reason" && c.inst != nil {
		if held := c.held(c.data.value(v, c.at[id].each).from); len(held) > 0 && c.strays(id, held) {
			c.say(path, "other-service")
		}
	}
	if c.wroteIn(step, v) {
		c.say(path, "model-text")
	}
	outcome, ok := v.(string)
	if key != "outcome" || !ok || c.inst == nil {
		return
	}
	for _, a := range c.askings() {
		if a.leads[id] && len(a.outcomes) > 0 && !slices.Contains(a.outcomes, outcome) {
			c.say(path, "no-outcome")
			return
		}
	}
}

// strays says that an answer of the step id takes data of one of the services to
// a decision point of another.
func (c *checker) strays(id string, services []string) bool {
	return slices.ContainsFunc(c.askings(), func(a asking) bool {
		return a.leads[id] && slices.ContainsFunc(a.services, func(to string) bool {
			return slices.ContainsFunc(services, func(s string) bool { return s != to })
		})
	})
}

// askings are the decision points that start the flow, each once for where it
// leads.
func (c *checker) askings() []asking {
	if c.asked != nil {
		return c.asked
	}
	out, seen := []asking{}, map[[2]string]bool{}
	for _, s := range c.starts {
		s := s.(M)
		point, next := str(s["point"]), str(s["next"])
		if s["kind"] != "point" || seen[[2]string{point, next}] {
			continue
		}
		seen[[2]string{point, next}] = true
		a := asking{leads: reached(c.top, []string{next})}
		if c.inst != nil {
			a.outcomes, a.services = c.outcomes(point), c.services(point)
		}
		out = append(out, a)
	}
	c.asked = out
	return out
}

// services are those a decision point is of: its first part, and of "*.<name>"
// those of every point of that name. One nobody knows is of "", which no data is.
func (c *checker) services(point string) []string {
	name, every := strings.CutPrefix(point, "*.")
	if !every {
		of, _, _ := strings.Cut(point, ".")
		return []string{of}
	}
	out := []string{}
	for _, p := range sorted(c.inst.Points) {
		if of, n, _ := strings.Cut(p, "."); n == name {
			out = append(out, of)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// outcomes are those of a decision point, and of "*.<name>" those of every
// addon's point of that name; none where the installation knows of none.
func (c *checker) outcomes(point string) []string {
	name, every := strings.CutPrefix(point, "*.")
	if !every {
		return c.inst.Points[point]
	}
	out := []string{}
	for _, p := range sorted(c.inst.Points) {
		if _, of, _ := strings.Cut(p, "."); of == name {
			out = append(out, c.inst.Points[p]...)
		}
	}
	return out
}

// object holds one entry of a type to the table. here is where its values are
// read from, l the level its exits lead in.
func (c *checker) object(typ string, o M, path string, here []place, l *level) {
	known := true
	for _, f := range shape[typ] {
		if f.name == "kind" {
			known = inList(strings.TrimPrefix(f.form, "word:"), o["kind"])
		}
	}
	var within *level
	if _, ok := o["steps"]; ok && typ == "step" {
		within = c.inner[str(o["id"])]
	}
	for _, f := range shape[typ] {
		key, name := f.name, f.form
		at := key
		if path != "" {
			at = path + "/" + key
		}
		v, ok := o[key]
		if !ok {
			if f.needs == "*" || (known && f.needs != "" && inList(f.needs, o["kind"])) {
				switch {
				case typ == "flow" && key == "starts":
					c.say(at, "no-start")
				case typ == "flow" && key == "steps":
					c.say(at, "no-steps")
				default:
					c.say(at, "missing")
				}
			}
			continue
		}
		if known && f.takes != "" && !inList(f.takes, o["kind"]) {
			c.say(at, "not-here")
			continue
		}
		if !known && f.takes != "" {
			continue
		}
		k := append(strings.Split(f.how, ":"), "", "")
		what, sub, by := k[0], k[1], k[2]
		switch what {
		case "scalar":
			if name == "" {
				continue
			}
			mine := here
			if key == "gives" && within != nil {
				mine = append([]place{{level: within}}, here...)
			}
			c.form(at, name, v, mine, str(o["kind"]))
			if c.inst != nil {
				if key == "kind" && ((typ == "start" && slices.Contains(c.inst.NotYet.Starts, str(v))) ||
					(typ == "step" && slices.Contains(c.inst.NotYet.Steps, str(v)))) {
					c.say(at, "not-yet")
				}
				if _, ok := c.inst.Points[str(v)]; !ok && typ == "start" && key == "point" && c.inst.Points != nil &&
					factRe.MatchString(str(v)) && !strings.HasPrefix(str(v), "*.") {
					c.say(at, "no-point")
				}
				if typ == "step" && key == "command" {
					c.called(at, v)
				}
				if key == "fact" {
					c.published(at, v)
				}
				if typ == "step" && key == "flow" && c.inst.Automations != nil && automationRe.MatchString(str(v)) {
					if a, ok := c.inst.Automations[str(v)]; !ok {
						c.say(at, "no-automation")
					} else if a.LetsGo && c.models {
						c.say(at, "lets-go")
					}
				}
			}
			if typ == "step" && (key == "outcome" || key == "reason") {
				c.answered(at, key, o, v)
			}
			if !isText(v) {
				continue
			}
			if name == "step" && l != nil {
				c.goal(at, str(v), l)
			}
			if name == "first" {
				switch {
				case typ == "branch":
					c.goal(at, str(v), l)
				case within != nil:
					c.goal(at, str(v), within)
				default:
					c.goal(at, str(v), &level{})
				}
			}
		case "scalars":
			for _, x := range items(v) {
				c.form(at, name, x, here, "")
				if key == "calls" {
					c.called(at, x)
				}
			}
			if key == "calls" {
				c.handed(at, o)
			}
		case "object":
			mine := here
			if sub == "progress" && here != nil {
				mine = slices.Clone(here)
				mine[0].self = true
			}
			c.object(sub, v.(M), at, mine, l)
		case "map":
			if n, _ := strconv.Atoi(sub); n > 0 && len(v.(M)) > n {
				c.say(at, "range")
			}
			one := name
			if name == "values" {
				one = "value"
			}
			for _, x := range sorted(v.(M)) {
				p, e := at+"/"+seg(x), v.(M)[x]
				list, many := e.([]any)
				// An input that is null is not there, and neither is an empty one of a command.
				if typ == "step" && key == "with" && (e == nil || o["kind"] == "action" && (e == any("") || many && len(list) == 0)) {
					c.say(p, "missing")
					continue
				}
				if n, ok := strings.CutPrefix(name, "texts:"); ok {
					if !languageRe.MatchString(x) || many {
						c.say(p, "form")
					} else {
						c.form(p, "text:"+n, e, here, "")
					}
				} else if many {
					for _, y := range list {
						c.form(p, one, y, here, "")
					}
				} else {
					c.form(p, one, e, here, "")
				}
				if typ == "step" && key == "with" {
					c.input(p, o, e)
				}
				if key == "where" {
					c.field(p, str(o["fact"]), x)
				}
				// What is shown to admins holds no text of a model.
				if typ == "step" && key == "show" && c.wroteIn(o, e) {
					c.say(p, "model-text")
				}
			}
		case "list":
			es := items(v)
			if len(es) == 0 {
				switch {
				case sub == "step":
					c.say(at, "no-steps")
				case typ == "flow" && sub == "start":
					c.say(at, "no-start")
				default:
					c.say(at, "missing")
				}
				continue
			}
			if sub == "branch" && (len(es) < 2 || len(es) > 10) {
				c.say(at, "range")
			}
			for _, x := range es {
				e := x.(M)
				p := at + "/" + seg(str(e[by]))
				switch sub {
				case "step":
					id := str(e["id"])
					mine := []place{{level: c.at[id].level, at: id}}
					if typ != "flow" {
						mine = append(mine, here...)
					}
					c.object(sub, e, p, mine, c.at[id].level)
				case "branch":
					c.object(sub, e, p, here, c.inner[str(o["id"])+"/"+str(e["name"])])
				case "start":
					c.object(sub, e, p, nil, c.top)
				default:
					c.object(sub, e, p, here, l)
				}
			}
		}
	}
	c.together(typ, o, path, l)

	alone := func(l *level, from []string, p string) {
		r := reached(l, from)
		for _, id := range l.ids {
			if !r[id] {
				c.say(p+"/"+seg(id), "not-reached")
			}
		}
	}
	_, steps := o["steps"]
	if typ == "flow" && steps {
		from := []string{}
		for _, s := range items(o["starts"]) {
			from = append(from, str(s.(M)["next"]))
		}
		alone(c.top, from, "steps")
	}
	if within != nil {
		alone(within, []string{str(o["first"])}, path+"/steps")
	}
	if typ == "branch" && steps {
		alone(l, []string{str(o["first"])}, path+"/steps")
	}
}

// together holds what the fields of one entry say to one another.
func (c *checker) together(typ string, o M, path string, l *level) {
	has := func(keys ...string) int {
		n := 0
		for _, k := range keys {
			if _, ok := o[k]; ok {
				n++
			}
		}
		return n
	}
	switch typ {
	case "parameter", "take":
		c.typed(path, o)
	case "field":
		// A step's reason is the runner's word, never a part of an answer.
		if o["name"] == "reason" {
			c.say(path, "name")
		}
		if !inList("choice number text", o["type"]) {
			return
		}
		for _, k := range []string{"least", "most"} {
			v, ok := o[k]
			if !ok {
				continue
			}
			if f, ok := whole(v); o["type"] == "text" && k == "most" && ok && f < 1 {
				c.say(path+"/"+k, "range")
			}
			if o["type"] == "choice" || (o["type"] == "text" && k == "least") {
				c.say(path+"/"+k, "not-here")
			} else if f, ok := v.(float64); o["type"] == "text" && ok && f != math.Trunc(f) {
				c.say(path+"/"+k, "form")
			}
		}
		c.ordered(path, o["type"] == "number", o)
		if has("values") > 0 && o["type"] != "choice" {
			c.say(path+"/values", "not-here")
		}
		if o["type"] == "choice" && len(items(o["values"])) == 0 {
			c.say(path+"/values", "missing")
		}
	case "case":
		if o["name"] == "otherwise" {
			c.say(path, "name")
		}
		if n := has("is", "not", "set") + min(has("least", "most"), 1); n > 1 {
			c.say(path, "several")
		} else if n == 0 {
			c.say(path, "missing")
		}
		// A list of no values holds against nothing.
		for _, k := range []string{"is", "not"} {
			if l, ok := o[k].([]any); ok && len(l) == 0 {
				c.say(path+"/"+k, "missing")
			}
		}
		c.ordered(path, true, o)
	case "step":
		switch o["kind"] {
		case "wait":
			if n := has("for", "until", "fact"); n > 1 {
				c.say(path, "several")
			} else if n == 0 {
				c.say(path, "missing")
			}
			if has("fact") == 0 {
				for _, k := range []string{"where", "limit", "late"} {
					if has(k) > 0 {
						c.say(path+"/"+k, "not-here")
					}
				}
			}
		case "end":
			if has("outcome") > 0 && o["outcome"] != "done" && o["outcome"] != "failed" {
				c.say(path+"/outcome", "form")
			}
			if o["outcome"] == "failed" && has("reason") == 0 {
				c.say(path+"/reason", "missing")
			}
			if o["outcome"] == "failed" && has("reason") > 0 && !reasonRe.MatchString(str(o["reason"])) {
				c.say(path+"/reason", "form")
			}
			if o["outcome"] == "done" && has("reason") > 0 {
				c.say(path+"/reason", "not-here")
			}
		case "answer":
			if l.frame != "" {
				c.say(path, "level")
			}
		}
		c.inputs(o, path)
		// A limit that is over before the second try: a hint. The first pause is a
		// minute where nothing says it.
		if o["kind"] == "action" || (o["kind"] == "flow" && has("retry") > 0) {
			var pause any = "1m"
			if r, ok := o["retry"].(M); ok {
				if w, ok := r["wait"]; ok {
					pause = w
				}
			}
			if limit, p := str(o["limit"]), str(pause); durationRe.MatchString(limit) && durationRe.MatchString(p) && seconds(limit) < seconds(p) {
				c.say(path+"/limit", "short-limit")
			}
		}
	}
}

// ordered holds least to most, where both are numbers as they are written.
func (c *checker) ordered(path string, numbers bool, o M) {
	l, lok := o["least"].(float64)
	h, hok := o["most"].(float64)
	if numbers && lok && hok && l > h {
		c.say(path+"/least", "range")
	}
}

// inputs holds "with" to what the command or the automation declares, and a
// value written out for another automation to that input's type, choices and
// range.
func (c *checker) inputs(step M, path string) {
	if c.inst == nil {
		return
	}
	var takes map[string]bool
	var declared map[string]M
	var ok bool
	switch step["kind"] {
	case "action":
		var d Command
		d, ok = c.inst.Commands[str(step["command"])]
		takes = d.Inputs
	case "flow":
		var a Automation
		a, ok = c.inst.Automations[str(step["flow"])]
		takes, declared = a.Takes, a.Declared
	}
	if !ok {
		return
	}
	given, _ := step["with"].(M)
	for _, k := range sorted(given) {
		if _, ok := takes[k]; !ok {
			c.say(path+"/with/"+seg(k), "no-such-input")
		} else if take, v := declared[k], given[k]; take != nil && v != nil { // null is "missing" already
			if code := written(take, v); code != "" {
				c.say(path+"/with/"+seg(k), code)
			}
		}
	}
	for _, k := range sorted(takes) {
		if _, ok := given[k]; takes[k] && !ok {
			c.say(path+"/with/"+seg(k), "missing")
		}
	}
}

// Check is the problems and hints of a definition as Parse or Decode gave it, in
// the order every reader finds them. inst may be nil: then nothing is held to an
// installation.
func Check(d Definition, inst *Installation) []Problem {
	c := &checker{graph: newGraph(d), inst: inst, out: []Problem{}, settings: map[string]bool{}}
	// The size before anything else: a flow past it has that problem alone, as
	// what the rest costs grows with it. The code is written only of a flow that
	// is in order by its steps and frames.
	if c.count > mostSteps || c.deepest > mostDeep || len(Write(d)) > mostWritten {
		return []Problem{{"steps", "too-large"}}
	}
	var known map[string]Command
	if inst != nil {
		known = inst.Commands
	}
	c.data, c.wrote = c.tracer(known, false), c.tracer(known, true)
	c.secrets, c.walked = map[string][][]string{}, map[string]part{}
	for name, command := range known {
		for _, secret := range command.Secrets {
			parts := strings.Split(secret, ".")
			c.secrets[name] = append(c.secrets[name], parts)
			c.reach = max(c.reach, len(parts))
		}
	}
	for _, p := range items(d["parameters"]) {
		c.settings[str(p.(M)["name"])] = true
	}
	c.object("flow", d, "", nil, nil)
	return c.out
}

// Found is a problem at its line of the code, 0 where no entry stands there, and
// the step it is in, "" outside every step.
type Found struct {
	Line int    `json:"line"`
	Step string `json:"step,omitempty"`
	Path string `json:"path"`
	Code string `json:"code"`
	// Of a script that can't be read: the line of its own code, 0 where that is
	// nowhere, and what the language says.
	At      int    `json:"at,omitempty"`
	Details string `json:"details,omitempty"`
}

// Locate places each problem in the code the definition was read from.
func Locate(problems []Problem, lines Lines) []Found {
	out := make([]Found, len(problems))
	for i, p := range problems {
		out[i] = Found{Line: lines.Near(p.Path), Step: stepOf(p.Path), Path: p.Path, Code: p.Code}
	}
	return out
}

// stepOf is the id of the innermost step a path is in.
func stepOf(path string) string {
	parts := strings.Split(path, "/")
	step := ""
	for i := 0; i+1 < len(parts) && parts[i] == "steps"; {
		step = parts[i+1]
		i += 2
		if i+2 < len(parts) && parts[i] == "branches" {
			i += 2
		}
	}
	return step
}
