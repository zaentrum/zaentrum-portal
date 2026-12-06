package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// The capability descriptor, versions 1 and 2, as portal-api reads it.
//
// A descriptor is data a service serves about itself, and a service may say
// anything. So what goes into the discovery document is decided here and
// never by the descriptor: which service is the platform's, under which app
// an addon is reached, and whether a descriptor is kept at all. The rules
// that decide the last are in this file; clidiscovery.go reads the
// descriptors and writes the documents.

const (
	// wellKnownCapability is where a descriptor of version 1 is served.
	// Versioned with the service image on purpose: a deployed service declares
	// its own surface, so the CLI can never describe an unshipped platform.
	wellKnownCapability = "/.well-known/zaentrum-capability.json"
	// wellKnownCapabilityV2 is where a descriptor of version 2 is served: a
	// path of its own, beside version 1's and never in its place. A portal-api
	// that knows version 1 alone reads every descriptor as one of version 1,
	// and would hand a command of version 2 to every CLI as a bare call; at a
	// path it never reads, it sees none.
	wellKnownCapabilityV2 = "/.well-known/zaentrum-capability-v2.json"
)

// capabilityVersion is the newest version of the descriptor this aggregator
// knows. A CLI is answered with the version it asks for or an older one.
const capabilityVersion = 2

// Descriptor is a capability descriptor of version 1 or 2, mirrored by the
// zae client; docs/extending/cli.md in the front-door repository is the
// published contract. Version 1's fields come first and in the order they
// always had, and everything version 2 adds is left out when empty, so a
// descriptor of version 1 is encoded as it always was: an installed addon's
// recorded manifest keeps its hash.
type Descriptor struct {
	// CapabilityVersion is 2 for a descriptor of version 2. One without the
	// field is of version 1.
	CapabilityVersion int    `json:"capabilityVersion,omitempty"`
	Service           string `json:"service"`
	Kind              string `json:"kind"` // platform | addon — written by portal-api in a document
	Version           string `json:"version,omitempty"`
	// ProxyKey is the app-registry key the portal proxies this service under
	// (/api/portal/apps/<key>/…). In a document it is the key of the app the
	// descriptor was read at, whatever the descriptor says.
	ProxyKey string `json:"proxyKey,omitempty"`
	// Base is a platform service's path on the instance's own origin, under
	// which its commands' paths lie. Only a platform service names one, and
	// only its own.
	Base     string    `json:"base,omitempty"`
	Commands []Command `json:"commands,omitempty"`
	Checks   []Check   `json:"checks,omitempty"`
	Topics   []string  `json:"topics,omitempty"`
	// Components are the workloads an addon consists of; Setup is where it
	// reports whether it is configured. Both optional — see addons.go.
	Components []ManifestComponent `json:"components,omitempty"`
	Setup      *ManifestSetup      `json:"setup,omitempty"`
	// UI is what the addon contributes to the portal and product apps; the
	// platform materialises it into registry rows on install (addons.go).
	UI *ManifestUI `json:"ui,omitempty"`
}

// Command is one declared command. Name, Summary, Method, Path and Role are
// version 1's; the rest is what version 2 adds. What portal-api only passes
// on stays as the service wrote it; what a rule reads is read where the rule
// is (rules below).
type Command struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Role    string `json:"role,omitempty"`

	Params  []Param         `json:"params,omitempty"`
	Body    json.RawMessage `json:"body,omitempty"`
	Confirm json.RawMessage `json:"confirm,omitempty"`
	Output  json.RawMessage `json:"output,omitempty"`
	Page    json.RawMessage `json:"page,omitempty"`
	Wait    json.RawMessage `json:"wait,omitempty"`
	Timeout json.RawMessage `json:"timeout,omitempty"`
}

// Param is one input of a command of version 2.
type Param struct {
	Name       string          `json:"name"`
	In         string          `json:"in,omitempty"`   // path | query | body
	Type       string          `json:"type,omitempty"` // string | int | bool | list | file
	Required   bool            `json:"required,omitempty"`
	Summary    string          `json:"summary,omitempty"`
	Values     json.RawMessage `json:"values,omitempty"`
	Default    json.RawMessage `json:"default,omitempty"`
	Positional bool            `json:"positional,omitempty"`
	Secret     bool            `json:"secret,omitempty"`
	Clear      json.RawMessage `json:"clear,omitempty"`
}

// Check is one declared check: a read `zae doctor --sign-in` makes. Role is
// version 2's: who may run it.
type Check struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Role string `json:"role,omitempty"`
}

