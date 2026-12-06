import { pluginText, type PluginText } from "@baton/core";
import type { TableSortDirection } from "@baton/ui";

/** A cell shown as text but sorted by a defined order, such as priority or workflow status. */
export class RankedCell {
  constructor(readonly text: string, readonly rank: number) {}
}

export type PluginRow = Record<string, unknown>;
export interface PluginTableColumn { key: string; label: string }

export const maxPluginTableColumns = 12;

export function cellText(value: unknown): string {
  if (value instanceof RankedCell) return value.text;
  return value == null ? "" : typeof value === "object" ? JSON.stringify(value) : String(value);
}

export function pluginTableColumns(
  rows: readonly PluginRow[], declared: readonly { key: string; label?: PluginText }[] | undefined, language: string,
): PluginTableColumn[] {
  if (declared?.length) return declared.map(({ key, label }) => ({ key, label: label === undefined ? key : pluginText(label, language) }));
  // Object key order is the order the plugin wrote; the first row decides, later rows only add keys.
  return [...new Set(rows.flatMap(row => Object.keys(row)))].slice(0, maxPluginTableColumns).map(key => ({ key, label: key }));
}

export function sortPluginRows<T extends PluginRow>(rows: readonly T[], column: string, direction: TableSortDirection, language: string): T[] {
  const sign = direction === "ascending" ? 1 : -1;
  return [...rows].sort((a, b) => {
    const left = a[column];
    const right = b[column];
    if (left instanceof RankedCell && right instanceof RankedCell) return (left.rank - right.rank) * sign;
    return cellText(left).localeCompare(cellText(right), language, { numeric: true }) * sign;
  });
}
