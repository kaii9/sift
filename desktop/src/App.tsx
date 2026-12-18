import React, { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AnimatePresence, motion } from 'framer-motion';
import { getCurrentWebview } from '@tauri-apps/api/webview';
import { ArrowDownToLine, Library, Link2, Loader2 } from 'lucide-react';
import type {
  AppSettings,
  BiliAccount,
  BootstrapData,
  GDriveJob,
  HistoryFacets,
  HistoryRow,
  LanguageMode,
  MediaTask,
  NavTab,
  PanAccountView,
  PanTask,
  ParsedCollection,
  ParsedVideo,
  SiteLoginItem,
  TgStatus,
  ThemeMode,
  ToastItem,
} from './types';
import {
  getEngineStatus,
  isTauri,
  isWebRemote,
  listenHotkeyParse,
  listenMediaEvents,
  listenPanEvents,
  mediaRpc,
  notifyWindowReady,
  panRpc,
  pickFile,
  readClipboard,
  readTextFile,
  sendSystemNotification,
  setAlwaysOnTop,
  setCloseToTray,
  setMiniMode,
  setNativeTheme,
  WEB_UNAUTHORIZED_EVENT,
  webAuthStatus,
  webLogout,
  writeClipboard,
} from './lib/ipc';
import { VIEW_TRANSITION } from './lib/motion';
import { inferDirectContentType, providerLabel } from './lib/format';
import { I18nProvider } from './lib/i18n';
import { buildRecentTasks, mergeMediaTask } from './lib/tasks';
import { detectBatch, errorMessage, useLinkBatch } from './lib/linkBatch';
import { LinkBatchList } from './components/LinkBatchList';
import { seedThumbCache } from './components/MediaThumb';
import { AmbientBackground } from './components/AmbientBackground';
import { Header } from './components/Header';
import { MiniView } from './components/MiniView';
import { useResultSelection } from './components/ResultSelection';
import { CaptureView, type ClipboardHint, type FailedParse, type PendingParse } from './components/CaptureView';
import type { TransferBatchSelection, TransferBatchSelectionAction } from './components/TransfersView';
import type { LibraryFilter } from './components/LibraryView';
import type { PanLinkObj, PanOpenData, ShareModalPayload } from './components/ShareModal';
import type { CommentProgressState, PanCaptchaItem, SniffSessionState } from './components/ToolModals';
import { ToastStack } from './components/ToastStack';

const TransfersView = lazy(() =>
  import('./components/TransfersView').then((m) => ({ default: m.TransfersView })),
);
const LibraryView = lazy(() =>
  import('./components/LibraryView').then((m) => ({ default: m.LibraryView })),
);
const ShareModal = lazy(() =>
  import('./components/ShareModal').then((m) => ({ default: m.ShareModal })),
);
const CollectionModal = lazy(() =>
  import('./components/CollectionModal').then((m) => ({ default: m.CollectionModal })),
);
const ClipModal = lazy(() =>
  import('./components/ToolModals').then((m) => ({ default: m.ClipModal })),
);
const CommentModal = lazy(() =>
  import('./components/ToolModals').then((m) => ({ default: m.CommentModal })),
);
const SniffModal = lazy(() =>
  import('./components/ToolModals').then((m) => ({ default: m.SniffModal })),
);
const CaptchaModal = lazy(() =>
  import('./components/ToolModals').then((m) => ({ default: m.CaptchaModal })),
);
const AccountsModal = lazy(() =>
  import('./components/AccountsModal').then((m) => ({ default: m.AccountsModal })),
);
const SettingsModal = lazy(() =>
  import('./components/SettingsModal').then((m) => ({ default: m.SettingsModal })),
);
const ModalDialog = lazy(() =>
  import('./components/ModalDialog').then((m) => ({ default: m.ModalDialog })),
);
const WebAuthGate = lazy(() =>
  import('./components/WebAuthGate').then((m) => ({ default: m.WebAuthGate })),
);
const WebMediaPreviewModal = lazy(() =>
  import('./components/WebMediaPreviewModal').then((m) => ({ default: m.WebMediaPreviewModal })),
);

interface HistoryClearScope {
  category: LibraryFilter;
  source: string;
  search: string;
}

interface PendingDeleteTarget {
  title: string;
  path: string;
  packageDir?: string;
  onDeleteRecordOnly: () => Promise<boolean>;
  onDeleteWithFile: () => Promise<boolean>;
}

function readInitialSettings(): AppSettings {
  let theme: ThemeMode = 'system';
  let language: LanguageMode = 'zh';
  let dark_oled = false;
  let font_scale = 100;
  try {
    const t = localStorage.getItem('sift-theme');
    if (t === 'light' || t === 'dark' || t === 'system') theme = t;
    const l = localStorage.getItem('sift-lang');
    if (l === 'zh' || l === 'en') language = l;
    dark_oled = localStorage.getItem('sift-oled') === '1';
    const sc = Number(localStorage.getItem('sift-font-scale') || '100');
    if (sc >= 85 && sc <= 130) font_scale = sc;
  } catch {
    // ignore storage errors
  }
  return { ...DEFAULT_SETTINGS, theme, language, dark_oled, font_scale };
}

const DEFAULT_SETTINGS: AppSettings = {
  download_dir: '',
  max_concurrent: 3,
  fragment_threads: 4,
  connections: 8,
  speed_limit_kbps: 0,
  filename_template: 'title_quality',
  codec_preference: 'compat',
  proxy: '',
  cookie_mode: 'none',
  cookie_browser: 'firefox',
  cookie_file: '',
  auto_parse_clipboard: true,
  save_cover: false,
  embed_cover: true,
  subfolder: 'none',
  notify_done: true,
  notify_sound: true,
  open_dir_when_done: false,
  save_danmaku: true,
  burn_danmaku: true,
  danmaku_fps: 60,
  danmaku_4k_60: true,
  keep_original: false,
  close_to_tray: true,
  hotkey: 'Ctrl+Option+D',
  check_core_update: true,
  auto_core_update: true,
  core_channel: 'stable',
  show_hdr: true,
  cloud_upload: false,
  cloud_keep_local: true,
  check_app_update: true,
  save_subs: true,
  sub_langs: 'zh_orig',
  yt_api_key: '',
  font_scale: 100,
  dark_oled: false,
  theme: 'system',
  language: 'zh',
  preset: 'pick',
};

function applyThemeToDocument(theme: ThemeMode, oled: boolean) {
  const root = document.documentElement;
  const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
  const sysDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
  const resolved = theme === 'system' ? (sysDark ? 'dark' : 'light') : theme;

  if (meta) {
    meta.setAttribute('content', theme === 'system' ? 'light dark' : theme);
  }
  root.dataset.theme = resolved;
  if (oled) root.dataset.oled = 'true';
  else delete root.dataset.oled;

  try {
    localStorage.setItem('sift-theme', theme);
    localStorage.setItem('sift-oled', oled ? '1' : '0');
  } catch {
    // ignore storage quota errors
  }
  setNativeTheme(theme).catch(() => {});
}

