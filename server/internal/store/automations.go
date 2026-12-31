package store

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ─── Automations ─────────────────────────────────────────────────────────────
//
// The tables of migration 025. The rules about them are the API's; what is here
// keeps them whole: a change of an automation is made with its row locked.

// Automation is an automation's row.
type Automation struct {
	Name, Origin, Title string
	// Revision is what a save names; Draft is nil where there is none.
	Revision      int64
	Draft         *string
	DraftBy       string
	DraftAt       *time.Time
	LastNumber    int
	Checksum      string // of the shipped code loaded last
	CreatedBy     string
	CreatedAt     time.Time
	RemovedAt     *time.Time
	CopiedFrom    string
	CopiedVersion int
	ResumedBy     string // who made a copy's first resume
	ResumedAt     *time.Time
	Parameters    string // JSON
	BackToDefault []string
}

// AutomationVersion is a version: it never changes.
type AutomationVersion struct {
	Name                string
	Number              int
	Code, Hash, Release string
	Note, CreatedBy     string
	CreatedAt           time.Time
}

// AutomationApproval is an approval of a version, with what each command
// declared then.
type AutomationApproval struct {
	Name         string
	Number       int
	Declared     string // JSON
	DeclaredHash string
	By           string
	At           time.Time
	Carried      bool
}

// AutomationPause is one pause: of an admin, an automation or a restore.
type AutomationPause struct {
	Name, Kind, ByName, Who string
	At                      time.Time
}

// AutomationLeftOut is one that ships and was not loaded.
type AutomationLeftOut struct {
	Name, Origin, Addon, Release, Why string
}

// ErrNameTaken is a new automation under a name that one has.
var ErrNameTaken = errors.New("an automation of that name is there already")

// AutomationTx is one look at, or one change of, the automations.
type AutomationTx struct {
	tx   pgx.Tx
	ctx  context.Context
	lock bool
}

// automationIdle is how long a transaction on the automations and their runs may
// stand without a statement. A portal-api that loses its power says no more, and
// its locks would stay for as long as the network takes to notice.
const automationIdle = "10s"

// automationTx runs fn in a transaction of that isolation level. Every one on
// these tables is begun here. zaentrum.runner tells the database that this
// portal-api reads what its runner writes (migration 031), and
// zaentrum.runner_reads up to which migration (033).
func (s *Store) automationTx(ctx context.Context, level string, fn func(pgx.Tx) error) error {
	begin := "BEGIN ISOLATION LEVEL " + level + "; SET LOCAL idle_in_transaction_session_timeout = '" + automationIdle +
		"'; SET LOCAL zaentrum.runner = 'on'; SET LOCAL zaentrum.runner_reads = " + strconv.Itoa(runnerReads)
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{BeginQuery: begin}, fn)
}

// ReadsInner is what a portal-api has to read for a run of a flow that runs
// others, is run by one, or is started by a failure: the number of the migration
// that came with it. One that reads less leaves such a run to one that does.
const ReadsInner = 33

// ReadsAgain is the same for a run that goes on for one that failed.
const ReadsAgain = 34

// runnerReads is what this one reads: a later kind of run, or of entry in a log,
// has a higher number.
const runnerReads = ReadsAgain

const (
	onePicture = "REPEATABLE READ READ ONLY"
	aChange    = "READ COMMITTED"
)

// ReadAutomations runs fn on one picture of the tables.
func (s *Store) ReadAutomations(ctx context.Context, fn func(*AutomationTx) error) error {
	return s.automationTx(ctx, onePicture, func(tx pgx.Tx) error {
		return fn(&AutomationTx{tx: tx, ctx: ctx})
	})
}

// ChangeAutomations runs fn in one transaction: what it reads of an automation
// with Get is locked until it ends, so two changes of one take turns.
func (s *Store) ChangeAutomations(ctx context.Context, fn func(*AutomationTx) error) error {
	return s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		return fn(&AutomationTx{tx: tx, ctx: ctx, lock: true})
	})
}

