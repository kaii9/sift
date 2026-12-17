import React, { useEffect, useRef, useState } from 'react';
import { AnimatePresence, motion } from 'framer-motion';
import {
  ArrowRight,
  Bookmark,
  Captions,
  Check,
  ChevronDown,
  ChevronRight,
  Clipboard,
  Download,
  ExternalLink,
  FileArchive,
  FileText,
  FileX2,
  Folder,
  FolderOpen,
  Headphones,
  Image as ImageIcon,
  Layers,
  Loader2,
  MessageSquareText,
  Monitor,
  Radar,
  RefreshCw,
  RotateCcw,
  Scissors,
  Trash2,
  X,
} from 'lucide-react';
import type { AppSettings, ContentType, HistoryRow, MediaTask, ParsedVideo } from '../types';
import { LIST_ITEM_VARIANTS, SPRING_SMOOTH, SPRING_SNAPPY } from '../lib/motion';
import {
  classifyPreviewLinks,
  countTextLinks,
  formatBytes,
  formatDuration,
  formatEta,
  formatRelativeTime,
  formatSpeed,
  shortLinkName,
} from '../lib/format';
import { useI18n } from '../lib/i18n';
import { pickDirectory, pickFile } from '../lib/ipc';
import { formatShortDir, type RecentTaskSummary } from '../lib/tasks';
import { CopyLinkButton } from './CopyLinkButton';
import { ContentTypeBadge, MediaThumb } from './MediaThumb';
import { audioPresets, videoPresets, formatLabel, ResultActions, ResultCheckbox, type ResultSelection } from './ResultSelection';
import { TitleTooltip } from './TitleTooltip';
import type { LibraryFilter } from './LibraryView';

export interface PendingParse {
  id: string;
  url: string;
  status: string;
}

export interface FailedParse {
  id: string;
  url: string;
  message: string;
  needsLogin: boolean;
  looksOutdated: boolean;
  sniffable: boolean;
}

export interface ClipboardHint {
  text: string;
  label: string;
}

interface CaptureViewProps {
  input: string;
  onInputChange: (val: string) => void;
  onSubmit: (rawText?: string) => void;
  batchSummary?: React.ReactNode;
  parsing: boolean;
  pending: PendingParse[];
  videos: ParsedVideo[];
  mediaTasks: MediaTask[];
  errors: FailedParse[];
  recentTasks: RecentTaskSummary[];
  recentDownloads: HistoryRow[];
  recentParses: HistoryRow[];
  fileManagerName: string;
  onViewAllTransfers: () => void;
  onViewLibrary: (filter: LibraryFilter) => void;
  onSelectRecentTask: (taskId: string) => void;
  onOpenPath: (path: string) => void;
  onRevealPath: (path: string) => void;
  onCopyLink: (url: string) => void;
  onReParseHistory: (url: string) => void;
  onDeleteHistory: (id: number, isParse: boolean, deleteFile?: boolean, row?: HistoryRow) => void;
  settings: AppSettings;
  onUpdateSettings: (patch: Partial<AppSettings>) => void;
  clipboardHint: ClipboardHint | null;
  onUseClipboardHint: () => void;
  onDismissClipboardHint: () => void;
  biliLoggedIn: boolean;
  onOpenBiliFavs: () => void;
  onOpenTorrentFile: (path: string) => void;
  onImportTextFile: () => void;
  onDownloadVideo: (video: ParsedVideo, optionIndex: number) => Promise<void>;
  selection: ResultSelection;
  onDownloadCover: (video: ParsedVideo) => void;
  onOpenClip: (video: ParsedVideo, optionIndex: number) => void;
  onOpenComments: (video: ParsedVideo) => void;
  onOpenCollection: (collectionId: string) => void;
  onRemoveVideo: (videoId: string) => void;
  onClearAll: () => void;
  onRetryError: (url: string, errId: string) => void;
  onDismissError: (errId: string) => void;
  onOpenSniff: (url: string) => void;
  onDownloadDirect: (url: string) => void;
  onOpenLoginForUrl: (url: string) => void;
  onCheckCoreUpdate: () => void;
}

const PRESET_OPTIONS = [...videoPresets, ...audioPresets];

function platformDotColor(platform: string): string {
  const p = (platform || '').toLowerCase();
  if (p.includes('b站') || p.includes('bilibili')) return '#FB7299';
  if (p.includes('youtube')) return '#FF4B4B';
  if (p.includes('小红书') || p.includes('xhs')) return '#FF2442';
  if (p.includes('抖音') || p.includes('tiktok')) return '#00C2CB';
  if (p === 'x' || p.includes('twitter')) return '#1D9BF0';
  if (p.includes('快手')) return '#FF4906';
  if (p.includes('微博')) return '#E6162D';
  if (p.includes('instagram')) return '#E4405F';
  if (p.includes('reddit')) return '#FF4500';
  if (p.includes('vimeo')) return '#1AB7EA';
  if (p.includes('twitch')) return '#9146FF';
  if (p.includes('facebook')) return '#1877F2';
  return 'var(--accent)';
}

