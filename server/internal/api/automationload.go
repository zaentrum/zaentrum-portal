package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/automations"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Loading what ships (section What an automation is): the platform's own from
// the folder in the image, at start, and an addon's from extends.automations of
// its descriptor, as the descriptors are read. One that differs from the last
// loaded becomes that automation's next version; one that breaks a rule is left
// out with why, and the version loaded before goes on. When it loads is in
// automationloader.go.

// The owners of the two names no addon may have (R.C30).
const (
	platformOwner = "zaentrum"
	ownOwner      = "own"
)

// A full name is its owner's word, a dot and its own: lowercase letters, digits
// and hyphens, at most 32 of them after the dot. An addon whose key is no such
// word declares no automation.
var (
	ownerRule = regexp.MustCompile(`^[a-z0-9-]+$`)
	keyRule   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
)

// How long one change of the loading may take, and how many reasons a left-out
// one keeps.
const (
	automationLoadTimeout = 30 * time.Second
	mostLeftProblems      = 20
)

// leftWhy is why one that ships is not loaded: checksum, unreadable,
// too-large, fault, problems, unread, name, twice or path.
type leftWhy struct {
	Code     string       `json:"code"`
	Line     int          `json:"line,omitempty"`
	Fault    string       `json:"fault,omitempty"`
	Problems []flow.Found `json:"problems,omitempty"`
}

func leftOutAs(name, release string, why leftWhy) store.AutomationLeftOut {
	why.Problems = why.Problems[:min(len(why.Problems), mostLeftProblems)]
	b, _ := json.Marshal(why)
	return store.AutomationLeftOut{Name: name, Release: release, Why: string(b)}
}

// Two of them pass by themselves, and are tried again: a file that could not be
// had, and a code that was not read in time or whose reading broke.
const (
	whyUnreadable = "unreadable"
	whyUnread     = "unread"
)

// shippedOne is one that ships, as it was read.
type shippedOne struct {
	name, origin, release, checksum string
	code                            []byte
}

