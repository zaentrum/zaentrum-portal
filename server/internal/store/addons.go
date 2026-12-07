package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// ─── Addons ──────────────────────────────────────────────────────────────────

// ErrWorkloadClaimed is an install whose component names a workload another
// addon already declares (the UNIQUE(workload) constraint, reached when two
// installs race past the API's own check).
var ErrWorkloadClaimed = errors.New("a component workload is already declared by another addon")

// ownedTiles matches the tiles the platform created for addon $1: addon.<key>
// and addon.<key>.<anything>. Must agree with api.ownsTile and with the
// backfill in 008_addons.sql. left() instead of LIKE, so a key is never a
// pattern.
const ownedTiles = `(key = 'addon.' || $1 OR left(key, length($1) + 7) = 'addon.' || $1 || '.')`

// AddonInstall is everything installing (or refreshing) an addon writes.
type AddonInstall struct {
	App        model.App
	Space      *model.Space
	Tiles      []model.Tile
	Rows       []model.Extension
	Addon      model.Addon // key, address, version, manifest and its hash
	Components []model.AddonComponent
	// Contributions are what the addon adds to the apps, as its manifest
	// declares them: each one's key, slot, what it is handed and its role. Their
	// approval is decided as they are written (model.ApproveContributions):
	// ApproveContributions approves them all, as the admin who confirmed the
	// install did; without it, what was approved before stays.
	Contributions        []model.AddonContribution
	ApproveContributions bool
}

// InstallAddon writes an install in ONE transaction. An install lands whole or
// not at all: a failure half-way must never leave tiles from one manifest
// beside a component list from another.
//
// Refresh replaces, never merges — tiles, slot rows and components the
// manifest no longer declares are deleted. installed_at survives a refresh;
// refreshed_at does not.
//
// It answers what the addon adds to the apps as it wrote it, each
// contribution with the approval it decided in the transaction.
func (s *Store) InstallAddon(ctx context.Context, in AddonInstall) ([]model.AddonContribution, error) {
	key := in.App.Key
	var decided []model.AddonContribution
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := upsertApp(ctx, tx, in.App); err != nil {
			return fmt.Errorf("app: %w", err)
		}
		// What the addon added before, as it holds for the manifest kept: read
		// once the app's row is locked by the write above, so a second install
		// of the addon waits for this one and decides against what it wrote.
		before, err := keptContributions(ctx, tx, key)
		if err != nil {
			return fmt.Errorf("contributions: %w", err)
		}
		if in.Space != nil {
			// An addon's space: created, or retitled — never a core space,
			// which no manifest renames.
			if _, err := tx.Exec(ctx, `
				INSERT INTO spaces (key, title, ord) VALUES ($1,$2,$3)
				ON CONFLICT (key) DO UPDATE SET title=EXCLUDED.title, ord=EXCLUDED.ord
				WHERE NOT spaces.core`, in.Space.Key, in.Space.Title, in.Space.Order); err != nil {
				return fmt.Errorf("space: %w", err)
			}
		}
		keep := make([]string, 0, len(in.Tiles))
		for _, t := range in.Tiles {
			keep = append(keep, t.Key)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tiles WHERE `+ownedTiles+` AND NOT (key = ANY($2))`, key, keep); err != nil {
			return fmt.Errorf("tiles: %w", err)
		}
		for _, t := range in.Tiles {
			if err := upsertTile(ctx, tx, t); err != nil {
				return fmt.Errorf("tile %s: %w", t.Key, err)
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM ui_extensions WHERE addon = $1`, key); err != nil {
			return fmt.Errorf("rows: %w", err)
		}
		for _, row := range in.Rows {
			if err := upsertExtension(ctx, tx, row); err != nil {
				return fmt.Errorf("row %s: %w", row.Key, err)
			}
		}
		// contributions_for: the rows written below are decided for this manifest.
		if _, err := tx.Exec(ctx, `
			INSERT INTO addons (key, address, version, manifest, manifest_sha256, chart_ref, chart_version, space, contributions_for, installed_at, refreshed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $5, now(), now())
			ON CONFLICT (key) DO UPDATE SET
				address = EXCLUDED.address, version = EXCLUDED.version, manifest = EXCLUDED.manifest,
				manifest_sha256 = EXCLUDED.manifest_sha256, chart_ref = EXCLUDED.chart_ref,
				chart_version = EXCLUDED.chart_version, space = EXCLUDED.space,
				contributions_for = EXCLUDED.contributions_for, refreshed_at = now()`,
			key, in.Addon.Address, in.Addon.Version, manifestParam(in.Addon.Manifest), in.Addon.ManifestSHA256,
			in.Addon.ChartRef, in.Addon.ChartVersion, in.Addon.Space); err != nil {
			return fmt.Errorf("addon: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM addon_components WHERE addon_key = $1`, key); err != nil {
			return fmt.Errorf("components: %w", err)
		}
		for _, c := range in.Components {
			if _, err := tx.Exec(ctx, `
				INSERT INTO addon_components (addon_key, name, workload, role, summary, ord)
				VALUES ($1, $2, $3, $4, $5, $6)`,
				key, c.Name, c.Workload, c.Role, c.Summary, c.Order); err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == "23505" {
					return fmt.Errorf("component %s (workload %s): %w", c.Name, c.Workload, ErrWorkloadClaimed)
				}
				return fmt.Errorf("component %s: %w", c.Name, err)
			}
		}
		decided = model.ApproveContributions(before, in.Contributions, in.ApproveContributions)
		return writeContributions(ctx, tx, key, decided)
	})
	if err != nil {
		return nil, err
	}
	return decided, nil
}

