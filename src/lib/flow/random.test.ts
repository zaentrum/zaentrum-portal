// node --test: random definitions there and back, and their codes spoilt, from a
// fixed seed. The two languages are held to each other on many more, outside the
// repository.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parse as yaml } from 'yaml';
import { check } from './check.ts';
import { drawing } from './drawing.ts';
import { tidy } from './model.ts';
import { parse } from './read.ts';
import { write } from './write.ts';
import { type M, put } from './form.ts';

let seed = 20261228;
const rnd = (n: number) => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) % n;
};
const pick = <T>(a: readonly T[]): T => a[rnd(a.length)];
const words = ['on', 'No', 'null', '~', 'a: b', 'a #b', '#x', ' lead', 'tail ', '"', "it's", '[1]', '- a', '-', '*a', '*/5 * * * *', '1e3', '010',
  '12:30', '', ' ', '\t', 'a\tb', 'naïve', '重新', '😀', '\u200b', '\u202e', '\u0007', '|', 'a,b', 'x\ny', 'x\ny\n', '\n', 'x\n\n\n', ' x\n  y\n', '\n x',
  'x\n \ny', '# no\n# remark\n', 'true', 'back\\slash', 'http://x/y', 'yes', 'yeſ', '---', '\u0085', '\u2028', '__proto__', 'toString', '{s1.a}', '{{x}}', '{'];
const value = () => pick<unknown>([true, false, null, 0, -1, 1.5, -0.25, 9007199254740991, 0.000001, pick(words), pick(words)]);
const map = () => {
  const out: M = {};
  for (let i = rnd(4); i > 0; i--) put(out, rnd(2) ? pick(words) : pick(['a', 'é', '10', '9', 'title']), rnd(4) ? value() : [value(), value()]);
  return out;
};

function flow(): M {
  let n = 0;
  const step = (deep: number): M => {
    const s: M = { id: `s${n++}`, kind: pick(['action', 'choose', 'wait', 'tell', 'script', 'model', 'end']) };
    if (rnd(2)) s.title = value();
    if (rnd(2)) s.command = pick(['catalog retry', 'portal people', value()]);
    if (rnd(2)) s.with = map();
    if (rnd(3) === 0) s.show = map();
    if (rnd(3) === 0) s.code = value();
    if (rnd(3) === 0) s.cases = [{ name: pick(['one', 'on', 'two words']), is: [value()], next: `s${rnd(9)}` }];
    if (rnd(2)) s.next = `s${rnd(9)}`;
    if (rnd(3) === 0) s.failed = `s${rnd(9)}`;
    if (deep > 0 && rnd(4) === 0) Object.assign(s, { kind: 'each', in: `{s${rnd(9)}.items}`, first: `s${n}`, steps: [step(deep - 1)] });
    else if (deep > 0 && rnd(6) === 0) Object.assign(s, { kind: 'parallel', branches: ['a', 'b'].map((name) => ({ name, first: `s${n}`, steps: [step(deep - 1)] })) });
    return s;
  };
  const d: M = { flow: 1, title: value(), starts: [{ id: 'go', kind: 'hand', next: 's0' }], steps: [] };
  for (let i = rnd(5); i > 0; i--) (d.steps as M[]).push(step(2));
  const notes: M = {};
  if (rnd(3) === 0) put(notes, 'title', { beside: pick(['x', 'a # b', '']) });
  if (rnd(3) === 0) put(notes, 'starts/go', { above: ['"open', '- id: y'] });
  if (rnd(4) === 0) put(notes, 'end', { above: ['重新'] });
  if (Object.keys(notes).length) d.notes = notes;
  return d;
}

const inst = { commands: { 'catalog retry': { inputs: { id: true }, data: ['title'] }, 'portal people': { data: ['person'] } } };

test('600 random definitions are written, read back equal, checked and drawn', () => {
  for (let i = 0; i < 600; i++) {
    const d = flow();
    const text = write(d);
    const got = parse(text);
    assert.deepStrictEqual(got.definition, d, `${i}: ${text}`);
    assert.equal(write(got.definition!), text);
    // A YAML reader reads the same data of it, but for the remarks.
    const { notes: _, ...plain } = d;
    assert.deepStrictEqual(yaml(text), plain, `${i}: ${text}`);
    check(d, inst);
    check(d);
    const { cards, frames } = drawing(d);
    assert.equal(cards.length + frames.length > 0, true);
    tidy(d);
  }
});

test('2,000 spoilt codes throw nothing, and what is still read reads back the same', () => {
  const bases = Array.from({ length: 100 }, () => write(flow()));
  let read = 0, refused = 0;
  for (let i = 0; i < 2000; i++) {
    const lines = pick(bases).split('\n');
    const k = rnd(lines.length);
    const p = rnd(lines[k].length + 1);
    switch (rnd(5)) {
      case 0: lines.splice(k, 1); break;
      case 1: lines.splice(k, 0, lines[k]); break;
      case 2: lines[k] = ' ' + lines[k]; break;
      case 3: lines[k] = lines[k].slice(1); break;
      default: lines[k] = lines[k].slice(0, p) + pick(['#', ' #', '"', "'", ':', ': ', '[', ']', '- ', '|', '\t', '{', ',', '\\', '\ud800']) + lines[k].slice(p);
    }
    const text = lines.join('\n');
    const got = parse(text);
    if (got.fault) {
      refused++;
      assert.ok(got.fault.line >= 1 && got.fault.line <= lines.length, text);
      continue;
    }
    read++;
    assert.deepStrictEqual(parse(write(got.definition)).definition, got.definition, text);
    check(got.definition, inst);
    drawing(got.definition);
  }
  assert.ok(read > 200 && refused > 200, `${read} read, ${refused} refused`);
});
