package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ─── The facts of the bus ────────────────────────────────────────────────────
//
// The table of migration 031. The reader of the bus writes them (package
// factbus), the keeping of the run log sweeps them.

// Fact is a fact as it is read from the bus.
type Fact struct {
	Name, Event string
	Occurred    time.Time
	// Coarse: the time was told in whole seconds.
	Coarse       bool
	Subject, Run string
	Body         string
}

// FactDays is how long a fact is kept, counted from when it happened.
const FactDays = 7

const factsOld = `interval '7 days'`

// factLock is the advisory lock facts are numbered under, one after another,
// until they are seen.
const factLock int64 = 0x7a61656e66616374 // "zaenfact"

// AddFacts writes facts, in one transaction, and answers how many are new: one
// whose name and event is there already is not written again, and one older
// than the days they are kept is not written.
func (s *Store) AddFacts(ctx context.Context, facts []Fact) (written int, err error) {
	if len(facts) == 0 {
		return 0, nil
	}
	names, events, subjects, runs, bodies := make([]string, len(facts)), make([]string, len(facts)), make([]string, len(facts)),
		make([]string, len(facts)), make([]string, len(facts))
	occurred, coarse := make([]time.Time, len(facts)), make([]bool, len(facts))
	for i, f := range facts {
		names[i], events[i], subjects[i], runs[i], bodies[i] = f.Name, f.Event, f.Subject, f.Run, f.Body
		occurred[i], coarse[i] = f.Occurred, f.Coarse
	}
	err = s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, factLock); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO automation_facts (number, name, event, occurred_at, coarse, came_at, subject, run_id, body, keep_from)
			SELECT nextval('automation_fact_numbers'), f.name, f.event, f.occurred, f.coarse, f.came, f.subject, f.run, f.body,
				least(f.occurred, f.came)
			FROM (SELECT u.*, clock_timestamp() AS came
				FROM unnest($1::text[], $2::text[], $3::timestamptz[], $4::boolean[], $5::text[], $6::text[], $7::text[])
					WITH ORDINALITY AS u (name, event, occurred, coarse, subject, run, body, n)
				ORDER BY u.n) f
			WHERE f.occurred > f.came - `+factsOld+`
			ON CONFLICT (name, event) DO NOTHING`, names, events, occurred, coarse, subjects, runs, bodies)
		written = int(tag.RowsAffected())
		return err
	})
	if err != nil {
		return 0, err
	}
	return written, nil
}

// FactTopics are the ids the bus gave the topics that are read, by topic.
func (s *Store) FactTopics(ctx context.Context) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT topic, id FROM automation_fact_topics`)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var topic, id string
	_, err = pgx.ForEachRow(rows, []any{&topic, &id}, func() error {
		out[topic] = id
		return nil
	})
	return out, err
}

// KeepFactTopic keeps the id of a topic.
func (s *Store) KeepFactTopic(ctx context.Context, topic, id string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO automation_fact_topics (topic, id) VALUES ($1, $2)
		ON CONFLICT (topic) DO UPDATE SET id = EXCLUDED.id`, topic, id)
	return err
}

// OpenRunFlows are what the runs that go on run, each once, by their sums.
func (s *Store) OpenRunFlows(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT flow FROM automation_runs WHERE ended_at IS NULL`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// RunFlowCode is the code of one of those; ErrNotFound where no run runs it
// any more.
func (s *Store) RunFlowCode(ctx context.Context, sum string) (code string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT code FROM automation_run_flows WHERE sum = $1`, sum).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return code, err
}
