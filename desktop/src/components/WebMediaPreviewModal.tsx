import React, { useEffect, useState } from 'react';
import {
  Download,
  FileAudio,
  FileImage,
  FileText,
  FileVideo,
  File as FileIcon,
  Loader2,
} from 'lucide-react';
import { ModalDialog } from './ModalDialog';
import type { RemoteFileItem, RemoteFileMeta } from '../types';
import { formatBytes } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { webFileMeta } from '../lib/ipc';

interface WebMediaPreviewModalProps {
  historyId: number | null;
  fallbackTitle?: string;
  onClose: () => void;
}

function fileIcon(kind: RemoteFileItem['kind']) {
  switch (kind) {
    case 'video':
      return FileVideo;
    case 'audio':
      return FileAudio;
    case 'image':
      return FileImage;
    case 'markdown':
      return FileText;
    default:
      return FileIcon;
  }
}

export const WebMediaPreviewModal: React.FC<WebMediaPreviewModalProps> = ({
  historyId,
  fallbackTitle,
  onClose,
}) => {
  const { tr } = useI18n();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [meta, setMeta] = useState<RemoteFileMeta | null>(null);
  const [active, setActive] = useState<RemoteFileItem | null>(null);
  const [markdownText, setMarkdownText] = useState('');
  const [loadingText, setLoadingText] = useState(false);

  useEffect(() => {
    if (!historyId) {
      setMeta(null);
      setActive(null);
      setMarkdownText('');
      setError('');
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError('');
    setMeta(null);
    setActive(null);
    setMarkdownText('');
    webFileMeta(historyId)
      .then((res) => {
        if (cancelled) return;
        setMeta(res);
        const preferred =
          res.files.find((f) => f.kind === 'video') ||
          res.files.find((f) => f.kind === 'audio') ||
          res.files.find((f) => f.isPrimary) ||
          res.files[0] ||
          null;
        setActive(preferred);
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : tr('无法读取远程文件', 'Failed to load remote files'));
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [historyId, tr]);

  useEffect(() => {
    if (!active || active.kind !== 'markdown') {
      setMarkdownText('');
      return;
    }
    let cancelled = false;
    setLoadingText(true);
    fetch(active.url, { credentials: 'same-origin' })
      .then((r) => (r.ok ? r.text() : ''))
      .then((txt) => {
        if (!cancelled) setMarkdownText(txt);
      })
      .catch(() => {
        if (!cancelled) setMarkdownText('');
      })
      .finally(() => {
        if (!cancelled) setLoadingText(false);
      });
    return () => {
      cancelled = true;
    };
  }, [active]);

  const images = meta?.files.filter((f) => f.kind === 'image') || [];

  return (
    <ModalDialog
      open={Boolean(historyId)}
      onClose={onClose}
      title={meta?.title || fallbackTitle || tr('远程预览与下载', 'Preview & Save')}
      subtitle={
        meta
          ? tr(
              `${meta.platform || '资料库'} · 共 ${meta.files.length} 个文件（支持在线播放或保存到手机）`,
              `${meta.platform || 'Library'} · ${meta.files.length} file(s) (stream inline or save to device)`,
            )
          : undefined
      }
      widthClass="max-w-[720px]"
      footer={
        active ? (
          <a
            href={active.downloadUrl}
            download={active.name}
            className="inline-flex h-9 items-center gap-1.5 rounded-xl px-4 text-[0.8125rem] font-semibold text-white transition-opacity hover:opacity-92"
            style={{ background: 'var(--accent)' }}
          >
            <Download className="h-3.5 w-3.5" />
            <span>{tr('保存当前文件到设备', 'Save Current File')}</span>
          </a>
        ) : undefined
      }
    >
      {loading ? (
        <div className="flex items-center justify-center gap-2 py-12 text-[0.875rem]" style={{ color: 'var(--text-secondary)' }}>
          <Loader2 className="h-4 w-4 animate-spin" />
          <span>{tr('正在读取文件信息…', 'Loading files…')}</span>
        </div>
      ) : error ? (
        <p className="rounded-xl px-4 py-3 text-[0.8125rem]" style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}>
          {error}
        </p>
      ) : !meta || meta.files.length === 0 ? (
        <p className="py-8 text-center text-[0.875rem]" style={{ color: 'var(--text-muted)' }}>
          {tr('该记录对应的本地文件已不存在或已被移动', 'No local files found for this record.')}
        </p>
      ) : (
        <div className="space-y-4">
          {/* Active Inline Preview */}
          {active?.kind === 'video' && (
            <div className="overflow-hidden rounded-2xl bg-black">
              <video
                key={active.url}
                src={active.url}
                controls
                playsInline
                preload="metadata"
                className="aspect-video w-full max-h-[60dvh] object-contain"
              />
            </div>
          )}

          {active?.kind === 'audio' && (
            <div className="rounded-2xl p-4" style={{ background: 'var(--bg-subtle)' }}>
              <p className="mb-2 truncate text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                {active.name}
              </p>
              <audio key={active.url} src={active.url} controls preload="metadata" className="w-full" />
            </div>
          )}

          {active?.kind === 'image' && (
            <div className="overflow-hidden rounded-2xl p-2" style={{ background: 'var(--bg-subtle)' }}>
              <img
                src={active.url}
                alt={active.name}
                className="mx-auto max-h-[55dvh] rounded-xl object-contain"
              />
            </div>
          )}

          {active?.kind === 'markdown' && (
            <div className="space-y-3">
              {images.length > 0 && (
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                  {images.map((img) => (
                    <button
                      key={img.url}
                      type="button"
                      onClick={() => setActive(img)}
                      className="overflow-hidden rounded-xl border transition-opacity hover:opacity-90"
                      style={{ borderColor: 'var(--border-subtle)', background: 'var(--bg-subtle)' }}
                    >
                      <img src={img.url} alt={img.name} loading="lazy" className="aspect-square w-full object-cover" />
                    </button>
                  ))}
                </div>
              )}
              <div
                className="sift-scroll max-h-[42dvh] overflow-y-auto rounded-2xl p-3.5 text-[0.8125rem] leading-relaxed whitespace-pre-wrap break-words"
                style={{ background: 'var(--bg-subtle)', color: 'var(--text-primary)' }}
              >
                {loadingText ? tr('正在加载正文…', 'Loading text…') : markdownText || tr('内容为空', 'Empty file')}
              </div>
            </div>
          )}

          {/* File list for multi-file packages / attachments */}
          <div className="space-y-1.5">
            <p className="text-[0.75rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
              {tr('全部归属文件', 'Files')}
            </p>
            <div className="max-h-[30dvh] space-y-1.5 overflow-y-auto pr-0.5">
              {meta.files.map((item) => {
                const Icon = fileIcon(item.kind);
                const selected = active?.url === item.url;
                return (
                  <div
                    key={item.url}
                    className="flex items-center gap-2.5 rounded-xl px-3 py-2 transition-colors"
                    style={{
                      background: selected ? 'var(--accent-soft)' : 'var(--bg-subtle)',
                      border: `1px solid ${selected ? 'var(--accent)' : 'var(--border-subtle)'}`,
                    }}
                  >
                    <button
                      type="button"
                      onClick={() => setActive(item)}
                      className="flex min-w-0 flex-1 items-center gap-2.5 text-left"
                    >
                      <Icon
                        className="h-4 w-4 shrink-0"
                        style={{ color: selected ? 'var(--accent)' : 'var(--text-secondary)' }}
                      />
                      <div className="min-w-0 flex-1">
                        <p className="truncate text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                          {item.name}
                        </p>
                        <p className="text-[0.6875rem] tabular-nums" style={{ color: 'var(--text-muted)' }}>
                          {formatBytes(item.size)}
                          {item.rel !== item.name ? ` · ${item.rel}` : ''}
                        </p>
                      </div>
                    </button>
                    <a
                      href={item.downloadUrl}
                      download={item.name}
                      title={tr('保存到设备', 'Download to device')}
                      aria-label={tr(`下载 ${item.name}`, `Download ${item.name}`)}
                      className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-surface-solid)]"
                      style={{ color: 'var(--accent)' }}
                    >
                      <Download className="h-4 w-4" />
                    </a>
                  </div>
                );
              })}
            </div>
          </div>
        </div>
      )}
    </ModalDialog>
  );
};
