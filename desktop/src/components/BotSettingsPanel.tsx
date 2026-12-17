import React, { useEffect, useState } from 'react';
import {
  Bot,
  CheckCircle2,
  Loader2,
  MessageSquare,
  Send,
  ShieldCheck,
  UserPlus,
} from 'lucide-react';
import type { BotAdapterStatus, BotStatus } from '../types';
import { useI18n } from '../lib/i18n';
import { isTauri, listenMediaEvents, mediaRpc } from '../lib/ipc';

interface BotSettingsPanelProps {
  open: boolean;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'error', title: string, detail?: string) => void;
}

export const BotSettingsPanel: React.FC<BotSettingsPanelProps> = ({ open, onNotify }) => {
  const { tr } = useI18n();
  const [status, setStatus] = useState<BotStatus | null>(null);
  const [busy, setBusy] = useState<string>('');

  // Local editable drafts (never pre-fill decrypted secrets)
  const [qualityPreset, setQualityPreset] = useState('best');

  const [fsDomain, setFsDomain] = useState<'feishu' | 'lark'>('feishu');
  const [fsAppId, setFsAppId] = useState('');
  const [fsAppSecret, setFsAppSecret] = useState('');
  const [fsAllowedUsers, setFsAllowedUsers] = useState('');

  const [tgToken, setTgToken] = useState('');
  const [tgAllowedUsers, setTgAllowedUsers] = useState('');

  const syncFromStatus = (st: BotStatus, initial = false) => {
    setStatus(st);
    setQualityPreset(st.qualityPreset || 'best');
    if (initial) {
      setFsDomain(st.feishu.domain === 'lark' ? 'lark' : 'feishu');
      setFsAppId(st.feishu.appId || '');
      setFsAllowedUsers(st.feishu.allowedUsers || '');
      setTgAllowedUsers(st.telegram.allowedUsers || '');
    }
  };

  useEffect(() => {
    if (!open || !isTauri()) return;
    let active = true;
    mediaRpc<BotStatus>('botStatus')
      .then((st) => {
        if (active && st) syncFromStatus(st, true);
      })
      .catch(() => {});

    let unlisten: (() => void) | null = null;
    void listenMediaEvents((ev) => {
      if (!active || ev.event !== 'botStatus' || !ev.data) return;
      syncFromStatus(ev.data as BotStatus, false);
    }).then((fn) => {
      if (active) unlisten = fn;
      else fn();
    });
    return () => {
      active = false;
      unlisten?.();
    };
  }, [open]);

  const configureBots = async (key: string, patch: Record<string, unknown>, successMsg?: string) => {
    if (!isTauri() || busy) return;
    setBusy(key);
    try {
      const next = await mediaRpc<BotStatus>('botConfigure', patch);
      setStatus(next);
      setQualityPreset(next.qualityPreset || 'best');
      if (patch.feishuAppSecret) setFsAppSecret('');
      if (patch.telegramToken) setTgToken('');
      if (typeof patch.feishuAllowedUsers === 'string') setFsAllowedUsers(next.feishu.allowedUsers || '');
      if (typeof patch.telegramAllowedUsers === 'string') setTgAllowedUsers(next.telegram.allowedUsers || '');
      if (successMsg) onNotify('success', successMsg);
    } catch (e) {
      onNotify('error', tr('保存机器人设置失败', 'Failed to update bot config'), e instanceof Error ? e.message : String(e));
    } finally {
      setBusy('');
    }
  };

  const testBot = async (platform: 'feishu' | 'telegram') => {
    if (!isTauri() || busy) return;
    setBusy(`test-${platform}`);
    try {
      const params: Record<string, unknown> = { platform };
      if (platform === 'feishu') {
        params.feishuDomain = fsDomain;
        params.feishuAppId = fsAppId.trim();
        if (fsAppSecret.trim()) params.feishuAppSecret = fsAppSecret.trim();
      } else if (tgToken.trim()) {
        params.telegramToken = tgToken.trim();
      }
      const res = await mediaRpc<{ ok: boolean; botName?: string; botUsername?: string }>('botTest', params, 30);
      const label = platform === 'telegram'
        ? (res.botUsername ? `@${res.botUsername}` : res.botName || 'Telegram Bot')
        : (res.botName || 'Feishu Bot');
      onNotify('success', tr('机器人连通测试成功', 'Bot connection verified'), label);
    } catch (e) {
      onNotify('error', tr('连通测试失败', 'Connection test failed'), e instanceof Error ? e.message : String(e));
    } finally {
      setBusy('');
    }
  };

  const appendWhitelistUser = (platform: 'feishu' | 'telegram', uid: string) => {
    const current = platform === 'feishu' ? fsAllowedUsers : tgAllowedUsers;
    const list = current
      .split(/[\s,，;]+/)
      .map((x) => x.trim())
      .filter(Boolean);
    if (!list.includes(uid)) list.push(uid);
    const nextVal = list.join(', ');
    if (platform === 'feishu') {
      setFsAllowedUsers(nextVal);
      void configureBots(
        'fs-wl',
        { feishuAllowedUsers: nextVal },
        tr(`已将 ${uid} 加入飞书白名单`, `Added ${uid} to Feishu allowlist`),
      );
    } else {
      setTgAllowedUsers(nextVal);
      void configureBots(
        'tg-wl',
        { telegramAllowedUsers: nextVal },
        tr(`已将 ${uid} 加入 Telegram 白名单`, `Added ${uid} to Telegram allowlist`),
      );
    }
  };

  const renderBadge = (st: BotAdapterStatus | undefined, isTg = false) => {
    const state = st?.state || 'off';
    const isConnected = state === 'connected';
    const isConnecting = state === 'connecting';
    const isError = state === 'error';
    const name = isTg
      ? (st?.botUsername ? `@${st.botUsername}` : st?.botName)
      : st?.botName;

    return (
      <span
        className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[0.6875rem] font-medium"
        style={{
          background: isConnected
            ? 'var(--success-soft)'
            : isError
              ? 'var(--danger-soft)'
              : isConnecting
                ? 'var(--accent-soft)'
                : 'var(--bg-surface-solid)',
          color: isConnected
            ? 'var(--success)'
            : isError
              ? 'var(--danger)'
              : isConnecting
                ? 'var(--accent)'
                : 'var(--text-muted)',
        }}
      >
        {isConnecting && <Loader2 className="h-3 w-3 animate-spin" />}
        {isConnected && <CheckCircle2 className="h-3 w-3" />}
        <span>
          {isConnected
            ? tr(`已连接${name ? ` · ${name}` : ''}`, `Connected${name ? ` · ${name}` : ''}`)
            : isConnecting
              ? tr('连接中…', 'Connecting…')
              : isError
                ? tr('连接异常', 'Error')
                : tr('已关闭', 'Off')}
        </span>
      </span>
    );
  };

  const MiniSwitch = ({
    label,
    checked,
    disabled,
    onToggle,
  }: {
    label: string;
    checked: boolean;
    disabled?: boolean;
    onToggle: () => void;
  }) => (
    <label className="flex cursor-pointer items-center justify-between gap-3 rounded-xl px-2.5 py-1.5 hover:bg-[var(--bg-surface-solid)]">
      <span className="text-[0.75rem]" style={{ color: 'var(--text-secondary)' }}>
        {label}
      </span>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={onToggle}
        className="relative flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
        style={{ background: checked ? 'var(--accent)' : 'var(--border-strong)' }}
      >
        <span
          className="block h-3.5 w-3.5 rounded-full bg-white shadow-sm transition-transform"
          style={{ transform: checked ? 'translateX(19px)' : 'translateX(3px)' }}
        />
      </button>
    </label>
  );

  const fsSt = status?.feishu;
  const tgSt = status?.telegram;
  const fsAllowList = (fsAllowedUsers || '').split(/[\s,，;]+/).filter(Boolean);
  const tgAllowList = (tgAllowedUsers || '').split(/[\s,，;]+/).filter(Boolean);

  return (
    <div className="space-y-4">
      {/* Shared preset & security summary */}
      <div
        className="flex flex-wrap items-center justify-between gap-3 rounded-2xl px-4 py-3"
        style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)' }}
      >
        <div className="flex min-w-0 items-center gap-2">
          <ShieldCheck className="h-4 w-4 shrink-0" style={{ color: 'var(--accent)' }} />
          <p className="text-[0.75rem] leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
            {tr(
              '仅出站长连接（零公网 IP / 零端口暴露），密钥经 AES-256-GCM 加密存储，默认白名单强校验。',
              'Outbound long-connection only (zero open ports), AES-256-GCM encrypted secrets, fail-closed allowlist.',
            )}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <span className="text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
            {tr('自动下载画质', 'Auto Quality')}
          </span>
          <select
            value={qualityPreset}
            disabled={busy !== ''}
            onChange={(e) => {
              const v = e.target.value;
              setQualityPreset(v);
              void configureBots('preset', { qualityPreset: v });
            }}
            className="h-8 rounded-xl px-2.5 text-[0.75rem] outline-none"
            style={{ color: 'var(--text-primary)' }}
          >
            <option value="best">{tr('最高画质', 'Best Quality')}</option>
            <option value="1080p">1080P</option>
            <option value="720p">720P</option>
            <option value="audio">{tr('仅音频', 'Audio Only')}</option>
          </select>
        </div>
      </div>

      {/* 1. Feishu / Lark Bot Card */}
      <div
        className="space-y-3 rounded-2xl p-4"
        style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)' }}
      >
        <div className="flex items-start justify-between gap-3">
          <div className="flex items-start gap-2.5">
            <MessageSquare className="mt-0.5 h-4 w-4 shrink-0" style={{ color: 'var(--accent)' }} />
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <p className="text-[0.875rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                  {tr('飞书 / Lark 机器人（WebSocket 长连接）', 'Feishu / Lark Bot (WebSocket)')}
                </p>
                {renderBadge(fsSt, false)}
              </div>
              <p className="mt-0.5 text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
                {tr(
                  '国内免代理直连：把视频/图文链接发给飞书机器人，支持互动卡片实时进度与按钮选画质。',
                  'No public IP needed: forward links to your Feishu/Lark bot for interactive progress cards & quality buttons.',
                )}
              </p>
            </div>
          </div>
          <button
            type="button"
            role="switch"
            aria-label={tr('开启飞书机器人', 'Toggle Feishu Bot')}
            aria-checked={Boolean(fsSt?.enabled)}
            disabled={busy !== ''}
            onClick={() => {
              const nextOn = !fsSt?.enabled;
              void configureBots(
                'fs-toggle',
                {
                  feishuEnabled: nextOn,
                  feishuDomain: fsDomain,
                  feishuAppId: fsAppId.trim(),
                  ...(fsAppSecret.trim() ? { feishuAppSecret: fsAppSecret.trim() } : {}),
                  feishuAllowedUsers: fsAllowedUsers,
                },
                nextOn ? tr('飞书机器人已开启', 'Feishu Bot enabled') : tr('飞书机器人已关闭', 'Feishu Bot stopped'),
              );
            }}
            className="relative mt-0.5 flex h-6 w-11 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
            style={{ background: fsSt?.enabled ? 'var(--accent)' : 'var(--border-strong)' }}
          >
            <span
              className="block h-5 w-5 rounded-full bg-white shadow transition-transform"
              style={{ transform: fsSt?.enabled ? 'translateX(22px)' : 'translateX(2px)' }}
            />
          </button>
        </div>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <div>
            <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('服务区域', 'Region')}
            </label>
            <select
              value={fsDomain}
              onChange={(e) => setFsDomain(e.target.value === 'lark' ? 'lark' : 'feishu')}
              className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
              style={{ color: 'var(--text-primary)' }}
            >
              <option value="feishu">{tr('飞书中国版', 'Feishu (CN)')}</option>
              <option value="lark">{tr('Lark 国际版', 'Lark (Global)')}</option>
            </select>
          </div>
          <div>
            <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
              App ID
            </label>
            <input
              type="text"
              value={fsAppId}
              onChange={(e) => setFsAppId(e.target.value)}
              placeholder="cli_xxxxxxxxxxxx"
              className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
              style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
          </div>
          <div>
            <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
              App Secret
            </label>
            <input
              type="password"
              value={fsAppSecret}
              onChange={(e) => setFsAppSecret(e.target.value)}
              placeholder={
                fsSt?.hasSecret
                  ? tr(`已加密保存 (${fsSt.secretPreview || '••••'})`, `Saved (${fsSt.secretPreview || '••••'})`)
                  : tr('粘贴 App Secret', 'Paste App Secret')
              }
              className="h-9 w-full rounded-xl px-2.5 text-[0.78125rem] outline-none"
              style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            />
          </div>
        </div>

        <div>
          <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
            <label className="text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('允许的用户 open_id 白名单（逗号分隔，防陌生人调用）', 'Allowed User open_id Allowlist (comma-separated)')}
            </label>
            {fsSt?.lastSeenUserId && !fsAllowList.includes(fsSt.lastSeenUserId) && (
              <button
                type="button"
                onClick={() => appendWhitelistUser('feishu', fsSt.lastSeenUserId!)}
                className="inline-flex items-center gap-1 rounded-lg px-2 py-0.5 text-[0.6875rem] font-medium"
                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
              >
                <UserPlus className="h-3 w-3" />
                <span>{tr(`一键加入 ${fsSt.lastSeenUserId}`, `Add ${fsSt.lastSeenUserId}`)}</span>
              </button>
            )}
          </div>
          <input
            type="text"
            value={fsAllowedUsers}
            onChange={(e) => setFsAllowedUsers(e.target.value)}
            placeholder={tr('不知道 open_id？开启后给机器人发 /whoami 即可自动识别并一键加入', 'Send /whoami to the bot to auto-detect your open_id')}
            className="h-9 w-full rounded-xl px-3 text-[0.78125rem] outline-none"
            style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
          />
        </div>

        <div className="space-y-0.5">
          <MiniSwitch
            label={tr('收到链接直接自动下载（关闭则发送卡片按钮挑选画质）', 'Auto-download immediately (when off, send quality buttons)')}
            checked={fsSt?.autoDownload ?? true}
            disabled={busy !== ''}
            onToggle={() => void configureBots('fs-auto', { feishuAutoDownload: !(fsSt?.autoDownload ?? true) })}
          />
          <MiniSwitch
            label={tr('下载完成后自动回传小文件到飞书聊天窗（≤ 28 MB）', 'Send finished small files back to chat (≤ 28 MB)')}
            checked={Boolean(fsSt?.sendFile)}
            disabled={busy !== ''}
            onToggle={() => void configureBots('fs-file', { feishuSendFile: !fsSt?.sendFile })}
          />
        </div>

        {fsSt?.lastError && (
          <p className="rounded-xl px-3 py-2 text-[0.71875rem]" style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}>
            {fsSt.lastError}
          </p>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={busy !== ''}
              onClick={() =>
                void configureBots(
                  'fs-save',
                  {
                    feishuDomain: fsDomain,
                    feishuAppId: fsAppId.trim(),
                    ...(fsAppSecret.trim() ? { feishuAppSecret: fsAppSecret.trim() } : {}),
                    feishuAllowedUsers: fsAllowedUsers,
                  },
                  tr('飞书机器人配置已保存', 'Feishu Bot settings saved'),
                )
              }
              className="inline-flex h-8 items-center gap-1.5 rounded-xl px-3 text-[0.75rem] font-medium disabled:opacity-50"
              style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
            >
              {busy === 'fs-save' && <Loader2 className="h-3 w-3 animate-spin" />}
              <span>{tr('保存配置', 'Save')}</span>
            </button>
            <button
              type="button"
              disabled={busy !== ''}
              onClick={() => void testBot('feishu')}
              className="inline-flex h-8 items-center gap-1.5 rounded-xl px-3 text-[0.75rem] font-medium hover:bg-[var(--bg-subtle-hover)] disabled:opacity-50"
              style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            >
              {busy === 'test-feishu' && <Loader2 className="h-3 w-3 animate-spin" />}
              <span>{tr('测试连通', 'Test')}</span>
            </button>
          </div>
          <details className="text-[0.6875rem]" style={{ color: 'var(--text-muted)' }}>
            <summary className="cursor-pointer select-none hover:underline">
              {tr('飞书开放平台 4 步配置指南', 'Feishu 4-step setup guide')}
            </summary>
            <ol className="mt-1.5 list-decimal space-y-1 pl-4 leading-relaxed">
              <li>{tr('在飞书开放平台创建「企业自建应用」，在「添加应用能力」里开启「机器人」。', 'Create a custom app in Feishu Open Platform and enable Bot capability.')}</li>
              <li>{tr('在「权限管理」开通 im:message、im:message:send_as_bot、im:resource（如需回传文件）。', 'Grant im:message, im:message:send_as_bot, and im:resource (for file uploads).')}</li>
              <li>{tr('在「事件与回调」将订阅方式选为「使用长连接接收事件」，添加事件「接收消息 v2.0 (im.message.receive_v1)」与回调「卡片回传交互 (card.action.trigger)」。', 'Set Event Subscription to Long Connection, subscribe to im.message.receive_v1 and card.action.trigger.')}</li>
              <li>{tr('发布版本后，将 App ID / App Secret 填入上方并开启开关，给机器人发 /whoami 后点「一键加入白名单」。', 'Publish the app, paste App ID & Secret above, enable the switch, send /whoami, and click Add to allowlist.')}</li>
            </ol>
          </details>
        </div>
      </div>

      {/* 2. Telegram Bot Card */}
      <div
        className="space-y-3 rounded-2xl p-4"
        style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)' }}
      >
        <div className="flex items-start justify-between gap-3">
          <div className="flex items-start gap-2.5">
            <Send className="mt-0.5 h-4 w-4 shrink-0" style={{ color: 'var(--accent)' }} />
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <p className="text-[0.875rem] font-semibold" style={{ color: 'var(--text-primary)' }}>
                  {tr('Telegram 机器人（Long Polling 长轮询）', 'Telegram Bot (Long Polling)')}
                </p>
                {renderBadge(tgSt, true)}
              </div>
              <p className="mt-0.5 text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
                {tr(
                  '自动复用 Sift 代理，手机在 Telegram 转发链接即下，支持内联按钮选画质与进度刷新。',
                  'Uses Sift proxy automatically; forward links in Telegram with inline quality keyboards and live progress.',
                )}
              </p>
            </div>
          </div>
          <button
            type="button"
            role="switch"
            aria-label={tr('开启 Telegram 机器人', 'Toggle Telegram Bot')}
            aria-checked={Boolean(tgSt?.enabled)}
            disabled={busy !== ''}
            onClick={() => {
              const nextOn = !tgSt?.enabled;
              void configureBots(
                'tg-toggle',
                {
                  telegramEnabled: nextOn,
                  ...(tgToken.trim() ? { telegramToken: tgToken.trim() } : {}),
                  telegramAllowedUsers: tgAllowedUsers,
                },
                nextOn ? tr('Telegram 机器人已开启', 'Telegram Bot enabled') : tr('Telegram 机器人已关闭', 'Telegram Bot stopped'),
              );
            }}
            className="relative mt-0.5 flex h-6 w-11 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
            style={{ background: tgSt?.enabled ? 'var(--accent)' : 'var(--border-strong)' }}
          >
            <span
              className="block h-5 w-5 rounded-full bg-white shadow transition-transform"
              style={{ transform: tgSt?.enabled ? 'translateX(22px)' : 'translateX(2px)' }}
            />
          </button>
        </div>

        <div>
          <label className="mb-1 block text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
            Bot Token（@BotFather）
          </label>
          <input
            type="password"
            value={tgToken}
            onChange={(e) => setTgToken(e.target.value)}
            placeholder={
              tgSt?.hasSecret
                ? tr(`已加密保存 (${tgSt.secretPreview || '••••'})，留空保持不变`, `Saved (${tgSt.secretPreview || '••••'}), leave blank to keep`)
                : '123456789:AAHxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'
            }
            className="h-9 w-full rounded-xl px-3 text-[0.78125rem] outline-none"
            style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
          />
        </div>

        <div>
          <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
            <label className="text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
              {tr('允许的用户 User ID 白名单（逗号分隔，防陌生人调用）', 'Allowed User ID Allowlist (comma-separated)')}
            </label>
            {tgSt?.lastSeenUserId && !tgAllowList.includes(tgSt.lastSeenUserId) && (
              <button
                type="button"
                onClick={() => appendWhitelistUser('telegram', tgSt.lastSeenUserId!)}
                className="inline-flex items-center gap-1 rounded-lg px-2 py-0.5 text-[0.6875rem] font-medium"
                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
              >
                <UserPlus className="h-3 w-3" />
                <span>{tr(`一键加入 ${tgSt.lastSeenUserId}`, `Add ${tgSt.lastSeenUserId}`)}</span>
              </button>
            )}
          </div>
          <input
            type="text"
            value={tgAllowedUsers}
            onChange={(e) => setTgAllowedUsers(e.target.value)}
            placeholder={tr('不知道 User ID？开启后给机器人发 /whoami 即可自动识别并一键加入', 'Send /whoami to your bot to auto-detect your User ID')}
            className="h-9 w-full rounded-xl px-3 text-[0.78125rem] outline-none"
            style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
          />
        </div>

        <div className="space-y-0.5">
          <MiniSwitch
            label={tr('收到链接直接自动下载（关闭则发送内联按钮挑选画质）', 'Auto-download immediately (when off, send inline quality buttons)')}
            checked={tgSt?.autoDownload ?? true}
            disabled={busy !== ''}
            onToggle={() => void configureBots('tg-auto', { telegramAutoDownload: !(tgSt?.autoDownload ?? true) })}
          />
          <MiniSwitch
            label={tr('下载完成后自动回传小文件到 Telegram（≤ 45 MB）', 'Send finished small files back to chat (≤ 45 MB)')}
            checked={Boolean(tgSt?.sendFile)}
            disabled={busy !== ''}
            onToggle={() => void configureBots('tg-file', { telegramSendFile: !tgSt?.sendFile })}
          />
        </div>

        {tgSt?.lastError && (
          <p className="rounded-xl px-3 py-2 text-[0.71875rem]" style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}>
            {tgSt.lastError}
          </p>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={busy !== ''}
              onClick={() =>
                void configureBots(
                  'tg-save',
                  {
                    ...(tgToken.trim() ? { telegramToken: tgToken.trim() } : {}),
                    telegramAllowedUsers: tgAllowedUsers,
                  },
                  tr('Telegram 机器人配置已保存', 'Telegram Bot settings saved'),
                )
              }
              className="inline-flex h-8 items-center gap-1.5 rounded-xl px-3 text-[0.75rem] font-medium disabled:opacity-50"
              style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
            >
              {busy === 'tg-save' && <Loader2 className="h-3 w-3 animate-spin" />}
              <span>{tr('保存配置', 'Save')}</span>
            </button>
            <button
              type="button"
              disabled={busy !== ''}
              onClick={() => void testBot('telegram')}
              className="inline-flex h-8 items-center gap-1.5 rounded-xl px-3 text-[0.75rem] font-medium hover:bg-[var(--bg-subtle-hover)] disabled:opacity-50"
              style={{ background: 'var(--bg-surface-solid)', border: '1px solid var(--border-subtle)', color: 'var(--text-primary)' }}
            >
              {busy === 'test-telegram' && <Loader2 className="h-3 w-3 animate-spin" />}
              <span>{tr('测试连通', 'Test')}</span>
            </button>
          </div>
          <details className="text-[0.6875rem]" style={{ color: 'var(--text-muted)' }}>
            <summary className="cursor-pointer select-none hover:underline">
              {tr('Telegram 3 步快速配置', 'Telegram 3-step setup')}
            </summary>
            <ol className="mt-1.5 list-decimal space-y-1 pl-4 leading-relaxed">
              <li>{tr('在 Telegram 搜索 @BotFather，发送 /newbot 按提示创建机器人并复制 Bot Token。', 'Open @BotFather in Telegram, send /newbot, and copy the Bot Token.')}</li>
              <li>{tr('将 Token 粘贴到上方输入框并开启右上角开关。', 'Paste the Token above and toggle the switch on.')}</li>
              <li>{tr('在 Telegram 给你的机器人发送 /whoami，回到此处点击「一键加入白名单」即可安全使用。', 'Send /whoami to your bot, then click Add to allowlist here.')}</li>
            </ol>
          </details>
        </div>
      </div>

      {/* Quick command reference footer */}
      <div className="flex items-center gap-2 px-1 text-[0.71875rem]" style={{ color: 'var(--text-muted)' }}>
        <Bot className="h-3.5 w-3.5 shrink-0" />
        <span>
          {tr(
            '支持指令：直接发链接下载 · /status 查进度 · /recent 最近下载 · /mode auto|pick 切换模式 · /cancel 取消 · /whoami 查 ID',
            'Commands: send any link · /status · /recent · /mode auto|pick · /cancel · /whoami',
          )}
        </span>
      </div>
    </div>
  );
};
