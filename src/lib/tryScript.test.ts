// The rules of a script's try (R.C35, figure 16): which answer is shown for
// what, what is said of it, and what of a text outlives the dialog.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { Draft, type DraftDoc, type DraftIo } from './draft.ts';
import { back, forth, Session } from './editing.ts';
import { parse } from './flow/read.ts';
import { setField } from './flow/model.ts';
import { write } from './flow/write.ts';
import { answerText, codeProblem, codeText, KeptTexts, openedText, overtaken, sameAsk, scriptOf, takeInto, triable, triedOf, triedRefusal, tryBody, verdictOf, type Storing, type Tried } from './tryScript.ts';

// What portal-api's own tests hold it to.
const answered = (file: string): Tried => JSON.parse(readFileSync(new URL(`../../server/internal/api/testdata/automations/${file}.json`, import.meta.url), 'utf8')).body;

test('same, different, and no answer with the command’s name', () => {
  assert.deepEqual(verdictOf(answered('try-same')), { word: 'same', state: 'success' });
  assert.deepEqual(verdictOf(answered('try-different')), { word: 'different', state: 'warning' });
  assert.deepEqual(verdictOf(answered('try-asks')), { word: 'no answer', state: 'warning', command: 'catalog queue' });
  // A step that has not ended is neither.
  assert.equal(verdictOf({ run: 'r', step: 's', past: {}, now: { answer: 1 } }), null);
});

test('an answer is of the run and the text it was asked with, and of nothing else', () => {
  const asked = { run: 'a', text: 'x' };
  assert.equal(sameAsk(asked, { run: 'a', text: 'x' }), true);
  assert.equal(sameAsk(asked, { run: 'b', text: 'x' }), false);
  assert.equal(sameAsk(asked, { run: 'a', text: 'x ' }), false);
  assert.equal(sameAsk(asked, { run: 'a', text: null }), false);
  assert.equal(sameAsk({ run: 'a', text: null }, { run: 'a', text: null }), true);
});

test('a text goes with the try, and none where the run’s own code is tried', () => {
  assert.deepEqual(tryBody('r', 's1', 'x'), { run: 'r', step: 's1', text: 'x' });
  assert.deepEqual(tryBody('r', 's1:1', null), { run: 'r', step: 's1:1' });
  assert.equal('text' in tryBody('r', 's1', null), false);
});

test('nothing is tried without a run, nor an empty text, which the server reads as none', () => {
  assert.equal(triable('r', 'x'), true);
  assert.equal(triable('r', null), true);
  assert.equal(triable('', 'x'), false);
  assert.equal(triable('', null), false);
  assert.equal(triable('r', ''), false);
});

test('a refusal in the table’s words, the code under details', () => {
  const said = (code: string) => triedRefusal({ code, values: {} });
  assert.deepEqual(said('no-run'), { message: 'no such run', detail: 'no-run' });
  assert.deepEqual(said('no-step'), { message: 'step: unknown', detail: 'no-step' });
  assert.equal(said('no-automation').detail, 'no-automation');
  assert.notEqual(said('no-automation').message, 'try: failed');
  for (const code of ['body', 'nul', 'not-own', 'no-input', 'cut', 'unavailable']) assert.deepEqual(said(code), { message: 'try: failed', detail: code });
  // A step of the draft's that the run never came to is not an unknown one.
  assert.deepEqual(triedRefusal({ code: 'no-step', values: {} }, true), { message: 'not reached', detail: 'no-step' });
  assert.equal(triedRefusal({ code: 'no-run', values: {} }, true).message, 'no such run');
});

test('a changed text is overtaken where the draft’s code changed since it was begun', () => {
  assert.equal(overtaken('mine', 'old', 'theirs'), true);
  assert.equal(overtaken('mine', 'old', 'old'), false);
  // Unchanged, it follows; where both came to the same there is nothing to choose.
  assert.equal(overtaken('old', 'old', 'theirs'), false);
  assert.equal(overtaken('theirs', 'old', 'theirs'), false);
  assert.equal(overtaken('mine', 'old', null), false);
});

