import { PANELS, type PanelId } from '../../lib/settingsPanels';
import { needsPage } from './history';

const KEY = 'cseed-settings-panel';
/** The panel open when Settings last closed, kept in this browser. None when it can't open over this page. */
export function lastPanel(): PanelId | null {
  try {
    const id = localStorage.getItem(KEY);
    return PANELS.find((p) => p.id === id && !needsPage(p.id))?.id ?? null;
  } catch {
    return null;
  }
}
export function saveLastPanel(id: PanelId) {
  try {
    localStorage.setItem(KEY, id);
  } catch {
    /* private mode: this visit only */
  }
}
