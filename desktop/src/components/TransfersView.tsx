import React, { useEffect, useMemo, useRef, useState } from 'react';
import { AnimatePresence, motion } from 'framer-motion';
import {
  ArrowDownToLine,
  CheckCircle2,
  CloudUpload,
  ExternalLink,
  FileX2,
  FolderOpen,
  Pause,
  Play,
  RefreshCw,
  RotateCcw,
  Trash2,
  XCircle,
} from 'lucide-react';
import type { ContentType, GDriveJob, HistoryRow, MediaTask, PanTask } from '../types';
import { LIST_ITEM_VARIANTS, SPRING_SMOOTH, SPRING_SNAPPY } from '../lib/motion';
import { formatBytes, formatEta, formatRelativeTime, formatSpeed, providerLabel } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { rankTaskStatus } from '../lib/tasks';
import { ContentTypeBadge, MediaThumb } from './MediaThumb';
import { TitleTooltip } from './TitleTooltip';

export type TransferQueueTab = 'incomplete' | 'completed';

export interface TransferBatchSelection {
  mediaIds: string[];
  panIds: string[];
  gdriveIds: number[];
  historyRows: HistoryRow[];
}

export type TransferBatchSelectionAction =
  | 'pause'
  | 'resume'
  | 'cancelOrRemove'
  | 'deleteRecords'
  | 'deleteFiles';

interface TransfersViewProps {
  mediaTasks: MediaTask[];
  panTasks: PanTask[];
  gdriveJobs: GDriveJob[];
  completedHistory: HistoryRow[];
  totalSpeed: number;
  highlightTaskId?: string | null;
  fileManagerName: string;
  onMediaAction: (action: 'pause' | 'resume' | 'cancel' | 'remove', taskId: string, deleteFile?: boolean) => void;
  onPanAction: (action: 'pause' | 'resume' | 'remove', taskId: string, deleteFile?: boolean) => void;
  onGdriveAction: (action: 'cancel' | 'retry', jobId: number) => void;
  onHistoryDelete: (row: HistoryRow, deleteFile: boolean) => void;
  onReParse: (url: string) => void;
  onBatchAction: (action: 'pauseAll' | 'resumeAll' | 'retryFailed' | 'clearDone') => void;
  onBatchSelected: (action: TransferBatchSelectionAction, selection: TransferBatchSelection) => void;
  onOpenPath: (path: string) => void;
  onRevealPath: (path: string) => void;
  onOpenUrl: (url: string) => void;
  onUploadGdrive: (path: string, title: string, platform: string) => void;
  onRefreshExists: () => void;
  gdriveConnected: boolean;
}

type IncompleteItem =
  | { kind: 'media'; id: string; sortRank: number; task: MediaTask }
  | { kind: 'pan'; id: string; sortRank: number; task: PanTask }
  | { kind: 'gdrive'; id: string; sortRank: number; job: GDriveJob };

type CompletedItem =
  | { kind: 'media'; id: string; task: MediaTask }
  | { kind: 'pan'; id: string; task: PanTask }
  | { kind: 'gdrive'; id: string; job: GDriveJob }
  | { kind: 'history'; id: string; row: HistoryRow };

function panPlatformDisplay(t: PanTask, lang: 'zh' | 'en'): string {
  if (t.sourceKind === 'bt_magnet') return lang === 'en' ? 'Magnet' : 'BT 磁力';
  if (t.sourceKind === 'bt_torrent') return lang === 'en' ? 'Torrent' : 'BT 种子';
  if (t.sourceKind === 'tg_channel') return lang === 'en' ? 'TG Channel' : 'Telegram 频道';
  if (t.sourceKind === 'tg_group') return lang === 'en' ? 'TG Group' : 'Telegram 群组';
  return providerLabel(t.provider, lang);
}

