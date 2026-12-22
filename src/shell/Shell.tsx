import { createContext, useContext, useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Language, TopBar, UserMenu } from '@nalet/design-system';
import type { WordsOverride } from '@nalet/design-system';
import { Outlet, useHref, useLinkClickHandler, useLocation, useNavigate } from 'react-router-dom';
import { useAuth } from 'react-oidc-context';
import { accountPage } from '../auth/oidc';
import { bellWords } from '../lib/notices';
import { HOME } from '../lib/spaces';
import { LaunchpadProvider, useLaunchpad } from '../lib/launchpad';
import { searchWords } from '../lib/search';
import { PRODUCT, appNameAt, hostedAppName, hostedKeyAt, personOf, settingsRoute, userMenuItems, userMenuLabel } from '../lib/topBar';
import { useNoticesBell } from './NoticesBell';
import { SearchProvider, useSearch } from './search';
import { usePhone } from './usePhone';
import './shell.css';

// The bar's own words, where the portal's are not the design system's: the
// bell's, and what a screen reader hears of the search's list.
const WORDS: WordsOverride = { topBar: { ...bellWords, ...searchWords.topBar } };

// The place under the top bar, inside what the shell keeps in view. null
// until the shell has drawn it, undefined where no shell is around.
const Under = createContext<HTMLElement | null | undefined>(undefined);

// UnderTopBar draws its children in that place: between the top bar and the
// page, across the window. The home page puts its spaces bar there (H.C3).
// Without a shell around, as in the harness's launchpad view, they stand
// where they are written.
export function UnderTopBar({ children }: { children: ReactNode }) {
  const place = useContext(Under);
  if (place === undefined) return <>{children}</>;
  return place && createPortal(children, place);
}

// The portal shell: the design system's top bar — the product's name leading
// home, to the first space, the open console's name beside it, the notices
// bell, and the user menu behind the person's avatar — around a routed
// content area. Apps (the launchpad, the consoles, a registered app) render
// in the Outlet. The bar holds the one search, across the spaces (H.C11): a
// field on a computer, an icon that opens it across the bar on a phone, held
// either way. The home page answers it with its tiles; every other page with
// the bar's list under the field.
export function Shell({ isAdmin }: { isAdmin: boolean }) {
  // The launchpad's answer, held for everything the shell draws (P2).
  return (
    <LaunchpadProvider>
      <Frame isAdmin={isAdmin} />
    </LaunchpadProvider>
  );
}

function Frame({ isAdmin }: { isAdmin: boolean }) {
  const auth = useAuth();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const home = useHref(HOME);
  const goHome = useLinkClickHandler<HTMLAnchorElement>(HOME);
  const bell = useNoticesBell(isAdmin);
  const person = personOf(auth.user?.profile);
  const [under, setUnder] = useState<HTMLDivElement | null>(null);
  const search = useSearch(isAdmin);
  const phone = usePhone();
  const hosted = useHostedName(pathname);

  return (
    <div className="sh">
      <div className="sh__top">
        {/* The top bar, and the notices panel that hangs under it. */}
        <div className="sh__head" ref={bell.root}>
          <Language words={WORDS}>
            <TopBar
              product={PRODUCT}
              homeHref={home}
              onHomeClick={(e) => {
                bell.close();
                goHome(e);
              }}
              app={appNameAt(pathname) ?? hosted}
              search={search.bar}
              narrowBelow={phone ? Infinity : undefined}
              onKeyDownCapture={search.onKeyDownCapture}
              unread={bell.unread}
              onNotifications={bell.absent ? undefined : bell.toggle}
              notificationsExpanded={bell.open}
              userMenu={
                <UserMenu
                  name={person.name}
                  email={person.email}
                  label={userMenuLabel(person.name)}
                  items={userMenuItems(isAdmin, () => navigate(settingsRoute, { replace: pathname === settingsRoute }), accountPage)}
                  onSignOut={() => void auth.signoutRedirect()}
                  onOpenChange={(open) => open && bell.close()}
                />
              }
            />
          </Language>
          {bell.panel}
        </div>
        <div className="sh__under" ref={setUnder} />
      </div>
      <main className="sh__main">
        <Under.Provider value={under}>
          <SearchProvider value={search.value}>
            <Outlet />
          </SearchProvider>
        </Under.Provider>
      </main>
    </div>
  );
}

// useHostedName is the name of the registered app the shell hosts at this
// address, from the launchpad's answer the shell holds (H.C2), asked for
// again when such an app opens. None until the answer has come, and none for
// an app no tile of the person's opens.
function useHostedName(pathname: string): string | undefined {
  const { answer, reload } = useLaunchpad();
  const key = hostedKeyAt(pathname);
  const page = useHref(key === null ? HOME : `/app/${encodeURIComponent(key)}`);
  useEffect(() => {
    if (key !== null) reload();
  }, [key, reload]);
  return key === null ? undefined : hostedAppName(answer, page);
}
