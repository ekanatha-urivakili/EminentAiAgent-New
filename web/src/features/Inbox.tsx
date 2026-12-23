import { useCallback, useEffect, useState } from 'react';
import { api, messageOf } from '../api/client';
import type { Inbox as Box, Mail } from '../api/types';
import { shortDate } from '../lib/util';
import { Modal } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { toast } from '../state/app';
import { Failure, SubPage } from './parts';
import { saysNothing, useSecured } from './Security';

export function Inbox() {
  const { secured, prompt } = useSecured();
  const [box, setBox] = useState<Box | null>(null);
  const [error, setError] = useState('');
  const [mail, setMail] = useState<(Mail & { text: string }) | null>(null);
  const load = useCallback(() => api<Box>('/api/inbox').then((b) => { setBox(b); setError(''); }, (err) => setError(messageOf(err))), []);
  useEffect(() => { void load(); }, [load]);
  const run = async (fn: () => Promise<unknown>) => { try { await fn(); } catch (err) { if (!saysNothing(err)) toast(messageOf(err)); } };
  const open = (id: string) => run(async () => setMail(await secured('/api/inbox/' + id)));
  const remove = (id: string) => run(async () => { await secured('/api/inbox/' + id, 'DELETE'); setMail(null); await load(); });
  return (
    <SubPage title="Mail" note={box?.available ? `Mail from this app to ${box.address}. It stays on the machine that runs the app until that restarts.` : 'What the app sent to your address.'}
      action={box?.available && <button className="btn sm" type="button" onClick={() => void load()}><Icon name="refresh" size="sm" />Check</button>}>
      {error && <Failure text={error} retry={() => void load()} />}
      {!box && !error && <p className="muted" aria-busy="true">Loading…</p>}
      {box && !box.available && <div className="card"><p className="muted">This app sends its mail through a mail server of your own, so it arrives in your usual mailbox.</p></div>}
      {box?.available && !box.mails.length && <div className="card"><p className="muted">No mail yet. Password links and the digests of the job search arrive here.</p></div>}
      {!!box?.mails.length && <div className="group">{box.mails.map((m) => (
        <button key={m.id} className="cell" type="button" onClick={() => void open(m.id)}><Icon name="mail" /><span className="cell-main"><b>{m.subject || 'No subject'}</b><small>{m.from} · {shortDate(m.date)}</small></span><Icon name="chevron-r" size="sm" /></button>
      ))}</div>}
      {mail && <Modal title={mail.subject || 'Mail'} onClose={() => setMail(null)}>
        <div className="dlg">
          <h2>{mail.subject || 'No subject'}</h2>
          <p className="muted">{mail.from} · {new Date(mail.date).toLocaleString()}</p>
          <div className="mail-text lines" tabIndex={0} role="region" aria-label="Text of the mail">{mail.text}</div>
          <div className="dlg-foot"><button className="btn danger" type="button" onClick={() => void remove(mail.id)}>Delete</button><button className="btn primary" type="button" onClick={() => setMail(null)}>Close</button></div>
        </div>
      </Modal>}
      {prompt}
    </SubPage>
  );
}
