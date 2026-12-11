import type { LanguageMode } from '../types';

export function formatBytes(bytes: number | undefined | null): string {
  if (!bytes || bytes <= 0) return '';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let n = bytes;
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  if (i === 0) return `${Math.round(n)} B`;
  return n < 10 ? `${n.toFixed(2)} ${units[i]}` : n < 100 ? `${n.toFixed(1)} ${units[i]}` : `${Math.round(n)} ${units[i]}`;
}

export function formatSpeed(bytesPerSec: number | undefined | null): string {
  if (!bytesPerSec || bytesPerSec <= 0) return '';
  return `${formatBytes(bytesPerSec)}/s`;
}

export function formatDuration(seconds: number | undefined | null): string {
  if (!seconds || seconds <= 0) return '';
  const total = Math.floor(seconds);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
}

export function formatEta(seconds: number | undefined | null): string {
  if (!seconds || seconds <= 0 || !Number.isFinite(seconds)) return '';
  const total = Math.ceil(seconds);
  if (total < 60) return `${total}s`;
  const m = Math.floor(total / 60);
  const s = total % 60;
  if (m < 60) return `${m}m${s > 0 ? `${s}s` : ''}`;
  const h = Math.floor(m / 60);
  return `${h}h${m % 60}m`;
}

export function formatRelativeTime(ts: number, lang: LanguageMode = 'zh'): string {
  if (!ts) return '';
  const diff = Math.max(0, Date.now() / 1000 - ts);
  if (lang === 'en') {
    if (diff < 60) return 'Just now';
    if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
    if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
    if (diff < 86400 * 7) return `${Math.floor(diff / 86400)}d ago`;
    const d = new Date(ts * 1000);
    return `${d.getMonth() + 1}/${d.getDate()}`;
  }
  if (diff < 60) return '刚刚';
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  if (diff < 86400 * 7) return `${Math.floor(diff / 86400)} 天前`;
  const d = new Date(ts * 1000);
  return `${d.getMonth() + 1}/${d.getDate()}`;
}

export const PROVIDER_NAMES: Record<string, string> = {
  baidu: '百度网盘',
  quark: '夸克网盘',
  pan123: '123云盘',
  mega: 'Mega',
  direct: '直链',
  torrent: 'BT 种子',
  telegram: 'Telegram',
};

const PROVIDER_NAMES_EN: Record<string, string> = {
  baidu: 'Baidu Netdisk',
  quark: 'Quark Drive',
  pan123: '123Pan',
  mega: 'Mega',
  direct: 'Direct',
  torrent: 'Torrent',
  telegram: 'Telegram',
};

export function providerLabel(key: string, lang: LanguageMode = 'zh'): string {
  if (lang === 'en') {
    return PROVIDER_NAMES_EN[key] || key || 'Cloud';
  }
  return PROVIDER_NAMES[key] || key || '网盘';
}

/** Count distinct http(s) / magnet / known schemeless URLs in raw text (client preview hint) */
export function countTextLinks(raw: string): number {
  if (!raw || !raw.trim()) return 0;
  const seen = new Set<string>();
  const rx = /(?:https?:\/\/|magnet:\?)[^\s"'<>，。；！？、（）【】《》「」]+/gi;
  for (const m of raw.matchAll(rx)) {
    const u = m[0].replace(/[.,;:!?)'"\]}>]+$/, '');
    if (u.length > 10) seen.add(u);
  }
  const stripped = raw.replace(rx, ' ');
  const rxBare =
    /(?:^|[^A-Za-z0-9./_@-])((?:www\.)?(?:bilibili\.com|b23\.tv|youtube\.com|youtu\.be|v\.douyin\.com|douyin\.com|v\.kuaishou\.com|kuaishou\.com|xiaohongshu\.com|xhslink\.com|x\.com|twitter\.com|tiktok\.com|instagram\.com|weibo\.com|reddit\.com|vimeo\.com|twitch\.tv|facebook\.com|pan\.baidu\.com|pan\.quark\.cn|123pan\.com|mega\.nz|t\.me)\/[^\s"'<>，。；！？、（）【】《》「」]+)/gi;
  for (const m of stripped.matchAll(rxBare)) {
    const u = m[1].replace(/[.,;:!?)'"\]}>]+$/, '');
    if (u.length > 6) seen.add(`https://${u}`);
  }
  return seen.size;
}

export function parseTimeInput(raw: string): number | null {
  const s = raw.trim();
  if (!s) return null;
  const parts = s.split(':').map((p) => Number(p.trim()));
  if (parts.some((n) => Number.isNaN(n) || n < 0)) return null;
  if (parts.length === 1) return parts[0];
  if (parts.length === 2) return parts[0] * 60 + parts[1];
  if (parts.length === 3) return parts[0] * 3600 + parts[1] * 60 + parts[2];
  return null;
}
