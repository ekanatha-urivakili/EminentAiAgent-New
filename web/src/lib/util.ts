export async function copyText(text: string): Promise<boolean> {
  try { await navigator.clipboard.writeText(text); return true; } catch { return false; }
}

/** Hands a file to the share sheet, which is the way to Photos and Files on an iPhone, or downloads it. */
export async function saveFile(blob: Blob, name: string): Promise<void> {
  const file = new File([blob], name, { type: blob.type });
  if (navigator.canShare?.({ files: [file] })) {
    try { await navigator.share({ files: [file] }); } catch (err) { if ((err as Error).name !== 'AbortError') throw err; }
    return;
  }
  const link = Object.assign(document.createElement('a'), { href: URL.createObjectURL(blob), download: name });
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 10_000);
}

/** The security policy does not let fetch() read data: addresses, so those are decoded here. */
export async function readPicture(src: string): Promise<Blob> {
  const data = /^data:([^;,]+);base64,(.*)$/.exec(src);
  if (data) return new Blob([Uint8Array.from(atob(data[2]!), (c) => c.charCodeAt(0))], { type: data[1] });
  const answer = await fetch(src);
  if (!answer.ok) throw new Error('the picture could not be read');
  return answer.blob();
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
/** The pictures of a message, without its videos. */
export const picturesOf = (content: string) => [...content.matchAll(PICTURE)].filter((m) => !m[2]!.endsWith('?type=video')).map((m) => ({ name: m[1]!, src: m[2]! }));

export const fileSize = (bytes: number) => (bytes < 1024 ? `${bytes} B` : bytes < 1024 * 1024 ? `${Math.round(bytes / 1024)} KB` : `${(bytes / 1024 / 1024).toFixed(1)} MB`);

export function shortDate(iso: string): string {
  const date = new Date(iso);
  const days = Math.floor((new Date().setHours(0, 0, 0, 0) - new Date(iso).setHours(0, 0, 0, 0)) / 86_400_000);
  if (days <= 0) return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  if (days === 1) return 'Yesterday';
  return date.toLocaleDateString([], days < 7 ? { weekday: 'long' } : { day: 'numeric', month: 'short', year: '2-digit' });
}
