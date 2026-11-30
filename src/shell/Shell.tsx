import { Language, TopBar, UserMenu } from '@nalet/design-system';
import type { WordsOverride } from '@nalet/design-system';
import { Outlet, useHref, useLinkClickHandler, useLocation, useNavigate } from 'react-router-dom';
import { useAuth } from 'react-oidc-context';
import { bellWords } from '../lib/notices';
import { PRODUCT, appNameAt, personOf, settingsRoute, userMenuItems, userMenuLabel } from '../lib/topBar';
import { useNoticesBell } from './NoticesBell';
import './shell.css';

// The bar's own words, where the portal's are not the design system's.
const WORDS: WordsOverride = { topBar: bellWords };

// The portal shell: the design system's top bar — the product's name leading
// home, the open console's name beside it, the notices bell, and the user
// menu behind the person's avatar — around a routed content area. Apps (the
// launchpad, the consoles, a registered app) render in the Outlet. The bar
// has no search yet: one is given to it as its `search`.
export function Shell({ isAdmin }: { isAdmin: boolean }) {
  const auth = useAuth();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const home = useHref('/');
  const goHome = useLinkClickHandler<HTMLAnchorElement>('/');
  const bell = useNoticesBell();
  const person = personOf(auth.user?.profile);

  return (
    <div className="sh">
      <div className="sh__top" ref={bell.root}>
        <Language words={WORDS}>
          <TopBar
            product={PRODUCT}
            homeHref={home}
            onHomeClick={(e) => {
              bell.close();
              goHome(e);
            }}
            app={appNameAt(pathname)}
            unread={bell.unread}
            onNotifications={bell.absent ? undefined : bell.toggle}
            notificationsExpanded={bell.open}
            userMenu={
              <UserMenu
                name={person.name}
                email={person.email}
                label={userMenuLabel(person.name)}
                items={userMenuItems(isAdmin, () => navigate(settingsRoute))}
                onSignOut={() => void auth.signoutRedirect()}
                onOpenChange={(open) => open && bell.close()}
              />
            }
          />
        </Language>
        {bell.panel}
      </div>
      <main className="sh__main">
        <Outlet />
      </main>
    </div>
  );
}
