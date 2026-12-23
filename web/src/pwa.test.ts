import { expect, it, vi } from 'vitest';
import { createStore } from './state/store';

const app = createStore({ jobs: 1, updateReady: false });
vi.mock('./state/app', () => ({ app }));

it('an update waits for the pictures that are being made', async () => {
  const reload = vi.fn();
  let changed = () => {};
  vi.stubEnv('PROD', true);
  vi.stubGlobal('location', { reload });
  vi.stubGlobal('navigator', { serviceWorker: { controller: {}, addEventListener: (_: string, fn: () => void) => { changed = fn; }, register: () => new Promise(() => {}) } });
  (await import('./pwa')).registerWorker();
  changed(); // the person took the new version in another tab
  expect(reload).not.toHaveBeenCalled();
  app.set({ jobs: 0 });
  expect(reload).toHaveBeenCalled();
});
