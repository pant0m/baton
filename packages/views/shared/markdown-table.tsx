import { Dialog, IconButton, MaximizeIcon } from "@baton/ui";
import { Children, isValidElement, useMemo, useState, type ReactElement, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import { plainText, type MarkdownElement } from "./markdown-text";
import { TableExplorer, type ExplorerAlign, type ExplorerColumn, type ExplorerRow } from "./table-explorer";

type RenderedElement = ReactElement<{ children?: ReactNode }>;

const alignments: Partial<Record<string, ExplorerAlign>> = { left: "start", center: "center", right: "end" };

function childElements(node: MarkdownElement): MarkdownElement[] {
  return node.children.filter((child): child is MarkdownElement => child.type === "element");
}

function renderedElements(children: ReactNode): RenderedElement[] {
  return Children.toArray(children).filter((child): child is RenderedElement => isValidElement(child));
}

/**
 * The columns and body rows of a GFM table. Cells keep their rendered content (links, code, mentions) for display
 * and their plain text for sorting and filtering.
 */
export function markdownTableModel(node: MarkdownElement | undefined, children: ReactNode): {
  columns: ExplorerColumn[];
  rows: ExplorerRow[];
} {
  const isSection = (tag: unknown) => tag === "thead" || tag === "tbody";
  const isCell = (tag: unknown) => tag === "th" || tag === "td";
  const source = (node ? childElements(node) : []).filter(section => isSection(section.tagName)).flatMap(section =>
    childElements(section).filter(row => row.tagName === "tr")
      .map(row => ({ head: section.tagName === "thead", cells: childElements(row).filter(cell => isCell(cell.tagName)) })));
  const rendered = renderedElements(children).filter(section => isSection(section.type)).flatMap(section =>
    renderedElements(section.props.children).filter(row => row.type === "tr")
      .map(row => renderedElements(row.props.children).filter(cell => isCell(cell.type))));
  // The rendered tree mirrors the source table; if it ever does not, cells fall back to their text.
  const mirrored = rendered.length === source.length && rendered.every((cells, i) => cells.length === source[i]!.cells.length);
  const columns = (source.find(row => row.head)?.cells ?? []).map(cell => ({
    label: plainText(cell).trim(),
    align: typeof cell.properties.align === "string" ? alignments[cell.properties.align] : undefined,
  }));
  const rows = source.flatMap((row, rowIndex) => row.head ? [] : [{
    texts: row.cells.map(cell => plainText(cell).trim()),
    cells: row.cells.map((cell, cellIndex): ReactNode => mirrored ? rendered[rowIndex]![cellIndex]!.props.children : plainText(cell)),
  }]).map((row, index) => ({ ...row, index }));
  return { columns, rows };
}

function MarkdownTableDialog({ node, children, onClose }: { node?: MarkdownElement; children: ReactNode; onClose: () => void }) {
  const { columns, rows } = useMemo(() => markdownTableModel(node, children), [node, children]);
  // The portal keeps the Markdown container's descendant styles off the dialog's table.
  return createPortal(
    <Dialog title={t("richMediaTableTitle")} size="xl" onClose={onClose} closeLabel={t("close")}>
      <TableExplorer label={t("richMediaTableTitle")} columns={columns} rows={rows} />
    </Dialog>,
    document.body,
  );
}

/** A GFM table with a hover and focus button that opens it in a dialog for sorting, filtering and copying. */
export function MarkdownTable({ node, children }: { node?: MarkdownElement; children?: ReactNode }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div className="group/table relative w-fit max-w-full">
      <div className="overflow-x-auto"><table>{children}</table></div>
      <IconButton size="sm" variant="secondary" aria-label={t("richMediaTableExpand")} title={t("richMediaTableExpand")}
        onClick={() => setExpanded(true)}
        className="absolute top-3 right-1 bg-surface/90 opacity-0 shadow-(--shadow-card) transition-opacity group-hover/table:opacity-100
          focus-visible:opacity-100 motion-reduce:transition-none">
        <MaximizeIcon />
      </IconButton>
      {expanded && <MarkdownTableDialog node={node} onClose={() => setExpanded(false)}>{children}</MarkdownTableDialog>}
    </div>
  );
}
