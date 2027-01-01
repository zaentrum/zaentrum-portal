package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
	"github.com/zaentrum/zaentrum-portal/server/internal/runner"
)

// What the services declare of a command for automations (R.C31), and the one
// function that makes of the descriptors what a flow is held to
// (flow.Installation) and what an approval keeps of each command (R.C32).

// automationDecl is what a command of a descriptor of version 2 says for
// automations: commands[].automation, .key, .data, .letsGo and .secrets. It is
// read beside the command and is no part of what discovery or an install passes
// on.
type automationDecl struct {
	Automation, Key, LetsGo bool
	// Data is nil where the command says nothing of its answer's data.
	Data, Secrets []string
	// Bad says that one of the fields is not what it declares: nothing else
	// of them holds then. Said says that the command says automation all the
	// same, so that the palette names it with why it is closed.
	Bad, Said bool
	// Test is commands[].test: the service refuses a pass that says test for
	// whatever changes something, so a test of a flow may ask it what reads. What
	// is no yes there is none, and closes nothing.
	Test bool
}

// The kinds of data a command may name.
var dataKinds = []string{"title", "file", "log", "person"}

// readAutomationDecls reads them of a descriptor that was decoded from raw,
// each command's beside it. Where a field is not what it declares, the command
// is closed to automations.
func readAutomationDecls(raw []byte, d *Descriptor) {
	var doc struct {
		Commands []struct {
			Automation json.RawMessage `json:"automation"`
			Key        json.RawMessage `json:"key"`
			Data       json.RawMessage `json:"data"`
			LetsGo     json.RawMessage `json:"letsGo"`
			Secrets    json.RawMessage `json:"secrets"`
			Test       json.RawMessage `json:"test"`
		} `json:"commands"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Commands) != len(d.Commands) {
		return
	}
	for i, c := range doc.Commands {
		if c.Automation == nil && c.Key == nil && c.Data == nil && c.LetsGo == nil && c.Secrets == nil {
			continue
		}
		decl, good := &automationDecl{}, true
		read := func(raw json.RawMessage, into any) {
			if given(raw) && json.Unmarshal(raw, into) != nil {
				good = false
			}
		}
		read(c.Automation, &decl.Automation)
		read(c.Key, &decl.Key)
		read(c.LetsGo, &decl.LetsGo)
		read(c.Data, &decl.Data)
		read(c.Secrets, &decl.Secrets)
		if slices.ContainsFunc(decl.Data, func(k string) bool { return !slices.Contains(dataKinds, k) }) {
			good = false
		}
		slices.Sort(decl.Data)
		decl.Data = slices.Compact(decl.Data)
		decl.Test = strings.TrimSpace(string(c.Test)) == "true"
		if !good {
			decl = &automationDecl{Bad: true, Said: given(c.Automation) && strings.TrimSpace(string(c.Automation)) != "false"}
		}
		d.Commands[i].Auto = decl
	}
}

// reads says that a call changes nothing: a GET, or a GraphQL operation that is
// fixed in the descriptor and is one query. Every other call changes something,
// whatever is declared of it.
func reads(method string, body json.RawMessage) bool {
	if strings.EqualFold(method, "GET") {
		return true
	}
	_, query := graphQLBody(body)
	return query
}

// planPlaceholder is a value of a body that stands for one of the plan's
// answer, as a whole string.
var planPlaceholder = regexp.MustCompile(`^\{plan\.([^{}]+)\}$`)

// planPaths are the paths of its plan's answer a command's own call goes by: by
// its body, by what its confirm binds, and by what its done reads.
func planPaths(c Command) []string {
	out := []string{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if m := planPlaceholder.FindStringSubmatch(x); m != nil {
				out = append(out, m[1])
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
	var body any
	if given(c.Body) && json.Unmarshal(c.Body, &body) == nil {
		walk(body)
	}
	var confirm struct {
		Bind *struct {
			Plan string `json:"plan"`
		} `json:"bind"`
		Done *planStop `json:"done"`
	}
	if given(c.Confirm) && json.Unmarshal(c.Confirm, &confirm) == nil {
		if confirm.Bind != nil {
			out = append(out, confirm.Bind.Plan)
		}
		if confirm.Done != nil {
			out = append(out, confirm.Done.Path)
		}
	}
	return out
}

// underSecret says that what stands at path of an answer is one of its
// secrets, holds one or lies under one. An empty secret path is the whole
// answer.
func underSecret(path string, secrets []string) bool {
	return slices.ContainsFunc(secrets, func(s string) bool {
		return s == "" || path == "" || path == s || strings.HasPrefix(path, s+".") || strings.HasPrefix(s, path+".")
	})
}

func takesSecret(c Command, secrets []string) bool {
	return slices.ContainsFunc(planPaths(c), func(p string) bool { return underSecret(p, secrets) })
}

// declaredCall is a read a command declares: its plan, or what --wait reads.
type declaredCall struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	As     string          `json:"as"`
	// Output is how its answer is shown, where it says so itself.
	Output json.RawMessage `json:"output"`
}

func (c *declaredCall) reads() bool {
	method := c.Method
	if method == "" && !given(c.Body) {
		method = "GET"
	}
	return reads(method, c.Body)
}

// plansAndWaitsRead says that the calls a command declares as its plan and its
// wait are reads.
func plansAndWaitsRead(c Command) bool {
	var confirm struct {
		Plan *declaredCall `json:"plan"`
	}
	var wait struct {
		Read *declaredCall `json:"read"`
	}
	if given(c.Confirm) && json.Unmarshal(c.Confirm, &confirm) != nil || given(c.Wait) && json.Unmarshal(c.Wait, &wait) != nil {
		return false
	}
	return (confirm.Plan == nil || confirm.Plan.reads()) && (wait.Read == nil || wait.Read.reads())
}

// The commands of portal-api that are open to automations: these and no other,
// whatever its descriptor says.
var portalOpen = []string{"storage", "automations pause", "automations resume", "automations runs", "automations run"}

// passLacks is what a command of portal-api's does not give an automation's
// pass: inputs it takes of a person alone, and members its answer does not have
// then. ownDescriptor, which zae reads, says the command as a person gets it.
var passLacks = map[string]struct{ inputs, outputs []string }{
	// Everything of the library is asked of the catalog with a person's
	// sign-in, and a pass is none.
	"storage": {inputs: []string{"limit", "offset"}, outputs: []string{"library", "libraryError", "otherBytes", "largest"}},
	// No person's name is in what an automation reads of runs.
	"automations runs": {outputs: []string{"runs.startedBy", "runs.stoppedBy"}},
	"automations run":  {outputs: []string{"startedBy", "stoppedBy"}},
}

// forPass is a command of portal-api's as an automation gets it, and the
// members its answer does not have then.
func forPass(c Command) (Command, []string) {
	// A pass resumes without the question a person is asked of a copy.
	if c.Name == "automations resume" {
		c = pauseCommand("resume", c.Summary)
	}
	lack := passLacks[c.Name]
	c.Params = slices.DeleteFunc(slices.Clone(c.Params), func(p Param) bool { return slices.Contains(lack.inputs, p.Name) })
	if len(lack.inputs) > 0 {
		c.Page = nil // its pages go with the inputs
	}
	return c, lack.outputs
}

// Why a command that says automation is closed to automations all the same, as
// the palette names it (leftOut).
const (
	closedDeclaration = "declaration"  // one of its fields for automations is not what it declares
	closedNotOpen     = "not-open"     // one of portal-api's that is not open
	closedNoKey       = "no-key"       // it changes something and takes no key
	closedNotARead    = "not-a-read"   // its plan or its wait changes something
	closedFileInput   = "file-input"   // it takes a file
	closedSecretInput = "secret-input" // it takes a secret
	closedTakesSecret = "secret"       // its call takes a secret of its plan's answer
)

// closedTo is whether a command of d says automation, and why it is closed all
// the same: "" where it is open.
func closedTo(d Descriptor, c Command) (said bool, why string) {
	auto := c.Auto
	switch {
	case auto == nil:
		return false, closedNotOpen
	case auto.Bad:
		return auto.Said, closedDeclaration
	case !auto.Automation:
		return false, closedNotOpen
	case d.Service == portalServiceName && d.Kind != "addon" && !slices.Contains(portalOpen, c.Name):
		return true, closedNotOpen
	case !reads(c.Method, c.Body) && !auto.Key:
		return true, closedNoKey
	case !plansAndWaitsRead(c):
		return true, closedNotARead
	case slices.ContainsFunc(c.Params, func(p Param) bool { return p.Type == "file" }):
		return true, closedFileInput
	case slices.ContainsFunc(c.Params, func(p Param) bool { return p.Secret }):
		return true, closedSecretInput
	case takesSecret(c, auto.Secrets):
		return true, closedTakesSecret
	}
	return true, ""
}

// keptCommand is what an approval keeps of a command (section When a command
// changes). The method, the path and the document are held of an addon's alone:
// the platform's own may change with a release, which answers for them. Of an
// addon's command that lets something go, what goes into the call and what its
// plan does to it are held too, each left out where there is nothing.
type keptCommand struct {
	Service string `json:"service"` // by its key
	Changes bool   `json:"changes"`
	// Data is null where the command says nothing of it.
	Data     []string        `json:"data"`
	LetsGo   bool            `json:"letsGo"`
	Method   string          `json:"method,omitempty"`
	Path     string          `json:"path,omitempty"`
	Document json.RawMessage `json:"document,omitempty"`
	Inputs   []keptInput     `json:"inputs,omitempty"`
	// Plan is the confirm's plan, without what it says of showing its answer,
	// with its stop, its done and its bind.
	Plan json.RawMessage `json:"plan,omitempty"`
}

// keptInput is an input of a command as an approval keeps it: all that decides
// what is sent for it, and nothing of what it is called.
type keptInput struct {
	Name     string          `json:"name"`
	In       string          `json:"in,omitempty"`
	Type     string          `json:"type,omitempty"`
	Required bool            `json:"required,omitempty"`
	Values   json.RawMessage `json:"values,omitempty"`
	Default  json.RawMessage `json:"default,omitempty"`
	Clear    json.RawMessage `json:"clear,omitempty"`
}

// keptInputs are a command's inputs by their names: their order says nothing of
// what is sent.
func keptInputs(c Command) []keptInput {
	out := []keptInput{}
	for _, p := range c.Params {
		out = append(out, keptInput{Name: p.Name, In: p.In, Type: p.Type, Required: p.Required,
			Values: canonicalJSON(p.Values), Default: canonicalJSON(p.Default), Clear: canonicalJSON(p.Clear)})
	}
	slices.SortStableFunc(out, func(a, b keptInput) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// keptPlan is a command's plan with what stops it, what says there is nothing
// to do and what it binds; nil where it declares none of them.
func keptPlan(c Command) json.RawMessage {
	if !given(c.Confirm) {
		return nil
	}
	v, err := decodedJSON(c.Confirm)
	confirm, ok := v.(map[string]any)
	if err != nil || !ok {
		return canonicalJSON(c.Confirm)
	}
	kept := map[string]any{}
	for _, name := range []string{"plan", "stop", "done", "bind"} {
		if part := confirm[name]; part != nil {
			kept[name] = part
		}
	}
	if plan, ok := kept["plan"].(map[string]any); ok {
		delete(plan, "output")
		delete(plan, "as")
	}
	if len(kept) == 0 {
		return nil
	}
	return jsonValue(kept)
}

// automationWorld is what the installation offers automations, as it was read.
type automationWorld struct {
	inst *flow.Installation
	kept map[string]keptCommand
	// commands are every command read, by its name, as it was declared; order
	// are their names in the order they were read.
	commands map[string]automationCommand
	order    []string
	// facts are the facts offered, by name.
	facts map[string]offeredFact
	// services are the descriptors the reading holds.
	services []Descriptor
	// unanswered are the services that didn't answer: their commands are not
	// gone. unread: the installation could not be read at all. missing are
	// those of unanswered whose commands are not known to be none: a platform
	// service, or an addon installed with commands.
	unanswered map[string]bool
	unread     bool
	missing    []string
	// codes are the codes of one definition's scripts as they were read, by their
	// paths, nil where none are (withCodes).
	codes map[string]codeRead
	// flows are the automations that are approved now, by name, as the
	// definition of self may run them, nil where they are not known (withFlows).
	flows map[string]flowRead
	self  string
}

// automationCommand is a command as a reading declared it: what the palette
// says of it, and what a call of it is made from.
type automationCommand struct {
	Name string // "<service> <name>", as a flow names it
	// Service is the service by its key: portal, catalog or an addon's.
	Service string
	Addon   bool
	// Address is an addon's own, inside the platform: where its descriptor was
	// read.
	Address string
	Command Command
	// Withheld are members of its answer an automation does not get (forPass).
	Withheld []string
	// Said says that it says automation; Closed why it is closed all the same,
	// "" where it is open (closedTo).
	Said   bool
	Closed string
}

// installationOf makes the lists of the installation from one reading of its
// descriptors: found is nil where none could be made.
func installationOf(found *discovered, installed []model.Addon) automationWorld {
	w := automationWorld{
		inst: &flow.Installation{Commands: map[string]flow.Command{}, Points: map[string][]string{}, NotYet: runner.NotYet},
		kept: map[string]keptCommand{}, commands: map[string]automationCommand{}, unanswered: map[string]bool{}, unread: found == nil,
	}
	if found == nil {
		for _, ad := range installed {
			if d, ok := storedManifest(ad); ok && len(d.Commands) > 0 {
				w.missing = append(w.missing, ad.Key)
			}
		}
		slices.Sort(w.missing)
		return w
	}
	answered := map[string]bool{}
	for _, d := range found.services {
		key, addon := d.Service, d.Kind == "addon"
		if addon {
			key = d.ProxyKey
		}
		answered[key] = true
		for _, c := range d.Commands {
			var withheld []string
			if d.Service == portalServiceName && !addon {
				c, withheld = forPass(c)
			}
			name := d.Service + " " + c.Name
			auto := c.Auto
			if auto == nil {
				auto = &automationDecl{}
			}
			held := flow.Command{Inputs: map[string]bool{}, Changes: !reads(c.Method, c.Body),
				LetsGo: auto.LetsGo, Data: auto.Data, Secrets: auto.Secrets}
			for _, p := range c.Params {
				held.Inputs[p.Name] = p.Required
			}
			said, closed := closedTo(d, c)
			switch closed {
			case "":
			case closedNotARead:
				held.Closed = "not-a-read"
			default:
				held.Closed = "not-open"
			}
			w.inst.Commands[name] = held
			if _, there := w.commands[name]; !there {
				w.order = append(w.order, name)
			}
			w.commands[name] = automationCommand{Name: name, Service: key, Addon: addon,
				Address: found.addons[key].address, Command: c, Withheld: withheld, Said: said, Closed: closed}
			kept := keptCommand{Service: key, Changes: held.Changes, Data: held.Data, LetsGo: held.LetsGo}
			if addon {
				kept.Method, kept.Path = strings.ToUpper(c.Method), c.Path
				kept.Document = canonicalJSON(c.Body)
				if held.LetsGo {
					kept.Inputs, kept.Plan = keptInputs(c), keptPlan(c)
				}
			}
			w.kept[name] = kept
		}
	}
	for name := range found.unread {
		w.unanswered[name] = true
		w.missing = append(w.missing, name)
	}
	// An app that was read and gave no descriptor says nothing of commands:
	// none of its own is gone. Nor did an addon answer that was installed with
	// commands and is not in the reading, as one whose app is switched off.
	for _, key := range found.gaveNone {
		if !answered[key] {
			w.unanswered[key] = true
		}
	}
	for _, ad := range installed {
		if d, ok := storedManifest(ad); ok && len(d.Commands) > 0 && !answered[ad.Key] {
			w.unanswered[ad.Key] = true
			w.missing = append(w.missing, ad.Key)
		}
	}
	slices.Sort(w.missing)
	w.missing = slices.Compact(w.missing)

	// The facts: where a service that may offer some didn't answer, none that
	// isn't among them is said to be missing.
	w.services = found.services
	w.facts, _ = offeredFacts(found.services)
	w.inst.Facts = map[string]flow.Fact{}
	for name, f := range w.facts {
		w.inst.Facts[name] = f.held()
	}
	w.inst.FactsUnsure = len(found.unread) > 0 || slices.ContainsFunc(installed, func(ad model.Addon) bool { return !answered[ad.Key] })
	return w
}

// automationInstallation is the installation as it was read last: a route does
// not wait for a reading.
func (a *API) automationInstallation(ctx context.Context) automationWorld {
	found := a.lastReading(ctx)
	var installed []model.Addon
	if a.addons != nil {
		var err error
		if installed, err = a.addons.ListAddons(ctx); err != nil {
			log.Printf("automations: the installed addons could not be listed: %v", err)
		}
	}
	return installationOf(found, installed)
}

// silent are the services a definition calls that didn't answer, by name.
func (w automationWorld) silent(d flow.Definition) []string {
	out := []string{}
	for _, c := range flow.MayDo(d, nil).Commands {
		if (w.unread || w.unanswered[c.Service]) && !slices.Contains(out, c.Service) {
			out = append(out, c.Service)
		}
	}
	slices.Sort(out)
	return out
}

// problems are the problems and hints of a definition on this installation, at
// their lines. A command of a service that didn't answer is named so, no-answer,
// rather than as one that is not offered.
func (w automationWorld) problems(d flow.Definition, lines flow.Lines) []flow.Found {
	problems := flow.Check(d, w.inst)
	for i, p := range problems {
		if p.Code != "not-offered" {
			continue
		}
		name, ok := valueAt(d, p.Path).(string)
		service, _, _ := strings.Cut(name, " ")
		if ok && (w.unread || w.unanswered[service]) {
			problems[i].Code = "no-answer"
		}
	}
	found := flow.Locate(problems, lines)
	if more := append(w.illegible(d, lines), w.around(d, lines)...); len(more) > 0 {
		found = append(found, more...)
		slices.SortStableFunc(found, func(a, b flow.Found) int { return a.Line - b.Line })
	}
	return found
}

// blocking are the problems that keep a definition from being published: all
// but the hints.
func blocking(found []flow.Found) []flow.Found {
	return slices.DeleteFunc(slices.Clone(found), func(f flow.Found) bool { return flow.Hint(f.Code) })
}

// pathPart is a name as a part of a problem's path.
func pathPart(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// valueAt is what stands at a problem's path: what a list holds is named by its
// id or its name, or by its place.
func valueAt(v any, path string) any {
	for _, part := range strings.Split(path, "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch x := v.(type) {
		case flow.M:
			v = x[part]
		case []any:
			v = nil
			for i, e := range x {
				m, _ := e.(flow.M)
				if m != nil && (m["id"] == part || m["name"] == part) || strconv.Itoa(i) == part {
					v = e
					break
				}
			}
		default:
			return nil
		}
	}
	return v
}

// declared is what an approval of the definition keeps of the commands it names,
// as JSON, and its hash: what publish and approve name as it was shown.
func (w automationWorld) declared(d flow.Definition) (string, string) {
	named := map[string]keptCommand{}
	for _, c := range flow.MayDo(d, w.inst).Commands {
		if kept, ok := w.kept[c.Name]; ok {
			named[c.Name] = kept
		}
	}
	return declaredJSON(named)
}

func declaredJSON(named map[string]keptCommand) (string, string) {
	b, _ := json.Marshal(named) // a map's keys in order
	sum := sha256.Sum256(b)
	return string(b), hex.EncodeToString(sum[:])
}

// keptInstallation is the installation as an approval kept it of its commands.
// Where that can't be read it holds none.
func keptInstallation(declared string) *flow.Installation {
	var kept map[string]keptCommand
	if json.Unmarshal([]byte(declared), &kept) != nil {
		kept = nil // changedCommands says so
	}
	inst := &flow.Installation{Commands: map[string]flow.Command{}}
	for name, k := range kept {
		inst.Commands[name] = flow.Command{Changes: k.Changes, LetsGo: k.LetsGo, Data: k.Data}
	}
	return inst
}

// commandChange is a command that is declared otherwise than when it was
// approved.
type commandChange struct {
	Command string      `json:"command"`
	Old     keptCommand `json:"old"`
	New     keptCommand `json:"new"`
}

// changedCommands holds what was kept at an approval against what the commands
// declare now. A command that is gone, or whose service didn't answer, is none
// that changed. Where what was kept can't be read, every command d asks for
// counts as changed.
func (w automationWorld) changedCommands(declared string, d flow.Definition) []commandChange {
	var kept map[string]keptCommand
	err := json.Unmarshal([]byte(declared), &kept)
	unread := err != nil
	if unread {
		log.Printf("automations: what an approval kept of its commands can't be read: %v", err)
		kept = map[string]keptCommand{}
		for _, c := range flow.MayDo(d, w.inst).Commands {
			kept[c.Name] = keptCommand{}
		}
	}
	out := []commandChange{}
	for name, old := range kept {
		now, there := w.kept[name]
		a, _ := json.Marshal(old)
		b, _ := json.Marshal(now)
		if unread || there && !bytes.Equal(a, b) {
			out = append(out, commandChange{Command: name, Old: old, New: now})
		}
	}
	slices.SortFunc(out, func(a, b commandChange) int { return strings.Compare(a.Command, b.Command) })
	return out
}
