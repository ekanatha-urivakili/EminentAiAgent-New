import { useStore } from '../state/store';
import { app } from '../state/app';
import { Icon, type IconName } from '../shell/Icon';

interface Entry { label: string; hint: string; icon: IconName; view?: string }

/** What this app does not have yet. "from" keeps the classic page open; without it, that address leads here. */
export function Links({ entries }: { entries: Entry[] }) {
  const unread = useStore(app, (s) => s.unread);
  return (
    <div className="group">
      {entries.map((e) => (
        <a key={e.label} className="cell" href={`/?from=app${e.view ? '&view=' + e.view : ''}`}>
          <Icon name={e.icon} /><span className="cell-main"><b>{e.label}</b><small>{e.hint}</small></span>
          {e.view === 'dot' && unread > 0 && <b className="badge">{unread}</b>}<Icon name="chevron-r" size="sm" />
        </a>
      ))}
    </div>
  );
}
