import {
  DEFAULT_CARD_PROPERTIES, paths,
  type Agent, type CardPropertyKey, type Issue, type Member, type ProjectListItem,
} from "@baton/core";
import { Avatar, Badge, Button, Checkbox, Icon, Menu, StatusDot, type BadgeTone } from "@baton/ui";
import { useSortable } from "@dnd-kit/sortable";
import { useRef, type CSSProperties, type ReactNode } from "react";
import { formatCalendarDate, t } from "../i18n";
import { LabelChips } from "../labels/label-chip";
import { useWorkspace } from "../platform/workspace-guard";
import { NavigationLink } from "../platform/navigation";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { IssueWaitingBadge } from "./issue-dependencies";
import { actorLabel } from "./issue-display";
import { getFamilyTone, useIssueFamilyContext } from "./issue-family-context";
import { findById, findMember } from "../shared/actor-directory";
import { useIssueBatchSelection } from "./issue-list";
import { useOptionalIssuePeek } from "./issue-peek-context";
import { issuePriorityLabel } from "./issue-priority";
import { IssueTypeBadge, useWorkspaceIssueTypes } from "./use-issue-types";
import { useIsIssueKeyboardFocused } from "./use-issue-keyboard-triage";
import type { DropSlot } from "./drop-plan";

export type MoveTarget = { statusKey: string; slot: DropSlot; other?: boolean; menuTrigger?: HTMLButtonElement };

type CardProps = {
  issue: Issue;
  members?: readonly Member[];
  agents?: readonly Agent[];
  membersTruncated?: boolean;
  projects?: readonly ProjectListItem[];
  cardProperties?: readonly CardPropertyKey[];
  statuses: readonly string[];
  statusName: (key: string) => string;
  previous?: string;
  next?: string;
  inSwimlane?: boolean;
  onMove: (target: MoveTarget) => void;
  onQuickPriority?: (issue: Issue, priority: Exclude<Issue["priority"], "unknown">) => void;
  onQuickUnassign?: (issue: Issue) => void;
  onCopyLink?: (issue: Issue) => void;
  onQuickDelete?: (issue: Issue) => void;
};

export const priorityTones: Record<Issue["priority"], BadgeTone> = {
  urgent: "danger", high: "warning", medium: "info", low: "neutral", none: "neutral", unknown: "neutral",
};

// Quiet icon-sized trigger; it stays in the DOM and clickable so keyboard and pointer users always reach it.
const moveTrigger = "min-h-0! px-0! text-muted opacity-70 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 aria-expanded:opacity-100";