export function App() {
  const [tab, setTab] = useState<NavTab>('capture');
  const [bootstrap, setBootstrap] = useState<BootstrapData | null>(null);
  const [settings, setSettings] = useState<AppSettings>(readInitialSettings);

  // Capture view state
  const [input, setInput] = useState('');
  const [pending, setPending] = useState<PendingParse[]>([]);
  const [videos, setVideos] = useState<ParsedVideo[]>([]);
  const [errors, setErrors] = useState<FailedParse[]>([]);
  const [failedAdds, setFailedAdds] = useState<Array<{ video: ParsedVideo; optionIndex: number; error: string }>>([]);
  const [retryingAdds, setRetryingAdds] = useState(false);
  const [clipboardHint, setClipboardHint] = useState<ClipboardHint | null>(null);
  const lastClipSeen = useRef('');

  // Transfers state (unified engine + GDrive)
  const [mediaTasks, setMediaTasks] = useState<MediaTask[]>([]);
  const [panTasks, setPanTasks] = useState<PanTask[]>([]);
  const [panTotalSpeed, setPanTotalSpeed] = useState(0);
  const [gdriveJobs, setGdriveJobs] = useState<GDriveJob[]>([]);
  const [highlightTaskId, setHighlightTaskId] = useState<string | null>(null);

  // Library & Capture recent persisted history state
  const [libFilter, setLibFilter] = useState<LibraryFilter>('all');
  const [libSource, setLibSource] = useState<string>('all');
  const [libSearch, setLibSearch] = useState('');
  const [libRows, setLibRows] = useState<HistoryRow[]>([]);
  const [libFacets, setLibFacets] = useState<HistoryFacets | null>(null);
  const [parseFacets, setParseFacets] = useState<HistoryFacets | null>(null);
  const [libLoading, setLibLoading] = useState(false);
  const [recentDownloads, setRecentDownloads] = useState<HistoryRow[]>([]);
  const [recentParses, setRecentParses] = useState<HistoryRow[]>([]);
  const [pendingDelete, setPendingDelete] = useState<PendingDeleteTarget | null>(null);
  const [deletingBusy, setDeletingBusy] = useState(false);
  const [historyClear, setHistoryClear] = useState<{ scope: HistoryClearScope; ids: number[] } | null>(null);
  const [clearing, setClearing] = useState(false);

  // Account states
  const [biliAccount, setBiliAccount] = useState<BiliAccount>({ loggedIn: false });
  const [siteLogins, setSiteLogins] = useState<SiteLoginItem[]>([]);
  const [panAccounts, setPanAccounts] = useState<PanAccountView[]>([]);
  const [tgStatus, setTgStatus] = useState<TgStatus>({});
  const [gdriveState, setGdriveState] = useState({ available: false, connected: false, email: '' });

  // Modals
  const [shareModal, setShareModal] = useState<ShareModalPayload | null>(null);
  const [collectionModal, setCollectionModal] = useState<ParsedCollection | null>(null);
  const [clipTarget, setClipTarget] = useState<{ video: ParsedVideo; optionIndex: number } | null>(null);
  const [commentVideo, setCommentVideo] = useState<ParsedVideo | null>(null);
  const [commentProgress, setCommentProgress] = useState<CommentProgressState | null>(null);
  const [sniffSession, setSniffSession] = useState<SniffSessionState | null>(null);
  const [captchaItem, setCaptchaItem] = useState<PanCaptchaItem | null>(null);
  const [accountsModal, setAccountsModal] = useState<{
    open: boolean;
    tab?: 'bili' | 'sites' | 'pan' | 'telegram' | 'gdrive';
    siteUrl?: string;
  }>({ open: false });
  const [settingsModal, setSettingsModal] = useState<{
    open: boolean;
    tab?: 'appearance' | 'download' | 'network' | 'bots' | 'core';
  }>({ open: false });

  // Toasts & window presentation state
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const [draggingFile, setDraggingFile] = useState(false);
  const [alwaysOnTop, setAlwaysOnTopState] = useState(false);
  const [miniMode, setMiniModeState] = useState(false);

  // Remote Web / Mobile PWA auth & inline preview state
  const isWeb = isWebRemote();
  const [webAuth, setWebAuth] = useState<'checking' | 'unauthed' | 'authed'>(() =>
    isTauri() ? 'authed' : 'checking',
  );
  const [webTrustedTailscale, setWebTrustedTailscale] = useState(false);
  const [webAuthError, setWebAuthError] = useState('');
  const [previewTarget, setPreviewTarget] = useState<{ historyId: number; title?: string } | null>(null);
  const handledShareQueryRef = useRef(false);
  const engineReady = !isWeb || webAuth === 'authed';

  const lang: LanguageMode = settings.language === 'en' ? 'en' : 'zh';
  const tr = useCallback((zh: string, en: string) => (lang === 'en' ? en : zh), [lang]);

  // Persist language & keep <html lang> in sync
  useEffect(() => {
    document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN';
    try {
      localStorage.setItem('sift-lang', lang);
    } catch {
      // ignore storage errors
    }
  }, [lang]);

  const notify = useCallback(
    (tone: ToastItem['tone'], title: string, detail?: string) => {
      const id = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
      setToasts((prev) => [...prev.slice(-3), { id, tone, title, detail }]);
    },
    [],
  );

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  // Reveal native window only after first painted frame + sky WebP decode (zero blank flash)
  useEffect(() => {
    if (!isTauri()) return;
    let revealed = false;
    const reveal = () => {
      if (revealed) return;
      revealed = true;
      requestAnimationFrame(() => {
        requestAnimationFrame(() => {
          notifyWindowReady().catch(() => {});
        });
      });
    };
    const timer = window.setTimeout(reveal, 160);
    const resolved = document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light';
    const img = new Image();
    img.src = resolved === 'dark' ? '/assets/sky-dark.webp' : '/assets/sky-light.webp';
    const done = () => {
      window.clearTimeout(timer);
      reveal();
    };
    if (img.complete) {
      done();
    } else if (typeof img.decode === 'function') {
      img.decode().then(done, done);
    } else {
      img.onload = done;
      img.onerror = done;
    }
    return () => window.clearTimeout(timer);
  }, []);

  // Theme application, system listener & cross-window storage sync
  useEffect(() => {
    applyThemeToDocument(settings.theme, settings.dark_oled);
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => {
      if (settings.theme === 'system') applyThemeToDocument('system', settings.dark_oled);
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key === 'sift-theme' || e.key === 'sift-oled') {
        const nextTheme = (localStorage.getItem('sift-theme') as ThemeMode) || settings.theme;
        const nextOled = localStorage.getItem('sift-oled') === '1';
        applyThemeToDocument(nextTheme, nextOled);
      }
    };
    mq.addEventListener('change', onChange);
    window.addEventListener('storage', onStorage);
    return () => {
      mq.removeEventListener('change', onChange);
      window.removeEventListener('storage', onStorage);
    };
  }, [settings.theme, settings.dark_oled]);

  // Apply root font scale (85% ~ 130%) smoothly and persist for FOUC-free boot
  useEffect(() => {
    const clamped = Math.min(130, Math.max(85, Math.round(settings.font_scale || 100)));
    document.documentElement.style.setProperty('--font-scale', String(clamped / 100));
    try {
      localStorage.setItem('sift-font-scale', String(clamped));
    } catch {
      // ignore storage errors
    }
  }, [settings.font_scale]);

  // Check remote Web session on mount and subscribe to 401 expiry events
  useEffect(() => {
    if (!isWeb) return;
    let active = true;
    const onUnauthorized = () => {
      if (!active) return;
      setWebAuth('unauthed');
    };
    window.addEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);
    webAuthStatus()
      .then((st) => {
        if (!active) return;
        setWebAuthError('');
        setWebTrustedTailscale(Boolean(st.trustedTailscale));
        setWebAuth(st.authenticated ? 'authed' : 'unauthed');
      })
      .catch((err) => {
        if (!active) return;
        setWebAuthError(err instanceof Error ? err.message : '');
        setWebAuth('unauthed');
      });
    return () => {
      active = false;
      window.removeEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);
    };
  }, [isWeb]);

  // Refresh accounts across both engines
  const refreshAccounts = useCallback(async () => {
    if (!engineReady) return;
    mediaRpc<BiliAccount>('biliAccount', { live: true })
      .then(setBiliAccount)
      .catch(() => {});
    mediaRpc<SiteLoginItem[]>('siteLoginList')
      .then(setSiteLogins)
      .catch(() => {});
    mediaRpc<{ available: boolean; connected: boolean; email: string; jobs: GDriveJob[] }>('gdriveStatus')
      .then((g) => {
        setGdriveState({ available: g.available, connected: g.connected, email: g.email });
        setGdriveJobs(g.jobs || []);
      })
      .catch(() => {});
    panRpc<PanAccountView[]>('accounts')
      .then((a) => setPanAccounts(a || []))
      .catch(() => {});
    panRpc<TgStatus>('tgStatus')
      .then((st) => setTgStatus(st || {}))
      .catch(() => {});
  }, [engineReady]);

  // Refresh persisted recent parse & download records + Library facets
  const refreshRecentHistory = useCallback(() => {
    if (!engineReady) return;
    mediaRpc<HistoryRow[]>('historyList', { limit: 80 })
      .then((rows) => setRecentDownloads(Array.isArray(rows) ? rows : []))
      .catch(() => {});
    mediaRpc<HistoryRow[]>('historyParses', { limit: 12 })
      .then((rows) => setRecentParses(Array.isArray(rows) ? rows : []))
      .catch(() => {});
    mediaRpc<HistoryFacets>('historyFacets', { isParse: false })
      .then((f) => f && setLibFacets(f))
      .catch(() => {});
    mediaRpc<HistoryFacets>('historyFacets', { isParse: true })
      .then((f) => f && setParseFacets(f))
      .catch(() => {});
  }, [engineReady]);

  // Load library rows with category + sub-source filtering
  const loadLibrary = useCallback(
    async (filterVal = libFilter, searchVal = libSearch, sourceVal = libSource) => {
      if (!engineReady) return;
      setLibLoading(true);
      try {
        const sourceArg = sourceVal && sourceVal !== 'all' ? sourceVal : undefined;
        if (filterVal === 'parses') {
          const rows = await mediaRpc<HistoryRow[]>('historyParses', {
            search: searchVal,
            source: sourceArg,
            limit: 300,
          });
          setLibRows(rows || []);
        } else {
          const kind = filterVal === 'all' ? undefined : filterVal;
          const rows = await mediaRpc<HistoryRow[]>('historyList', {
            search: searchVal,
            kind,
            source: sourceArg,
            limit: 300,
          });
          setLibRows(rows || []);
        }
      } catch {
        // ignore transient errors
      } finally {
        setLibLoading(false);
      }
    },
    [engineReady, libFilter, libSearch, libSource],
  );

  // Re-verify disk existence for completed tasks & history (keeps record, marks "文件被移动" if externally deleted)
  const mediaTasksRef = useRef<MediaTask[]>([]);
  const panTasksRef = useRef<PanTask[]>([]);
  const libRowsRef = useRef<HistoryRow[]>([]);
  const recentDownloadsRef = useRef<HistoryRow[]>([]);
  mediaTasksRef.current = mediaTasks;
  panTasksRef.current = panTasks;
  libRowsRef.current = libRows;
  recentDownloadsRef.current = recentDownloads;

  const refreshFileStates = useCallback(() => {
    if (!engineReady) return;
    const paths = new Set<string>();
    for (const t of mediaTasksRef.current) {
      if ((t.status === 'done' || t.status === 'exists') && t.filepath) paths.add(t.filepath);
    }
    for (const t of panTasksRef.current) {
      if (t.status === 'completed' && t.filePath) paths.add(t.filePath);
    }
    if (paths.size > 0) {
      mediaRpc<Record<string, boolean>>('checkPaths', { paths: Array.from(paths) })
        .then((res) => {
          if (!res) return;
          setMediaTasks((prev) =>
            prev.map((t) =>
              t.filepath && res[t.filepath] !== undefined ? { ...t, fileExists: res[t.filepath] } : t,
            ),
          );
          setPanTasks((prev) =>
            prev.map((t) =>
              t.filePath && res[t.filePath] !== undefined ? { ...t, fileExists: res[t.filePath] } : t,
            ),
          );
        })
        .catch(() => {});
    }
    refreshRecentHistory();
  }, [refreshRecentHistory]);

  const markPathMissing = useCallback((missingPath: string) => {
    if (!missingPath) return;
    setMediaTasks((prev) =>
      prev.map((t) => (t.filepath === missingPath ? { ...t, fileExists: false } : t)),
    );
    setPanTasks((prev) =>
      prev.map((t) => (t.filePath === missingPath || t.saveDir === missingPath ? { ...t, fileExists: false } : t)),
    );
    setRecentDownloads((prev) =>
      prev.map((r) => (r.filepath === missingPath ? { ...r, exists: false } : r)),
    );
    setLibRows((prev) =>
      prev.map((r) => (r.filepath === missingPath ? { ...r, exists: false } : r)),
    );
  }, []);

  const openRemotePreviewForPath = useCallback(
    async (path: string) => {
      const matchedRow =
        libRowsRef.current.find((r) => r.filepath === path || r.packageDir === path) ||
        recentDownloadsRef.current.find((r) => r.filepath === path || r.packageDir === path);
      if (matchedRow?.id) {
        setPreviewTarget({ historyId: matchedRow.id, title: matchedRow.title });
        return;
      }
      const matchedMedia = mediaTasksRef.current.find((t) => t.filepath === path || t.packageDir === path);
      if (matchedMedia?.historyId) {
        setPreviewTarget({ historyId: matchedMedia.historyId, title: matchedMedia.title });
        return;
      }
      const matchedPan = panTasksRef.current.find(
        (t) => t.filePath === path || t.packageDir === path || t.saveDir === path,
      );
      try {
        const res = await mediaRpc<{ id: number }>('resolveFileId', {
          vkey: matchedPan ? `pan:${matchedPan.provider}:${matchedPan.id}` : '',
          filepath: path,
        });
        if (res?.id > 0) {
          setPreviewTarget({ historyId: res.id, title: matchedMedia?.title || matchedPan?.name });
          return;
        }
      } catch {
        // fall through to missing notice
      }
      markPathMissing(path);
      notify(
        'warning',
        tr('文件不可预览或已被移动', 'File unavailable or moved'),
        tr('请先在资料库中确认该记录对应的文件存在', 'Check that the downloaded file still exists on the host'),
      );
    },
    [markPathMissing, notify, tr],
  );

  const handleOpenPath = useCallback(
    async (path: string) => {
      if (isWeb) {
        await openRemotePreviewForPath(path);
        return;
      }
      try {
        await mediaRpc('openPath', { path });
      } catch {
        markPathMissing(path);
        notify('warning', tr('文件已被移动或删除', 'File was moved or deleted'), tr('已保留软件中的下载记录', 'Download record was kept'));
      }
    },
    [isWeb, openRemotePreviewForPath, markPathMissing, notify, tr],
  );

  const handleRevealPath = useCallback(
    async (path: string) => {
      if (isWeb) {
        await openRemotePreviewForPath(path);
        return;
      }
      try {
        await mediaRpc('revealPath', { path });
      } catch {
        markPathMissing(path);
        notify('warning', tr('文件已被移动或删除', 'File was moved or deleted'), tr('已保留软件中的下载记录', 'Download record was kept'));
      }
    },
    [isWeb, openRemotePreviewForPath, markPathMissing, notify, tr],
  );

  const handleCopyLink = useCallback(
    async (url: string) => {
      try {
        await writeClipboard(url);
        lastClipSeen.current = url;
        setClipboardHint(null);
        notify('success', tr('链接已复制', 'Link copied'));
      } catch (error) {
        notify('error', tr('复制链接失败', 'Could not copy link'), error instanceof Error ? error.message : String(error));
      }
    },
    [notify, tr],
  );

  // Initial bootstrap (runs in Tauri immediately and in Web mode once authenticated)
  useEffect(() => {
    if (!engineReady) return;
    let mounted = true;
    (async () => {
      try {
        const data = await mediaRpc<BootstrapData>('bootstrap', {}, 30);
        if (!mounted) return;
        setBootstrap(data);
        setSettings((prev) => ({
          ...DEFAULT_SETTINGS,
          ...prev,
          ...data.settings,
          language: data.settings.language === 'en' ? 'en' : 'zh',
        }));
        setMediaTasks((prev) => [...(data.tasks || [])].reverse().reduce(mergeMediaTask, prev));
        setSiteLogins(data.siteLogins || []);
        setGdriveState({
          available: data.gdrive.available,
          connected: data.gdrive.connected,
          email: data.gdrive.email,
        });
        setGdriveJobs(data.gdrive.jobs || []);
        if (!isWeb) {
          setCloseToTray(data.settings.close_to_tray).catch(() => {});
        }

        // Sync Telegram proxy if configured
        const effProxy = data.settings.proxy || data.systemProxy || '';
        panRpc('tgConfig', { proxy: effProxy }).catch(() => {});

        // Load Pan tasks, accounts & persisted recent history
        panRpc<PanTask[]>('listTasks')
          .then((list) => mounted && setPanTasks(list || []))
          .catch(() => {});
        refreshAccounts();
        refreshRecentHistory();
      } catch (e) {
        const st = await getEngineStatus();
        notify('error', '初始化解析内核失败', st.mediaError || (e instanceof Error ? e.message : String(e)));
      }
    })();
    return () => {
      mounted = false;
    };
  }, [engineReady, isWeb, notify, refreshAccounts, refreshRecentHistory]);

  // Reload library whenever tab/filter/source/search changes
  useEffect(() => {
    if (tab !== 'library') return;
    const t = window.setTimeout(() => {
      loadLibrary(libFilter, libSearch, libSource);
      refreshRecentHistory();
    }, 100);
    return () => window.clearTimeout(t);
  }, [tab, libFilter, libSearch, libSource, loadLibrary, refreshRecentHistory]);

  const settingsRef = useRef<AppSettings>(settings);
  settingsRef.current = settings;

  const addDirect = useCallback(async (url: string) => {
    const res = await panRpc<{ added?: PanTask[]; errors?: string[] }>('addDirect', {
      urls: [url],
      saveDir: settingsRef.current.download_dir,
    });
    const task = res.added?.[0];
    if (!task) throw new Error(res.errors?.[0] || tr('直链添加失败', 'Could not queue the direct link'));
    void mediaRpc('recordPanParse', {
      pkey: `direct:${url}`,
      title: task.name || url,
      platform: '直链',
      url,
      count: 1,
      contentType: inferDirectContentType(task.name || url),
    }).then(refreshRecentHistory).catch(() => {});
    notify('success', tr('已加入下载队列', 'Added to downloads'), task.name);
  }, [notify, refreshRecentHistory, tr]);

  const startBatchVideo = useCallback(async (url: string, id: string) => {
    // A retry replaces the previous error for this URL only.
    setErrors(prev => prev.some(e => e.url === url) ? prev.filter(e => e.url !== url) : prev);
    setPending((prev) => {
      if (prev.some((item) => item.url === url)) return prev;
      return [{ id, url, status: tr('正在解析链接…', 'Parsing link…') }, ...prev];
    });
    try {
      await mediaRpc('parse', { urls: [url] });
    } catch (error) {
      setPending((prev) => prev.filter((item) => item.id !== id));
      throw error;
    }
  }, [tr]);

  const modeChange = useRef<Promise<boolean> | null>(null);
  const [resizing, setResizing] = useState(false);

  const switchMode = useCallback(async (next: boolean) => {
    const animate = !window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    // Change the layout as the native window crosses the full view's minimum
    // dimensions, so its toolbar never gets squeezed into a compact frame.
    const fullSize = window.matchMedia('(min-width: 840px) and (min-height: 560px)');
    const swapLayout = () => {
      if (fullSize.matches !== next) setMiniModeState(next);
    };
    if (animate) {
      setResizing(true);
      fullSize.addEventListener('change', swapLayout);
    }
    try {
      const applied = await setMiniMode(next, animate);
      setMiniModeState(applied);
      return applied;
    } catch (error) {
      setMiniModeState(!next);
      throw error;
    } finally {
      fullSize.removeEventListener('change', swapLayout);
      setResizing(false);
      modeChange.current = null;
    }
  }, []);

  const expandForShare = useCallback(async () => {
    const compact = modeChange.current ? await modeChange.current : miniMode;
    if (!compact) return;
    const applied = await (modeChange.current ??= switchMode(false));
    if (applied) throw new Error(tr('请切换到主窗口后重试', 'Switch to the main window and retry'));
  }, [miniMode, switchMode, tr]);

  const batch = useLinkBatch({
    blocked: Boolean(shareModal || collectionModal || accountsModal.open),
    expand: expandForShare,
    startVideo: startBatchVideo,
    addDirect,
    refreshHistory: refreshRecentHistory,
  });
  const { enqueue: enqueueBatch, resolveVideo: resolveBatchVideo, patch: patchBatch } = batch;

  const refreshOpenLibrary = useRef(() => {});
  refreshOpenLibrary.current = () => {
    if (tab === 'library') void loadLibrary();
  };
  const panCompletionNotices = useRef(new Set<string>());

  // Subscribe to Media & Pan sidecar / SSE events
  useEffect(() => {
    if (!engineReady) return;
    const unlisteners: Array<() => void> = [];
    let disposed = false;
    const trackListener = (unlisten: () => void) => {
      if (disposed) unlisten();
      else unlisteners.push(unlisten);
    };

    listenMediaEvents(({ event, data }) => {
      const d = (data || {}) as Record<string, unknown>;
      if (event === 'ready') {
        setMediaTasks([]);
        void mediaRpc<MediaTask[]>('taskList').then((tasks) => {
          if (!disposed) setMediaTasks((prev) => [...(tasks || [])].reverse().reduce(mergeMediaTask, prev));
        }).catch((error) => {
          if (!disposed) notify('error', tr('读取媒体任务失败', 'Could not load media tasks'), errorMessage(error));
        });
        refreshRecentHistory();
        refreshOpenLibrary.current();
      } else if (event === 'parseStatus') {
        if (d.readOnly || d.isolated) return;
        const url = String(d.url || '');
        const text = String(d.text || '');
        setPending((prev) => prev.map((p) => (p.url === url ? { ...p, status: text } : p)));
      } else if (event === 'parseResult') {
        if (d.readOnly || d.isolated) return;
        const url = String(d.url || '');
        const video = d.video as ParsedVideo;
        resolveBatchVideo(url);
        setPending((prev) => prev.filter((p) => p.url !== url));
        setVideos((prev) => [video, ...prev.filter((v) => v.videoId !== video.videoId)]);
        refreshRecentHistory();
      } else if (event === 'parseCollection') {
        if (d.readOnly || d.isolated) return;
        const url = String(d.url || '');
        const col = d.collection as ParsedCollection;
        resolveBatchVideo(url);
        setPending((prev) => prev.filter((p) => p.url !== url));
        setCollectionModal(col);
        refreshRecentHistory();
      } else if (event === 'directFileDetected') {
        if (d.readOnly || d.isolated) return;
        const url = String(d.url || '');
        setPending((prev) => prev.filter((p) => p.url !== url));
        if (url) {
          const id = resolveBatchVideo(url, undefined, true);
          void addDirect(url).then(() => {
            if (id) patchBatch(id, 'done');
          }).catch((error) => {
            if (id) patchBatch(id, 'failed', errorMessage(error));
            notify('error', tr('添加直链下载失败', 'Failed to queue direct link'), errorMessage(error));
          });
        }
      } else if (event === 'parseError') {
        if (d.readOnly || d.isolated) return;
        const url = String(d.url || '');
        resolveBatchVideo(url, String(d.message || tr('解析失败', 'Parsing failed')));
        setPending((prev) => prev.filter((p) => p.url !== url));
        setErrors((prev) => [
          {
            id: `err-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            url,
            message: String(d.message || '解析失败'),
            needsLogin: Boolean(d.needsLogin),
            looksOutdated: Boolean(d.looksOutdated),
            sniffable: Boolean(d.sniffable),
          },
          ...prev,
        ]);
      } else if (event === 'taskUpdate') {
        const task = d.task as MediaTask;
        setMediaTasks((prev) => mergeMediaTask(prev, task));
      } else if (event === 'taskDone') {
        const task = d.task as MediaTask;
        const isEnNow = settingsRef.current.language === 'en';
        notify('success', isEnNow ? 'Download complete' : '下载完成', task.title);
        if (settingsRef.current.notify_done) {
          void sendSystemNotification(isEnNow ? 'Sift · Download Complete' : 'Sift · 下载完成', task.title);
        }
        refreshRecentHistory();
        refreshOpenLibrary.current();
      } else if (event === 'historyChanged') {
        refreshRecentHistory();
        refreshOpenLibrary.current();
      } else if (event === 'sniffUpdate') {
        setSniffSession({
          sniffId: String(d.sniffId || ''),
          url: String(d.url || ''),
          stage: String(d.stage || ''),
          resources: (d.resources as SniffSessionState['resources']) || [],
          done: Boolean(d.done),
          error: String(d.error || ''),
        });
      } else if (event === 'commentProgress') {
        setCommentProgress({
          jobId: String(d.jobId || ''),
          phase: String(d.phase || ''),
          done: Number(d.done || 0),
          total: Number(d.total || 0),
          message: String(d.message || ''),
        });
      } else if (event === 'commentDone') {
        setCommentProgress((prev) => ({
          jobId: String(d.jobId || prev?.jobId || ''),
          phase: 'done',
          done: Number(d.count || prev?.done || 0),
          total: Number(d.count || prev?.total || 0),
          message: d.ok ? '评论导出完成' : String(d.error || '导出失败'),
          finished: true,
          ok: Boolean(d.ok),
          outDir: String(d.outDir || ''),
          count: Number(d.count || 0),
          error: d.ok ? '' : String(d.error || ''),
        }));
      } else if (event === 'thumbReady') {
        const key = String(d.thumbKey || '');
        const dataUri = String(d.dataUri || '');
        if (key && dataUri) {
          seedThumbCache(key, dataUri);
          setVideos((prev) => prev.map((v) => (v.thumbKey === key ? { ...v, thumbData: dataUri } : v)));
        }
      } else if (event === 'gdriveUpdate') {
        setGdriveJobs((d.jobs as GDriveJob[]) || []);
      } else if (event === 'log') {
        const level = String(d.level || '');
        const msg = String(d.message || '').trim();
        if (msg && (level === 'warn' || level === 'warning')) {
          const isEnNow = settingsRef.current.language === 'en';
          notify('warning', isEnNow ? 'Notice' : '提示', msg);
        }
      }
    }).then(trackListener).catch((error) => {
      if (!disposed) notify('error', tr('无法订阅任务事件', 'Could not subscribe to task events'), errorMessage(error));
    });

    listenPanEvents(({ event, data }) => {
      const d = (data || {}) as Record<string, unknown>;
      if (event === 'ready') {
        panRpc<PanTask[]>('listTasks')
          .then((list) => setPanTasks(list || []))
          .catch(() => {});
        refreshAccounts();
      } else if (event === 'tasks') {
        const updated = (d.updated as PanTask[]) || [];
        const removed = new Set((d.removed as string[]) || []);
        const notices = panCompletionNotices.current;
        for (const id of removed) notices.delete(id);
        for (const task of updated) {
          if (task.status !== 'completed' || notices.has(task.id) || removed.has(task.id)) continue;
          notices.add(task.id);
          if (panTasksRef.current.some((old) => old.id === task.id && old.status === 'completed')) continue;
          const en = settingsRef.current.language === 'en';
          notify('success', en ? 'Download complete' : '下载完成', task.name);
          if (settingsRef.current.notify_done) {
            void sendSystemNotification(en ? 'Sift · Download Complete' : 'Sift · 下载完成', task.name);
          }
        }
        setPanTasks((prev) => {
          const map = new Map(prev.map((task) => [task.id, task]));
          for (const task of updated) map.set(task.id, { ...map.get(task.id), ...task });
          for (const id of removed) map.delete(id);
          return Array.from(map.values());
        });
      } else if (event === 'progress') {
        const items = (d.items as Array<{ id: string; downloaded: number; size: number; speed: number; eta: number; phase: string }>) || [];
        setPanTotalSpeed(Number(d.totalSpeed || 0));
        if (items.length > 0) {
          const patchMap = new Map(items.map((x) => [x.id, x]));
          setPanTasks((prev) =>
            prev.map((t) => {
              const p = patchMap.get(t.id);
              if (!p) return t;
              return {
                ...t,
                downloaded: p.downloaded,
                size: p.size || t.size,
                speed: p.speed,
                eta: p.eta,
                phase: p.phase || t.phase,
              };
            }),
          );
        }
      } else if (event === 'captcha') {
        panRpc<PanCaptchaItem[]>('pendingCaptchas')
          .then((list) => {
            if (list && list.length > 0) setCaptchaItem(list[0]);
          })
          .catch(() => {});
      }
    }).then(trackListener).catch((error) => {
      if (!disposed) notify('error', tr('无法订阅任务事件', 'Could not subscribe to task events'), errorMessage(error));
    });

    return () => {
      disposed = true;
      unlisteners.forEach((fn) => fn());
    };
  }, [engineReady, notify, refreshAccounts, refreshRecentHistory, addDirect, patchBatch, resolveBatchVideo, tr]);

  // Unified link submission (routes seamlessly to Video / Gallery / Direct File / Pan / BT / Telegram!)
  const handleSubmitText = useCallback(
    async (overrideText?: string) => {
      const raw = (overrideText ?? input).trim();
      if (!raw) return;
      setTab('capture');
      setClipboardHint(null);
      if (overrideText === undefined) setInput('');

      try {
        const items = await detectBatch(raw);
        if (items.length === 0) {
          notify('warning', tr('未识别到有效链接', 'No valid links found'));
          return;
        }
        enqueueBatch(items);
      } catch (error) {
        notify('error', tr('解析请求失败', 'Parse request failed'), errorMessage(error));
      }
    },
    [input, notify, enqueueBatch, tr],
  );

  // Auto-submit links passed via `?url=...` or `?text=...` (iOS Shortcuts & Android PWA Share Target)
  useEffect(() => {
    if (!engineReady || !bootstrap || handledShareQueryRef.current) return;
    const params = new URLSearchParams(window.location.search);
    const shared = [params.get('url'), params.get('text')]
      .map((s) => (s || '').trim())
      .filter(Boolean)
      .join('\n');
    if (!shared) return;
    handledShareQueryRef.current = true;
    window.history.replaceState(null, '', window.location.pathname + window.location.hash);
    void handleSubmitText(shared);
  }, [engineReady, bootstrap, handleSubmitText]);

  // Import links from a local text/markdown/url-list file
  const handleImportTextFilePath = useCallback(
    async (filePath: string) => {
      try {
        const content = await readTextFile(filePath);
        if (!content || !content.trim()) {
          notify('warning', tr('文本文件为空', 'Text file is empty'), filePath.split(/[\\/]/).pop());
          return;
        }
        await handleSubmitText(content);
      } catch (e) {
        notify('error', tr('读取文本文件失败', 'Failed to read text file'), e instanceof Error ? e.message : String(e));
      }
    },
    [handleSubmitText, notify, tr],
  );

  const handleImportTextFile = useCallback(async () => {
    const p = await pickFile(tr('选择包含链接的文本文件', 'Select a text file with links'), [
      { name: tr('文本与链接列表', 'Text & Link Lists'), extensions: ['txt', 'md', 'csv', 'urls', 'list', 'log'] },
    ]);
    if (p) {
      await handleImportTextFilePath(p);
    }
  }, [handleImportTextFilePath, tr]);

  const handleToggleAlwaysOnTop = useCallback(async () => {
    const next = !alwaysOnTop;
    try {
      const applied = await setAlwaysOnTop(next);
      setAlwaysOnTopState(applied);
      // The mini header shows the pin state without covering its result list.
      if (miniMode) return;
      notify(
        'info',
        applied ? tr('窗口已置顶', 'Window pinned on top') : tr('已取消窗口置顶', 'Window unpinned'),
      );
    } catch (e) {
      notify('error', tr('切换置顶失败', 'Failed to toggle Always on Top'), e instanceof Error ? e.message : String(e));
    }
  }, [alwaysOnTop, miniMode, notify, tr]);

  const handleToggleMiniMode = useCallback(
    async (next: boolean) => {
      if (modeChange.current) return;
      try {
        modeChange.current = switchMode(next);
        await modeChange.current;
      } catch (e) {
        notify('error', tr('切换小窗模式失败', 'Failed to toggle Mini Mode'), e instanceof Error ? e.message : String(e));
      }
    },
    [notify, switchMode, tr],
  );

  // Open local .torrent file (via picker or drag-and-drop)
  const handleOpenTorrentFile = useCallback(
    async (filePath: string) => {
      try {
        const link: PanLinkObj = { provider: 'torrent', url: filePath, id: filePath, extra: { kind: 'file' } };
        const res = await panRpc<Omit<PanOpenData, 'mode' | 'link'>>('openShare', { link, pwd: '' });
        setShareModal({ ...res, mode: 'pan', link });
        mediaRpc('recordPanParse', {
          pkey: `pan:torrent:${filePath}`,
          title: res.title || filePath.split(/[\\/]/).pop() || filePath,
          platform: 'BT 种子',
          url: filePath,
          count: res.entries?.length || 0,
          contentType: 'torrent',
        })
          .then(() => refreshRecentHistory())
          .catch(() => {});
      } catch (e) {
        notify('error', '打开种子文件失败', e instanceof Error ? e.message : String(e));
      }
    },
    [notify, refreshRecentHistory],
  );

  // Native Tauri drag-and-drop for .torrent and .txt/.md link list files
  useEffect(() => {
    if (!isTauri()) return;
    let unlisten: (() => void) | undefined;
    getCurrentWebview()
      .onDragDropEvent((event) => {
        if (event.payload.type === 'over') {
          setDraggingFile(true);
        } else if (event.payload.type === 'drop') {
          setDraggingFile(false);
          const torrent = event.payload.paths.find((p) => p.toLowerCase().endsWith('.torrent'));
          if (torrent) {
            void handleOpenTorrentFile(torrent);
            return;
          }
          const textFile = event.payload.paths.find((p) =>
            /\.(?:txt|md|csv|urls|list|log)$/i.test(p),
          );
          if (textFile) {
            void handleImportTextFilePath(textFile);
          }
        } else {
          setDraggingFile(false);
        }
      })
      .then((u) => {
        unlisten = u;
      })
      .catch(() => {});
    return () => unlisten?.();
  }, [handleOpenTorrentFile, handleImportTextFilePath]);

  // Global hotkey & window focus clipboard detection
  useEffect(() => {
    if (!isTauri()) return;
    let unlistenHotkey: (() => void) | undefined;

    listenHotkeyParse(async () => {
      const text = (await readClipboard()).trim();
      if (text && /https?:\/\/|magnet:\?/i.test(text)) {
        lastClipSeen.current = text;
        handleSubmitText(text);
      } else {
        notify('info', '剪贴板中没有检测到可解析的链接');
      }
    }).then((u) => {
      unlistenHotkey = u;
    });

    const onFocus = async () => {
      // Live-check whether user moved/deleted downloaded files outside Sift
      refreshFileStates();
      if (tab === 'library') {
        loadLibrary(libFilter, libSearch, libSource);
      }

      const text = (await readClipboard()).trim();
      if (!text || text === lastClipSeen.current || text.length > 2000) return;
      if (!/https?:\/\/|magnet:\?/i.test(text)) return;
      lastClipSeen.current = text;
      let label = tr('媒体链接', 'Media Link');
      if (/bilibili\.com|b23\.tv/i.test(text)) label = tr('B站链接', 'Bilibili Link');
      else if (/youtube\.com|youtu\.be/i.test(text)) label = tr('YouTube 链接', 'YouTube Link');
      else if (/pan\.baidu\.com|yun\.baidu\.com/i.test(text)) label = tr('百度网盘分享', 'Baidu Netdisk Share');
      else if (/pan\.quark\.cn/i.test(text)) label = tr('夸克网盘分享', 'Quark Drive Share');
      else if (/123pan\.|123684\.|123865\.|123912\./i.test(text)) label = tr('123云盘分享', '123Pan Share');
      else if (/mega\.nz/i.test(text)) label = tr('Mega 分享', 'Mega Share');
      else if (/t\.me\//i.test(text)) label = tr('Telegram 频道/消息', 'Telegram Link');
      else if (/magnet:\?/i.test(text)) label = tr('磁力链接', 'Magnet Link');
      else if (/xiaohongshu\.com|xhslink|rednote\.com/i.test(text)) label = tr('小红书笔记', 'Xiaohongshu Post');
      else if (/douyin\.com/i.test(text)) label = tr('抖音链接', 'Douyin Link');
      else if (/kuaishou\.com|gifshow\.com/i.test(text)) label = tr('快手链接', 'Kuaishou Link');
      else if (/x\.com|twitter\.com/i.test(text)) label = tr('X / Twitter 链接', 'X / Twitter Link');
      else if (/weibo\.com|weibo\.cn/i.test(text)) label = tr('微博链接', 'Weibo Link');
      else if (/instagram\.com/i.test(text)) label = tr('Instagram 链接', 'Instagram Link');
      else if (/tiktok\.com/i.test(text)) label = tr('TikTok 链接', 'TikTok Link');
      else if (/reddit\.com|redd\.it/i.test(text)) label = tr('Reddit 帖子', 'Reddit Post');
      else if (/facebook\.com|fb\.watch/i.test(text)) label = tr('Facebook 链接', 'Facebook Link');
      else if (/vimeo\.com/i.test(text)) label = tr('Vimeo 视频', 'Vimeo Video');
      else if (/twitch\.tv/i.test(text)) label = tr('Twitch 链接', 'Twitch Link');
      else if (/\.(?:zip|dmg|pkg|exe|msi|iso|7z|rar|tar\.gz|tgz|pdf|apk|deb|rpm)(?:[?#]|$)|\/releases\/download\//i.test(text)) label = tr('文件直链', 'Direct File Link');
      setClipboardHint({ text, label });
    };

    window.addEventListener('focus', onFocus);
    return () => {
      unlistenHotkey?.();
      window.removeEventListener('focus', onFocus);
    };
  }, [handleSubmitText, notify, refreshFileStates, tab, loadLibrary, libFilter, libSearch, libSource, tr]);

  // Settings updater
  const updateSettings = useCallback(
    async (patch: Partial<AppSettings>) => {
      setSettings((prev) => ({ ...prev, ...patch }));
      if (patch.close_to_tray !== undefined) {
        setCloseToTray(patch.close_to_tray).catch(() => {});
      }
      if (patch.proxy !== undefined) {
        panRpc('tgConfig', { proxy: patch.proxy || bootstrap?.systemProxy || '' }).catch(() => {});
      }
      try {
        const saved = await mediaRpc<AppSettings>('settingsSave', { settings: patch });
        setSettings(saved);
      } catch (e) {
        notify('error', '保存设置失败', e instanceof Error ? e.message : String(e));
      }
    },
    [bootstrap?.systemProxy, notify],
  );

  // Desktop zoom shortcuts: Cmd/Ctrl + / - / 0
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey) return;
      if (e.key === '=' || e.key === '+') {
        e.preventDefault();
        const next = Math.min(130, Math.round((settings.font_scale || 100) / 5) * 5 + 5);
        updateSettings({ font_scale: next });
      } else if (e.key === '-') {
        e.preventDefault();
        const next = Math.max(85, Math.round((settings.font_scale || 100) / 5) * 5 - 5);
        updateSettings({ font_scale: next });
      } else if (e.key === '0') {
        e.preventDefault();
        updateSettings({ font_scale: 100 });
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [settings.font_scale, updateSettings]);

  // Download actions
  const handleDownloadVideo = async (
    video: ParsedVideo,
    optionIndex: number,
    section?: [number, number],
    precise = false,
  ) => {
    try {
      const task = await mediaRpc<MediaTask>('download', {
        videoId: video.videoId,
        optionIndex,
        saveCover: settings.save_cover,
        saveSubs: settings.save_subs,
        saveDanmaku: settings.save_danmaku,
        cloudUpload: settings.cloud_upload,
        section: section || null,
        precise,
      });
      setMediaTasks((prev) => mergeMediaTask(prev, task));
      notify('info', tr('已加入传输队列', 'Added to downloads'), video.title);
    } catch (e) {
      notify('error', tr('添加下载失败', 'Failed to start download'), e instanceof Error ? e.message : String(e));
    }
  };

  const handleDownloadAllVideos = async (
    pairs: Array<{ video: ParsedVideo; optionIndex: number }>,
  ) => {
    let added = 0;
    const failed: typeof failedAdds = [];
    const requested = new Set(pairs.map(({ video, optionIndex }) => `${video.videoId}:${optionIndex}`));
    for (const { video, optionIndex } of pairs) {
      try {
        const task = await mediaRpc<MediaTask>('download', {
          videoId: video.videoId,
          optionIndex,
          saveCover: settings.save_cover,
          saveSubs: settings.save_subs,
          saveDanmaku: settings.save_danmaku,
          cloudUpload: settings.cloud_upload,
          section: null,
          precise: false,
        });
        setMediaTasks((prev) => mergeMediaTask(prev, task));
        added++;
      } catch (error) {
        failed.push({ video, optionIndex, error: errorMessage(error) });
      }
    }
    setFailedAdds((prev) => [...prev.filter(({ video, optionIndex }) => !requested.has(`${video.videoId}:${optionIndex}`)), ...failed]);
    notify(
      failed.length ? 'warning' : 'success',
      tr(`加入队列 ${added} 项，失败 ${failed.length} 项`, `Queued ${added}, failed ${failed.length}`),
      failed[0]?.error,
    );
  };

  const resultSelection = useResultSelection(videos, settings.preset, handleDownloadAllVideos);

  const handleDownloadCover = async (video: ParsedVideo) => {
    try {
      const res = await mediaRpc<{ path: string }>('downloadCover', { videoId: video.videoId });
      notify('success', tr('封面已保存', 'Cover saved'), res.path);
    } catch (e) {
      notify('error', tr('保存封面失败', 'Failed to save cover'), e instanceof Error ? e.message : String(e));
    }
  };

  const handleOpenBiliFavs = async () => {
    try {
      notify('info', '正在读取你的 B站收藏夹…');
      const col = await mediaRpc<ParsedCollection>('biliMyFavorites');
      setCollectionModal(col);
    } catch (e) {
      notify('error', '读取 B站收藏失败', e instanceof Error ? e.message : String(e));
    }
  };

  const handleOpenSniff = async (url: string, mode: 'auto' | 'browser' = 'auto') => {
    try {
      const res = await mediaRpc<{ sniffId: string; url: string }>('sniffStart', { url, mode });
      setSniffSession({
        sniffId: res.sniffId,
        url: res.url,
        stage: mode === 'browser' ? 'browser' : 'static',
        resources: [],
        done: false,
        error: '',
      });
    } catch (e) {
      notify('error', '启动嗅探失败', e instanceof Error ? e.message : String(e));
    }
  };

  const batchSummary = (
    <>
      <LinkBatchList items={batch.items} onRetry={batch.retry} />
      {failedAdds.length > 0 && (
        <details className="rounded-xl border border-[var(--border-subtle)] px-3 py-2 text-sm">
          <summary>{tr(`${failedAdds.length} 项加入队列失败`, `${failedAdds.length} downloads could not be queued`)}</summary>
          <button type="button" className="my-2 underline" disabled={retryingAdds} onClick={async () => {
            setRetryingAdds(true);
            try {
              await handleDownloadAllVideos(failedAdds);
            } finally {
              setRetryingAdds(false);
            }
          }}>{tr('仅重试失败下载', 'Retry failed downloads')}</button>
          <ul className="max-h-[10rem] overflow-auto">
            {failedAdds.map(({ video, optionIndex, error }) => (
              <li key={`${video.videoId}:${optionIndex}`}>{video.title} · {error}</li>
            ))}
          </ul>
        </details>
      )}
    </>
  );

  // Unified Transfer metrics
  const mediaSpeed = useMemo(
    () => mediaTasks.reduce((sum, t) => sum + (t.status === 'running' ? t.speed || 0 : 0), 0),
    [mediaTasks],
  );
  const totalSpeed = mediaSpeed + panTotalSpeed;
  const activeTransferCount = useMemo(() => {
    const m = mediaTasks.filter((t) => ['queued', 'running', 'merging'].includes(t.status)).length;
    const p = panTasks.filter((t) => ['queued', 'running'].includes(t.status)).length;
    const g = gdriveJobs.filter((j) => ['queued', 'running'].includes(j.status)).length;
    return m + p + g;
  }, [mediaTasks, panTasks, gdriveJobs]);

  const connectedAccounts = useMemo(() => {
    let n = 0;
    if (biliAccount.loggedIn) n++;
    n += siteLogins.filter((s) => s.loggedIn).length;
    n += panAccounts.filter((p) => p.loggedIn).length;
    if (tgStatus.loggedIn) n++;
    if (gdriveState.connected) n++;
    return n;
  }, [biliAccount, siteLogins, panAccounts, tgStatus, gdriveState]);

  const recentTasks = useMemo(
    () => buildRecentTasks(mediaTasks, panTasks, 3, lang),
    [mediaTasks, panTasks, lang],
  );

  const handleSelectRecentTask = useCallback((taskId: string) => {
    setHighlightTaskId(taskId);
    setTab('transfers');
    window.setTimeout(() => {
      setHighlightTaskId((cur) => (cur === taskId ? null : cur));
    }, 2600);
  }, []);

  // Execute history record/file deletion (syncs Capture, Transfers & Library)
  const executeHistoryDelete = useCallback(
    async (id: number, isParse: boolean, deleteFile: boolean) => {
      try {
        const result = await mediaRpc<{ deletedFile: boolean }>('historyDelete', { id, isParse, deleteFile });
        setLibRows((prev) => prev.filter((r) => r.id !== id));
        if (isParse) {
          setRecentParses((prev) => prev.filter((r) => r.id !== id));
        } else {
          setRecentDownloads((prev) => prev.filter((r) => r.id !== id));
          setMediaTasks((prev) => prev.filter((task) => task.historyId !== id));
        }
        refreshRecentHistory();
        notify('info', deleteFile && result.deletedFile
          ? tr('已删除归属文件及记录', 'Removed owned files and record')
          : tr('已删除记录，未移除本地文件', 'Removed record, no local files removed'));
        return true;
      } catch (e) {
        notify(
          'error',
          deleteFile ? tr('删除本地文件失败', 'Failed to delete local file') : tr('删除记录失败', 'Failed to remove record'),
          e instanceof Error ? e.message : String(e),
        );
        return false;
      }
    },
    [notify, refreshRecentHistory, tr],
  );

  const requestHistoryDelete = useCallback(
    (id: number, isParse: boolean, deleteFile = false, row?: HistoryRow) => {
      if (!deleteFile || isParse) {
        void executeHistoryDelete(id, isParse, false);
        return;
      }
      setPendingDelete({
        title: row?.title || '已下载内容',
        path: row?.packageDir || row?.filepath || '',
        packageDir: row?.packageDir,
        onDeleteRecordOnly: () => executeHistoryDelete(id, false, false),
        onDeleteWithFile: () => executeHistoryDelete(id, false, true),
      });
    },
    [executeHistoryDelete],
  );

  const executeBatchHistoryDelete = useCallback(
    async (rows: HistoryRow[], isParse: boolean, deleteFile: boolean) => {
      if (rows.length === 0) return true;
      const deletedIds = new Set<number>();
      let removedFileCount = 0;
      let failedCount = 0;
      for (const row of rows) {
        try {
          const result = await mediaRpc<{ deletedFile: boolean }>('historyDelete', {
            id: row.id,
            isParse,
            deleteFile,
          });
          deletedIds.add(row.id);
          if (result.deletedFile) removedFileCount++;
        } catch {
          failedCount++;
        }
      }
      if (deletedIds.size > 0) {
        setLibRows((prev) => prev.filter((r) => !deletedIds.has(r.id)));
        if (isParse) {
          setRecentParses((prev) => prev.filter((r) => !deletedIds.has(r.id)));
        } else {
          setRecentDownloads((prev) => prev.filter((r) => !deletedIds.has(r.id)));
          setMediaTasks((prev) => prev.filter((task) => !task.historyId || !deletedIds.has(task.historyId)));
        }
        refreshRecentHistory();
      }
      if (failedCount > 0) {
        notify(
          'warning',
          tr(`已删除 ${deletedIds.size} 项，${failedCount} 项失败`, `Removed ${deletedIds.size}, ${failedCount} failed`),
        );
      } else if (deleteFile && removedFileCount > 0) {
        notify(
          'info',
          tr(`已删除 ${deletedIds.size} 条记录及 ${removedFileCount} 项本地文件`, `Deleted ${deletedIds.size} records & ${removedFileCount} local items`),
        );
      } else {
        notify(
          'info',
          tr(`已删除 ${deletedIds.size} 条记录（保留本地文件）`, `Removed ${deletedIds.size} records (kept local files)`),
        );
      }
      return failedCount === 0;
    },
    [notify, refreshRecentHistory, tr],
  );

  const requestBatchHistoryDelete = useCallback(
    (rows: HistoryRow[], isParse: boolean, deleteFile = false) => {
      if (rows.length === 0) return;
      if (!deleteFile || isParse) {
        void executeBatchHistoryDelete(rows, isParse, false);
        return;
      }
      const paths = rows
        .map((r) => r.packageDir || r.filepath || '')
        .filter(Boolean);
      const previewPath =
        paths.length <= 3
          ? paths.join('\n')
          : `${paths.slice(0, 3).join('\n')}\n… ${tr(`等共 ${paths.length} 项`, `and ${paths.length - 3} more`)}`;
      setPendingDelete({
        title: tr(`已选 ${rows.length} 项下载记录与文件`, `${rows.length} selected downloads`),
        path: previewPath,
        onDeleteRecordOnly: () => executeBatchHistoryDelete(rows, false, false),
        onDeleteWithFile: () => executeBatchHistoryDelete(rows, false, true),
      });
    },
    [executeBatchHistoryDelete, tr],
  );

  const executeMediaRemove = useCallback(
    async (taskId: string, deleteFile: boolean) => {
      try {
        const target = mediaTasksRef.current.find((t) => t.id === taskId);
        const isDone = target ? target.status === 'done' || target.status === 'exists' : false;
        const result = await mediaRpc<{ deletedFile: boolean }>('taskRemove', { taskId, deleteFile, removeHistory: isDone });
        setMediaTasks((prev) => prev.filter((t) => t.id !== taskId));
        if (isDone) {
          refreshRecentHistory();
          if (tab === 'library') loadLibrary(libFilter, libSearch, libSource);
          notify(
            'info',
            deleteFile && result.deletedFile
              ? tr('已删除本地文件及记录', 'Deleted local file and record')
              : tr('已删除记录，未移除本地文件', 'Removed record, no local files removed'),
          );
        }
        return true;
      } catch (e) {
        notify('error', tr('操作失败', 'Action failed'), e instanceof Error ? e.message : String(e));
        return false;
      }
    },
    [notify, refreshRecentHistory, tab, loadLibrary, libFilter, libSearch, libSource, tr],
  );

  const executePanRemove = useCallback(
    async (taskId: string, deleteFile: boolean) => {
      try {
        const target = panTasksRef.current.find((t) => t.id === taskId);
        const isDone = target?.status === 'completed';
        const result = await panRpc<{ deletedFile: boolean }>('removeMany', { ids: [taskId], deleteFile, removeHistory: Boolean(isDone) });
        if (isDone) {
          refreshRecentHistory();
          if (tab === 'library') loadLibrary(libFilter, libSearch, libSource);
          notify(
            'info',
            deleteFile && result.deletedFile
              ? tr('已删除本地文件及记录', 'Deleted local file and record')
              : tr('已删除记录，未移除本地文件', 'Removed record, no local files removed'),
          );
        }
        return true;
      } catch (e) {
        notify('error', tr('网盘任务操作失败', 'Task action failed'), e instanceof Error ? e.message : String(e));
        return false;
      }
    },
    [notify, refreshRecentHistory, tab, loadLibrary, libFilter, libSearch, libSource, tr],
  );

  const executeBatchTransferDelete = useCallback(
    async (sel: TransferBatchSelection, deleteFile: boolean) => {
      const removedMediaIds = new Set<string>();
      const removedHistoryIds = new Set<number>();
      let removedFileCount = 0;
      let failedCount = 0;

      for (const taskId of sel.mediaIds) {
        try {
          const result = await mediaRpc<{ deletedFile: boolean }>('taskRemove', {
            taskId,
            deleteFile,
            removeHistory: true,
          });
          removedMediaIds.add(taskId);
          const task = mediaTasksRef.current.find((t) => t.id === taskId);
          if (task?.historyId) removedHistoryIds.add(task.historyId);
          if (result.deletedFile) removedFileCount++;
        } catch {
          failedCount++;
        }
      }

      if (sel.panIds.length > 0) {
        try {
          const result = await panRpc<{ deletedFile: boolean }>('removeMany', {
            ids: sel.panIds,
            deleteFile,
            removeHistory: true,
          });
          if (result.deletedFile) removedFileCount += sel.panIds.length;
        } catch {
          failedCount += sel.panIds.length;
        }
      }

      for (const row of sel.historyRows) {
        try {
          const result = await mediaRpc<{ deletedFile: boolean }>('historyDelete', {
            id: row.id,
            isParse: false,
            deleteFile,
          });
          removedHistoryIds.add(row.id);
          if (result.deletedFile) removedFileCount++;
        } catch {
          failedCount++;
        }
      }

      if (removedMediaIds.size > 0) {
        setMediaTasks((prev) => prev.filter((t) => !removedMediaIds.has(t.id)));
      }
      if (removedHistoryIds.size > 0) {
        setRecentDownloads((prev) => prev.filter((r) => !removedHistoryIds.has(r.id)));
        setLibRows((prev) => prev.filter((r) => !removedHistoryIds.has(r.id)));
      }
      refreshRecentHistory();
      if (tab === 'library') loadLibrary(libFilter, libSearch, libSource);

      const totalSucceeded = sel.mediaIds.length + sel.panIds.length + sel.historyRows.length - failedCount;
      if (failedCount > 0) {
        notify(
          'warning',
          tr(`已处理 ${totalSucceeded} 项，${failedCount} 项失败`, `Handled ${totalSucceeded}, ${failedCount} failed`),
        );
      } else if (deleteFile && removedFileCount > 0) {
        notify(
          'info',
          tr(`已删除 ${totalSucceeded} 项本地文件及记录`, `Deleted ${totalSucceeded} local items & records`),
        );
      } else {
        notify(
          'info',
          tr(`已删除 ${totalSucceeded} 条记录（保留本地文件）`, `Removed ${totalSucceeded} records (kept local files)`),
        );
      }
      return failedCount === 0;
    },
    [notify, refreshRecentHistory, tab, loadLibrary, libFilter, libSearch, libSource, tr],
  );

  const handleBatchTransferSelected = useCallback(
    async (action: TransferBatchSelectionAction, sel: TransferBatchSelection) => {
      const total = sel.mediaIds.length + sel.panIds.length + sel.gdriveIds.length + sel.historyRows.length;
      if (total === 0) return;

      if (action === 'pause') {
        const pausablePan = sel.panIds.filter((id) => {
          const t = panTasksRef.current.find((x) => x.id === id);
          return t && (t.status === 'running' || t.status === 'queued');
        });
        if (pausablePan.length > 0) {
          await panRpc('pauseMany', { ids: pausablePan }).catch(() => {});
        }
        for (const id of sel.mediaIds) {
          const t = mediaTasksRef.current.find((x) => x.id === id);
          if (t && (t.status === 'running' || t.status === 'merging' || t.status === 'queued')) {
            await mediaRpc('taskPause', { taskId: id }).catch(() => {});
          }
        }
        return;
      }

      if (action === 'resume') {
        const resumablePan = sel.panIds.filter((id) => {
          const t = panTasksRef.current.find((x) => x.id === id);
          return t && (t.status === 'paused' || t.status === 'failed');
        });
        if (resumablePan.length > 0) {
          await panRpc('resumeMany', { ids: resumablePan }).catch(() => {});
        }
        for (const id of sel.mediaIds) {
          const t = mediaTasksRef.current.find((x) => x.id === id);
          if (t && (t.status === 'paused' || t.status === 'failed' || t.status === 'canceled')) {
            await mediaRpc('taskResume', { taskId: id }).catch(() => {});
          }
        }
        for (const jobId of sel.gdriveIds) {
          await mediaRpc('gdriveRetry', { jobId }).catch(() => {});
        }
        return;
      }

      if (action === 'cancelOrRemove') {
        const removedMediaIds = new Set<string>();
        for (const id of sel.mediaIds) {
          const t = mediaTasksRef.current.find((x) => x.id === id);
          const active = t && (t.status === 'running' || t.status === 'merging' || t.status === 'queued');
          if (active) {
            await mediaRpc('taskCancel', { taskId: id }).catch(() => {});
          } else {
            await mediaRpc('taskRemove', { taskId: id, deleteFile: false, removeHistory: false })
              .then(() => removedMediaIds.add(id))
              .catch(() => {});
          }
        }
        if (removedMediaIds.size > 0) {
          setMediaTasks((prev) => prev.filter((t) => !removedMediaIds.has(t.id)));
        }
        if (sel.panIds.length > 0) {
          await panRpc('removeMany', { ids: sel.panIds, deleteFile: false, removeHistory: false }).catch(() => {});
        }
        for (const jobId of sel.gdriveIds) {
          await mediaRpc('gdriveCancel', { jobId }).catch(() => {});
        }
        notify('info', tr(`已取消 / 移除 ${total} 项任务`, `Canceled / removed ${total} tasks`));
        return;
      }

      if (action === 'deleteRecords') {
        await executeBatchTransferDelete(sel, false);
        return;
      }

      if (action === 'deleteFiles') {
        const paths: string[] = [];
        for (const id of sel.mediaIds) {
          const t = mediaTasksRef.current.find((x) => x.id === id);
          if (t) {
            const p = t.packageDir || t.filepath;
            if (p) paths.push(p);
          }
        }
        for (const id of sel.panIds) {
          const t = panTasksRef.current.find((x) => x.id === id);
          if (t) {
            const p = t.packageDir || t.filePath || t.saveDir;
            if (p) paths.push(p);
          }
        }
        for (const r of sel.historyRows) {
          const p = r.packageDir || r.filepath;
          if (p) paths.push(p);
        }
        const previewPath =
          paths.length <= 3
            ? paths.join('\n')
            : `${paths.slice(0, 3).join('\n')}\n… ${tr(`等共 ${paths.length} 项`, `and ${paths.length - 3} more`)}`;
        setPendingDelete({
          title: tr(`已选 ${total} 项下载记录与文件`, `${total} selected downloads`),
          path: previewPath,
          onDeleteRecordOnly: () => executeBatchTransferDelete(sel, false),
          onDeleteWithFile: () => executeBatchTransferDelete(sel, true),
        });
      }
    },
    [executeBatchTransferDelete, notify, tr],
  );

  const handleMediaAction = useCallback(
    async (action: 'pause' | 'resume' | 'cancel' | 'remove', taskId: string, deleteFile = false) => {
      if (action === 'remove') {
        if (deleteFile) {
          const target = mediaTasksRef.current.find((t) => t.id === taskId);
          setPendingDelete({
            title: target?.title || tr('已下载内容', 'Downloaded item'),
            path: target?.packageDir || target?.filepath || '',
            packageDir: target?.packageDir,
            onDeleteRecordOnly: () => executeMediaRemove(taskId, false),
            onDeleteWithFile: () => executeMediaRemove(taskId, true),
          });
        } else {
          await executeMediaRemove(taskId, false);
        }
        return;
      }
      try {
        const method =
          action === 'pause' ? 'taskPause' : action === 'resume' ? 'taskResume' : 'taskCancel';
        await mediaRpc(method, { taskId });
      } catch (e) {
        notify('error', tr('操作失败', 'Action failed'), e instanceof Error ? e.message : String(e));
      }
    },
    [executeMediaRemove, notify, tr],
  );

  const handlePanAction = useCallback(
    async (action: 'pause' | 'resume' | 'remove', taskId: string, deleteFile = false) => {
      if (action === 'remove') {
        if (deleteFile) {
          const target = panTasksRef.current.find((t) => t.id === taskId);
          setPendingDelete({
            title: target?.name || tr('已下载内容', 'Downloaded item'),
            path: target?.packageDir || target?.filePath || target?.saveDir || '',
            packageDir: target?.packageDir,
            onDeleteRecordOnly: () => executePanRemove(taskId, false),
            onDeleteWithFile: () => executePanRemove(taskId, true),
          });
        } else {
          await executePanRemove(taskId, false);
        }
        return;
      }
      try {
        const method = action === 'pause' ? 'pauseMany' : 'resumeMany';
        await panRpc(method, { ids: [taskId] });
      } catch (e) {
        notify('error', tr('网盘任务操作失败', 'Task action failed'), e instanceof Error ? e.message : String(e));
      }
    },
    [executePanRemove, notify, tr],
  );

  const isMac = (bootstrap?.platform || navigator.platform).toLowerCase().includes('darwin') ||
    navigator.userAgent.toLowerCase().includes('mac');

  return (
    <I18nProvider lang={lang}>
    <div className="sift-window relative flex h-full w-full flex-col overflow-hidden" data-resizing={resizing || undefined}>
      {/* Qingchuan Mountain Landscape Backdrop (full capture view only) */}
      {!miniMode && <AmbientBackground tab={tab} />}

      {/* Drag & Drop visual overlay (.torrent & text link files) */}
      <AnimatePresence>
        {draggingFile && (
          <motion.div
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            className="pointer-events-none fixed inset-3 z-50 flex items-center justify-center rounded-3xl border-2 border-dashed backdrop-blur-md"
            style={{
              borderColor: 'var(--accent)',
              background: 'var(--accent-soft)',
            }}
          >
            <p className="px-4 text-center text-[0.9375rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
              {tr('松开即可解析 .torrent 种子或提取 .txt / .md 文本中的全部链接', 'Drop .torrent or .txt / .md text file to batch extract links')}
            </p>
          </motion.div>
        )}
      </AnimatePresence>

      {isWeb && webAuth !== 'authed' ? (
        webAuth === 'checking' ? (
          <div className="relative z-10 flex min-h-[100dvh] items-center justify-center">
            <Loader2 className="h-6 w-6 animate-spin" style={{ color: 'var(--accent)' }} />
          </div>
        ) : (
          <Suspense fallback={null}>
            <WebAuthGate
              onAuthenticated={() => setWebAuth('authed')}
              initialError={webAuthError}
            />
          </Suspense>
        )
      ) : miniMode ? (
        <MiniView
          isMac={isMac}
          alwaysOnTop={alwaysOnTop}
          onToggleAlwaysOnTop={() => void handleToggleAlwaysOnTop()}
          onExitMiniMode={() => void handleToggleMiniMode(false)}
          input={input}
          onInputChange={setInput}
          onSubmit={handleSubmitText}
          batchSummary={batchSummary}
          onImportTextFile={() => void handleImportTextFile()}
          parsing={pending.length > 0}
          pending={pending}
          videos={videos}
          errors={errors}
          mediaTasks={mediaTasks}
          panTasks={panTasks}
          totalSpeed={totalSpeed}
          onDownloadVideo={(v, idx) => handleDownloadVideo(v, idx)}
          selection={resultSelection}
          onRemoveVideo={(vid) => setVideos((prev) => prev.filter((v) => v.videoId !== vid))}
          onDismissError={(errId) => setErrors((prev) => prev.filter((e) => e.id !== errId))}
          onMediaAction={(action, taskId, del) => void handleMediaAction(action, taskId, del)}
          onPanAction={(action, taskId, del) => void handlePanAction(action, taskId, del)}
          onRevealPath={handleRevealPath}
          onClearAll={() => {
            batch.reset();
            setVideos([]);
            setErrors([]);
            setFailedAdds([]);
            setPending([]);
          }}
        />
      ) : (
        <>
      {/* Frameless Minimalist Header */}
      <Header
        tab={tab}
        onTabChange={setTab}
        activeTransferCount={activeTransferCount}
        totalSpeed={totalSpeed}
        connectedAccounts={connectedAccounts}
        alwaysOnTop={alwaysOnTop}
        onToggleAlwaysOnTop={() => void handleToggleAlwaysOnTop()}
        onEnterMiniMode={() => void handleToggleMiniMode(true)}
        onOpenAccounts={() => setAccountsModal({ open: true })}
        onOpenSettings={() => setSettingsModal({ open: true })}
        onWebLogout={isWeb && !webTrustedTailscale ? () => void webLogout() : undefined}
        isMac={isMac}
        isWeb={isWeb}
      />

      {/* Active View with Smooth Spring Directional Transitions */}
      <main className="relative z-10 min-h-0 flex-1 overflow-hidden">
        <AnimatePresence mode="wait" initial={false}>
          {tab === 'capture' && (
            <motion.section key="capture" {...VIEW_TRANSITION} className="h-full">
              <CaptureView
                input={input}
                onInputChange={setInput}
                onSubmit={handleSubmitText}
                batchSummary={batchSummary}
                onImportTextFile={() => void handleImportTextFile()}
                parsing={pending.length > 0}
                pending={pending}
                videos={videos}
                mediaTasks={mediaTasks}
                errors={errors}
                recentTasks={recentTasks}
                recentDownloads={recentDownloads}
                recentParses={recentParses}
                fileManagerName={bootstrap?.fileManager || (isMac ? '访达' : '资源管理器')}
                onViewAllTransfers={() => setTab('transfers')}
                onViewLibrary={(filter) => {
                  setLibFilter(filter);
                  setLibSource('all');
                  setTab('library');
                }}
                onSelectRecentTask={handleSelectRecentTask}
                onOpenPath={handleOpenPath}
                onRevealPath={handleRevealPath}
                onCopyLink={handleCopyLink}
                onReParseHistory={(url) => {
                  setInput(url);
                  handleSubmitText(url);
                }}
                onDeleteHistory={(id, isParse, deleteFile, row) => {
                  requestHistoryDelete(id, isParse, Boolean(deleteFile), row);
                }}
                settings={settings}
                onUpdateSettings={updateSettings}
                clipboardHint={clipboardHint}
                onUseClipboardHint={() => {
                  if (!clipboardHint) return;
                  const txt = clipboardHint.text;
                  setClipboardHint(null);
                  handleSubmitText(txt);
                }}
                onDismissClipboardHint={() => setClipboardHint(null)}
                biliLoggedIn={biliAccount.loggedIn}
                onOpenBiliFavs={handleOpenBiliFavs}
                onOpenTorrentFile={handleOpenTorrentFile}
                onDownloadVideo={(v, idx) => handleDownloadVideo(v, idx)}
                selection={resultSelection}
                onDownloadCover={handleDownloadCover}
                onOpenClip={(video, optionIndex) => setClipTarget({ video, optionIndex })}
                onOpenComments={(video) => {
                  setCommentProgress(null);
                  setCommentVideo(video);
                }}
                onOpenCollection={async (colId) => {
                  try {
                    const col = await mediaRpc<ParsedCollection>('collectionLoadLazy', { collectionId: colId });
                    setCollectionModal(col);
                  } catch (e) {
                    notify('error', '打开合集失败', e instanceof Error ? e.message : String(e));
                  }
                }}
                onRemoveVideo={(vid) => setVideos((prev) => prev.filter((v) => v.videoId !== vid))}
                onClearAll={() => {
                  batch.reset();
                  setVideos([]);
                  setErrors([]);
                  setFailedAdds([]);
                  setPending([]);
                }}
                onRetryError={(url, errId) => {
                  setErrors((prev) => prev.filter((e) => e.id !== errId));
                  handleSubmitText(url);
                }}
                onDismissError={(errId) => setErrors((prev) => prev.filter((e) => e.id !== errId))}
                onOpenSniff={(url) => handleOpenSniff(url, 'auto')}
                onDownloadDirect={(url) => void addDirect(url).catch((error) => notify('error', tr('直链添加失败', 'Could not queue the direct link'), errorMessage(error)))}
                onOpenLoginForUrl={(url) => {
                  if (/bilibili\.com|b23\.tv/i.test(url)) {
                    setAccountsModal({ open: true, tab: 'bili' });
                  } else {
                    setAccountsModal({ open: true, tab: 'sites', siteUrl: url });
                  }
                }}
                onCheckCoreUpdate={() => setSettingsModal({ open: true, tab: 'core' })}
              />
            </motion.section>
          )}

          {tab === 'transfers' && (
            <motion.section key="transfers" {...VIEW_TRANSITION} className="h-full">
              <Suspense fallback={null}>
                <TransfersView
                  mediaTasks={mediaTasks}
                  panTasks={panTasks}
                  gdriveJobs={gdriveJobs}
                  completedHistory={recentDownloads}
                  totalSpeed={totalSpeed}
                  highlightTaskId={highlightTaskId}
                  fileManagerName={bootstrap?.fileManager || (isMac ? '访达' : '资源管理器')}
                  onMediaAction={async (action, taskId, deleteFile = false) => {
                    if (action === 'remove') {
                      if (deleteFile) {
                        const target = mediaTasksRef.current.find((t) => t.id === taskId);
                        setPendingDelete({
                          title: target?.title || '已下载内容',
                          path: target?.packageDir || target?.filepath || '',
                          packageDir: target?.packageDir,
                          onDeleteRecordOnly: () => executeMediaRemove(taskId, false),
                          onDeleteWithFile: () => executeMediaRemove(taskId, true),
                        });
                      } else {
                        await executeMediaRemove(taskId, false);
                      }
                      return;
                    }
                    try {
                      const method =
                        action === 'pause'
                          ? 'taskPause'
                          : action === 'resume'
                            ? 'taskResume'
                            : 'taskCancel';
                      await mediaRpc(method, { taskId });
                    } catch (e) {
                      notify('error', '操作失败', e instanceof Error ? e.message : String(e));
                    }
                  }}
                  onPanAction={async (action, taskId, deleteFile = false) => {
                    if (action === 'remove') {
                      if (deleteFile) {
                        const target = panTasksRef.current.find((t) => t.id === taskId);
                        setPendingDelete({
                          title: target?.name || '已下载文件',
                          path: target?.filePath || target?.packageDir || target?.saveDir || '',
                          packageDir: target?.packageDir,
                          onDeleteRecordOnly: () => executePanRemove(taskId, false),
                          onDeleteWithFile: () => executePanRemove(taskId, true),
                        });
                      } else {
                        await executePanRemove(taskId, false);
                      }
                      return;
                    }
                    try {
                      if (action === 'pause') await panRpc('pause', { id: taskId });
                      else if (action === 'resume') await panRpc('resume', { id: taskId });
                    } catch (e) {
                      notify('error', '网盘任务操作失败', e instanceof Error ? e.message : String(e));
                    }
                  }}
                  onGdriveAction={async (action, jobId) => {
                    await mediaRpc(action === 'cancel' ? 'gdriveCancel' : 'gdriveRetry', { jobId }).catch(() => {});
                  }}
                  onHistoryDelete={(row, deleteFile) => {
                    requestHistoryDelete(row.id, false, deleteFile, row);
                  }}
                  onReParse={(url) => {
                    setTab('capture');
                    handleSubmitText(url);
                  }}
                  onBatchAction={async (action) => {
                    if (action === 'pauseAll') {
                      await panRpc('pauseAll').catch(() => {});
                      for (const t of mediaTasks.filter((x) => ['queued', 'running'].includes(x.status))) {
                        await mediaRpc('taskPause', { taskId: t.id }).catch(() => {});
                      }
                    } else if (action === 'resumeAll') {
                      await panRpc('resumeAll').catch(() => {});
                      for (const t of mediaTasks.filter((x) => x.status === 'paused')) {
                        await mediaRpc('taskResume', { taskId: t.id }).catch(() => {});
                      }
                    } else if (action === 'retryFailed') {
                      await panRpc('retryFailed').catch(() => {});
                      await mediaRpc('taskRetryFailed').catch(() => {});
                    } else if (action === 'clearDone') {
                      try {
                        const candidates = new Set(mediaTasks.filter((t) => ['done', 'exists', 'canceled'].includes(t.status)).map((t) => t.id));
                        await Promise.all([panRpc('clearCompleted'), mediaRpc('taskClearDone')]);
                        const remaining = await mediaRpc<MediaTask[]>('taskList');
                        const retained = new Set(remaining.map((task) => task.id));
                        setMediaTasks((prev) => prev.filter((t) => retained.has(t.id) || !candidates.has(t.id)));
                        notify('info', tr('已清理已完成的任务，本地文件已保留', 'Cleared completed tasks. Local files were kept.'));
                      } catch (error) {
                        notify('error', tr('清理已完成任务失败', 'Could not clear completed tasks'), errorMessage(error));
                      }
                    }
                  }}
                  onBatchSelected={(action, sel) => void handleBatchTransferSelected(action, sel)}
                  onOpenPath={handleOpenPath}
                  onRevealPath={handleRevealPath}
                  onOpenUrl={(url) =>
                    isWeb
                      ? window.open(url, '_blank', 'noopener,noreferrer')
                      : void mediaRpc('openUrl', { url }).catch(() => {})
                  }
                  onUploadGdrive={async (path, title, platform) => {
                    try {
                      await mediaRpc('gdriveUpload', { path, title, platform });
                      notify('info', '已加入 Google Drive 上传队列', title);
                    } catch (e) {
                      notify('error', '上传失败', e instanceof Error ? e.message : String(e));
                    }
                  }}
                  onRefreshExists={refreshFileStates}
                  gdriveConnected={gdriveState.connected}
                />
              </Suspense>
            </motion.section>
          )}

          {tab === 'library' && (
            <motion.section key="library" {...VIEW_TRANSITION} className="h-full">
              <Suspense fallback={null}>
                <LibraryView
                  rows={libRows}
                  facets={libFacets}
                  parseFacets={parseFacets}
                  filter={libFilter}
                  onFilterChange={(nextFilter) => {
                    setLibFilter(nextFilter);
                    setLibSource('all');
                  }}
                  sourceFilter={libSource}
                  onSourceFilterChange={setLibSource}
                  search={libSearch}
                  onSearchChange={setLibSearch}
                  loading={libLoading}
                  fileManagerName={bootstrap?.fileManager || (isMac ? '访达' : '资源管理器')}
                  onOpenPath={handleOpenPath}
                  onRevealPath={handleRevealPath}
                  onCopyLink={handleCopyLink}
                  onReParse={(url) => {
                    setTab('capture');
                    handleSubmitText(url);
                  }}
                  onRename={async (id, title, isParse) => {
                    await mediaRpc('historyRename', { id, title, isParse }).catch(() => {});
                    loadLibrary(libFilter, libSearch, libSource);
                    refreshRecentHistory();
                  }}
                  onDelete={(row, isParse, deleteFile) => {
                    requestHistoryDelete(row.id, isParse, deleteFile, row);
                  }}
                  onBatchDelete={(rows, isParse, deleteFile) => {
                    requestBatchHistoryDelete(rows, isParse, deleteFile);
                  }}
                  onClearAll={async () => {
                    if (clearing) return;
                    setClearing(true);
                    const scope = { category: libFilter, source: libSource || 'all', search: libSearch };
                    try {
                      const ids = await mediaRpc<number[]>('historyClearPreview', { scope });
                      if (ids.length) setHistoryClear({ scope, ids });
                      else notify('info', tr('当前筛选没有匹配记录', 'No records match these filters'));
                    } catch (error) {
                      notify('error', tr('无法预览清空范围', 'Could not preview clear operation'), errorMessage(error));
                    } finally {
                      setClearing(false);
                    }
                  }}
                  onRefresh={() => {
                    loadLibrary(libFilter, libSearch, libSource);
                    refreshFileStates();
                  }}
                />
              </Suspense>
            </motion.section>
          )}
        </AnimatePresence>
      </main>

      {/* Mobile Bottom Navigation Bar (< 640px) with safe-area support */}
      <nav
        aria-label={tr('底部导航', 'Mobile navigation')}
        className="sift-mobile-nav relative z-20 grid shrink-0 grid-cols-3 border-t px-2 pt-1.5 backdrop-blur-xl sm:hidden"
        style={{
          background: 'var(--bg-surface-solid)',
          borderColor: 'var(--border-subtle)',
        }}
      >
        {(
          [
            { id: 'capture' as NavTab, label: tr('解析', 'Capture'), icon: Link2 },
            { id: 'transfers' as NavTab, label: tr('下载', 'Transfers'), icon: ArrowDownToLine },
            { id: 'library' as NavTab, label: tr('资料库', 'Library'), icon: Library },
          ] as const
        ).map((item) => {
          const active = tab === item.id;
          const Icon = item.icon;
          const showBadge = item.id === 'transfers' && activeTransferCount > 0;
          return (
            <button
              key={item.id}
              type="button"
              aria-current={active ? 'page' : undefined}
              onClick={() => setTab(item.id)}
              className="relative flex min-h-[44px] flex-col items-center justify-center gap-0.5 rounded-xl text-[0.71875rem] font-medium transition-colors"
              style={{
                color: active ? 'var(--accent)' : 'var(--text-secondary)',
                background: active ? 'var(--accent-soft)' : undefined,
              }}
            >
              <span className="relative">
                <Icon aria-hidden="true" className="h-[18px] w-[18px]" />
                {showBadge && (
                  <span
                    className="absolute -top-1.5 -right-3 flex h-4 min-w-[16px] items-center justify-center rounded-full px-1 text-[0.625rem] font-semibold text-white tabular-nums"
                    style={{ background: 'var(--accent)' }}
                  >
                    {activeTransferCount}
                  </span>
                )}
              </span>
              <span>{item.label}</span>
            </button>
          );
        })}
      </nav>
        </>
      )}

      {/* Lazy-mounted Native <dialog> Modals — zero cold-start JS parse cost */}
      <Suspense fallback={null}>
        {previewTarget && (
          <WebMediaPreviewModal
            historyId={previewTarget.historyId}
            fallbackTitle={previewTarget.title}
            onClose={() => setPreviewTarget(null)}
          />
        )}

        {(batch.activeShare || shareModal) && (
          <ShareModal
            key={batch.activeShare?.id || 'standalone'}
            data={batch.activeShare?.data || shareModal}
            defaultDownloadDir={settings.download_dir}
            batch={Boolean(batch.activeShare)}
            onClose={(action) => {
              if (batch.activeShare) batch.closeShare(action);
              else setShareModal(null);
            }}
            onAdded={(count) => {
              notify('success', tr(`已添加 ${count} 个下载任务`, `Queued ${count} downloads`));
              if (!batch.activeShare) setTab('transfers');
            }}
            onError={(msg) => notify('error', tr('网盘/频道操作失败', 'Share or channel action failed'), msg)}
            onOpenAccounts={() => setAccountsModal({ open: true, tab: 'pan' })}
          />
        )}

        {historyClear && (
          <ModalDialog
            open
            dismissDisabled={clearing}
            title={tr(`清空 ${historyClear.ids.length} 条记录？`, `Clear ${historyClear.ids.length} records?`)}
            subtitle={tr('本地文件将保留。', 'Local files will be kept.')}
            onClose={() => { if (!clearing) setHistoryClear(null); }}
            footer={
              <>
                <button type="button" disabled={clearing} onClick={() => setHistoryClear(null)}>{tr('取消', 'Cancel')}</button>
                <button
                  type="button"
                  disabled={clearing}
                  className="rounded-lg bg-[var(--danger)] px-3 py-1.5 text-white"
                  onClick={async () => {
                    setClearing(true);
                    try {
                      const count = await mediaRpc<number>('historyClear', historyClear);
                      setHistoryClear(null);
                      void loadLibrary();
                      refreshRecentHistory();
                      notify('success', tr(`已清空 ${count} 条记录`, `Cleared ${count} records`));
                    } catch (error) {
                      notify('error', tr('清空记录失败', 'Could not clear records'), errorMessage(error));
                    } finally {
                      setClearing(false);
                    }
                  }}
                >
                  {clearing ? tr('处理中…', 'Clearing…') : tr('确认清空', 'Clear records')}
                </button>
              </>
            }
          >
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
              <dt>{tr('分类', 'Category')}</dt>
              <dd>{({
                all: tr('全部下载', 'All downloads'), video: tr('视频与图文', 'Videos and posts'),
                cloud: tr('网盘', 'Cloud drives'), bttg: 'BT / TG', parses: tr('解析历史', 'Parse history'),
              })[historyClear.scope.category]}</dd>
              <dt>{tr('来源', 'Source')}</dt>
              <dd>{historyClear.scope.source === 'all' ? tr('全部来源', 'All sources') : providerLabel(historyClear.scope.source, lang)}</dd>
              <dt>{tr('关键词', 'Search')}</dt>
              <dd className="break-all">{historyClear.scope.search || tr('不限', 'Any')}</dd>
            </dl>
          </ModalDialog>
        )}

        {collectionModal && (
          <CollectionModal
            collection={collectionModal}
            onClose={() => setCollectionModal(null)}
            onUpdateCollection={setCollectionModal}
            onParseSelected={(urls) => {
              const newPending = urls.map((u) => ({
                id: `p-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
                url: u,
                status: '正在解析剧集…',
              }));
              setPending((prev) => [...newPending, ...prev]);
              mediaRpc('parse', { urls, probe: false }).catch((e) =>
                notify('error', '批量解析失败', e instanceof Error ? e.message : String(e)),
              );
            }}
            onError={(msg) => notify('error', '加载选集失败', msg)}
          />
        )}

        {clipTarget && (
          <ClipModal
            target={clipTarget}
            onClose={() => setClipTarget(null)}
            onConfirm={(video, optionIndex, section, precise) => {
              handleDownloadVideo(video, optionIndex, section, precise);
            }}
          />
        )}

        {commentVideo && (
          <CommentModal
            video={commentVideo}
            progress={commentProgress}
            onStart={async (url, options) => {
              try {
                const res = await mediaRpc<{ jobId: string }>('commentStart', { url, options });
                setCommentProgress({ jobId: res.jobId, phase: 'init', done: 0, total: 0, message: '准备抓取评论…' });
              } catch (e) {
                notify('error', '启动评论抓取失败', e instanceof Error ? e.message : String(e));
              }
            }}
            onCancel={(jobId) => mediaRpc('commentCancel', { jobId }).catch(() => {})}
            onOpenPath={(path) => mediaRpc('openPath', { path }).catch(() => {})}
            onClose={() => setCommentVideo(null)}
          />
        )}

        {sniffSession && (
          <SniffModal
            session={sniffSession}
            onStartMode={(url, mode) => handleOpenSniff(url, mode)}
            onParseResource={async (sniffId, resourceId) => {
              try {
                const res = await mediaRpc<{ urls: string[] }>('sniffParse', { sniffId, resourceId });
                if (res?.urls?.[0]) {
                  setPending((prev) => [{ id: `p-${Date.now()}`, url: res.urls[0], status: '正在解析嗅探流…' }, ...prev]);
                }
              } catch (e) {
                notify('error', '解析嗅探流失败', e instanceof Error ? e.message : String(e));
              }
            }}
            onClose={() => setSniffSession(null)}
          />
        )}

        {captchaItem && (
          <CaptchaModal item={captchaItem} onClose={() => setCaptchaItem(null)} />
        )}

        {accountsModal.open && (
          <AccountsModal
            open={accountsModal.open}
            initialTab={accountsModal.tab}
            initialSiteUrl={accountsModal.siteUrl}
            onClose={() => setAccountsModal({ open: false })}
            biliAccount={biliAccount}
            siteLogins={siteLogins}
            panAccounts={panAccounts}
            tgStatus={tgStatus}
            gdrive={gdriveState}
            browserAvailable={Boolean(bootstrap?.browserAvailable)}
            browserName={bootstrap?.browserName || ''}
            cryptoLabel={bootstrap?.cryptoLabel || ''}
            onRefreshAll={refreshAccounts}
            onNotify={notify}
          />
        )}

        {settingsModal.open && (
          <SettingsModal
            open={settingsModal.open}
            initialTab={settingsModal.tab}
            onClose={() => setSettingsModal({ open: false })}
            settings={settings}
            bootstrap={bootstrap}
            onUpdateSettings={updateSettings}
            onNotify={notify}
          />
        )}

        {pendingDelete && (
          <ModalDialog
            open={Boolean(pendingDelete)}
            dismissDisabled={deletingBusy}
            onClose={() => !deletingBusy && setPendingDelete(null)}
            title={tr('确认删除本地文件及记录？', 'Delete local file & record?')}
            subtitle={tr('此操作会将目标文件夹中的对应文件移出/删除，并清除软件记录', 'Deletes both the local file/folder on disk and the record in Sift')}
            widthClass="w-[min(92vw,480px)]"
            footer={
              <>
                <button
                  type="button"
                  disabled={deletingBusy}
                  onClick={() => setPendingDelete(null)}
                  className="rounded-xl px-3.5 py-2 text-[0.8125rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)] disabled:opacity-50"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  {tr('取消', 'Cancel')}
                </button>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    disabled={deletingBusy}
                    onClick={async () => {
                      const target = pendingDelete;
                      setDeletingBusy(true);
                      try {
                        if (await target.onDeleteRecordOnly()) setPendingDelete(null);
                      } finally {
                        setDeletingBusy(false);
                      }
                    }}
                    className="rounded-xl px-3.5 py-2 text-[0.8125rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)] disabled:opacity-50"
                    style={{
                      color: 'var(--text-primary)',
                      border: '1px solid var(--border-subtle)',
                    }}
                  >
                    {tr('仅删除记录', 'Record Only')}
                  </button>
                  <button
                    type="button"
                    disabled={deletingBusy}
                    onClick={async () => {
                      const target = pendingDelete;
                      setDeletingBusy(true);
                      try {
                        if (await target.onDeleteWithFile()) setPendingDelete(null);
                      } finally {
                        setDeletingBusy(false);
                      }
                    }}
                    className="rounded-xl px-4 py-2 text-[0.8125rem] font-semibold transition-opacity hover:opacity-90 disabled:opacity-50"
                    style={{
                      background: 'var(--danger)',
                      color: '#FFFFFF',
                    }}
                  >
                    {deletingBusy ? tr('正在删除…', 'Deleting…') : tr('确认删除文件', 'Delete File')}
                  </button>
                </div>
              </>
            }
          >
            <div className="space-y-2.5 text-[0.8125rem]">
              <p className="font-medium" style={{ color: 'var(--text-primary)' }}>
                {pendingDelete.title}
              </p>
              {pendingDelete.path && (
                <div
                  className="selectable whitespace-pre-line break-all rounded-xl px-3 py-2 font-mono text-[0.75rem]"
                  style={{
                    background: 'var(--bg-subtle)',
                    color: 'var(--text-secondary)',
                    border: '1px solid var(--border-subtle)',
                  }}
                >
                  {pendingDelete.path}
                </div>
              )}
              <p className="text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                {isMac
                  ? tr(
                      '文件将被移入系统废纸篓并从下载目录移除；若只想移除软件中的记录，请点击「仅删除记录」。',
                      'The file/folder will be moved to Trash. Click "Record Only" to keep local files.',
                    )
                  : tr(
                      '目标目录中的对应文件/文件夹将被永久删除；若只想移除软件中的记录，请点击「仅删除记录」。',
                      'The target file/folder will be permanently deleted. Click "Record Only" to keep local files.',
                    )}
              </p>
            </div>
          </ModalDialog>
        )}
      </Suspense>

      <ToastStack
        toasts={toasts}
        onDismiss={dismissToast}
      />
    </div>
    </I18nProvider>
  );
}

export default App;
