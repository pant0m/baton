import { useEffect, useRef, type ReactNode } from "react";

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
  const activeRef = useRef<HTMLAnchorElement>(null);
  const activeKey = items.find(item => item.active)?.key;

  useEffect(() => {
    activeRef.current?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [activeKey]);

  return (
    <nav aria-label={label} className={`flex items-center gap-1 overflow-x-auto border-b border-divider ${className}`}>
      {items.map(item => (
        <a key={item.key} ref={item.active ? activeRef : undefined} href={item.href} aria-current={item.active ? "page" : undefined}
          onClick={event => {
            if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
            event.preventDefault();
            onNavigate(item.href);
          }}
          className={`relative -mb-px inline-flex shrink-0 items-center gap-2 border-b-2 px-3 py-2 text-[13.5px] transition-colors focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action ${
            item.active
              ? "border-action font-medium text-ink"
              : "border-transparent text-muted hover:border-border-strong hover:text-ink"
          }`}>
          {item.icon}
          <span>{item.label}</span>
          {item.count !== undefined && (
            <span aria-hidden="true" className={`rounded-full px-1.5 py-0.5 text-dense leading-none font-medium tabular-nums ${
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
  // Container heights land on 28px (sm) and 32px (md) including the 2px padding and hairline border.
  const padding = size === "sm" ? "h-[1.375rem] px-2 text-caption" : "h-[1.625rem] px-2.5 text-control";
  return (
    <div role={mode} aria-label={label}
      className={`inline-flex flex-wrap items-center gap-0.5 rounded-control border border-divider/80 bg-surface-subtle p-0.5 ${className}`}>
      {options.map(option => {
        const selected = option.value === value;
        return (
          <button key={option.value} type="button" disabled={option.disabled}
            role={mode === "radiogroup" ? "radio" : undefined}
            aria-checked={mode === "radiogroup" ? selected : undefined}
            aria-pressed={mode === "group" ? selected : undefined}
            onClick={() => onChange(option.value)}
            className={`inline-flex cursor-pointer items-center gap-1.5 rounded-[0.3125rem] font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 ${padding} ${
              selected
                ? "bg-surface text-ink shadow-(--shadow-card)"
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
