import { invoke } from '@tauri-apps/api/core';
import { listen, type UnlistenFn } from '@tauri-apps/api/event';
import { writeText } from '@tauri-apps/plugin-clipboard-manager';
import { open as openDialog } from '@tauri-apps/plugin-dialog';
import {
  isPermissionGranted,
  requestPermission,
  sendNotification,
} from '@tauri-apps/plugin-notification';
import type { EngineStatus, RemoteFileMeta } from '../types';

export const isTauri = (): boolean =>
  typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;

export const isWebRemote = (): boolean => !isTauri();

export const WEB_UNAUTHORIZED_EVENT = 'sift-web-unauthorized';

export interface WebAuthStatus {
  ok: boolean;
  authenticated: boolean;
  trustedTailscale?: boolean;
  appName?: string;
  appCnName?: string;
  appVersion?: string;
}

const webPickedFiles = new Map<string, File>();
let webFileSeq = 0;

function notifyWebUnauthorized() {
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent(WEB_UNAUTHORIZED_EVENT));
  }
}

async function webRpc<T = unknown>(
  method: string,
  params: Record<string, unknown> = {},
  timeoutSecs = 120,
): Promise<T> {
  const controller = new AbortController();
  const timer = window.setTimeout(() => controller.abort(), timeoutSecs * 1000);
  try {
    const resp = await fetch('/api/rpc', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ method, params }),
      signal: controller.signal,
    });
    if (resp.status === 401) {
      closeWebEvents();
      notifyWebUnauthorized();
      throw new Error('会话已过期，请重新验证访问令牌');
    }
    const payload = (await resp.json().catch(() => ({}))) as { result?: T; error?: string };
    if (!resp.ok || payload.error) {
      throw new Error(payload.error || `请求失败 (${resp.status})`);
    }
    return payload.result as T;
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') {
      throw new Error(`请求超时 (${method})`);
    }
    throw err;
  } finally {
    window.clearTimeout(timer);
  }
}

export async function webAuthStatus(): Promise<WebAuthStatus> {
  if (isTauri()) {
    return { ok: true, authenticated: true };
  }
  const resp = await fetch('/api/auth/status', {
    method: 'GET',
    credentials: 'same-origin',
    cache: 'no-store',
  });
  if (!resp.ok) {
    throw new Error(`无法连接 Sift 后端 (${resp.status})`);
  }
  return (await resp.json()) as WebAuthStatus;
}

export async function webLogin(token: string): Promise<void> {
  const resp = await fetch('/api/auth/login', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ token: token.trim() }),
  });
  const payload = (await resp.json().catch(() => ({}))) as { ok?: boolean; error?: string };
  if (!resp.ok || !payload.ok) {
    throw new Error(payload.error || `验证失败 (${resp.status})`);
  }
}

export async function webLogout(): Promise<void> {
  closeWebEvents();
  await fetch('/api/auth/logout', {
    method: 'POST',
    credentials: 'same-origin',
  }).catch(() => {});
  notifyWebUnauthorized();
}

export async function webFileMeta(historyId: number): Promise<RemoteFileMeta> {
  const resp = await fetch(`/api/files/${historyId}/meta`, {
    method: 'GET',
    credentials: 'same-origin',
    cache: 'no-store',
  });
  if (resp.status === 401) {
    closeWebEvents();
    notifyWebUnauthorized();
    throw new Error('会话已过期，请重新验证访问令牌');
  }
  if (!resp.ok) {
    throw new Error('无法读取该记录的本地文件列表');
  }
  return (await resp.json()) as RemoteFileMeta;
}

export function webFileUrl(historyId: number, download = false): string {
  return `/api/files/${historyId}${download ? '?download=1' : ''}`;
}

export async function mediaRpc<T = unknown>(
  method: string,
  params: Record<string, unknown> = {},
  timeoutSecs = 120,
): Promise<T> {
  if (!isTauri()) {
    return webRpc<T>(method, params, timeoutSecs);
  }
  return invoke<T>('media_rpc', {
    method,
    params,
    timeoutSecs,
  });
}

