import { useEffect, useState } from 'react';
import { api, messageOf } from '../api/client';
import type { Folder, FolderAccess, FolderList } from '../api/types';
import { Modal } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { navigate, toast } from '../state/app';
import { useStore } from '../state/store';
import { allowFolder, refreshWorkspace, removeFolder, setAccess, workspace } from '../state/workspace';

/** Says why agents cannot reach files, and what to do about it. Shows nothing while all is well. */
export function WorkspaceNotice() {
  const { info, error } = useStore(workspace, (s) => s);
  if (error) return <Notice title="The project folders could not be loaded" text={error} />;
  if (!info) return null;
  if (info.status === 'off') {
    return <Notice title="No project folders on this server" text="Agents need the folder service, which runs on your Mac. Here, paste or attach code in a chat and use /code-review." />;
  }
  if (info.status === 'offline') {
    return (
      <Notice title="Agents cannot reach your project folders" text={info.detail + '.'}>
        {info.can_manage && <>
          <p className="small muted">Did you move or rename the folder with your projects? Then choose it again first:</p>
          <pre className="code-mini"><code>bash host/workspace.sh{'\n'}./.start.sh</code></pre>
        </>}
        <div><button className="btn sm" type="button" onClick={() => void refreshWorkspace()}><Icon name="refresh" size="sm" />Check again</button></div>
      </Notice>
    );
  }
  if (!info.folders.length && !info.can_manage) {
    return <Notice title="Agents have no folder here" text="The files belong to the owner of this Mac, so only the admin account can let agents use them." />;
  }
  return null;
}

function Notice({ title, text, children }: { title: string; text: string; children?: React.ReactNode }) {
  return <div className="callout warn" role="status"><Icon name="shield" /><div className="stack-sm"><b>{title}</b><p className="small muted">{text}</p>{children}</div></div>;
}

export function ProjectFolders() {
  const info = useStore(workspace, (s) => s.info);
  const [adding, setAdding] = useState(false);
  useEffect(() => { void refreshWorkspace(); }, []);
  const change = async (folder: Folder, access: FolderAccess) => {
    try { await setAccess(folder, access); toast(access === 'write' ? 'Agents may propose changes. You approve each one.' : 'Agents can only read this folder.'); }
    catch (err) { toast('Could not change the folder: ' + messageOf(err)); }
  };
  return (
    <section aria-label="Project folders">
      <div className="page-head-row">
        <div><h2>Project folders</h2><p className="muted small">Agents can open only the folders in this list. They never see passwords and keys, such as .env files.</p></div>
        {info?.can_manage && info.status === 'ready' && <button className="btn sm primary" type="button" onClick={() => setAdding(true)}><Icon name="plus" size="sm" />Add folder</button>}
      </div>
      <WorkspaceNotice />
      {adding && <AddFolder onClose={() => setAdding(false)} />}
      {info?.status !== 'off' && !!info?.folders.length && (
        <div className="group">
          {info.folders.map((f) => (
            <div key={f.id} className="cell folder-cell">
              <Icon name="folder" />
              <span className="cell-main"><b>{f.name}</b>{f.path !== f.name && <small>{f.path === '.' ? info.root : f.path}</small>}</span>
              <select className="input access" aria-label={'What agents may do in ' + f.name} value={f.access} disabled={!info.can_manage} onChange={(e) => void change(f, e.target.value as FolderAccess)}>
                <option value="read">Read only</option><option value="write">Read and change</option>
              </select>
              <button className="icon-btn" type="button" aria-label={'Remove ' + f.name} onClick={() => removeFolder(f)}><Icon name="trash" size="sm" /></button>
            </div>
          ))}
          <button className="cell" type="button" onClick={() => navigate('/app/agents')}><Icon name="cpu" /><span className="cell-main"><b>Work with agents</b><small>Review code, find bugs, write changes and tests</small></span><Icon name="chevron-r" size="sm" /></button>
        </div>
      )}
      {info?.status === 'ready' && info.can_manage && !info.folders.length && <div className="card"><p className="muted">No folder yet. Add one to let agents review or change its code.</p></div>}
    </section>
  );
}

/** Choose a folder, then say what agents may do there. Nothing is open to them before that. */
export function AddFolder({ onClose, onAdded }: { onClose(): void; onAdded?(folder: Folder): void }) {
  const root = useStore(workspace, (s) => s.info?.root ?? '');
  const [list, setList] = useState<FolderList | null>(null);
  const [at, setAt] = useState('.');
  const [filter, setFilter] = useState('');
  const [access, setLevel] = useState<FolderAccess>('read');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    setError('');
    api<FolderList>('/api/workspace/browse?path=' + encodeURIComponent(at))
      .then((l) => { if (live) { setList(l); setFilter(''); } }, (err) => { if (live) setError(messageOf(err)); });
    return () => { live = false; };
  }, [at]);
  const open = (name: string) => setAt(at === '.' ? name : `${at}/${name}`);
  const allow = async () => {
    setBusy(true);
    try { const folder = await allowFolder(at, access); onAdded?.(folder); toast(`Agents can now ${access === 'write' ? 'work in' : 'read'} ${folder.name}`); onClose(); }
    catch (err) { setError(messageOf(err)); setBusy(false); }
  };
  const shown = list?.folders.filter((n) => n.toLowerCase().includes(filter.trim().toLowerCase())) ?? [];
  const here = at === '.' ? root.split('/').pop() || 'Workspace' : at.split('/').pop()!;
  return (
    <Modal title="Add a project folder" onClose={onClose}>
      <div className="dlg">
        <h2>Add a project folder</h2>
        <p className="path muted">{at === '.' ? root : `${root}/${at}`}</p>
        {(list?.folders.length ?? 0) > 8 && <input className="input" type="search" placeholder="Find a folder" aria-label="Find a folder" value={filter} onChange={(e) => setFilter(e.target.value)} />}
        <div className="group folder-list">
          {at !== '.' && <button className="cell" type="button" onClick={() => setAt(at.includes('/') ? at.slice(0, at.lastIndexOf('/')) : '.')}><Icon name="arrow-left" size="sm" /><span className="cell-main"><b>Up</b></span></button>}
          {shown.map((name) => <button key={name} className="cell" type="button" onClick={() => open(name)}><Icon name="folder" size="sm" /><span className="cell-main"><b>{name}</b></span><Icon name="chevron-r" size="sm" /></button>)}
          {list && !shown.length && <div className="cell muted">No folders in here.</div>}
        </div>
        {list?.truncated && <p className="muted small">Only the first {list.folders.length} folders are shown.</p>}
        {at === '.' && <p className="muted small">Your project is somewhere else? On the Mac, run <code>bash host/workspace.sh</code>.</p>}
        <fieldset className="choices" aria-label="What agents may do there">
          <label><input type="radio" name="access" checked={access === 'read'} onChange={() => setLevel('read')} /><span>Read only, for reviews and questions</span></label>
          <label><input type="radio" name="access" checked={access === 'write'} onChange={() => setLevel('write')} /><span>Read and change; you approve every change</span></label>
        </fieldset>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="dlg-foot">
          <button className="btn" type="button" onClick={onClose}>Cancel</button>
          <button className="btn primary" type="button" disabled={busy || !list || !!error} onClick={() => void allow()}>{at === '.' ? 'Allow all of' : 'Allow'} “{here}”</button>
        </div>
      </div>
    </Modal>
  );
}
