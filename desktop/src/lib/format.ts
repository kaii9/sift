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

const SOCIAL_HOST_RX =
  /(?:^|\.)(?:bilibili\.com|b23\.tv|youtube\.com|youtu\.be|douyin\.com|iesdouyin\.com|kuaishou\.com|kuaishouapp\.com|gifshow\.com|chenzhongtech\.com|xiaohongshu\.com|rednote\.com|xhslink\.com|x\.com|twitter\.com|tiktok\.com|tiktokv\.com|instagram\.com|weibo\.com|weibo\.cn|reddit\.com|redd\.it|vimeo\.com|twitch\.tv|facebook\.com|fb\.watch)$/i;

const PAN_URL_RX =
  /^(?:https?:\/\/(?:(?:pan|yun)\.baidu\.com\/(?:s\/|share\/|wap\/)|pan\.quark\.cn\/s\/|(?:www\.)?(?:123pan\.com|123pan\.cn|123684\.com|123865\.com|123912\.com|123592\.com)\/s\/|\d+\.share\.123pan\.cn\/|mega\.(?:nz|co\.nz|io)\/)|magnet:\?|https?:\/\/[^?#\s]+\.torrent(?:[?#]|$))/i;

const TG_URL_RX = /^https?:\/\/(?:t\.me|telegram\.me|telegram\.dog)\//i;

const DIRECT_FILE_EXTS = new Set([
  '.zip', '.tar', '.gz', '.tgz', '.xz', '.bz2', '.7z', '.rar', '.zst',
  '.dmg', '.pkg', '.exe', '.msi', '.iso', '.img', '.apk', '.ipa',
  '.deb', '.rpm', '.appimage', '.bin', '.whl', '.jar', '.war',
  '.pdf', '.epub', '.doc', '.docx', '.xls', '.xlsx', '.ppt', '.pptx',
  '.csv', '.sql', '.sqlite', '.db', '.psd', '.ai', '.sketch', '.fig',
  '.mp4', '.mkv', '.mov', '.avi', '.webm', '.flv', '.ts',
  '.mp3', '.flac', '.wav', '.m4a', '.aac', '.ogg', '.opus',
  '.png', '.jpg', '.jpeg', '.webp', '.gif', '.svg', '.heic', '.avif',
  '.ttf', '.otf', '.woff2',
]);

const VIDEO_EXTS = new Set(['.mp4', '.mkv', '.mov', '.avi', '.webm', '.flv', '.m4v', '.ts', '.wmv']);
const AUDIO_EXTS = new Set(['.mp3', '.m4a', '.flac', '.wav', '.aac', '.ogg', '.opus', '.wma']);
const IMAGE_EXTS = new Set(['.png', '.jpg', '.jpeg', '.webp', '.gif', '.heic', '.avif', '.bmp']);

function extractExtFromPathOrURL(raw: string): string {
  const s = (raw || '').trim();
  if (!s) return '';
  let pathPart = s;
  if (/^https?:\/\//i.test(s)) {
    try {
      pathPart = new URL(s).pathname;
    } catch {
      pathPart = s.split(/[?#]/, 1)[0];
    }
  }
  const clean = pathPart.replace(/\\/g, '/');
  const slash = clean.lastIndexOf('/');
  const base = slash >= 0 ? clean.slice(slash + 1) : clean;
  const dot = base.lastIndexOf('.');
  return dot > 0 ? base.slice(dot).toLowerCase() : '';
}

export function inferDirectContentType(urlOrName: string): 'video' | 'audio' | 'gallery' | 'pan' {
  const ext = extractExtFromPathOrURL(urlOrName);
  if (VIDEO_EXTS.has(ext)) return 'video';
  if (AUDIO_EXTS.has(ext)) return 'audio';
  if (IMAGE_EXTS.has(ext)) return 'gallery';
  return 'pan';
}

export function isPreviewDirectFileURL(rawURL: string): boolean {
  try {
    const u = new URL(rawURL.trim());
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return false;
    if (SOCIAL_HOST_RX.test(u.hostname.toLowerCase())) return false;
    const lp = u.pathname.toLowerCase();
    if (lp.includes('/releases/download/')) return true;
    return DIRECT_FILE_EXTS.has(extractExtFromPathOrURL(lp));
  } catch {
    return false;
  }
}

export function shortLinkName(rawURL: string): string {
  try {
    const u = new URL(rawURL);
    const seg = u.pathname.split('/').filter(Boolean).pop();
    if (seg) return decodeURIComponent(seg);
    return u.hostname;
  } catch {
    return rawURL.split(/[?#]/, 1)[0];
  }
}

export interface LinkPreviewBreakdown {
  total: number;
  directUrls: string[];
  parseUrls: string[];
  shareUrls: string[];
}

const REDIRECT_PARAM_KEYS = new Set([
  'url', 'u', 'next', 'redirect', 'redirect_uri', 'redirect_url',
  'target', 'return', 'return_url', 'continue', 'goto', 'link', 'src', 'ref', 'callback',
  'tr', 'ws', 'as', 'xs',
]);

function isURLSeparatorChar(ch: string): boolean {
  return /[\s"'<>(\[{,;，。；！？、（）【】《》「」]/.test(ch);
}

function isRedirectParamStart(text: string, pos: number): boolean {
  if (pos <= 1 || text[pos - 1] !== '=') return false;
  let k = pos - 1;
  while (k > 0) {
    const ch = text[k - 1];
    if (ch === '?' || ch === '&') {
      return REDIRECT_PARAM_KEYS.has(text.slice(k, pos - 1).toLowerCase());
    }
    if (ch === '=' || ch === '/' || isURLSeparatorChar(ch)) return false;
    k--;
  }
  return false;
}

/** Insert a space between back-to-back glued URLs while keeping ?url=https://... intact. */
export function splitGluedLinks(raw: string): string {
  if (!raw) return raw;
  const rx = /(https?:\/\/|magnet:\?)/gi;
  let out = '';
  let last = 0;
  let match: RegExpExecArray | null;
  while ((match = rx.exec(raw)) !== null) {
    const pos = match.index;
    if (pos > 0 && !isURLSeparatorChar(raw[pos - 1]) && !isRedirectParamStart(raw, pos)) {
      out += raw.slice(last, pos) + ' ';
      last = pos;
    }
  }
  return last === 0 ? raw : out + raw.slice(last);
}

/** Preview link categories in raw text before batch submission (mirrors backend DetectLinks). */
export function classifyPreviewLinks(raw: string): LinkPreviewBreakdown {
  if (!raw || !raw.trim()) {
    return { total: 0, directUrls: [], parseUrls: [], shareUrls: [] };
  }
  const normalized = splitGluedLinks(raw);
  const seen = new Set<string>();
  const ordered: string[] = [];
  const add = (u: string) => {
    if (!seen.has(u)) {
      seen.add(u);
      ordered.push(u);
    }
  };
  const rx = /(?:https?:\/\/|magnet:\?)[^\s"'<>，。；！？、（）【】《》「」]+/gi;
  for (const m of normalized.matchAll(rx)) {
    const u = m[0].replace(/[.,;:!?)'"\]}>]+$/, '');
    if (u.length > 10) add(u);
  }
  const stripped = normalized.replace(rx, ' ');
  const rxBare =
    /(?:^|[^A-Za-z0-9./_@-])((?:www\.)?(?:bilibili\.com|b23\.tv|youtube\.com|youtu\.be|v\.douyin\.com|douyin\.com|v\.kuaishou\.com|kuaishou\.com|xiaohongshu\.com|xhslink\.com|x\.com|twitter\.com|tiktok\.com|instagram\.com|weibo\.com|reddit\.com|vimeo\.com|twitch\.tv|facebook\.com|pan\.baidu\.com|pan\.quark\.cn|123pan\.com|mega\.nz|t\.me)\/[^\s"'<>，。；！？、（）【】《》「」]+)/gi;
  for (const m of stripped.matchAll(rxBare)) {
    const u = m[1].replace(/[.,;:!?)'"\]}>]+$/, '');
    if (u.length > 6) add(`https://${u}`);
  }

  const directUrls: string[] = [];
  const parseUrls: string[] = [];
  const shareUrls: string[] = [];
  for (const u of ordered) {
    if (PAN_URL_RX.test(u) || TG_URL_RX.test(u)) {
      shareUrls.push(u);
    } else if (isPreviewDirectFileURL(u)) {
      directUrls.push(u);
    } else {
      parseUrls.push(u);
    }
  }
  return { total: ordered.length, directUrls, parseUrls, shareUrls };
}

/** Count distinct http(s) / magnet / known schemeless URLs in raw text (client preview hint) */
export function countTextLinks(raw: string): number {
  return classifyPreviewLinks(raw).total;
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
