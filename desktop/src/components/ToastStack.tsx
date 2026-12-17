import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { AnimatePresence, motion } from 'framer-motion';
import { CheckCircle2, AlertCircle, Info, AlertTriangle, X } from 'lucide-react';
import type { ToastItem } from '../types';
import { SPRING_SNAPPY } from '../lib/motion';
import { useI18n } from '../lib/i18n';
import { getTopOpenDialog, subscribeTopDialog } from '../lib/modalLayer';

interface ToastStackProps {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}

const ICONS = {
  info: Info,
  success: CheckCircle2,
  warning: AlertTriangle,
  error: AlertCircle,
};

const COLORS = {
  info: 'var(--accent)',
  success: 'var(--success)',
  warning: 'var(--warning)',
  error: 'var(--danger)',
};

const AUTO_DISMISS_MS: Record<ToastItem['tone'], number> = {
  info: 4200,
  success: 4200,
  warning: 6000,
  error: 6000,
};

type PopoverDiv = HTMLDivElement & {
  showPopover?: () => void;
  hidePopover?: () => void;
};

const ToastCard: React.FC<{
  toast: ToastItem;
  dismissLabel: string;
  onDismiss: (id: string) => void;
}> = ({ toast, dismissLabel, onDismiss }) => {
  const Icon = ICONS[toast.tone];
  const [paused, setPaused] = useState(false);
  const onDismissRef = useRef(onDismiss);
  onDismissRef.current = onDismiss;

  useEffect(() => {
    if (paused) return;
    const timer = window.setTimeout(() => {
      onDismissRef.current(toast.id);
    }, AUTO_DISMISS_MS[toast.tone]);
    return () => window.clearTimeout(timer);
  }, [paused, toast.id, toast.tone]);

  return (
    <motion.div
      layout
      initial={{ opacity: 0, y: 18, scale: 0.94 }}
      animate={{ opacity: 1, y: 0, scale: 1 }}
      exit={{ opacity: 0, y: 8, scale: 0.94 }}
      transition={SPRING_SNAPPY}
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setPaused(false);
        }
      }}
      onPointerDown={(e) => e.stopPropagation()}
      onPointerUp={(e) => e.stopPropagation()}
      onClick={(e) => e.stopPropagation()}
      className="sift-popover pointer-events-auto flex items-start gap-2.5 rounded-xl px-3.5 py-2.5"
    >
      <Icon
        aria-hidden="true"
        className="mt-0.5 h-4 w-4 shrink-0"
        style={{ color: COLORS[toast.tone] }}
      />
      <div className="min-w-0 flex-1">
        <p className="text-[0.78125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
          {toast.title}
        </p>
        {toast.detail && (
          <p className="mt-0.5 break-words text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
            {toast.detail}
          </p>
        )}
      </div>
      <button
        type="button"
        onClick={(e) => {
          e.stopPropagation();
          onDismiss(toast.id);
        }}
        aria-label={dismissLabel}
        className="rounded p-0.5 opacity-60 transition-opacity hover:opacity-100"
        style={{ color: 'var(--text-secondary)' }}
      >
        <X aria-hidden="true" className="h-3.5 w-3.5" />
      </button>
    </motion.div>
  );
};

/**
 * Top-layer Toast stack:
 * - Uses popover="manual" so notifications paint in the browser Top Layer above
 *   modal <dialog> elements and their blurred ::backdrop.
 * - Portals inside the topmost open <dialog> (when any modal is active) so the
 *   notification stays non-inert, interactive, and audible to screen readers.
 */
export const ToastStack: React.FC<ToastStackProps> = ({ toasts, onDismiss }) => {
  const { tr } = useI18n();
  const hostRef = useRef<PopoverDiv | null>(null);
  const toastsRef = useRef(toasts);
  toastsRef.current = toasts;
  const announcedIdsRef = useRef(new Set<string>());
  const [activeDialog, setActiveDialog] = useState<HTMLDialogElement | null>(() => getTopOpenDialog());

  useEffect(() => {
    setActiveDialog(getTopOpenDialog());
    return subscribeTopDialog((top) => setActiveDialog(top));
  }, []);

  // Announce newly arrived toast text via ariaNotify() where supported
  useEffect(() => {
    const doc = document as Document & { ariaNotify?: (text: string) => void };
    for (const t of toasts) {
      if (announcedIdsRef.current.has(t.id)) continue;
      announcedIdsRef.current.add(t.id);
      if (typeof doc.ariaNotify === 'function') {
        const msg = t.detail ? `${t.title}. ${t.detail}` : t.title;
        try {
          doc.ariaNotify(msg);
        } catch {
          // ignore
        }
      }
    }
    const activeIds = new Set(toasts.map((t) => t.id));
    for (const id of announcedIdsRef.current) {
      if (!activeIds.has(id)) announcedIdsRef.current.delete(id);
    }
  }, [toasts]);

  // Promote to the very top of the Top Layer whenever toasts appear or modal stack changes
  useLayoutEffect(() => {
    const el = hostRef.current;
    if (!el || typeof el.showPopover !== 'function') return;
    if (toasts.length > 0) {
      try {
        if (el.matches(':popover-open')) {
          el.hidePopover?.();
        }
        el.showPopover();
      } catch {
        // Graceful fallback to fixed z-index layer
      }
    }
  }, [toasts, activeDialog]);

  const handleExitComplete = () => {
    if (toastsRef.current.length > 0) return;
    const el = hostRef.current;
    if (!el || typeof el.hidePopover !== 'function') return;
    try {
      if (el.matches(':popover-open')) {
        el.hidePopover();
      }
    } catch {
      // ignore
    }
  };

  if (typeof document === 'undefined') return null;

  const portalTarget =
    activeDialog && activeDialog.isConnected && activeDialog.open ? activeDialog : document.body;

  return createPortal(
    <div
      ref={hostRef}
      role="region"
      aria-label={tr('通知', 'Notifications')}
      aria-live="polite"
      data-sift-toast-root="true"
      data-has-toasts={toasts.length > 0 ? 'true' : 'false'}
      {...({ popover: 'manual' } as Record<string, unknown>)}
      className="sift-toast-host"
    >
      <AnimatePresence mode="popLayout" onExitComplete={handleExitComplete}>
        {toasts.map((t) => (
          <ToastCard
            key={t.id}
            toast={t}
            dismissLabel={tr('关闭通知', 'Dismiss notification')}
            onDismiss={onDismiss}
          />
        ))}
      </AnimatePresence>
    </div>,
    portalTarget,
  );
};