const automationCols = `name, origin, title, revision, draft, draft_by, draft_at, last_number, checksum, created_by, created_at,
	removed_at, copied_from, copied_version, resumed_by, resumed_at, parameters, back_to_default`

func scanAutomation(row pgx.Row) (Automation, error) {
	var a Automation
	err := row.Scan(&a.Name, &a.Origin, &a.Title, &a.Revision, &a.Draft, &a.DraftBy, &a.DraftAt, &a.LastNumber, &a.Checksum,
		&a.CreatedBy, &a.CreatedAt, &a.RemovedAt, &a.CopiedFrom, &a.CopiedVersion, &a.ResumedBy, &a.ResumedAt, &a.Parameters, &a.BackToDefault)
	return a, err
}

// Get is the automation of that name, ErrNotFound where there is none; in a
// change its row is locked.
func (t *AutomationTx) Get(name string) (Automation, error) {
	q := `SELECT ` + automationCols + ` FROM automations WHERE name = $1`
	if t.lock {
		q += ` FOR UPDATE`
	}
	a, err := scanAutomation(t.tx.QueryRow(t.ctx, q, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// All are the automations, by name.
func (t *AutomationTx) All() ([]Automation, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT `+automationCols+` FROM automations ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Automation, error) { return scanAutomation(row) })
}

// Lock locks the automations of those names until the change ends, in the order
// of their names. Every change of more than one locks them so before it changes
// any, so that no two wait for each other.
func (t *AutomationTx) Lock(names []string) error {
	_, err := t.tx.Exec(t.ctx, `SELECT 1 FROM automations WHERE name = ANY($1) ORDER BY name FOR UPDATE`, names)
	return err
}

// AddonLoading locks an addon, against being removed until the change ends and
// against being loaded by another; ok is false where it is installed no more.
// installed is when it was installed or refreshed last, and read when the
// reading began that it was loaded from last.
func (t *AutomationTx) AddonLoading(addon string) (installed, read time.Time, ok bool, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT refreshed_at FROM addons WHERE key = $1 FOR SHARE`, addon).Scan(&installed)
	if errors.Is(err, pgx.ErrNoRows) {
		return installed, read, false, nil
	}
	if err != nil {
		return installed, read, false, err
	}
	if _, err = t.tx.Exec(t.ctx, `INSERT INTO automation_loads (addon, read_at) VALUES ($1, 'epoch') ON CONFLICT DO NOTHING`, addon); err != nil {
		return installed, read, false, err
	}
	err = t.tx.QueryRow(t.ctx, `SELECT read_at FROM automation_loads WHERE addon = $1 FOR UPDATE`, addon).Scan(&read)
	return installed, read, err == nil, err
}

// AddonLoaded keeps when the reading began that the addon was loaded from.
func (t *AutomationTx) AddonLoaded(addon string, read time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automation_loads SET read_at = $2 WHERE addon = $1`, addon, read)
	return err
}

// Clock is the database's time, which every portal-api on it shares.
func (s *Store) Clock(ctx context.Context) (now time.Time, err error) {
	err = s.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now)
	return now, err
}

// Create makes a row: ErrNameTaken where one has the name.
func (t *AutomationTx) Create(a Automation) error {
	_, err := t.tx.Exec(t.ctx, `
		INSERT INTO automations (name, origin, title, draft, draft_by, draft_at, created_by, created_at, copied_from, copied_version, parameters)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		a.Name, a.Origin, a.Title, a.Draft, a.DraftBy, a.DraftAt, a.CreatedBy, a.CreatedAt, a.CopiedFrom, a.CopiedVersion, orEmptyObject(a.Parameters))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrNameTaken
	}
	return err
}

func orEmptyObject(s string) string {
	if s == "" {
		return "{}"
	}
	return s
}

// Ensure makes the row of one that ships, where there is none. Two servers that
// load at once take turns at it: the second waits here for the first.
func (t *AutomationTx) Ensure(name, origin, title string, at time.Time) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO automations (name, origin, title, created_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (name) DO NOTHING`, name, origin, title, at)
	return err
}

