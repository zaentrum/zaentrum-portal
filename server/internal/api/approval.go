package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// An admin approves what an addon adds to the apps and what it is handed
// (19.C2, chapter 19, section 19.4.3).
//
// The install's check lists each contribution in words: where it goes, its
// title, and what the addon is handed for it; and it answers the hash of the
// manifest it read. Confirming the install approves what the check listed; a
// scripted install approves it with approveContributions and that hash, and
// an install that reads another manifest than the check did is refused.
// Without approveContributions the addon is installed and its contributions
// wait. A refresh — a chart addon's registration of a new manifest among
// them — approves nothing: a contribution that is new, that moved to another
// slot, that is handed more than was approved, or whose role widens from the
// admins to everyone waits, and what was approved before stays
// (model.ApproveContributions). The registry keeps, for each contribution,
// its slot, what it is handed, its role, whether it is approved and what was
// approved; no app is answered one that waits.

// The words of the portal and of zae (chapter 19, section 19.13): where a
// contribution goes, and what an addon is handed.
var slotWords = map[string]string{
	"search.group":  "a group in search",
	"title.section": "a section on a title's page",
	"page":          "a page",
	"detail":        "a page for one thing",
}

const (
	handedWords  = "the words people type in search"
	handedTitle  = "the title a person has open"
	handedPerson = "who the person is"
)

// handedInWords is what an addon is handed for a contribution, in words, in
// the order its values take it: the words typed in search, the title a
// person has open — its kind, its id and its identities outside the library
// are that one title — and, on every call, who the person is.
func handedInWords(handed []string) []string {
	var out []string
	for _, from := range handed {
		words := handedWords
		if strings.HasPrefix(from, "title.") {
			words = handedTitle
		}
		if !slices.Contains(out, words) {
			out = append(out, words)
		}
	}
	return append(out, handedPerson)
}

// contributionView is one contribution as an install's check and its answer
// list it, under "adds to the apps": its key and slot, where it goes and what
// the addon is handed for it in words, its title — a page for one thing has
// none — its role, which the portal and zae write as "admins only" where it
// is admin, and whether it waits for an admin's approval.
type contributionView struct {
	Key    string   `json:"key"`
	Slot   string   `json:"slot"`
	Where  string   `json:"where"`
	Title  string   `json:"title"`
	Handed []string `json:"handed"`
	Role   string   `json:"role"`
	Waits  bool     `json:"waits"`
}

// kept is the section's contributions as the registry keeps them: each one's
// key, slot, what it is handed and who is answered it. None where the install
// accepted no section, or set it aside.
func (r appsReading) kept() []model.AddonContribution {
	if r.section == nil {
		return nil
	}
	out := make([]model.AddonContribution, 0, len(r.section.Contributions))
	for i := range r.section.Contributions {
		c := &r.section.Contributions[i]
		out = append(out, model.AddonContribution{Key: c.Key, Slot: c.Slot, Handed: c.Handed(), Role: model.ContributionRole(c.Role)})
	}
	return out
}

// changedSinceCheck is what an install that approves answers where the addon
// serves another manifest than the one its check listed: it approves only
// what an admin saw.
const changedSinceCheck = "the addon changed since the check: it serves another manifest than the one the check listed, so nothing is approved — check it again, and approve what that check lists"

// manifestHash is the shape of the hash a check answers: SHA-256, in
// lowercase hexadecimal.
var manifestHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// badHash says why a manifestSha256 an install names is none a check
// answers, "" where it is one or none is named.
func badHash(h string) string {
	if h == "" || manifestHash.MatchString(h) {
		return ""
	}
	return "manifestSha256 is no hash a check answers: 64 lowercase hexadecimal digits"
}

// approvedUnseen says why an install's approval is not of what a check
// listed, "" where it is: an install that approves names the hash of the
// manifest its check answered, and that is the manifest it installs.
func approvedUnseen(approve bool, checked, installs string) (status int, why string) {
	switch {
	case !approve:
		return 0, ""
	case checked == "":
		return http.StatusBadRequest, "approveContributions approves what a check listed: send the manifestSha256 that check answered"
	case checked != installs:
		return http.StatusConflict, changedSinceCheck
	}
	return 0, ""
}

// maxInstallBody bounds the body of an install.
const maxInstallBody = 64 << 10

// readInstallBody reads an install's body, at most maxInstallBody, into body,
// and says why it can't: a field of another type than it takes, by its name;
// a body too large; or one that is no JSON. 0 where it reads.
func readInstallBody(w http.ResponseWriter, r *http.Request, body any) (status int, why string) {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInstallBody)).Decode(body)
	var (
		typed    *json.UnmarshalTypeError
		tooLarge *http.MaxBytesError
	)
	switch {
	case err == nil:
		return 0, ""
	case errors.As(err, &tooLarge):
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("the body of an install is %d KiB at the most", maxInstallBody>>10)
	case errors.As(err, &typed) && typed.Field != "":
		takes := "a string"
		if typed.Type.Kind() == reflect.Bool {
			takes = "true or false"
		}
		return http.StatusBadRequest, fmt.Sprintf("%s is a %s, and it takes %s", typed.Field, typed.Value, takes)
	}
	return http.StatusBadRequest, "the body of an install is no JSON object: " + err.Error()
}

// adds is what the install adds to the apps, as its check and its answer list
// it: each contribution, and whether it waits, as decided — by the store, for
// an install it wrote, or for a check as it would — and as the decided row
// counts for what the manifest declares of it (model.CountsAsApproved).
func (r appsReading) adds(decided []model.AddonContribution) []contributionView {
	out := []contributionView{}
	if r.section == nil {
		return out
	}
	rows := make(map[string]model.AddonContribution, len(decided))
	for _, row := range decided {
		rows[row.Key] = row
	}
	for i, now := range r.kept() {
		c := &r.section.Contributions[i]
		out = append(out, contributionView{
			Key: c.Key, Slot: c.Slot, Where: slotWords[c.Slot], Title: c.Title,
			Handed: handedInWords(c.Handed()), Role: now.Role,
			Waits: !model.CountsAsApproved(rows[c.Key], now),
		})
	}
	return out
}
