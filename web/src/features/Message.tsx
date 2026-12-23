import { memo, useEffect, useState } from 'react';
import type { Message } from '../api/types';
import { isMediaRequest } from '../lib/media';
import { copyText, withoutPictures } from '../lib/util';
import { Markdown } from '../markdown/Markdown';
import { MenuButton } from '../shell/Dialogs';
import { Icon, type IconName } from '../shell/Icon';
import { app, currentModel, labelOf, toast } from '../state/app';
import { answerAgain, chat, deleteMessage, editMessage, live, rate, showVersion, type JobState } from '../state/chat';
import { useStore } from '../state/store';
import { speak, voice } from '../state/voice';

export const MessageView = memo(function MessageView({ m, question }: { m: Message; question?: string }) {
  const [editing, setEditing] = useState(false);
  const notice = useStore(chat, (s) => s.notices[m.id]);
  const expand = useStore(app, (s) => s.prefs.expand_thinking);
  if (editing) return <EditBox m={m} close={() => setEditing(false)} />;
  const user = m.role === 'user';
  const stopped = m.status === 'interrupted' ? 'Stopped before finishing.' : m.status === 'failed' ? 'Failed before finishing.' : '';
  const note = user ? '' : [stopped, notice].filter(Boolean).join(' ');
  return (
    <article className={'msg ' + (user ? 'user' : 'assistant')} aria-label={user ? 'You' : 'EminentAI'}>
      {!!m.files?.length && <div className="files">{m.files.map((f, i) => (f.id ? <a key={f.id} className="file" href={'/api/files/' + f.id} target="_blank" rel="noopener"><Icon name="file" /><span>{f.name}</span></a>
        : <div key={i} className="file"><Icon name="file" /><span>{f.name}</span></div>))}</div>}
      {!user && m.thinking && <details className="thinking" open={expand}><summary>Thinking</summary><div>{m.thinking}</div></details>}
      {m.content && (user ? <div className="bubble"><Markdown text={m.content} /></div> : <Markdown text={m.content} />)}
      {note && <p className="muted small">{note}</p>}
      <Actions m={m} question={question} edit={() => setEditing(true)} />
    </article>
  );
});

function Action({ icon, label, onClick, pressed, disabled }: { icon: IconName; label: string; onClick(): void; pressed?: boolean; disabled?: boolean }) {
  return <button className="icon-btn" type="button" aria-label={label} title={label} aria-pressed={pressed} disabled={disabled} onClick={onClick}><Icon name={icon} size="sm" /></button>;
}

function Actions({ m, question, edit }: { m: Message; question?: string; edit(): void }) {
  const busy = useStore(chat, (s) => s.busy);
  const models = useStore(app, (s) => s.models);
  const temporary = useStore(chat, (s) => s.temporary);
  const speaking = useStore(voice, (s) => s.speaking === m.id);
  const user = m.role === 'user';
  const versions = m.siblings ?? [];
  const at = versions.indexOf(m.id);
  const others = (models?.models ?? []).filter((name) => name !== currentModel());
  const canRedo = !user && !busy && !(question && isMediaRequest(question)); // the chat model cannot redo a picture
  const meta = [m.model, m.output_tokens ? m.output_tokens + ' tok' : '', m.total_ms ? (m.total_ms / 1000).toFixed(1) + 's' : ''].filter(Boolean).join(' · ');
  return (
    <div className="actions">
      {versions.length > 1 && <span className="pager">
        <button className="icon-btn prev" type="button" aria-label="Previous version" disabled={busy || at <= 0} onClick={() => void showVersion(versions[at - 1]!)}><Icon name="chevron" size="sm" /></button>
        {at + 1}/{versions.length}
        <button className="icon-btn next" type="button" aria-label="Next version" disabled={busy || at >= versions.length - 1} onClick={() => void showVersion(versions[at + 1]!)}><Icon name="chevron" size="sm" /></button>
      </span>}
      <Action icon="copy" label="Copy" onClick={async () => { toast(await copyText(m.content) ? 'Copied' : 'Could not copy'); }} />
      {user && <Action icon="pencil" label="Edit" disabled={busy} onClick={edit} />}
      {!user && 'speechSynthesis' in window && <Action icon="speaker" label={speaking ? 'Stop reading' : 'Read aloud'} pressed={speaking} onClick={() => speak(m.id, m.content)} />}
      {!user && !temporary && <>
        <Action icon="up" label="Good response" pressed={m.feedback === 1} onClick={() => void rate(m, 1)} />
        <Action icon="down" label="Bad response" pressed={m.feedback === -1} onClick={() => void rate(m, -1)} />
      </>}
      {canRedo && (others.length ? <MenuButton label="Answer again" icon="refresh" items={[
        { label: 'Try again', icon: 'refresh', run: () => void answerAgain(m) },
        ...others.map((name) => ({ label: 'Use ' + labelOf(name), icon: 'cpu' as const, run: () => void answerAgain(m, name) })),
      ]} /> : <Action icon="refresh" label="Answer again" onClick={() => void answerAgain(m)} />)}
      <Action icon="trash" label="Delete message" disabled={busy} onClick={() => deleteMessage(m)} />
      {!user && meta && <span className="meta">{meta}</span>}
    </div>
  );
}

function EditBox({ m, close }: { m: Message; close(): void }) {
  const [text, setText] = useState(() => withoutPictures(m.content).trim());
  const submit = () => { close(); void editMessage(m, text); };
  return (
    <div className="msg user editing">
      <textarea aria-label="Edit message" value={text} autoFocus rows={Math.min(10, text.split('\n').length + 1)} onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => { if (e.key === 'Escape') close(); if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && !e.nativeEvent.isComposing) { e.preventDefault(); submit(); } }} />
      <div className="dlg-foot"><button className="btn sm" type="button" onClick={close}>Cancel</button><button className="btn sm primary" type="button" onClick={submit}>Send</button></div>
    </div>
  );
}

export function LiveMessage() {
  const { text, thinking, hint, job } = useStore(live, (s) => s);
  const expand = useStore(app, (s) => s.prefs.expand_thinking);
  return (
    <article className="msg assistant live" aria-label="EminentAI is replying" aria-busy="true">
      {thinking && <details className="thinking" open={expand}><summary>Thinking</summary><div>{thinking}</div></details>}
      {text ? <Markdown text={text} /> : !job && <span className="typing" role="status" aria-label="Replying"><i /><i /><i /></span>}
      {job && <JobProgress job={job} />}
      {hint && <p className="muted small" role="status">{hint}</p>}
    </article>
  );
}

function JobProgress({ job }: { job: JobState }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => { const timer = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(timer); }, []);
  const seconds = Math.max(0, Math.round((now - job.since) / 1000));
  return (
    <div className="job">
      <div className="job-row"><span>{job.label}</span><span>{job.percent}% · {Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}</span></div>
      <progress max={100} value={job.percent} aria-label={job.label} />
      <p className="muted small" role="status">{job.detail}</p>
    </div>
  );
}
