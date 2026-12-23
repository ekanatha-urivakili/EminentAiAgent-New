import { useEffect, useMemo, useState } from 'react';
import type { Conversation, SearchHit } from '../api/types';
import { shortDate, withoutPictures } from '../lib/util';
import { MenuButton } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { app, ask, changeConv, deleteConv, navigate, routeOf, searchMessages } from '../state/app';
import { useStore } from '../state/store';

export const convMenu = (c: Conversation) => [
  { label: c.pinned_at ? 'Unpin' : 'Pin', icon: 'pin' as const, run: () => void changeConv(c, { pinned: !c.pinned_at }) },
  { label: 'Rename', icon: 'pencil' as const, run: () => ask({ title: 'Rename chat', text: '', ok: 'Rename', input: c.title, run: (title) => changeConv(c, { title }) }) },
  { label: 'Share', icon: 'share' as const, run: () => app.set({ shareId: c.id }) },
  { label: 'Archive', icon: 'archive' as const, run: () => { void changeConv(c, { archived: true }); if (routeOf(app.get().path).chat === c.id) navigate('/app/', true); } },
  { label: 'Delete', icon: 'trash' as const, danger: true, run: () => deleteConv(c) },
];

export function ChatList() {
  const convs = useStore(app, (s) => s.convs);
  const [query, setQuery] = useState('');
  const [hits, setHits] = useState<SearchHit[]>([]);
  const q = query.trim().toLowerCase();
  useEffect(() => {
    setHits([]);
    if (q.length < 3) return;
    let current = true;
    const timer = setTimeout(() => { searchMessages(q).then((found) => { if (current) setHits(found.slice(0, 8)); }, () => {}); }, 260);
    return () => { current = false; clearTimeout(timer); };
  }, [q]);
  const [pinned, recent] = useMemo(() => {
    const shown = (convs ?? []).filter((c) => !q || c.title.toLowerCase().includes(q));
    return [shown.filter((c) => c.pinned_at), shown.filter((c) => !c.pinned_at)];
  }, [convs, q]);
  const titles = useMemo(() => new Map((convs ?? []).map((c) => [c.id, c.title])), [convs]);
  return (
    <section className="chats" aria-label="Chats" data-scroller="1">
      <header className="list-head">
        <h1>Chats</h1>
        <button className="btn primary" type="button" onClick={() => navigate('/app/new')}><Icon name="plus" size="sm" />New chat</button>
      </header>
      <label className="search"><Icon name="search" size="sm" /><input type="search" placeholder="Search" aria-label="Search chats" value={query} onChange={(e) => setQuery(e.target.value)} /></label>
      {hits.length > 0 && <><h2>Messages</h2><ul>{hits.map((hit) => (
        <li key={hit.id}><a className="conv" href={'/app/c/' + hit.conversation_id} onClick={(e) => { e.preventDefault(); navigate('/app/c/' + hit.conversation_id); }}>
          <span className="cell-main"><b>{titles.get(hit.conversation_id) || 'Chat'}</b><small>{withoutPictures(hit.content, '[picture]').replace(/\s+/g, ' ').slice(0, 110)}</small></span></a></li>
      ))}</ul></>}
      {pinned.length > 0 && <><h2>Pinned</h2><ul>{pinned.map((c) => <Row key={c.id} conv={c} />)}</ul></>}
      <h2>Recent</h2>
      {convs === null ? <p className="muted" aria-busy="true">Loading…</p> : recent.length ? <ul>{recent.map((c) => <Row key={c.id} conv={c} />)}</ul>
        : <p className="muted">{q ? 'No matching chats.' : 'No chats yet.'}</p>}
    </section>
  );
}

function Row({ conv }: { conv: Conversation }) {
  const active = useStore(app, (s) => routeOf(s.path).chat === conv.id);
  const href = '/app/c/' + conv.id;
  return (
    <li>
      <a className="conv" href={href} aria-current={active ? 'page' : undefined} onClick={(e) => { if (e.metaKey || e.ctrlKey || e.shiftKey) return; e.preventDefault(); navigate(href); }}>
        {conv.generating && <span className="dot" role="img" aria-label="Replying" />}
        <span className="conv-title">{conv.title || 'New chat'}</span><time dateTime={conv.updated_at}>{shortDate(conv.updated_at)}</time>
      </a>
      <MenuButton label={'Options for ' + (conv.title || 'chat')} items={convMenu(conv)} />
    </li>
  );
}
