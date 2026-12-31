// The check: a definition's problems and hints, with the codes, paths and order
// of the server's (server/internal/flow/check.go), with the lists of an
// installation handed in, or without them.
import {
  type Definition, type M, MOST_WRITTEN, bytes, entries, fieldsOf, hasHidden, isText, items, join, own, points, seg, sorted, str,
} from './form.ts';
import { ALONE, Graph, type Level, PERSON, type Place, type Ref, Tracer, reached, service } from './graph.ts';
import { near, type Lines } from './read.ts';
import { write } from './write.ts';

export type ProblemCode =
  | 'missing' | 'form' | 'hidden-sign' | 'fixed' | 'range' | 'several' | 'not-here' | 'name' | 'later' | 'inside' | 'no-item'
  | 'no-such-input' | 'no-setting' | 'not-offered' | 'not-open' | 'not-a-read' | 'no-point' | 'no-outcome' | 'no-automation'
  | 'no-step' | 'level' | 'other-service' | 'secret' | 'model-text' | 'lets-go' | 'no-start' | 'no-steps' | 'too-large'
  | 'not-yet' | 'not-reached' | 'short-limit';

export interface Problem { path: string; code: ProblemCode }

/** A hint keeps nothing from being published. */
export const isHint = (code: string): boolean => code === 'not-reached' || code === 'short-limit';

/** What a flow is held to of a command's declaration. */
export interface Command {
  inputs?: Record<string, boolean> | null; // by name, true where one is required; null where they are not known
  changes?: boolean;
  closed?: '' | 'not-open' | 'not-a-read';
  letsGo?: boolean;
  data?: string[] | null; // of title, file, log, person; absent: the command says nothing
  secrets?: string[]; // paths of its answer
}
/** What a flow that runs another is held to. */
export interface Automation {
  takes?: Record<string, boolean>;
  /** The line of takes[] of each, what a value written out for it is held to; one that isn't there is held to nothing. */
  declared?: Record<string, object>;
  letsGo?: boolean;
}
/** A fact's fields: null where they are not known, and nothing is said of them; open are the paths under which any name may stand. */
export interface Fact { fields?: Record<string, boolean> | null; open?: string[] | null }
/** What an installation offers. A list that is not there is not known, and nothing is held to it. */
export interface Installation {
  commands?: Record<string, Command>;
  automations?: Record<string, Automation>;
  points?: Record<string, string[]>; // the decision points, each with its outcomes
  facts?: Record<string, Fact>;
  factsUnsure?: boolean; // a service that may offer facts didn't answer
  notYet?: { starts?: string[] | null; steps?: string[] | null }; // the kinds the platform does not run yet
}

// The size a flow may have: its steps, how deep its frames stand and its code.
const MOST_STEPS = 200;
export const MOST_DEEP = 4;

const DURATION = /^[1-9][0-9]{0,5}[smhd]$/;
const TIME = /^([01][0-9]|2[0-3]):[0-5][0-9]$/;
const COMMAND = /^[a-z][a-z0-9-]*( [a-z][a-z0-9-]*){1,3}$/;
const FACT = /^(\*|[a-z][a-z0-9-]*)(\.[a-z0-9-]+)+$/;
const AUTOMATION = /^[a-z0-9-]+\.[a-z0-9-]+$/;
// Why a run failed: an end says one of them.
const REASON = /^(refused|no-answer|no-adapter|not-approved|command-changed|selection-changed|value-missing|answer-too-large|script-error|over-limit|not-declared|ended-early|runner-stopped)$/;
const LANGUAGE = /^[a-z]{2,3}(-[A-Z]{2})?$/;
const PART = /^(?:\*|([0-9]{1,2})(?:-([0-9]{1,2}))?)(?:\/([1-9][0-9]?))?$/;
// What ends a line for some reader.
const LINE_BREAKS = /[\n\r\v\f\u0085\u2028\u2029]/;
// What a text value of one line holds none of, and how many signs it has.
const CONTROL = /[\u0000-\u001f\u007f-\u009f\u2028\u2029]/;
const MOST_TEXT = 200;

export function schedule(s: string): boolean {
  const f = s.split(' ');
  const least = [0, 0, 1, 1, 0], most = [59, 23, 31, 12, 6];
  if (f.length !== 5) return false;
  return f.every((x, i) => x.split(',').every((p) => {
    const m = PART.exec(p);
    if (!m) return false;
    if (m[1] === undefined) return true;
    const a = Number(m[1]);
    const b = m[2] === undefined ? a : Number(m[2]);
    return !(a < least[i] || b > most[i] || a > b || (m[3] !== undefined && m[2] === undefined));
  }));
}

