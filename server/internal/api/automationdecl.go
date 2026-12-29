package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/model"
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
		if !good {
			decl = &automationDecl{}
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

// declaredCall is a read a command declares: its plan, or what --wait reads.
type declaredCall struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	As     string          `json:"as"`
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

// The commands of portal-api that change something and are open all the same.
var portalChangesOpen = []string{"automations pause", "automations resume"}

// keptCommand is what an approval keeps of a command (section When a command
// changes). The method, the path and the document are held of an addon's alone:
// the platform's own may change with a release, which answers for them.
type keptCommand struct {
	Service string `json:"service"` // by its key
	Changes bool   `json:"changes"`
	// Data is null where the command says nothing of it.
	Data     []string        `json:"data"`
	LetsGo   bool            `json:"letsGo"`
	Method   string          `json:"method,omitempty"`
	Path     string          `json:"path,omitempty"`
	Document json.RawMessage `json:"document,omitempty"`
}

// automationWorld is what the installation offers automations, as it was read.
type automationWorld struct {
	inst *flow.Installation
	kept map[string]keptCommand
	// unanswered are the services that didn't answer: their commands are not
	// gone. unread: the installation could not be read at all.
	unanswered map[string]bool
	unread     bool
}

// The kinds of start and step the runner doesn't run yet. A wait for a fact is
// not run either, which problems says.
var automationsNotYet = flow.NotYet{
	Starts: []string{"fact", "measured", "point", "flow", "failed"},
	Steps:  []string{"each", "parallel", "script", "flow", "model", "ask", "answer"},
}

// installationOf makes the lists of the installation from one reading of its
// descriptors: found is nil where none could be made.
func installationOf(found *discovered, installed []model.Addon) automationWorld {
	w := automationWorld{
		inst: &flow.Installation{Commands: map[string]flow.Command{}, Points: map[string][]string{}, NotYet: automationsNotYet},
		kept: map[string]keptCommand{}, unanswered: map[string]bool{}, unread: found == nil,
	}
	if found == nil {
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
			switch {
			case !auto.Automation, held.Changes && !auto.Key,
				held.Changes && d.Service == portalServiceName && !addon && !slices.Contains(portalChangesOpen, c.Name):
				held.Closed = "not-open"
			case !plansAndWaitsRead(c):
				held.Closed = "not-a-read"
			}
			w.inst.Commands[name] = held
			kept := keptCommand{Service: key, Changes: held.Changes, Data: held.Data, LetsGo: held.LetsGo}
			if addon {
				kept.Method, kept.Path = strings.ToUpper(c.Method), c.Path
				kept.Document = canonicalJSON(c.Body)
			}
			w.kept[name] = kept
		}
	}
	for name := range found.unread {
		w.unanswered[name] = true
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
		}
	}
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
	problems = append(problems, factWaits(d["steps"], "steps")...)
	return flow.Locate(problems, lines)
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

// factWaits are the waits for a fact, which the runner doesn't run yet.
func factWaits(steps any, path string) []flow.Problem {
	out := []flow.Problem{}
	list, _ := steps.([]any)
	for _, x := range list {
		s, _ := x.(flow.M)
		id, _ := s["id"].(string)
		here := path + "/" + pathPart(id)
		if _, ok := s["fact"]; ok && s["kind"] == "wait" {
			out = append(out, flow.Problem{Path: here + "/fact", Code: "not-yet"})
		}
		out = append(out, factWaits(s["steps"], here+"/steps")...)
		branches, _ := s["branches"].([]any)
		for _, x := range branches {
			b, _ := x.(flow.M)
			name, _ := b["name"].(string)
			out = append(out, factWaits(b["steps"], here+"/branches/"+pathPart(name)+"/steps")...)
		}
	}
	return out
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
