package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// What an addon adds to the apps people watch in (19.C1): the section
// extends.chino of a descriptor of version 2, as portal-api reads it at an
// install and at every refresh, a chart addon's registration among them.
//
// The section is data. It names slots, the places an app draws; for each
// contribution to one, the values its slot hands the addon, a read at the
// addon portal-api makes, and a template that says how the answer is shown.
// It holds no code, markup, colour, size or address. An install holds it to
// the rules and limits of schema 1 and refuses a manifest whose section breaks
// one, with the reason, as it refuses every other part of a manifest: nothing
// is written. A section of a schema this platform doesn't know is set aside,
// and the install goes through without it.
//
// What an install accepted is kept with the addon's manifest (storedApps), as
// schema 1 reads it: no field the rules did not see, and no section set
// aside. Discovery passes none of it on to a CLI (clidiscovery.go).

const (
	// appsSchema is the schema of extends.chino this platform knows.
	appsSchema = 1
	// maxAppsSection bounds the section, as the addon wrote it.
	maxAppsSection = 64 << 10
)

// appsSetAside is what the install's check says of a section of a schema the
// platform doesn't know (chapter 19, Words).
const appsSetAside = "This platform doesn't know what this addon adds to the apps: nothing is added."

// AppsSection is extends.chino, as schema 1 declares it.
type AppsSection struct {
	Schema int `json:"schema"`
	// Pictures is the path at the addon under which its pictures lie. A
	// contribution's picture is a path under it.
	Pictures      string         `json:"pictures,omitempty"`
	Contributions []Contribution `json:"contributions"`
}

// Contribution is one thing an addon puts into a slot of the apps.
type Contribution struct {
	Key  string `json:"key"`
	Slot string `json:"slot"` // search.group | title.section | page | detail
	// Title is what an app writes after the addon's name: a group's or a
	// section's heading, a page's name. A detail has none.
	Title string `json:"title,omitempty"`
	Icon  string `json:"icon,omitempty"` // a page's, in a menu
	Role  string `json:"role,omitempty"` // user, also where it names none, or admin
	// Params are the values its read takes, each from what the slot hands
	// over; a detail's from what opened it.
	Params []ContributionValue `json:"params,omitempty"`
	// Read is a GET at the addon, its placeholders filled from the values. A
	// page whose rows each have a read of their own names none.
	Read *ContributionRead `json:"read,omitempty"`
	Show ContributionShow  `json:"show"`
	Ord  int               `json:"ord,omitempty"`
}

// ContributionValue is one value a read or an action takes.
type ContributionValue struct {
	Name string `json:"name"`
	In   string `json:"in,omitempty"`   // path | query
	Type string `json:"type,omitempty"` // string | int
	// From is what the slot hands over that the value is: search.words, or
	// title.kind, title.id, title.tmdb, title.imdb or title.tvdb.
	From string `json:"from,omitempty"`
	// Values map the value given to the value sent; then only those are
	// taken.
	Values json.RawMessage `json:"values,omitempty"`
}

