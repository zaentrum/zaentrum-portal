// The palette and what it adds (R.C46), over the server's answer.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { check } from './flow/check.ts';
import { entries, own, type Definition, type M } from './flow/form.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';
import type { Palette } from './palette.ts';
import { added, groupsOf, type Item } from './steps.ts';

const palette = (JSON.parse(readFileSync(new URL('../../server/internal/api/testdata/automations/steps.json', import.meta.url), 'utf8')) as { body: Palette }).body;
const empty: Definition = { flow: 1, title: 'x', starts: [], steps: [] };
const item = (key: string): Item => groupsOf(palette).flatMap((g) => g.items).find((l) => l.key === key)!.item;
const stepsOf = (d: Definition) => entries(own(d, 'steps'));

test('the palette is the answer’s: the starts, the flow’s own kinds, then each service’s commands', () => {
  const groups = groupsOf(palette);
  assert.deepEqual(groups.slice(0, 2).map((g) => [g.title, g.items.map((l) => l.label)]), [
    ['start', ['by hand', 'schedule', 'an automation', 'a failed run']],
    ['flow', ['choice', 'for each', 'side by side', 'wait', 'question', 'notice', 'script', 'end']],
  ]);
  assert.deepEqual(groups.slice(2).map((g) => g.key), palette.services.map((s) => `service:${s.service}`));
  for (const [i, service] of palette.services.entries()) {
    assert.deepEqual(groups[i + 2].items.map((l) => (l.item.of === 'command' ? l.item.command.name : '')), service.commands.map((c) => c.name));
  }
  // What the answer doesn't name isn't there.
  assert.ok(!groupsOf({ ...palette, starts: ['hand'], steps: ['action'], services: [] }).some((g) => g.key === 'flow'));
});

test('the flow’s own kinds stand in the figure’s order, and one it doesn’t have comes after them', () => {
  const steps = ['end', 'brand-new', 'action', 'answer', 'model', 'flow', 'script', 'tell', 'ask', 'wait', 'parallel', 'each', 'other-new', 'choose'];
  const flow = groupsOf({ ...palette, steps }).find((g) => g.key === 'flow')!;
  // A flow has no item of its own: it is listed by the automation it runs.
  assert.deepEqual(flow.items.map((l) => l.key.slice('step:'.length)), ['choose', 'each', 'parallel', 'wait', 'ask', 'tell', 'script', 'model', 'answer', 'end', 'brand-new', 'other-new']);
});

test('the search finds a command, its summary and its service', () => {
  const found = (s: string) => groupsOf(palette, s).flatMap((g) => g.items.map((l) => l.key));
  assert.ok(found('retry').includes('command:catalog retry all'));
  assert.deepEqual(found('every failed'), ['command:catalog retry all']);
  assert.deepEqual(found('catalog').filter((k) => !k.startsWith('command:catalog ')), []);
  assert.ok(found('catalog').length > 1);
  assert.deepEqual(found('by HAND'), ['start:hand']);
  assert.deepEqual(found('nothing of this'), []);
  // A service by its title, where no command's name says it.
  const renamed = { ...palette, services: [{ ...palette.services[0], title: 'Shelves' }] };
  assert.equal(groupsOf(renamed, 'shelves').flatMap((g) => g.items).length, palette.services[0].commands.length);
  // A service titled otherwise than it is named: the command's name still finds it.
  const titled = { ...palette, services: palette.services.map((s) => ({ ...s, title: s.service === 'catalog' ? 'Library' : s.title })) };
  assert.deepEqual(groupsOf(titled, 'catalog unhold').flatMap((g) => g.items.map((l) => l.key)), ['command:catalog unhold']);
});

test('a start stands by itself, and a step goes after what is named', () => {
  let made = added(empty, item('start:hand'), null);
  assert.equal(made.id, 'hand');
  made = added(made.definition, item('command:catalog failed'), { id: made.id });
  assert.equal(made.id, 'failed');
  const first = made.id;
  made = added(made.definition, item('step:choose'), { id: first });
  assert.deepEqual(stepsOf(made.definition).map((s) => [s.id, s.next]), [[first, 'choose'], ['choose', undefined]]);
  // Where the exit named led somewhere, the new step stands between.
  made = added(made.definition, item('step:wait'), { id: first, exit: 'next' });
  assert.equal(stepsOf(made.definition).find((s) => s.id === first)!.next, 'wait');
  assert.equal(stepsOf(made.definition).find((s) => s.id === 'wait')!.next, 'choose');
  // With none named, on the first exit that leads nowhere.
  made = added(made.definition, item('step:end'), { id: first });
  assert.equal(stepsOf(made.definition).find((s) => s.id === first)!.late, 'end');
  assert.equal(stepsOf(made.definition).find((s) => s.id === first)!.next, 'wait');
  // Nothing goes after an end: what is added stands by itself.
  made = added(made.definition, item('step:tell'), { id: made.id });
  assert.equal(own(stepsOf(made.definition).find((s) => s.id === 'end') as M, 'next'), undefined);
  const read = parse(write(made.definition));
  assert.ok(!read.fault);
  assert.deepEqual(read.definition, made.definition);
  assert.ok(check(made.definition).length > 0);
});
