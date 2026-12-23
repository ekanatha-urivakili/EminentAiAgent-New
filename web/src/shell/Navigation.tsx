import { useEffect, useState, type MouseEvent } from 'react';
import { ChatList } from '../features/ChatList';
import { app, openTab, routeOf, tabRoot, TABS, type Tab } from '../state/app';
import { useStore } from '../state/store';
import { Icon, type IconName } from './Icon';

const LOOK: Record<Tab, { label: string; icon: IconName }> = {
  chats: { label: 'Chats', icon: 'compose' }, create: { label: 'Create', icon: 'image' }, agents: { label: 'Agents', icon: 'cpu' },
  space: { label: 'Space', icon: 'space' }, more: { label: 'More', icon: 'grid' },
};

function TabLink({ tab, current }: { tab: Tab; current: Tab }) {
  const unread = useStore(app, (s) => s.unread);
  const go = (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button) return; // a new browser tab or window
    e.preventDefault();
    openTab(tab);
  };
  return (
    <a href={tabRoot(tab)} onClick={go} aria-current={tab === current ? 'page' : undefined}>
      <Icon name={LOOK[tab].icon} /><span>{LOOK[tab].label}</span>
      {tab === 'more' && unread > 0 && <b className="badge" aria-label={`${unread} unread`}>{unread > 99 ? '99+' : unread}</b>}
    </a>
  );
}

const useTab = () => routeOf(useStore(app, (s) => s.path)).tab;

/** Floats over the content on a phone. It gets smaller while the content moves down, as in iOS 26. */
export function TabBar() {
  const current = useTab();
  const [small, setSmall] = useState(false);
  useEffect(() => {
    setSmall(false);
    const seen = new WeakMap<EventTarget, number>();
    const onScroll = (e: Event) => {
      const el = e.target;
      if (!(el instanceof HTMLElement) || !el.dataset.scroller) return;
      const before = seen.get(el) ?? el.scrollTop;
      if (Math.abs(el.scrollTop - before) < 12 && el.scrollTop > 0) return;
      seen.set(el, el.scrollTop);
      setSmall(el.scrollTop > before && el.scrollTop > 40 && el.scrollHeight - el.scrollTop - el.clientHeight > 40);
    };
    document.addEventListener('scroll', onScroll, { capture: true, passive: true }); // scroll does not bubble
    return () => document.removeEventListener('scroll', onScroll, { capture: true });
  }, [current]);
  return <nav className={'tabbar' + (small ? ' small' : '')} aria-label="Main">{TABS.map((t) => <TabLink key={t} tab={t} current={current} />)}</nav>;
}

export function Sidebar() {
  const current = useTab();
  return (
    <div className="sidebar">
      <nav aria-label="Main">{TABS.map((t) => <TabLink key={t} tab={t} current={current} />)}</nav>
      <ChatList />
    </div>
  );
}
