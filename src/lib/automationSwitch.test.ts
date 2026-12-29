// R.C38: what was asked of the switch and what came of it.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { List } from './automations.ts';
import { NOT_SWITCHED, failed, switched, type Happened, type Switching } from './automationSwitch.ts';

const list = (enabled: boolean): List => ({ enabled, automations: [], leftOut: [] });
const after = (...all: Happened[]) => all.reduce(switched, NOT_SWITCHED);
const press = (to: boolean, order: number): Happened => ({ type: 'pressed', to, at: 1000, order });
const read = (enabled: boolean, order: number): Happened => ({ type: 'read', list: list(enabled), order });
const answered: Happened = { type: 'answered' };
const limit: Happened = { type: 'limit' };
const left: Happened = { type: 'left' };
const said = { message: 'no' };
const asked = (state: Switching) => state.asked?.to ?? null;

test('pressed: it stands where it was put until a list asked for since agrees', () => {
  assert.equal(asked(after(press(true, 2))), true);
  assert.equal(asked(after(press(true, 2), answered, read(false, 3))), true);
  assert.equal(asked(after(press(true, 2), answered, read(true, 3))), null);
});

test('a list asked for before the press does not agree, whenever it comes', () => {
  assert.equal(asked(after(press(true, 2), answered, read(true, 1))), true);
});

test('nothing agrees while the press is still being sent, and no second press is taken', () => {
  assert.equal(asked(after(press(true, 2), read(true, 3))), true);
  const sending = after(press(true, 2));
  assert.equal(switched(sending, press(false, 4)), sending);
});

test('a refusal puts it back, and says so once: to the page open, or the next one opened', () => {
  const state = after(press(true, 2), { type: 'refused', said });
  assert.equal(state.asked, null);
  assert.equal(state.refused, said);
  assert.equal(state.sending, false);
  assert.equal(switched(state, left).refused, null);
  // Refused while no page is open: it waits for one.
  assert.equal(after(press(true, 2), left, { type: 'refused', said }).refused, said);
});

test('refused, it goes back to what was pressed before and was not agreed to yet', () => {
  assert.equal(asked(after(press(true, 2), answered, press(false, 3), { type: 'refused', said })), true);
});

test('without an answer it may have been written: it stays, and the reads say', () => {
  const state = after(press(true, 2), { type: 'unanswered' });
  assert.equal(asked(state), true);
  assert.equal(state.sending, false);
  assert.equal(state.refused, null);
  assert.equal(asked(switched(state, read(true, 3))), null);
});

test('what a failed press came to: no answer is no refusal', () => {
  assert.equal(failed(new TypeError('Failed to fetch')).type, 'unanswered');
  assert.equal(failed(Object.assign(new Error('bad gateway'), { status: 502 })).type, 'unanswered');
  const refusal = failed(Object.assign(new Error(JSON.stringify({ error: 'write-forbidden', values: {} })), { status: 503 }));
  assert.equal(refusal.type, 'refused');
  assert.equal(refusal.type === 'refused' && refusal.said.message, 'automations: failed');
});

test('the limit: what was pressed stands until the next list, which then is shown under the banner', () => {
  const over = after(press(true, 2), answered, limit);
  assert.equal(over.late, true);
  assert.equal(asked(over), true);
  const answer = switched(over, read(false, 3));
  assert.equal(asked(answer), null);
  assert.equal(answer.late, true);
  assert.equal(switched(answer, press(true, 4)).late, false);
  assert.equal(switched(answer, left).late, false);
});

test('a list that agrees after the limit takes the banner with it', () => {
  const over = after(press(true, 2), answered, limit);
  assert.equal(switched(over, read(true, 1)).late, true);
  const answer = switched(over, read(true, 3));
  assert.equal(asked(answer), null);
  assert.equal(answer.late, false);
});

test('left after the limit, what was pressed is let go; left before it, it is not', () => {
  assert.equal(after(press(true, 2), answered, limit, left).asked, null);
  assert.equal(asked(after(press(true, 2), answered, left)), true);
  assert.equal(after(limit).late, false);
});
