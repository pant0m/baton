import {
  boardColumnQueryOptions, type Agent, type BoardColumnFilters, type CardPropertyKey, type Issue, type Member,
  type ProjectListItem,
} from "@baton/core";
import { Button, CollapseColumnIcon, Menu, PlusIcon } from "@baton/ui";
import { useDroppable } from "@dnd-kit/core";
import { SortableContext, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useId, useLayoutEffect, type ReactNode } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import type { DropSlot } from "./drop-plan";
import { IssueCard, IssueRow, type MoveTarget } from "./issue-card";

function DropArea({ statusKey, other, slot, disabled, pointerOnly, children }: {
  statusKey: string;
  other?: boolean;
  slot: DropSlot;
  disabled: boolean;
  pointerOnly?: boolean;
  children: ReactNode;
}) {
  const { setNodeRef, isOver } = useDroppable({
    id: `column:${statusKey}:${pointerOnly ? "body" : slot.kind}`, disabled, data: { target: { statusKey, other, slot }, pointerOnly },
  });
  return <div ref={setNodeRef} className={isOver ? "rounded-control bg-info-surface/70 ring-1 ring-info-ink/15" : undefined}>{children}</div>;
}

function StatusDot({ color }: { color?: string }) {
  return <span aria-hidden="true" className={`inline-block size-2 shrink-0 rounded-full ring-2 ring-surface ${color ? "" : "bg-control-border"}`}
    style={color ? { backgroundColor: color } : undefined} />;
}