// asVersion1 leaves of a descriptor what version 1 declares. A descriptor
// served at the path of version 1, or one that names no version, is read so:
// whatever else it holds was never part of it.
func (d *Descriptor) asVersion1() {
	d.CapabilityVersion = 0
	for i := range d.Commands {
		c := &d.Commands[i]
		c.Params, c.Body, c.Confirm, c.Output, c.Page, c.Wait, c.Timeout = nil, nil, nil, nil, nil, nil, nil
	}
	for i := range d.Checks {
		d.Checks[i].Role = ""
	}
}

// dropNulls takes a JSON null for what it says: nothing. So `"default": null`
// declares no default, and is not passed on as one.
func (d *Descriptor) dropNulls() {
	null := func(raw *json.RawMessage) {
		if bytes.Equal(bytes.TrimSpace(*raw), []byte("null")) {
			*raw = nil
		}
	}
	for i := range d.Commands {
		c := &d.Commands[i]
		for _, raw := range []*json.RawMessage{&c.Body, &c.Confirm, &c.Output, &c.Page, &c.Wait, &c.Timeout} {
			null(raw)
		}
		for j := range c.Params {
			p := &c.Params[j]
			null(&p.Values)
			null(&p.Default)
			null(&p.Clear)
		}
	}
}

// platformService is a service of the platform itself that declares
// commands. portal-api knows each in its code — by its name, where it is
// reached and its base — and a descriptor never makes itself one.
type platformService struct {
	name string
	// base is its path on the instance's own origin: what the CLI calls
	// after the instance's address and before a command's path.
	base string
	// address is where its descriptor is read, in the cluster; empty for
	// portal-api itself, whose descriptor is in its code.
	address string
}

const (
	portalServiceName  = "portal"
	portalServiceBase  = "/api/portal"
	catalogServiceName = "catalog"
	catalogServiceBase = "/api/manage"
)

// ownDescriptor is what portal-api declares for itself, as `portal`. The
// commands of the registry, people, mail, alerts, backups and storage are
// added here by the changes that declare them, each with its routes; the
// descriptor's test holds every one to a route this router serves.
func ownDescriptor() Descriptor {
	return Descriptor{
		CapabilityVersion: capabilityVersion,
		Service:           portalServiceName,
		Base:              portalServiceBase,
	}
}

// Words the CLI keeps for its own commands: no declared service is called by
// one. reservedV1 are those a CLI of version 1 keeps, left out of both
// documents; reservedV2 those only a newer CLI keeps — the platform's own
// services and its later commands — left out of the document of version 2
// alone, as a CLI of version 1 still runs an addon so named.
var (
	reservedV1 = map[string]bool{
		"login": true, "logout": true, "whoami": true, "doctor": true, "discover": true, "require": true,
		"addon": true, "platform": true, "setup": true, "debug": true, "version": true, "help": true,
	}
	reservedV2 = map[string]bool{
		portalServiceName: true, catalogServiceName: true, "backup": true, "machine": true,
	}
)

// ownFlags are the CLI's own flags. No input that takes a flag has one of
// their names, nor a name ending in -file or -stdin, which a secret input's
// flags end in.
var ownFlags = map[string]bool{
	"url": true, "json": true, "yes": true, "limit": true, "all": true, "output": true, "force": true,
	"follow": true, "wait": true, "timeout": true, "help": true,
	"arg": true, "query": true, "data": true,
}

// flagName is an input's flag: its name in kebab-case, --proxy-url for
// proxyUrl.
func flagName(input string) string {
	var b strings.Builder
	for i, r := range input {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('-')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// capabilityPath is the rule of a path, for every path a descriptor declares:
// a command's, a read's in plan and wait, a stream's and a check's. It is the
// rule of an addon's setup.path, and it holds a path to the service it is
// declared for, whatever a proxy in front of the platform does with dot
// segments: under the app proxy an addon's path, under its base a platform
// service's.
func capabilityPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return errors.New("must start with '/'")
	case strings.Contains(p, "//"):
		return errors.New("must not contain '//'")
	case strings.Contains(p, "://"):
		return errors.New("must not carry a scheme")
	case hasAnyControl(p) || strings.ContainsAny(p, "\\# "):
		return errors.New("must not contain spaces, fragments, backslashes or control characters")
	}
	path := p
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	decoded, err := decodePath(path)
	if err != nil {
		return err
	}
	for _, seg := range strings.Split(decoded, "/") {
		if seg == "." || seg == ".." {
			return errors.New("must not contain a '.' or '..' segment")
		}
	}
	if strings.Contains(decoded, "..") {
		return errors.New("must not contain '..'")
	}
	return nil
}

