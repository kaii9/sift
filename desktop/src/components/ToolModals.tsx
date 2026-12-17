import React, { useEffect, useState } from 'react';
import { Download, FolderOpen, Globe, Loader2, Radar, Scissors, Sparkles } from 'lucide-react';
import { ModalDialog } from './ModalDialog';
import type { ParsedVideo, SniffResource } from '../types';
import { formatDuration, parseTimeInput } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { mediaRpc, panRpc } from '../lib/ipc';

/* ==========================================================================
   1. Clip Cut Modal (截取片段下载)
   ========================================================================== */
interface ClipModalProps {
  target: { video: ParsedVideo; optionIndex: number } | null;
  onClose: () => void;
  onConfirm: (video: ParsedVideo, optionIndex: number, section: [number, number], precise: boolean) => void;
}

export const ClipModal: React.FC<ClipModalProps> = ({ target, onClose, onConfirm }) => {
  const { tr } = useI18n();
  const [startStr, setStartStr] = useState('0:00');
  const [endStr, setEndStr] = useState('0:30');
  const [precise, setPrecise] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    if (target) {
      setStartStr('0:00');
      setEndStr(formatDuration(Math.min(target.video.duration || 60, 60)) || '1:00');
      setPrecise(false);
      setErr('');
    }
  }, [target]);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!target) return;
    const a = parseTimeInput(startStr);
    const b = parseTimeInput(endStr);
    if (a === null || b === null || b <= a) {
      setErr(tr('请输入有效的起止时间（例如 0:15 到 1:30）', 'Enter a valid time range (e.g. 0:15 to 1:30)'));
      return;
    }
    onConfirm(target.video, target.optionIndex, [a, b], precise);
    onClose();
  };

  return (
    <ModalDialog
      open={Boolean(target)}
      onClose={onClose}
      title={tr('截取视频片段', 'Clip Segment')}
      subtitle={target?.video.title}
      widthClass="w-[min(92vw,476px)]"
      footer={
        <>
          <span className="text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
            {tr('总时长 ', 'Duration ')}{formatDuration(target?.video.duration)}
          </span>
          <button
            type="button"
            onClick={handleSubmit}
            className="flex items-center gap-1.5 rounded-xl px-4 py-1.5 text-[0.78125rem] font-semibold"
            style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
          >
            <Scissors className="h-3.5 w-3.5" />
            <span>{tr('开始截取下载', 'Download Clip')}</span>
          </button>
        </>
      }
    >
      <form onSubmit={handleSubmit} className="space-y-4">
        <div className="grid grid-cols-2 gap-3">
          <div>
            <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('开始时间 (分:秒)', 'Start (mm:ss)')}
            </label>
            <input
              type="text"
              value={startStr}
              onChange={(e) => setStartStr(e.target.value)}
              className="h-9 w-full rounded-xl px-3 text-[0.8125rem] tabular-nums outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
          </div>
          <div>
            <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('结束时间 (分:秒)', 'End (mm:ss)')}
            </label>
            <input
              type="text"
              value={endStr}
              onChange={(e) => setEndStr(e.target.value)}
              className="h-9 w-full rounded-xl px-3 text-[0.8125rem] tabular-nums outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
          </div>
        </div>

        <label className="flex cursor-pointer items-start justify-between gap-3 rounded-xl px-3.5 py-3" style={{ background: 'var(--bg-subtle)' }}>
          <div className="space-y-1">
            <p className="text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
              {tr('帧级精确剪裁', 'Frame-accurate Cut')}
            </p>
            <p className="text-[0.71875rem] leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
              {tr(
                '优点：切点精准到帧，通常导出体积更小；缺点：需要重新编码，长视频处理较慢，且会对 4K / 高码率原画质有一定压缩。',
                'Pros: frame-accurate cuts and usually smaller files. Cons: re-encodes the clip—slower on long videos and compresses 4K/high-bitrate sources.',
              )}
            </p>
            <p className="text-[0.6875rem] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
              {tr(
                '取消勾选为无损直切：极速且保留原画质，但起点可能对齐到最近的关键帧。',
                'Unchecked = lossless stream copy (instant, original quality; start may snap to nearest keyframe).',
              )}
            </p>
          </div>
          <input
            type="checkbox"
            checked={precise}
            onChange={(e) => setPrecise(e.target.checked)}
            className="mt-0.5 h-4 w-4 shrink-0 accent-[var(--accent)]"
          />
        </label>

        {err && (
          <p className="text-[0.75rem]" style={{ color: 'var(--danger)' }}>
            {err}
          </p>
        )}
      </form>
    </ModalDialog>
  );
};