// checked is the definition of one that ships, or why it is left out. A service
// that didn't answer is not a command that is gone, so what it keeps from being
// told leaves nothing out; strict, for one that was left out for its problems
// and is loaded again, holds it back. A code nobody read is not taken for sound.
func checked(s shippedOne, w automationWorld, strict bool) (flow.Definition, *leftWhy, error) {
	d, lines, err := flow.Parse(string(s.code))
	var fault flow.Fault
	if errors.As(err, &fault) {
		return nil, &leftWhy{Code: "fault", Line: fault.Line, Fault: fault.Code}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	found := blocking(w.problems(d, lines))
	if !strict {
		found = slices.DeleteFunc(found, func(f flow.Found) bool { return f.Code == "no-answer" })
	}
	if len(found) > 0 {
		return nil, &leftWhy{Code: "problems", Problems: found}, nil
	}
	if w.unsure(d) {
		return nil, &leftWhy{Code: whyUnread}, nil
	}
	return d, nil, nil
}

// keep keeps a shipped one: the next version where its checksum is not the last
// loaded. Two servers at once take turns at its row, so it is one version. With
// after, it is kept only where the last loaded is still that one.
func keep(tx *store.AutomationTx, s shippedOne, d flow.Definition, w automationWorld, now time.Time, after *string) error {
	title := titleOf(d)
	if err := tx.Ensure(s.name, s.origin, title, now); err != nil {
		return err
	}
	row, err := tx.Get(s.name)
	if err != nil {
		return err
	}
	if after != nil && row.Checksum != *after {
		return nil
	}
	if row.Checksum == s.checksum {
		if row.RemovedAt == nil {
			return nil
		}
		return tx.Loaded(s.name, s.checksum)
	}
	approval, err := tx.Approval(s.name)
	if err != nil {
		return err
	}
	number, err := tx.AddVersion(store.AutomationVersion{Name: s.name, Code: flow.Write(d), Hash: flow.Hash(d),
		Release: s.release, CreatedAt: now})
	if err != nil {
		return err
	}
	if err := tx.Loaded(s.name, s.checksum); err != nil {
		return err
	}
	if err := tx.SetTitle(s.name, title); err != nil {
		return err
	}
	// Whether the approval goes on to it.
	if approval == nil {
		return nil
	}
	return carry(tx, row, *approval, number, d, w)
}

// ─── the platform's own ──────────────────────────────────────────────────────

// leftShipped is one of the platform's that was left out for its problems, or as
// its code was not read: what it is, the checksum that was loaded then, and what
// the page says. strict is of one that had problems.
type leftShipped struct {
	one         shippedOne
	after, said string
	strict      bool
}

// loadPlatform loads the folder of the image, once a process. After that, each
// reading of the descriptors loads again those that were left out for their
// problems, as what they call may be there by now, and those whose code was not
// read. One with a fault or a wrong name waits for the next image. The files are
// read first, then the codes, which wait for the scripts' place: each change of
// the database has its own limit.
func (a *API) loadPlatform(ctx context.Context, found *discovered, w automationWorld) error {
	p := &a.loads.platform
	p.Lock()
	defer p.Unlock()
	if p.loaded {
		if found == nil {
			return nil
		}
		return a.loadLeft(ctx, w)
	}
	shipped := a.loads.shipped
	if shipped == nil {
		shipped = automations.Shipped()
	}
	entries, err := fs.ReadDir(shipped, ".")
	if err != nil {
		return err
	}
	asking, asked := context.WithTimeout(ctx, automationLoadTimeout)
	release := a.loads.release(asking)
	asked()
	var ones []shippedOne
	there, left := []string{}, []store.AutomationLeftOut{}
	p.left = map[string]leftShipped{}
	for _, e := range entries {
		key, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || e.IsDir() {
			continue
		}
		name := platformOwner + "." + key
		if !keyRule.MatchString(key) {
			left = append(left, leftOutAs(name, release, leftWhy{Code: "name"}))
			continue
		}
		there = append(there, name)
		code, err := fs.ReadFile(shipped, e.Name())
		if err != nil {
			return err
		}
		ones = append(ones, shippedOne{name: name, origin: "platform", release: release, code: code, checksum: checksumOf(code)})
	}
	for _, one := range ones {
		name := one.name
		d, why, err := checked(one, a.withFlowsRead(ctx, a.withCodes(ctx, w, string(one.code)), one.name), false)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if why == nil {
			if err := a.changeLoaded(ctx, func(tx *store.AutomationTx) error {
				return keep(tx, one, d, w, a.clock(), nil)
			}); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			continue
		}
		log.Printf("automations: %s is left out: %s", name, why.Code)
		out := leftOutAs(name, release, *why)
		left = append(left, out)
		if why.Code != "problems" && why.Code != whyUnread {
			continue
		}
		var row store.Automation
		if err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) (err error) {
			if row, err = tx.Get(name); errors.Is(err, store.ErrNotFound) {
				err = nil
			}
			return err
		}); err != nil {
			return err
		}
		p.left[name] = leftShipped{one: one, after: row.Checksum, said: out.Why, strict: why.Code == "problems"}
		a.loads.failed(name, why.Code, "", time.Time{}, a.clock())
	}
	if err := a.changeLoaded(ctx, func(tx *store.AutomationTx) error {
		if err := removeGone(tx, a.clock(), func(row store.Automation) bool {
			return row.Origin == "platform" && !slices.Contains(there, row.Name)
		}); err != nil {
			return err
		}
		return tx.SetLeftOut("platform", "", left)
	}); err != nil {
		return err
	}
	p.loaded = true
	return nil
}

// changeLoaded is one change of the loading, with its limit.
func (a *API) changeLoaded(ctx context.Context, change func(tx *store.AutomationTx) error) error {
	ctx, done := context.WithTimeout(ctx, automationLoadTimeout)
	defer done()
	return a.autos.ChangeAutomations(ctx, change)
}

