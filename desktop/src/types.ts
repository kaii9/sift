export type ThemeMode = 'system' | 'light' | 'dark';
export type LanguageMode = 'zh' | 'en';
export type NavTab = 'capture' | 'transfers' | 'library';

export interface AppSettings {
  download_dir: string;
  max_concurrent: number;
  fragment_threads: number;
  connections: number;
  speed_limit_kbps: number;
  filename_template: string;
  codec_preference: string;
  proxy: string;
  cookie_mode: string;
  cookie_browser: string;
  cookie_file: string;
  auto_parse_clipboard: boolean;
  save_cover: boolean;
  embed_cover: boolean;
  subfolder: string;
  notify_done: boolean;
  notify_sound: boolean;
  open_dir_when_done: boolean;
  save_danmaku: boolean;
  burn_danmaku: boolean;
  danmaku_fps: number;
  danmaku_4k_60: boolean;
  keep_original: boolean;
  close_to_tray: boolean;
  hotkey: string;
  check_core_update: boolean;
  auto_core_update: boolean;
  core_channel: string;
  show_hdr: boolean;
  cloud_upload: boolean;
  cloud_keep_local: boolean;
  check_app_update: boolean;
  save_subs: boolean;
  sub_langs: string;
  yt_api_key: string;
  font_scale: number;
  dark_oled: boolean;
  theme: ThemeMode;
  language: LanguageMode;
  preset: string;
  remote_enabled?: boolean;
  remote_bind?: 'tailscale' | 'lan' | 'cloudflare' | 'localhost' | string;
  remote_port?: number;
  remote_trust_tailscale?: boolean;
}

export interface RemoteStatus {
  running: boolean;
  enabled: boolean;
  bind: string;
  port: number;
  trustTailscale?: boolean;
  listenAddr: string;
  loopbackAddr?: string;
  urls: string[];
  pairUrls: string[];
  qrDataUrl?: string;
  token?: string;
  tailscaleIp?: string;
  lanIps: string[];
  tailscaleMissing: boolean;
  tunnelUrl?: string;
  tunnelState?: 'starting' | 'running' | 'missing' | 'error' | string;
  tunnelError?: string;
  cloudflaredFound?: boolean;
  cloudflaredPath?: string;
  webDirReady: boolean;
  webDir?: string;
  error?: string;
}

export interface BotAdapterStatus {
  enabled: boolean;
  connected: boolean;
  state: 'off' | 'connecting' | 'connected' | 'error' | string;
  botName?: string;
  botUsername?: string;
  lastSeenUserId?: string;
  lastError?: string;
  hasSecret: boolean;
  secretPreview?: string;
  allowedUsers: string;
  autoDownload: boolean;
  sendFile: boolean;
  appId?: string;
  domain?: 'feishu' | 'lark' | string;
}

export interface BotStatus {
  qualityPreset: 'best' | '1080p' | '720p' | 'audio' | string;
  telegram: BotAdapterStatus;
  feishu: BotAdapterStatus;
}

export interface RemoteFileItem {
  name: string;
  rel: string;
  size: number;
  mime: string;
  url: string;
  downloadUrl: string;
  kind: 'video' | 'audio' | 'image' | 'markdown' | 'other';
  isPrimary: boolean;
}

export interface RemoteFileMeta {
  id: number;
  title: string;
  platform: string;
  contentType: string;
  files: RemoteFileItem[];
}

export interface QualityOption {
  index: number;
  label: string;
  tag: string;
  format: string;
  kind: 'video' | 'audio' | 'gallery' | string;
  res: number;
  resolutionKnown?: boolean;
  size: number;
  sizeText: string;
  convert: string;
  audioCodec?: string;
  audioLanguage?: string;
}

export interface ParsedCollectionBrief {
  collectionId?: string;
  title: string;
  kind: string;
  summary: string;
  count: number;
  lazy: boolean;
}

export type ContentType =
  | 'video'
  | 'gallery'
  | 'audio'
  | 'pan'
  | 'torrent'
  | 'telegram'
  | 'collection';

export interface ParsedVideo {
  videoId: string;
  url: string;
  webpageUrl: string;
  title: string;
  platform: string;
  duration: number;
  uploader: string;
  thumbnail: string;
  thumbKey?: string;
  thumbData?: string;
  contentType?: ContentType;
  locked: string;
  isGallery: boolean;
  gallerySummary: string;
  galleryCount: number;
  hasDanmaku: boolean;
  hasSubs: boolean;
  subCount: number;
  commentSupported: boolean;
  options: QualityOption[];
  collection: ParsedCollectionBrief | null;
  downloaded: Array<{ quality: string; filepath: string; ts: number; exists: boolean }>;
}

export interface CollectionEntry {
  index: number;
  id: string;
  title: string;
  url: string;
  duration: number;
  uploader: string;
  thumbnail: string;
  selected: boolean;
}

export interface CollectionSource {
  key: string;
  label: string;
  count: number;
}

export interface ParsedCollection {
  collectionId: string;
  title: string;
  platform: string;
  kind: string;
  summary: string;
  lazy: boolean;
  activeSource: string;
  sources: CollectionSource[];
  entries: CollectionEntry[];
}

