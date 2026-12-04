import { Fragment, useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type FocusEvent, type KeyboardEvent, type ReactNode } from "react";
import { Button } from "./button";
import { Input } from "./input";

export type MenuItem = {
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

export function Menu({ label, icon, items, align, triggerClassName, panelClassName, className, initialFocus, disabled, loading, description, search, onDismiss }: {
  label: string;
  icon?: ReactNode;
  items: readonly MenuItem[];
  align?: "start" | "end";
  triggerClassName?: string;
  panelClassName?: string;
  className?: string;
  initialFocus?: "first" | "last";
  disabled?: boolean;
  loading?: boolean;
  description?: string;
  search?: { label: string; empty: string };
  onDismiss?: (restoreFocus: boolean) => void;
}) {
  const id = useId();
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState<"first" | "last" | null>(initialFocus ?? null);
  const [position, setPosition] = useState<{ top: number; left: number }>({ top: VIEWPORT_PADDING, left: VIEWPORT_PADDING });
  const resolvedAlign = align ?? (panelClassName && /(?:^|\s)end-0(?:\s|$)/u.test(panelClassName) ? "end" : "start");
  const enabled = () => Array.from(panel.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
  const needle = query.trim().toLocaleLowerCase();
  const visibleItems = needle ? items.filter(item => [item.label, item.description, item.group].some(value => value?.toLocaleLowerCase().includes(needle))) : items;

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
    (searchInput.current ?? (open === "first" ? buttons[0] : buttons.at(-1)))?.focus();
  }, [open, updatePosition]);

  useLayoutEffect(() => {
    if (open && search) updatePosition();
  }, [open, search, updatePosition, visibleItems.length]);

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
        setQuery("");
        onDismiss?.(false);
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
  }, [open, updatePosition, onDismiss]);

  function handleBlur(event: FocusEvent) {
    const next = event.relatedTarget;
    if (next instanceof Node && (root.current?.contains(next) || panel.current?.contains(next))) return;
    if (next && open) {
      setOpen(null);
      setQuery("");
      onDismiss?.(false);
    }
  }

  function navigate(event: KeyboardEvent) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setOpen(null);
      setQuery("");
      trigger.current?.focus();
      onDismiss?.(true);
      return;
    }
    const buttons = enabled();
    if (event.target === searchInput.current) {
      if (!["ArrowDown", "ArrowUp", "Enter"].includes(event.key)) return;
      event.preventDefault();
      if (event.key === "Enter") buttons[0]?.click();
      else (event.key === "ArrowUp" ? buttons.at(-1) : buttons[0])?.focus();
      return;
    }
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key) || !buttons.length) return;
    event.preventDefault();
    const index = buttons.indexOf(event.target as HTMLButtonElement);
    const next = event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1 :
      index < 0 ? (event.key === "ArrowDown" ? 0 : buttons.length - 1) :
      (index + (event.key === "ArrowDown" ? 1 : -1) + buttons.length) % buttons.length;
    buttons[next]?.focus();
  }

  const sanitizedPanelClass = stripPositionUtilities(panelClassName);
  const expanded = !!open && !disabled && !loading;

  const rows = expanded && visibleItems.map((item, index) => <Fragment key={item.id}>
    {item.group !== undefined && item.group !== visibleItems[index - 1]?.group &&
      <div role="presentation" className="px-2.5 pt-1.5 pb-0.5 text-caption font-medium text-muted">{item.group}</div>}
    <button type="button" tabIndex={-1}
      role={item.checked !== undefined ? "menuitemcheckbox" : item.selected !== undefined ? "menuitemradio" : "menuitem"}
      aria-checked={item.checked ?? item.selected}
      disabled={item.disabled} className={`flex w-full cursor-pointer gap-1.5 rounded-control px-2.5 py-1.5 text-left text-control leading-5 text-ink transition-colors hover:bg-surface-subtle focus-visible:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 ${item.description ? "items-start" : "items-center whitespace-normal"}`} onClick={() => {
        const button = trigger.current;
        if (item.checked === undefined) {
          setOpen(null);
          setQuery("");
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
    </button>
  </Fragment>);

  return <div ref={root} className={`relative ${className ?? ""}`} onBlur={handleBlur}>
    <Button variant="ghost" ref={trigger} disabled={disabled} loading={loading} aria-label={label} aria-description={description}
      aria-haspopup="menu" aria-expanded={expanded} aria-controls={expanded ? id : undefined}
      className={triggerClassName} onClick={() => {
        setQuery("");
        setOpen(open ? null : "first");
        if (open) onDismiss?.(true);
      }}
      onKeyDown={event => {
        if (open) {
          navigate(event);
        } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
          event.preventDefault();
          setOpen(event.key === "ArrowDown" ? "first" : "last");
        }
      }}>
      {icon === undefined ? label : <span aria-hidden="true" className="min-w-0">{icon}</span>}
    </Button>
    {expanded && (
      <div
        ref={panel}
        id={search ? undefined : id}
        role={search ? undefined : "menu"}
        aria-label={search ? undefined : label}
        onKeyDown={navigate}
        style={{ top: `${position.top}px`, left: `${position.left}px` }}
        className={`fixed z-50 grid max-h-[min(24rem,calc(100dvh-1rem))] gap-px overflow-auto rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${sanitizedPanelClass || "w-48"}`}
      >
        {search ? <>
          <div className="sticky top-0 bg-surface p-1">
            <Input ref={searchInput} type="search" autoComplete="off" aria-label={search.label} aria-controls={id} placeholder={search.label}
              value={query} onChange={event => setQuery(event.target.value)} />
          </div>
          <div id={id} role="menu" aria-label={label} className="grid gap-px">{rows}</div>
          {visibleItems.length === 0 && <p role="status" className="px-3 py-2 text-caption text-muted">{search.empty}</p>}
        </> : rows}
      </div>
    )}
  </div>;
}
