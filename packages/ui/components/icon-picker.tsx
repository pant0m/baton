import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Button } from "./button";
import { Field } from "./field";
import { FolderIcon } from "./icons";
import { Input } from "./input";
import { popoverEnterClassName } from "./motion";

const VIEWPORT_PADDING = 8;
const TRIGGER_GAP = 4;

export const defaultIconPresets = [
  "📁", "🚀", "💡", "🎯", "🧭", "🛠️",
  "📦", "⚡", "🔥", "✨", "🌱", "📌",
  "🔒", "📊", "🧩", "🧪", "🌐", "📝",
] as const;

/**
 * Compact emoji/icon trigger button with a preset grid popover and custom single-glyph input.
 * Uses viewport-clamped fixed positioning so it stays visible inside scrollable dialogs.
 */
export function IconPicker({
  label,
  value,
  presets = defaultIconPresets,
  customLabel,
  clearLabel,
  placeholder,
  error,
  disabled = false,
  open: controlledOpen,
  onOpenChange,
  onChange,
}: {
  label: string;
  value: string;
  presets?: readonly string[];
  customLabel: string;
  clearLabel: string;
  placeholder?: ReactNode;
  error?: string;
  disabled?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  onChange: (value: string) => void;
}) {
  const panelId = useId();
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  const [position, setPosition] = useState({ top: VIEWPORT_PADDING, left: VIEWPORT_PADDING, above: false });
  const isOpen = (controlledOpen ?? uncontrolledOpen) && !disabled;

  const setOpen = useCallback((next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  }, [controlledOpen, onOpenChange]);

  const updatePosition = useCallback(() => {
    const button = trigger.current;
    const popover = panel.current;
    if (!button || !popover) return;
    const rect = button.getBoundingClientRect();
    const menuRect = popover.getBoundingClientRect();
    const viewportWidth = window.innerWidth || 1024;
    const viewportHeight = window.innerHeight || 768;
    const width = menuRect.width || 240;
    const height = menuRect.height || 220;

    const left = Math.min(Math.max(VIEWPORT_PADDING, rect.left), Math.max(VIEWPORT_PADDING, viewportWidth - width - VIEWPORT_PADDING));
    let top = rect.bottom + TRIGGER_GAP;
    let above = false;
    if (top + height > viewportHeight - VIEWPORT_PADDING && rect.top - TRIGGER_GAP - height >= VIEWPORT_PADDING) {
      top = rect.top - TRIGGER_GAP - height;
      above = true;
    } else {
      top = Math.min(Math.max(VIEWPORT_PADDING, top), Math.max(VIEWPORT_PADDING, viewportHeight - height - VIEWPORT_PADDING));
    }
    setPosition({ top, left, above });
  }, []);

  useLayoutEffect(() => {
    if (!isOpen) return;
    updatePosition();
  }, [isOpen, updatePosition, error]);

  useEffect(() => {
    if (!isOpen) return;
    const doc = root.current?.ownerDocument;
    function closeOutside(event: PointerEvent) {
      if (
        event.target instanceof Node &&
        !root.current?.contains(event.target) &&
        !panel.current?.contains(event.target)
      ) {
        setOpen(false);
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
  }, [isOpen, setOpen, updatePosition]);

  function handleKeyDown(event: KeyboardEvent) {
    if (!isOpen || event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      trigger.current?.focus();
    }
  }

  return (
    <div ref={root} className="relative inline-flex" onKeyDown={handleKeyDown}>
      <button
        ref={trigger}
        type="button"
        disabled={disabled}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={isOpen}
        aria-controls={isOpen ? panelId : undefined}
        onClick={() => setOpen(!isOpen)}
        className={`inline-flex size-9 cursor-pointer items-center justify-center rounded-control border bg-surface-subtle/60 text-muted transition-[background-color,border-color,color,transform,scale] duration-(--duration-micro) ease-(--ease-out-quart) enabled:active:scale-95 motion-reduce:transition-none hover:border-border-strong hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 ${
          error ? "border-error" : "border-divider"
        }`}
      >
        {value ? (
          <span aria-hidden="true" className="text-lg leading-none">{value}</span>
        ) : (
          <span aria-hidden="true" className="flex items-center justify-center">{placeholder ?? <FolderIcon />}</span>
        )}
      </button>
      {isOpen && (
        <div
          ref={panel}
          id={panelId}
          style={{
            top: `${position.top}px`,
            left: `${position.left}px`,
            transformOrigin: `${position.above ? "bottom" : "top"} left`,
          }}
          className={`fixed z-50 grid w-60 max-w-[calc(100vw-1rem)] gap-2.5 rounded-panel border border-divider bg-surface p-2.5 shadow-(--shadow-popover) ${popoverEnterClassName({ above: position.above })}`}
        >
          <div className="grid grid-cols-6 gap-1">
            {presets.map(preset => (
              <button
                key={preset}
                type="button"
                aria-label={preset}
                aria-pressed={value === preset}
                onClick={() => {
                  onChange(preset);
                  setOpen(false);
                  trigger.current?.focus();
                }}
                className={`inline-flex size-8 cursor-pointer items-center justify-center rounded-control text-base leading-none transition-[background-color,transform,scale] duration-(--duration-micro) ease-(--ease-out-quart) active:scale-90 motion-reduce:transition-none hover:bg-surface-subtle focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                  value === preset ? "bg-surface-subtle ring-1 ring-border-strong" : ""
                }`}
              >
                {preset}
              </button>
            ))}
          </div>
          <div className="grid gap-2 border-t border-divider pt-2">
            <Field label={customLabel} error={error}>
              {control => (
                <Input
                  {...control}
                  disabled={disabled}
                  value={value}
                  onChange={event => onChange(event.currentTarget.value)}
                />
              )}
            </Field>
            {value && (
              <Button
                variant="ghost"
                size="sm"
                className="justify-self-start"
                onClick={() => {
                  onChange("");
                  setOpen(false);
                  trigger.current?.focus();
                }}
              >
                {clearLabel}
              </Button>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