/* ==========================================================================
   2. Comment Exporter Modal (评论区抓取导出)
   ========================================================================== */
export interface CommentProgressState {
  jobId: string;
  phase: string;
  done: number;
  total: number;
  message: string;
  finished?: boolean;
  ok?: boolean;
  outDir?: string;
  count?: number;
  error?: string;
}

interface CommentModalProps {
  video: ParsedVideo | null;
  progress: CommentProgressState | null;
  onStart: (url: string, opts: { sort: string; max_main: number; formats: string[] }) => void;
  onCancel: (jobId: string) => void;
  onOpenPath: (path: string) => void;
  onClose: () => void;
}

export const CommentModal: React.FC<CommentModalProps> = ({
  video,
  progress,
  onStart,
  onCancel,
  onOpenPath,
  onClose,
}) => {
  const { tr } = useI18n();
  const [sort, setSort] = useState<'hot' | 'time'>('hot');
  const [maxMain, setMaxMain] = useState(500);
  const [exportCsv, setExportCsv] = useState(true);

  const running = Boolean(progress && !progress.finished);

  return (
    <ModalDialog
      open={Boolean(video)}
      onClose={() => {
        if (running && progress) onCancel(progress.jobId);
        onClose();
      }}
      title={tr('导出评论区', 'Export Comments')}
      subtitle={video?.title}
      widthClass="w-[min(92vw,480px)]"
      footer={
        <>
          <span className="text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
            {tr('支持 B站 / YouTube 完整楼中楼导出', 'Exports full threaded comments for Bilibili & YouTube')}
          </span>
          {running && progress ? (
            <button
              type="button"
              onClick={() => onCancel(progress.jobId)}
              className="rounded-xl px-4 py-1.5 text-[0.78125rem] font-medium"
              style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}
            >
              {tr('停止抓取', 'Stop')}
            </button>
          ) : progress?.ok && progress.outDir ? (
            <button
              type="button"
              onClick={() => onOpenPath(progress.outDir!)}
              className="flex items-center gap-1.5 rounded-xl px-4 py-1.5 text-[0.78125rem] font-semibold"
              style={{ background: 'var(--success)', color: 'var(--on-accent)' }}
            >
              <FolderOpen className="h-3.5 w-3.5" />
              <span>{tr(`打开导出目录 (${progress.count} 条)`, `Open Output (${progress.count})`)}</span>
            </button>
          ) : (
            <button
              type="button"
              disabled={!video}
              onClick={() =>
                video &&
                onStart(video.webpageUrl || video.url, {
                  sort,
                  max_main: maxMain,
                  formats: exportCsv ? ['html', 'csv'] : ['html'],
                })
              }
              className="flex items-center gap-1.5 rounded-xl px-4 py-1.5 text-[0.78125rem] font-semibold"
              style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
            >
              <Download className="h-3.5 w-3.5" />
              <span>{tr('开始抓取导出', 'Start Export')}</span>
            </button>
          )}
        </>
      }
    >
      <div className="space-y-4">
        <div className="grid grid-cols-2 gap-3">
          <div>
            <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('排序方式', 'Sort By')}
            </label>
            <select
              value={sort}
              onChange={(e) => setSort(e.target.value as 'hot' | 'time')}
              disabled={running}
              className="h-9 w-full rounded-xl px-2.5 text-[0.8125rem] outline-none"
              style={{ color: 'var(--text-primary)' }}
            >
              <option value="hot">{tr('按热度排序', 'Top / Hot')}</option>
              <option value="time">{tr('按最新时间', 'Newest')}</option>
            </select>
          </div>
          <div>
            <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('主评论上限', 'Max Top Comments')}
            </label>
            <input
              type="number"
              min={50}
              max={10000}
              step={100}
              disabled={running}
              value={maxMain}
              onChange={(e) => setMaxMain(Number(e.target.value) || 500)}
              className="h-9 w-full rounded-xl px-3 text-[0.8125rem] tabular-nums outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
          </div>
        </div>

        <label className="flex cursor-pointer items-center justify-between rounded-xl px-3 py-2.5" style={{ background: 'var(--bg-subtle)' }}>
          <span className="text-[0.78125rem]" style={{ color: 'var(--text-primary)' }}>
            {tr('除交互式 HTML 阅读页外，同时导出 CSV 表格', 'Also export CSV spreadsheet alongside interactive HTML')}
          </span>
          <input
            type="checkbox"
            checked={exportCsv}
            disabled={running}
            onChange={(e) => setExportCsv(e.target.checked)}
            className="h-4 w-4 accent-[var(--accent)]"
          />
        </label>

        {progress && (
          <div className="rounded-xl p-3" style={{ background: 'var(--bg-subtle)' }}>
            <div className="flex items-center justify-between text-[0.75rem]">
              <span style={{ color: progress.error ? 'var(--danger)' : 'var(--text-primary)' }}>
                {progress.error || progress.message || (progress.ok ? tr('导出完成', 'Export complete') : tr('正在抓取评论…', 'Fetching comments…'))}
              </span>
              {progress.total > 0 && (
                <span className="tabular-nums" style={{ color: 'var(--text-muted)' }}>
                  {progress.done} / {progress.total}
                </span>
              )}
            </div>
            {running && (
              <div className="mt-2 h-1.5 overflow-hidden rounded-full" style={{ background: 'var(--border-subtle)' }}>
                <div
                  className="sift-progress-sheen h-full rounded-full transition-all"
                  style={{
                    width: progress.total > 0 ? `${Math.min(100, (progress.done / progress.total) * 100)}%` : '35%',
                    background: 'var(--accent)',
                  }}
                />
              </div>
            )}
          </div>
        )}
      </div>
    </ModalDialog>
  );
};

