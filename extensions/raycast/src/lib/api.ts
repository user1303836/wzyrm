import { getPreferenceValues } from "@raycast/api";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

export interface Preferences {
  hubUrl: string;
  apiToken?: string;
}

export interface Channel {
  id: string;
  slug: string;
  name: string;
  icon: string;
  kind: "stream" | "scratchpad";
  default_view: "stream" | "grid";
  item_count: number;
  pinned_count?: number;
  created_at: string;
}

export interface Attachment {
  id: string;
  item_id: string;
  kind: "image" | "video" | "audio" | "document" | "file";
  storage_mode: "managed" | "cow_clone" | "linked";
  storage_backend: "local" | "s3";
  blob_hash?: string;
  linked_path?: string;
  source_offline?: boolean;
  filename: string;
  mime_type: string;
  size_bytes: number;
  width?: number;
  height?: number;
  duration_ms?: number;
  thumb_url?: string;
  content_url: string;
  extracted_text?: string;
  created_at: string;
}

export interface LinkEmbed {
  id: string;
  item_id: string;
  url: string;
  canonical_url?: string;
  domain: string;
  title?: string;
  description?: string;
  image_url?: string;
  favicon_url?: string;
  status: "pending" | "ready" | "failed";
  created_at: string;
}

export interface Tag {
  id: string;
  name: string;
  source?: string;
  count?: number;
}

export interface Item {
  id: string;
  seq: number;
  channel_id: string;
  channel_slug?: string;
  thread_id?: string | null;
  author_kind: "user" | "agent" | "plugin" | "webhook";
  author_name: string;
  source_device?: string;
  body: string;
  pinned: boolean;
  created_at: string;
  updated_at: string;
  attachments?: Attachment[];
  links?: LinkEmbed[];
  tags?: Tag[];
  reply_count?: number;
}

export interface PostItemInput {
  body: string;
  tags?: string[];
  pinned?: boolean;
  source_device?: string;
}

export function normalizeHubUrl(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, "");
  if (!trimmed) return "http://127.0.0.1:7433";
  if (!/^https?:\/\//i.test(trimmed)) {
    return `https://${trimmed}`;
  }
  return trimmed;
}

export function getHubUrl(): string {
  const prefs = getPreferenceValues<Preferences>();
  return normalizeHubUrl(prefs.hubUrl || "http://127.0.0.1:7433");
}

export function getApiToken(): string | undefined {
  const prefs = getPreferenceValues<Preferences>();
  const trimmed = prefs.apiToken?.trim();
  return trimmed ? trimmed : undefined;
}

export function resolveApiUrl(apiPath: string): string {
  if (!apiPath) return "";
  if (/^https?:\/\//i.test(apiPath)) return apiPath;
  const base = getHubUrl();
  return apiPath.startsWith("/") ? `${base}${apiPath}` : `${base}/${apiPath}`;
}

export function resolveAssetUrl(assetPath?: string): string {
  if (!assetPath) return "";
  const resolved = resolveApiUrl(assetPath);
  const token = getApiToken();
  if (token && resolved.includes("/api/")) {
    const sep = resolved.includes("?") ? "&" : "?";
    return `${resolved}${sep}token=${encodeURIComponent(token)}`;
  }
  return resolved;
}

export function getDownloadUrl(contentUrl: string): string {
  const resolved = resolveAssetUrl(contentUrl);
  const sep = resolved.includes("?") ? "&" : "?";
  return `${resolved}${sep}download=1`;
}

export function getWzyrmChannelUrl(channelSlug?: string): string {
  const slug = channelSlug || "_";
  return `${getHubUrl()}/#channel/${encodeURIComponent(slug)}`;
}

function authHeaders(extra: Record<string, string> = {}): Record<string, string> {
  const headers: Record<string, string> = {
    "X-Device-Name": "raycast",
    ...extra,
  };
  const token = getApiToken();
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  return headers;
}

async function requestJSON<T>(apiPath: string, init: RequestInit = {}): Promise<T> {
  const resp = await fetch(resolveApiUrl(apiPath), {
    ...init,
    headers: authHeaders(init.headers as Record<string, string> | undefined),
  });
  if (!resp.ok) {
    let message = `HTTP ${resp.status}`;
    try {
      const data = (await resp.json()) as { error?: string };
      if (data?.error) message = data.error;
    } catch {
      // keep status message
    }
    throw new Error(message);
  }
  if (resp.status === 204) return undefined as T;
  return (await resp.json()) as T;
}

export async function listChannels(signal?: AbortSignal): Promise<Channel[]> {
  return requestJSON<Channel[]>("/api/v1/channels", { signal });
}

export async function listRecentItems(limit = 40, signal?: AbortSignal): Promise<Item[]> {
  const params = new URLSearchParams({ limit: String(limit) });
  return requestJSON<Item[]>(`/api/v1/items?${params.toString()}`, { signal });
}

export async function searchItems(query: string, limit = 60, signal?: AbortSignal): Promise<Item[]> {
  const params = new URLSearchParams({ q: query, limit: String(limit) });
  const res = await requestJSON<{ query: string; results: Item[] }>(`/api/v1/search?${params.toString()}`, {
    signal,
  });
  return res.results ?? [];
}

export async function listGlobalMedia(
  opts: { channelSlug?: string; limit?: number; signal?: AbortSignal } = {}
): Promise<Item[]> {
  const params = new URLSearchParams({
    lens: "media",
    limit: String(opts.limit ?? 100),
  });
  if (opts.channelSlug && opts.channelSlug !== "all") {
    return requestJSON<Item[]>(
      `/api/v1/channels/${encodeURIComponent(opts.channelSlug)}/items?${params.toString()}`,
      { signal: opts.signal }
    );
  }
  return requestJSON<Item[]>(`/api/v1/items?${params.toString()}`, { signal: opts.signal });
}

export async function postItem(channelSlug: string, input: PostItemInput): Promise<Item> {
  return requestJSON<Item>(`/api/v1/channels/${encodeURIComponent(channelSlug)}/items`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      body: input.body,
      tags: input.tags && input.tags.length > 0 ? input.tags : undefined,
      pinned: input.pinned || false,
      source_device: input.source_device || "raycast",
    }),
  });
}

export async function downloadAttachmentToTemp(att: Attachment): Promise<string> {
  const safeName = path.basename(att.filename || att.id).replace(/[^a-zA-Z0-9._-]/g, "_") || att.id;
  const dir = path.join(os.tmpdir(), "wzyrm-raycast", att.id);
  const dest = path.join(dir, safeName);

  if (fs.existsSync(dest) && fs.statSync(dest).size > 0) {
    return dest;
  }

  fs.mkdirSync(dir, { recursive: true });
  const resp = await fetch(resolveApiUrl(att.content_url), { headers: authHeaders() });
  if (!resp.ok) {
    throw new Error(`Failed to fetch attachment (HTTP ${resp.status})`);
  }
  const buf = Buffer.from(await resp.arrayBuffer());
  fs.writeFileSync(dest, buf);
  return dest;
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val < 10 && idx > 0 ? val.toFixed(1) : Math.round(val)} ${units[idx]}`;
}

export function formatRelativeDate(iso: string): string {
  const diffSec = Math.max(0, Math.floor((Date.now() - Date.parse(iso)) / 1000));
  if (diffSec < 60) return "now";
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h`;
  if (diffSec < 604800) return `${Math.floor(diffSec / 86400)}d`;
  return new Date(iso).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}
