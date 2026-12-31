package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ─── The questions runs ask the admins ───────────────────────────────────────
//
// The table of migration 032. A question is written in the change that writes
// its entry in the run's log. It is answered once: by an admin's answer or by
// its time being over, whichever takes its row first, both under the lock of the
// run's row.

// ErrAnswered is a change that would end a step an admin has answered, a late or
// any other, without saying what was answered. Nothing of it is written.
var ErrAnswered = errors.New("the question is answered")

// Question is one a run asks, as its entry says it.
type Question struct {
	Path, Step, Title, Shows string
	Until                    time.Time
}

// AskedQuestion is one as it is kept.
type AskedQuestion struct {
	Run, Automation, Path, Step, Title, Shows string
	Since, Until                              time.Time
	// Answer is yes, no or late, "" while it is open; By is who said it.
	Answer, By string
	At         *time.Time
}

func askQuestion(ctx context.Context, tx pgx.Tx, run string, q Question, since time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO automation_questions (run, path, automation, step, title, shows, since, until)
		SELECT id, $2, automation, $3, $4, $5, $6, $7 FROM automation_runs WHERE id = $1`,
		run, q.Path, q.Step, q.Title, q.Shows, since, q.Until)
	return err
}

// lateQuestion closes a question whose time is over, where nobody answered it.
func lateQuestion(ctx context.Context, tx pgx.Tx, run, path string, at time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE automation_questions SET answer = 'late', answered_at = $3 WHERE run = $1 AND path = $2 AND answer = ''`,
		run, path, at)
	return err
}

// keepQuestions holds the questions of a run to the steps that still wait for a
// person, by their paths; said are those whose answer the change logs. An open
// question that is waited for no longer is gone, as its step ended or its run
// did. An answered one is never left behind: ErrAnswered where its step goes on
// and its log would not say the answer.
func keepQuestions(ctx context.Context, tx pgx.Tx, run string, waited, said []string) error {
	_, err := tx.Exec(ctx, `UPDATE automation_questions SET logged = true WHERE run = $1 AND path = ANY($2)`, run, said)
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM automation_questions WHERE run = $1 AND answer = '' AND NOT path = ANY($2)`, run, waited)
	}
	var unsaid bool
	if err == nil {
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automation_questions
			WHERE run = $1 AND NOT logged AND answer IN ('yes', 'no') AND NOT path = ANY($2))`, run, waited).Scan(&unsaid)
	}
	if err == nil && unsaid {
		err = ErrAnswered
	}
	return err
}

// logAnswers writes, before every run is ended at once, what was answered to a
// run that goes on and is not in its log yet: said makes the entry, which says
// when it was answered and is written at its own time, as every entry. The runs
// are locked first, so that no answer comes between.
func logAnswers(ctx context.Context, tx pgx.Tx, said func(AskedQuestion) RunEntry) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM automation_runs WHERE ended_at IS NULL ORDER BY id FOR NO KEY UPDATE`); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT `+questionCols+` FROM automation_questions q WHERE NOT q.logged AND q.answer IN ('yes', 'no')
		AND EXISTS (SELECT 1 FROM automation_runs r WHERE r.id = q.run AND r.ended_at IS NULL) ORDER BY q.run, q.answered_at, q.path`)
	if err != nil {
		return err
	}
	answered, err := pgx.CollectRows(rows, scanQuestion)
	if err != nil {
		return err
	}
	for _, q := range answered {
		e := said(q)
		var number int
		var hold int64
		var now time.Time
		if err := tx.QueryRow(ctx, `UPDATE automation_runs SET last_entry = last_entry + 1 WHERE id = $1
			RETURNING last_entry, hold, clock_timestamp()`, q.Run).Scan(&number, &hold, &now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO automation_run_log (run, number, at, kind, hold, entry) VALUES ($1, $2, $3, $4, $5, $6)`,
			q.Run, number, now, e.Kind, hold, e.Entry); err != nil {
			return err
		}
		for part, body := range e.Texts {
			if _, err := tx.Exec(ctx, `INSERT INTO automation_run_texts (run, number, part, size, body) VALUES ($1, $2, $3, $4, $5)`,
				q.Run, number, part, len(body), body); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE automation_questions SET logged = true WHERE run = $1 AND path = $2`, q.Run, q.Path); err != nil {
			return err
		}
	}
	return nil
}

const questionCols = `run, automation, path, step, title, shows, since, until, answer, by_name, answered_at`

func scanQuestion(row pgx.CollectableRow) (q AskedQuestion, err error) {
	err = row.Scan(&q.Run, &q.Automation, &q.Path, &q.Step, &q.Title, &q.Shows, &q.Since, &q.Until, &q.Answer, &q.By, &q.At)
	return q, err
}

// RunQuestions are the questions of a run.
func (s *Store) RunQuestions(ctx context.Context, run string) ([]AskedQuestion, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+questionCols+` FROM automation_questions WHERE run = $1 ORDER BY since, path`, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanQuestion)
}