const whole = (v: unknown): v is number => Number.isInteger(v);
const UNIT: Record<string, number> = { s: 1, m: 60, h: 3600, d: 86400 };
const seconds = (s: string) => (parseInt(s.slice(0, -1), 10) || 0) * (UNIT[s.slice(-1)] ?? 0);
/** x is one of the words of a list, "*" for every one. */
const inList = (list: string, x: unknown) => list === '*' || list.split(/[ |]+/).some((w) => w !== '' && w === x);

/** A place in a command's answer: the command, and the path into the answer as far as a secret of any command reaches. */
interface Part { command: string; path: string[] }
const NO_PART: Part = { command: '', path: [] };

/** A decision point that starts the flow. */
interface Asking { leads: Set<string>; outcomes: string[]; services: string[] }

class Checker {
  private g: Graph;
  private inst: Installation | null;
  out: Problem[] = [];
  private settings = new Set<string>();
  private data: Tracer; // where the data of a value comes from
  private wrote: Tracer; // whether a model wrote it
  private asked: Asking[] | null = null; // read at the first answer
  private secrets = new Map<string, string[][]>(); // the paths each command declares secret, in their parts
  private reach = 0; // the parts of the longest of them
  private walked = new Map<string, Part>(); // what an item of an each is, followed once

  constructor(g: Graph, d: Definition, inst: Installation | null) {
    this.g = g;
    this.inst = inst;
    const known = inst?.commands as M | undefined;
    this.data = new Tracer(g, known, false);
    this.wrote = new Tracer(g, known, true);
    for (const [name, command] of Object.entries(inst?.commands ?? {})) {
      for (const secret of command.secrets ?? []) {
        const parts = secret.split('.');
        const list = this.secrets.get(name) ?? [];
        list.push(parts);
        this.secrets.set(name, list);
        this.reach = Math.max(this.reach, parts.length);
      }
    }
    for (const p of entries(own(d, 'parameters'))) this.settings.add(str(p.name));
  }

  private say(path: string, code: ProblemCode): void { this.out.push({ path, code }); }

  private command(name: string): Command | undefined { return own(this.inst?.commands, name) as Command | undefined; }

  /** Holds an exit, and where a frame begins, to a step of the same level. */
  private goal(path: string, to: string, l: Level): void {
    if (!l.has.has(to)) this.say(path, this.g.at.has(to) ? 'level' : 'no-step');
  }

  /** Holds one value to Where a value comes from, read at here. */
  private source(path: string, r: Ref, here: Place[]): void {
    const g = this.g;
    switch (r.head) {
      case 'start':
        return;
      case 'setting':
        if (r.rest.length !== 1 || !this.settings.has(r.rest[0])) this.say(path, 'no-setting');
        return;
      case 'run':
        if (r.rest.length !== 1 || (r.rest[0] !== 'id' && r.rest[0] !== 'began')) this.say(path, 'form');
        return;
    }
    const frames = new Set<string>(); // the eaches the value is read in
    for (const p of here) {
      const f = p.level.frame;
      if (f !== '' && own(g.at.get(f)!.step, 'kind') === 'each') frames.add(f);
    }
    if (r.head === 'item' || r.head === 'index') {
      if (!frames.size || (r.head === 'index' && r.rest.length > 0)) this.say(path, 'no-item');
      return;
    }
    const s = g.at.get(r.head);
    if (!s) return this.say(path, 'no-step');
    if (frames.has(r.head) && (r.rest[0] === 'item' || r.rest[0] === 'index')) return;
    const kind = own(s.step, 'kind');
    // Outside its frame an each answers these alone: anything else is of one of its items.
    if (kind === 'each' && !frames.has(r.head) && (!r.rest.length || !inList('results done failed left reason', r.rest[0]))) {
      return this.say(path, 'inside');
    }
    if (!here[0].self || here[0].at !== r.head) {
      const why = g.unread(r.head, here);
      if (why !== '') return this.say(path, why);
    }
    // Nothing stands under why a step failed, and a flow step answers the run and
    // how it ended alone.
    const n = r.rest.length;
    if ((n > 1 && r.rest[0] === 'reason') || (kind === 'flow' && n > 0 && (n > 1 || !inList('run state reason', r.rest[0])))) {
      this.say(path, 'missing');
    }
  }

  /**
   * What an item of an each is, through the lists it walks. Each each is followed
   * once: values may name each other in a circle, which is of no answer.
   */
  private items(each: string): Part {
    const seen = this.walked.get(each);
    if (seen) return seen;
    this.walked.set(each, NO_PART);
    const at = this.g.at.get(each)!;
    const list = str(own(at.step, 'in'));
    const rs = this.g.refs(list);
    if (!rs || rs.length !== 1 || !ALONE.test(list)) return NO_PART;
    const [p, rest] = this.named(rs[0].head, rs[0].rest, at.each);
    const out = { command: p.command, path: p.path.concat(rest).slice(0, this.reach) };
    this.walked.set(each, out);
    return out;
  }

