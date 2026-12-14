import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { inputClassName } from "./input";
import { popoverEnterClassName } from "./motion";

/** A disabled option is shown, with its description as the reason, but cannot be chosen. */
export type ComboboxOption = { value: string; label: string; description?: string; disabled?: boolean };
export type ComboboxGroup = { label?: string; options: readonly ComboboxOption[] };

export type ComboboxLabels = {
  /** Accessible name of the suggestion list. */
  list: string;
  loading: string;
  /** Shown when there are no suggestions at all (pinned rows aside). */
  empty?: string;
  /** Shown when suggestions exist but none matches the typed text. */
  noMatches?: string;
  /** Label of the trailing row that keeps the typed text as a custom value. */
  custom: (query: string) => string;
};

export type ComboboxRow =
  | { kind: "pinned" | "option"; option: ComboboxOption }
  | { kind: "custom"; option: ComboboxOption };

export type ComboboxRows = {
  pinned: ComboboxRow[];
  groups: Array<{ label?: string; rows: ComboboxRow[] }>;
  custom?: ComboboxRow;
  /** Pinned rows, then enabled grouped rows, then the custom row: the order of keyboard navigation. */
  flat: ComboboxRow[];
  hasOptions: boolean;
};

const fold = (text: string) => text.trim().toLocaleLowerCase();

/** Filters suggestions by the typed query. Pinned rows are never filtered; empty groups are dropped. */
export function buildComboboxRows({ query, pinned = [], groups, allowCustom = false }: {
  query: string;
  pinned?: readonly ComboboxOption[];
  groups: readonly ComboboxGroup[];
  allowCustom?: boolean;
}): ComboboxRows {
  const needle = fold(query);
  const matches = (option: ComboboxOption, group?: string) => !needle
    || [option.label, option.value, option.description, group].some(text => text !== undefined && fold(text).includes(needle));
  const pinnedRows = pinned.map(option => ({ kind: "pinned" as const, option }));
  const groupRows = groups
    .map(group => ({
      label: group.label,
      rows: group.options.filter(option => matches(option, group.label)).map(option => ({ kind: "option" as const, option })),
    }))
    .filter(group => group.rows.length > 0);
  const exact = [...pinned, ...groups.flatMap(group => group.options)].some(option => !option.disabled &&
    [option.value, option.label, option.description].some(text => text !== undefined && fold(text) === needle));
  const custom = allowCustom && needle && !exact
    ? { kind: "custom" as const, option: { value: query.trim(), label: query.trim() } }
    : undefined;
  return {
    pinned: pinnedRows,
    groups: groupRows,
    custom,
    flat: [...pinnedRows, ...groupRows.flatMap(group => group.rows.filter(row => !row.option.disabled)), ...(custom ? [custom] : [])],
    hasOptions: groups.some(group => group.options.length > 0),
  };
}

/**
 * Text input with a suggestion list (WAI-ARIA combobox 1.2, list autocomplete). The input text is the value;
 * choosing a suggestion replaces it with the option's value.
 *
 * The list renders in flow below the input rather than as an overlay: inside a scrolling dialog body an
 * absolute panel is clipped, and a panel portaled to <body> sits under the modal dialog's backdrop. Outside
 * dialogs, `floating` lays the list over the content below instead of pushing it down.
 */
