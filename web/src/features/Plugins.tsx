import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api, messageOf } from '../api/client';
import type { Plugin } from '../api/types';
import { Modal } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { ask, refreshPlugins, toast } from '../state/app';
import { Failure, SubPage } from './parts';

const POLICIES = [['read_only', 'Read only'], ['ask', 'Ask'], ['blocked', 'Blocked']] as const;
const TRANSPORTS = [['streamable_http', 'HTTP'], ['stdio', 'Local program'], ['builtin', 'Built in']] as const;
const isBuffer = (p: Plugin) => p.config.slug === 'buffer';

export function Plugins() {
  const [plugins, setPlugins] = useState<Plugin[] | null>(null);
  const [error, setError] = useState('');
  const [adding, setAdding] = useState(false);
  const [busy, setBusy] = useState(false);
  const load = useCallback(async () => {
    try { setPlugins((await api<{ plugins: Plugin[] | null }>('/api/plugins')).plugins ?? []); setError(''); } catch (err) { setError(messageOf(err)); }
    void refreshPlugins(); // whether pictures can be posted
  }, []);
  useEffect(() => { void load(); }, [load]);
  useEffect(() => { // Buffer sends the browser to the classic page, which finishes the sign-in and leads back to here
    try { const said = sessionStorage.getItem('eai.buffer'); if (said) { sessionStorage.removeItem('eai.buffer'); toast(said); } } catch { /* storage is off */ }
  }, []);
  const change = async (p: Plugin, patch: { enabled?: boolean; policy_profile?: string }) => {
    try { await api('/api/plugins/' + p.id, 'PATCH', patch); } catch (err) { toast('Could not change the plugin: ' + messageOf(err)); }
    await load();
  };
  const connect = async () => {
    setBusy(true);
    try { location.assign((await api<{ url: string }>('/api/buffer/connect', 'POST')).url); } catch (err) { setBusy(false); toast(messageOf(err)); }
  };
  const disconnect = () => ask({
    title: 'Disconnect Buffer?', ok: 'Disconnect', danger: true, text: 'This app forgets its access. Posts and drafts in Buffer stay. To remove the app there too, open the settings of Buffer.',
    run: async () => { await api('/api/buffer', 'DELETE'); await load(); toast('Buffer is disconnected'); },
  });
  const buffer = plugins?.find(isBuffer);
  const others = plugins?.filter((p) => !isBuffer(p)) ?? [];
  const settings = (p: Plugin) => <>
    <select className="access" aria-label={'Policy of ' + p.name} value={p.policy_profile} onChange={(e) => void change(p, { policy_profile: e.target.value })}>{POLICIES.map(([id, label]) => <option key={id} value={id}>{label}</option>)}</select>
    <input className="toggle" type="checkbox" role="switch" aria-label={'Use ' + p.name} checked={p.enabled} onChange={(e) => void change(p, { enabled: e.target.checked })} />
  </>;
  return (
    <SubPage title="Plugins" note="Services outside this app." action={<button className="btn sm" type="button" onClick={() => setAdding(true)}><Icon name="plus" size="sm" />Add</button>}>
      {adding && <NewPlugin onClose={() => setAdding(false)} onSaved={load} />}
      {error && <Failure text={error} retry={() => void load()} />}
      {!plugins && !error && <p className="muted" aria-busy="true">Loading…</p>}
      {buffer && <section aria-label="Buffer">
        <div className="card stack">
          <div className="row space-between wrap"><div><h2 className="card-title">{buffer.name}</h2><p className="muted small">Posts pictures and GIFs to your social channels. Nothing is sent before you press the button, and no model can reach it.</p></div>
            {buffer.connected ? <span className="pill done">Connected</span> : <span className="pill">Not connected</span>}</div>
          <div className="row wrap plugin-row">
            <button className={'btn sm' + (buffer.connected ? '' : ' primary')} type="button" disabled={busy} onClick={buffer.connected ? disconnect : () => void connect()}>{buffer.connected ? 'Disconnect' : 'Connect'}</button>
            <span className="grow" />{settings(buffer)}
          </div>
          {buffer.connected && !(buffer.enabled && buffer.policy_profile === 'ask') && <p className="muted small">To post, switch it on and choose Ask.</p>}
          {buffer.connected && buffer.enabled && buffer.policy_profile === 'ask' && <p className="muted small">Open a picture in a saved chat, and press Post with Buffer.</p>}
        </div>
      </section>}
      {plugins && <section aria-label="Other plugins">
        <h2>Prepared, not connected</h2>
        <p className="muted small">These entries keep a name, an address and a rule for later. This version does not run them: agents have their own built-in tools, on the Agents tab.</p>
        <div className="group">{others.map((p) => (
          <div key={p.id} className="cell folder-cell"><Icon name="plugin" />
            <span className="cell-main"><b>{p.name}</b><small>{p.config.description || 'No description'}</small></span>
            {settings(p)}
            <button className="icon-btn" type="button" aria-label={'Remove ' + p.name} onClick={() => ask({ title: 'Remove plugin?', text: `“${p.name}” is removed from your list.`, ok: 'Remove', danger: true, run: async () => { await api('/api/plugins/' + p.id, 'DELETE'); await load(); } })}><Icon name="trash" size="sm" /></button>
          </div>
        ))}</div>
      </section>}
    </SubPage>
  );
}

function NewPlugin({ onClose, onSaved }: { onClose(): void; onSaved(): Promise<void> }) {
  const [form, setForm] = useState({ name: '', transport: 'streamable_http', policy_profile: 'ask', description: '', endpoint: '' });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !form.name.trim()) return;
    setBusy(true);
    const { name, transport, policy_profile, description, endpoint } = form;
    try { await api('/api/plugins', 'POST', { name: name.trim(), transport, policy_profile, enabled: true, config: { description: description.trim(), endpoint: endpoint.trim() } }); onClose(); await onSaved(); }
    catch (err) { setError(messageOf(err)); setBusy(false); }
  };
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  return (
    <Modal title="Add a plugin" onClose={onClose}>
      <form className="dlg" onSubmit={submit}>
        <h2>Add a plugin</h2>
        <p className="muted small">This saves an entry. It does not connect yet. Do not put a password or a key into it.</p>
        <label className="field">Name<input className="input" value={form.name} maxLength={80} required autoFocus onChange={(e) => set({ name: e.target.value })} /></label>
        <label className="field">Description<input className="input" value={form.description} maxLength={300} onChange={(e) => set({ description: e.target.value })} /></label>
        <label className="field">Address or command<input className="input" value={form.endpoint} maxLength={500} autoCapitalize="none" spellCheck={false} onChange={(e) => set({ endpoint: e.target.value })} /></label>
        <label className="field">Kind<select className="input" value={form.transport} onChange={(e) => set({ transport: e.target.value })}>{TRANSPORTS.map(([id, label]) => <option key={id} value={id}>{label}</option>)}</select></label>
        <label className="field">Policy<select className="input" value={form.policy_profile} onChange={(e) => set({ policy_profile: e.target.value })}>{POLICIES.map(([id, label]) => <option key={id} value={id}>{label}</option>)}</select></label>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="dlg-foot"><button className="btn" type="button" onClick={onClose}>Cancel</button><button className="btn primary" type="submit" disabled={busy || !form.name.trim()}>Add</button></div>
      </form>
    </Modal>
  );
}
