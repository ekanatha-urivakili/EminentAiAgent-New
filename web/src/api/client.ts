export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly code?: string, readonly mode?: string) { super(message); }
  /** The gateway did not answer: the Mac sleeps, the tunnel is down, or the phone is offline. */
  get unreachable() { return this.status === 0 || this.status >= 520 || this.status === 502 || this.status === 504; }
}

let onSignedOut = () => {};
export function whenSignedOut(fn: () => void) { onSignedOut = fn; }

export async function api<T = unknown>(path: string, method = 'GET', body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const init: RequestInit = { method, headers: { ...headers }, credentials: 'same-origin' };
  if (body !== undefined) {
    init.headers = { ...headers, 'Content-Type': 'application/json' };
    init.body = JSON.stringify(body);
  }
  return readReply<T>(fetch(path, init), path.startsWith('/api/auth/'));
}

/** signIn: here 401 is an answer about a password, and does not mean that the session ended. */
export async function readReply<T>(request: Promise<Response>, signIn = false): Promise<T> {
  let resp: Response;
  try { resp = await request; } catch { throw new ApiError('Your Mac cannot be reached.', 0); }
  const data = await resp.json().catch(() => null) as { error?: string; code?: string; mode?: string } | null;
  if (!resp.ok) {
    if (resp.status === 401 && !signIn) onSignedOut();
    const err = new ApiError(data?.error ?? `HTTP ${resp.status}`, resp.status, data?.code, data?.mode);
    if (!data && err.unreachable) err.message = 'Your Mac cannot be reached.'; // the error page of a tunnel
    throw err;
  }
  if (data === null) throw new ApiError('The answer was not readable.', resp.status);
  return data as T;
}

export const messageOf = (err: unknown) => (err instanceof Error ? err.message : String(err));
export const newKey = () => crypto.randomUUID?.() ?? Date.now().toString(36) + Math.random().toString(36).slice(2);