test('a code that is no text is shown as it is written', () => {
  assert.deepEqual([5, false, ['a'], { a: 1 }, 'x', '', null, undefined].map(codeText), ['5', 'false', '["a"]', '{"a":1}', 'x', '', '', '']);
  assert.equal(scriptOf(parse('flow: 1\ntitle: x\nstarts: []\nsteps:\n  - id: s1\n    kind: script\n    code: 5\n').definition, 's1'), '5');
});

// An answer as the dialog reads it of what the server sent.
const sentAs = (answer: string) => triedOf(`{"run":"r","step":"s","past":{"answer":${answer}},"now":{}}`).past.answer;
const reads = (v: unknown) => answerText(sentAs(JSON.stringify(v)));

test('an answer reads on one line while it is short', () => {
  assert.equal(reads({ outcome: 'now' }), '{"outcome": "now"}');
  assert.equal(reads([1, true, null, {}]), '[1, true, null, {}]');
  assert.equal(reads(null), 'null');
  assert.equal(reads('a'), '"a"');
  assert.equal(reads({ said: 'x'.repeat(60) }), `{\n  "said": "${'x'.repeat(60)}"\n}`);
  assert.equal(reads({ a: [1, []], said: 'x'.repeat(60) }), `{\n  "a": [\n    1,\n    []\n  ],\n  "said": "${'x'.repeat(60)}"\n}`);
  // What can't be seen is written out, as everywhere.
  assert.equal(reads('a‮b'), '"a\\u202eb"');
});

test('an answer keeps its numbers as the server wrote them', () => {
  const t = triedOf('{"run":"r","step":"s","result":"different","past":{"answer":{"id":9007199254740993,"2":[1.50,1e3],"t":"n\\" -3\\\\"}},"now":{"answer":9007199254740992,"steps":41,"line":3}}');
  assert.equal(answerText(t.past.answer), '{"id": 9007199254740993, "2": [1.50, 1e3], "t": "n\\" -3\\\\"}');
  assert.equal(answerText(t.now.answer), '9007199254740992');
  // The rest is read as it is.
  assert.deepEqual([t.result, t.now.steps, t.now.line], ['different', 41, 3]);
  // No answer stays none.
  assert.equal(triedOf('{"run":"r","step":"s","past":{},"now":{"reason":"x"}}').past.answer, undefined);
});

test('the problem of a step’s code: its word, its line in the code, what the language says', () => {
  const problems = [
    { path: 'steps/s1/calls', code: 'not-offered' },
    { path: 'steps/s2/code', code: 'code', at: 9 },
    { path: 'steps/s1/code', code: 'code', at: 2, details: 'got newline' },
  ];
  assert.deepEqual(codeProblem(problems, 'steps/s1'), { word: 'code: not readable', line: 2, details: 'got newline' });
  assert.equal(codeProblem(problems, 'steps/s3'), null);
  // No line where the language says none.
  assert.equal(codeProblem([{ path: 'steps/s1/code', code: 'code', at: 0 }], 'steps/s1')!.line, undefined);
});

const FLOW = `flow: 1
title: x
starts: []
steps:
  - id: loop
    kind: each
    in: "{start.all}"
    steps:
      - id: s1
        kind: script
        code: |
          def run(input):
              return {}
  - id: other
    kind: tell
`;

test('a script’s code, wherever its step stands', () => {
  const d = parse(FLOW).definition!;
  assert.equal(scriptOf(d, 's1'), 'def run(input):\n    return {}\n');
  assert.equal(scriptOf(d, 'other'), null);
  assert.equal(scriptOf(d, 'gone'), null);
  assert.equal(scriptOf(null, 's1'), null);
});

test('what is typed into a script is what the flow keeps of it', () => {
  for (const text of [
    'def run(input):\n    return 1\n',
    'def run(input):\n    return 1',
    'def run(input):\n\n    return 1\n',
    // Spaces alone on a line, and lines at the end: written on one line.
    'def run(input):\n    \n    return 1\n',
    'def run(input):\n    ',
    'def run(input):\n\n\n',
    '\tdef run(input): pass  ',
    'x = "a: b # c"',
  ]) {
    const code = write(setField(parse(FLOW).definition!, 's1', 'code', text));
    assert.equal(scriptOf(parse(code).definition, 's1'), text, JSON.stringify(text));
  }
});

