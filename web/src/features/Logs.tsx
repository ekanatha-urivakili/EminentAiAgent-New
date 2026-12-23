import { useCallback, useEffect, useState } from 'react';
import { api, messageOf } from '../api/client';
import type { Health, Logs as LogList } from '../api/types';
import { Failure, SubPage } from './parts';

const TEXT: Record<string, string> = {
  gateway_starting: 'The app started', postgres_ready_and_migrated: 'The database is ready', gateway_shutting_down: 'The app is stopping',
  interrupted_generations_recovered: 'Replies cut off by a restart were closed', ollama_unreachable: 'Ollama did not answer a chat', model_api_failed: 'A cloud model did not answer',
  configuration_invalid: 'The app could not start with these settings', list_models_failed: 'The model list could not be read', context_length_failed: 'The model size could not be read',
  image_generation_failed: 'An image could not be made', video_generation_failed: 'A video could not be made', remix_plan_failed: 'The pictures for a new set could not be read', style_read_failed: 'The style of an example could not be read',
  gif_generation_failed: 'A GIF could not be made', buffer_request_failed: 'Buffer did not answer', image_engine_status_failed: 'The image and voice helper did not answer', image_engine_stop_failed: 'The image engine did not stop cleanly',
  chat_model_release_failed: 'The chat model could not be unloaded before an image', transcription_failed: 'A recording could not be transcribed', document_read_failed: 'A document could not be read',
  data_key_invalid: 'The data key is missing or invalid, so authenticator apps are off', generation_save_failed: 'A reply could not be saved', generation_checkpoint_failed: 'A reply could not be saved while it was being written',
  prompt_injection_signal_detected: 'A message or file contained text that tries to give the model orders',
  job_search_failed: 'A job search failed', job_digest_mail_failed: 'A digest of jobs could not be mailed', inbox_failed: 'The mail inbox did not answer',
  'auth.login': 'Signed in', 'auth.login_passkey': 'Signed in with a passkey', 'auth.login_mfa': 'Signed in with a second step', 'auth.register': 'Created the account',
  'folder.allow': 'Allowed a project folder', 'folder.change': 'Changed what agents may do in a folder', 'folder.remove': 'Removed a project folder',
  'auth.password_change': 'Changed the password', 'auth.password_reset': 'Reset the password', 'auth.logout_others': 'Signed out other devices',
  'auth.totp_enable': 'Turned on the authenticator app', 'auth.totp_remove': 'Removed the authenticator app', 'auth.recovery_codes': 'Created new recovery codes',
  'auth.passkey_add': 'Added a passkey', 'auth.passkey_remove': 'Removed a passkey', 'conversations.delete_all': 'Deleted all chats',
  'connector.connect': 'Connected a plugin', 'connector.disconnect': 'Disconnected a plugin', 'buffer.post.draft': 'Sent a draft to Buffer', 'buffer.post.queue': 'Added a post to the Buffer queue',
  'agent.approve': 'Approved an agent step', 'agent.reject': 'Rejected an agent step', 'jobs.key_save': 'Saved the key of a job board', 'jobs.key_remove': 'Removed the key of a job board',
  'inbox.read': 'Read a message in the inbox', 'import.legacy': 'Imported data of the old app',
};
export const logText = (id: string) => TEXT[id] ?? (id.startsWith('agent.tool.') ? 'Used the tool ' + id.slice(11) : id.replace(/[._]/g, ' ').replace(/^./, (c) => c.toUpperCase()));
const LEVELS: Record<string, string> = { error: 'Error', warn: 'Warning', info: 'Information' };
const KINDS = [['problems', 'Problems'], ['app', 'App'], ['activity', 'Your activity']] as const;
const STATES: Record<string, string> = { ok: 'Works', ready: 'Works', degraded: 'Works in part', unconfigured: 'Not in use', optional: 'Not connected, works without it' };
const works = (state: string) => state === 'ok' || state === 'ready';

export function Logs() {
  const [logs, setLogs] = useState<LogList | null>(null);
  const [health, setHealth] = useState<Health | null>(null);
  const [error, setError] = useState('');
  const [kind, setKind] = useState<(typeof KINDS)[number][0]>('problems');
  const load = useCallback(async () => {
    try { setLogs(await api<LogList>('/api/logs')); setError(''); } catch (err) { setError(messageOf(err)); }
    // Anything that is down makes this an error reply, which still says what is wrong.
    setHealth(await fetch('/api/health', { credentials: 'same-origin' }).then((r) => r.json() as Promise<Health>).catch(() => null));
  }, []);
  useEffect(() => { void load(); }, [load]);
  const rows = !logs ? [] : kind === 'activity'
    ? logs.activity.map((a) => ({ time: a.time, level: 'info', text: (a.agent ? a.agent + ': ' : '') + logText(a.action), detail: a.agent && a.decision ? 'Decision: ' + a.decision : '' }))
    : logs.app.filter((e) => kind === 'app' || e.level !== 'info').map((e) => ({ time: e.time, level: e.level, text: logText(e.event) + (e.count > 1 ? ` (${e.count} times)` : ''), detail: e.detail ?? '' }));
  const parts: [string, string][] = health ? [['Gateway', health.status], [health.model_service || 'Ollama', health.ollama], ['Database', health.postgres], ['Redis', health.redis === 'ok' ? 'ok' : 'optional']] : [];
  return (
    <SubPage title="Logs" note="What went wrong, and what happened in your account. Chats are never logged." action={<button className="btn sm" type="button" onClick={() => void load()}>Refresh</button>}>
      <section aria-label="State">
        <div className="group">{parts.map(([name, state]) => (
          <div key={name} className="cell"><i className={'log-dot ' + (works(state) ? 'ok' : state in STATES ? 'warn' : 'error')} /><span className="cell-main"><b>{name}</b></span><span className="muted">{STATES[state] ?? 'Does not answer'}</span></div>
        ))}</div>
      </section>
      <section aria-label="Entries">
        <div className="segments flush" role="radiogroup" aria-label="Show">{KINDS.map(([id, label]) => <label key={id}><input type="radio" name="logs" checked={kind === id} onChange={() => setKind(id)} /><span>{label}</span></label>)}</div>
        {logs && <p className="muted small">{kind === 'activity' ? 'Sign-ins, changes to security, and steps of agents.' : `Since the app started${logs.since ? ', ' + new Date(logs.since).toLocaleString() : ''}.${logs.admin ? '' : ' Only the admin sees technical details.'}`}</p>}
        {error && <Failure text={error} retry={() => void load()} />}
        {!logs && !error && <p className="muted" aria-busy="true">Loading…</p>}
        {logs && !rows.length && <div className="card"><p className="muted">{kind === 'problems' ? 'No problems since the app started.' : 'Nothing yet.'}</p></div>}
        {rows.length > 0 && <ul className="group log">{rows.map((r, i) => (
          <li key={i} className="cell"><i className={'log-dot ' + r.level} role="img" aria-label={LEVELS[r.level] ?? 'Information'} />
            <span className="cell-main"><span>{r.text}</span>{r.detail && <code>{r.detail}</code>}<small><time dateTime={r.time}>{new Date(r.time).toLocaleString()}</time></small></span></li>
        ))}</ul>}
      </section>
    </SubPage>
  );
}
