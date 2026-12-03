"use client";

import {
  actorKeyOf,
  decodeActorKey,
  handoffTarget,
  issueQueryOptions,
  paths,
  projectQueryOptions,
  resolveIssueWorkflow,
  useMarkIssueReadMutation,
  useUpdateIssueMutation,
  type Agent,
  type IssueType,
  type Member,
  type ProjectListItem,
  type Status,
  type Workflow,
} from "@baton/core";
import { Badge, Callout, CloseIcon, Field, IconButton, Input, Select } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { t } from "../i18n";
import { LabelChips } from "../labels/label-chip";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions, isSquadSelectable, useWorkspaceSquads } from "../shared/actor-options";
import { useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { Markdown } from "../shared/markdown";
import { actorLabel, memberName } from "./issue-display";
import { HandoffConfirm } from "./handoff-confirm";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { issuePriorityLabel, priorities } from "./issue-priority";
import { useWorkspaceAssigneePicks } from "./issue-view-provider";

export interface IssuePeekContextValue {
  peekIssueId: string | null;
  openPeek: (issueId: string) => void;
  closePeek: () => void;
}

export const IssuePeekContext = createContext<IssuePeekContextValue | null>(null);

export function useOptionalIssuePeek() {
  return useContext(IssuePeekContext);
}

export function IssuePeekDrawer({
  issueRef,
  statuses,
  statusName,
  workflows,
  issueTypes,
  projects,
  members,
  membersTruncated,
  agents,
  onClose,
}: {
  issueRef: string;
  statuses: readonly Status[];
  statusName: (key: string) => string;
  workflows?: readonly Workflow[];
  issueTypes?: readonly IssueType[];
  projects: readonly ProjectListItem[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  onClose: () => void;
}) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const titleId = useId();
  const panelRef = useRef<HTMLElement>(null);
  const query = useQuery(issueQueryOptions(api, wsId, issueRef));
  const detail = query.data;
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const markRead = useMarkIssueReadMutation(api, wsId);
  const markedReadRef = useRef<string | null>(null);

  const squadQuery = useWorkspaceSquads();
  const squads = squadQuery.data?.squads;
  const start = useIssueStartConfirmation(statuses, agents, squads);
  const workload = useAgentWorkload();
  const { recentPicks, recordPick } = useWorkspaceAssigneePicks();

  const fixedProjectQuery = useQuery({
    ...projectQueryOptions(api, wsId, detail?.projectId ?? ""),
    enabled: Boolean(detail?.projectId),
  });

  const [fieldError, setFieldError] = useState<string>();
  const [handoff, setHandoff] = useState<{ statusKey: string; memberId: string; requiresReview?: boolean }>();

  useLayoutEffect(() => {
    panelRef.current?.focus();
  }, [issueRef]);

  useEffect(() => {
    if (!detail || !detail.unread) return;
    if (markedReadRef.current === detail.id) return;
    if (typeof (api as { markIssueRead?: unknown }).markIssueRead !== "function") return;
    markedReadRef.current = detail.id;
    markRead.mutate(detail.id);
  }, [api, detail, markRead]);

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key !== "Escape" || event.defaultPrevented || event.nativeEvent.isComposing) return;
    if (event.target instanceof Element && event.target.closest("dialog")) return;
    event.preventDefault();
    onClose();
  }

  async function patchField(input: Parameters<typeof updateIssue.mutateAsync>[0]["input"]) {
    if (!detail) return;
    setFieldError(undefined);
    try {
      await updateIssue.mutateAsync({ id: detail.id, input });
    } catch (cause) {
      setFieldError(errorMessage(cause));
    }
  }

  function handleDateChange(kind: "start" | "due", nextRaw: string) {
    if (!detail) return;
    const next = nextRaw || null;
    const nextStart = kind === "start" ? next : detail.startDate;
    const nextDue = kind === "due" ? next : detail.dueDate;
    if (nextStart && nextDue && nextDue < nextStart) {
      setFieldError(t("issueDateOrder"));
      return;
    }
    void patchField(kind === "start" ? { startDate: next } : { dueDate: next });
  }

  const project = detail?.projectId
    ? (fixedProjectQuery.data ?? projects.find(item => item.id === detail.projectId))
    : undefined;
  const resolved = detail
    ? resolveIssueWorkflow({ ...detail, project }, workflows, issueTypes)
    : undefined;
  const steps = resolved?.steps;

  function changeStatus(statusKey: string) {
    if (!detail || !statusKey || statusKey === detail.statusKey) return;
    const apply = (deferStart?: true) => { void patchField({ statusKey, ...(deferStart && { deferStart }) }); };
    if (resolved && detail.statusKey === "backlog") {
      const requiresReview = steps?.find(step => step.statusKey === statusKey)?.requiresReview;
      const memberIds = members && !membersTruncated ? new Set(members.map(member => member.userId)) : undefined;
      const target = handoffTarget(detail, statusKey, resolved.steps, { memberIds, hasScopedWorkflow: resolved.isScoped || requiresReview });
      if (target) {
        setHandoff({ statusKey, memberId: target.id, requiresReview });
        return;
      }
      if (start.confirmBacklogExit([{ issue: detail, workflow: resolved }], statusKey, apply)) return;
    }
    apply();
  }

  const assigneeKey = detail ? actorKeyOf(detail.assignee) : "";
  const selectableAssignee = detail?.assignee?.type === "agent"
    ? agents?.some(agent => agent.id === detail.assignee?.id && agent.archivedAt === null)
    : detail?.assignee?.type === "squad"
      ? squads?.some(squad => squad.id === detail.assignee?.id && isSquadSelectable(squad, agents))
      : detail?.assignee?.type === "member" && (members ?? []).some(member => member.userId === detail.assignee?.id);

  return (
    <aside
      ref={panelRef}
      role="complementary"
      aria-label={t("issuePeekDrawerLabel")}
      data-issue-peek-drawer={issueRef}
      tabIndex={-1}
      onKeyDown={onKeyDown}
      className="fixed inset-y-0 end-0 z-40 flex w-[min(32rem,100vw)] flex-col overflow-hidden border-s border-divider bg-surface text-ink shadow-(--shadow-popover) outline-none"
    >
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-divider bg-surface-subtle/40 px-4 py-3">
        <div className="flex min-w-0 items-center gap-2">
          <span className="rounded-control bg-surface px-2 py-0.5 font-mono text-caption font-semibold tabular-nums text-muted ring-1 ring-inset ring-divider">
            {detail?.identifier ?? issueRef}
          </span>
        </div>
        <div className="flex items-center gap-1.5">
          {detail && (
            <NavigationLink
              variant="button"
              href={paths.issue(slug, detail.identifier)}
              onClick={onClose}
              className="text-caption"
            >
              {t("issuePeekOpenFull")}
            </NavigationLink>
          )}
          <IconButton
            size="sm"
            aria-label={t("close")}
            title={t("close")}
            onClick={onClose}
          >
            <CloseIcon />
          </IconButton>
        </div>
      </header>

      <div className="grid min-h-0 flex-1 content-start gap-4 overflow-y-auto p-4">
        <LoadFeedback queries={[query]} />

        {detail && (
          <>
            {detail.duplicateOfId && (
              <div className="flex items-center gap-2 rounded-control border border-warning-ink/30 bg-warning-surface px-3 py-2 text-caption text-warning-ink">
                <Badge tone="warning">
                  {t("issueDuplicateBanner", {
                    identifier: detail.duplicateOfIdentifier ?? detail.duplicateOfId,
                  })}
                </Badge>
              </div>
            )}

            <div className="grid gap-1">
              <h2 id={titleId} className="text-heading font-semibold tracking-tight text-ink wrap-anywhere">
                {detail.title}
              </h2>
              <p className="text-caption text-muted">
                {t("issueCreatedBy", {
                  name: actorLabel(detail.creator, members, membersTruncated, agents),
                })}
              </p>
            </div>

            {fieldError && <Callout tone="warning" role="alert">{fieldError}</Callout>}

            <div className="grid gap-3 rounded-panel border border-divider/80 bg-surface-subtle/35 p-3 sm:grid-cols-2">
              <Field label={t("issueStatus")}>
                {props => (
                  <Select
                    {...props}
                    value={detail.statusKey}
                    disabled={updateIssue.isPending}
                    onChange={event => changeStatus(event.currentTarget.value)}
                  >
                    {!steps?.some(step => step.statusKey === detail.statusKey) && (
                      <option value={detail.statusKey}>{statusName(detail.statusKey)}</option>
                    )}
                    {(steps ?? statuses.map(s => ({ statusKey: s.key }))).map(step => (
                      <option key={step.statusKey} value={step.statusKey}>
                        {statusName(step.statusKey)}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>

              <Field label={t("issuePriority")}>
                {props => (
                  <Select
                    {...props}
                    value={detail.priority === "unknown" ? "none" : detail.priority}
                    disabled={updateIssue.isPending}
                    onChange={event => {
                      const next = priorities.find(item => item === event.currentTarget.value);
                      if (next && next !== detail.priority) void patchField({ priority: next });
                    }}
                  >
                    {priorities.map(value => (
                      <option key={value} value={value}>
                        {issuePriorityLabel(value)}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>

              <div className="sm:col-span-2">
                <Field label={t("issueAssignee")}>
                  {props => (
                    <Select
                      {...props}
                      value={assigneeKey}
                      disabled={updateIssue.isPending}
                      onChange={event => {
                        const nextVal = event.currentTarget.value;
                        if (nextVal === assigneeKey) return;
                        const decoded = decodeActorKey(nextVal);
                        start.confirmAssignment([detail], decoded, statusKey => {
                          if (decoded) recordPick(decoded);
                          void patchField({ assignee: decoded, ...(statusKey && { statusKey }) });
                        });
                      }}
                    >
                      <option value="">{t("issueUnassigned")}</option>
                      {detail.assignee && !selectableAssignee && (
                        <option value={assigneeKey} disabled>
                          {actorLabel(detail.assignee, members, membersTruncated, agents, squads)}
                        </option>
                      )}
                      <ActorOptions
                        members={members}
                        agents={agents}
                        squads={squads}
                        workload={workload}
                        recentPicks={recentPicks}
                      />
                    </Select>
                  )}
                </Field>
              </div>

              <Field label={t("issueStartDate")}>
                {props => (
                  <Input
                    {...props}
                    type="date"
                    value={detail.startDate ?? ""}
                    disabled={updateIssue.isPending}
                    onChange={event => handleDateChange("start", event.currentTarget.value)}
                  />
                )}
              </Field>

              <Field label={t("issueDueDate")}>
                {props => (
                  <Input
                    {...props}
                    type="date"
                    value={detail.dueDate ?? ""}
                    disabled={updateIssue.isPending}
                    onChange={event => handleDateChange("due", event.currentTarget.value)}
                  />
                )}
              </Field>
            </div>

            {detail.labels.length > 0 && (
              <div className="grid gap-1.5">
                <span className="text-caption font-medium text-muted">{t("labels")}</span>
                <LabelChips labels={detail.labels} max={detail.labels.length} size="sm" />
              </div>
            )}

            <div className="grid gap-1.5">
              <span className="text-caption font-medium text-muted">{t("issueDescription")}</span>
              {detail.description.trim() ? (
                <div className="rounded-control border border-divider/70 bg-surface p-3">
                  <Markdown
                    source={detail.description}
                    slug={slug}
                    members={members ?? []}
                    agents={agents}
                    membersReady={Boolean(members)}
                    membersTruncated={membersTruncated}
                  />
                </div>
              ) : (
                <p className="text-caption text-muted">{t("issueDescriptionEmpty")}</p>
              )}
            </div>
          </>
        )}
      </div>
      {start.dialog}
      {detail && handoff && <HandoffConfirm
        member={members ? memberName(handoff.memberId, members, membersTruncated) : t("issueConfiguredHandler")}
        status={statusName(handoff.statusKey)}
        reviewIssueId={handoff.requiresReview ? detail.id : undefined}
        onClose={() => setHandoff(undefined)}
        onConfirm={delivery => {
          setHandoff(undefined);
          void patchField({ statusKey: handoff.statusKey, ...delivery });
        }}
      />}
    </aside>
  );
}
