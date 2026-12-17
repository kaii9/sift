import React, { useMemo, useRef, useState } from 'react';
import { motion } from 'framer-motion';
import {
  ArrowRight,
  Check,
  ClipboardPaste,
  CornerDownLeft,
  Download,
  FileText,
  FolderOpen,
  Loader2,
  Pause,
  Pin,
  Play,
  RefreshCw,
  Trash2,
  X,
} from 'lucide-react';
import type { ContentType, MediaTask, PanTask, ParsedVideo } from '../types';
import { SPRING_SMOOTH } from '../lib/motion';
import { classifyPreviewLinks, formatBytes, formatDuration, formatSpeed, inferDirectContentType, providerLabel, shortLinkName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { readClipboard } from '../lib/ipc';
import type { FailedParse, PendingParse } from './CaptureView';
import { MediaThumb } from './MediaThumb';
import { formatLabel, ResultActions, ResultCheckbox, type ResultSelection } from './ResultSelection';
import { WindowControls } from './Header';
import { TitleTooltip } from './TitleTooltip';

interface MiniViewProps {
  isMac: boolean;
  alwaysOnTop: boolean;
  onToggleAlwaysOnTop: () => void;
  onExitMiniMode: () => void;
  input: string;
  onInputChange: (val: string) => void;
  onSubmit: (rawText?: string) => void;
  batchSummary?: React.ReactNode;
  onImportTextFile: () => void;
  parsing: boolean;
  pending: PendingParse[];
  videos: ParsedVideo[];
  errors: FailedParse[];
  mediaTasks: MediaTask[];
  panTasks: PanTask[];
  totalSpeed: number;
  onDownloadVideo: (video: ParsedVideo, optionIndex: number) => Promise<void>;
  selection: ResultSelection;
  onRemoveVideo: (videoId: string) => void;
  onDismissError: (errId: string) => void;
  onMediaAction: (action: 'pause' | 'resume' | 'cancel' | 'remove', taskId: string, deleteFile?: boolean) => void;
  onPanAction: (action: 'pause' | 'resume' | 'remove', taskId: string, deleteFile?: boolean) => void;
  onRevealPath: (path: string) => void;
  onClearAll: () => void;
}

export const MiniView: React.FC<MiniViewProps> = ({
  isMac,
  alwaysOnTop,
  onToggleAlwaysOnTop,
  onExitMiniMode,
  input,
  onInputChange,
  onSubmit,
  batchSummary,
  onImportTextFile,
  parsing,
  pending,
  videos,
  errors,
  mediaTasks,
  panTasks,
  totalSpeed,
  onDownloadVideo,
  selection,
  onRemoveVideo,
  onDismissError,
  onMediaAction,
  onPanAction,
  onRevealPath,
  onClearAll,
}) => {
  const { lang, tr, tPlatform, tStage } = useI18n();
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const [busyIds, setBusyIds] = useState<Record<string, boolean>>({});

  const linkPreview = useMemo(() => classifyPreviewLinks(input), [input]);
  const detectedCount = linkPreview.total;

  const handlePasteAndParse = async () => {
    const clip = (await readClipboard()).trim();
    if (!clip) {
      textareaRef.current?.focus();
      return;
    }
    onSubmit(clip);
  };

  const handleDownloadOne = async (video: ParsedVideo) => {
    const idx = selection.option(video);
    setBusyIds((m) => ({ ...m, [video.videoId]: true }));
    try {
      await onDownloadVideo(video, idx);
    } finally {
      setBusyIds((m) => ({ ...m, [video.videoId]: false }));
    }
  };

  const activeMedia = mediaTasks.slice(0, 8);
  const activePan = panTasks.slice(0, 6);

  return (
    <div className="mini-view relative z-10 flex h-full flex-col overflow-hidden select-none">
      <div aria-hidden="true" className="qc-sky" />
      <header
        data-tauri-drag-region="deep"
        className="sift-header relative flex h-[48px] shrink-0 items-center justify-between gap-2 pr-3"
        style={{ paddingLeft: isMac ? '78px' : '16px' }}
      >
        <div data-tauri-drag-region className="pointer-events-none flex min-w-0 items-center gap-2">
          <img
            src="/sift-icon.png"
            alt="Sift"
            className="h-[22px] w-[22px] shrink-0 rounded-[6px]"
            style={{ boxShadow: 'var(--qc-icon-ring)' }}
            draggable={false}
          />
          <span className="text-[1rem] font-bold tracking-[-0.03em]" style={{ color: 'var(--text-primary)' }}>
            Sift
          </span>
          {totalSpeed > 0 && (
            <span
              className="truncate rounded-md px-1.5 py-0.5 text-[0.6875rem] font-semibold tabular-nums"
              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
            >
              {formatSpeed(totalSpeed)}
            </span>
          )}
        </div>

        <div className="header-tools flex shrink-0 items-center gap-1">
          <WindowControls
            mini
            alwaysOnTop={alwaysOnTop}
            onToggleAlwaysOnTop={onToggleAlwaysOnTop}
            onSwitchMode={onExitMiniMode}
          />
        </div>
      </header>

      <div className="mini-capture relative shrink-0">
        <h1 className="qc-title" lang={lang}>{tr('今天想保存什么？', 'What would you like to save?')}</h1>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (input.trim()) onSubmit();
          }}
          className="qc-compose-mini"
        >
          <div className="flex items-start gap-1.5">
            <textarea
              ref={textareaRef}
              value={input}
              onChange={(e) => onInputChange(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  if (input.trim()) onSubmit();
                }
              }}
              aria-label={tr('输入链接', 'Enter links')}
              placeholder={tr('粘贴一条或多条链接，或拖入文本文件…', 'Paste links or drop a text file here…')}
              rows={2}
              className="sift-scroll min-w-0 flex-1 resize-none border-0 bg-transparent px-1 py-0.5 text-[0.8125rem] leading-snug outline-none focus:outline-none focus-visible:outline-none"
              style={{ color: 'var(--text-primary)' }}
            />
            {input && (
              <button
                type="button"
                onClick={() => {
                  onInputChange('');
                  textareaRef.current?.focus();
                }}
                aria-label={tr('清空输入', 'Clear input')}
                className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-md hover:bg-[var(--bg-subtle-hover)]"
                style={{ color: 'var(--text-secondary)' }}
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>

          <div className="mini-actions mt-2 flex items-center justify-between gap-2">
            <div className="flex items-center gap-1">
              <button
                type="button"
                onClick={() => void handlePasteAndParse()}
                title={tr('直接读取剪贴板并解析', 'Paste from clipboard and parse')}
                className="qc-option"
              >
                <ClipboardPaste className="h-3.5 w-3.5" style={{ color: 'var(--accent)' }} />
                <span>{tr('粘贴解析', 'Paste')}</span>
              </button>

              <button
                type="button"
                onClick={onImportTextFile}
                title={tr('从 .txt / .md 文本文件批量提取链接', 'Import links from .txt / .md file')}
                className="qc-option"
              >
                <FileText className="h-3.5 w-3.5" />
                <span>{tr('导入', 'Import')}</span>
              </button>

              {detectedCount >= 2 && (
                <span
                  className="rounded-md px-1.5 py-0.5 text-[0.6875rem] font-semibold tabular-nums"
                  style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                >
                  {tr(`${detectedCount} 条`, `${detectedCount}`)}
                </span>
              )}
            </div>

            <button
              type="submit"
              disabled={!input.trim()}
              className="qc-primary"
            >
              <span>{tr('解析', 'Parse')}</span>
              {parsing ? <Loader2 className="h-3 w-3 animate-spin" /> : <ArrowRight className="h-3 w-3" />}
            </button>
          </div>

          {linkPreview.directUrls.length > 0 && (
            <p
              role="status"
              aria-live="polite"
              title={linkPreview.directUrls.join('\n')}
              className="mt-1.5 truncate rounded-lg px-2 py-1 text-[0.6875rem]"
              style={{ background: 'var(--bg-subtle)', color: 'var(--text-secondary)' }}
            >
              {tr(
                `含 ${linkPreview.directUrls.length} 条直链将直接入队：${linkPreview.directUrls.slice(0, 2).map(shortLinkName).join('、')}`,
                `${linkPreview.directUrls.length} direct link(s) will queue immediately: ${linkPreview.directUrls.slice(0, 2).map(shortLinkName).join(', ')}`,
              )}
            </p>
          )}
        </form>
      </div>

      {/* Scrollable Core Status, Parsed Items & Live Transfers */}
      <div className="mini-feed sift-scroll relative min-h-0 flex-1 space-y-2">
        {batchSummary}

        {pending.length > 0 && (
          <div
            className="flex items-center gap-2 rounded-xl px-3 py-2 text-[0.75rem]"
            style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
          >
            <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
            <span className="truncate font-medium">
              {tr(`正在解析 ${pending.length} 条链接…`, `Parsing ${pending.length} link(s)…`)}
            </span>
          </div>
        )}

        {/* Parse errors */}
        {errors.map((err) => (
          <div
            key={err.id}
            className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-2 text-[0.75rem]"
            style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}
          >
            <span className="min-w-0 flex-1 truncate" title={err.message}>
              {err.message}
            </span>
            <button
              type="button"
              onClick={() => onDismissError(err.id)}
              aria-label={tr('移除错误', 'Dismiss error')}
              className="shrink-0 rounded p-0.5 hover:opacity-75"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        ))}

        {/* Parsed Results */}
        {videos.length > 0 && (
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-1 px-0.5 text-[0.71875rem]">
              {videos.length >= 2 ? (
                <ResultActions selection={selection} compact />
              ) : (
                <span style={{ color: 'var(--text-secondary)' }}>{tr('解析结果 (1)', 'Parsed (1)')}</span>
              )}
              <button type="button" onClick={onClearAll} style={{ color: 'var(--text-secondary)' }} className="hover:opacity-80">
                {tr('清空', 'Clear')}
              </button>
            </div>

            {videos.map((v) => {
              const chosen = selection.option(v);
              const linked = mediaTasks.find((t) => t.url === v.url || (v.webpageUrl && t.url === v.webpageUrl));
              const active = linked && (linked.status === 'running' || linked.status === 'merging' || linked.status === 'queued');
              const done = linked && (linked.status === 'done' || linked.status === 'exists');
              const alreadyExists = (v.downloaded?.length || 0) > 0;
              const pct = linked ? Math.min(100, Math.round(linked.progress * 100)) : 0;
              const vContentType: ContentType = (v.contentType || (v.isGallery ? 'gallery' : 'video')) as ContentType;

              return (
                <div
                  key={v.videoId}
                  className="sift-glass rounded-2xl p-3"
                >
                  <div className="flex items-start gap-2">
                    {videos.length >= 2 && (
                      <div className="pt-2.5">
                        <ResultCheckbox selection={selection} video={v} />
                      </div>
                    )}
                    <MediaThumb
                      contentType={vContentType}
                      platform={v.platform}
                      thumbUrl={v.thumbnail}
                      thumbKey={v.thumbKey}
                      thumbData={v.thumbData}
                      pageUrl={v.webpageUrl || v.url}
                      badgeText={v.isGallery && v.galleryCount > 0 ? tr(`${v.galleryCount}图`, `${v.galleryCount}`) : formatDuration(v.duration)}
                      sizeClass="h-[44px] w-[76px]"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-start gap-1">
                        <TitleTooltip
                          text={v.title}
                          className="min-w-0 flex-1 truncate text-[0.78125rem] font-medium"
                          style={{ color: 'var(--text-primary)' }}
                        />
                        <button
                          type="button"
                          onClick={() => onRemoveVideo(v.videoId)}
                          aria-label={tr('移除', 'Remove')}
                          className="flex h-5 w-5 shrink-0 items-center justify-center rounded-md hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          <Trash2 size={13} aria-hidden="true" />
                        </button>
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-1">
                        <span
                          className="shrink-0 rounded px-1.5 py-0.5 text-[0.65625rem] font-medium"
                          style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                        >
                          {tPlatform(v.platform || '网页')}
                        </span>
                        {(done || alreadyExists) && (
                          <span
                            className="inline-flex shrink-0 items-center gap-0.5 rounded px-1.5 py-0.5 text-[0.65625rem] font-medium"
                            style={{ background: 'var(--success-soft)', color: 'var(--success)' }}
                          >
                            <Check className="h-2.5 w-2.5" aria-hidden="true" />
                            <span>{done ? tr('已下载', 'Saved') : tr('本地已存在', 'Exists')}</span>
                          </span>
                        )}
                      </div>
                    </div>
                  </div>

                  <div className="mt-2 flex items-center gap-1.5">
                    {v.options.length > 0 ? (
                      <select
                        aria-label={tr('选择清晰度', 'Select quality')}
                        value={chosen}
                        onChange={(e) => selection.choose(v.videoId, Number(e.target.value))}
                        className="result-format h-8 min-w-0 flex-1 truncate rounded-lg px-2 text-[0.71875rem]"
                      >
                        {v.options.map((o) => (
                          <option key={o.index} value={o.index}>
                            {formatLabel(o, lang)}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <span className="flex-1 text-xs" style={{ color: 'var(--text-muted)' }}>{tr('暂无可用格式', 'No available format')}</span>
                    )}
                    <button
                      type="button"
                      disabled={busyIds[v.videoId] || selection.busy || v.options.length === 0}
                      onClick={() => void handleDownloadOne(v)}
                      className="inline-flex h-8 shrink-0 items-center gap-1 rounded-[10px] px-3 text-[0.71875rem] font-semibold tabular-nums"
                      style={{
                        background: 'var(--accent)',
                        color: 'var(--on-accent)',
                      }}
                    >
                      {busyIds[v.videoId] || active ? (
                        <Loader2 className="h-3 w-3 animate-spin" aria-hidden="true" />
                      ) : (
                        <Download className="h-3 w-3" aria-hidden="true" />
                      )}
                      <span>{active ? `${pct}%` : tr('下载', 'Get')}</span>
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {/* Active & Recent Tasks */}
        {(activeMedia.length > 0 || activePan.length > 0) && (
          <div className="space-y-1.5">
            <div className="px-0.5 text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('传输队列', 'Transfers')}
            </div>

            {activeMedia.map((t) => {
              const active = t.status === 'running' || t.status === 'merging';
              const done = t.status === 'done' || t.status === 'exists';
              const failed = t.status === 'failed';
              const pct = done ? 100 : Math.min(100, Math.max(0, Math.round(t.progress * 100)));
              const indeterminate = (t.status === 'running' && pct === 0 && t.downloaded === 0) || t.status === 'merging';
              const tContentType: ContentType =
                t.kind === 'audio' ? 'audio' : t.kind === 'gallery' ? 'gallery' : 'video';

              return (
                <div key={t.id} className="sift-glass rounded-2xl p-2.5">
                  <div className="flex items-center gap-2">
                    <MediaThumb
                      contentType={tContentType}
                      platform={t.platform}
                      thumbUrl={t.thumbnail}
                      thumbKey={t.thumbKey}
                      thumbData={t.thumbData}
                      pageUrl={t.url}
                      filepath={t.filepath}
                      sizeClass="h-[38px] w-[66px]"
                    />
                    <div className="min-w-0 flex-1">
                      <TitleTooltip
                        text={t.title}
                        className="truncate text-[0.78125rem] font-medium"
                        style={{ color: 'var(--text-primary)' }}
                      />
                      <div className="mt-0.5 flex flex-wrap items-center gap-1">
                        {t.platform && (
                          <span
                            className="shrink-0 rounded px-1.5 py-0.5 text-[0.625rem] font-medium"
                            style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                          >
                            {tPlatform(t.platform)}
                          </span>
                        )}
                        {t.quality && (
                          <span
                            className="truncate rounded px-1.5 py-0.5 text-[0.625rem]"
                            style={{ background: 'var(--bg-subtle)', color: 'var(--text-muted)' }}
                          >
                            {t.quality}
                          </span>
                        )}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      {active && (
                        <button
                          type="button"
                          onClick={() => onMediaAction('pause', t.id)}
                          aria-label={tr('暂停', 'Pause')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          <Pause className="h-3 w-3" aria-hidden="true" />
                        </button>
                      )}
                      {(t.status === 'paused' || failed) && (
                        <button
                          type="button"
                          onClick={() => onMediaAction('resume', t.id)}
                          aria-label={failed ? tr('重试', 'Retry') : tr('继续', 'Resume')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--accent)' }}
                        >
                          {failed ? <RefreshCw className="h-3 w-3" aria-hidden="true" /> : <Play className="h-3 w-3" aria-hidden="true" />}
                        </button>
                      )}
                      {done && t.filepath && (
                        <button
                          type="button"
                          onClick={() => onRevealPath(t.packageDir || t.filepath)}
                          aria-label={tr('定位文件', 'Reveal file')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--accent)' }}
                        >
                          <FolderOpen className="h-3 w-3" aria-hidden="true" />
                        </button>
                      )}
                    </div>
                  </div>

                  <div className="mt-1.5 flex items-center justify-between gap-2 text-[0.6875rem] tabular-nums">
                    <span
                      className="truncate"
                      style={{ color: failed ? 'var(--danger)' : done ? 'var(--success)' : 'var(--text-secondary)' }}
                    >
                      {failed ? t.error || tr('失败', 'Failed') : tStage(t.stage || t.statusText)}
                      {active && t.speed > 0 ? ` · ${formatSpeed(t.speed)}` : ''}
                      {t.total > 0 ? ` · ${formatBytes(t.downloaded)}/${formatBytes(t.total)}` : ''}
                    </span>
                    <span
                      className="shrink-0 font-semibold"
                      style={{ color: failed ? 'var(--danger)' : done ? 'var(--success)' : 'var(--accent)' }}
                    >
                      {failed ? tr('失败', 'Err') : `${pct}%`}
                    </span>
                  </div>

                  {!done && (
                    <div
                      className="mt-1.5 h-[4px] w-full overflow-hidden rounded-full"
                      style={{ background: 'var(--border-subtle)' }}
                    >
                      {indeterminate ? (
                        <div className="sift-progress-indeterminate" style={{ background: 'var(--accent)' }} />
                      ) : (
                        <motion.div
                          className={active ? 'sift-progress-sheen h-full rounded-full' : 'h-full rounded-full'}
                          initial={false}
                          animate={{ width: `${pct}%` }}
                          transition={SPRING_SMOOTH}
                          style={{ background: failed ? 'var(--danger)' : t.status === 'paused' ? 'var(--warning)' : 'var(--accent)' }}
                        />
                      )}
                    </div>
                  )}
                </div>
              );
            })}

            {activePan.map((t) => {
              const active = t.status === 'running';
              const done = t.status === 'completed';
              const failed = t.status === 'failed';
              const pct = done ? 100 : t.size > 0 ? Math.min(100, Math.round((t.downloaded / t.size) * 100)) : 0;
              const panContentType: ContentType =
                t.provider === 'torrent'
                  ? 'torrent'
                  : t.provider === 'telegram'
                    ? 'telegram'
                    : t.provider === 'direct'
                      ? inferDirectContentType(t.name || t.filePath || '')
                      : 'pan';

              return (
                <div key={`pan-${t.id}`} className="sift-glass rounded-2xl p-2.5">
                  <div className="flex items-center gap-2">
                    <MediaThumb
                      contentType={panContentType}
                      platform={providerLabel(t.provider, lang)}
                      filepath={t.filePath}
                      sizeClass="h-[38px] w-[66px]"
                    />
                    <div className="min-w-0 flex-1">
                      <TitleTooltip
                        text={t.name}
                        className="truncate text-[0.78125rem] font-medium"
                        style={{ color: 'var(--text-primary)' }}
                      />
                      <div className="mt-0.5 flex items-center gap-1">
                        <span
                          className="shrink-0 rounded px-1.5 py-0.5 text-[0.625rem] font-medium"
                          style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                        >
                          {providerLabel(t.provider, lang)}
                        </span>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      {active && (
                        <button
                          type="button"
                          onClick={() => onPanAction('pause', t.id)}
                          aria-label={tr('暂停', 'Pause')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          <Pause className="h-3 w-3" aria-hidden="true" />
                        </button>
                      )}
                      {(t.status === 'paused' || failed) && (
                        <button
                          type="button"
                          onClick={() => onPanAction('resume', t.id)}
                          aria-label={tr('继续', 'Resume')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--accent)' }}
                        >
                          <Play className="h-3 w-3" aria-hidden="true" />
                        </button>
                      )}
                      {done && (t.filePath || t.saveDir) && (
                        <button
                          type="button"
                          onClick={() => onRevealPath(t.packageDir || t.filePath || t.saveDir || '')}
                          aria-label={tr('定位文件', 'Reveal file')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--accent)' }}
                        >
                          <FolderOpen className="h-3 w-3" aria-hidden="true" />
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="mt-1.5 flex items-center justify-between gap-2 text-[0.6875rem] tabular-nums">
                    <span className="truncate" style={{ color: failed ? 'var(--danger)' : done ? 'var(--success)' : 'var(--text-secondary)' }}>
                      {failed ? t.error || tr('失败', 'Failed') : done ? tr('已完成', 'Done') : tStage(t.phase || '下载中')}
                      {active && t.speed && t.speed > 0 ? ` · ${formatSpeed(t.speed)}` : ''}
                    </span>
                    <span className="shrink-0 font-semibold" style={{ color: failed ? 'var(--danger)' : done ? 'var(--success)' : 'var(--accent)' }}>
                      {pct}%
                    </span>
                  </div>
                  {!done && (
                    <div className="mt-1.5 h-[4px] w-full overflow-hidden rounded-full" style={{ background: 'var(--border-subtle)' }}>
                      <motion.div
                        className={active ? 'sift-progress-sheen h-full rounded-full' : 'h-full rounded-full'}
                        initial={false}
                        animate={{ width: `${pct}%` }}
                        transition={SPRING_SMOOTH}
                        style={{ background: failed ? 'var(--danger)' : 'var(--accent)' }}
                      />
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
      <div className="mini-guide relative">
        <div className="flex items-center justify-center gap-4">
          <span><kbd><CornerDownLeft size={12} aria-hidden="true" /><span className="sr-only">Enter</span></kbd>{tr('解析', 'Parse')}</span>
          <span><kbd>Shift <CornerDownLeft size={12} aria-hidden="true" /><span className="sr-only">Enter</span></kbd>{tr('换行', 'New line')}</span>
        </div>
        <p aria-live="polite">
          <Pin size={13} aria-hidden="true" />
          {alwaysOnTop ? tr('窗口已置顶', 'Window pinned') : tr('点右上角的图钉，保持窗口置顶', 'Use the pin to keep this window on top')}
        </p>
      </div>
    </div>
  );
};
