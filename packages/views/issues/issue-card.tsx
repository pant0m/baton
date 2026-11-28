import { paths, type Agent, type Issue, type Member } from "@baton/core";
import { Avatar, Badge, Button, Menu, type BadgeTone } from "@baton/ui";
import { useSortable } from "@dnd-kit/sortable";
import { type ReactNode } from "react";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { NavigationLink } from "../platform/navigation";
import { actorLabel } from "./issue-display";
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

const panel = "flex min-w-0 items-start justify-between gap-2 rounded-control border border-divider bg-surface p-3 shadow-(--shadow-card) transition-colors hover:border-border-strong";

const priorityTones: Record<Issue["priority"], BadgeTone> = {
  urgent: "danger", high: "warning", medium: "info", low: "neutral", none: "neutral", unknown: "neutral",
};

function CardContent({ issue, members, membersTruncated, agents, statuses, statusName, previous, next, onMove, handle, row }: CardProps & {
  handle?: ReactNode;
  row?: boolean;
}) {
  const { slug } = useWorkspace();
  const assignee = issue.assignee;
  const assigneeName = assignee && (assignee.type === "squad" ? t("issueSquadAssignee") :
    assignee.type === "unknown" ? t("issueUnknownAssignee") : actorLabel(assignee, members, membersTruncated, agents));
  const reorder = (id: string | undefined, direction: "moveUp" | "moveDown") => ({
    id: direction, label: format(t(direction), { name: issue.identifier }), disabled: !id,
    onSelect: (menuTrigger: HTMLButtonElement) => {
      if (id) onMove({ statusKey: issue.statusKey, slot: { kind: "card", id }, menuTrigger });
    },
  });

  return (
    <>
      <div className={row ? "flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1" : "grid min-w-0 flex-1 gap-1"}>
        <span className="text-caption font-medium text-muted">{issue.identifier}</span>
        <span className="min-w-0 font-medium wrap-anywhere">
          <NavigationLink href={paths.issue(slug, issue.identifier)}>{issue.title}</NavigationLink>
        </span>
        <div className="flex min-w-0 flex-wrap items-center gap-2 text-caption text-muted">
          <Badge tone={priorityTones[issue.priority]}>{issuePriorityLabel(issue.priority)}</Badge>
          {assignee && assigneeName && <span className="inline-flex min-w-0 items-center gap-1.5">
            {assigneeName !== t("issueMemberUnavailable") && <Avatar name={assigneeName} size="xs"
              kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"} />}
            <span className="wrap-anywhere">{assigneeName}</span>
          </span>}
          {issue.subIssueCount > 0 && <span className="tabular-nums" aria-label={format(t("issueSubtaskProgress"), {
            done: issue.subIssueDoneCount, total: issue.subIssueCount,
          })}>{issue.subIssueDoneCount}/{issue.subIssueCount}</span>}
        </div>
      </div>
      <div className="flex shrink-0 items-start">
        <Menu label={format(t("issueMove"), { name: issue.identifier })} icon="⋯"
          triggerClassName="min-w-10 px-2 text-muted" panelClassName="end-0 w-44"
          items={[
            reorder(previous, "moveUp"),
            reorder(next, "moveDown"),
            ...statuses.map(statusKey => ({
              id: statusKey,
              label: format(t("issueMoveToTop"), { status: statusName(statusKey) }),
              onSelect: (menuTrigger: HTMLButtonElement) => onMove({ statusKey, slot: { kind: "top" }, menuTrigger }),
            })),
          ]} />
        {handle}
      </div>
    </>
  );
}

export function IssueRow(props: CardProps) {
  return <li className={panel} data-issue-id={props.issue.id}><CardContent {...props} row /></li>;
}

export function IssueCard({ other, blocked, ...props }: CardProps & { other?: boolean; blocked: boolean }) {
  const { issue } = props;
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging, isOver } = useSortable({
    id: issue.id,
    data: { issue, target: { statusKey: issue.statusKey, other, slot: { kind: "card", id: issue.id } } satisfies MoveTarget },
    disabled: { droppable: !!other || blocked },
  });

  return <li ref={setNodeRef} data-issue-id={issue.id} className={`${panel} ${isDragging ? "opacity-50" : isOver ? "border-action" : ""}`}
    style={{ transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined, transition }}>
    <CardContent {...props} handle={<Button ref={setActivatorNodeRef} {...attributes} {...listeners} variant="ghost"
      className="touch-none px-2" aria-label={format(t("issueDrag"), { name: issue.identifier })}
      aria-roledescription={t("issueDragHandle")}><span aria-hidden="true">⠿</span></Button>} />
  </li>;
}
