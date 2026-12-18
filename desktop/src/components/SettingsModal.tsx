import React, { useEffect, useState } from 'react';
import { motion } from 'framer-motion';
import {
  Bot,
  Check,
  Cloud,
  Copy,
  Cpu,
  Download,
  FolderOpen,
  Gauge,
  Globe,
  KeyRound,
  Languages,
  Loader2,
  Monitor,
  Moon,
  Palette,
  RefreshCw,
  Scissors,
  ShieldCheck,
  Smartphone,
  Sparkles,
  Sun,
  Terminal,
} from 'lucide-react';
import { ModalDialog } from './ModalDialog';
import { BotSettingsPanel } from './BotSettingsPanel';
import type { AppSettings, BootstrapData, LanguageMode, RemoteStatus, ThemeMode } from '../types';
import { useI18n } from '../lib/i18n';
import { isTauri, listenMediaEvents, mediaRpc, pickDirectory, writeClipboard } from '../lib/ipc';
import { SPRING_SNAPPY } from '../lib/motion';

type SettingsTab = 'appearance' | 'download' | 'network' | 'bots' | 'core';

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
  desktopOnly?: boolean;
}> = [
  { id: 'appearance', zh: '外观与通用', en: 'Appearance', icon: Palette },
  { id: 'download', zh: '下载与媒体', en: 'Downloads', icon: Download },
  { id: 'network', zh: '网络与手机访问', en: 'Network & Remote', icon: Globe },
  { id: 'bots', zh: '机器人遥控', en: 'Bots', icon: Bot, desktopOnly: true },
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
  const [remoteStatus, setRemoteStatus] = useState<RemoteStatus | null>(null);
  const [remoteBusy, setRemoteBusy] = useState(false);
  const [installingCloudflared, setInstallingCloudflared] = useState(false);
  const [remotePortDraft, setRemotePortDraft] = useState(String(settings.remote_port || 8787));
  const [showRemoteToken, setShowRemoteToken] = useState(false);
  const [speedLimitDraft, setSpeedLimitDraft] = useState(() =>
    settings.speed_limit_kbps > 0 ? String(Number((settings.speed_limit_kbps / 1024).toFixed(2))) : '',
  );

  useEffect(() => {
    setSpeedLimitDraft(
      settings.speed_limit_kbps > 0 ? String(Number((settings.speed_limit_kbps / 1024).toFixed(2))) : '',
    );
  }, [settings.speed_limit_kbps]);

  const commitSpeedLimitDraft = (raw: string) => {
    const trimmed = raw.trim();
    if (!trimmed) {
      if (settings.speed_limit_kbps !== 0) onUpdateSettings({ speed_limit_kbps: 0 });
      setSpeedLimitDraft('');
      return;
    }
    const parsed = Number(trimmed);
    if (!Number.isFinite(parsed) || parsed <= 0) {
      if (settings.speed_limit_kbps !== 0) onUpdateSettings({ speed_limit_kbps: 0 });
      setSpeedLimitDraft('');
      return;
    }
    const clampedMB = Math.min(1024, parsed);
    const kbps = Math.max(64, Math.min(1048576, Math.round(clampedMB * 1024)));
    onUpdateSettings({ speed_limit_kbps: kbps });
    setSpeedLimitDraft(String(Number((kbps / 1024).toFixed(2))));
  };

  const formatSpeedLimitBadge = (kbps: number) => {
    if (!kbps || kbps <= 0) return tr('不限速', 'Unlimited');
    if (kbps >= 1024) {
      const mb = kbps / 1024;
      const text = Number.isInteger(mb) ? String(mb) : mb.toFixed(1).replace(/\.0$/, '');
      return `≤ ${text} MB/s`;
    }
    return `≤ ${kbps} KB/s`;
  };

  const loadRemoteStatus = () => {
    if (!isTauri()) return;
    mediaRpc<RemoteStatus>('remoteStatus')
      .then((st) => {
        if (st) {
          setRemoteStatus(st);
          setRemotePortDraft(String(st.port || 8787));
        }
      })
      .catch(() => {});
  };

  useEffect(() => {
    if (!open || !isTauri()) return;
    let active = true;
    let unlisten: (() => void) | null = null;
    void listenMediaEvents((ev) => {
      if (!active || ev.event !== 'remoteStatus' || !ev.data) return;
      const st = ev.data as RemoteStatus;
      setRemoteStatus(st);
      if (st.port) setRemotePortDraft(String(st.port));
    }).then((fn) => {
      if (active) unlisten = fn;
      else fn();
    });
    return () => {
      active = false;
      unlisten?.();
    };
  }, [open]);

  useEffect(() => {
    if (!open || !isTauri() || remoteStatus?.tunnelState !== 'starting') return;
    const timer = window.setInterval(loadRemoteStatus, 1500);
    return () => window.clearInterval(timer);
  }, [open, remoteStatus?.tunnelState]);

  useEffect(() => {
    if (open) {
      setTab(initialTab);
      setShowRemoteToken(false);
      mediaRpc<{ current: string; ffmpegVersion?: string }>('coreVersion')
        .then((v) => {
          setYtdlpVersion(v?.current || '');
          if (v?.ffmpegVersion) setFfmpegVersion(v.ffmpegVersion);
        })
        .catch(() => {});
      loadRemoteStatus();
    }
  }, [open, initialTab]);

  const applyRemoteConfig = async (patch: {
    enabled?: boolean;
    bind?: string;
    port?: number;
    trustTailscale?: boolean;
  }) => {
    if (!isTauri() || remoteBusy) return;
    setRemoteBusy(true);
    try {
      const next = await mediaRpc<RemoteStatus>('remoteConfigure', patch);
      setRemoteStatus(next);
      setRemotePortDraft(String(next.port || 8787));
      onUpdateSettings({
        remote_enabled: next.enabled,
        remote_bind: next.bind,
        remote_port: next.port,
        remote_trust_tailscale: Boolean(next.trustTailscale),
      });
      if (next.error) {
        onNotify('error', tr('远程访问启动失败', 'Remote server error'), next.error);
      } else if (next.bind === 'cloudflare' && next.tunnelError) {
        onNotify('warning', tr('Cloudflare 隧道提示', 'Cloudflare Tunnel notice'), next.tunnelError);
      } else if (patch.enabled === true) {
        onNotify(
          'success',
          next.bind === 'cloudflare'
            ? tr('Cloudflare 随机公网隧道已开启', 'Cloudflare Quick Tunnel enabled')
            : tr('手机远程网页访问已开启', 'Mobile Web Access enabled'),
          next.tunnelUrl || next.urls?.[0],
        );
      } else if (patch.enabled === false) {
        onNotify('info', tr('手机远程网页访问已关闭（已释放监听端口）', 'Mobile Web Access stopped'));
      } else if (patch.bind === 'cloudflare' && next.running) {
        onNotify(
          'success',
          next.tunnelUrl
            ? tr('已生成随机公网 HTTPS 域名', 'Random HTTPS domain ready')
            : tr('正在建立 Cloudflare 临时隧道…', 'Starting Cloudflare Quick Tunnel…'),
          next.tunnelUrl,
        );
      } else if (patch.trustTailscale === true) {
        onNotify(
          'success',
          tr('已开启 Tailscale 私网免令牌直连', 'Tailscale private auto-trust enabled'),
          tr('手机在 Tailscale 内网直接打开地址即可进入，无需扫码或输令牌', 'Peers in 100.64.0.0/10 can now connect without a token'),
        );
      } else if (patch.trustTailscale === false) {
        onNotify('info', tr('已关闭 Tailscale 免令牌直连（恢复令牌鉴权）', 'Tailscale auto-trust disabled'));
      }
    } catch (e) {
      onNotify('error', tr('更新远程访问失败', 'Failed to update remote access'), e instanceof Error ? e.message : String(e));
    } finally {
      setRemoteBusy(false);
    }
  };

  const rotateRemoteToken = async () => {
    if (!isTauri() || remoteBusy) return;
    setRemoteBusy(true);
    try {
      const next = await mediaRpc<RemoteStatus>('remoteRotateToken');
      setRemoteStatus(next);
      onNotify('success', tr('访问令牌已重置', 'Access token rotated'), tr('所有旧手机会话已失效，请重新扫码配对', 'Existing mobile sessions were signed out'));
    } catch (e) {
      onNotify('error', tr('重置令牌失败', 'Failed to rotate token'), e instanceof Error ? e.message : String(e));
    } finally {
      setRemoteBusy(false);
    }
  };

  const restartRemoteTunnel = async () => {
    if (!isTauri() || remoteBusy) return;
    setRemoteBusy(true);
    try {
      const next = await mediaRpc<RemoteStatus>('remoteRestartTunnel', {}, 45);
      setRemoteStatus(next);
      if (next.tunnelState === 'running' && next.tunnelUrl) {
        onNotify('success', tr('已生成并连通新的随机公网域名', 'New random HTTPS tunnel is live'), next.tunnelUrl);
      } else if (next.tunnelState === 'starting') {
        onNotify('info', tr('正在注册 Cloudflare 边缘通道…', 'Registering Cloudflare edge connection…'));
      } else if (next.tunnelError) {
        onNotify('error', tr('隧道重连失败', 'Tunnel restart failed'), next.tunnelError);
      }
    } catch (e) {
      onNotify('error', tr('重新生成域名失败', 'Failed to restart tunnel'), e instanceof Error ? e.message : String(e));
    } finally {
      setRemoteBusy(false);
    }
  };

  const installCloudflaredTool = async () => {
    if (!isTauri() || installingCloudflared || remoteBusy) return;
    setInstallingCloudflared(true);
    try {
      const next = await mediaRpc<RemoteStatus>('remoteInstallCloudflared', {}, 240);
      setRemoteStatus(next);
      onNotify(
        'success',
        tr('cloudflared 下载完成', 'cloudflared installed'),
        next.tunnelUrl || tr('现在可一键开启随机公网域名', 'Ready to start Cloudflare Quick Tunnel'),
      );
    } catch (e) {
      onNotify('error', tr('下载 cloudflared 失败', 'Failed to install cloudflared'), e instanceof Error ? e.message : String(e));
    } finally {
      setInstallingCloudflared(false);
    }
  };

  const copyRemoteText = async (text: string, label: string) => {
    try {
      await writeClipboard(text);
      onNotify('success', label);
    } catch (e) {
      onNotify('error', tr('复制失败', 'Copy failed'), e instanceof Error ? e.message : String(e));
    }
  };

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
      widthClass="w-[min(94vw,720px)]"
    >
      {/* Tab Bar */}
      <div className="mb-4 flex flex-wrap gap-1 rounded-xl p-1" style={{ background: 'var(--bg-subtle)' }}>
        {TABS.filter((t) => !t.desktopOnly || isTauri()).map((t) => {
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

          {/* Global Download Speed Limit */}
          <div
            className="space-y-2.5 rounded-2xl p-3.5"
            style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)' }}
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-1.5">
                <Gauge className="h-3.5 w-3.5" style={{ color: settings.speed_limit_kbps > 0 ? 'var(--accent)' : 'var(--text-secondary)' }} />
                <p className="text-[0.75rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                  {tr('全局下载限速', 'Download Speed Limit')}
                </p>
              </div>
              <span
                className="rounded-full px-2.5 py-0.5 text-[0.6875rem] font-medium tabular-nums"
                style={{
                  background: settings.speed_limit_kbps > 0 ? 'var(--accent-soft)' : 'var(--bg-surface-solid)',
                  color: settings.speed_limit_kbps > 0 ? 'var(--accent)' : 'var(--text-muted)',
                  border: `1px solid ${settings.speed_limit_kbps > 0 ? 'var(--accent)' : 'var(--border-subtle)'}`,
                }}
              >
                {formatSpeedLimitBadge(settings.speed_limit_kbps)}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {[
                { kbps: 0, zh: '不限速', en: 'Unlimited' },
                { kbps: 2048, zh: '2 MB/s', en: '2 MB/s' },
                { kbps: 5120, zh: '5 MB/s', en: '5 MB/s' },
                { kbps: 10240, zh: '10 MB/s', en: '10 MB/s' },
                { kbps: 20480, zh: '20 MB/s', en: '20 MB/s' },
              ].map((preset) => {
                const active = (settings.speed_limit_kbps || 0) === preset.kbps;
                return (
                  <button
                    key={preset.kbps}
                    type="button"
                    aria-pressed={active}
                    onClick={() => onUpdateSettings({ speed_limit_kbps: preset.kbps })}
                    className="h-8 rounded-xl px-2.5 text-[0.75rem] font-medium tabular-nums transition-colors"
                    style={{
                      background: active ? 'var(--accent)' : 'var(--bg-surface-solid)',
                      color: active ? '#ffffff' : 'var(--text-secondary)',
                      border: `1px solid ${active ? 'var(--accent)' : 'var(--border-subtle)'}`,
                    }}
                  >
                    {tr(preset.zh, preset.en)}
                  </button>
                );
              })}
              <div className="ml-auto flex items-center gap-1.5">
                <input
                  type="number"
                  min={0}
                  max={1024}
                  step="0.5"
                  inputMode="decimal"
                  aria-label={tr('自定义限速 (MB/s)', 'Custom speed limit (MB/s)')}
                  placeholder={tr('自定义', 'Custom')}
                  value={speedLimitDraft}
                  onChange={(e) => setSpeedLimitDraft(e.target.value)}
                  onBlur={(e) => commitSpeedLimitDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      commitSpeedLimitDraft(e.currentTarget.value);
                      e.currentTarget.blur();
                    }
                  }}
                  className="h-8 w-24 rounded-xl px-2.5 text-right text-[0.75rem] tabular-nums outline-none"
                  style={{
                    background: 'var(--bg-surface-solid)',
                    border: '1px solid var(--border-subtle)',
                    color: 'var(--text-primary)',
                  }}
                />
                <span className="text-[0.71875rem] tabular-nums" style={{ color: 'var(--text-muted)' }}>
                  MB/s
                </span>
              </div>
            </div>
            <p className="text-[0.6875rem] leading-snug" style={{ color: 'var(--text-muted)' }}>
              {tr(
                '网盘、直链与原生视频流即时热生效；视频站下载将在新任务生效（留空或填 0 表示不限速）',
                'Applies live to cloud, direct & native streams; applies to new yt-dlp tasks (leave blank or 0 for unlimited)',
              )}
            </p>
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
                style={{ color: 'var(--text-primary)' }}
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
                style={{ color: 'var(--text-primary)' }}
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
                style={{ color: 'var(--text-primary)' }}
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
                style={{ color: 'var(--text-primary)' }}
              >
                {Object.entries(bootstrap?.optionLabels.subLangModes || {}).map(([k, v]) => (
                  <option key={k} value={k}>
                    {optLabel('subLangModes', k, v)}
                  </option>
                ))}
              </select>
            </div>
          </div>

          {/* Quick Workflow Presets */}
          <div
            className="space-y-2 rounded-2xl p-3.5"
            style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)' }}
          >
            <div className="flex items-center justify-between gap-2">
              <p className="text-[0.75rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
                {tr('一键场景预设', 'Quick Workflow Presets')}
              </p>
              <span className="text-[0.6875rem]" style={{ color: 'var(--text-muted)' }}>
                {tr('按用途快速切换字幕、弹幕与编码策略', 'Switch subtitles, danmaku & codec for your workflow')}
              </span>
            </div>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {(() => {
                const isEditingPreset =
                  settings.save_subs &&
                  !settings.save_danmaku &&
                  !settings.burn_danmaku &&
                  settings.codec_preference === 'compat';
                const isDanmakuPreset =
                  settings.save_danmaku &&
                  settings.burn_danmaku &&
                  settings.keep_original;
                return (
                  <>
                    <button
                      type="button"
                      onClick={() => {
                        onUpdateSettings({
                          save_subs: true,
                          save_danmaku: false,
                          burn_danmaku: false,
                          keep_original: true,
                          codec_preference: 'compat',
                          embed_cover: true,
                        });
                        onNotify(
                          'success',
                          tr('已应用「剪辑素材模式」', 'Applied Editing Footage preset'),
                          tr('保留外挂字幕、H.264 兼容编码，关闭弹幕硬烧录', 'Subtitles on, H.264 compat codec, danmaku burn-in off'),
                        );
                      }}
                      className="flex items-start gap-2.5 rounded-xl p-2.5 text-left transition-colors hover:bg-[var(--bg-subtle-hover)]"
                      style={{
                        background: 'var(--bg-surface-solid)',
                        border: `1px solid ${isEditingPreset ? 'var(--accent)' : 'var(--border-subtle)'}`,
                      }}
                    >
                      <Scissors
                        className="mt-0.5 h-4 w-4 shrink-0"
                        style={{ color: isEditingPreset ? 'var(--accent)' : 'var(--text-secondary)' }}
                      />
                      <div className="min-w-0">
                        <p className="text-[0.78125rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                          {tr('剪辑素材模式', 'Editing Footage')}
                        </p>
                        <p className="mt-0.5 text-[0.6875rem] leading-snug" style={{ color: 'var(--text-muted)' }}>
                          {tr('干净无弹幕原画 + H.264 兼容 + 独立字幕文件', 'Clean H.264 footage + separate subtitles, no danmaku burn-in')}
                        </p>
                      </div>
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        onUpdateSettings({
                          save_subs: true,
                          save_danmaku: true,
                          burn_danmaku: true,
                          keep_original: true,
                        });
                        onNotify(
                          'success',
                          tr('已应用「B站追番弹幕模式」', 'Applied Bilibili Danmaku preset'),
                          tr('开启弹幕硬烧录，同时保留无弹幕原视频', 'Danmaku burn-in on while keeping clean original copy'),
                        );
                      }}
                      className="flex items-start gap-2.5 rounded-xl p-2.5 text-left transition-colors hover:bg-[var(--bg-subtle-hover)]"
                      style={{
                        background: 'var(--bg-surface-solid)',
                        border: `1px solid ${isDanmakuPreset ? 'var(--accent)' : 'var(--border-subtle)'}`,
                      }}
                    >
                      <Sparkles
                        className="mt-0.5 h-4 w-4 shrink-0"
                        style={{ color: isDanmakuPreset ? 'var(--accent)' : 'var(--text-secondary)' }}
                      />
                      <div className="min-w-0">
                        <p className="text-[0.78125rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                          {tr('B站追番弹幕模式', 'Bilibili Danmaku')}
                        </p>
                        <p className="mt-0.5 text-[0.6875rem] leading-snug" style={{ color: 'var(--text-muted)' }}>
                          {tr('自动压制弹幕版 + 保留无弹幕干净原视频', 'Hard-burned danmaku copy + preserves clean original')}
                        </p>
                      </div>
                    </button>
                  </>
                );
              })()}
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

      {/* 3. Network & Remote Access */}
      {tab === 'network' && (
        <div className="space-y-4">
          {/* Mobile / Remote Web PWA Access (Desktop host control only; default OFF, placed first for immediate visibility) */}
          {isTauri() && (
            <div
              className="space-y-3 rounded-2xl p-4"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)' }}
            >
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-start gap-2.5">
                  <Smartphone className="mt-0.5 h-4 w-4 shrink-0" style={{ color: 'var(--accent)' }} />
                  <div>
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="text-[0.875rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                        {tr('手机远程网页访问（PWA / Tailscale）', 'Mobile Web Access (PWA / Tailscale)')}
                      </p>
                      <span
                        className="rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
                        style={{
                          background: remoteStatus?.running ? 'var(--success-soft)' : 'var(--bg-surface-solid)',
                          color: remoteStatus?.running ? 'var(--success)' : 'var(--text-muted)',
                        }}
                      >
                        {remoteStatus?.running ? tr('运行中', 'Running') : tr('已关闭（零端口暴露）', 'Off (No Port Open)')}
                      </span>
                    </div>
                    <p className="mt-1 text-[0.75rem] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                      {tr(
                        '开启后手机无需装 App，通过私密网页即可遥控本机下载、在线播视频或保存到相册。推荐仅配合 Tailscale 私人组网使用，切勿直接映射至公网。',
                        'Control downloads, stream videos, or save files to your phone from a private PWA. Recommended over Tailscale only—never expose directly to the public internet.',
                      )}
                    </p>
                  </div>
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-label={tr('开启手机远程网页访问', 'Toggle Mobile Web Access')}
                  aria-checked={Boolean(remoteStatus?.enabled ?? settings.remote_enabled)}
                  disabled={remoteBusy}
                  onClick={() => void applyRemoteConfig({ enabled: !(remoteStatus?.enabled ?? settings.remote_enabled) })}
                  className="relative mt-0.5 flex h-6 w-11 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
                  style={{
                    background: (remoteStatus?.enabled ?? settings.remote_enabled) ? 'var(--accent)' : 'var(--border-strong)',
                  }}
                >
                  <span
                    className="block h-5 w-5 rounded-full bg-white shadow transition-transform"
                    style={{
                      transform: (remoteStatus?.enabled ?? settings.remote_enabled) ? 'translateX(22px)' : 'translateX(2px)',
                    }}
                  />
                </button>
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-[1fr_110px_auto]">
                <div>
                  <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
                    {tr('访问方式 / 监听网卡', 'Access Mode / Interface')}
                  </label>
                  <select
                    value={remoteStatus?.bind || settings.remote_bind || 'tailscale'}
                    disabled={remoteBusy}
                    onChange={(e) => void applyRemoteConfig({ bind: e.target.value })}
                    className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
                    style={{ color: 'var(--text-primary)' }}
                  >
                    <option value="tailscale">
                      {remoteStatus?.tailscaleIp
                        ? tr(`Tailscale 私有内网 (${remoteStatus.tailscaleIp})`, `Tailscale Private (${remoteStatus.tailscaleIp})`)
                        : tr('Tailscale 私有内网（推荐）', 'Tailscale Private Network (Recommended)')}
                    </option>
                    <option value="lan">{tr('家庭局域网（同一 Wi-Fi）', 'Home LAN (Same Wi-Fi)')}</option>
                    <option value="cloudflare">{tr('Cloudflare 临时公网隧道（随机 HTTPS 域名）', 'Cloudflare Quick Tunnel (Random HTTPS URL)')}</option>
                    <option value="localhost">{tr('仅本机（127.0.0.1 · 配合自建反代 / Serve）', 'Localhost Only (127.0.0.1 · Custom Proxy / Serve)')}</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
                    {tr('端口', 'Port')}
                  </label>
                  <input
                    type="number"
                    min={1024}
                    max={65535}
                    value={remotePortDraft}
                    onChange={(e) => setRemotePortDraft(e.target.value)}
                    className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] tabular-nums outline-none"
                    style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
                  />
                </div>
                <div className="flex items-end">
                  <button
                    type="button"
                    disabled={remoteBusy}
                    onClick={() => {
                      const p = Number(remotePortDraft);
                      if (Number.isInteger(p) && p >= 1024 && p <= 65535) {
                        void applyRemoteConfig({ port: p });
                      } else {
                        onNotify('warning', tr('端口号需在 1024–65535 之间', 'Port must be between 1024 and 65535'));
                      }
                    }}
                    className="h-9 rounded-xl px-3 text-[0.78125rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)] disabled:opacity-50"
                    style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
                  >
                    {tr('应用端口', 'Apply')}
                  </button>
                </div>
              </div>

              {(remoteStatus?.bind || settings.remote_bind || 'tailscale') === 'tailscale' && (
                <div
                  className="flex items-center justify-between gap-3 rounded-xl px-3 py-2.5"
                  style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)' }}
                >
                  <div className="min-w-0">
                    <p className="text-[0.78125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                      {tr('信任 Tailscale 私网，免扫码 / 免输令牌直接进入', 'Trust Tailscale private network (no token required)')}
                    </p>
                    <p className="mt-0.5 text-[0.6875rem] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                      {tr(
                        '仅限单人独享的 Tailscale 账号：只放行 100.64.0.0/10 网段直连并保留跨站拦截；关闭时首次配对也可持久免重扫（90 天有效，重启电脑不掉线）。',
                        'For personal single-user Tailnets only: trusts peers in 100.64.0.0/10 while keeping CSRF/Origin checks. When off, paired devices stay signed in for 90 days across restarts.',
                      )}
                    </p>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-label={tr('信任 Tailscale 私网免输令牌', 'Trust Tailscale private network')}
                    aria-checked={Boolean(remoteStatus?.trustTailscale ?? settings.remote_trust_tailscale)}
                    disabled={remoteBusy}
                    onClick={() =>
                      void applyRemoteConfig({
                        trustTailscale: !(remoteStatus?.trustTailscale ?? settings.remote_trust_tailscale),
                      })
                    }
                    className="relative flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
                    style={{
                      background: (remoteStatus?.trustTailscale ?? settings.remote_trust_tailscale)
                        ? 'var(--accent)'
                        : 'var(--border-strong)',
                    }}
                  >
                    <span
                      className="block h-3.5 w-3.5 rounded-full bg-white shadow-sm transition-transform"
                      style={{
                        transform: (remoteStatus?.trustTailscale ?? settings.remote_trust_tailscale)
                          ? 'translateX(19px)'
                          : 'translateX(3px)',
                      }}
                    />
                  </button>
                </div>
              )}

              {(remoteStatus?.bind || settings.remote_bind || 'tailscale') === 'localhost' && (
                <div
                  className="flex flex-wrap items-center justify-between gap-2.5 rounded-xl px-3 py-2.5"
                  style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)' }}
                >
                  <div className="min-w-0 flex-1">
                    <p className="text-[0.78125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                      {tr('免终端一键生成随机公网 HTTPS 域名', 'One-click random public HTTPS URL (no terminal)')}
                    </p>
                    <p className="mt-0.5 text-[0.6875rem] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                      {tr(
                        '基于仅本机 127.0.0.1 启动内置 Cloudflare 临时隧道，手机免装 App 直接浏览器访问，关闭即销毁。',
                        'Runs a managed Cloudflare Quick Tunnel over 127.0.0.1—no phone app needed, stops cleanly when turned off.',
                      )}
                    </p>
                  </div>
                  <button
                    type="button"
                    disabled={remoteBusy}
                    onClick={() => void applyRemoteConfig({ bind: 'cloudflare', enabled: true })}
                    className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-xl px-3 text-[0.75rem] font-medium transition-colors disabled:opacity-50"
                    style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                  >
                    {remoteBusy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Cloud className="h-3.5 w-3.5" />}
                    <span>{tr('开启随机公网隧道', 'Start Quick Tunnel')}</span>
                  </button>
                </div>
              )}

              {(remoteStatus?.bind || settings.remote_bind || 'tailscale') === 'cloudflare' && (
                <div
                  className="space-y-2 rounded-xl px-3 py-2.5"
                  style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)' }}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      {remoteStatus?.tunnelState === 'starting' || remoteBusy ? (
                        <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" style={{ color: 'var(--accent)' }} />
                      ) : (
                        <Cloud
                          className="h-3.5 w-3.5 shrink-0"
                          style={{
                            color:
                              remoteStatus?.tunnelState === 'running'
                                ? 'var(--success)'
                                : remoteStatus?.tunnelState === 'error' || remoteStatus?.tunnelState === 'missing'
                                  ? 'var(--warning)'
                                  : 'var(--accent)',
                          }}
                        />
                      )}
                      <span className="text-[0.78125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                        {remoteStatus?.tunnelState === 'running'
                          ? tr('Cloudflare 临时隧道已连通（边缘节点注册完成）', 'Cloudflare Quick Tunnel live (edge registered)')
                          : remoteStatus?.tunnelState === 'starting'
                            ? remoteStatus?.tunnelUrl
                              ? tr('已申请随机域名，正在注册边缘通道（约 5–15 秒，完成后显示二维码）…', 'Domain allocated, registering Cloudflare edge connection (5–15s)…')
                              : tr('正在申请随机 HTTPS 域名并建立边缘通道（约 5–15 秒）…', 'Requesting random HTTPS domain & edge connection (5–15s)…')
                            : remoteStatus?.tunnelState === 'error'
                              ? tr('Cloudflare 隧道未连通', 'Cloudflare Tunnel disconnected')
                              : remoteStatus?.cloudflaredFound === false
                                ? tr('未检测到本机 cloudflared 组件', 'cloudflared binary not found')
                                : tr('每次开启自动生成随机 trycloudflare.com 域名，关闭即销毁', 'Generates a fresh random trycloudflare.com URL each time you turn it on')}
                      </span>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {remoteStatus?.cloudflaredFound === false ? (
                        <button
                          type="button"
                          disabled={installingCloudflared || remoteBusy}
                          onClick={() => void installCloudflaredTool()}
                          className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.71875rem] font-medium disabled:opacity-50"
                          style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                        >
                          {installingCloudflared ? <Loader2 className="h-3 w-3 animate-spin" /> : <Download className="h-3 w-3" />}
                          <span>{installingCloudflared ? tr('下载中…', 'Downloading…') : tr('一键自动下载', 'Auto-Install')}</span>
                        </button>
                      ) : remoteStatus?.running ? (
                        <button
                          type="button"
                          disabled={remoteBusy}
                          onClick={() => void restartRemoteTunnel()}
                          className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.71875rem] font-medium hover:bg-[var(--bg-subtle)] disabled:opacity-50"
                          style={{ border: '1px solid var(--border-subtle)', color: 'var(--accent)' }}
                        >
                          <RefreshCw className={`h-3 w-3 ${remoteBusy ? 'animate-spin' : ''}`} />
                          <span>
                            {remoteStatus?.tunnelState === 'error'
                              ? tr('重试连接', 'Retry')
                              : tr('换个随机域名', 'New Random URL')}
                          </span>
                        </button>
                      ) : (
                        <button
                          type="button"
                          disabled={remoteBusy}
                          onClick={() => void applyRemoteConfig({ bind: 'cloudflare', enabled: true })}
                          className="inline-flex h-7 items-center gap-1 rounded-lg px-2.5 text-[0.71875rem] font-medium disabled:opacity-50"
                          style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                        >
                          <Cloud className="h-3 w-3" />
                          <span>{tr('立即生成随机域名', 'Generate URL Now')}</span>
                        </button>
                      )}
                    </div>
                  </div>
                  {remoteStatus?.tunnelError && (
                    <p className="rounded-lg px-2.5 py-1.5 text-[0.71875rem]" style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}>
                      {remoteStatus.tunnelError}
                    </p>
                  )}
                  <p className="text-[0.6875rem] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                    {tr(
                      '手机无需安装任何 App，直接用浏览器访问并凭下方令牌鉴权（已按访客真实 IP 隔离限流）；不需要时请关闭开关以断开公网入口。',
                      'No phone app required—access in any browser with token auth and per-visitor rate limiting. Turn off when done to close the public URL.',
                    )}
                  </p>
                </div>
              )}

              {remoteStatus?.error && (
                <p className="rounded-xl px-3 py-2 text-[0.75rem]" style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}>
                  {remoteStatus.error}
                </p>
              )}

              {!remoteStatus?.running && !remoteStatus?.error && (
                <p
                  className="rounded-xl px-3 py-2 text-[0.75rem]"
                  style={{ background: 'var(--bg-surface-solid)', border: '1px dashed var(--border-subtle)', color: 'var(--text-muted)' }}
                >
                  {tr(
                    '点击右上角开关开启后，此处将立即显示手机扫码配对二维码、访问地址与 iOS 快捷指令 URL。',
                    'Turn on the switch above to immediately generate the pairing QR code, access URL, and iOS Shortcut link here.',
                  )}
                </p>
              )}

              {remoteStatus?.running && remoteStatus.tailscaleMissing && (
                <p className="rounded-xl px-3 py-2 text-[0.75rem]" style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}>
                  {tr(
                    '未检测到已连接的 Tailscale 虚拟网卡，已自动安全回退到仅本机监听（127.0.0.1）。请先启动 Tailscale 或临时切换为「家庭局域网」。',
                    'No active Tailscale interface detected; safely bound to 127.0.0.1 only. Start Tailscale or switch to Home LAN.',
                  )}
                </p>
              )}

              {remoteStatus?.running && !remoteStatus.webDirReady && (
                <p className="rounded-xl px-3 py-2 text-[0.75rem]" style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}>
                  {tr(
                    '未找到内置网页静态资源目录（web/ 或 desktop/dist），请先运行构建脚本打包前端资源。',
                    'Web UI bundle (web/ or desktop/dist) not found; run the build script first.',
                  )}
                </p>
              )}

              {remoteStatus?.running && (remoteStatus.bind !== 'cloudflare' || (remoteStatus.tunnelState === 'running' && Boolean(remoteStatus.tunnelUrl))) && (
                <div
                  className="flex flex-col gap-3 rounded-xl p-3 sm:flex-row sm:items-center"
                  style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)' }}
                >
                  {remoteStatus.qrDataUrl && (
                    <div className="flex shrink-0 flex-col items-center">
                      <img
                        src={remoteStatus.qrDataUrl}
                        alt={tr('手机配对二维码', 'Mobile pairing QR code')}
                        className="h-32 w-32 rounded-xl bg-white p-1.5"
                      />
                      <span className="mt-1 text-center text-[0.6875rem]" style={{ color: 'var(--text-muted)' }}>
                        {remoteStatus.bind === 'cloudflare' && remoteStatus.tunnelUrl
                          ? tr('手机扫码直连随机公网域名', 'Scan to open random HTTPS URL')
                          : remoteStatus.trustTailscale && remoteStatus.bind === 'tailscale' && !remoteStatus.tailscaleMissing
                            ? tr('手机扫码直达（Tailscale 免令牌）', 'Scan to open directly (Tailscale trusted)')
                            : tr('首次扫码配对（重启不掉线）', 'Scan once to pair (persists on restart)')}
                      </span>
                    </div>
                  )}
                  <div className="min-w-0 flex-1 space-y-2">
                    <div>
                      <p className="text-[0.71875rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
                        {tr('访问地址', 'Access URL')}
                      </p>
                      <div className="mt-1 space-y-1">
                        {remoteStatus.urls.map((u) => (
                          <div key={u} className="flex items-center gap-1.5">
                            <code className="selectable min-w-0 flex-1 truncate rounded-lg px-2 py-1 text-[0.75rem]" style={{ background: 'var(--bg-subtle)', color: 'var(--text-primary)' }}>
                              {u}
                            </code>
                            <button
                              type="button"
                              onClick={() => void copyRemoteText(u, tr('已复制访问地址', 'Copied access URL'))}
                              className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg hover:bg-[var(--bg-subtle)]"
                              style={{ color: 'var(--text-secondary)' }}
                              title={tr('复制地址', 'Copy URL')}
                            >
                              <Copy className="h-3.5 w-3.5" />
                            </button>
                          </div>
                        ))}
                      </div>
                    </div>

                    {remoteStatus.token && (
                      <div className="space-y-2">
                        <div>
                          <p className="text-[0.71875rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
                            {tr('访问令牌', 'Access Token')}
                          </p>
                          <div className="mt-1 flex items-center gap-1.5">
                            <code
                              className="selectable min-w-0 flex-1 truncate rounded-lg px-2 py-1 text-[0.75rem]"
                              style={{ background: 'var(--bg-subtle)', color: 'var(--text-primary)' }}
                            >
                              {showRemoteToken ? remoteStatus.token : '••••••••••••••••••••••••'}
                            </code>
                            <button
                              type="button"
                              onClick={() => setShowRemoteToken((v) => !v)}
                              className="inline-flex h-7 shrink-0 items-center gap-1 rounded-lg px-2 text-[0.71875rem] hover:bg-[var(--bg-subtle)]"
                              style={{ border: '1px solid var(--border-subtle)', color: 'var(--text-secondary)' }}
                              title={showRemoteToken ? tr('隐藏令牌', 'Hide token') : tr('显示令牌', 'Show token')}
                            >
                              <KeyRound className="h-3 w-3" />
                              <span>{showRemoteToken ? tr('隐藏', 'Hide') : tr('显示', 'Show')}</span>
                            </button>
                            <button
                              type="button"
                              onClick={() => void copyRemoteText(remoteStatus.token!, tr('已复制访问令牌', 'Copied access token'))}
                              className="inline-flex h-7 shrink-0 items-center gap-1 rounded-lg px-2 text-[0.71875rem] font-medium hover:bg-[var(--bg-subtle)]"
                              style={{ border: '1px solid var(--border-subtle)', color: 'var(--accent)' }}
                              title={tr('复制访问令牌', 'Copy access token')}
                            >
                              <Copy className="h-3 w-3" />
                              <span>{tr('复制令牌', 'Copy Token')}</span>
                            </button>
                          </div>
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5">
                          {remoteStatus.pairUrls?.[0] && (
                            <button
                              type="button"
                              onClick={() => void copyRemoteText(remoteStatus.pairUrls[0], tr('已复制一键配对链接', 'Copied pairing link'))}
                              className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-[0.71875rem] hover:bg-[var(--bg-subtle)]"
                              style={{ border: '1px solid var(--border-subtle)', color: 'var(--accent)' }}
                            >
                              <ShieldCheck className="h-3 w-3" />
                              <span>{tr('复制配对链接', 'Copy Pair Link')}</span>
                            </button>
                          )}
                          {remoteStatus.urls?.[0] && (
                            <button
                              type="button"
                              onClick={() => void copyRemoteText(`${remoteStatus.urls[0]}/?url=`, tr('已复制 iOS 快捷指令前缀', 'Copied iOS Shortcut URL prefix'))}
                              className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-[0.71875rem] hover:bg-[var(--bg-subtle)]"
                              style={{ border: '1px solid var(--border-subtle)', color: 'var(--text-secondary)' }}
                            >
                              <Copy className="h-3 w-3" />
                              <span>{tr('快捷指令 URL', 'Shortcut URL')}</span>
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => {
                              const cliCfg = JSON.stringify(
                                {
                                  port: remoteStatus.port || settings.remote_port || 8787,
                                  token: remoteStatus.token,
                                },
                                null,
                                2,
                              );
                              const plat = (bootstrap?.platform || '').toLowerCase();
                              const pathHint =
                                plat === 'win32' || plat === 'windows'
                                  ? '%APPDATA%\\sift-cli\\config.json'
                                  : plat === 'linux'
                                    ? '~/.config/sift-cli/config.json (chmod 600)'
                                    : '~/Library/Application Support/sift-cli/config.json (chmod 600)';
                              void copyRemoteText(
                                cliCfg,
                                tr(`已复制 sift-cli 配置，请保存到 ${pathHint}`, `Copied sift-cli config — save to ${pathHint}`),
                              );
                            }}
                            className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-[0.71875rem] hover:bg-[var(--bg-subtle)]"
                            style={{ border: '1px solid var(--border-subtle)', color: 'var(--text-secondary)' }}
                            title={
                              remoteStatus.loopbackAddr
                                ? tr(
                                    `复制 sift-cli 本机配置 JSON（本机已自动监听 ${remoteStatus.loopbackAddr}）`,
                                    `Copy sift-cli local config JSON (loopback ready at ${remoteStatus.loopbackAddr})`,
                                  )
                                : tr(
                                    '复制 sift-cli 本机配置 JSON（需本机 127.0.0.1 监听端口可用）',
                                    'Copy sift-cli local config JSON (requires local 127.0.0.1 listener)',
                                  )
                            }
                          >
                            <Terminal className="h-3 w-3" />
                            <span>{tr('复制 CLI 配置', 'Copy CLI Config')}</span>
                          </button>
                          <button
                            type="button"
                            disabled={remoteBusy}
                            onClick={() => void rotateRemoteToken()}
                            className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-[0.71875rem] hover:bg-[var(--bg-subtle)] disabled:opacity-50"
                            style={{ border: '1px solid var(--border-subtle)', color: 'var(--danger)' }}
                          >
                            <RefreshCw className="h-3 w-3" />
                            <span>{tr('重置令牌', 'Rotate Token')}</span>
                          </button>
                        </div>
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          )}

          <div>
            <label className="mb-1 block text-[0.75rem] font-medium" style={{ color: 'var(--text-secondary)' }}>
              {tr('网络代理（留空则自动跟随系统代理）', 'Network Proxy (leave blank to follow OS proxy)')}
            </label>
            <input
              type="text"
              value={settings.proxy || ''}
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
              {(settings.proxy || '').trim()
                ? tr(`当前生效：手动代理（${(settings.proxy || '').trim()}）`, `Active: Custom proxy (${(settings.proxy || '').trim()})`)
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
                style={{ color: 'var(--text-primary)' }}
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
                  style={{ color: 'var(--text-primary)' }}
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
              value={settings.yt_api_key || ''}
              onChange={(e) => onUpdateSettings({ yt_api_key: e.target.value })}
              placeholder={tr('留空则使用免密钥网页接口', 'Leave blank to use keyless web endpoint')}
              className="h-9 w-full rounded-xl px-3 text-[0.78125rem] outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
          </div>
        </div>
      )}

      {/* 4. Feishu & Telegram Bots (Desktop host control only) */}
      {tab === 'bots' && isTauri() && <BotSettingsPanel open={open} onNotify={onNotify} />}

      {/* 5. Official App Updates & Runtime Info */}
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
                    v{bootstrap?.appVersion || '2.8.0'}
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
