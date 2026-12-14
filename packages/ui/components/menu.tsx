import { Fragment, useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type FocusEvent, type KeyboardEvent, type ReactNode } from "react";
import { Button } from "./button";
import { Input } from "./input";
import { popoverEnterClassName } from "./motion";

type MenuItemBase = {
  id: string;
  label: string;
  description?: string;
  icon?: ReactNode;
  disabled?: boolean;
  /** Consecutive items with the same group are shown under one heading. */
  group?: string;
  /** Draws a horizontal divider before this item when it is not the first visible row. */
  separatorBefore?: boolean;
};

type MenuAction = MenuItemBase & {
  checked?: boolean;
  /** Marks one choice among several. Unlike `checked`, choosing it closes the menu. */
  selected?: boolean;
  danger?: boolean;
  onSelect: (trigger: HTMLButtonElement) => void;
};

type MenuSubmenu = MenuItemBase & { submenu: readonly MenuAction[]; value?: string };

export type MenuItem = MenuAction | MenuSubmenu;

export type MenuAnchor = { trigger: HTMLButtonElement; point?: { x: number; y: number }; menuId?: string };

const VIEWPORT_PADDING = 8;
const TRIGGER_GAP = 4;

function stripPositionUtilities(className?: string) {
  if (!className) return "";
  return className
    .split(/\s+/u)
    .filter(token => token && !/^(?:(?:max-)?[a-z]+:)?(?:start|end|left|right|top|bottom)-/u.test(token))
    .join(" ");
}

