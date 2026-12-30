// One value as tell shows it, in the bell and on a question's card.
import { Fragment } from 'react';
import type { ReactNode } from 'react';
import type { Shown } from '../lib/automationNotices';
import { shown, valueText } from '../lib/automations';
import { dateText, isTime } from '../lib/date';

// A line break is a space here: an entry is short.
export const flat = (text: string) => text.replace(/\r\n|[\r\n]/g, ' ');

const timeOf = (at: string) => <time dateTime={at}>{dateText(at)}</time>;

export function valueOf(v: Shown): ReactNode {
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
