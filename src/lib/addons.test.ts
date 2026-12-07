// node --test (type stripping, Node >= 22.18): how the values dialog plans a
// change before it applies it, and puts an addon back. Excluded from the
// app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  ADDS_TO_THE_APPS,
  ADMINS_ONLY,
  APPROVE,
  WAITS_FOR_APPROVAL,
  addsToTheApps,
  approval,
  approveCall,
  changesPlanned,
  checkedInstall,
  contributionControls,
  contributionLine,
  restorePatch,
  rowWaits,
  switchCall,
  valuesPatch,
  waiting,
  writeState,
  withAddonDefaults,
} from './addons.ts';
import type { AddonChart, AddonContribution, AppContribution } from './api.ts';

// Saving suspends the addon, whatever the server's default: the operator
// plans the new spec and applies nothing until the plan is installed.
test('saving values plans them first', () => {
  assert.deepEqual(valuesPatch({ logLevel: 'debug' }, {}, [], []), { values: { logLevel: 'debug' }, suspend: true });
  assert.deepEqual(valuesPatch({}, {}, [], []), { values: null, suspend: true });
  assert.deepEqual(valuesPatch({}, { 'db.password': 'x' }, ['old.key', 'not.set'], ['old.key']), {
    values: null,
    suspend: true,
    secretValues: { 'db.password': 'x' },
    clearSecrets: ['old.key'],
  });
});

test('putting it back restores values and suspension', () => {
  assert.deepEqual(restorePatch({ values: { worker: { replicas: 2 } }, suspended: false }), {
    values: { worker: { replicas: 2 } },
    suspend: false,
  });
  assert.deepEqual(restorePatch({ values: null, suspended: true }), { values: null, suspend: true });
  assert.deepEqual(restorePatch({ values: {}, suspended: false }), { values: null, suspend: false });
});

const chart = (over: Partial<AddonChart>): AddonChart => ({
  name: 'example',
  chart: { ref: 'oci://registry.example.org/charts/example', version: '1.2.0' },
  suspended: true,
  phase: 'Planned',
  message: '',
  generation: 5,
  observedGeneration: 5,
  plan: { chart: { name: 'example', version: '1.2.0' }, valuesSchema: '', valuesErrors: null, violations: null, objects: null, workloads: null },
  components: [],
  lastAppliedChart: { ref: 'oci://registry.example.org/charts/example', version: '1.2.0' },
  values: null,
  secretKeys: [],
  registered: true,
  ...over,
});

// The plan shown is the one for this write; once someone else writes, it is
// not, and the dialog must not install or put back on their behalf.
test('a write is planning, planned, or moved on', () => {
  assert.equal(writeState(null, 5), 'planning');
  assert.equal(writeState(chart({ observedGeneration: 4 }), 5), 'planning');
  assert.equal(writeState(chart({ plan: null }), 5), 'planning');
  assert.equal(writeState(chart({}), 5), 'planned');
  assert.equal(writeState(chart({ generation: 6, observedGeneration: 6 }), 5), 'moved');
});

test('an installed addon with changes waiting says so', () => {
  const installed = withAddonDefaults({
    key: 'example',
    chart: { ref: 'oci://registry.example.org/charts/example', version: '1.2.0', lastApplied: { ref: 'oci://registry.example.org/charts/example', version: '1.2.0' } },
    suspended: true,
  });
  assert.equal(changesPlanned(installed), true);
  assert.equal(changesPlanned({ ...installed, suspended: false }), false);
  assert.equal(changesPlanned({ ...installed, chart: { ...installed.chart!, lastApplied: null } }), false); // planned, never installed
});

// ─── 19.C2: what an addon adds to the apps, and its approval ─────────────────

// As portal-api answers them: where each goes and what the addon is handed
// for it in chapter 19's words (server/internal/api/approval.go).
const find: AppContribution = {
  key: 'find', slot: 'search.group', where: 'a group in search', title: 'not in the library',
  handed: ['the words people type in search', 'who the person is'], waits: false,
};
const asked: AppContribution = {
  key: 'asked', slot: 'title.section', where: "a section on a title's page", title: 'who asked',
  handed: ['the title a person has open', 'who the person is'], role: 'admin', waits: true,
};
const title: AppContribution = {
  key: 'title', slot: 'detail', where: 'a page for one thing', title: '', handed: ['who the person is'], waits: false,
};