// SaveDraft keeps a draft in one statement, where the revision is still the one
// it began from, and answers the new one; false where it is another, or where
// the automation is none of the installation's own.
func (s *Store) SaveDraft(ctx context.Context, name string, revision int64, code, by string, at time.Time) (int64, bool, error) {
	var now int64
	err := s.pool.QueryRow(ctx, `
		UPDATE automations SET draft = $3, draft_by = $4, draft_at = $5, revision = nextval('automation_revisions')
		WHERE name = $1 AND revision = $2 AND origin = 'own'
		RETURNING revision`, name, revision, code, by, at).Scan(&now)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return now, err == nil, err
}

// DropDraft takes the draft away; the revision moves, so a save begun before
// is refused.
func (t *AutomationTx) DropDraft(name string, by string, at time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automations SET draft = NULL, draft_by = $2, draft_at = $3, revision = nextval('automation_revisions')
		WHERE name = $1`, name, by, at)
	return err
}

// SetTitle keeps the title the list names it by where no definition of it says one.
func (t *AutomationTx) SetTitle(name, title string) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automations SET title = $2 WHERE name = $1`, name, title)
	return err
}

// Delete removes one of the installation's own with all it has.
func (t *AutomationTx) Delete(name string) error {
	_, err := t.tx.Exec(t.ctx, `DELETE FROM automations WHERE name = $1`, name)
	return err
}

// AddVersion gives the version its number, one more than the last, and keeps it.
func (t *AutomationTx) AddVersion(v AutomationVersion) (int, error) {
	var number int
	if err := t.tx.QueryRow(t.ctx, `UPDATE automations SET last_number = last_number + 1 WHERE name = $1 RETURNING last_number`,
		v.Name).Scan(&number); err != nil {
		return 0, err
	}
	_, err := t.tx.Exec(t.ctx, `
		INSERT INTO automation_versions (name, number, code, hash, release, note, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		v.Name, number, v.Code, v.Hash, v.Release, v.Note, v.CreatedBy, v.CreatedAt)
	return number, err
}

const versionCols = `name, number, code, hash, release, note, created_by, created_at`

func scanVersion(row pgx.Row) (AutomationVersion, error) {
	var v AutomationVersion
	err := row.Scan(&v.Name, &v.Number, &v.Code, &v.Hash, &v.Release, &v.Note, &v.CreatedBy, &v.CreatedAt)
	return v, err
}

// Version is one version, ErrNotFound where there is none of that number.
func (t *AutomationTx) Version(name string, number int) (AutomationVersion, error) {
	v, err := scanVersion(t.tx.QueryRow(t.ctx, `SELECT `+versionCols+` FROM automation_versions WHERE name = $1 AND number = $2`, name, number))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

// Versions are limit versions, the newest first, past the first offset, without
// their code, and how many there are.
func (t *AutomationTx) Versions(name string, limit, offset int) ([]AutomationVersion, int, error) {
	var total int
	if err := t.tx.QueryRow(t.ctx, `SELECT count(*) FROM automation_versions WHERE name = $1`, name).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := t.tx.Query(t.ctx, `SELECT name, number, '', hash, release, note, created_by, created_at
		FROM automation_versions WHERE name = $1 ORDER BY number DESC LIMIT $2 OFFSET $3`, name, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AutomationVersion, error) { return scanVersion(row) })
	return out, total, err
}

const approvalCols = `name, number, declared, declared_hash, approved_by, approved_at, carried`

func scanApproval(row pgx.Row) (AutomationApproval, error) {
	var p AutomationApproval
	err := row.Scan(&p.Name, &p.Number, &p.Declared, &p.DeclaredHash, &p.By, &p.At, &p.Carried)
	return p, err
}

// Approval is the approval that holds: the newest that was not withdrawn; nil
// where none does.
func (t *AutomationTx) Approval(name string) (*AutomationApproval, error) {
	p, err := scanApproval(t.tx.QueryRow(t.ctx, `SELECT `+approvalCols+` FROM automation_approvals
		WHERE name = $1 AND withdrawn_at IS NULL ORDER BY id DESC LIMIT 1`, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ApprovalOf is the approval of the version of that number that holds: the
// newest of it that was not withdrawn; nil where none does.
func (t *AutomationTx) ApprovalOf(name string, number int) (*AutomationApproval, error) {
	p, err := scanApproval(t.tx.QueryRow(t.ctx, `SELECT `+approvalCols+` FROM automation_approvals
		WHERE name = $1 AND number = $2 AND withdrawn_at IS NULL ORDER BY id DESC LIMIT 1`, name, number))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ApprovalStands says that the approval of that id is still there, is of this
// version of this automation, and was not withdrawn.
func (t *AutomationTx) ApprovalStands(id int64, name string, number int) (bool, error) {
	var stands bool
	err := t.tx.QueryRow(t.ctx, `SELECT EXISTS (SELECT 1 FROM automation_approvals
		WHERE id = $1 AND name = $2 AND number = $3 AND withdrawn_at IS NULL)`, id, name, number).Scan(&stands)
	return stands, err
}

// ApprovedTo is the highest number that was ever approved, withdrawn or not.
func (t *AutomationTx) ApprovedTo(name string) (int, error) {
	var n int
	err := t.tx.QueryRow(t.ctx, `SELECT coalesce(max(number), 0) FROM automation_approvals WHERE name = $1`, name).Scan(&n)
	return n, err
}

// Approve keeps an approval.
func (t *AutomationTx) Approve(p AutomationApproval) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO automation_approvals (`+approvalCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		p.Name, p.Number, p.Declared, p.DeclaredHash, p.By, p.At, p.Carried)
	return err
}

