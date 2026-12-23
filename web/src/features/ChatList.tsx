import { useEffect, useMemo, useState, type MouseEvent } from 'react';
import { api, messageOf } from '../api/client';
import type { Conversation, Project, SearchHit, Thread } from '../api/types';
import { saveFile, shortDate, withoutPictures } from '../lib/util';
import { MenuButton } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { app, ask, changeConv, deleteConv, navigate, routeOf, searchMessages, toast } from '../state/app';
import { useStore } from '../state/store';
import { projectMenu } from './Projects';

async function exportConv(c: Conversation): Promise<void> {
  try {
    const { messages } = await api<Thread>(`/api/branches/${c.active_branch_id ?? c.id}/messages`);
    const text = `# ${c.title || 'New chat'}\n\n` + (messages ?? []).map((m) => `### ${m.role === 'user' ? 'You' : 'EminentAI'}\n\n${m.content}`).join('\n\n') + '\n';
    const name = (c.title || 'chat').replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-+|-+$/g, '').slice(0, 60) || 'chat';
    await saveFile(new Blob([text], { type: 'text/markdown' }), name + '.md');
  } catch (err) { toast('Could not export: ' + messageOf(err)); }
}

export const convMenu = (c: Conversation) => [
  { label: c.pinned_at ? 'Unpin' : 'Pin', icon: 'pin' as const, run: () => void changeConv(c, { pinned: !c.pinned_at }) },
  { label: 'Rename', icon: 'pencil' as const, run: () => ask({ title: 'Rename chat', text: '', ok: 'Rename', input: c.title, run: async (title) => { await changeConv(c, { title }); } }) },
  { label: 'Share', icon: 'share' as const, run: () => app.set({ shareId: c.id }) },
  { label: 'Export', icon: 'download' as const, run: () => void exportConv(c) },
  { label: 'Move to project', icon: 'folder' as const, run: () => app.set({ moving: c }) },
  c.archived ? { label: 'Restore', icon: 'archive' as const, run: () => void changeConv(c, { archived: false }) }
    : { label: 'Archive', icon: 'archive' as const, run: () => { void changeConv(c, { archived: true }); if (routeOf(app.get().path).chat === c.id) navigate('/app/', true); } },
  { label: 'Delete', icon: 'trash' as const, danger: true, run: () => deleteConv(c) },
];

export function ChatList() {
  const convs = useStore(app, (s) => s.convs);
  const projects = useStore(app, (s) => s.projects);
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
      <div className="list-sec"><h2>Projects</h2><button className="icon-btn" type="button" aria-label="New project" onClick={() => app.set({ projectForm: {} })}><Icon name="plus" size="sm" /></button></div>
      <ul>{(projects ?? []).filter((p) => !q || p.name.toLowerCase().includes(q)).map((p) => <ProjectRow key={p.id} project={p} />)}</ul>
      <h2>Recent</h2>
      {convs === null ? <p className="muted" aria-busy="true">Loading…</p> : recent.length ? <ul>{recent.map((c) => <Row key={c.id} conv={c} />)}</ul>
        : <p className="muted">{q ? 'No matching chats.' : 'No chats yet.'}</p>}
      <ul className="list-end"><li><Go to="/app/archive"><Icon name="archive" size="sm" /><span className="conv-title muted">Archived chats</span></Go></li></ul>
    </section>
  );
}

/** A link of the list. With a key held down, the browser opens another tab or window. */
function Go({ to, children }: { to: string; children: React.ReactNode }) {
  const active = useStore(app, (s) => s.path === to);
  const open = (e: MouseEvent) => { if (e.metaKey || e.ctrlKey || e.shiftKey) return; e.preventDefault(); navigate(to); };
  return <a className="conv" href={to} aria-current={active ? 'page' : undefined} onClick={open}>{children}</a>;
}

function ProjectRow({ project }: { project: Project }) {
  const chats = useStore(app, (s) => s.convs?.filter((c) => c.project_id === project.id).length ?? 0);
  return (
    <li>
      <Go to={'/app/p/' + project.id}><Icon name="folder" size="sm" /><span className="conv-title">{project.name}</span>{chats > 0 && <small className="muted" aria-label={chats === 1 ? '1 chat' : `${chats} chats`}>{chats}</small>}</Go>
      <MenuButton label={'Options for ' + project.name} items={projectMenu(project)} />
    </li>
  );
}

export function Row({ conv }: { conv: Conversation }) {
  return (
    <li>
      <Go to={'/app/c/' + conv.id}>
        {conv.generating && <span className="dot" role="img" aria-label="Replying" />}
        <span className="conv-title">{conv.title || 'New chat'}</span><time dateTime={conv.updated_at}>{shortDate(conv.updated_at)}</time>
      </Go>
      <MenuButton label={'Options for ' + (conv.title || 'chat')} items={convMenu(conv)} />
    </li>
  );
}
