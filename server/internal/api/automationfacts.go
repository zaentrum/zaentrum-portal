package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// The facts a service publishes, facts[] of its descriptor (section
// Automations from a terminal): read and held to their form as its commands
// are, each with the schema the service answers for it, and offered to flows
// under their names.

// DeclaredFact is a fact as a descriptor declares it.
type DeclaredFact struct {
	// Name is the fact's topic after the platform's prefix.
	Name   string            `json:"name"`
	Label  string            `json:"label"`
	Labels map[string]string `json:"labels"`
	// Data are the kinds of data it holds, as a command's, nil where it says
	// none.
	Data []string `json:"data"`
	// Schema is the path at the service that answers its JSON Schema.
	Schema string `json:"schema"`
	// shape is what the schema says, nil where the fact names none or it
	// couldn't be read.
	shape *flow.Schema
}

// The bounds of what a descriptor declares of facts.
const (
	mostFacts     = 100
	mostFactWord  = 200
	schemasAtOnce = 8
)

// declaredFactRule is the name of a fact: parts of lowercase letters, digits
// and hyphens with dots between, which starts with a letter.
var declaredFactRule = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+$`)

// factSchemasWithin is how long all the schemas of one service's facts may take
// together. A variable, so that a test is short.
var factSchemasWithin = 2 * time.Second

// unreadFact is an entry of facts[] that isn't read. It closes that fact alone:
// the service's other facts and its commands are offered all the same.
type unreadFact struct {
	// Name is the fact's, else where in the list it stands, and "" for the
	// whole list.
	Name string
	// Why is a word: no-list or too-many of the list; form, name, twice, label,
	// data or schema of one fact.
	Why string
}

// readFactDecls reads facts[] of a descriptor that was decoded from raw.
func readFactDecls(raw []byte, d *Descriptor) {
	var doc struct {
		Facts json.RawMessage `json:"facts"`
	}
	if json.Unmarshal(raw, &doc) != nil || !given(doc.Facts) {
		return
	}
	d.Facts, d.factsUnread = declaredFacts(doc.Facts)
}

// declaredFacts are the facts of a list, and the entries that break a rule of
// their form. A name the list has twice is neither's.
func declaredFacts(raw json.RawMessage) ([]DeclaredFact, []unreadFact) {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, []unreadFact{{Why: "no-list"}}
	}
	if len(list) > mostFacts {
		return nil, []unreadFact{{Why: "too-many"}}
	}
	named := make([]string, len(list))
	times := map[string]int{}
	for i, entry := range list {
		var f struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(entry, &f) == nil && len(f.Name) <= mostFactWord && declaredFactRule.MatchString(f.Name) {
			named[i] = f.Name
			times[f.Name]++
		}
	}
	var out []DeclaredFact
	var unread []unreadFact
	for i, entry := range list {
		f, why := declaredFact(entry)
		if why == "" && times[f.Name] > 1 {
			why = "twice"
		}
		if why == "" {
			out = append(out, f)
			continue
		}
		name := named[i]
		if name == "" {
			name = "facts[" + strconv.Itoa(i) + "]"
		}
		unread = append(unread, unreadFact{Name: name, Why: why})
	}
	return out, unread
}

// declaredFact is one entry of facts[], or a word for the rule it breaks.
func declaredFact(entry json.RawMessage) (DeclaredFact, string) {
	var read *DeclaredFact
	if json.Unmarshal(entry, &read) != nil || read == nil {
		return DeclaredFact{}, "form"
	}
	f := *read
	word := func(s string) bool { return strings.TrimSpace(s) != "" && len(s) <= mostFactWord }
	switch {
	case len(f.Name) > mostFactWord || !declaredFactRule.MatchString(f.Name):
		return f, "name"
	case !word(f.Label):
		return f, "label"
	}
	for language, label := range f.Labels {
		if !word(language) || !word(label) {
			return f, "label"
		}
	}
	if slices.ContainsFunc(f.Data, func(k string) bool { return !slices.Contains(dataKinds, k) }) {
		return f, "data"
	}
	if f.Schema != "" && !schemaPath(f.Schema) {
		return f, "schema"
	}
	slices.Sort(f.Data)
	f.Data = slices.Compact(f.Data)
	return f, ""
}

// schemaPath says that s is a path alone: no address of its own, no query and
// no fragment.
func schemaPath(s string) bool {
	return len(s) <= mostFactWord && strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") &&
		!strings.ContainsFunc(s, func(r rune) bool {
			return r == '?' || r == '#' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
		})
}

// readFactSchemas reads the schema of each fact of the services where the
// service's descriptor was read, held to the size of a descriptor's read. A
// fact whose schema can't be read is offered all the same, without fields.
//
// All schemas of one service have one short time together and slots of their
// own, and the services are read beside each other: one that is slow takes
// neither the time nor the fields of another's facts.
func readFactSchemas(ctx context.Context, services []Descriptor, read []readDescriptor, notes *discoveryNotes) {
	type served struct {
		platform bool
		name     string
	}
	at := map[served]readDescriptor{}
	for _, rd := range read {
		if rd.platform != nil {
			at[served{true, rd.platform.name}] = rd
		} else {
			at[served{false, rd.app()}] = rd
		}
	}
	var wg sync.WaitGroup
	for i := range services {
		s := &services[i]
		for _, f := range s.factsUnread {
			what := fmt.Sprintf("the fact %q", f.Name)
			if f.Name == "" {
				what = "facts[]"
			}
			notes.addf("%s of %q breaks a rule of its form and isn't read: %s", what, s.Service, f.Why)
		}
		key := served{false, s.ProxyKey}
		if s.Kind == "platform" {
			key = served{true, s.Service}
		}
		rd, ok := at[key]
		if !ok || rd.address == "" {
			continue // portal-api's own declares none
		}
		client, limit := &http.Client{CheckRedirect: noRedirects}, int64(addonDescriptorLimit)
		if rd.platform != nil {
			limit = platformDescriptorLimit
		}
		under, cancel := context.WithTimeout(ctx, factSchemasWithin)
		defer cancel()
		slots := make(chan struct{}, schemasAtOnce)
		for j := range s.Facts {
			f := &s.Facts[j]
			if f.Schema == "" {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				defer func() {
					if fault := recover(); fault != nil {
						notes.addf("the read of the schema of the fact %q of %q stopped on a fault, so it is offered without fields: %q at %q",
							f.Name, s.Service, fmt.Sprint(fault), string(debug.Stack()))
					}
				}()
				shape, err := readFactSchema(under, client, rd.address+f.Schema, limit)
				if err != nil {
					notes.addf("the schema of the fact %q of %q could not be read, so it is offered without fields: %q", f.Name, s.Service, err.Error())
					return
				}
				f.shape = &shape
			}()
		}
	}
	wg.Wait()
}

// readFactSchema reads one schema.
func readFactSchema(ctx context.Context, client *http.Client, address string, limit int64) (flow.Schema, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return flow.Schema{}, errors.New("its path is none that can be asked for")
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return flow.Schema{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return flow.Schema{}, fmt.Errorf("the address answered %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return flow.Schema{}, fmt.Errorf("its answer broke off: %w", err)
	}
	object, err := checkJSON(raw)
	switch {
	case !object:
		return flow.Schema{}, errors.New("what it answers is no JSON object")
	case int64(len(raw)) > limit:
		return flow.Schema{}, fmt.Errorf("it is larger than %d KiB", limit>>10)
	case err != nil:
		return flow.Schema{}, err
	}
	shape, ok := flow.ReadSchema(raw)
	if !ok {
		return flow.Schema{}, errors.New("it is no schema")
	}
	return shape, nil
}

// offeredFact is a fact of the installation, with whose it is.
type offeredFact struct {
	DeclaredFact
	// Service is the name a flow knows the service by, Key the service by its
	// key, which for an addon is its app's.
	Service, Key string
	Addon        bool
}

// offeredFacts are the facts of the services read, by name. A name that two
// services declare is neither's.
func offeredFacts(services []Descriptor) (offered map[string]offeredFact, twice []string) {
	offered = map[string]offeredFact{}
	claims := map[string]int{}
	for _, d := range services {
		key, addon := d.Service, d.Kind == "addon"
		if addon {
			key = d.ProxyKey
		}
		for _, f := range d.Facts {
			claims[f.Name]++
			offered[f.Name] = offeredFact{DeclaredFact: f, Service: d.Service, Key: key, Addon: addon}
		}
	}
	for name, n := range claims {
		if n > 1 {
			delete(offered, name)
			twice = append(twice, name)
		}
	}
	slices.Sort(twice)
	return offered, twice
}

// held is what a flow is held to of a fact: its fields, where its schema could
// be read to its end.
func (f DeclaredFact) held() flow.Fact {
	out := flow.Fact{Data: f.Data}
	if f.shape == nil || !f.shape.Complete {
		return out
	}
	out.Open = f.shape.Open
	out.Fields = map[string]bool{}
	for _, field := range f.shape.Fields {
		out.Fields[field.Path] = true
	}
	return out
}

// paletteFact is a fact as the palette says it.
type paletteFact struct {
	Name    string            `json:"name"`
	Label   string            `json:"label"`
	Labels  map[string]string `json:"labels"`
	Service string            `json:"service"`
	// Title is an addon's app's.
	Title string `json:"title,omitempty"`
	// Data is null where the fact says none.
	Data   []string     `json:"data"`
	Fields []flow.Field `json:"fields"`
	// Example is a body as the schema brings one, for the form a test is typed in.
	Example json.RawMessage `json:"example,omitempty"`
}

// paletteFactUnread is a fact a service declares that isn't read, as the
// palette says it.
type paletteFactUnread struct {
	Service string `json:"service"`
	// Title is an addon's app's.
	Title string `json:"title,omitempty"`
	// Name is the fact's, else where in facts[] it stands, and "" for the
	// whole of facts[].
	Name string `json:"name"`
	Why  string `json:"why"`
}

// factsUnreadOf are the facts of the services read that aren't, by service, in
// the order they are declared in.
func factsUnreadOf(services []Descriptor, titles map[string]string) []paletteFactUnread {
	out := []paletteFactUnread{}
	for _, d := range services {
		for _, f := range d.factsUnread {
			p := paletteFactUnread{Service: d.Service, Name: f.Name, Why: f.Why}
			if d.Kind == "addon" {
				p.Title = titles[d.ProxyKey]
			}
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b paletteFactUnread) int { return strings.Compare(a.Service, b.Service) })
	return out
}

// paletteFacts are the facts of the installation as the palette says them, by
// name. titles are the apps', by key.
func paletteFacts(world automationWorld, titles map[string]string) []paletteFact {
	out := []paletteFact{}
	for name, f := range world.facts {
		p := paletteFact{Name: name, Label: f.Label, Labels: f.Labels, Service: f.Service, Data: f.Data, Fields: []flow.Field{}}
		if p.Labels == nil {
			p.Labels = map[string]string{}
		}
		if f.Addon {
			p.Title = titles[f.Key]
		}
		if f.shape != nil {
			p.Fields, p.Example = f.shape.Fields, f.shape.Example
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b paletteFact) int { return strings.Compare(a.Name, b.Name) })
	return out
}
