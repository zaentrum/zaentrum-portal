// The commands that change automations from a terminal beside the pages: what
// they print of a page's own thing is printed in the page's words
// (server/internal/api/automationchanging.go, automationplaces.go).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { placeOf } from './automations.ts';
import { problemWord, words } from './automationsWords.ts';

const server = new URL('../../server/internal/api/', import.meta.url);
const source = (file: string) => readFileSync(new URL(file, server), 'utf8');

interface Case {
  path: string;
  code: string;
  labels: Record<string, string>;
  of: string;
  field: string;
  word: string;
}

test('a place reads on a page as in a terminal', () => {
  const cases = JSON.parse(source('testdata/places.json')) as Case[];
  assert.ok(cases.length >= 20, `${cases.length} cases`);
  for (const c of cases) {
    const place = placeOf(c.path, new Map(Object.entries(c.labels)));
    assert.deepEqual([place.of, place.field.join(' '), problemWord(c.code, c.path)], [c.of, c.field, c.word], `${c.path} ${c.code}`);
  }
});

test('the fields have the page’s words', () => {
  const places = source('automationplaces.go');
  const list = (name: string) => {
    const block = places.match(new RegExp(`\\b${name}\\s+= map\\[string\\]string\\{([\\s\\S]*?)\\}\\n`))![1];
    return Object.fromEntries([...block.matchAll(/"([a-z-]+)":\s+"([^"]*)"/g)].map((m) => [m[1], m[2]]));
  };
  assert.deepEqual(list('fieldWords'), words.fieldOf);
  assert.deepEqual(list('exitWords'), words.exit);
});

test('the questions say what the page’s say', () => {
  const commands = source('automationchanging.go');
  const line = (text: string) => assert.ok(commands.includes(`{"text": "${text}"`), text);
  for (const text of words.withdraw.lines) line(text);
  line(words.remove.text);
  line(`${words.run.again.call}: --unknown`);
  assert.ok(commands.includes(`+ "${words.run.again.itsOwn('')}"`), 'the run’s own version');
  assert.ok(commands.includes(`+ "${words.run.again.now('')}"`), 'the version now');
  assert.ok(commands.includes(`"title": "${words.resume.paused}"`), words.resume.paused);
  line(`${words.resume.original}: {resumeAsks.original.title} ({resumeAsks.original.name})`);
  line(`${words.resume.pause}: {resumeAsks.pause}`);
  line(`${words.restored.paused}: {pausedByRestore}`);
});
