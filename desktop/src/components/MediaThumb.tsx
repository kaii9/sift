import React, { useEffect, useState } from 'react';
import type { ContentType } from '../types';
import { isTauri, mediaRpc } from '../lib/ipc';
import { useI18n } from '../lib/i18n';

// Global in-memory thumbnail cache shared across Capture / Transfers / Library
const thumbMemoryCache = new Map<string, string>();
const inflightFetches = new Map<string, Promise<string>>();
const listeners = new Set<() => void>();

export function seedThumbCache(key: string, dataUri: string) {
  if (!key || !dataUri) return;
  thumbMemoryCache.set(key, dataUri);
  listeners.forEach((fn) => fn());
}

export const CONTENT_TYPE_META: Record<
  ContentType,
  { label: string; accent: string; bg: string }
> = {
  video: { label: '视频', accent: 'var(--accent)', bg: 'var(--accent-soft)' },
  gallery: { label: '图文', accent: '#a78bfa', bg: 'rgba(167, 139, 250, 0.14)' },
  audio: { label: '音频', accent: '#10b981', bg: 'rgba(16, 185, 129, 0.14)' },
  pan: { label: '网盘', accent: '#3b82f6', bg: 'rgba(59, 130, 246, 0.14)' },
  torrent: { label: 'BT', accent: '#f59e0b', bg: 'rgba(245, 158, 11, 0.14)' },
  telegram: { label: 'TG', accent: '#38bdf8', bg: 'rgba(56, 189, 248, 0.14)' },
  collection: { label: '合集', accent: '#8b5cf6', bg: 'rgba(139, 92, 246, 0.14)' },
};

function panAccentForPlatform(platform?: string): { primary: string; secondary: string; badge: string } {
  const p = (platform || '').toLowerCase();
  if (p.includes('夸克') || p.includes('quark')) {
    return { primary: '#6366f1', secondary: '#818cf8', badge: 'QUARK' };
  }
  if (p.includes('123')) {
    return { primary: '#0ea5e9', secondary: '#38bdf8', badge: '123' };
  }
  if (p.includes('mega')) {
    return { primary: '#e11d48', secondary: '#fb7185', badge: 'MEGA' };
  }
  if (p.includes('百度') || p.includes('baidu')) {
    return { primary: '#2563eb', secondary: '#60a5fa', badge: 'BAIDU' };
  }
  return { primary: '#3b82f6', secondary: '#60a5fa', badge: 'CLOUD' };
}

/**
 * Bespoke architectural SVG tile for each Sift content type.
 */
