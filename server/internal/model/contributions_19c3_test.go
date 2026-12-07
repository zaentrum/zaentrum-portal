package model

import (
	"slices"
	"strings"
	"testing"
)

// 19.C3, 19.4.4 and 19.4.5: a contribution that is off is answered to no
// app, approved or not, and one that waits is answered to none either; the
// apps are answered only what counts as approved and is on.
func TestRC19C3OffMeansNotAnswered(t *testing.T) {
	now := AddonContribution{Key: "find", Slot: "search.group", Handed: []string{"search.words"}, Role: ContributionForUsers}
	approved := ApproveContributions(nil, []AddonContribution{now}, true)[0]
	if !approved.On || !Answerable(approved, now) {
		t.Fatalf("approved, it is on and answered: %+v", approved)
	}
	off := approved
	off.On = false
	if Answerable(off, now) {
		t.Errorf("off, no app is answered it: %+v", off)
	}
	if !CountsAsApproved(off, now) {
		t.Errorf("off, it stays approved: %+v", off)
	}
	waits := ApproveContributions(nil, []AddonContribution{now}, false)[0]
	if !waits.On || Answerable(waits, now) {
		t.Errorf("waiting, it is on and answered to no app until it is approved: %+v", waits)
	}
	// What the manifest declares now asks for more than the row approved: not
	// answered, though the row says it is on and approved.
	moved := now
	moved.Slot = "page"
	if Answerable(approved, moved) {
		t.Errorf("a row approved for another slot is not answered: %+v", approved)
	}
}

// 19.C3: a refresh and an install that approves keep each switch as it was;
// a contribution that is new is on, and one that went comes back on.
func TestRC19C3ARefreshKeepsEachSwitch(t *testing.T) {
	find := AddonContribution{Key: "find", Slot: "search.group", Handed: []string{"search.words"}}
	page := AddonContribution{Key: "discover", Slot: "page"}
	kept := ApproveContributions(nil, []AddonContribution{find, page}, true)
	kept[0].On = false

	for _, approve := range []bool{false, true} {
		next := ApproveContributions(kept, []AddonContribution{find, page, {Key: "soon", Slot: "page"}}, approve)
		if next[0].On || !next[1].On || !next[2].On {
			t.Errorf("approve %v: find stays off, discover on, and soon is new and on: %+v", approve, next)
		}
	}
	gone := ApproveContributions(kept, []AddonContribution{page}, false)
	back := ApproveContributions(gone, []AddonContribution{find, page}, false)
	if !back[0].On || back[0].Approved {
		t.Errorf("what went comes back new: on, and waiting: %+v", back[0])
	}
}

// 19.C3, 19.4.3: an approval of what waits approves the slot, the handover and
// the role the manifest declares now, of what waits and of nothing else, and
// leaves every switch as it is.
func TestRC19C3ApproveWaitingApprovesWhatWaitsAsItIsNow(t *testing.T) {
	before := ApproveContributions(nil, []AddonContribution{
		{Key: "find", Slot: "search.group", Handed: []string{"search.words"}},
		{Key: "asked", Slot: "title.section", Handed: []string{"title.kind", "title.id"}, Role: ContributionForAdmins},
		{Key: "like", Slot: "title.section", Handed: []string{"title.kind", "title.tmdb"}},
	}, true)
	// A refresh: asked widens to everyone, like is handed more, and soon is new.
	kept := ApproveContributions(before, []AddonContribution{
		{Key: "find", Slot: "search.group", Handed: []string{"search.words"}},
		{Key: "asked", Slot: "title.section", Handed: []string{"title.id"}, Role: ContributionForUsers},
		{Key: "like", Slot: "title.section", Handed: []string{"title.kind", "title.tmdb", "title.imdb"}},
		{Key: "soon", Slot: "page"},
	}, false)
	kept[3].On = false
	waiting := func(cs []AddonContribution) (out []string) {
		for _, c := range cs {
			if !CountsAsApproved(c, c) {
				out = append(out, c.Key)
			}
		}
		return out
	}
	if w := waiting(kept); !slices.Equal(w, []string{"asked", "like", "soon"}) {
		t.Fatalf("what asks for more waits: %v", w)
	}

	one := ApproveWaiting(kept, "like")
	if w := waiting(one); !slices.Equal(w, []string{"asked", "soon"}) {
		t.Errorf("with a key, that one alone is approved: %v", w)
	}
	if c := one[2]; c.ApprovedSlot != "title.section" || !slices.Equal(c.ApprovedHanded, []string{"title.kind", "title.tmdb", "title.imdb"}) || c.ApprovedRole != ContributionForUsers {
		t.Errorf("approved as the manifest declares it now: %+v", c)
	}
	all := ApproveWaiting(one, "")
	if w := waiting(all); len(w) != 0 {
		t.Errorf("without a key, everything that waits is approved: %v", w)
	}
	if c := all[1]; c.ApprovedRole != ContributionForUsers || !slices.Equal(c.ApprovedHanded, []string{"title.id"}) {
		t.Errorf("asked is approved for everyone, handed what it is handed now: %+v", c)
	}
	if c := all[0]; !slices.Equal(c.ApprovedHanded, before[0].ApprovedHanded) || c.ApprovedRole != before[0].ApprovedRole {
		t.Errorf("what counted as approved stays as it was approved: %+v", c)
	}
	if all[3].On || !all[0].On {
		t.Errorf("each switch stays as it is: %+v", all)
	}
	if kept[2].Approved {
		t.Errorf("an approval writes a list of its own, and leaves the one it read: %+v", kept[2])
	}
}

