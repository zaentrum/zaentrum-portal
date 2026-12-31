package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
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
	// Extends is what an addon adds to the platform's products, keyed by the
	// product: the apps people watch in under chino (extends.go). A
	// descriptor of version 2 alone declares it. It is kept as the addon
	// wrote it, so that no part of it keeps discovery from reading the rest;
	// an install reads it, and discovery passes none of it on.
	Extends json.RawMessage `json:"extends,omitempty"`
	// Facts are the facts the service publishes (automationfacts.go), and
	// factsUnread those it declares that aren't read. A descriptor of version 2
	// alone declares them; no part of what discovery or an install passes on.
	Facts       []DeclaredFact `json:"-"`
	factsUnread []unreadFact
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
	// NeedsOption says whether a CLI refuses a line that gives none of the
	// command's options: true, false, and left out are three things, so it is
	// passed on as the service says it.
	NeedsOption *bool `json:"needsOption,omitempty"`
	// Auto is what it says for automations (automationdecl.go), nil where it
	// says nothing; no part of what discovery or an install passes on.
	Auto *automationDecl `json:"-"`
	// Key is commands[].key, true where the call takes an Idempotency-Key: a
	// CLI sends one then (R.C31). Discovery alone writes it, from Auto, so
	// that an installed addon's manifest and its hash stay as they were.
	Key passedKey `json:"key,omitempty"`
}

// passedKey is Command.Key. It is read from no descriptor: what one says of
// key is Auto's, and one that says no yes or no there closes that command to
// automations and is left as readable as before.
type passedKey bool

// UnmarshalJSON takes nothing of what stands there.
func (*passedKey) UnmarshalJSON([]byte) error { return nil }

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
	d.Extends = nil
	d.Facts, d.factsUnread = nil, nil
	for i := range d.Commands {
		c := &d.Commands[i]
		c.Params, c.Body, c.Confirm, c.Output, c.Page, c.Wait, c.Timeout = nil, nil, nil, nil, nil, nil, nil
		c.NeedsOption, c.Auto, c.Key = nil, nil, false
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
	// within bounds the reading of its descriptor, both paths of it together,
	// for a service whose bound is shorter than a platform service's; 0 for
	// none of its own.
	within time.Duration
}

const (
	portalServiceName  = "portal"
	portalServiceBase  = "/api/portal"
	catalogServiceName = "catalog"
	catalogServiceBase = "/api/manage"
	chinoServiceName   = "chino"
	// chino-api answers everything under /api that neither of the other two
	// takes, on the instance's own origin in either routing mode.
	chinoServiceBase = "/api"
)

// chinosOwn reports whether a path declared under chino-api's base reaches
// chino-api. The other platform services' bases lie under it — /api/portal and
// /api/manage — and the router in front of the platform takes the longer one.
// So the first segment of such a path is neither of theirs, and is written
// out: a placeholder there could be filled with either.
func chinosOwn(p string) bool {
	path, _, _ := strings.Cut(p, "?")
	decoded, err := decodePath(path)
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(decoded, "/"), "/")
	name, _, _ := strings.Cut(first, ";")
	for _, base := range []string{portalServiceBase, catalogServiceBase} {
		if name == strings.TrimPrefix(base, chinoServiceBase+"/") {
			return false
		}
	}
	return !strings.ContainsAny(first, "{}")
}

