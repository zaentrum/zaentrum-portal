package api

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// Five spaces at most (H.C12, spec/portal/home.md): the registry takes four
// spaces, settings being the fifth on the home page, each named with one word
// of eight letters at most, so the bar fits a phone held upright. The rules
// are of what is added or renamed: what a registry holds from before stays.
const (
	spacesMost      = 4
	spaceNameMost   = 8
	spacesFullWords = "A home page has five spaces at most, settings included."
	spaceNameWords  = "A space's name is one word of eight letters at most."
)

// spaceNameRefusal is why title is no name for a space: "" where it is one.
func spaceNameRefusal(title string) string {
	if strings.IndexFunc(strings.TrimSpace(title), unicode.IsSpace) >= 0 ||
		utf8.RuneCountInString(strings.TrimSpace(title)) > spaceNameMost {
		return spaceNameWords
	}
	return ""
}

// spaceRefusal is why sp, a space that is not there yet, may not be added to
// the spaces the registry holds: "" where it may. A space of the registry keyed
// settings is part of the portal's own on the home page, and is not counted.
func spaceRefusal(spaces []model.Space, sp model.Space) string {
	if why := spaceNameRefusal(sp.Title); why != "" {
		return why
	}
	count := 0
	for _, s := range spaces {
		if !isSettingsKey(s.Key) {
			count++
		}
	}
	if count >= spacesMost {
		return spacesFullWords
	}
	return ""
}

// addonSpaceRefusal is why the space an addon brings, if it brings one, may
// not be written: "" where it may. A space that is there never refuses an
// update or an upgrade: where the manifest's title would rename it against the
// rule of a name, sp takes the stored title, which the write then keeps. A
// space keyed settings is refused as the API refuses it (H.C4); one from
// before stays as it is, sp taking its stored title and order.
func (a *API) addonSpaceRefusal(ctx context.Context, sp *model.Space) (string, error) {
	if sp == nil {
		return "", nil
	}
	spaces, err := a.addons.ListSpaces(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range spaces {
		if s.Key == sp.Key {
			switch {
			case isSettingsKey(sp.Key):
				sp.Title, sp.Order = s.Title, s.Order
			case spaceNameRefusal(sp.Title) != "":
				sp.Title = s.Title
			}
			return "", nil
		}
	}
	if isSettingsKey(sp.Key) {
		return settingsRefusal, nil
	}
	return spaceRefusal(spaces, *sp), nil
}
