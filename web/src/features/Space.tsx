import { useCallback, useEffect, useRef, useState } from 'react';
import { api, messageOf } from '../api/client';
import type { SpaceFile } from '../api/types';
import { fileSize, readAsDataURL, shortDate } from '../lib/util';
import { Icon } from '../shell/Icon';
import { app, ask, toast } from '../state/app';
import { askAbout } from '../state/chat';
import { useStore } from '../state/store';
import { ProjectFolders } from './Folders';

export function Space() {
  return (
    <div className="page page-wide" data-scroller="1">
      <h1>Space</h1>
      <p className="muted">The project folders that agents may use, and documents for more than one chat.</p>
      <ProjectFolders />
      <Documents />
    </div>
  );
}

/** project: only its documents, and new ones become part of it. */
export function Documents({ project = '' }: { project?: string }) {
  const projects = useStore(app, (s) => s.projects);
  const [files, setFiles] = useState<SpaceFile[] | null>(null);
  const [query, setQuery] = useState('');
  const [error, setError] = useState('');
  const [uploading, setUploading] = useState('');
  const picker = useRef<HTMLInputElement>(null);
  const asked = useRef(0);

  const load = useCallback(async (q: string) => {
    const mine = ++asked.current; // an earlier search can answer later
    try {
      const found = (await api<{ files: SpaceFile[] | null }>(`/api/files?kind=space&project_id=${project}&q=${encodeURIComponent(q)}`)).files ?? [];
      if (mine === asked.current) { setFiles(found); setError(''); }
    } catch (err) { if (mine === asked.current) setError(messageOf(err)); }
  }, [project]);
  useEffect(() => { const timer = setTimeout(() => void load(query.trim()), query ? 250 : 0); return () => clearTimeout(timer); }, [query, load]);

  const upload = async (list: File[]) => {
    for (const file of list) {
      const most = /\.(pdf|docx?)$/i.test(file.name) ? 10 : 1;
      if (file.size > most * 1024 * 1024) { toast(`${file.name} exceeds ${most} MB.`); continue; }
      setUploading(file.name);
      try {
        const data = await readAsDataURL(file);
        const saved = await api<{ name: string; truncated: boolean }>('/api/files', 'POST', { name: file.name, data: data.slice(data.indexOf(',') + 1), kind: 'space', project_id: project });
        toast(saved.truncated ? `Saved only the beginning of ${saved.name}, it is too long.` : `Saved ${saved.name}`);
      } catch (err) { toast(`${file.name}: ${messageOf(err)}`); }
    }
    setUploading('');
    await load(query.trim());
  };
  const remove = (file: SpaceFile) => ask({
    title: 'Delete document?', ok: 'Delete', danger: true, text: `“${file.name}” is removed for good, also from the chats that use it.`,
    run: async () => { await api('/api/files/' + file.id, 'DELETE'); await load(query.trim()); },
  });

  return (
    <section aria-label="Documents" onDragOver={(e) => e.preventDefault()} onDrop={(e) => { e.preventDefault(); void upload([...e.dataTransfer.files]); }}>
      <div className="page-head-row">
        <div><h2>Documents</h2><p className="muted small">{project ? 'For the chats of this project. A chat reads one after you press Use in chat.' : 'PDF, Word and text, stored in this app. Your Mac\'s folders are not touched.'}</p></div>
        <input ref={picker} type="file" multiple hidden aria-label="Choose documents" accept=".pdf,.doc,.docx,.txt,.md,.csv,.json,.yaml,.yml,.xml,.log,text/*" onChange={(e) => { void upload([...(e.target.files ?? [])]); e.target.value = ''; }} />
        <button className="btn sm" type="button" disabled={!!uploading} onClick={() => picker.current?.click()}><Icon name="plus" size="sm" />{uploading ? 'Uploading…' : 'Upload'}</button>
      </div>
      {(query || (files?.length ?? 0) > 0) && <label className="search guide-search"><Icon name="search" size="sm" /><input type="search" value={query} placeholder="Find a document" aria-label="Find a document" onChange={(e) => setQuery(e.target.value)} /></label>}
      {error && <div className="callout danger" role="alert"><div className="stack-sm"><b>The documents could not be loaded</b><p className="small">{error}</p><div><button className="btn sm" type="button" onClick={() => void load(query.trim())}>Try again</button></div></div></div>}
      {!error && files?.length === 0 && <div className="card"><p className="muted">{query ? 'No document has this name.' : 'No documents yet.'}</p></div>}
      {!error && !!files?.length && (
        <div className="group">
          {files.map((f) => (
            <div key={f.id} className="cell">
              <Icon name="file" />
              <span className="cell-main"><a href={'/api/files/' + f.id} target="_blank" rel="noopener"><b>{f.name}</b></a><small>{[fileSize(f.bytes), shortDate(f.created_at), !project && projects?.find((p) => p.id === f.project_id)?.name].filter(Boolean).join(' · ')}</small></span>
              <button className="btn sm" type="button" aria-label={'Use in chat: ' + f.name} onClick={() => void askAbout({ id: f.id, name: f.name }, project)}>Use in chat</button>
              <button className="icon-btn" type="button" aria-label={'Delete ' + f.name} onClick={() => remove(f)}><Icon name="trash" size="sm" /></button>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
