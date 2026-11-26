import { paths, type Issue, type Member } from "@baton/core";
import { Badge, Button } from "@baton/ui";
import { useSortable } from "@dnd-kit/sortable";
import { useRef, type ReactNode } from "react";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { NavigationLink } from "../platform/navigation";
import { projectPriorityLabel } from "../projects/project-display";
import type { DropSlot } from "./drop-plan";

export type MoveTarget = { statusKey: string; slot: DropSlot; other?: boolean; fromMenu?: boolean };

export function memberName(id: string, members: readonly Member[]) {
  return members.find(member => member.userId === id)?.name ?? t("workflowFormerMember");
}

type CardProps = {
  issue: Issue;
  members: readonly Member[];
  statuses: readonly string[];
  statusName: (key: string) => string;
  previous?: string;
  next?: string;
  onMove: (target: MoveTarget) => void;
  restoreMenuFocus: (issue: Issue, node: HTMLElement) => void;
};

const menuItem = "w-full justify-start whitespace-normal text-left";
const panel = "flex min-w-0 items-start justify-between gap-2 rounded-control border border-divider bg-surface p-3";

function CardContent({ issue, members, statuses, statusName, previous, next, onMove, restoreMenuFocus, handle, row }: CardProps & {
  handle?: ReactNode;
  row?: boolean;
}) {
  const { slug } = useWorkspace();
  const summary = useRef<HTMLElement>(null);
  const details = useRef<HTMLDetailsElement>(null);
  const assignee = issue.assignee;
  const assigneeName = assignee?.type === "member" ? memberName(assignee.id, members) :
    assignee && t(assignee.type === "agent" ? "workflowAgentHandler" :
      assignee.type === "squad" ? "workflowSquadHandler" : "workflowUnknownHandler");
  const move = (target: MoveTarget) => {
    if (details.current) details.current.open = false;
    summary.current?.focus();
    onMove({ ...target, fromMenu: true });
  };

  return (
    <>
      <div className={row ? "flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1" : "grid min-w-0 flex-1 gap-1"}>
        <span className="text-caption font-medium text-muted">{issue.identifier}</span>
        <span className="min-w-0 font-medium wrap-anywhere">
          <NavigationLink href={paths.issue(slug, issue.identifier)}>{issue.title}</NavigationLink>
        </span>
        <div className="flex min-w-0 flex-wrap items-center gap-2 text-caption text-muted">
          <Badge>{projectPriorityLabel(issue.priority)}</Badge>
          {assigneeName && <span className="wrap-anywhere">{assigneeName}</span>}
          {issue.subIssueCount > 0 && <span className="tabular-nums" aria-label={format(t("issueSubtaskProgress"), {
            done: issue.subIssueDoneCount, total: issue.subIssueCount,
          })}>{issue.subIssueDoneCount}/{issue.subIssueCount}</span>}
        </div>
      </div>
      <div className="flex shrink-0 items-start">
        <details ref={details} className="relative" onKeyDown={event => {
          if (event.key === "Escape" && details.current?.open) {
            details.current.open = false;
            summary.current?.focus();
          }
        }}>
          <summary ref={node => {
            summary.current = node;
            if (node) restoreMenuFocus(issue, node);
          }} aria-label={format(t("issueMove"), { name: issue.identifier })}
            className="flex min-h-10 min-w-10 cursor-pointer list-none items-center justify-center rounded-control text-muted hover:bg-info-surface">
            <span aria-hidden="true">⋯</span>
            <span className="sr-only">{format(t("issueMove"), { name: issue.identifier })}</span>
          </summary>
          <div className="absolute end-0 z-20 grid w-44 gap-1 rounded-control border border-divider bg-surface p-1 shadow-md">
            <Button variant="ghost" className={menuItem} disabled={!previous}
              onClick={() => previous && move({ statusKey: issue.statusKey, slot: { kind: "card", id: previous } })}>
              {format(t("moveUp"), { name: issue.identifier })}
            </Button>
            <Button variant="ghost" className={menuItem} disabled={!next}
              onClick={() => next && move({ statusKey: issue.statusKey, slot: { kind: "card", id: next } })}>
              {format(t("moveDown"), { name: issue.identifier })}
            </Button>
            {statuses.map(statusKey => <Button key={statusKey} variant="ghost" className={menuItem}
              onClick={() => move({ statusKey, slot: { kind: "top" } })}>
              {format(t("issueMoveToTop"), { status: statusName(statusKey) })}
            </Button>)}
          </div>
        </details>
        {handle}
      </div>
    </>
  );
}

export function IssueRow(props: CardProps) {
  return <li className={panel}><CardContent {...props} row /></li>;
}

export function IssueCard({ other, blocked, ...props }: CardProps & { other?: boolean; blocked: boolean }) {
  const { issue } = props;
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging, isOver } = useSortable({
    id: issue.id,
    data: { issue, target: { statusKey: issue.statusKey, other, slot: { kind: "card", id: issue.id } } satisfies MoveTarget },
    disabled: { droppable: !!other || blocked },
  });

  return <li ref={setNodeRef} className={`${panel} ${isDragging ? "opacity-50" : isOver ? "border-action" : ""}`}
    style={{ transform: transform ? `translate3d(${transform.x}px, ${transform.y}px, 0)` : undefined, transition }}>
    <CardContent {...props} handle={<Button ref={setActivatorNodeRef} {...attributes} {...listeners} variant="ghost"
      className="touch-none px-2" aria-label={format(t("issueDrag"), { name: issue.identifier })}
      aria-roledescription={t("issueDragHandle")}><span aria-hidden="true">⠿</span></Button>} />
  </li>;
}