// openQuestion holds a question q to one that may be answered: open, in its
// time, of a run that goes on.
const openQuestion = `q.answer = '' AND q.until > clock_timestamp() AND EXISTS (SELECT 1 FROM automation_runs r
	WHERE r.id = q.run AND r.ended_at IS NULL AND (` + overRuns + `) = '')`

// OpenQuestions are those that may be answered, the oldest first, no more than
// most, and how many there are.
func (s *Store) OpenQuestions(ctx context.Context, most int) (all []AskedQuestion, total int, err error) {
	err = s.automationTx(ctx, onePicture, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM automation_questions q WHERE `+openQuestion+` AND `+atHome).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+questionCols+` FROM automation_questions q WHERE `+openQuestion+` AND `+atHome+`
			ORDER BY q.since, q.run, q.path LIMIT $1`, most)
		if err != nil {
			return err
		}
		all, err = pgx.CollectRows(rows, scanQuestion)
		return err
	})
	return all, total, err
}

// RunAsked is what the page of a run says of its questions, in the picture the
// page is read in: those that may be answered, the oldest first, no more than
// most, and how many there are; and of the steps at those paths, those that are
// answered while the run's log doesn't say it yet.
func (t *AutomationTx) RunAsked(run string, most int, paths []string) (open []AskedQuestion, total int, unwritten []AskedQuestion, err error) {
	of := ` FROM automation_questions q WHERE q.run = $1 AND ` + openQuestion + ` AND ` + atHome
	if err := t.tx.QueryRow(t.ctx, `SELECT count(*)`+of, run).Scan(&total); err != nil {
		return nil, 0, nil, err
	}
	rows, err := t.tx.Query(t.ctx, `SELECT `+questionCols+of+` ORDER BY q.since, q.path LIMIT $2`, run, most)
	if err != nil {
		return nil, 0, nil, err
	}
	if open, err = pgx.CollectRows(rows, scanQuestion); err != nil {
		return nil, 0, nil, err
	}
	rows, err = t.tx.Query(t.ctx, `SELECT `+questionCols+` FROM automation_questions
		WHERE run = $1 AND path = ANY($2) AND NOT logged AND answer IN ('yes', 'no')`, run, paths)
	if err != nil {
		return nil, 0, nil, err
	}
	unwritten, err = pgx.CollectRows(rows, scanQuestion)
	return open, total, unwritten, err
}

// Answering is what an answer met.
type Answering struct {
	// Said: this answer is kept, now or the same one of the same admin before.
	Said bool
	// Otherwise: Ended is that the run goes on no more; else Question is the one
	// of the path, nil where the run asks none there.
	Ended    bool
	Question *AskedQuestion
}

// Answer keeps an admin's yes or no to the question of a run at a path, and ""
// stands for the one there is. A run that has asked more than one, answered ones
// among them, takes none without its path, as an answer that is sent again would
// meet the question behind the one it was for: several are then the paths of the
// open ones, or of all where none is open. An answer counts only where nobody
// answered and the time is not over, under the lock of the run's row, as a stop,
// the end and a late do: what was written first counts.
func (s *Store) Answer(ctx context.Context, run, path string, yes bool, by string) (out Answering, several []string, err error) {
	answer := map[bool]string{true: "yes", false: "no"}[yes]
	err = s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		out, several = Answering{}, nil
		if tag, err := tx.Exec(ctx, `SELECT 1 FROM automation_runs WHERE id = $1 FOR UPDATE`, run); err != nil {
			return err
		} else if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		// In a statement of its own: one that waited for the row looks at what
		// stood before, and a stop that was written meanwhile came first.
		var ended bool
		if err := tx.QueryRow(ctx, `SELECT r.ended_at IS NOT NULL OR (`+overRuns+`) <> '' OR NOT `+atHome+`
			FROM automation_runs r WHERE r.id = $1`, run).Scan(&ended); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+questionCols+` FROM automation_questions WHERE run = $1 AND ($2 = '' OR path = $2)
			ORDER BY since, path`, run, path)
		if err != nil {
			return err
		}
		asked, err := pgx.CollectRows(rows, scanQuestion)
		if err != nil {
			return err
		}
		if path == "" && len(asked) > 1 {
			if ended {
				out.Ended = true
				return nil
			}
			for _, q := range asked {
				if q.Answer == "" {
					several = append(several, q.Path)
				}
			}
			if several == nil {
				for _, q := range asked {
					several = append(several, q.Path)
				}
			}
			return nil
		}
		if len(asked) == 1 {
			q := asked[0]
			out.Question = &q
			switch {
			case q.Answer == answer && q.By == by:
				out.Said = true // as the first time
				return nil
			case q.Answer == "yes" || q.Answer == "no":
				return nil
			}
		}
		if ended {
			out.Ended = true
			return nil
		}
		if out.Question == nil || out.Question.Answer != "" {
			return nil
		}
		tag, err := tx.Exec(ctx, `UPDATE automation_questions SET answer = $3, by_name = $4, answered_at = clock_timestamp()
			WHERE run = $1 AND path = $2 AND answer = '' AND until > clock_timestamp()`, run, out.Question.Path, answer, by)
		out.Said = err == nil && tag.RowsAffected() == 1
		return err
	})
	return out, several, err
}
