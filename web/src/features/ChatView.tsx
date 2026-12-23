import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { MenuButton } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { app, currentModel, navigate, providerOf } from '../state/app';
import { answerAgain, chat, live, openChat } from '../state/chat';
import { useStore } from '../state/store';
import { convMenu } from './ChatList';
import { Composer } from './Composer';
import { LiveMessage, MessageView } from './Message';

export function ChatView({ id }: { id: string }) {
  useEffect(() => { void openChat(id); }, [id]);
  const { conv, messages, loading, missing, busy, error } = useStore(chat, (s) => s);
  const writing = useStore(live, (s) => s.on);
  const listed = useStore(app, (s) => s.convs?.find((c) => c.id === conv?.id));
  const shown = listed ?? conv;
  const last = messages.at(-1);
  const { scroller, content, away, toEnd } = useFollow(id, messages.length + (writing ? 1 : 0));
  return (
    <section className="chat" aria-label={shown?.title || 'New chat'}>
      <header className="chat-head">
        <button className="icon-btn only-narrow" type="button" aria-label="Back to chats" onClick={() => navigate('/app/')}><Icon name="arrow-left" /></button>
        <h1>{shown ? shown.title || 'New chat' : 'New chat'}</h1>
        {shown && <MenuButton label="Chat options" items={convMenu(shown)} />}
        <button className="icon-btn" type="button" aria-label="New chat" onClick={() => navigate('/app/new')}><Icon name="compose" /></button>
      </header>
      <div className="scroll" ref={scroller} data-scroller="1">
        <div className="thread" ref={content}>
          {loading && <span className="spinner" role="img" aria-label="Loading" />}
          {missing && <div className="notice" role="alert"><p>{missing}</p><button className="btn" type="button" onClick={() => navigate('/app/', true)}>Back to chats</button></div>}
          {!loading && !missing && !messages.length && !busy && <Welcome />}
          {messages.map((m, i) => <MessageView key={m.id} m={m} question={messages[i - 1]?.content} />)}
          {writing && <LiveMessage />}
          {!busy && last?.role === 'user' && (
            <div className={'retry' + (error ? ' error' : '')} role="status"><span>{error || 'There is no reply to this message.'}</span>
              <button className="btn sm" type="button" onClick={() => void answerAgain(last)}><Icon name="refresh" size="sm" />Try again</button></div>
          )}
        </div>
      </div>
      {away && <button className="jump" type="button" aria-label="Go to the newest message" onClick={toEnd}><Icon name="chevron" /></button>}
      {!missing && <Composer onSend={toEnd} />}
    </section>
  );
}

function Welcome() {
  const name = useStore(app, (s) => s.name).trim().split(/\s+/)[0];
  const model = useStore(app, () => currentModel());
  const provider = useStore(app, () => providerOf(model));
  return (
    <div className="welcome"><h2>{name ? `Hi ${name}, what can I help with?` : 'What can I help with?'}</h2>
      <p className="muted">{provider ? `Your messages are sent to ${provider} for a reply.` : model ? 'Chats stay on your own hardware.' : ''}</p>
      <p className="welcome-links"><button className="link-btn" type="button" onClick={() => navigate('/app/guide')}>Read the Guide &amp; FAQs</button></p>
    </div>
  );
}

/** Stays at the end while a reply grows, until the person scrolls up. */
function useFollow(id: string, count: number) {
  const scroller = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const [away, setAway] = useState(false);
  const toEnd = useCallback(() => {
    following.current = true;
    const el = scroller.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);
  useLayoutEffect(toEnd, [id, toEnd]);
  useLayoutEffect(() => { if (following.current) toEnd(); }, [count, toEnd]);
  useEffect(() => {
    const el = scroller.current;
    const inner = content.current;
    if (!el || !inner) return;
    let top = el.scrollTop;
    const onScroll = () => {
      const left = el.scrollHeight - el.scrollTop - el.clientHeight;
      if (left < 24) following.current = true;
      else if (el.scrollTop < top) following.current = false;
      top = el.scrollTop;
      setAway(left > 220);
    };
    el.addEventListener('scroll', onScroll, { passive: true });
    // Also when a picture has loaded or the keyboard opens.
    const watch = new ResizeObserver(() => { if (following.current) toEnd(); else onScroll(); });
    watch.observe(inner);
    watch.observe(el);
    return () => { el.removeEventListener('scroll', onScroll); watch.disconnect(); };
  }, [toEnd]);
  return { scroller, content, away, toEnd };
}