// ContributionRead is a read at the addon: a GET of its path. A method and a
// body are read only to be refused.
type ContributionRead struct {
	Path   string          `json:"path"`
	Method json.RawMessage `json:"method,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// ContributionShow maps a read's answer onto a template's fields. Of the
// fields below, a template has those its comment names; the others are
// dropped as the section is read.
type ContributionShow struct {
	Template string `json:"template"` // cards | facts | rows | list | detail

	Items string            `json:"items,omitempty"` // cards, list
	When  *ContributionWhen `json:"when,omitempty"`  // cards, list
	Card  *ContributionCard `json:"card,omitempty"`  // cards

	Facts []ContributionFact `json:"facts,omitempty"` // facts, detail
	Rows  []ContributionRow  `json:"rows,omitempty"`  // rows
	Row   *ContributionItem  `json:"row,omitempty"`   // list
	Empty string             `json:"empty,omitempty"` // rows, list

	Title    string                `json:"title,omitempty"`    // detail
	Picture  string                `json:"picture,omitempty"`  // detail
	Text     string                `json:"text,omitempty"`     // detail
	Status   *ContributionStatus   `json:"status,omitempty"`   // detail
	Progress *ContributionProgress `json:"progress,omitempty"` // detail
	Actions  []ContributionAction  `json:"actions,omitempty"`  // detail
	Sections []ContributionSection `json:"sections,omitempty"` // detail
}

// ContributionWhen holds a path in the answer and one of is, not or set.
type ContributionWhen struct {
	Path string            `json:"path"`
	Is   []json.RawMessage `json:"is,omitempty"`
	Not  []json.RawMessage `json:"not,omitempty"`
	Set  *bool             `json:"set,omitempty"`
}

// ContributionCard is a card: a poster with a title and a line under it.
type ContributionCard struct {
	Title   string             `json:"title,omitempty"`
	Line    string             `json:"line,omitempty"`
	Picture string             `json:"picture,omitempty"`
	Badge   *ContributionBadge `json:"badge,omitempty"`
	Open    *ContributionOpen  `json:"open,omitempty"`
}

// ContributionBadge is a card's badge: a text, the words its values are
// written as, and the design system's tone for each.
type ContributionBadge struct {
	Text   string            `json:"text"`
	Values map[string]string `json:"values,omitempty"`
	Tones  map[string]string `json:"tones,omitempty"`
}

// ContributionStatus is a status: a text, the words its values are written
// as, and the design system's state for each.
type ContributionStatus struct {
	Text   string            `json:"text"`
	Values map[string]string `json:"values,omitempty"`
	States map[string]string `json:"states,omitempty"`
}

// ContributionFact is a label and a text or a time.
type ContributionFact struct {
	Label  string            `json:"label,omitempty"`
	Text   string            `json:"text,omitempty"`
	Time   string            `json:"time,omitempty"`
	Values map[string]string `json:"values,omitempty"`
	When   *ContributionWhen `json:"when,omitempty"`
}

// ContributionRow is a row of cards on a page: a read of its own, or items in
// the page's answer.
type ContributionRow struct {
	Title string            `json:"title"`
	Read  *ContributionRead `json:"read,omitempty"`
	Items string            `json:"items,omitempty"`
	When  *ContributionWhen `json:"when,omitempty"`
	Card  *ContributionCard `json:"card,omitempty"`
}

// ContributionItem is a list's row: one thing, with its actions.
type ContributionItem struct {
	Title    string                `json:"title,omitempty"`
	Line     string                `json:"line,omitempty"`
	Picture  string                `json:"picture,omitempty"`
	Note     string                `json:"note,omitempty"`
	Status   *ContributionStatus   `json:"status,omitempty"`
	Time     string                `json:"time,omitempty"`
	Progress *ContributionProgress `json:"progress,omitempty"`
	// More is the path to how many more there are of what the row stands for,
	// a whole number, 0 allowed.
	More    string               `json:"more,omitempty"`
	Open    *ContributionOpen    `json:"open,omitempty"`
	Actions []ContributionAction `json:"actions,omitempty"`
}

// ContributionProgress is how far something on its way is (19.C21), on a
// list's row or a page for one thing: the paths in the answer to its
// numbers, the addon's own words after them, its state, and where it shows.
type ContributionProgress struct {
	// Share is the path to how much is done, from 0 to 100.
	Share string `json:"share,omitempty"`
	// Done and Total are the paths to the bytes done and the bytes in all.
	Done  string `json:"done,omitempty"`
	Total string `json:"total,omitempty"`
	// Episodes are the paths to the episodes of a show that are there, and
	// of how many; where an answer gives them, they take the size's place.
	Episodes *ContributionEpisodes `json:"episodes,omitempty"`
	// Speed is the path to the bytes a second, Left to the seconds to go.
	Speed string `json:"speed,omitempty"`
	Left  string `json:"left,omitempty"`
	// Failed is the path to how many of the episodes read have failed, a whole
	// number, 0 allowed; LastReport the path to the time of the last report, in
	// RFC 3339.
	Failed     string `json:"failed,omitempty"`
	LastReport string `json:"lastReport,omitempty"`
	// Text is the addon's own words after the numbers.
	Text  string                     `json:"text,omitempty"`
	State *ContributionProgressState `json:"state,omitempty"`
	When  *ContributionWhen          `json:"when,omitempty"`
}

// ContributionEpisodes are the paths to a show's episodes that are there, and
// of how many.
type ContributionEpisodes struct {
	Done string `json:"done,omitempty"`
	Of   string `json:"of,omitempty"`
}

// ContributionProgressState is a progress's state: a text, and the state each
// of its values is: active, waiting or failed. Without one, active.
type ContributionProgressState struct {
	Text   string            `json:"text"`
	States map[string]string `json:"states,omitempty"`
}

// ContributionSection is a section of cards on a page for one thing; one
// whose when doesn't hold is left out.
type ContributionSection struct {
	Title string            `json:"title"`
	Items string            `json:"items,omitempty"`
	When  *ContributionWhen `json:"when,omitempty"`
	Card  *ContributionCard `json:"card,omitempty"`
}

// ContributionOpen says what a card or a row opens: a detail contribution of
// the same addon with every value it takes, or a library title by its id;
// else what opens where the first names nothing.
type ContributionOpen struct {
	Key  string            `json:"key,omitempty"`
	With map[string]string `json:"with,omitempty"`
	Item string            `json:"item,omitempty"`
	Else *ContributionOpen `json:"else,omitempty"`
}

// ContributionAction is a declared POST at the addon, offered on a list's row
// or a page for one thing.
type ContributionAction struct {
	Key     string              `json:"key"`
	Label   string              `json:"label"`
	When    *ContributionWhen   `json:"when,omitempty"`
	Danger  bool                `json:"danger,omitempty"`
	Params  []ContributionValue `json:"params,omitempty"`
	With    map[string]string   `json:"with,omitempty"`
	Call    *ContributionCall   `json:"call,omitempty"`
	Confirm *struct {
		Text string `json:"text"`
	} `json:"confirm,omitempty"`
	Done *struct {
		Toast string `json:"toast"`
	} `json:"done,omitempty"`
}

// ContributionCall is an action's call: a POST of its path, with its body.
type ContributionCall struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// Handed is what the contribution's slot hands the addon for it, in the order
// its values take it: the words typed in search, the title a page shows.
// Every call also says who the person is. It is all the slot hands over: a
// handover reaches a path only through a value that takes it with from, under
// that value's own name.
func (c *Contribution) Handed() []string {
	var out []string
	for _, p := range c.Params {
		if p.From != "" && !slices.Contains(out, p.From) {
			out = append(out, p.From)
		}
	}
	return out
}

// The slots of schema 1: the templates each takes, what each hands over, and
// how many contributions of one addon go to each.
var (
	appsSlots     = []string{"search.group", "title.section", "page", "detail"}
	slotTemplates = map[string][]string{
		"search.group":  {"cards"},
		"title.section": {"cards", "facts"},
		"page":          {"rows", "list"},
		"detail":        {"detail"},
	}
	slotHandsOver = map[string][]string{
		"search.group":  {"search.words"},
		"title.section": {"title.kind", "title.id", "title.tmdb", "title.imdb", "title.tvdb"},
	}
	slotLimit = map[string]int{"search.group": 1, "title.section": 2, "page": 2, "detail": 4}
	// slotFromRequired: a contribution to these takes no value its slot does
	// not hand over. A detail's values are what opened it.
	slotFromRequired = map[string]bool{"search.group": true, "title.section": true, "page": true}
	// slotTitled: a group, a section and a page are named by their title.
	slotTitled = map[string]bool{"search.group": true, "title.section": true, "page": true}
)

// The limits of schema 1.
const (
	maxContributions = 9
	maxTitle         = 40 // a contribution's, a row's on a page, a section's on a page for one thing
	maxCardTitle     = 80
	maxCardLine      = 40
	maxCardBadge     = 12
	maxItemTitle     = 80
	maxItemLine      = 40
	maxItemNote      = 80
	maxStatus        = 24
	maxFactLabel     = 24
	maxFactText      = 80
	maxFacts         = 6
	maxDetailTitle   = 120
	maxDetailFact    = 40
	maxDetailText    = 600
	maxDetailSection = 4
	maxActionLabel   = 24
	maxActionAsk     = 200
	maxActionToast   = 120
	maxActions       = 3
	maxEmpty         = 120
	maxPageRows      = 6
	maxValues        = 8
	// A progress's (19.C21): its text, its share, its time left, in seconds,
	// its episodes, and its done, total and speed: whole numbers up to the
	// largest whole number every app reads exactly, 2^53 - 1.
	maxProgressText     = 40
	maxProgressShare    = 100
	maxProgressLeft     = 30 * 24 * 60 * 60
	maxProgressEpisodes = 9999
	maxProgressWhole    = 1<<53 - 1
	// A progress's failed count and a row's "how many more": whole numbers up
	// to 9999, as the episodes are.
	maxProgressFailed = 9999
	maxItemMore       = 9999
)

// contributionKey is a contribution's key, and an action's: one word of
// lowercase letters, digits and hyphens that starts with a letter, 32
// characters at the most. An icon is a name of the same shape, as the
// palette's are.
var contributionKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// routeWords are the words the routes the apps ask keep beside a
// contribution's key: no contribution is keyed by one.
var routeWords = map[string]bool{"pictures": true, "actions": true, "contributions": true}

// valueName is a value's name: camelCase, a lowercase letter and then
// letters and digits.
var valueName = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)

// The design system's tones of a badge and states of a status (19.6).
var (
	badgeTones   = []string{"neutral", "blue", "green", "amber"}
	statusStates = []string{"neutral", "information", "success", "warning", "error"}
	// A progress's states, which draw its bar blue, grey or red (19.C21).
	progressStates = []string{"active", "waiting", "failed"}
)

// handedOver reports whether a name is one a slot hands over.
func handedOver(name string) bool {
	for _, names := range slotHandsOver {
		if slices.Contains(names, name) {
			return true
		}
	}
	return false
}

// appsOwnWords are the apps' own words for their views and menus: no
// contribution is titled by one.
var appsOwnWords = map[string]bool{
	"home": true, "movies": true, "shows": true, "watchlist": true, "zap": true, "downloads": true,
	"search": true, "notifications": true, "settings": true, "account": true, "sign out": true,
	"help": true, "more": true,
}

// What names an address in a text or a path: a scheme with a slash after it,
// anywhere, which an address reads as a host whether one slash follows or
// two, and a backslash as a slash; a host without a scheme at the start of a
// word, //host, \\host or www.; and a scheme that leads somewhere with no
// host, mailto: or javascript:, before what it leads to. A letter of any
// script, or a digit, is part of a word. A text is plain text and leads
// nowhere, so none of it is in one.
var (
	schemeAndHost = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*:[/\\]`)
	hostAlone     = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}/\\])[/\\]{2,}[^\s/\\]|(?:^|[^\p{L}\p{N}.-])www\.`)
	schemeAlone   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}+.-])(?:javascript|vbscript|data|mailto|tel|sms|file|blob|about):\S`)
)

