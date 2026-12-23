import { useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent } from 'react';
import { Icon } from '../shell/Icon';
import { app, currentModel, groupModels, labelOf, modelCan, providerOf, setPrefs } from '../state/app';
import { attach, chat, detach, send, stopReply } from '../state/chat';
import { useStore } from '../state/store';
import { insertAt } from '../lib/speech';
import { askedByVoice, cancelDictation, dictate, voice } from '../state/voice';

const MEDIA = [
  { id: 'generate-image', hint: 'Make a picture, or change an attached photo' },
  { id: 'style-images', hint: 'Pictures in the look of your examples' },
  { id: 'generate-gifs', hint: 'Up to three looping GIFs' },
  { id: 'remix-images', hint: 'A new set from pictures or a link, in another theme' },
  { id: 'generate-video', hint: 'A 5 second portrait clip' },
];

export function Composer({ onSend }: { onSend(): void }) {
  const { draft, attachments, busy, think, replyId } = useStore(chat, (s) => s);
  const models = useStore(app, (s) => s.models);
  const skills = useStore(app, (s) => s.skills);
  const enterSends = useStore(app, (s) => s.prefs.send_on_enter);
  const model = useStore(app, () => currentModel());
  const box = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const [at, setAt] = useState(0);
  const [closed, setClosed] = useState(false);

  const fit = () => {
    const el = box.current;
    if (!el?.offsetWidth) return; // hidden: it has no height to measure yet
    el.style.height = 'auto';
    el.style.height = el.scrollHeight + 'px'; // the most is set in the stylesheet
  };
  useLayoutEffect(fit, [draft]);
  useEffect(() => { // on a phone the chat is hidden until it is opened, and turning the phone changes the lines
    let width = 0;
    const seen = new ResizeObserver(([entry]) => { if (entry!.contentRect.width !== width) { width = entry!.contentRect.width; fit(); } });
    seen.observe(box.current!);
    return () => seen.disconnect();
  }, []);
  // A phone would open the keyboard over the chat.
  useEffect(() => {
    if (matchMedia('(min-width: 861px)').matches && box.current) {
      box.current.focus();
      const len = box.current.value.length;
      box.current.setSelectionRange(len, len);
    }
  }, []);

  const typed = /^\/([a-z-]*)$/i.exec(draft)?.[1]?.toLowerCase();
  const commands = typed === undefined || closed ? [] : [...skills.map((k) => ({ id: k.id, hint: k.hint })), ...MEDIA].filter((c) => c.id.includes(typed))
    .sort((a, b) => Number(b.id.startsWith(typed)) - Number(a.id.startsWith(typed)));
  const change = (text: string) => { chat.set({ draft: text }); setAt(0); setClosed(false); };
  const pick = (id: string) => { change('/' + id + ' '); box.current?.focus(); };
  const chosen = /^\/([a-z-]+)\s*$/i.exec(draft)?.[1]?.toLowerCase();
  const skill = skills.find((k) => k.id === chosen);

  useEffect(() => { document.getElementById('command-' + at)?.scrollIntoView({ block: 'nearest' }); }, [at]);

  const blocked = busy || attachments.some((a) => !a.ready) || (!draft.trim() && !attachments.length) || (!!skill && !attachments.length && !chat.get().messages.length);
  const submit = () => { if (blocked) return; onSend(); void send(); };
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return;
    if (commands.length) {
      const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? commands.length - 1 : 0;
      if (step) { e.preventDefault(); setAt((at + step) % commands.length); return; }
      if ((e.key === 'Enter' && !e.shiftKey) || e.key === 'Tab') { e.preventDefault(); pick(commands[at]!.id); return; }
      if (e.key === 'Escape') { e.preventDefault(); setClosed(true); return; }
    }
    if (e.key !== 'Enter' || e.shiftKey) return;
    // The return key of a phone makes a new line; the button sends.
    const touch = matchMedia('(pointer: coarse)').matches && !matchMedia('(any-pointer: fine)').matches;
    if (e.metaKey || e.ctrlKey || (enterSends && !touch)) { e.preventDefault(); submit(); }
  };
  const hear = () => void dictate((words) => {
    const el = box.current;
    const put = insertAt(chat.get().draft, el?.selectionEnd ?? chat.get().draft.length, words);
    change(put.text);
    askedByVoice();
    if (app.get().voice.auto_send && !chat.get().busy) { onSend(); void send(); return; }
    requestAnimationFrame(() => { el?.focus(); el?.setSelectionRange(put.at, put.at); });
  });
  const take = (e: ClipboardEvent | DragEvent, files?: FileList) => { if (files?.length) { e.preventDefault(); void attach([...files]); } };
  const groups = groupModels(models);
  const provider = useStore(app, () => providerOf(model));
  const thinks = modelCan(model, 'thinking');

  return (
    <form className="composer" onSubmit={(e) => { e.preventDefault(); submit(); }} onDragOver={(e) => e.preventDefault()} onDrop={(e) => take(e, e.dataTransfer.files)}>
      {commands.length > 0 && <ul className="commands" id="commands" role="listbox" aria-label="Commands">{commands.map((c, i) => (
        <li key={c.id} id={'command-' + i} role="option" aria-selected={i === at} onPointerDown={(e) => { e.preventDefault(); pick(c.id); }}><b>/{c.id}</b><span>{c.hint}</span></li>
      ))}</ul>}
      {attachments.length > 0 && <ul className="attachments">{attachments.map((a) => (
        <li key={a.key} className={a.kind} aria-busy={!a.ready}>
          {a.kind === 'file' ? <><Icon name="file" size="sm" /><span>{a.name}</span></> : a.src && <img src={a.src} alt={a.name} />}
          {!a.ready && <span className="spinner" role="img" aria-label="Uploading" />}
          <button type="button" aria-label={'Remove ' + a.name} onClick={() => detach(a.key)}><Icon name="x" size="xs" /></button>
        </li>
      ))}</ul>}
      <textarea ref={box} rows={1} value={draft} placeholder="Ask EminentAI" aria-label="Message" enterKeyHint="enter" onChange={(e) => change(e.target.value)} onKeyDown={onKeyDown}
        onBlur={() => setClosed(true)} onFocus={() => setClosed(false)} onPaste={(e) => take(e, e.clipboardData.files)}
        role="combobox" aria-expanded={commands.length > 0} aria-controls="commands" aria-autocomplete="list" aria-activedescendant={commands.length ? 'command-' + at : undefined} />
      <div className="composer-row">
        <input ref={picker} type="file" multiple hidden accept="image/*,.pdf,.doc,.docx,.txt,.md,.csv,.json,.yaml,.yml,.xml,.log,text/*" onChange={(e) => { void attach([...(e.target.files ?? [])]); e.target.value = ''; }} />
        <button className="icon-btn attach" type="button" aria-label="Attach pictures or documents" onClick={() => picker.current?.click()}><Icon name="plus" /></button>
        {!!models?.models.length && <label className="model"><Icon name="cpu" size="sm" /><span>{provider ? `${provider} · ${labelOf(model)}` : labelOf(model)}</span>
          <select aria-label="Model" value={model} onChange={(e) => setPrefs({ default_model: e.target.value })}>
            {groups.length > 1
              ? groups.map((g) => <optgroup key={g.provider} label={g.provider}>{g.models.map((name) => <option key={name} value={name}>{labelOf(name)}</option>)}</optgroup>)
              : models.models.map((name) => <option key={name} value={name}>{labelOf(name)}</option>)}
          </select></label>}
        {thinks && <button className="model" type="button" aria-pressed={think} onClick={() => chat.set({ think: !think })}><Icon name="bulb" size="sm" />Think</button>}
        <span className="grow" />
        <Mic onPress={hear} />
        {busy ? <button className="send stop" type="button" aria-label="Stop" disabled={!replyId} onClick={stopReply}><Icon name="stop" /></button>
          : <button className="send" type="submit" aria-label="Send" disabled={blocked}><Icon name="arrow-up" /></button>}
      </div>
      {skill && <p className="muted small hint">{skill.name}: {skill.input}.</p>}
    </form>
  );
}

function Mic({ onPress }: { onPress(): void }) {
  const { mic, seconds } = useStore(voice, (s) => s);
  const on = mic === 'recording';
  useEffect(() => {
    if (mic === 'idle') return;
    const onKey = (e: globalThis.KeyboardEvent) => { if (e.key === 'Escape' && !document.querySelector('dialog[open]')) cancelDictation(); };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [mic]);
  useEffect(() => cancelDictation, []); // the page is left
  return (
    <>
      {on && <span className="mic-time" aria-hidden="true">{Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}</span>}
      <span className="sr-only" role="status">{{ idle: '', waiting: 'Allow the microphone if you are asked.', recording: 'Listening. Press again when you are done, or Escape to cancel.', busy: 'Turning speech into text' }[mic]}</span>
      <button className={'icon-btn mic ' + mic} type="button" aria-label={on ? 'Stop and use the words' : 'Dictate'} title={on ? 'Stop and use the words (Esc cancels)' : 'Dictate'} aria-pressed={on} disabled={mic === 'waiting' || mic === 'busy'} onClick={onPress}>
        {mic === 'busy' ? <span className="spinner" /> : <Icon name={on ? 'check' : 'mic'} />}</button>
    </>
  );
}
