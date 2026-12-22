import { EmptyState } from '@nalet/design-system';
import { CANT_SIGN_IN } from './lib/plainHttp';
import './app.css';

/**
 * The whole app on a page where no sign-in may start: plain http at a host
 * that is no home address (lib/plainHttp.ts signInRefused; docs/platform,
 * home, the web apps). The invite page, which takes a password without a
 * sign-in, is refused with it. The design system's empty state of its error
 * kind, at its large size, and no button - nothing here would help.
 */
export function CantSignIn() {
  return (
    <main className="lp lp--center">
      <EmptyState illustration="error" size="lg" title={CANT_SIGN_IN.title} description={CANT_SIGN_IN.reason} />
    </main>
  );
}
