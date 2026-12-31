// The drafts held beyond their page (R.C46): when one is kept, when it goes,
// and when the browser is to ask before the tab is closed.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { Session } from './editing.ts';
import { HeldDrafts } from './heldDrafts.ts';

function fake() {
  const of = { unsaved: false, left: 0, stopped: false };
  const listeners = new Set<() => void>();
  const draft = {
    get unsaved() {
      return of.unsaved;
    },
    subscribe: (l: () => void) => {
      listeners.add(l);
      return () => void listeners.delete(l);
    },
    leave: () => void of.left++,
    stop: () => void (of.stopped = true),
  };
  const set = (unsaved: boolean) => {
    of.unsaved = unsaved;
    listeners.forEach((l) => l());
  };
  return { of, set, session: { draft } as unknown as Session };
}

function held() {
  const asks: boolean[] = [];
  const drafts = new HeldDrafts((unsaved) => asks.push(unsaved));
  return { drafts, asks: () => asks.at(-1) };
}

test('saved and shown nowhere, a draft goes', () => {
  const { drafts, asks } = held();
  const a = fake();
  const done = drafts.show('me', 'own.a', a.session);
  assert.equal(drafts.get('me', 'own.a'), a.session);
  done();
  assert.equal(drafts.get('me', 'own.a'), undefined);
  assert.equal(a.of.left, 1);
  assert.equal(asks(), false);
});

test('not saved, it stays after its page, the browser asks, and it goes once saved', () => {
  const { drafts, asks } = held();
  const a = fake();
  const done = drafts.show('me', 'own.a', a.session);
  a.set(true);
  assert.equal(asks(), true);
  done();
  assert.equal(drafts.get('me', 'own.a'), a.session);
  assert.equal(a.of.left, 1);
  assert.equal(asks(), true);
  a.set(false);
  assert.equal(drafts.get('me', 'own.a'), undefined);
  assert.equal(asks(), false);
});

test('shown again it is the same one, and one still shown is not left', () => {
  const { drafts } = held();
  const a = fake();
  const first = drafts.show('me', 'own.a', a.session);
  const second = drafts.show('me', 'own.a', a.session);
  first();
  assert.equal(a.of.left, 0);
  assert.equal(drafts.get('me', 'own.a'), a.session);
  second();
  assert.equal(a.of.left, 1);
});

test('the browser asks while any of them holds something not saved', () => {
  const { drafts, asks } = held();
  const [a, b] = [fake(), fake()];
  const doneA = drafts.show('me', 'own.a', a.session);
  a.set(true);
  doneA();
  drafts.show('me', 'own.b', b.session)();
  assert.equal(asks(), true);
});

test('changed by a page that doesn’t show it, it is held until one does', () => {
  const { drafts, asks } = held();
  const a = fake();
  drafts.keep('me', 'own.a', a.session);
  assert.equal(drafts.get('me', 'own.a'), a.session);
  // Saved since, it stays all the same.
  a.set(true);
  assert.equal(asks(), true);
  a.set(false);
  assert.equal(drafts.get('me', 'own.a'), a.session);
  assert.equal(asks(), false);
  const done = drafts.show('me', 'own.a', a.session);
  done();
  assert.equal(drafts.get('me', 'own.a'), undefined);
});

test('one that is shown is kept no longer than its page', () => {
  const { drafts } = held();
  const a = fake();
  const done = drafts.show('me', 'own.a', a.session);
  drafts.keep('me', 'own.a', a.session);
  done();
  assert.equal(drafts.get('me', 'own.a'), undefined);
});

test('a sign-out and another’s sign-in take from memory what is not theirs', () => {
  const { drafts, asks } = held();
  const [a, b] = [fake(), fake()];
  const done = drafts.show('me', 'own.a', a.session);
  a.set(true);
  drafts.forget('me');
  assert.equal(drafts.get('me', 'own.a'), a.session);
  drafts.forget('other');
  assert.equal(drafts.get('me', 'own.a'), undefined);
  assert.equal(a.of.stopped, true);
  assert.equal(asks(), false);
  // The page that showed it goes later: nothing is left or asked for it.
  done();
  assert.equal(a.of.left, 0);
  drafts.show('other', 'own.b', b.session);
  drafts.forget();
  assert.equal(drafts.get('other', 'own.b'), undefined);
});
