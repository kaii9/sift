import React, { useEffect, useState } from 'react';
import {
  CheckSquare,
  ChevronRight,
  Download,
  File,
  Folder,
  FolderOpen,
  KeyRound,
  Loader2,
  Square,
} from 'lucide-react';
import { ModalDialog } from './ModalDialog';
import { useI18n } from '../lib/i18n';
import { panRpc, pickDirectory } from '../lib/ipc';
import { formatBytes, formatDuration, providerLabel } from '../lib/format';

export interface PanLinkObj {
  provider: string;
  providerName?: string;
  url: string;
  id: string;
  pwd?: string;
  extra?: Record<string, string>;
}

export interface PanOpenData {
  mode: 'pan';
  link: PanLinkObj;
  sessionId: string;
  provider: string;
  providerName: string;
  title: string;
  entries: Array<{ id: string; name: string; isDir: boolean; size: number; path: string }>;
  needPassword?: boolean;
  passwordLabel?: string;
  wrongPassword?: boolean;
  downloadNote?: string;
}

export interface TgItem {
  id: string;
  msgId: number;
  kind: string;
  name: string;
  title: string;
  size: number;
  duration?: number;
  thumb?: string;
}

export interface TgOpenData {
  mode: 'telegram';
  url: string;
  sessionId: string;
  kind?: string;
  title: string;
  username?: string;
  members?: number;
  counts: Record<string, number>;
  post?: number;
  postItems?: TgItem[];
  postError?: string;
}

export type ShareModalPayload = PanOpenData | TgOpenData;

interface ShareModalProps {
  data: ShareModalPayload | null;
  defaultDownloadDir: string;
  batch?: boolean;
  onClose: (action: 'skip' | 'pause' | 'done') => void;
  onAdded: (count: number) => void;
  onError: (msg: string) => void;
  onOpenAccounts: () => void;
}

const TG_KINDS = [
  { id: 'video', zh: '视频', en: 'Video' },
  { id: 'photo', zh: '图片', en: 'Photo' },
  { id: 'file', zh: '文件', en: 'File' },
  { id: 'audio', zh: '音频', en: 'Audio' },
];

