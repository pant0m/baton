import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

export interface NavTabItem {
  key: string;
  label: string;
  href: string;
  active: boolean;
  count?: number;
  icon?: ReactNode;
}

export function NavTabs({ items, label, onNavigate, className = "" }: {
  items: readonly NavTabItem[];
  label: string;
  onNavigate: (href: string) => void;
  className?: string;
}) {
  const navRef = useRef<HTMLElement>(null);
  const activeRef = useRef<HTMLAnchorElement>(null);
  const previousKeyRef = useRef<string | undefined>(undefined);
  const [indicator, setIndicator] = useState<{ left: number; width: number; animate: boolean } | null>(null);
  const activeKey = items.find(item => item.active)?.key;
  const itemKeysSignature = items.map(item => `${item.key}:${item.count ?? ""}`).join("|");

  useEffect(() => {
    activeRef.current?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [activeKey]);

  useLayoutEffect(() => {
    const update = (mode: "initial" | "animate" | "resize") => {
      const target = activeRef.current;
      if (!target || target.offsetWidth <= 0) {
        setIndicator(null);
        return;
      }
      const left = target.offsetLeft;
      const width = target.offsetWidth;
      setIndicator(prev => {
        if (mode === "resize") {
          // Ignore ResizeObserver's initial observation callback when geometry is unchanged
          // so an in-flight tab slide does not lose its transition class.
          if (prev && prev.left === left && prev.width === width) return prev;
          return { left, width, animate: false };
        }
        const shouldAnimate = mode === "animate";
        return prev && prev.left === left && prev.width === width && prev.animate === shouldAnimate
          ? prev
          : { left, width, animate: shouldAnimate };
      });
    };

    const keyChanged = previousKeyRef.current !== undefined && previousKeyRef.current !== activeKey;
    previousKeyRef.current = activeKey;
    update(keyChanged ? "animate" : "initial");

    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => update("resize"));
    if (navRef.current) observer.observe(navRef.current);
    if (activeRef.current) observer.observe(activeRef.current);
    return () => observer.disconnect();
  }, [activeKey, itemKeysSignature]);

  return (
    <nav ref={navRef} aria-label={label} className={`relative flex items-center gap-1 overflow-x-auto border-b border-divider ${className}`}>
      {indicator && (
        <span
          aria-hidden="true"
          style={{ width: `${indicator.width}px`, transform: `translate3d(${indicator.left}px, 0, 0)` }}
          className={`pointer-events-none absolute bottom-0 left-0 h-0.5 bg-action ${
            indicator.animate ? "transition-[transform,width] duration-(--duration-sheet) ease-(--ease-sheet) motion-reduce:transition-none" : ""
          }`}
        />
      )}
      {items.map(item => (
        <a key={item.key} ref={item.active ? activeRef : undefined} href={item.href} aria-current={item.active ? "page" : undefined}
          onClick={event => {
            if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault();
            onNavigate(item.href);
          }}
          className={`relative -mb-px inline-flex shrink-0 items-center gap-2 border-b-2 px-3 py-2 text-[13.5px] transition-colors duration-(--duration-micro) ease-(--ease-out-quart) focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action ${
            item.active
              ? `${indicator ? "border-transparent" : "border-action"} font-medium text-ink`
              : "border-transparent text-muted hover:border-border-strong hover:text-ink"
          }`}>
          {item.icon}
          <span>{item.label}</span>
          {item.count !== undefined && (
            <span aria-hidden="true" className={`rounded-full px-1.5 py-0.5 text-dense leading-none font-medium tabular-nums transition-colors duration-(--duration-micro) ${
              item.active ? "bg-action text-on-action" : "bg-surface-subtle text-muted"
            }`}>
              {item.count}
            </span>
          )}
        </a>
      ))}
    </nav>
  );
}

export interface SegmentedOption<T extends string> {
  value: T;
  label: string;
  count?: number;
  disabled?: boolean;
}