// Withdraw takes back every approval of the automation, of every version.
func (t *AutomationTx) Withdraw(name, by string, at time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automation_approvals SET withdrawn_by = $2, withdrawn_at = $3
		WHERE name = $1 AND withdrawn_at IS NULL`, name, by, at)
	return err
}

// Pauses are the pauses of the automation of that name, and of all with "".
func (t *AutomationTx) Pauses(name string) ([]AutomationPause, error) {
	return t.pauses(`$1 = '' OR name = $1`, name)
}

// PausedByAutomation are the pauses the automation of that name set on others.
func (t *AutomationTx) PausedByAutomation(name string) ([]AutomationPause, error) {
	return t.pauses(`by_kind = 'automation' AND by_name = $1`, name)
}

func (t *AutomationTx) pauses(where, arg string) ([]AutomationPause, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT name, by_kind, by_name, who, paused_at FROM automation_pauses
		WHERE `+where+` ORDER BY name, by_kind, by_name`, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AutomationPause, error) {
		var p AutomationPause
		err := row.Scan(&p.Name, &p.Kind, &p.ByName, &p.Who, &p.At)
		return p, err
	})
}

// FreeSpaceFloor is the platform's automation that pauses what fills the
// library when the disk runs low.
const FreeSpaceFloor = "zaentrum.free-space-floor"

// Pause sets a pause; one that is there already stays as it is. The free-space
// floor takes no automation's pause: that one is no failure and sets nothing.
func (t *AutomationTx) Pause(p AutomationPause) error {
	if p.Name == FreeSpaceFloor && p.Kind == "automation" {
		return nil
	}
	_, err := t.tx.Exec(t.ctx, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, p.Name, p.Kind, p.ByName, p.Who, p.At)
	return err
}

// Resume lifts every pause of the automation, an admin's resume.
func (t *AutomationTx) Resume(name string) error {
	if _, err := t.tx.Exec(t.ctx, `DELETE FROM automation_pauses WHERE name = $1`, name); err != nil {
		return err
	}
	return t.resumedNow([]string{name})
}

