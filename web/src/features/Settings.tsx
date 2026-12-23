import { useEffect, useState, type FormEvent } from 'react';
import { messageOf } from '../api/client';
import { chooseMode, MODES } from '../lib/look';
import { copyText, saveFile } from '../lib/util';
import { Icon } from '../shell/Icon';
import { app, loadSettings, saveDoc, saveName, setPrefs, toast, type Alerts, type Voice } from '../state/app';
import { useStore } from '../state/store';
import { localVoices, speak } from '../state/voice';
import { Failure, Pick, SubPage, Switch } from './parts';

const LOOK = { color_mode: 'system', theme: 'default', high_contrast: 'system', accent: 'default', bg_color: '', fg_color: '', font_size: 'medium', font_family: 'system' };

export function Settings() {
  const state = useStore(app, (s) => s.settings);
  return (
    <SubPage title="Settings" note="They are saved in your account, and are the same on every device.">
      {state === 'loading' && <p className="muted" aria-busy="true">Loading…</p>}
      {state === 'failed' && <Failure text="Your settings could not be loaded." retry={() => void loadSettings()} />}
      {state === 'ready' && <><You /><Appearance /><VoiceSettings /><AlertSettings /></>}
      <Keys />
    </SubPage>
  );
}

function You() {
  const name = useStore(app, (s) => s.name);
  const saved = useStore(app, (s) => s.instructions);
  const [form, setForm] = useState({ name, ...saved });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      if (form.name.trim() !== name) await saveName(form.name.trim());
      await saveDoc('instructions', { enabled: form.enabled, about: form.about.trim(), style: form.style.trim() });
      toast('Saved');
    } catch (err) { setError(messageOf(err)); }
    setBusy(false);
  };
  return (
    <section aria-label="You">
      <h2>You</h2>
      <form className="card stack" onSubmit={submit}>
        <label className="field">Display name<input className="input" value={form.name} maxLength={80} autoComplete="nickname" onChange={(e) => setForm({ ...form, name: e.target.value })} /></label>
        <label className="field">What should EminentAI know about you?<textarea className="input area" rows={3} maxLength={1500} value={form.about} placeholder="I am a developer who works mostly in Go and PostgreSQL." onChange={(e) => setForm({ ...form, about: e.target.value })} /></label>
        <label className="field">How should EminentAI answer?<textarea className="input area" rows={3} maxLength={1500} value={form.style} placeholder="Be brief. Show code first, then explain." onChange={(e) => setForm({ ...form, style: e.target.value })} /></label>
        <label className="row space-between"><span className="cell-main"><b>Use these instructions</b><small>With every message from now on, also in temporary chats</small></span>
          <input className="toggle" type="checkbox" role="switch" aria-label="Use these instructions" checked={form.enabled} onChange={(e) => setForm({ ...form, enabled: e.target.checked })} /></label>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="dlg-foot"><button className="btn primary" type="submit" disabled={busy}>Save</button></div>
      </form>
    </section>
  );
}

function Appearance() {
  const prefs = useStore(app, (s) => s.prefs);
  const theme = () => JSON.stringify(Object.fromEntries(Object.keys(LOOK).map((key) => [key, prefs[key]])), null, 2);
  return (
    <section aria-label="Appearance">
      <h2>Appearance</h2>
      <div className="group">
        <div className="segments" role="radiogroup" aria-label="Color mode">
          {MODES.map(([mode, label]) => <label key={mode}><input type="radio" name="mode" checked={prefs.color_mode === mode} onChange={() => chooseMode(mode)} /><span>{label}</span></label>)}
        </div>
        <Pick label="Theme" hint="In place of light and dark" value={prefs.theme} options={[['default', 'EminentAI'], ['midnight', 'Midnight'], ['sepia', 'Sepia']]} change={(theme) => setPrefs({ theme, bg_color: '', fg_color: '' })} />
        <Pick label="High contrast" hint="Makes quiet text and controls easier to see" value={prefs.high_contrast} options={[['system', 'System'], ['on', 'On'], ['off', 'Off']]} change={(high_contrast) => setPrefs({ high_contrast })} />
        <Pick label="Accent" hint="For links, buttons and what is selected" value={prefs.accent} options={[['default', 'Default'], ['blue', 'Blue'], ['violet', 'Violet'], ['emerald', 'Emerald'], ['rose', 'Rose'], ['amber', 'Amber']]} change={(accent) => setPrefs({ accent })} />
        <Color label="Background" value={prefs.bg_color} variable="--bg" change={(bg_color) => setPrefs({ bg_color })} />
        <Color label="Text color" value={prefs.fg_color} variable="--text" change={(fg_color) => setPrefs({ fg_color })} />
        <Pick label="Text size" value={prefs.font_size} options={[['small', 'Small'], ['medium', 'Medium'], ['large', 'Large']]} change={(font_size) => setPrefs({ font_size })} />
        <Pick label="Font" value={prefs.font_family} options={[['system', 'System'], ['serif', 'Serif'], ['mono', 'Monospace']]} change={(font_family) => setPrefs({ font_family })} />
      </div>
      <div className="row wrap below-group">
        <button className="btn sm" type="button" onClick={() => { setPrefs(LOOK); toast('The look is as it was at first'); }}>Reset the look</button>
        <button className="btn sm" type="button" onClick={async () => { toast(await copyText(theme()) ? 'Theme copied' : 'Could not copy'); }}>Copy theme</button>
        <button className="btn sm" type="button" onClick={() => saveFile(new Blob([theme()], { type: 'application/json' }), 'eminentai-theme.json').catch(() => toast('Could not save the theme.'))}>Export theme</button>
      </div>
    </section>
  );
}

