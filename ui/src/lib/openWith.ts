import { loadingAction, type ContextMenuAction, type ContextMenuSubmenu } from './contextMenu';
import { editorLabels } from './actionLabels';
import { getEffectiveHubUrl, isLoopbackHub } from './api';
import { listOpenWithApps, openAttachmentWith } from './native';
import { recordFiles } from './usage';
import type { Attachment } from './types';

export function openWithActions(file: Attachment, notify?: (message: string) => void) {
  const labels = editorLabels(file.storage_mode, isLoopbackHub(getEffectiveHubUrl()));
  async function open(path: string | null = null) {
    try {
      await openAttachmentWith(file, path, labels.original);
      recordFiles('open_with', [file]);
    } catch (err) {
      notify?.(err instanceof Error ? err.message : String(err));
    }
  }

  const defaultApp: ContextMenuAction = {
    kind: 'action', id: 'open-default', label: labels.inApp('Default App'), icon: 'external-link',
    onSelect: () => open()
  };
  const editors = loadingAction('finding-apps', 'Finding apps…', async () => {
    const apps = await listOpenWithApps(file).catch(() => []);
    if (!apps.length) return [defaultApp];
    return apps.map(app => ({
      kind: 'action', id: `open-app-${app.path}`, label: labels.inApp(app.name),
      hint: app.is_default && app.path ? 'Default' : undefined,
      onSelect: () => open(app.path || null)
    }));
  });
  const submenu: ContextMenuSubmenu = {
    kind: 'submenu', id: 'open-with', label: labels.menu, icon: 'app-window', items: [editors]
  };
  return { defaultApp, submenu, editors, labels };
}
