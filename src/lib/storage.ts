// The storage page (R.C21, spec/portal/operations.md, section Storage): what
// GET /api/portal/storage answers, its words, and how the page reads it. Pure,
// so npm test runs it under node.

// ─── the document (mirrors server/internal/api/storage.go) ──────────────────

export interface Disk {
  volume: string;
  names: string[];
  claims: string[];
  requestBytes: number | null;
  sizeBytes: number | null;
  freeBytes: number | null;
  filesystem: string;
  measuredAt: string | null;
  // The size to list: the filesystem's, else what the claim asks for.
  listedBytes: number | null;
  measured: string;
}

export interface Database {
  name: string;
  // What it is called: catalog, apps, identity or portal.
  label: string;
  bytes: number;
}

export interface Library {
  packagesBytes: number;
  originalsBytes: number;
  extrasBytes: number;
  titles: number;
  unsized: number;
}

export interface Title {
  id: string;
  title: string;
  type: string; // movie | series
  year: number | null;
  packageBytes: number;
  originalBytes: number;
  totalBytes: number;
  unsized: number;
}

export interface StorageDoc {
  available: boolean;
  reason?: string;
  volumes: Disk[];
  databases: Database[];
  request: string;
  measuringError: string;
  volumeFullPercent: number;
  library: Library | null;
  largest: Title[];
  otherBytes: number | null;
  libraryError?: string;
}

// ─── the words, as the chapter's Words section has them ─────────────────────

export const storageWords = {
  title: 'storage',
  volumes: 'volumes',
  library: 'library',
  databases: 'databases',
  largest: 'largest titles',
  column: {
    volume: 'volume',
    size: 'size',
    used: 'used',
    free: 'free',
    measured: 'measured',
    share: 'share',
    database: 'database',
    title: 'title',
    kind: 'kind',
    package: 'package',
    original: 'original',
    total: 'total',
  },
  notMeasured: 'not measured',
  measure: 'measure now',
  critical: 'critical',
  packages: 'packages',
  originals: 'originals kept',
  extras: 'extras',
  other: 'everything else',
  otherIs: 'Arrivals, the trash, packages being replaced, the records and their images, and whatever else is on this disk.',
  sums: 'sums',
  partial: 'partial',
  unsized: 'without a size',
  kind: { movie: 'movie', series: 'show' } as Record<string, string>,
  more: 'show more',
  measuringFailed: 'The volumes could not be measured.',
  noTitles: 'no titles yet',
  scan: 'Scan the library to add some.',
  notRun: 'This platform is not run by the operator, so its volumes cannot be measured from here.',
  couldntLoad: "couldn't load storage",
  tryAgain: 'try again',
} as const;

// ─── sizes and shares ───────────────────────────────────────────────────────

const oneDecimal = (n: number) => String(Math.round(n * 10) / 10);

// sizeText is a size as the chapter writes it: decimal, in MB below 1 GB, in GB
// with one decimal and no trailing zero, in TB from 1,000 GB.
export function sizeText(bytes: number): string {
  if (Math.round(bytes / 1e6) < 1000) return `${Math.round(bytes / 1e6)} MB`;
  if (Math.round(bytes / 1e8) / 10 < 1000) return `${oneDecimal(bytes / 1e9)} GB`;
  return `${oneDecimal(bytes / 1e12)} TB`;
}

const sizeOr = (bytes: number | null | undefined, otherwise: string) => (bytes === null || bytes === undefined ? otherwise : sizeText(bytes));

// percentOf is part of whole in whole percent, rounded down, so that a share
// never reads as a threshold it has not reached, and 100 at most: what is
// recorded may be more than the disk has used. null without a whole.
export function percentOf(part: number, whole: number | null): number | null {
  return whole === null || whole <= 0 ? null : Math.min(100, Math.floor((part * 100) / whole));
}

// usedOf is what is used of a disk, its size less what is free; null where it
// was not measured.
export function usedOf(d: Disk): number | null {
  return d.sizeBytes === null || d.freeBytes === null ? null : Math.max(d.sizeBytes - d.freeBytes, 0);
}

export type Fullness = 'error' | 'warning' | 'neutral';

