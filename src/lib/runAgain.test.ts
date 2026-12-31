// What a run again shows and when its button is on (R.C50).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { STATE_STATUS, stateWord } from './automationRuns.ts';
import {
  againPath,
  callGroups,
  choiceKey,
  clearedGroups,
  currentOf,
  defaultVersion,
  lookPath,
  mayPress,
  missingGroups,
  needsTick,
  offOf,
  ownSteps,
  itemsOfPath,
  offerOf,
  pressBody,
  stepOfPath,
  takenOf,
  type Look,
  type Repeated,
} from './runAgain.ts';

const call = (path: string, result: string, facts: Partial<Repeated> = {}): Repeated => ({ run: 'r1', automation: 'own.night', path, command: 'catalog hold', at: '2026-03-01T09:00:05Z', result, ...facts });
const look = (repeated: Repeated[], told = 'digest'): Look => ({ run: 'r1', automation: 'own.night', version: 2, step: 'hold', path: 'hold:1', steps: ['find', 'hold'], repeated, missing: [], told });
const refused = (status: number, code: string, values: Record<string, unknown> = {}) => Object.assign(new Error(JSON.stringify({ error: code, values })), { status });

test('a look asks for what is chosen: the step only once one is picked', () => {
  assert.equal(againPath('r 1'), '/automation-runs/r%201/again');
  assert.equal(lookPath('r1', { step: null, version: 'its-own' }), '/automation-runs/r1/again?version=its-own');
  assert.equal(lookPath('r1', { step: 'queue', version: 'now' }), '/automation-runs/r1/again?version=now&step=queue');
  assert.notEqual(choiceKey({ step: null, version: 'now' }), choiceKey({ step: null, version: 'its-own' }));
  assert.notEqual(choiceKey({ step: null, version: 'now' }), choiceKey({ step: 'hold', version: 'now' }));
});

test('a call without an end needs the tick, a done one does not', () => {
  assert.equal(needsTick(look([])), false);
  assert.equal(needsTick(look([call('hold:1', 'done')])), false);
  assert.equal(needsTick(look([call('hold:1', 'done'), call('queue:1', 'unknown')])), true);
  assert.equal(needsTick(look([call('hold:1', 'unknown', { cleared: true })])), true);
});

test('the press names what was told, and says yes to the calls it showed', () => {
  assert.deepEqual(pressBody({ step: null, version: 'now' }, look([], 'a')), { version: 'now', unknown: false, told: 'a' });
  assert.deepEqual(pressBody({ step: 'find', version: 'its-own' }, look([call('hold:1', 'done')], 'b')), { step: 'find', version: 'its-own', unknown: true, told: 'b' });
});

test('the press is on only with the answer to what is chosen, ticked where it has to be', () => {
  const base = { look: look([]), ticked: false, sending: false, taken: false };
  assert.equal(mayPress(base), true);
  assert.equal(mayPress({ ...base, look: undefined }), false);
  assert.equal(mayPress({ ...base, sending: true }), false);
  assert.equal(mayPress({ ...base, taken: true }), false);
  const unknown = look([call('hold:1', 'unknown')]);
  assert.equal(mayPress({ ...base, look: unknown }), false);
  assert.equal(mayPress({ ...base, look: unknown, ticked: true }), true);
  // A missing value stops nothing.
  assert.equal(mayPress({ ...base, look: { ...look([]), missing: [{ run: 'r1', automation: 'own.night', step: 'hold', value: 'label' }] } }), true);
});

test('the version that runs now is set where it differs', () => {
  assert.equal(currentOf({ version: 3, state: 'on' }), 3);
  assert.equal(currentOf({ version: 3, state: 'paused' }), 3);
  assert.equal(currentOf({ version: 3, state: 'waiting' }), null);
  assert.equal(currentOf({ version: 3, state: 'removed' }), null);
  assert.equal(currentOf(null), null);
  assert.equal(defaultVersion(1, 3), 'now');
  assert.equal(defaultVersion(3, 3), 'its-own');
  assert.equal(defaultVersion(3, null), 'its-own');
});

test('the calls stand in groups by step, those without an end first', () => {
  assert.equal(stepOfPath('hold:1'), 'hold');
  assert.equal(stepOfPath('each:1[3]/queue:1'), 'queue');
  assert.equal(stepOfPath('side:2#1/note:4'), 'note');
  assert.deepEqual(itemsOfPath('each:1[17]/inner:1[4]/find:2'), [17, 4]);
  assert.deepEqual(itemsOfPath('side:1/note:1'), []);
  const groups = callGroups([
    call('each:1[1]/queue:1', 'done'),
    call('hold:1', 'done'),
    call('each:1[2]/queue:1', 'unknown'),
    call('each:1[3]/queue:1', 'done'),
    // The same id in another automation is another step.
    call('hold:1', 'unknown', { automation: 'own.copy' }),
    call('flow:1', 'unknown', { cleared: true }),
  ]);
  assert.deepEqual(
    groups.map((g) => [g.automation, g.step, g.calls.map((c) => `${c.path} ${c.result}`)]),
    [
      ['own.night', 'queue', ['each:1[2]/queue:1 unknown', 'each:1[1]/queue:1 done', 'each:1[3]/queue:1 done']],
      ['own.night', 'hold', ['hold:1 done']],
      ['own.copy', 'hold', ['hold:1 unknown']],
    ],
  );
});