function CardContent({
  issue, members, membersTruncated, agents, projects, cardProperties = DEFAULT_CARD_PROPERTIES,
  statuses, statusName, previous, next, inSwimlane, onMove, onQuickPriority, onQuickUnassign, onCopyLink, onQuickDelete,
  handle, row,
}: CardProps & {
  handle?: ReactNode;
  row?: boolean;
}) {
  const { slug } = useWorkspace();
  const peek = useOptionalIssuePeek();
  const batchSelection = useIssueBatchSelection();
  const shiftClickRef = useRef(false);
  const showProp = (prop: CardPropertyKey) => cardProperties.includes(prop);
  const todayStr = new Date().toISOString().slice(0, 10);
  const familyCtx = useIssueFamilyContext();
  const familyId = familyCtx?.familyIdFor(issue) ?? null;
  const directParent = familyCtx?.directParentFor(issue);
  const isRootInSwimlane = Boolean(inSwimlane && familyId && issue.id === familyId);
  const showParentPill = issue.parentId !== null && (!inSwimlane || (directParent && directParent.id !== familyId));
  const familyTone = familyId ? getFamilyTone(familyId) : null;

  const assignee = issue.assignee;
  const assigneeName = assignee && (assignee.type === "squad" ? t("issueSquadAssignee") :
    assignee.type === "unknown" ? t("issueUnknownAssignee") : actorLabel(assignee, members, membersTruncated, agents));
  const reorder = (id: string | undefined, direction: "moveUp" | "moveDown") => ({
    id: direction, label: t(direction, { name: issue.identifier }), disabled: !id,
    onSelect: (menuTrigger: HTMLButtonElement) => {
      if (id) onMove({ statusKey: issue.statusKey, slot: { kind: "card", id }, menuTrigger });
    },
  });

  const unreadDot = issue.unread && (
    <span
      data-unread-dot={issue.identifier}
      aria-label={t("issueUnreadBadge")}
      title={t("issueUnreadBadge")}
      className="inline-block size-2 shrink-0 rounded-full bg-action ring-2 ring-info-surface"
    />
  );
  const identifier = <span className={`inline-flex shrink-0 items-center gap-1.5 font-mono tabular-nums text-muted ${row ? "min-w-16 text-caption" : "text-[11.5px] leading-4"}`}>
    {unreadDot}
    <span>{issue.identifier}</span>
  </span>;
  const hasCustomType = (issue.issueTypeKey ?? "task") !== "task";
  const issueTypes = useWorkspaceIssueTypes(hasCustomType).data?.issueTypes;
  const typeBadge = hasCustomType && <IssueTypeBadge typeKey={issue.issueTypeKey} issueTypes={issueTypes} />;
  const parentBadge = isRootInSwimlane && <Badge tone="info">{t("issueParentBadge")}</Badge>;
  const parentLineage = showParentPill && (() => {
    const parentIdentifier = directParent?.identifier;
    const parentTitle = directParent?.title ?? t("swimlaneUnknownParentTitle");
    const tooltip = parentIdentifier
      ? t("issueParentLineageTitle", { identifier: parentIdentifier, title: parentTitle })
      : parentTitle;
    const pillStyle: CSSProperties | undefined = familyTone
      ? { backgroundColor: familyTone.softBg, borderColor: familyTone.ring }
      : undefined;
    if (parentIdentifier) {
      return (
        <IssueHoverCard identifier={parentIdentifier} slug={slug} members={members} agents={agents}>
          <span
            data-parent-lineage={parentIdentifier}
            title={tooltip}
            style={pillStyle}
            className="inline-flex max-w-full min-w-0 items-center gap-1 rounded-full border border-divider px-2 py-0.5 text-[11px] leading-4 font-medium text-muted"
          >
            <NavigationLink
              href={paths.issue(slug, parentIdentifier)}
              title={tooltip}
              className="inline-flex shrink-0 items-center gap-1 text-muted! no-underline! hover:text-ink!"
            >
              <span aria-hidden="true" className="shrink-0 font-mono text-[10px]">↳</span>
              <span className="shrink-0 font-mono tabular-nums text-ink/85">{parentIdentifier}</span>
            </NavigationLink>
            {!row && <span className="truncate text-muted">· {parentTitle}</span>}
          </span>
        </IssueHoverCard>
      );
    }
    return (
      <span
        title={tooltip}
        style={pillStyle}
        className="inline-flex shrink-0 items-center gap-1 rounded-full border border-divider px-2 py-0.5 text-[11px] leading-4 font-medium text-muted"
      >
        <span aria-hidden="true" className="font-mono text-[10px]">↳</span>
        <span>{parentTitle}</span>
      </span>
    );
  })();

  const title = <NavigationLink variant="title" href={paths.issue(slug, issue.identifier)} title={row ? issue.title : undefined}
    className={row ? "min-w-0 flex-1 basis-40 truncate text-[13.5px] leading-5" : "block text-[13.5px] leading-snug wrap-anywhere"}>
    {issue.title}
  </NavigationLink>;
  const priority = showProp("priority") && (issue.priority === "none"
    ? <span className="shrink-0 text-caption text-muted/65">{issuePriorityLabel(issue.priority)}</span>
    : <Badge tone={priorityTones[issue.priority]}>{issuePriorityLabel(issue.priority)}</Badge>);
  const progress = showProp("subtasks") && issue.subIssueCount > 0 && <span className="inline-flex shrink-0 items-center rounded-full bg-surface-subtle px-1.5 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-inset ring-divider"
    aria-label={t("issueSubtaskProgress", { done: issue.subIssueDoneCount, total: issue.subIssueCount })}>
    {issue.subIssueDoneCount}/{issue.subIssueCount}
  </span>;
  const labels = showProp("labels") && issue.labels.length > 0 && <LabelChips labels={issue.labels} className={row ? "shrink-0 flex-nowrap" : ""} />;
  const descriptionSnippet = !row && showProp("description") && issue.description.trim() && (
    <p className="line-clamp-2 text-caption text-muted wrap-anywhere">{issue.description.trim()}</p>
  );
  const projectObj = showProp("project") && issue.projectId ? projects?.find(p => p.id === issue.projectId) : undefined;
  const projectBadge = projectObj && (
    <Badge tone="neutral">{projectObj.name}</Badge>
  );
  const startDateBadge = showProp("startDate") && issue.startDate && (
    <span className="inline-flex shrink-0 items-center rounded-full bg-surface-subtle px-1.5 py-0.5 font-mono text-dense tabular-nums text-muted ring-1 ring-inset ring-divider">
      {formatCalendarDate(issue.startDate)}
    </span>
  );
  const isOverdue = Boolean(issue.dueDate && issue.dueDate < todayStr);
  const dueDateBadge = showProp("dueDate") && issue.dueDate && (
    <Badge tone={isOverdue ? "danger" : "neutral"}>
      {isOverdue ? t("issueDueOverdueBadge", { date: formatCalendarDate(issue.dueDate) }) : formatCalendarDate(issue.dueDate)}
    </Badge>
  );
  const prBadge = showProp("pr") && issue.prCount ? (
    <Badge tone={issue.prState === "merged" ? "success" : issue.prState === "open" ? "info" : "neutral"}>
      {t("issueCardPrBadge", { count: issue.prCount })}
    </Badge>
  ) : null;
  const activeRunBadge = issue.activeRunStatus && (
    <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-info-surface px-1.5 py-0.5 text-dense font-medium text-info-ink">
      <StatusDot tone="busy" className="motion-safe:animate-pulse" />
      <span className="max-w-28 truncate">
        {issue.activeRunStatus === "running"
          ? t("issueCardRunningBadge", { agent: issue.activeAgentName ?? "" })
          : t("issueCardQueuedBadge", { agent: issue.activeAgentName ?? "" })}
      </span>
    </span>
  );
  const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
  const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
  const person = showProp("assignee") && assignee && assigneeName && <span className="inline-flex min-w-0 items-center gap-1.5 text-caption text-muted">
    {assigneeName !== t("issueMemberUnavailable") && <Avatar name={assigneeName} size="xs"
      kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
      avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
      seed={assignee.id}
      isChiefOfStaff={assigneeAgent?.isChiefOfStaff} />}
    <span className={row ? "max-w-36 truncate" : "wrap-anywhere"}>{assigneeName}</span>
  </span>;
  const menu = <Menu label={t("issueMove", { name: issue.identifier })} icon="⋯"
    triggerClassName={`${moveTrigger} ${row ? "h-7 w-7" : "h-6 w-6"}`} panelClassName="end-0 w-48 max-h-[min(28rem,70dvh)]!"
    items={[
      reorder(previous, "moveUp"),
      reorder(next, "moveDown"),
      ...statuses.map(statusKey => ({
        id: statusKey,
        label: t("issueMoveToTop", { status: statusName(statusKey) }),
        onSelect: (menuTrigger: HTMLButtonElement) => onMove({ statusKey, slot: { kind: "top" }, menuTrigger }),
      })),
      ...(onQuickPriority ? (["urgent", "high", "medium", "low"] as const).map(p => ({
        id: `priority:${p}`,
        group: t("issuePriority"),
        label: t("issueCardQuickPriority", { priority: issuePriorityLabel(p) }),
        checked: issue.priority === p,
        onSelect: () => onQuickPriority(issue, p),
      })) : []),
      ...(onQuickUnassign && issue.assignee ? [{
        id: "action:unassign",
        group: t("issueAssignee"),
        label: t("issueCardQuickUnassign"),
        onSelect: () => onQuickUnassign(issue),
      }] : []),
      ...(onCopyLink ? [{
        id: "action:copy-link",
        group: t("issueCardMoreActions"),
        label: t("issueCardQuickCopyLink"),
        onSelect: () => onCopyLink(issue),
      }] : []),
      ...(onQuickDelete ? [{
        id: "action:delete",
        group: t("issueCardMoreActions"),
        label: t("issueCardQuickDelete"),
        onSelect: () => onQuickDelete(issue),
      }] : []),
    ]} />;

  const peekButton = peek && (
    <Button
      variant="ghost"
      aria-label={t("issuePeekAction", { identifier: issue.identifier })}
      title={t("issuePeekShort")}
      onClick={() => peek.openPeek(issue.id)}
      className={`${moveTrigger} ${row ? "h-7 w-7" : "h-6 w-6"}`}
    >
      <Icon className="size-3.5 shrink-0">
        <rect x="3" y="4" width="18" height="16" rx="2" />
        <path d="M14 4v16" />
      </Icon>
    </Button>
  );
  const isCardSelected = batchSelection?.isSelected(issue.id) ?? false;
  const selectCheckbox = batchSelection && (
    <span className={row || isCardSelected || batchSelection.hasSelection
      ? "inline-flex shrink-0"
      : "inline-flex shrink-0 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100"}
    >
      <Checkbox
        aria-label={t("batchSelectIssue", { identifier: issue.identifier })}
        checked={isCardSelected}
        onClick={event => {
          shiftClickRef.current = event.shiftKey;
        }}
        onChange={() => {
          const shift = shiftClickRef.current;
          shiftClickRef.current = false;
          batchSelection.toggleIssue(issue.id, shift);
        }}
      />
    </span>
  );

  if (row) return <>
    {selectCheckbox}
    {identifier}
    {typeBadge}
    {parentLineage}
    {title}
    <div className="flex shrink-0 items-center gap-2">
      {activeRunBadge}
      {projectBadge}
      {labels}
      {prBadge}
      {startDateBadge}
      {dueDateBadge}
      {progress}
      <IssueWaitingBadge issue={issue} />
      {priority}
      {person}
    </div>
    <div className="flex shrink-0 items-center">{peekButton}{menu}{handle}</div>
  </>;

  return <>
    <div className="flex min-w-0 items-center justify-between gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        {selectCheckbox}
        {identifier}
        {typeBadge}
        {parentBadge}
      </div>
      <div className="-me-1 -mt-0.5 flex shrink-0 items-center">{peekButton}{menu}{handle}</div>
    </div>
    {parentLineage && <div className="min-w-0">{parentLineage}</div>}
    {title}
    {descriptionSnippet}
    {labels}
    {(activeRunBadge || projectBadge || prBadge || startDateBadge || dueDateBadge) && (
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        {activeRunBadge}
        {projectBadge}
        {prBadge}
        {startDateBadge}
        {dueDateBadge}
      </div>
    )}
    <div className="mt-1 flex min-w-0 flex-wrap items-center justify-between gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">{priority}{progress}<IssueWaitingBadge issue={issue} />
        {issue.hasPendingWakeup && <span title={t("issueWaitingWakeupTitle")}><Badge tone="info">{t("issueWaitingWakeup")}</Badge></span>}
      </div>
      {person}
    </div>
  </>;
}

