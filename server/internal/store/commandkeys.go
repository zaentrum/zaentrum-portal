package store

// The keys of the calls of portal-api's own commands (026_command_keys.sql):
// a command is done once for a caller's key.

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// CommandKey is one call with a key.
type CommandKey struct {
	// Caller is who calls, Key the key it names, Command what it calls and
	// Request the hash of the request.
	Caller, Key, Command, Request string
}

// KeyedAnswer is the answer a call with a key had.
type KeyedAnswer struct {
	Status      int
	ContentType string
	Body        []byte
}

// What TakeCommandKey finds of a key.
const (
	// KeyTaken: nobody had it, and the call is the holder's to do.
	KeyTaken = "taken"
	// KeyAnswered: the call was done, and this was its answer.
	KeyAnswered = "answered"
	// KeyRunning: the first call with it still runs.
	KeyRunning = "running"
	// KeyBrokenOff: the first call with it broke off.
	KeyBrokenOff = "broken-off"
	// KeyUsed: the key is another request's.
	KeyUsed = "used"
)

// ExpireCommandKeys drops the keys older than 7 days, but one whose work still
// runs, and says how many went.
func (s *Store) ExpireCommandKeys(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM command_keys WHERE started_at < now() - interval '7 days'
		AND (status IS NOT NULL OR seen_at < now() - interval '1 minute')`)
	if err != nil {
		return 0, fmt.Errorf("command keys: %w", err)
	}
	return tag.RowsAffected(), nil
}

// TakeCommandKey writes k for holder before its work begins, or says what is
// kept of the key. A key that has expired is free again.
func (s *Store) TakeCommandKey(ctx context.Context, k CommandKey, holder string) (string, *KeyedAnswer, error) {
	if _, err := s.ExpireCommandKeys(ctx); err != nil {
		return "", nil, err
	}
	// Twice: a row may go between the two statements.
	for range 2 {
		tag, err := s.pool.Exec(ctx, `INSERT INTO command_keys (caller, key, request, command, holder)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, k.Caller, k.Key, k.Request, k.Command, holder)
		if err != nil {
			return "", nil, fmt.Errorf("command keys: %w", err)
		}
		if tag.RowsAffected() == 1 {
			return KeyTaken, nil, nil
		}
		var (
			request string
			status  *int
			answer  KeyedAnswer
			quiet   bool
		)
		err = s.pool.QueryRow(ctx, `SELECT request, status, content_type, body, seen_at < now() - interval '1 minute'
			FROM command_keys WHERE caller = $1 AND key = $2`, k.Caller, k.Key).
			Scan(&request, &status, &answer.ContentType, &answer.Body, &quiet)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			continue
		case err != nil:
			return "", nil, fmt.Errorf("command keys: %w", err)
		case request != k.Request:
			return KeyUsed, nil, nil
		case status != nil:
			answer.Status = *status
			return KeyAnswered, &answer, nil
		case quiet:
			return KeyBrokenOff, nil, nil
		}
		return KeyRunning, nil, nil
	}
	return "", nil, errors.New("command keys: the key would not be taken")
}

// BeatCommandKey says that the holder's work still runs.
func (s *Store) BeatCommandKey(ctx context.Context, caller, key, holder string) error {
	_, err := s.pool.Exec(ctx, `UPDATE command_keys SET seen_at = now()
		WHERE caller = $1 AND key = $2 AND holder = $3 AND status IS NULL`, caller, key, holder)
	return err
}

// AnswerCommandKey keeps the answer of the holder's work.
func (s *Store) AnswerCommandKey(ctx context.Context, caller, key, holder string, a KeyedAnswer) error {
	_, err := s.pool.Exec(ctx, `UPDATE command_keys SET status = $4, content_type = $5, body = $6
		WHERE caller = $1 AND key = $2 AND holder = $3`, caller, key, holder, a.Status, a.ContentType, a.Body)
	return err
}

// BreakCommandKey keeps that the holder's work broke off.
func (s *Store) BreakCommandKey(ctx context.Context, caller, key, holder string) error {
	_, err := s.pool.Exec(ctx, `UPDATE command_keys SET seen_at = '-infinity'
		WHERE caller = $1 AND key = $2 AND holder = $3 AND status IS NULL`, caller, key, holder)
	return err
}
