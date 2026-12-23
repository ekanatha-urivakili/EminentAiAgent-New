import { app, navigate, routeOf } from '../state/app';

/** The shortcuts of the app. A window that is open keeps the keyboard for itself. */
export function listenForKeys(): void {
  document.addEventListener('keydown', (e) => {
    if (!(e.metaKey || e.ctrlKey) || e.altKey || app.get().phase !== 'ready' || document.querySelector('dialog[open]')) return;
    const key = e.key.toLowerCase();
    if (e.shiftKey && key === 'o') navigate('/app/new');
    else if (!e.shiftKey && key === 'k') {
      if (!focusSearch()) { navigate('/app/'); requestAnimationFrame(focusSearch); }
    } else if (!e.shiftKey && key === 'u' && routeOf(app.get().path).tab === 'chats') document.querySelector<HTMLButtonElement>('.composer .attach')?.click();
    else if (!e.shiftKey && key === ',') navigate('/app/settings');
    else return;
    e.preventDefault();
  });
}
function focusSearch(): boolean {
  const field = [...document.querySelectorAll<HTMLInputElement>('.chats .search input')].find((el) => el.offsetParent);
  field?.focus();
  return !!field;
}