  /** The part of a command's answer a value begins at, and the path behind it; no command where it names none. */
  private named(head: string, rest: string[], each: string): [Part, string[]] {
    if (head === 'item') return each === '' ? [NO_PART, []] : [this.items(each), rest];
    const s = this.g.at.get(head);
    if (!s) return [NO_PART, []];
    switch (own(s.step, 'kind')) {
      case 'each':
        if (rest[0] === 'item') return [this.items(head), rest.slice(1)];
        break;
      case 'action':
        return [{ command: str(own(s.step, 'command')), path: [] }, rest];
    }
    return [NO_PART, []];
  }

  /** A value names what its command declares secret, itself or through the list an each walks. */
  private secret(head: string, rest: string[], each: string): boolean {
    if (this.reach === 0) return false;
    const [p, more] = this.named(head, rest, each);
    const n = p.path.length;
    return (this.secrets.get(p.command) ?? []).some((secret) =>
      secret.length <= n + more.length && secret.every((x, i) => (i < n ? p.path[i] === x : more[i - n] === x)));
  }

  /** Holds the values a text names; here is null where the value is fixed. */
  private value(path: string, v: unknown, here: Place[] | null): void {
    if (!isText(v)) return;
    const rs = this.g.refs(v);
    if (!rs) return this.say(path, 'form');
    let each: string | undefined;
    for (const r of rs) {
      if (!here) return this.say(path, 'fixed');
      this.source(path, r, here);
      each ??= here.map((p) => p.level.frame).find((f) => f !== '' && own(this.g.at.get(f)!.step, 'kind') === 'each') ?? '';
      if (this.secret(r.head, r.rest, each)) this.say(path, 'secret');
    }
  }

  /** Holds a value to the form the table gives its field. */
  private form(path: string, name: string, v: unknown, here: Place[] | null, kind: string): void {
    const text = typeof v === 'string';
    const s = str(v);
    if (name.endsWith('+')) {
      name = name.slice(0, -1);
      if (text && s.includes('{')) {
        if (ALONE.test(s)) this.value(path, v, here);
        else this.say(path, 'form');
        return;
      }
    }
    // Where data leaves the platform is fixed, or what an admin set.
    if (name.endsWith('+setting')) {
      name = name.slice(0, -'+setting'.length);
      if (text && s.includes('{')) {
        const rs = this.g.refs(s);
        if (rs && rs.length === 1 && rs[0].head === 'setting' && ALONE.test(s)) this.value(path, v, here);
        else this.say(path, rs && rs.length > 0 ? 'fixed' : 'form');
        return;
      }
    }
    // Behind a text's length, or a duration's longest, a kind of step may stand:
    // a text is a value in it, a duration has a longest of its own.
    const k = name.split(':');
    const yes = (ok: boolean, code: ProblemCode) => { if (!ok) this.say(path, code); };
    const a = Number(k[1] && /^\d+$/.test(k[1]) ? k[1] : 0);
    const b = Number(k[2] && /^\d+$/.test(k[2]) ? k[2] : 0);
    switch (k[0]) {
      case 'text':
      case 'long':
        if (!text || s === '' || (k[0] === 'text' && LINE_BREAKS.test(s))) this.say(path, 'form');
        else if (k[0] === 'long') { // a script
          yes(bytes(s) <= a, 'range');
          yes(!hasHidden(s), 'hidden-sign');
        } else {
          yes(points(s) <= a, 'range');
          if (kind !== '' && k[2] === kind) this.value(path, v, here);
        }
        break;
      case 'word':
        yes(text && k[1].split('|').includes(s), 'form');
        break;
      case 'bool':
        yes(typeof v === 'boolean', 'form');
        break;
      case 'number':
        yes(typeof v === 'number', 'form');
        break;
      case 'int':
        if (!whole(v)) this.say(path, 'form');
        else yes(v >= a && v <= b, 'range');
        break;
      case 'duration':
        if (!text || !DURATION.test(s)) this.say(path, 'form');
        else if (k[1]) yes(seconds(s) <= seconds(kind === k[2] ? k[3] : k[1]), 'range');
        break;
      case 'time':
        yes(text && TIME.test(s), 'form');
        break;
      case 'schedule':
        yes(text && schedule(s), 'form');
        break;
      case 'command':
        yes(text && COMMAND.test(s), 'form');
        break;
      case 'fact':
        yes(text && FACT.test(s), 'form');
        break;
      case 'automation':
        yes(text && AUTOMATION.test(s), 'form');
        break;
      case 'setting':
        yes(v !== null, 'form');
        break;
      case 'step':
      case 'first':
        yes(text, 'form');
        break;
      case 'value':
        this.value(path, v, here);
        break;
      case 'fixed':
        this.value(path, v, null);
        break;
      default:
        throw new Error('flow: the table names a form nothing holds a value to: ' + name);
    }
  }