// fullness is how full a disk is: critical at or above the platform's
// threshold, warning from 10 points below it.
export function fullness(used: number, size: number, full: number): Fullness {
  if (used * 100 >= full * size) return 'error';
  return used * 100 >= (full - 10) * size ? 'warning' : 'neutral';
}

// ─── the volumes ────────────────────────────────────────────────────────────

export interface VolumeRow {
  key: string;
  volume: string;
  size: string;
  // What is used and its share; null where the disk was not measured.
  used: { size: string; share: string; state: Fullness } | null;
  free: string;
  measured: string;
}

export function volumeRows(doc: StorageDoc): VolumeRow[] {
  return doc.volumes.map((d) => {
    const used = usedOf(d);
    const share = used === null ? null : percentOf(used, d.sizeBytes);
    return {
      key: d.claims.join('+') || d.volume,
      volume: d.volume,
      size: sizeOr(d.listedBytes, ''),
      used:
        used === null || share === null
          ? null
          : { size: sizeText(used), share: `${share} %`, state: fullness(used, d.sizeBytes as number, doc.volumeFullPercent) },
      free: sizeOr(d.freeBytes, ''),
      measured: d.measured,
    };
  });
}

// ─── the library and the databases ──────────────────────────────────────────

export interface LibraryRow {
  key: 'packages' | 'originals' | 'extras' | 'other';
  name: string;
  size: string;
  // The share of what is used on the library's disk, '' where that isn't known.
  share: string;
  about?: string;
}

// libraryRows are the four rows. Without the operator there is no disk to say
// what else is on, and the fourth is left out.
export function libraryRows(doc: StorageDoc): LibraryRow[] {
  const lib = doc.library;
  if (!lib) return [];
  const disk = doc.volumes.find((d) => d.names.includes('media'));
  const used = disk ? usedOf(disk) : null;
  const row = (key: LibraryRow['key'], name: string, bytes: number | null): LibraryRow => {
    const share = bytes === null ? null : percentOf(bytes, used);
    return { key, name, size: sizeOr(bytes, storageWords.notMeasured), share: share === null ? '' : `${share} %` };
  };
  const rows = [
    row('packages', storageWords.packages, lib.packagesBytes),
    row('originals', storageWords.originals, lib.originalsBytes),
    row('extras', storageWords.extras, lib.extrasBytes),
  ];
  if (doc.available) rows.push({ ...row('other', storageWords.other, doc.otherBytes), about: storageWords.otherIs });
  return rows;
}

// partialOf is what stands under the four rows where the catalog holds files
// without their size: the sums are partial then.
export function partialOf(doc: StorageDoc): [string, string][] {
  const unsized = doc.library?.unsized ?? 0;
  return unsized > 0
    ? [
        [storageWords.sums, storageWords.partial],
        [storageWords.unsized, String(unsized)],
      ]
    : [];
}

// ─── the largest titles ─────────────────────────────────────────────────────

// How many titles a page of the largest has.
export const PAGE = 50;

export const kindWord = (type: string) => storageWords.kind[type] ?? type;

// titleHref is the title's page in the catalog console, an app of its own.
export const titleHref = (id: string) => `/katalog/item/${encodeURIComponent(id)}`;

// moreTitles adds a further page to the titles shown. One that moved to a
// later page since it was read is not shown twice.
export function moreTitles(shown: Title[], next: Title[]): Title[] {
  const has = new Set(shown.map((t) => t.id));
  return [...shown, ...next.filter((t) => !has.has(t.id))];
}

// hasMore says whether show more may answer titles: the last page read was
// full, and the catalog holds more than are shown.
export function hasMore(shown: number, lastPage: number, titles: number): boolean {
  return lastPage >= PAGE && shown < titles;
}

// keptLibrary is a read as the page shows it after what it had: one of which
// the catalog's part alone failed keeps the library's figures, under
// libraryError.
export function keptLibrary(before: StorageDoc | null, next: StorageDoc): StorageDoc {
  return next.libraryError && before?.library ? { ...next, library: before.library, otherBytes: before.otherBytes } : next;
}

// ─── a measuring asked for ──────────────────────────────────────────────────

// How often the page asks while it waits for a measuring, and for how long.
export const MEASURE_POLL_MS = 3000;
export const MEASURE_MS = 120_000;
