import type { AuthProviderProps } from 'react-oidc-context';
import { WebStorageStateStore } from 'oidc-client-ts';
import { following } from '../lib/restoring';
import { accountPageOf } from '../lib/topBar';

const env = import.meta.env;

// The portal is its OWN OIDC client (zaentrum-web on the bundled realm) — NOT
// chino's. It borrows the ISSUER from the server's /api/config so a single build
// is relocatable, and since a SHARED realm registers per-instance clients, it
// also adopts `oidcClientId.portal` from the same payload when present; the
// products (chino/tv/musig) ride the same Keycloak SSO session on this origin.
// The fallback is SAME-ORIGIN on purpose. It used to be a specific deployment's
// Keycloak, which meant any install whose /api/config lookup failed would send
// its users to authenticate against somebody else's identity provider. Falling
// back to this origin matches the default single-origin deployment profile and
// cannot point anywhere but the server that served this page.
export let authority: string =
  env.VITE_OIDC_AUTHORITY ??
  `${typeof window === 'undefined' ? '' : window.location.origin}/auth/realms/zaentrum`;
export let clientId: string = env.VITE_OIDC_CLIENT_ID ?? 'zaentrum-web';

// redirect_uri stays under /portal/ so it never collides with Keycloak's /auth route
// (and the /portal route already serves this SPA).
function buildConfig(): AuthProviderProps {
  return {
    authority,
    client_id: clientId,
    redirect_uri: `${window.location.origin}/portal/auth/callback`,
    post_logout_redirect_uri: `${window.location.origin}/portal/`,
    response_type: 'code',
    scope: 'openid profile email',
    automaticSilentRenew: true,
    userStore: new WebStorageStateStore({ store: window.localStorage }),
    // After the round trip, land where the user was going. The deep link is
    // carried in OIDC state (see returnTo in App.tsx) — a product's slot button
    // pointing at /portal/app/<addon>?q=… must arrive there, not at the
    // launchpad. Same-origin paths only: state is client-controlled.
    onSigninCallback: (user) => {
      const st = user?.state as { returnTo?: unknown } | undefined;
      const wanted = typeof st?.returnTo === 'string' ? st.returnTo : '';
      const target =
        wanted.startsWith('/portal/') && !wanted.startsWith('//') ? wanted : '/portal/';
      window.history.replaceState(null, '', target);
      // The router is already mounted and listens to popstate, not to
      // replaceState; tell it the location changed.
      window.dispatchEvent(new PopStateEvent('popstate'));
    },
  };
}

// The last answer of /api/config, in the tab's storage.
const CONFIG_KEPT = 'zaentrum.config';

// The account page the answer names, for the user menu (P.C15); empty where
// it names none.
export let accountPage = '';

// adopt takes the issuer, the portal's client id and the account page an
// answer names, and says whether it named either of the first two.
function adopt(cfg: unknown): boolean {
  const { oidcIssuer: issuer, oidcClientId: ids } = (cfg ?? {}) as { oidcIssuer?: unknown; oidcClientId?: { portal?: unknown } };
  const id = ids?.portal;
  if (typeof issuer === 'string' && issuer) authority = issuer;
  if (typeof id === 'string' && id) clientId = id;
  accountPage = accountPageOf(cfg);
  return !!(issuer || id);
}

// Adopt the serving server's issuer (+ portal client id, when advertised) from
// GET /api/config (self-host discovery). Any failure keeps the build-time
// fallbacks — but while a restore is followed (R.C15): what serves the answer
// is stopped with the platform, and the sign-in this tab holds is found under
// the issuer the last answer named.
export async function initAuth(): Promise<AuthProviderProps> {
  let cfg: unknown = null;
  try {
    const res = await fetch('/api/config', { headers: { Accept: 'application/json' } });
    if (res.ok) cfg = await res.json();
  } catch {
    /* keep fallback authority */
  }
  try {
    if (adopt(cfg)) sessionStorage.setItem(CONFIG_KEPT, JSON.stringify(cfg));
    else if (following()) adopt(JSON.parse(sessionStorage.getItem(CONFIG_KEPT) ?? 'null'));
  } catch {
    /* a browser may refuse its storage */
  }
  return buildConfig();
}
