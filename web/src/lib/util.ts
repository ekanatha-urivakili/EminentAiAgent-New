export async function copyText(text: string): Promise<boolean> {
  try { await navigator.clipboard.writeText(text); return true; } catch { return false; }
}

export const readAsDataURL = (blob: Blob) => new Promise<string>((resolve, reject) => {
  const reader = new FileReader();
  reader.onload = () => resolve(reader.result as string);
  reader.onerror = () => reject(new Error('could not read the file'));
  reader.readAsDataURL(blob);
});

/** Makes a photo small enough to send. A phone takes pictures of 12 megapixels and more. */
export async function preparePicture(file: File): Promise<string> {
  const source = await readAsDataURL(file);
  const img = new Image();
  img.src = source;
  try { await img.decode(); } catch { throw new Error('that file is not a readable image'); }
  const scale = Math.min(1, 1600 / Math.max(img.naturalWidth, img.naturalHeight));
  if (scale === 1 && file.size <= 1.5 * 1024 * 1024 && /^image\/(png|jpeg|webp|gif)$/.test(file.type)) return source;
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(img.naturalWidth * scale);
  canvas.height = Math.round(img.naturalHeight * scale);
  const g = canvas.getContext('2d')!;
  g.fillStyle = '#ffffff';
  g.fillRect(0, 0, canvas.width, canvas.height);
  g.drawImage(img, 0, 0, canvas.width, canvas.height);
  const out = canvas.toDataURL('image/jpeg', 0.9);
  return out.length > 2.2 * 1024 * 1024 ? canvas.toDataURL('image/jpeg', 0.75) : out;
}

export function readStored<T>(key: string, fallback: T): T {
  try { const raw = localStorage.getItem(key); return raw === null ? fallback : JSON.parse(raw) as T; } catch { return fallback; }
}
export function store(key: string, value: unknown): void {
  try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* private window or full */ }
}

const PICTURE = /!\[([^\]\n]*)\]\((data:[^)\s]*|\/api\/(?:uploads|shared)\/[^)\s]*)\)/g;
export const withoutPictures = (content: string, instead = '') => content.replace(PICTURE, instead);
export const picturesIn = (content: string) => [...content.matchAll(PICTURE)].map((m) => m[0]);

export function shortDate(iso: string): string {
  const date = new Date(iso);
  const days = Math.floor((new Date().setHours(0, 0, 0, 0) - new Date(iso).setHours(0, 0, 0, 0)) / 86_400_000);
  if (days <= 0) return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  if (days === 1) return 'Yesterday';
  return date.toLocaleDateString([], days < 7 ? { weekday: 'long' } : { day: 'numeric', month: 'short', year: '2-digit' });
}
