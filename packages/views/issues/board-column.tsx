import {
  boardColumnQueryOptions, type Agent, type BoardColumnFilters, type Issue, type Member,
} from "@baton/core";
import { Button } from "@baton/ui";
import { useDroppable } from "@dnd-kit/core";
import { SortableContext, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useId, useLayoutEffect, type ReactNode } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import type { DropSlot } from "./drop-plan";
import { IssueCard, IssueRow, type MoveTarget } from "./issue-card";

function DropArea({ statusKey, slot, disabled, pointerOnly, children }: {
  statusKey: string;
  slot: DropSlot;
  disabled: boolean;
  pointerOnly?: boolean;
  children: ReactNode;
}) {
  const { setNodeRef, isOver } = useDroppable({
    id: `column:${statusKey}:${pointerOnly ? "body" : slot.kind}`, disabled, data: { target: { statusKey, slot }, pointerOnly },
  });
  return <div ref={setNodeRef} className={isOver ? "rounded-control bg-info-surface" : undefined}>{children}</div>;
}

export function BoardColumn({ statusKey, filters, other, list, blocked, members, membersTruncated, agents, statusName, destinations, onMove, restoreMenuFocus }: {
  statusKey: string;
  filters: BoardColumnFilters;
  other?: boolean;
  list: boolean;
  blocked: boolean;
  members?: readonly Member[];
  agents?: readonly Agent[];
  membersTruncated?: boolean;
  statusName: (key: string) => string;
  destinations: (issue: Issue) => string[];
  onMove: (issue: Issue, target: MoveTarget) => void;
  restoreMenuFocus: () => void;
}) {
  const { id: wsId } = useWorkspace();
  const query = useInfiniteQuery(boardColumnQueryOptions(useApi(), wsId, statusKey, filters));
  const heading = useId();
  useLayoutEffect(() => restoreMenuFocus());
  const cards = query.data?.pages.flatMap(page => page.issues) ?? [];
  if (other && cards.length === 0) {
    return query.isError ? <div className="p-3">
      <p className="font-medium">{statusName(statusKey)}</p>
      <LoadFeedback queries={[query]} />
    </div> : null;
  }
  const Card = list ? IssueRow : IssueCard;
  const listItems = <ul className="grid gap-2" aria-labelledby={heading}>
    {cards.map((issue, index) => <Card key={issue.id} issue={issue} members={members} membersTruncated={membersTruncated} agents={agents} statusName={statusName}
        statuses={destinations(issue)} blocked={blocked} other={other}
        previous={other ? undefined : cards[index - 1]?.id} next={other ? undefined : cards[index + 1]?.id}
        onMove={target => onMove(issue, target)} />)}
  </ul>;
  const more = query.hasNextPage && (
    <Button variant="ghost" className="w-full" loading={query.isFetchingNextPage}
      disabled={query.isFetching} onClick={() => { void query.fetchNextPage(); }}>{t("issueLoadMore")}</Button>
  );
  const disabled = !!other || blocked || !query.data;
  const content = <>
    <div className="mb-3 flex items-baseline gap-2">
      <h3 id={heading} tabIndex={-1} className="min-w-0 flex-1 font-semibold wrap-anywhere">{statusName(statusKey)}</h3>
      {query.data && <span className="shrink-0 rounded-full bg-surface px-2 py-0.5 text-caption tabular-nums text-muted ring-1 ring-divider">{cards.length}{query.hasNextPage ? "+" : ""}</span>}
    </div>
    {blocked && <p className="mb-2 text-caption font-medium text-warning-ink">{t("issueCannotDrop")}</p>}
    <LoadFeedback queries={[query]} />
    {query.data && cards.length === 0 && <p className="py-2 text-caption text-muted">{t("issueColumnEmpty")}</p>}
    {list ? listItems : <SortableContext id={`status:${statusKey}`} items={cards.map(card => card.id)}
      strategy={verticalListSortingStrategy}>{listItems}</SortableContext>}
    {list ? more : <DropArea statusKey={statusKey} slot={{ kind: "end" }} disabled={disabled || cards.length === 0}>
      <div className={cards.length > 0 ? "mt-1 min-h-5" : undefined}>{more}</div>
    </DropArea>}
  </>;

  return <section data-issue-column={statusKey} aria-labelledby={heading} className={`rounded-panel border p-3 ${list ? "min-w-0" : "min-h-36 w-72 shrink-0"}
    ${blocked ? "border-control bg-warning-surface" : "border-divider bg-surface-subtle/60"}`}>
    {list ? content : <DropArea statusKey={statusKey} slot={{ kind: cards.length ? "end" : "top" }} disabled={disabled}
      pointerOnly={cards.length > 0}><div className="min-h-28">{content}</div></DropArea>}
  </section>;
}