export function BoardColumn({
  statusKey, filters, other, list, blocked, collapsed = false, onToggleCollapse, onQuickCreate, onHideColumn,
  color, members, membersTruncated, agents, projects, cardProperties, statusName, destinations, onMove,
  onQuickPriority, onQuickUnassign, onCopyLink, onQuickDelete, restoreMenuFocus,
}: {
  statusKey: string;
  filters: BoardColumnFilters;
  other?: boolean;
  list: boolean;
  blocked: boolean;
  collapsed?: boolean;
  onToggleCollapse?: () => void;
  onQuickCreate?: (statusKey: string) => void;
  onHideColumn?: (statusKey: string) => void;
  color?: string;
  members?: readonly Member[];
  agents?: readonly Agent[];
  membersTruncated?: boolean;
  projects?: readonly ProjectListItem[];
  cardProperties?: readonly CardPropertyKey[];
  statusName: (key: string) => string;
  destinations: (issue: Issue) => string[];
  onMove: (issue: Issue, target: MoveTarget) => void;
  onQuickPriority?: (issue: Issue, priority: Exclude<Issue["priority"], "unknown">) => void;
  onQuickUnassign?: (issue: Issue) => void;
  onCopyLink?: (issue: Issue) => void;
  onQuickDelete?: (issue: Issue) => void;
  restoreMenuFocus: () => void;
}) {
  const { id: wsId } = useWorkspace();
  const query = useInfiniteQuery(boardColumnQueryOptions(useApi(), wsId, statusKey, filters));
  const heading = useId();
  useLayoutEffect(() => restoreMenuFocus());
  const cards = query.data?.pages.flatMap(page => page.issues) ?? [];
  if (other && cards.length === 0) {
    return query.isError ? <div className="grid gap-2 rounded-panel border border-divider/80 bg-surface px-3.5 py-2.5">
      <p className="flex items-center gap-2 text-control font-medium text-ink"><StatusDot color={color} />{statusName(statusKey)}</p>
      <LoadFeedback queries={[query]} />
    </div> : null;
  }
  const Card = list ? IssueRow : IssueCard;
  const empty = !!query.data && cards.length === 0;
  const emptyText = t("issueColumnEmpty");
  const listItems = <ul className={list ? "divide-y divide-divider/80" : "grid gap-2"} aria-labelledby={heading}>
    {cards.map((issue, index) => <Card key={issue.id} issue={issue} members={members} membersTruncated={membersTruncated} agents={agents} projects={projects} cardProperties={cardProperties} statusName={statusName}
        statuses={destinations(issue)} blocked={blocked} other={other}
        previous={other ? undefined : cards[index - 1]?.id} next={other ? undefined : cards[index + 1]?.id}
        onMove={target => onMove(issue, target)}
        onQuickPriority={onQuickPriority} onQuickUnassign={onQuickUnassign} onCopyLink={onCopyLink} onQuickDelete={onQuickDelete} />)}
  </ul>;
  const more = query.hasNextPage && (
    <Button variant="ghost" size="sm" className="w-full" loading={query.isFetchingNextPage}
      disabled={query.isFetching} onClick={() => { void query.fetchNextPage(); }}>{t("issueLoadMore")}</Button>
  );
  const disabled = blocked || !query.data;
  const title = <>
    <StatusDot color={color} />
    <h3 id={heading} tabIndex={-1} className="min-w-0 rounded-sm text-control font-semibold text-ink wrap-anywhere focus:outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action">
      {statusName(statusKey)}
    </h3>
    {query.data && <span className="shrink-0 rounded-full bg-surface px-2 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-divider">
      {cards.length}{query.hasNextPage ? "+" : ""}
    </span>}
  </>;

  if (list) {
    // A flat grouped list: one hairline card per status, with an inline note when the status is empty.
    return <section data-issue-column={statusKey} aria-labelledby={heading}
      className="min-w-0 rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)">
      <div className={`flex min-w-0 items-center gap-2 px-3.5 py-2 ${empty
        ? "rounded-[calc(var(--radius-panel)-1px)] bg-surface-subtle/50"
        : "rounded-t-[calc(var(--radius-panel)-1px)] border-b border-divider bg-surface-subtle/70"}`}>
        {title}
        {empty && <p className="ms-auto min-w-0 truncate ps-3 text-caption text-muted/75">{emptyText}</p>}
      </div>
      <div className="px-3.5 py-2 empty:hidden"><LoadFeedback queries={[query]} /></div>
      {listItems}
      {more && <div className="border-t border-divider/80 p-1">{more}</div>}
    </section>;
  }

  if (!list && collapsed && onToggleCollapse) {
    return (
      <section
        data-issue-column={statusKey}
        data-collapsed="true"
        aria-labelledby={heading}
        className={`flex min-h-36 w-9 shrink-0 flex-col rounded-panel border transition-colors ${
          blocked ? "border-warning-ink/25 bg-warning-surface" : "border-divider/70 bg-surface-subtle/60 hover:border-border-strong"
        }`}
      >
        <DropArea statusKey={statusKey} other={other} slot={{ kind: cards.length ? "end" : "top" }} disabled={disabled}>
          <button
            type="button"
            aria-expanded={false}
            aria-label={t("issueColumnExpand", { name: statusName(statusKey) })}
            title={t("issueColumnExpand", { name: statusName(statusKey) })}
            onClick={onToggleCollapse}
            className="flex min-h-36 w-full cursor-pointer flex-col items-center gap-2.5 px-1 py-3 text-center focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            <StatusDot color={color} />
            {query.data && (
              <span className="rounded-full bg-surface px-1.5 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-divider">
                {cards.length}{query.hasNextPage ? "+" : ""}
              </span>
            )}
            <h3
              id={heading}
              tabIndex={-1}
              className="text-caption font-semibold text-muted [writing-mode:vertical-rl]"
            >
              {statusName(statusKey)}
            </h3>
          </button>
        </DropArea>
      </section>
    );
  }

  const content = <>
    <div className="flex min-w-0 items-center gap-1.5 px-1 pb-2">
      {title}
      <div className="ml-auto flex shrink-0 items-center gap-0.5">
        {onQuickCreate && (
          <button
            type="button"
            aria-label={t("issueColumnQuickCreate", { name: statusName(statusKey) })}
            title={t("issueColumnQuickCreate", { name: statusName(statusKey) })}
            onClick={() => onQuickCreate(statusKey)}
            className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted transition-colors hover:bg-surface hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            <PlusIcon />
          </button>
        )}
        {onHideColumn && (
          <Menu
            label={t("issueColumnMenu", { name: statusName(statusKey) })}
            icon="⋯"
            triggerClassName="h-6! min-h-0! w-6 px-0! text-muted hover:bg-surface hover:text-ink"
            panelClassName="end-0 w-36"
            items={[{
              id: "hide",
              label: t("issueColumnHide"),
              onSelect: () => onHideColumn(statusKey),
            }]}
          />
        )}
        {onToggleCollapse && (
          <button
            type="button"
            aria-expanded={true}
            aria-label={t("issueColumnCollapse", { name: statusName(statusKey) })}
            title={t("issueColumnCollapse", { name: statusName(statusKey) })}
            onClick={onToggleCollapse}
            className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted transition-colors hover:bg-surface hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            <CollapseColumnIcon />
          </button>
        )}
      </div>
    </div>
    {blocked && <p className="mb-2 px-1 text-caption font-medium text-warning-ink">{t("issueCannotDrop")}</p>}
    <div className="px-1 empty:hidden"><LoadFeedback queries={[query]} /></div>
    {empty && <p className="rounded-control border border-dashed border-divider px-3 py-5 text-center text-caption text-muted/75">{emptyText}</p>}
    <SortableContext id={`status:${statusKey}`} items={cards.map(card => card.id)}
      strategy={verticalListSortingStrategy}>{listItems}</SortableContext>
    <DropArea statusKey={statusKey} other={other} slot={{ kind: "end" }} disabled={disabled || cards.length === 0}>
      <div className={cards.length > 0 ? "mt-1.5 min-h-5" : undefined}>{more}</div>
    </DropArea>
  </>;

  return <section data-issue-column={statusKey} aria-labelledby={heading} className={`min-h-36 min-w-[16.5rem] flex-1 max-w-[22rem] rounded-panel border p-2.5 transition-colors
    ${blocked ? "border-warning-ink/25 bg-warning-surface" : "border-divider/70 bg-surface-subtle/60"}`}>
    <DropArea statusKey={statusKey} other={other} slot={{ kind: cards.length ? "end" : "top" }} disabled={disabled}
      pointerOnly={cards.length > 0}><div className="min-h-28">{content}</div></DropArea>
  </section>;
}
