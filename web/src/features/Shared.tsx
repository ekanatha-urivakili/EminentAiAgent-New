import { useEffect, useState } from 'react';
import type { Shared as SharedChat } from '../api/types';
import { readReply } from '../api/client';
import { Markdown } from '../markdown/Markdown';
import { Icon } from '../shell/Icon';

/** The frozen copy of a chat, for anyone with the link. It reads nothing else, and needs no account. */
export function Shared({ token }: { token: string }) {
  const [copy, setCopy] = useState<SharedChat | null>(null);
  const [gone, setGone] = useState(false);
  useEffect(() => {
    document.title = 'Shared chat · EminentAI';
    readReply<SharedChat>(fetch('/api/shared/' + encodeURIComponent(token), { credentials: 'omit' }), true).then(setCopy, () => setGone(true));
    return () => { document.title = 'EminentAI'; };
  }, [token]);
  return (
    <div className="shared">
      <main className="thread">
        <header className="shared-head"><h1>{gone ? 'This link is not available' : copy ? copy.title || 'Shared chat' : 'Shared chat'}</h1>
          <p className="muted small">{gone ? 'The owner may have stopped sharing it, or this device cannot reach the app.' : copy ? 'A copy made on ' + new Date(copy.created_at).toLocaleString() + '. Later messages are not in it.' : 'Loading…'}</p></header>
        {copy?.messages.map((m, i) => (
          <article key={i} className={'msg ' + (m.role === 'user' ? 'user' : 'assistant')} aria-label={m.role === 'user' ? 'Question' : 'EminentAI'}>
            {!!m.files?.length && <div className="files">{m.files.map((name, n) => <div key={n} className="file"><Icon name="file" /><span>{name}</span></div>)}</div>}
            {m.role === 'user' ? <div className="bubble"><Markdown text={m.content} /></div> : <Markdown text={m.content} />}
          </article>
        ))}
      </main>
    </div>
  );
}
