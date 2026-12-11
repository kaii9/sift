import React, { useEffect, useState } from 'react';
import { motion } from 'framer-motion';
import {
  Check,
  Cpu,
  Download,
  FolderOpen,
  Globe,
  Languages,
  Loader2,
  Monitor,
  Moon,
  Palette,
  RefreshCw,
  Sun,
} from 'lucide-react';
import { ModalDialog } from './ModalDialog';
import type { AppSettings, BootstrapData, LanguageMode, ThemeMode } from '../types';
import { useI18n } from '../lib/i18n';
import { mediaRpc, pickDirectory } from '../lib/ipc';
import { SPRING_SNAPPY } from '../lib/motion';

type SettingsTab = 'appearance' | 'download' | 'network' | 'core';

interface SettingsModalProps {
  open: boolean;
  initialTab?: SettingsTab;
  onClose: () => void;
  settings: AppSettings;
  bootstrap: BootstrapData | null;
  onUpdateSettings: (patch: Partial<AppSettings>) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'error', title: string, detail?: string) => void;
}

const TABS: Array<{
  id: SettingsTab;
  zh: string;
  en: string;
  icon: React.ComponentType<{ className?: string; style?: React.CSSProperties }>;
}> = [
  { id: 'appearance', zh: '外观与通用', en: 'Appearance', icon: Palette },
  { id: 'download', zh: '下载与媒体', en: 'Downloads', icon: Download },
  { id: 'network', zh: '网络与代理', en: 'Network', icon: Globe },
  { id: 'core', zh: '关于与更新', en: 'About', icon: Cpu },
];

const OPTION_LABELS_EN: Record<string, Record<string, string>> = {
  codecPreferences: {
    compat: 'Compatibility first (H.264, plays everywhere)',
    quality: 'Compact size (AV1/VP9/H.265, smaller files)',
    best: 'Highest bitrate (largest file for same resolution)',
  },
  filenameTemplates: {
    title_quality: 'Title [Quality]',
    title: 'Title',
    title_id: 'Title [ID]',
    uploader_title: 'Creator - Title',
  },
  subfolderModes: {
    none: 'No extra subfolder (save into download dir)',
    platform: 'By platform (e.g. Downloads/YouTube/)',
    platform_uploader: 'By platform & creator (e.g. Downloads/YouTube/Author/)',
  },
  subLangModes: {
    zh_orig: 'Chinese + Original (recommended)',
    zh: 'Chinese only (fallback to original)',
    all: 'All human-written subtitles',
  },
  cookieModes: {
    none: 'Disabled',
    browser: 'Read from browser',
    file: 'cookies.txt file',
  },
};

interface OfficialReleaseInfo {
  version: string;
  page: string;
  download: string;
  size: number;
  published: string;
  name: string;
  sections?: Array<{ title: string; items: string[] }>;
}

