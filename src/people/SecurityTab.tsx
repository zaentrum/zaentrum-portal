import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { Button, Facts, toast } from '@nalet/design-system';
import { usePortalApi } from '../lib/api';
import { failureOf, type LoadFailure } from '../lib/couldntLoad';
import {
  clearCodeQuestion,
  lockSince,
  removeSecondFactorQuestion,
  secondFactorStays,
  secondFactorText,
  setText,
  type Person,
  type Security,
} from '../lib/people';
import { personWords, securityWords, stateWords, toastWords } from '../lib/peopleWords';
import type { PeopleData } from './data';
import type { Ask } from './PersonPage';
import { CouldntLoad, Loading } from './parts';
import { useFocusBack } from './useFocusBack';

// The security tab: the account lock, whose code chino-api keeps, the second
// factor and the password, which are the identity provider's. Each is said and
// can be cleared, after its question; no code and no secret is ever answered.
// The tab reads GET /people/{id} as it opens, for the list has none of it.
export function SecurityTab({
  p,
  path,
  reload,
  ask,
  invite,
  inviteOff,
}: {
  p: Person;
  path: string;
  reload: PeopleData['reload'];
  ask: Ask;
  // The button new invite link, as the page's actions have it, described by
  // what is named, and why it is off.
  invite: (reason: string | undefined) => ReactNode;
  inviteOff: string | null;
}) {
  const api = usePortalApi();
  const ids = useId();
  const [{ security, failure }, setState] = useState<{ security: Security | null; failure: LoadFailure | null }>({ security: null, failure: null });
  const [asking, setAsking] = useState(false);

  // Only the newest answer is taken: an older one would show what no longer
  // stands.
  const newest = useRef(0);
  const read = useCallback(async () => {
    const mine = ++newest.current;
    try {
      const { security } = await api<{ security: Security }>(path);
      if (mine === newest.current) setState({ security, failure: null });
    } catch (e) {
      if (mine !== newest.current) return;
      const failure = failureOf(e);
      setState({ security: null, failure });
      // Nobody has the account any more: the page says so.
      if (failure.status === 404) void reload();
    }
  }, [api, path, reload]);
  useEffect(() => {
    void read();
    return () => {
      newest.current++;
    };
  }, [read]);

  // try again goes with what it asked for: the lock's heading takes the focus.
  const again = useRef<HTMLButtonElement>(null);
  const lockTitle = useRef<HTMLHeadingElement>(null);
  const retried = useRef(false);
  async function tryAgain() {
    setAsking(true);
    retried.current = true;
    await read();
    setAsking(false);
  }
  useFocusBack(asking, again);
  useEffect(() => {
    if (asking || !retried.current) return;
    retried.current = false;
    if (document.activeElement === document.body) lockTitle.current?.focus();
  }, [asking]);

  // One of the two is cleared. Where that is refused, or its answer is lost,
  // the tab and the person are read again: it may have been done in part, and
  // they may be someone by now whom it is refused of. Where there was nothing
  // to clear, nothing is said to have been.
  async function clear(what: 'lock' | 'second-factor', cleared: Partial<Security>, said: string) {
    // An older portal-api answers without a body: then it is done.
    let answer: { cleared?: boolean; removed?: boolean } | undefined;
    try {
      answer = await api(`${path}/${what}`, { method: 'DELETE' });
    } catch (e) {
      await Promise.all([read(), reload()]);
      throw e;
    }
    newest.current++;
    setState((cur) => (cur.security ? { security: { ...cur.security, ...cleared }, failure: null } : cur));
    if (!answer || answer.cleared || answer.removed) toast(said, { id: 'people' });
  }

  const since = lockSince(security?.lock ?? null);
  const stays = security?.secondFactor.set ? secondFactorStays(p) : null;
  const section = (name: string) => ({ 'aria-labelledby': `${ids}-${name}`, className: 'ppl-section' });
  const title = (name: string) => ({ id: `${ids}-${name}`, className: 'ppl-section__title' });

  return (
    <>
      {!security && (failure ? <CouldntLoad title={securityWords.couldnt} failure={failure} onTryAgain={() => void tryAgain()} /> : <Loading shape="security" />)}
      {security && (
        <>
          <section {...section('lock')}>
            <h2 {...title('lock')} ref={lockTitle} tabIndex={-1}>
              {securityWords.lock}
            </h2>
            <Facts
              items={[
                { name: securityWords.status, value: setText(security.lock) },
                ...(since ? [{ name: securityWords.since, value: since }] : []),
              ]}
            />
            {!security.lock && (
              <div>
                <Button ref={again} loading={asking} onClick={() => void tryAgain()}>
                  {stateWords.tryAgain}
                </Button>
              </div>
            )}
            {security.lock?.set && (
              <div>
                <Button variant="danger" onClick={() => ask(clearCodeQuestion(p), () => clear('lock', { lock: { set: false } }, toastWords.codeCleared(p.displayName)))}>
                  {securityWords.clearCode}
                </Button>
              </div>
            )}
          </section>
          <section {...section('second')}>
            <h2 {...title('second')}>{securityWords.secondFactor}</h2>
            <Facts items={[{ name: securityWords.status, value: secondFactorText(security.secondFactor) }]} />
            {security.secondFactor.set && (
              <div>
                <Button
                  variant="danger"
                  disabled={!!stays}
                  aria-describedby={stays ? `${ids}-stays` : undefined}
                  onClick={() =>
                    ask(removeSecondFactorQuestion(p), () =>
                      clear('second-factor', { secondFactor: { set: false, kinds: [] } }, toastWords.secondFactorRemoved(p.displayName)),
                    )
                  }
                >
                  {securityWords.removeSecondFactor}
                </Button>
              </div>
            )}
            {stays && (
              <Facts className="ppl-off" items={[{ name: securityWords.removeSecondFactor, value: <span id={`${ids}-stays`}>{stays}</span> }]} />
            )}
          </section>
        </>
      )}
      <section {...section('password')}>
        <h2 {...title('password')}>{securityWords.password}</h2>
        {(security || failure) && <Facts items={[{ name: securityWords.status, value: setText(security?.password) }]} />}
        <div>{invite(inviteOff ? `${ids}-invite-off` : undefined)}</div>
        {inviteOff && <Facts className="ppl-off" items={[{ name: personWords.newInvite, value: <span id={`${ids}-invite-off`}>{inviteOff}</span> }]} />}
      </section>
    </>
  );
}