export async function panRpc<T = unknown>(
  method: string,
  params: Record<string, unknown> = {},
  timeoutSecs = 180,
): Promise<T> {
  if (!isTauri()) {
    return webRpc<T>(method, params, timeoutSecs);
  }
  return invoke<T>('pan_rpc', {
    method,
    params,
    timeoutSecs,
  });
}

export async function getEngineStatus(): Promise<EngineStatus> {
  if (!isTauri()) {
    try {
      const st = await webAuthStatus();
      return {
        mediaAlive: st.ok && st.authenticated,
        panAlive: st.ok && st.authenticated,
        mediaError: st.authenticated ? '' : '需要验证访问令牌',
        panError: st.authenticated ? '' : '需要验证访问令牌',
        readyPayload: null,
      };
    } catch (err) {
      const msg = err instanceof Error ? err.message : '无法连接远程 Sift 引擎';
      return {
        mediaAlive: false,
        panAlive: false,
        mediaError: msg,
        panError: msg,
        readyPayload: null,
      };
    }
  }
  return invoke<EngineStatus>('engine_status');
}

export async function restartPanEngine(): Promise<void> {
  if (!isTauri()) return;
  await invoke('restart_pan');
}

export async function setCloseToTray(enabled: boolean): Promise<void> {
  if (!isTauri()) return;
  await invoke('set_close_to_tray', { enabled });
}

export async function setNativeTheme(theme: 'system' | 'light' | 'dark'): Promise<void> {
  if (!isTauri()) return;
  const canvas = getComputedStyle(document.documentElement).getPropertyValue('--bg-canvas').trim();
  await invoke('set_app_theme', { theme, canvas });
}

export async function setAlwaysOnTop(enabled: boolean): Promise<boolean> {
  if (!isTauri()) return enabled;
  return invoke<boolean>('set_always_on_top', { enabled });
}

export async function setMiniMode(enabled: boolean, animate: boolean): Promise<boolean> {
  if (!isTauri()) return enabled;
  return invoke<boolean>('set_mini_mode', { enabled, animate });
}

export async function readTextFile(path: string): Promise<string> {
  if (!isTauri()) {
    const file = webPickedFiles.get(path);
    if (!file) {
      throw new Error('请重新选择文本文件');
    }
    webPickedFiles.delete(path);
    if (file.size > 4 * 1024 * 1024) {
      throw new Error('文本文件超过 4 MB 限制');
    }
    return file.text();
  }
  return invoke<string>('read_text_file', { path });
}

let notifPermissionChecked = false;
let notifGranted = false;

export async function sendSystemNotification(title: string, body?: string): Promise<void> {
  if (!isTauri()) return;
  try {
    if (!notifPermissionChecked) {
      notifPermissionChecked = true;
      notifGranted = await isPermissionGranted();
      if (!notifGranted) {
        const res = await requestPermission();
        notifGranted = res === 'granted';
      }
    }
    if (!notifGranted) return;
    sendNotification({ title, body });
  } catch {
    // Non-fatal: system notification may be denied or unsupported in headless sessions
  }
}

export async function notifyWindowReady(): Promise<void> {
  if (!isTauri()) return;
  await invoke('window_ready');
}

export async function readClipboard(): Promise<string> {
  if (isTauri()) {
    try {
      return (await invoke<string>('read_clipboard_text')) || '';
    } catch {
      return '';
    }
  }
  try {
    return await navigator.clipboard.readText();
  } catch {
    return '';
  }
}

export async function writeClipboard(text: string): Promise<void> {
  if (isTauri()) return writeText(text);
  if (navigator.clipboard?.writeText) {
    return navigator.clipboard.writeText(text);
  }
  // Fallback for non-HTTPS LAN browsers where navigator.clipboard is unavailable
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.select();
  document.execCommand('copy');
  document.body.removeChild(ta);
}