export function SegmentedControl<T extends string>({
  options,
  value,
  onChange,
  label,
  mode = "group",
  size = "md",
  className = "",
}: {
  options: readonly SegmentedOption<T>[];
  value: T;
  onChange: (value: T) => void;
  label: string;
  mode?: "group" | "radiogroup";
  size?: "sm" | "md";
  className?: string;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const selectedButtonRef = useRef<HTMLButtonElement>(null);
  const previousValueRef = useRef<T | undefined>(undefined);
  const [pill, setPill] = useState<{ left: number; top: number; width: number; height: number; animate: boolean } | null>(null);
  const optionsSignature = options.map(opt => `${opt.value}:${opt.label}:${opt.count ?? ""}`).join("|");

  useLayoutEffect(() => {
    const update = (mode: "initial" | "animate" | "resize") => {
      const target = selectedButtonRef.current;
      if (!target || target.offsetWidth <= 0 || target.offsetHeight <= 0) {
        setPill(null);
        return;
      }
      const left = target.offsetLeft;
      const top = target.offsetTop;
      const width = target.offsetWidth;
      const height = target.offsetHeight;
      setPill(prev => {
        if (mode === "resize") {
          if (prev && prev.left === left && prev.top === top && prev.width === width && prev.height === height) {
            return prev;
          }
          return { left, top, width, height, animate: false };
        }
        const shouldAnimate = mode === "animate";
        return prev &&
          prev.left === left &&
          prev.top === top &&
          prev.width === width &&
          prev.height === height &&
          prev.animate === shouldAnimate
          ? prev
          : { left, top, width, height, animate: shouldAnimate };
      });
    };

    const valueChanged = previousValueRef.current !== undefined && previousValueRef.current !== value;
    previousValueRef.current = value;
    update(valueChanged ? "animate" : "initial");

    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => update("resize"));
    if (containerRef.current) observer.observe(containerRef.current);
    if (selectedButtonRef.current) observer.observe(selectedButtonRef.current);
    return () => observer.disconnect();
  }, [value, size, optionsSignature]);

  // Container heights land on 28px (sm) and 32px (md) including the 2px padding and hairline border.
  const padding = size === "sm" ? "h-[1.375rem] px-2 text-caption" : "h-[1.625rem] px-2.5 text-control";
  return (
    <div ref={containerRef} role={mode} aria-label={label}
      className={`relative inline-flex flex-wrap items-center gap-0.5 rounded-control border border-divider/80 bg-surface-subtle p-0.5 ${className}`}>
      {pill && (
        <span
          aria-hidden="true"
          style={{
            width: `${pill.width}px`,
            height: `${pill.height}px`,
            transform: `translate3d(${pill.left}px, ${pill.top}px, 0)`,
          }}
          className={`pointer-events-none absolute top-0 left-0 rounded-[0.3125rem] bg-surface shadow-(--shadow-card) ${
            pill.animate
              ? "transition-[transform,width,height] duration-(--duration-sheet) ease-(--ease-sheet) motion-reduce:transition-none"
              : ""
          }`}
        />
      )}
      {options.map(option => {
        const selected = option.value === value;
        return (
          <button key={option.value} ref={selected ? selectedButtonRef : undefined} type="button" disabled={option.disabled}
            role={mode === "radiogroup" ? "radio" : undefined}
            aria-checked={mode === "radiogroup" ? selected : undefined}
            aria-pressed={mode === "group" ? selected : undefined}
            onClick={() => onChange(option.value)}
            className={`relative z-1 inline-flex cursor-pointer items-center gap-1.5 rounded-[0.3125rem] font-medium transition-colors duration-(--duration-micro) ease-(--ease-out-quart) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 ${padding} ${
              selected
                ? `${pill ? "" : "bg-surface shadow-(--shadow-card)"} text-ink`
                : "text-muted hover:text-ink"
            }`}>
            <span>{option.label}</span>
            {option.count !== undefined && (
              <span aria-hidden="true" className="text-dense text-muted tabular-nums">{option.count}</span>
            )}
          </button>
        );
      })}
    </div>
  );
}