test('a text kept from before is one step over the draft’s', () => {
  const opened = openedText('a', 'b');
  assert.equal(opened.history.now, 'b');
  assert.equal(back(opened).history.now, 'a');
  assert.equal(forth(back(opened)).history.now, 'b');
  assert.equal(openedText('a', null).history.past.length, 0);
  assert.equal(openedText('a', 'a').history.past.length, 0);
});

const storage = () => {
  const held = new Map<string, string>();
  const it: Storing = { getItem: (k) => held.get(k) ?? null, setItem: (k, v) => void held.set(k, v), removeItem: (k) => void held.delete(k) };
  return { it, held };
};

const typedOver = { text: 'typed', from: 'begun' };

test('a text not taken outlives the dialog, and in the tab the page, with the code it was begun from', () => {
  const tab = storage();
  const first = new KeptTexts(() => tab.it);
  first.set('me', 'own.a', 's1', typedOver);
  assert.deepEqual(first.get('me', 'own.a', 's1'), typedOver);
  // The page is loaded anew.
  const second = new KeptTexts(() => tab.it);
  assert.deepEqual(second.get('me', 'own.a', 's1'), typedOver);
  // Of one person, one automation and one step.
  assert.equal(second.get('other', 'own.a', 's1'), null);
  assert.equal(second.get('me', 'own.b', 's1'), null);
  assert.equal(second.get('me', 'own.a', 's2'), null);
  second.set('me', 'own.a', 's1', null);
  assert.equal(second.get('me', 'own.a', 's1'), null);
  assert.equal(tab.held.size, 0);
});

test('a text goes with its step, and an id used again has none', () => {
  const tab = storage();
  const kept = new KeptTexts(() => tab.it);
  kept.set('me', 'own.a', 's1', typedOver);
  kept.set('me', 'own.a', 's2', typedOver);
  // The step is removed: as the page finds it, or a page loaded anew.
  new KeptTexts(() => tab.it).prune('me', 'own.a', (step) => step !== 's1');
  const later = new KeptTexts(() => tab.it);
  assert.equal(later.get('me', 'own.a', 's1'), null);
  assert.deepEqual(later.get('me', 'own.a', 's2'), typedOver);
  later.prune('me', 'own.a', () => false);
  assert.equal(tab.held.size, 0);
});

test('a tab that keeps nothing keeps it for the page all the same', () => {
  const none = new KeptTexts(() => {
    throw new Error('denied');
  });
  none.set('me', 'own.a', 's1', typedOver);
  assert.deepEqual(none.get('me', 'own.a', 's1'), typedOver);
  none.prune('me', 'own.a', () => false);
  assert.equal(none.get('me', 'own.a', 's1'), null);
});

// ─── take from a run's page ──────────────────────────────────────────────────

const flowWith = (s1: string, title = 'x') => write(setField(parse(FLOW.replace('title: x', `title: ${title}`)).definition!, 's1', 'code', s1));
const BEGUN = flowWith('begun');

// portal-api's draft: what is saved, by its revision.
async function server() {
  let revision = 1;
  let stored = BEGUN;
  let down = false;
  let held: { entered: () => void; go: Promise<void> } | null = null;
  const sent: string[] = [];
  const doc = (): DraftDoc => ({ name: 'own.a', revision, code: stored, fault: null, problems: [], noAnswer: [], same: false });
  const io: DraftIo = {
    get: async () => doc(),
    put: async (code, from) => {
      sent.push(code);
      const waits = held;
      held = null;
      waits?.entered();
      await waits?.go;
      if (down) throw new Error('500');
      if (from !== revision) throw new Error('changed-meanwhile');
      stored = code;
      revision++;
      return doc();
    },
    drop: async () => doc(),
    base: async () => BEGUN,
    refusal: (e) => ((e as Error).message === 'changed-meanwhile' ? { code: 'changed-meanwhile', values: { by: 'other' } } : null),
    keep: () => {},
    after: () => () => {},
  };
  return {
    sent,
    session: new Session(new Draft(io, doc(), ''), Date.now, () => () => {}),
    stored: () => stored,
    saves: (code: string) => {
      stored = code;
      revision++;
    },
    down: (is: boolean) => (down = is),
    // The next save waits until it is let go; reached says it has arrived.
    hold: () => {
      let go!: () => void;
      let entered!: () => void;
      const reached = new Promise<void>((resolve) => (entered = resolve));
      held = { entered, go: new Promise<void>((resolve) => (go = resolve)) };
      return { reached, go };
    },
  };
}
const codeOf = (flow: string) => scriptOf(parse(flow).definition, 's1');
const inSession = (s: Session) => codeOf(s.draft.get().code);

