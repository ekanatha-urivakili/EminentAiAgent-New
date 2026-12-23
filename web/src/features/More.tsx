import { isInstalled, isIOS } from '../pwa';
import { app, ask, navigate, setPrefs, signOut } from '../state/app';
import { useStore } from '../state/store';
import { Icon, type IconName } from '../shell/Icon';
import { imageModel } from '../lib/media';
import { chooseMode, MODES } from '../lib/look';

export function More() {
  const user = useStore(app, (s) => s.user);
  const name = useStore(app, (s) => s.name);
  const prefs = useStore(app, (s) => s.prefs);
  const unread = useStore(app, (s) => s.unread);
  const models = useStore(app, (s) => s.models);
  const pictureModels = models?.image_models;
  return (
    <div className="page" data-scroller="1">
      <h1>More</h1>
      <div className="group">
        <div className="cell"><span className="avatar">{(name || user?.email || 'U').slice(0, 2).toUpperCase()}</span><span className="cell-main"><b>{name || user?.email.split('@')[0]}</b><small>{user?.email}</small></span></div>
      </div>
      <div className="group">
        <button className="cell" type="button" onClick={() => navigate('/app/dot')}><Icon name="dot" /><span className="cell-main"><b>Dot</b><small>Notes to yourself, and from the app</small></span>{unread > 0 && <b className="badge">{unread}</b>}<Icon name="chevron-r" size="sm" /></button>
        <Go page="jobs" icon="work" label="Jobs" hint="Search job boards every day, by your rules" />
        <Go page="guide" icon="book" label="Guide &amp; FAQs" hint="Every feature, Ollama / OpenAI / Claude setup, and examples" />
      </div>
      <Install />
      <h2>Appearance</h2>
      <div className="group">
        <div className="segments" role="radiogroup" aria-label="Color mode">
          {MODES.map(([mode, label]) => (
            <label key={mode}><input type="radio" name="mode" checked={prefs.color_mode === mode} onChange={() => chooseMode(mode)} /><span>{label}</span></label>
          ))}
        </div>
        <label className="cell"><span className="cell-main"><b>Enter sends</b><small>With a keyboard. Shift and Enter makes a new line.</small></span>
          <input className="toggle" type="checkbox" role="switch" checked={prefs.send_on_enter} onChange={(e) => setPrefs({ send_on_enter: e.target.checked })} /></label>
        <label className="cell"><span className="cell-main"><b>Show thinking</b><small>Opens the thoughts of a model by itself</small></span>
          <input className="toggle" type="checkbox" role="switch" checked={prefs.expand_thinking} onChange={(e) => setPrefs({ expand_thinking: e.target.checked })} /></label>
        {!!pictureModels && pictureModels.length > 1 && <label className="cell"><span className="cell-main"><b>Picture model</b><small>For /generate-image. Photos are changed by one that can</small></span>
          <select className="access" value={imageModel(models, prefs.image_model)?.id} onChange={(e) => setPrefs({ image_model: e.target.value })}>{pictureModels.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}</select></label>}
      </div>
      <h2>Account and app</h2>
      <div className="group">
        <Go page="settings" icon="gear" label="Settings" hint="Your instructions, look, voice, notifications" />
        <Go page="security" icon="shield" label="Security" hint="Password, two-step verification, devices" />
        <Go page="data" icon="archive" label="Your data" hint="Usage, files, export and delete" />
        <Go page="plugins" icon="plugin" label="Plugins" hint="Buffer, and other services" />
        <Go page="inbox" icon="mail" label="Mail" hint="What the app sent to your address" />
        <Go page="logs" icon="logs" label="Logs" hint="Problems, state, and your sign-ins" />
      </div>
      <div className="group">
        <button className="cell danger" type="button" onClick={() => ask({ title: 'Sign out?', text: 'Your chats stay on your Mac.', ok: 'Sign out', run: signOut })}><Icon name="logout" /><span className="cell-main"><b>Sign out</b></span></button>
      </div>
    </div>
  );
}

function Go({ page, icon, label, hint }: { page: string; icon: IconName; label: string; hint: string }) {
  return <button className="cell" type="button" onClick={() => navigate('/app/' + page)}><Icon name={icon} /><span className="cell-main"><b>{label}</b><small>{hint}</small></span><Icon name="chevron-r" size="sm" /></button>;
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
