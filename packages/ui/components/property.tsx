import type { ReactNode } from "react";
import { ChevronsUpDownIcon } from "./icons";
import { Menu, type MenuItem } from "./menu";
import { inlineRevealClassName } from "./motion";

export function PropertyRow({ label, children, details }: {
  label: string; children: ReactNode; details?: ReactNode;
}) {
  return <div className="grid min-w-0 gap-1">
    <div className="grid min-w-0 grid-cols-[minmax(4.5rem,32%)_minmax(0,1fr)] items-start gap-2">
      <span className="py-1.5 text-caption text-muted">{label}</span>
      <div className="min-w-0">{children}</div>
    </div>
    {details}
  </div>;
}

export type PropertyOption = Pick<MenuItem, "id" | "label" | "description" | "group" | "disabled" | "icon" | "separatorBefore">;

export function PropertyPicker({ label, value, display, decoration, options, onSelect, search, hint, error,
  disabled, loading, initialOpen, onDismiss }: {
  label: string;
  value: string | readonly string[];
  display: string;
  decoration?: ReactNode;
  options: readonly PropertyOption[];
  onSelect: (id: string) => void;
  search: { label: string; empty: string };
  hint?: string;
  error?: string;
  disabled?: boolean;
  loading?: boolean;
  initialOpen?: boolean;
  onDismiss?: (restoreFocus: boolean) => void;
}) {
  return <PropertyRow label={label} details={error && <p role="alert" className={`text-caption text-error ${inlineRevealClassName}`}>{error}</p>}>
    <Menu label={label} description={hint ? `${display}. ${hint}` : display} search={search} align="end"
      loading={loading} disabled={disabled} initialFocus={initialOpen ? "first" : undefined} onDismiss={onDismiss}
      triggerClassName="max-w-full shrink min-h-7 px-1.5 py-0.5 text-caption text-ink"
      panelClassName="w-64 max-w-[calc(100vw-1rem)]"
      icon={<span className="flex min-w-0 items-center gap-1.5" title={display}>
        {decoration}<span className="truncate">{display}</span><ChevronsUpDownIcon />
      </span>}
      items={options.map(option => ({
        ...option,
        ...(typeof value === "string" ? { selected: value === option.id } : { checked: value.includes(option.id) }),
        onSelect: () => {
          if (value === option.id && onDismiss) onDismiss(true);
          else onSelect(option.id);
        },
      }))} />
  </PropertyRow>;
}

/** Compact inline property chip backed by `Menu`, for dense creation and toolbar strips. */
export function PropertyChip({ label, value, display, decoration, options, onSelect, search, disabled, loading, align = "start", triggerClassName }: {
  label: string;
  value: string | readonly string[];
  display: string;
  decoration?: ReactNode;
  options: readonly PropertyOption[];
  onSelect: (id: string) => void;
  search?: { label: string; empty: string };
  disabled?: boolean;
  loading?: boolean;
  align?: "start" | "end";
  triggerClassName?: string;
}) {
  return (
    <Menu
      label={label}
      description={display}
      search={search}
      align={align}
      loading={loading}
      disabled={disabled}
      triggerClassName={`max-w-full min-h-7! border border-divider bg-surface! px-2! py-0.5! text-caption text-ink! shadow-xs enabled:hover:border-border-strong enabled:hover:bg-surface-subtle! ${triggerClassName ?? ""}`}
      panelClassName="w-60 max-w-[calc(100vw-1rem)]"
      icon={
        <span className="flex min-w-0 items-center gap-1.5" title={display}>
          {decoration}
          <span className="truncate">{display}</span>
        </span>
      }
      items={options.map(option => ({
        ...option,
        ...(typeof value === "string" ? { selected: value === option.id } : { checked: value.includes(option.id) }),
        onSelect: () => onSelect(option.id),
      }))}
    />
  );
}