export function IssueRow(props: CardProps) {
  const keyboardFocused = useIsIssueKeyboardFocused(props.issue.id);
  const batchSelection = useIssueBatchSelection();
  const isRowSelected = batchSelection?.isSelected(props.issue.id) ?? false;
  const familyCtx = useIssueFamilyContext();
  const familyId = familyCtx?.familyIdFor(props.issue) ?? null;
  const hoveredFamilyId = familyCtx?.hoveredFamilyId ?? null;
  const isHighlighted = Boolean(familyId && hoveredFamilyId === familyId);
  const isDimmed = Boolean(hoveredFamilyId && hoveredFamilyId !== familyId);
  const familyTone = familyId ? getFamilyTone(familyId) : null;
  const style: CSSProperties | undefined = familyTone
    ? {
      borderInlineStartWidth: "3px",
      borderInlineStartStyle: "solid",
      borderInlineStartColor: familyTone.accent,
      ...(isHighlighted ? { backgroundColor: familyTone.softBg } : {}),
    }
    : undefined;

  return <li
    data-issue-id={props.issue.id}
    data-keyboard-focused={keyboardFocused ? "true" : undefined}
    data-family-id={familyId ?? undefined}
    data-family-highlighted={isHighlighted ? "true" : undefined}
    style={style}
    onMouseEnter={familyId ? () => familyCtx?.setHoveredFamilyId(familyId) : undefined}
    onMouseLeave={familyId ? () => familyCtx?.setHoveredFamilyId(null) : undefined}
    className={`group flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 px-3.5 py-2 transition-[background-color,opacity,box-shadow]
      last:rounded-b-[calc(var(--radius-panel)-1px)] hover:bg-surface-subtle/50 focus-within:bg-surface-subtle/40 sm:flex-nowrap
      ${isRowSelected ? "bg-info-surface/25" : ""}
      ${keyboardFocused ? "bg-info-surface/30 ring-2 ring-inset ring-action" : ""}
      ${isDimmed ? "opacity-60" : ""}`}>
    <CardContent {...props} row />
  </li>;
}

