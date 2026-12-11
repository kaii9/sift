import React, { useEffect, useRef, useState } from 'react';
import { motion } from 'framer-motion';
import {
  CheckCircle2,
  Cloud,
  Globe,
  HardDrive,
  Loader2,
  LogOut,
  QrCode,
  RefreshCw,
  Send,
  Tv,
  Upload,
} from 'lucide-react';
import { ModalDialog } from './ModalDialog';
import type { BiliAccount, PanAccountView, SiteLoginItem, TgStatus } from '../types';
import { useI18n } from '../lib/i18n';
import { mediaRpc, panRpc, pickFile } from '../lib/ipc';
import { SPRING_SNAPPY } from '../lib/motion';

type AccountTab = 'bili' | 'sites' | 'pan' | 'telegram' | 'gdrive';

interface AccountsModalProps {
  open: boolean;
  initialTab?: AccountTab;
  initialSiteUrl?: string;
  onClose: () => void;
  biliAccount: BiliAccount;
  siteLogins: SiteLoginItem[];
  panAccounts: PanAccountView[];
  tgStatus: TgStatus;
  gdrive: { available: boolean; connected: boolean; email: string };
  browserAvailable: boolean;
  browserName: string;
  cryptoLabel: string;
  onRefreshAll: () => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'error', title: string, detail?: string) => void;
}

const TABS: Array<{
  id: AccountTab;
  zh: string;
  en: string;
  icon: React.ComponentType<{ className?: string; style?: React.CSSProperties }>;
}> = [
  { id: 'bili', zh: 'B站', en: 'Bilibili', icon: Tv },
  { id: 'sites', zh: '视频网站', en: 'Sites', icon: Globe },
  { id: 'pan', zh: '网盘', en: 'Cloud Drives', icon: HardDrive },
  { id: 'telegram', zh: 'Telegram', en: 'Telegram', icon: Send },
  { id: 'gdrive', zh: 'Google Drive', en: 'Google Drive', icon: Cloud },
];

