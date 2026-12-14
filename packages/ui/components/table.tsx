import { createContext, useContext, type ComponentProps, type ReactNode } from "react";
import { ArrowDownIcon, ChevronsUpDownIcon } from "./icons";

export type TableDensity = "comfortable" | "compact";
export type TableVariant = "card" | "flush";
type CellAlign = "start" | "end";

const DensityContext = createContext<TableDensity>("comfortable");

// `relative` makes the scroll box the containing block of absolutely positioned content such as `sr-only`
// labels, which would otherwise escape the clip and widen the page on narrow screens.
const wrappers: Record<TableVariant, string> = {
  card: "relative overflow-x-auto rounded-panel border border-divider bg-surface shadow-(--shadow-card)",
  // For tables that sit flush at the bottom of a card, which already draws the frame.
  flush: "relative overflow-x-auto border-t border-divider",
};
const textSizes: Record<TableDensity, string> = { comfortable: "text-[13.5px]", compact: "text-caption" };
const cellPadding: Record<TableDensity, string> = { comfortable: "px-4 py-2.5", compact: "px-3 py-2" };
const alignments: Record<CellAlign, string> = { start: "", end: "text-right" };

/**
 * A horizontally scrollable data table. `className` styles the scroll wrapper; every other prop goes to the
 * `<table>` element, so captions and ARIA attributes keep their native semantics.
 */
export function DataTable({ variant = "card", density = "comfortable", className = "", children, ...props }:
  Omit<ComponentProps<"table">, "className"> & { variant?: TableVariant; density?: TableDensity; className?: string }) {
  return (
    <div className={`${wrappers[variant]} ${className}`}>
      <table {...props} className={`w-full text-left ${textSizes[density]}`}>
        <DensityContext.Provider value={density}>{children}</DensityContext.Provider>
      </table>
    </div>
  );
}

// Sticky cells need an opaque background, and draw the divider themselves because a collapsed table border
// scrolls away with the body.
const stickyHead = "text-caption text-muted [&_th]:sticky [&_th]:top-0 [&_th]:z-10 [&_th]:bg-surface-subtle "
  + "[&_th]:shadow-[inset_0_-1px_0_var(--color-divider)]";

/**
 * The header row group; children are the column header cells. A `sticky` header stays in view while the table
 * scrolls, which needs a DataTable whose wrapper scrolls vertically.
 */
export function TableHead({ children, sticky = false }: { children: ComponentProps<"tr">["children"]; sticky?: boolean }) {
  return (
    <thead className={sticky ? stickyHead : "border-b border-divider bg-surface-subtle/60 text-caption text-muted"}>
      <tr>{children}</tr>
    </thead>
  );
}

/** A column header (`scope="col"`, the default) or the header cell that names its row (`scope="row"`). */
export function TableHeaderCell({ scope = "col", align = "start", className = "", ...props }:
  Omit<ComponentProps<"th">, "align" | "scope"> & { scope?: "col" | "row"; align?: CellAlign }) {
  const density = useContext(DensityContext);
  const role = scope === "col" ? "font-medium whitespace-nowrap" : "text-left font-medium text-ink";
  return <th {...props} scope={scope} className={`${cellPadding[density]} ${role} ${alignments[align]} ${className}`} />;
}

export type TableSortDirection = "ascending" | "descending";

/** A column header whose button changes the sort; `direction` is set while the table is sorted by this column. */
export function SortableTableHeaderCell({ direction, onSort, align = "start", className = "", children }: {
  direction?: TableSortDirection;
  onSort: () => void;
  align?: CellAlign;
  className?: string;
  children: ReactNode;
}) {
  return (
    <TableHeaderCell aria-sort={direction} align={align} className={className}>
      <button type="button" onClick={onSort} className={`-mx-1 inline-flex cursor-pointer items-center gap-1 rounded-control px-1 font-medium transition-colors duration-(--duration-micro)
        hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${direction ? "text-ink" : ""}`}>
        {children}
        {direction
          ? <span aria-hidden="true" className={`inline-flex transition-transform duration-(--duration-micro) ease-(--ease-out-quart) motion-reduce:transition-none ${direction === "ascending" ? "rotate-180" : ""}`}><ArrowDownIcon /></span>
          : <span aria-hidden="true" className="inline-flex opacity-60"><ChevronsUpDownIcon /></span>}
      </button>
    </TableHeaderCell>
  );
}

export function TableBody({ className = "", ...props }: ComponentProps<"tbody">) {
  return <tbody {...props} className={`divide-y divide-divider ${className}`} />;
}

export function TableRow({ className = "", ...props }: ComponentProps<"tr">) {
  return <tr {...props} className={`transition-colors duration-(--duration-micro) hover:bg-surface-subtle/50 ${className}`} />;
}

/** A data cell; `numeric` right-aligns figures in tabular digits so columns line up. */
export function TableCell({ align = "start", numeric = false, className = "", ...props }:
  Omit<ComponentProps<"td">, "align"> & { align?: CellAlign; numeric?: boolean }) {
  const density = useContext(DensityContext);
  const figures = numeric ? "text-right whitespace-nowrap tabular-nums" : alignments[align];
  return <td {...props} className={`${cellPadding[density]} ${figures} ${className}`} />;
}
