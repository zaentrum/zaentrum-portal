import { Suspense, lazy } from 'react';
import { Route, Routes } from 'react-router-dom';
import { useAuth } from 'react-oidc-context';
import { loadedAnew } from '../lib/loadedAnew';
import { AutomationPage } from './AutomationPage';
import { ListPage } from './ListPage';
import { RunPage } from './RunPage';
import './automations.css';

// What the bell and the backups page draw of automations is loaded with these
// pages: a part of its own would split the first load into more files.
export { default as ToldEntry } from '../shell/ToldEntry';
export { default as QuestionEntry, QuestionsMore } from '../shell/QuestionEntry';
export { default as AutomationsPaused } from '../backups/AutomationsPaused';

// The editor is loaded with its page alone.
const EditorPage = lazy(() => loadedAnew(import('./editor/EditorPage')));

// The automations' pages (R.C38), for admins: the list, one automation, one run.
export default function AutomationsPages() {
  // Another user starts from empty pages: no answer of the one before is shown.
  const who = useAuth().user?.profile.sub ?? '';
  return (
    <Routes key={who}>
      <Route index element={<ListPage />} />
      <Route path=":name" element={<AutomationPage />} />
      <Route path=":name/runs/:id" element={<RunPage />} />
      {/* A test of the flow is read as a run is (R.C51). */}
      <Route path=":name/tests/:id" element={<RunPage />} />
      <Route
        path=":name/edit"
        element={
          <Suspense>
            <EditorPage />
          </Suspense>
        }
      />
    </Routes>
  );
}
