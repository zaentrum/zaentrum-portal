// One entry of the bell for a question a run asks (R.C49): the step's title,
// the automation with its full name, each name with its value, and until when.
// It leads to the run; it is answered there and never put away here. Loaded
// when the bell first has one to show.
import { logSize } from '../lib/automationRuns';
import type { Question } from '../lib/automationNotices';
import { shown } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { framesNamed, itemLines } from '../lib/runItems';
import { flat, valueOf } from './toldValue';
import './told.css';

export default function QuestionEntry({ question: q, age, onOpen }: { question: Question; age: string; onOpen: (route: string) => void }) {
  const route = `/automations/${encodeURIComponent(q.automation)}/runs/${encodeURIComponent(q.run)}`;
  return (
    <li className="nb__row nb__row--unread nb__row--asks">
      <button type="button" className="nb__item" onClick={() => onOpen(route)}>
        <span className="nb__meta">
          <span className="nb__from">{words.told.from}</span>
          <span className="nb__age">{age}</span>
        </span>
        <span className="nb__asks">
          <bdi className="nb__ntitle">{shown(flat(q.step))}</bdi>
          <span>
            <bdi className="nb__tname">{shown(flat(q.title))}</bdi> <code className="nb__full">{shown(q.automation)}</code>
          </span>
          {itemLines(q.items, framesNamed(q.items)).map((line, i) => (
            <span className="nb__key" key={`in ${i}`}>
              {line.of !== undefined && <bdi>{line.of}</bdi>} {line.name ? <bdi>{line.text}</bdi> : line.text}
            </span>
          ))}
          {q.shows.map((v, i) => (
            <span className="nb__value" key={i}>
              <bdi className="nb__key">{shown(flat(v.name))}</bdi>{' '}
              {v.cut && <span className="nb__key">{words.run.cut(logSize(v.size ?? 0))} </span>}
              <bdi>{valueOf(v)}</bdi>
            </span>
          ))}
          <span className="nb__value">
            <span className="nb__key">{words.run.until}</span> <time dateTime={q.until}>{dateText(q.until)}</time>
          </span>
        </span>
        <span className="nb__open">{words.action.open}</span>
      </button>
    </li>
  );
}

// The last line where there are more open than the list holds.
export function QuestionsMore({ count }: { count: number }) {
  return (
    <li className="nb__row nb__note">
      <span className="nb__key">{words.told.moreQuestions}</span> {count}
    </li>
  );
}
