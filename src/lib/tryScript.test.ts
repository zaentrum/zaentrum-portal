// The rules of a script's try (R.C35, figure 16): which answer is shown for
// what, what is said of it, and what of a text outlives the dialog.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { back, forth } from './editing.ts';
import { parse } from './flow/read.ts';
import { setField } from './flow/model.ts';
import { write } from './flow/write.ts';
import { answerText, codeProblem, KeptTexts, openedText, sameAsk, scriptOf, triable, triedRefusal, tryBody, verdictOf, type Storing, type Tried } from './tryScript.ts';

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
});

test('an answer reads on one line while it is short', () => {
  assert.equal(answerText({ outcome: 'now' }), '{"outcome": "now"}');
  assert.equal(answerText([1, true, null, {}]), '[1, true, null, {}]');
  assert.equal(answerText(null), 'null');
  assert.equal(answerText('a'), '"a"');
  assert.equal(answerText({ said: 'x'.repeat(60) }), `{\n  "said": "${'x'.repeat(60)}"\n}`);
  // What can't be seen is written out, as everywhere.
  assert.equal(answerText('a‮b'), '"a\\u202eb"');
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

test('a text not taken outlives the dialog, and in the tab the page', () => {
  const tab = storage();
  const first = new KeptTexts(() => tab.it);
  first.set('me', 'own.a', 's1', 'typed');
  assert.equal(first.get('me', 'own.a', 's1'), 'typed');
  // The page is loaded anew.
  const second = new KeptTexts(() => tab.it);
  assert.equal(second.get('me', 'own.a', 's1'), 'typed');
  // Of one person, one automation and one step.
  assert.equal(second.get('other', 'own.a', 's1'), null);
  assert.equal(second.get('me', 'own.b', 's1'), null);
  assert.equal(second.get('me', 'own.a', 's2'), null);
  second.set('me', 'own.a', 's1', null);
  assert.equal(second.get('me', 'own.a', 's1'), null);
  assert.equal(tab.held.size, 0);
});

test('a tab that keeps nothing keeps it for the page all the same', () => {
  const none = new KeptTexts(() => {
    throw new Error('denied');
  });
  none.set('me', 'own.a', 's1', 'typed');
  assert.equal(none.get('me', 'own.a', 's1'), 'typed');
  none.set('me', 'own.a', 's1', null);
  assert.equal(none.get('me', 'own.a', 's1'), null);
});
