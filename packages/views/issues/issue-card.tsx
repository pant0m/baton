import { paths, type Agent, type Issue, type Member } from "@baton/core";
import { Avatar, Badge, Button, Menu, type BadgeTone } from "@baton/ui";
import { useSortable } from "@dnd-kit/sortable";
import { type ReactNode } from "react";
import { t } from "../i18n";
import { LabelChips } from "../labels/label-chip";
import { useWorkspace } from "../platform/workspace-guard";
import { NavigationLink } from "../platform/navigation";
import { IssueWaitingBadge } from "./issue-dependencies";
import { actorLabel } from "./issue-display";
import { findById, findMember } from "../shared/actor-directory";
import { issuePriorityLabel } from "./issue-priority";
import type { DropSlot } from "./drop-plan";

export type MoveTarget = { statusKey: string; slot: DropSlot; other?: boolean; menuTrigger?: HTMLButtonElement };

type CardProps = {
  issue: Issue;
  members?: readonly Member[];
  agents?: readonly Agent[];
  membersTruncated?: boolean;
  statuses: readonly string[];
  statusName: (key: string) => string;
  previous?: string;
  next?: string;
  onMove: (target: MoveTarget) => void;
};

export const priorityTones: Record<Issue["priority"], BadgeTone> = {
  urgent: "danger", high: "warning", medium: "info", low: "neutral", none: "neutral", unknown: "neutral",
};

// Quiet icon-sized trigger; it stays in the DOM and clickable so keyboard and pointer users always reach it.
const moveTrigger = "min-h-0! px-0! text-muted opacity-70 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 aria-expanded:opacity-100";

function CardContent({ issue, members, membersTruncated, agents, statuses, statusName, previous, next, onMove, handle, row }: CardProps & {
  handle?: ReactNode;
  row?: boolean;
}) {
  const { slug } = useWorkspace();
  const assignee = issue.assignee;
  const assigneeName = assignee && (assignee.type === "squad" ? t("issueSquadAssignee") :
    assignee.type === "unknown" ? t("issueUnknownAssignee") : actorLabel(assignee, members, membersTruncated, agents));
  const reorder = (id: string | undefined, direction: "moveUp" | "moveDown") => ({
    id: direction, label: t(direction, { name: issue.identifier }), disabled: !id,
    onSelect: (menuTrigger: HTMLButtonElement) => {
      if (id) onMove({ statusKey: issue.statusKey, slot: { kind: "card", id }, menuTrigger });
    },
  });

  const identifier = <span className={`shrink-0 font-mono tabular-nums text-muted ${row ? "min-w-16 text-caption" : "text-[11.5px] leading-4"}`}>
    {issue.identifier}
  </span>;
  const title = <NavigationLink variant="title" href={paths.issue(slug, issue.identifier)} title={row ? issue.title : undefined}
    className={row ? "min-w-0 flex-1 basis-40 truncate text-[13.5px] leading-5" : "block text-[13.5px] leading-snug wrap-anywhere"}>
    {issue.title}
  </NavigationLink>;
  const priority = issue.priority === "none"
    ? <span className="shrink-0 text-caption text-muted/65">{issuePriorityLabel(issue.priority)}</span>
    : <Badge tone={priorityTones[issue.priority]}>{issuePriorityLabel(issue.priority)}</Badge>;
  const progress = issue.subIssueCount > 0 && <span className="inline-flex shrink-0 items-center rounded-full bg-surface-subtle px-1.5 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-inset ring-divider"
    aria-label={t("issueSubtaskProgress", { done: issue.subIssueDoneCount, total: issue.subIssueCount })}>
    {issue.subIssueDoneCount}/{issue.subIssueCount}
  </span>;
  const labels = issue.labels.length > 0 && <LabelChips labels={issue.labels} className={row ? "shrink-0 flex-nowrap" : ""} />;
  const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
  const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
  const person = assignee && assigneeName && <span className="inline-flex min-w-0 items-center gap-1.5 text-caption text-muted">
    {assigneeName !== t("issueMemberUnavailable") && <Avatar name={assigneeName} size="xs"
      kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
      avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
      seed={assignee.id}
      isChiefOfStaff={assigneeAgent?.isChiefOfStaff} />}
    <span className={row ? "max-w-36 truncate" : "wrap-anywhere"}>{assigneeName}</span>
  </span>;
  const menu = <Menu label={t("issueMove", { name: issue.identifier })} icon="⋯"
    triggerClassName={`${moveTrigger} ${row ? "h-7 w-7" : "h-6 w-6"}`} panelClassName="end-0 w-44"
    items={[
      reorder(previous, "moveUp"),
      reorder(next, "moveDown"),
      ...statuses.map(statusKey => ({
        id: statusKey,
        label: t("issueMoveToTop", { status: statusName(statusKey) }),
        onSelect: (menuTrigger: HTMLButtonElement) => onMove({ statusKey, slot: { kind: "top" }, menuTrigger }),
      })),
    ]} />;

  if (row) return <>
    {identifier}
    {title}
    <div className="flex shrink-0 items-center gap-2.5">
      {labels}
      {progress}
      <IssueWaitingBadge issue={issue} />
      {priority}
      {person}
    </div>
    <div className="flex shrink-0 items-center">{menu}{handle}</div>
  </>;

  return <>
    <div className="flex min-w-0 items-center justify-between gap-2">
      {identifier}
      <div className="-me-1 -mt-0.5 flex shrink-0 items-center">{menu}{handle}</div>
    </div>
    {title}
    {labels}
    <div className="mt-1 flex min-w-0 flex-wrap items-center justify-between gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">{priority}{progress}<IssueWaitingBadge issue={issue} /></div>
      {person}
    </div>
  </>;
}

export function IssueRow(props: CardProps) {
  return <li data-issue-id={props.issue.id} className="group flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 px-3.5 py-2 transition-colors
    last:rounded-b-[calc(var(--radius-panel)-1px)] hover:bg-surface-subtle/50 focus-within:bg-surface-subtle/40 sm:flex-nowrap">
    <CardContent {...props} row />
  </li>;
}

export function IssueCard({ other, blocked, ...props }: CardProps & { other?: boolean; blocked: boolean }) {
  const { issue } = props;
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging, isOver } = useSortable({
    id: issue.id,
    data: { issue, target: { statusKey: issue.statusKey, other, slot: { kind: "card", id: issue.id } } satisfies MoveTarget },
    disabled: { droppable: !!other || blocked },
  });

  return <li ref={setNodeRef} data-issue-id={issue.id}
    className={`group grid min-w-0 gap-1.5 rounded-control border bg-surface p-3 shadow-(--shadow-card) transition-[border-color,box-shadow]
      hover:border-border-strong hover:shadow-sm ${isDragging ? "border-divider/90 opacity-50" : isOver ? "border-action" : "border-divider/90"}`}
    style={{ transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined, transition }}>
    <CardContent {...props} handle={<Button ref={setActivatorNodeRef} {...attributes} {...listeners} variant="ghost"
      className="h-6 min-h-0! w-6 cursor-grab touch-none px-0! text-muted opacity-70 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 active:cursor-grabbing"
      aria-label={t("issueDrag", { name: issue.identifier })}
      aria-roledescription={t("issueDragHandle")}><span aria-hidden="true">⠿</span></Button>} />
  </li>;
}
