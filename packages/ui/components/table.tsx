import { createContext, useContext, type ComponentProps } from "react";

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

/** The header row group; children are the column header cells. */
export function TableHead({ children }: { children: ComponentProps<"tr">["children"] }) {
  return (
    <thead className="border-b border-divider bg-surface-subtle/60 text-caption text-muted">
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

export function TableBody({ className = "", ...props }: ComponentProps<"tbody">) {
  return <tbody {...props} className={`divide-y divide-divider ${className}`} />;
}

export function TableRow({ className = "", ...props }: ComponentProps<"tr">) {
  return <tr {...props} className={`transition-colors hover:bg-surface-subtle/50 ${className}`} />;
}

/** A data cell; `numeric` right-aligns figures in tabular digits so columns line up. */
export function TableCell({ align = "start", numeric = false, className = "", ...props }:
  Omit<ComponentProps<"td">, "align"> & { align?: CellAlign; numeric?: boolean }) {
  const density = useContext(DensityContext);
  const figures = numeric ? "text-right whitespace-nowrap tabular-nums" : alignments[align];
  return <td {...props} className={`${cellPadding[density]} ${figures} ${className}`} />;
}
