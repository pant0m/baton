import type { TableSortDirection } from "@baton/ui";

export type TableSort = { column: number; direction: TableSortDirection };

/** The sort after a click on a column header: ascending, then descending, then back to the original order. */
export function nextTableSort(current: TableSort | undefined, column: number): TableSort | undefined {
  if (current?.column !== column) return { column, direction: "ascending" };
  return current.direction === "ascending" ? { column, direction: "descending" } : undefined;
}

const plainNumber = /^[-+]?(?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d+)?$/u;
const collator = new Intl.Collator(undefined, { numeric: true });

function numberValue(text: string): number | undefined {
  return plainNumber.test(text) ? Number(text.replaceAll(",", "")) : undefined;
}

/** Orders two non-blank cells: numbers by value, other text with numeric-aware collation ("item 2" before "item 10"). */
export function compareCells(a: string, b: string): number {
  const x = numberValue(a.trim());
  const y = numberValue(b.trim());
  if (x !== undefined && y !== undefined) return x - y;
  return collator.compare(a.trim(), b.trim());
}

/** Rows ordered by one column's text, keeping ties in their original order. Blank cells sort last either way. */
export function sortTableRows<Row extends { texts: readonly string[] }>(rows: readonly Row[], sort: TableSort | undefined): readonly Row[] {
  if (!sort) return rows;
  const factor = sort.direction === "ascending" ? 1 : -1;
  return [...rows].sort((a, b) => {
    const x = a.texts[sort.column] ?? "";
    const y = b.texts[sort.column] ?? "";
    const blankX = x.trim() === "";
    const blankY = y.trim() === "";
    if (blankX || blankY) return Number(blankX) - Number(blankY);
    return factor * compareCells(x, y);
  });
}

/** Rows with a cell containing the query, ignoring case. */
export function filterTableRows<Row extends { texts: readonly string[] }>(rows: readonly Row[], query: string): readonly Row[] {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return rows;
  return rows.filter(row => row.texts.some(text => text.toLocaleLowerCase().includes(needle)));
}
