import { useCallback, useEffect, useRef, useState } from 'react';
import type { PanLinkObj, PanOpenData, ShareModalPayload, TgOpenData } from '../components/ShareModal';
import { mediaRpc, panRpc } from './ipc';
import { providerLabel } from './format';

type LinkKind = 'video' | 'direct' | 'share' | 'telegram';
type LinkStatus = 'queued' | 'working' | 'selecting' | 'done' | 'failed' | 'skipped';

type DetectedLinks = {
  videoUrls: string[];
  directUrls: string[];
  panUrls: string[];
  tgUrls: string[];
  magnets: string[];
  hasPan: boolean;
};

export type LinkItem = {
  id: string;
  url: string;
  kind: LinkKind;
  link?: PanLinkObj;
  status: LinkStatus;
  error?: string;
};

type ActiveShare = { id: string; data: ShareModalPayload };
type Options = {
  blocked: boolean;
  expand: () => Promise<void>;
  startVideo: (url: string, id: string) => Promise<void>;
  addDirect: (url: string) => Promise<void>;
  refreshHistory: () => void;
};

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

export async function detectBatch(text: string): Promise<LinkItem[]> {
  const detected = await mediaRpc<DetectedLinks>('detectLinks', { text });
  const candidates: LinkItem[] = [];
  const add = (kind: LinkKind, url: string, link?: PanLinkObj) => {
    const id = link?.id ? `${kind}:${link.provider}:${link.id}:${link.extra?.sub || ''}` : `${kind}:${url}`;
    candidates.push({ id, kind, url, link, status: 'queued' });
  };
  for (const url of detected.videoUrls) add('video', url);
  for (const url of detected.directUrls) add('direct', url);
  for (const url of detected.tgUrls) add('telegram', url);

  const shareUrls = [...detected.panUrls, ...detected.magnets];
  if (detected.hasPan) {
    try {
      const result = await panRpc<{ shares?: PanLinkObj[] }>('detect', { text });
      for (const link of result.shares || []) add('share', link.url, link);
      for (const url of shareUrls) {
        if (!candidates.some((item) => item.link?.url === url)) {
          // Providers may canonicalize URLs. Unmatched URLs get a chance to
          // resolve individually without blocking the rest of the pasted text.
          const matches = await panRpc<{ shares?: PanLinkObj[] }>('detect', { text: url });
          if (!matches.shares?.length) add('share', url);
          else for (const link of matches.shares) {
            if (!candidates.some((item) => item.link?.provider === link.provider && item.link?.id === link.id && item.link?.extra?.sub === link.extra?.sub)) {
              add('share', url, link);
            }
          }
        }
      }
    } catch {
      for (const url of shareUrls) {
        if (!candidates.some((item) => item.url === url)) add('share', url);
      }
    }
  }
  return [...new Map(candidates.map((item) => [item.id, item])).values()].sort((a, b) => {
    const position = (url: string) => {
      const index = text.indexOf(url.replace(/^https?:\/\//i, ''));
      return index < 0 ? text.length : index;
    };
    return position(a.url) - position(b.url);
  });
}

function openShare(item: LinkItem): Promise<ShareModalPayload> {
  if (item.kind === 'telegram') {
    return panRpc<Omit<TgOpenData, 'mode'>>('tgOpen', { url: item.url })
      .then((result) => ({ ...result, mode: 'telegram' }));
  }
  return (async () => {
    let link = item.link;
    if (!link) {
      const result = await panRpc<{ shares?: PanLinkObj[] }>('detect', { text: item.url });
      link = result.shares?.[0];
      if (!link) throw new Error('无法识别此分享链接 / Unrecognized share link');
    }
    const result = await panRpc<Omit<PanOpenData, 'mode' | 'link'>>('openShare', { link, pwd: link.pwd || '' });
    return { ...result, mode: 'pan', link };
  })();
}

async function recordShare(item: LinkItem, data: ShareModalPayload) {
  if (data.mode === 'pan') {
    if (data.needPassword) return;
    const { link } = data;
    const torrent = link.provider === 'torrent';
    await mediaRpc('recordPanParse', {
      pkey: `pan:${link.provider}:${link.id || link.url}`,
      title: data.title || link.url,
      platform: torrent
        ? (link.url.startsWith('magnet:') ? 'BT 磁力' : 'BT 种子')
        : data.providerName || providerLabel(link.provider),
      url: link.url,
      count: data.entries?.length || 0,
      contentType: torrent ? 'torrent' : 'pan',
    });
    return;
  }
  await mediaRpc('recordPanParse', {
    pkey: `tg:${data.url || item.url}`,
    title: data.title || item.url,
    platform: data.kind === 'group' || data.kind === 'chat' ? 'Telegram 群组' : 'Telegram 频道',
    uploader: data.username ? `@${data.username}` : '',
    url: data.url || item.url,
    contentType: 'telegram',
  });
}

export function useLinkBatch(options: Options) {
  const [items, setItems] = useState<LinkItem[]>([]);
  const [activeShare, setActiveShare] = useState<ActiveShare | null>(null);
  const [paused, setPaused] = useState(false);
  const queue = useRef(items);
  const opening = useRef(false);
  const current = useRef(options);
  current.current = options;

  const update = useCallback((updateItems: (previous: LinkItem[]) => LinkItem[]) => {
    queue.current = updateItems(queue.current);
    setItems(queue.current);
  }, []);

  const patch = useCallback((id: string, status: LinkStatus, error?: string) => {
    update((previous) => previous.map((item) => item.id === id ? { ...item, status, error } : item));
  }, [update]);

  const resolveVideo = useCallback((url: string, error?: string, direct = false) => {
    const item = queue.current.find((link) => link.kind === 'video' && link.url === url && link.status === 'working');
    if (!item) return;
    if (direct) {
      update((previous) => previous.map((link) => link.id === item.id ? { ...link, kind: 'direct' } : link));
    }
    if (!direct || error) patch(item.id, error ? 'failed' : 'done', error);
    return item.id;
  }, [patch, update]);

  const runSimple = useCallback(async (item: LinkItem) => {
    const pendingItem = queue.current.find((link) => link.id === item.id);
    if (!pendingItem || !['queued', 'failed'].includes(pendingItem.status)) return;
    patch(item.id, 'working');
    try {
      if (item.kind === 'direct') {
        await current.current.addDirect(item.url);
        patch(item.id, 'done');
      } else {
        await current.current.startVideo(item.url, item.id);
      }
    } catch (error) {
      patch(item.id, 'failed', errorMessage(error));
    }
  }, [patch]);

  const showShare = useCallback(async (item: LinkItem) => {
    if (opening.current || current.current.blocked) return;
    opening.current = true;
    patch(item.id, 'working');
    try {
      await current.current.expand();
      const data = await openShare(item);
      setActiveShare({ id: item.id, data });
      patch(item.id, 'selecting');
      void recordShare(item, data).then(() => current.current.refreshHistory()).catch(() => {});
    } catch (error) {
      patch(item.id, 'failed', errorMessage(error));
    } finally {
      opening.current = false;
    }
  }, [patch]);

  const enqueue = useCallback((batch: LinkItem[]) => {
    const pendingIds = new Set(queue.current
      .filter((item) => ['queued', 'working', 'selecting'].includes(item.status))
      .map((item) => item.id));
    const fresh = batch.filter((item) => !pendingIds.has(item.id));
    const replaced = new Set(fresh.map((item) => item.id));
    update((previous) => [
      ...previous.filter((item) => !replaced.has(item.id) && !['done', 'skipped'].includes(item.status)),
      ...fresh,
    ]);
    // Queue direct adds in input order and retain the RPC outcome per item.
    void (async () => {
      for (const item of fresh) {
        if (item.kind === 'direct' || item.kind === 'video') await runSimple(item);
      }
    })();
  }, [runSimple, update]);

  useEffect(() => {
    if (paused || activeShare || options.blocked) return;
    const next = items.find((item) => (item.kind === 'share' || item.kind === 'telegram') && item.status === 'queued');
    if (next) void showShare(next);
  }, [activeShare, items, options.blocked, paused, showShare]);

  const closeShare = useCallback((action: 'skip' | 'pause' | 'done') => {
    if (!activeShare) return;
    if (action === 'pause') setPaused(true);
    patch(activeShare.id, action === 'skip' ? 'skipped' : action === 'pause' ? 'queued' : 'done');
    setActiveShare(null);
  }, [activeShare, patch]);

  const retry = useCallback((item: LinkItem) => {
    if (item.kind === 'share' || item.kind === 'telegram') {
      patch(item.id, 'queued');
      if (!activeShare && !current.current.blocked) void showShare(item);
    } else {
      void runSimple(item);
    }
  }, [activeShare, patch, runSimple, showShare]);

  const reset = useCallback(() => {
    update((previous) => previous.filter((item) => item.status === 'working' || item.status === 'selecting'));
    setPaused(false);
  }, [update]);

  return { items, activeShare, enqueue, closeShare, resolveVideo, patch, retry, reset };
}