export const SettingsModal: React.FC<SettingsModalProps> = ({
  open,
  initialTab = 'appearance',
  onClose,
  settings,
  bootstrap,
  onUpdateSettings,
  onNotify,
}) => {
  const { isEn, tr } = useI18n();
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [ytdlpVersion, setYtdlpVersion] = useState('');
  const [ffmpegVersion, setFfmpegVersion] = useState('');
  const [checkingApp, setCheckingApp] = useState(false);
  const [updateState, setUpdateState] = useState<{
    checked: boolean;
    configured: boolean;
    repo: string;
    release: OfficialReleaseInfo | null;
  } | null>(null);

  useEffect(() => {
    if (open) {
      setTab(initialTab);
      mediaRpc<{ current: string; ffmpegVersion?: string }>('coreVersion')
        .then((v) => {
          setYtdlpVersion(v?.current || '');
          if (v?.ffmpegVersion) setFfmpegVersion(v.ffmpegVersion);
        })
        .catch(() => {});
    }
  }, [open, initialTab]);

  const chooseDownloadDir = async () => {
    const dir = await pickDirectory(settings.download_dir);
    if (dir) onUpdateSettings({ download_dir: dir });
  };

  const checkAppUpdate = async () => {
    setCheckingApp(true);
    try {
      const res = await mediaRpc<{
        configured: boolean;
        repo: string;
        current: string;
        release: OfficialReleaseInfo | null;
      }>('appUpdateCheck');
      setUpdateState({
        checked: true,
        configured: Boolean(res?.configured),
        repo: res?.repo || '',
        release: res?.release || null,
      });
      if (!res?.configured) {
        onNotify(
          'info',
          tr('尚未绑定官方发布仓库', 'Official release repo not configured'),
          tr(
            '正式发版时在 pan/internal/sift/update.go 中配置你的 GitHub 仓库即可',
            'Configure your GitHub repo in pan/internal/sift/update.go before publishing releases',
          ),
        );
      } else if (res.release) {
        onNotify(
          'info',
          tr(`发现官方新版本 v${res.release.version}`, `New version available: v${res.release.version}`),
          tr('可在关于页查看更新说明并前往下载', 'View release notes and download in About'),
        );
      } else {
        onNotify(
          'success',
          tr(`当前已是官方最新版本 v${res.current}`, `You are up to date (v${res.current})`),
        );
      }
    } catch (e) {
      onNotify('error', tr('检查官方更新失败', 'Update check failed'), e instanceof Error ? e.message : String(e));
    } finally {
      setCheckingApp(false);
    }
  };

  const optLabel = (group: keyof typeof OPTION_LABELS_EN, key: string, fallback: string) =>
    isEn ? OPTION_LABELS_EN[group]?.[key] || fallback : fallback;

  const ToggleRow = ({
    label,
    desc,
    checked,
    onChange,
  }: {
    label: string;
    desc?: string;
    checked: boolean;
    onChange: (v: boolean) => void;
  }) => (
    <label className="flex cursor-pointer items-center justify-between gap-4 rounded-xl px-3.5 py-2.5 transition-colors hover:bg-[var(--bg-subtle)]">
      <div>
        <p className="text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
          {label}
        </p>
        {desc && (
          <p className="text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
            {desc}
          </p>
        )}
      </div>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        onClick={() => onChange(!checked)}
        className="relative h-5 w-9 shrink-0 rounded-full transition-colors"
        style={{ background: checked ? 'var(--accent)' : 'var(--border-strong)' }}
      >
        <span
          className="block h-3.5 w-3.5 rounded-full bg-white shadow-sm transition-transform"
          style={{ transform: checked ? 'translateX(19px)' : 'translateX(3px)' }}
        />
      </button>
    </label>
  );

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title={tr('偏好设置', 'Settings')}
      subtitle={tr('所有更改自动实时保存', 'Changes are saved automatically')}
      widthClass="w-[min(94vw,660px)]"
    >
      {/* Tab Bar */}
      <div className="mb-4 flex flex-wrap gap-1 rounded-xl p-1" style={{ background: 'var(--bg-subtle)' }}>
        {TABS.map((t) => {
          const Icon = t.icon;
          const active = tab === t.id;
          return (
            <button
              key={t.id}
              type="button"
              onClick={() => setTab(t.id)}
              className="relative flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-[0.75rem] font-medium transition-colors"
              style={{ color: active ? 'var(--text-primary)' : 'var(--text-secondary)' }}
            >
              {active && (
                <motion.span
                  layoutId="sift-settings-tab"
                  transition={SPRING_SNAPPY}
                  className="absolute inset-0 rounded-lg"
                  style={{ background: 'var(--bg-surface-solid)', boxShadow: '0 1px 2px rgba(0,0,0,0.08)' }}
                />
              )}
              <Icon className="relative z-10 h-3.5 w-3.5" style={{ color: active ? 'var(--accent)' : 'currentColor' }} />
              <span className="relative z-10">{tr(t.zh, t.en)}</span>
            </button>
          );
        })}
      </div>

      {/* 1. Appearance & General */}
      {tab === 'appearance' && (
        <div className="space-y-4">
          {/* Language Switcher */}
          <div>
            <p className="mb-2 flex items-center gap-1.5 text-[0.75rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
              <Languages aria-hidden="true" className="h-3.5 w-3.5" />
              <span>{tr('界面语言 / Language', 'Interface Language')}</span>
            </p>
            <div className="grid grid-cols-2 gap-2">
              {(
                [
                  { id: 'zh', label: '简体中文', sub: 'Chinese (Simplified)' },
                  { id: 'en', label: 'English', sub: '英文界面' },
                ] as Array<{ id: LanguageMode; label: string; sub: string }>
              ).map((item) => {
                const active = (settings.language || 'zh') === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    aria-pressed={active}
                    onClick={() => onUpdateSettings({ language: item.id })}
                    className="flex items-center justify-between gap-2 rounded-xl px-3.5 py-2.5 text-left transition-colors"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'var(--bg-subtle)',
                      color: active ? 'var(--accent)' : 'var(--text-primary)',
                      border: `1px solid ${active ? 'var(--border-accent)' : 'transparent'}`,
                    }}
                  >
                    <div>
                      <span className="block text-[0.8125rem] font-semibold">{item.label}</span>
                      <span className="block text-[0.6875rem] opacity-75">{item.sub}</span>
                    </div>
                    {active && <Check aria-hidden="true" className="h-4 w-4 shrink-0" />}
                  </button>
                );
              })}
            </div>
          </div>

          <div>
            <p className="mb-2 text-[0.75rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
              {tr('主题配色（晴川蓝 · 日夜山岚）', 'Appearance Theme')}
            </p>
            <div className="grid grid-cols-3 gap-2">
              {(
                [
                  { id: 'system', label: tr('跟随系统', 'System'), icon: Monitor },
                  { id: 'light', label: tr('日间 · 晴川', 'Light'), icon: Sun },
                  { id: 'dark', label: tr('夜间 · 月色', 'Dark'), icon: Moon },
                ] as Array<{ id: ThemeMode; label: string; icon: React.ComponentType<{ className?: string }> }>
              ).map((item) => {
                const Icon = item.icon;
                const active = settings.theme === item.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => onUpdateSettings({ theme: item.id })}
                    className="flex items-center justify-center gap-2 rounded-xl px-3 py-2.5 text-[0.78125rem] font-medium transition-colors"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'var(--bg-subtle)',
                      color: active ? 'var(--accent)' : 'var(--text-primary)',
                      border: `1px solid ${active ? 'var(--border-accent)' : 'transparent'}`,
                    }}
                  >
                    <Icon className="h-4 w-4" />
                    <span>{item.label}</span>
                  </button>
                );
              })}
            </div>
          </div>

          {/* Font Size Scale Control */}
          <div className="rounded-2xl p-3.5 space-y-2.5" style={{ background: 'var(--bg-subtle)' }}>
            <div className="flex items-center justify-between gap-2">
              <div>
                <p className="text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                  {tr('界面字体大小', 'Interface Scale')}
                </p>
                <p className="text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
                  {tr(
                    '全局等比缩放文字与控件间距，也可随时使用 ⌘+ / ⌘- / ⌘0 调整',
                    'Scale text and spacing globally; also adjustable with ⌘+ / ⌘- / ⌘0',
                  )}
                </p>
              </div>
              <span
                className="shrink-0 rounded-lg px-2 py-0.5 text-[0.78125rem] font-semibold tabular-nums"
                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
              >
                {settings.font_scale || 100}%
              </span>
            </div>

            <div className="flex items-center gap-3">
              <span className="text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>A</span>
              <input
                type="range"
                aria-label={tr('界面字体大小百分比', 'Interface font scale percentage')}
                min={85}
                max={130}
                step={5}
                value={settings.font_scale || 100}
                onChange={(e) => onUpdateSettings({ font_scale: Number(e.target.value) })}
                className="h-1.5 flex-1 cursor-pointer accent-[var(--accent)]"
              />
              <span className="text-[0.9375rem] font-medium" style={{ color: 'var(--text-secondary)' }}>A</span>
            </div>

            <div className="grid grid-cols-4 gap-1.5">
              {[
                { val: 90, label: tr('紧凑 90%', 'Compact 90%') },
                { val: 100, label: tr('标准 100%', 'Default 100%') },
                { val: 110, label: tr('舒适 110%', 'Comfy 110%') },
                { val: 120, label: tr('大号 120%', 'Large 120%') },
              ].map((preset) => {
                const active = (settings.font_scale || 100) === preset.val;
                return (
                  <button
                    key={preset.val}
                    type="button"
                    onClick={() => onUpdateSettings({ font_scale: preset.val })}
                    className="rounded-lg py-1.5 text-[0.75rem] font-medium transition-colors"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'var(--bg-surface-solid)',
                      color: active ? 'var(--accent)' : 'var(--text-secondary)',
                      border: `1px solid ${active ? 'var(--border-accent)' : 'var(--border-subtle)'}`,
                    }}
                  >
                    {preset.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="space-y-1">
            <ToggleRow
              label={tr('纯黑 OLED 深色模式', 'Pure Black OLED Dark Mode')}
              desc={tr('深色主题下使用 #000000 纯黑画布，呈现更深邃的极简对比度', 'Use a true #000000 canvas in Dark Mode for higher contrast')}
              checked={settings.dark_oled}
              onChange={(v) => onUpdateSettings({ dark_oled: v })}
            />
            <ToggleRow
              label={tr('粘贴链接后自动开始解析', 'Auto-parse on Paste')}
              desc={tr('在抓取框粘贴链接时立即触发解析，无需再按回车', 'Immediately parse links when pasted into an empty box')}
              checked={settings.auto_parse_clipboard}
              onChange={(v) => onUpdateSettings({ auto_parse_clipboard: v })}
            />
            <ToggleRow
              label={tr('关闭窗口时最小化至菜单栏托盘', 'Minimize to Tray on Close')}
              desc={tr('后台继续完成下载任务，随时可从托盘或 Dock 唤回', 'Keep downloads running in the background when closing the window')}
              checked={settings.close_to_tray}
              onChange={(v) => onUpdateSettings({ close_to_tray: v })}
            />
            <ToggleRow
              label={tr('任务完成时发送系统通知', 'System Notification on Completion')}
              desc={tr('窗口在后台或托盘时通过系统通知提醒下载完成', 'Send a native OS notification when a download finishes')}
              checked={settings.notify_done}
              onChange={(v) => onUpdateSettings({ notify_done: v })}
            />
            <ToggleRow
              label={tr('任务完成时播放提示音', 'Play Sound on Completion')}
              checked={settings.notify_sound}
              onChange={(v) => onUpdateSettings({ notify_sound: v })}
            />
            <ToggleRow
              label={tr('全部下载完成后自动打开目录', 'Open Folder When All Done')}
              checked={settings.open_dir_when_done}
              onChange={(v) => onUpdateSettings({ open_dir_when_done: v })}
            />
          </div>
        </div>
      )}

      {/* 2. Download & Media */}
      {tab === 'download' && (
        <div className="space-y-4">
          <div>
            <label className="mb-1.5 block text-[0.75rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
              {tr('默认保存目录', 'Default Download Folder')}
            </label>
            <div className="flex gap-2">
              <input
                type="text"
                value={settings.download_dir}
                readOnly
                className="h-9 flex-1 truncate rounded-xl px-3 text-[0.78125rem] outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              />
              <button
                type="button"
                onClick={chooseDownloadDir}
                className="flex shrink-0 items-center gap-1.5 rounded-xl px-3.5 text-[0.75rem] font-medium hover:bg-[var(--bg-subtle-hover)]"
                style={{ background: 'var(--bg-subtle)', color: 'var(--text-primary)' }}
              >
                <FolderOpen className="h-3.5 w-3.5" />
                {tr('更改', 'Change')}
              </button>
            </div>
          </div>

          <div className="grid grid-cols-3 gap-2.5">
            <div>
              <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('同时下载数 (1-10)', 'Max Concurrent (1-10)')}
              </label>
              <input
                type="number"
                min={1}
                max={10}
                value={settings.max_concurrent}
                onChange={(e) => onUpdateSettings({ max_concurrent: Number(e.target.value) || 3 })}
                className="h-9 w-full rounded-xl px-3 text-[0.8125rem] tabular-nums outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              />
            </div>
            <div>
              <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('单文件连接数 (1-32)', 'Connections (1-32)')}
              </label>
              <input
                type="number"
                min={1}
                max={32}
                value={settings.connections}
                onChange={(e) => onUpdateSettings({ connections: Number(e.target.value) || 8 })}
                className="h-9 w-full rounded-xl px-3 text-[0.8125rem] tabular-nums outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              />
            </div>
            <div>
              <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('分片线程 (1-16)', 'Fragment Threads (1-16)')}
              </label>
              <input
                type="number"
                min={1}
                max={16}
                value={settings.fragment_threads}
                onChange={(e) => onUpdateSettings({ fragment_threads: Number(e.target.value) || 4 })}
                className="h-9 w-full rounded-xl px-3 text-[0.8125rem] tabular-nums outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              />
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('视频编码偏好', 'Video Codec Preference')}
              </label>
              <select
                value={settings.codec_preference}
                onChange={(e) => onUpdateSettings({ codec_preference: e.target.value })}
                className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              >
                {Object.entries(bootstrap?.optionLabels.codecPreferences || {}).map(([k, v]) => (
                  <option key={k} value={k}>
                    {optLabel('codecPreferences', k, v)}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('文件名格式', 'Filename Template')}
              </label>
              <select
                value={settings.filename_template}
                onChange={(e) => onUpdateSettings({ filename_template: e.target.value })}
                className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              >
                {Object.entries(bootstrap?.optionLabels.filenameTemplates || {}).map(([k, v]) => (
                  <option key={k} value={k}>
                    {optLabel('filenameTemplates', k, v)}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('子文件夹整理', 'Subfolder Organization')}
              </label>
              <select
                value={settings.subfolder}
                onChange={(e) => onUpdateSettings({ subfolder: e.target.value })}
                className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              >
                {Object.entries(bootstrap?.optionLabels.subfolderModes || {}).map(([k, v]) => (
                  <option key={k} value={k}>
                    {optLabel('subfolderModes', k, v)}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('字幕语言策略', 'Subtitle Languages')}
              </label>
              <select
                value={settings.sub_langs}
                onChange={(e) => onUpdateSettings({ sub_langs: e.target.value })}
                className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              >
                {Object.entries(bootstrap?.optionLabels.subLangModes || {}).map(([k, v]) => (
                  <option key={k} value={k}>
                    {optLabel('subLangModes', k, v)}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="space-y-1">
            <ToggleRow
              label={tr('将封面写入视频 / 音频元数据', 'Embed Thumbnail into Media Metadata')}
              checked={settings.embed_cover}
              onChange={(v) => onUpdateSettings({ embed_cover: v })}
            />
            <ToggleRow
              label={tr('列出 HDR / 杜比视界高动态范围流', 'Show HDR / Dolby Vision Streams')}
              checked={settings.show_hdr}
              onChange={(v) => onUpdateSettings({ show_hdr: v })}
            />
            <ToggleRow
              label={tr('B站弹幕自动烧录压制版', 'Burn Bilibili Danmaku into Video')}
              desc={tr(
                '利用内置 FFmpeg 将弹幕硬压进视频（macOS 自动启用硬件加速），任意播放器直接可见',
                'Hard-burn danmaku via bundled FFmpeg (hardware-accelerated on macOS) for universal playback',
              )}
              checked={settings.burn_danmaku}
              onChange={(v) => onUpdateSettings({ burn_danmaku: v })}
            />
            {settings.burn_danmaku && (
              <ToggleRow
                label={tr('烧录弹幕后同时保留无弹幕原视频', 'Keep Original Video Without Danmaku')}
                desc={tr('关闭时仅保留压制后的 [弹幕版] 视频以节省空间', 'When off, only keeps the burned-in copy to save disk space')}
                checked={settings.keep_original}
                onChange={(v) => onUpdateSettings({ keep_original: v })}
              />
            )}
            <ToggleRow
              label={tr('下载完成后自动上传至 Google Drive', 'Auto-upload to Google Drive')}
              checked={settings.cloud_upload}
              onChange={(v) => onUpdateSettings({ cloud_upload: v })}
            />
            <ToggleRow
              label={tr('上传 Google Drive 后保留本地文件', 'Keep Local Copy After Upload')}
              checked={settings.cloud_keep_local}
              onChange={(v) => onUpdateSettings({ cloud_keep_local: v })}
            />
          </div>
        </div>
      )}

      {/* 3. Network & Proxy */}
      {tab === 'network' && (
        <div className="space-y-4">
          <div>
            <label className="mb-1 block text-[0.75rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
              {tr('网络代理（留空则自动跟随系统代理）', 'Network Proxy (leave blank to follow OS proxy)')}
            </label>
            <input
              type="text"
              value={settings.proxy}
              onChange={(e) => onUpdateSettings({ proxy: e.target.value })}
              placeholder={
                bootstrap?.systemProxy
                  ? tr(`系统当前代理：${bootstrap.systemProxy}`, `System proxy: ${bootstrap.systemProxy}`)
                  : tr('例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:7890', 'e.g. http://127.0.0.1:7890 or socks5://127.0.0.1:7890')
              }
              className="h-9 w-full rounded-xl px-3 text-[0.78125rem] outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
            <p className="mt-1.5 text-[0.6875rem] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
              {settings.proxy.trim()
                ? tr(`当前生效：手动代理（${settings.proxy.trim()}）`, `Active: Custom proxy (${settings.proxy.trim()})`)
                : bootstrap?.systemProxy
                  ? tr(`当前生效：自动跟随系统代理（${bootstrap.systemProxy}）`, `Active: OS proxy (${bootstrap.systemProxy})`)
                  : tr(
                      '未检测到系统代理端口：若开启了 Clash / Surge 等 TUN 模式会自动接管流量，无需填写；若使用本地代理端口请手动填写。',
                      'No OS proxy port detected. TUN-mode VPNs work automatically; otherwise enter your local proxy address.',
                    )}
            </p>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('额外 Cookie 来源', 'Extra Cookie Source')}
              </label>
              <select
                value={settings.cookie_mode}
                onChange={(e) => onUpdateSettings({ cookie_mode: e.target.value })}
                className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
                style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              >
                {Object.entries(bootstrap?.optionLabels.cookieModes || {}).map(([k, v]) => (
                  <option key={k} value={k}>
                    {optLabel('cookieModes', k, v)}
                  </option>
                ))}
              </select>
            </div>
            {settings.cookie_mode === 'browser' && (
              <div>
                <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                  {tr('读取浏览器', 'Browser')}
                </label>
                <select
                  value={settings.cookie_browser}
                  onChange={(e) => onUpdateSettings({ cookie_browser: e.target.value })}
                  className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
                  style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
                >
                  {(bootstrap?.optionLabels.browsers || ['safari', 'chrome', 'edge', 'firefox']).map((b) => (
                    <option key={b} value={b}>
                      {b}
                    </option>
                  ))}
                </select>
              </div>
            )}
          </div>

          <div>
            <label className="mb-1 block text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('YouTube Data API v3 密钥（可选，用于高速导出评论）', 'YouTube Data API v3 Key (optional, faster comment export)')}
            </label>
            <input
              type="password"
              value={settings.yt_api_key}
              onChange={(e) => onUpdateSettings({ yt_api_key: e.target.value })}
              placeholder={tr('留空则使用免密钥网页接口', 'Leave blank to use keyless web endpoint')}
              className="h-9 w-full rounded-xl px-3 text-[0.78125rem] outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
          </div>
        </div>
      )}

      {/* 4. Official App Updates & Runtime Info */}
      {tab === 'core' && (
        <div className="space-y-4">
          {/* App Identity + Official Release Check */}
          <div className="space-y-3 rounded-2xl p-4" style={{ background: 'var(--bg-subtle)' }}>
            <div className="flex items-center gap-3.5">
              <img
                src="/sift-icon.png"
                alt="Sift"
                className="h-12 w-12 shrink-0 rounded-xl"
                style={{ boxShadow: 'var(--qc-icon-ring)' }}
              />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="text-[0.9375rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                    {tr('Sift · 析流', 'Sift')}
                  </p>
                  <span
                    className="rounded-md px-1.5 py-0.5 text-[0.71875rem] font-medium tabular-nums"
                    style={{ background: 'var(--bg-surface-solid)', color: 'var(--text-secondary)' }}
                  >
                    v{bootstrap?.appVersion || '2.7.0'}
                  </span>
                  {updateState?.checked && updateState.configured && !updateState.release && (
                    <span
                      className="rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                      style={{ background: 'var(--success-soft)', color: 'var(--success)' }}
                    >
                      {tr('已是最新', 'Up to date')}
                    </span>
                  )}
                </div>
                <p className="mt-0.5 text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                  {tr('Tauri 2 + React/TS · Go 1.25 统一引擎 · yt-dlp / FFmpeg', 'Tauri 2 + React/TS · Unified Go 1.25 Engine · yt-dlp / FFmpeg')}
                </p>
              </div>
              <button
                type="button"
                disabled={checkingApp}
                onClick={checkAppUpdate}
                className="flex h-8 shrink-0 items-center gap-1.5 rounded-xl px-3 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)] disabled:opacity-50"
                style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
              >
                {checkingApp ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
                <span>{tr('检查官方更新', 'Check Updates')}</span>
              </button>
            </div>

            {updateState?.checked && !updateState.configured && (
              <div
                className="rounded-xl px-3 py-2 text-[0.75rem]"
                style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-secondary)' }}
              >
                {tr(
                  '尚未配置官方发布仓库。后续发版时在 pan/internal/sift/update.go 填入你的 GitHub 仓库（owner/repo），即可自动检测新版安装包。',
                  'No official release repository configured yet. Set your GitHub owner/repo in pan/internal/sift/update.go to enable automatic update checks.',
                )}
              </div>
            )}

            {updateState?.release && (
              <div
                className="space-y-2.5 rounded-xl p-3.5"
                style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-accent)' }}
              >
                <div className="flex items-center justify-between gap-2">
                  <p className="text-[0.8125rem] font-semibold" style={{ color: 'var(--accent)' }}>
                    {tr(`发现官方新版本 v${updateState.release.version}`, `New version v${updateState.release.version} available`)}
                  </p>
                  <button
                    type="button"
                    onClick={() => mediaRpc('openUrl', { url: updateState.release!.page || updateState.release!.download }).catch(() => {})}
                    className="rounded-lg px-3 py-1 text-[0.75rem] font-semibold"
                    style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                  >
                    {tr('前往下载', 'Download')}
                  </button>
                </div>
                {updateState.release.sections && updateState.release.sections.length > 0 && (
                  <div className="space-y-1.5 text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                    {updateState.release.sections.map((sec, idx) => (
                      <div key={idx}>
                        {sec.title && (
                          <p className="font-medium" style={{ color: 'var(--text-primary)' }}>
                            {sec.title}
                          </p>
                        )}
                        <ul className="list-disc pl-4 space-y-0.5">
                          {sec.items.slice(0, 6).map((it, j) => (
                            <li key={j}>{it}</li>
                          ))}
                        </ul>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>

          {/* Read-only Runtime Environment Info (no runtime engine hot-patching) */}
          <div className="space-y-2.5 rounded-2xl p-4" style={{ background: 'var(--bg-subtle)' }}>
            <div>
              <p className="text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                {tr('运行环境与内置组件', 'Runtime & Bundled Components')}
              </p>
              <p className="mt-0.5 text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
                {tr(
                  '解析内核与依赖随官方版本统一锁定发布，不在运行时热替换，保证稳定性',
                  'Bundled components are version-pinned with each release for reliability.',
                )}
              </p>
            </div>

            <div className="grid grid-cols-2 gap-2.5 pt-2 text-[0.75rem]" style={{ borderTop: '1px solid var(--border-subtle)' }}>
              <div className="flex items-center gap-1.5" style={{ color: 'var(--text-secondary)' }}>
                <span>{tr('内置解析引擎：', 'Extractor: ')}yt-dlp {ytdlpVersion || tr('已内置', 'Bundled')}</span>
              </div>
              <div className="flex items-center gap-1.5" style={{ color: bootstrap?.ffmpegOk ? 'var(--success)' : 'var(--warning)' }}>
                <Check className="h-3.5 w-3.5 shrink-0" />
                <span>
                  FFmpeg: {' '}
                  {bootstrap?.ffmpegOk
                    ? `${bootstrap.ffmpegBundled ? tr('已内置', 'Bundled') : tr('已就绪', 'Ready')}${
                        ffmpegVersion || bootstrap.ffmpegVersion ? ` ${ffmpegVersion || bootstrap.ffmpegVersion}` : ''
                      }`
                    : tr('未检测到', 'Missing')}
                </span>
              </div>
              <div className="flex items-center gap-1.5" style={{ color: 'var(--text-secondary)' }}>
                <span>{tr('JS 运行时：', 'JS Runtime: ')}{bootstrap?.jsRuntime.version || tr('按需自动准备', 'Bundled QuickJS')}</span>
              </div>
              <div className="flex items-center gap-1.5" style={{ color: 'var(--text-secondary)' }}>
                <span>{tr('运行环境：', 'Platform: ')}{bootstrap?.osLabel || 'macOS'}</span>
              </div>
              <div className="col-span-2 flex items-center gap-1.5" style={{ color: 'var(--text-secondary)' }}>
                <span>{tr('凭据加密：', 'Credentials: ')}{bootstrap?.cryptoLabel || tr('本地加密', 'Local AES-256-GCM')}</span>
              </div>
            </div>
          </div>
        </div>
      )}
    </ModalDialog>
  );
};