// namesAddress reports whether a text names a scheme or a host, as it is
// written or as it reads (folded): a full-width solidus or a character that
// shows nothing hides none.
func namesAddress(s string) bool {
	for _, text := range []string{s, folded(s)} {
		if schemeAndHost.MatchString(text) || hostAlone.MatchString(text) || schemeAlone.MatchString(text) {
			return true
		}
	}
	return false
}

// folded is a text as it reads: without the characters that show nothing, in
// its compatibility form (NFKC). The apps' own words and an address are
// looked for in it, so a full-width letter, a soft hyphen or a space of no
// width hides neither. A letter of another script that only looks like one
// is not folded: there is no table of lookalikes.
func folded(s string) string {
	shows := func(s string) string {
		return strings.Map(func(r rune) rune {
			if ignorable(r) {
				return -1
			}
			return r
		}, s)
	}
	return shows(norm.NFKC.String(shows(s)))
}

// ignorable reports whether a character is a default-ignorable code point
// (Unicode's derived property): a format character, a variation selector, a
// filler, which shows nothing where it is not understood.
func ignorable(r rune) bool {
	switch {
	case unicode.Is(unicode.White_Space, r), unicode.Is(unicode.Prepended_Concatenation_Mark, r),
		r >= 0xfff9 && r <= 0xfffb, r >= 0x13430 && r <= 0x1343f:
		return false
	}
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
		unicode.Is(unicode.Variation_Selector, r)
}

// encodedBrace reports whether a path holds a brace percent-encoded, which a
// value would be read as filling, or the addon would read as one.
func encodedBrace(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "%7b") || strings.Contains(lower, "%7d")
}

// appsReading is what an install makes of a descriptor's extends.chino.
type appsReading struct {
	// section is what the install accepted; nil where the descriptor has no
	// section, or where it is set aside.
	section *AppsSection
	// setAside: the section is of a schema this platform doesn't know.
	// schema is what it said, for the log.
	setAside bool
	schema   string
}

