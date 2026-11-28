import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Button } from "./button";

type MenuItem = {
  id: string;
  label: string;
  disabled?: boolean;
  checked?: boolean;
  /** Marks one choice among several. Unlike `checked`, choosing it closes the menu. */
  selected?: boolean;
  /** Consecutive items with the same group are shown under one heading. */
  group?: string;
  onSelect: (trigger: HTMLButtonElement) => void;
};

export function Menu({ label, icon, items, triggerClassName, panelClassName, className }: {
  label: string;
  icon?: ReactNode;
  items: readonly MenuItem[];
  triggerClassName?: string;
  panelClassName?: string;
  className?: string;
}) {
  const id = useId();
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState<"first" | "last" | null>(null);
  const enabled = () => Array.from(panel.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);

  useLayoutEffect(() => {
    if (!open) return;
    const buttons = enabled();
    (open === "first" ? buttons[0] : buttons.at(-1))?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const document = root.current?.ownerDocument;
    function closeOutside(event: PointerEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(null);
    }
    document?.addEventListener("pointerdown", closeOutside);
    return () => document?.removeEventListener("pointerdown", closeOutside);
  }, [open]);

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

  return <div ref={root} className={`relative ${className ?? ""}`} onBlur={event => {
    if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setOpen(null);
  }}>
    <Button variant="ghost" ref={trigger} aria-label={label} aria-haspopup="menu" aria-expanded={!!open} aria-controls={open ? id : undefined}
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
    {open && <div ref={panel} id={id} role="menu" aria-label={label} onKeyDown={navigate}
      className={`absolute z-20 mt-1 grid max-h-64 gap-px overflow-auto rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${panelClassName ?? "w-48"}`}>
      {items.map((item, index) => <Fragment key={item.id}>
        {item.group !== undefined && item.group !== items[index - 1]?.group &&
          <div role="presentation" className="px-2.5 pt-1.5 pb-0.5 text-caption font-medium text-muted">{item.group}</div>}
        <button type="button" tabIndex={-1}
        role={item.checked !== undefined ? "menuitemcheckbox" : item.selected !== undefined ? "menuitemradio" : "menuitem"}
        aria-checked={item.checked ?? item.selected}
        disabled={item.disabled} className="flex w-full cursor-pointer items-center gap-1.5 rounded-control px-2.5 py-1.5 text-left text-control leading-5 whitespace-normal text-ink transition-colors hover:bg-surface-subtle focus-visible:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50" onClick={() => {
          const button = trigger.current;
          if (item.checked === undefined) {
            setOpen(null);
            button?.focus();
          }
          if (button) item.onSelect(button);
        }}>
        {(item.checked ?? item.selected) !== undefined &&
          <span aria-hidden="true" className="inline-block w-4 shrink-0">{(item.checked ?? item.selected) ? "✓" : ""}</span>}
        {item.label}
      </button></Fragment>)}
    </div>}
  </div>;
}
