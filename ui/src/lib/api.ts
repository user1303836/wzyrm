import type {
  APIToken,
  BootstrapResponse,
  Category,
  Channel,
  Item,
  Thread,
  WSEvent
} from './types';
import { detectDefaultDevice } from './format';

const CHUNK_THRESHOLD_BYTES = 8 * 1024 * 1024; // >= 8 MB uses resumable chunked upload
const CHUNK_SIZE_BYTES = 4 * 1024 * 1024;

function baseHeaders(extra: Record<string, string> = {}): Record<string, string> {
  const h: Record<string, string> = {
    'X-Device-Name': detectDefaultDevice(),
    ...extra
  };
  const tok = localStorage.getItem('wzyrm_token');
  if (tok) h['Authorization'] = `Bearer ${tok}`;
  return h;
}

async function reqJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const resp = await fetch(path, {
    ...init,
    headers: baseHeaders(init.headers as Record<string, string> | undefined)
  });
  if (!resp.ok) {
    let msg = `HTTP ${resp.status}`;
    try {
      const err = await resp.json();
      if (err?.error) msg = err.error;
    } catch {}
    throw new Error(msg);
  }
  if (resp.status === 204) return undefined as T;
  return (await resp.json()) as T;
}

export async function fetchBootstrap(): Promise<BootstrapResponse> {
  return reqJSON<BootstrapResponse>('/api/v1/bootstrap');
}

export async function fetchGlobalItems(lens: string, before?: string, limit = 80): Promise<Item[]> {
  const p = new URLSearchParams({ limit: String(limit) });
  if (lens && lens !== 'everything') p.set('lens', lens);
  if (before) p.set('before', before);
  return reqJSON<Item[]>(`/api/v1/items?${p.toString()}`);
}

export async function fetchChannelItems(
  slug: string,
  opts: { threadId?: string | null; lens?: string; before?: string; limit?: number } = {}
): Promise<Item[]> {
  const p = new URLSearchParams({ limit: String(opts.limit ?? 80) });
  if (opts.threadId) p.set('thread_id', opts.threadId);
  if (opts.lens) p.set('lens', opts.lens);
  if (opts.before) p.set('before', opts.before);
  return reqJSON<Item[]>(`/api/v1/channels/${encodeURIComponent(slug)}/items?${p.toString()}`);
}

export async function fetchItem(id: string): Promise<Item> {
  return reqJSON<Item>(`/api/v1/items/${encodeURIComponent(id)}`);
}

export async function searchItems(query: string, limit = 60): Promise<Item[]> {
  const p = new URLSearchParams({ q: query, limit: String(limit) });
  const res = await reqJSON<{ query: string; results: Item[] }>(`/api/v1/search?${p.toString()}`);
  return res.results ?? [];
}

