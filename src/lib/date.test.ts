// Which texts are a time to be drawn as a date, and where a notice step's
// values hold one.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { toldParts } from './automationRuns.ts';
import { isTime } from './date.ts';

const of = (text: string, cut = false) => ({ text, size: text.length, cut });

test('R.C38 a time is a whole text in RFC 3339 with its zone, of a day there is', () => {
  for (const is of ['2026-12-30T14:45:03Z', '2026-12-30T14:45:03.123456Z', '2026-12-30T14:45:03+01:00', '2028-02-29T00:00:00-03:30']) assert.ok(isTime(is), is);
  for (const not of ['2026-12-30', '2026-12-30T14:45:03', '2026-12-30 14:45:03Z', '2026-12-30T14:45Z', 'at 2026-12-30T14:45:03Z', '2026-12-30T14:45:03Z\n', '2026-02-29T00:00:00Z', '2026-13-01T00:00:00Z', '1767105903'])
    assert.ok(!isTime(not), not);
});

test('R.C38 the times of what a notice step shows stand apart, each entry of a list by itself', () => {
  const at = '2026-12-30T14:45:03Z';
  assert.deepEqual(toldParts(of(`{"a":"${at}","b":["${at}",2,"x"],"c":"2026-12-30","d":[1]}`)), [
    'a: ', { at },
    '\nb: [', '"', { at }, '"', ',2', ',"x"', ']',
    '\nc: 2026-12-30',
    '\nd: [1]',
  ]);
  // A text that is cut stands as it came.
  assert.deepEqual(toldParts(of(`{"a":"${at}`, true)), [`{"a":"${at}`]);
});
