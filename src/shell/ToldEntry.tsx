// One entry of the bell for what an automation told (R.C38): the step's title,
// the automation with its full name, and each name with its value; or, for the
// further ones of an hour, their number. All of it is what other people wrote,
// drawn as text. Loaded when the bell first has one to show.
import { Fragment } from 'react';
import type { ReactNode } from 'react';
import { logSize } from '../lib/automationRuns';
import type { Shown, Told } from '../lib/automationNotices';
import { shown, valueText } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { dateText, isTime } from '../lib/date';
import './told.css';

// A line break is a space here: an entry is short.
const flat = (text: string) => text.replace(/\r\n|[\r\n]/g, ' ');

const timeOf = (at: string) => <time dateTime={at}>{dateText(at)}</time>;

function valueOf(v: Shown): ReactNode {
  if (v.value === null || v.value === undefined) return '—';
  if (typeof v.value === 'string') return isTime(v.value) ? timeOf(v.value) : flat(valueText(flat(v.value)));
  if (!Array.isArray(v.value) || v.value.length === 0) return flat(valueText(v.value));
  // A list's entries stand one after another, each by itself.
  return v.value.map((x, i) => (
    <Fragment key={i}>
      {i > 0 && ' '}
      {typeof x === 'string' && isTime(x) ? timeOf(x) : flat(typeof x === 'object' && x !== null ? shown(JSON.stringify(x)) : valueText(x))}
    </Fragment>
  ));
}

// age is how long ago it was told, as the bell writes it.
export default function ToldEntry({ told, age, onOpen }: { told: Told; age: string; onOpen: (told: Told, route: string) => void }) {
  // Where a press leads: the run, and for one that names none the automation.
  const page = `/automations/${encodeURIComponent(told.automation)}`;
  const route = told.run ? `${page}/runs/${encodeURIComponent(told.run)}` : page;
  const title = shown(flat(told.title));
  const several = told.count > 1;
  const step = several ? '' : shown(flat(told.step));
  return (
    <li className={told.seen ? 'nb__row' : 'nb__row nb__row--unread'}>
      <button type="button" className="nb__item" onClick={() => onOpen(told, route)}>
        <span className="nb__meta">
          <span className="nb__from">{words.told.from}</span>
          <span className="nb__age">{age}</span>
        </span>
        <span className="nb__told">
          {step && <bdi className="nb__ntitle">{step}</bdi>}
          <span>
            <bdi className={step ? 'nb__tname' : 'nb__ntitle'}>{title}</bdi> <code className="nb__full">{shown(told.automation)}</code>
          </span>
          {several ? (
            <span className="nb__value">
              <span className="nb__key">{words.told.more}</span> {told.count}
            </span>
          ) : (
            told.shows.map((v, i) => (
              <span className="nb__value" key={i}>
                <bdi className="nb__key">{shown(flat(v.name))}</bdi>{' '}
                {/* Before the value: four lines would hide it behind a long one. */}
                {v.cut && <span className="nb__key">{words.run.cut(logSize(v.size ?? 0))} </span>}
                <bdi>{valueOf(v)}</bdi>
              </span>
            ))
          )}
        </span>
        <span className="nb__open">{words.action.open}</span>
      </button>
    </li>
  );
}