export const AccountsModal: React.FC<AccountsModalProps> = ({
  open,
  initialTab = 'bili',
  initialSiteUrl = '',
  onClose,
  biliAccount,
  siteLogins,
  panAccounts,
  tgStatus,
  gdrive,
  browserAvailable,
  browserName,
  cryptoLabel,
  onRefreshAll,
  onNotify,
}) => {
  const { tr, tPlatform } = useI18n();
  const [tab, setTab] = useState<AccountTab>(initialTab);
  const pollTimer = useRef<number | null>(null);

  // Bili QR
  const [biliQr, setBiliQr] = useState<{ qrId: string; image: string; hint: string; status: string } | null>(null);
  const [biliLoading, setBiliLoading] = useState(false);

  // Site login
  const [customSiteUrl, setCustomSiteUrl] = useState('');
  const [activeLoginSite, setActiveLoginSite] = useState<{ key: string; name: string } | null>(null);
  const [siteBusy, setSiteBusy] = useState(false);

  // Pan QR
  const [panQr, setPanQr] = useState<{ provider: string; id: string; image: string; hint: string; state: string } | null>(null);
  const [panBusy, setPanBusy] = useState(false);

  // Telegram
  const [tgLogin, setTgLogin] = useState<{
    stage?: string;
    qrImage?: string;
    hint?: string;
    error?: string;
    codeVia?: string;
  } | null>(null);
  const [tgPhone, setTgPhone] = useState('');
  const [tgCode, setTgCode] = useState('');
  const [tgPwd, setTgPwd] = useState('');
  const [tgApiId, setTgApiId] = useState('');
  const [tgApiHash, setTgApiHash] = useState('');
  const [tgBusy, setTgBusy] = useState(false);

  // GDrive
  const [gdBusy, setGdBusy] = useState(false);

  const stopPolling = () => {
    if (pollTimer.current) {
      window.clearInterval(pollTimer.current);
      pollTimer.current = null;
    }
  };

  useEffect(() => {
    if (open) {
      setTab(initialTab);
      if (initialSiteUrl) setCustomSiteUrl(initialSiteUrl);
    } else {
      stopPolling();
      setBiliQr(null);
      setPanQr(null);
      setTgLogin(null);
    }
    return stopPolling;
  }, [open, initialTab, initialSiteUrl]);

  // ---- Bilibili QR
  const startBiliQr = async (mode: 'tv' | 'web') => {
    stopPolling();
    setBiliLoading(true);
    try {
      const res = await mediaRpc<{ qrId: string; image: string; hint: string }>('biliQrStart', { mode });
      setBiliQr({ ...res, status: 'waiting' });
      pollTimer.current = window.setInterval(async () => {
        try {
          const p = await mediaRpc<{ status: string; message?: string }>('biliQrPoll', { qrId: res.qrId });
          setBiliQr((cur) => (cur ? { ...cur, status: p.status } : null));
          if (p.status === 'success') {
            stopPolling();
            setBiliQr(null);
            onNotify('success', 'B站登录成功');
            onRefreshAll();
          } else if (p.status === 'expired' || p.status === 'error') {
            stopPolling();
            onNotify('warning', p.message || '二维码已过期，请刷新');
          }
        } catch {
          stopPolling();
        }
      }, 1800);
    } catch (e) {
      onNotify('error', '获取 B站二维码失败', e instanceof Error ? e.message : String(e));
    } finally {
      setBiliLoading(false);
    }
  };

  const logoutBili = async () => {
    await mediaRpc('biliLogout').catch(() => {});
    onNotify('info', '已退出 B站账号');
    onRefreshAll();
  };

  // ---- Site Login
  const openSiteLogin = async (key: string, url = '') => {
    setSiteBusy(true);
    try {
      const res = await mediaRpc<{ key: string; name: string }>('siteLoginOpen', { key, url });
      setActiveLoginSite(res);
      onNotify('info', `已在独立 ${browserName || '浏览器'} 中打开 ${res.name}`, '登录完成后点击下方「读取登录状态」');
    } catch (e) {
      onNotify('error', '无法打开登录窗口', e instanceof Error ? e.message : String(e));
    } finally {
      setSiteBusy(false);
    }
  };

  const finishSiteLogin = async () => {
    if (!activeLoginSite) return;
    setSiteBusy(true);
    try {
      const res = await mediaRpc<{ name: string; count: number }>('siteLoginFinish', {
        key: activeLoginSite.key,
      });
      setActiveLoginSite(null);
      onNotify('success', `${res.name} 登录信息已加密保存`, `共读取 ${res.count} 条 Cookie`);
      onRefreshAll();
    } catch (e) {
      onNotify('error', '读取登录状态失败', e instanceof Error ? e.message : String(e));
    } finally {
      setSiteBusy(false);
    }
  };

  const logoutSite = async (key: string, name: string) => {
    await mediaRpc('siteLoginLogout', { key }).catch(() => {});
    onNotify('info', `已退出 ${name}`);
    onRefreshAll();
  };

  // ---- Pan QR Login
  const startPanQr = async (provider: string) => {
    stopPolling();
    setPanBusy(true);
    try {
      const qr = await panRpc<{ id: string; image: string; hint: string }>('startQR', { provider });
      setPanQr({ provider, ...qr, state: 'waiting' });
      pollTimer.current = window.setInterval(async () => {
        try {
          const poll = await panRpc<{ state: string }>('pollQR', { provider, qrId: qr.id });
          setPanQr((cur) => (cur ? { ...cur, state: poll.state } : null));
          if (poll.state === 'confirmed') {
            stopPolling();
            setPanQr(null);
            onNotify('success', '网盘账号登录成功');
            onRefreshAll();
          } else if (poll.state === 'expired' || poll.state === 'rejected') {
            stopPolling();
            onNotify('warning', '网盘二维码已过期或取消');
          }
        } catch {
          stopPolling();
        }
      }, 2000);
    } catch (e) {
      onNotify('error', '获取网盘二维码失败', e instanceof Error ? e.message : String(e));
    } finally {
      setPanBusy(false);
    }
  };

  const logoutPan = async (provider: string) => {
    await panRpc('logout', { provider }).catch(() => {});
    onNotify('info', '已退出网盘账号');
    onRefreshAll();
  };

  // ---- Telegram
  const startTgQr = async () => {
    stopPolling();
    setTgBusy(true);
    try {
      const st = await panRpc<{ stage: string; qrImage?: string; error?: string; hint?: string }>('tgLoginQR');
      setTgLogin(st);
      pollTimer.current = window.setInterval(async () => {
        try {
          const cur = await panRpc<{ stage: string; qrImage?: string; error?: string; hint?: string }>('tgLoginState');
          setTgLogin(cur);
          if (cur.stage === 'done') {
            stopPolling();
            setTgLogin(null);
            onNotify('success', 'Telegram 登录成功');
            onRefreshAll();
          } else if (cur.stage === 'password' || cur.stage === 'error') {
            stopPolling();
          }
        } catch {
          stopPolling();
        }
      }, 1800);
    } catch (e) {
      onNotify('error', '启动 Telegram 扫码失败', e instanceof Error ? e.message : String(e));
    } finally {
      setTgBusy(false);
    }
  };

  const sendTgCode = async () => {
    if (!tgPhone.trim()) return;
    setTgBusy(true);
    try {
      const st = await panRpc<{ stage: string; codeVia?: string }>('tgSendCode', { phone: tgPhone.trim() });
      setTgLogin(st);
    } catch (e) {
      onNotify('error', '发送验证码失败', e instanceof Error ? e.message : String(e));
    } finally {
      setTgBusy(false);
    }
  };

  const submitTgCode = async () => {
    if (!tgCode.trim()) return;
    setTgBusy(true);
    try {
      const st = await panRpc<{ stage: string; hint?: string }>('tgSignIn', { code: tgCode.trim() });
      setTgLogin(st);
      if (st.stage === 'done') {
        setTgLogin(null);
        onNotify('success', 'Telegram 登录成功');
        onRefreshAll();
      }
    } catch (e) {
      onNotify('error', '验证失败', e instanceof Error ? e.message : String(e));
    } finally {
      setTgBusy(false);
    }
  };

  const submitTgPassword = async () => {
    if (!tgPwd) return;
    setTgBusy(true);
    try {
      const st = await panRpc<{ stage: string }>('tgPassword', { password: tgPwd });
      setTgLogin(st);
      if (st.stage === 'done') {
        setTgLogin(null);
        setTgPwd('');
        onNotify('success', 'Telegram 登录成功');
        onRefreshAll();
      }
    } catch (e) {
      onNotify('error', '两步验证密码错误', e instanceof Error ? e.message : String(e));
    } finally {
      setTgBusy(false);
    }
  };

  const saveTgApi = async () => {
    const apiId = Number(tgApiId.trim());
    if (!apiId || !tgApiHash.trim()) return;
    setTgBusy(true);
    try {
      await panRpc('tgSetApi', { apiId, apiHash: tgApiHash.trim() });
      setTgApiHash('');
      onNotify('success', 'Telegram API 凭据已保存');
      onRefreshAll();
    } catch (e) {
      onNotify('error', '保存 API 凭据失败', e instanceof Error ? e.message : String(e));
    } finally {
      setTgBusy(false);
    }
  };

  // ---- Google Drive
  const handleImportGdrive = async () => {
    const path = await pickFile('选择 Google OAuth 客户端密钥文件', [{ name: 'JSON', extensions: ['json'] }]);
    if (!path) return;
    setGdBusy(true);
    try {
      await mediaRpc('gdriveImportClient', { path });
      onNotify('success', '密钥文件已导入，现在可以点击授权连接');
      onRefreshAll();
    } catch (e) {
      onNotify('error', '导入密钥失败', e instanceof Error ? e.message : String(e));
    } finally {
      setGdBusy(false);
    }
  };

  const handleConnectGdrive = async () => {
    setGdBusy(true);
    try {
      await mediaRpc('gdriveConnect', {}, 300);
      onNotify('success', 'Google Drive 授权成功');
      onRefreshAll();
    } catch (e) {
      onNotify('error', 'Google Drive 授权失败', e instanceof Error ? e.message : String(e));
    } finally {
      setGdBusy(false);
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      title={tr('账号中心', 'Accounts')}
      subtitle={tr(
        `所有登录凭据仅经由${cryptoLabel || '本机安全存储'}加密保存`,
        'All credentials are encrypted and stored locally on this device',
      )}
      widthClass="w-[min(94vw,660px)]"
    >
      {/* Tab switcher */}
      <div className="mb-4 flex flex-wrap gap-1 rounded-xl p-1" style={{ background: 'var(--bg-subtle)' }}>
        {TABS.map((t) => {
          const Icon = t.icon;
          const active = tab === t.id;
          return (
            <button
              key={t.id}
              type="button"
              onClick={() => {
                stopPolling();
                setTab(t.id);
              }}
              className="relative flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-[0.75rem] font-medium transition-colors"
              style={{ color: active ? 'var(--text-primary)' : 'var(--text-secondary)' }}
            >
              {active && (
                <motion.span
                  layoutId="sift-acc-tab"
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

      {/* 1. Bilibili */}
      {tab === 'bili' && (
        <div className="space-y-4">
          {biliAccount.loggedIn ? (
            <div className="flex items-center justify-between gap-4 rounded-2xl p-4" style={{ background: 'var(--bg-subtle)' }}>
              <div className="flex min-w-0 flex-1 items-center gap-3">
                <CheckCircle2 className="h-5 w-5 shrink-0" style={{ color: 'var(--success)' }} />
                <div className="min-w-0 flex-1">
                  <p className="text-[0.875rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                    {biliAccount.name || tr('已登录 B站账号', 'Bilibili Signed In')}
                    {biliAccount.vip && (
                      <span
                        className="ml-2 rounded-md px-1.5 py-0.5 text-[0.65625rem]"
                        style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                      >
                        {biliAccount.vip_label || tr('大会员', 'VIP')}
                      </span>
                    )}
                  </p>
                  <p className="text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                    {tr('已解锁 4K / 杜比 / 1080P60 与个人收藏夹读取', 'Unlocked 4K / Dolby / 1080p60 & personal favorites')}
                  </p>
                </div>
              </div>
              <button
                type="button"
                onClick={logoutBili}
                className="flex shrink-0 items-center gap-1 whitespace-nowrap rounded-xl px-3 py-1.5 text-[0.75rem] font-medium hover:bg-[var(--bg-subtle-hover)]"
                style={{ color: 'var(--danger)' }}
              >
                <LogOut className="h-3.5 w-3.5" />
                {tr('退出', 'Sign Out')}
              </button>
            </div>
          ) : (
            <div className="space-y-4 text-center py-2">
              {biliQr ? (
                <div className="space-y-3">
                  <img src={biliQr.image} alt={tr('B站登录二维码', 'Bilibili QR Code')} className="mx-auto h-44 w-44 rounded-2xl bg-white p-2 shadow" />
                  <p className="text-[0.78125rem]" style={{ color: 'var(--text-secondary)' }}>
                    {biliQr.status === 'scanned' ? tr('已扫码，请在手机上确认登录', 'Scanned — confirm sign-in on your phone') : biliQr.hint}
                  </p>
                  <button
                    type="button"
                    onClick={() => startBiliQr('tv')}
                    className="text-[0.75rem] underline"
                    style={{ color: 'var(--accent)' }}
                  >
                    {tr('刷新二维码', 'Refresh QR')}
                  </button>
                </div>
              ) : (
                <div className="py-6 space-y-3">
                  <p className="text-[0.8125rem]" style={{ color: 'var(--text-secondary)' }}>
                    {tr('扫码登录 B站以解锁 1080P+ / 4K / 大会员清晰度与收藏夹批量解析', 'Sign in to Bilibili via QR to unlock 1080p+ / 4K streams and favorites')}
                  </p>
                  <div className="flex justify-center gap-2.5">
                    <button
                      type="button"
                      disabled={biliLoading}
                      onClick={() => startBiliQr('tv')}
                      className="flex items-center gap-1.5 rounded-xl px-4 py-2 text-[0.78125rem] font-semibold"
                      style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                    >
                      {biliLoading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <QrCode className="h-3.5 w-3.5" />}
                      {tr('长效扫码登录（推荐）', 'QR Sign In (Recommended)')}
                    </button>
                    <button
                      type="button"
                      disabled={biliLoading}
                      onClick={() => startBiliQr('web')}
                      className="rounded-xl px-3.5 py-2 text-[0.78125rem] font-medium hover:bg-[var(--bg-subtle-hover)]"
                      style={{ background: 'var(--bg-subtle)', color: 'var(--text-primary)' }}
                    >
                      {tr('网页版扫码', 'Web QR')}
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {/* 2. Built-in Site Login */}
      {tab === 'sites' && (
        <div className="space-y-3">
          {!browserAvailable && (
            <p className="rounded-xl px-3 py-2 text-[0.75rem]" style={{ background: 'var(--warning-soft)', color: 'var(--warning)' }}>
              {tr('未检测到 Chrome / Edge 浏览器，无法使用独立登录窗口（仍可在设置中导入 cookies.txt）。', 'Chrome / Edge not detected for isolated sign-in (you can still import cookies.txt in Settings).')}
            </p>
          )}

          {activeLoginSite && (
            <div
              className="flex items-center justify-between gap-3 rounded-2xl p-3.5"
              style={{ background: 'var(--accent-soft)', border: '1px solid var(--border-accent)' }}
            >
              <div className="min-w-0 flex-1 text-[0.78125rem]">
                <p className="font-semibold" style={{ color: 'var(--text-primary)' }}>
                  {tr(`正在登录 ${activeLoginSite.name}…`, `Signing in to ${activeLoginSite.name}…`)}
                </p>
                <p className="text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
                  {tr('请在弹出的独立浏览器窗口完成登录，然后点击右侧保存', 'Finish signing in inside the browser window, then click Save Session.')}
                </p>
              </div>
              <div className="flex shrink-0 gap-1.5">
                <button
                  type="button"
                  disabled={siteBusy}
                  onClick={finishSiteLogin}
                  className="shrink-0 whitespace-nowrap rounded-xl px-3 py-1.5 text-[0.75rem] font-semibold"
                  style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                >
                  {siteBusy ? tr('读取中…', 'Reading…') : tr('读取登录状态', 'Save Session')}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    mediaRpc('siteLoginCancel').catch(() => {});
                    setActiveLoginSite(null);
                  }}
                  className="shrink-0 whitespace-nowrap rounded-xl px-2.5 py-1.5 text-[0.75rem]"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  {tr('取消', 'Cancel')}
                </button>
              </div>
            </div>
          )}

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {siteLogins.map((s) => (
              <div
                key={s.key}
                className="flex items-center justify-between gap-2 rounded-xl px-3.5 py-2.5"
                style={{ background: 'var(--bg-subtle)' }}
              >
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[0.8125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                    {tPlatform(s.name)}
                  </p>
                  <p className="text-[0.6875rem]" style={{ color: s.loggedIn ? 'var(--success)' : 'var(--text-muted)' }}>
                    {s.loggedIn ? tr(`已登录 · ${s.count} 条 Cookie`, `Signed in · ${s.count} cookies`) : tr('未登录', 'Not signed in')}
                  </p>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <button
                    type="button"
                    disabled={!browserAvailable || siteBusy}
                    onClick={() => openSiteLogin(s.key)}
                    className="whitespace-nowrap rounded-lg px-2.5 py-1 text-[0.71875rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)] disabled:opacity-40"
                    style={{ color: 'var(--accent)' }}
                  >
                    {s.loggedIn ? tr('重登', 'Relogin') : tr('登录', 'Sign In')}
                  </button>
                  {s.loggedIn && (
                    <button
                      type="button"
                      onClick={() => logoutSite(s.key, s.name)}
                      className="rounded-lg p-1 hover:bg-[var(--bg-subtle-hover)]"
                      style={{ color: 'var(--text-muted)' }}
                      title={tr('清除登录', 'Sign out')}
                    >
                      <LogOut className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
              </div>
            ))}
          </div>

          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (customSiteUrl.trim()) openSiteLogin('', customSiteUrl.trim());
            }}
            className="flex gap-2 pt-1"
          >
            <input
              type="text"
              value={customSiteUrl}
              onChange={(e) => setCustomSiteUrl(e.target.value)}
              placeholder={tr('其它网站域名或登录页 URL（如 xiaohongshu.com）', 'Other website domain or login URL (e.g. x.com)')}
              className="h-9 flex-1 rounded-xl px-3 text-[0.78125rem] outline-none"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
            <button
              type="submit"
              disabled={!browserAvailable || !customSiteUrl.trim() || siteBusy}
              className="shrink-0 whitespace-nowrap rounded-xl px-3.5 text-[0.75rem] font-semibold disabled:opacity-45"
              style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
            >
              {tr('打开登录', 'Open Login')}
            </button>
          </form>
        </div>
      )}

      {/* 3. Cloud Drives (Pan) */}
      {tab === 'pan' && (
        <div className="space-y-3">
          {panQr && (
            <div className="rounded-2xl p-4 text-center" style={{ background: 'var(--bg-subtle)' }}>
              <img src={panQr.image} alt={tr('网盘扫码', 'Cloud Drive QR')} className="mx-auto h-40 w-40 rounded-xl bg-white p-2" />
              <p className="mt-2.5 text-[0.78125rem]" style={{ color: 'var(--text-secondary)' }}>
                {panQr.state === 'scanned' ? tr('已扫码，请在手机端确认', 'Scanned — confirm on your phone') : panQr.hint}
              </p>
              <button
                type="button"
                onClick={() => {
                  stopPolling();
                  setPanQr(null);
                }}
                className="mt-2 text-[0.75rem]"
                style={{ color: 'var(--text-muted)' }}
              >
                {tr('取消扫码', 'Cancel')}
              </button>
            </div>
          )}

          <div className="space-y-2">
            {panAccounts.filter((a) => a.canLogin !== false).map((acc) => (
              <div
                key={acc.provider}
                className="flex items-center justify-between gap-4 rounded-xl px-4 py-3"
                style={{ background: 'var(--bg-subtle)' }}
              >
                <div className="min-w-0 flex-1">
                  <p className="text-[0.84375rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                    {tPlatform(acc.providerName || acc.provider)}
                    {acc.vip && (
                      <span
                        className="ml-2 rounded px-1.5 py-0.5 text-[0.65625rem]"
                        style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                      >
                        {acc.vip}
                      </span>
                    )}
                  </p>
                  <p
                    className="mt-0.5 text-[0.71875rem] leading-relaxed"
                    style={{ color: acc.loggedIn ? 'var(--success)' : 'var(--text-muted)' }}
                  >
                    {acc.loggedIn
                      ? tr(`已登录：${acc.nickname || acc.uid || '用户'}`, `Signed in: ${acc.nickname || acc.uid || 'User'}`)
                      : tr(acc.note || '未登录', 'Not signed in')}
                  </p>
                </div>
                <div className="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    disabled={panBusy}
                    onClick={() => startPanQr(acc.provider)}
                    className="shrink-0 whitespace-nowrap rounded-lg px-3.5 py-1.5 text-[0.75rem] font-semibold disabled:opacity-45"
                    style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                  >
                    {acc.loggedIn ? tr('重新扫码', 'Re-scan') : tr('扫码登录', 'QR Login')}
                  </button>
                  {acc.loggedIn && (
                    <button
                      type="button"
                      onClick={() => logoutPan(acc.provider)}
                      className="shrink-0 rounded-lg p-1.5 hover:bg-[var(--bg-subtle-hover)]"
                      style={{ color: 'var(--text-muted)' }}
                      title={tr('退出', 'Sign out')}
                    >
                      <LogOut className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* 4. Telegram */}
      {tab === 'telegram' && (
        <div className="space-y-4">
          {tgStatus.loggedIn ? (
            <div className="flex items-center justify-between gap-4 rounded-2xl p-4" style={{ background: 'var(--bg-subtle)' }}>
              <div className="min-w-0 flex-1">
                <p className="truncate text-[0.875rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                  {tgStatus.user?.name || tgStatus.user?.username || tr('Telegram 已登录', 'Telegram Signed In')}
                </p>
                <p className="truncate text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                  {tgStatus.user?.username
                    ? `@${tgStatus.user.username}`
                    : tgStatus.user?.phone || tr('可直接解析公开/私密频道与消息链接', 'Ready for public & private Telegram links')}
                </p>
              </div>
              <button
                type="button"
                onClick={async () => {
                  await panRpc('tgLogout').catch(() => {});
                  onNotify('info', tr('已退出 Telegram', 'Signed out of Telegram'));
                  onRefreshAll();
                }}
                className="flex shrink-0 items-center gap-1 whitespace-nowrap rounded-xl px-3 py-1.5 text-[0.75rem] font-medium"
                style={{ color: 'var(--danger)' }}
              >
                <LogOut className="h-3.5 w-3.5" />
                {tr('退出', 'Sign Out')}
              </button>
            </div>
          ) : (
            <div className="space-y-3">
              {!tgStatus.hasApi && (
                <div className="rounded-xl p-3.5 space-y-2.5" style={{ background: 'var(--bg-subtle)' }}>
                  <p className="text-[0.75rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                    {tr('配置 Telegram API 凭据（my.telegram.org 获取）', 'Configure Telegram API credentials (from my.telegram.org)')}
                  </p>
                  <div className="grid grid-cols-2 gap-2">
                    <input
                      type="text"
                      value={tgApiId}
                      onChange={(e) => setTgApiId(e.target.value)}
                      placeholder={tr('API ID（纯数字）', 'API ID (numbers)')}
                      className="h-8 rounded-lg px-2.5 text-[0.75rem] outline-none"
                      style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
                    />
                    <input
                      type="password"
                      value={tgApiHash}
                      onChange={(e) => setTgApiHash(e.target.value)}
                      placeholder="API Hash"
                      className="h-8 rounded-lg px-2.5 text-[0.75rem] outline-none"
                      style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
                    />
                  </div>
                  <button
                    type="button"
                    disabled={tgBusy || !tgApiId || !tgApiHash}
                    onClick={saveTgApi}
                    className="rounded-lg px-3 py-1 text-[0.75rem] font-semibold disabled:opacity-45"
                    style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                  >
                    {tr('保存 API 配置', 'Save API Keys')}
                  </button>
                </div>
              )}

              {tgLogin?.stage === 'qr' && tgLogin.qrImage ? (
                <div className="text-center space-y-2.5 py-2">
                  <img src={tgLogin.qrImage} alt="Telegram QR" className="mx-auto h-44 w-44 rounded-2xl bg-white p-2" />
                  <p className="text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                    {tr('打开手机 Telegram → 设置 → 设备 → 链接桌面设备 扫码登录', 'Open Telegram on phone → Settings → Devices → Link Desktop Device')}
                  </p>
                </div>
              ) : tgLogin?.stage === 'code' ? (
                <div className="flex gap-2">
                  <input
                    type="text"
                    value={tgCode}
                    onChange={(e) => setTgCode(e.target.value)}
                    placeholder={tr('输入收到的登录验证码', 'Enter verification code')}
                    className="h-9 flex-1 rounded-xl px-3 text-[0.8125rem] outline-none"
                    style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-strong)', color: 'var(--text-primary)' }}
                  />
                  <button
                    type="button"
                    disabled={tgBusy || !tgCode.trim()}
                    onClick={submitTgCode}
                    className="rounded-xl px-4 text-[0.78125rem] font-semibold"
                    style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                  >
                    {tr('验证', 'Verify')}
                  </button>
                </div>
              ) : tgLogin?.stage === 'password' ? (
                <div className="space-y-2">
                  <p className="text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
                    {tr('请输入两步验证密码', 'Enter 2FA password')}{tgLogin.hint ? tr(`（提示：${tgLogin.hint}）`, ` (Hint: ${tgLogin.hint})`) : ''}
                  </p>
                  <div className="flex gap-2">
                    <input
                      type="password"
                      value={tgPwd}
                      onChange={(e) => setTgPwd(e.target.value)}
                      placeholder={tr('两步验证密码', '2FA password')}
                      className="h-9 flex-1 rounded-xl px-3 text-[0.8125rem] outline-none"
                      style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-strong)', color: 'var(--text-primary)' }}
                    />
                    <button
                      type="button"
                      disabled={tgBusy || !tgPwd}
                      onClick={submitTgPassword}
                      className="rounded-xl px-4 text-[0.78125rem] font-semibold"
                      style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                    >
                      {tr('确认', 'Confirm')}
                    </button>
                  </div>
                </div>
              ) : (
                <div className="space-y-3">
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      disabled={!tgStatus.hasApi || tgBusy}
                      onClick={startTgQr}
                      className="flex items-center gap-1.5 rounded-xl px-4 py-2 text-[0.78125rem] font-semibold disabled:opacity-45"
                      style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                    >
                      <QrCode className="h-3.5 w-3.5" />
                      {tr('扫码登录 Telegram', 'QR Sign In')}
                    </button>
                  </div>
                  <div className="flex gap-2">
                    <input
                      type="text"
                      value={tgPhone}
                      onChange={(e) => setTgPhone(e.target.value)}
                      placeholder={tr('或输入带区号手机号（如 +8613800138000）', 'Or phone with country code (e.g. +14155551234)')}
                      className="h-9 flex-1 rounded-xl px-3 text-[0.78125rem] outline-none"
                      style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
                    />
                    <button
                      type="button"
                      disabled={!tgStatus.hasApi || tgBusy || !tgPhone.trim()}
                      onClick={sendTgCode}
                      className="shrink-0 whitespace-nowrap rounded-xl px-3.5 text-[0.75rem] font-medium hover:bg-[var(--bg-subtle-hover)] disabled:opacity-45"
                      style={{ background: 'var(--bg-subtle)', color: 'var(--text-primary)' }}
                    >
                      {tr('发验证码', 'Send Code')}
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {/* 5. Google Drive */}
      {tab === 'gdrive' && (
        <div className="space-y-3">
          {gdrive.connected ? (
            <div className="flex items-center justify-between gap-4 rounded-2xl p-4" style={{ background: 'var(--bg-subtle)' }}>
              <div className="flex min-w-0 flex-1 items-center gap-3">
                <CheckCircle2 className="h-5 w-5 shrink-0" style={{ color: 'var(--success)' }} />
                <div className="min-w-0 flex-1">
                  <p className="text-[0.84375rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                    {tr('已连接 Google Drive', 'Connected to Google Drive')}
                  </p>
                  <p className="truncate text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                    {gdrive.email || tr('已授权自动归档上传', 'Authorized for auto-upload')}
                  </p>
                </div>
              </div>
              <button
                type="button"
                onClick={async () => {
                  await mediaRpc('gdriveDisconnect').catch(() => {});
                  onNotify('info', tr('已断开 Google Drive', 'Disconnected Google Drive'));
                  onRefreshAll();
                }}
                className="shrink-0 whitespace-nowrap rounded-xl px-3 py-1.5 text-[0.75rem] font-medium"
                style={{ color: 'var(--danger)' }}
              >
                {tr('断开连接', 'Disconnect')}
              </button>
            </div>
          ) : (
            <div className="rounded-2xl p-5 text-center space-y-3" style={{ background: 'var(--bg-subtle)' }}>
              <p className="text-[0.8125rem]" style={{ color: 'var(--text-secondary)' }}>
                {tr('连接个人 Google Drive 后，下载完成的视频与网盘文件可自动归档上传云端', 'Connect your Google Drive to automatically archive completed downloads to the cloud.')}
              </p>
              <div className="flex justify-center gap-2.5">
                <button
                  type="button"
                  disabled={gdBusy}
                  onClick={handleImportGdrive}
                  className="flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-[0.75rem] font-medium"
                  style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
                >
                  <Upload className="h-3.5 w-3.5" />
                  {tr('导入 OAuth 密钥 JSON', 'Import OAuth JSON')}
                </button>
                <button
                  type="button"
                  disabled={gdBusy || !gdrive.available}
                  onClick={handleConnectGdrive}
                  className="flex items-center gap-1.5 rounded-xl px-4 py-2 text-[0.75rem] font-semibold disabled:opacity-45"
                  style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
                >
                  {gdBusy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
                  {tr('浏览器授权连接', 'Authorize in Browser')}
                </button>
              </div>
            </div>
          )}
        </div>
      )}
    </ModalDialog>
  );
};
