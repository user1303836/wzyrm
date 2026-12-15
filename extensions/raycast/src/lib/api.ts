import { getPreferenceValues } from "@raycast/api";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { Writable } from "node:stream";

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

const DEFAULT_TIMEOUT_MS = 8000;
const DOWNLOAD_TIMEOUT_MS = 30000;

function isLocalHost(hostWithoutPort: string): boolean {
  const h = hostWithoutPort.toLowerCase().replace(/^\[|\]$/g, "");
  if (h === "localhost" || h === "127.0.0.1" || h === "::1" || h === "0.0.0.0") return true;
  if (h.endsWith(".local") || h.endsWith(".lan")) return true;
  if (/^10\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(h)) return true;
  if (/^192\.168\.\d{1,3}\.\d{1,3}$/.test(h)) return true;
  const tailnet = /^100\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(h);
  if (tailnet && Number(tailnet[1]) >= 64 && Number(tailnet[1]) <= 127) return true;
  const m172 = /^172\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(h);
  if (m172) {
    const second = Number(m172[1]);
    if (second >= 16 && second <= 31) return true;
  }
  return false;
}

export function normalizeHubUrl(raw: string): string {
  const trimmed = raw.split(/[?#]/, 1)[0].trim().replace(/\/+$/, "");
  if (!trimmed) return "http://127.0.0.1:7433";
  if (/^https?:\/\//i.test(trimmed)) return trimmed;

  const authority = trimmed.split("/")[0];
  const host = authority.startsWith("[")
    ? authority.slice(0, authority.indexOf("]") + 1)
    : authority.split(":")[0];
  const scheme = isLocalHost(host) ? "http" : "https";
  return `${scheme}://${trimmed}`;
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

export function isSameHubOrigin(targetUrl: string, hubUrl = getHubUrl()): boolean {
  try {
    const target = new URL(targetUrl);
    const hub = new URL(hubUrl);
    return (target.protocol === "http:" || target.protocol === "https:") && target.origin === hub.origin;
  } catch {
    return false;
  }
}

export function resolveApiUrl(apiPath: string): string {
  if (!apiPath) return "";
  if (/^https?:\/\//i.test(apiPath)) return apiPath;
  if (apiPath.startsWith("//")) {
    try {
      const hub = new URL(getHubUrl());
      return `${hub.protocol}${apiPath}`;
    } catch {
      return `https:${apiPath}`;
    }
  }
  const base = getHubUrl();
  return apiPath.startsWith("/") ? `${base}${apiPath}` : `${base}/${apiPath}`;
}

export function resolveAssetUrl(assetPath?: string): string {
  if (!assetPath) return "";
  const resolved = resolveApiUrl(assetPath);
  if (!isSameHubOrigin(resolved)) return resolved;
  const url = new URL(resolved);
  url.searchParams.delete("token");
  return url.href;
}

export function authenticatedAssetUrl(assetPath?: string): string {
  const resolved = resolveAssetUrl(assetPath);
  const token = getApiToken();
  if (!token || !isSameHubOrigin(resolved)) return resolved;
  const url = new URL(resolved);
  if (url.pathname.startsWith("/api/")) url.searchParams.set("token", token);
  return url.href;
}

export function getDownloadUrl(contentUrl: string): string {
  const resolved = authenticatedAssetUrl(contentUrl);
  const sep = resolved.includes("?") ? "&" : "?";
  return `${resolved}${sep}download=1`;
}

export function getWzyrmChannelUrl(channelSlug?: string): string {
  const slug = channelSlug || "_";
  return `${getHubUrl()}/#channel/${encodeURIComponent(slug)}`;
}

function authHeaders(targetUrl: string, extra: Record<string, string> = {}): Record<string, string> {
  const headers: Record<string, string> = {
    "X-Device-Name": "raycast",
    ...extra,
  };
  const token = getApiToken();
  if (token && isSameHubOrigin(targetUrl)) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  return headers;
}

function createRequestSignal(callerSignal?: AbortSignal, timeoutMs = DEFAULT_TIMEOUT_MS): {
  signal: AbortSignal;
  didTimeout: () => boolean;
  cleanup: () => void;
} {
  const controller = new AbortController();
  let timedOut = false;

  const onCallerAbort = () => controller.abort(callerSignal?.reason);
  if (callerSignal) {
    if (callerSignal.aborted) {
      controller.abort(callerSignal.reason);
    } else {
      callerSignal.addEventListener("abort", onCallerAbort, { once: true });
    }
  }

  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort(new Error("timeout"));
  }, timeoutMs);

  return {
    signal: controller.signal,
    didTimeout: () => timedOut,
    cleanup: () => {
      clearTimeout(timer);
      if (callerSignal) {
        callerSignal.removeEventListener("abort", onCallerAbort);
      }
    },
  };
}

function formatNetworkError(err: unknown, didTimeout: boolean): Error {
  const hub = getHubUrl();
  if (didTimeout) {
    return new Error(`Hub timed out at ${hub} — check Hub URL or network connection`);
  }
  if (err instanceof Error && err.name === "AbortError") {
    return err;
  }
  return new Error(`Hub unreachable at ${hub} — make sure wzyrmd is running`);
}

function formatHttpError(status: number, serverMessage?: string): Error {
  if (status === 401) {
    return new Error("Unauthorized — check API Token in Extension Preferences");
  }
  if (status === 403) {
    return new Error("Forbidden — check API Token scopes in Extension Preferences");
  }
  return new Error(serverMessage || `Hub returned HTTP ${status}`);
}

async function requestJSON<T>(apiPath: string, init: RequestInit = {}): Promise<T> {
  const url = resolveApiUrl(apiPath);
  const { signal, didTimeout, cleanup } = createRequestSignal(init.signal ?? undefined, DEFAULT_TIMEOUT_MS);

  let resp: Response;
  try {
    resp = await fetch(url, {
      ...init,
      signal,
      headers: authHeaders(url, init.headers as Record<string, string> | undefined),
    });
  } catch (err) {
    cleanup();
    throw formatNetworkError(err, didTimeout());
  }

  try {
    if (!resp.ok) {
      let serverMsg: string | undefined;
      try {
        const data = (await resp.json()) as { error?: string };
        if (data?.error) serverMsg = data.error;
      } catch {
        // non-JSON error body
      }
      throw formatHttpError(resp.status, serverMsg);
    }
    if (resp.status === 204) return undefined as T;
    return (await resp.json()) as T;
  } finally {
    cleanup();
  }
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

  const url = resolveApiUrl(att.content_url);
  if (!isSameHubOrigin(url)) {
    throw new Error("Refused to download attachment from off-origin URL");
  }

  const managed = att.storage_mode !== "linked";
  const cached = await fs.promises.stat(dest).catch(() => undefined);
  if (managed && cached?.isFile() && cached.size === att.size_bytes) return dest;

  await fs.promises.mkdir(dir, { recursive: true });
  const temp = path.join(dir, randomUUID() + ".part");
  const { signal, didTimeout, cleanup } = createRequestSignal(undefined, DOWNLOAD_TIMEOUT_MS);
  try {
    const resp = await fetch(url, { headers: authHeaders(url), signal }).catch(err => {
      throw formatNetworkError(err, didTimeout());
    });
    if (!resp.ok) {
      throw formatHttpError(resp.status, `Failed to fetch attachment (HTTP ${resp.status})`);
    }
    if (!resp.body) throw new Error("Incomplete attachment download");
    const output = fs.createWriteStream(temp, { flags: "wx", mode: 0o600 });
    await resp.body.pipeTo(Writable.toWeb(output), { signal });
    if (managed && output.bytesWritten !== att.size_bytes) throw new Error("Incomplete attachment download");
    await fs.promises.rename(temp, dest);
    return dest;
  } catch (err) {
    await fs.promises.unlink(temp).catch(() => {});
    throw didTimeout() ? formatNetworkError(err, true) : err;
  } finally {
    cleanup();
  }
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
