package runner

import (
	"context"
	"slices"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The step ask (section Asking and telling): the admins are asked yes or no,
// and see what a tell of the same names would show. The question is written
// with its entry, the run holds no place while it waits, and an answer counts
// once: it is kept beside the run, and whoever has the run writes it into the
// log before anything else.

// question is what the step asks, as it is written with its entry.
func (r *Run) question(step flow.M, path string, shown []Shown, until time.Time) *store.Question {
	t := r.tells(step, path, shown)
	return &store.Question{Path: path, Step: t.Step, Title: t.Title, Shows: t.Shows, Until: until}
}

// asking says that a line of the run waits for a person.
func (s *State) asking() bool {
	return slices.ContainsFunc(s.keys(), func(key string) bool {
		l := s.line(key)
		return l != nil && l.Cur != nil && l.Waits == forPerson
	})
}

// answers are the entries of what was answered to the questions the run's lines
// wait with: who and when, and the step's exit yes or no.
func (r *Run) answers(said []store.AskedQuestion) (out []Entry) {
	for _, key := range r.State.keys() {
		l := r.State.line(key)
		if l == nil || l.Cur == nil || l.Waits != forPerson {
			continue
		}
		i := slices.IndexFunc(said, func(q store.AskedQuestion) bool {
			return q.Path == l.Cur.Path && q.At != nil && (q.Answer == "yes" || q.Answer == "no")
		})
		if i < 0 {
			continue
		}
		q := said[i]
		next, _ := r.Flow.steps[l.Cur.Step][q.Answer].(string)
		out = append(out, answeredBy(q), Entry{Kind: kindExit, Path: q.Path, Exit: q.Answer, Next: next})
	}
	return out
}

// answeredBy is the entry of an answer: who said what, and when.
func answeredBy(q store.AskedQuestion) Entry {
	e := Entry{Kind: kindAnswered, Path: q.Path, Exit: q.Answer, By: q.By}
	e.keep(map[string]string{partAnswer: AnswerText(q)})
	return e
}

// AnswerText is the text an answered question's entry holds: who said it, and
// when.
func AnswerText(q store.AskedQuestion) string { return written(M{"by": q.By, "at": q.At.UTC()}) }

// unwritten are the entries of the answers the run has to write.
func (l *Loop) unwritten(h *holding, word store.RunWord) ([]Entry, error) {
	if !word.Answered || !h.run.State.asking() {
		return nil, nil
	}
	var questions []store.AskedQuestion
	if err := l.db(func(ctx context.Context) (err error) {
		questions, err = l.Store.RunQuestions(ctx, h.ID)
		return err
	}); err != nil {
		return nil, err
	}
	return h.run.answers(questions), nil
}
