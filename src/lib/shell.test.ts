// The shell's page frame, read from its stylesheet: what a hosted app gets.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const css = readFileSync(new URL('../shell/shell.css', import.meta.url), 'utf8');
const rule = (selector: string) => {
  const at = css.indexOf(selector + ' {');
  assert.ok(at >= 0, `no rule for ${selector}`);
  return css.slice(at, css.indexOf('}', at));
};

test('an app in the app layout fills the area under the top bar, edge to edge', () => {
  const body = rule('.sh__main:has(> .apphost .nc-applayout)');
  assert.match(body, /width: 100%;/);
  assert.match(body, /max-width: none;/);
  assert.match(body, /padding: 0;/);
});

test('every other page keeps the column of at most 1200 px', () => {
  assert.match(rule('.sh__main'), /max-width: 1200px;/);
});
