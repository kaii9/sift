import React, { useEffect, useMemo, useRef, useState } from 'react';
import { AnimatePresence, motion } from 'framer-motion';
import {
  Captions,
  Check,
  Copy,
  ExternalLink,
  FileX2,
  FolderArchive,
  FolderOpen,
  Pencil,
  RefreshCw,
  RotateCcw,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import type { ContentType, HistoryFacets, HistoryRow } from '../types';
import { LIST_ITEM_VARIANTS, SPRING_SNAPPY } from '../lib/motion';
import { formatBytes, formatRelativeTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { CopyLinkButton } from './CopyLinkButton';
import { ContentTypeBadge, MediaThumb } from './MediaThumb';
import { TitleTooltip } from './TitleTooltip';

export type LibraryFilter = 'all' | 'video' | 'cloud' | 'bttg' | 'parses';

interface LibraryViewProps {
  rows: HistoryRow[];
  facets: HistoryFacets | null;
  parseFacets: HistoryFacets | null;
  filter: LibraryFilter;
  onFilterChange: (f: LibraryFilter) => void;
  sourceFilter: string;
  onSourceFilterChange: (source: string) => void;
  search: string;
  onSearchChange: (s: string) => void;
  loading: boolean;
  fileManagerName: string;
  onOpenPath: (path: string) => void;
  onRevealPath: (path: string) => void;
  onCopyLink: (url: string) => void;
  onReParse: (url: string) => void;
  onRename: (id: number, title: string, isParse: boolean) => void;
  onDelete: (row: HistoryRow, isParse: boolean, deleteFile: boolean) => void;
  onBatchDelete: (rows: HistoryRow[], isParse: boolean, deleteFile: boolean) => void;
  onClearAll: (isParse: boolean) => void;
  onRefresh: () => void;
}

const FILTERS: Array<{ id: LibraryFilter; zh: string; en: string }> = [
  { id: 'all', zh: '全部下载', en: 'All Saved' },
  { id: 'video', zh: '视频与图文', en: 'Video & Posts' },
  { id: 'cloud', zh: '网盘', en: 'Cloud' },
  { id: 'bttg', zh: 'BT / TG', en: 'BT / TG' },
  { id: 'parses', zh: '解析历史', en: 'Parse History' },
];

const PRESET_SOURCES: Record<'video' | 'cloud' | 'bttg', Array<{ key: string; label: string }>> = {
  video: [
    { key: 'bilibili', label: 'B站' },
    { key: 'youtube', label: 'YouTube' },
    { key: 'xiaohongshu', label: '小红书' },
    { key: 'douyin', label: '抖音' },
    { key: 'kuaishou', label: '快手' },
    { key: 'x', label: 'X' },
    { key: 'tiktok', label: 'TikTok' },
    { key: 'instagram', label: 'Instagram' },
    { key: 'weibo', label: '微博' },
    { key: 'reddit', label: 'Reddit' },
    { key: 'vimeo', label: 'Vimeo' },
    { key: 'twitch', label: 'Twitch' },
    { key: 'facebook', label: 'Facebook' },
    { key: 'direct', label: '直链' },
    { key: 'web', label: '网页/其他' },
  ],
  cloud: [
    { key: 'baidu', label: '百度网盘' },
    { key: 'quark', label: '夸克网盘' },
    { key: 'pan123', label: '123云盘' },
    { key: 'mega', label: 'Mega' },
    { key: 'direct', label: '直链' },
  ],
  bttg: [
    { key: 'bt_magnet', label: 'BT 磁力' },
    { key: 'bt_torrent', label: 'BT 种子' },
    { key: 'tg_channel', label: 'Telegram 频道' },
    { key: 'tg_group', label: 'Telegram 群组' },
  ],
};

export const LibraryView: React.FC<LibraryViewProps> = ({
  rows,
  facets,
  parseFacets,
  filter,
  onFilterChange,
  sourceFilter,
  onSourceFilterChange,
  search,
  onSearchChange,
  loading,
  fileManagerName,
  onOpenPath,
  onRevealPath,
  onCopyLink,
  onReParse,
  onRename,
  onDelete,
  onBatchDelete,
  onClearAll,
  onRefresh,
}) => {
  const { lang, tr, tPlatform, tFileManager } = useI18n();
  const fmName = tFileManager(fileManagerName);
  const searchRef = useRef<HTMLInputElement>(null);
  const selectAllRef = useRef<HTMLInputElement>(null);
  const lastClickedIdxRef = useRef<number | null>(null);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [draftTitle, setDraftTitle] = useState('');
  const [selectedIds, setSelectedIds] = useState<Set<number>>(() => new Set());
  const isParse = filter === 'parses';

  // Reset multi-selection whenever switching category, source filter, or search query
  useEffect(() => {
    setSelectedIds(new Set());
    lastClickedIdxRef.current = null;
  }, [filter, sourceFilter, search]);

  // Prune any selected IDs that were deleted or filtered out
  useEffect(() => {
    setSelectedIds((prev) => {
      if (prev.size === 0) return prev;
      const present = new Set(rows.map((r) => r.id));
      let changed = false;
      const next = new Set<number>();
      for (const id of prev) {
        if (present.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [rows]);

  const selectedRows = useMemo(
    () => rows.filter((r) => selectedIds.has(r.id)),
    [rows, selectedIds],
  );
  const selectedCount = selectedRows.length;
  const allSelected = rows.length > 0 && selectedCount === rows.length;
  const someSelected = selectedCount > 0 && !allSelected;
  const selectedHasFile = useMemo(
    () => !isParse && selectedRows.some((r) => Boolean(r.filepath) && r.exists !== false),
    [isParse, selectedRows],
  );

  useEffect(() => {
    if (selectAllRef.current) {
      selectAllRef.current.indeterminate = someSelected;
    }
  }, [someSelected]);

  const toggleSelectAll = () => {
    if (allSelected) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(rows.map((r) => r.id)));
    }
    lastClickedIdxRef.current = null;
  };

  const toggleRowSelect = (idx: number, rowId: number, shiftKey: boolean) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (shiftKey && lastClickedIdxRef.current !== null && lastClickedIdxRef.current !== idx) {
        const start = Math.min(lastClickedIdxRef.current, idx);
        const end = Math.max(lastClickedIdxRef.current, idx);
        const shouldSelect = !prev.has(rowId);
        for (let i = start; i <= end; i++) {
          const item = rows[i];
          if (!item) continue;
          if (shouldSelect) next.add(item.id);
          else next.delete(item.id);
        }
      } else if (next.has(rowId)) {
        next.delete(rowId);
      } else {
        next.add(rowId);
      }
      return next;
    });
    lastClickedIdxRef.current = idx;
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const commitRename = (id: number) => {
    onRename(id, draftTitle, isParse);
    setEditingId(null);
  };

  // Build sub-source pills for the active category (merging preset sources + any dynamic platforms in SQLite)
  const subSources = useMemo(() => {
    if (filter === 'all') {
      const grouped = new Map<string, { key: string; label: string; count: number }>();
      for (const s of facets?.sources || []) {
        const cur = grouped.get(s.key);
        if (cur) cur.count += s.count;
        else grouped.set(s.key, { key: s.key, label: tPlatform(s.label), count: s.count });
      }
      const dynamic = Array.from(grouped.values()).sort((a, b) => b.count - a.count || a.label.localeCompare(b.label));
      if (dynamic.length === 0) return [];
      return [{ key: 'all', label: tr('全部来源', 'All Sources'), count: facets?.total || 0 }, ...dynamic];
    }
    if (filter === 'parses') {
      const dynamic = (parseFacets?.sources || []).map((s) => ({
        key: s.key,
        label: tPlatform(s.label),
        count: s.count,
      }));
      if (dynamic.length === 0) return [];
      return [{ key: 'all', label: tr('全部来源', 'All Sources'), count: parseFacets?.total || 0 }, ...dynamic];
    }

    const catFacets = (facets?.sources || []).filter((s) => s.category === filter);
    const countMap = new Map(catFacets.map((s) => [s.key, s.count]));
    const presets = PRESET_SOURCES[filter];
    const seen = new Set<string>();
    const merged: Array<{ key: string; label: string; count: number }> = [];

    for (const p of presets) {
      seen.add(p.key);
      merged.push({ key: p.key, label: tPlatform(p.label), count: countMap.get(p.key) || 0 });
    }
    for (const f of catFacets) {
      if (!seen.has(f.key)) {
        seen.add(f.key);
        merged.push({ key: f.key, label: tPlatform(f.label), count: f.count });
      }
    }

    const allLabel =
      filter === 'cloud'
        ? tr('全部网盘', 'All Cloud')
        : filter === 'bttg'
          ? tr('全部 BT / TG', 'All BT / TG')
          : tr('全部网站', 'All Sites');
    return [{ key: 'all', label: allLabel, count: facets?.byCategory?.[filter] || 0 }, ...merged];
  }, [filter, facets, parseFacets, tPlatform, tr]);

  const catCount = (id: LibraryFilter): number | null => {
    if (id === 'parses') return parseFacets ? parseFacets.total : null;
    if (!facets) return null;
    return facets.byCategory?.[id] ?? 0;
  };

  return (
    <div className="flex h-full flex-col">
      {/* Search + Primary Category Filter + Sub-Source Filter Bar */}
      <div className="mx-auto w-full max-w-[1020px] space-y-2.5 px-6 pt-3 pb-3">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          {/* Primary Category Tabs */}
          <div
            role="tablist"
            aria-label={tr('资料库分类', 'Library categories')}
            className="flex flex-wrap items-center gap-1 rounded-xl p-1"
            style={{ background: 'var(--bg-subtle)' }}
          >
            {FILTERS.map((f) => {
              const active = filter === f.id;
              const cnt = catCount(f.id);
              return (
                <button
                  key={f.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => onFilterChange(f.id)}
                  className="relative flex items-center gap-1.5 rounded-lg px-3 py-1 text-[0.78125rem] font-medium transition-colors"
                  style={{ color: active ? 'var(--text-primary)' : 'var(--text-secondary)' }}
                >
                  {active && (
                    <motion.span
                      layoutId="sift-lib-pill"
                      transition={SPRING_SNAPPY}
                      className="absolute inset-0 rounded-lg"
                      style={{
                        background: 'var(--bg-surface-solid)',
                        boxShadow: '0 1px 2px rgba(0,0,0,0.08)',
                      }}
                    />
                  )}
                  <span className="relative z-10 whitespace-nowrap">{tr(f.zh, f.en)}</span>
                  {cnt !== null && cnt > 0 && (
                    <span
                      className="relative z-10 text-[0.6875rem] tabular-nums"
                      style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                    >
                      {cnt}
                    </span>
                  )}
                </button>
              );
            })}
          </div>

          <div className="flex items-center gap-2">
            <div
              className="sift-search-pill flex h-8 w-[260px] items-center gap-2 rounded-full px-3"
              style={{
                background: 'var(--bg-surface)',
                border: '1px solid var(--border-subtle)',
              }}
            >
              <Search aria-hidden="true" className="h-3.5 w-3.5 shrink-0" style={{ color: 'var(--text-muted)' }} />
              <input
                ref={searchRef}
                type="search"
                aria-label={tr('搜索资料库标题、作者、来源或字幕原句', 'Search library titles, creators, sources, or subtitles')}
                value={search}
                onChange={(e) => onSearchChange(e.target.value)}
                placeholder={tr('搜索标题、来源、字幕… ⌘K', 'Search title, source, subs… ⌘K')}
                className="min-w-0 flex-1 bg-transparent text-[0.75rem] outline-none placeholder:text-[var(--text-muted)] [&::-webkit-search-cancel-button]:hidden"
                style={{ color: 'var(--text-primary)' }}
              />
              {search && (
                <button
                  type="button"
                  onClick={() => onSearchChange('')}
                  aria-label={tr('清空搜索', 'Clear search')}
                  className="opacity-60 hover:opacity-100"
                  style={{ color: 'var(--text-muted)' }}
                >
                  <X className="h-3 w-3" aria-hidden="true" />
                </button>
              )}
            </div>

            {!isParse && (
              <button
                type="button"
                onClick={onRefresh}
                title={tr('刷新并重新检测文件状态', 'Refresh & re-check local files')}
                aria-label={tr('刷新文件状态', 'Refresh file status')}
                className="flex h-8 w-8 items-center justify-center rounded-xl transition-colors hover:bg-[var(--bg-subtle-hover)]"
                style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)' }}
              >
                <RefreshCw className="h-3.5 w-3.5" />
              </button>
            )}

            {rows.length > 0 && (
              <button
                type="button"
                onClick={() => onClearAll(isParse)}
                title={tr('仅清空当前分类的记录数据（不删除本地文件）', 'Clear records in this tab (keeps local files)')}
                className="rounded-lg px-2 py-1 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
                style={{ color: 'var(--text-muted)' }}
              >
                {tr('清空记录', 'Clear Records')}
              </button>
            )}
          </div>
        </div>

        {/* Sub-Source Filter Strip (细粒度来源网站 / 网盘 / BT & TG 筛选) */}
        {subSources.length > 0 && (
          <div
            role="group"
            aria-label={tr('按来源细分筛选', 'Filter by source')}
            className="flex flex-wrap items-center gap-1.5 pt-0.5"
          >
            {subSources.map((src) => {
              const active = sourceFilter === src.key;
              const hasRecords = src.count > 0 || src.key === 'all';
              return (
                <button
                  key={src.key}
                  type="button"
                  aria-pressed={active}
                  onClick={() => onSourceFilterChange(src.key)}
                  className="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[0.75rem] font-medium transition-colors"
                  style={{
                    background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                    color: active ? 'var(--accent)' : hasRecords ? 'var(--text-primary)' : 'var(--text-muted)',
                    border: `1px solid ${active ? 'var(--accent)' : 'var(--border-subtle)'}`,
                    opacity: active || hasRecords ? 1 : 0.72,
                  }}
                >
                  <span className="whitespace-nowrap">{src.label}</span>
                  {src.count > 0 && (
                    <span
                      className="text-[0.6875rem] tabular-nums"
                      style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                    >
                      {src.count}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        )}

        {/* Multi-Select & Batch Action Bar */}
        {rows.length > 0 && (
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
                aria-label={allSelected ? tr('取消全选当前列表', 'Deselect all visible items') : tr('全选当前列表', 'Select all visible items')}
                className="h-3.5 w-3.5 cursor-pointer rounded accent-[var(--accent)]"
              />
              <span>{allSelected ? tr('取消全选', 'Deselect All') : tr('全选', 'Select All')}</span>
              <span className="text-[0.6875rem] tabular-nums" style={{ color: selectedCount > 0 ? 'var(--accent)' : 'var(--text-muted)' }}>
                {selectedCount > 0
                  ? tr(`已选 ${selectedCount} / ${rows.length}`, `${selectedCount} / ${rows.length} selected`)
                  : tr(`共 ${rows.length} 项`, `${rows.length} items`)}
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
                <button
                  type="button"
                  onClick={() => onBatchDelete(selectedRows, isParse, false)}
                  className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                  style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)', background: 'var(--bg-surface)' }}
                >
                  <FileX2 aria-hidden="true" className="h-3.5 w-3.5" />
                  <span>{tr(`删除记录 (${selectedCount})`, `Remove (${selectedCount})`)}</span>
                </button>
                {selectedHasFile && (
                  <button
                    type="button"
                    onClick={() => onBatchDelete(selectedRows, false, true)}
                    className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.75rem] font-medium transition-opacity hover:opacity-90"
                    style={{ color: 'var(--danger)', background: 'var(--danger-soft)' }}
                  >
                    <Trash2 aria-hidden="true" className="h-3.5 w-3.5" />
                    <span>{tr(`删除文件 (${selectedCount})`, `Delete Files (${selectedCount})`)}</span>
                  </button>
                )}
              </div>
            )}
          </div>
        )}
      </div>

      {/* Records List */}
      <div className="sift-scroll flex-1 px-6 pb-8">
        <div className="mx-auto w-full max-w-[1020px] space-y-2">
          {!loading && rows.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-24 text-center">
              <div
                className="mb-3 flex h-11 w-11 items-center justify-center rounded-2xl"
                style={{ background: 'var(--bg-subtle)' }}
              >
                <FolderArchive className="h-5 w-5" style={{ color: 'var(--text-muted)' }} />
              </div>
              <p className="text-[0.875rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
                {search || sourceFilter !== 'all'
                  ? tr('当前筛选条件下没有记录', 'No records match this filter')
                  : tr('资料库还是空的', 'Your library is empty')}
              </p>
              <p className="mt-1 text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                {sourceFilter !== 'all'
                  ? tr('可切换到其他来源或点击「全部」查看全部归档', 'Switch source or select "All" to browse all archived items.')
                  : tr('解析和下载完成的项目会自动按来源归档到这里', 'Parsed and downloaded items are archived here by source.')}
              </p>
            </div>
          ) : (
            <AnimatePresence mode="popLayout">
              {rows.map((row, idx) => {
                const editing = editingId === row.id;
                const isSelected = selectedIds.has(row.id);
                const ctype: ContentType = (row.contentType ||
                  row.content_type ||
                  (row.kind === 'pan' ? 'pan' : 'video')) as ContentType;
                const fileMissing = !isParse && Boolean(row.filepath) && row.exists === false;
                const canOpen = !isParse && Boolean(row.filepath) && row.exists !== false;

                return (
                  <motion.div
                    key={`${filter}-${sourceFilter}-${row.id}`}
                    layout
                    custom={idx}
                    variants={LIST_ITEM_VARIANTS}
                    initial="hidden"
                    animate="visible"
                    exit="exit"
                    className="sift-glass group flex flex-wrap items-center justify-between gap-3 rounded-2xl p-3 pr-3.5 transition-colors hover:border-[var(--border-strong)] sm:flex-nowrap"
                    style={
                      isSelected
                        ? { borderColor: 'var(--accent)', boxShadow: '0 0 0 1px var(--accent-soft)' }
                        : undefined
                    }
                  >
                    <input
                      type="checkbox"
                      checked={isSelected}
                      onClick={(e) => e.stopPropagation()}
                      onChange={(e) => toggleRowSelect(idx, row.id, Boolean((e.nativeEvent as MouseEvent).shiftKey))}
                      aria-label={tr(`选择 ${row.title}`, `Select ${row.title}`)}
                      className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--accent)]"
                    />
                    <MediaThumb
                      contentType={ctype}
                      platform={row.sourceLabel || row.platform}
                      thumbUrl={row.thumb}
                      thumbKey={row.thumbKey}
                      thumbData={row.thumbData}
                      pageUrl={row.url}
                      filepath={row.filepath}
                      rowId={row.id}
                      isParse={isParse}
                      badgeText={ctype === 'gallery' && row.count > 0 ? tr(`${row.count} 图`, `${row.count} imgs`) : ''}
                      sizeClass="h-[54px] w-[94px]"
                    />

                    <div className="min-w-0 flex-1">
                      {editing ? (
                        <form
                          onSubmit={(e) => {
                            e.preventDefault();
                            commitRename(row.id);
                          }}
                          className="flex items-center gap-1.5"
                        >
                          <input
                            type="text"
                            value={draftTitle}
                            onChange={(e) => setDraftTitle(e.target.value)}
                            autoFocus
                            className="h-7 flex-1 rounded-lg px-2 text-[0.8125rem] outline-none"
                            style={{
                              background: 'var(--bg-subtle)',
                              border: '1px solid var(--border-accent)',
                              color: 'var(--text-primary)',
                            }}
                          />
                          <button
                            type="submit"
                            className="flex h-7 w-7 items-center justify-center rounded-lg"
                            style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                          >
                            <Check className="h-3.5 w-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => setEditingId(null)}
                            className="flex h-7 w-7 items-center justify-center rounded-lg"
                            style={{ color: 'var(--text-muted)' }}
                          >
                            <X className="h-3.5 w-3.5" />
                          </button>
                        </form>
                      ) : (
                        <div className="flex min-w-0 flex-col gap-1">
                          <TitleTooltip
                            text={row.title}
                            className="truncate text-[0.875rem] font-medium"
                            style={{ color: 'var(--text-primary)' }}
                          />
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span
                              className="shrink-0 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                              style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-secondary)' }}
                            >
                              {tPlatform(row.sourceLabel || row.platform || '未知')}
                            </span>
                            <ContentTypeBadge type={ctype} />
                            {(row.quality || row.info) && (
                              <span
                                className="hidden shrink-0 rounded px-1.5 py-0.5 text-[0.6875rem] sm:inline"
                                style={{ background: 'var(--bg-subtle)', color: 'var(--text-muted)' }}
                              >
                                {row.quality || row.info}
                              </span>
                            )}
                            {!isParse && row.duplicates && row.duplicates.length > 0 && (
                              <span
                                title={row.duplicates
                                  .map(
                                    (d) =>
                                      `${tPlatform(d.sourceLabel || d.platform)} · ${d.title}${d.filepath ? ` (${d.filepath})` : ''}`,
                                  )
                                  .join('\n')}
                                className="inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                                style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                              >
                                <Copy aria-hidden="true" className="h-3 w-3" />
                                <span>
                                  {tr(
                                    `相同文件 · ${row.duplicates.map((d) => tPlatform(d.sourceLabel || d.platform)).slice(0, 2).join('/')}`,
                                    `Same file · ${row.duplicates.map((d) => tPlatform(d.sourceLabel || d.platform)).slice(0, 2).join('/')}`,
                                  )}
                                </span>
                              </span>
                            )}
                          </div>
                        </div>
                      )}

                      <div
                        className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[0.75rem] tabular-nums"
                        style={{ color: 'var(--text-muted)' }}
                      >
                        {row.uploader && <span className="max-w-[180px] truncate">{row.uploader}</span>}
                        {row.size > 0 && <span>{formatBytes(row.size)}</span>}
                        {row.count > 1 && <span>{tr(`${row.count} 项`, `${row.count} items`)}</span>}
                        <span>{formatRelativeTime(row.ts, lang)}</span>
                        {row.packageDir && !fileMissing && (
                          <span className="hidden max-w-[260px] truncate lg:inline" title={row.packageDir}>
                            {row.packageDir.split(/[\\/]/).pop()}
                          </span>
                        )}
                        {fileMissing && (
                          <span
                            className="rounded px-1.5 py-0.5 text-[0.6875rem] font-medium"
                            style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                          >
                            {tr('文件被移动', 'File moved')}
                          </span>
                        )}
                      </div>

                      {!isParse && row.subtitleMatches && row.subtitleMatches.length > 0 && (
                        <div className="mt-1.5 space-y-1">
                          {row.subtitleMatches.slice(0, 3).map((m, mi) => (
                            <div
                              key={`${row.id}-sub-${m.startMs}-${mi}`}
                              className="flex items-center gap-1.5 rounded-lg px-2 py-1 text-[0.71875rem]"
                              style={{ background: 'var(--bg-subtle)', color: 'var(--text-secondary)' }}
                            >
                              <Captions aria-hidden="true" className="h-3 w-3 shrink-0" style={{ color: 'var(--accent)' }} />
                              <span
                                className="shrink-0 rounded px-1 py-0.5 font-mono text-[0.65625rem] font-semibold tabular-nums"
                                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                              >
                                {m.timecode}
                              </span>
                              {m.lang && (
                                <span
                                  className="shrink-0 rounded px-1 py-0.5 text-[0.625rem]"
                                  style={{ background: 'var(--bg-subtle-hover)', color: 'var(--text-muted)' }}
                                >
                                  {m.lang}
                                </span>
                              )}
                              <span className="min-w-0 flex-1 truncate" title={m.text}>
                                {m.text}
                              </span>
                            </div>
                          ))}
                          {row.subtitleMatches.length > 3 && (
                            <p className="pl-1 text-[0.6875rem]" style={{ color: 'var(--text-muted)' }}>
                              {tr(`另有 ${row.subtitleMatches.length - 3} 处字幕命中`, `+${row.subtitleMatches.length - 3} more subtitle matches`)}
                            </p>
                          )}
                        </div>
                      )}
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
                      {isParse && <CopyLinkButton url={row.url} onCopyLink={onCopyLink} />}
                      {row.url && (
                        <button
                          type="button"
                          onClick={() => onReParse(row.url)}
                          title={tr('重新解析此链接', 'Re-parse link')}
                          aria-label={tr('重新解析此链接', 'Re-parse link')}
                          className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--accent)' }}
                        >
                          <RotateCcw className="h-4 w-4" />
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => {
                          setEditingId(row.id);
                          setDraftTitle(row.title);
                        }}
                        title={tr('重命名记录', 'Rename record')}
                        aria-label={tr('重命名记录', 'Rename record')}
                        className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                        style={{ color: 'var(--text-secondary)' }}
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>

                      <button
                        type="button"
                        onClick={() => onDelete(row, isParse, false)}
                        title={tr('仅删除软件记录，保留本地文件', 'Remove record only (keep local file)')}
                        className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                        style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)' }}
                      >
                        <FileX2 className="h-3.5 w-3.5" />
                        <span>{tr('删除记录', 'Remove')}</span>
                      </button>

                      {canOpen && (
                        <button
                          type="button"
                          onClick={() => onDelete(row, false, true)}
                          title={tr('同时删除磁盘上的文件/文件夹及软件记录', 'Delete both local file/folder and record')}
                          className="inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-[0.75rem] font-medium transition-colors hover:opacity-90"
                          style={{ color: 'var(--danger)', background: 'var(--danger-soft)' }}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          <span>{tr('删除文件', 'Delete File')}</span>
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