export function IssueCard({ other, blocked, ...props }: CardProps & { other?: boolean; blocked: boolean }) {
  const { issue } = props;
  const keyboardFocused = useIsIssueKeyboardFocused(issue.id);
  const familyCtx = useIssueFamilyContext();
  const familyId = familyCtx?.familyIdFor(issue) ?? null;
  const hoveredFamilyId = familyCtx?.hoveredFamilyId ?? null;
  const isHighlighted = Boolean(familyId && hoveredFamilyId === familyId);
  const isDimmed = Boolean(hoveredFamilyId && hoveredFamilyId !== familyId);
  const familyTone = familyId ? getFamilyTone(familyId) : null;

  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging, isOver } = useSortable({
    id: issue.id,
    data: { issue, target: { statusKey: issue.statusKey, other, slot: { kind: "card", id: issue.id } } satisfies MoveTarget },
    disabled: { droppable: blocked },
  });

  const cardStyle: CSSProperties = {
    transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined,
    transition,
    ...(familyTone ? {
      borderInlineStartWidth: "3px",
      borderInlineStartColor: familyTone.accent,
    } : {}),
    ...(isHighlighted && familyTone ? {
      boxShadow: `0 0 0 2px ${familyTone.ring}`,
      backgroundColor: familyTone.softBg,
    } : {}),
  };

  return <li
    ref={setNodeRef}
    data-issue-id={issue.id}
    data-keyboard-focused={keyboardFocused ? "true" : undefined}
    data-family-id={familyId ?? undefined}
    data-family-highlighted={isHighlighted ? "true" : undefined}
    onMouseEnter={familyId ? () => familyCtx?.setHoveredFamilyId(familyId) : undefined}
    onMouseLeave={familyId ? () => familyCtx?.setHoveredFamilyId(null) : undefined}
    className={`group grid min-w-0 gap-1.5 rounded-control border bg-surface p-3 shadow-(--shadow-card) transition-[border-color,box-shadow,opacity,background-color]
      hover:border-border-strong hover:shadow-sm ${isDragging ? "border-divider/90 opacity-50" : isOver ? "border-action" : "border-divider/90"}
      ${keyboardFocused ? "ring-2 ring-action" : ""}
      ${isDimmed && !isDragging ? "opacity-60" : ""}`}
    style={cardStyle}>
    <CardContent {...props} handle={<Button ref={setActivatorNodeRef} {...attributes} {...listeners} variant="ghost"
      className="h-6 min-h-0! w-6 cursor-grab touch-none px-0! text-muted opacity-70 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 active:cursor-grabbing"
      aria-label={t("issueDrag", { name: issue.identifier })}
      aria-roledescription={t("issueDragHandle")}><span aria-hidden="true">⠿</span></Button>} />
  </li>;
}