export const TransfersView: React.FC<TransfersViewProps> = ({
  mediaTasks,
  panTasks,
  gdriveJobs,
  completedHistory,
  totalSpeed,
  highlightTaskId,
  fileManagerName,
  onMediaAction,
  onPanAction,
  onGdriveAction,
  onHistoryDelete,
  onReParse,
  onBatchAction,
  onBatchSelected,
  onOpenPath,
  onRevealPath,
  onOpenUrl,
  onUploadGdrive,
  onRefreshExists,
  gdriveConnected,
}) => {
  const { lang, tr, tPlatform, tStage, tFileManager } = useI18n();
  const fmName = tFileManager(fileManagerName);
  const { incompleteItems, completedItems } = useMemo(() => {
    const inc: IncompleteItem[] = [];
    const comp: CompletedItem[] = [];
    const seenPaths = new Set<string>();
    const seenHistoryIds = new Set<number>();

    for (const t of mediaTasks) {
      const done = t.status === 'done' || t.status === 'exists';
      if (done) {
        comp.push({ kind: 'media', id: t.id, task: t });
        if (t.filepath) seenPaths.add(t.filepath);
        if (t.historyId) seenHistoryIds.add(t.historyId);
      } else {
        inc.push({ kind: 'media', id: t.id, sortRank: rankTaskStatus(t.status), task: t });
      }
    }

    for (const t of panTasks) {
      const done = t.status === 'completed';
      if (done) {
        comp.push({ kind: 'pan', id: `pan-${t.id}`, task: t });
        if (t.filePath) seenPaths.add(t.filePath);
      } else {
        inc.push({ kind: 'pan', id: `pan-${t.id}`, sortRank: rankTaskStatus(t.status), task: t });
      }
    }

    for (const j of gdriveJobs) {
      if (j.status === 'done') {
        comp.push({ kind: 'gdrive', id: `gd-${j.id}`, job: j });
      } else {
        inc.push({ kind: 'gdrive', id: `gd-${j.id}`, sortRank: rankTaskStatus(j.status), job: j });
      }
    }

    // Backfill persisted completed downloads (deduplicated against live completed tasks)
    for (const row of completedHistory) {
      if (seenHistoryIds.has(row.id)) continue;
      if (row.filepath && seenPaths.has(row.filepath)) continue;
      comp.push({ kind: 'history', id: `hist-${row.id}`, row });
    }

    inc.sort((a, b) => a.sortRank - b.sortRank);
    return { incompleteItems: inc, completedItems: comp };
  }, [mediaTasks, panTasks, gdriveJobs, completedHistory]);

  const [queueTab, setQueueTab] = useState<TransferQueueTab>(() =>
    incompleteItems.length > 0 || completedItems.length === 0 ? 'incomplete' : 'completed',
  );

  // Switch to the queue containing the highlighted task (when jumping from Capture home)
  useEffect(() => {
    if (!highlightTaskId) return;
    if (completedItems.some((i) => i.id === highlightTaskId)) {
      setQueueTab('completed');
    } else if (incompleteItems.some((i) => i.id === highlightTaskId)) {
      setQueueTab('incomplete');
    }
    const timer = window.setTimeout(() => {
      const el = document.querySelector<HTMLElement>(`[data-task-row="${CSS.escape(highlightTaskId)}"]`);
      if (el) el.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }, 80);
    return () => window.clearTimeout(timer);
  }, [highlightTaskId, completedItems, incompleteItems]);

  // Refresh file existence whenever switching into the completed queue
  useEffect(() => {
    if (queueTab === 'completed') {
      onRefreshExists();
    }
  }, [queueTab, onRefreshExists]);

  // Multi-select state per active queue tab
  const selectAllRef = useRef<HTMLInputElement>(null);
  const lastClickedIdxRef = useRef<number | null>(null);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());

  const selectableIds = useMemo(() => {
    if (queueTab === 'incomplete') {
      return incompleteItems.map((i) => i.id);
    }
    return completedItems.filter((i) => i.kind !== 'gdrive').map((i) => i.id);
  }, [queueTab, incompleteItems, completedItems]);

  // Clear selection when switching queue tabs
  useEffect(() => {
    setSelectedIds(new Set());
    lastClickedIdxRef.current = null;
  }, [queueTab]);

  // Prune any selected IDs that left the current queue
  useEffect(() => {
    setSelectedIds((prev) => {
      if (prev.size === 0) return prev;
      const present = new Set(selectableIds);
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (present.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [selectableIds]);

  const selectedCount = selectedIds.size;
  const allSelected = selectableIds.length > 0 && selectedCount === selectableIds.length;
  const someSelected = selectedCount > 0 && !allSelected;

  useEffect(() => {
    if (selectAllRef.current) {
      selectAllRef.current.indeterminate = someSelected;
    }
  }, [someSelected]);

  const toggleSelectAll = () => {
    if (allSelected) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(selectableIds));
    }
    lastClickedIdxRef.current = null;
  };

  const toggleItemSelect = (id: string, shiftKey: boolean) => {
    const idx = selectableIds.indexOf(id);
    if (idx === -1) return;
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (shiftKey && lastClickedIdxRef.current !== null && lastClickedIdxRef.current !== idx) {
        const start = Math.min(lastClickedIdxRef.current, idx);
        const end = Math.max(lastClickedIdxRef.current, idx);
        const shouldSelect = !prev.has(id);
        for (let i = start; i <= end; i++) {
          const itemId = selectableIds[i];
          if (!itemId) continue;
          if (shouldSelect) next.add(itemId);
          else next.delete(itemId);
        }
      } else if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
    lastClickedIdxRef.current = idx;
  };

  const selectionSummary = useMemo(() => {
    const mediaIds: string[] = [];
    const panIds: string[] = [];
    const gdriveIds: number[] = [];
    const historyRows: HistoryRow[] = [];
    let pauseableCount = 0;
    let resumableCount = 0;
    let hasDeletableFile = false;

    if (queueTab === 'incomplete') {
      for (const item of incompleteItems) {
        if (!selectedIds.has(item.id)) continue;
        if (item.kind === 'media') {
          mediaIds.push(item.task.id);
          if (item.task.status === 'running' || item.task.status === 'merging' || item.task.status === 'queued') {
            pauseableCount++;
          }
          if (item.task.status === 'paused' || item.task.status === 'failed' || item.task.status === 'canceled') {
            resumableCount++;
          }
        } else if (item.kind === 'pan') {
          panIds.push(item.task.id);
          if (item.task.status === 'running' || item.task.status === 'queued') pauseableCount++;
          if (item.task.status === 'paused' || item.task.status === 'failed') resumableCount++;
        } else if (item.kind === 'gdrive') {
          gdriveIds.push(item.job.id);
          if (item.job.status === 'failed') resumableCount++;
        }
      }
    } else {
      for (const item of completedItems) {
        if (!selectedIds.has(item.id) || item.kind === 'gdrive') continue;
        if (item.kind === 'media') {
          mediaIds.push(item.task.id);
          if (item.task.filepath && item.task.fileExists !== false) hasDeletableFile = true;
        } else if (item.kind === 'pan') {
          panIds.push(item.task.id);
          if ((item.task.filePath || item.task.saveDir) && item.task.fileExists !== false) hasDeletableFile = true;
        } else if (item.kind === 'history') {
          historyRows.push(item.row);
          if (item.row.filepath && item.row.exists !== false) hasDeletableFile = true;
        }
      }
    }

    return {
      payload: { mediaIds, panIds, gdriveIds, historyRows } as TransferBatchSelection,
      pauseableCount,
      resumableCount,
      hasDeletableFile,
    };
  }, [queueTab, incompleteItems, completedItems, selectedIds]);

  const runSelectedAction = (action: TransferBatchSelectionAction) => {
    onBatchSelected(action, selectionSummary.payload);
    if (action !== 'deleteFiles') {
      setSelectedIds(new Set());
    }
  };

  const activeCount = incompleteItems.filter((i) => i.sortRank <= 1).length;
  const pausedCount = incompleteItems.filter((i) => i.sortRank === 2).length;
  const failedCount = incompleteItems.filter((i) => i.sortRank === 3).length;
  const hasSessionDone =
    mediaTasks.some((t) => t.status === 'done' || t.status === 'exists') ||
    panTasks.some((t) => t.status === 'completed');

  return (
    <div className="flex h-full flex-col">
      {/* Queue Switcher + Aggregate Controls */}
      <div className="mx-auto w-full max-w-[1020px] space-y-2 px-6 pt-3 pb-2.5">
        <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          {/* Two-queue segmented switcher: 未完成 / 已下载 */}
          <div
            role="tablist"
            aria-label={tr('下载队列分类', 'Transfer queues')}
            className="flex items-center gap-1 rounded-xl p-1"
            style={{ background: 'var(--bg-subtle)' }}
          >
            {(
              [
                { id: 'incomplete' as const, label: tr('未完成', 'Active'), count: incompleteItems.length },
                { id: 'completed' as const, label: tr('已下载', 'Completed'), count: completedItems.length },
              ] as const
            ).map((q) => {
              const active = queueTab === q.id;
              return (
                <button
                  key={q.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setQueueTab(q.id)}
                  className="relative flex items-center gap-1.5 rounded-lg px-3 py-1 text-[0.8125rem] font-medium transition-colors"
                  style={{ color: active ? 'var(--text-primary)' : 'var(--text-secondary)' }}
                >
                  {active && (
                    <motion.span
                      layoutId="sift-transfer-queue-pill"
                      transition={SPRING_SNAPPY}
                      className="absolute inset-0 rounded-lg"
                      style={{
                        background: 'var(--bg-surface-solid)',
                        boxShadow: '0 1px 2px rgba(0,0,0,0.08)',
                      }}
                    />
                  )}
                  <span className="relative z-10 whitespace-nowrap">{q.label}</span>
                  <span
                    className="relative z-10 rounded-full px-1.5 py-0.2 text-[0.6875rem] font-semibold tabular-nums"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'transparent',
                      color: active ? 'var(--accent)' : 'var(--text-muted)',
                    }}
                  >
                    {q.count}
                  </span>
                </button>
              );
            })}
          </div>

          {totalSpeed > 0 && (
            <span
              className="rounded-full px-2.5 py-0.5 text-[0.71875rem] font-semibold tabular-nums"
              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
            >
              {formatSpeed(totalSpeed)}
            </span>
          )}
        </div>

        {/* Queue-specific batch controls */}
        <div className="flex items-center gap-1">
          {queueTab === 'incomplete' ? (
            <>
              {activeCount > 0 && (
                <button
                  type="button"
                  onClick={() => onBatchAction('pauseAll')}
                  className="rounded-lg px-2.5 py-1 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  {tr('全部暂停', 'Pause All')}
                </button>
              )}
              {pausedCount > 0 && (
                <button
                  type="button"
                  onClick={() => onBatchAction('resumeAll')}
                  className="rounded-lg px-2.5 py-1 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  {tr('全部继续', 'Resume All')}
                </button>
              )}
              {failedCount > 0 && (
                <button
                  type="button"
                  onClick={() => onBatchAction('retryFailed')}
                  className="rounded-lg px-2.5 py-1 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
                  style={{ color: 'var(--warning)' }}
                >
                  {tr('重试失败', 'Retry Failed')}
                </button>
              )}
            </>
          ) : (
            <>
              <button
                type="button"
                onClick={onRefreshExists}
                title={tr('重新检测磁盘文件是否存在', 'Re-check whether local files still exist')}
                className="inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
                style={{ color: 'var(--text-secondary)' }}
              >
                <RefreshCw aria-hidden="true" className="h-3.5 w-3.5" />
                <span>{tr('检测文件状态', 'Check Files')}</span>
              </button>
              {hasSessionDone && (
                <button
                  type="button"
                  onClick={() => onBatchAction('clearDone')}
                  title={tr('仅清理本次会话的已完成记录（不删除本地文件）', 'Clear completed session entries without deleting local files')}
                  className="rounded-lg px-2.5 py-1 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
                  style={{ color: 'var(--text-muted)' }}
                >
                  {tr('清理本次记录', 'Clear Session')}
                </button>
              )}
            </>
          )}
        </div>
        </div>

        {/* Multi-Select & Batch Action Bar */}
        {selectableIds.length > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
            <label
              className="inline-flex cursor-pointer select-none items-center gap-2 rounded-lg px-2 py-1 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
              style={{ color: 'var(--text-secondary)' }}
            >
              <input
                ref={selectAllRef}
                type="checkbox"
                checked={allSelected}
                onChange={toggleSelectAll}
                aria-label={allSelected ? tr('取消全选当前队列', 'Deselect all items in queue') : tr('全选当前队列', 'Select all items in queue')}
                className="h-3.5 w-3.5 cursor-pointer rounded accent-[var(--accent)]"
              />
              <span>{allSelected ? tr('取消全选', 'Deselect All') : tr('全选', 'Select All')}</span>
              <span
                className="text-[0.6875rem] tabular-nums"
                style={{ color: selectedCount > 0 ? 'var(--accent)' : 'var(--text-muted)' }}
              >
                {selectedCount > 0
                  ? tr(`已选 ${selectedCount} / ${selectableIds.length}`, `${selectedCount} / ${selectableIds.length} selected`)
                  : tr(`共 ${selectableIds.length} 项`, `${selectableIds.length} items`)}
              </span>
            </label>

            {selectedCount > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => setSelectedIds(new Set())}
                  className="rounded-lg px-2 py-1 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
                  style={{ color: 'var(--text-muted)' }}
                >
                  {tr('取消选择', 'Clear')}
                </button>

                {queueTab === 'incomplete' ? (
                  <>
                    {selectionSummary.pauseableCount > 0 && (
                      <button
                        type="button"
                        onClick={() => runSelectedAction('pause')}
                        className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                        style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)', background: 'var(--bg-surface)' }}
                      >
                        <Pause aria-hidden="true" className="h-3.5 w-3.5" />
                        <span>{tr(`暂停 (${selectionSummary.pauseableCount})`, `Pause (${selectionSummary.pauseableCount})`)}</span>
                      </button>
                    )}
                    {selectionSummary.resumableCount > 0 && (
                      <button
                        type="button"
                        onClick={() => runSelectedAction('resume')}
                        className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:opacity-90"
                        style={{ color: 'var(--accent)', background: 'var(--accent-soft)' }}
                      >
                        <Play aria-hidden="true" className="h-3.5 w-3.5" />
                        <span>{tr(`继续 / 重试 (${selectionSummary.resumableCount})`, `Resume (${selectionSummary.resumableCount})`)}</span>
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => runSelectedAction('cancelOrRemove')}
                      className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium transition-opacity hover:opacity-90"
                      style={{ color: 'var(--danger)', background: 'var(--danger-soft)' }}
                    >
                      <Trash2 aria-hidden="true" className="h-3.5 w-3.5" />
                      <span>{tr(`取消 / 移除 (${selectedCount})`, `Remove (${selectedCount})`)}</span>
                    </button>
                  </>
                ) : (
                  <>
                    <button
                      type="button"
                      onClick={() => runSelectedAction('deleteRecords')}
                      className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                      style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)', background: 'var(--bg-surface)' }}
                    >
                      <FileX2 aria-hidden="true" className="h-3.5 w-3.5" />
                      <span>{tr(`删除记录 (${selectedCount})`, `Remove (${selectedCount})`)}</span>
                    </button>
                    {selectionSummary.hasDeletableFile && (
                      <button
                        type="button"
                        onClick={() => runSelectedAction('deleteFiles')}
                        className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium transition-opacity hover:opacity-90"
                        style={{ color: 'var(--danger)', background: 'var(--danger-soft)' }}
                      >
                        <Trash2 aria-hidden="true" className="h-3.5 w-3.5" />
                        <span>{tr(`删除文件 (${selectedCount})`, `Delete Files (${selectedCount})`)}</span>
                      </button>
                    )}
                  </>
                )}
              </div>
            )}
          </div>
        )}
      </div>

      {/* Transfer List Body */}
      <div className="sift-scroll flex-1 px-6 pb-8">
        <div className="mx-auto w-full max-w-[1020px] space-y-2.5 pt-1">
          {queueTab === 'incomplete' ? (
            incompleteItems.length === 0 ? (
              <div className="flex flex-col items-center justify-center py-28 text-center">
                <div
                  className="mb-3 flex h-11 w-11 items-center justify-center rounded-2xl"
                  style={{ background: 'var(--bg-subtle)' }}
                >
                  <ArrowDownToLine className="h-5 w-5" style={{ color: 'var(--text-muted)' }} />
                </div>
                <p className="text-[0.875rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
                  {tr('当前没有未完成的下载任务', 'No active downloads')}
                </p>
                <p className="mt-1 text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                  {tr('进行中、排队中、已暂停与失败待重试的任务会显示在此队列', 'Running, queued, paused, and failed tasks appear here.')}
                </p>
              </div>
            ) : (
              <AnimatePresence mode="popLayout">
                {incompleteItems.map((item, idx) => {
                  if (item.kind === 'media') {
                    const t = item.task;
                    const isSelected = selectedIds.has(item.id);
                    const pct = Math.min(100, Math.max(0, Math.round(t.progress * 100)));
                    const active = t.status === 'running' || t.status === 'merging';
                    const indeterminate = (t.status === 'running' && pct === 0 && t.downloaded === 0) || t.status === 'merging';
                    const failed = t.status === 'failed';
                    const barColor = failed
                      ? 'var(--danger)'
                      : t.status === 'paused'
                        ? 'var(--warning)'
                        : 'var(--accent)';
                    const mediaType: ContentType =
                      t.kind === 'gallery' ? 'gallery' : t.kind === 'audio' ? 'audio' : 'video';

                    return (
                      <motion.div
                        key={item.id}
                        data-task-row={item.id}
                        layout
                        custom={idx}
                        variants={LIST_ITEM_VARIANTS}
                        initial="hidden"
                        animate="visible"
                        exit="exit"
                        className={`sift-glass group relative overflow-hidden rounded-2xl px-4 py-3 ${
                          highlightTaskId === item.id ? 'sift-highlight-ring' : ''
                        }`}
                        style={
                          isSelected
                            ? { borderColor: 'var(--accent)', boxShadow: '0 0 0 1px var(--accent-soft)' }
                            : undefined
                        }
                      >
                        <div className="flex items-center justify-between gap-3">
                          <input
                            type="checkbox"
                            checked={isSelected}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => toggleItemSelect(item.id, Boolean((e.nativeEvent as MouseEvent).shiftKey))}
                            aria-label={tr(`选择 ${t.title}`, `Select ${t.title}`)}
                            className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--accent)]"
                          />
                          <MediaThumb
                            contentType={mediaType}
                            platform={t.platform}
                            thumbUrl={t.thumbnail}
                            thumbKey={t.thumbKey}
                            thumbData={t.thumbData}
                            pageUrl={t.url}
                            filepath={t.filepath}
                            sizeClass="h-[54px] w-[92px]"
                            compact
                          />
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5">
                              <span
                                className="shrink-0 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                                style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                              >
                                {tPlatform(t.platform)}
                              </span>
                              <ContentTypeBadge type={mediaType} />
                              <TitleTooltip
                                text={t.title}
                                className="truncate text-[0.875rem] font-medium"
                                style={{ color: 'var(--text-primary)' }}
                              />
                              {t.quality && (
                                <span
                                  className="hidden shrink-0 rounded px-1.5 py-0.5 text-[0.6875rem] sm:inline"
                                  style={{ background: 'var(--bg-subtle)', color: 'var(--text-muted)' }}
                                >
                                  {t.quality}
                                </span>
                              )}
                            </div>

                            <div
                              className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[0.75rem] tabular-nums"
                              style={{ color: failed ? 'var(--danger)' : 'var(--text-muted)' }}
                            >
                              <span style={{ color: active ? 'var(--text-primary)' : undefined }}>
                                {failed ? t.error || tr('下载失败', 'Download failed') : tStage(t.stage || t.statusText)}
                              </span>
                              {t.total > 0 ? (
                                <span>
                                  {formatBytes(t.downloaded)} / {formatBytes(t.total)}
                                </span>
                              ) : t.downloaded > 0 ? (
                                <span>{tr('已下载 ', 'Saved ')}{formatBytes(t.downloaded)}</span>
                              ) : null}
                              {active && t.speed > 0 && (
                                <span className="font-medium" style={{ color: 'var(--accent)' }}>
                                  {formatSpeed(t.speed)}
                                </span>
                              )}
                              {active && t.eta && t.eta > 0 ? <span>{tr('剩余 ', 'ETA ')}{formatEta(t.eta)}</span> : null}
                            </div>

                            {/* Visible rounded progress bar track + bold percentage readout */}
                            <div className="mt-2 flex items-center gap-2.5">
                              <div
                                role="progressbar"
                                aria-label={`${t.title} 下载进度`}
                                aria-valuenow={indeterminate ? undefined : pct}
                                aria-valuemin={0}
                                aria-valuemax={100}
                                className="h-[4px] flex-1 overflow-hidden rounded-full"
                                style={{ background: 'var(--border-subtle)' }}
                              >
                                {indeterminate ? (
                                  <div
                                    className="sift-progress-indeterminate"
                                    style={{ background: barColor }}
                                  />
                                ) : (
                                  <motion.div
                                    className={active ? 'sift-progress-sheen h-full rounded-full' : 'h-full rounded-full'}
                                    initial={false}
                                    animate={{ width: `${pct}%` }}
                                    transition={SPRING_SMOOTH}
                                    style={{ background: barColor }}
                                  />
                                )}
                              </div>
                              <span
                                className="min-w-[38px] text-right text-[0.75rem] font-semibold tabular-nums"
                                style={{
                                  color: failed
                                    ? 'var(--danger)'
                                    : t.status === 'paused'
                                      ? 'var(--warning)'
                                      : active
                                        ? 'var(--accent)'
                                        : 'var(--text-muted)',
                                }}
                              >
                                {failed ? tr('失败', 'Failed') : t.status === 'merging' ? tr('处理中', 'Merging') : `${pct}%`}
                              </span>
                            </div>
                          </div>

                          <div className="flex shrink-0 items-center gap-1">
                            {active && (
                              <button
                                type="button"
                                onClick={() => onMediaAction('pause', t.id)}
                                title={tr('暂停', 'Pause')}
                                aria-label={tr('暂停任务', 'Pause task')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <Pause className="h-4 w-4" />
                              </button>
                            )}
                            {(t.status === 'paused' || failed || t.status === 'canceled') && (
                              <button
                                type="button"
                                onClick={() => onMediaAction('resume', t.id)}
                                title={failed ? tr('重试', 'Retry') : tr('继续', 'Resume')}
                                aria-label={failed ? tr('重试任务', 'Retry task') : tr('继续任务', 'Resume task')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--accent)' }}
                              >
                                {failed ? <RefreshCw className="h-4 w-4" /> : <Play className="h-4 w-4" />}
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => onMediaAction(active ? 'cancel' : 'remove', t.id, false)}
                              title={active ? tr('取消下载', 'Cancel download') : tr('移除任务', 'Remove task')}
                              aria-label={active ? tr('取消下载', 'Cancel download') : tr('移除任务', 'Remove task')}
                              className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                              style={{ color: 'var(--text-muted)' }}
                            >
                              {active ? <XCircle className="h-4 w-4" /> : <Trash2 className="h-4 w-4" />}
                            </button>
                          </div>
                        </div>
                      </motion.div>
                    );
                  }

                  if (item.kind === 'pan') {
                    const t = item.task;
                    const isSelected = selectedIds.has(item.id);
                    const pct = t.size > 0 ? Math.min(100, Math.round((t.downloaded / t.size) * 100)) : 0;
                    const active = t.status === 'running';
                    const indeterminate = active && t.size === 0 && t.downloaded === 0;
                    const failed = t.status === 'failed';
                    const barColor = failed ? 'var(--danger)' : t.status === 'paused' ? 'var(--warning)' : 'var(--accent)';
                    const panType: ContentType =
                      t.provider === 'torrent' ? 'torrent' : t.provider === 'telegram' ? 'telegram' : 'pan';
                    const platLabel = panPlatformDisplay(t, lang);

                    return (
                      <motion.div
                        key={item.id}
                        data-task-row={item.id}
                        layout
                        custom={idx}
                        variants={LIST_ITEM_VARIANTS}
                        initial="hidden"
                        animate="visible"
                        exit="exit"
                        className={`sift-glass group relative overflow-hidden rounded-2xl px-4 py-3 ${
                          highlightTaskId === item.id ? 'sift-highlight-ring' : ''
                        }`}
                        style={
                          isSelected
                            ? { borderColor: 'var(--accent)', boxShadow: '0 0 0 1px var(--accent-soft)' }
                            : undefined
                        }
                      >
                        <div className="flex items-center justify-between gap-3">
                          <input
                            type="checkbox"
                            checked={isSelected}
                            onClick={(e) => e.stopPropagation()}
                            onChange={(e) => toggleItemSelect(item.id, Boolean((e.nativeEvent as MouseEvent).shiftKey))}
                            aria-label={tr(`选择 ${t.name}`, `Select ${t.name}`)}
                            className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--accent)]"
                          />
                          <MediaThumb contentType={panType} platform={platLabel} sizeClass="h-[54px] w-[92px]" />
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5">
                              <span
                                className="shrink-0 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                                style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                              >
                                {platLabel}
                              </span>
                              <ContentTypeBadge type={panType} />
                              <TitleTooltip
                                text={t.name}
                                className="truncate text-[0.875rem] font-medium"
                                style={{ color: 'var(--text-primary)' }}
                              />
                            </div>
                            <div
                              className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[0.75rem] tabular-nums"
                              style={{ color: failed ? 'var(--danger)' : 'var(--text-muted)' }}
                            >
                              <span style={{ color: active ? 'var(--text-primary)' : undefined }}>
                                {failed
                                  ? t.error || tr('下载失败', 'Download failed')
                                  : tStage(t.phase || (t.status === 'paused' ? '已暂停' : t.status === 'queued' ? '排队中' : '下载中'))}
                              </span>
                              {t.size > 0 ? (
                                <span>
                                  {formatBytes(t.downloaded)} / {formatBytes(t.size)}
                                </span>
                              ) : t.downloaded > 0 ? (
                                <span>{tr('已下载 ', 'Saved ')}{formatBytes(t.downloaded)}</span>
                              ) : null}
                              {active && t.speed && t.speed > 0 ? (
                                <span className="font-medium" style={{ color: 'var(--accent)' }}>
                                  {formatSpeed(t.speed)}
                                </span>
                              ) : null}
                              {active && t.eta && t.eta > 0 ? <span>{tr('剩余 ', 'ETA ')}{formatEta(t.eta)}</span> : null}
                              {t.files && t.files > 1 ? <span>{tr(`${t.files} 个文件`, `${t.files} files`)}</span> : null}
                            </div>

                            <div className="mt-2 flex items-center gap-2.5">
                              <div
                                role="progressbar"
                                aria-label={`${t.name} 下载进度`}
                                aria-valuenow={indeterminate ? undefined : pct}
                                aria-valuemin={0}
                                aria-valuemax={100}
                                className="h-[4px] flex-1 overflow-hidden rounded-full"
                                style={{ background: 'var(--border-subtle)' }}
                              >
                                {indeterminate ? (
                                  <div
                                    className="sift-progress-indeterminate"
                                    style={{ background: barColor }}
                                  />
                                ) : (
                                  <motion.div
                                    className={active ? 'sift-progress-sheen h-full rounded-full' : 'h-full rounded-full'}
                                    initial={false}
                                    animate={{ width: `${pct}%` }}
                                    transition={SPRING_SMOOTH}
                                    style={{ background: barColor }}
                                  />
                                )}
                              </div>
                              <span
                                className="min-w-[38px] text-right text-[0.75rem] font-semibold tabular-nums"
                                style={{
                                  color: failed
                                    ? 'var(--danger)'
                                    : t.status === 'paused'
                                      ? 'var(--warning)'
                                      : active
                                        ? 'var(--accent)'
                                        : 'var(--text-muted)',
                                }}
                              >
                                {failed ? tr('失败', 'Failed') : `${pct}%`}
                              </span>
                            </div>
                          </div>

                          <div className="flex shrink-0 items-center gap-1">
                            {(active || t.status === 'queued') && (
                              <button
                                type="button"
                                onClick={() => onPanAction('pause', t.id)}
                                title={tr('暂停', 'Pause')}
                                aria-label={tr('暂停任务', 'Pause task')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <Pause className="h-4 w-4" />
                              </button>
                            )}
                            {(t.status === 'paused' || failed) && (
                              <button
                                type="button"
                                onClick={() => onPanAction('resume', t.id)}
                                title={failed ? tr('重试', 'Retry') : tr('继续', 'Resume')}
                                aria-label={failed ? tr('重试任务', 'Retry task') : tr('继续任务', 'Resume task')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--accent)' }}
                              >
                                {failed ? <RefreshCw className="h-4 w-4" /> : <Play className="h-4 w-4" />}
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => onPanAction('remove', t.id, false)}
                              title={tr('取消并移除任务', 'Cancel and remove')}
                              aria-label={tr('取消并移除任务', 'Cancel and remove')}
                              className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                              style={{ color: 'var(--text-muted)' }}
                            >
                              <Trash2 className="h-4 w-4" />
                            </button>
                          </div>
                        </div>
                      </motion.div>
                    );
                  }

                  // Incomplete GDrive upload job
                  const j = item.job;
                  const isSelected = selectedIds.has(item.id);
                  const pct = Math.min(100, Math.round(j.progress * 100));
                  const active = j.status === 'running';
                  const failed = j.status === 'failed';
                  return (
                    <motion.div
                      key={item.id}
                      data-task-row={item.id}
                      layout
                      custom={idx}
                      variants={LIST_ITEM_VARIANTS}
                      initial="hidden"
                      animate="visible"
                      exit="exit"
                      className="sift-glass relative overflow-hidden rounded-2xl px-4 py-3"
                      style={
                        isSelected
                          ? { borderColor: 'var(--accent)', boxShadow: '0 0 0 1px var(--accent-soft)' }
                          : undefined
                      }
                    >
                      <div className="flex items-center justify-between gap-3">
                        <input
                          type="checkbox"
                          checked={isSelected}
                          onClick={(e) => e.stopPropagation()}
                          onChange={(e) => toggleItemSelect(item.id, Boolean((e.nativeEvent as MouseEvent).shiftKey))}
                          aria-label={tr(`选择 ${j.title}`, `Select ${j.title}`)}
                          className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--accent)]"
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <span
                              className="flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                              style={{ background: 'var(--success-soft)', color: 'var(--success)' }}
                            >
                              <CloudUpload className="h-3 w-3" />
                              {tr('云盘上传', 'Cloud Upload')}
                            </span>
                            <TitleTooltip
                              text={j.title}
                              className="truncate text-[0.875rem] font-medium"
                              style={{ color: 'var(--text-primary)' }}
                            />
                          </div>
                          <div
                            className="mt-1 flex items-center gap-3 text-[0.75rem] tabular-nums"
                            style={{ color: failed ? 'var(--danger)' : 'var(--text-muted)' }}
                          >
                            <span>{failed ? j.error : tr('正在上传…', 'Uploading…')}</span>
                            {j.size > 0 && <span>{formatBytes(j.size)}</span>}
                          </div>
                          <div className="mt-2 flex items-center gap-2.5">
                            <div
                              className="h-[4px] flex-1 overflow-hidden rounded-full"
                              style={{ background: 'var(--border-subtle)' }}
                            >
                              <motion.div
                                className={active ? 'sift-progress-sheen h-full rounded-full' : 'h-full rounded-full'}
                                animate={{ width: `${pct}%` }}
                                transition={SPRING_SMOOTH}
                                style={{ background: failed ? 'var(--danger)' : 'var(--success)' }}
                              />
                            </div>
                            <span
                              className="min-w-[38px] text-right text-[0.75rem] font-semibold tabular-nums"
                              style={{ color: failed ? 'var(--danger)' : 'var(--success)' }}
                            >
                              {failed ? tr('失败', 'Failed') : `${pct}%`}
                            </span>
                          </div>
                        </div>
                        <div className="flex items-center gap-1">
                          {failed && (
                            <button
                              type="button"
                              onClick={() => onGdriveAction('retry', j.id)}
                              title={tr('重试上传', 'Retry upload')}
                              className="flex h-8 w-8 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle-hover)]"
                              style={{ color: 'var(--accent)' }}
                            >
                              <RefreshCw className="h-4 w-4" />
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => onGdriveAction('cancel', j.id)}
                            title={tr('取消上传', 'Cancel upload')}
                            className="flex h-8 w-8 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle-hover)]"
                            style={{ color: 'var(--text-muted)' }}
                          >
                            <XCircle className="h-4 w-4" />
                          </button>
                        </div>
                      </div>
                    </motion.div>
                  );
                })}
              </AnimatePresence>
            )
          ) : completedItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-28 text-center">
              <div
                className="mb-3 flex h-11 w-11 items-center justify-center rounded-2xl"
                style={{ background: 'var(--bg-subtle)' }}
              >
                <CheckCircle2 className="h-5 w-5" style={{ color: 'var(--text-muted)' }} />
              </div>
              <p className="text-[0.875rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
                {tr('还没有已下载的项目', 'No completed downloads yet')}
              </p>
              <p className="mt-1 text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                {tr('下载完成的视频、图文、网盘、BT 与 Telegram 文件会自动打包归档于此', 'Finished videos, posts, cloud drives, torrents, and Telegram files appear here.')}
              </p>
            </div>
          ) : (
            <AnimatePresence mode="popLayout">
              {completedItems.map((item, idx) => {
                if (item.kind === 'media') {
                  const t = item.task;
                  const isSelected = selectedIds.has(item.id);
                  const mediaType: ContentType =
                    t.kind === 'gallery' ? 'gallery' : t.kind === 'audio' ? 'audio' : 'video';
                  const exists = t.fileExists !== false;
                  const canOpen = Boolean(t.filepath && exists);

                  return (
                    <motion.div
                      key={item.id}
                      data-task-row={item.id}
                      layout
                      custom={idx}
                      variants={LIST_ITEM_VARIANTS}
                      initial="hidden"
                      animate="visible"
                      exit="exit"
                      className={`sift-glass group relative overflow-hidden rounded-2xl px-4 py-3 ${
                        highlightTaskId === item.id ? 'sift-highlight-ring' : ''
                      }`}
                      style={
                        isSelected
                          ? { borderColor: 'var(--accent)', boxShadow: '0 0 0 1px var(--accent-soft)' }
                          : undefined
                      }
                    >
                      <div className="flex flex-wrap items-center justify-between gap-3 sm:flex-nowrap">
                        <input
                          type="checkbox"
                          checked={isSelected}
                          onClick={(e) => e.stopPropagation()}
                          onChange={(e) => toggleItemSelect(item.id, Boolean((e.nativeEvent as MouseEvent).shiftKey))}
                          aria-label={tr(`选择 ${t.title}`, `Select ${t.title}`)}
                          className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--accent)]"
                        />
                        <MediaThumb
                          contentType={mediaType}
                          platform={t.platform}
                          thumbUrl={t.thumbnail}
                          thumbKey={t.thumbKey}
                          thumbData={t.thumbData}
                          pageUrl={t.url}
                          filepath={t.filepath}
                          sizeClass="h-[50px] w-[86px]"
                          compact
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            <span
                              className="shrink-0 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                              style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                            >
                              {tPlatform(t.platform)}
                            </span>
                            <ContentTypeBadge type={mediaType} />
                            <TitleTooltip
                              text={t.title}
                              className="truncate text-[0.875rem] font-medium"
                              style={{ color: 'var(--text-primary)' }}
                            />
                            {t.quality && (
                              <span
                                className="hidden shrink-0 rounded px-1.5 py-0.5 text-[0.6875rem] sm:inline"
                                style={{ background: 'var(--bg-subtle)', color: 'var(--text-muted)' }}
                              >
                                {t.quality}
                              </span>
                            )}
                          </div>
                          <div
                            className="mt-1 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[0.75rem] tabular-nums"
                            style={{ color: 'var(--text-muted)' }}
                          >
                            {exists ? (
                              <span style={{ color: 'var(--success)' }}>{tr('已完成', 'Completed')}</span>
                            ) : (
                              <span
                                className="rounded px-1.5 py-0.5 text-[0.6875rem] font-medium"
                                style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                              >
                                {tr('文件被移动', 'File moved')}
                              </span>
                            )}
                            {t.total > 0 && <span>{formatBytes(t.total)}</span>}
                            {t.packageDir && (
                              <span className="hidden max-w-[320px] truncate md:inline" title={t.packageDir}>
                                {t.packageDir.split(/[\\/]/).pop()}
                              </span>
                            )}
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-1.5">
                          {canOpen && (
                            <>
                              <button
                                type="button"
                                onClick={() => onRevealPath(t.filepath)}
                                title={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                aria-label={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <FolderOpen className="h-4 w-4" />
                              </button>
                              <button
                                type="button"
                                onClick={() => onOpenPath(t.filepath)}
                                title={tr('打开文件', 'Open file')}
                                aria-label={tr('打开文件', 'Open file')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <ExternalLink className="h-4 w-4" />
                              </button>
                              {gdriveConnected && (
                                <button
                                  type="button"
                                  onClick={() => onUploadGdrive(t.filepath, t.title, t.platform)}
                                  title={tr('上传到 Google Drive', 'Upload to Google Drive')}
                                  aria-label={tr('上传到 Google Drive', 'Upload to Google Drive')}
                                  className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  <CloudUpload className="h-4 w-4" />
                                </button>
                              )}
                            </>
                          )}
                          {!exists && t.url && (
                            <button
                              type="button"
                              onClick={() => onReParse(t.url)}
                              title={tr('重新解析此链接', 'Re-parse link')}
                              className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                              style={{ color: 'var(--accent)', background: 'var(--accent-soft)' }}
                            >
                              <RotateCcw className="h-3.5 w-3.5" />
                              <span>{tr('重新解析', 'Re-parse')}</span>
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => onMediaAction('remove', t.id, false)}
                            title={tr('仅删除软件记录，保留磁盘文件', 'Remove record only (keep local file)')}
                            className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                            style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)' }}
                          >
                            <FileX2 className="h-3.5 w-3.5" />
                            <span>{tr('删除记录', 'Remove')}</span>
                          </button>
                          {canOpen && (
                            <button
                              type="button"
                              onClick={() => onMediaAction('remove', t.id, true)}
                              title={tr('同时删除磁盘上的文件/文件夹及软件记录', 'Delete both local file/folder and record')}
                              className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:opacity-90"
                              style={{ color: 'var(--danger)', background: 'var(--danger-soft)' }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              <span>{tr('删除文件', 'Delete File')}</span>
                            </button>
                          )}
                        </div>
                      </div>
                    </motion.div>
                  );
                }

                if (item.kind === 'pan') {
                  const t = item.task;
                  const isSelected = selectedIds.has(item.id);
                  const targetPath = t.filePath || t.saveDir || '';
                  const exists = t.fileExists !== false;
                  const canOpen = Boolean(targetPath && exists);
                  const panType: ContentType =
                    t.provider === 'torrent' ? 'torrent' : t.provider === 'telegram' ? 'telegram' : 'pan';
                  const platLabel = panPlatformDisplay(t, lang);

                  return (
                    <motion.div
                      key={item.id}
                      data-task-row={item.id}
                      layout
                      custom={idx}
                      variants={LIST_ITEM_VARIANTS}
                      initial="hidden"
                      animate="visible"
                      exit="exit"
                      className={`sift-glass group relative overflow-hidden rounded-2xl px-4 py-3 ${
                        highlightTaskId === item.id ? 'sift-highlight-ring' : ''
                      }`}
                      style={
                        isSelected
                          ? { borderColor: 'var(--accent)', boxShadow: '0 0 0 1px var(--accent-soft)' }
                          : undefined
                      }
                    >
                      <div className="flex flex-wrap items-center justify-between gap-3 sm:flex-nowrap">
                        <input
                          type="checkbox"
                          checked={isSelected}
                          onClick={(e) => e.stopPropagation()}
                          onChange={(e) => toggleItemSelect(item.id, Boolean((e.nativeEvent as MouseEvent).shiftKey))}
                          aria-label={tr(`选择 ${t.name}`, `Select ${t.name}`)}
                          className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--accent)]"
                        />
                        <MediaThumb contentType={panType} platform={platLabel} sizeClass="h-[50px] w-[86px]" />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            <span
                              className="shrink-0 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                              style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                            >
                              {platLabel}
                            </span>
                            <ContentTypeBadge type={panType} />
                            <TitleTooltip
                              text={t.name}
                              className="truncate text-[0.875rem] font-medium"
                              style={{ color: 'var(--text-primary)' }}
                            />
                          </div>
                          <div
                            className="mt-1 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[0.75rem] tabular-nums"
                            style={{ color: 'var(--text-muted)' }}
                          >
                            {exists ? (
                              <span style={{ color: 'var(--success)' }}>{tr('已完成', 'Completed')}</span>
                            ) : (
                              <span
                                className="rounded px-1.5 py-0.5 text-[0.6875rem] font-medium"
                                style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                              >
                                {tr('文件被移动', 'File moved')}
                              </span>
                            )}
                            {t.size > 0 && <span>{formatBytes(t.size)}</span>}
                            {t.files && t.files > 1 ? <span>{tr(`${t.files} 个文件`, `${t.files} files`)}</span> : null}
                            {t.packageDir && (
                              <span className="hidden max-w-[320px] truncate md:inline" title={t.packageDir}>
                                {t.packageDir.split(/[\\/]/).pop()}
                              </span>
                            )}
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-1.5">
                          {canOpen && (
                            <>
                              <button
                                type="button"
                                onClick={() => onRevealPath(targetPath)}
                                title={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                aria-label={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <FolderOpen className="h-4 w-4" />
                              </button>
                              <button
                                type="button"
                                onClick={() => onOpenPath(targetPath)}
                                title={tr('打开文件', 'Open file')}
                                aria-label={tr('打开文件', 'Open file')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <ExternalLink className="h-4 w-4" />
                              </button>
                            </>
                          )}
                          <button
                            type="button"
                            onClick={() => onPanAction('remove', t.id, false)}
                            title={tr('仅删除软件记录，保留磁盘文件', 'Remove record only (keep local file)')}
                            className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                            style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)' }}
                          >
                            <FileX2 className="h-3.5 w-3.5" />
                            <span>{tr('删除记录', 'Remove')}</span>
                          </button>
                          {canOpen && (
                            <button
                              type="button"
                              onClick={() => onPanAction('remove', t.id, true)}
                              title={tr('同时删除磁盘上的文件/文件夹及软件记录', 'Delete both local file/folder and record')}
                              className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:opacity-90"
                              style={{ color: 'var(--danger)', background: 'var(--danger-soft)' }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              <span>{tr('删除文件', 'Delete File')}</span>
                            </button>
                          )}
                        </div>
                      </div>
                    </motion.div>
                  );
                }

                if (item.kind === 'history') {
                  const row = item.row;
                  const isSelected = selectedIds.has(item.id);
                  const ctype: ContentType = (row.contentType ||
                    row.content_type ||
                    (row.kind === 'pan' ? 'pan' : 'video')) as ContentType;
                  const exists = !row.filepath || row.exists !== false;
                  const canOpen = Boolean(row.filepath && row.exists !== false);

                  return (
                    <motion.div
                      key={item.id}
                      data-task-row={item.id}
                      layout
                      custom={idx}
                      variants={LIST_ITEM_VARIANTS}
                      initial="hidden"
                      animate="visible"
                      exit="exit"
                      className="sift-glass group relative overflow-hidden rounded-2xl px-4 py-3"
                      style={
                        isSelected
                          ? { borderColor: 'var(--accent)', boxShadow: '0 0 0 1px var(--accent-soft)' }
                          : undefined
                      }
                    >
                      <div className="flex flex-wrap items-center justify-between gap-3 sm:flex-nowrap">
                        <input
                          type="checkbox"
                          checked={isSelected}
                          onClick={(e) => e.stopPropagation()}
                          onChange={(e) => toggleItemSelect(item.id, Boolean((e.nativeEvent as MouseEvent).shiftKey))}
                          aria-label={tr(`选择 ${row.title}`, `Select ${row.title}`)}
                          className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--accent)]"
                        />
                        <MediaThumb
                          contentType={ctype}
                          platform={row.platform}
                          thumbUrl={row.thumb}
                          thumbKey={row.thumbKey}
                          thumbData={row.thumbData}
                          pageUrl={row.url}
                          filepath={row.filepath}
                          rowId={row.id}
                          sizeClass="h-[50px] w-[86px]"
                          compact
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5">
                            <span
                              className="shrink-0 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                              style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                            >
                              {tPlatform(row.sourceLabel || row.platform || '未知')}
                            </span>
                            <ContentTypeBadge type={ctype} />
                            <TitleTooltip
                              text={row.title}
                              className="truncate text-[0.875rem] font-medium"
                              style={{ color: 'var(--text-primary)' }}
                            />
                            {row.quality && (
                              <span
                                className="hidden shrink-0 rounded px-1.5 py-0.5 text-[0.6875rem] sm:inline"
                                style={{ background: 'var(--bg-subtle)', color: 'var(--text-muted)' }}
                              >
                                {row.quality}
                              </span>
                            )}
                          </div>
                          <div
                            className="mt-1 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[0.75rem] tabular-nums"
                            style={{ color: 'var(--text-muted)' }}
                          >
                            {exists ? (
                              <span style={{ color: 'var(--success)' }}>{tr('已完成', 'Completed')}</span>
                            ) : (
                              <span
                                className="rounded px-1.5 py-0.5 text-[0.6875rem] font-medium"
                                style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                              >
                                {tr('文件被移动', 'File moved')}
                              </span>
                            )}
                            {row.size > 0 && <span>{formatBytes(row.size)}</span>}
                            <span>{formatRelativeTime(row.ts, lang)}</span>
                            {row.packageDir && (
                              <span className="hidden max-w-[300px] truncate md:inline" title={row.packageDir}>
                                {row.packageDir.split(/[\\/]/).pop()}
                              </span>
                            )}
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-1.5">
                          {canOpen && row.filepath && (
                            <>
                              <button
                                type="button"
                                onClick={() => onRevealPath(row.filepath!)}
                                title={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                aria-label={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <FolderOpen className="h-4 w-4" />
                              </button>
                              <button
                                type="button"
                                onClick={() => onOpenPath(row.filepath!)}
                                title={tr('打开文件', 'Open file')}
                                aria-label={tr('打开文件', 'Open file')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <ExternalLink className="h-4 w-4" />
                              </button>
                            </>
                          )}
                          {!exists && row.url && (
                            <button
                              type="button"
                              onClick={() => onReParse(row.url)}
                              title={tr('重新解析此链接', 'Re-parse link')}
                              className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                              style={{ color: 'var(--accent)', background: 'var(--accent-soft)' }}
                            >
                              <RotateCcw className="h-3.5 w-3.5" />
                              <span>{tr('重新解析', 'Re-parse')}</span>
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => onHistoryDelete(row, false)}
                            title={tr('仅删除软件记录，保留磁盘文件', 'Remove record only (keep local file)')}
                            className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                            style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)' }}
                          >
                            <FileX2 className="h-3.5 w-3.5" />
                            <span>{tr('删除记录', 'Remove')}</span>
                          </button>
                          {canOpen && (
                            <button
                              type="button"
                              onClick={() => onHistoryDelete(row, true)}
                              title={tr('同时删除磁盘上的文件/文件夹及软件记录', 'Delete both local file/folder and record')}
                              className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:opacity-90"
                              style={{ color: 'var(--danger)', background: 'var(--danger-soft)' }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              <span>{tr('删除文件', 'Delete File')}</span>
                            </button>
                          )}
                        </div>
                      </div>
                    </motion.div>
                  );
                }

                // Completed Google Drive upload job
                const j = item.job;
                return (
                  <motion.div
                    key={item.id}
                    data-task-row={item.id}
                    layout
                    custom={idx}
                    variants={LIST_ITEM_VARIANTS}
                    initial="hidden"
                    animate="visible"
                    exit="exit"
                    className="sift-glass relative overflow-hidden rounded-2xl px-4 py-3"
                  >
                    <div className="flex items-center justify-between gap-3">
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <span
                            className="flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                            style={{ background: 'var(--success-soft)', color: 'var(--success)' }}
                          >
                            <CloudUpload className="h-3 w-3" />
                            {tr('云盘上传', 'Cloud Upload')}
                          </span>
                          <p className="truncate text-[0.875rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                            {j.title}
                          </p>
                        </div>
                        <div
                          className="mt-1 flex items-center gap-3 text-[0.75rem] tabular-nums"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          <span style={{ color: 'var(--success)' }}>{tr('已上传至 Google Drive', 'Uploaded to Google Drive')}</span>
                          {j.size > 0 && <span>{formatBytes(j.size)}</span>}
                        </div>
                      </div>
                      {j.link && (
                        <button
                          type="button"
                          onClick={() => onOpenUrl(j.link)}
                          title={tr('在浏览器打开云盘文件', 'Open in browser')}
                          className="inline-flex h-8 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--success)' }}
                        >
                          <CheckCircle2 className="h-4 w-4" />
                          <span>{tr('打开云盘', 'Open Drive')}</span>
                        </button>
                      )}
                    </div>
                  </motion.div>
                );
              })}
            </AnimatePresence>
          )}
        </div>
      </div>
    </div>
  );
};