test('take saves the text, one step that the editor takes back', async () => {
  const api = await server();
  assert.equal(await takeInto(api.session, 's1', 'mine'), 'taken');
  assert.equal(codeOf(api.stored()), 'mine');
  api.session.undo();
  assert.equal(inSession(api.session), 'begun');
});

test('take writes nothing over a code another saved meanwhile, and reads theirs', async () => {
  const api = await server();
  api.saves(flowWith('theirs'));
  assert.equal(await takeInto(api.session, 's1', 'mine'), 'changed');
  assert.deepEqual([codeOf(api.stored()), inSession(api.session), api.sent.length], ['theirs', 'theirs', 0]);
  // With theirs seen, a take is theirs overwritten by choice.
  assert.equal(await takeInto(api.session, 's1', 'mine'), 'taken');
  assert.equal(codeOf(api.stored()), 'mine');
});

test('a save by another while the take is on its way: put back, theirs read, nothing sent later', async () => {
  const api = await server();
  const put = api.hold();
  const took = takeInto(api.session, 's1', 'mine');
  await put.reached;
  api.saves(flowWith('theirs'));
  put.go();
  assert.equal(await took, 'changed');
  assert.deepEqual([codeOf(api.stored()), inSession(api.session), api.session.draft.unsaved], ['theirs', 'theirs', false]);
});

test('a save by another of something else is not a code that changed, and the next take keeps both', async () => {
  const api = await server();
  const put = api.hold();
  const took = takeInto(api.session, 's1', 'mine');
  await put.reached;
  api.saves(flowWith('begun', 'renamed'));
  put.go();
  assert.equal(await took, 'unsaved');
  assert.equal(await takeInto(api.session, 's1', 'mine'), 'taken');
  assert.deepEqual([codeOf(api.stored()), parse(api.stored()).definition!.title], ['mine', 'renamed']);
});

test('a take the server did not take is put back, and not saved once it answers again', async () => {
  const api = await server();
  api.down(true);
  assert.equal(await takeInto(api.session, 's1', 'mine'), 'unsaved');
  assert.equal(inSession(api.session), 'begun');
  api.down(false);
  await api.session.draft.retry();
  assert.equal(codeOf(api.stored()), 'begun');
  assert.equal(api.session.draft.unsaved, false);
});

test('a take behind a save that is on its way is sent after it', async () => {
  const api = await server();
  const put = api.hold();
  api.session.change((d) => setField(d, 'other', 'title', 'told'));
  void api.session.draft.retry();
  await put.reached;
  const took = takeInto(api.session, 's1', 'mine');
  // The take is behind the save before the save is answered.
  await new Promise((resolve) => setImmediate(resolve));
  put.go();
  assert.equal(await took, 'taken');
  assert.equal(codeOf(api.stored()), 'mine');
  assert.equal(api.sent.length, 2);
});

test('a change of one’s own that waits is not given up for theirs', async () => {
  const api = await server();
  api.session.change((d) => setField(d, 'other', 'title', 'told'));
  api.saves(flowWith('theirs'));
  assert.equal(await takeInto(api.session, 's1', 'mine'), 'changed');
  // It waits for the person's word: the change stands here, theirs stays saved.
  assert.notEqual(api.session.draft.get().conflict, null);
  assert.ok(api.session.draft.get().code.includes('told'));
  assert.equal(codeOf(api.stored()), 'theirs');
  assert.equal(await takeInto(api.session, 's1', 'mine'), 'changed');
  assert.ok(api.session.draft.get().code.includes('told'));
});
