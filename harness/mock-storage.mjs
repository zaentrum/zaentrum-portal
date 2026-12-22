// The storage page's routes (server/internal/api/storage.go), as ?storage=
// plays them:
//
//   (none)     volumes on two disks, the library, the databases, 61 titles
//   partial    the same, with files the catalog holds no size of
//   full       the disk above the threshold
//   failed     the last measuring failed, and the figures before it stay
//   unmeasured nothing measured yet
//   nocatalog  the catalog does not answer
//   empty      no title yet
//   external   databases that run outside the platform
//   unmanaged  a platform the operator does not run
//   down       portal-api does not answer
//   refused    a measuring is refused
//   slow       a measuring is never answered
//
// A measuring is answered by the second read after it was asked for.

const storageMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-storage=([a-z-]*)/)?.[1] ?? '';

const GB = 1e9;
const ago = (ms) => new Date(Date.now() - ms).toISOString();

const disk = (volume, names, claims, size, free, request, measured, filesystem) => ({
  volume, names, claims, requestBytes: request, sizeBytes: size, freeBytes: free, filesystem,
  measuredAt: size === null ? null : ago(5 * 60_000), listedBytes: size ?? request, measured,
});

const volumesOf = (mode) => {
  if (mode === 'unmeasured') {
    return [
      disk('library', ['media'], ['media'], null, null, 2000 * GB, 'not measured', ''),
      disk('databases', ['postgres-data'], ['postgres-data'], null, null, 20 * GB, 'not measured', ''),
      disk('backups', ['backups'], ['backups'], null, null, 50 * GB, 'not measured', ''),
      disk('event broker', ['kafka'], ['data-kafka-0'], null, null, 10 * GB, 'not measured', ''),
    ];
  }
  const free = mode === 'full' ? 96 * GB : 612.4 * GB;
  return [
    disk('one disk: library, databases, backups', ['media', 'postgres-data', 'backups'], ['media', 'postgres-data', 'backups'],
      1998 * GB, free, null, '5 minutes ago', 'node-1/a1'),
    disk('event broker', ['kafka'], ['data-kafka-0'], 10 * GB, 8.2 * GB, 10 * GB, '2 hours ago', 'node-2/b2'),
  ];
};

const DATABASES = [
  { name: 'katalog', label: 'catalog', bytes: 412_000_000 },
  { name: 'chino', label: 'apps', bytes: 96_000_000 },
  { name: 'keycloak', label: 'identity', bytes: 58_000_000 },
  { name: 'portal', label: 'portal', bytes: 12_000_000 },
];

const TOTAL_TITLES = 61;

// The titles by what they take, the largest first. Their names are made up.
const titles = (mode, limit, offset) =>
  Array.from({ length: TOTAL_TITLES }, (_, i) => {
    const series = i % 3 === 1;
    const packageBytes = (TOTAL_TITLES - i) * 0.61 * GB;
    const originalBytes = (TOTAL_TITLES - i) * 0.93 * GB;
    return {
      id: `title-${i + 1}`,
      title: i === 2 ? 'A very long title of a made-up film, long enough to wrap on a phone: Part Two' : `${series ? 'Show' : 'Film'} ${i + 1}`,
      type: series ? 'series' : 'movie',
      year: 2001 + (i % 20),
      packageBytes, originalBytes, totalBytes: packageBytes + originalBytes,
      unsized: mode === 'partial' && i === 0 ? 3 : 0,
    };
  }).slice(offset, offset + limit);

// What was asked for, and how often it was read since.
let asked = { request: 'look-1', reads: 2 };
let requests = 1;

const storageDoc = (mode, query) => {
  const unmanaged = mode === 'unmanaged';
  const offset = Number(query.get('offset') || 0);
  const limit = Number(query.get('limit') || 50);
  const without = query.get('library') === 'no';
  if (without && mode !== 'slow') asked.reads++;
  const answered = asked.reads >= 2;
  const doc = {
    available: !unmanaged,
    ...(unmanaged ? { reason: 'no-operator' } : {}),
    volumes: unmanaged ? [] : volumesOf(mode),
    databases: unmanaged || mode === 'external' || mode === 'unmeasured' ? [] : DATABASES,
    request: answered ? asked.request : '',
    measuringError:
      mode === 'failed' ? 'zaentrum-storage-1 failed: no node could run it; the figures of 2026-12-22T08:00:00Z stay' : '',
    volumeFullPercent: 90,
    library: null,
    largest: [],
    otherBytes: null,
  };
  if (without) return doc;
  if (mode === 'nocatalog') return { ...doc, libraryError: "The catalog did not answer, so the library's figures are missing." };
  doc.largest = mode === 'empty' ? [] : titles(mode, limit, offset);
  if (offset > 0) return doc;
  const sums =
    mode === 'empty'
      ? { packagesBytes: 0, originalsBytes: 0, extrasBytes: 0, titles: 0, unsized: 0 }
      : { packagesBytes: 412.6 * GB, originalsBytes: 603 * GB, extrasBytes: 8.4 * GB, titles: TOTAL_TITLES, unsized: mode === 'partial' ? 17 : 0 };
  doc.library = sums;
  if (!unmanaged && mode !== 'unmeasured') {
    const used = doc.volumes[0].sizeBytes - doc.volumes[0].freeBytes;
    doc.otherBytes = Math.max(used - sums.packagesBytes - sums.originalsBytes - sums.extrasBytes - 2 * GB, 0);
  }
  return doc;
};

export function serveStorage(req, res, pathname, searchParams) {
  if (pathname !== '/api/portal/storage' && pathname !== '/api/portal/storage/measure') return false;
  const mode = storageMode(req);
  const json = (status, body) => {
    res.writeHead(status, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(body));
  };
  if (mode === 'down') {
    json(502, { error: 'platform_call_failed', message: 'The call to the cluster failed.', detail: 'the harness plays it' });
    return true;
  }
  if (pathname === '/api/portal/storage/measure') {
    if (req.method !== 'POST') return false;
    if (mode === 'refused') {
      json(503, { error: 'storage_write_forbidden', message: 'The portal is not allowed to have the volumes measured. Update the operator, which gives the portal that right.', detail: 'zaentrums is forbidden' });
      return true;
    }
    asked = { request: `look-${++requests}`, reads: 0 };
    json(202, { request: asked.request });
    return true;
  }
  json(200, storageDoc(mode, searchParams));
  return true;
}