  /** Holds a command to what the installation offers, and to nothing that lets something go beside a model step. */
  private called(path: string, v: unknown): void {
    if (!isText(v) || !COMMAND.test(v) || !this.inst?.commands) return;
    const d = this.command(v);
    if (!d) this.say(path, 'not-offered');
    else if (d.closed) this.say(path, d.closed);
    else if (d.letsGo && this.g.models) this.say(path, 'lets-go');
  }

  /** Holds a fact to one the installation offers. */
  private published(path: string, v: unknown): void {
    const { facts, factsUnsure } = this.inst ?? {};
    if (isText(v) && FACT.test(v) && facts && !factsUnsure && !Object.hasOwn(facts, v)) this.say(path, 'not-offered');
  }

  /** Holds a key of where to a path of names with dots, and to one the fact's schema has. */
  private field(path: string, fact: string, key: string): void {
    if (key.split('.').includes('')) return this.say(path, 'form');
    const f = this.inst?.facts && Object.hasOwn(this.inst.facts, fact) ? this.inst.facts[fact] : undefined;
    if (!f?.fields || Object.hasOwn(f.fields, key)) return;
    if (!(f.open ?? []).some((open) => open === '' || key === open || key.startsWith(`${open}.`))) this.say(path, 'not-offered');
  }

  /** Holds a parameter's or an input's limits and default to its type. */
  private typed(path: string, p: M): void {
    const type = str(own(p, 'type'));
    const is = (v: unknown): boolean => {
      switch (type) {
        case 'int': return whole(v);
        case 'percent': return whole(v) && v >= 0 && v <= 100;
        case 'bool': return typeof v === 'boolean';
        case 'duration': return isText(v) && DURATION.test(v);
        case 'time': return isText(v) && TIME.test(v);
      }
      return isText(v);
    };
    const number = (v: unknown) => (isText(v) ? seconds(v) : typeof v === 'number' ? v : 0);
    const ranged = type === 'int' || type === 'percent' || type === 'duration';
    for (const k of ['least', 'most']) {
      if (!Object.hasOwn(p, k)) continue;
      const v = p[k];
      if (type === 'text' && k === 'most') {
        if (!whole(v)) this.say(`${path}/${k}`, 'form');
        else if (v < 1) this.say(`${path}/${k}`, 'range');
      } else if (!ranged) this.say(`${path}/${k}`, 'not-here');
      else if (!is(v)) this.say(`${path}/${k}`, 'form');
    }
    const l = own(p, 'least') ?? null, h = own(p, 'most') ?? null;
    if (ranged && l !== null && h !== null && is(l) && is(h) && number(l) > number(h)) this.say(`${path}/least`, 'range');
    const has = Object.hasOwn(p, 'values');
    const vs = own(p, 'values');
    if (has && type !== 'choice') this.say(`${path}/values`, 'not-here');
    if (type === 'choice' && items(vs).length === 0) this.say(`${path}/values`, 'missing');
    const d = own(p, 'default') ?? null;
    if (d === null) return;
    if (!is(d)) return this.say(`${path}/default`, 'form');
    if (ranged) {
      if ((Object.hasOwn(p, 'least') && is(l) && number(d) < number(l)) || (Object.hasOwn(p, 'most') && is(h) && number(d) > number(h))) {
        this.say(`${path}/default`, 'range');
      }
    } else if (type === 'choice' && has) {
      if (!items(vs).includes(d)) this.say(`${path}/default`, 'range');
    } else if (type === 'text') {
      const n = own(p, 'most');
      if (whole(n) && n > 0 && points(str(d)) > n) this.say(`${path}/default`, 'range');
    }
  }

  /** The services of the data among from that stays with its service: of a command that says nothing of its data, or holds a person. */
  private held(from: Set<string>): string[] {
    const out: string[] = [];
    for (const name of from) {
      if (name === '') continue; // of a fact
      if (name === PERSON) {
        out.push(''); // of no service, and so it goes into no command
        continue;
      }
      const data = this.command(name)?.data;
      if (!data || data.includes('person')) out.push(service(name));
    }
    return out;
  }