/* ==========================================================================
   3. Page Sniffer Modal (网页视频嗅探)
   ========================================================================== */
export interface SniffSessionState {
  sniffId: string;
  url: string;
  stage: string;
  resources: SniffResource[];
  done: boolean;
  error: string;
}

interface SniffModalProps {
  session: SniffSessionState | null;
  onStartMode: (url: string, mode: 'auto' | 'browser') => void;
  onParseResource: (sniffId: string, resourceId: string) => void;
  onClose: () => void;
}

export const SniffModal: React.FC<SniffModalProps> = ({
  session,
  onStartMode,
  onParseResource,
  onClose,
}) => {
  const { tr } = useI18n();
  const handleClose = () => {
    if (session && !session.done) {
      mediaRpc('sniffStop', { sniffId: session.sniffId }).catch(() => {});
    }
    onClose();
  };

  return (
    <ModalDialog
      open={Boolean(session)}
      onClose={handleClose}
      title={tr('网页流媒体嗅探', 'Web Stream Sniffer')}
      subtitle={session?.url}
      widthClass="w-[min(94vw,620px)]"
      footer={
        session && (
          <>
            <span className="text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
              {session.done
                ? tr(`已捕获 ${session.resources.length} 个媒体流`, `Captured ${session.resources.length} stream(s)`)
                : tr(`正在嗅探 (${session.stage})…`, `Sniffing (${session.stage})…`)}
            </span>
            <button
              type="button"
              onClick={() => onStartMode(session.url, 'browser')}
              className="flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)]"
              style={{ color: 'var(--accent)', background: 'var(--accent-soft)' }}
            >
              <Globe className="h-3.5 w-3.5" />
              <span>{tr('打开浏览器手动播放嗅探', 'Open Browser & Sniff')}</span>
            </button>
          </>
        )
      }
    >
      {session && (
        <div className="space-y-2.5">
          {session.error && (
            <p className="rounded-xl px-3 py-2 text-[0.75rem]" style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}>
              {session.error}
            </p>
          )}
          {!session.done && session.resources.length === 0 && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <Loader2 className="mb-2.5 h-5 w-5 animate-spin" style={{ color: 'var(--accent)' }} />
              <p className="text-[0.8125rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('正在分析网页源码与网络请求…', 'Analyzing page markup and network requests…')}
              </p>
            </div>
          )}
          {session.done && session.resources.length === 0 && !session.error && (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <Radar className="mb-2 h-5 w-5" style={{ color: 'var(--text-muted)' }} />
              <p className="text-[0.8125rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('暂未发现视频流，可点击右下角打开浏览器播放后再捕获', 'No streams found yet. Click Open Browser to play and capture.')}
              </p>
            </div>
          )}
          {session.resources.map((r) => (
            <div
              key={r.resourceId}
              className="flex items-center justify-between gap-3 rounded-xl px-3.5 py-2.5"
              style={{ background: 'var(--bg-subtle)' }}
            >
              <div className="min-w-0 flex-1">
                <p className="truncate text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                  {r.label || r.describe}
                </p>
                <p className="mt-0.5 truncate text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
                  {r.describe} · {r.url}
                </p>
              </div>
              <button
                type="button"
                disabled={r.protected}
                onClick={() => {
                  onParseResource(session.sniffId, r.resourceId);
                  handleClose();
                }}
                className="flex shrink-0 items-center gap-1 rounded-lg px-3 py-1.5 text-[0.75rem] font-semibold disabled:opacity-40"
                style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
              >
                <Sparkles className="h-3 w-3" />
                <span>{r.protected ? tr('DRM 加密', 'DRM Protected') : tr('解析', 'Parse')}</span>
              </button>
            </div>
          ))}
        </div>
      )}
    </ModalDialog>
  );
};

