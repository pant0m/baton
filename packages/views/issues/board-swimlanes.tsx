"use client";

import {
  boardColumnQueryOptions,
  buildParentSwimlanes,
  encodeActorKey,
  paths,
  type Agent,
  type BoardColumnFilters,
  type CardPropertyKey,
  type CreateIssueInput,
  type Issue,
  type IssueSwimlaneBy,
  type Member,
  type ParentSwimlaneGroup,
  type ProjectListItem,
} from "@baton/core";
import { Avatar, Badge, Button, Icon, PlusIcon, type BadgeTone } from "@baton/ui";
import { useDroppable } from "@dnd-kit/core";
import { SortableContext, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { useInfiniteQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useLayoutEffect, useMemo, useState, useSyncExternalStore, type CSSProperties } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findById, findMember } from "../shared/actor-directory";
import { LoadFeedback } from "../shared/load-feedback";
import { IssueCard, priorityTones, type MoveTarget } from "./issue-card";
import { actorLabel } from "./issue-display";
import { getFamilyTone, serializeCardSnapshot, useIssueFamilyContext } from "./issue-family-context";
import { issuePriorityLabel, priorities } from "./issue-priority";

export type MatrixQuickCreatePreset = {
  initialStatusKey: string;
  initialAssignee?: NonNullable<CreateIssueInput["assignee"]>;
  initialPriority?: CreateIssueInput["priority"];
  initialProjectId?: string;
  initialParent?: string;
};

type MatrixLane = {
  id: string;
  title: string;
  badgeTone?: BadgeTone;
  cardsByStatus: Readonly<Record<string, readonly Issue[]>>;
  totalCards: number;
  quickCreatePreset: Omit<MatrixQuickCreatePreset, "initialStatusKey">;
};

type IssuePageSlice = { issues: readonly Issue[] };

function StatusDot({ color }: { color?: string }) {
  return (
    <span
      aria-hidden="true"
      className={`inline-block size-2 shrink-0 rounded-full ring-2 ring-surface ${color ? "" : "bg-control-border"}`}
      style={color ? { backgroundColor: color } : undefined}
    />
  );
}

