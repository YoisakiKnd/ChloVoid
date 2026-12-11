export interface Note {
  path: string;
  content: string;
  sha256: string;
  updated_at: string;
}

export interface TreeNode {
  name: string;
  path: string;
  type: 'directory' | 'file';
  children?: TreeNode[];
}

export interface Memo {
  id: string;
  created_at: string;
  body: string;
}

export interface MemoPage {
  items: Memo[];
  next_cursor: string;
}

export interface Hit {
  kind: 'note' | 'memo';
  key: string;
  snippet: string;
}

export interface NoteResult {
  status: 'ok' | 'conflict';
  note?: Note;
  conflict_path?: string;
}

export class HttpError extends Error {
  constructor(public status: number, public payload: Record<string, unknown>) {
    super(typeof payload.error === 'string' ? payload.error : '请求失败');
  }
}

export async function request<T>(token: string, route: string, options: RequestInit = {}): Promise<T> {
  const headers = new Headers(options.headers);
  headers.set('Authorization', 'Bearer ' + token);
  if (typeof options.body === 'string') headers.set('Content-Type', 'application/json');
  const response = await fetch('/api' + route, { ...options, headers, cache: 'no-store' });
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) throw new HttpError(response.status, payload);
  return payload as T;
}

export function noteRoute(path: string) {
  return '/notes/' + path.split('/').map(encodeURIComponent).join('/');
}

export function nowMemo(body: string): Memo {
  const now = Date.now();
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  let timestamp = now;
  for (let i = 5; i >= 0; i--) {
    bytes[i] = timestamp % 256;
    timestamp = Math.floor(timestamp / 256);
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x70;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (value) => value.toString(16).padStart(2, '0')).join('');
  const id = [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-');
  return { id, created_at: new Date(now).toISOString(), body };
}
