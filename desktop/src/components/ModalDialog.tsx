import React, { useEffect, useId, useRef } from 'react';
import { X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { registerOpenDialog, unregisterOpenDialog } from '../lib/modalLayer';

interface ModalDialogProps {
  open: boolean;
  onClose: () => void;
  dismissDisabled?: boolean;
  title: string;
  subtitle?: string;
  widthClass?: string;
  footer?: React.ReactNode;
  children: React.ReactNode;
}

/**
 * Native <dialog> modal following Modern Web Guidance:
 * - showModal() top-layer rendering with Escape support
 * - Light dismiss + pointerdown/up outside-dismiss fallback for WKWebView/Safari
 * - overscroll-behavior: contain on :modal and ::backdrop
 * - no redundant role="dialog" or aria-modal="true"
 */
export const ModalDialog: React.FC<ModalDialogProps> = ({
  open,
  onClose,
  dismissDisabled = false,
  title,
  subtitle,
  widthClass = 'w-[min(92vw,620px)]',
  footer,
  children,
}) => {
  const { tr } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const pointerDownOutside = useRef(false);

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;

    if (open) {
      if (!dialog.open) {
        dialog.returnValue = '';
        dialog.showModal();
      }
      registerOpenDialog(dialog);
    } else if (dialog.open) {
      unregisterOpenDialog(dialog);
      dialog.close();
    }
    return () => {
      unregisterOpenDialog(dialog);
      if (dialog.open) dialog.close();
    };
  }, [open]);

  const handleClose = () => {
    if (ref.current) unregisterOpenDialog(ref.current);
    if (!ref.current?.open) onClose();
  };

  const handlePointerDown = (e: React.PointerEvent<HTMLDialogElement>) => {
    const dialog = ref.current;
    if (!dialog) return;
    if ((e.target as HTMLElement | null)?.closest?.('[data-sift-toast-root]')) {
      pointerDownOutside.current = false;
      return;
    }
    const r = dialog.getBoundingClientRect();
    pointerDownOutside.current =
      e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
  };

  const handlePointerUp = (e: React.PointerEvent<HTMLDialogElement>) => {
    const dialog = ref.current;
    if ((e.target as HTMLElement | null)?.closest?.('[data-sift-toast-root]')) {
      pointerDownOutside.current = false;
      return;
    }
    if (pointerDownOutside.current && dialog) {
      const r = dialog.getBoundingClientRect();
      const outside =
        e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
      if (outside && !dismissDisabled) dialog.close('dismiss');
    }
    pointerDownOutside.current = false;
  };

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      closedby={dismissDisabled ? 'none' : 'any'}
      onClose={handleClose}
      onCancel={(event) => { if (dismissDisabled) event.preventDefault(); }}
      onPointerDown={handlePointerDown}
      onPointerUp={handlePointerUp}
      className={`sift-dialog ${widthClass}`}
    >
      <div className="flex max-h-[min(86vh,680px)] flex-col">
        {/* Header */}
        <header
          className="flex items-center justify-between gap-4 px-5 py-4"
          style={{ borderBottom: '1px solid var(--border-subtle)' }}
        >
          <div className="min-w-0">
            <h1
              id={titleId}
              className="truncate text-[0.9375rem] font-semibold tracking-tight"
              style={{ color: 'var(--text-primary)' }}
            >
              {title}
            </h1>
            {subtitle && (
              <p className="mt-0.5 truncate text-[0.75rem]" style={{ color: 'var(--text-muted)' }}>
                {subtitle}
              </p>
            )}
          </div>
          <button
            type="button"
            onClick={() => ref.current?.close('close')}
            disabled={dismissDisabled}
            aria-label={tr('关闭窗口', 'Close dialog')}
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg transition-colors hover:bg-[var(--bg-subtle-hover)]"
            style={{ color: 'var(--text-secondary)' }}
          >
            <X className="h-4 w-4" />
          </button>
        </header>

        {/* Body */}
        <div className="sift-scroll flex-1 px-5 py-4">{children}</div>

        {/* Optional Footer */}
        {footer && (
          <footer
            className="flex items-center justify-between gap-3 px-5 py-3.5"
            style={{
              borderTop: '1px solid var(--border-subtle)',
              background: 'var(--bg-subtle)',
            }}
          >
            {footer}
          </footer>
        )}
      </div>
    </dialog>
  );
};
