import { Fragment, useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type FocusEvent, type KeyboardEvent, type ReactNode } from "react";
import { Button } from "./button";

type MenuItem = {
  id: string;
  label: string;
  description?: string;
  disabled?: boolean;
  checked?: boolean;
  /** Marks one choice among several. Unlike `checked`, choosing it closes the menu. */
  selected?: boolean;
  /** Consecutive items with the same group are shown under one heading. */
  group?: string;
  onSelect: (trigger: HTMLButtonElement) => void;
};

const VIEWPORT_PADDING = 8;
const TRIGGER_GAP = 4;

function stripPositionUtilities(className?: string) {
  if (!className) return "";
  return className
    .split(/\s+/u)
    .filter(token => token && !/^(?:(?:max-)?[a-z]+:)?(?:start|end|left|right|top|bottom)-/u.test(token))
    .join(" ");
}

export function Menu({ label, icon, items, align, triggerClassName, panelClassName, className, initialFocus, disabled }: {
  label: string;
  icon?: ReactNode;
  items: readonly MenuItem[];
  align?: "start" | "end";
  triggerClassName?: string;
  panelClassName?: string;
  className?: string;
  initialFocus?: "first" | "last";
  disabled?: boolean;
}) {
  const id = useId();
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState<"first" | "last" | null>(initialFocus ?? null);
  const [position, setPosition] = useState<{ top: number; left: number }>({ top: VIEWPORT_PADDING, left: VIEWPORT_PADDING });
  const resolvedAlign = align ?? (panelClassName && /(?:^|\s)end-0(?:\s|$)/u.test(panelClassName) ? "end" : "start");
  const enabled = () => Array.from(panel.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);

  const updatePosition = useCallback(() => {
    const button = trigger.current;
    const menu = panel.current;
    if (!button || !menu) return;
    const rect = button.getBoundingClientRect();
    const menuRect = menu.getBoundingClientRect();
    const viewportWidth = window.innerWidth || 1024;
    const viewportHeight = window.innerHeight || 768;
    const menuWidth = menuRect.width || 224;
    const menuHeight = menuRect.height || 200;

    let left = resolvedAlign === "end" ? rect.right - menuWidth : rect.left;
    left = Math.min(Math.max(VIEWPORT_PADDING, left), Math.max(VIEWPORT_PADDING, viewportWidth - menuWidth - VIEWPORT_PADDING));

    let top = rect.bottom + TRIGGER_GAP;
    if (top + menuHeight > viewportHeight - VIEWPORT_PADDING && rect.top - TRIGGER_GAP - menuHeight >= VIEWPORT_PADDING) {
      top = rect.top - TRIGGER_GAP - menuHeight;
    } else {
      top = Math.min(Math.max(VIEWPORT_PADDING, top), Math.max(VIEWPORT_PADDING, viewportHeight - menuHeight - VIEWPORT_PADDING));
    }
    setPosition({ top, left });
  }, [resolvedAlign]);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    const buttons = enabled();
    (open === "first" ? buttons[0] : buttons.at(-1))?.focus();
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const doc = root.current?.ownerDocument;
    function closeOutside(event: PointerEvent) {
      if (
        event.target instanceof Node &&
        !root.current?.contains(event.target) &&
        !panel.current?.contains(event.target)
      ) {
        setOpen(null);
      }
    }
    doc?.addEventListener("pointerdown", closeOutside);
    window.addEventListener("resize", updatePosition);
    window.addEventListener("scroll", updatePosition, true);
    return () => {
      doc?.removeEventListener("pointerdown", closeOutside);
      window.removeEventListener("resize", updatePosition);
      window.removeEventListener("scroll", updatePosition, true);
    };
  }, [open, updatePosition]);

  function handleBlur(event: FocusEvent) {
    const next = event.relatedTarget;
    if (next instanceof Node && (root.current?.contains(next) || panel.current?.contains(next))) return;
    if (next) setOpen(null);
  }

  function navigate(event: KeyboardEvent) {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setOpen(null);
      trigger.current?.focus();
      return;
    }
    const buttons = enabled();
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key) || !buttons.length) return;
    event.preventDefault();
    const index = buttons.indexOf(event.target as HTMLButtonElement);
    const next = event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1 :
      index < 0 ? (event.key === "ArrowDown" ? 0 : buttons.length - 1) :
      (index + (event.key === "ArrowDown" ? 1 : -1) + buttons.length) % buttons.length;
    buttons[next]?.focus();
  }

  const sanitizedPanelClass = stripPositionUtilities(panelClassName);

  return <div ref={root} className={`relative ${className ?? ""}`} onBlur={handleBlur}>
    <Button variant="ghost" ref={trigger} disabled={disabled} aria-label={label} aria-haspopup="menu" aria-expanded={!!open && !disabled} aria-controls={open && !disabled ? id : undefined}
      className={triggerClassName} onClick={() => setOpen(open ? null : "first")}
      onKeyDown={event => {
        if (open) {
          navigate(event);
        } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
          event.preventDefault();
          setOpen(event.key === "ArrowDown" ? "first" : "last");
        }
      }}>
      {icon === undefined ? label : <span aria-hidden="true">{icon}</span>}
    </Button>
    {open && !disabled && (
      <div
        ref={panel}
        id={id}
        role="menu"
        aria-label={label}
        onKeyDown={navigate}
        onBlur={handleBlur}
        style={{ top: `${position.top}px`, left: `${position.left}px` }}
        className={`fixed z-50 grid max-h-[min(24rem,calc(100dvh-1rem))] gap-px overflow-auto rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${sanitizedPanelClass || "w-48"}`}
      >
        {items.map((item, index) => <Fragment key={item.id}>
          {item.group !== undefined && item.group !== items[index - 1]?.group &&
            <div role="presentation" className="px-2.5 pt-1.5 pb-0.5 text-caption font-medium text-muted">{item.group}</div>}
          <button type="button" tabIndex={-1}
          role={item.checked !== undefined ? "menuitemcheckbox" : item.selected !== undefined ? "menuitemradio" : "menuitem"}
          aria-checked={item.checked ?? item.selected}
          disabled={item.disabled} className={`flex w-full cursor-pointer gap-1.5 rounded-control px-2.5 py-1.5 text-left text-control leading-5 text-ink transition-colors hover:bg-surface-subtle focus-visible:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 ${item.description ? "items-start" : "items-center whitespace-normal"}`} onClick={() => {
            const button = trigger.current;
            if (item.checked === undefined) {
              setOpen(null);
              button?.focus();
            }
            if (button) item.onSelect(button);
          }}>
          {(item.checked ?? item.selected) !== undefined &&
            <span aria-hidden="true" className="inline-block w-4 shrink-0">{(item.checked ?? item.selected) ? "✓" : ""}</span>}
          {item.description ? (
            <span className="grid min-w-0 flex-1">
              <span className="truncate">{item.label}</span>{" "}
              <span className="truncate text-caption text-muted">{item.description}</span>
            </span>
          ) : item.label}
        </button></Fragment>)}
      </div>
    )}
  </div>;
}
