"use client";

import {
  CARD_PROPERTY_KEYS,
  type CardPropertyKey,
  type IssueGroupBy,
  type IssueSortBy,
  type IssueSortDir,
  type IssueSwimlaneBy,
  type IssueView,
} from "@baton/core";
import { Button, Checkbox, popoverEnterClassName, Select } from "@baton/ui";
import { useEffect, useId, useRef } from "react";
import { t, type MessageKey } from "../i18n";

const LAYOUT_OPTIONS: readonly { value: IssueView; label: MessageKey }[] = [
  { value: "board", label: "issueBoardView" },
  { value: "list", label: "issueListView" },
  { value: "table", label: "issueTableView" },
  { value: "swimlane", label: "issueSwimlaneView" },
  { value: "gantt", label: "issueGanttView" },
];

const GROUP_OPTIONS: readonly { value: IssueGroupBy; label: MessageKey }[] = [
  { value: "status", label: "issueGroupByStatus" },
  { value: "assignee", label: "issueGroupByAssignee" },
  { value: "priority", label: "issueGroupByPriority" },
  { value: "project", label: "issueGroupByProject" },
  { value: "none", label: "issueGroupByNone" },
];

const SWIMLANE_OPTIONS: readonly { value: IssueSwimlaneBy; label: MessageKey }[] = [
  { value: "parent", label: "issueGroupByParent" },
  { value: "assignee", label: "issueGroupByAssignee" },
  { value: "priority", label: "issueGroupByPriority" },
  { value: "project", label: "issueGroupByProject" },
];

const SORT_OPTIONS: readonly { value: IssueSortBy; label: MessageKey }[] = [
  { value: "position", label: "issueSortPosition" },
  { value: "updated", label: "updatedAt" },
  { value: "created", label: "createdAt" },
  { value: "priority", label: "issueSortPriority" },
  { value: "number", label: "issueSortNumber" },
];

const CARD_PROP_LABELS: Record<CardPropertyKey, MessageKey> = {
  priority: "cardPropPriority",
  description: "cardPropDescription",
  assignee: "cardPropAssignee",
  updatedAt: "updatedAt",
  startDate: "cardPropStartDate",
  dueDate: "cardPropDueDate",
  project: "cardPropProject",
  labels: "cardPropLabels",
  subtasks: "cardPropSubtasks",
  pr: "cardPropPr",
};

