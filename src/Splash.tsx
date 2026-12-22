import type { ReactNode } from 'react';
import { Text } from '@nalet/design-system';
import { ZaentrumLockup } from './glyphs';
import './app.css';

// shown while the OIDC round-trip resolves (redirecting to / returning from login).
// children: what can be done where it failed.
export function Splash({ message, children }: { message: string; children?: ReactNode }) {
  return (
    <div className="lp lp--center">
      <div className="splash">
        <ZaentrumLockup height={30} />
        <Text variant="muted">{message}</Text>
        {children}
      </div>
    </div>
  );
}