  /** Data of from may not go into one of the commands: what stays with its service goes into no command of another. */
  private foreign(from: Set<string>, commands: string[]): boolean {
    if (!this.inst) return false;
    const services = this.held(from);
    return commands.some((command) => this.command(command) !== undefined && services.some((s) => s !== service(command)));
  }

  /** A text a model wrote is among the values in v. */
  private wroteIn(step: M, v: unknown): boolean {
    return this.wrote.value(v, this.g.at.get(str(step.id))!.each).text;
  }

  /**
   * Holds an entry of "with": another automation is given nothing that stays with
   * its service, a command nothing of another service's. Neither is given a text
   * a model wrote.
   */
  private input(path: string, step: M, v: unknown): void {
    const each = this.g.at.get(str(step.id))!.each;
    switch (own(step, 'kind')) {
      case 'flow':
        if (this.inst && this.held(this.data.value(v, each).from).length > 0) this.say(path, 'other-service');
        break;
      case 'action':
        if (this.foreign(this.data.value(v, each).from, [str(own(step, 'command'))])) this.say(path, 'other-service');
        break;
      default:
        return;
    }
    if (this.wroteIn(step, v)) this.say(path, 'model-text');
  }

  /**
   * Holds a script's calls to what the script holds, and no text of a model is
   * handed to a script that calls.
   */
  private handed(path: string, step: M): void {
    const calls = items(own(step, 'calls')).map(str);
    if (own(step, 'kind') !== 'script' || !calls.length) return;
    const id = str(step.id);
    if (this.inst) {
      const { from } = this.data.of(this.data.given(id));
      for (const call of calls) this.data.command(from, call);
      if (this.foreign(from, calls)) this.say(path, 'other-service');
    }
    if (this.wrote.of(this.wrote.given(id)).text) this.say(path, 'model-text');
  }

  /**
   * Holds what an answer step gives a decision point: the reason carries nothing
   * that stays with another service, the outcome is one of the point's, and no
   * text of a model is in either.
   */
  private answered(path: string, key: string, step: M, v: unknown): void {
    if (own(step, 'kind') !== 'answer') return;
    const id = str(step.id);
    if (key === 'reason' && this.inst) {
      const held = this.held(this.data.value(v, this.g.at.get(id)!.each).from);
      if (held.length > 0 && this.strays(id, held)) this.say(path, 'other-service');
    }
    if (this.wroteIn(step, v)) this.say(path, 'model-text');
    if (key !== 'outcome' || !isText(v) || !this.inst) return;
    if (this.askings().some((a) => a.leads.has(id) && a.outcomes.length > 0 && !a.outcomes.includes(v))) this.say(path, 'no-outcome');
  }

  private strays(id: string, services: string[]): boolean {
    return this.askings().some((a) => a.leads.has(id) && a.services.some((to) => services.some((s) => s !== to)));
  }

  /** The decision points that start the flow, each once for where it leads. */
  private askings(): Asking[] {
    if (this.asked) return this.asked;
    const out: Asking[] = [];
    const seen = new Set<string>();
    for (const s of this.g.starts) {
      const point = str(own(s, 'point')), next = str(own(s, 'next'));
      const key = JSON.stringify([point, next]);
      if (own(s, 'kind') !== 'point' || seen.has(key)) continue;
      seen.add(key);
      const a: Asking = { leads: reached(this.g.top, [next]), outcomes: [], services: [] };
      if (this.inst) {
        a.outcomes = this.outcomes(point);
        a.services = this.services(point);
      }
      out.push(a);
    }
    return (this.asked = out);
  }

  /** Those a decision point is of: its first part, and of "*.<name>" those of every point of that name. */
  private services(point: string): string[] {
    if (!point.startsWith('*.')) return [point.split('.', 1)[0]];
    const out = this.pointsNamed(point.slice(2)).map(([of]) => of);
    return out.length ? out : [''];
  }

  private outcomes(point: string): string[] {
    const known = (this.inst!.points ?? {}) as M;
    if (!point.startsWith('*.')) return (own(known, point) as string[] | undefined) ?? [];
    return this.pointsNamed(point.slice(2)).flatMap(([, p]) => (known[p] as string[] | null) ?? []);
  }

  /** The points of a name, each with its service. */
  private pointsNamed(name: string): [string, string][] {
    return sorted((this.inst!.points ?? {}) as M).flatMap((p): [string, string][] => {
      const dot = p.indexOf('.');
      return (dot < 0 ? '' : p.slice(dot + 1)) === name ? [[dot < 0 ? p : p.slice(0, dot), p]] : [];
    });
  }