export const ContentTypeArt: React.FC<{
  type: ContentType;
  platform?: string;
  compact?: boolean;
}> = ({ type, platform, compact = false }) => {
  const iconSize = compact ? 22 : 26;

  if (type === 'pan') {
    const { primary, secondary, badge } = panAccentForPlatform(platform);
    return (
      <div
        className="relative flex h-full w-full items-center justify-center overflow-hidden"
        style={{
          background: `linear-gradient(135deg, ${primary}22 0%, ${secondary}0d 100%)`,
          boxShadow: `inset 0 0 0 1px ${primary}30`,
        }}
      >
        <svg width={iconSize} height={iconSize} viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <path
            d="M8.5 20.5h11.2a4.3 4.3 0 0 0 .8-8.52A5.8 5.8 0 0 0 9.4 9.7a4.6 4.6 0 0 0-.9 10.8Z"
            fill={`${primary}28`}
            stroke={primary}
            strokeWidth="1.7"
            strokeLinejoin="round"
          />
          <path
            d="M14 12.2v6.1m0 0-2.3-2.2m2.3 2.2 2.3-2.2"
            stroke={secondary}
            strokeWidth="1.8"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
        {!compact && (
          <span
            className="absolute right-1.5 bottom-1 rounded px-1 py-[1px] text-[0.53125rem] font-bold tracking-wider"
            style={{ background: `${primary}24`, color: primary }}
          >
            {badge}
          </span>
        )}
      </div>
    );
  }

  if (type === 'torrent') {
    return (
      <div
        className="relative flex h-full w-full items-center justify-center overflow-hidden"
        style={{
          background: 'linear-gradient(135deg, rgba(245, 158, 11, 0.2) 0%, rgba(217, 119, 6, 0.06) 100%)',
          boxShadow: 'inset 0 0 0 1px rgba(245, 158, 11, 0.28)',
        }}
      >
        <svg width={iconSize} height={iconSize} viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <path
            d="M8.5 7.5v7a5.5 5.5 0 0 0 11 0v-7"
            stroke="#f59e0b"
            strokeWidth="2.4"
            strokeLinecap="round"
          />
          <path d="M6.8 10.2h3.4M17.8 10.2h3.4" stroke="#fbbf24" strokeWidth="2" strokeLinecap="round" />
          <circle cx="14" cy="6.2" r="1.4" fill="#fbbf24" />
          <path
            d="M10.5 22.8c1 .6 2.2.9 3.5.9s2.5-.3 3.5-.9"
            stroke="#f59e0b"
            strokeWidth="1.4"
            strokeLinecap="round"
            opacity="0.65"
          />
        </svg>
        {!compact && (
          <span
            className="absolute right-1.5 bottom-1 rounded px-1 py-[1px] text-[0.53125rem] font-bold tracking-wider"
            style={{ background: 'rgba(245, 158, 11, 0.2)', color: '#d97706' }}
          >
            BT
          </span>
        )}
      </div>
    );
  }

  if (type === 'telegram') {
    return (
      <div
        className="relative flex h-full w-full items-center justify-center overflow-hidden"
        style={{
          background: 'linear-gradient(135deg, rgba(56, 189, 248, 0.22) 0%, rgba(14, 165, 233, 0.07) 100%)',
          boxShadow: 'inset 0 0 0 1px rgba(56, 189, 248, 0.3)',
        }}
      >
        <svg width={iconSize} height={iconSize} viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <path
            d="M22.2 6.8 5.8 13.1c-.9.35-.88 1.63.04 1.94l4.1 1.38 1.56 4.78c.28.86 1.4.96 1.84.18l2.22-3.9 4.52 3.24c.74.53 1.78.12 1.98-.77L23.5 8.1c.2-.9-.56-1.6-1.3-1.3Z"
            fill="rgba(56, 189, 248, 0.22)"
            stroke="#0ea5e9"
            strokeWidth="1.65"
            strokeLinejoin="round"
          />
          <path d="M10.1 16.3 19.8 9.6" stroke="#38bdf8" strokeWidth="1.5" strokeLinecap="round" />
        </svg>
        {!compact && (
          <span
            className="absolute right-1.5 bottom-1 rounded px-1 py-[1px] text-[0.53125rem] font-bold tracking-wider"
            style={{ background: 'rgba(14, 165, 233, 0.2)', color: '#0284c7' }}
          >
            TG
          </span>
        )}
      </div>
    );
  }

  if (type === 'audio') {
    return (
      <div
        className="relative flex h-full w-full items-center justify-center overflow-hidden"
        style={{
          background: 'linear-gradient(135deg, rgba(16, 185, 129, 0.2) 0%, rgba(5, 150, 105, 0.06) 100%)',
          boxShadow: 'inset 0 0 0 1px rgba(16, 185, 129, 0.28)',
        }}
      >
        <svg width={iconSize} height={iconSize} viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <path
            d="M6.5 14v2M10.2 10.5v7M14 7.5v13M17.8 10.2v7.6M21.5 12.8v2.4"
            stroke="#10b981"
            strokeWidth="2.1"
            strokeLinecap="round"
          />
        </svg>
        {!compact && (
          <span
            className="absolute right-1.5 bottom-1 rounded px-1 py-[1px] text-[0.53125rem] font-bold tracking-wider"
            style={{ background: 'rgba(16, 185, 129, 0.2)', color: '#059669' }}
          >
            AUDIO
          </span>
        )}
      </div>
    );
  }

  if (type === 'collection') {
    return (
      <div
        className="relative flex h-full w-full items-center justify-center overflow-hidden"
        style={{
          background: 'linear-gradient(135deg, rgba(139, 92, 246, 0.2) 0%, rgba(99, 102, 241, 0.06) 100%)',
          boxShadow: 'inset 0 0 0 1px rgba(139, 92, 246, 0.28)',
        }}
      >
        <svg width={iconSize} height={iconSize} viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <rect x="6" y="7" width="13" height="10" rx="2.5" stroke="#8b5cf6" strokeWidth="1.65" fill="rgba(139, 92, 246, 0.16)" />
          <path d="M9.5 20.5h11a2 2 0 0 0 2-2v-7.5" stroke="#a78bfa" strokeWidth="1.65" strokeLinecap="round" />
          <path d="M11.3 10.3 14.8 12l-3.5 1.7v-3.4Z" fill="#8b5cf6" />
        </svg>
      </div>
    );
  }

  if (type === 'gallery') {
    return (
      <div
        className="relative flex h-full w-full items-center justify-center overflow-hidden"
        style={{
          background: 'linear-gradient(135deg, rgba(167, 139, 250, 0.2) 0%, rgba(91, 141, 239, 0.08) 100%)',
          boxShadow: 'inset 0 0 0 1px rgba(167, 139, 250, 0.28)',
        }}
      >
        <svg width={iconSize} height={iconSize} viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <rect x="5.5" y="7" width="17" height="14" rx="3" stroke="#8b5cf6" strokeWidth="1.65" fill="rgba(139, 92, 246, 0.12)" />
          <circle cx="10.8" cy="11.8" r="1.5" fill="#a78bfa" />
          <path d="m7.2 18.5 4.2-4.2 3 2.8 2.4-2.1 4 3.5" stroke="#8b5cf6" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </div>
    );
  }

  // Video fallback tile
  return (
    <div
      className="relative flex h-full w-full items-center justify-center overflow-hidden"
      style={{
        background: 'var(--accent-soft)',
        boxShadow: 'inset 0 0 0 1px color-mix(in srgb, var(--accent) 28%, transparent)',
      }}
    >
      <svg width={iconSize} height={iconSize} viewBox="0 0 28 28" fill="none" aria-hidden="true">
        <rect
          x="4.8"
          y="6.8"
          width="18.4"
          height="14.4"
          rx="3.4"
          stroke="var(--accent)"
          strokeWidth="1.65"
          fill="color-mix(in srgb, var(--accent) 14%, transparent)"
        />
        <path d="M12.2 11.2 17.4 14l-5.2 2.8v-5.6Z" fill="var(--accent)" />
      </svg>
    </div>
  );
};

