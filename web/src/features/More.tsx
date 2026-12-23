import { isInstalled, isIOS } from '../pwa';
import { app, ask, navigate, setPrefs, signOut } from '../state/app';
import { useStore } from '../state/store';
import { Icon } from '../shell/Icon';
import { imageModel } from '../lib/media';
import { Links } from './Classic';

const MODES = [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']] as const;

export function More() {
  const user = useStore(app, (s) => s.user);
  const name = useStore(app, (s) => s.name);
  const prefs = useStore(app, (s) => s.prefs);
  const models = useStore(app, (s) => s.models);
  const pictureModels = models?.image_models;
  return (
    <div className="page" data-scroller="1">
      <h1>More</h1>
      <div className="group">
        <div className="cell"><span className="avatar">{(name || user?.email || 'U').slice(0, 2).toUpperCase()}</span><span className="cell-main"><b>{name || user?.email.split('@')[0]}</b><small>{user?.email}</small></span></div>
      </div>
      <div className="group">
        <button className="cell" type="button" onClick={() => navigate('/app/guide')}><Icon name="book" /><span className="cell-main"><b>Guide &amp; FAQs</b><small>Every feature, Ollama / OpenAI / Claude setup, and examples</small></span><Icon name="chevron-r" size="sm" /></button>
      </div>
      <Install />
      <h2>Appearance</h2>
      <div className="group">
        <div className="segments" role="radiogroup" aria-label="Color mode">
          {MODES.map(([mode, label]) => (
            <label key={mode}><input type="radio" name="mode" checked={prefs.color_mode === mode} onChange={() => setPrefs({ color_mode: mode })} /><span>{label}</span></label>
          ))}
        </div>
        <label className="cell"><span className="cell-main"><b>Enter sends</b><small>With a keyboard. Shift and Enter makes a new line.</small></span>
          <input className="toggle" type="checkbox" role="switch" checked={prefs.send_on_enter} onChange={(e) => setPrefs({ send_on_enter: e.target.checked })} /></label>
        <label className="cell"><span className="cell-main"><b>Show thinking</b><small>Opens the thoughts of a model by itself</small></span>
          <input className="toggle" type="checkbox" role="switch" checked={prefs.expand_thinking} onChange={(e) => setPrefs({ expand_thinking: e.target.checked })} /></label>
        {!!pictureModels && pictureModels.length > 1 && <label className="cell"><span className="cell-main"><b>Picture model</b><small>For /generate-image. Photos are changed by one that can</small></span>
          <select className="access" value={imageModel(models, prefs.image_model)?.id} onChange={(e) => setPrefs({ image_model: e.target.value })}>{pictureModels.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}</select></label>}
      </div>
      <h2>In the classic page</h2>
      <Links entries={[
        { label: 'Dot', hint: 'Notes and alerts', icon: 'dot', view: 'dot' },
        { label: 'Plugins', hint: 'Connect tools and Buffer', icon: 'plugin', view: 'plugins' },
        { label: 'Logs', hint: 'Problems and your sign-ins', icon: 'logs', view: 'logs' },
        { label: 'Projects and archive', hint: 'Groups of chats with instructions', icon: 'folder' },
        { label: 'All settings', hint: 'Security, themes, voice, instructions, data', icon: 'gear', view: 'settings' },
      ]} />
      <div className="group">
        <button className="cell danger" type="button" onClick={() => ask({ title: 'Sign out?', text: 'Your chats stay on your Mac.', ok: 'Sign out', run: signOut })}><Icon name="logout" /><span className="cell-main"><b>Sign out</b></span></button>
      </div>
    </div>
  );
}

function Install() {
  if (isInstalled()) return null;
  const secure = window.isSecureContext;
  return (
    <details className="group install">
      <summary className="cell"><Icon name="download" /><span className="cell-main"><b>Install this app</b><small>{isIOS() ? 'On your Home Screen' : 'In the Dock'}</small></span><Icon name="chevron" size="sm" /></summary>
      {!secure ? <p>Open the app at its https address first. The steps are in docs/phone.md.</p> : isIOS() ? (
        <ol><li>Open this page in Safari and tap <b>Share</b>.</li><li>Choose <b>Add to Home Screen</b>.</li><li>Keep <b>Open as Web App</b> on, and tap <b>Add</b>.</li><li>Sign in once more. The installed app has its own session.</li></ol>
      ) : (
        <ol><li>Safari: <b>File → Add to Dock</b>.</li><li>Chrome: the install icon at the end of the address bar.</li></ol>
      )}
    </details>
  );
}