// contributions is how many contributions the install accepted.
func (r appsReading) contributions() int {
	if r.section == nil {
		return 0
	}
	return len(r.section.Contributions)
}

// chinoOf is the section extends.chino of a descriptor's extends, as the
// addon wrote it: nil where there is none, or where extends is no object.
func chinoOf(extends json.RawMessage) json.RawMessage {
	if !given(extends) {
		return nil
	}
	var products map[string]json.RawMessage
	if json.Unmarshal(extends, &products) != nil {
		return nil
	}
	if raw := products["chino"]; given(raw) {
		return raw
	}
	return nil
}

// given reports whether a raw part was written, and is not null: a JSON null
// says nothing.
func given(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// schemaOf says whether a section is of the schema this platform knows, and
// what it said: a section that is no object, says no schema, or says another
// is of none it knows.
func schemaOf(section json.RawMessage) (known bool, said string) {
	var head struct {
		Schema json.RawMessage `json:"schema"`
	}
	if trimmed := bytes.TrimSpace(section); len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(section, &head) != nil {
		return false, "none"
	}
	said = strings.TrimSpace(string(head.Schema))
	if said == "" {
		return false, "none"
	}
	return said == fmt.Sprint(appsSchema), said
}

// readApps reads a descriptor's extends.chino as an install does: nothing
// where a descriptor of version 2 declares none, or where the descriptor is
// of version 1, which never declared one; set aside where it is of a schema
// this platform doesn't know; and otherwise held to the rules and limits of
// schema 1, a manifestError saying which it breaks.
func readApps(d Descriptor) (appsReading, error) {
	if d.CapabilityVersion < 2 {
		return appsReading{}, nil
	}
	raw := chinoOf(d.Extends)
	if raw == nil {
		return appsReading{}, nil
	}
	if known, said := schemaOf(raw); !known {
		return appsReading{setAside: true, schema: said}, nil
	}
	if n := len(raw); n > maxAppsSection {
		return appsReading{}, invalid("extends.chino: the section has %d bytes, and it has %d KiB at the most", n, maxAppsSection>>10)
	}
	// What a descriptor is held to, it is held to here too: no key twice in
	// an object, nor two that differ only by case.
	if _, err := checkJSON(raw); err != nil {
		return appsReading{}, invalid("extends.chino: %v", err)
	}
	s, err := decodeApps(raw)
	if err != nil {
		return appsReading{}, invalid("extends.chino: %v", err)
	}
	if why := progressPlaced(raw, s); why != "" {
		return appsReading{}, invalid("extends.chino: %s", why)
	}
	if why := s.breaks(); why != "" {
		return appsReading{}, invalid("extends.chino: %s", why)
	}
	return appsReading{section: s}, nil
}

// decodeApps decodes a section of schema 1, and leaves of each contribution's
// show the fields its template has.
func decodeApps(raw json.RawMessage) (*AppsSection, error) {
	var s AppsSection
	if err := json.Unmarshal(raw, &s); err != nil {
		var typed *json.UnmarshalTypeError
		if errors.As(err, &typed) && typed.Field != "" {
			return nil, fmt.Errorf("%q is %s, which is not what schema 1 declares there, so the section cannot be held to its rules", typed.Field, typed.Value)
		}
		return nil, errors.New("it is not what schema 1 declares, so it cannot be held to its rules")
	}
	for i := range s.Contributions {
		c := &s.Contributions[i]
		c.Show.onlyItsTemplate()
		c.canonicalise()
	}
	return &s, nil
}

// canonicalise writes the parts a contribution keeps as the addon wrote them
// — what a value is sent as, what a when compares with, a call's body — in
// one spelling, its keys in order, and a call's method in capitals: so an
// object written in another order is the same section, and keeps its hash.
func (c *Contribution) canonicalise() {
	values := func(ps []ContributionValue) {
		for i := range ps {
			ps[i].Values = canonicalJSON(ps[i].Values)
		}
	}
	when := func(w *ContributionWhen) {
		if w == nil {
			return
		}
		for i := range w.Is {
			w.Is[i] = canonicalJSON(w.Is[i])
		}
		for i := range w.Not {
			w.Not[i] = canonicalJSON(w.Not[i])
		}
	}
	actions := func(as []ContributionAction) {
		for i := range as {
			a := &as[i]
			when(a.When)
			values(a.Params)
			if a.Call != nil {
				a.Call.Method = strings.ToUpper(a.Call.Method)
				a.Call.Body = canonicalJSON(a.Call.Body)
			}
		}
	}
	values(c.Params)
	show := &c.Show
	when(show.When)
	for i := range show.Facts {
		when(show.Facts[i].When)
	}
	for i := range show.Rows {
		when(show.Rows[i].When)
	}
	for i := range show.Sections {
		when(show.Sections[i].When)
	}
	if show.Row != nil {
		actions(show.Row.Actions)
		if show.Row.Progress != nil {
			when(show.Row.Progress.When)
		}
	}
	actions(show.Actions)
	if show.Progress != nil {
		when(show.Progress.When)
	}
}

// canonicalJSON is a JSON value in one spelling: an object's keys in order,
// no space, a number as it was written.
func canonicalJSON(raw json.RawMessage) json.RawMessage {
	if !given(raw) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return b
}

// onlyItsTemplate leaves of a show the fields its template has: the others
// are none of its, and are neither held to the rules nor kept.
func (s *ContributionShow) onlyItsTemplate() {
	all := *s
	*s = ContributionShow{Template: all.Template}
	switch all.Template {
	case "cards":
		s.Items, s.When, s.Card = all.Items, all.When, all.Card
	case "facts":
		s.Facts = all.Facts
	case "rows":
		s.Rows, s.Empty = all.Rows, all.Empty
	case "list":
		s.Items, s.When, s.Row, s.Empty = all.Items, all.When, all.Row, all.Empty
	case "detail":
		s.Title, s.Picture, s.Facts, s.Text = all.Title, all.Picture, all.Facts, all.Text
		s.Status, s.Progress, s.Actions, s.Sections = all.Status, all.Progress, all.Actions, all.Sections
	}
}

// keptExtends is a descriptor's extends as an install keeps it, and as a
// manifest's hash is made of: chino's section as schema 1 reads it, and
// nothing else — no product the platform doesn't know, and no section set
// aside, so that a platform that comes to know its schema reads it at a
// refresh, and holds it to the rules then, rather than take it from what it
// kept. A section that cannot be read is kept as written, so that it is told
// from one an install accepted.
func keptExtends(d Descriptor) json.RawMessage {
	raw := chinoOf(d.Extends)
	if d.CapabilityVersion < 2 || raw == nil {
		return nil
	}
	if known, _ := schemaOf(raw); !known {
		return nil
	}
	var section any = raw
	if s, err := decodeApps(raw); err == nil {
		section = s
	}
	b, err := json.Marshal(map[string]any{"chino": section})
	if err != nil {
		return nil
	}
	return b
}

// storedApps is the section an install accepted, as the addon's manifest
// keeps it; false where it accepted none.
func storedApps(manifest json.RawMessage) (*AppsSection, bool) {
	var d struct {
		Extends json.RawMessage `json:"extends"`
	}
	if len(manifest) == 0 || json.Unmarshal(manifest, &d) != nil {
		return nil, false
	}
	raw := chinoOf(d.Extends)
	if raw == nil {
		return nil, false
	}
	s, err := decodeApps(raw)
	if err != nil {
		return nil, false
	}
	return s, true
}

// breaks holds a section of schema 1 to its rules and limits, and says which
// it breaks: "" for none.
func (s *AppsSection) breaks() string {
	// The pictures are one path, under which every picture lies.
	if p := s.Pictures; p != "" {
		switch err := capabilityPath(p); {
		case err != nil:
			return fmt.Sprintf("its pictures %q break the rule of a path: %v", p, err)
		case namesAddress(p):
			return fmt.Sprintf("its pictures %q name an address: a description holds no address", p)
		case strings.ContainsAny(p, "?{}") || encodedBrace(p):
			return fmt.Sprintf("its pictures %q hold a query or a brace: they are one path, under which every picture lies", p)
		}
	}
	// Each contribution's key and slot, and how many go to each slot.
	keys := map[string]bool{}
	bySlot := map[string]int{}
	details := map[string]*Contribution{}
	for i := range s.Contributions {
		c := &s.Contributions[i]
		switch {
		case !contributionKey.MatchString(c.Key):
			return fmt.Sprintf("contributions[%d] has the key %q, which is not of its shape: one word of lowercase letters, digits and hyphens that starts with a letter, 32 characters at the most", i, c.Key)
		case routeWords[c.Key]:
			return fmt.Sprintf("contributions[%d] has the key %q, a word the routes the apps ask keep beside a contribution's key: pictures, actions, contributions", i, c.Key)
		case keys[c.Key]:
			return fmt.Sprintf("two contributions have the key %q, and a key is one contribution's", c.Key)
		case slotTemplates[c.Slot] == nil:
			return fmt.Sprintf("the contribution %q goes to the slot %q, which is none of schema 1's: %s", c.Key, c.Slot, strings.Join(appsSlots, ", "))
		}
		keys[c.Key] = true
		bySlot[c.Slot]++
		if c.Slot == "detail" {
			details[c.Key] = c
		}
	}
	if n := len(s.Contributions); n > maxContributions {
		return fmt.Sprintf("it declares %d contributions, and an addon declares %d at the most", n, maxContributions)
	}
	for _, slot := range appsSlots {
		if n := bySlot[slot]; n > slotLimit[slot] {
			return fmt.Sprintf("it declares %d contributions to %s, and an addon declares %d there at the most", n, slot, slotLimit[slot])
		}
	}
	for i := range s.Contributions {
		check := &contributionCheck{c: &s.Contributions[i], details: details, pictures: s.Pictures}
		check.run()
		if check.why != "" {
			return check.why
		}
	}
	return ""
}

// contributionCheck holds one contribution to the rules, and keeps the first
// it breaks.
type contributionCheck struct {
	c *Contribution
	// details are the addon's detail contributions, by key, which an open
	// names; pictures are the section's pictures, "" where it names none.
	details  map[string]*Contribution
	pictures string
	why      string
}

func (k *contributionCheck) failf(format string, args ...any) {
	if k.why == "" {
		k.why = fmt.Sprintf("the contribution %q ", k.c.Key) + fmt.Sprintf(format, args...)
	}
}

// blank reports whether a text says nothing as it reads.
func blank(s string) bool { return strings.TrimSpace(folded(s)) == "" }

func (k *contributionCheck) run() {
	c := k.c
	show := &c.Show
	if !slices.Contains(slotTemplates[c.Slot], show.Template) {
		k.failf("shows the template %q, which the slot %s doesn't take: it takes %s", show.Template, c.Slot, strings.Join(slotTemplates[c.Slot], " or "))
		return
	}
	// Its title: a group, a section and a page are named by it, and by none
	// of the apps' own words, as it reads.
	if slotTitled[c.Slot] && blank(c.Title) {
		k.failf("goes to %s and has no title: a group, a section and a page are named by it", c.Slot)
		return
	}
	if word := strings.Join(strings.Fields(strings.ToLower(folded(c.Title))), " "); appsOwnWords[word] {
		k.failf("is titled %q, which is one of the apps' own words for their views and menus", c.Title)
		return
	}
	k.text("title", c.Title, maxTitle)
	if c.Icon != "" && !contributionKey.MatchString(c.Icon) {
		k.failf("names the icon %q, which is no name of the portal's palette: a word of lowercase letters, digits and hyphens", c.Icon)
	}
	switch c.Role {
	case "", "user", "admin":
	default:
		k.failf("names the role %q, which is none a contribution has: user or admin", c.Role)
	}

	// Its values, and what its slot hands over.
	k.values("", c.Params)
	for _, p := range c.Params {
		switch handed := slotHandsOver[c.Slot]; {
		case p.From == "" && slotFromRequired[c.Slot]:
			k.failf("takes the value %q with no from: a contribution to %s takes only what its slot hands over", p.Name, c.Slot)
		case p.From != "" && !slices.Contains(handed, p.From):
			over := "nothing"
			if len(handed) > 0 {
				over = strings.Join(handed, ", ")
			}
			k.failf("takes the value %q from %q, which the slot %s doesn't hand over: it hands over %s", p.Name, p.From, c.Slot, over)
		}
	}
	k.read("read", c.Read)

	// What it shows.
	switch show.Template {
	case "cards":
		k.text("show.items", show.Items, 0)
		k.when("show.when", show.When)
		k.card("show.card", show.Card)
	case "facts":
		k.facts("show.facts", show.Facts, maxFactText)
	case "rows":
		if n := len(show.Rows); n > maxPageRows {
			k.failf("has %d rows in show.rows, and a page has %d at the most", n, maxPageRows)
		}
		for i := range show.Rows {
			row, where := &show.Rows[i], fmt.Sprintf("show.rows[%d]", i)
			k.text(where+".title", row.Title, maxTitle)
			k.read(where+".read", row.Read)
			k.text(where+".items", row.Items, 0)
			k.when(where+".when", row.When)
			k.card(where+".card", row.Card)
		}
		k.text("show.empty", show.Empty, maxEmpty)
	case "list":
		k.text("show.items", show.Items, 0)
		k.when("show.when", show.When)
		k.item("show.row", show.Row)
		k.text("show.empty", show.Empty, maxEmpty)
	case "detail":
		k.text("show.title", show.Title, maxDetailTitle)
		k.picture("show.picture", show.Picture)
		k.facts("show.facts", show.Facts, maxDetailFact)
		k.text("show.text", show.Text, maxDetailText)
		k.status("show.status", show.Status)
		k.progress("show.progress", show.Progress)
		k.actions("show.actions", show.Actions)
		if n := len(show.Sections); n > maxDetailSection {
			k.failf("has %d sections in show.sections, and a page for one thing has %d at the most", n, maxDetailSection)
		}
		for i := range show.Sections {
			sec, where := &show.Sections[i], fmt.Sprintf("show.sections[%d]", i)
			k.text(where+".title", sec.Title, maxTitle)
			k.text(where+".items", sec.Items, 0)
			k.when(where+".when", sec.When)
			k.card(where+".card", sec.Card)
		}
	}
}

// values holds the values a contribution or an action takes to their limit,
// their names, their types, where they go and what they are sent as. where
// is the action's, "" for the contribution's own. An action's value goes
// into its call's body too, as a command's input does.
func (k *contributionCheck) values(where string, params []ContributionValue) {
	of, at, ins := "a contribution", "params", []string{"", "path", "query"}
	if where != "" {
		of, at, ins = "an action", where+".params", []string{"", "path", "query", "body"}
	}
	if n := len(params); n > maxValues {
		k.failf("takes %d values in %s, and %s takes %d at the most", n, at, of, maxValues)
	}
	names := map[string]bool{}
	for i, p := range params {
		value := fmt.Sprintf("%s[%d]", at, i)
		k.text(value+".name", p.Name, 0)
		switch {
		case !valueName.MatchString(p.Name):
			k.failf("takes a value named %q in %s, which is no name in camelCase: a lowercase letter, then letters and digits", p.Name, value)
		case names[p.Name]:
			k.failf("takes two values named %q in %s, and a name is one value's", p.Name, at)
		case p.Type != "" && p.Type != "string" && p.Type != "int":
			k.failf("takes the value %q of the type %q in %s, which is neither string nor int", p.Name, p.Type, at)
		case !slices.Contains(ins, p.In) && where == "":
			k.failf("takes the value %q in %q, which is neither path nor query", p.Name, p.In)
		case !slices.Contains(ins, p.In):
			k.failf("takes the value %q in %q in %s, which is neither path, query nor body", p.Name, p.In, at)
		case given(p.Values) && !sentAs(p.Values, p.Type):
			kind := "string"
			if p.Type == "int" {
				kind = "whole number"
			}
			k.failf("takes the value %q with values in %s that are no map from each value given to the %s it is sent as", p.Name, value, kind)
		}
		names[p.Name] = true
	}
}

// sentAs reports whether a value's values are what they are declared as: a
// map from each value given to the value sent, of the value's type.
func sentAs(raw json.RawMessage, typ string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	for _, sent := range m {
		if typ == "int" {
			// A number, never a string that holds one.
			var n json.Number
			if t := bytes.TrimSpace(sent); len(t) == 0 || t[0] == '"' || json.Unmarshal(sent, &n) != nil {
				return false
			}
			if _, err := n.Int64(); err != nil {
				return false
			}
			continue
		}
		var s string
		if json.Unmarshal(sent, &s) != nil {
			return false
		}
	}
	return true
}

// read holds a read to the rules: a path that is a GET at the addon, which
// names no method and carries no body, and each of whose placeholders a value
// of the contribution fills.
func (k *contributionCheck) read(where string, r *ContributionRead) {
	if r == nil {
		return
	}
	switch {
	case given(r.Method):
		k.failf("names a method for its %s: a read is a GET at the addon", where)
	case given(r.Body):
		k.failf("names a body for its %s: a read is a GET at the addon, and carries none", where)
	}
	k.path("its "+where, r.Path, func(name string) string {
		switch {
		case slices.ContainsFunc(k.c.Params, func(p ContributionValue) bool { return p.Name == name }):
			return ""
		case handedOver(name):
			return "names what a slot hands over, which reaches a path only through a value that takes it with from, under that value's own name"
		}
		return "no value of it fills"
	})
}

// pathPlaceholder is a {name} in a path, which a value fills inside one
// segment.
var pathPlaceholder = regexp.MustCompile(`\{([^{}]*)\}`)

// path holds a declared path to the rules: the rule of a path; no address, as
// it is written; no brace percent-encoded; and every placeholder filled,
// unfilled saying why one isn't ("" for one that is), so that no call goes
// out with a brace in its path.
func (k *contributionCheck) path(where, p string, unfilled func(name string) string) {
	switch err := capabilityPath(p); {
	case err != nil:
		k.failf("declares the path %q for %s, which breaks the rule of a path: %v", p, where, err)
		return
	case namesAddress(p):
		k.failf("names an address in the path %q for %s: a description holds no address", p, where)
		return
	case encodedBrace(p):
		k.failf("declares the path %q for %s, which holds a brace percent-encoded", p, where)
		return
	}
	for _, m := range pathPlaceholder.FindAllStringSubmatch(p, -1) {
		if why := unfilled(m[1]); why != "" {
			k.failf("declares the path %q for %s, whose placeholder %q %s", p, where, m[0], why)
			return
		}
	}
	if strings.ContainsAny(pathPlaceholder.ReplaceAllString(p, ""), "{}") {
		k.failf("declares the path %q for %s, which holds a brace that opens or closes no placeholder", p, where)
	}
}

// text holds a declared text to the rules: plain text, with no control
// character, no bidirectional formatting character and no line or paragraph
// separator, naming no address as it reads, and no longer than its limit;
// limit 0 is none. A character that shows nothing is the text's own — a
// joiner in Persian, a soft hyphen, an emoji's selector — and is only left
// out where the text is read for an address, the apps' own words or nothing
// at all (folded).
func (k *contributionCheck) text(where, s string, limit int) {
	if k.why != "" || s == "" {
		return
	}
	for _, r := range s {
		switch {
		case unicode.IsControl(r):
			k.failf("holds a control character in %s: %q", where, s)
			return
		case unicode.Is(unicode.Bidi_Control, r):
			k.failf("holds a bidirectional formatting character in %s: %q", where, s)
			return
		}
	}
	if namesAddress(s) {
		k.failf("names an address in %s, %q: a description holds no address", where, s)
		return
	}
	if strings.ContainsAny(s, "\u2028\u2029") {
		k.failf("holds a line or paragraph separator in %s: %q", where, s)
		return
	}
	if n := utf8.RuneCountInString(s); limit > 0 && n > limit {
		k.failf("has %d characters in %s, which takes %d at the most", n, where, limit)
	}
}

// words holds the words a map writes values as to what their text is held
// to.
func (k *contributionCheck) words(where string, m map[string]string, limit int) {
	for _, value := range sortedKeys(m) {
		k.text(fmt.Sprintf("%s[%q]", where, value), m[value], limit)
	}
}

// oneOf holds the tones of a badge or the states of a status to the design
// system's (19.6).
func (k *contributionCheck) oneOf(where, what string, m map[string]string, names []string) {
	for _, value := range sortedKeys(m) {
		if !slices.Contains(names, m[value]) {
			k.failf("gives %q the %s %q in %s, which is none of the design system's: %s", value, what, m[value], where, strings.Join(names, ", "))
			return
		}
	}
}

// picture holds a picture to the rules: a text, one the section's pictures
// lie under, and, written out with no placeholder, a path under them as it
// is decoded.
func (k *contributionCheck) picture(where, p string) {
	if p == "" {
		return
	}
	k.text(where, p, 0)
	if k.pictures == "" {
		k.failf("shows a picture in %s, and the section names no pictures: a picture is a path under them", where)
		return
	}
	if strings.ContainsAny(p, "{}") {
		return
	}
	if err := capabilityPath(p); err != nil {
		k.failf("shows the picture %q in %s, which breaks the rule of a path: %v", p, where, err)
		return
	}
	// Both are held to the rule of a path, so both decode.
	path, _, _ := strings.Cut(p, "?")
	decoded, _ := decodePath(path)
	under, _ := decodePath(strings.TrimSuffix(k.pictures, "/") + "/")
	if !strings.HasPrefix(decoded, under) {
		k.failf("shows the picture %q in %s, which is no path under the section's pictures %q", p, where, k.pictures)
	}
}

func (k *contributionCheck) when(where string, w *ContributionWhen) {
	if w != nil {
		k.text(where+".path", w.Path, 0)
	}
}

func (k *contributionCheck) card(where string, c *ContributionCard) {
	if c == nil {
		return
	}
	// A card is named by its title: an app leaves one without it out.
	if blank(c.Title) {
		k.failf("has a card in %s with no title: a card is named by it", where)
		return
	}
	k.text(where+".title", c.Title, maxCardTitle)
	k.text(where+".line", c.Line, maxCardLine)
	k.picture(where+".picture", c.Picture)
	if c.Badge != nil {
		if blank(c.Badge.Text) {
			k.failf("has a badge in %s with no text", where+".badge")
		}
		k.text(where+".badge.text", c.Badge.Text, maxCardBadge)
		k.words(where+".badge.values", c.Badge.Values, maxCardBadge)
		k.oneOf(where+".badge.tones", "tone", c.Badge.Tones, badgeTones)
	}
	k.open(where+".open", c.Open)
}

func (k *contributionCheck) item(where string, r *ContributionItem) {
	if r == nil {
		return
	}
	// A list's row is named by its title: an app leaves one without it out.
	if blank(r.Title) {
		k.failf("has a row in %s with no title: a row is named by it", where)
		return
	}
	k.text(where+".title", r.Title, maxItemTitle)
	k.text(where+".line", r.Line, maxItemLine)
	k.picture(where+".picture", r.Picture)
	k.text(where+".note", r.Note, maxItemNote)
	k.status(where+".status", r.Status)
	k.text(where+".time", r.Time, 0)
	k.progress(where+".progress", r.Progress)
	k.answerPath(where+".more", r.More, "more")
	k.open(where+".open", r.Open)
	k.actions(where+".actions", r.Actions)
}

func (k *contributionCheck) status(where string, s *ContributionStatus) {
	if s == nil {
		return
	}
	k.text(where+".text", s.Text, maxStatus)
	k.words(where+".values", s.Values, maxStatus)
	k.oneOf(where+".states", "state", s.States, statusStates)
}

// facts holds facts to their limits: six, each a label and a text of limit.
// A fact is named by its label and shows a text or a time (19.6, 19.9): an
// app leaves one without either out, so the install refuses it.
func (k *contributionCheck) facts(where string, facts []ContributionFact, limit int) {
	if n := len(facts); n > maxFacts {
		k.failf("has %d facts in %s, and %d at the most", n, where, maxFacts)
	}
	for i := range facts {
		f, at := &facts[i], fmt.Sprintf("%s[%d]", where, i)
		if blank(f.Label) {
			k.failf("has a fact in %s with no label: a fact is named by it", at)
			return
		}
		if blank(f.Text) && blank(f.Time) {
			k.failf("has a fact in %s with neither a text nor a time: a fact shows one", at)
			return
		}
		k.text(at+".label", f.Label, maxFactLabel)
		k.text(at+".text", f.Text, limit)
		k.text(at+".time", f.Time, 0)
		k.words(at+".values", f.Values, limit)
		k.when(at+".when", f.When)
	}
}

// open holds what a card or a row opens to the rules: a detail contribution
// of the same addon, with every value it takes; or a library title.
func (k *contributionCheck) open(where string, o *ContributionOpen) {
	if o == nil {
		return
	}
	switch {
	case o.Key != "":
		detail := k.details[o.Key]
		if detail == nil {
			k.failf("opens %q in %s, which is no detail contribution of this addon", o.Key, where)
			return
		}
		for _, p := range detail.Params {
			if _, ok := o.With[p.Name]; !ok {
				k.failf("opens %q in %s and leaves out %q, a value it takes", o.Key, where, p.Name)
				return
			}
		}
		for _, name := range sortedKeys(o.With) {
			k.text(fmt.Sprintf("%s.with[%q]", where, name), o.With[name], 0)
		}
	case o.Item == "":
		k.failf("opens nothing in %s: an open names a detail contribution of this addon, or a library title", where)
		return
	}
	k.text(where+".item", o.Item, 0)
	k.open(where+".else", o.Else)
}

// actions holds actions to the rules: three at the most, each with a key of
// a contribution's shape that is one action's, as it is a segment of the
// path an app runs it at; each a POST at the addon with a label, its values
// typed, taken from nowhere a slot hands over, and filling every placeholder
// of its call's path; a question and a toast, where it has them, that say
// something.
func (k *contributionCheck) actions(where string, actions []ContributionAction) {
	if n := len(actions); n > maxActions {
		k.failf("has %d actions in %s, and %d at the most", n, where, maxActions)
	}
	keys := map[string]bool{}
	for i := range actions {
		a, at := &actions[i], fmt.Sprintf("%s[%d]", where, i)
		switch {
		case !contributionKey.MatchString(a.Key):
			k.failf("has the action key %q in %s, which is not of its shape: one word of lowercase letters, digits and hyphens that starts with a letter, 32 characters at the most", a.Key, at)
			return
		case keys[a.Key]:
			k.failf("has two actions with the key %q in %s, and a key is one action's", a.Key, where)
			return
		}
		keys[a.Key] = true
		if blank(a.Label) {
			k.failf("has an action in %s with no label: an action is named by it", at)
			return
		}
		k.text(at+".label", a.Label, maxActionLabel)
		k.when(at+".when", a.When)
		k.values(at, a.Params)
		for _, p := range a.Params {
			if p.From != "" {
				k.failf("takes the value %q from %q in %s: an action's values come from the row or the answer, and its slot hands it nothing", p.Name, p.From, at)
			}
		}
		for _, name := range sortedKeys(a.With) {
			k.text(fmt.Sprintf("%s.with[%q]", at, name), a.With[name], 0)
		}
		if a.Call == nil || a.Call.Method != "POST" {
			method := ""
			if a.Call != nil {
				method = a.Call.Method
			}
			k.failf("calls with %q in %s.call: an action's call is a POST at the addon", method, at)
			return
		}
		k.path(at+".call", a.Call.Path, func(name string) string {
			if slices.ContainsFunc(a.Params, func(p ContributionValue) bool { return p.Name == name }) {
				return ""
			}
			return "no value of the action fills"
		})
		if a.Confirm != nil {
			if blank(a.Confirm.Text) {
				k.failf("has a question in %s.confirm with no text", at)
			}
			k.text(at+".confirm.text", a.Confirm.Text, maxActionAsk)
		}
		if a.Done != nil {
			if blank(a.Done.Toast) {
				k.failf("has a toast in %s.done with no text", at)
			}
			k.text(at+".done.toast", a.Done.Toast, maxActionToast)
		}
	}
}
