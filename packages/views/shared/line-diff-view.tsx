"use client";

import { Badge } from "@baton/ui";
import { Fragment, useId, useMemo, useState } from "react";
import { t } from "../i18n";
import { diffLines, diffSegments, diffStats, numberDiffLines, type NumberedDiffLine } from "./line-diff";

const lineTones = {
  added: "bg-success-surface text-success-ink",
  removed: "bg-danger-surface text-danger-ink",
  same: "text-ink",
} as const;

const markers = { added: "+", removed: "-", same: "" } as const;

function lineKey(line: NumberedDiffLine) {
  return line.kind === "added" ? `a${line.newNumber}` : `${line.kind[0]}${line.oldNumber}`;
}

function DiffRow({ line }: { line: NumberedDiffLine }) {
  const gutter = `w-9 shrink-0 select-none px-1.5 text-right tabular-nums ${line.kind === "same" ? "text-muted" : ""}`;
  return (
    <div className={`flex items-start ${lineTones[line.kind]}`}>
      <span aria-hidden="true" className={gutter}>{line.oldNumber ?? ""}</span>
      <span aria-hidden="true" className={gutter}>{line.newNumber ?? ""}</span>
      <span aria-hidden="true" className="w-4 shrink-0 select-none text-center">{markers[line.kind]}</span>
      {line.kind !== "same" && (
        <span className="sr-only">{t(line.kind === "added" ? "revisionDiffAddedLine" : "revisionDiffRemovedLine")}</span>
      )}
      <span className="min-w-0 flex-1 pr-3 whitespace-pre-wrap wrap-anywhere">{line.text || "\u00a0"}</span>
    </div>
  );
}

/** A unified line diff from `before` to `after`; long unchanged runs collapse until expanded. */
export function LineDiffView({ title, path = false, annotation, before, after }: {
  title: string;
  /** The title is a file path. */
  path?: boolean;
  /** A short status shown beside the title, such as a file being new or deleted. */
  annotation?: string;
  before: string;
  after: string;
}) {
  const lines = useMemo(() => numberDiffLines(diffLines(before, after)), [before, after]);
  const segments = useMemo(() => diffSegments(lines), [lines]);
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(() => new Set());
  const { added, removed } = diffStats(lines);
  const changed = added > 0 || removed > 0;
  const heading = useId();

  return (
    <section aria-labelledby={heading} className="grid min-w-0 gap-1.5">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-1.5">
          <h3 id={heading} className={`min-w-0 truncate text-caption font-semibold text-ink ${path ? "font-mono" : ""}`}>{title}</h3>
          {annotation && <Badge tone="neutral">{annotation}</Badge>}
        </span>
        {changed ? (
          <span className="text-caption">
            <span className="sr-only">{t("revisionDiffStats", { added, removed })}</span>
            <span aria-hidden="true" className="flex gap-2 font-mono tabular-nums">
              <span className="text-success-ink">+{added}</span>
              <span className="text-danger-ink">-{removed}</span>
            </span>
          </span>
        ) : (
          <span className="text-caption text-muted">{t("revisionDiffUnchanged")}</span>
        )}
      </div>
      {changed && (
        <div className="overflow-hidden rounded-control border border-divider bg-canvas py-1 font-mono text-caption">
          {segments.map(segment => segment.kind === "gap" && !expanded.has(segment.start) ? (
            <button
              key={`gap-${segment.start}`}
              type="button"
              onClick={() => setExpanded(current => new Set(current).add(segment.start))}
              className="block w-full cursor-pointer bg-surface-subtle px-3 py-0.5 text-left font-sans text-caption text-muted hover:text-ink"
            >
              {t("revisionDiffExpand", { count: segment.lines.length })}
            </button>
          ) : (
            <Fragment key={`lines-${lineKey(segment.lines[0]!)}`}>
              {segment.lines.map(line => <DiffRow key={lineKey(line)} line={line} />)}
            </Fragment>
          ))}
        </div>
      )}
    </section>
  );
}
