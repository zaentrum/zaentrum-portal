// The automations' pages (R.C38), and what the bell and the backups page draw
// of automations, loaded when one of them is first shown. One place asks for
// them, so the first load holds the asking once.
import { loadedAnew } from './loadedAnew';

export const automationsCode = () => loadedAnew(import('../automations/AutomationsPages'));
