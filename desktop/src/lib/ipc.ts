import { invoke } from '@tauri-apps/api/core';
import { listen, type UnlistenFn } from '@tauri-apps/api/event';
import { open as openDialog } from '@tauri-apps/plugin-dialog';
import {
  isPermissionGranted,
  requestPermission,
  sendNotification,
} from '@tauri-apps/plugin-notification';
import type { EngineStatus } from '../types';

export const isTauri = (): boolean =>
  typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;

export async function mediaRpc<T = unknown>(
  method: string,
  params: Record<string, unknown> = {},
  timeoutSecs = 120,
): Promise<T> {
  if (!isTauri()) {
    throw new Error('请在 Sift 桌面端中运行以连接本地解析引擎');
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
    throw new Error('请在 Sift 桌面端中运行以连接网盘与 BT 引擎');
  }
  return invoke<T>('pan_rpc', {
    method,
    params,
    timeoutSecs,
  });
}

export async function getEngineStatus(): Promise<EngineStatus> {
  if (!isTauri()) {
    return {
      mediaAlive: false,
      panAlive: false,
      mediaError: '浏览器预览模式',
      panError: '浏览器预览模式',
      readyPayload: null,
    };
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
  await invoke('set_app_theme', { theme });
}

export async function setAlwaysOnTop(enabled: boolean): Promise<boolean> {
  if (!isTauri()) return enabled;
  return invoke<boolean>('set_always_on_top', { enabled });
}

export async function setMiniMode(enabled: boolean): Promise<boolean> {
  if (!isTauri()) return enabled;
  return invoke<boolean>('set_mini_mode', { enabled });
}

export async function readTextFile(path: string): Promise<string> {
  if (!isTauri()) {
    throw new Error('Cannot read local file in browser preview');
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
  if (!isTauri()) return null;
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

export async function listenMediaEvents(cb: (ev: SidecarEvent) => void): Promise<UnlistenFn> {
  if (!isTauri()) return () => {};
  return listen<SidecarEvent>('media-event', (e) => cb(e.payload));
}

export async function listenPanEvents(cb: (ev: SidecarEvent) => void): Promise<UnlistenFn> {
  if (!isTauri()) return () => {};
  return listen<SidecarEvent>('pan-event', (e) => cb(e.payload));
}

export async function listenHotkeyParse(cb: () => void): Promise<UnlistenFn> {
  if (!isTauri()) return () => {};
  return listen('sift-hotkey-parse', () => cb());
}
