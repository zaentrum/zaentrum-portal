// An addon's setup tile in the settings space (H.C17): the state the addon
// reports, as the tile says it. The server's answer holds the tile; the
// browser asks the addon with the admin's sign-in (ADR-0010). Pure, so npm
// test runs it under node.
import type { LaunchSetup, LaunchTile, SetupStatus } from './api';

// setupPath is where the addon is asked, under the portal's API.
export function setupPath(setup: LaunchSetup): string {
  return `/apps/${encodeURIComponent(setup.addon)}${setup.path}`;
}

// setupAsked is what there is to ask for these tiles.
export function setupAsked(tiles: LaunchTile[]): LaunchSetup[] {
  return tiles.flatMap((t) => (t.setup ? [t.setup] : []));
}

// withSetupState is the tile with what the addon reports: a warning badge
// that counts the declared sections that aren't ready, and the description
// that says so. A section the addon says nothing about, or an addon that did
// not answer, is not counted: the portal shows no state it does not know.
export function withSetupState(tile: LaunchTile, status: SetupStatus | undefined): Omit<LaunchTile, 'badge'> & { badge: number | string } {
  const declared = new Set(tile.setup?.sections ?? []);
  const waiting = new Set(
    (status?.sections ?? []).filter((s) => declared.has(s.key) && (s.state === 'needs-setup' || s.state === 'degraded')).map((s) => s.key),
  ).size;
  if (waiting === 0) return tile;
  return {
    ...tile,
    description: waiting === 1 ? '1 section needs setup' : `${waiting} sections need setup`,
    badge: waiting,
    badgeTone: 'warning',
  };
}
