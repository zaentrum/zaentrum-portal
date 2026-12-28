import { Route, Routes } from 'react-router-dom';
import { useAuth } from 'react-oidc-context';
import { AutomationPage } from './AutomationPage';
import { ListPage } from './ListPage';
import './automations.css';

// The automations' pages (R.C38), for admins: the list, and one automation.
export default function AutomationsPages() {
  // Another user starts from empty pages: no answer of the one before is shown.
  const who = useAuth().user?.profile.sub ?? '';
  return (
    <Routes key={who}>
      <Route index element={<ListPage />} />
      <Route path=":name" element={<AutomationPage />} />
    </Routes>
  );
}
