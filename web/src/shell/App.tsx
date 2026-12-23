import { useEffect } from 'react';
import { Agents } from '../features/Agents';
import { Auth } from '../features/Auth';
import { ChatList } from '../features/ChatList';
import { ChatView } from '../features/ChatView';
import { classicViews, Classic } from '../features/Classic';
import { Guide } from '../features/Guide';
import { More } from '../features/More';
import { Space } from '../features/Space';
import { applyUpdate } from '../pwa';
import { app, routeOf, start } from '../state/app';
import { chat } from '../state/chat';
import { useStore } from '../state/store';
import { Dialogs } from './Dialogs';
import { Icon } from './Icon';
import { Sidebar, TabBar } from './Navigation';

export function App() {
  const phase = useStore(app, (s) => s.phase);
  const theme = useStore(app, (s) => s.toast);
  return (
    <>
      {phase === 'ready' ? <Shell /> : phase === 'signed-out' ? <Auth /> : <Waiting phase={phase} />}
      <Dialogs />
      <div className={'toast' + (theme ? ' show' : '')} role="status">{theme}</div>
    </>
  );
}

function Shell() {
  const route = routeOf(useStore(app, (s) => s.path));
  const inChat = route.tab === 'chats' && !!route.chat;
  useEffect(() => { document.getElementById('main')?.focus({ preventScroll: true }); }, [route.tab, inChat]);
  return (
    <div className={'app' + (inChat ? ' in-chat' : '')}>
      <Sidebar />
      <main id="main" tabIndex={-1}>
        <UpdateBanner />
        {route.tab === 'chats' && !route.chat && <div className="only-narrow"><ChatList /></div>}
        {route.tab === 'chats' && <div className={'chat-slot' + (inChat ? '' : ' only-wide')}><ChatView id={route.chat === 'new' ? '' : route.chat ?? ''} /></div>}
        {route.tab === 'agents' && <Agents />}
        {route.tab === 'space' && <Space />}
        {route.tab === 'more' && (route.page === 'guide' ? <Guide /> : <More />)}
        {route.tab in classicViews && <Classic tab={route.tab as keyof typeof classicViews} />}
      </main>
      <TabBar />
    </div>
  );
}

function UpdateBanner() {
  const ready = useStore(app, (s) => s.updateReady);
  const busy = useStore(chat, (s) => s.busy);
  if (!ready || busy) return null;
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
        <a className="btn primary" href="/">Open the classic page</a>
      </>}
    </main>
  );
}
