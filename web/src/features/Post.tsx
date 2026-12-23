import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ApiError, api, messageOf } from '../api/client';
import type { Channel } from '../api/types';
import { uploadOf } from '../lib/media';
import { picturesOf } from '../lib/util';
import { Modal } from '../shell/Dialogs';
import { app, refreshPlugins, toast, type Picture } from '../state/app';
import { chat } from '../state/chat';

/** The pictures of the message that this one is in. Buffer takes 10. */
function neighbours(picture: Picture): Picture[] {
  const all = chat.get().messages.map((m) => picturesOf(m.content)).find((list) => list.some((p) => p.src === picture.src)) ?? [];
  return all.filter((p) => uploadOf(p.src)).slice(0, 10).map((p) => ({ src: p.src, alt: p.name }));
}

/** Shows what will be sent, and sends it only when the person presses the button. No model can open this. */
export function PostDialog({ picture }: { picture: Picture }) {
  const [others] = useState(() => neighbours(picture));
  const [channels, setChannels] = useState<Channel[] | null>(null);
  const [channel, setChannel] = useState('');
  const [text, setText] = useState('');
  const [all, setAll] = useState(false);
  const [ai, setAI] = useState(true);
  const [draft, setDraft] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const open = useRef(true);
  const close = () => app.set({ posting: null });
  const failed = (err: unknown) => {
    if (err instanceof ApiError && err.status === 409) void refreshPlugins(); // the access was withdrawn
    if (open.current) setError(messageOf(err)); else toast('Not posted: ' + messageOf(err));
  };
  useEffect(() => {
    open.current = true;
    api<{ channels: Channel[] | null }>('/api/buffer/channels').then(({ channels: list }) => {
      const usable = (list ?? []).filter((c) => c.usable);
      setChannels(list ?? []);
      setChannel(usable[0]?.id ?? '');
      if (!usable.length) setError('No channel can be used. Connect one in Buffer first.');
    }, (err) => { setChannels([]); failed(err); });
    return () => { open.current = false; };
  }, []);
  const chosen = all ? others : [picture];
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !channel) return;
    setBusy(true);
    setError('');
    try {
      await api('/api/buffer/posts', 'POST', { channel_id: channel, text, mode: draft ? 'draft' : 'queue', ai_made: ai, pictures: chosen.map((p) => ({ id: uploadOf(p.src), alt: p.alt })) });
      toast(draft ? 'The draft is in Buffer' : 'The post is in your Buffer queue');
      if (open.current) close();
    } catch (err) { failed(err); setBusy(false); }
  };
  return (
    <Modal title="Post with Buffer" onClose={close}>
      <form className="dlg" onSubmit={submit}>
        <h2>Post with Buffer</h2>
        <div className="post-pics">{chosen.map((p) => <img key={p.src} src={p.src} alt={p.alt} />)}</div>
        <label className="field">Channel
          <select className="input" value={channel} disabled={!channel} onChange={(e) => setChannel(e.target.value)}>
            {channel ? channels!.map((c) => <option key={c.id} value={c.id} disabled={!c.usable}>{`${c.name} (${c.service})${c.usable ? '' : ', not available'}`}</option>) : <option value="">{channels ? 'Not available' : 'Loading your channels…'}</option>}
          </select></label>
        <label className="field">Text<textarea className="input area" rows={4} value={text} onChange={(e) => setText(e.target.value)} maxLength={5000} placeholder="Write the caption" /></label>
        <div className="choices">
          {others.length > 1 && <label><input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /><span>Add all {others.length} pictures of this message</span></label>}
          <label><input type="checkbox" checked={ai} onChange={(e) => setAI(e.target.checked)} /><span>Label as made with AI, where the network supports it</span></label>
        </div>
        <fieldset className="choices" aria-label="What to do with it">
          <label><input type="radio" name="mode" checked={draft} onChange={() => setDraft(true)} /><span>Save as a draft, to check in Buffer</span></label>
          <label><input type="radio" name="mode" checked={!draft} onChange={() => setDraft(false)} /><span>Add to the queue; Buffer publishes it at the next free time</span></label>
        </fieldset>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="dlg-foot"><button className="btn" type="button" onClick={close}>Cancel</button><button className="btn primary" type="submit" disabled={busy || !channel}>{busy ? 'Sending…' : draft ? 'Save draft in Buffer' : 'Add to queue'}</button></div>
      </form>
    </Modal>
  );
}