export const CaptureView: React.FC<CaptureViewProps> = ({
  input,
  onInputChange,
  onSubmit,
  batchSummary,
  parsing,
  pending,
  videos,
  mediaTasks,
  errors,
  recentTasks,
  recentDownloads,
  recentParses,
  fileManagerName,
  onViewAllTransfers,
  onViewLibrary,
  onSelectRecentTask,
  onOpenPath,
  onRevealPath,
  onCopyLink,
  onReParseHistory,
  onDeleteHistory,
  settings,
  onUpdateSettings,
  clipboardHint,
  onUseClipboardHint,
  onDismissClipboardHint,
  biliLoggedIn,
  onOpenBiliFavs,
  onOpenTorrentFile,
  onImportTextFile,
  onDownloadVideo,
  selection,
  onDownloadCover,
  onOpenClip,
  onOpenComments,
  onOpenCollection,
  onRemoveVideo,
  onClearAll,
  onRetryError,
  onDismissError,
  onOpenSniff,
  onDownloadDirect,
  onOpenLoginForUrl,
  onCheckCoreUpdate,
}) => {
  const { lang, tr, tPlatform, tStage, tFileManager } = useI18n();
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const lastAutoSubmitRef = useRef<{ text: string; ts: number }>({ text: '', ts: 0 });
  const [emptyHint, setEmptyHint] = useState('');
  const [homeTab, setHomeTab] = useState<'recent' | 'parses' | 'downloads'>('recent');
  const [justAdded, setJustAdded] = useState<Record<string, boolean>>({});
  const [downloadingIds, setDownloadingIds] = useState<Record<string, boolean>>({});

  const hasContent = videos.length > 0 || pending.length > 0 || errors.length > 0;
  const linkPreview = classifyPreviewLinks(input);
  const detectedLinkCount = linkPreview.total;
  const directPreviewNames = linkPreview.directUrls.slice(0, 2).map(shortLinkName);
  const directExtraCount = Math.max(0, linkPreview.directUrls.length - directPreviewNames.length);
  const parsePreviewCount = linkPreview.parseUrls.length + linkPreview.shareUrls.length;
  const fmName = tFileManager(fileManagerName);
  // Legacy 'pick' and 'best' both defaulted to the first format.
  const preset = PRESET_OPTIONS.find(opt => opt.value === settings.preset) ?? PRESET_OPTIONS[0];
  const PresetIcon = audioPresets.includes(preset) ? Headphones : Monitor;

  // Focus textarea on Cmd/Ctrl+L
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'l') {
        e.preventDefault();
        textareaRef.current?.focus();
        textareaRef.current?.select();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const triggerSubmit = (overrideText?: string) => {
    const raw = (overrideText ?? input).trim();
    if (!raw) {
      setEmptyHint(tr('请先粘贴链接', 'Please paste one or more links'));
      textareaRef.current?.focus();
      return;
    }
    setEmptyHint('');
    onSubmit(overrideText);
  };

  const handleDownloadClick = async (video: ParsedVideo) => {
    const idx = selection.option(video);
    setDownloadingIds((m) => ({ ...m, [video.videoId]: true }));
    try {
      await onDownloadVideo(video, idx);
      setJustAdded((m) => ({ ...m, [video.videoId]: true }));
      window.setTimeout(() => {
        setJustAdded((m) => ({ ...m, [video.videoId]: false }));
      }, 1800);
    } finally {
      setDownloadingIds((m) => ({ ...m, [video.videoId]: false }));
    }
  };

  const handlePickDirectory = async () => {
    const dir = await pickDirectory(settings.download_dir);
    if (dir) {
      onUpdateSettings({ download_dir: dir });
    }
  };

  const handlePickTorrent = async () => {
    const path = await pickFile(tr('选择 BT 种子文件', 'Select Torrent File'), [{ name: 'Torrent', extensions: ['torrent'] }]);
    if (path) onOpenTorrentFile(path);
  };

  const firstHttpUrl = input
    .split(/\s+/)
    .map((s) => s.trim())
    .find((s) => /^https?:\/\//i.test(s));

  return (
    <div className="flex h-full flex-col">
      <div className="sift-scroll flex-1 pb-10">
        <div className="qc-column">
          {/* Qingchuan Editorial Serif Title */}
          <h1 className="qc-title">{tr('今天想保存什么？', 'What would you like to save?')}</h1>

          {/* Compose Card */}
          <form
            onSubmit={(e) => {
              e.preventDefault();
              triggerSubmit();
            }}
            className="qc-compose relative"
          >
            {/* Subtle top animated parse light beam */}
            <AnimatePresence>
              {parsing && (
                <motion.div
                  initial={{ opacity: 0 }}
                  animate={{ opacity: 1 }}
                  exit={{ opacity: 0 }}
                  className="pointer-events-none absolute inset-x-4 top-0 h-[2px] overflow-hidden rounded-full"
                >
                  <div
                    className="sift-progress-sheen h-full w-full"
                    style={{ background: 'var(--accent)' }}
                  />
                </motion.div>
              )}
            </AnimatePresence>

            <div className="flex items-start gap-2">
              <textarea
                ref={textareaRef}
                value={input}
                aria-label={tr('输入链接', 'Enter links')}
                aria-invalid={emptyHint ? 'true' : undefined}
                aria-describedby={emptyHint ? 'qc-compose-error' : undefined}
                onChange={(e) => {
                  onInputChange(e.target.value);
                  if (emptyHint && e.target.value.trim()) setEmptyHint('');
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    triggerSubmit();
                  }
                }}
                onPaste={(e) => {
                  const text = e.clipboardData.getData('text');
                  if (
                    text &&
                    settings.auto_parse_clipboard &&
                    !input.trim() &&
                    countTextLinks(text) > 0
                  ) {
                    const now = Date.now();
                    if (
                      lastAutoSubmitRef.current.text === text &&
                      now - lastAutoSubmitRef.current.ts < 800
                    ) {
                      return;
                    }
                    lastAutoSubmitRef.current = { text, ts: now };
                    e.preventDefault();
                    setEmptyHint('');
                    onInputChange(text);
                    window.setTimeout(() => onSubmit(text), 30);
                  }
                }}
                placeholder={tr(
                  '粘贴视频、图文、网盘、磁力或文件直链，支持批量粘贴或直接混入整段文本…',
                  'Paste video, post, cloud drive, magnet or direct links — batch paste or mixed text supported…',
                )}
                rows={2}
                className="sift-scroll min-w-0 flex-1"
                autoFocus
              />

              {input && (
                <button
                  type="button"
                  onClick={() => {
                    onInputChange('');
                    setEmptyHint('');
                    textareaRef.current?.focus();
                  }}
                  aria-label={tr('清空输入', 'Clear input')}
                  title={tr('清空输入', 'Clear input')}
                  className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  <X aria-hidden="true" className="h-3.5 w-3.5" />
                </button>
              )}
            </div>

            {/* Bottom Controls Row: Pill toggles + Primary Parse CTA */}
            <div className="mt-1 flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  aria-pressed={Boolean(settings.save_cover)}
                  onClick={() => onUpdateSettings({ save_cover: !settings.save_cover })}
                  className="qc-option"
                >
                  <ImageIcon aria-hidden="true" className="h-[15px] w-[15px]" />
                  <span>{tr('封面', 'Cover')}</span>
                </button>
                <button
                  type="button"
                  aria-pressed={Boolean(settings.save_subs)}
                  onClick={() => onUpdateSettings({ save_subs: !settings.save_subs })}
                  className="qc-option"
                >
                  <Captions aria-hidden="true" className="h-[15px] w-[15px]" />
                  <span>{tr('字幕', 'Subtitles')}</span>
                </button>
                <button
                  type="button"
                  aria-pressed={Boolean(settings.save_danmaku)}
                  onClick={() => onUpdateSettings({ save_danmaku: !settings.save_danmaku })}
                  className="qc-option"
                >
                  <MessageSquareText aria-hidden="true" className="h-[15px] w-[15px]" />
                  <span>{tr('弹幕', 'Danmaku')}</span>
                </button>
              </div>

              <div className="ml-auto flex items-center gap-2">
                {detectedLinkCount >= 2 && (
                  <span
                    className="rounded-full px-2.5 py-0.5 text-[0.71875rem] font-medium tabular-nums"
                    style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                  >
                    {tr(`已识别 ${detectedLinkCount} 条链接`, `${detectedLinkCount} links`)}
                  </span>
                )}
                <button type="submit" className="qc-primary">
                  <span>{detectedLinkCount >= 2 ? tr('批量解析', 'Parse All') : tr('解析', 'Parse')}</span>
                  {parsing ? (
                    <Loader2 aria-hidden="true" className="h-[15px] w-[15px] animate-spin" />
                  ) : (
                    <ArrowRight aria-hidden="true" className="h-[15px] w-[15px]" />
                  )}
                </button>
              </div>
            </div>

            {linkPreview.directUrls.length > 0 && (
              <div
                role="status"
                aria-live="polite"
                title={linkPreview.directUrls.join('\n')}
                className="mt-2 flex items-center gap-2 rounded-xl px-3 py-1.5 text-[0.75rem]"
                style={{
                  background: 'var(--bg-subtle)',
                  color: 'var(--text-secondary)',
                  border: '1px solid var(--border-subtle)',
                }}
              >
                <Download aria-hidden="true" className="h-3.5 w-3.5 shrink-0" style={{ color: 'var(--accent)' }} />
                <span className="min-w-0 flex-1 truncate">
                  {parsePreviewCount > 0
                    ? tr(
                        `其中 ${linkPreview.directUrls.length} 条直链将直接加入下载队列（其余 ${parsePreviewCount} 条将先解析）：${directPreviewNames.join('、')}${directExtraCount > 0 ? ` 等 ${linkPreview.directUrls.length} 项` : ''}`,
                        `${linkPreview.directUrls.length} direct link(s) will queue immediately (${parsePreviewCount} other will parse first): ${directPreviewNames.join(', ')}${directExtraCount > 0 ? ` (+${directExtraCount} more)` : ''}`,
                      )
                    : tr(
                        `${linkPreview.directUrls.length} 条直链提交后将直接加入下载队列：${directPreviewNames.join('、')}${directExtraCount > 0 ? ` 等 ${linkPreview.directUrls.length} 项` : ''}`,
                        `${linkPreview.directUrls.length} direct link(s) will queue immediately on submit: ${directPreviewNames.join(', ')}${directExtraCount > 0 ? ` (+${directExtraCount} more)` : ''}`,
                      )}
                </span>
              </div>
            )}

            {emptyHint && (
              <p
                id="qc-compose-error"
                role="alert"
                className="mt-2 text-[0.75rem] font-medium"
                style={{ color: 'var(--danger)' }}
              >
                {emptyHint}
              </p>
            )}
          </form>

          {/* Directory & Quality Preset Row (matches home-*.png ~34px row) */}
          <div
            className="flex min-h-[34px] flex-wrap items-center justify-between gap-2 pt-2 text-[0.75rem]"
            style={{ color: 'var(--text-secondary)' }}
          >
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={handlePickDirectory}
                title={settings.download_dir || tr('选择保存目录', 'Choose download folder')}
                className="inline-flex max-w-[240px] items-center gap-1.5 rounded-md px-1.5 py-1 transition-colors hover:bg-[var(--bg-subtle)]"
                style={{ color: 'var(--text-secondary)' }}
              >
                <Folder aria-hidden="true" className="h-[14px] w-[14px] shrink-0" />
                <span className="truncate">{formatShortDir(settings.download_dir, lang)}</span>
                <ChevronDown aria-hidden="true" className="h-[13px] w-[13px] shrink-0 opacity-75" />
              </button>

              <button
                type="button"
                onClick={onImportTextFile}
                title={tr('从 .txt / .md / .csv 等文本文件批量读取链接', 'Batch import links from .txt / .md / .csv files')}
                className="inline-flex items-center gap-1 rounded-md px-1.5 py-1 transition-colors hover:bg-[var(--bg-subtle)]"
                style={{ color: 'var(--text-secondary)' }}
              >
                <FileText aria-hidden="true" className="h-[13px] w-[13px]" />
                <span>{tr('导入文本', 'Import')}</span>
              </button>

              <button
                type="button"
                onClick={handlePickTorrent}
                className="inline-flex items-center gap-1 rounded-md px-1.5 py-1 transition-colors hover:bg-[var(--bg-subtle)]"
                style={{ color: 'var(--text-secondary)' }}
              >
                <FileArchive aria-hidden="true" className="h-[13px] w-[13px]" />
                <span>{tr('种子', 'Torrent')}</span>
              </button>

              {biliLoggedIn && (
                <button
                  type="button"
                  onClick={onOpenBiliFavs}
                  className="inline-flex items-center gap-1 rounded-md px-1.5 py-1 transition-colors hover:bg-[var(--bg-subtle)]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  <Bookmark aria-hidden="true" className="h-[13px] w-[13px]" />
                  <span>{tr('B站收藏', 'Bilibili Favs')}</span>
                </button>
              )}

              {firstHttpUrl && (
                <button
                  type="button"
                  onClick={() => onOpenSniff(firstHttpUrl)}
                  className="inline-flex items-center gap-1 rounded-md px-1.5 py-1 transition-colors hover:bg-[var(--bg-subtle)]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  <Radar aria-hidden="true" className="h-[13px] w-[13px]" />
                  <span>{tr('嗅探网页', 'Sniff Page')}</span>
                </button>
              )}
            </div>

            <div className="flex shrink-0 items-center gap-1.5">
              {hasContent && (
                <button
                  type="button"
                  onClick={onClearAll}
                  className="rounded-md px-2 py-1 transition-colors hover:bg-[var(--bg-subtle)]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  {tr('清空结果', 'Clear')}
                </button>
              )}

              <label
                className="quality-preset"
                title={tr('仅影响未手动选择的结果。优先不超过目标的画质。音轨不匹配时优先最佳原轨，没有独立音轨则使用首项。', 'Manual choices take priority. Prefers video up to the target. Falls back to the best source audio, then the first available format.')}
              >
                <PresetIcon aria-hidden="true" size={14} />
                <span>{tr('默认格式', 'Default format')}</span>
                <strong aria-hidden="true">{tr(preset.zh, preset.en)}</strong>
                <select
                  aria-label={tr('默认下载格式', 'Default download format')}
                  value={preset.value}
                  onChange={(e) => onUpdateSettings({ preset: e.target.value })}
                >
                  <optgroup label={tr('视频', 'Video')}>
                    {videoPresets.map(opt => <option key={opt.value} value={opt.value}>{tr(opt.zh, opt.en)}</option>)}
                  </optgroup>
                  <optgroup label={tr('仅音频', 'Audio only')}>
                    {audioPresets.map(opt => <option key={opt.value} value={opt.value}>{tr(opt.zh, opt.en)}</option>)}
                  </optgroup>
                </select>
                <ChevronDown aria-hidden="true" size={13} />
              </label>
            </div>
          </div>

          {/* Smart Floating Clipboard Pill */}
          <AnimatePresence>
            {clipboardHint && (
              <motion.div
                initial={{ opacity: 0, y: -6, scale: 0.97 }}
                animate={{ opacity: 1, y: 0, scale: 1 }}
                exit={{ opacity: 0, y: -6, scale: 0.97 }}
                transition={SPRING_SNAPPY}
                className="mt-3 flex items-center justify-center"
              >
                <div className="sift-popover inline-flex max-w-full items-center gap-2.5 rounded-full py-1.5 pr-2 pl-3.5 text-[0.75rem]">
                  <Clipboard aria-hidden="true" className="h-3.5 w-3.5 shrink-0" style={{ color: 'var(--accent)' }} />
                  <span className="truncate" style={{ color: 'var(--text-secondary)' }}>
                    {tr('剪贴板检测到 ', 'Clipboard: ')}
                    <strong style={{ color: 'var(--text-primary)' }}>{clipboardHint.label}</strong>
                  </span>
                  <button
                    type="button"
                    onClick={onUseClipboardHint}
                    className="rounded-full px-2.5 py-0.5 text-[0.71875rem] font-semibold transition-opacity hover:opacity-90"
                    style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                  >
                    {tr('立即解析', 'Parse Now')}
                  </button>
                  <button
                    type="button"
                    onClick={onDismissClipboardHint}
                    aria-label={tr('忽略剪贴板提示', 'Dismiss clipboard hint')}
                    className="rounded-full p-1 transition-colors hover:bg-[var(--bg-subtle-hover)]"
                    style={{ color: 'var(--text-secondary)' }}
                  >
                    <X aria-hidden="true" className="h-3 w-3" />
                  </button>
                </div>
              </motion.div>
            )}
          </AnimatePresence>

          {batchSummary}

          {/* Lower Stage: Parse Results take precedence; otherwise show Recent Tasks */}
          {hasContent ? (
            <section aria-label={tr('解析结果', 'Parsed results')} className="mt-7 space-y-2.5">
              {/* Batch Download Action Bar when 2+ parsed items are ready */}
              {videos.length >= 2 && (
                <div className="flex flex-wrap items-center justify-between gap-2 px-1 pb-0.5">
                  <span className="text-[0.8125rem] font-medium tabular-nums" style={{ color: 'var(--text-secondary)' }}>
                    {tr(`已解析 ${videos.length} 项内容`, `${videos.length} items parsed`)}
                  </span>
                  <ResultActions selection={selection} />
                </div>
              )}

              {/* Pending Shimmer Cards */}
              <AnimatePresence mode="popLayout">
                {pending.map((item) => (
                  <motion.div
                    key={item.id}
                    layout
                    initial={{ opacity: 0, y: 8 }}
                    animate={{ opacity: 1, y: 0 }}
                    exit={{ opacity: 0, scale: 0.97 }}
                    transition={SPRING_SMOOTH}
                    className="sift-glass flex items-center gap-3.5 rounded-2xl px-4 py-3.5"
                  >
                    <div
                      className="flex h-[45px] w-[78px] shrink-0 items-center justify-center rounded-[7px]"
                      style={{ background: 'var(--accent-soft)' }}
                    >
                      <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" style={{ color: 'var(--accent)' }} />
                    </div>
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[0.875rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                        {item.status ? tStage(item.status) : tr('正在解析链接元数据…', 'Fetching link metadata…')}
                      </p>
                      <p className="mt-0.5 truncate text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                        {item.url}
                      </p>
                    </div>
                  </motion.div>
                ))}
              </AnimatePresence>

              {/* Contextual Parse Errors */}
              <AnimatePresence mode="popLayout">
                {errors.map((err) => (
                  <motion.div
                    key={err.id}
                    layout
                    initial={{ opacity: 0, y: 8 }}
                    animate={{ opacity: 1, y: 0 }}
                    exit={{ opacity: 0, scale: 0.96 }}
                    transition={SPRING_SMOOTH}
                    role="alert"
                    className="sift-glass flex items-center justify-between gap-3 rounded-2xl px-4 py-3"
                    style={{ borderColor: 'color-mix(in srgb, var(--danger) 40%, var(--border-subtle))' }}
                  >
                    <div className="min-w-0 flex-1">
                      <p className="text-[0.8125rem] font-medium" style={{ color: 'var(--danger)' }}>
                        {err.message}
                      </p>
                      <p className="mt-0.5 truncate text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                        {err.url}
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {err.needsLogin && (
                        <button
                          type="button"
                          onClick={() => onOpenLoginForUrl(err.url)}
                          className="rounded-lg px-2.5 py-1 text-[0.75rem] font-medium"
                          style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                        >
                          {tr('去登录', 'Sign In')}
                        </button>
                      )}
                      {err.sniffable && (
                        <button
                          type="button"
                          onClick={() => onOpenSniff(err.url)}
                          className="flex items-center gap-1 rounded-lg px-2.5 py-1 text-[0.75rem] font-medium"
                          style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                        >
                          <Radar aria-hidden="true" className="h-3 w-3" />
                          {tr('网页嗅探', 'Sniff')}
                        </button>
                      )}
                      {/^https?:\/\//i.test(err.url) && (
                        <button
                          type="button"
                          onClick={() => {
                            onDismissError(err.id);
                            onDownloadDirect(err.url);
                          }}
                          className="flex items-center gap-1 rounded-lg px-2.5 py-1 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                          style={{ color: 'var(--text-secondary)', border: '1px solid var(--border-subtle)' }}
                        >
                          <Download aria-hidden="true" className="h-3 w-3" />
                          {tr('按直链下载', 'Direct DL')}
                        </button>
                      )}
                      {err.looksOutdated && (
                        <button
                          type="button"
                          onClick={onCheckCoreUpdate}
                          className="rounded-lg px-2.5 py-1 text-[0.75rem] font-medium"
                          style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                        >
                          {tr('检查新版', 'Check Update')}
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => onRetryError(err.url, err.id)}
                        title={tr('重试', 'Retry')}
                        aria-label={tr('重试解析', 'Retry parse')}
                        className="flex h-7 w-7 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                        style={{ color: 'var(--text-secondary)' }}
                      >
                        <RefreshCw aria-hidden="true" className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => onDismissError(err.id)}
                        title={tr('移除', 'Dismiss')}
                        aria-label={tr('移除错误', 'Dismiss error')}
                        className="flex h-7 w-7 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                        style={{ color: 'var(--text-secondary)' }}
                      >
                        <X aria-hidden="true" className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </motion.div>
                ))}
              </AnimatePresence>

              {/* Parsed Media Cards — 3-row spacious layout with full unobstructed title */}
              <AnimatePresence mode="popLayout">
                {videos.map((video, idx) => {
                  const chosen = selection.option(video);
                  const added = justAdded[video.videoId];
                  const busy = downloadingIds[video.videoId];
                  const alreadyExists = video.downloaded.some((d) => d.exists);
                  const linkedTask = mediaTasks.find(
                    (t) =>
                      t.url === video.url ||
                      (video.webpageUrl && t.url === video.webpageUrl),
                  );
                  const taskActive =
                    linkedTask && (linkedTask.status === 'running' || linkedTask.status === 'merging' || linkedTask.status === 'queued');
                  const taskPct = linkedTask ? Math.min(100, Math.max(0, Math.round(linkedTask.progress * 100))) : 0;
                  const taskIndeterminate =
                    Boolean(linkedTask) &&
                    ((linkedTask!.status === 'running' && taskPct === 0 && linkedTask!.downloaded === 0) ||
                      linkedTask!.status === 'merging');
                  const taskDone = linkedTask && (linkedTask.status === 'done' || linkedTask.status === 'exists');
                  const taskFailed = linkedTask && linkedTask.status === 'failed';
                  const topVideoOpt = video.options.find((o) => o.kind === 'video') || video.options[0];
                  const summaryParts = [
                    video.uploader,
                    !video.isGallery && video.duration > 0 ? formatDuration(video.duration) : '',
                    !video.isGallery && topVideoOpt?.tag ? tr(`最高 ${topVideoOpt.tag}`, `Up to ${topVideoOpt.tag}`) : '',
                    video.isGallery && video.gallerySummary ? video.gallerySummary : '',
                  ].filter(Boolean);

                  return (
                    <motion.article
                      key={video.videoId}
                      layout
                      custom={idx}
                      variants={LIST_ITEM_VARIANTS}
                      initial="hidden"
                      animate="visible"
                      exit="exit"
                      className="sift-glass group relative flex flex-col gap-3 rounded-2xl p-3.5"
                    >
                      <div className="flex flex-col gap-3.5 sm:flex-row sm:items-stretch">
                        {videos.length >= 2 && <ResultCheckbox selection={selection} video={video} />}
                        <MediaThumb
                          contentType={video.isGallery ? 'gallery' : 'video'}
                          platform={video.platform}
                          thumbUrl={video.thumbnail}
                          thumbKey={video.thumbKey}
                          thumbData={video.thumbData}
                          pageUrl={video.webpageUrl}
                          badgeText={
                            video.isGallery
                              ? tr(`${video.galleryCount} 图`, `${video.galleryCount} imgs`)
                              : video.duration > 0
                                ? formatDuration(video.duration)
                                : ''
                          }
                          sizeClass="h-[104px] w-[184px] rounded-xl"
                        />

                        <div className="flex min-w-0 flex-1 flex-col justify-between gap-2">
                          {/* Row 1: Full-width prominent title with floating hover full-title popover */}
                          <TitleTooltip
                            as="h3"
                            text={video.title}
                            className="truncate text-[0.9375rem] leading-snug font-semibold"
                            style={{ color: 'var(--text-primary)' }}
                          />

                          {/* Row 2: Platform badge, feature pills & summary line */}
                          <div className="flex flex-wrap items-center gap-1.5 text-[0.75rem]">
                            <span
                              className="inline-flex shrink-0 items-center gap-1.5 rounded-full px-2.5 py-0.5 text-[0.71875rem] font-medium"
                              style={{
                                background: 'var(--bg-subtle-hover)',
                                color: 'var(--text-primary)',
                              }}
                            >
                              <span
                                aria-hidden="true"
                                className="h-1.5 w-1.5 rounded-full"
                                style={{ background: platformDotColor(video.platform) }}
                              />
                              {tPlatform(video.platform)}
                            </span>

                            <ContentTypeBadge type={video.isGallery ? 'gallery' : 'video'} />

                            {video.isGallery && (
                              <span
                                className="shrink-0 rounded-md px-2 py-0.5 text-[0.71875rem] font-medium"
                                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                              >
                                {tr('Markdown + 截图', 'Markdown + Screenshot')}
                              </span>
                            )}

                            {video.hasDanmaku && (
                              <span
                                className="shrink-0 rounded-md px-2 py-0.5 text-[0.71875rem] font-medium"
                                style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                              >
                                {tr('弹幕', 'Danmaku')}
                              </span>
                            )}

                            {video.hasSubs && (
                              <span
                                className="shrink-0 rounded-md px-2 py-0.5 text-[0.71875rem] font-medium"
                                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                              >
                                {tr(`字幕 ${video.subCount}`, `Subs ${video.subCount}`)}
                              </span>
                            )}

                            {video.collection?.collectionId && (
                              <button
                                type="button"
                                onClick={() => onOpenCollection(video.collection!.collectionId!)}
                                title={tr(
                                  `展开合集（${video.collection.summary || video.collection.kind}）`,
                                  `Open collection (${video.collection.summary || video.collection.kind})`,
                                )}
                                className="inline-flex shrink-0 items-center gap-1 rounded-full px-2.5 py-0.5 text-[0.71875rem] font-medium transition-colors hover:bg-[var(--accent-soft)]"
                                style={{
                                  border: '1px solid var(--border-subtle)',
                                  color: 'var(--text-primary)',
                                }}
                              >
                                <Layers aria-hidden="true" className="h-3 w-3" style={{ color: 'var(--accent)' }} />
                                <span>
                                  {video.collection.summary
                                    ? `${video.collection.summary} · ${tr('选集', 'Pick')}`
                                    : tr('合集 · 选集', 'Collection')}
                                </span>
                              </button>
                            )}

                            {(taskDone || alreadyExists) && (
                              <span
                                className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-0.5 text-[0.71875rem] font-medium"
                                style={{ background: 'var(--success-soft)', color: 'var(--success)' }}
                                title={
                                  taskDone && linkedTask?.quality
                                    ? tr(`已下载：${linkedTask.quality}（可继续切换画质再次下载）`, `Downloaded: ${linkedTask.quality} (you can still download another format)`)
                                    : tr('本地已下载过该视频，仍可切换画质再次下载', 'Already saved locally; you can still download another format')
                                }
                              >
                                <Check aria-hidden="true" className="h-3 w-3" />
                                <span>
                                  {taskDone
                                    ? linkedTask?.quality && linkedTask.quality.length <= 18
                                      ? tr(`已下载 · ${linkedTask.quality}`, `Saved · ${linkedTask.quality}`)
                                      : tr('已下载', 'Downloaded')
                                    : tr('本地已存在', 'Already saved')}
                                </span>
                              </span>
                            )}

                            {video.locked && (
                              <span
                                className="shrink-0 rounded-md px-2 py-0.5 text-[0.71875rem] font-medium"
                                style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                              >
                                {tr('需大会员解锁更高画质', 'VIP required for higher quality')}
                              </span>
                            )}

                            {summaryParts.length > 0 && (
                              <span
                                className="min-w-0 truncate tabular-nums"
                                style={{ color: 'var(--text-secondary)' }}
                                title={summaryParts.join(' · ')}
                              >
                                {summaryParts.join(' · ')}
                              </span>
                            )}
                          </div>

                          {/* Row 3: Wide quality selector + tool buttons + Download CTA */}
                          <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5 sm:flex-nowrap">
                            {video.options.length > 0 ? (
                              <select
                                aria-label={tr('选择清晰度', 'Select quality')}
                                value={chosen}
                                onChange={(e) => selection.choose(video.videoId, Number(e.target.value))}
                                className="result-format h-9 min-w-0 max-w-[420px] flex-1 cursor-pointer truncate rounded-xl px-3 text-[0.8125rem] transition-colors"
                              >
                                {video.options.map((opt) => (
                                  <option
                                    key={opt.index}
                                    value={opt.index}
                                    style={{
                                      background: 'var(--bg-surface-solid)',
                                      color: 'var(--text-primary)',
                                    }}
                                  >
                                    {formatLabel(opt, lang)}
                                  </option>
                                ))}
                              </select>
                            ) : (
                              <div className="flex-1" />
                            )}

                            <div className="result-tools flex shrink-0 items-center gap-1">
                              {!video.isGallery && video.duration > 0 && (
                                <button
                                  type="button"
                                  onClick={() => onOpenClip(video, chosen)}
                                  title={tr('截取视频片段', 'Clip segment')}
                                  aria-label={tr('截取视频片段', 'Clip segment')}
                                  className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  <Scissors aria-hidden="true" className="h-4 w-4" />
                                </button>
                              )}
                              {video.thumbnail && (
                                <button
                                  type="button"
                                  onClick={() => onDownloadCover(video)}
                                  title={tr('单独保存封面', 'Save cover image')}
                                  aria-label={tr('单独保存封面', 'Save cover image')}
                                  className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  <ImageIcon aria-hidden="true" className="h-4 w-4" />
                                </button>
                              )}
                              {video.commentSupported && (
                                <button
                                  type="button"
                                  onClick={() => onOpenComments(video)}
                                  title={tr('导出评论区', 'Export comments')}
                                  aria-label={tr('导出评论区', 'Export comments')}
                                  className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  <MessageSquareText aria-hidden="true" className="h-4 w-4" />
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() => onRemoveVideo(video.videoId)}
                                title={tr('移除', 'Remove')}
                                aria-label={tr('移除解析结果', 'Remove item')}
                                className="flex h-8 w-8 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <Trash2 aria-hidden="true" className="h-4 w-4" />
                              </button>

                              <button
                                type="button"
                                disabled={busy || selection.busy || video.options.length === 0}
                                onClick={() => handleDownloadClick(video)}
                                className="ml-1 inline-flex h-9 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-xl px-4 text-[0.8125rem] font-semibold tabular-nums transition-colors disabled:opacity-50"
                                style={{
                                  background: added ? 'var(--success)' : 'var(--accent)',
                                  color: 'var(--on-accent)',
                                }}
                              >
                                {busy || taskActive ? (
                                  <Loader2 aria-hidden="true" className="h-3.5 w-3.5 animate-spin" />
                                ) : added ? (
                                  <Check aria-hidden="true" className="h-3.5 w-3.5" />
                                ) : (
                                  <Download aria-hidden="true" className="h-3.5 w-3.5" />
                                )}
                                <span>
                                  {taskActive
                                    ? linkedTask?.status === 'merging'
                                      ? tr('处理中', 'Merging')
                                      : taskPct > 0
                                        ? `${taskPct}%`
                                        : tr('下载中', 'Saving')
                                    : added
                                      ? tr('已加入', 'Queued')
                                      : tr('下载', 'Download')}
                                </span>
                              </button>
                            </div>
                          </div>
                        </div>
                      </div>

                      {/* Inline Live Download Progress Strip directly on the parsed card */}
                      {linkedTask && (
                        <div
                          className="flex flex-col gap-1.5 border-t pt-2.5"
                          style={{ borderColor: 'var(--border-subtle)' }}
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2 text-[0.75rem] tabular-nums">
                            <div
                              className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-0.5"
                              style={{
                                color: taskFailed
                                  ? 'var(--danger)'
                                  : taskDone
                                    ? 'var(--success)'
                                    : 'var(--text-secondary)',
                              }}
                            >
                              <span
                                className="font-medium"
                                style={{
                                  color: taskFailed
                                    ? 'var(--danger)'
                                    : taskDone
                                      ? 'var(--success)'
                                      : taskActive
                                        ? 'var(--text-primary)'
                                        : 'var(--text-secondary)',
                                }}
                              >
                                {taskFailed
                                  ? linkedTask.error || tr('下载失败', 'Download failed')
                                  : taskDone
                                    ? tr('下载完成', 'Completed')
                                    : tStage(linkedTask.stage || linkedTask.statusText)}
                              </span>
                              {linkedTask.total > 0 ? (
                                <span>
                                  {formatBytes(linkedTask.downloaded)} / {formatBytes(linkedTask.total)}
                                </span>
                              ) : linkedTask.downloaded > 0 ? (
                                <span>{tr('已下载 ', 'Saved ')}{formatBytes(linkedTask.downloaded)}</span>
                              ) : null}
                              {taskActive && linkedTask.speed > 0 && (
                                <span className="font-medium" style={{ color: 'var(--accent)' }}>
                                  {formatSpeed(linkedTask.speed)}
                                </span>
                              )}
                              {taskActive && linkedTask.eta && linkedTask.eta > 0 ? (
                                <span>{tr('剩余 ', 'ETA ')}{formatEta(linkedTask.eta)}</span>
                              ) : null}
                            </div>

                            <div className="flex shrink-0 items-center gap-2">
                              {!taskFailed && (
                                <span
                                  className="font-semibold"
                                  style={{
                                    color: taskDone
                                      ? 'var(--success)'
                                      : linkedTask.status === 'paused'
                                        ? 'var(--warning)'
                                        : 'var(--accent)',
                                  }}
                                >
                                  {taskDone ? '100%' : linkedTask.status === 'merging' ? tr('处理中', 'Merging') : `${taskPct}%`}
                                </span>
                              )}
                              {taskDone && linkedTask.filepath ? (
                                <button
                                  type="button"
                                  onClick={() => onRevealPath(linkedTask.packageDir || linkedTask.filepath)}
                                  className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[0.71875rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--accent)' }}
                                >
                                  <FolderOpen aria-hidden="true" className="h-3 w-3" />
                                  <span>{tr(`在${fmName}中查看`, `Show in ${fmName}`)}</span>
                                </button>
                              ) : (
                                <button
                                  type="button"
                                  onClick={() => onSelectRecentTask(linkedTask.id)}
                                  className="inline-flex items-center gap-0.5 rounded-md px-2 py-0.5 text-[0.71875rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  <span>{tr('管理任务', 'Manage')}</span>
                                  <ChevronRight aria-hidden="true" className="h-3 w-3" />
                                </button>
                              )}
                            </div>
                          </div>

                          <div
                            role="progressbar"
                            aria-label={`${video.title} 实时进度`}
                            aria-valuenow={taskIndeterminate ? undefined : taskDone ? 100 : taskPct}
                            aria-valuemin={0}
                            aria-valuemax={100}
                            className="h-[4px] w-full overflow-hidden rounded-full"
                            style={{ background: 'var(--border-subtle)' }}
                          >
                            {taskIndeterminate ? (
                              <div
                                className="sift-progress-indeterminate"
                                style={{ background: 'var(--accent)' }}
                              />
                            ) : (
                              <motion.div
                                className={taskActive ? 'sift-progress-sheen h-full rounded-full' : 'h-full rounded-full'}
                                initial={false}
                                animate={{ width: `${taskDone ? 100 : taskPct}%` }}
                                transition={SPRING_SMOOTH}
                                style={{
                                  background: taskFailed
                                    ? 'var(--danger)'
                                    : taskDone
                                      ? 'var(--success)'
                                      : linkedTask.status === 'paused'
                                        ? 'var(--warning)'
                                        : 'var(--accent)',
                                }}
                              />
                            )}
                          </div>
                        </div>
                      )}
                    </motion.article>
                  );
                })}
              </AnimatePresence>
            </section>
          ) : (
            /* Recent Tasks & Persisted History Section (y ≈ 385 at 980x660, 100% scale) */
            <section aria-labelledby="qc-recent-heading" className="mt-[32px]">
              <div className="mb-2 flex items-center justify-between gap-2">
                <div className="flex items-center gap-4">
                  <h2 id="qc-recent-heading" className="sr-only">
                    {tr('最近任务与历史记录', 'Recent tasks and history')}
                  </h2>
                  {(
                    [
                      { id: 'recent', label: tr('最近任务', 'Recent'), count: recentTasks.length },
                      { id: 'parses', label: tr('解析记录', 'Parsed'), count: recentParses.length },
                      { id: 'downloads', label: tr('下载记录', 'Saved'), count: recentDownloads.length },
                    ] as const
                  ).map((t) => {
                    const active = homeTab === t.id;
                    return (
                      <button
                        key={t.id}
                        type="button"
                        aria-pressed={active}
                        onClick={() => setHomeTab(t.id)}
                        className="relative flex items-baseline gap-1.5 pb-0.5 text-[1.0625rem] tracking-[-0.01em] transition-colors"
                        style={{
                          color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                          fontWeight: active ? 600 : 500,
                          fontSize: active ? '1.0625rem' : '0.875rem',
                        }}
                      >
                        <span>{t.label}</span>
                        {t.count > 0 && (
                          <span
                            className="text-[0.6875rem] font-medium tabular-nums"
                            style={{ color: active ? 'var(--accent)' : 'var(--text-secondary)', opacity: active ? 1 : 0.72 }}
                          >
                            {t.count}
                          </span>
                        )}
                      </button>
                    );
                  })}
                </div>

                <button
                  type="button"
                  onClick={() => {
                    if (homeTab === 'parses') onViewLibrary('parses');
                    else if (homeTab === 'downloads') onViewLibrary('all');
                    else if (recentTasks.length > 0) onViewAllTransfers();
                    else onViewLibrary('all');
                  }}
                  className="inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-1 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle)]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  <span>{tr('查看全部', 'View all')}</span>
                  <ChevronRight aria-hidden="true" className="h-[14px] w-[14px]" />
                </button>
              </div>

              {/* Tab 1: Live Recent Tasks (auto-backfills with persisted downloads when idle) */}
              {homeTab === 'recent' && (() => {
                const livePaths = new Set(recentTasks.map((t) => t.filepath).filter(Boolean));
                const liveTitles = new Set(recentTasks.map((t) => t.title));
                const backfill =
                  recentTasks.length < 3
                    ? recentDownloads
                        .filter((r) => !(r.filepath && livePaths.has(r.filepath)) && !liveTitles.has(r.title))
                        .slice(0, 3 - recentTasks.length)
                    : [];

                if (recentTasks.length === 0 && backfill.length === 0) {
                  return (
                    <div
                      className="border-t py-7 text-center text-[0.8125rem]"
                      style={{
                        borderColor: 'var(--border-subtle)',
                        color: 'var(--text-secondary)',
                      }}
                    >
                      {tr('暂无下载任务，粘贴链接即可开始保存', 'No downloads yet. Paste any link above to get started.')}
                    </div>
                  );
                }

                return (
                  <ul role="list" className="m-0 list-none p-0">
                    {recentTasks.map((task) => (
                      <li key={task.id}>
                        <button
                          type="button"
                          onClick={() => onSelectRecentTask(task.id)}
                          className="qc-recent-item"
                        >
                          <MediaThumb
                            contentType={task.contentType}
                            platform={task.platform}
                            thumbUrl={task.thumbUrl}
                            thumbKey={task.thumbKey}
                            thumbData={task.thumbData}
                            pageUrl={task.pageUrl}
                            filepath={task.filepath}
                            sizeClass="h-[45px] w-[78px] rounded-[7px]"
                            compact
                          />

                          <div className="min-w-0 flex-1">
                            <TitleTooltip
                              as="span"
                              text={task.title}
                              className="block truncate text-[0.875rem] font-medium"
                              style={{ color: 'var(--text-primary)' }}
                            />
                            <span
                              className="mt-0.5 block truncate text-[0.75rem] tabular-nums"
                              style={{ color: 'var(--text-secondary)' }}
                            >
                              {task.subtitle}
                            </span>
                          </div>

                          <div className="flex shrink-0 items-center gap-3">
                            {task.isDone ? (
                              <span
                                className="text-[0.75rem] font-medium"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                {task.statusLabel}
                              </span>
                            ) : task.isFailed ? (
                              <span
                                className="text-[0.75rem] font-medium"
                                style={{ color: 'var(--danger)' }}
                              >
                                {task.statusLabel}
                              </span>
                            ) : task.percent !== null ? (
                              <>
                                <span
                                  aria-hidden="true"
                                  className="hidden h-[4px] w-[100px] overflow-hidden rounded-full sm:block"
                                  style={{ background: 'var(--border-subtle)' }}
                                >
                                  <span
                                    className="block h-full rounded-full transition-[width] duration-200"
                                    style={{
                                      width: `${task.percent}%`,
                                      background: task.isPaused ? 'var(--warning)' : 'var(--accent)',
                                    }}
                                  />
                                </span>
                                <span
                                  className="min-w-[34px] text-right text-[0.75rem] font-medium tabular-nums"
                                  style={{
                                    color: task.isPaused ? 'var(--text-secondary)' : 'var(--accent)',
                                  }}
                                >
                                  {task.isPaused ? tr('已暂停', 'Paused') : `${task.percent}%`}
                                </span>
                              </>
                            ) : (
                              <span
                                className="text-[0.75rem] font-medium"
                                style={{
                                  color: task.isActive ? 'var(--accent)' : 'var(--text-secondary)',
                                }}
                              >
                                {task.statusLabel}
                              </span>
                            )}

                            <ChevronRight
                              aria-hidden="true"
                              className="h-[15px] w-[15px]"
                              style={{ color: 'var(--text-secondary)' }}
                            />
                          </div>
                        </button>
                      </li>
                    ))}

                    {backfill.map((row) => {
                      const ctype: ContentType = (row.contentType ||
                        row.content_type ||
                        (row.kind === 'pan' ? 'pan' : 'video')) as ContentType;
                      const meta = [
                        tPlatform(row.platform || '未知'),
                        row.size > 0 ? formatBytes(row.size) : '',
                        formatRelativeTime(row.ts, lang),
                      ]
                        .filter(Boolean)
                        .join(' · ');
                      const canOpen = Boolean(row.filepath && row.exists !== false);

                      return (
                        <li key={`hist-${row.id}`}>
                          <div className="qc-recent-item group">
                            <button
                              type="button"
                              onClick={() => {
                                if (canOpen && row.filepath) onOpenPath(row.filepath);
                                else if (row.url) onReParseHistory(row.url);
                              }}
                              className="flex min-w-0 flex-1 items-center gap-[14px] text-left"
                            >
                              <MediaThumb
                                contentType={ctype}
                                platform={row.platform}
                                thumbUrl={row.thumb}
                                thumbKey={row.thumbKey}
                                thumbData={row.thumbData}
                                pageUrl={row.url}
                                filepath={row.filepath}
                                rowId={row.id}
                                sizeClass="h-[45px] w-[78px] rounded-[7px]"
                                compact
                              />
                              <div className="min-w-0 flex-1">
                                <TitleTooltip
                                  as="span"
                                  text={row.title}
                                  className="block truncate text-[0.875rem] font-medium"
                                  style={{ color: 'var(--text-primary)' }}
                                />
                                <span
                                  className="mt-0.5 block truncate text-[0.75rem] tabular-nums"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  {meta}
                                </span>
                              </div>
                            </button>

                            <div className="flex shrink-0 items-center gap-1.5">
                              <div className="hidden items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 sm:flex">
                                {canOpen && row.filepath && (
                                  <button
                                    type="button"
                                    onClick={() => onRevealPath(row.filepath!)}
                                    title={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                    aria-label={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                    className="flex h-7 w-7 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle-hover)]"
                                    style={{ color: 'var(--text-secondary)' }}
                                  >
                                    <FolderOpen aria-hidden="true" className="h-3.5 w-3.5" />
                                  </button>
                                )}
                                {row.url && (
                                  <button
                                    type="button"
                                    onClick={() => onReParseHistory(row.url)}
                                    title={tr('重新解析此链接', 'Re-parse link')}
                                    aria-label={tr('重新解析此链接', 'Re-parse link')}
                                    className="flex h-7 w-7 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle-hover)]"
                                    style={{ color: 'var(--accent)' }}
                                  >
                                    <RotateCcw aria-hidden="true" className="h-3.5 w-3.5" />
                                  </button>
                                )}
                              </div>
                              <span
                                className="text-[0.75rem] font-medium"
                                style={{ color: row.filepath && row.exists === false ? 'var(--warning)' : 'var(--text-secondary)' }}
                              >
                                {row.filepath && row.exists === false ? tr('文件被移动', 'File moved') : tr('已完成', 'Done')}
                              </span>
                              <ChevronRight
                                aria-hidden="true"
                                className="h-[15px] w-[15px]"
                                style={{ color: 'var(--text-secondary)' }}
                              />
                            </div>
                          </div>
                        </li>
                      );
                    })}
                  </ul>
                );
              })()}

              {/* Tab 2: Persisted Parse History */}
              {homeTab === 'parses' && (
                recentParses.length === 0 ? (
                  <div
                    className="border-t py-7 text-center text-[0.8125rem]"
                    style={{ borderColor: 'var(--border-subtle)', color: 'var(--text-secondary)' }}
                  >
                    {tr('暂无历史解析记录，解析过的链接会自动保存在这里', 'No parse history yet. Parsed links will be saved here automatically.')}
                  </div>
                ) : (
                  <ul role="list" className="m-0 list-none p-0">
                    {recentParses.slice(0, 6).map((row) => {
                      const ctype: ContentType = (row.contentType ||
                        row.content_type ||
                        (row.kind === 'pan' ? 'pan' : 'video')) as ContentType;
                      const meta = [
                        tPlatform(row.platform || '未知'),
                        row.info || row.quality || '',
                        row.count > 1 ? tr(`${row.count} 项`, `${row.count} items`) : '',
                        formatRelativeTime(row.ts, lang),
                      ]
                        .filter(Boolean)
                        .join(' · ');

                      return (
                        <li key={`parse-${row.id}`}>
                          <div className="qc-recent-item group">
                            <button
                              type="button"
                              onClick={() => row.url && onReParseHistory(row.url)}
                              className="flex min-w-0 flex-1 items-center gap-[14px] text-left"
                            >
                              <MediaThumb
                                contentType={ctype}
                                platform={row.platform}
                                thumbUrl={row.thumb}
                                thumbKey={row.thumbKey}
                                thumbData={row.thumbData}
                                pageUrl={row.url}
                                rowId={row.id}
                                isParse
                                sizeClass="h-[45px] w-[78px] rounded-[7px]"
                                compact
                              />
                              <div className="min-w-0 flex-1">
                                <TitleTooltip
                                  as="span"
                                  text={row.title}
                                  className="block truncate text-[0.875rem] font-medium"
                                  style={{ color: 'var(--text-primary)' }}
                                />
                                <span
                                  className="mt-0.5 block truncate text-[0.75rem] tabular-nums"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  {meta}
                                </span>
                              </div>
                            </button>

                            <div className="flex shrink-0 items-center gap-1.5">
                              <CopyLinkButton url={row.url} onCopyLink={onCopyLink} compact />
                              {row.url && (
                                <button
                                  type="button"
                                  onClick={() => onReParseHistory(row.url)}
                                  className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--accent)', background: 'var(--accent-soft)' }}
                                >
                                  <RotateCcw aria-hidden="true" className="h-3 w-3" />
                                  <span>{tr('重新解析', 'Re-parse')}</span>
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() => onDeleteHistory(row.id, true)}
                                title={tr('删除记录', 'Delete record')}
                                aria-label={tr('删除解析记录', 'Delete parse record')}
                                className="flex h-7 w-7 items-center justify-center rounded-lg opacity-0 transition-opacity hover:bg-[var(--bg-subtle-hover)] group-hover:opacity-100 group-focus-within:opacity-100"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <Trash2 aria-hidden="true" className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          </div>
                        </li>
                      );
                    })}
                  </ul>
                )
              )}

              {/* Tab 3: Persisted Download History */}
              {homeTab === 'downloads' && (
                recentDownloads.length === 0 ? (
                  <div
                    className="border-t py-7 text-center text-[0.8125rem]"
                    style={{ borderColor: 'var(--border-subtle)', color: 'var(--text-secondary)' }}
                  >
                    {tr('暂无历史下载记录，下载完成的项目会自动归档到这里', 'No download history yet. Completed downloads will be archived here.')}
                  </div>
                ) : (
                  <ul role="list" className="m-0 list-none p-0">
                    {recentDownloads.slice(0, 6).map((row) => {
                      const ctype: ContentType = (row.contentType ||
                        row.content_type ||
                        (row.kind === 'pan' ? 'pan' : 'video')) as ContentType;
                      const meta = [
                        tPlatform(row.platform || '未知'),
                        row.size > 0 ? formatBytes(row.size) : '',
                        row.quality || '',
                        formatRelativeTime(row.ts, lang),
                      ]
                        .filter(Boolean)
                        .join(' · ');
                      const canOpen = Boolean(row.filepath && row.exists !== false);

                      return (
                        <li key={`dl-${row.id}`}>
                          <div className="qc-recent-item group">
                            <button
                              type="button"
                              onClick={() => {
                                if (canOpen && row.filepath) onOpenPath(row.filepath);
                                else if (row.url) onReParseHistory(row.url);
                              }}
                              className="flex min-w-0 flex-1 items-center gap-[14px] text-left"
                            >
                              <MediaThumb
                                contentType={ctype}
                                platform={row.platform}
                                thumbUrl={row.thumb}
                                thumbKey={row.thumbKey}
                                thumbData={row.thumbData}
                                pageUrl={row.url}
                                filepath={row.filepath}
                                rowId={row.id}
                                sizeClass="h-[45px] w-[78px] rounded-[7px]"
                                compact
                              />
                              <div className="min-w-0 flex-1">
                                <TitleTooltip
                                  as="span"
                                  text={row.title}
                                  className="block truncate text-[0.875rem] font-medium"
                                  style={{ color: 'var(--text-primary)' }}
                                />
                                <span
                                  className="mt-0.5 flex items-center gap-2 truncate text-[0.75rem] tabular-nums"
                                  style={{ color: 'var(--text-secondary)' }}
                                >
                                  <span className="truncate">{meta}</span>
                                  {row.filepath && row.exists === false && (
                                    <span
                                      className="shrink-0 rounded px-1.5 py-0.5 text-[0.6875rem] font-medium"
                                      style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                                    >
                                      {tr('文件被移动', 'File moved')}
                                    </span>
                                  )}
                                </span>
                              </div>
                            </button>

                            <div className="flex shrink-0 items-center gap-1">
                              {canOpen && row.filepath && (
                                <>
                                  <button
                                    type="button"
                                    onClick={() => onRevealPath(row.filepath!)}
                                    title={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                    aria-label={tr(`在${fmName}中显示`, `Show in ${fmName}`)}
                                    className="flex h-7 w-7 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle-hover)]"
                                    style={{ color: 'var(--text-secondary)' }}
                                  >
                                    <FolderOpen aria-hidden="true" className="h-3.5 w-3.5" />
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() => onOpenPath(row.filepath!)}
                                    title={tr('打开文件', 'Open file')}
                                    aria-label={tr('打开文件', 'Open file')}
                                    className="flex h-7 w-7 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle-hover)]"
                                    style={{ color: 'var(--text-secondary)' }}
                                  >
                                    <ExternalLink aria-hidden="true" className="h-3.5 w-3.5" />
                                  </button>
                                </>
                              )}
                              {row.url && (
                                <button
                                  type="button"
                                  onClick={() => onReParseHistory(row.url)}
                                  title={tr('重新解析此链接', 'Re-parse link')}
                                  aria-label={tr('重新解析此链接', 'Re-parse link')}
                                  className="flex h-7 w-7 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle-hover)]"
                                  style={{ color: 'var(--accent)' }}
                                >
                                  <RotateCcw aria-hidden="true" className="h-3.5 w-3.5" />
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() => onDeleteHistory(row.id, false, false, row)}
                                title={tr('删除记录（保留本地文件）', 'Remove record (keep local file)')}
                                aria-label={tr('删除记录', 'Remove record')}
                                className="flex h-7 w-7 items-center justify-center rounded-lg opacity-0 transition-opacity hover:bg-[var(--bg-subtle-hover)] group-hover:opacity-100 group-focus-within:opacity-100"
                                style={{ color: 'var(--text-secondary)' }}
                              >
                                <FileX2 aria-hidden="true" className="h-3.5 w-3.5" />
                              </button>
                              {canOpen && (
                                <button
                                  type="button"
                                  onClick={() => onDeleteHistory(row.id, false, true, row)}
                                  title={tr('删除文件及记录', 'Delete file and record')}
                                  aria-label={tr('删除文件及记录', 'Delete file and record')}
                                  className="flex h-7 w-7 items-center justify-center rounded-lg opacity-0 transition-opacity hover:bg-[var(--danger-soft)] group-hover:opacity-100 group-focus-within:opacity-100"
                                  style={{ color: 'var(--danger)' }}
                                >
                                  <Trash2 aria-hidden="true" className="h-3.5 w-3.5" />
                                </button>
                              )}
                            </div>
                          </div>
                        </li>
                      );
                    })}
                  </ul>
                )
              )}
            </section>
          )}
        </div>
      </div>
    </div>
  );
};