// loadLeft loads again those of the platform's that were left out for their
// problems, or as their code was not read; a.loads.platform is held.
func (a *API) loadLeft(ctx context.Context, w automationWorld) error {
	for name, l := range a.loads.platform.left {
		d, why, err := checked(l.one, a.withFlowsRead(ctx, a.withCodes(ctx, w, string(l.one.code)), name), l.strict)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if why != nil {
			said := leftOutAs(name, l.one.release, *why).Why
			if said != l.said {
				if err := a.changeLoaded(ctx, func(tx *store.AutomationTx) error { return tx.SetLeftWhy(name, said) }); err != nil {
					return err
				}
				l.said, l.strict = said, l.strict || why.Code == "problems"
				a.loads.platform.left[name] = l
			}
			continue
		}
		if err := a.changeLoaded(ctx, func(tx *store.AutomationTx) error {
			if err := keep(tx, l.one, d, w, a.clock(), &l.after); err != nil {
				return err
			}
			return tx.SetLeftWhy(name, "")
		}); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		delete(a.loads.platform.left, name)
		a.loads.fine(name)
	}
	return nil
}

// removeGone marks as removed what gone says is, and takes back its approvals,
// as a withdrawal does.
func removeGone(tx *store.AutomationTx, now time.Time, gone func(store.Automation) bool) error {
	rows, err := tx.All()
	if err != nil {
		return err
	}
	names := []string{}
	for _, row := range rows {
		if row.RemovedAt == nil && gone(row) {
			names = append(names, row.Name)
		}
	}
	if err := tx.Lock(names); err != nil {
		return err
	}
	for _, name := range names {
		if err := tx.Remove(name, now); err != nil {
			return err
		}
		if err := tx.Withdraw(name, "", now); err != nil {
			return err
		}
	}
	return nil
}

// ─── an addon's ──────────────────────────────────────────────────────────────

