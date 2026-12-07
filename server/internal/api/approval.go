package api

import (
	"slices"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// An admin approves what an addon adds to the apps and what it is handed
// (19.C2, chapter 19, section 19.4.3).
//
// The install's check lists each contribution in words: where it goes, its
// title, and what the addon is handed for it. Confirming the install approves
// what the check listed; a scripted install approves it with
// approveContributions, and without it the addon is installed and its
// contributions wait. A refresh — a chart addon's registration of a new
// manifest among them — approves nothing: a contribution that is new, that
// moved to another slot, or that is handed more than was approved waits, and
// what was approved before stays (model.ApproveContributions). The registry
// keeps, for each contribution, its slot, what it is handed, whether it is
// approved and what was approved; no app is answered one that waits.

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
// none — and whether it waits for an admin's approval.
type contributionView struct {
	Key    string   `json:"key"`
	Slot   string   `json:"slot"`
	Where  string   `json:"where"`
	Title  string   `json:"title"`
	Handed []string `json:"handed"`
	Waits  bool     `json:"waits"`
}

// kept is the section's contributions as the registry keeps them: each one's
// key, slot and what it is handed. None where the install accepted no
// section, or set it aside.
func (r appsReading) kept() []model.AddonContribution {
	if r.section == nil {
		return nil
	}
	out := make([]model.AddonContribution, 0, len(r.section.Contributions))
	for i := range r.section.Contributions {
		c := &r.section.Contributions[i]
		out = append(out, model.AddonContribution{Key: c.Key, Slot: c.Slot, Handed: c.Handed()})
	}
	return out
}

// adds is what the install adds to the apps, as its check and its answer list
// it: each contribution, and whether it waits once the install is written
// over what the registry holds, before, with approve or without.
func (r appsReading) adds(before []model.AddonContribution, approve bool) []contributionView {
	out := []contributionView{}
	if r.section == nil {
		return out
	}
	decided := model.ApproveContributions(before, r.kept(), approve)
	for i := range r.section.Contributions {
		c := &r.section.Contributions[i]
		out = append(out, contributionView{
			Key: c.Key, Slot: c.Slot, Where: slotWords[c.Slot], Title: c.Title,
			Handed: handedInWords(c.Handed()), Waits: !decided[i].Approved,
		})
	}
	return out
}
