import { useStore } from '../state/store';
import { app } from '../state/app';
import { Icon, type IconName } from '../shell/Icon';

interface Entry { label: string; hint: string; icon: IconName; view?: string; prompt?: string; href?: string }

// What this app does not have yet. The classic page opens at the right place and leads back.
export const classicViews: Record<'create' | 'agents' | 'space', { title: string; text: string; entries: Entry[] }> = {
  create: {
    title: 'Create', text: 'Pictures, GIFs and videos, made on your Mac.',
    entries: [
      { label: 'Picture', hint: 'Describe it, or change a photo', icon: 'image', prompt: '/generate-image ' },
      { label: 'In the style of', hint: 'New pictures in the look of your examples', icon: 'spark', prompt: '/style-images ' },
      { label: 'GIF', hint: 'Up to three loops of about 2 seconds', icon: 'refresh', prompt: '/generate-gifs ' },
      { label: 'Remix a set', hint: 'From pictures or a link, in another theme', icon: 'grid', prompt: '/remix-images ' },
      { label: 'Video', hint: 'A 5 second portrait clip', icon: 'arrow-up', prompt: '/generate-video ' },
      { label: 'Carousel Studio', hint: 'Slides for Instagram', icon: 'copy', href: '/carousel' },
    ],
  },
  agents: { title: 'Agents', text: 'Agents work on your project and ask before they change something.', entries: [{ label: 'Open Agents', hint: 'Start a run, or decide about a waiting step', icon: 'cpu', view: 'agents' }] },
  space: { title: 'Space', text: 'Documents that you use in more than one chat.', entries: [{ label: 'Open Space', hint: 'Upload, find and delete files', icon: 'folder', view: 'space' }] },
};

const hrefOf = (e: Entry) => e.href ?? `/?${new URLSearchParams({ from: 'app', ...(e.view ? { view: e.view } : {}), ...(e.prompt ? { prompt: e.prompt } : {}) })}`;

export function Links({ entries }: { entries: Entry[] }) {
  const unread = useStore(app, (s) => s.unread);
  return (
    <div className="group">
      {entries.map((e) => (
        <a key={e.label} className="cell" href={hrefOf(e)}>
          <Icon name={e.icon} /><span className="cell-main"><b>{e.label}</b><small>{e.hint}</small></span>
          {e.view === 'dot' && unread > 0 && <b className="badge">{unread}</b>}<Icon name="chevron-r" size="sm" />
        </a>
      ))}
    </div>
  );
}

export function Classic({ tab }: { tab: keyof typeof classicViews }) {
  const view = classicViews[tab];
  return (
    <div className="page" data-scroller="1">
      <h1>{view.title}</h1>
      <p className="muted">{view.text}</p>
      <Links entries={view.entries} />
      <p className="muted small">This part still opens in the classic page. “Back to the app” brings you here again.</p>
    </div>
  );
}