// ownDescriptor is what portal-api declares for itself, as `portal`. The
// commands of the registry, people, mail, alerts, backups and storage are
// added here by the changes that declare them, each with its routes; the
// descriptor's test holds every one to a route this router serves. What the
// addons add to the apps is declared (19.C3): its list, its switches and its
// approval (switches.go). So are mail (R.C24, mailcommands.go), the backups
// (R.C18, backupcommands.go), people (P.C17, peoplecommands.go), the
// registry (H.C20, registrycommands.go), storage (R.C21,
// storagecommands.go) and the alerts (R.C25, alertcommands.go).
func ownDescriptor() Descriptor {
	return Descriptor{
		CapabilityVersion: capabilityVersion,
		Service:           portalServiceName,
		Base:              portalServiceBase,
		Commands:          slices.Concat(registryCommands(), contributionCommands(), mailCommands(), backupCommands(), peopleCommands(), storageCommands(), alertCommands(), automationCommands()),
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
		portalServiceName: true, catalogServiceName: true, chinoServiceName: true, "backup": true, "machine": true,
		// An automation's full name begins with its owner (R.C30).
		platformOwner: true, ownOwner: true,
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

// The shape of a descriptor of version 2: its names, and what an input's in
// and type and a role may say. These hold for version 2 alone. A descriptor
// of version 1 was never held to a shape — a service called My_Addon, a
// command list_all, a role of the addon's own all ran before version 2 was —
// and is held to what it was held to then, and to the rules the
// specification names for it: the words the CLI keeps, the base, the rule of
// a path.
//
// A service is called by one word of lowercase letters, digits and hyphens
// that starts with a letter: so no name is another's in capitals, in another
// script's letters or with a space after it, and none shadows a word the CLI
// keeps. A command is one to three words of the same letters with one space
// between them, none of them starting with a hyphen, as a flag does.
var (
	serviceNameRule = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	commandNameRule = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*( [a-z0-9][a-z0-9-]*){0,2}$`)
)

// The empty word is the field left out.
var (
	inputIns     = map[string]bool{"": true, "path": true, "query": true, "body": true}
	inputTypes   = map[string]bool{"": true, "string": true, "int": true, "bool": true, "list": true, "file": true}
	commandRoles = map[string]bool{"": true, "user": true, "admin": true, "none": true}
	// A check is read with the caller's bearer: it does not know the role
	// none.
	checkRoles = map[string]bool{"": true, "user": true, "admin": true}
)

// oneWord reports whether a command's name is one word, as a CLI of version 1
// takes one word for a command.
func oneWord(name string) bool {
	return name != "" && !strings.ContainsFunc(name, unicode.IsSpace)
}

// capabilityPath is the rule of a path, for every path a descriptor declares:
// a command's, a read's in plan and wait, a stream's and a check's. It is the
// rule of an addon's setup.path, and it holds a path to the service it is
// declared for, whatever a proxy in front of the platform does with dot
// segments: under the app proxy an addon's path, under its base a platform
// service's.
//
// A path is printable ASCII and nothing else, as it is written and once it is
// decoded. So nothing in it is a dot or a slash only to whoever reads it in
// another form of the text — the two dot leader, the small reverse solidus,
// a full-width full stop, a dot in more bytes than it takes — nothing in it
// turns the direction of a line or takes no room in it, and no control
// character is in it, spelled out or encoded.
//
// What a proxy may read as a dot segment is refused in every spelling of it:
// spelled out, percent-encoded, encoded twice — a path holds no % once it is
// decoded — and with a parameter after it, /a/.;x/b, which some servers take
// off before they resolve the segment. zae holds every path to the same rule.
func capabilityPath(p string) error { return pathRule(p, printableASCII) }

// targetPath is the rule of the path of a request as it is sent: that of a
// declared path, but that a value in it, which goes percent-encoded as zae
// sends it, may decode to any text without a control character.
func targetPath(p string) error {
	return pathRule(p, func(decoded string) bool {
		return utf8.ValidString(decoded) && !strings.ContainsFunc(decoded, unicode.IsControl)
	})
}

// pathRule is the rule of a path, with what may stand in it once it is decoded.
func pathRule(p string, holds func(decoded string) bool) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return errors.New("must start with '/'")
	case strings.Contains(p, "//"):
		return errors.New("must not contain '//'")
	case strings.Contains(p, "://"):
		return errors.New("must not carry a scheme")
	case strings.ContainsAny(p, "\\# "):
		return errors.New("must not contain spaces, fragments or backslashes")
	case !printableASCII(p):
		return errors.New("must hold printable ASCII only")
	}
	path := p
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	decoded, err := decodePath(path)
	if err != nil {
		return err
	}
	switch {
	case strings.Contains(decoded, "%"):
		return errors.New("must not contain an encoded '%'")
	case !holds(decoded):
		return errors.New("must hold printable ASCII only once it is decoded")
	case strings.Contains(decoded, ".."):
		return errors.New("must not contain '..'")
	}
	for _, seg := range strings.Split(decoded, "/") {
		if name, _, _ := strings.Cut(seg, ";"); name == "." || name == ".." {
			return errors.New("must not contain a '.' or '..' segment")
		}
	}
	return nil
}

// appKey is the rule of an app's key (R.C29): one segment of a path, as the
// app proxy builds /api/portal/apps/<key>/ from it. It is printable ASCII,
// with no '/', '\', '%', space or control character, no '?' or '#', which
// would cut the address there, and no ';', which starts a parameter; and it
// is neither '.' nor '..'. The registry takes no other key, and discovery
// reads no descriptor of an app whose key is another, an app kept from
// before included.
func appKey(key string) error {
	switch {
	case key == "":
		return errors.New("is empty")
	case key == "." || key == "..":
		return errors.New("is '.' or '..'")
	case !printableASCII(key):
		return errors.New("holds a character that is no printable ASCII, a control character among them")
	case strings.ContainsAny(key, `/\% `):
		return errors.New(`holds a '/', a '\', a '%' or a space`)
	case strings.ContainsAny(key, "?#;"):
		return errors.New("holds a '?', a '#' or a ';'")
	}
	return nil
}

// keyFaults are the apps kept from before whose key breaks the rule of a key
// that the log has named: each once per process.
var keyFaults sync.Map

// keyHolds reports whether an app's key holds to the rule of a key. An app
// kept from before whose key breaks it is used as one switched off — not
// proxied to, not called — and the log names it once.
func keyHolds(key string) bool {
	err := appKey(key)
	if err == nil {
		return true
	}
	if _, said := keyFaults.LoadOrStore(key, true); !said {
		log.Printf("apps: the app %q is used as one switched off: its key %v, and an app's key is one segment of a path — delete it, or register it again under a key that holds to the rule", key, err)
	}
	return false
}

// badAppKey is the sentence the registry refuses a key with.
func badAppKey(key string, err error) string {
	return fmt.Sprintf("the key %q %v: an app's key is one segment of a path, printable ASCII without '/', '\\', '%%', '?', '#', ';', a space or a control character, and neither '.' nor '..'", key, err)
}

// printableASCII reports whether s holds nothing but the characters from the
// space to the tilde: no control character, and no byte past ASCII.
func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// checkJSON reads what an address serves for a descriptor. object is false
// where it is no JSON object at all — a page, a text, a list: the address
// serves no descriptor. Where it is one, err says what a descriptor must not
// be: bytes that are no UTF-8, JSON that does not end, and an object that
// names a key twice — or two keys that differ only by case, which a decoder
// that folds case reads as one, so that what portal-api holds to the rules
// and what a CLI reads would be two different things.
func checkJSON(raw []byte) (object bool, err error) {
	if trimmed := bytes.TrimLeft(raw, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
		return false, nil
	}
	if !utf8.Valid(raw) {
		return true, errors.New("it holds bytes that are no UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := checkValue(dec); err != nil {
		return true, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return true, errors.New("it holds more than one JSON value")
	}
	return true, nil
}

// checkValue reads one JSON value and refuses an object's key that comes
// twice.
func checkValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return errors.New("it is not JSON to its end")
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	seen := map[string]string{}
	for dec.More() {
		if delim == '{' {
			k, err := dec.Token()
			if err != nil {
				return errors.New("it is not JSON to its end")
			}
			key, _ := k.(string)
			folded := foldKey(key)
			if first, twice := seen[folded]; twice {
				if first == key {
					return fmt.Errorf("it names the key %q twice", key)
				}
				return fmt.Errorf("it names the keys %q and %q, which differ only by case", first, key)
			}
			seen[folded] = key
		}
		if err := checkValue(dec); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return errors.New("it is not JSON to its end")
	}
	return nil
}

// foldKey is a key as a decoder that folds case compares it: each letter the
// first of the letters it folds with, so that K, k and the Kelvin sign are
// one.
func foldKey(key string) string {
	return strings.Map(func(r rune) rune {
		first := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < first {
				first = f
			}
		}
		return first
	}, key)
}

