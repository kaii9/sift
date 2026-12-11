import React from 'react';
import { motion } from 'framer-motion';
import {
  ArrowDownToLine,
  Library,
  Link2,
  PictureInPicture2,
  Pin,
  PinOff,
  SlidersHorizontal,
  User,
  UserCheck,
} from 'lucide-react';
import type { NavTab } from '../types';
import { SPRING_SNAPPY } from '../lib/motion';
import { formatSpeed } from '../lib/format';
import { useI18n } from '../lib/i18n';

interface HeaderProps {
  tab: NavTab;
  onTabChange: (tab: NavTab) => void;
  activeTransferCount: number;
  totalSpeed: number;
  connectedAccounts: number;
  alwaysOnTop: boolean;
  onToggleAlwaysOnTop: () => void;
  onEnterMiniMode: () => void;
  onOpenAccounts: () => void;
  onOpenSettings: () => void;
  isMac: boolean;
}

export const Header: React.FC<HeaderProps> = ({
  tab,
  onTabChange,
  activeTransferCount,
  totalSpeed,
  connectedAccounts,
  alwaysOnTop,
  onToggleAlwaysOnTop,
  onEnterMiniMode,
  onOpenAccounts,
  onOpenSettings,
  isMac,
}) => {
  const { isEn, tr } = useI18n();
  const tabs: Array<{
    id: NavTab;
    label: string;
    icon: React.ComponentType<{ className?: string; style?: React.CSSProperties }>;
  }> = [
    { id: 'capture', label: tr('解析', 'Capture'), icon: Link2 },
    { id: 'transfers', label: tr('下载', 'Transfers'), icon: ArrowDownToLine },
    { id: 'library', label: tr('资料库', 'Library'), icon: Library },
  ];

  return (
    <header
      data-tauri-drag-region
      className="relative z-20 grid h-[68px] shrink-0 grid-cols-[1fr_auto_1fr] items-center gap-4 pr-[30px] select-none"
      style={{
        paddingLeft: isMac ? '82px' : '30px',
        background: tab === 'capture' ? 'var(--qc-header-fade)' : 'transparent',
      }}
    >
      {/* Left: Unchanged Sift metallic squircle icon + harmonized typography */}
      <div
        data-tauri-drag-region
        className="pointer-events-none flex min-w-0 items-center gap-2.5"
      >
        <img
          src="/sift-icon.png"
          alt="Sift"
          className="h-[30px] w-[30px] shrink-0 rounded-[9px]"
          style={{ boxShadow: 'var(--qc-icon-ring)' }}
          draggable={false}
        />
        <div className="flex min-w-0 items-center gap-2">
          <span
            className="text-[1.25rem] leading-none font-bold tracking-[-0.03em]"
            style={{ color: 'var(--text-primary)' }}
          >
            Sift
          </span>
          {!isEn && (
            <>
              <span
                aria-hidden="true"
                className="hidden h-3.5 w-px min-[860px]:inline-block"
                style={{ background: 'var(--border-strong)', opacity: 0.5 }}
              />
              <span
                className="hidden truncate text-[0.8125rem] leading-none font-medium tracking-[0.16em] min-[860px]:inline"
                style={{ color: 'var(--text-secondary)' }}
              >
                析流
              </span>
            </>
          )}
        </div>
      </div>

      {/* Center: Clean Qingchuan primary navigation */}
      <nav aria-label={tr('主导航', 'Primary navigation')} className="flex items-center gap-1.5">
        {tabs.map((item) => {
          const active = tab === item.id;
          const Icon = item.icon;
          const showBadge = item.id === 'transfers' && activeTransferCount > 0;
          return (
            <button
              key={item.id}
              type="button"
              aria-current={active ? 'page' : undefined}
              onClick={() => onTabChange(item.id)}
              className="relative flex min-h-[36px] items-center gap-1.5 rounded-[10px] px-3.5 py-1.5 text-[0.875rem] font-medium transition-colors hover:bg-[var(--bg-subtle)]"
              style={{
                color: active ? 'var(--accent)' : 'var(--text-secondary)',
              }}
            >
              {active && (
                <motion.span
                  layoutId="sift-nav-pill"
                  transition={SPRING_SNAPPY}
                  className="absolute inset-0 rounded-[10px]"
                  style={{
                    background: 'var(--qc-nav-active-bg)',
                    boxShadow: 'var(--qc-nav-active-shadow)',
                  }}
                />
              )}
              <Icon
                aria-hidden="true"
                className="relative z-10 h-[16px] w-[16px] shrink-0 transition-colors"
                style={{ color: active ? 'var(--accent)' : 'currentColor' }}
              />
              <span className="relative z-10 whitespace-nowrap">{item.label}</span>
              {showBadge && (
                <motion.span
                  initial={{ scale: 0.7, opacity: 0 }}
                  animate={{ scale: 1, opacity: 1 }}
                  className="relative z-10 ml-0.5 inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[0.6875rem] leading-none font-semibold tabular-nums"
                  style={{
                    background: 'var(--accent-soft)',
                    color: 'var(--accent)',
                  }}
                >
                  {totalSpeed > 0 ? formatSpeed(totalSpeed) : activeTransferCount}
                </motion.span>
              )}
            </button>
          );
        })}
      </nav>

      {/* Right: Pin, Mini Mode, Accounts & Settings controls */}
      <div className="flex items-center justify-end gap-1">
        <button
          type="button"
          onClick={onToggleAlwaysOnTop}
          aria-pressed={alwaysOnTop}
          title={
            alwaysOnTop
              ? tr('取消窗口置顶', 'Unpin window')
              : tr('窗口置顶（保持在最顶层）', 'Always on top')
          }
          aria-label={alwaysOnTop ? tr('取消窗口置顶', 'Unpin window') : tr('窗口置顶', 'Always on top')}
          className="flex h-9 w-9 items-center justify-center rounded-[10px] transition-colors hover:bg-[var(--bg-subtle)]"
          style={{
            background: alwaysOnTop ? 'var(--accent-soft)' : 'transparent',
            color: alwaysOnTop ? 'var(--accent)' : 'var(--text-secondary)',
          }}
        >
          {alwaysOnTop ? (
            <PinOff aria-hidden="true" className="h-[16px] w-[16px]" />
          ) : (
            <Pin aria-hidden="true" className="h-[16px] w-[16px]" />
          )}
        </button>

        <button
          type="button"
          onClick={onEnterMiniMode}
          title={tr('切换到小窗模式', 'Switch to Mini Mode')}
          aria-label={tr('切换到小窗模式', 'Switch to Mini Mode')}
          className="flex h-9 w-9 items-center justify-center rounded-[10px] transition-colors hover:bg-[var(--bg-subtle)]"
          style={{ color: 'var(--text-secondary)' }}
        >
          <PictureInPicture2 aria-hidden="true" className="h-[16px] w-[16px]" />
        </button>

        <button
          type="button"
          onClick={onOpenAccounts}
          title={tr(
            '账号中心（B站 / 网站登录 / 网盘 / Telegram / Google Drive）',
            'Accounts (Bilibili / Site Login / Cloud Drives / Telegram / Google Drive)',
          )}
          aria-label={
            connectedAccounts > 0
              ? tr(`账号中心，已连接 ${connectedAccounts} 个`, `Accounts, ${connectedAccounts} connected`)
              : tr('账号中心', 'Accounts')
          }
          className="relative flex h-9 items-center gap-1.5 rounded-[10px] px-2.5 text-[0.8125rem] font-medium transition-colors hover:bg-[var(--bg-subtle)]"
          style={{ color: connectedAccounts > 0 ? 'var(--accent)' : 'var(--text-secondary)' }}
        >
          {connectedAccounts > 0 ? (
            <UserCheck aria-hidden="true" className="h-[16px] w-[16px]" />
          ) : (
            <User aria-hidden="true" className="h-[16px] w-[16px]" />
          )}
          {connectedAccounts > 0 && (
            <span
              className="flex h-4 min-w-[16px] items-center justify-center rounded-full px-1 text-[0.65625rem] font-semibold tabular-nums"
              style={{
                background: 'var(--accent-soft)',
                color: 'var(--accent)',
              }}
            >
              {connectedAccounts}
            </span>
          )}
        </button>

        <button
          type="button"
          onClick={onOpenSettings}
          title={tr('偏好设置', 'Settings')}
          aria-label={tr('偏好设置', 'Settings')}
          className="flex h-9 w-9 items-center justify-center rounded-[10px] transition-colors hover:bg-[var(--bg-subtle)]"
          style={{ color: 'var(--text-primary)' }}
        >
          <SlidersHorizontal aria-hidden="true" className="h-[17px] w-[17px]" />
        </button>
      </div>
    </header>
  );
};