/** Empty: the color of the theme. */
function Color({ label, value, variable, change }: { label: string; value: string; variable: string; change(value: string): void }) {
  const theme = useStore(app, (s) => s.prefs.theme + s.prefs.color_mode);
  const [shown, setShown] = useState('#ffffff');
  useEffect(() => { setShown(value || getComputedStyle(document.documentElement).getPropertyValue(variable).trim()); }, [value, variable, theme]);
  return (
    <div className="cell"><span className="cell-main"><b>{label}</b><small>{value ? value.toUpperCase() : 'From the theme'}</small></span>
      {value && <button className="btn sm" type="button" aria-label={'Reset ' + label.toLowerCase()} onClick={() => change('')}>Reset</button>}
      <input className="swatch" type="color" aria-label={label} value={/^#[0-9a-f]{6}$/i.test(shown) ? shown : '#888888'} onChange={(e) => change(e.target.value.toUpperCase())} /></div>
  );
}

function VoiceSettings() {
  const voice = useStore(app, (s) => s.voice);
  const ready = useStore(app, (s) => !!s.models?.voice);
  const [voices, setVoices] = useState(localVoices);
  useEffect(() => { // browsers load the list after the page
    if (!('speechSynthesis' in window)) return;
    const read = () => setVoices(localVoices());
    speechSynthesis.addEventListener?.('voiceschanged', read);
    return () => speechSynthesis.removeEventListener?.('voiceschanged', read);
  }, []);
  const save = (patch: Partial<Voice>) => saveDoc('voice', { ...app.get().voice, ...patch }).catch((err) => toast('Could not save: ' + messageOf(err)));
  return (
    <section aria-label="Voice">
      <h2>Voice</h2>
      <div className="group">
        <div className="cell"><Icon name="mic" /><span className="cell-main"><b>Voice input</b><small>{ready ? 'Ready. The Mac that runs this app turns speech into text, and keeps no recording.' : 'Not set up yet. On your Mac, run bash host/engines.sh voice, then ./.start.sh.'}</small></span></div>
        <Switch label="Send after dictation" hint="Off: the words wait in the message box for you to check" on={voice.auto_send} change={(auto_send) => void save({ auto_send })} />
        <Switch label="Read replies aloud" hint="The answer to a dictated message" on={voice.read_replies} change={(read_replies) => void save({ read_replies })} />
        <Pick label="Voice" hint="Only voices that work on this device" value={voices.some((v) => v.name === voice.voice_name) ? voice.voice_name : ''} options={[['', 'Automatic'], ...voices.map((v) => [v.name, `${v.name} (${v.lang})`] as const)]} change={(voice_name) => void save({ voice_name })} />
        <Pick label="Speed" value={String(voice.rate || 1)} options={[['0.85', 'Slower'], ['1', 'Normal'], ['1.15', 'Faster'], ['1.3', 'Fast']]} change={(rate) => void save({ rate: Number(rate) })} />
      </div>
      {'speechSynthesis' in window && <div className="row wrap below-group"><button className="btn sm" type="button" onClick={() => speak('sample', 'This is how replies sound.')}>Hear it</button></div>}
    </section>
  );
}

function AlertSettings() {
  const alerts = useStore(app, (s) => s.notifications);
  const save = (patch: Partial<Alerts>) => saveDoc('notifications', { ...app.get().notifications, ...patch }).catch((err) => toast('Could not save: ' + messageOf(err)));
  return (
    <section aria-label="Notifications">
      <h2>Notifications</h2>
      <div className="group">
        <Switch label="Agent waits for you" hint="A note in Dot when an agent asks for your approval" on={alerts.agent_approvals} change={(agent_approvals) => void save({ agent_approvals })} />
        <Switch label="Reply is ready" hint="A short message when a reply ends in another chat" on={alerts.completion_toasts} change={(completion_toasts) => void save({ completion_toasts })} />
      </div>
    </section>
  );
}

const mac = /Mac|iPhone|iPad/.test(navigator.userAgent);
const KEYS = [
  ['New chat', mac ? '⇧ ⌘ O' : 'Ctrl Shift O'], ['Search chats', mac ? '⌘ K' : 'Ctrl K'], ['Attach a file', mac ? '⌘ U' : 'Ctrl U'], ['Settings', mac ? '⌘ ,' : 'Ctrl ,'],
  ['Send, also when Enter makes a new line', mac ? '⌘ Enter' : 'Ctrl Enter'], ['New line', 'Shift Enter'], ['Choose a command', '/'], ['Cancel dictation, close a window', 'Esc'],
];
function Keys() {
  return (
    <section aria-label="Keyboard" className="only-keyboard">
      <h2>Keyboard</h2>
      <div className="group">{KEYS.map(([what, keys]) => <div key={what} className="cell"><span className="cell-main">{what}</span><kbd>{keys}</kbd></div>)}</div>
    </section>
  );
}