export async function createCategory(name: string): Promise<Category> {
  return reqJSON<Category>('/api/v1/categories', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
}

export async function updateCategory(
  id: string,
  patch: Partial<{ name: string; position: number; collapsed: boolean }>
): Promise<void> {
  await reqJSON(`/api/v1/categories/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export async function createChannel(payload: {
  name: string;
  icon?: string;
  category_id?: string | null;
  kind?: 'stream' | 'scratchpad';
  default_view?: 'stream' | 'grid';
  default_ttl_sec?: number | null;
}): Promise<Channel> {
  return reqJSON<Channel>('/api/v1/channels', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function updateChannel(
  idOrSlug: string,
  patch: Record<string, unknown>
): Promise<Channel> {
  return reqJSON<Channel>(`/api/v1/channels/${encodeURIComponent(idOrSlug)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export async function deleteChannel(idOrSlug: string): Promise<void> {
  await reqJSON(`/api/v1/channels/${encodeURIComponent(idOrSlug)}`, { method: 'DELETE' });
}

export async function createThread(
  channelSlug: string,
  payload: { title: string; icon?: string; parent_item_id?: string | null }
): Promise<Thread> {
  return reqJSON<Thread>(`/api/v1/channels/${encodeURIComponent(channelSlug)}/threads`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function deleteThread(id: string): Promise<void> {
  await reqJSON(`/api/v1/threads/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export interface UploadProgress {
  filename: string;
  loaded: number;
  total: number;
}

export async function uploadFileChunked(
  file: File | Blob,
  filename: string,
  mimeType: string,
  onProgress?: (p: UploadProgress) => void
): Promise<string> {
  const sess = await reqJSON<{ id: string; received_bytes: number }>('/api/v1/uploads', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      filename,
      mime_type: mimeType || 'application/octet-stream',
      total_size: file.size
    })
  });

  let offset = 0;
  while (offset < file.size) {
    const end = Math.min(offset + CHUNK_SIZE_BYTES, file.size);
    const slice = file.slice(offset, end);
    const resp = await fetch(`/api/v1/uploads/${encodeURIComponent(sess.id)}`, {
      method: 'PATCH',
      headers: baseHeaders({ 'X-Upload-Offset': String(offset) }),
      body: slice
    });
    if (!resp.ok) {
      throw new Error(`Chunk upload failed (${resp.status})`);
    }
    offset = end;
    onProgress?.({ filename, loaded: offset, total: file.size });
  }

  await reqJSON(`/api/v1/uploads/${encodeURIComponent(sess.id)}/complete`, { method: 'POST' });
  return sess.id;
}

export async function postItem(
  channelSlug: string,
  opts: {
    body?: string;
    threadId?: string | null;
    files?: { file: File | Blob; name: string; type: string }[];
    refItemIds?: string[];
    onProgress?: (p: UploadProgress) => void;
  }
): Promise<Item> {
  const files = opts.files ?? [];
  const hasLarge = files.some((f) => f.file.size >= CHUNK_THRESHOLD_BYTES);

  // Small/medium drops use a single fast multipart POST; large files stream via chunked upload sessions
  if (files.length > 0 && !hasLarge && !(opts.refItemIds && opts.refItemIds.length > 0)) {
    const form = new FormData();
    if (opts.body) form.append('body', opts.body);
    if (opts.threadId) form.append('thread_id', opts.threadId);
    form.append('source_device', detectDefaultDevice());
    for (const f of files) {
      form.append('files', f.file, f.name);
    }
    return reqJSON<Item>(`/api/v1/channels/${encodeURIComponent(channelSlug)}/items`, {
      method: 'POST',
      body: form
    });
  }

  const uploadIds: string[] = [];
  for (const f of files) {
    const uid = await uploadFileChunked(f.file, f.name, f.type, opts.onProgress);
    uploadIds.push(uid);
  }

  return reqJSON<Item>(`/api/v1/channels/${encodeURIComponent(channelSlug)}/items`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      body: opts.body ?? '',
      thread_id: opts.threadId ?? null,
      source_device: detectDefaultDevice(),
      upload_ids: uploadIds,
      ref_item_ids: opts.refItemIds ?? []
    })
  });
}

export async function updateItem(
  id: string,
  patch: Partial<{
    body: string;
    pinned: boolean;
    channel_id: string;
    channel_slug: string;
    thread_id: string;
    clear_thread: boolean;
    add_ref_ids: string[];
  }>
): Promise<Item> {
  return reqJSON<Item>(`/api/v1/items/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export async function deleteItem(id: string): Promise<void> {
  await reqJSON(`/api/v1/items/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function modifyItemTags(
  id: string,
  add: string[],
  remove: string[] = []
): Promise<Item> {
  return reqJSON<Item>(`/api/v1/items/${encodeURIComponent(id)}/tags`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ add, remove })
  });
}

export async function listTokens(): Promise<APIToken[]> {
  return reqJSON<APIToken[]>('/api/v1/tokens');
}

export async function createToken(
  name: string,
  scopes: string[]
): Promise<{ token: string; meta: APIToken }> {
  return reqJSON<{ token: string; meta: APIToken }>('/api/v1/tokens', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name, scopes })
  });
}

export async function revokeToken(id: string): Promise<void> {
  await reqJSON(`/api/v1/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function invokePluginAction(
  plugin: string,
  action: string,
  payload: Record<string, unknown>
): Promise<{ ok: boolean; output?: string }> {
  return reqJSON(`/api/v1/plugins/actions/${encodeURIComponent(plugin)}/${encodeURIComponent(action)}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export function connectEventSocket(opts: {
  getSinceSeq: () => number;
  onEvent: (ev: WSEvent) => void;
  onStatusChange: (connected: boolean) => void;
}): () => void {
  let ws: WebSocket | null = null;
  let closed = false;
  let retryMs = 800;
  let timer: ReturnType<typeof setTimeout> | null = null;

  function connect() {
    if (closed) return;
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const qs = new URLSearchParams();
    const seq = opts.getSinceSeq();
    if (seq > 0) qs.set('since_seq', String(seq));
    const tok = localStorage.getItem('wzyrm_token');
    if (tok) qs.set('token', tok);

    ws = new WebSocket(`${proto}//${location.host}/api/v1/events?${qs.toString()}`);

    ws.onopen = () => {
      retryMs = 800;
      opts.onStatusChange(true);
    };

    ws.onmessage = (msg) => {
      try {
        const ev = JSON.parse(msg.data) as WSEvent;
        opts.onEvent(ev);
      } catch {}
    };

    ws.onclose = () => {
      opts.onStatusChange(false);
      if (!closed) {
        timer = setTimeout(connect, retryMs);
        retryMs = Math.min(retryMs * 1.8, 12000);
      }
    };

    ws.onerror = () => {
      ws?.close();
    };
  }

  connect();

  return () => {
    closed = true;
    if (timer) clearTimeout(timer);
    ws?.close();
  };
}
