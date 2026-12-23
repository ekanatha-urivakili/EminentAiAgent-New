import { useCallback, useEffect, useState } from 'react';
import { api, messageOf } from '../api/client';
import type { Conversation, SpaceFile, Thread, Usage } from '../api/types';
import { fileSize, saveFile, shortDate } from '../lib/util';
import { Icon } from '../shell/Icon';
import { ask, loadConvs, refreshConvs, toast } from '../state/app';
import { openChat } from '../state/chat';
import { Failure, SubPage } from './parts';

const KINDS: Record<string, string> = { attachment: 'In a chat', generated: 'Made by the app', cv: 'CV', space: 'In Space' };

export function Data() {
  const [usage, setUsage] = useState<Usage | null>(null);
  const [files, setFiles] = useState<SpaceFile[] | null>(null);
  const [error, setError] = useState('');
  const [exporting, setExporting] = useState('');
  const load = useCallback(async () => {
    try {
      const [used, stored] = await Promise.all([api<{ usage: Usage }>('/api/usage'), api<{ files: SpaceFile[] | null }>('/api/files')]);
      setUsage(used.usage);
      setFiles(stored.files ?? []);
      setError('');
    } catch (err) { setError(messageOf(err)); }
  }, []);
  useEffect(() => { void load(); }, [load]);

  const exportAll = async () => {
    setExporting('Reading your chats…');
    try {
      const chats: Conversation[] = [...await loadConvs(false), ...await loadConvs(true)];
      const all = [];
      for (const [i, c] of chats.entries()) {
        setExporting(`Reading chat ${i + 1} of ${chats.length}…`);
        const thread = c.active_branch_id ? await api<Thread>(`/api/branches/${c.active_branch_id}/messages`) : null;
        all.push({ title: c.title, created_at: c.created_at, updated_at: c.updated_at, archived: c.archived, messages: (thread?.messages ?? []).map((m) => ({ role: m.role, content: m.content, created_at: m.created_at })) });
      }
      await saveFile(new Blob([JSON.stringify({ exported_at: new Date().toISOString(), conversations: all }, null, 2)], { type: 'application/json' }), 'eminentai-chats.json');
    } catch (err) { toast('Could not export: ' + messageOf(err)); }
    setExporting('');
  };
  const removeAll = () => ask({
    title: 'Delete all chats?', ok: 'Delete all', danger: true, text: 'Every chat is removed for good, also archived ones, with their attachments and share links. Documents in Space stay.',
    run: async () => { await api('/api/conversations', 'DELETE'); await openChat(''); toast('All chats are deleted'); await Promise.all([refreshConvs(), load()]); },
  });
  const removeFile = (file: SpaceFile) => ask({
    title: 'Delete file?', ok: 'Delete', danger: true, text: `“${file.name}” is removed for good, also from the chats that use it.`,
    run: async () => { await api('/api/files/' + file.id, 'DELETE'); await load(); },
  });
  const numbers: [string, string | number][] = usage ? [
    ['Chats', usage.conversations], ['Archived chats', usage.archived_chats], ['Messages', usage.messages], ['Tokens written', usage.output_tokens],
    ['Projects', usage.projects], ['Documents in Space', usage.space_files], ['Pictures and videos', usage.uploads], ['Files take', fileSize(usage.storage_bytes)],
  ] : [];
  return (
    <SubPage title="Your data" note="What this app stores for you, on the machine that runs it.">
      {error && <Failure text={error} retry={() => void load()} />}
      {!usage && !error && <p className="muted" aria-busy="true">Loading…</p>}
      {usage && <dl className="numbers">{numbers.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{typeof value === 'number' ? value.toLocaleString() : value}</dd></div>)}</dl>}
      <section aria-label="Chats">
        <h2>Chats</h2>
        <div className="group">
          <button className="cell" type="button" disabled={!!exporting} onClick={() => void exportAll()}><Icon name="download" /><span className="cell-main"><b>Export all chats</b><small role="status">{exporting || 'Every chat as one JSON file. Pictures stay here. A single chat is exported from its menu.'}</small></span></button>
          <button className="cell danger" type="button" onClick={removeAll}><Icon name="trash" /><span className="cell-main"><b>Delete all chats</b><small>This cannot be undone</small></span></button>
        </div>
      </section>
      {files && <section aria-label="Files">
        <h2>Files</h2>
        {!files.length && <div className="card"><p className="muted">No files are stored.</p></div>}
        {files.length > 0 && <div className="group">{files.map((f) => (
          <div key={f.id} className="cell"><Icon name="file" />
            <span className="cell-main"><a href={'/api/files/' + f.id} target="_blank" rel="noopener"><b>{f.name}</b></a><small>{[KINDS[f.kind] ?? f.kind, fileSize(f.bytes), shortDate(f.created_at)].join(' · ')}</small></span>
            <button className="icon-btn" type="button" aria-label={'Delete ' + f.name} onClick={() => removeFile(f)}><Icon name="trash" size="sm" /></button></div>
        ))}</div>}
      </section>}
    </SubPage>
  );
}