export function IssueDisplayPopover({
  triggerRef,
  view,
  groupBy,
  swimlaneBy,
  sortBy,
  sortDir,
  includeSubtasks,
  statusKeys,
  hiddenColumns,
  cardProperties,
  issueProperties = [],
  propertyColumns = [],
  statusName,
  onSetView,
  onSetGroupBy,
  onSetSwimlaneBy,
  onSetSort,
  onSetIncludeSubtasks,
  onToggleColumn,
  onToggleCardProperty,
  onTogglePropertyColumn,
  onClose,
}: {
  triggerRef: React.RefObject<HTMLButtonElement | null>;
  view: IssueView;
  groupBy: IssueGroupBy;
  swimlaneBy: IssueSwimlaneBy;
  sortBy: IssueSortBy;
  sortDir: IssueSortDir;
  includeSubtasks: boolean;
  statusKeys: readonly string[];
  hiddenColumns: readonly string[];
  cardProperties: readonly CardPropertyKey[];
  /** Active workspace issue properties the table can show as columns. */
  issueProperties?: readonly { id: string; name: string }[];
  propertyColumns?: readonly string[];
  statusName: (key: string) => string;
  onSetView: (view: IssueView) => void;
  onSetGroupBy: (groupBy: IssueGroupBy) => void;
  onSetSwimlaneBy: (swimlaneBy: IssueSwimlaneBy) => void;
  onSetSort: (sortBy: IssueSortBy, sortDir?: IssueSortDir) => void;
  onSetIncludeSubtasks: (include: boolean) => void;
  onToggleColumn: (statusKey: string) => void;
  onToggleCardProperty: (prop: CardPropertyKey) => void;
  onTogglePropertyColumn?: (propertyId: string) => void;
  onClose: () => void;
}) {
  const panelRef = useRef<HTMLDivElement>(null);
  const propertyColumnsLabel = useId();

  useEffect(() => {
    function onPointerDown(event: MouseEvent) {
      if (event.target instanceof Node && !panelRef.current?.contains(event.target) && !triggerRef.current?.contains(event.target)) {
        onClose();
      }
    }
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") {
        event.preventDefault();
        onClose();
        triggerRef.current?.focus();
      }
    }
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [onClose, triggerRef]);

  return (
    <div
      ref={panelRef}
      role="dialog"
      aria-label={t("issueDisplayButton")}
      data-display-popover=""
      className={`absolute right-0 top-full z-40 mt-1.5 grid w-80 max-w-[calc(100vw-2rem)] max-h-[min(34rem,80dvh)] gap-3.5 overflow-y-auto rounded-panel border border-divider bg-surface p-3.5 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-right" })}`}
    >
      <div className="grid gap-1.5">
        <span className="text-caption font-semibold text-muted">{t("issueDisplayLayout")}</span>
        <div className="grid grid-cols-5 gap-1">
          {LAYOUT_OPTIONS.map(option => {
            const active = view === option.value;
            return (
              <button
                key={option.value}
                type="button"
                aria-pressed={active}
                onClick={() => onSetView(option.value)}
                className={`cursor-pointer rounded-control border px-1.5 py-1.5 text-center text-dense font-medium transition-colors ${
                  active
                    ? "border-action bg-info-surface text-info-ink"
                    : "border-divider bg-surface-subtle/50 text-muted hover:border-border-strong hover:text-ink"
                }`}
              >
                {t(option.label)}
              </button>
            );
          })}
        </div>
      </div>

      <div className="grid gap-2 border-t border-divider/80 pt-3">
        {view === "swimlane" ? (
          <label className="flex items-center justify-between gap-2 text-control">
            <span className="shrink-0 whitespace-nowrap text-muted">{t("issueDisplaySwimlaneBy")}</span>
            <Select
              aria-label={t("issueDisplaySwimlaneBy")}
              className="h-7! w-36! py-0! text-control"
              value={swimlaneBy}
              onChange={event => onSetSwimlaneBy(event.currentTarget.value as IssueSwimlaneBy)}
            >
              {SWIMLANE_OPTIONS.map(opt => (
                <option key={opt.value} value={opt.value}>{t(opt.label)}</option>
              ))}
            </Select>
          </label>
        ) : (
          <label className="flex items-center justify-between gap-2 text-control">
            <span className="shrink-0 whitespace-nowrap text-muted">{t("issueDisplayGroupBy")}</span>
            <Select
              aria-label={t("issueDisplayGroupBy")}
              className="h-7! w-36! py-0! text-control"
              value={groupBy}
              onChange={event => onSetGroupBy(event.currentTarget.value as IssueGroupBy)}
            >
              {GROUP_OPTIONS.map(opt => (
                <option key={opt.value} value={opt.value}>{t(opt.label)}</option>
              ))}
            </Select>
          </label>
        )}

        <div className="flex items-center justify-between gap-2 text-control">
          <span className="shrink-0 whitespace-nowrap text-muted">{t("issueDisplaySortBy")}</span>
          <div className="flex items-center gap-1.5">
            <Select
              aria-label={t("issueDisplaySortBy")}
              className="h-7! w-28! py-0! text-control"
              value={sortBy}
              onChange={event => onSetSort(event.currentTarget.value as IssueSortBy)}
            >
              {SORT_OPTIONS.map(opt => (
                <option key={opt.value} value={opt.value}>{t(opt.label)}</option>
              ))}
            </Select>
            {sortBy !== "position" && (
              <Button
                variant="secondary"
                size="sm"
                className="h-7! min-h-0! px-2!"
                onClick={() => onSetSort(sortBy, sortDir === "asc" ? "desc" : "asc")}
              >
                {t(sortDir === "asc" ? "issueDisplaySortAsc" : "issueDisplaySortDesc")}
              </Button>
            )}
          </div>
        </div>

        <label className="flex cursor-pointer items-center justify-between gap-2 pt-0.5 text-control">
          <span className="text-muted">{t("issueDisplayShowSubtasks")}</span>
          <Checkbox
            aria-label={t("issueDisplayShowSubtasks")}
            checked={includeSubtasks}
            onChange={event => onSetIncludeSubtasks(event.currentTarget.checked)}
          />
        </label>
      </div>

      {statusKeys.length > 0 && (
        <div className="grid gap-1.5 border-t border-divider/80 pt-3">
          <span className="text-caption font-semibold text-muted">{t("issueDisplayColumns")}</span>
          <div className="flex flex-wrap gap-1.5">
            {statusKeys.map(key => {
              const shown = !hiddenColumns.includes(key);
              return (
                <button
                  key={key}
                  type="button"
                  aria-pressed={shown}
                  onClick={() => onToggleColumn(key)}
                  className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-dense font-medium transition-colors ${
                    shown
                      ? "border-border-strong bg-surface-subtle text-ink"
                      : "border-divider bg-surface text-muted/70 line-through"
                  }`}
                >
                  {statusName(key)}
                </button>
              );
            })}
          </div>
        </div>
      )}

      {view === "table" && issueProperties.length > 0 && onTogglePropertyColumn && (
        <div role="group" aria-labelledby={propertyColumnsLabel} className="grid gap-1.5 border-t border-divider/80 pt-3">
          <span id={propertyColumnsLabel} className="text-caption font-semibold text-muted">{t("issueDisplayPropertyColumns")}</span>
          <div className="flex flex-wrap gap-1.5">
            {issueProperties.map(property => {
              const shown = propertyColumns.includes(property.id);
              return (
                <button
                  key={property.id}
                  type="button"
                  aria-pressed={shown}
                  onClick={() => onTogglePropertyColumn(property.id)}
                  className={`max-w-full cursor-pointer truncate rounded-full border px-2.5 py-0.5 text-dense font-medium transition-colors ${
                    shown
                      ? "border-action/50 bg-info-surface text-info-ink"
                      : "border-divider bg-surface text-muted hover:border-border-strong"
                  }`}
                >
                  {property.name}
                </button>
              );
            })}
          </div>
        </div>
      )}

      <div className="grid gap-1.5 border-t border-divider/80 pt-3">
        <span className="text-caption font-semibold text-muted">{t("issueDisplayCardProperties")}</span>
        <div className="flex flex-wrap gap-1.5">
          {CARD_PROPERTY_KEYS.map(prop => {
            const enabled = cardProperties.includes(prop);
            return (
              <button
                key={prop}
                type="button"
                aria-pressed={enabled}
                onClick={() => onToggleCardProperty(prop)}
                className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-dense font-medium transition-colors ${
                  enabled
                    ? "border-action/50 bg-info-surface text-info-ink"
                    : "border-divider bg-surface text-muted hover:border-border-strong"
                }`}
              >
                {t(CARD_PROP_LABELS[prop])}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
