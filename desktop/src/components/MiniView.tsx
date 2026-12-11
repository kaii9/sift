import React, { useMemo, useRef, useState } from 'react';
import { motion } from 'framer-motion';
import {
  ArrowRight,
  Check,
  ClipboardPaste,
  Download,
  FileText,
  FolderOpen,
  Loader2,
  Maximize2,
  Pause,
  Pin,
  PinOff,
  Play,
  RefreshCw,
  Trash2,
  X,
} from 'lucide-react';
import type { AppSettings, MediaTask, PanTask, ParsedVideo } from '../types';
import { SPRING_SMOOTH } from '../lib/motion';
import { countTextLinks, formatBytes, formatSpeed, providerLabel } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { readClipboard } from '../lib/ipc';
import type { FailedParse, PendingParse } from './CaptureView';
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
  settings: AppSettings;
  onDownloadVideo: (video: ParsedVideo, optionIndex: number) => Promise<void>;
  onDownloadAllVideos: (pairs: Array<{ video: ParsedVideo; optionIndex: number }>) => Promise<void>;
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
  settings,
  onDownloadVideo,
  onDownloadAllVideos,
  onRemoveVideo,
  onDismissError,
  onMediaAction,
  onPanAction,
  onRevealPath,
  onClearAll,
}) => {
  const { lang, tr, tPlatform, tStage } = useI18n();
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const [selectedOpts, setSelectedOpts] = useState<Record<string, number>>({});
  const [busyIds, setBusyIds] = useState<Record<string, boolean>>({});
  const [downloadingAll, setDownloadingAll] = useState(false);

  const detectedCount = useMemo(() => countTextLinks(input), [input]);

  const pickOption = (video: ParsedVideo): number => {
    if (selectedOpts[video.videoId] !== undefined) return selectedOpts[video.videoId];
    if (settings.preset === 'audio') {
      const idx = video.options.findIndex((o) => o.kind === 'audio');
      if (idx >= 0) return idx;
    } else if (settings.preset === '1080') {
      const idx = video.options.findIndex((o) => o.res > 0 && o.res <= 1080);
      if (idx >= 0) return idx;
    }
    return 0;
  };

  const handlePasteAndParse = async () => {
    const clip = (await readClipboard()).trim();
    if (!clip) {
      textareaRef.current?.focus();
      return;
    }
    onSubmit(clip);
  };

  const handleDownloadOne = async (video: ParsedVideo) => {
    const idx = pickOption(video);
    setBusyIds((m) => ({ ...m, [video.videoId]: true }));
    try {
      await onDownloadVideo(video, idx);
    } finally {
      setBusyIds((m) => ({ ...m, [video.videoId]: false }));
    }
  };

  const handleBatchDownload = async () => {
    const pairs = videos
      .filter((v) => v.options.length > 0)
      .map((v) => ({ video: v, optionIndex: pickOption(v) }));
    if (pairs.length === 0) return;
    setDownloadingAll(true);
    try {
      await onDownloadAllVideos(pairs);
    } finally {
      setDownloadingAll(false);
    }
  };

  const activeMedia = mediaTasks.slice(0, 8);
  const activePan = panTasks.slice(0, 6);

  return (
    <div className="relative z-10 flex h-full flex-col overflow-hidden select-none">
      {/* Compact Draggable Top Bar */}
      <header
        data-tauri-drag-region
        className="flex h-[46px] shrink-0 items-center justify-between gap-2 border-b pr-3"
        style={{
          paddingLeft: isMac ? '74px' : '12px',
          borderColor: 'var(--border-subtle)',
          background: 'var(--bg-surface-solid)',
        }}
      >
        <div data-tauri-drag-region className="pointer-events-none flex min-w-0 items-center gap-2">
          <img
            src="/sift-icon.png"
            alt="Sift"
            className="h-[22px] w-[22px] shrink-0 rounded-[6px]"
            draggable={false}
          />
          <span className="text-[0.9375rem] font-bold tracking-[-0.02em]" style={{ color: 'var(--text-primary)' }}>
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

        <div className="flex shrink-0 items-center gap-1">
          <button
            type="button"
            onClick={onToggleAlwaysOnTop}
            aria-pressed={alwaysOnTop}
            title={
              alwaysOnTop
                ? tr('取消窗口置顶', 'Unpin window')
                : tr('窗口置顶（保持在最顶层）', 'Pin window on top')
            }
            aria-label={alwaysOnTop ? tr('取消窗口置顶', 'Unpin window') : tr('窗口置顶', 'Pin window on top')}
            className="flex h-7 w-7 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
            style={{
              background: alwaysOnTop ? 'var(--accent-soft)' : 'transparent',
              color: alwaysOnTop ? 'var(--accent)' : 'var(--text-secondary)',
            }}
          >
            {alwaysOnTop ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}
          </button>

          <button
            type="button"
            onClick={onExitMiniMode}
            title={tr('还原完整窗口', 'Expand to full window')}
            aria-label={tr('还原完整窗口', 'Expand to full window')}
            className="flex h-7 items-center gap-1 rounded-lg px-2 text-[0.71875rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
            style={{ color: 'var(--text-primary)', background: 'var(--bg-subtle)' }}
          >
            <Maximize2 className="h-3 w-3" />
            <span>{tr('展开', 'Full')}</span>
          </button>
        </div>
      </header>

      {/* Core Compact Composer */}
      <div className="shrink-0 p-3 pb-2">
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
              placeholder={tr('粘贴单条或多条链接，或拖入 .txt 文本…', 'Paste one or multiple links, or drop a .txt file…')}
              rows={2}
              className="sift-scroll min-w-0 flex-1 resize-none border-0 bg-transparent px-1 py-0.5 text-[0.8125rem] leading-snug outline-none focus:outline-none focus-visible:outline-none"
              style={{ color: 'var(--text-primary)', minHeight: '46px', maxHeight: '96px' }}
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

          <div className="mt-2 flex items-center justify-between gap-1.5">
            <div className="flex items-center gap-1">
              <button
                type="button"
                onClick={() => void handlePasteAndParse()}
                title={tr('直接读取剪贴板并解析', 'Paste from clipboard and parse')}
                className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-[0.71875rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                style={{ background: 'var(--bg-subtle)', color: 'var(--text-primary)' }}
              >
                <ClipboardPaste className="h-3.5 w-3.5" style={{ color: 'var(--accent)' }} />
                <span>{tr('粘贴解析', 'Paste')}</span>
              </button>

              <button
                type="button"
                onClick={onImportTextFile}
                title={tr('从 .txt / .md 文本文件批量提取链接', 'Import links from .txt / .md file')}
                className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-[0.71875rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                style={{ background: 'var(--bg-subtle)', color: 'var(--text-secondary)' }}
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
              className="inline-flex h-7 shrink-0 items-center gap-1 rounded-lg px-3 text-[0.75rem] font-semibold transition-opacity disabled:opacity-45"
              style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
            >
              <span>{tr('解析', 'Parse')}</span>
              {parsing ? <Loader2 className="h-3 w-3 animate-spin" /> : <ArrowRight className="h-3 w-3" />}
            </button>
          </div>
        </form>
      </div>

      {/* Scrollable Core Status, Parsed Items & Live Transfers */}
      <div className="sift-scroll flex-1 space-y-2 px-3 pb-3">
        {/* Pending items */}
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
            <div className="flex items-center justify-between px-0.5 text-[0.71875rem]">
              <span style={{ color: 'var(--text-secondary)' }}>
                {tr(`解析结果 (${videos.length})`, `Parsed (${videos.length})`)}
              </span>
              <div className="flex items-center gap-2">
                {videos.length >= 2 && (
                  <button
                    type="button"
                    disabled={downloadingAll}
                    onClick={() => void handleBatchDownload()}
                    className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 font-semibold"
                    style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                  >
                    {downloadingAll ? <Loader2 className="h-3 w-3 animate-spin" /> : <Download className="h-3 w-3" />}
                    <span>{tr('全部下载', 'Download All')}</span>
                  </button>
                )}
                <button
                  type="button"
                  onClick={onClearAll}
                  style={{ color: 'var(--text-muted)' }}
                  className="hover:opacity-80"
                >
                  {tr('清空', 'Clear')}
                </button>
              </div>
            </div>

            {videos.map((v) => {
              const chosen = pickOption(v);
              const linked = mediaTasks.find((t) => t.url === v.url || (v.webpageUrl && t.url === v.webpageUrl));
              const active = linked && (linked.status === 'running' || linked.status === 'merging' || linked.status === 'queued');
              const done = linked && (linked.status === 'done' || linked.status === 'exists');
              const pct = linked ? Math.min(100, Math.round(linked.progress * 100)) : 0;

              return (
                <div
                  key={v.videoId}
                  className="sift-glass rounded-xl p-2.5"
                >
                  <div className="flex items-center gap-1.5">
                    <span
                      className="shrink-0 rounded px-1.5 py-0.5 text-[0.65625rem] font-medium"
                      style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                    >
                      {tPlatform(v.platform)}
                    </span>
                    <TitleTooltip
                      text={v.title}
                      className="min-w-0 flex-1 truncate text-[0.78125rem] font-medium"
                      style={{ color: 'var(--text-primary)' }}
                    />
                    <button
                      type="button"
                      onClick={() => onRemoveVideo(v.videoId)}
                      aria-label={tr('移除', 'Remove')}
                      className="shrink-0 rounded p-0.5 hover:bg-[var(--bg-subtle-hover)]"
                      style={{ color: 'var(--text-muted)' }}
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                  </div>

                  <div className="mt-2 flex items-center gap-1.5">
                    <select
                      aria-label={tr('选择清晰度', 'Select quality')}
                      value={chosen}
                      onChange={(e) => setSelectedOpts((m) => ({ ...m, [v.videoId]: Number(e.target.value) }))}
                      className="h-7 min-w-0 flex-1 truncate rounded-lg px-2 text-[0.71875rem] outline-none"
                      style={{
                        background: 'var(--bg-subtle)',
                        color: 'var(--text-primary)',
                        border: '1px solid var(--border-subtle)',
                      }}
                    >
                      {v.options.map((o) => (
                        <option key={o.index} value={o.index}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      disabled={busyIds[v.videoId] || v.options.length === 0}
                      onClick={() => void handleDownloadOne(v)}
                      className="inline-flex h-7 shrink-0 items-center gap-1 rounded-lg px-2.5 text-[0.71875rem] font-semibold tabular-nums"
                      style={{
                        background: done ? 'var(--success)' : 'var(--accent)',
                        color: 'var(--on-accent)',
                      }}
                    >
                      {busyIds[v.videoId] || active ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : done ? (
                        <Check className="h-3 w-3" />
                      ) : (
                        <Download className="h-3 w-3" />
                      )}
                      <span>{active ? `${pct}%` : done ? tr('完成', 'Done') : tr('下载', 'Get')}</span>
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

              return (
                <div key={t.id} className="sift-glass rounded-xl p-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <TitleTooltip
                      text={t.title}
                      className="min-w-0 flex-1 truncate text-[0.78125rem] font-medium"
                      style={{ color: 'var(--text-primary)' }}
                    />
                    <div className="flex shrink-0 items-center gap-1">
                      {active && (
                        <button
                          type="button"
                          onClick={() => onMediaAction('pause', t.id)}
                          aria-label={tr('暂停', 'Pause')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          <Pause className="h-3 w-3" />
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
                          {failed ? <RefreshCw className="h-3 w-3" /> : <Play className="h-3 w-3" />}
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
                          <FolderOpen className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                  </div>

                  <div className="mt-1 flex items-center justify-between gap-2 text-[0.6875rem] tabular-nums">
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

              return (
                <div key={`pan-${t.id}`} className="sift-glass rounded-xl p-2.5">
                  <div className="flex items-center justify-between gap-2">
                    <TitleTooltip
                      text={t.name}
                      className="min-w-0 flex-1 truncate text-[0.78125rem] font-medium"
                      style={{ color: 'var(--text-primary)' }}
                    />
                    <div className="flex shrink-0 items-center gap-1">
                      {active && (
                        <button
                          type="button"
                          onClick={() => onPanAction('pause', t.id)}
                          aria-label={tr('暂停', 'Pause')}
                          className="rounded p-1 hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          <Pause className="h-3 w-3" />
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
                          <Play className="h-3 w-3" />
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
                          <FolderOpen className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="mt-1 flex items-center justify-between gap-2 text-[0.6875rem] tabular-nums">
                    <span className="truncate" style={{ color: failed ? 'var(--danger)' : done ? 'var(--success)' : 'var(--text-secondary)' }}>
                      {providerLabel(t.provider, lang)} · {failed ? t.error || tr('失败', 'Failed') : done ? tr('已完成', 'Done') : tStage(t.phase || '下载中')}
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

        {videos.length === 0 && activeMedia.length === 0 && activePan.length === 0 && pending.length === 0 && (
          <div className="flex flex-col items-center justify-center py-8 text-center text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
            <p>{tr('复制链接后点上方「粘贴解析」或直接拖入文本文件', 'Click "Paste" after copying links, or drop a text file here')}</p>
            <p className="mt-1 opacity-80">
              {alwaysOnTop
                ? tr('窗口已置顶，切换浏览器也不会被遮挡', 'Window is pinned on top for effortless link capture')
                : tr('点右上角图钉可置顶窗口，方便边逛边存', 'Click the pin icon to keep Sift floating above other apps')}
            </p>
          </div>
        )}
      </div>
    </div>
  );
};
