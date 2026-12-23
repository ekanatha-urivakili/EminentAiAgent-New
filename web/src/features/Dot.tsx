import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, messageOf } from '../api/client';
import type { Note } from '../api/types';
import { shortDate } from '../lib/util';
import { Modal } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { app, navigate, toast } from '../state/app';
import { useStore } from '../state/store';

const PLACES: Record<string, string> = { jobs: '/app/jobs', agent_run: '/app/agents' };

export function Dot() {
  const unread = useStore(app, (s) => s.unread);
  const [notes, setNotes] = useState<Note[] | null>(null);
  const [error, setError] = useState('');
  const [adding, setAdding] = useState(false);
  const load = useCallback(async () => {
    try {
      const all = await api<{ notifications: Note[] | null; unread: number }>('/api/notifications');
      setNotes(all.notifications ?? []);
      app.set({ unread: all.unread });
      setError('');
    } catch (err) { setError(messageOf(err)); }
  }, []);
  useEffect(() => { void load(); }, [load]);
  const change = async (path: string, method: string, body?: unknown) => { try { await api('/api/notifications' + path, method, body); await load(); } catch (err) { toast(messageOf(err)); } };
  return (
    <div className="page page-wide" data-scroller="1">
      <button className="link-btn back-link" type="button" onClick={() => navigate('/app/more')}><Icon name="arrow-left" size="sm" />More</button>
      <div className="page-head-row">
        <div><h1>Dot</h1><p className="muted">Notes to yourself, and from the app. Unread ones are counted on the More tab.</p></div>
        <button className="btn sm primary" type="button" onClick={() => setAdding(true)}><Icon name="plus" size="sm" />New note</button>
      </div>
      {adding && <NewNote onClose={() => setAdding(false)} onSaved={load} />}
      {error && <div className="callout danger" role="alert"><div className="stack-sm"><p>{error}</p><div><button className="btn sm" type="button" onClick={() => void load()}>Try again</button></div></div></div>}
      {!notes && !error && <p className="muted" aria-busy="true">Loading…</p>}
      {notes?.length === 0 && <div className="card"><p className="muted">No notes yet.</p></div>}
      {!!notes?.length && <>
        {unread > 0 && <p><button className="link-btn" type="button" onClick={() => void change('/read-all', 'POST')}><Icon name="check" size="sm" />Mark all as read</button></p>}
        <div className="group">{notes.map((n) => (
          <div key={n.id} className="cell">
            <button className="icon-btn" type="button" aria-label={`${n.read_at ? 'Mark as unread' : 'Mark as read'}: ${n.title}`} aria-pressed={!n.read_at} onClick={() => void change(`/${n.id}/read`, 'PATCH', { read: !n.read_at })}><Icon name={n.read_at ? 'check' : 'dot'} /></button>
            <span className="cell-main"><b>{n.title}</b>{n.body && <small className="lines">{n.body}</small>}<small>{shortDate(n.created_at)}{n.read_at ? '' : ' · Unread'}</small></span>
            {n.resource_type && PLACES[n.resource_type] && <button className="btn sm" type="button" onClick={() => { if (!n.read_at) void change(`/${n.id}/read`, 'PATCH', { read: true }); navigate(PLACES[n.resource_type!]!); }}>Open</button>}
            <button className="icon-btn" type="button" aria-label={'Delete ' + n.title} onClick={() => void change('/' + n.id, 'DELETE')}><Icon name="trash" size="sm" /></button>
          </div>
        ))}</div>
      </>}
    </div>
  );
}

function NewNote({ onClose, onSaved }: { onClose(): void; onSaved(): Promise<void> }) {
  const [title, setTitle] = useState('');
  const [body, setBody] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !title.trim()) return;
    setBusy(true);
    try { await api('/api/notifications', 'POST', { title: title.trim(), body: body.trim() }); onClose(); await onSaved(); }
    catch (err) { setError(messageOf(err)); setBusy(false); }
  };
  return (
    <Modal title="New note" onClose={onClose}>
      <form className="dlg" onSubmit={submit}>
        <h2>New note</h2>
        <label className="field">Title<input className="input" value={title} onChange={(e) => setTitle(e.target.value)} maxLength={140} required autoFocus /></label>
        <label className="field">Details<textarea className="input area" rows={4} value={body} onChange={(e) => setBody(e.target.value)} maxLength={1000} placeholder="Optional" /></label>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="dlg-foot"><button className="btn" type="button" onClick={onClose}>Cancel</button><button className="btn primary" type="submit" disabled={busy || !title.trim()}>Save</button></div>
      </form>
    </Modal>
  );
}
