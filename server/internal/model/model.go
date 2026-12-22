// Package model holds the portal registry domain types: the App / Space / Tile
// triple that drives the launchpad, plus the assembled launchpad view.
//
//	App   — a registered web app/backend (the thing you or others register).
//	Space — a launchpad section (a TileGroup).
//	Tile  — a launchpad card opening one action of an app; MANY per app.
package model

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// App is a registered web app/backend.
type App struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	BaseURL     string `json:"baseUrl"`   // e.g. "/katalog/", or an absolute URL
	Kind        string `json:"kind"`      // product|manage|tool|external
	HealthURL   string `json:"healthUrl"` // optional
	Icon        string `json:"icon"`      // lucide name, or "glyph:c" for a brand mark
	Enabled     bool   `json:"enabled"`
	// ProxyURL is the in-cluster address the shell proxies to when this app is
	// embedded (e.g. "http://example"). Empty means the app is link-out only —
	// the portal will not proxy to it.
	ProxyURL string `json:"proxyUrl"`
	// Core: the platform stands on this app, and it cannot be deleted. Set by
	// the platform (migration 011); a write that names it changes nothing.
	Core bool `json:"core"`
	// KeyFault, in the registry's list alone, says why the key of an app
	// kept from before breaks the rule of a key (R.C29): such an app is
	// neither proxied to nor read, as one switched off, until an admin
	// deletes it or registers it again under a key that holds to the rule.
	// Never stored; "" for a key that holds to it.
	KeyFault string `json:"keyFault,omitempty"`
}

// Space is a launchpad section.
type Space struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Order int    `json:"order"`
	// Audience is the realm roles that may see the space on the launchpad;
	// empty is everyone signed in. On a write, absent (nil) keeps what is
	// stored.
	Audience []string `json:"audience"`
	// Core: one of the platform's own spaces, which cannot be deleted. Set by
	// the platform (migration 011); a write that names it changes nothing.
	Core bool `json:"core"`
}

// Visible reports whether a caller holding roles may see something meant for
// audience: everyone signed in, when it names no role; else anyone holding
// one of the roles it names.
func Visible(audience, roles []string) bool {
	if len(audience) == 0 {
		return true
	}
	for _, want := range audience {
		for _, have := range roles {
			if want == have {
				return true
			}
		}
	}
	return false
}