  /**
   * Holds one entry of a type to the table. here is where its values are read
   * from, l the level its exits lead in.
   */
  object(type: string, o: M, path: string, here: Place[] | null, l: Level | null): void {
    const g = this.g;
    const inst = this.inst;
    const kindField = fieldsOf(type).find((f) => f.name === 'kind');
    const kind = own(o, 'kind');
    const known = !kindField || inList(kindField.form.slice('word:'.length), kind);
    const within = type === 'step' && Object.hasOwn(o, 'steps') ? g.inner.get(str(o.id)) : undefined;
    for (const f of fieldsOf(type)) {
      const key = f.name, name = f.form;
      const at = join(path, key);
      if (!Object.hasOwn(o, key)) {
        if (f.needs === '*' || (known && f.needs !== '' && inList(f.needs, kind))) {
          if (type === 'flow' && key === 'starts') this.say(at, 'no-start');
          else if (type === 'flow' && key === 'steps') this.say(at, 'no-steps');
          else this.say(at, 'missing');
        }
        continue;
      }
      const v = o[key];
      if (known && f.takes !== '' && !inList(f.takes, kind)) {
        this.say(at, 'not-here');
        continue;
      }
      if (!known && f.takes !== '') continue;
      const [what, sub = '', by = ''] = f.how.split(':');
      switch (what) {
        case 'scalar': {
          if (name === '') continue;
          const mine = key === 'gives' && within ? [{ level: within, at: '' }, ...(here ?? [])] : here;
          this.form(at, name, v, mine, str(kind));
          if (inst) {
            if (key === 'kind' && ((type === 'start' && inst.notYet?.starts?.includes(str(v)))
              || (type === 'step' && inst.notYet?.steps?.includes(str(v))))) this.say(at, 'not-yet');
            if (type === 'start' && key === 'point' && inst.points && !Object.hasOwn(inst.points, str(v))
              && FACT.test(str(v)) && !str(v).startsWith('*.')) this.say(at, 'no-point');
            if (type === 'step' && key === 'command') this.called(at, v);
            if (key === 'fact') this.published(at, v);
            if (type === 'step' && key === 'flow' && inst.automations && AUTOMATION.test(str(v))) {
              const a = own(inst.automations, str(v)) as Automation | undefined;
              if (!a) this.say(at, 'no-automation');
              else if (a.letsGo && g.models) this.say(at, 'lets-go');
            }
          }
          if (type === 'step' && (key === 'outcome' || key === 'reason')) this.answered(at, key, o, v);
          if (!isText(v)) continue;
          if (name === 'step' && l) this.goal(at, v, l);
          if (name === 'first') {
            if (type === 'branch') this.goal(at, v, l!);
            else this.goal(at, v, within ?? { ids: [], has: new Set(), to: new Map(), frame: '' });
          }
          break;
        }
        case 'scalars':
          for (const x of items(v)) {
            this.form(at, name, x, here, '');
            if (key === 'calls') this.called(at, x);
          }
          if (key === 'calls') this.handed(at, o);
          break;
        case 'object': {
          let mine = here;
          if (sub === 'progress' && here) mine = [{ ...here[0], self: true }, ...here.slice(1)];
          this.object(sub, v as M, at, mine, l);
          break;
        }
        case 'map': {
          const m = v as M;
          const most = Number(sub) || 0;
          if (most > 0 && Object.keys(m).length > most) this.say(at, 'range');
          const one = name === 'values' ? 'value' : name;
          for (const x of sorted(m)) {
            const p = `${at}/${seg(x)}`, e = m[x];
            const many = Array.isArray(e);
            // An input that is null is not there, and neither is an empty one of a command.
            if (type === 'step' && key === 'with' && (e === null || (kind === 'action' && (e === '' || (many && e.length === 0))))) {
              this.say(p, 'missing');
              continue;
            }
            if (name.startsWith('texts:')) {
              if (!LANGUAGE.test(x) || many) this.say(p, 'form');
              else this.form(p, 'text:' + name.slice(6), e, here, '');
            } else if (many) {
              for (const y of e) this.form(p, one, y, here, '');
            } else this.form(p, one, e, here, '');
            if (type === 'step' && key === 'with') this.input(p, o, e);
            if (key === 'where') this.field(p, str(o.fact), x);
            // What is shown to admins holds no text of a model.
            if (type === 'step' && key === 'show' && this.wroteIn(o, e)) this.say(p, 'model-text');
          }
          break;
        }
        case 'list': {
          const es = entries(v);
          if (!es.length) {
            if (sub === 'step') this.say(at, 'no-steps');
            else if (type === 'flow' && sub === 'start') this.say(at, 'no-start');
            else this.say(at, 'missing');
            continue;
          }
          if (sub === 'branch' && (es.length < 2 || es.length > 10)) this.say(at, 'range');
          for (const e of es) {
            const p = `${at}/${seg(str(e[by]))}`;
            switch (sub) {
              case 'step': {
                const level = g.at.get(str(e.id))!.level;
                const mine: Place[] = [{ level, at: str(e.id) }];
                if (type !== 'flow') mine.push(...(here ?? []));
                this.object(sub, e, p, mine, level);
                break;
              }
              case 'branch':
                this.object(sub, e, p, here, g.inner.get(`${str(o.id)}/${str(e.name)}`)!);
                break;
              case 'start':
                this.object(sub, e, p, null, g.top);
                break;
              default:
                this.object(sub, e, p, here, l);
            }
          }
          break;
        }
      }
    }
    this.together(type, o, path, l);

