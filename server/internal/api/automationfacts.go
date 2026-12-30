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
	"strings"
	"sync"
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

// readFactDecls reads facts[] of a descriptor that was decoded from raw.
func readFactDecls(raw []byte, d *Descriptor) {
	var doc struct {
		Facts json.RawMessage `json:"facts"`
	}
	if json.Unmarshal(raw, &doc) != nil || !given(doc.Facts) {
		return
	}
	d.Facts, d.factsFault = declaredFacts(doc.Facts)
}

// declaredFacts are the facts of a list, or which rule it breaks.
func declaredFacts(raw json.RawMessage) ([]DeclaredFact, string) {
	var list []*DeclaredFact
	if json.Unmarshal(raw, &list) != nil {
		return nil, "its facts are no list of facts, each with what a fact declares"
	}
	if len(list) > mostFacts {
		return nil, fmt.Sprintf("it declares more than %d facts", mostFacts)
	}
	out, seen := make([]DeclaredFact, 0, len(list)), map[string]bool{}
	word := func(s string) bool { return strings.TrimSpace(s) != "" && len(s) <= mostFactWord }
	for _, f := range list {
		switch {
		case f == nil:
			return nil, "its facts hold an entry that is no fact"
		case len(f.Name) > mostFactWord || !declaredFactRule.MatchString(f.Name):
			return nil, fmt.Sprintf("its fact %q has no name of lowercase letters, digits and hyphens with dots between", f.Name)
		case seen[f.Name]:
			return nil, fmt.Sprintf("it declares the fact %q twice", f.Name)
		case !word(f.Label):
			return nil, fmt.Sprintf("its fact %q has no label of %d bytes at most", f.Name, mostFactWord)
		}
		for language, label := range f.Labels {
			if !word(language) || !word(label) {
				return nil, fmt.Sprintf("its fact %q has a label in another language that is empty or longer than %d bytes", f.Name, mostFactWord)
			}
		}
		if slices.ContainsFunc(f.Data, func(k string) bool { return !slices.Contains(dataKinds, k) }) {
			return nil, fmt.Sprintf("its fact %q names a kind of data that is none", f.Name)
		}
		if f.Schema != "" && !schemaPath(f.Schema) {
			return nil, fmt.Sprintf("its fact %q names a schema that is no path at the service", f.Name)
		}
		seen[f.Name] = true
		slices.Sort(f.Data)
		f.Data = slices.Compact(f.Data)
		out = append(out, *f)
	}
	return out, ""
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
// service's descriptor was read, held to the limits of a descriptor's read. A
// fact whose schema can't be read is offered all the same, without fields.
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
	slots := make(chan struct{}, schemasAtOnce)
	var wg sync.WaitGroup
	for i := range services {
		s := &services[i]
		key := served{false, s.ProxyKey}
		if s.Kind == "platform" {
			key = served{true, s.Service}
		}
		rd, ok := at[key]
		if !ok || rd.address == "" {
			continue // portal-api's own declares none
		}
		client, limit := &http.Client{Timeout: addonReadTimeout, CheckRedirect: noRedirects}, int64(addonDescriptorLimit)
		under := ctx
		if p := rd.platform; p != nil {
			client.Timeout, limit = platformReadTimeout, platformDescriptorLimit
			if p.within > 0 {
				bounded, cancel := context.WithTimeout(ctx, p.within)
				defer cancel()
				under = bounded
			}
		}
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
			p.Fields = f.shape.Fields
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b paletteFact) int { return strings.Compare(a.Name, b.Name) })
	return out
}