// Tile is a launchpad card that opens one action of an App within a Space.
type Tile struct {
	Key         string `json:"key"`
	AppKey      string `json:"appKey"`
	SpaceKey    string `json:"spaceKey"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Target      string `json:"target"` // path within the app, or an absolute url
	Order       int    `json:"order"`
	Badge       string `json:"badge"`
	BadgeTone   string `json:"badgeTone"`
	Status      string `json:"status"` // online|offline|""
	External    bool   `json:"external"`
	Open        string `json:"open"` // inline|newtab|"" (unset -> external decides, else inline)
	Enabled     bool   `json:"enabled"`
	// Audience is the realm roles that may see the tile on the launchpad;
	// empty is everyone signed in. On a write, absent (nil) keeps what is
	// stored.
	Audience []string `json:"audience"`
}

// LaunchTile is a tile resolved for rendering: its href is computed from the
// owning app's base_url + the tile target, `open` is the resolved open mode
// (inline|newtab), and `disabled` folds in whether the tile/app is enabled and
// whether a destination exists.
type LaunchTile struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Href        string `json:"href"`
	Order       int    `json:"order"`
	Badge       string `json:"badge"`
	BadgeTone   string `json:"badgeTone"`
	Status      string `json:"status"`
	External    bool   `json:"external"`
	Open        string `json:"open"` // inline|newtab
	Disabled    bool   `json:"disabled"`
	// Group is the settings space's tile group the tile stands in (H.C6):
	// platform, diagnostics or addons. Set for the portal's own tiles alone;
	// a tile of the registry has none.
	Group string `json:"group,omitempty"`
	// Setup is set on an addon's setup tile alone (H.C17).
	Setup *LaunchSetup `json:"setup,omitempty"`
}

// LaunchSetup is what a browser needs to ask an addon how its setup stands,
// with the admin's own sign-in (ADR-0010): the addon's key, its setup path,
// reached through the app proxy, and the sections its manifest declares.
type LaunchSetup struct {
	Addon    string   `json:"addon"`
	Path     string   `json:"path"`
	Sections []string `json:"sections"`
}

// LaunchSpace is a launchpad section with its resolved tiles (ordered).
type LaunchSpace struct {
	Key   string       `json:"key"`
	Title string       `json:"title"`
	Order int          `json:"order"`
	Tiles []LaunchTile `json:"tiles"`
}

// Launchpad is the assembled launchpad: ordered spaces, each with its tiles.
type Launchpad struct {
	Spaces []LaunchSpace `json:"spaces"`
}

// Extension is one addon-contributed UI element for a named slot in a product
// app (e.g. a "request this" button in chino's empty-search slot). The core
// renders it natively but knows nothing of what it does; an uninstalled addon
// deletes its rows and leaves no trace.
type Extension struct {
	Key       string `json:"key"`
	Addon     string `json:"addon"`
	Slot      string `json:"slot"`
	Kind      string `json:"kind"` // link|action
	Label     string `json:"label"`
	Icon      string `json:"icon"`
	URL       string `json:"url"`
	Method    string `json:"method"` // for kind=action; default POST
	StatusURL string `json:"statusUrl"`
	Order     int    `json:"ord"`
	Enabled   bool   `json:"enabled"`
}

// Addon is the registry's record of an installed addon: where it was installed
// from, the manifest that install read, and the workloads it consists of.
// Never any of the addon's configuration — an addon owns its settings; the
// platform only shows where they are edited.
type Addon struct {
	Key     string `json:"key"`
	Address string `json:"address"` // the in-cluster address the manifest was pulled from
	Version string `json:"version"`
	// Manifest is the descriptor as installed, re-encoded canonically so its
	// hash is comparable with a later fetch. Nil for an addon backfilled from
	// rows that predate the addons table.
	Manifest       json.RawMessage  `json:"-"`
	ManifestSHA256 string           `json:"manifestSha256"`
	InstalledAt    time.Time        `json:"installedAt"`
	RefreshedAt    time.Time        `json:"refreshedAt"`
	Components     []AddonComponent `json:"components"`
	// ChartRef and ChartVersion are the Helm chart the operator installed the
	// addon from; empty for an addon added by its address.
	ChartRef     string `json:"chartRef"`
	ChartVersion string `json:"chartVersion"`
	// Space is the space the addon was installed into — the one its tiles go
	// to unless its manifest brings its own — which a refresh that names none
	// reuses. Empty for an addon installed before it was recorded whose
	// space could not be told.
	Space string `json:"space"`

	// Read-side joins, not columns of the addons table.
	Title string `json:"title"`
	// AppEnabled is whether the addon's app is switched on.
	AppEnabled bool `json:"-"`
	Tiles      int  `json:"tiles"`
	Rows       int  `json:"rows"`
	// Contributions are what the addon adds to the apps, each with its
	// approval, in the order its manifest declares them, as they hold for the
	// manifest the registry keeps.
	Contributions []AddonContribution `json:"contributions"`
}

// AddonContribution is one thing an addon adds to the apps, as the registry
// keeps it (chapter 19, 19.4.3): where it goes, what the addon is handed for
// it, and whether an admin approved it. The registry keeps no content: the
// rest of the contribution is the addon's manifest's.
type AddonContribution struct {
	Key  string `json:"key"`
	Slot string `json:"slot"` // search.group | title.section | page | detail
	// Handed is what the slot hands the addon for it, as its values take it:
	// search.words, title.kind, title.id, title.tmdb, title.imdb, title.tvdb.
	// Every call also says who the person is, which is not listed.
	Handed []string `json:"handed"`
	// Role is who is answered it: user, everyone signed in — also where the
	// manifest names none — or admin, the admins alone.
	Role string `json:"role"`
	// Approved: an admin approved it as it is now — in its slot, handed
	// nothing and answered to nobody they did not approve. Otherwise it
	// waits, and no app is answered it.
	Approved bool `json:"approved"`
	// ApprovedSlot, ApprovedHanded and ApprovedRole are what an admin
	// approved; ApprovedSlot is "" where nothing of the contribution was ever
	// approved.
	ApprovedSlot   string   `json:"approvedSlot,omitempty"`
	ApprovedHanded []string `json:"approvedHanded,omitempty"`
	ApprovedRole   string   `json:"approvedRole,omitempty"`
	// On is its switch (19.4.4): on once it is approved, and off where an
	// admin switched it off. Off, no app is answered it, approved or not. A
	// contribution an addon adds anew is on, and a refresh and an approval
	// leave the switch as it is.
	On bool `json:"on"`
}

// Contribution roles: who is answered a contribution.
const (
	ContributionForUsers  = "user"
	ContributionForAdmins = "admin"
)

// ContributionRole is a contribution's role as the registry keeps it: admin,
// or else user, which a manifest that names none means.
func ContributionRole(role string) string {
	if role == ContributionForAdmins {
		return ContributionForAdmins
	}
	return ContributionForUsers
}

// ApproveContributions is the approval of each contribution an install or a
// refresh writes, next, given what the registry held before (chapter 19,
// 19.4.3). approve is the admin's approval of everything the install's check
// listed: then each is approved as it is. Without it, a contribution an admin
// approved before stays approved where it goes to the slot they approved, is
// handed nothing more than they approved, and is answered to nobody more —
// handed less, retitled, or narrowed to the admins, it asks for nothing more —
// and what they approved is kept as they approved it. One that is new, that
// moved to another slot, that is handed more, or whose role widens from the
// admins to everyone signed in waits, with what was approved of it before. A
// contribution next no longer holds is gone, with its approval and its
// switch. Each keeps its switch as it was, and one that is new is on.
func ApproveContributions(before, next []AddonContribution, approve bool) []AddonContribution {
	was := make(map[string]AddonContribution, len(before))
	for _, c := range before {
		was[c.Key] = c
	}
	out := make([]AddonContribution, 0, len(next))
	for _, c := range next {
		c.Handed = append([]string{}, c.Handed...)
		c.Role = ContributionRole(c.Role)
		c.Approved, c.ApprovedSlot, c.ApprovedHanded, c.ApprovedRole = false, "", nil, ""
		prev, ok := was[c.Key]
		c.On = !ok || prev.On
		switch {
		case approve:
			c.ApprovedSlot, c.ApprovedHanded, c.ApprovedRole = c.Slot, append([]string{}, c.Handed...), c.Role
		case ok && prev.ApprovedSlot != "":
			c.ApprovedSlot, c.ApprovedHanded, c.ApprovedRole = prev.ApprovedSlot, append([]string{}, prev.ApprovedHanded...), prev.ApprovedRole
		}
		c.Approved = c.covers(c)
		out = append(out, c)
	}
	return out
}

// CountsAsApproved reports whether a contribution the registry keeps counts as
// approved for what the addon's manifest declares of it now: it is approved,
// and what was approved of it — its slot, its handover and its role — covers
// the slot it goes to, what it is handed and who is answered it. Whoever
// answers a contribution asks this of the row and the manifest together, so a
// row that drifted from the manifest is not taken for approval.
func CountsAsApproved(kept, now AddonContribution) bool {
	return kept.Approved && kept.Key == now.Key && kept.covers(now)
}

// Answerable reports whether an app may be answered a contribution the
// registry keeps, for what the addon's manifest declares of it now (19.4.4,
// 19.4.5): it counts as approved, and its switch is on. Whoever answers the
// apps asks this of the row and the manifest together; a contribution that is
// off is answered to no app, and neither is one that waits.
func Answerable(kept, now AddonContribution) bool {
	return kept.On && CountsAsApproved(kept, now)
}

// Waits reports whether a contribution the registry keeps, as it holds for
// the manifest now, waits for an admin's approval.
func Waits(c AddonContribution) bool {
	return !CountsAsApproved(c, c)
}

// WaitingFingerprint is the fingerprint of what of an addon's contributions
// waits for approval — every one, or with key only the one of that key, which
// is none where it doesn't wait: the SHA-256, in lowercase hexadecimal, of
// each waiting one's key, slot, handover and role, in a canonical form. A
// list that shows what waits answers it, and an approval names it: where what
// waits is no longer what the list showed, under the same manifest too — the
// addon removed and installed again, a chart addon's upgrade and its rollback
// — nothing is approved.
func WaitingFingerprint(kept []AddonContribution, key string) string {
	type waiting struct {
		Key    string   `json:"key"`
		Slot   string   `json:"slot"`
		Handed []string `json:"handed"`
		Role   string   `json:"role"`
	}
	all := []waiting{}
	for _, c := range kept {
		if (key == "" || c.Key == key) && Waits(c) {
			handed := append([]string{}, c.Handed...)
			slices.Sort(handed)
			all = append(all, waiting{Key: c.Key, Slot: c.Slot, Handed: handed, Role: ContributionRole(c.Role)})
		}
	}
	slices.SortFunc(all, func(a, b waiting) int { return strings.Compare(a.Key, b.Key) })
	canonical, _ := json.Marshal(all)
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// ApproveWaiting is an admin's approval of the contributions of an addon that
// wait, of what the registry keeps of them as they hold for the manifest now
// (19.4.3, 19.4.4): each that waits is approved in its slot, with what it is
// handed and for whom it is answered, as it is; with key, only the one of
// that key. One that counts as approved stays as it was approved, and every
// switch stays as it is.
func ApproveWaiting(kept []AddonContribution, key string) []AddonContribution {
	out := make([]AddonContribution, 0, len(kept))
	for _, c := range kept {
		c.Handed = append([]string{}, c.Handed...)
		c.ApprovedHanded = append([]string{}, c.ApprovedHanded...)
		if (key == "" || c.Key == key) && Waits(c) {
			c.Role = ContributionRole(c.Role)
			c.ApprovedSlot, c.ApprovedHanded, c.ApprovedRole = c.Slot, append([]string{}, c.Handed...), c.Role
			c.Approved = c.covers(c)
		}
		out = append(out, c)
	}
	return out
}

// covers reports whether what was approved of c — nothing where its slot or
// its role is empty — covers now.
func (c AddonContribution) covers(now AddonContribution) bool {
	if c.ApprovedSlot == "" || c.ApprovedSlot != now.Slot || !within(now.Handed, c.ApprovedHanded) {
		return false
	}
	switch c.ApprovedRole {
	case ContributionForUsers:
		return true // everyone signed in, the admins among them
	case ContributionForAdmins:
		return ContributionRole(now.Role) == ContributionForAdmins
	}
	return false // no role approved: nothing is
}

// ContributionsOf are the contributions of the section an addon's manifest
// keeps (extends.chino, as an install accepted it), as the registry keeps
// them: each one's key, slot, what it is handed — the from of its values, in
// their order, each once — and its role. None where the manifest keeps no
// section.
func ContributionsOf(manifest json.RawMessage) []AddonContribution {
	var d struct {
		Extends struct {
			Chino struct {
				Contributions []struct {
					Key    string `json:"key"`
					Slot   string `json:"slot"`
					Role   string `json:"role"`
					Params []struct {
						From string `json:"from"`
					} `json:"params"`
				} `json:"contributions"`
			} `json:"chino"`
		} `json:"extends"`
	}
	if len(manifest) == 0 || json.Unmarshal(manifest, &d) != nil {
		return nil
	}
	var out []AddonContribution
	for _, c := range d.Extends.Chino.Contributions {
		handed := []string{}
		for _, p := range c.Params {
			if p.From != "" && !slices.Contains(handed, p.From) {
				handed = append(handed, p.From)
			}
		}
		out = append(out, AddonContribution{Key: c.Key, Slot: c.Slot, Handed: handed, Role: ContributionRole(c.Role)})
	}
	return out
}

// within reports whether every one of some is one of all.
func within(some, all []string) bool {
	for _, s := range some {
		if !slices.Contains(all, s) {
			return false
		}
	}
	return true
}

// SetupCompletion is the record that an admin marked first-run setup done:
// when, and who.
type SetupCompletion struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
}

// Invite is an invite as it is stored: never its token, which only the link
// carries — the store keeps its SHA-256 (TokenHash), which never leaves
// portal-api either.
type Invite struct {
	ID        int64      `json:"-"`
	TokenHash []byte     `json:"-"`
	UserID    string     `json:"-"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	UsedAt    *time.Time `json:"usedAt"`
	RevokedAt *time.Time `json:"revokedAt"`
}