// hasAnyControl reports a control character: C0, DEL or C1.
func hasAnyControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return true
		}
	}
	return false
}

// What a rule reads of a command of version 2. Only what the rules need is
// decoded; the document passes each part on as the service wrote it.

// capRead is a read: a call that changes nothing, in plan, wait and a check.
type capRead struct {
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	Output *capOutput      `json:"output"`
}

type capConfirm struct {
	Plan *capRead `json:"plan"`
}

type capWait struct {
	Read   *capRead   `json:"read"`
	Output *capOutput `json:"output"`
}

type capOutput struct {
	Lines []struct {
		Text string `json:"text"`
	} `json:"lines"`
	Sections []capOutput `json:"sections"`
	Follow   *struct {
		Stream string `json:"stream"`
	} `json:"follow"`
}

// capPage names the inputs the CLI fills itself, from --limit and --all.
// They take no flag, so they may carry any name.
type capPage struct {
	Size   string `json:"size"`
	Offset string `json:"offset"`
	Cursor string `json:"cursor"`
}

// sentences are every sentence of an output, its sections' included.
func (o *capOutput) sentences() []string {
	if o == nil {
		return nil
	}
	var out []string
	for _, l := range o.Lines {
		out = append(out, l.Text)
	}
	for i := range o.Sections {
		out = append(out, o.Sections[i].sentences()...)
	}
	return out
}

// inputInSentence finds {input.<name>} in a sentence's text, with or without
// a format after it.
var inputInSentence = regexp.MustCompile(`\{\s*input\.([^}|\s]+)\s*(?:\|[^}]*)?\}`)

// graphQLBody reports whether a body is a GraphQL operation — its query
// fixed in the descriptor, with variables and the path to its result and
// nothing else — and whether that operation is a query, which changes
// nothing.
func graphQLBody(raw json.RawMessage) (operation, query bool) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false, false
	}
	var text string
	if json.Unmarshal(obj["query"], &text) != nil || text == "" || bodyPlaceholder.MatchString(text) {
		return false, false
	}
	for k := range obj {
		if k != "query" && k != "variables" && k != "result" {
			return false, false
		}
	}
	return true, graphQLQuery(text)
}

// bodyPlaceholder is a string of a body that stands for an input's value or
// for a value of the plan's answer.
var bodyPlaceholder = regexp.MustCompile(`^\{[A-Za-z0-9_.]+\}$`)

// graphQLQuery reports whether a GraphQL document's operation is a query:
// the shorthand `{ … }` or the keyword `query`, after any comments. A
// document that holds a mutation or a subscription anywhere is none.
func graphQLQuery(doc string) bool {
	var words []string
	for _, line := range strings.Split(doc, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		words = append(words, strings.FieldsFunc(line, func(r rune) bool {
			return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '{')
		})...)
	}
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if w == "mutation" || w == "subscription" {
			return false
		}
	}
	return strings.HasPrefix(words[0], "{") || words[0] == "query"
}

// breaks holds one descriptor to the rules of whose descriptor it is, and
// says which it breaks: "" for none. platform is the service portal-api knows
// the descriptor's address as, nil for an addon's.
//
// A descriptor that breaks one is left out of the documents whole: half a
// descriptor would be a surface nobody declared.
func (d *Descriptor) breaks(platform *platformService) string {
	switch {
	case platform == nil && d.Base != "":
		return fmt.Sprintf("it is not the platform's and names a base, %q", d.Base)
	case platform != nil && d.Service != platform.name:
		return fmt.Sprintf("it is read where the platform's %s is and calls itself %q", platform.name, d.Service)
	case platform != nil && d.Base != "" && d.Base != platform.base:
		return fmt.Sprintf("the platform's %s names another base than its own, %q", platform.name, d.Base)
	}
	for i := range d.Commands {
		if why := d.Commands[i].breaks(); why != "" {
			return fmt.Sprintf("its command %q %s", d.Commands[i].Name, why)
		}
	}
	for _, c := range d.Checks {
		if err := capabilityPath(c.Path); err != nil {
			return fmt.Sprintf("its check %q declares the path %q, which breaks the rule of a path: %v", c.Name, c.Path, err)
		}
	}
	return ""
}