    const alone = (level: Level, from: string[], p: string) => {
      const r = reached(level, from);
      for (const id of level.ids) if (!r.has(id)) this.say(`${p}/${seg(id)}`, 'not-reached');
    };
    const steps = Object.hasOwn(o, 'steps');
    if (type === 'flow' && steps) alone(g.top, entries(own(o, 'starts')).map((s) => str(own(s, 'next'))), 'steps');
    if (within) alone(within, [str(own(o, 'first'))], `${path}/steps`);
    if (type === 'branch' && steps) alone(l!, [str(own(o, 'first'))], `${path}/steps`);
  }

  /** What the fields of one entry say to one another. */
  private together(type: string, o: M, path: string, l: Level | null): void {
    const has = (...keys: string[]) => keys.filter((k) => Object.hasOwn(o, k)).length;
    switch (type) {
      case 'parameter':
      case 'take':
        this.typed(path, o);
        break;
      case 'field': {
        // A step's reason is the runner's word, never a part of an answer.
        if (own(o, 'name') === 'reason') this.say(path, 'name');
        const t = own(o, 'type');
        if (!inList('choice number text', t)) return;
        for (const k of ['least', 'most']) {
          if (!Object.hasOwn(o, k)) continue;
          const v = o[k];
          if (t === 'text' && k === 'most' && whole(v) && v < 1) this.say(`${path}/${k}`, 'range');
          if (t === 'choice' || (t === 'text' && k === 'least')) this.say(`${path}/${k}`, 'not-here');
          else if (t === 'text' && typeof v === 'number' && !Number.isInteger(v)) this.say(`${path}/${k}`, 'form');
        }
        this.ordered(path, t === 'number', o);
        if (has('values') > 0 && t !== 'choice') this.say(`${path}/values`, 'not-here');
        if (t === 'choice' && items(own(o, 'values')).length === 0) this.say(`${path}/values`, 'missing');
        break;
      }
      case 'case': {
        if (own(o, 'name') === 'otherwise') this.say(path, 'name');
        const n = has('is', 'not', 'set') + Math.min(has('least', 'most'), 1);
        if (n > 1) this.say(path, 'several');
        else if (n === 0) this.say(path, 'missing');
        // A list of no values holds against nothing.
        for (const k of ['is', 'not']) {
          const v = own(o, k);
          if (Array.isArray(v) && v.length === 0) this.say(`${path}/${k}`, 'missing');
        }
        this.ordered(path, true, o);
        break;
      }
      case 'step': {
        const kind = own(o, 'kind');
        switch (kind) {
          case 'wait': {
            const n = has('for', 'until', 'fact');
            if (n > 1) this.say(path, 'several');
            else if (n === 0) this.say(path, 'missing');
            if (has('fact') === 0) for (const k of ['where', 'limit', 'late']) if (has(k) > 0) this.say(`${path}/${k}`, 'not-here');
            break;
          }
          case 'end': {
            const outcome = own(o, 'outcome');
            if (has('outcome') > 0 && outcome !== 'done' && outcome !== 'failed') this.say(`${path}/outcome`, 'form');
            if (outcome === 'failed' && has('reason') === 0) this.say(`${path}/reason`, 'missing');
            if (outcome === 'failed' && has('reason') > 0 && !REASON.test(str(o.reason))) this.say(`${path}/reason`, 'form');
            if (outcome === 'done' && has('reason') > 0) this.say(`${path}/reason`, 'not-here');
            break;
          }
          case 'answer':
            if (l!.frame !== '') this.say(path, 'level');
        }
        this.inputs(o, path);
        // A limit that is over before the second try: a hint. The first pause is a
        // minute where nothing says it.
        if (kind === 'action' || (kind === 'flow' && has('retry') > 0)) {
          const retry = own(o, 'retry');
          const pause = str(Object.hasOwn((retry as M | undefined) ?? {}, 'wait') ? own(retry, 'wait') : '1m');
          const limit = str(own(o, 'limit'));
          if (DURATION.test(limit) && DURATION.test(pause) && seconds(limit) < seconds(pause)) this.say(`${path}/limit`, 'short-limit');
        }
      }
    }
  }

