import {
  boardColumnQueryOptions,
  type Agent,
  type BoardColumnFilters,
  type CardPropertyKey,
  type Issue,
  type IssueGroupBy,
  type Member,
  type ProjectListItem,
} from "@baton/core";
import { useInfiniteQuery, useQueryClient } from "@tanstack/react-query";
import { useSyncExternalStore, type ReactNode } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";
import { IssueCard, IssueRow } from "./issue-card";
import { actorLabel } from "./issue-display";

export function OtherColumns({ keys, cardsIn, discoveryComplete, noWorkflowColumns, list, children }: {
  keys: readonly string[];
  cardsIn: (statusKey: string) => readonly Issue[] | undefined;
  discoveryComplete: () => boolean;
  noWorkflowColumns: boolean;
  list: boolean;
  children: ReactNode;
}) {
  const cache = useQueryClient().getQueryCache();
  const state = useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => keys.some(key => !!cardsIn(key)?.length) ? "populated" : discoveryComplete() ? "empty" : "loading",
    () => "loading",
  );
  const hasCards = state === "populated";
  return (
    <div role={hasCards ? "region" : undefined} aria-label={hasCards ? t("issueOtherStatuses") : undefined}>
      {hasCards && <h3 className="mb-2.5 px-0.5 text-caption font-semibold tracking-wide text-muted">{t("issueOtherStatuses")}</h3>}
      <div className={list ? "grid gap-2.5" : "flex items-stretch gap-3"}>{children}</div>
      {noWorkflowColumns && state === "empty" && <p className="text-control text-muted">{t("issueNoColumns")}</p>}
      {noWorkflowColumns && state === "loading" && <p role="status" className="text-control text-muted">{t("loading")}</p>}
    </div>
  );
}

/** Subscribes to one column query in non-status groupBy modes without rendering a column box. */
function ColumnQuerySubscriber({ statusKey, filters }: { statusKey: string; filters: BoardColumnFilters }) {
  const { id: wsId } = useWorkspace();
  useInfiniteQuery(boardColumnQueryOptions(useApi(), wsId, statusKey, filters));
  return null;
}

export function CustomGroupedView({
  groupBy,
  list,
  statusKeys,
  filters,
  cardsIn,
  members,
  membersTruncated,
  agents,
  projects,
  cardProperties,
}: {
  groupBy: Exclude<IssueGroupBy, "status">;
  list: boolean;
  statusKeys: readonly string[];
  filters: BoardColumnFilters;
  cardsIn: (statusKey: string) => readonly Issue[] | undefined;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects: readonly ProjectListItem[];
  cardProperties: readonly CardPropertyKey[];
}) {
  const cache = useQueryClient().getQueryCache();
  useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => statusKeys.map(k => (cardsIn(k) ?? []).map(i => `${i.id}:${i.revision}`).join(",")).join("|"),
    () => "",
  );

  const allCards: Issue[] = [];
  const seen = new Set<string>();
  for (const key of statusKeys) {
    for (const card of cardsIn(key) ?? []) {
      if (!seen.has(card.id)) {
        seen.add(card.id);
        allCards.push(card);
      }
    }
  }

  const groups: { id: string; label: string; issues: Issue[] }[] = [];
  if (groupBy === "none") {
    groups.push({ id: "all", label: t("issuePresetAll"), issues: allCards });
  } else if (groupBy === "priority") {
    for (const p of priorities) {
      const items = allCards.filter(i => i.priority === p);
      if (items.length > 0) groups.push({ id: `priority:${p}`, label: issuePriorityLabel(p), issues: items });
    }
  } else if (groupBy === "project") {
    const map = new Map<string, { label: string; issues: Issue[] }>();
    for (const card of allCards) {
      const key = card.projectId ?? "none";
      const label = card.projectId ? (projects.find(p => p.id === card.projectId)?.name ?? card.projectId) : t("swimlaneNoProjectGroup");
      const entry = map.get(key) ?? { label, issues: [] };
      entry.issues.push(card);
      map.set(key, entry);
    }
    for (const [id, entry] of map) groups.push({ id: `project:${id}`, ...entry });
  } else {
    const map = new Map<string, { label: string; issues: Issue[] }>();
    for (const card of allCards) {
      const key = card.assignee ? `${card.assignee.type}:${card.assignee.id}` : "none";
      const label = !card.assignee ? t("swimlaneUnassignedGroup")
        : card.assignee.type === "squad" ? t("issueSquadAssignee")
        : card.assignee.type === "unknown" ? t("issueUnknownAssignee")
        : actorLabel(card.assignee, members, membersTruncated, agents);
      const entry = map.get(key) ?? { label, issues: [] };
      entry.issues.push(card);
      map.set(key, entry);
    }
    for (const [id, entry] of map) groups.push({ id: `assignee:${id}`, ...entry });
  }

  return (
    <div data-custom-grouped={groupBy} className="grid min-w-0 gap-3">
      {statusKeys.map(key => <ColumnQuerySubscriber key={key} statusKey={key} filters={filters} />)}
      {groups.length === 0 ? (
        <p className="rounded-panel border border-dashed border-divider px-4 py-6 text-center text-control text-muted">
          {t("issueTableEmpty")}
        </p>
      ) : (
        <div className={list ? "grid gap-3" : "flex items-stretch gap-3 overflow-x-auto pb-2"}>
          {groups.map(group => (
            <section
              key={group.id}
              aria-label={group.label}
              className={list
                ? "min-w-0 rounded-panel border border-divider/80 bg-surface shadow-(--shadow-card)"
                : "min-h-36 min-w-[16.5rem] max-w-[22rem] flex-1 rounded-panel border border-divider/70 bg-surface-subtle/60 p-2.5"}
            >
              <div className={list
                ? "flex items-center gap-2 rounded-t-[calc(var(--radius-panel)-1px)] border-b border-divider bg-surface-subtle/70 px-3.5 py-2"
                : "flex items-center gap-2 px-1 pb-2"}
              >
                <h3 className="min-w-0 truncate text-control font-semibold text-ink">{group.label}</h3>
                <span className="shrink-0 rounded-full bg-surface px-2 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-divider">
                  {group.issues.length}
                </span>
              </div>
              <ul className={list ? "divide-y divide-divider/80" : "grid gap-2"}>
                {group.issues.map(issue => (
                  list ? (
                    <IssueRow
                      key={issue.id}
                      issue={issue}
                      members={members}
                      membersTruncated={membersTruncated}
                      agents={agents}
                      projects={projects}
                      cardProperties={cardProperties}
                    />
                  ) : (
                    <IssueCard
                      key={issue.id}
                      issue={issue}
                      blocked={false}
                      members={members}
                      membersTruncated={membersTruncated}
                      agents={agents}
                      projects={projects}
                      cardProperties={cardProperties}
                    />
                  )
                ))}
              </ul>
            </section>
          ))}
        </div>
      )}
    </div>
  );
}