test('19.C2: the check lists each contribution with where it goes, its title and what it is handed, in the Words', () => {
  assert.equal(ADDS_TO_THE_APPS, 'adds to the apps');
  assert.equal(WAITS_FOR_APPROVAL, 'waits for your approval');
  assert.equal(ADMINS_ONLY, 'admins only');
  assert.deepEqual(addsToTheApps({ adds: [find, asked, title] }).map(contributionLine), [
    { where: 'a group in search', title: 'not in the library', handed: 'the words people type in search \u00b7 who the person is', only: '' },
    { where: "a section on a title's page", title: 'who asked', handed: 'the title a person has open \u00b7 who the person is', only: 'admins only' },
    { where: 'a page for one thing', title: '', handed: 'who the person is', only: '' },
  ]);
  // A portal-api older than approval lists nothing.
  assert.deepEqual(addsToTheApps({}), []);
  assert.deepEqual(addsToTheApps(null), []);
});

test('19.C2: confirming the check approves what it listed, naming the manifest it read, and an install without a check approves nothing', () => {
  const hash = 'a'.repeat(64);
  assert.deepEqual(approval({ adds: [find, title], manifestSha256: hash }), { approveContributions: true, manifestSha256: hash });
  assert.deepEqual(approval({ adds: [] }), {});
  assert.deepEqual(approval({}), {});
  assert.deepEqual(approval(null), {});
});

test('19.C2: after an install or a refresh, the list says which contributions wait for approval', () => {
  assert.deepEqual(waiting({ adds: [find, asked, title] }).map((c) => c.key), ['asked']);
  assert.deepEqual(waiting({}), []);
});

test('19.C2: confirming the check installs from the address and into the space it was made with, approving what it listed', () => {
  const hash = 'b'.repeat(64);
  const check = { adds: [find, asked], manifestSha256: hash, previousAddress: '' };
  assert.deepEqual(checkedInstall({ proxyUrl: 'http://example', space: 'tools' }, check), {
    proxyUrl: 'http://example', space: 'tools', approveContributions: true, manifestSha256: hash,
  });
  // A move the check named is the admin's to confirm there; a check that
  // listed nothing approves nothing.
  assert.deepEqual(checkedInstall({ proxyUrl: 'http://example-next', space: '' }, { adds: [], previousAddress: 'http://example' }), {
    proxyUrl: 'http://example-next', replaceAddress: true,
  });
});

// ─── 19.C3: a switch for each contribution ───────────────────────────────────

// As settings, addons lists an installed addon's (server/internal/api/switches.go).
const listed: AddonContribution = { ...find, addon: 'requests', on: true };
const waitsListed: AddonContribution = { ...asked, addon: 'requests', on: false, waitingSha256: 'd'.repeat(64) };

test('19.C3: an installed addon lists each contribution with its switch, and approve while it waits, in the Words', () => {
  assert.equal(APPROVE, 'approve');
  assert.deepEqual(contributionControls(waitsListed), {
    waits: 'waits for your approval', approve: 'approve', on: false, label: 'who asked',
  });
  assert.deepEqual(contributionControls(listed), { waits: '', approve: '', on: true, label: 'not in the library' });
  // A page for one thing has no title: its switch is named by where it goes.
  assert.equal(contributionControls({ ...title, addon: 'requests', on: true }).label, 'a page for one thing');
  // A portal-api older than the switches lists none.
  assert.deepEqual(withAddonDefaults({ key: 'example' }).contributions, []);
});

test('19.C3: a switch changes that contribution alone, and approve names the manifest and what waited, as the list showed them', () => {
  const hash = 'c'.repeat(64);
  const off = switchCall(listed, false);
  assert.equal(off.path, '/addons/requests/contributions/find');
  assert.equal(off.init.method, 'PATCH');
  assert.deepEqual(JSON.parse(String(off.init.body)), { on: false });
  assert.deepEqual(JSON.parse(String(switchCall(listed, true).init.body)), { on: true });
  const approve = approveCall({ key: 'requests', manifestSha256: hash }, waitsListed);
  assert.equal(approve.path, '/addons/requests/contributions/approve');
  assert.equal(approve.init.method, 'POST');
  // ...and the fingerprint of what of that contribution waited, as its row showed it.
  assert.deepEqual(JSON.parse(String(approve.init.body)), { manifestSha256: hash, waitingSha256: 'd'.repeat(64), key: 'asked' });
  // A key is one segment of the address.
  assert.equal(switchCall({ addon: 'a b', key: 'find' }, true).path, '/addons/a%20b/contributions/find');
});

test('19.C3: an addon\'s row, collapsed, says "waits for your approval" while any of its contributions waits', () => {
  assert.equal(rowWaits({ contributions: [listed, waitsListed] }), 'waits for your approval');
  assert.equal(rowWaits({ contributions: [listed, { ...waitsListed, waits: false }] }), '');
  assert.equal(rowWaits({ contributions: [] }), '');
  // A portal-api older than the switches lists no contributions: nothing waits.
  assert.equal(rowWaits(withAddonDefaults({ key: 'example' })), '');
});
