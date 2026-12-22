import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setupAsked, setupPath, withSetupState } from './addonSetup.ts';
import type { LaunchTile } from './api.ts';
import { parseSetupStatus } from './addons.ts';

const tile: LaunchTile = {
  key: 'settings.addon.example', title: 'Example', description: '', icon: 'puzzle', href: '/portal/settings/addons/example',
  order: 120, badge: '', badgeTone: '', status: '', external: false, open: 'inline', disabled: false, group: 'addons',
  setup: { addon: 'example', path: '/api/setup', sections: ['sources', 'workers', 'policy'] },
};
const reports = (sections: Record<string, string>) =>
  parseSetupStatus({ state: 'needs-setup', sections: Object.entries(sections).map(([key, state]) => ({ key, state, summary: '' })) });

test('H.C17 the tile counts the declared sections the addon reports as not ready', () => {
  const one = withSetupState(tile, reports({ sources: 'ready', workers: 'needs-setup', policy: 'ready' }));
  assert.deepEqual([one.description, one.badge, one.badgeTone], ['1 section needs setup', 1, 'warning']);
  const two = withSetupState(tile, reports({ sources: 'degraded', workers: 'needs-setup', policy: 'ready', other: 'needs-setup' }));
  assert.deepEqual([two.description, two.badge], ['2 sections need setup', 2]);
});

test('H.C17 the tile says nothing of what the addon does not report', () => {
  for (const status of [undefined, parseSetupStatus(null), reports({ sources: 'ready' }), reports({ sources: 'odd', other: 'degraded' })]) {
    const shown = withSetupState(tile, status);
    assert.deepEqual([shown.description, shown.badge], ['', '']);
  }
});

test('H.C17 the addon is asked at its setup path through the portal, and only for a setup tile', () => {
  assert.equal(setupPath(tile.setup!), '/apps/example/api/setup');
  assert.deepEqual(setupAsked([tile, { ...tile, setup: undefined }]), [tile.setup]);
});