export interface MediaTask {
  id: string;
  numericId: number;
  engine: 'media';
  rev?: number;
  title: string;
  platform: string;
  uploader: string;
  url: string;
  thumbnail: string;
  thumbKey?: string;
  thumbData?: string;
  quality: string;
  optionLabel: string;
  kind: string;
  status: 'queued' | 'running' | 'merging' | 'paused' | 'done' | 'exists' | 'failed' | 'canceled';
  statusText: string;
  stage: string;
  progress: number;
  speed: number;
  eta: number | null;
  downloaded: number;
  total: number;
  filepath: string;
  outDir: string;
  packageDir?: string;
  historyId?: number;
  fileExists?: boolean;
  error: string;
  needsLogin: boolean;
  saveCover: boolean;
  saveSubs: boolean;
  saveDanmaku: boolean;
  section: [number, number] | null;
  extras: string[];
  burnedPath: string;
  clientRequestId?: string;
  subtitleStatus?: string;
  warnings?: string[];
}

export interface PanTask {
  id: string;
  ownedFiles?: string[];
  provider: string;
  name: string;
  size: number;
  downloaded: number;
  speed?: number;
  eta?: number;
  status: 'queued' | 'running' | 'paused' | 'completed' | 'failed';
  phase?: string;
  error?: string;
  filePath?: string;
  saveDir?: string;
  packageDir?: string;
  sourceKind?: string;
  fileExists?: boolean;
  files?: number;
}

export interface GDriveJob {
  id: number;
  title: string;
  path: string;
  folder: string[];
  status: 'queued' | 'running' | 'done' | 'failed' | 'canceled';
  progress: number;
  done: number;
  size: number;
  error: string;
  link: string;
}

export interface DuplicatePeer {
  id: number;
  title: string;
  platform: string;
  sourceKey?: string;
  sourceLabel?: string;
  quality?: string;
  filepath?: string;
}

export interface SubtitleMatch {
  text: string;
  startSec: number;
  startMs: number;
  endMs: number;
  timecode: string;
  lang?: string;
  filepath?: string;
}

export interface HistoryRow {
  id: number;
  title: string;
  orig_title?: string;
  platform: string;
  uploader: string;
  url: string;
  quality?: string;
  info?: string;
  filepath?: string;
  packageDir?: string;
  size: number;
  ts: number;
  kind: string;
  count: number;
  exists?: boolean;
  thumb?: string;
  thumbKey?: string;
  thumbData?: string;
  contentType?: ContentType;
  content_type?: string;
  category?: 'video' | 'cloud' | 'bttg' | string;
  sourceKey?: string;
  sourceLabel?: string;
  contentHash?: string;
  duplicates?: DuplicatePeer[];
  subtitleMatches?: SubtitleMatch[];
}

export interface SourceFacet {
  key: string;
  label: string;
  category: 'video' | 'cloud' | 'bttg' | string;
  count: number;
}

export interface HistoryFacets {
  total: number;
  byCategory: Record<string, number>;
  byContentType?: Record<string, number>;
  sources: SourceFacet[];
}

export interface SiteLoginItem {
  key: string;
  name: string;
  url: string;
  loggedIn: boolean;
  count: number;
  saved: number;
}

export interface BiliAccount {
  loggedIn: boolean;
  expired?: boolean;
  name?: string;
  mid?: number;
  vip?: boolean;
  vip_label?: string;
  error?: string;
}

export interface PanAccountView {
  provider: string;
  providerName?: string;
  loggedIn: boolean;
  uid?: string;
  nickname?: string;
  vip?: string;
  isVip?: boolean;
  canLogin?: boolean;
  note?: string;
}

export interface TgUser {
  id?: number;
  name?: string;
  username?: string;
  phone?: string;
}

export interface TgStatus {
  hasApi?: boolean;
  builtinApi?: boolean;
  customApi?: boolean;
  apiId?: number;
  loggedIn?: boolean;
  user?: TgUser;
  login?: string;
}

export interface SniffResource {
  resourceId: string;
  key: string;
  kind: string;
  url: string;
  label: string;
  describe: string;
  pageTitle: string;
  mime: string;
  size: number;
  duration: number;
  heights: number[];
  codec: string;
  live: boolean;
  protected: boolean;
  small: boolean;
}

export interface BootstrapData {
  appName: string;
  appCnName: string;
  appVersion: string;
  platform: string;
  osLabel: string;
  fileManager: string;
  cryptoLabel: string;
  dataDir: string;
  panDataDir: string;
  downloadDir: string;
  settings: AppSettings;
  optionLabels: {
    filenameTemplates: Record<string, string>;
    codecPreferences: Record<string, string>;
    cookieModes: Record<string, string>;
    subfolderModes: Record<string, string>;
    subLangModes: Record<string, string>;
    browsers: string[];
  };
  ffmpegOk: boolean;
  ffmpegBundled?: boolean;
  ffmpegVersion?: string;
  ffprobeOk?: boolean;
  ffmpegDir: string;
  jsRuntime: { supported: boolean; version: string; bundled?: boolean };
  browserAvailable: boolean;
  browserName: string;
  biliLoggedIn: boolean;
  siteLogins: SiteLoginItem[];
  gdrive: {
    available: boolean;
    connected: boolean;
    email: string;
    jobs: GDriveJob[];
  };
  historyCounts: {
    downloads: number;
    video: number;
    pan: number;
    parses: number;
  };
  tasks: MediaTask[];
  systemProxy: string;
}

export interface EngineStatus {
  mediaAlive: boolean;
  panAlive: boolean;
  mediaError: string;
  panError: string;
  readyPayload: Record<string, unknown> | null;
}

export interface ShareEntry {
  id: string;
  name: string;
  isDir: boolean;
  size: number;
  path?: string;
  relPath?: string;
}

export interface ShareSession {
  sessionId: string;
  provider: string;
  title: string;
  rootId?: string;
  entries: ShareEntry[];
  needPwd?: boolean;
  link?: Record<string, unknown>;
}

export interface ToastItem {
  id: string;
  tone: 'info' | 'success' | 'warning' | 'error';
  title: string;
  detail?: string;
}
