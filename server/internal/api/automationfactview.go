package api

import (
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What a run that a fact began says of it.

type runFact struct {
	Name       string `json:"name"`
	EventID    string `json:"eventId"`
	OccurredAt string `json:"occurredAt,omitempty"`
}

// runAbout is the title or the extra it is about.
type runAbout struct {
	ItemID  string `json:"itemId,omitempty"`
	ExtraID string `json:"extraId,omitempty"`
}

// causeOf is the fact a run began by, and what it is about; nil where it began
// otherwise, or is about neither.
func causeOf(run store.ShownRun) (fact *runFact, about *runAbout) {
	if run.FactName != "" {
		fact = &runFact{Name: run.FactName, EventID: run.FactEvent, OccurredAt: stampOf(run.FactAt)}
	}
	switch kind, id, _ := strings.Cut(run.About, ":"); kind {
	case "item":
		about = &runAbout{ItemID: id}
	case "extra":
		about = &runAbout{ExtraID: id}
	}
	return fact, about
}
