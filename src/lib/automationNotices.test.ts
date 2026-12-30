import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { byTime, markTold, toldListOf } from './automationNotices.ts';

const body = JSON.parse(readFileSync(new URL('../../server/internal/api/testdata/automations/notices.json', import.meta.url), 'utf8')).body;

test('R.C38 what was told is read as the server answers it', () => {
  const list = toldListOf(body);
  assert.equal(list.unseen, 2);
  assert.deepEqual(
    list.notices.map((n) => [n.automation, n.run, n.count, n.seen]),
    [
      ['zaentrum.nightly-retry', null, 40, false],
      ['own.sweep', '0123456789abcdef0123456789abcdef', 1, false],
    ],
  );
  // The server's number counts what the answer had no room for.
  assert.equal(toldListOf({ ...body, unseen: 700 }).unseen, 700);
  assert.deepEqual(toldListOf(null), { notices: [], unseen: 0, questions: [], questionsTotal: 0 });
});

test('R.C38 marking read marks that one, or all of them', () => {
  const list = toldListOf(body);
  const read = markTold(list, list.notices[0].id);
  assert.equal(read.unseen, 1);
  assert.deepEqual(read.notices.map((n) => n.seen), [true, false]);
  assert.equal(markTold(list).unseen, 0);
  assert.ok(markTold(list).notices.every((n) => n.seen));
});

test('R.C38 the notices and what was told stand in one list by time', () => {
  const own = ['09:30', '08:30', '07:00'].map((t) => ({ createdAt: `2026-03-01T${t}:00Z` }));
  const rows = byTime(own, toldListOf(body).notices);
  assert.deepEqual(
    rows.map((r) => ('own' in r ? r.own.createdAt : r.told.at).slice(11, 16)),
    ['09:30', '08:59', '08:30', '08:00', '07:00'],
  );
});