export function Combobox({
  id, "aria-describedby": describedBy, "aria-invalid": invalid, value, onChange, groups, pinned, allowCustom = false,
  loading = false, disabled = false, placeholder, labels, trailing, floating = false, className,
}: {
  id?: string;
  "aria-describedby"?: string;
  "aria-invalid"?: true;
  value: string;
  onChange: (value: string) => void;
  groups: readonly ComboboxGroup[];
  pinned?: readonly ComboboxOption[];
  allowCustom?: boolean;
  loading?: boolean;
  disabled?: boolean;
  placeholder?: string;
  labels: ComboboxLabels;
  /** Rendered beside the input, e.g. a refresh button. */
  trailing?: ReactNode;
  floating?: boolean;
  className?: string;
}) {
  const listId = useId();
  const root = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  // Until the user types, an opened list shows every suggestion instead of filtering by the current value.
  const [filtering, setFiltering] = useState(false);
  const [active, setActive] = useState(-1);
  const expanded = open && !disabled;
  const rows = buildComboboxRows({ query: filtering ? value : "", pinned, groups, allowCustom });
  const activeRow = expanded ? rows.flat[active] : undefined;
  const rowId = (index: number) => `${listId}-${index}`;

  // Re-run when the list grows (e.g. models finish loading) so the whole panel stays in view.
  const rowCount = rows.flat.length;
  useLayoutEffect(() => {
    if (expanded) panel.current?.scrollIntoView?.({ block: "nearest" });
  }, [expanded, loading, rowCount]);

  useEffect(() => {
    if (!expanded) return;
    const document = root.current?.ownerDocument;
    function closeOutside(event: PointerEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false);
    }
    document?.addEventListener("pointerdown", closeOutside);
    return () => document?.removeEventListener("pointerdown", closeOutside);
  }, [expanded]);

  function show(position: "current" | "first" | "last") {
    const all = buildComboboxRows({ query: "", pinned, groups, allowCustom }).flat;
    const current = all.findIndex(row => row.option.value === value);
    setFiltering(false);
    setActive(position === "last" ? all.length - 1 : position === "first" && current < 0 ? 0 : current);
    setOpen(true);
  }

  function choose(row: ComboboxRow) {
    onChange(row.option.value);
    setOpen(false);
    setFiltering(false);
  }

  function keyDown(event: KeyboardEvent<HTMLInputElement>) {
    // keyCode 229 covers Safari, which sends the Enter that commits an IME composition with isComposing false.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (!expanded) {
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        show(event.key === "ArrowDown" ? "first" : "last");
      }
      return;
    }
    const count = rows.flat.length;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (!count) return;
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActive(active < 0 ? (step > 0 ? 0 : count - 1) : (active + step + count) % count);
    } else if (event.key === "Enter") {
      // Keep Enter from submitting the surrounding form while the list is open.
      event.preventDefault();
      if (activeRow) choose(activeRow);
      else setOpen(false);
    } else if (event.key === "Escape") {
      // Keep Escape from reaching a modal dialog, whose cancel would close it.
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
    } else if (event.key === "Tab") {
      setOpen(false);
    }
  }

  function renderRow(row: ComboboxRow) {
    if (row.option.disabled) {
      return <li key={`disabled:${row.option.value}`} role="option" aria-selected={false} aria-disabled="true"
        className="flex cursor-default items-baseline gap-2 rounded-control px-2.5 py-1.5 text-control text-muted"
        onMouseDown={event => event.preventDefault()}>
        <span aria-hidden="true" className="inline-block w-4 shrink-0" />
        <span className="min-w-0 flex-1 wrap-anywhere">{row.option.label}</span>
        {row.option.description && <span className="min-w-0 shrink text-caption wrap-anywhere">{row.option.description}</span>}
      </li>;
    }
    const index = rows.flat.indexOf(row);
    const isActive = index === active;
    return <li key={`${row.kind}:${row.option.value}`} id={rowId(index)} role="option" aria-selected={isActive}
      ref={node => { if (isActive) node?.scrollIntoView?.({ block: "nearest" }); }}
      className="flex cursor-pointer items-baseline gap-2 rounded-control px-2.5 py-1.5 text-control transition-colors duration-(--duration-micro) aria-selected:bg-surface-subtle hover:bg-surface-subtle"
      onMouseDown={event => event.preventDefault()} onClick={() => choose(row)}>
      <span aria-hidden="true" className="inline-block w-4 shrink-0">{row.kind !== "custom" && row.option.value === value ? "✓" : ""}</span>
      <span className="min-w-0 flex-1 wrap-anywhere">{row.kind === "custom" ? labels.custom(row.option.value) : row.option.label}</span>
      {row.option.description && <span className="min-w-0 shrink text-caption text-muted wrap-anywhere">{row.option.description}</span>}
    </li>;
  }

  const status = loading ? labels.loading
    : !rows.hasOptions ? labels.empty
      : rows.groups.length === 0 && !rows.custom ? labels.noMatches : undefined;

  return <div ref={root} className={`grid gap-1 ${floating ? "relative" : ""} ${className ?? ""}`} onBlur={event => {
    if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setOpen(false);
  }}>
    <div className="flex items-center gap-2">
      <input id={id} type="text" role="combobox" autoComplete="off" spellCheck={false}
        aria-describedby={describedBy} aria-invalid={invalid}
        aria-autocomplete="list" aria-expanded={expanded} aria-controls={expanded ? listId : undefined}
        aria-activedescendant={activeRow ? rowId(active) : undefined}
        disabled={disabled} placeholder={placeholder} value={value}
        className={`${inputClassName} min-w-0 flex-1`}
        onClick={() => { if (!expanded) show("current"); }}
        onChange={event => {
          onChange(event.target.value);
          setFiltering(true);
          setActive(-1);
          setOpen(true);
        }}
        onKeyDown={keyDown} />
      {trailing}
    </div>
    {expanded && <div ref={panel} className={`max-h-64 overflow-auto rounded-panel border border-divider bg-surface p-1 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top" })} ${
      floating ? "absolute inset-x-0 top-full z-30 mt-1" : ""}`}>
      <ul id={listId} role="listbox" aria-label={labels.list} className="grid gap-0.5">
        {rows.pinned.map(renderRow)}
        {rows.groups.map((group, groupIndex) => group.label === undefined
          ? group.rows.map(renderRow)
          : <li key={`group:${groupIndex}:${group.label}`} role="presentation">
            <ul role="group" aria-labelledby={`${listId}-group-${groupIndex}`} className="grid gap-0.5">
              <li role="presentation" id={`${listId}-group-${groupIndex}`}
                className="px-3 pt-2 pb-1 text-caption font-medium text-muted wrap-anywhere">{group.label}</li>
              {group.rows.map(renderRow)}
            </ul>
          </li>)}
        {rows.custom && renderRow(rows.custom)}
      </ul>
      {status && <p role="status" className="px-3 py-2 text-caption text-muted">{status}</p>}
    </div>}
  </div>;
}
