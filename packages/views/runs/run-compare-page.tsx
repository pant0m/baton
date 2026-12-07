"use client";

import {
  paths,
  runCompareQueryOptions,
  runsQueryOptions,
  type Agent,
  type Run,
  type RunCompareSide,
  type RunCompareToolDiffItem,
} from "@baton/core";
import {
  Badge,
  Button,
  DataTable,
  EmptyState,
  Field,
  SegmentedControl,
  Select,
  TableBody,
  TableCell,
  TableHead,
  TableHeaderCell,
  TableRow,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { formatCount, t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { agentName, useWorkspaceAgents } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import { formatRunCost, formatRunDuration, RunStatusBadge, runTriggerLabel } from "./run-display";
import { RunEvidenceBadge } from "../shared/run-evidence";

type CompareView = "metrics" | "tools";

function formatShortRunId(id: string): string {
  return id.length > 12 ? id.slice(0, 12) : id;
}

function formatRunOption(run: Run, agents?: readonly Agent[]): string {
  const parts = [
    formatShortRunId(run.id),
    agentName(run.agentId, agents),
    runTriggerLabel(run.triggerKind),
  ];
  if (run.routeIndex > 0) {
    parts.push(t("runCompareRouteHopNoReason", { hop: run.routeIndex }));
  }
  return parts.join(" · ");
}

function formatEngineModel(side: RunCompareSide): string {
  const cli = side.cliKind || "—";
  const model = side.model || t("runContextModelDefault");
  return `${cli} · ${model}`;
}

function formatRoute(side: RunCompareSide): string {
  if (side.routeIndex > 0 || side.routeReason) {
    return side.routeReason
      ? t("runCompareRouteHop", { hop: side.routeIndex, reason: side.routeReason })
      : t("runCompareRouteHopNoReason", { hop: side.routeIndex });
  }
  return t("runCompareRoutePrimary");
}

function formatVerification(side: RunCompareSide): string {
  if (side.verificationTotal === 0) return t("runCompareNoVerification");
  return `${side.verificationPassed}/${side.verificationTotal}`;
}

function formatDiffStats(side: RunCompareSide): string {
  return `+${side.diffAdditions} / -${side.diffDeletions} · ${t("runCompareDiffFiles", { count: side.diffFiles })}`;
}

function formatSignedDuration(deltaMs: number): string {
  if (deltaMs === 0) return formatRunDuration(0);
  const sign = deltaMs > 0 ? "+" : "-";
  return `${sign}${formatRunDuration(Math.abs(deltaMs))}`;
}

function formatSignedCount(delta: number): string {
  if (delta === 0) return "0";
  const sign = delta > 0 ? "+" : "-";
  return `${sign}${formatCount(Math.abs(delta))}`;
}

function formatSignedCost(delta: number | null): string {
  if (delta === null) return "—";
  if (delta === 0) return "$0.0000";
  const sign = delta > 0 ? "+" : "-";
  return `${sign}$${Math.abs(delta).toFixed(4)}`;
}

function deltaToneClass(delta: number | null): string {
  if (delta === null || delta === 0) return "text-muted";
  return delta > 0 ? "text-warning-ink font-medium" : "text-success-ink font-medium";
}

function ToolDiffList({
  items,
  truncated,
}: {
  items: readonly RunCompareToolDiffItem[];
  truncated: boolean;
}) {
  const counts = useMemo(() => {
    let same = 0;
    let added = 0;
    let removed = 0;
    for (const item of items) {
      if (item.op === "added") added++;
      else if (item.op === "removed") removed++;
      else same++;
    }
    return { same, added, removed };
  }, [items]);

  return (
    <section className="grid gap-3 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-heading font-semibold tracking-tight">{t("runCompareToolDiffTitle")}</h2>
        <span className="text-caption tabular-nums text-muted">
          {t("runCompareToolDiffSummary", counts)}
        </span>
      </div>
      {truncated && (
        <p role="status" className="rounded-control border border-warning-ink/20 bg-warning-surface px-3 py-2 text-caption text-warning-ink">
          {t("runCompareToolDiffTruncated")}
        </p>
      )}
      {items.length === 0 ? (
        <p className="py-4 text-center text-control text-muted">{t("runCompareToolDiffEmpty")}</p>
      ) : (
        <ol className="grid gap-1.5" aria-label={t("runCompareToolDiffTitle")}>
          {items.map((item, index) => {
            const isAdded = item.op === "added";
            const isRemoved = item.op === "removed";
            const rowClasses = isAdded
              ? "border-success-ink/20 bg-success-surface/60 text-success-ink"
              : isRemoved
                ? "border-danger-ink/20 bg-danger-surface/60 text-danger-ink"
                : "border-divider bg-canvas text-ink";
            const marker = isAdded ? "+" : isRemoved ? "-" : "=";
            const opLabel = isAdded
              ? t("runCompareToolOpAdded")
              : isRemoved
                ? t("runCompareToolOpRemoved")
                : t("runCompareToolOpSame");
            const badgeTone = isAdded ? "success" : isRemoved ? "danger" : "neutral";
            return (
              <li
                key={`${index}:${item.op}:${item.tool}`}
                data-diff-op={item.op}
                className={`flex items-center justify-between gap-3 rounded-control border px-3 py-2 text-caption ${rowClasses}`}
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <span className="w-6 shrink-0 text-right font-mono text-dense opacity-70 tabular-nums">
                    {index + 1}
                  </span>
                  <span aria-hidden="true" className="w-4 shrink-0 text-center font-mono font-semibold">
                    {marker}
                  </span>
                  <code className="truncate font-mono text-control">{item.tool}</code>
                </div>
                <Badge tone={badgeTone}>{opLabel}</Badge>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

export function RunComparePage({ leftRunId, rightRunId }: { leftRunId?: string; rightRunId?: string }) {
  useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const { replace } = useNavigation();

  const [left, setLeft] = useState(leftRunId ?? "");
  const [right, setRight] = useState(rightRunId ?? "");
  const [view, setView] = useState<CompareView>("metrics");

  useEffect(() => {
    setLeft(leftRunId ?? "");
  }, [leftRunId]);

  useEffect(() => {
    setRight(rightRunId ?? "");
  }, [rightRunId]);

  const runsQuery = useQuery(runsQueryOptions(api, workspace.id, { limit: 50 }));
  const agentsQuery = useWorkspaceAgents();
  const canCompare = Boolean(left && right);
  const compareQuery = useQuery({
    ...runCompareQueryOptions(api, workspace.id, left, right),
    enabled: canCompare,
  });

  const runs = useMemo(() => runsQuery.data?.runs ?? [], [runsQuery.data]);
  const runIds = useMemo(() => new Set(runs.map(item => item.id)), [runs]);

  function updateSelection(nextLeft: string, nextRight: string) {
    setLeft(nextLeft);
    setRight(nextRight);
    replace(paths.runCompare(workspace.slug, nextLeft || undefined, nextRight || undefined));
  }

  const compare = compareQuery.data;

  return (
    <div className="mx-auto grid max-w-7xl min-w-0 gap-5">
      <header className="grid gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) md:p-5">
        <div className="grid gap-1">
          <h1 className="text-title font-semibold tracking-tight">{t("runCompareTitle")}</h1>
          <p className="text-[13.5px] text-muted">{t("runCompareIntro")}</p>
        </div>

        <div className="grid items-end gap-3 md:grid-cols-[1fr_auto_1fr]">
          <Field label={t("runCompareLeftLabel")}>
            {props => (
              <Select
                {...props}
                value={left}
                onChange={event => updateSelection(event.currentTarget.value, right)}
              >
                <option value="">{t("runCompareSelectPlaceholder")}</option>
                {left && !runIds.has(left) && <option value={left}>{left}</option>}
                {runs.map(item => (
                  <option key={item.id} value={item.id}>
                    {formatRunOption(item, agentsQuery.data?.agents)}
                  </option>
                ))}
              </Select>
            )}
          </Field>

          <Button
            variant="secondary"
            size="md"
            disabled={!left && !right}
            onClick={() => updateSelection(right, left)}
          >
            {t("runCompareSwap")}
          </Button>

          <Field label={t("runCompareRightLabel")}>
            {props => (
              <Select
                {...props}
                value={right}
                onChange={event => updateSelection(left, event.currentTarget.value)}
              >
                <option value="">{t("runCompareSelectPlaceholder")}</option>
                {right && !runIds.has(right) && <option value={right}>{right}</option>}
                {runs.map(item => (
                  <option key={item.id} value={item.id}>
                    {formatRunOption(item, agentsQuery.data?.agents)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </div>

        <LoadFeedback
          queries={[
            ...(canCompare ? [compareQuery] : []),
            ...[runsQuery, agentsQuery].filter(query => query.isError),
          ]}
        />
      </header>

      {!canCompare && (
        <EmptyState
          title={t("runCompareEmptyTitle")}
          description={t("runCompareEmptyDesc")}
        />
      )}

      {compare && (
        <div className="grid min-w-0 gap-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <SegmentedControl
              label={t("runCompareViewLabel")}
              value={view}
              onChange={setView}
              options={[
                { value: "metrics", label: t("runCompareTabMetrics") },
                { value: "tools", label: t("runCompareTabTools"), count: compare.toolDiff.length },
              ]}
            />
            <div className="flex flex-wrap items-center gap-3 text-caption">
              <NavigationLink href={paths.run(workspace.slug, compare.left.runId)}>
                {t("runCompareLeftColumn")} · {formatShortRunId(compare.left.runId)}
              </NavigationLink>
              <NavigationLink href={paths.run(workspace.slug, compare.right.runId)}>
                {t("runCompareRightColumn")} · {formatShortRunId(compare.right.runId)}
              </NavigationLink>
            </div>
          </div>

          {view === "metrics" ? (
            <>
              <DataTable aria-label={t("runCompareTitle")} className="max-sm:[&_td]:px-2.5 max-sm:[&_th]:px-2.5">
                <TableHead>
                  <TableHeaderCell>{t("runCompareMetric")}</TableHeaderCell>
                  <TableHeaderCell className="whitespace-normal">
                    <span className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5">
                      <span>{t("runCompareLeftColumn")}</span>
                      <code className="font-mono text-dense text-ink">{formatShortRunId(compare.left.runId)}</code>
                    </span>
                  </TableHeaderCell>
                  <TableHeaderCell className="whitespace-normal">
                    <span className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5">
                      <span>{t("runCompareRightColumn")}</span>
                      <code className="font-mono text-dense text-ink">{formatShortRunId(compare.right.runId)}</code>
                    </span>
                  </TableHeaderCell>
                  <TableHeaderCell align="end">{t("runCompareDeltaColumn")}</TableHeaderCell>
                </TableHead>
                <TableBody>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowStatus")}</TableHeaderCell>
                    <TableCell><RunStatusBadge status={compare.left.status} /></TableCell>
                    <TableCell><RunStatusBadge status={compare.right.status} /></TableCell>
                    <TableCell align="end" className="text-muted">—</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowEvidence")}</TableHeaderCell>
                    <TableCell>{compare.left.evidence ? <RunEvidenceBadge evidence={compare.left.evidence} className="max-w-full shrink whitespace-normal" /> : "—"}</TableCell>
                    <TableCell>{compare.right.evidence ? <RunEvidenceBadge evidence={compare.right.evidence} className="max-w-full shrink whitespace-normal" /> : "—"}</TableCell>
                    <TableCell align="end" className="text-muted">—</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowEngineModel")}</TableHeaderCell>
                    <TableCell className="wrap-anywhere">{formatEngineModel(compare.left)}</TableCell>
                    <TableCell className="wrap-anywhere">{formatEngineModel(compare.right)}</TableCell>
                    <TableCell align="end" className="text-muted">—</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowRoute")}</TableHeaderCell>
                    <TableCell className="wrap-anywhere">{formatRoute(compare.left)}</TableCell>
                    <TableCell className="wrap-anywhere">{formatRoute(compare.right)}</TableCell>
                    <TableCell align="end" className="text-muted">—</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowDuration")}</TableHeaderCell>
                    <TableCell className="tabular-nums">{formatRunDuration(compare.left.durationMs)}</TableCell>
                    <TableCell className="tabular-nums">{formatRunDuration(compare.right.durationMs)}</TableCell>
                    <TableCell numeric className={deltaToneClass(compare.deltas.durationMs)}>
                      {formatSignedDuration(compare.deltas.durationMs)}
                    </TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowTokens")}</TableHeaderCell>
                    <TableCell className="tabular-nums">{formatCount(compare.left.totalTokens)}</TableCell>
                    <TableCell className="tabular-nums">{formatCount(compare.right.totalTokens)}</TableCell>
                    <TableCell numeric className={deltaToneClass(compare.deltas.totalTokens)}>
                      {formatSignedCount(compare.deltas.totalTokens)}
                    </TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowCost")}</TableHeaderCell>
                    <TableCell className="tabular-nums">{formatRunCost(compare.left.costUsd)}</TableCell>
                    <TableCell className="tabular-nums">{formatRunCost(compare.right.costUsd)}</TableCell>
                    <TableCell numeric className={deltaToneClass(compare.deltas.costUsd)}>
                      {formatSignedCost(compare.deltas.costUsd)}
                    </TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowTools")}</TableHeaderCell>
                    <TableCell className="tabular-nums">{formatCount(compare.left.toolCallCount)}</TableCell>
                    <TableCell className="tabular-nums">{formatCount(compare.right.toolCallCount)}</TableCell>
                    <TableCell numeric className={deltaToneClass(compare.deltas.toolCallCount)}>
                      {formatSignedCount(compare.deltas.toolCallCount)}
                    </TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowErrors")}</TableHeaderCell>
                    <TableCell className="tabular-nums">{formatCount(compare.left.errorCount)}</TableCell>
                    <TableCell className="tabular-nums">{formatCount(compare.right.errorCount)}</TableCell>
                    <TableCell numeric className={deltaToneClass(compare.right.errorCount - compare.left.errorCount)}>
                      {formatSignedCount(compare.right.errorCount - compare.left.errorCount)}
                    </TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowVerification")}</TableHeaderCell>
                    <TableCell className="tabular-nums">{formatVerification(compare.left)}</TableCell>
                    <TableCell className="tabular-nums">{formatVerification(compare.right)}</TableCell>
                    <TableCell align="end" className="text-muted">—</TableCell>
                  </TableRow>
                  <TableRow>
                    <TableHeaderCell scope="row">{t("runCompareRowDiff")}</TableHeaderCell>
                    <TableCell className="font-mono text-caption tabular-nums">{formatDiffStats(compare.left)}</TableCell>
                    <TableCell className="font-mono text-caption tabular-nums">{formatDiffStats(compare.right)}</TableCell>
                    <TableCell align="end" className="text-muted">—</TableCell>
                  </TableRow>
                </TableBody>
              </DataTable>

              <section className="grid gap-3">
                <h2 className="text-heading font-semibold tracking-tight">{t("runCompareOutputsTitle")}</h2>
                <div className="grid gap-4 md:grid-cols-2">
                  <div className="grid min-w-0 content-start gap-2 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
                    <div className="flex items-center justify-between gap-2">
                      <h3 className="text-body font-semibold text-ink">{t("runCompareLeftOutput")}</h3>
                      <NavigationLink className="text-caption" href={paths.run(workspace.slug, compare.left.runId)}>
                        {t("runCompareOpenRun")}
                      </NavigationLink>
                    </div>
                    {compare.left.finalText ? (
                      <pre className="max-h-96 overflow-auto rounded-control border border-divider bg-canvas p-3 text-caption whitespace-pre-wrap wrap-anywhere text-ink">
                        {compare.left.finalText}
                      </pre>
                    ) : (
                      <p className="text-caption text-muted">{t("runCompareOutputEmpty")}</p>
                    )}
                  </div>
                  <div className="grid min-w-0 content-start gap-2 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card)">
                    <div className="flex items-center justify-between gap-2">
                      <h3 className="text-body font-semibold text-ink">{t("runCompareRightOutput")}</h3>
                      <NavigationLink className="text-caption" href={paths.run(workspace.slug, compare.right.runId)}>
                        {t("runCompareOpenRun")}
                      </NavigationLink>
                    </div>
                    {compare.right.finalText ? (
                      <pre className="max-h-96 overflow-auto rounded-control border border-divider bg-canvas p-3 text-caption whitespace-pre-wrap wrap-anywhere text-ink">
                        {compare.right.finalText}
                      </pre>
                    ) : (
                      <p className="text-caption text-muted">{t("runCompareOutputEmpty")}</p>
                    )}
                  </div>
                </div>
              </section>
            </>
          ) : (
            <ToolDiffList
              items={compare.toolDiff}
              truncated={compare.left.toolSequenceTruncated || compare.right.toolSequenceTruncated}
            />
          )}
        </div>
      )}
    </div>
  );
}