// breaks is the rules for one command.
func (c *Command) breaks() string {
	badPath := func(what, p string) string {
		if err := capabilityPath(p); err != nil {
			return fmt.Sprintf("declares the path %q%s, which breaks the rule of a path: %v", p, what, err)
		}
		return ""
	}
	if why := badPath("", c.Path); why != "" {
		return why
	}

	var (
		confirm *capConfirm
		output  *capOutput
		wait    *capWait
		page    capPage
	)
	for _, part := range []struct {
		name string
		raw  json.RawMessage
		into any
	}{{"confirm", c.Confirm, &confirm}, {"output", c.Output, &output}, {"wait", c.Wait, &wait}, {"page", c.Page, &page}} {
		if len(part.raw) == 0 {
			continue
		}
		if err := json.Unmarshal(part.raw, part.into); err != nil {
			return fmt.Sprintf("declares a %s that is not what version 2 declares, so it cannot be held to the rules", part.name)
		}
	}

	// The inputs.
	paged := map[string]bool{page.Size: true, page.Offset: true, page.Cursor: true}
	secret := map[string]bool{}
	for _, p := range c.Params {
		if p.Secret {
			secret[p.Name] = true
		}
		if (p.Type == "file" || p.Secret) && len(p.Default) > 0 {
			return fmt.Sprintf("declares a default for %q, a file or a secret input, which only the command line fills", p.Name)
		}
		// A positional input takes no flag, and neither does one the CLI
		// fills from --limit and --all. A secret always does: it is never an
		// argument.
		if (p.Positional && !p.Secret) || paged[p.Name] {
			continue
		}
		flag := flagName(p.Name)
		if ownFlags[flag] || strings.HasSuffix(flag, "-file") || strings.HasSuffix(flag, "-stdin") {
			return fmt.Sprintf("declares the input %q, whose flag --%s is one of the CLI's own", p.Name, flag)
		}
	}

	// The reads, and the stream.
	if confirm != nil && confirm.Plan != nil && confirm.Plan.Path != "" {
		if why := badPath(" for its plan", confirm.Plan.Path); why != "" {
			return why
		}
	}
	if wait != nil && wait.Read != nil && wait.Read.Path != "" {
		if why := badPath(" for its wait", wait.Read.Path); why != "" {
			return why
		}
	}
	if output != nil && output.Follow != nil {
		if why := badPath(" for its stream", output.Follow.Stream); why != "" {
			return why
		}
		// What is followed is called again at each event, so it changes
		// nothing: a GET or a GraphQL query, and no question before it.
		_, query := graphQLBody(c.Body)
		switch {
		case len(c.Confirm) > 0:
			return "declares follow and asks before it runs: a command that is followed changes nothing"
		case !strings.EqualFold(c.Method, "GET") && !query:
			return "declares follow and is neither a GET nor a GraphQL query: a command that is followed changes nothing"
		}
	}

	// The sentences: none names a secret input.
	var texts []string
	texts = append(texts, output.sentences()...)
	if confirm != nil && confirm.Plan != nil {
		texts = append(texts, confirm.Plan.Output.sentences()...)
	}
	if wait != nil {
		texts = append(texts, wait.Output.sentences()...)
		if wait.Read != nil {
			texts = append(texts, wait.Read.Output.sentences()...)
		}
	}
	for _, text := range texts {
		for _, m := range inputInSentence.FindAllStringSubmatch(text, -1) {
			if secret[m[1]] {
				return fmt.Sprintf("declares a sentence that names the secret input %q", m[1])
			}
		}
	}
	return ""
}

// version1Runs reports whether a CLI of version 1 runs a command of version 2
// the same way: a name of one word, as it takes one word for a command; no
// input but its path's placeholders; no body, no question, page, output, wait
// or follow; and the role user or admin, as it sends its bearer with every
// call.
func (c *Command) version1Runs() bool {
	if c.Name == "" || strings.ContainsAny(c.Name, " \t") {
		return false
	}
	if len(c.Body) > 0 || len(c.Confirm) > 0 || len(c.Page) > 0 || len(c.Output) > 0 || len(c.Wait) > 0 {
		return false
	}
	if c.Role != "" && c.Role != "user" && c.Role != "admin" {
		return false
	}
	for _, p := range c.Params {
		plain := p.In == "path" && (p.Type == "" || p.Type == "string") && !p.Secret &&
			len(p.Values) == 0 && len(p.Default) == 0 && len(p.Clear) == 0
		if !plain || !strings.Contains(c.Path, "{"+p.Name+"}") {
			return false
		}
	}
	return true
}

// version1 is a command of version 2 as a document of version 1 holds it.
func (c *Command) version1() Command {
	return Command{Name: c.Name, Summary: c.Summary, Method: c.Method, Path: c.Path, Role: c.Role}
}
