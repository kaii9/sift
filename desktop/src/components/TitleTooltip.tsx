import React, { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';

type TitleTag = 'h3' | 'p' | 'span';

interface TitleTooltipProps {
  text: string;
  as?: TitleTag;
  className?: string;
  style?: React.CSSProperties;
}

const OPEN_DELAY_MS = 140;
const CLOSE_DELAY_MS = 120;
const EDGE_MARGIN = 12;

export const TitleTooltip: React.FC<TitleTooltipProps> = ({
  text,
  as = 'p',
  className = '',
  style,
}) => {
  const tipId = useId();
  const triggerRef = useRef<HTMLElement | null>(null);
  const tipRef = useRef<HTMLDivElement | null>(null);
  const openTimerRef = useRef<number | null>(null);
  const closeTimerRef = useRef<number | null>(null);
  const anchorPointRef = useRef<{ x: number; y: number }>({ x: 0, y: 0 });

  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<{ left: number; top: number; ready: boolean }>({
    left: -9999,
    top: -9999,
    ready: false,
  });

  const clearTimers = useCallback(() => {
    if (openTimerRef.current !== null) {
      window.clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const scheduleOpen = useCallback(
    (x: number, y: number) => {
      if (!text || !text.trim()) return;
      anchorPointRef.current = { x, y };
      if (closeTimerRef.current !== null) {
        window.clearTimeout(closeTimerRef.current);
        closeTimerRef.current = null;
      }
      if (open) return;
      if (openTimerRef.current !== null) {
        window.clearTimeout(openTimerRef.current);
      }
      openTimerRef.current = window.setTimeout(() => {
        openTimerRef.current = null;
        setCoords({ left: -9999, top: -9999, ready: false });
        setOpen(true);
      }, OPEN_DELAY_MS);
    },
    [open, text],
  );

  const scheduleClose = useCallback(() => {
    if (openTimerRef.current !== null) {
      window.clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
    }
    closeTimerRef.current = window.setTimeout(() => {
      closeTimerRef.current = null;
      setOpen(false);
    }, CLOSE_DELAY_MS);
  }, []);

  const closeNow = useCallback(() => {
    clearTimers();
    setOpen(false);
  }, [clearTimers]);

  useEffect(() => clearTimers, [clearTimers]);

  // Dismissible with Escape (WCAG 1.4.13) and on scroll/resize
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') closeNow();
    };
    const onScrollOrResize = () => closeNow();
    window.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('scroll', onScrollOrResize, true);
    window.addEventListener('resize', onScrollOrResize);
    return () => {
      window.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('scroll', onScrollOrResize, true);
      window.removeEventListener('resize', onScrollOrResize);
    };
  }, [open, closeNow]);

  // Promote to Top Layer via Popover API when supported, and clamp near pointer coordinates
  useLayoutEffect(() => {
    if (!open) return;
    const el = tipRef.current;
    if (!el) return;

    const popEl = el as HTMLElement & { showPopover?: () => void; hidePopover?: () => void };
    try {
      if (typeof popEl.showPopover === 'function' && !el.matches(':popover-open')) {
        popEl.showPopover();
      }
    } catch {
      // Fallback to high z-index fixed layer
    }

    const rect = el.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const { x, y } = anchorPointRef.current;

    let left = x + 12;
    if (left + rect.width + EDGE_MARGIN > vw) {
      left = Math.max(EDGE_MARGIN, vw - rect.width - EDGE_MARGIN);
    }
    left = Math.max(EDGE_MARGIN, left);

    let top = y + 18;
    if (top + rect.height + EDGE_MARGIN > vh) {
      const above = y - rect.height - 14;
      top = above >= EDGE_MARGIN ? above : Math.max(EDGE_MARGIN, vh - rect.height - EDGE_MARGIN);
    }

    setCoords({ left, top, ready: true });

    return () => {
      try {
        if (typeof popEl.hidePopover === 'function' && el.matches(':popover-open')) {
          popEl.hidePopover();
        }
      } catch {
        // ignore already closed
      }
    };
  }, [open, text]);

  const handleMouseEnter = (e: React.MouseEvent<HTMLElement>) => {
    scheduleOpen(e.clientX, e.clientY);
  };

  const handleMouseMove = (e: React.MouseEvent<HTMLElement>) => {
    if (!open) {
      anchorPointRef.current = { x: e.clientX, y: e.clientY };
    }
  };

  const handleFocus = () => {
    const r = triggerRef.current?.getBoundingClientRect();
    if (r) scheduleOpen(r.left + Math.min(r.width * 0.35, 160), r.bottom);
  };

  const setRef = (node: HTMLElement | null) => {
    triggerRef.current = node;
  };

  const commonProps = {
    ref: setRef as never,
    className,
    style,
    'aria-describedby': open ? tipId : undefined,
    onMouseEnter: handleMouseEnter,
    onMouseMove: handleMouseMove,
    onMouseLeave: scheduleClose,
    onFocus: handleFocus,
    onBlur: closeNow,
  };

  const triggerEl =
    as === 'h3' ? (
      <h3 {...commonProps}>{text}</h3>
    ) : as === 'span' ? (
      <span {...commonProps}>{text}</span>
    ) : (
      <p {...commonProps}>{text}</p>
    );

  return (
    <>
      {triggerEl}
      {open &&
        createPortal(
          <div
            ref={tipRef}
            id={tipId}
            role="tooltip"
            {...({ popover: 'manual' } as Record<string, string>)}
            onMouseEnter={clearTimers}
            onMouseLeave={scheduleClose}
            className={`sift-title-popover selectable ${coords.ready ? 'is-ready' : ''}`}
            style={{
              left: `${coords.left}px`,
              top: `${coords.top}px`,
            }}
          >
            {text}
          </div>,
          document.body,
        )}
    </>
  );
};