function SwimlaneColumnHeader({
  statusKey,
  filters,
  color,
  statusName,
  blocked,
}: {
  statusKey: string;
  filters: BoardColumnFilters;
  color?: string;
  statusName: (key: string) => string;
  blocked: boolean;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const query = useInfiniteQuery(boardColumnQueryOptions(api, wsId, statusKey, filters));
  const cards = query.data?.pages.flatMap(page => page.issues) ?? [];

  return (
    <div
      data-swimlane-header={statusKey}
      className={`grid min-w-[16rem] content-start gap-1.5 rounded-control border px-3 py-2 transition-colors ${
        blocked
          ? "border-warning-ink/25 bg-warning-surface"
          : "border-divider/80 bg-surface-subtle/75"
      }`}
    >
      <div className="flex min-w-0 items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <StatusDot color={color} />
          <h3 className="truncate text-control font-semibold text-ink">{statusName(statusKey)}</h3>
        </div>
        {query.data && (
          <span className="shrink-0 rounded-full bg-surface px-2 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-divider">
            {cards.length}{query.hasNextPage ? "+" : ""}
          </span>
        )}
      </div>
      <div className="empty:hidden">
        <LoadFeedback queries={[query]} />
      </div>
      {query.hasNextPage && (
        <Button
          variant="ghost"
          size="sm"
          className="h-6 min-h-0! w-full text-dense"
          loading={query.isFetchingNextPage}
          disabled={query.isFetching}
          onClick={() => { void query.fetchNextPage(); }}
        >
          {t("issueLoadMore")}
        </Button>
      )}
    </div>
  );
}

function SwimlaneCell({
  laneId,
  statusKey,
  cards,
  columnTotalCards,
  other,
  blocked,
  members,
  membersTruncated,
  agents,
  projects,
  cardProperties,
  statusName,
  destinations,
  onMove,
  onQuickCreate,
  onQuickPriority,
  onQuickUnassign,
  onCopyLink,
  onQuickDelete,
}: {
  laneId: string;
  statusKey: string;
  cards: readonly Issue[];
  columnTotalCards: number;
  other?: boolean;
  blocked: boolean;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects?: readonly ProjectListItem[];
  cardProperties?: readonly CardPropertyKey[];
  statusName: (key: string) => string;
  destinations: (issue: Issue) => string[];
  onMove: (issue: Issue, target: MoveTarget) => void;
  onQuickCreate?: () => void;
  onQuickPriority?: (issue: Issue, priority: Exclude<Issue["priority"], "unknown">) => void;
  onQuickUnassign?: (issue: Issue) => void;
  onCopyLink?: (issue: Issue) => void;
  onQuickDelete?: (issue: Issue) => void;
}) {
  const { setNodeRef, isOver } = useDroppable({
    id: `swimlane:${laneId}:status:${statusKey}`,
    disabled: blocked,
    data: {
      target: {
        statusKey,
        other,
        slot: { kind: columnTotalCards > 0 ? "end" : "top" },
      } satisfies MoveTarget,
    },
  });

  return (
    <div
      ref={setNodeRef}
      data-issue-column={statusKey}
      data-swimlane-cell={`${laneId}:${statusKey}`}
      className={`group/cell flex min-h-28 min-w-[16rem] flex-col gap-2 rounded-control border p-2 transition-colors ${
        blocked
          ? "border-warning-ink/25 bg-warning-surface/60"
          : isOver
            ? "border-action bg-info-surface/60 ring-1 ring-info-ink/20"
            : "border-divider/65 bg-canvas/45"
      }`}
    >
      {cards.length === 0 ? (
        <div className="flex flex-1 min-h-20 flex-col items-center justify-center gap-1.5 rounded-control border border-dashed border-divider/60 px-2 py-3 text-center text-dense text-muted/65">
          <span>{blocked ? t("issueCannotDrop") : t("swimlaneCellEmpty")}</span>
          {onQuickCreate && !blocked && (
            <button
              type="button"
              aria-label={t("issueQuickCreateInCell")}
              title={t("issueQuickCreateInCell")}
              onClick={onQuickCreate}
              className="inline-flex size-6 cursor-pointer items-center justify-center rounded-control border border-divider bg-surface text-muted opacity-70 transition-opacity hover:border-border-strong hover:text-ink group-hover/cell:opacity-100 focus-visible:opacity-100"
            >
              <PlusIcon />
            </button>
          )}
        </div>
      ) : (
        <>
          <SortableContext id={`swimlane:${laneId}:${statusKey}`} items={cards.map(c => c.id)} strategy={verticalListSortingStrategy}>
            <ul className="grid gap-2">
              {cards.map((issue, idx) => (
                <IssueCard
                  key={issue.id}
                  issue={issue}
                  inSwimlane
                  members={members}
                  membersTruncated={membersTruncated}
                  agents={agents}
                  projects={projects}
                  cardProperties={cardProperties}
                  statusName={statusName}
                  statuses={destinations(issue)}
                  blocked={blocked}
                  other={other}
                  previous={other ? undefined : cards[idx - 1]?.id}
                  next={other ? undefined : cards[idx + 1]?.id}
                  onMove={target => onMove(issue, target)}
                  onQuickPriority={onQuickPriority}
                  onQuickUnassign={onQuickUnassign}
                  onCopyLink={onCopyLink}
                  onQuickDelete={onQuickDelete}
                />
              ))}
            </ul>
          </SortableContext>
          {onQuickCreate && !blocked && (
            <button
              type="button"
              aria-label={t("issueQuickCreateInCell")}
              title={t("issueQuickCreateInCell")}
              onClick={onQuickCreate}
              className="mt-auto inline-flex h-6 w-full cursor-pointer items-center justify-center gap-1 rounded-control border border-dashed border-divider/80 text-dense text-muted opacity-0 transition-opacity hover:border-border-strong hover:bg-surface hover:text-ink group-hover/cell:opacity-100 focus-visible:opacity-100"
            >
              <PlusIcon />
            </button>
          )}
        </>
      )}
    </div>
  );
}

function SwimlaneRowSection({
  lane,
  statusKeys,
  otherSet,
  columnCounts,
  blockedStatus,
  collapsed,
  onToggleCollapse,
  members,
  membersTruncated,
  agents,
  projects,
  cardProperties,
  statusName,
  statusColor,
  destinations,
  onMove,
  onQuickCreate,
  onQuickPriority,
  onQuickUnassign,
  onCopyLink,
  onQuickDelete,
}: {
  lane: ParentSwimlaneGroup;
  statusKeys: readonly string[];
  otherSet: ReadonlySet<string>;
  columnCounts: Readonly<Record<string, number>>;
  blockedStatus: (statusKey: string, other: boolean) => boolean;
  collapsed: boolean;
  onToggleCollapse: () => void;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects?: readonly ProjectListItem[];
  cardProperties?: readonly CardPropertyKey[];
  statusName: (key: string) => string;
  statusColor: (key: string) => string | undefined;
  destinations: (issue: Issue) => string[];
  onMove: (issue: Issue, target: MoveTarget) => void;
  onQuickCreate?: (preset: MatrixQuickCreatePreset) => void;
  onQuickPriority?: (issue: Issue, priority: Exclude<Issue["priority"], "unknown">) => void;
  onQuickUnassign?: (issue: Issue) => void;
  onCopyLink?: (issue: Issue) => void;
  onQuickDelete?: (issue: Issue) => void;
}) {
  const { slug } = useWorkspace();
  const familyCtx = useIssueFamilyContext();
  const tone = lane.familyId ? getFamilyTone(lane.familyId) : null;
  const isFamilyHovered = Boolean(lane.familyId && familyCtx?.hoveredFamilyId === lane.familyId);

  const parent = lane.parent;
  const laneTitle = lane.kind === "standalone"
    ? t("swimlaneStandaloneTitle")
    : parent
      ? `${parent.identifier} · ${parent.title}`
      : t("swimlaneUnknownParentTitle");

  const parentAssignee = parent?.assignee ?? null;
  const parentAssigneeLabel = parentAssignee && (
    parentAssignee.type === "squad"
      ? t("issueSquadAssignee")
      : parentAssignee.type === "unknown"
        ? t("issueUnknownAssignee")
        : actorLabel(parentAssignee, members, membersTruncated, agents)
  );
  const assigneeAgent = parentAssignee?.type === "agent" ? findById(agents, parentAssignee.id) : undefined;
  const assigneeMember = parentAssignee?.type === "member" ? findMember(members, parentAssignee.id) : undefined;

  const sectionStyle: CSSProperties | undefined = tone
    ? {
      borderInlineStartWidth: "4px",
      borderInlineStartColor: tone.accent,
      ...(isFamilyHovered ? { boxShadow: `0 0 0 2px ${tone.ring}` } : {}),
    }
    : undefined;

  const gridTemplateStyle: CSSProperties = {
    gridTemplateColumns: `repeat(${Math.max(1, statusKeys.length)}, minmax(16rem, 1fr))`,
  };

  return (
    <section
      data-swimlane-id={lane.id}
      data-family-id={lane.familyId ?? undefined}
      aria-label={laneTitle}
      style={sectionStyle}
      onMouseEnter={lane.familyId ? () => familyCtx?.setHoveredFamilyId(lane.familyId) : undefined}
      onMouseLeave={lane.familyId ? () => familyCtx?.setHoveredFamilyId(null) : undefined}
      className="grid gap-2.5 rounded-panel border border-divider/85 bg-surface p-3 shadow-(--shadow-card) transition-shadow"
    >
      <header className="flex flex-wrap items-center justify-between gap-2.5 border-b border-divider/70 pb-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <button
            type="button"
            aria-expanded={!collapsed}
            aria-label={t(collapsed ? "swimlaneExpandLane" : "swimlaneCollapseLane", { name: laneTitle })}
            onClick={onToggleCollapse}
            className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            <Icon className={`size-3.5 transition-transform ${collapsed ? "-rotate-90" : ""}`}>
              <path d="m6 9 6 6 6-6" />
            </Icon>
          </button>

          {lane.kind === "parent" ? (
            parent ? (
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span
                  className="shrink-0 rounded-control px-2 py-0.5 font-mono text-caption font-semibold tabular-nums text-ink ring-1 ring-inset ring-divider"
                  style={tone ? { backgroundColor: tone.softBg, borderColor: tone.ring } : undefined}
                >
                  {parent.identifier}
                </span>
                <NavigationLink
                  variant="title"
                  href={paths.issue(slug, parent.identifier)}
                  className="truncate text-[14px] font-semibold text-ink"
                >
                  {parent.title}
                </NavigationLink>
              </div>
            ) : (
              <span className="text-control font-semibold text-muted">{t("swimlaneUnknownParentTitle")}</span>
            )
          ) : (
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <span className="text-[14px] font-semibold text-ink">{t("swimlaneStandaloneTitle")}</span>
              <span className="text-caption text-muted">{t("swimlaneStandaloneHint")}</span>
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {parent && (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-surface-subtle px-2.5 py-0.5 text-dense font-medium text-muted ring-1 ring-inset ring-divider">
              <StatusDot color={statusColor(parent.statusKey)} />
              <span>{t("swimlaneParentCurrentStatus", { status: statusName(parent.statusKey) })}</span>
            </span>
          )}
          {parent && parent.subIssueCount > 0 && (
            <Badge tone={parent.subIssueDoneCount >= parent.subIssueCount ? "success" : "info"}>
              {parent.subIssueDoneCount}/{parent.subIssueCount}
            </Badge>
          )}
          <Badge tone="neutral">{t("swimlaneVisibleCardsCount", { count: lane.totalCards })}</Badge>
          {parentAssignee && parentAssigneeLabel && parentAssigneeLabel !== t("issueMemberUnavailable") && (
            <span className="inline-flex items-center gap-1.5 text-caption text-muted">
              <Avatar
                name={parentAssigneeLabel}
                size="xs"
                kind={parentAssignee.type === "agent" ? "agent" : parentAssignee.type === "squad" ? "squad" : "member"}
                avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
                seed={parentAssignee.id}
                isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
              />
              <span className="max-w-28 truncate">{parentAssigneeLabel}</span>
            </span>
          )}
        </div>
      </header>

      {!collapsed && (
        <div className="grid items-stretch gap-3" style={gridTemplateStyle}>
          {statusKeys.map(statusKey => {
            const other = otherSet.has(statusKey);
            return (
              <SwimlaneCell
                key={statusKey}
                laneId={lane.id}
                statusKey={statusKey}
                cards={lane.cardsByStatus[statusKey] ?? []}
                columnTotalCards={columnCounts[statusKey] ?? 0}
                other={other}
                blocked={blockedStatus(statusKey, other)}
                members={members}
                membersTruncated={membersTruncated}
                agents={agents}
                projects={projects}
                cardProperties={cardProperties}
                statusName={statusName}
                destinations={destinations}
                onMove={onMove}
                onQuickCreate={onQuickCreate
                  ? () => onQuickCreate({
                    initialStatusKey: statusKey,
                    ...(parent ? { initialParent: parent.identifier } : {}),
                  })
                  : undefined}
                onQuickPriority={onQuickPriority}
                onQuickUnassign={onQuickUnassign}
                onCopyLink={onCopyLink}
                onQuickDelete={onQuickDelete}
              />
            );
          })}
        </div>
      )}
    </section>
  );
}

function buildMatrixLanes({
  swimlaneBy,
  statusKeys,
  cardsByStatus,
  members,
  membersTruncated,
  agents,
  projects,
}: {
  swimlaneBy: Exclude<IssueSwimlaneBy, "parent">;
  statusKeys: readonly string[];
  cardsByStatus: Readonly<Record<string, readonly Issue[]>>;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects?: readonly ProjectListItem[];
}): MatrixLane[] {
  const buckets = new Map<string, {
    title: string;
    badgeTone?: MatrixLane["badgeTone"];
    quickCreatePreset: Omit<MatrixQuickCreatePreset, "initialStatusKey">;
    byStatus: Record<string, Issue[]>;
    total: number;
  }>();
  const projectMap = new Map((projects ?? []).map(p => [p.id, p]));

  const ensureBucket = (
    id: string,
    title: string,
    quickCreatePreset: Omit<MatrixQuickCreatePreset, "initialStatusKey">,
    badgeTone?: MatrixLane["badgeTone"],
  ) => {
    let bucket = buckets.get(id);
    if (!bucket) {
      bucket = { title, badgeTone, quickCreatePreset, byStatus: {}, total: 0 };
      buckets.set(id, bucket);
    }
    return bucket;
  };

  if (swimlaneBy === "priority") {
    for (const p of priorities) {
      ensureBucket(`priority:${p}`, issuePriorityLabel(p), { initialPriority: p }, priorityTones[p]);
    }
  }

  for (const statusKey of statusKeys) {
    for (const card of cardsByStatus[statusKey] ?? []) {
      let bucket;
      if (swimlaneBy === "priority") {
        const key = card.priority === "unknown" ? "none" : card.priority;
        bucket = ensureBucket(`priority:${key}`, issuePriorityLabel(key), { initialPriority: key }, priorityTones[key]);
      } else if (swimlaneBy === "project") {
        if (card.projectId) {
          const proj = projectMap.get(card.projectId);
          bucket = ensureBucket(`project:${card.projectId}`, proj?.name ?? card.projectId, { initialProjectId: card.projectId });
        } else {
          bucket = ensureBucket("project:none", t("swimlaneNoProjectGroup"), {});
        }
      } else {
        if (card.assignee && card.assignee.type !== "unknown") {
          const key = encodeActorKey(card.assignee.type, card.assignee.id);
          const label = card.assignee.type === "squad"
            ? t("issueSquadAssignee")
            : actorLabel(card.assignee, members, membersTruncated, agents);
          bucket = ensureBucket(`assignee:${key}`, label, {
            initialAssignee: { type: card.assignee.type, id: card.assignee.id },
          });
        } else {
          bucket = ensureBucket("assignee:none", t("swimlaneUnassignedGroup"), {});
        }
      }
      const list = bucket.byStatus[statusKey] ?? [];
      list.push(card);
      bucket.byStatus[statusKey] = list;
      bucket.total += 1;
    }
  }

  const out: MatrixLane[] = [];
  for (const [id, b] of buckets) {
    if (swimlaneBy === "priority" && b.total === 0) continue;
    out.push({
      id,
      title: b.title,
      badgeTone: b.badgeTone,
      cardsByStatus: b.byStatus,
      totalCards: b.total,
      quickCreatePreset: b.quickCreatePreset,
    });
  }
  return out;
}

export function BoardSwimlanes({
  workflowKeys,
  otherKeys,
  filters,
  swimlaneBy = "parent",
  onSwimlaneByChange,
  blockedStatus,
  members,
  membersTruncated,
  agents,
  projects,
  cardProperties,
  statusName,
  statusColor,
  destinations,
  onMove,
  onQuickCreate,
  onQuickPriority,
  onQuickUnassign,
  onCopyLink,
  onQuickDelete,
  restoreMenuFocus,
}: {
  workflowKeys: readonly string[];
  otherKeys: readonly string[];
  filters: BoardColumnFilters;
  swimlaneBy?: IssueSwimlaneBy;
  onSwimlaneByChange?: (by: IssueSwimlaneBy) => void;
  blockedStatus: (statusKey: string, other: boolean) => boolean;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects?: readonly ProjectListItem[];
  cardProperties?: readonly CardPropertyKey[];
  statusName: (key: string) => string;
  statusColor: (key: string) => string | undefined;
  destinations: (issue: Issue) => string[];
  onMove: (issue: Issue, target: MoveTarget) => void;
  onQuickCreate?: (preset: MatrixQuickCreatePreset) => void;
  onQuickPriority?: (issue: Issue, priority: Exclude<Issue["priority"], "unknown">) => void;
  onQuickUnassign?: (issue: Issue) => void;
  onCopyLink?: (issue: Issue) => void;
  onQuickDelete?: (issue: Issue) => void;
  restoreMenuFocus: () => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const client = useQueryClient();
  const cache = client.getQueryCache();
  const familyCtx = useIssueFamilyContext();
  const [collapsedLanes, setCollapsedLanes] = useState<ReadonlySet<string>>(() => new Set());

  useLayoutEffect(() => restoreMenuFocus());

  const allCandidateKeys = useMemo(() => [...workflowKeys, ...otherKeys], [otherKeys, workflowKeys]);

  const subscribeCache = useMemo(
    () => (onStoreChange: () => void) =>
      cache.subscribe(event => {
        if (event.type === "updated" || event.type === "removed") {
          onStoreChange();
        }
      }),
    [cache],
  );

  const snapshotKey = useSyncExternalStore(
    subscribeCache,
    () => {
      const parts: string[] = [];
      for (const key of allCandidateKeys) {
        const queryKey = boardColumnQueryOptions(api, wsId, key, filters).queryKey;
        const updatedAt = cache.find({ queryKey, exact: true })?.state.dataUpdatedAt ?? 0;
        const data = client.getQueryData<InfiniteData<IssuePageSlice>>(queryKey);
        const ids = data?.pages.flatMap(p => p.issues.map(serializeCardSnapshot)).join(",") ?? "";
        parts.push(`${key}@${updatedAt}=[${ids}]`);
      }
      return parts.join("|");
    },
    () => "",
  );

  const { displayedKeys, otherSet, cardsByStatus, columnCounts } = useMemo(() => {
    void snapshotKey;
    const byStatus: Record<string, readonly Issue[]> = {};
    const counts: Record<string, number> = {};
    for (const key of allCandidateKeys) {
      const data = client.getQueryData<InfiniteData<IssuePageSlice>>(
        boardColumnQueryOptions(api, wsId, key, filters).queryKey,
      );
      const list = data?.pages.flatMap(p => p.issues) ?? [];
      byStatus[key] = list;
      counts[key] = list.length;
    }
    const populatedOther = otherKeys.filter(key => (counts[key] ?? 0) > 0);
    return {
      displayedKeys: [...workflowKeys, ...populatedOther],
      otherSet: new Set(populatedOther),
      cardsByStatus: byStatus,
      columnCounts: counts,
    };
  }, [allCandidateKeys, api, client, filters, otherKeys, snapshotKey, workflowKeys, wsId]);

  const lanes = useMemo(
    () =>
      swimlaneBy === "parent"
        ? buildParentSwimlanes({
          statusKeys: displayedKeys,
          cardsByStatus,
          knownById: familyCtx?.knownById ?? new Map(),
        })
        : [],
    [cardsByStatus, displayedKeys, familyCtx?.knownById, swimlaneBy],
  );

  const matrixLanes = useMemo(
    () =>
      swimlaneBy === "parent"
        ? []
        : buildMatrixLanes({
          swimlaneBy,
          statusKeys: displayedKeys,
          cardsByStatus,
          members,
          membersTruncated,
          agents,
          projects,
        }),
    [agents, cardsByStatus, displayedKeys, members, membersTruncated, projects, swimlaneBy],
  );

  const toggleLane = (laneId: string) => {
    setCollapsedLanes(prev => {
      const next = new Set(prev);
      if (next.has(laneId)) next.delete(laneId);
      else next.add(laneId);
      return next;
    });
  };

  // Subscribe hidden `otherKeys` too so non-workflow statuses with cards are discovered.
  const hiddenOtherDiscovery = otherKeys
    .filter(key => !otherSet.has(key))
    .map(key => (
      <div key={key} className="hidden" aria-hidden="true">
        <SwimlaneColumnHeader
          statusKey={key}
          filters={filters}
          color={statusColor(key)}
          statusName={statusName}
          blocked={false}
        />
      </div>
    ));

  const otherDiscoveryDone = otherKeys.every(key => {
    const state = client.getQueryState(boardColumnQueryOptions(api, wsId, key, filters).queryKey);
    return state?.status === "success" || state?.status === "error";
  });

  const headerGridStyle: CSSProperties = {
    gridTemplateColumns: `repeat(${Math.max(1, displayedKeys.length)}, minmax(16rem, 1fr))`,
  };

  return (
    <div role="region" aria-label={t("swimlaneBoardLabel")} className="grid min-w-max gap-3">
      {hiddenOtherDiscovery}
      {displayedKeys.length === 0 && (
        otherDiscoveryDone
          ? <p className="text-control text-muted">{t("issueNoColumns")}</p>
          : <p role="status" className="text-control text-muted">{t("loading")}</p>
      )}
      {onSwimlaneByChange && (
        <div className="flex items-center gap-2 px-1 text-caption text-muted">
          <span>{t("issueDisplaySwimlaneBy")}:</span>
          <div className="flex flex-wrap items-center gap-1">
            {([
              ["parent", "issueGroupByParent"],
              ["assignee", "issueGroupByAssignee"],
              ["priority", "issueGroupByPriority"],
              ["project", "issueGroupByProject"],
            ] as const).map(([value, labelKey]) => (
              <button
                key={value}
                type="button"
                aria-pressed={swimlaneBy === value}
                onClick={() => onSwimlaneByChange(value)}
                className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-dense font-medium transition-colors ${
                  swimlaneBy === value
                    ? "border-action bg-info-surface text-info-ink"
                    : "border-divider bg-surface text-muted hover:border-border-strong hover:text-ink"
                }`}
              >
                {t(labelKey)}
              </button>
            ))}
          </div>
        </div>
      )}
      {displayedKeys.length > 0 && (
        <div className="grid items-start gap-3 px-3" style={headerGridStyle}>
          {displayedKeys.map(statusKey => (
            <SwimlaneColumnHeader
              key={statusKey}
              statusKey={statusKey}
              filters={filters}
              color={statusColor(statusKey)}
              statusName={statusName}
              blocked={blockedStatus(statusKey, otherSet.has(statusKey))}
            />
          ))}
        </div>
      )}
      {displayedKeys.length > 0 && swimlaneBy === "parent" && (
        <div className="grid gap-3">
          {lanes.map(lane => (
            <SwimlaneRowSection
              key={lane.id}
              lane={lane}
              statusKeys={displayedKeys}
              otherSet={otherSet}
              columnCounts={columnCounts}
              blockedStatus={blockedStatus}
              collapsed={collapsedLanes.has(lane.id)}
              onToggleCollapse={() => toggleLane(lane.id)}
              members={members}
              membersTruncated={membersTruncated}
              agents={agents}
              projects={projects}
              cardProperties={cardProperties}
              statusName={statusName}
              statusColor={statusColor}
              destinations={destinations}
              onMove={onMove}
              onQuickCreate={onQuickCreate}
              onQuickPriority={onQuickPriority}
              onQuickUnassign={onQuickUnassign}
              onCopyLink={onCopyLink}
              onQuickDelete={onQuickDelete}
            />
          ))}
        </div>
      )}
      {displayedKeys.length > 0 && swimlaneBy !== "parent" && (
        <div className="grid gap-3">
          {matrixLanes.map(lane => {
            const collapsed = collapsedLanes.has(lane.id);
            return (
              <section
                key={lane.id}
                data-swimlane-id={lane.id}
                aria-label={lane.title}
                className="grid gap-2.5 rounded-panel border border-divider/85 bg-surface p-3 shadow-(--shadow-card)"
              >
                <header className="flex flex-wrap items-center justify-between gap-2 border-b border-divider/70 pb-2">
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      aria-expanded={!collapsed}
                      aria-label={t(collapsed ? "swimlaneExpandLane" : "swimlaneCollapseLane", { name: lane.title })}
                      onClick={() => toggleLane(lane.id)}
                      className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted hover:bg-surface-subtle hover:text-ink"
                    >
                      <Icon className={`size-3.5 transition-transform ${collapsed ? "-rotate-90" : ""}`}>
                        <path d="m6 9 6 6 6-6" />
                      </Icon>
                    </button>
                    {lane.badgeTone ? (
                      <Badge tone={lane.badgeTone}>{lane.title}</Badge>
                    ) : (
                      <span className="text-[14px] font-semibold text-ink">{lane.title}</span>
                    )}
                  </div>
                  <Badge tone="neutral">{t("swimlaneVisibleCardsCount", { count: lane.totalCards })}</Badge>
                </header>
                {!collapsed && (
                  <div className="grid items-stretch gap-3" style={headerGridStyle}>
                    {displayedKeys.map(statusKey => {
                      const other = otherSet.has(statusKey);
                      return (
                        <SwimlaneCell
                          key={statusKey}
                          laneId={lane.id}
                          statusKey={statusKey}
                          cards={lane.cardsByStatus[statusKey] ?? []}
                          columnTotalCards={columnCounts[statusKey] ?? 0}
                          other={other}
                          blocked={blockedStatus(statusKey, other)}
                          members={members}
                          membersTruncated={membersTruncated}
                          agents={agents}
                          projects={projects}
                          cardProperties={cardProperties}
                          statusName={statusName}
                          destinations={destinations}
                          onMove={onMove}
                          onQuickCreate={onQuickCreate
                            ? () => onQuickCreate({ ...lane.quickCreatePreset, initialStatusKey: statusKey })
                            : undefined}
                          onQuickPriority={onQuickPriority}
                          onQuickUnassign={onQuickUnassign}
                          onCopyLink={onCopyLink}
                          onQuickDelete={onQuickDelete}
                        />
                      );
                    })}
                  </div>
                )}
              </section>
            );
          })}
        </div>
      )}
    </div>
  );
}