  /** Least to most, where both are numbers as they are written. */
  private ordered(path: string, numbers: boolean, o: M): void {
    const l = own(o, 'least'), h = own(o, 'most');
    if (numbers && typeof l === 'number' && typeof h === 'number' && l > h) this.say(`${path}/least`, 'range');
  }

  /**
   * What is wrong with a value written out for an input of another automation,
   * held to the input's line of takes[] as that run's start holds it. A value
   * from an earlier step is known only in a run, and a text that names none is
   * read as that run gets it.
   */
  private written(take: object, v: unknown): ProblemCode | undefined {
    if (isText(v)) {
      const named = this.g.refs(v);
      if (!named || named.length) return undefined; // where a brace stands alone, said already
      v = v.replace(/\{\{|\}\}/g, (two) => two[0]);
    }
    const before = this.out.length;
    this.typed('', { ...(take as M), default: v });
    const found = this.out.splice(before).find((p) => p.path === '/default');
    if (found) return found.code;
    if (isText(v) && own(take as M, 'type') === 'text' && (CONTROL.test(v) || points(v) > MOST_TEXT)) return 'range';
    return typeof v === 'number' && Math.abs(v) > Number.MAX_SAFE_INTEGER ? 'range' : undefined;
  }

  /** Holds "with" to what the command or the automation declares, and a value written out for another automation to that input. */
  private inputs(step: M, path: string): void {
    if (!this.inst) return;
    let takes: M;
    let declared: Record<string, object> | undefined;
    const kind = own(step, 'kind');
    if (kind === 'action') {
      const d = this.command(str(own(step, 'command')));
      if (!d || d.inputs === null) return;
      takes = d.inputs ?? {};
    } else if (kind === 'flow') {
      const a = own(this.inst.automations, str(own(step, 'flow'))) as Automation | undefined;
      if (!a) return;
      takes = a.takes ?? {};
      declared = a.declared;
    } else return;
    const given = (own(step, 'with') as M | undefined) ?? {};
    for (const k of sorted(given)) {
      const take = own(declared as M | undefined, k) as object | undefined;
      const v = own(given, k);
      if (!Object.hasOwn(takes, k)) this.say(`${path}/with/${seg(k)}`, 'no-such-input');
      else if (take && v !== null && v !== undefined) { // null is "missing" already
        const code = this.written(take, v);
        if (code) this.say(`${path}/with/${seg(k)}`, code);
      }
    }
    for (const k of sorted(takes)) if (takes[k] && !Object.hasOwn(given, k)) this.say(`${path}/with/${seg(k)}`, 'missing');
  }
}

/**
 * The problems and hints of a definition as parse or the model gave it, in the
 * order every reader finds them. Without inst nothing is held to an installation.
 */
export function check(d: Definition, inst: Installation | null = null): Problem[] {
  const g = new Graph(d);
  // The size before anything else: a flow past it has that problem alone. The
  // code is written only of a flow that is in order by its steps and frames.
  if (g.count > MOST_STEPS || g.deepest > MOST_DEEP || bytes(write(d)) > MOST_WRITTEN) {
    return [{ path: 'steps', code: 'too-large' }];
  }
  const c = new Checker(g, d, inst);
  c.object('flow', d, '', null, null);
  return c.out;
}

/**
 * What the check says of one field of a step, the step given with another value
 * in it: for the values a field may take. d is what the step stands in, and at
 * the field's path below the step.
 */
export function trial(d: Definition, inst: Installation | null): (id: string, step: M, at: string) => Problem[] {
  const g = new Graph(d);
  const c = new Checker(g, d, inst);
  return (id, step, at) => {
    c.out = [];
    c.object('step', step, '', g.places(id), g.at.get(id)!.level);
    return c.out.filter((p) => p.path === at);
  };
}

/** A problem at its line of the code, 0 where no entry stands there, and the step it is in. */
export interface Found extends Problem { line: number; step?: string }

export function locate(problems: Problem[], lines: Lines): Found[] {
  return problems.map((p) => {
    const step = stepOf(p.path);
    return { line: near(lines, p.path), ...(step === '' ? null : { step }), path: p.path, code: p.code };
  });
}

/** The id of the innermost step a path is in. */
export function stepOf(path: string): string {
  const parts = path.split('/');
  let step = '';
  for (let i = 0; i + 1 < parts.length && parts[i] === 'steps';) {
    step = parts[i + 1];
    i += 2;
    if (i + 2 < parts.length && parts[i] === 'branches') i += 2;
  }
  return step;
}