export function Menu({ label, icon, header, items, align, triggerClassName, panelClassName, className, initialFocus, disabled, loading, description, search, anchor, onDismiss }: {
  label: string;
  icon?: ReactNode;
  /** Static content above the items; not part of keyboard navigation. */
  header?: ReactNode;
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
  anchor?: MenuAnchor;
  onDismiss?: (restoreFocus: boolean) => void;
}) {
  const generatedId = useId();
  const id = anchor?.menuId ?? generatedId;
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const submenuPanel = useRef<HTMLDivElement>(null);
  const submenuTrigger = useRef<HTMLButtonElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const lastPointer = useRef<{ x: number; y: number } | null>(null);
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState<"first" | "last" | null>(initialFocus ?? (anchor ? "first" : null));
  const [submenuState, setSubmenuState] = useState<{ id: string; focus: boolean }>();
  const [position, setPosition] = useState<{ top: number; left: number; above: boolean }>({ top: VIEWPORT_PADDING, left: VIEWPORT_PADDING, above: false });
  const [submenuPosition, setSubmenuPosition] = useState<{ top: number; left: number; flippedLeft: boolean }>({ top: VIEWPORT_PADDING, left: VIEWPORT_PADDING, flippedLeft: false });
  const resolvedAlign = align ?? (panelClassName && /(?:^|\s)end-0(?:\s|$)/u.test(panelClassName) ? "end" : "start");
  const enabled = (container: HTMLDivElement | null) => Array.from(container?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
  const needle = query.trim().toLocaleLowerCase();
  const visibleItems = needle ? items.filter(item => [item.label, item.description, item.group].some(value => value?.toLocaleLowerCase().includes(needle))) : items;
  const submenu = visibleItems.find(item => item.id === submenuState?.id);

  const updatePosition = useCallback(() => {
    const button = anchor?.trigger ?? trigger.current;
    const menu = panel.current;
    if (!button || !menu) return;
    const rect = button.getBoundingClientRect();
    const menuRect = menu.getBoundingClientRect();
    const viewportWidth = window.innerWidth || 1024;
    const viewportHeight = window.innerHeight || 768;
    const menuWidth = menuRect.width || 224;
    const menuHeight = menuRect.height || 200;

    const clamp = (offset: number, size: number, viewport: number) =>
      Math.min(Math.max(VIEWPORT_PADDING, offset), Math.max(VIEWPORT_PADDING, viewport - size - VIEWPORT_PADDING));
    const left = clamp(anchor?.point?.x ?? (resolvedAlign === "end" ? rect.right - menuWidth : rect.left), menuWidth, viewportWidth);
    const below = anchor?.point?.y ?? rect.bottom + TRIGGER_GAP;
    const above = (anchor?.point?.y ?? rect.top) - TRIGGER_GAP - menuHeight;
    const isAbove = below + menuHeight > viewportHeight - VIEWPORT_PADDING && above >= VIEWPORT_PADDING;
    const top = isAbove ? above : clamp(below, menuHeight, viewportHeight);
    setPosition({ top, left, above: isAbove });

    const child = submenuPanel.current;
    const item = submenuTrigger.current;
    if (child && item) {
      const itemRect = item.getBoundingClientRect();
      const { width, height } = child.getBoundingClientRect();
      const right = left + menuWidth + TRIGGER_GAP;
      const leftOfMenu = left - width - TRIGGER_GAP;
      const flippedLeft = right + width > viewportWidth - VIEWPORT_PADDING;
      setSubmenuPosition({
        top: clamp(top + itemRect.top - menuRect.top, height, viewportHeight),
        left: clamp(flippedLeft ? leftOfMenu : right, width, viewportWidth),
        flippedLeft,
      });
    }
  }, [anchor, resolvedAlign]);

  useLayoutEffect(() => {
    if (!open) return;
    const buttons = enabled(panel.current);
    (searchInput.current ?? (open === "first" ? buttons[0] : buttons.at(-1)))?.focus();
  }, [open]);

  useLayoutEffect(() => {
    if (open) updatePosition();
  }, [open, submenuState?.id, updatePosition, visibleItems.length]);

  useLayoutEffect(() => {
    if (submenuState?.focus) enabled(submenuPanel.current)[0]?.focus();
  }, [submenuState]);

  const close = useCallback((restoreFocus: boolean, selected = false) => {
    setOpen(null);
    setQuery("");
    setSubmenuState(undefined);
    lastPointer.current = null;
    if (restoreFocus) (anchor?.trigger ?? trigger.current)?.focus();
    if (!selected || anchor) onDismiss?.(restoreFocus);
  }, [anchor, onDismiss]);

  useEffect(() => {
    if (!open) return;
    const doc = root.current?.ownerDocument;
    function closeOutside(event: PointerEvent) {
      if (
        event.target instanceof Node &&
        !root.current?.contains(event.target) &&
        !anchor?.trigger.contains(event.target)
      ) {
        close(false);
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
  }, [open, updatePosition, anchor, close]);

  function handleBlur(event: FocusEvent) {
    const next = event.relatedTarget;
    if (next instanceof Node && (root.current?.contains(next) || next === anchor?.trigger)) return;
    if (next && open) close(false);
  }

  function navigate(event: KeyboardEvent, inSubmenu = false) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (inSubmenu && (event.key === "Escape" || event.key === "ArrowLeft")) {
      event.preventDefault();
      event.stopPropagation();
      setSubmenuState(undefined);
      submenuTrigger.current?.focus();
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      close(true);
      return;
    }
    const buttons = enabled(inSubmenu ? submenuPanel.current : panel.current);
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
  const panelStyle = `fixed z-50 grid max-h-[min(34rem,calc(100dvh-1rem))] gap-px overflow-auto rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${popoverEnterClassName({ above: position.above })}`;

  const rows = (entries: readonly MenuItem[], isSubmenu = false) => entries.map((item, index) => {
    const branch = "submenu" in item ? item : undefined;
    const action = "onSelect" in item ? item : undefined;
    const activeBranch = branch && submenuState?.id === branch.id;
    const checked = action?.checked ?? action?.selected;
    function openSubmenu(button: HTMLButtonElement, focus: boolean) {
      submenuTrigger.current = button;
      setSubmenuState({ id: item.id, focus });
    }
    return <Fragment key={item.id}>
      {item.separatorBefore && index > 0 && <div role="separator" className="my-1 border-t border-divider" />}
      {item.group !== undefined && item.group !== entries[index - 1]?.group &&
        <div role="presentation" className="px-2.5 pt-1.5 pb-0.5 text-caption font-medium text-muted">{item.group}</div>}
      <button type="button" tabIndex={-1}
        data-menu-item-id={item.id}
        role={action?.checked !== undefined ? "menuitemcheckbox" : action?.selected !== undefined ? "menuitemradio" : "menuitem"}
        aria-checked={checked}
        aria-label={branch ? item.label : undefined}
        aria-description={branch?.value}
        aria-haspopup={branch ? "menu" : undefined}
        aria-expanded={branch ? activeBranch : undefined}
        aria-controls={activeBranch ? `${id}-submenu` : undefined}
        disabled={item.disabled} className={`flex w-full cursor-pointer gap-1.5 rounded-control px-2.5 py-1.5 text-left text-control leading-5 transition-colors duration-(--duration-micro) focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 ${item.description ? "items-start" : "items-center whitespace-normal"} ${action?.danger ? "text-danger-ink hover:bg-danger-surface focus-visible:bg-danger-surface enabled:active:bg-danger-ink/15" : "text-ink hover:bg-surface-subtle focus-visible:bg-surface-subtle aria-expanded:bg-surface-subtle enabled:active:bg-border-strong/35"}`}
        onPointerMove={event => {
          if (event.pointerType !== "mouse" || isSubmenu) return;
          const prev = lastPointer.current;
          if (prev && prev.x === event.clientX && prev.y === event.clientY) return;
          lastPointer.current = { x: event.clientX, y: event.clientY };
          if (branch && !item.disabled) {
            if (submenuState?.id !== item.id) openSubmenu(event.currentTarget, false);
          } else if (submenuState) {
            setSubmenuState(undefined);
          }
        }}
        onKeyDown={branch ? event => {
          if (event.key === "ArrowRight" && !event.nativeEvent.isComposing) {
            event.preventDefault();
            openSubmenu(event.currentTarget, true);
          }
        } : undefined}
        onClick={event => {
          if (branch) {
            openSubmenu(event.currentTarget, true);
            return;
          }
          const button = anchor?.trigger ?? trigger.current;
          if (action?.checked === undefined) close(true, true);
          if (button) action?.onSelect(button);
        }}>
        {checked !== undefined &&
          <span aria-hidden="true" className="inline-block w-4 shrink-0">{checked ? "✓" : ""}</span>}
        {item.icon && (
          <span
            aria-hidden="true"
            className={`inline-flex size-4 shrink-0 items-center justify-center [&_svg]:size-3.5 ${action?.danger ? "text-danger-ink" : "text-muted"}`}
          >
            {item.icon}
          </span>
        )}
        {item.description ? (
          <span className="grid min-w-0 flex-1">
            <span className="truncate">{item.label}</span>{" "}
            <span className="truncate text-caption text-muted">{item.description}</span>
          </span>
        ) : <span className="shrink-0">{item.label}</span>}
        {branch && <span aria-hidden="true" className="ms-auto flex min-w-0 items-center gap-1 text-muted">
          {branch.value && <span className="truncate text-caption">{branch.value}</span>}
          <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" className="size-3 shrink-0"><path d="m6 4 4 4-4 4" /></svg>
        </span>}
      </button>
    </Fragment>;
  });

  return <div ref={root} className={`${anchor ? "contents" : "relative"} ${className ?? ""}`} onBlur={handleBlur}>
    {!anchor && <Button variant="ghost" ref={trigger} disabled={disabled} loading={loading} aria-label={label} aria-description={description}
      aria-haspopup="menu" aria-expanded={expanded} aria-controls={expanded ? id : undefined}
      className={triggerClassName} onClick={() => {
        if (open) close(true);
        else setOpen("first");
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
    </Button>}
    {expanded && (
      <div
        ref={panel}
        id={search ? undefined : id}
        role={search ? undefined : "menu"}
        aria-label={search ? undefined : label}
        onKeyDown={event => navigate(event)}
        onContextMenu={event => event.preventDefault()}
        style={{
          top: `${position.top}px`,
          left: `${position.left}px`,
          transformOrigin: `${position.above ? "bottom" : "top"} ${resolvedAlign === "end" ? "right" : "left"}`,
        }}
        className={`${panelStyle} ${sanitizedPanelClass || "w-48"}`}
      >
        {search ? <>
          <div className="sticky top-0 bg-surface p-1">
            <Input ref={searchInput} type="search" autoComplete="off" aria-label={search.label} aria-controls={id} placeholder={search.label}
              value={query} onChange={event => setQuery(event.target.value)} />
          </div>
          <div id={id} role="menu" aria-label={label} className="grid gap-px">{rows(visibleItems)}</div>
          {visibleItems.length === 0 && <p role="status" className="px-3 py-2 text-caption text-muted">{search.empty}</p>}
        </> : <>
          {header && <div role="presentation" className="px-2.5 py-2">{header}</div>}
          {header && <div role="separator" className="my-1 border-t border-divider" />}
          {rows(visibleItems)}
        </>}
      </div>
    )}
    {expanded && submenu && "submenu" in submenu && (
      <div ref={submenuPanel} id={`${id}-submenu`} role="menu" aria-label={submenu.label}
        onKeyDown={event => navigate(event, true)} onContextMenu={event => event.preventDefault()}
        style={{
          top: submenuPosition.top,
          left: submenuPosition.left,
          transformOrigin: `top ${submenuPosition.flippedLeft ? "right" : "left"}`,
        }}
        className={`${panelStyle} w-56 max-w-[calc(100vw-1rem)]`}>
        {rows(submenu.submenu, true)}
      </div>
    )}
  </div>;
}