// writeContributions writes what an addon adds to the apps, each with its
// approval as decided and its switch, in place of what the registry held: a
// contribution the manifest no longer declares goes, with its switch. The
// addon's row must be there: the switches are kept on it.
func writeContributions(ctx context.Context, tx pgx.Tx, key string, decided []model.AddonContribution) error {
	if _, err := tx.Exec(ctx, `DELETE FROM addon_contributions WHERE addon_key = $1`, key); err != nil {
		return fmt.Errorf("contributions: %w", err)
	}
	off := []string{}
	for i, c := range decided {
		if _, err := tx.Exec(ctx, `
			INSERT INTO addon_contributions (addon_key, key, slot, handed, role, approved, approved_slot, approved_handed, approved_role, ord)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			key, c.Key, c.Slot, nonNil(c.Handed), c.Role, c.Approved, c.ApprovedSlot, nonNil(c.ApprovedHanded), c.ApprovedRole, i); err != nil {
			return fmt.Errorf("contribution %s: %w", c.Key, err)
		}
		if !c.On {
			off = append(off, c.Key)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE addons SET contributions_off = $2 WHERE key = $1`, key, off); err != nil {
		return fmt.Errorf("switches: %w", err)
	}
	return nil
}

// keptContributions is what an addon adds to the apps as it holds for the
// manifest the registry keeps, each with its switch; none for an addon the
// registry doesn't hold.
func keptContributions(ctx context.Context, tx pgx.Tx, key string) ([]model.AddonContribution, error) {
	var (
		manifest                []byte
		manifestSHA, decidedFor string
		off                     []string
	)
	err := tx.QueryRow(ctx, `SELECT manifest, manifest_sha256, contributions_for, contributions_off FROM addons WHERE key = $1`, key).
		Scan(&manifest, &manifestSHA, &decidedFor, &off)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := contributionsOf(ctx, tx, key)
	if err != nil {
		return nil, err
	}
	return switched(asKept(rows[key], manifest, manifestSHA, decidedFor), off), nil
}

// switched gives each contribution its switch: off where its key is among
// those the addon's row keeps as off, and else on. A writer that knows no
// switches leaves the keys as they are, so a contribution it drops and adds
// again comes back off where it was off: off is the safe direction, and the
// next write that knows switches drops a key the manifest no longer declares.
func switched(contributions []model.AddonContribution, off []string) []model.AddonContribution {
	for i := range contributions {
		contributions[i].On = !slices.Contains(off, contributions[i].Key)
	}
	return contributions
}

// ErrNoContribution is a switch or an approval of a contribution the addon
// doesn't add to the apps, as the manifest the registry keeps declares them.
var ErrNoContribution = errors.New("the addon adds no contribution of that key to the apps")

// ErrManifestChanged is an approval that names another manifest than the one
// the registry keeps of the addon: what the admin was shown is not what the
// addon adds to the apps now, and nothing is approved.
var ErrManifestChanged = errors.New("the addon's manifest is not the one named")

// ErrWaitingChanged is an approval that names another fingerprint of what
// waits than what waits now (model.WaitingFingerprint), under the same
// manifest: the addon was removed and installed again, or a chart addon
// upgraded and rolled back, since the list. Nothing is approved.
var ErrWaitingChanged = errors.New("what waits is not what the fingerprint named")

// SetContributionOn switches one contribution of an addon on or off (19.4.4),
// and answers what the addon adds to the apps after it. Nothing else of any
// contribution changes. ErrNotFound where the registry holds no such addon,
// ErrNoContribution where it adds no contribution of that key.
func (s *Store) SetContributionOn(ctx context.Context, addon, key string, on bool) ([]model.AddonContribution, error) {
	return s.changeContributions(ctx, addon, func(_ string, kept []model.AddonContribution) ([]model.AddonContribution, error) {
		for i := range kept {
			if kept[i].Key == key {
				kept[i].On = on
				return kept, nil
			}
		}
		return nil, ErrNoContribution
	})
}

// ApproveWaiting approves the contributions of an addon that wait — every one,
// or with key only that one — as the manifest the registry keeps declares
// them (model.ApproveWaiting), and answers what the addon adds to the apps
// after it and the keys it approved, none where nothing waited. manifestSHA
// names the manifest the admin was shown them for, and waitingSHA the
// fingerprint of what waited there, of key alone where it names one
// (model.WaitingFingerprint): where the registry keeps another manifest,
// nothing is approved, ErrManifestChanged; where what waits now is not what
// the fingerprint names, nothing is approved either, ErrWaitingChanged.
// ErrNotFound where the registry holds no such addon, ErrNoContribution where
// it adds no contribution of key.
func (s *Store) ApproveWaiting(ctx context.Context, addon, manifestSHA, waitingSHA, key string) ([]model.AddonContribution, []string, error) {
	approved := []string{}
	after, err := s.changeContributions(ctx, addon, func(kept string, contributions []model.AddonContribution) ([]model.AddonContribution, error) {
		switch {
		case manifestSHA != kept:
			return nil, ErrManifestChanged
		case key != "" && !slices.ContainsFunc(contributions, func(c model.AddonContribution) bool { return c.Key == key }):
			return nil, ErrNoContribution
		case waitingSHA != model.WaitingFingerprint(contributions, key):
			return nil, ErrWaitingChanged
		}
		for _, c := range contributions {
			if (key == "" || c.Key == key) && model.Waits(c) {
				approved = append(approved, c.Key)
			}
		}
		return model.ApproveWaiting(contributions, key), nil
	})
	if err != nil {
		return nil, nil, err
	}
	return after, approved, nil
}

// changeContributions changes what an addon adds to the apps, as it holds for
// the manifest the registry keeps, with its switches, and writes what change
// answers as decided for that manifest. It locks the app's row first, as an
// install does, and then the addon's, so an install, a refresh and another
// change of the addon wait for this one and read what it wrote.
func (s *Store) changeContributions(ctx context.Context, addon string,
	change func(manifestSHA string, kept []model.AddonContribution) ([]model.AddonContribution, error)) ([]model.AddonContribution, error) {
	var out []model.AddonContribution
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM apps WHERE key = $1 FOR UPDATE`, addon); err != nil {
			return fmt.Errorf("app: %w", err)
		}
		var manifestSHA string
		err := tx.QueryRow(ctx, `SELECT manifest_sha256 FROM addons WHERE key = $1 FOR UPDATE`, addon).Scan(&manifestSHA)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("addon: %w", err)
		}
		kept, err := keptContributions(ctx, tx, addon)
		if err != nil {
			return fmt.Errorf("contributions: %w", err)
		}
		next, err := change(manifestSHA, kept)
		if err != nil {
			return err
		}
		if err := writeContributions(ctx, tx, addon, next); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE addons SET contributions_for = manifest_sha256 WHERE key = $1`, addon); err != nil {
			return fmt.Errorf("addon: %w", err)
		}
		out = next
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// asKept is an addon's contribution rows as they hold for the manifest the
// registry keeps. Rows decided for another manifest — one a writer that knows
// no contributions wrote since, in a rolling update or after a rollback — are
// decided again by the rule of a refresh: what the manifest no longer
// declares goes, what it declares takes its slot, handover and role from it,
// and what is new, moved, handed more or widened waits.
func asKept(rows []model.AddonContribution, manifest []byte, manifestSHA, decidedFor string) []model.AddonContribution {
	if decidedFor == manifestSHA {
		return rows
	}
	return model.ApproveContributions(rows, model.ContributionsOf(manifest), false)
}

// ReconcileContributions decides again, at boot, the contribution rows of
// every addon whose manifest is not the one they were decided for (asKept),
// and writes them with the manifest they are now decided for. An addon
// installed before contributions were kept boots with each one waiting.
func (s *Store) ReconcileContributions(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT key FROM addons WHERE contributions_for <> manifest_sha256 ORDER BY key FOR UPDATE`)
		if err != nil {
			return err
		}
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, key := range keys {
			kept, err := keptContributions(ctx, tx, key)
			if err != nil {
				return fmt.Errorf("addon %s: %w", key, err)
			}
			if err := writeContributions(ctx, tx, key, kept); err != nil {
				return fmt.Errorf("addon %s: %w", key, err)
			}
			if _, err := tx.Exec(ctx, `UPDATE addons SET contributions_for = manifest_sha256 WHERE key = $1`, key); err != nil {
				return fmt.Errorf("addon %s: %w", key, err)
			}
		}
		return nil
	})
}

// nonNil is a list as a text[] column takes it: an empty one, never NULL.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// querier is what reads the contributions: the pool, or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// contributionsOf loads what addons add to the apps, by addon key, in the
// order of their manifests; key "" loads every addon's.
func contributionsOf(ctx context.Context, q querier, key string) (map[string][]model.AddonContribution, error) {
	rows, err := q.Query(ctx, `
		SELECT addon_key, key, slot, handed, role, approved, approved_slot, approved_handed, approved_role FROM addon_contributions
		WHERE $1 = '' OR addon_key = $1
		ORDER BY addon_key, ord, key`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]model.AddonContribution{}
	for rows.Next() {
		var (
			addon string
			c     model.AddonContribution
		)
		if err := rows.Scan(&addon, &c.Key, &c.Slot, &c.Handed, &c.Role, &c.Approved, &c.ApprovedSlot, &c.ApprovedHanded, &c.ApprovedRole); err != nil {
			return nil, err
		}
		out[addon] = append(out[addon], c)
	}
	return out, rows.Err()
}

// manifestParam hands jsonb a NULL for an absent manifest rather than an
// empty (invalid) document.
func manifestParam(m []byte) any {
	if len(m) == 0 {
		return nil
	}
	return string(m)
}

// AddonRemoval is what removing an addon deleted, and the workloads it
// declared — which the platform does not delete.
type AddonRemoval struct {
	Tiles     int
	Rows      int
	Spaces    []string
	Workloads []string
}

// RemoveAddon deletes everything the platform created for an addon, in one
// transaction. declaredSpace is the space the addon's manifest brought; it is
// removed once nothing else lives there. Empty means the addon predates the
// addons table, and any space its tiles leave empty goes with it.
//
// The addons and addon_components rows go with the app (ON DELETE CASCADE).
func (s *Store) RemoveAddon(ctx context.Context, key, declaredSpace string) (AddonRemoval, error) {
	var out AddonRemoval
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT workload FROM addon_components WHERE addon_key = $1 ORDER BY ord, name`, key)
		if err != nil {
			return err
		}
		if out.Workloads, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM ui_extensions WHERE addon = $1`, key)
		if err != nil {
			return fmt.Errorf("rows: %w", err)
		}
		out.Rows = int(tag.RowsAffected())
		rows, err = tx.Query(ctx, `DELETE FROM tiles WHERE `+ownedTiles+` RETURNING space_key`, key)
		if err != nil {
			return fmt.Errorf("tiles: %w", err)
		}
		emptied, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("tiles: %w", err)
		}
		out.Tiles = len(emptied)

		candidates := emptied
		if declaredSpace != "" {
			candidates = []string{declaredSpace}
		}
		seen := map[string]bool{}
		for _, sp := range candidates {
			if seen[sp] {
				continue
			}
			seen[sp] = true
			// An admin may have moved their own tiles in; then it stays. A
			// core space stays whatever it holds.
			tag, err := tx.Exec(ctx, `
				DELETE FROM spaces WHERE key = $1 AND NOT core
				AND NOT EXISTS (SELECT 1 FROM tiles WHERE space_key = $1)`, sp)
			if err != nil {
				return fmt.Errorf("space %s: %w", sp, err)
			}
			if tag.RowsAffected() > 0 {
				out.Spaces = append(out.Spaces, sp)
			}
		}
		tag, err = tx.Exec(ctx, `DELETE FROM apps WHERE key = $1 AND NOT core`, key)
		if err != nil {
			return fmt.Errorf("app: %w", err)
		}
		if tag.RowsAffected() == 0 && out.Rows == 0 && out.Tiles == 0 {
			return ErrNotFound
		}
		return nil
	})
	return out, err
}

const addonCols = `
	ad.key, ad.address, ad.version, ad.manifest, ad.manifest_sha256, ad.installed_at, ad.refreshed_at,
	ad.chart_ref, ad.chart_version, ad.space, ad.contributions_for, ad.contributions_off, a.title, a.enabled,
	(SELECT count(*) FROM tiles WHERE ` + ownedTilesOf + `),
	(SELECT count(*) FROM ui_extensions e WHERE e.addon = ad.key)`

// ownedTilesOf is ownedTiles against the addon row in a join instead of a
// parameter.
const ownedTilesOf = `(key = 'addon.' || ad.key OR left(key, length(ad.key) + 7) = 'addon.' || ad.key || '.')`

// scanAddon reads an addon's row, the manifest hash its contribution rows
// were decided for into decidedFor, and the keys of its contributions that
// are off into off.
func scanAddon(r rowScanner, decidedFor *string, off *[]string) (model.Addon, error) {
	var (
		ad             model.Addon
		manifest       []byte
		tiles, extRows int64
	)
	err := r.Scan(&ad.Key, &ad.Address, &ad.Version, &manifest, &ad.ManifestSHA256,
		&ad.InstalledAt, &ad.RefreshedAt, &ad.ChartRef, &ad.ChartVersion, &ad.Space, decidedFor, off, &ad.Title, &ad.AppEnabled, &tiles, &extRows)
	ad.Manifest, ad.Tiles, ad.Rows = manifest, int(tiles), int(extRows)
	return ad, err
}

// readOnly runs reads in one read-only transaction of repeatable read, so an
// addon's row, its components and its contributions are one moment's.
func (s *Store) readOnly(ctx context.Context, read func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, read)
}

// ListAddons returns every installed addon with its components and what it
// adds to the apps, oldest first, read in one transaction.
func (s *Store) ListAddons(ctx context.Context) ([]model.Addon, error) {
	var out []model.Addon
	err := s.readOnly(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+addonCols+`
			FROM addons ad JOIN apps a ON a.key = ad.key
			ORDER BY ad.installed_at, ad.key`)
		if err != nil {
			return err
		}
		var (
			decidedFor []string
			off        [][]string
		)
		for rows.Next() {
			var (
				d string
				o []string
			)
			ad, err := scanAddon(rows, &d, &o)
			if err != nil {
				rows.Close()
				return err
			}
			out, decidedFor, off = append(out, ad), append(decidedFor, d), append(off, o)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		components, err := addonComponents(ctx, tx, "")
		if err != nil {
			return err
		}
		contributions, err := contributionsOf(ctx, tx, "")
		if err != nil {
			return err
		}
		for i := range out {
			ad := &out[i]
			ad.Components = components[ad.Key]
			ad.Contributions = switched(asKept(contributions[ad.Key], ad.Manifest, ad.ManifestSHA256, decidedFor[i]), off[i])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetAddon returns one installed addon with its components and what it adds
// to the apps, read in one transaction.
func (s *Store) GetAddon(ctx context.Context, key string) (*model.Addon, error) {
	var ad model.Addon
	err := s.readOnly(ctx, func(tx pgx.Tx) error {
		var (
			decidedFor string
			off        []string
			err        error
		)
		ad, err = scanAddon(tx.QueryRow(ctx, `SELECT `+addonCols+`
			FROM addons ad JOIN apps a ON a.key = ad.key
			WHERE ad.key = $1`, key), &decidedFor, &off)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		components, err := addonComponents(ctx, tx, key)
		if err != nil {
			return err
		}
		contributions, err := contributionsOf(ctx, tx, key)
		if err != nil {
			return err
		}
		ad.Components = components[key]
		ad.Contributions = switched(asKept(contributions[key], ad.Manifest, ad.ManifestSHA256, decidedFor), off)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &ad, nil
}

// addonComponents loads components by addon key; key "" loads all.
func addonComponents(ctx context.Context, q querier, key string) (map[string][]model.AddonComponent, error) {
	rows, err := q.Query(ctx, `
		SELECT addon_key, name, workload, role, summary, ord FROM addon_components
		WHERE $1 = '' OR addon_key = $1
		ORDER BY addon_key, ord, name`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]model.AddonComponent{}
	for rows.Next() {
		var (
			addon string
			c     model.AddonComponent
		)
		if err := rows.Scan(&addon, &c.Name, &c.Workload, &c.Role, &c.Summary, &c.Order); err != nil {
			return nil, err
		}
		out[addon] = append(out[addon], c)
	}
	return out, rows.Err()
}

// WorkloadClaims maps every declared workload to the addon that declares it.
func (s *Store) WorkloadClaims(ctx context.Context) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT workload, addon_key FROM addon_components`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var workload, addon string
		if err := rows.Scan(&workload, &addon); err != nil {
			return nil, err
		}
		out[workload] = addon
	}
	return out, rows.Err()
}

// SetRegistrationError records why a chart addon could not be registered; an
// empty message clears the record.
func (s *Store) SetRegistrationError(ctx context.Context, name, msg string) error {
	if msg == "" {
		_, err := s.pool.Exec(ctx, `DELETE FROM addon_registration_errors WHERE name = $1`, name)
		return err
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO addon_registration_errors (name, error, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (name) DO UPDATE SET error = EXCLUDED.error, updated_at = now()`, name, msg)
	return err
}

// RegistrationErrors maps each chart addon that could not be registered to why.
func (s *Store) RegistrationErrors(ctx context.Context) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, error FROM addon_registration_errors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, msg string
		if err := rows.Scan(&name, &msg); err != nil {
			return nil, err
		}
		out[name] = msg
	}
	return out, rows.Err()
}