export const ShareModal: React.FC<ShareModalProps> = ({
  data,
  defaultDownloadDir,
  batch,
  onClose,
  onAdded,
  onError,
  onOpenAccounts,
}) => {
  const { lang, tr, tPlatform } = useI18n();
  const [saveDir, setSaveDir] = useState(defaultDownloadDir);
  const [pwd, setPwd] = useState('');
  const [submitting, setSubmitting] = useState(false);

  // Pan folder navigation state
  const [session, setSession] = useState<PanOpenData | null>(null);
  const [crumbs, setCrumbs] = useState<Array<{ id: string; name: string }>>([]);
  const [entries, setEntries] = useState<PanOpenData['entries']>([]);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [loadingDir, setLoadingDir] = useState(false);

  // Telegram state
  const [tgKind, setTgKind] = useState<string>('video');
  const [tgItems, setTgItems] = useState<TgItem[]>([]);
  const [tgScanning, setTgScanning] = useState(false);
  const [tgSelected, setTgSelected] = useState<Set<string>>(new Set());

  useEffect(() => {
    setSaveDir(defaultDownloadDir);
  }, [defaultDownloadDir]);

  useEffect(() => {
    if (!data) {
      setSession(null);
      setEntries([]);
      setSelectedIds(new Set());
      setCrumbs([]);
      setTgItems([]);
      setTgSelected(new Set());
      return;
    }
    if (data.mode === 'pan') {
      setSession(data);
      setEntries(data.entries || []);
      setCrumbs([{ id: '', name: data.title || '根目录' }]);
      setSelectedIds(new Set((data.entries || []).map((e) => e.id)));
      setPwd(data.link?.pwd || '');
    } else {
      const initial = data.postItems && data.postItems.length > 0 ? data.postItems : [];
      setTgItems(initial);
      setTgSelected(new Set(initial.map((i) => i.id)));
      const firstKind =
        TG_KINDS.find((k) => (data.counts?.[k.id] || 0) > 0)?.id || 'video';
      setTgKind(firstKind);
    }
  }, [data]);

  const handleClose = (action: 'skip' | 'pause' | 'done' = 'pause') => {
    if (data?.mode === 'pan' && session?.sessionId) {
      panRpc('closeShare', { sessionId: session.sessionId }).catch(() => {});
    } else if (data?.mode === 'telegram' && data.sessionId) {
      panRpc('tgClose', { sessionId: data.sessionId }).catch(() => {});
    }
    onClose(action);
  };

  const handleUnlockPwd = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!session || !pwd.trim()) return;
    setLoadingDir(true);
    try {
      const res = await panRpc<Omit<PanOpenData, 'mode' | 'link'>>('openShare', {
        link: session.link,
        pwd: pwd.trim(),
      });
      if (session.sessionId && session.sessionId !== res.sessionId) {
        void panRpc('closeShare', { sessionId: session.sessionId }).catch(() => {});
      }
      const updated: PanOpenData = { ...res, mode: 'pan', link: session.link };
      setSession(updated);
      setEntries(updated.entries || []);
      setCrumbs([{ id: '', name: updated.title || '根目录' }]);
      setSelectedIds(new Set((updated.entries || []).map((x) => x.id)));
    } catch (err) {
      onError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingDir(false);
    }
  };

  const enterDir = async (dirId: string, name: string, crumbIndex?: number) => {
    if (!session?.sessionId) return;
    setLoadingDir(true);
    try {
      const list = await panRpc<PanOpenData['entries']>('listDir', {
        sessionId: session.sessionId,
        dirId,
      });
      setEntries(list || []);
      setSelectedIds(new Set((list || []).map((e) => e.id)));
      if (crumbIndex !== undefined) {
        setCrumbs((prev) => prev.slice(0, crumbIndex + 1));
      } else {
        setCrumbs((prev) => [...prev, { id: dirId, name }]);
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingDir(false);
    }
  };

  const handleScanTg = async (kind: string, limit = 100) => {
    if (!data || data.mode !== 'telegram') return;
    setTgKind(kind);
    setTgScanning(true);
    try {
      const res = await panRpc<{ items: TgItem[] }>('tgScan', {
        sessionId: data.sessionId,
        kind,
        limit,
      });
      const list = res?.items || [];
      setTgItems(list);
      setTgSelected(new Set(list.map((x) => x.id)));
    } catch (err) {
      onError(err instanceof Error ? err.message : String(err));
    } finally {
      setTgScanning(false);
    }
  };

  const togglePanSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleTgSelect = (id: string) => {
    setTgSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const handleDownloadSelected = async () => {
    if (!data) return;
    setSubmitting(true);
    try {
      if (data.mode === 'pan' && session) {
        const chosen = entries.filter((e) => selectedIds.has(e.id));
        if (!chosen.length) return;
        const res = await panRpc<{ added?: unknown[]; errors?: string[] }>('addShareTasks', {
          sessionId: session.sessionId,
          entries: chosen,
          saveDir,
        });
        if (res?.errors?.length) {
          onError(res.errors[0]);
        }
        const count = res?.added?.length ?? 0;
        if (count > 0) {
          onAdded(count);
          handleClose('done');
        }
      } else if (data.mode === 'telegram') {
        const ids = Array.from(tgSelected);
        if (!ids.length) return;
        const res = await panRpc<{ added?: unknown[]; errors?: string[] }>('tgDownload', {
          sessionId: data.sessionId,
          ids,
          saveDir,
        });
        if (res?.errors?.length) {
          onError(res.errors[0]);
        }
        const count = res?.added?.length ?? 0;
        if (count > 0) {
          onAdded(count);
          handleClose('done');
        }
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const chooseDir = async () => {
    const dir = await pickDirectory(saveDir);
    if (dir) setSaveDir(dir);
  };

  const isPan = data?.mode === 'pan';
  const title = isPan
    ? `${tPlatform(session?.providerName || providerLabel(session?.provider || '', lang))} · ${session?.title || tr('分享文件', 'Shared Files')}`
    : data?.mode === 'telegram'
      ? `Telegram · ${data.title}`
      : '';

  const selectedCount = isPan ? selectedIds.size : tgSelected.size;

  return (
    <ModalDialog
      open={Boolean(data)}
      onClose={() => handleClose()}
      dismissDisabled={submitting || loadingDir || tgScanning}
      title={title}
      subtitle={
        isPan
          ? session?.downloadNote || tr('勾选需要下载的文件或文件夹', 'Select files or folders to download')
          : data?.mode === 'telegram'
            ? `${data.username ? `@${data.username} · ` : ''}${data.members ? tr(`${data.members} 成员`, `${data.members} members`) : tr('频道媒体选择', 'Channel media')}`
            : ''
      }
      widthClass="w-[min(94vw,680px)]"
      footer={
        !(isPan && session?.needPassword) ? (
          <>
            <button
              type="button"
              onClick={chooseDir}
              className="flex min-w-0 max-w-[360px] items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[0.75rem] transition-colors hover:bg-[var(--bg-subtle-hover)]"
              style={{ color: 'var(--text-secondary)' }}
              title={saveDir}
            >
              <FolderOpen className="h-3.5 w-3.5 shrink-0" />
              <span className="truncate">{saveDir}</span>
            </button>

            <div className="flex shrink-0 items-center gap-2">
              {isPan && session?.downloadNote && (
                <button
                  type="button"
                  onClick={() => {
                    handleClose('pause');
                    onOpenAccounts();
                  }}
                  className="rounded-xl px-3 py-1.5 text-[0.75rem] font-medium"
                  style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}
                >
                  {tr('去登录网盘', 'Sign In')}
                </button>
              )}
              <button
                type="button"
                disabled={submitting || selectedCount === 0}
                onClick={handleDownloadSelected}
                className="flex items-center gap-1.5 rounded-xl px-4 py-1.5 text-[0.78125rem] font-semibold transition-opacity disabled:opacity-45"
                style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
              >
                {submitting ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Download className="h-3.5 w-3.5" />
                )}
                <span>{tr(`下载已选 (${selectedCount})`, `Download Selected (${selectedCount})`)}</span>
              </button>
            </div>
          </>
        ) : undefined
      }
    >
      {batch && (
        <div className="mb-2 flex flex-wrap items-center gap-3 text-sm">
          <button type="button" className="underline" disabled={submitting || loadingDir} onClick={() => handleClose('skip')}>
            {tr('跳过当前项', 'Skip this link')}
          </button>
          <button type="button" className="underline" disabled={submitting || loadingDir} onClick={() => handleClose('pause')}>
            {tr('暂停连续弹窗', 'Pause selection prompts')}
          </button>
        </div>
      )}
      {/* Pan Password Gate */}
      {isPan && session?.needPassword ? (
        <form onSubmit={handleUnlockPwd} className="mx-auto max-w-[340px] py-8 text-center">
          <div
            className="mx-auto mb-3 flex h-11 w-11 items-center justify-center rounded-2xl"
            style={{ background: 'var(--accent-soft)' }}
          >
            <KeyRound className="h-5 w-5" style={{ color: 'var(--accent)' }} />
          </div>
          <p className="text-[0.875rem] font-medium" style={{ color: 'var(--text-primary)' }}>
            {session.passwordLabel || tr('该分享需要提取码', 'Password required for this share')}
          </p>
          {session.wrongPassword && (
            <p className="mt-1 text-[0.75rem]" style={{ color: 'var(--danger)' }}>
              {tr('提取码不正确，请重新输入', 'Incorrect password, please try again')}
            </p>
          )}
          <div className="mt-4 flex gap-2">
            <input
              type="text"
              value={pwd}
              onChange={(e) => setPwd(e.target.value)}
              placeholder={tr('输入提取码', 'Enter password')}
              autoFocus
              className="h-9 flex-1 rounded-xl px-3 text-[0.8125rem] outline-none"
              style={{
                background: 'var(--bg-subtle)',
                border: '1px solid var(--border-strong)',
                color: 'var(--text-primary)',
              }}
            />
            <button
              type="submit"
              disabled={loadingDir || !pwd.trim()}
              className="rounded-xl px-4 text-[0.8125rem] font-semibold disabled:opacity-45"
              style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
            >
              {loadingDir ? tr('验证中…', 'Unlocking…') : tr('解锁', 'Unlock')}
            </button>
          </div>
        </form>
      ) : isPan ? (
        /* Pan / BT File Tree */
        <div className="space-y-3">
          {/* Breadcrumbs + Select All */}
          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 flex-wrap items-center gap-1 text-[0.75rem]">
              {crumbs.map((c, idx) => (
                <React.Fragment key={`${c.id}-${idx}`}>
                  {idx > 0 && <ChevronRight className="h-3.5 w-3.5 opacity-45" />}
                  <button
                    type="button"
                    onClick={() => enterDir(c.id, c.name, idx)}
                    className="max-w-[160px] truncate rounded px-1.5 py-0.5 transition-colors hover:bg-[var(--bg-subtle-hover)]"
                    style={{
                      color: idx === crumbs.length - 1 ? 'var(--text-primary)' : 'var(--text-secondary)',
                      fontWeight: idx === crumbs.length - 1 ? 600 : 400,
                    }}
                  >
                    {c.name}
                  </button>
                </React.Fragment>
              ))}
            </div>
            <button
              type="button"
              onClick={() => {
                if (selectedIds.size === entries.length) setSelectedIds(new Set());
                else setSelectedIds(new Set(entries.map((e) => e.id)));
              }}
              className="shrink-0 rounded-lg px-2 py-1 text-[0.75rem] hover:bg-[var(--bg-subtle-hover)]"
              style={{ color: 'var(--accent)' }}
            >
              {selectedIds.size === entries.length ? tr('取消全选', 'Deselect All') : tr('全选', 'Select All')}
            </button>
          </div>

          {loadingDir ? (
            <div className="flex items-center justify-center py-14">
              <Loader2 className="h-5 w-5 animate-spin" style={{ color: 'var(--accent)' }} />
            </div>
          ) : entries.length === 0 ? (
            <p className="py-14 text-center text-[0.78125rem]" style={{ color: 'var(--text-muted)' }}>
              {tr('该目录为空', 'Empty folder')}
            </p>
          ) : (
            <div className="space-y-1">
              {entries.map((entry) => {
                const checked = selectedIds.has(entry.id);
                return (
                  <div
                    key={entry.id}
                    className="flex items-center gap-2.5 rounded-xl px-3 py-2 transition-colors hover:bg-[var(--bg-subtle)]"
                  >
                    <button
                      type="button"
                      onClick={() => togglePanSelect(entry.id)}
                      className="shrink-0"
                      style={{ color: checked ? 'var(--accent)' : 'var(--text-muted)' }}
                    >
                      {checked ? <CheckSquare className="h-4 w-4" /> : <Square className="h-4 w-4" />}
                    </button>
                    {entry.isDir ? (
                      <Folder className="h-4 w-4 shrink-0" style={{ color: 'var(--accent)' }} />
                    ) : (
                      <File className="h-4 w-4 shrink-0" style={{ color: 'var(--text-muted)' }} />
                    )}
                    <button
                      type="button"
                      onClick={() =>
                        entry.isDir ? enterDir(entry.id, entry.name) : togglePanSelect(entry.id)
                      }
                      className="min-w-0 flex-1 truncate text-left text-[0.8125rem]"
                      style={{ color: 'var(--text-primary)' }}
                    >
                      {entry.name}
                    </button>
                    {!entry.isDir && entry.size > 0 && (
                      <span className="shrink-0 text-[0.71875rem] tabular-nums" style={{ color: 'var(--text-muted)' }}>
                        {formatBytes(entry.size)}
                      </span>
                    )}
                    {entry.isDir && (
                      <ChevronRight className="h-3.5 w-3.5 shrink-0 opacity-45" />
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      ) : data?.mode === 'telegram' ? (
        /* Telegram Channel Picker */
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              {TG_KINDS.map((k) => {
                const count = data.counts?.[k.id] || 0;
                const active = tgKind === k.id;
                return (
                  <button
                    key={k.id}
                    type="button"
                    onClick={() => handleScanTg(k.id, 100)}
                    className="rounded-lg px-2.5 py-1 text-[0.75rem] font-medium transition-colors"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'var(--bg-subtle)',
                      color: active ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    {tr(k.zh, k.en)} {count > 0 ? `(${count})` : ''}
                  </button>
                );
              })}
            </div>
            {tgItems.length > 0 && (
              <button
                type="button"
                onClick={() => {
                  if (tgSelected.size === tgItems.length) setTgSelected(new Set());
                  else setTgSelected(new Set(tgItems.map((i) => i.id)));
                }}
                className="text-[0.75rem]"
                style={{ color: 'var(--accent)' }}
              >
                {tgSelected.size === tgItems.length ? tr('取消全选', 'Deselect All') : tr('全选', 'Select All')}
              </button>
            )}
          </div>

          {data.postError && (
            <p className="text-[0.75rem]" style={{ color: 'var(--warning)' }}>
              {data.postError}
            </p>
          )}

          {tgScanning ? (
            <div className="flex items-center justify-center gap-2 py-14 text-[0.78125rem]" style={{ color: 'var(--text-muted)' }}>
              <Loader2 className="h-4 w-4 animate-spin" style={{ color: 'var(--accent)' }} />
              <span>{tr('正在扫描频道媒体…', 'Scanning channel media…')}</span>
            </div>
          ) : tgItems.length === 0 ? (
            <div className="py-12 text-center">
              <p className="text-[0.78125rem]" style={{ color: 'var(--text-muted)' }}>
                {tr('点击上方分类开始扫描该频道的媒体文件', 'Choose a category above to scan channel media')}
              </p>
              <button
                type="button"
                onClick={() => handleScanTg(tgKind, 100)}
                className="mt-3 rounded-xl px-4 py-1.5 text-[0.78125rem] font-semibold"
                style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
              >
                {(() => {
                  const k = TG_KINDS.find((x) => x.id === tgKind);
                  return tr(`扫描最近 100 条${k?.zh || ''}`, `Scan latest 100 ${k?.en || 'items'}`);
                })()}
              </button>
            </div>
          ) : (
            <div className="space-y-1.5">
              {tgItems.map((it) => {
                const checked = tgSelected.has(it.id);
                return (
                  <button
                    key={it.id}
                    type="button"
                    onClick={() => toggleTgSelect(it.id)}
                    className="flex w-full items-center gap-3 rounded-xl px-3 py-2 text-left transition-colors hover:bg-[var(--bg-subtle)]"
                  >
                    <span style={{ color: checked ? 'var(--accent)' : 'var(--text-muted)' }}>
                      {checked ? <CheckSquare className="h-4 w-4" /> : <Square className="h-4 w-4" />}
                    </span>
                    {it.thumb && (
                      <img src={it.thumb} alt="" className="h-9 w-12 shrink-0 rounded-lg object-cover" />
                    )}
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                        {it.title || it.name}
                      </p>
                      <p className="text-[0.71875rem] tabular-nums" style={{ color: 'var(--text-muted)' }}>
                        {formatBytes(it.size)} {it.duration ? `· ${formatDuration(it.duration)}` : ''}
                      </p>
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      ) : null}
    </ModalDialog>
  );
};
