import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { ApiError, api, messageOf } from '../api/client';
import type { PasskeyOptions, SecondStep, User } from '../api/types';
import { Icon } from '../shell/Icon';
import { enter } from '../state/app';

const fromB64 = (t: string) => Uint8Array.from(atob(t), (c) => c.charCodeAt(0));
const toB64 = (b: ArrayBuffer) => btoa(Array.from(new Uint8Array(b), (n) => String.fromCharCode(n)).join(''));
/** Browsers refuse passkeys on an IP address. */
const passkeysHere = () => 'PublicKeyCredential' in window && !/^[\d.]+$|^\[/.test(location.hostname);

async function usePasskey(step: PasskeyOptions): Promise<User> {
  const cred = await navigator.credentials.get({ publicKey: {
    challenge: fromB64(step.challenge), rpId: step.rp_id, userVerification: 'required', timeout: 120_000,
    allowCredentials: (step.credential_ids ?? []).map((id) => ({ type: 'public-key', id: fromB64(id) })),
  } }) as PublicKeyCredential;
  const answer = cred.response as AuthenticatorAssertionResponse;
  return api<User>('/api/auth/login/passkey', 'POST', {
    ticket: step.ticket, credential_id: toB64(cred.rawId), client_data_json: toB64(answer.clientDataJSON),
    authenticator_data: toB64(answer.authenticatorData), signature: toB64(answer.signature),
  });
}
const explain = (err: unknown) => {
  if ((err as Error).name === 'NotAllowedError') return 'Cancelled, or no passkey was found for this address.';
  return err instanceof ApiError && err.status === 401 && !err.code ? 'That email and password do not match.' : messageOf(err);
};

type Pane = 'signin' | 'step' | 'signup' | 'forgot';
const TITLES: Record<Pane, [string, string]> = {
  signin: ['Welcome back', 'Sign in to continue.'],
  step: ['Two-step verification', 'Confirm that it is you.'],
  signup: ['Create your account', 'Chats are stored on the Mac that runs this app.'],
  forgot: ['Reset your password', 'The link goes to the inbox of the app on your Mac.'],
};

export function Auth() {
  const [pane, setPane] = useState<Pane>('signin');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [again, setAgain] = useState('');
  const [token, setToken] = useState('');
  const [needsToken, setNeedsToken] = useState(false);
  const [code, setCode] = useState('');
  const [step, setStep] = useState<SecondStep | null>(null);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ text: string; bad: boolean }>({ text: '', bad: false });
  const heading = useRef<HTMLHeadingElement>(null);
  const first = useRef(true);
  useEffect(() => { if (first.current) first.current = false; else heading.current?.focus(); }, [pane]);

  const go = (next: Pane) => { setPane(next); setNote({ text: '', bad: false }); setPassword(''); setAgain(''); setCode(''); };
  const fail = (text: string) => setNote({ text, bad: true });
  const run = async (fn: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setNote({ text: '', bad: false });
    try { await fn(); } catch (err) {
      if (err instanceof ApiError && err.code === 'expired') { go('signin'); fail('That took too long. Sign in again.'); }
      else fail(explain(err));
    }
    setBusy(false);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const address = email.trim().toLowerCase();
    if (pane !== 'step' && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(address)) { fail('Enter a valid email address.'); return; }
    if (pane === 'signup' && password.length < 8) { fail('Use at least 8 characters for the password.'); return; }
    if (pane === 'signup' && password !== again) { fail('The passwords do not match.'); return; }
    void run(async () => {
      if (pane === 'signin') {
        const answer = await api<User & { mfa?: SecondStep }>('/api/auth/login', 'POST', { email: address, password });
        if (!answer.mfa) { await enter(answer); return; }
        setStep(answer.mfa);
        go('step');
      } else if (pane === 'step') await enter(await api<User>('/api/auth/login/code', 'POST', { ticket: step?.ticket, code: code.trim() }));
      else if (pane === 'signup') {
        try { await enter(await api<User>('/api/auth/register', 'POST', { email: address, password, ...(needsToken ? { setup_token: token.trim() } : {}) })); }
        catch (err) {
          if (!(err instanceof ApiError && err.status === 403 && err.message.includes('setup_token'))) throw err;
          setNeedsToken(true);
          fail(needsToken ? 'That setup token is not correct.' : 'New accounts need the setup token. It is SETUP_TOKEN in the .env file on your Mac.');
        }
      } else {
        await api('/api/auth/forgot-password', 'POST', { email: address });
        setNote({ text: 'If an account exists, a reset link was sent.', bad: false });
      }
    });
  };
  const passkey = () => run(async () => enter(await usePasskey(step ?? await api<PasskeyOptions>('/api/auth/login/passkey/options', 'POST', {}))));

  const field = (label: string, value: string, set: (v: string) => void, props: Record<string, unknown>): ReactNode => (
    <label className="field">{label}<input className="input" value={value} onChange={(e) => set(e.target.value)} {...props} /></label>
  );
  const byCode = !!step && (step.totp || step.recovery);
  const byPasskey = pane === 'signin' ? passkeysHere() : pane === 'step' && !!step?.passkey && step.passkey_usable && passkeysHere();
  return (
    <main className="auth">
      <div className="auth-card">
        <div className="logo"><Icon name="spark" /></div>
        <h1 ref={heading} tabIndex={-1}>{TITLES[pane][0]}</h1>
        <p className="muted">{TITLES[pane][1]}</p>
        <form onSubmit={submit} noValidate>
          {pane !== 'step' && field('Email', email, setEmail, { type: 'email', name: 'email', autoComplete: 'username', autoCapitalize: 'none', spellCheck: false })}
          {pane === 'signin' && field('Password', password, setPassword, { type: 'password', name: 'password', autoComplete: 'current-password' })}
          {pane === 'signup' && <>
            {field('Password', password, setPassword, { type: 'password', autoComplete: 'new-password' })}
            {field('Repeat the password', again, setAgain, { type: 'password', autoComplete: 'new-password' })}
            {needsToken && field('Setup token', token, setToken, { autoComplete: 'off', autoCapitalize: 'none', spellCheck: false })}
          </>}
          {pane === 'step' && byCode && field(step.totp ? '6-digit or recovery code' : 'Recovery code', code, setCode, { autoComplete: 'one-time-code', autoCapitalize: 'none', spellCheck: false, autoFocus: true })}
          {pane === 'step' && step?.passkey && !byPasskey && <p className="muted small">Your passkey belongs to another address of this app.</p>}
          <p className={note.bad ? 'error' : 'muted'} role="alert">{note.text}</p>
          {(pane !== 'step' || byCode) && <button className="btn primary wide" type="submit" disabled={busy}>{{ signin: 'Sign in', step: 'Verify', signup: 'Create account', forgot: 'Send the link' }[pane]}</button>}
        </form>
        {byPasskey && <button className="btn wide" type="button" disabled={busy} onClick={passkey}><Icon name="finger" />{isPhone() ? 'Use Face ID or a passkey' : 'Use Touch ID or a passkey'}</button>}
        <div className="auth-links">
          {pane === 'signin' ? <><button type="button" onClick={() => go('signup')}>Create an account</button><button type="button" onClick={() => go('forgot')}>Forgot password?</button></>
            : <button type="button" onClick={() => { setStep(null); go('signin'); }}>Back to sign in</button>}
        </div>
      </div>
    </main>
  );
}
const isPhone = () => /iPhone|iPad/.test(navigator.userAgent);
