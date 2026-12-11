import React from 'react';
import { AnimatePresence, motion } from 'framer-motion';
import { CheckCircle2, AlertCircle, Info, AlertTriangle, X } from 'lucide-react';
import type { ToastItem } from '../types';
import { SPRING_SNAPPY } from '../lib/motion';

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

export const ToastStack: React.FC<ToastStackProps> = ({ toasts, onDismiss }) => {
  return (
    <div
      aria-live="polite"
      className="pointer-events-none fixed right-5 bottom-5 z-50 flex w-[min(340px,90vw)] flex-col gap-2"
    >
      <AnimatePresence mode="popLayout">
        {toasts.map((t) => {
          const Icon = ICONS[t.tone];
          return (
            <motion.div
              key={t.id}
              layout
              initial={{ opacity: 0, y: 18, scale: 0.94 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, y: 8, scale: 0.94 }}
              transition={SPRING_SNAPPY}
              className="sift-popover pointer-events-auto flex items-start gap-2.5 rounded-xl px-3.5 py-2.5"
            >
              <Icon
                className="mt-0.5 h-4 w-4 shrink-0"
                style={{ color: COLORS[t.tone] }}
              />
              <div className="min-w-0 flex-1">
                <p className="text-[0.78125rem] font-medium" style={{ color: 'var(--text-primary)' }}>
                  {t.title}
                </p>
                {t.detail && (
                  <p className="mt-0.5 break-words text-[0.71875rem]" style={{ color: 'var(--text-secondary)' }}>
                    {t.detail}
                  </p>
                )}
              </div>
              <button
                type="button"
                onClick={() => onDismiss(t.id)}
                aria-label="关闭通知"
                className="rounded p-0.5 opacity-60 transition-opacity hover:opacity-100"
                style={{ color: 'var(--text-secondary)' }}
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </motion.div>
          );
        })}
      </AnimatePresence>
    </div>
  );
};
