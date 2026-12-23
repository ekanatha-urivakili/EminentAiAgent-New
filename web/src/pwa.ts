import { app } from './state/app';

let waiting: ServiceWorker | null = null;

export function registerWorker(): void {
  if (!('serviceWorker' in navigator) || !import.meta.env.PROD) return;
  const container = navigator.serviceWorker;
  const hadWorker = !!container.controller;
  let reloading = false;
  container.addEventListener('controllerchange', () => {
    if (!hadWorker || reloading) return; // the first worker takes over a page that is already current
    reloading = true;
    // Another tab can start this. The pictures that this one is making would be lost, so they are finished first.
    const reload = () => { if (!app.get().jobs) location.reload(); };
    app.subscribe(reload);
    reload();
  });
  container.register('/app/sw.js', { scope: '/app/', updateViaCache: 'none' }).then((reg) => {
    const offer = (worker: ServiceWorker | null) => {
      if (!worker || !container.controller) return; // nothing older to replace
      waiting = worker;
      app.set({ updateReady: true });
    };
    offer(reg.waiting);
    reg.addEventListener('updatefound', () => {
      const next = reg.installing;
      next?.addEventListener('statechange', () => { if (next.state === 'installed') offer(next); });
    });
    // An installed app can stay open for days.
    document.addEventListener('visibilitychange', () => { if (!document.hidden) reg.update().catch(() => {}); });
  }).catch(() => { /* a certificate that is not trusted, or a private window: the app works without it */ });
}

export function applyUpdate(): void {
  if (waiting) waiting.postMessage('activate');
  else location.reload();
}

/** Installed on the Home Screen or in the Dock. */
export const isInstalled = () =>
  matchMedia('(display-mode: standalone)').matches || (navigator as { standalone?: boolean }).standalone === true;

export const isIOS = () => /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Mac/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
