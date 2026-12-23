import { useCallback, useEffect, useState } from 'react';
import { messageOf } from '../api/client';
import type { Conversation } from '../api/types';
import { shortDate } from '../lib/util';
import { Icon } from '../shell/Icon';
import { changeConv, deleteConv, loadConvs, navigate, toast } from '../state/app';

export function Archive() {
  const [convs, setConvs] = useState<Conversation[] | null>(null);
  const [query, setQuery] = useState('');
  const [error, setError] = useState('');
  const load = useCallback(() => loadConvs(true).then((list) => { setConvs(list); setError(''); }, (err) => setError(messageOf(err))), []);
  useEffect(() => { void load(); }, [load]);
  const q = query.trim().toLowerCase();
  const shown = (convs ?? []).filter((c) => c.title.toLowerCase().includes(q));
  const restore = async (c: Conversation) => { if (await changeConv(c, { archived: false })) { toast('Back in your chats'); await load(); } };
  return (
    <div className="page page-wide" data-scroller="1">
      <button className="link-btn back-link only-narrow" type="button" onClick={() => navigate('/app/')}><Icon name="arrow-left" size="sm" />Chats</button>
      <h1>Archived chats</h1>
      <p className="muted">They are kept, but not in your list. Open one to read it or to go on.</p>
      {(convs?.length ?? 0) > 8 && <label className="search guide-search"><Icon name="search" size="sm" /><input type="search" value={query} placeholder="Find a chat" aria-label="Find an archived chat" onChange={(e) => setQuery(e.target.value)} /></label>}
      {error && <div className="callout danger" role="alert"><div className="stack-sm"><p>{error}</p><div><button className="btn sm" type="button" onClick={() => void load()}>Try again</button></div></div></div>}
      {!convs && !error && <p className="muted" aria-busy="true">Loading…</p>}
      {convs && !shown.length && <div className="card"><p className="muted">{q ? 'No matching chats.' : 'No archived chats.'}</p></div>}
      {shown.length > 0 && <div className="group">{shown.map((c) => (
        <div key={c.id} className="cell">
          <span className="cell-main"><a href={'/app/c/' + c.id} onClick={(e) => { if (e.metaKey || e.ctrlKey || e.shiftKey) return; e.preventDefault(); navigate('/app/c/' + c.id); }}><b>{c.title || 'New chat'}</b></a><small>{shortDate(c.updated_at)}</small></span>
          <button className="btn sm" type="button" aria-label={'Restore ' + (c.title || 'New chat')} onClick={() => void restore(c)}>Restore</button>
          <button className="icon-btn" type="button" aria-label={'Delete ' + (c.title || 'New chat')} onClick={() => deleteConv(c, () => void load())}><Icon name="trash" size="sm" /></button>
        </div>
      ))}</div>}
    </div>
  );
}
