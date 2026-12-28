// The settings space's tile automations (R.C38). The server's launchpad does
// not hold it: the portal adds it where portal-api says that automations run
// (`enabled`), and nowhere else, until the whole of them can be used. Its own
// file, so that the first load carries nothing else of the automations' pages.
// Pure, so npm test runs it under node.
import type { Launchpad, LaunchTile } from './api';

export const AUTOMATIONS_TILE: LaunchTile = {
  key: 'settings.automations',
  title: 'automations',
  description: 'Flows, runs, decision points',
  icon: 'workflow',
  href: '/portal/automations',
  open: 'inline',
  group: 'platform',
  order: 0,
  badge: '',
  badgeTone: '',
  status: '',
  external: false,
  disabled: false,
};

// withAutomations is the launchpad's answer with the tile in the settings
// space, behind storage, the platform's last console. An answer without that
// space, as anyone's who is no admin, stays as it is.
export function withAutomations(answer: Launchpad | null, enabled: boolean): Launchpad | null {
  if (!enabled || !answer) return answer;
  return {
    ...answer,
    spaces: (answer.spaces ?? []).map((space) => {
      if (space.key !== 'settings') return space;
      const at = space.tiles.findIndex((t) => t.key === 'settings.storage');
      const tiles = space.tiles.filter((t) => t.key !== AUTOMATIONS_TILE.key);
      tiles.splice(at < 0 ? tiles.length : at + 1, 0, AUTOMATIONS_TILE);
      return { ...space, tiles };
    }),
  };
}

// holdsConsoles says whether the answer holds the settings space with the
// portal's consoles, which only an admin is answered.
export function holdsConsoles(answer: Launchpad | null): boolean {
  return (answer?.spaces ?? []).some((s) => s.key === 'settings' && s.tiles.some((t) => t.key === 'settings.registry'));
}