export const ContentTypeBadge: React.FC<{ type: ContentType }> = ({ type }) => {
  const { tContentType } = useI18n();
  const meta = CONTENT_TYPE_META[type] || CONTENT_TYPE_META.video;
  return (
    <span
      className="inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[0.65625rem] font-medium"
      style={{ background: meta.bg, color: meta.accent }}
    >
      <span className="h-1.5 w-1.5 rounded-full" style={{ background: meta.accent }} />
      {tContentType(type)}
    </span>
  );
};

interface MediaThumbProps {
  contentType: ContentType;
  platform?: string;
  thumbUrl?: string;
  thumbKey?: string;
  thumbData?: string;
  pageUrl?: string;
  filepath?: string;
  rowId?: number;
  isParse?: boolean;
  badgeText?: string;
  sizeClass?: string;
  compact?: boolean;
}

export const MediaThumb: React.FC<MediaThumbProps> = ({
  contentType,
  platform,
  thumbUrl,
  thumbKey,
  thumbData,
  pageUrl,
  filepath,
  rowId,
  isParse,
  badgeText,
  sizeClass = 'h-[56px] w-[96px]',
  compact = false,
}) => {
  const wantsCover = contentType === 'video' || contentType === 'gallery';
  const cacheId = thumbKey || thumbUrl || pageUrl || filepath || '';
  const initialUri =
    thumbData || (cacheId ? thumbMemoryCache.get(cacheId) || '' : '');

  const [src, setSrc] = useState<string>(initialUri);
  const [loading, setLoading] = useState<boolean>(
    Boolean(wantsCover && !initialUri && (thumbUrl || pageUrl || filepath)),
  );
  const [, setTick] = useState(0);

  // Listen for background thumbReady cache updates
  useEffect(() => {
    if (!wantsCover || !cacheId) return;
    const onSeed = () => {
      const hit = thumbMemoryCache.get(cacheId);
      if (hit) {
        setSrc(hit);
        setLoading(false);
        setTick((n) => n + 1);
      }
    };
    listeners.add(onSeed);
    return () => {
      listeners.delete(onSeed);
    };
  }, [wantsCover, cacheId]);

  useEffect(() => {
    if (thumbData && cacheId) {
      thumbMemoryCache.set(cacheId, thumbData);
      setSrc(thumbData);
      setLoading(false);
    }
  }, [thumbData, cacheId]);

  useEffect(() => {
    if (!wantsCover) {
      setSrc('');
      setLoading(false);
      return;
    }
    const existing = thumbData || (cacheId ? thumbMemoryCache.get(cacheId) : '');
    if (existing) {
      setSrc(existing);
      setLoading(false);
      return;
    }
    if (!thumbUrl && !pageUrl && !filepath) {
      setLoading(false);
      return;
    }
    if (!isTauri()) {
      setLoading(false);
      return;
    }

    let cancelled = false;
    setLoading(true);
    let req = inflightFetches.get(cacheId);
    if (!req) {
      req = mediaRpc<{ dataUri: string; thumbKey?: string }>(
        'fetchThumbnail',
        {
          url: thumbUrl || '',
          pageUrl: pageUrl || '',
          thumbKey: thumbKey || '',
          filepath: filepath || '',
          rowId: rowId || null,
          isParse: Boolean(isParse),
        },
        20,
      )
        .then((res) => {
          const uri = res?.dataUri || '';
          if (uri) {
            if (cacheId) thumbMemoryCache.set(cacheId, uri);
            if (res.thumbKey) thumbMemoryCache.set(res.thumbKey, uri);
          }
          return uri;
        })
        .catch(() => '')
        .finally(() => {
          inflightFetches.delete(cacheId);
        });
      if (cacheId) inflightFetches.set(cacheId, req);
    }

    req.then((uri) => {
      if (cancelled) return;
      if (uri) setSrc(uri);
      setLoading(false);
    });

    return () => {
      cancelled = true;
    };
  }, [wantsCover, cacheId, thumbData, thumbUrl, pageUrl, filepath, thumbKey, rowId, isParse]);

  const hasCustomRadius = sizeClass.includes('rounded-');

  return (
    <div
      className={`relative shrink-0 overflow-hidden ${hasCustomRadius ? '' : 'rounded-xl'} ${sizeClass}`}
      style={{ background: 'var(--bg-subtle)' }}
    >
      {wantsCover && src ? (
        <img
          src={src}
          alt=""
          draggable={false}
          onError={() => setSrc('')}
          className="h-full w-full object-cover transition-transform duration-300 group-hover:scale-105"
        />
      ) : wantsCover && loading ? (
        <div className="sift-progress-sheen h-full w-full" style={{ background: 'var(--bg-subtle-hover)' }} />
      ) : (
        <ContentTypeArt type={contentType} platform={platform} compact={compact} />
      )}

      {badgeText && (
        <span className="absolute right-1 bottom-1 rounded-md bg-black/72 px-1.5 py-0.5 text-[0.625rem] font-medium text-white tabular-nums backdrop-blur-sm">
          {badgeText}
        </span>
      )}
    </div>
  );
};