export async function pickDirectory(defaultPath?: string): Promise<string | null> {
  if (!isTauri()) return null;
  const selected = await openDialog({
    directory: true,
    multiple: false,
    defaultPath: defaultPath || undefined,
    title: '选择保存位置',
  });
  return typeof selected === 'string' ? selected : null;
}

export async function pickFile(
  title: string,
  filters: Array<{ name: string; extensions: string[] }>,
): Promise<string | null> {
  if (!isTauri()) {
    return new Promise((resolve) => {
      const input = document.createElement('input');
      input.type = 'file';
      const exts = filters.flatMap((f) => f.extensions.map((ext) => `.${ext.replace(/^\./, '')}`));
      if (exts.length > 0) input.accept = exts.join(',');
      input.onchange = () => {
        const file = input.files?.[0];
        if (!file) {
          resolve(null);
          return;
        }
        const key = `webfile://${++webFileSeq}/${file.name}`;
        webPickedFiles.set(key, file);
        resolve(key);
      };
      input.oncancel = () => resolve(null);
      input.click();
    });
  }
  const selected = await openDialog({
    directory: false,
    multiple: false,
    title,
    filters,
  });
  return typeof selected === 'string' ? selected : null;
}

export interface SidecarEvent {
  event: string;
  data: unknown;
}

// Shared SSE EventSource for Web / Mobile PWA mode
type EventListener = (ev: SidecarEvent) => void;
const webMediaListeners = new Set<EventListener>();
const webPanListeners = new Set<EventListener>();
let webEventSource: EventSource | null = null;

function ensureWebEvents() {
  if (isTauri() || webEventSource || typeof EventSource === 'undefined') return;
  const es = new EventSource('/api/events', { withCredentials: true });
  es.onmessage = (msg) => {
    try {
      const parsed = JSON.parse(msg.data) as { channel?: string; event?: string; data?: unknown };
      if (!parsed.event) return;
      const payload: SidecarEvent = { event: parsed.event, data: parsed.data ?? null };
      if (parsed.channel === 'pan' || parsed.channel === 'both') {
        webPanListeners.forEach((fn) => fn(payload));
      }
      if (parsed.channel === 'media' || parsed.channel === 'both' || !parsed.channel) {
        webMediaListeners.forEach((fn) => fn(payload));
      }
    } catch {
      // ignore keepalive / malformed frames
    }
  };
  es.onerror = () => {
    // Check whether error was caused by revoked/expired session
    void webAuthStatus()
      .then((st) => {
        if (!st.authenticated) {
          closeWebEvents();
          notifyWebUnauthorized();
        }
      })
      .catch(() => {});
  };
  webEventSource = es;
}

export function closeWebEvents() {
  if (webEventSource) {
    webEventSource.close();
    webEventSource = null;
  }
}

export async function listenMediaEvents(cb: (ev: SidecarEvent) => void): Promise<UnlistenFn> {
  if (!isTauri()) {
    webMediaListeners.add(cb);
    ensureWebEvents();
    return () => {
      webMediaListeners.delete(cb);
      if (webMediaListeners.size === 0 && webPanListeners.size === 0) {
        closeWebEvents();
      }
    };
  }
  return listen<SidecarEvent>('media-event', (e) => cb(e.payload));
}

export async function listenPanEvents(cb: (ev: SidecarEvent) => void): Promise<UnlistenFn> {
  if (!isTauri()) {
    webPanListeners.add(cb);
    ensureWebEvents();
    return () => {
      webPanListeners.delete(cb);
      if (webMediaListeners.size === 0 && webPanListeners.size === 0) {
        closeWebEvents();
      }
    };
  }
  return listen<SidecarEvent>('pan-event', (e) => cb(e.payload));
}

export async function listenHotkeyParse(cb: () => void): Promise<UnlistenFn> {
  if (!isTauri()) return () => {};
  return listen('sift-hotkey-parse', () => cb());
}
