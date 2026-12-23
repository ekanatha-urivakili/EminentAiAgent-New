import { useEffect, useState, type ComponentType } from 'react';
import { Agents } from '../features/Agents';
import { Archive } from '../features/Archive';
import { Auth } from '../features/Auth';
import { ChatList } from '../features/ChatList';
import { ChatView } from '../features/ChatView';
import { Create } from '../features/Create';
import { Dot } from '../features/Dot';
import { Guide } from '../features/Guide';
import { More } from '../features/More';
import { ProjectPage } from '../features/Projects';
import { Space } from '../features/Space';
import { applyUpdate } from '../pwa';
import { app, routeOf, sharedToken, start, type Route } from '../state/app';
import { chat } from '../state/chat';
import { useStore } from '../state/store';
import { Dialogs } from './Dialogs';
import { Icon } from './Icon';
import { later } from './later';
import { Sidebar, TabBar } from './Navigation';

// Seldom opened, so they do not make the start slower.
const Data = later(() => import('../features/Data').then((m) => m.Data));
const Inbox = later(() => import('../features/Inbox').then((m) => m.Inbox));
const Jobs = later(() => import('../features/Jobs').then((m) => m.Jobs));
const Logs = later(() => import('../features/Logs').then((m) => m.Logs));
const Plugins = later(() => import('../features/Plugins').then((m) => m.Plugins));
const Security = later(() => import('../features/Security').then((m) => m.Security));
const Settings = later(() => import('../features/Settings').then((m) => m.Settings));
const Shared = later<{ token: string }>(() => import('../features/Shared').then((m) => m.Shared));

const PAGES: Partial<Record<NonNullable<Route['page']>, ComponentType>> = { guide: Guide, dot: Dot, plugins: Plugins, logs: Logs, settings: Settings, security: Security, data: Data, inbox: Inbox, jobs: Jobs };

export function App() {
  const phase = useStore(app, (s) => s.phase);
  const theme = useStore(app, (s) => s.toast);
  const [token] = useState(sharedToken);
  return (
    <>
      {token ? <Shared token={token} /> : phase === 'ready' ? <Shell /> : phase === 'signed-out' ? <Auth /> : <Waiting phase={phase} />}
      <Dialogs />
      <div className={'toast' + (theme ? ' show' : '')} role="status">{theme}</div>
    </>
  );
}

function Shell() {
  const route = routeOf(useStore(app, (s) => s.path));
  const Page = (route.page && PAGES[route.page]) || More;
  const inChat = route.tab === 'chats' && !!route.chat;
  const chats = route.tab === 'chats' && (inChat || (!route.project && !route.page));
  useEffect(() => { document.getElementById('main')?.focus({ preventScroll: true }); }, [route.tab, route.page, route.project, inChat]);
  return (
    <div className={'app' + (inChat ? ' in-chat' : '')}>
      <Sidebar />
      <main id="main" tabIndex={-1}>
        <UpdateBanner />
        {chats && !inChat && <div className="only-narrow"><ChatList /></div>}
        {chats && <div className={'chat-slot' + (inChat ? '' : ' only-wide')}><ChatView id={route.chat === 'new' || route.chat === 'temporary' ? '' : route.chat ?? ''} project={route.project} temporary={route.chat === 'temporary'} /></div>}
        {route.tab === 'chats' && !chats && (route.page === 'archive' ? <Archive /> : <ProjectPage key={route.project} id={route.project!} />)}
        {route.tab === 'agents' && <Agents />}
        {route.tab === 'space' && <Space />}
        {route.tab === 'more' && <Page />}
        {route.tab === 'create' && <Create />}
      </main>
      <TabBar />
    </div>
  );
}

function UpdateBanner() {
  const ready = useStore(app, (s) => s.updateReady);
  const busy = useStore(chat, (s) => s.busy);
  const jobs = useStore(app, (s) => s.jobs);
  if (!ready || busy || jobs) return null;
  return <div className="banner" role="status"><span>A new version is ready.</span><button className="btn sm" type="button" onClick={applyUpdate}>Reload</button></div>;
}

function Waiting({ phase }: { phase: 'starting' | 'unreachable' | 'no-accounts' }) {
  useEffect(() => {
    if (phase !== 'unreachable') return;
    const timer = setInterval(() => { if (!document.hidden) void start(); }, 5000);
    return () => clearInterval(timer);
  }, [phase]);
  if (phase === 'starting') return <div className="waiting" aria-busy="true"><span className="spinner" role="img" aria-label="Starting" /></div>;
  return (
    <main className="waiting">
      <div className="logo"><Icon name="spark" /></div>
      {phase === 'unreachable' ? <>
        <h1>Your Mac cannot be reached</h1>
        <p>EminentAI runs on your Mac. Check that it is awake, that the app is started, and that this device is online. This page connects by itself.</p>
        {/* A full load, because a sign-in page of the tunnel can only show itself that way. */}
        <button className="btn primary" type="button" onClick={() => location.reload()}>Try again</button>
      </> : <>
        <h1>This gateway has no accounts</h1>
        <p>The new app needs a database. The classic page works without one.</p>
        <a className="btn primary" href="/?from=app">Open the classic page</a>
      </>}
    </main>
  );
}