// What a rule reads of a command of version 2. Only what the rules need is
// decoded; the document passes each part on as the service wrote it.

// capRead is a read: a call that changes nothing, in plan and wait.
type capRead struct {
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	Output *capOutput      `json:"output"`
	As     string          `json:"as"`
}

type capConfirm struct {
	Plan *capRead `json:"plan"`
	Type *struct {
		Input string `json:"input"`
	} `json:"type"`
	Done *planStop `json:"done"`
}

type capWait struct {
	Read   *capRead   `json:"read"`
	Output *capOutput `json:"output"`
	As     string     `json:"as"`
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

// commandParts is what the rules read of one command.
type commandParts struct {
	confirm *capConfirm
	output  *capOutput
	wait    *capWait
	page    capPage
	// paths are every path the command declares: its own and, for one of
	// version 2, those of its plan, its wait and its stream.
	paths []string
	// secret are the command's secret inputs, by name.
	secret map[string]bool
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

// borrows are the commands whose output a command's plan and wait borrow,
// with as.
func (p *commandParts) borrows() []string {
	var out []string
	if p.confirm != nil && p.confirm.Plan != nil && p.confirm.Plan.As != "" {
		out = append(out, p.confirm.Plan.As)
	}
	if p.wait != nil {
		if p.wait.As != "" {
			out = append(out, p.wait.As)
		}
		if p.wait.Read != nil && p.wait.Read.As != "" {
			out = append(out, p.wait.Read.As)
		}
	}
	return out
}

// inputInSentence finds {input.<name>} in a sentence's text, with or without
// a format after it.
var inputInSentence = regexp.MustCompile(`\{\s*input\.([^}|\s]+)\s*(?:\|[^}]*)?\}`)

// namesSecret is the first secret input a sentence among texts names, ""
// where none does.
func namesSecret(texts []string, secret map[string]bool) string {
	for _, text := range texts {
		for _, m := range inputInSentence.FindAllStringSubmatch(text, -1) {
			if secret[m[1]] {
				return m[1]
			}
		}
	}
	return ""
}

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

// graphQLQuery reports whether a GraphQL document is one query and nothing
// that changes anything: it holds exactly one operation, and that one is a
// query — the keyword `query`, or the shorthand `{ … }`. Fragments beside it
// are fine. A document with a mutation or a subscription, with two
// operations — which of them runs is the request's to say, not the
// document's — or one that cannot be read to its end, is none.
//
// The document is read token by token, as a GraphQL server reads it: a
// comment, a string and a name inside a selection are not mistaken for the
// start of an operation, and `{a} mutation{b}` is not one query.
func graphQLQuery(doc string) bool {
	queries, others, ok := graphQLOperations(doc)
	return ok && queries == 1 && others == 0
}

// byteOrderMark is U+FEFF as UTF-8, which GraphQL ignores between tokens.
const byteOrderMark = "\xef\xbb\xbf"

// graphQLOperations counts a document's operations: its queries, and its
// mutations and subscriptions. ok is false for a document that is no
// executable GraphQL.
func graphQLOperations(doc string) (queries, others int, ok bool) {
	var open []byte // the brackets that are open, innermost last
	header := false // inside an operation's or a fragment's head, before its selection
	for i := 0; i < len(doc); {
		c := doc[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',':
			i++
		case strings.HasPrefix(doc[i:], byteOrderMark):
			i += len(byteOrderMark)
		case c == '#':
			for i < len(doc) && doc[i] != '\n' && doc[i] != '\r' {
				i++
			}
		case strings.HasPrefix(doc[i:], `"""`):
			end := i + 3
			for {
				j := strings.Index(doc[end:], `"""`)
				if j < 0 {
					return 0, 0, false
				}
				end += j + 3
				if doc[end-4] != '\\' {
					break
				}
			}
			i = end
		case c == '"':
			i++
			for ; ; i++ {
				if i >= len(doc) || doc[i] == '\n' || doc[i] == '\r' {
					return 0, 0, false
				}
				if doc[i] == '\\' {
					i++
					continue
				}
				if doc[i] == '"' {
					i++
					break
				}
			}
		case c == '{' || c == '(' || c == '[':
			if c == '{' && len(open) == 0 {
				// A selection set at the top: of the definition whose head
				// this ends, or of a query in the shorthand.
				if !header {
					queries++
				}
				header = false
			}
			open = append(open, c)
			i++
		case c == '}' || c == ')' || c == ']':
			want := map[byte]byte{'}': '{', ')': '(', ']': '['}[c]
			if len(open) == 0 || open[len(open)-1] != want {
				return 0, 0, false
			}
			open = open[:len(open)-1]
			i++
		case c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			j := i
			for j < len(doc) && (doc[j] == '_' || (doc[j] >= 'a' && doc[j] <= 'z') || (doc[j] >= 'A' && doc[j] <= 'Z') || (doc[j] >= '0' && doc[j] <= '9')) {
				j++
			}
			if len(open) == 0 && !header {
				switch doc[i:j] {
				case "query":
					queries++
				case "mutation", "subscription":
					others++
				case "fragment":
				default:
					return 0, 0, false // a type system definition, or no GraphQL
				}
				header = true
			}
			i = j
		case strings.ContainsRune("!$&:=@|.-+", rune(c)) || (c >= '0' && c <= '9'):
			i++
		default:
			return 0, 0, false
		}
	}
	return queries, others, len(open) == 0 && !header
}

// leftOut says why discovery leaves a descriptor out, by what the descriptor
// says alone: "" where it keeps it. all is true where it is left out of both
// documents, and false where only of the document of version 2, which a CLI
// of this platform's own version asks for. platform is the service portal-api
// knows the descriptor's address as, nil for an addon's.
//
// Discovery and an install both go by it (assembleDocuments, planAddon): an
// install refuses a manifest whose commands discovery would never offer, and
// says why, where it would else answer that all went well.
func (d *Descriptor) leftOut(platform *platformService) (why string, all bool) {
	if why := d.breaks(platform); why != "" {
		return why, true
	}
	// The words are compared with the name as an install keys its app by it,
	// without a space around it.
	name := strings.TrimSpace(d.Service)
	switch {
	case platform != nil:
	case reservedV1[name]:
		return "it calls itself by a word the CLI keeps for its own commands", true
	case reservedV2[name]:
		return "it calls itself by a platform service's name, or by a word a newer CLI keeps for its own commands", false
	}
	return "", false
}

// breaks holds one descriptor to the rules of whose descriptor it is, and
// says which it breaks: "" for none. platform is the service portal-api knows
// the descriptor's address as, nil for an addon's.
//
// A descriptor that breaks one is left out of the documents whole: half a
// descriptor would be a surface nobody declared.
func (d *Descriptor) breaks(platform *platformService) string {
	v2 := d.CapabilityVersion >= 2
	switch {
	case v2 && !serviceNameRule.MatchString(d.Service):
		return "its service is no name of lowercase letters, digits and hyphens that starts with a letter"
	case !v2 && (d.Service != strings.TrimSpace(d.Service) || !printableASCII(d.Service)):
		// A name of version 1 is the addon's own, but it is one name: "catalog "
		// would be listed beside the platform's catalog, and install as it.
		return "its service is no name of printable ASCII without a space before or after it"
	case platform == nil && d.Base != "":
		return fmt.Sprintf("it is not the platform's and names a base, %q", d.Base)
	case platform != nil && d.Service != platform.name:
		return fmt.Sprintf("it is read where the platform's %s is and calls itself %q", platform.name, d.Service)
	case platform != nil && d.Base != "" && d.Base != platform.base:
		return fmt.Sprintf("the platform's %s names another base than its own, %q", platform.name, d.Base)
	}
	parts := make([]commandParts, len(d.Commands))
	outputs := map[string]*capOutput{}
	for i := range d.Commands {
		c := &d.Commands[i]
		var why string
		if parts[i], why = c.breaks(v2, platform != nil); why != "" {
			return fmt.Sprintf("its command %q %s", c.Name, why)
		}
		outputs[c.Name] = parts[i].output
	}
	// What a command borrows with as is another command's output, printed
	// with this command's inputs: it names a command of the service, and none
	// of its sentences names a secret input of the command that borrows it.
	for i := range d.Commands {
		for _, as := range parts[i].borrows() {
			output, known := outputs[as]
			if !known {
				return fmt.Sprintf("its command %q borrows the output of %q with as, which is no command of the service", d.Commands[i].Name, as)
			}
			if name := namesSecret(output.sentences(), parts[i].secret); name != "" {
				return fmt.Sprintf("its command %q borrows with as a sentence of %q that names its secret input %q", d.Commands[i].Name, as, name)
			}
		}
	}
	if platform != nil && platform.name == chinoServiceName {
		for i := range d.Commands {
			for _, p := range parts[i].paths {
				if !chinosOwn(p) {
					return fmt.Sprintf("its command %q declares the path %q, which is not held to chino-api: its first segment is another platform service's, or is not written out", d.Commands[i].Name, p)
				}
			}
		}
		for _, c := range d.Checks {
			if !chinosOwn(c.Path) {
				return fmt.Sprintf("its check %q declares the path %q, which is not held to chino-api: its first segment is another platform service's, or is not written out", c.Name, c.Path)
			}
		}
	}
	for _, c := range d.Checks {
		if err := capabilityPath(c.Path); err != nil {
			return fmt.Sprintf("its check %q declares the path %q, which breaks the rule of a path: %v", c.Name, c.Path, err)
		}
		if v2 && !checkRoles[c.Role] {
			return fmt.Sprintf("its check %q names the role %q, which is none a check has", c.Name, c.Role)
		}
	}
	return ""
}

// breaks is the rules for one command: of version 2, or of version 1, which
// declares a name, a call and a role and nothing else, and is held to the
// rule of a path alone — its name and its role are the addon's own, as they
// were before version 2. platform says whether the command is a platform
// service's.
func (c *Command) breaks(v2, platform bool) (commandParts, string) {
	var parts commandParts
	badPath := func(what, p string) string {
		if err := capabilityPath(p); err != nil {
			return fmt.Sprintf("declares the path %q%s, which breaks the rule of a path: %v", p, what, err)
		}
		return ""
	}
	switch {
	case v2 && !commandNameRule.MatchString(c.Name):
		return parts, "is not named in one to three words of lowercase letters, digits and hyphens"
	case v2 && !commandRoles[c.Role]:
		return parts, fmt.Sprintf("names the role %q, which is none a command has", c.Role)
	}
	if why := badPath("", c.Path); why != "" {
		return parts, why
	}
	parts.paths = []string{c.Path}
	if !v2 {
		return parts, ""
	}

	for _, part := range []struct {
		name string
		raw  json.RawMessage
		into any
	}{{"confirm", c.Confirm, &parts.confirm}, {"output", c.Output, &parts.output}, {"wait", c.Wait, &parts.wait}, {"page", c.Page, &parts.page}} {
		if len(part.raw) == 0 {
			continue
		}
		if err := json.Unmarshal(part.raw, part.into); err != nil {
			return parts, fmt.Sprintf("declares a %s that is not what version 2 declares, so it cannot be held to the rules", part.name)
		}
	}
	confirm, output, wait := parts.confirm, parts.output, parts.wait

	// Every path the command declares, for the inputs that must stay out of
	// them; a read that is a GraphQL query names none.
	paths := []string{c.Path}
	if confirm != nil && confirm.Plan != nil && confirm.Plan.Path != "" {
		paths = append(paths, confirm.Plan.Path)
	}
	if wait != nil && wait.Read != nil && wait.Read.Path != "" {
		paths = append(paths, wait.Read.Path)
	}
	if output != nil && output.Follow != nil {
		paths = append(paths, output.Follow.Stream)
	}
	parts.paths = paths

	// The inputs.
	paged := map[string]bool{parts.page.Size: true, parts.page.Offset: true, parts.page.Cursor: true}
	parts.secret = map[string]bool{}
	for _, p := range c.Params {
		switch {
		case !inputIns[p.In]:
			return parts, fmt.Sprintf("declares the input %q in %q, which is neither path, query nor body", p.Name, p.In)
		case !inputTypes[p.Type]:
			return parts, fmt.Sprintf("declares the input %q of the type %q, which is none an input has", p.Name, p.Type)
		case (p.Type == "file" || p.Secret) && len(p.Default) > 0:
			return parts, fmt.Sprintf("declares a default for %q, a file or a secret input, which only the command line fills", p.Name)
		}
		if p.Secret {
			parts.secret[p.Name] = true
			// A secret goes into a body, and never into an address: a path
			// and a query are written into every log on their way.
			if p.In == "path" || p.In == "query" {
				return parts, fmt.Sprintf("declares the secret input %q in the %s, where an address would carry it", p.Name, p.In)
			}
			for _, path := range paths {
				if strings.Contains(path, "{"+p.Name+"}") {
					return parts, fmt.Sprintf("declares a path that holds the secret input %q", p.Name)
				}
			}
			// Nor is there a body for it where the command's call carries
			// none: a GET with no body declared, which leaves the address.
			if method := strings.ToUpper(c.Method); len(c.Body) == 0 && (method == "" || method == "GET" || method == "HEAD") {
				return parts, fmt.Sprintf("declares the secret input %q for a call that carries no body, where an address would carry it", p.Name)
			}
		}
		// A positional input takes no flag, and neither does one the CLI
		// fills from --limit and --all. A secret always does: it is never an
		// argument.
		if (p.Positional && !p.Secret) || paged[p.Name] {
			continue
		}
		flag := flagName(p.Name)
		if ownFlags[flag] || strings.HasSuffix(flag, "-file") || strings.HasSuffix(flag, "-stdin") {
			return parts, fmt.Sprintf("declares the input %q, whose flag %q is one of the CLI's own", p.Name, "--"+flag)
		}
	}

	// The reads, and the stream.
	for _, read := range []struct {
		what string
		r    *capRead
	}{{"plan", planOf(confirm)}, {"wait", readOf(wait)}} {
		if read.r == nil {
			continue
		}
		if why := read.r.breaks(read.what, platform); why != "" {
			return parts, why
		}
	}
	if output != nil && output.Follow != nil {
		if why := badPath(" for its stream", output.Follow.Stream); why != "" {
			return parts, why
		}
		// What is followed is called again at each event, so it changes
		// nothing: a GET or a GraphQL query, and no question before it.
		// Where its body is a GraphQL operation, that operation is a query
		// whatever the method says: a GET that carries a mutation is none.
		// A command that names no method is a GET, as the CLI calls it.
		operation, query := graphQLBody(c.Body)
		get := c.Method == "" || strings.EqualFold(c.Method, "GET")
		switch {
		case len(c.Confirm) > 0:
			return parts, "declares follow and asks before it runs: a command that is followed changes nothing"
		case operation && !query, !operation && !get:
			return parts, "declares follow and is neither a GET nor a GraphQL query: a command that is followed changes nothing"
		}
	}

	// What has to be typed to go on is shown in the question: never a secret.
	if confirm != nil && confirm.Type != nil && parts.secret[confirm.Type.Input] {
		return parts, fmt.Sprintf("asks for the secret input %q to be typed to go on, which would show it", confirm.Type.Input)
	}

	// done ends a command as done with nothing sent, so it is held to more than
	// the rest of the question: it names the values that say so, and stands
	// beside no wait, which would wait for what never began.
	if confirm != nil && confirm.Done != nil {
		switch {
		case confirm.Plan == nil:
			return parts, "declares confirm.done and no plan it could go by"
		case !confirm.Done.namesValues():
			return parts, "declares confirm.done without a path and is, the values that say there is nothing to do, none of them null, and no not or set"
		case wait != nil:
			return parts, "declares confirm.done and a wait, for what would never have begun"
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
	if name := namesSecret(texts, parts.secret); name != "" {
		return parts, fmt.Sprintf("declares a sentence that names the secret input %q", name)
	}
	return parts, ""
}

func planOf(c *capConfirm) *capRead {
	if c == nil {
		return nil
	}
	return c.Plan
}

func readOf(w *capWait) *capRead {
	if w == nil {
		return nil
	}
	return w.Read
}

// breaks is the rules for a read, in a plan or a wait: a call that changes
// nothing. It is a path that is a GET at the service — or, for the
// platform's own service alone, a body that holds a GraphQL query: an
// addon's read is a path.
func (r *capRead) breaks(what string, platform bool) string {
	switch {
	case len(r.Body) > 0 && string(r.Body) != "null" && !platform:
		return fmt.Sprintf("declares a body for its %s's read: an addon's read is a path, a GET at the addon", what)
	case len(r.Body) > 0 && string(r.Body) != "null":
		if _, query := graphQLBody(r.Body); !query {
			return fmt.Sprintf("declares a body for its %s's read that is no GraphQL query: a read changes nothing", what)
		}
	case r.Path == "":
		return fmt.Sprintf("declares a read for its %s that names no path", what)
	}
	if r.Path != "" {
		if err := capabilityPath(r.Path); err != nil {
			return fmt.Sprintf("declares the path %q for its %s, which breaks the rule of a path: %v", r.Path, what, err)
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
	if !oneWord(c.Name) {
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
