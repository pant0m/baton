import type { ReactNode } from "react";
import { ChevronsUpDownIcon } from "./icons";
import { Menu, type MenuItem } from "./menu";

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

export type PropertyOption = Pick<MenuItem, "id" | "label" | "description" | "group" | "disabled">;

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
  return <PropertyRow label={label} details={error && <p role="alert" className="text-caption text-error">{error}</p>}>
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