// 19.C3, the review: the fingerprint of what waits is of each waiting one's
// key, slot, handover and role, whatever their order, and of nothing else:
// not of what is approved, nor of a switch.
func TestRC19C3TheFingerprintOfWhatWaits(t *testing.T) {
	find := AddonContribution{Key: "find", Slot: "search.group", Handed: []string{"search.words"}}
	like := AddonContribution{Key: "like", Slot: "title.section", Handed: []string{"title.kind", "title.tmdb"}, Role: ContributionForAdmins}
	page := AddonContribution{Key: "discover", Slot: "page"}
	waiting := ApproveContributions(nil, []AddonContribution{find, like, page}, false)
	all := WaitingFingerprint(waiting, "")
	if len(all) != 64 || strings.Trim(all, "0123456789abcdef") != "" {
		t.Fatalf("SHA-256 in lowercase hexadecimal: %q", all)
	}

	reordered := ApproveContributions(nil, []AddonContribution{page, {Key: "like", Slot: "title.section", Handed: []string{"title.tmdb", "title.kind"}, Role: "admin"}, find}, false)
	if WaitingFingerprint(reordered, "") != all {
		t.Error("the same waiting ones in another order are the same")
	}
	switched := slices.Clone(waiting)
	switched[0].On = false
	if WaitingFingerprint(switched, "") != all {
		t.Error("a switch is no part of it")
	}

	for name, changed := range map[string]AddonContribution{
		"another slot":      {Key: "like", Slot: "page", Handed: like.Handed, Role: like.Role},
		"handed more":       {Key: "like", Slot: like.Slot, Handed: []string{"title.kind", "title.tmdb", "title.imdb"}, Role: like.Role},
		"another role":      {Key: "like", Slot: like.Slot, Handed: like.Handed, Role: ContributionForUsers},
		"under another key": {Key: "liked", Slot: like.Slot, Handed: like.Handed, Role: like.Role},
	} {
		if WaitingFingerprint(ApproveContributions(nil, []AddonContribution{find, changed, page}, false), "") == all {
			t.Errorf("%s, it is another", name)
		}
	}

	// What is approved is no part of it; one more that waits is.
	findApproved := ApproveWaiting(waiting, "find")
	if WaitingFingerprint(findApproved, "") == all || WaitingFingerprint(findApproved, "like") != WaitingFingerprint(waiting, "like") {
		t.Error("an approved one leaves what waits, and the others stay as they were")
	}
	none := WaitingFingerprint(nil, "")
	if WaitingFingerprint(ApproveWaiting(waiting, ""), "") != none || WaitingFingerprint(findApproved, "find") != none {
		t.Error("nothing waiting is one fingerprint, of no contribution")
	}
}
