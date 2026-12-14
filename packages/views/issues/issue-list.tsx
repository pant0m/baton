"use client";

import type { Agent, Issue, Member, ProjectListItem, ResolvedIssueWorkflow, Status } from "@baton/core";
import { Button, Callout, Checkbox } from "@baton/ui";
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useIsGuest } from "../platform/workspace-guard";
import { BatchActionToolbar, type BatchOutcomeBanner } from "./batch-action-toolbar";

export { BatchActionToolbar } from "./batch-action-toolbar";

export interface IssueBatchSelectionContextValue {
  isSelected: (id: string) => boolean;
  toggleIssue: (id: string, shiftKey: boolean) => void;
  hasSelection: boolean;
}

const IssueBatchSelectionContext = createContext<IssueBatchSelectionContextValue | null>(null);

export function useIssueBatchSelection() {
  return useContext(IssueBatchSelectionContext);
}

export function IssueList({
  filterResetKey = "",
  visibleIssueIds = [],
  showSelectAllBar = true,
  findIssueById,
  resolveWorkflow,
  statuses = [],
  statusName = key => key,
  members = [],
  agents,
  projects = [],
  children,
}: {
  filterResetKey?: string;
  visibleIssueIds?: readonly string[];
  showSelectAllBar?: boolean;
  findIssueById: (id: string) => Issue | undefined;
  resolveWorkflow: (issue: Issue) => ResolvedIssueWorkflow;
  statuses?: readonly Status[];
  statusName?: (key: string) => string;
  members?: readonly Member[];
  agents?: readonly Agent[];
  projects?: readonly ProjectListItem[];
  children: ReactNode;
}) {
  // Batch edits are for members; a guest changes issues one at a time.
  const guest = useIsGuest();
  const [selectedSet, setSelectedSet] = useState<ReadonlySet<string>>(() => new Set());
  const [lastClickedId, setLastClickedId] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<BatchOutcomeBanner | null>(null);

  useEffect(() => {
    setSelectedSet(prev => (prev.size === 0 ? prev : new Set()));
    setLastClickedId(null);
    setOutcome(null);
  }, [filterResetKey]);

  const visibleSet = useMemo(() => new Set(visibleIssueIds), [visibleIssueIds]);

  const activeSelectedIds = useMemo(
    () => (visibleIssueIds.length > 0 ? visibleIssueIds.filter(id => selectedSet.has(id)) : [...selectedSet]),
    [selectedSet, visibleIssueIds],
  );

  const toggleIssue = useCallback(
    (id: string, shiftKey: boolean) => {
      setOutcome(null);
      setSelectedSet(prev => {
        const next = new Set(prev);
        if (shiftKey && lastClickedId && lastClickedId !== id) {
          const fromIdx = visibleIssueIds.indexOf(lastClickedId);
          const toIdx = visibleIssueIds.indexOf(id);
          if (fromIdx >= 0 && toIdx >= 0) {
            const start = Math.min(fromIdx, toIdx);
            const end = Math.max(fromIdx, toIdx);
            const shouldSelect = !prev.has(id);
            for (let i = start; i <= end; i += 1) {
              const rowId = visibleIssueIds[i];
              if (!rowId) continue;
              if (shouldSelect) next.add(rowId);
              else next.delete(rowId);
            }
            return next;
          }
        }
        if (next.has(id)) next.delete(id);
        else next.add(id);
        return next;
      });
      setLastClickedId(id);
    },
    [lastClickedId, visibleIssueIds],
  );

  const isSelected = useCallback(
    (id: string) => (visibleSet.size > 0 ? visibleSet.has(id) && selectedSet.has(id) : selectedSet.has(id)),
    [selectedSet, visibleSet],
  );

  const hasSelection = activeSelectedIds.length > 0;

  useEffect(() => {
    if (!hasSelection) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key !== "Escape" || event.defaultPrevented || event.isComposing) return;
      if (document.querySelector('dialog[open], [role="dialog"], [role="menu"], [data-issue-peek-drawer]')) return;
      const active = document.activeElement;
      if (active instanceof HTMLElement && active.matches("input:not([type='checkbox']), textarea, select, [contenteditable='true']")) return;
      event.preventDefault();
      setSelectedSet(new Set());
      setLastClickedId(null);
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [hasSelection]);

  const contextValue = useMemo<IssueBatchSelectionContextValue>(
    () => ({ isSelected, toggleIssue, hasSelection }),
    [hasSelection, isSelected, toggleIssue],
  );

  const allVisibleSelected =
    visibleIssueIds.length > 0 && visibleIssueIds.every(id => selectedSet.has(id));

  function handleSelectAll() {
    setOutcome(null);
    if (allVisibleSelected) {
      setSelectedSet(new Set());
      setLastClickedId(null);
    } else {
      setSelectedSet(new Set(visibleIssueIds));
    }
  }

  if (guest) {
    return (
      <div data-issue-list="" className="grid min-w-0 gap-3">
        <div className="grid min-w-0 gap-4">{children}</div>
      </div>
    );
  }

  return (
    <IssueBatchSelectionContext.Provider value={contextValue}>
      <div data-issue-list="" className="grid min-w-0 gap-3">
        {outcome && (
          <Callout tone={outcome.tone} role={outcome.tone === "warning" ? "alert" : "status"}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="min-w-0 wrap-anywhere">{outcome.message}</p>
              <Button variant="ghost" size="sm" onClick={() => setOutcome(null)}>
                {t("close")}
              </Button>
            </div>
          </Callout>
        )}

        {showSelectAllBar && visibleIssueIds.length > 0 && (
          <div className="flex items-center justify-between gap-2 rounded-control border border-divider/70 bg-surface px-3.5 py-1.5 text-caption text-muted">
            <label className="inline-flex cursor-pointer items-center gap-2 font-medium text-ink">
              <Checkbox
                aria-label={t("batchSelectAll")}
                checked={allVisibleSelected}
                onChange={handleSelectAll}
              />
              <span>{t("batchSelectAll")}</span>
            </label>
            {activeSelectedIds.length > 0 && (
              <span className="tabular-nums text-info-ink font-medium">
                {t("batchSelectedCount", { count: activeSelectedIds.length })}
              </span>
            )}
          </div>
        )}

        <div className="grid min-w-0 gap-4">{children}</div>

        <BatchActionToolbar
          selectedIds={activeSelectedIds}
          findIssueById={findIssueById}
          resolveWorkflow={resolveWorkflow}
          statuses={statuses}
          statusName={statusName}
          members={members}
          agents={agents}
          projects={projects}
          onClearSelection={() => {
            setSelectedSet(new Set());
            setLastClickedId(null);
          }}
          onCompleted={(result, banner) => {
            setOutcome(banner);
            if (result.skipped.length > 0) {
              const skippedIds = new Set(result.skipped.map(s => s.id));
              setSelectedSet(prev => new Set([...prev].filter(id => skippedIds.has(id))));
            } else {
              setSelectedSet(new Set());
              setLastClickedId(null);
            }
          }}
        />
      </div>
    </IssueBatchSelectionContext.Provider>
  );
}
