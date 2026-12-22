// node --test (type stripping, Node >= 22.18): the storage page's reading of
// what portal-api answers (R.C21, spec/portal/operations.md, section Storage).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  PAGE,
  fullness,
  hasMore,
  libraryRows,
  moreTitles,
  partialOf,
  percentOf,
  sizeText,
  titleHref,
  volumeRows,
  type Disk,
  type StorageDoc,
  type Title,
} from './storage.ts';

const disk = (volume: string, names: string[], size: number | null, free: number | null, more: Partial<Disk> = {}): Disk => ({
  volume, names, claims: names, requestBytes: null, sizeBytes: size, freeBytes: free, filesystem: '',
  measuredAt: size === null ? null : '2026-11-20T11:55:00Z', listedBytes: size, measured: size === null ? 'not measured' : '5 minutes ago', ...more,
});

const doc = (more: Partial<StorageDoc> = {}): StorageDoc => ({
  available: true,
  volumes: [disk('one disk: library, databases', ['media', 'postgres-data'], 2000e9, 800e9)],
  databases: [],
  request: '',
  measuringError: '',
  volumeFullPercent: 90,
  library: { packagesBytes: 300e9, originalsBytes: 600e9, extrasBytes: 2.5e9, titles: 61, unsized: 0 },
  largest: [],
  otherBytes: 100e9,
  ...more,
});

test('R.C21 sizes are decimal: MB below 1 GB, GB with one decimal and no trailing zero, TB from 1,000 GB', () => {
  const said = [0, 58e6, 999.4e6, 999.6e6, 1.25e9, 612.4e9, 999.94e9, 999.96e9, 2000e9].map(sizeText);
  assert.deepEqual(said, ['0 MB', '58 MB', '999 MB', '1 GB', '1.3 GB', '612.4 GB', '999.9 GB', '1 TB', '2 TB']);
});

test('R.C21 a share is rounded down, so none reads as a threshold it has not reached', () => {
  assert.equal(percentOf(899, 1000), 89);
  assert.equal(percentOf(0, 1000), 0);
  assert.equal(percentOf(1, 0), null);
  assert.equal(percentOf(1, null), null);
});

test('R.C21 a share never reads above 100 %', () => {
  // More recorded than the disk has used: sizes of files that take less room, or on another disk.
  assert.equal(percentOf(1500, 1000), 100);
  const rows = libraryRows(doc({ library: { packagesBytes: 3000e9, originalsBytes: 600e9, extrasBytes: 0, titles: 61, unsized: 0 } }));
  assert.equal(rows[0].share, '100 %');
});

test('R.C21 a disk is critical at the platform’s threshold and a warning from 10 points below it', () => {
  assert.deepEqual([790, 800, 899, 900, 1000].map((used) => fullness(used, 1000, 90)), ['neutral', 'warning', 'warning', 'error', 'error']);
  assert.equal(fullness(699, 1000, 80), 'neutral');
  assert.equal(fullness(800, 1000, 80), 'error');
});

test('R.C21 a row of volumes says what was measured, and of a volume not measured its claim’s size alone', () => {
  const rows = volumeRows(doc({ volumes: [
    disk('one disk: library, databases', ['media', 'postgres-data'], 2000e9, 100e9),
    disk('event broker', ['kafka'], null, null, { listedBytes: 10e9, requestBytes: 10e9 }),
  ] }));
  assert.deepEqual(rows.map((r) => [r.volume, r.size, r.used, r.free, r.measured]), [
    ['one disk: library, databases', '2 TB', { size: '1.9 TB', share: '95 %', state: 'error' }, '100 GB', '5 minutes ago'],
    ['event broker', '10 GB', null, '', 'not measured'],
  ]);
});

test('R.C21 the library’s four rows have their share of what is used on its disk', () => {
  const rows = libraryRows(doc());
  assert.deepEqual(rows.map((r) => [r.name, r.size, r.share]), [
    ['packages', '300 GB', '25 %'],
    ['originals kept', '600 GB', '50 %'],
    ['extras', '2.5 GB', '0 %'],
    ['everything else', '100 GB', '8 %'],
  ]);
  assert.equal(rows[3].about, 'Arrivals, the trash, packages being replaced, the records and their images, and whatever else is on this disk.');
});

test('R.C21 with the disk not measured everything else is not known, and there are no shares', () => {
  const rows = libraryRows(doc({ volumes: [disk('library', ['media'], null, null)], otherBytes: null }));
  assert.deepEqual(rows.map((r) => [r.size, r.share]), [['300 GB', ''], ['600 GB', ''], ['2.5 GB', ''], ['not measured', '']]);
});

test('R.C21 without the operator there is no disk, and no row of everything else', () => {
  const rows = libraryRows(doc({ available: false, volumes: [], otherBytes: null }));
  assert.deepEqual(rows.map((r) => r.name), ['packages', 'originals kept', 'extras']);
  assert.deepEqual(libraryRows(doc({ library: null })), []);
});

test('R.C21 sums of a catalog with files without their size are partial, and say how many', () => {
  assert.deepEqual(partialOf(doc()), []);
  assert.deepEqual(partialOf(doc({ library: { ...doc().library!, unsized: 17 } })), [['sums', 'partial'], ['without a size', '17']]);
});

const title = (id: string): Title => ({ id, title: id, type: 'movie', year: null, packageBytes: 1, originalBytes: 1, totalBytes: 2, unsized: 0 });

test('R.C21 show more adds a page, a title that moved to it once, and ends with the last', () => {
  assert.deepEqual(moreTitles([title('a'), title('b')], [title('b'), title('c')]).map((t) => t.id), ['a', 'b', 'c']);
  assert.equal(PAGE, 50);
  assert.equal(hasMore(50, 50, 61), true);
  assert.equal(hasMore(61, 11, 61), false);
  assert.equal(hasMore(50, 50, 50), false);
  assert.equal(hasMore(0, 0, 0), false);
});

test('R.C21 a title leads to its page in the catalog console', () => {
  assert.equal(titleHref('a b/1'), '/katalog/item/a%20b%2F1');
});
