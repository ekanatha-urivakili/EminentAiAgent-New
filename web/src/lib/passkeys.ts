import { api } from '../api/client';
import type { PasskeyOptions, User } from '../api/types';

const fromB64 = (t: string) => Uint8Array.from(atob(t), (c) => c.charCodeAt(0));
const toB64 = (b: ArrayBuffer) => btoa(Array.from(new Uint8Array(b), (n) => String.fromCharCode(n)).join(''));
/** Browsers refuse passkeys on an IP address. */
export const passkeysHere = () => 'PublicKeyCredential' in window && !/^[\d.]+$|^\[/.test(location.hostname);

export async function usePasskey(step: PasskeyOptions): Promise<User> {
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

export interface NewPasskey { ticket: string; challenge: string; rp_id: string; user_id: string; user_name: string; algorithm: number; exclude: string[] }
/** Asks this device for a new passkey, and returns what the gateway needs to know about it. */
export async function createPasskey(o: NewPasskey, displayName: string): Promise<Record<string, string>> {
  const cred = await navigator.credentials.create({ publicKey: {
    challenge: fromB64(o.challenge), rp: { id: o.rp_id, name: 'EminentAI Local' },
    user: { id: fromB64(o.user_id), name: o.user_name, displayName: displayName || o.user_name },
    pubKeyCredParams: [{ type: 'public-key', alg: o.algorithm }], excludeCredentials: o.exclude.map((id) => ({ type: 'public-key', id: fromB64(id) })),
    authenticatorSelection: { residentKey: 'required', userVerification: 'required' }, attestation: 'none', timeout: 120_000,
  } }) as PublicKeyCredential;
  const made = cred.response as AuthenticatorAttestationResponse;
  const here = /iPhone/.test(navigator.userAgent) ? 'This iPhone' : /Mac/.test(navigator.userAgent) ? 'This Mac' : 'This device';
  return {
    ticket: o.ticket, name: cred.authenticatorAttachment === 'platform' ? here : 'Phone or security key',
    client_data_json: toB64(made.clientDataJSON), authenticator_data: toB64(made.getAuthenticatorData()), public_key: toB64(made.getPublicKey()!),
  };
}
