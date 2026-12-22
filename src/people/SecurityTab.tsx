import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { Button, toast } from '@nalet/design-system';
import { usePortalApi } from '../lib/api';
import { failureOf, type LoadFailure } from '../lib/couldntLoad';
import { clearCodeQuestion, lockText, offReason, removeSecondFactorQuestion, secondFactorText, type Person, type Security } from '../lib/people';
import { securityWords, stateWords, toastWords } from '../lib/peopleWords';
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
  bannerId,
  invite,
}: {
  p: Person;
  path: string;
  reload: PeopleData['reload'];
  ask: Ask;
  // The page's banner on an account that administers the identity provider.
  bannerId: string;
  // The button new invite link, as the page's actions have it.
  invite: ReactNode;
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
  // the tab reads what stands now: it may have been done in part.
  async function clear(what: 'lock' | 'second-factor', cleared: Partial<Security>, said: string) {
    try {
      await api(`${path}/${what}`, { method: 'DELETE' });
    } catch (e) {
      await read();
      throw e;
    }
    newest.current++;
    setState((cur) => (cur.security ? { security: { ...cur.security, ...cleared }, failure: null } : cur));
    toast(said, { id: 'people' });
  }

  const factorOff = offReason(p, 'secondFactor');
  const managed = p.managed === 'keycloak';
  const section = (name: string) => ({ 'aria-labelledby': `${ids}-${name}`, className: 'ppl-section' });
  const title = (name: string) => ({ id: `${ids}-${name}`, className: 'ppl-section__title' });

  return (
    <>
      {!security && (failure ? <CouldntLoad failure={failure} onTryAgain={() => void tryAgain()} /> : <Loading shape="security" />)}
      {security && (
        <>
          <section {...section('lock')}>
            <h2 {...title('lock')} ref={lockTitle} tabIndex={-1}>
              {securityWords.lock}
            </h2>
            <p className="ppl-text">{lockText(security.lock)}</p>
            {!security.lock && (
              <div>
                <Button ref={again} loading={asking} onClick={() => void tryAgain()}>
                  {stateWords.tryAgain}
                </Button>
              </div>
            )}
            {security.lock?.set && (
              <div>
                <Button variant="danger" onClick={() => ask(clearCodeQuestion(p), () => clear('lock', { lock: { set: false } }, toastWords.codeCleared))}>
                  {securityWords.clearCode}
                </Button>
              </div>
            )}
          </section>
          <section {...section('second')}>
            <h2 {...title('second')}>{securityWords.secondFactor}</h2>
            <p className="ppl-text">{secondFactorText(security.secondFactor)}</p>
            {security.secondFactor.set && (
              <div>
                <Button
                  variant="danger"
                  disabled={!!factorOff}
                  aria-describedby={!factorOff ? undefined : managed ? bannerId : `${ids}-second-off`}
                  onClick={() =>
                    ask(removeSecondFactorQuestion(p), () =>
                      clear('second-factor', { secondFactor: { set: false, kinds: [] } }, toastWords.secondFactorRemoved),
                    )
                  }
                >
                  {securityWords.removeSecondFactor}
                </Button>
              </div>
            )}
            {security.secondFactor.set && factorOff && !managed && (
              <p className="ppl-hinttext" id={`${ids}-second-off`}>
                {factorOff}
              </p>
            )}
          </section>
        </>
      )}
      <section {...section('password')}>
        <h2 {...title('password')}>{securityWords.password}</h2>
        <p className="ppl-text">{securityWords.passwordText(p.displayName)}</p>
        <div>{invite}</div>
      </section>
    </>
  );
}