// ResumeOwn lifts the pause the automation by set on the automation name, and
// no other, and says whether there was one.
func (t *AutomationTx) ResumeOwn(name, by string) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `DELETE FROM automation_pauses WHERE name = $1 AND by_kind = 'automation' AND by_name = $2`,
		name, by)
	return tag.RowsAffected() > 0, err
}

// HandPauses gives the pauses the automation from set to the automation to,
// with before those it set until then. One that to has set itself already stays
// one.
func (t *AutomationTx) HandPauses(from, to string, before *time.Time) error {
	if _, err := t.tx.Exec(t.ctx, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at)
		SELECT name, by_kind, $2, who, paused_at FROM automation_pauses
		WHERE by_kind = 'automation' AND by_name = $1 AND name <> $2 AND ($3::timestamptz IS NULL OR paused_at < $3)
		ON CONFLICT DO NOTHING`, from, to, before); err != nil {
		return err
	}
	_, err := t.tx.Exec(t.ctx, `DELETE FROM automation_pauses
		WHERE by_kind = 'automation' AND by_name = $1 AND ($2::timestamptz IS NULL OR paused_at < $2)`, from, before)
	return err
}

// MarkResumed keeps that a copy's first resume was made, and by whom.
func (t *AutomationTx) MarkResumed(name, by string, at time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automations SET resumed_by = $2, resumed_at = $3 WHERE name = $1`, name, by, at)
	return err
}

// SetParameters keeps the parameters' values and which went back to their
// defaults.
func (t *AutomationTx) SetParameters(name, values string, back []string) error {
	if back == nil {
		back = []string{}
	}
	_, err := t.tx.Exec(t.ctx, `UPDATE automations SET parameters = $2, back_to_default = $3 WHERE name = $1`,
		name, orEmptyObject(values), back)
	return err
}

// Loaded keeps the checksum of the shipped code loaded last, and says that the
// automation is there.
func (t *AutomationTx) Loaded(name, checksum string) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automations SET checksum = $2, removed_at = NULL WHERE name = $1`, name, checksum)
	return err
}

// Remove says that what brought the automation is gone. Its versions and runs
// stay.
func (t *AutomationTx) Remove(name string, at time.Time) error {
	_, err := t.tx.Exec(t.ctx, `UPDATE automations SET removed_at = $2 WHERE name = $1 AND removed_at IS NULL`, name, at)
	return err
}

// LeftOut are those that ship and were not loaded.
func (t *AutomationTx) LeftOut() ([]AutomationLeftOut, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT name, origin, addon, release, why FROM automation_left_out ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AutomationLeftOut])
}

// SetLeftWhy says anew why one is left out, and with "" that it is no more;
// one that is not kept as left out is not made so.
func (t *AutomationTx) SetLeftWhy(name, why string) error {
	q, args := `UPDATE automation_left_out SET why = $2 WHERE name = $1`, []any{name, why}
	if why == "" {
		q, args = `DELETE FROM automation_left_out WHERE name = $1`, []any{name}
	}
	_, err := t.tx.Exec(t.ctx, q, args...)
	return err
}

// SetLeftOut writes what is left out of one source, the platform or one addon,
// in place of what was.
func (t *AutomationTx) SetLeftOut(origin, addon string, left []AutomationLeftOut) error {
	if _, err := t.tx.Exec(t.ctx, `DELETE FROM automation_left_out WHERE origin = $1 AND addon = $2`, origin, addon); err != nil {
		return err
	}
	for _, l := range left {
		if _, err := t.tx.Exec(t.ctx, `INSERT INTO automation_left_out (name, origin, addon, release, why) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (name) DO UPDATE SET origin = EXCLUDED.origin, addon = EXCLUDED.addon, release = EXCLUDED.release, why = EXCLUDED.why`,
			l.Name, origin, addon, l.Release, l.Why); err != nil {
			return err
		}
	}
	return nil
}
