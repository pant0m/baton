import { useEffect, useRef, useState, type FocusEvent, type KeyboardEvent } from "react";

/** Opens after a short hover or focus, closes shortly after both leave, and closes at once on Escape. */
export function useHoverDisclosure({ openDelayMs = 220, closeDelayMs = 140 }: { openDelayMs?: number; closeDelayMs?: number } = {}) {
  const [open, setOpen] = useState(false);
  const openTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const closeTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  function clear() {
    if (openTimer.current !== null) clearTimeout(openTimer.current);
    if (closeTimer.current !== null) clearTimeout(closeTimer.current);
    openTimer.current = closeTimer.current = null;
  }
  useEffect(() => clear, []);

  function scheduleOpen() {
    if (closeTimer.current !== null) {
      clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
    if (open || openTimer.current !== null) return;
    openTimer.current = setTimeout(() => {
      openTimer.current = null;
      setOpen(true);
    }, openDelayMs);
  }
  function scheduleClose() {
    clear();
    closeTimer.current = setTimeout(() => {
      closeTimer.current = null;
      setOpen(false);
    }, closeDelayMs);
  }

  return {
    open,
    handlers: {
      onMouseEnter: scheduleOpen,
      onMouseLeave: scheduleClose,
      onFocus: scheduleOpen,
      onBlur: (event: FocusEvent) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) scheduleClose();
      },
      onKeyDown: (event: KeyboardEvent) => {
        if (event.key !== "Escape" || !open) return;
        event.stopPropagation();
        clear();
        setOpen(false);
      },
    },
  };
}
