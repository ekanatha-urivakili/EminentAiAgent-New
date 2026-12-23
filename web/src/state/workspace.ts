import { api, messageOf } from '../api/client';
import type { Folder, FolderAccess, Workspace } from '../api/types';
import { ask, beforeLeaving, toast } from './app';
import { createStore } from './store';

/** The project folders of the Mac that this person lets agents use. The gateway enforces it on every call. */
export const workspace = createStore<{ info: Workspace | null; error: string }>({ info: null, error: '' });
beforeLeaving(() => workspace.set({ info: null, error: '' }));

export async function refreshWorkspace(): Promise<void> {
  try { workspace.set({ info: await api<Workspace>('/api/workspace'), error: '' }); }
  catch (err) { workspace.set({ error: messageOf(err) }); }
}

export async function allowFolder(path: string, access: FolderAccess): Promise<Folder> {
  const { folder } = await api<{ folder: Folder }>('/api/workspace/folders', 'POST', { path, access });
  await refreshWorkspace();
  return folder;
}
export async function setAccess(folder: Folder, access: FolderAccess): Promise<void> {
  await api(`/api/workspace/folders/${folder.id}`, 'PATCH', { access });
  await refreshWorkspace();
}
export function removeFolder(folder: Folder): void {
  ask({
    title: 'Remove folder?', ok: 'Remove', danger: true,
    text: `Agents can no longer open “${folder.name}”, and a run in it stops reading at once. The files stay on your Mac.`,
    run: async () => { await api(`/api/workspace/folders/${folder.id}`, 'DELETE'); await refreshWorkspace(); toast('Folder removed'); },
  });
}
