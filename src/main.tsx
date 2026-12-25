import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { AuthProvider } from 'react-oidc-context';
import { BrowserRouter } from 'react-router-dom';
import './fonts.css';
import '@nalet/design-system/styles.css';
import { App } from './App';
import { CantSignIn } from './CantSignIn';
import { initAuth } from './auth/oidc';
import { provideSha256, signInRefused } from './lib/plainHttp';

// Plain http at a home address offers no crypto.subtle: the SHA-256 of the
// sign-in's check value, given before the sign-in library runs
// (lib/plainHttp.ts). The consoles this shell hosts run in this document and
// find it too.
provideSha256();

const root = createRoot(document.getElementById('root')!);

// At plain http and no home address nothing starts: no sign-in, and no page
// that takes a password without one (the invite page).
if (signInRefused(window.location)) {
  root.render(
    <StrictMode>
      <CantSignIn />
    </StrictMode>,
  );
} else {
  // resolve the issuer from /api/config (self-host discovery) before mounting
  // the AuthProvider, so the portal points at whatever Keycloak serves it.
  void initAuth().then((oidcConfig) => {
    root.render(
      <StrictMode>
        <AuthProvider {...oidcConfig}>
          {/* SPA served under /portal/ (Vite base), so the router is based there too. */}
          <BrowserRouter basename="/portal">
            <App />
          </BrowserRouter>
        </AuthProvider>
      </StrictMode>,
    );
  });
}