// CodeToClear is an account whose code chino-api has still to clear: its id
// at the identity provider, and since when.
type CodeToClear struct {
	AccountID string
	OpenedAt  time.Time
}

// Invite states, as the People page lists them.
const (
	InvitePending = "pending" // open, until ExpiresAt
	InviteExpired = "expired"
	InviteUsed    = "used"
	InviteRevoked = "revoked"
)

// Opens reports whether the invite opens for a token of SHA-256 hash, at
// now: it is that token's — compared in constant time, though the store
// found it by the hash already — and neither used, revoked nor expired.
func (i *Invite) Opens(hash []byte, now time.Time) bool {
	if i == nil || len(hash) != 32 {
		return false
	}
	same := subtle.ConstantTimeCompare(i.TokenHash, hash) == 1
	return same && i.Status(now) == InvitePending
}

// Status is what became of the invite, at now.
func (i Invite) Status(now time.Time) string {
	switch {
	case i.UsedAt != nil:
		return InviteUsed
	case i.RevokedAt != nil:
		return InviteRevoked
	case !now.Before(i.ExpiresAt):
		return InviteExpired
	}
	return InvitePending
}

// Notice is what an addon told one person: plain text — never markup — and,
// when set, a link on this instance or a page of the addon's own, and the id
// of a catalog item a client can open. Whose it is is never in an answer: a
// person reads their own.
type Notice struct {
	ID    string `json:"id"`
	Addon string `json:"addon"`
	// AddonTitle and AddonIcon are the addon's app as the registry has it:
	// what a client shows the notice is from. Read-side joins.
	AddonTitle string `json:"addonTitle"`
	AddonIcon  string `json:"addonIcon"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	// Link is "" for none; ItemID likewise.
	Link   string `json:"link"`
	ItemID string `json:"itemId"`
	// Open is the page of the addon's own the notice opens, in place of a
	// link; null for none.
	Open      *NoticeOpen `json:"open"`
	CreatedAt time.Time   `json:"createdAt"`
	ReadAt    *time.Time  `json:"readAt"`
}

// NoticeOpen is a page a notice opens (chino, chapter 19, section 19.5.6): a
// page for one thing of the addon the notice is from, by the key of its
// detail contribution, with the values that page takes, by name, as text —
// what an app asks the page's content with.
type NoticeOpen struct {
	Key  string            `json:"key"`
	With map[string]string `json:"with"`
}

// NoticeCount is an addon's notices, counted — never what one says.
type NoticeCount struct {
	Addon   string `json:"addon"`
	Notices int    `json:"notices"`
	Unread  int    `json:"unread"`
	// People is how many people the notices are for.
	People int `json:"people"`
	// Latest is when the newest was posted; null when there is none.
	Latest *time.Time `json:"latest"`
}

// AddonComponent is one workload an addon declares. Workload is the name of
// its Deployment and Service; the console matches live state by it.
type AddonComponent struct {
	Name     string `json:"name"`
	Workload string `json:"workload"`
	Role     string `json:"role"` // primary|required|optional
	Summary  string `json:"summary"`
	Order    int    `json:"ord"`
}