// declaredAutomation is an entry of extends.automations.
type declaredAutomation struct {
	Key    string `json:"key"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// reservedOwner says that a name is one an automation's full name begins with
// for the platform or the installation (R.C30): no addon declares under it, and
// no app is added under it.
func reservedOwner(key string) bool {
	return key == platformOwner || key == ownOwner || key == portalServiceName || key == catalogServiceName
}

// loadAddon loads what one installed addon declares, as the reading of job
// says. Its files are read first, with nothing held, then the codes of their
// scripts, which wait for the scripts' place; then all of it is kept in one change, which also marks as removed what it declares no more. An addon
// that didn't answer changes nothing, and neither does a reading that began
// before the addon was installed or refreshed, or before the reading it was
// loaded from last.
func (a *API) loadAddon(ctx context.Context, job addonLoad) error {
	addon := job.ad.Key
	// What the addon's own app serves under the addon's name. One of version 1
	// declares none, and says nothing about those it declared before.
	got, served := job.found.addons[addon]
	d := got.d
	if !served || d.Service != addon || reservedOwner(addon) || d.CapabilityVersion < 2 {
		return nil
	}
	if _, broken := d.leftOut(nil); broken {
		return nil
	}
	var extends struct {
		Automations []declaredAutomation `json:"automations"`
	}
	if given(d.Extends) && json.Unmarshal(d.Extends, &extends) != nil {
		log.Printf("automations: the addon %q declares extends.automations in no form that can be read", addon)
		return nil
	}
	var rows []store.Automation
	var leftNow []store.AutomationLeftOut
	if err := a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) (err error) {
		if rows, err = tx.All(); err != nil {
			return err
		}
		leftNow, err = tx.LeftOut()
		return err
	}); err != nil {
		return err
	}
	type coming struct {
		one shippedOne
		d   flow.Definition
	}
	var next []coming
	type had struct {
		name string
		as   declaredAutomation
		code []byte
	}
	var read []had
	declared, left := []string{}, []store.AutomationLeftOut{}
	release := clip(d.Version, 64)
	// leaves leaves one out. One that may come about by itself is not tried at
	// every reading.
	leaves := func(name string, as declaredAutomation, why leftWhy) {
		if why.Code == whyUnreadable || why.Code == whyUnread {
			a.loads.failed(name, why.Code, as.SHA256, job.ad.RefreshedAt, a.clock())
		} else {
			a.loads.fine(name)
		}
		if !slices.ContainsFunc(leftNow, func(l store.AutomationLeftOut) bool { return l.Name == name }) {
			log.Printf("automations: %s is left out: %s", name, why.Code)
		}
		left = append(left, leftOutAs(name, release, why))
	}
	// One limit for all of the addon's files together.
	files, cancel := context.WithTimeout(ctx, automationFilesTimeout)
	defer cancel()
	for _, e := range extends.Automations {
		name := addon + "." + e.Key
		switch {
		case !ownerRule.MatchString(addon) || !keyRule.MatchString(e.Key):
			left = append(left, leftOutAs(addon+"."+clip(e.Key, 32), release, leftWhy{Code: "name"}))
			continue
		case slices.Contains(declared, name):
			left = append(left, leftOutAs(name, release, leftWhy{Code: "twice"}))
			continue
		}
		declared = append(declared, name)
		i := slices.IndexFunc(rows, func(row store.Automation) bool { return row.Name == name })
		if i >= 0 && rows[i].RemovedAt == nil && strings.EqualFold(rows[i].Checksum, e.SHA256) {
			a.loads.fine(name)
			continue // loaded as it is
		}
		if why := a.loads.waits(name, e.SHA256, job.ad.RefreshedAt); why != "" {
			left = append(left, leftOutAs(name, release, leftWhy{Code: why}))
			continue
		}
		code, why := readShipped(files, got.address, e)
		if why != nil {
			leaves(name, e, *why)
			continue
		}
		read = append(read, had{name, e, code})
	}
	for _, r := range read {
		one := shippedOne{name: r.name, origin: "addon", release: release, code: r.code, checksum: checksumOf(r.code)}
		def, why, err := checked(one, a.withFlowsRead(ctx, a.withCodes(ctx, job.w, string(one.code)), one.name), false)
		if err != nil {
			return fmt.Errorf("%s: %w", r.name, err)
		}
		if why != nil {
			leaves(r.name, r.as, *why)
			continue
		}
		a.loads.fine(r.name)
		next = append(next, coming{one, def})
	}
	a.loads.forget(func(name string) bool {
		return strings.HasPrefix(name, addon+".") && !slices.Contains(declared, name)
	})

	return a.changeLoaded(ctx, func(tx *store.AutomationTx) error {
		installed, read, there, err := tx.AddonLoading(addon)
		if err != nil || !there || job.found.began.Before(installed) || job.found.began.Before(read) {
			return err
		}
		now := a.clock()
		// All the rows the addon has, locked by their names before any changes;
		// a new one is nobody else's until the change ends.
		all, err := tx.All()
		if err != nil {
			return err
		}
		names := []string{}
		for _, row := range all {
			if row.Origin == "addon" && strings.HasPrefix(row.Name, addon+".") {
				names = append(names, row.Name)
			}
		}
		if err := tx.Lock(names); err != nil {
			return err
		}
		for _, c := range next {
			if err := keep(tx, c.one, c.d, job.w, now, nil); err != nil {
				return fmt.Errorf("%s: %w", c.one.name, err)
			}
		}
		if err := removeGone(tx, now, func(row store.Automation) bool {
			return row.Origin == "addon" && strings.HasPrefix(row.Name, addon+".") && !slices.Contains(declared, row.Name)
		}); err != nil {
			return err
		}
		if err := tx.SetLeftOut("addon", addon, left); err != nil {
			return err
		}
		return tx.AddonLoaded(addon, job.found.began)
	})
}

// clip is at most the first n bytes of a text another wrote, as a column of
// text takes it.
func clip(s string, n int) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s[:min(len(s), n)], ""), "\x00", "")
}

func checksumOf(code []byte) string {
	sum := sha256.Sum256(code)
	return hex.EncodeToString(sum[:])
}

// readShipped reads an addon's code at its address, with the client and the
// limits the descriptors are read with, and holds the bytes as they came to the
// checksum the descriptor declares.
func readShipped(ctx context.Context, address string, e declaredAutomation) ([]byte, *leftWhy) {
	if capabilityPath(e.Path) != nil || strings.ContainsAny(e.Path, "{}") {
		return nil, &leftWhy{Code: "path"}
	}
	client := &http.Client{Timeout: addonReadTimeout, CheckRedirect: noRedirects}
	code, err := func() ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(address, "/")+e.Path, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, errors.New(resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, addonDescriptorLimit+1))
	}()
	switch {
	case err != nil:
		return nil, &leftWhy{Code: whyUnreadable}
	case len(code) > addonDescriptorLimit:
		return nil, &leftWhy{Code: "too-large"}
	case !strings.EqualFold(checksumOf(code), e.SHA256):
		return nil, &leftWhy{Code: "checksum"}
	}
	return code, nil
}

// errUnreadable is a version whose code can't be read any more.
var errUnreadable = errors.New("can't be read")

// carry has the approval that holds go on to the version number, where d asks
// for no new one: with who approved and when, and with what each command
// declared then. row is the automation as it was before that version. An
// approval of a version that can't be read, or whose kept declarations can't
// be, goes on to none.
func carry(tx *store.AutomationTx, row store.Automation, approval store.AutomationApproval, number int, d flow.Definition, w automationWorld) error {
	approved, err := definitionOf(tx, row.Name, approval.Number)
	if errors.Is(err, errUnreadable) {
		return nil
	}
	if err != nil || !carries(row.Origin, approved, d, w) {
		return err
	}
	kept, readable := stillKept(approval.Declared, d, w)
	if !readable {
		return nil
	}
	approval.Number, approval.Carried = number, true
	approval.Declared, approval.DeclaredHash = declaredJSON(kept)
	if err := tx.Approve(approval); err != nil {
		return err
	}
	return pruneParameters(tx, row, d)
}

// stillKept is what was kept at an approval of the commands d still names;
// readable is false where it can't be read.
func stillKept(declared string, d flow.Definition, w automationWorld) (out map[string]keptCommand, readable bool) {
	var all map[string]keptCommand
	if err := json.Unmarshal([]byte(declared), &all); err != nil {
		log.Printf("automations: what an approval kept of its commands can't be read: %v", err)
		return nil, false
	}
	out = map[string]keptCommand{}
	for _, c := range flow.MayDo(d, w.inst).Commands {
		if kept, ok := all[c.Name]; ok {
			out[c.Name] = kept
		}
	}
	return out, true
}

// carries says that a new version goes on without an approval (section
// Approving one): one whose meaning is the approved one's; and one of the
// platform's own, after an update, unless it asks for a command, a point, a
// start, a fact, an automation or a kind of data the approved one lacked, or no
// longer says fills.
func carries(origin string, approved, next flow.Definition, w automationWorld) bool {
	if flow.Hash(approved) == flow.Hash(next) {
		return true
	}
	if origin != "platform" {
		return false
	}
	was, is := flow.MayDo(approved, w.inst), flow.MayDo(next, w.inst)
	// What a question to a model holds can't be told where a service that says
	// it didn't answer.
	if len(is.Models) > 0 && len(w.silent(next)) > 0 {
		return false
	}
	names := func(m flow.May) []string {
		out := []string{}
		for _, c := range m.Commands {
			out = append(out, c.Name)
		}
		return out
	}
	within := func(has, had []string) bool {
		return !slices.ContainsFunc(has, func(x string) bool { return !slices.Contains(had, x) })
	}
	return within(names(is), names(was)) && within(is.Points, was.Points) && within(is.Facts, was.Facts) &&
		within(is.Automations, was.Automations) && within(is.Sends, was.Sends) && within(startsOf(next), startsOf(approved)) &&
		(is.Fills || !was.Fills)
}

// startsOf are what starts a run, each by what it is held to: its kind, its
// time, fact, point and automations. What it is called and where it leads is
// none of it.
func startsOf(d flow.Definition) []string {
	out := []string{}
	starts, _ := d["starts"].([]any)
	for _, x := range starts {
		s, _ := x.(flow.M)
		asks := flow.M{}
		for _, k := range []string{"kind", "cron", "fact", "where", "point", "of"} {
			if v, ok := s[k]; ok {
				asks[k] = v
			}
		}
		b, _ := json.Marshal(asks)
		out = append(out, string(b))
	}
	return out
}

// definitionOf is the definition of a version.
func definitionOf(tx *store.AutomationTx, name string, number int) (flow.Definition, error) {
	v, err := tx.Version(name, number)
	if err != nil {
		return nil, err
	}
	d, _, err := flow.Parse(v.Code)
	if err != nil {
		return nil, fmt.Errorf("version %d of %s %w: %w", number, name, errUnreadable, err)
	}
	return d, nil
}

// titleOf is the title a definition says, as a column of text takes it.
func titleOf(d flow.Definition) string {
	title, _ := d["title"].(string)
	return strings.ReplaceAll(title, "\x00", "")
}