test('cleared logs and missing values stand in groups by step too', () => {
  const lost = (path: string, automation = 'own.copy') => call(path, 'unknown', { automation, cleared: true, command: undefined });
  assert.deepEqual(
    clearedGroups([lost('each:1[1]/hold:1'), call('hold:1', 'done'), lost('queue:1'), lost('each:1[2]/hold:1'), lost('hold:1', 'own.other')]).map((g) => [g.automation, g.step, g.runs.map((r) => r.path)]),
    [
      ['own.copy', 'hold', ['each:1[1]/hold:1', 'each:1[2]/hold:1']],
      ['own.copy', 'queue', ['queue:1']],
      ['own.other', 'hold', ['hold:1']],
    ],
  );
  const lacks = (run: string, step: string, value: string, automation = 'own.night') => ({ run, automation, step, value });
  assert.deepEqual(
    missingGroups([lacks('a', 'hold', 'batch'), lacks('b', 'note', 'item', 'own.copy'), lacks('c', 'hold', 'label'), lacks('d', 'note', 'item', 'own.copy')]).map((g) => [g.automation, g.step, g.values.map((v) => v.value)]),
    [
      ['own.night', 'hold', ['batch', 'label']],
      ['own.copy', 'note', ['item', 'item']],
    ],
  );
});

test('where no look says the steps: those of the run’s own flow that it came to', () => {
  const flow = { steps: [{ id: 'find', kind: 'action' }, { id: 'queue', kind: 'each' }, { id: 'skipped', kind: 'action' }, { id: 'hold', kind: 'action' }, { id: 'over', kind: 'end' }] };
  const mark = (step: string, state: string, second: number) => ({ step, state, began: `2026-03-01T09:00:0${second}Z` });
  // In the order they began, the steps of the top level alone, and no end.
  const marks = [mark('hold', 'failed', 5), mark('queue', 'done', 3), mark('inside', 'done', 4), mark('find', 'done', 1), mark('over', 'done', 6)];
  assert.deepEqual(ownSteps(flow, marks), { steps: ['find', 'queue', 'hold'], step: 'hold' });
  // Failed outside its steps: the last that began.
  assert.deepEqual(ownSteps(flow, [mark('find', 'done', 1), mark('queue', 'done', 3)]), { steps: ['find', 'queue'], step: 'queue' });
  assert.equal(ownSteps(flow, []), null);
  assert.equal(ownSteps(null, marks), null);
});

test('it is not offered beside an older server or without the rights', () => {
  assert.equal(offerOf(Object.assign(new Error('404 page not found'), { status: 404 })), 'absent');
  assert.equal(offerOf(refused(403, 'forbidden')), 'absent');
  assert.deepEqual(offerOf(refused(409, 'log-gone')), { refusal: { code: 'log-gone', values: {} } });
  // No answer: the form asks again when it is opened.
  assert.deepEqual(offerOf(new TypeError('Failed to fetch')), { refusal: null });
});

test('why it is off: a newer run, the log, or the automation', () => {
  const newer = { id: 'r2', state: 'running', at: '2026-03-01T09:00:55Z' };
  const gone = { code: 'log-gone', values: {} };
  assert.deepEqual(offOf(newer, gone, 'removed'), { run: newer });
  assert.deepEqual(offOf(undefined, { code: 'run-again', values: { run: 'r2', state: 'running', at: newer.at, by: 'second' } }, 'on'), { run: newer });
  assert.deepEqual(offOf(undefined, gone, 'paused'), { log: true });
  assert.deepEqual(offOf(undefined, { code: 'paused', values: {} }, 'on'), { state: 'paused' });
  assert.deepEqual(offOf(undefined, { code: 'removed', values: {} }, undefined), { state: 'removed' });
  for (const state of ['paused', 'removed', 'waiting', 'draft'] as const) assert.deepEqual(offOf(undefined, null, state), { state });
  assert.equal(offOf(undefined, null, 'on'), null);
  assert.equal(offOf(undefined, null, undefined), null);
  // Of what is chosen alone: the form says it.
  for (const code of ['not-approved', 'no-step', 'over-limit']) assert.equal(offOf(undefined, { code, values: {} }, 'on'), null);
  assert.equal(takenOf({ code: 'run-again', values: {} }), null);
});

test('a step kept from the older run says kept', () => {
  assert.equal(stateWord('kept'), 'kept');
  assert.equal(STATE_STATUS.kept, 'neutral');
});