/* ==========================================================================
   4. Pan Captcha Modal (网盘安全验证码)
   ========================================================================== */
export interface PanCaptchaItem {
  id: string;
  image?: string;
  hint?: string;
}

interface CaptchaModalProps {
  item: PanCaptchaItem | null;
  onClose: () => void;
}

export const CaptchaModal: React.FC<CaptchaModalProps> = ({ item, onClose }) => {
  const { tr } = useI18n();
  const [code, setCode] = useState('');

  useEffect(() => {
    setCode('');
  }, [item?.id]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!item || !code.trim()) return;
    await panRpc('submitCaptcha', { id: item.id, code: code.trim() }).catch(() => {});
    onClose();
  };

  const cancel = () => {
    if (item) panRpc('cancelCaptcha', { id: item.id }).catch(() => {});
    onClose();
  };

  return (
    <ModalDialog
      open={Boolean(item)}
      onClose={cancel}
      title={tr('网盘安全验证', 'Security Verification')}
      subtitle={item?.hint || tr('请输入下方验证码以继续下载', 'Enter the captcha code below to continue')}
      widthClass="w-[min(90vw,360px)]"
    >
      {item && (
        <form onSubmit={submit} className="space-y-3 text-center">
          {item.image && (
            <img
              src={item.image}
              alt={tr('验证码', 'Captcha')}
              className="mx-auto rounded-xl border bg-white p-1"
              style={{ borderColor: 'var(--border-subtle)' }}
            />
          )}
          <div className="flex gap-2">
            <input
              type="text"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              placeholder={tr('输入验证码', 'Enter code')}
              autoFocus
              className="h-9 flex-1 rounded-xl px-3 text-[0.8125rem] outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-strong)', color: 'var(--text-primary)' }}
            />
            <button
              type="submit"
              disabled={!code.trim()}
              className="rounded-xl px-4 text-[0.8125rem] font-semibold disabled:opacity-45"
              style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
            >
              {tr('提交', 'Submit')}
            </button>
          </div>
        </form>
      )}
    </ModalDialog>
  );
};
