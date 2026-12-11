import type { ContentType, LanguageMode, MediaTask, PanTask } from '../types';
import { formatBytes, formatSpeed, providerLabel } from './format';
import { translatePlatform, translateStage } from './i18n';

export interface RecentTaskSummary {
  id: string;
  kind: 'media' | 'pan';
  sortRank: number;
  title: string;
  platform: string;
  contentType: ContentType;
  thumbUrl?: string;
  thumbKey?: string;
  thumbData?: string;
  pageUrl?: string;
  filepath?: string;
  subtitle: string;
  status: string;
  statusLabel: string;
  /** 0..100 when total/progress is known, null when unknown so UI never fabricates percentages */
  percent: number | null;
  isActive: boolean;
  isDone: boolean;
  isPaused: boolean;
  isFailed: boolean;
}

export function rankTaskStatus(status: string): number {
  if (status === 'running' || status === 'merging') return 0;
  if (status === 'queued') return 1;
  if (status === 'paused') return 2;
  if (status === 'failed') return 3;
  return 4;
}

function mediaStatusText(t: MediaTask, lang: LanguageMode): string {
  const en = lang === 'en';
  switch (t.status) {
    case 'queued':
      return translateStage(t.statusText || '排队中', lang);
    case 'running':
      return translateStage(t.stage || t.statusText || '下载中', lang);
    case 'merging':
      return translateStage(t.stage || t.statusText || '合并中', lang);
    case 'paused':
      return en ? 'Paused' : t.statusText || '已暂停';
    case 'done':
      return en ? 'Done' : '已完成';
    case 'exists':
      return en ? 'Exists' : '已存在';
    case 'failed':
      return en ? 'Failed' : '失败';
    case 'canceled':
      return en ? 'Canceled' : '已取消';
    default:
      return translateStage(t.statusText || t.status, lang);
  }
}

function panStatusText(t: PanTask, lang: LanguageMode): string {
  const en = lang === 'en';
  switch (t.status) {
    case 'queued':
      return en ? 'Queued' : '排队中';
    case 'running':
      return translateStage(t.phase || '下载中', lang);
    case 'paused':
      return en ? 'Paused' : '已暂停';
    case 'completed':
      return en ? 'Done' : '已完成';
    case 'failed':
      return en ? 'Failed' : '失败';
    default:
      return translateStage(t.phase || t.status, lang);
  }
}

/**
 * Extracts the top-N recent tasks from real `mediaTasks` and `panTasks`,
 * sharing the exact ranking, status wording, and progress rules with `TransfersView`.
 */
export function buildRecentTasks(
  mediaTasks: MediaTask[],
  panTasks: PanTask[],
  limit = 3,
  lang: LanguageMode = 'zh',
): RecentTaskSummary[] {
  const list: RecentTaskSummary[] = [];

  for (const t of mediaTasks) {
    const done = t.status === 'done' || t.status === 'exists';
    const active = t.status === 'running' || t.status === 'merging';
    const paused = t.status === 'paused';
    const failed = t.status === 'failed';
    const canceled = t.status === 'canceled';

    const hasKnownTotal = t.total > 0 || (t.progress > 0 && t.progress <= 1);
    const pct = done
      ? 100
      : !failed && !canceled && hasKnownTotal
        ? Math.min(100, Math.max(0, Math.round(t.progress * 100)))
        : null;

    const mediaType: ContentType =
      t.kind === 'gallery' ? 'gallery' : t.kind === 'audio' ? 'audio' : 'video';

    const metaParts: string[] = [];
    if (t.platform) metaParts.push(translatePlatform(t.platform, lang));
    if (t.total > 0) metaParts.push(formatBytes(t.total));
    else if (t.downloaded > 0) metaParts.push(formatBytes(t.downloaded));
    else if (t.quality) metaParts.push(t.quality);
    if (active && t.speed > 0) metaParts.push(formatSpeed(t.speed));

    list.push({
      id: t.id,
      kind: 'media',
      sortRank: rankTaskStatus(t.status),
      title: t.title || t.url,
      platform: translatePlatform(t.platform, lang),
      contentType: mediaType,
      thumbUrl: t.thumbnail,
      thumbKey: t.thumbKey,
      thumbData: t.thumbData,
      pageUrl: t.url,
      filepath: t.filepath,
      subtitle: metaParts.join(' · ') || mediaStatusText(t, lang),
      status: t.status,
      statusLabel: mediaStatusText(t, lang),
      percent: pct,
      isActive: active,
      isDone: done,
      isPaused: paused,
      isFailed: failed,
    });
  }

  for (const t of panTasks) {
    const done = t.status === 'completed';
    const active = t.status === 'running';
    const paused = t.status === 'paused';
    const failed = t.status === 'failed';

    const pct = done
      ? 100
      : !failed && t.size > 0
        ? Math.min(100, Math.max(0, Math.round((t.downloaded / t.size) * 100)))
        : null;

    const panType: ContentType =
      t.provider === 'torrent' ? 'torrent' : t.provider === 'telegram' ? 'telegram' : 'pan';
    const plat = providerLabel(t.provider, lang);

    const metaParts: string[] = [plat];
    if (t.size > 0) metaParts.push(formatBytes(t.size));
    else if (t.downloaded > 0) metaParts.push(formatBytes(t.downloaded));
    if (active && t.speed && t.speed > 0) metaParts.push(formatSpeed(t.speed));

    list.push({
      id: `pan-${t.id}`,
      kind: 'pan',
      sortRank: rankTaskStatus(t.status),
      title: t.name,
      platform: plat,
      contentType: panType,
      filepath: t.filePath || t.saveDir,
      subtitle: metaParts.join(' · '),
      status: t.status,
      statusLabel: panStatusText(t, lang),
      percent: pct,
      isActive: active,
      isDone: done,
      isPaused: paused,
      isFailed: failed,
    });
  }

  return list.sort((a, b) => a.sortRank - b.sortRank).slice(0, limit);
}

/**
 * Formats a full download directory path into a concise Qingchuan breadcrumb (e.g. `下载 / Sift`).
 */
export function formatShortDir(dir: string, lang: LanguageMode = 'zh'): string {
  const clean = (dir || '').trim().replace(/[\\/]+$/, '');
  if (!clean) return lang === 'en' ? 'Downloads / Sift' : '下载 / Sift';
  const parts = clean.split(/[\\/]/).filter(Boolean);
  if (parts.length <= 2) return parts.join(' / ');
  const tail = parts.slice(-2).map((seg) => (seg === 'Downloads' && lang !== 'en' ? '下载' : seg));
  return tail.join(' / ');
}


export function mergeMediaTask(tasks: MediaTask[], incoming: MediaTask): MediaTask[] {
  const existing = tasks.find((task) => task.id === incoming.id);
  if (!existing) return [incoming, ...tasks];
  if ((existing.rev ?? 0) >= (incoming.rev ?? 0)) return tasks;
  return tasks.map((task) => task.id === incoming.id ? incoming : task);
}
