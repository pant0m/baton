import {
  CopyButton, DataTable, Input, SortableTableHeaderCell, TableBody, TableCell, TableHead, TableHeaderCell, TableRow,
} from "@baton/ui";
import { useMemo, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { toTsv } from "./delimited-text";
import { filterTableRows, nextTableSort, sortTableRows, type TableSort } from "./table-rows";

export type ExplorerAlign = "start" | "center" | "end";

export interface ExplorerColumn {
  label: string;
  align?: ExplorerAlign;
}

export interface ExplorerRow {
  /** The row's position in the source table, shown in the row number column. */
  index: number;
  /** What each cell renders; sorting and filtering read `texts`. */
  cells: readonly ReactNode[];
  texts: readonly string[];
}

const centered = (align: ExplorerAlign | undefined) => (align === "center" ? "text-center" : "");
const cellAlign = (align: ExplorerAlign | undefined) => (align === "end" ? "end" : "start");

/**
 * A table that filters rows by text, sorts by any column and copies the visible rows as TSV. It fills the height of
 * its flex column parent and scrolls under a sticky header.
 */
export function TableExplorer({ label, columns, rows }: {
  label: string;
  columns: readonly ExplorerColumn[];
  rows: readonly ExplorerRow[];
}) {
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<TableSort>();
  const visible = useMemo(() => sortTableRows(filterTableRows(rows, query), sort), [rows, query, sort]);
  const columnLabel = (column: ExplorerColumn, index: number) => column.label || t("richMediaTableColumn", { index: index + 1 });

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Input type="search" value={query} onChange={event => setQuery(event.target.value)}
          aria-label={t("richMediaTableFilter")} placeholder={t("richMediaTableFilter")} className="w-56 max-w-full" />
        <span role="status" className="text-caption text-muted tabular-nums">
          {t("richMediaTableRowCount", { shown: visible.length, total: rows.length })}
        </span>
        <CopyButton variant="secondary" size="sm" className="ms-auto" copyLabel={t("richMediaTableCopyTsv")} copiedLabel={t("richMediaCopied")}
          value={() => toTsv([columns.map(columnLabel), ...visible.map(row => row.texts)])} />
      </div>
      <DataTable variant="flush" density="compact" aria-label={label} className="min-h-0 flex-1 overflow-y-auto">
        <TableHead sticky>
          <TableHeaderCell align="end" className="w-px">
            <span aria-hidden="true">#</span>
            <span className="sr-only">{t("richMediaTableRowNumber")}</span>
          </TableHeaderCell>
          {columns.map((column, index) => (
            <SortableTableHeaderCell key={index} align={cellAlign(column.align)} className={centered(column.align)}
              direction={sort?.column === index ? sort.direction : undefined} onSort={() => setSort(current => nextTableSort(current, index))}>
              {columnLabel(column, index)}
            </SortableTableHeaderCell>
          ))}
        </TableHead>
        <TableBody>
          {visible.map(row => (
            <TableRow key={row.index}>
              <TableCell numeric className="align-top text-muted">{row.index + 1}</TableCell>
              {columns.map((column, index) => (
                <TableCell key={index} align={cellAlign(column.align)} className={`align-top ${centered(column.align)}`}>{row.cells[index]}</TableCell>
              ))}
            </TableRow>
          ))}
          {visible.length === 0 && (
            <TableRow>
              <TableCell colSpan={columns.length + 1} className="text-muted">{t("richMediaTableNoMatches")}</TableCell>
            </TableRow>
          )}
        </TableBody>
      </DataTable>
    </div>
  );
}
