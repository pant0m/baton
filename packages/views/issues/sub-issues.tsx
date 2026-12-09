import {
  actorKeyOf, ApiError, decodeActorKey, encodeActorKey, issueChildrenQueryOptions,
  paths, resolveIssueWorkflow, runsQueryOptions, subtaskGraphQueryOptions,
  useCreateIssueMutation, useUpdateIssueMutation, workflowsQueryOptions,
  type Agent, type Issue, type IssueDetail, type Member, type ProjectListItem, type Squad, type Status, type StatusCategory,
} from "@baton/core";
import {
  Avatar, Badge, Button, Callout, ColorSwatch, Field, Icon, Input, Menu, PlusIcon,
  SegmentedControl, StatusDot, type BadgeTone, type MenuItem,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useId, useMemo, useRef, useState } from "react";
import { formatCalendarDate, t } from "../i18n";
import { LabelDot } from "../labels/label-chip";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { projectPriorityLabel } from "../projects/project-display";
import { findById, findMember } from "../shared/actor-directory";
import { isSquadSelectable, useAssignable, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { type BatchOutcomeBanner } from "./batch-action-toolbar";
import { IssueMenuContext, useIssueMenuTrigger } from "./issue-context-menu-trigger";
import { actorLabel } from "./issue-display";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { SubtaskDagSwimlane } from "./subtask-dag-swimlane";
import { CustomFieldControl, useWorkspaceIssueTypes } from "./use-issue-types";
import { useStandaloneIssueContextMenu } from "./use-standalone-issue-context-menu";

const BatchActionToolbar = lazy(() => import("./batch-action-toolbar").then(module => ({ default: module.BatchActionToolbar })));

const categoryTones: Record<StatusCategory, BadgeTone> = {
  unstarted: "neutral", started: "info", done: "success", closed: "neutral", unknown: "neutral",
};

function ProgressRing({ done, total }: { done: number; total: number }) {
  const radius = 6;
  const circumference = 2 * Math.PI * radius;
  const ratio = total > 0 ? Math.min(1, Math.max(0, done / total)) : 0;
  const offset = circumference * (1 - ratio);
  return (
    <svg aria-hidden="true" viewBox="0 0 16 16" className="size-4 shrink-0 -rotate-90">
      <circle cx="8" cy="8" r={radius} fill="none" stroke="currentColor" strokeWidth="2" className="text-divider" />
      {ratio > 0 && (
        <circle
          cx="8"
          cy="8"
          r={radius}
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeDasharray={circumference}
          strokeDashoffset={offset}
          className={ratio >= 1 ? "text-success-ink" : "text-action"}
        />
      )}
    </svg>
  );
}

function isOverdueDate(dueDate: string | null | undefined, category?: StatusCategory): boolean {
  if (!dueDate || category === "done" || category === "closed") return false;
  const parsed = Date.parse(`${dueDate}T23:59:59`);
  return Number.isFinite(parsed) && parsed < Date.now();
}

export function SubIssues({ issue, statuses, members, membersTruncated, agents, projects = [], createTrigger }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  projects?: readonly ProjectListItem[];
  createTrigger?: number;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  // Batch edits, workspace run activity and the subtask graph are members' tools.
  const guest = useIsGuest();
  const heading = useId();
  const listPanelId = useId();
  const [expanded, setExpanded] = useState(true);
  const [viewMode, setViewMode] = useState<"list" | "dag">("list");
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [batchBanner, setBatchBanner] = useState<BatchOutcomeBanner>();
  const [rowError, setRowError] = useState<string>();
  const [pendingChildIds, setPendingChildIds] = useState<ReadonlySet<string>>(() => new Set());

  const query = useQuery(issueChildrenQueryOptions(api, id, issue.id));
  const children = useMemo(() => query.data?.issues ?? [], [query.data?.issues]);
  const totalCount = Math.max(issue.subIssueCount, children.length);
  const doneCount = children.length > issue.subIssueCount
    ? children.filter(child => statuses.find(s => s.key === child.statusKey)?.category === "done").length
    : issue.subIssueDoneCount;
  const showDag = !guest && totalCount > 0 && viewMode === "dag";

  const activeRuns = useQuery({
    ...runsQueryOptions(api, id, { status: "running" }),
    enabled: !guest && !showDag && children.length > 0,
  });
  const graphQuery = useQuery({
    ...subtaskGraphQueryOptions(api, id, issue.id),
    enabled: showDag,
  });
  const workflowsQuery = useQuery({
    ...workflowsQueryOptions(api, id),
    enabled: children.length > 0,
  });
  const squadsQuery = useWorkspaceSquads(children.length > 0);
  const squads: readonly Squad[] | undefined = squadsQuery.data?.squads;
  const issueTypesQuery = useWorkspaceIssueTypes();
  const issueTypes = issueTypesQuery.data?.issueTypes;

  const runningIssueIds = useMemo(
    () => new Set((activeRuns.data?.runs ?? []).flatMap(run => (run.issueId ? [run.issueId] : []))),
    [activeRuns.data?.runs],
  );
  const runningCount = useMemo(
    () => children.filter(child => runningIssueIds.has(child.id)).length,
    [children, runningIssueIds],
  );

  const create = useCreateIssueMutation(api, id);
  const updateChild = useUpdateIssueMutation(api, id);
  const start = useIssueStartConfirmation(statuses, agents, squads);
  const taskType = issueTypes?.find(item => item.key === "task");
  const requiredTaskFields = taskType?.fields.filter(field => field.required) ?? [];
  const [draft, setDraft] = useState<string>();
  const [invalid, setInvalid] = useState<string>();
  const [customFieldValues, setCustomFieldValues] = useState<Record<string, string>>({});
  const [customFieldErrors, setCustomFieldErrors] = useState<Record<string, string>>({});
  const lastCreateTrigger = useRef(createTrigger ?? 0);

  // Drop stale selections whenever the child list changes.
  const childIdSet = useMemo(() => new Set(children.map(child => child.id)), [children]);
  const activeSelectedIds = useMemo(
    () => selectedIds.filter(item => childIdSet.has(item)),
    [selectedIds, childIdSet],
  );

  function openQuickCreate() {
    create.reset();
    setExpanded(true);
    setViewMode("list");
    setInvalid(undefined);
    setCustomFieldValues({});
    setCustomFieldErrors({});
    setDraft("");
  }

  useEffect(() => {
    if (!createTrigger || createTrigger === lastCreateTrigger.current) return;
    lastCreateTrigger.current = createTrigger;
    setExpanded(true);
    setViewMode("list");
    setDraft(current => current ?? "");
    setInvalid(undefined);
  }, [createTrigger]);

  function resetQuickCreate() {
    setDraft(undefined);
    setInvalid(undefined);
    setCustomFieldValues({});
    setCustomFieldErrors({});
  }

  function resolveChildWorkflow(child: Issue) {
    return resolveIssueWorkflow(
      { ...child, issueTypeKey: child.issueTypeKey ?? "task" },
      workflowsQuery.data?.workflows,
      issueTypes,
    );
  }

  async function patchChild(childId: string, input: Parameters<typeof updateChild.mutateAsync>[0]["input"]) {
    setRowError(undefined);
    setPendingChildIds(prev => new Set([...prev, childId]));
    try {
      await updateChild.mutateAsync({ id: childId, input });
    } catch (cause) {
      setRowError(errorMessage(cause));
    } finally {
      setPendingChildIds(prev => {
        const next = new Set(prev);
        next.delete(childId);
        return next;
      });
    }
  }

  function statusDisplay(key: string) {
    return statusLabel(statuses.find(item => item.key === key) ?? key);
  }

  const allSelected = children.length > 0 && activeSelectedIds.length === children.length;
  const anySelected = activeSelectedIds.length > 0;

  function toggleSelect(childId: string) {
    setSelectedIds(prev => prev.includes(childId) ? prev.filter(item => item !== childId) : [...prev, childId]);
  }

  function toggleSelectAll() {
    setSelectedIds(allSelected ? [] : children.map(child => child.id));
  }

  const assignableAgents = useAssignable(agents);
  const assignableSquads = useAssignable(squads);
  const assigneeOptions = useMemo(() => [
    { id: "", label: t("issueUnassigned") },
    ...members.map(member => ({ id: encodeActorKey("member", member.userId), label: member.name, group: t("actorMembers") })),
    ...(assignableAgents ?? []).filter(agent => agent.archivedAt === null).map(agent => ({
      id: encodeActorKey("agent", agent.id), label: agent.name, group: t("agents"),
    })),
    ...(assignableSquads ?? []).filter(squad => isSquadSelectable(squad, agents)).map(squad => ({
      id: encodeActorKey("squad", squad.id), label: t("squadOptionLabel", { name: squad.name }), group: t("actorSquads"),
    })),
  ], [members, agents, assignableAgents, assignableSquads]);

  const issueMenu = useStandaloneIssueContextMenu({
    issues: children,
    statuses,
    statusName: statusDisplay,
    workflows: workflowsQuery.data?.workflows,
    projects,
    members,
    membersTruncated,
    agents,
    squads,
  });

  const isQuietEmpty = totalCount === 0 && draft === undefined && !query.isError && !query.data?.truncated;

  if (isQuietEmpty) {
    return (
      <section aria-label={t("issueChildren")} className="border-t border-divider pt-3">
        <Button
          variant="ghost"
          size="sm"
          className="gap-1.5 px-1.5 text-caption text-muted hover:text-ink"
          onClick={openQuickCreate}
        >
          <span aria-hidden="true" className="[&_svg]:size-3.5"><PlusIcon /></span>
          {t("issueNewChild")}
        </Button>
      </section>
    );
  }

  return (
    <section id="issue-sub-issues" aria-labelledby={heading} className="grid gap-3 border-t border-divider pt-5">
      {start.dialog}
      {issueMenu.overlays}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            aria-label={t("subIssueToggleList")}
            aria-expanded={expanded}
            aria-controls={expanded ? listPanelId : undefined}
            onClick={() => setExpanded(prev => !prev)}
            className="inline-flex cursor-pointer items-center gap-1.5 rounded-control px-1 py-0.5 text-muted transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            <Icon className={`size-3.5 shrink-0 transition-transform ${expanded ? "" : "-rotate-90"}`}>
              <path d="m6 9 6 6 6-6" />
            </Icon>
          </button>
          <h2 id={heading} className="text-heading font-semibold tracking-tight">{t("issueChildren")}</h2>
          {totalCount > 0 && (
            <span
              className="inline-flex items-center gap-1.5 rounded-full bg-surface-subtle px-2 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-inset ring-divider"
              aria-label={t("issueSubtaskProgress", { done: doneCount, total: totalCount })}
            >
              <ProgressRing done={doneCount} total={totalCount} />
              <span>{doneCount}/{totalCount}</span>
            </span>
          )}
          {runningCount > 0 && (
            <span data-testid="sub-issues-running-summary" className="inline-flex">
              <Badge tone="info">
                <StatusDot tone="busy" pulse />
                {t("subIssueActiveRunsCount", { count: runningCount })}
              </Badge>
            </span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {expanded && !showDag && !guest && children.length > 1 && (
            <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-control px-1.5 py-0.5 text-caption text-muted hover:text-ink">
              <input
                type="checkbox"
                aria-label={t("subIssueSelectAll")}
                checked={allSelected}
                onChange={toggleSelectAll}
                className="size-3.5 accent-action"
              />
            </label>
          )}
          {totalCount > 0 && !guest && (
            <SegmentedControl
              size="sm"
              label={t("subIssueViewMode")}
              value={viewMode}
              onChange={next => {
                setExpanded(true);
                setViewMode(next);
              }}
              options={[
                { value: "list", label: t("subIssueViewList") },
                { value: "dag", label: t("subIssueViewDag") },
              ]}
            />
          )}
          {draft === undefined && (
            <Button variant="secondary" size="sm" onClick={openQuickCreate}>
              {t("issueNewChild")}
            </Button>
          )}
        </div>
      </div>

      {rowError && <Callout tone="warning" role="alert">{rowError}</Callout>}
      {issueMenu.notices}
      {batchBanner && (
        <Callout tone={batchBanner.tone} role="status">{batchBanner.message}</Callout>
      )}

      {expanded && (
        <div id={listPanelId} className="grid gap-3">
          {showDag ? (
            <>
              <LoadFeedback queries={[graphQuery]} />
              {graphQuery.data && (
                <SubtaskDagSwimlane
                  graph={graphQuery.data}
                  statuses={statuses}
                  members={members}
                  membersTruncated={membersTruncated}
                  agents={agents}
                  slug={slug}
                />
              )}
            </>
          ) : (
            <>
              <LoadFeedback queries={[query]} />
              {query.data?.truncated && <p className="text-caption text-muted">{t("issueChildrenTruncated")}</p>}
              {children.length > 0 && (
                <IssueMenuContext.Provider value={issueMenu.contextValue}>
                  <ul className="divide-y divide-divider/80 overflow-hidden rounded-control border border-divider/80">
                    {children.map(child => {
                      const status = statuses.find(item => item.key === child.statusKey);
                      const assignee = child.assignee;
                      const assigneeLabel = actorLabel(assignee, members, membersTruncated, agents, squads);
                      const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
                      const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
                      const isRunning = child.statusKey === "in_progress" || runningIssueIds.has(child.id);
                      const isPending = pendingChildIds.has(child.id);
                      const checked = activeSelectedIds.includes(child.id);
                      const overdue = isOverdueDate(child.dueDate, status?.category);
                      const childWorkflow = resolveChildWorkflow(child);
                      const statusChoices = childWorkflow.steps?.length
                        ? childWorkflow.steps.map(step => step.statusKey)
                        : statuses.map(item => item.key);
                      const statusItems: MenuItem[] = statusChoices.map(key => ({
                        id: key,
                        label: statusDisplay(key),
                        selected: key === child.statusKey,
                        onSelect: () => {
                          if (key === child.statusKey) return;
                          const apply = (deferStart?: true) => {
                            void patchChild(child.id, { statusKey: key, ...(deferStart && { deferStart }) });
                          };
                          if (!start.confirmBacklogExit([{ issue: child, workflow: childWorkflow }], key, apply)) {
                            apply();
                          }
                        },
                      }));
                      const currentAssigneeKey = actorKeyOf(child.assignee);
                      const assigneeItems: MenuItem[] = assigneeOptions.map(option => ({
                        ...option,
                        selected: option.id === currentAssigneeKey,
                        onSelect: () => {
                          if (option.id === currentAssigneeKey) return;
                          const decoded = decodeActorKey(option.id);
                          start.confirmAssignment([child], decoded, statusKey => {
                            void patchChild(child.id, { assignee: decoded, ...(statusKey && { statusKey }) });
                          });
                        },
                      }));

                      return (
                        <SubIssueRow
                          key={child.id}
                          child={child}
                          slug={slug}
                          guest={guest}
                          status={status}
                          assigneeLabel={assigneeLabel}
                          assigneeAgent={assigneeAgent}
                          assigneeMember={assigneeMember}
                          isRunning={isRunning}
                          isPending={isPending}
                          checked={checked}
                          anySelected={anySelected}
                          overdue={overdue}
                          statusItems={statusItems}
                          assigneeItems={assigneeItems}
                          onToggleSelect={() => toggleSelect(child.id)}
                        />
                      );
                    })}
                  </ul>
                </IssueMenuContext.Provider>
              )}

              {activeSelectedIds.length > 0 && (
                <Suspense fallback={null}>
                  <BatchActionToolbar
                    placement="inline"
                    selectedIds={activeSelectedIds}
                    findIssueById={childId => children.find(item => item.id === childId)}
                    resolveWorkflow={resolveChildWorkflow}
                    statuses={statuses}
                    statusName={statusDisplay}
                    members={members}
                    agents={agents}
                    projects={projects}
                    onClearSelection={() => setSelectedIds([])}
                    onCompleted={(_result, banner) => {
                      setBatchBanner(banner);
                      setSelectedIds([]);
                    }}
                  />
                </Suspense>
              )}
            </>
          )}
        </div>
      )}

      {draft !== undefined && (
        <form
          className="grid gap-2"
          noValidate
          onSubmit={event => {
            event.preventDefault();
            const title = draft.trim();
            const titleInvalid = !title || [...title].length > 200;
            const nextFieldErrors: Record<string, string> = {};
            for (const field of requiredTaskFields) {
              if (!(customFieldValues[field.key] ?? "").trim()) {
                nextFieldErrors[field.key] = t("issueTypeCfgRequiredField", { name: field.name });
              }
            }
            if (titleInvalid || Object.keys(nextFieldErrors).length > 0) {
              setInvalid(titleInvalid ? t(!title ? "issueTitleRequired" : "issueTitleTooLong") : undefined);
              setCustomFieldErrors(nextFieldErrors);
              return;
            }
            setInvalid(undefined);
            setCustomFieldErrors({});
            const nonEmptyCustomFields: Record<string, string> = {};
            for (const field of requiredTaskFields) {
              const raw = customFieldValues[field.key] ?? "";
              if (raw.trim() !== "") nonEmptyCustomFields[field.key] = raw;
            }
            if (!create.isPending) {
              create.mutate(
                {
                  title,
                  parentId: issue.id,
                  ...(Object.keys(nonEmptyCustomFields).length > 0 ? { customFields: nonEmptyCustomFields } : {}),
                },
                {
                  onSuccess: resetQuickCreate,
                  onError: cause => {
                    if (cause instanceof ApiError && cause.code === "validation" && cause.field?.startsWith("custom_fields.")) {
                      const fieldKey = cause.field.slice("custom_fields.".length);
                      setCustomFieldErrors({ [fieldKey]: errorMessage(cause) });
                    }
                  },
                },
              );
            }
          }}
        >
          <Field
            label={t("issueNewChildTitle")}
            error={invalid ?? (create.isError && !(create.error instanceof ApiError && create.error.code === "validation" && create.error.field?.startsWith("custom_fields.")) ? errorMessage(create.error) : undefined)}
          >
            {props => (
              <Input
                {...props}
                autoFocus
                value={draft}
                disabled={create.isPending}
                onChange={event => {
                  setInvalid(undefined);
                  create.reset();
                  setDraft(event.target.value);
                }}
              />
            )}
          </Field>
          {requiredTaskFields.length > 0 && (
            <div className="grid gap-2">
              {requiredTaskFields.map(field => (
                <CustomFieldControl
                  key={field.key}
                  field={field}
                  required
                  disabled={create.isPending}
                  value={customFieldValues[field.key] ?? ""}
                  error={customFieldErrors[field.key]}
                  onChange={nextValue => {
                    create.reset();
                    setCustomFieldValues(prev => ({ ...prev, [field.key]: nextValue }));
                    setCustomFieldErrors(prev => {
                      if (!prev[field.key]) return prev;
                      const copy = { ...prev };
                      delete copy[field.key];
                      return copy;
                    });
                  }}
                />
              ))}
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" size="sm" loading={create.isPending}>{t("issueCreate")}</Button>
            <Button variant="ghost" size="sm" disabled={create.isPending} onClick={resetQuickCreate}>{t("cancel")}</Button>
          </div>
        </form>
      )}
    </section>
  );
}

function SubIssueRow({
  child,
  slug,
  guest,
  status,
  assigneeLabel,
  assigneeAgent,
  assigneeMember,
  isRunning,
  isPending,
  checked,
  anySelected,
  overdue,
  statusItems,
  assigneeItems,
  onToggleSelect,
}: {
  child: Issue;
  slug: string;
  guest: boolean;
  status?: Status;
  assigneeLabel: string;
  assigneeAgent?: Agent;
  assigneeMember?: Member;
  isRunning: boolean;
  isPending: boolean;
  checked: boolean;
  anySelected: boolean;
  overdue: boolean;
  statusItems: MenuItem[];
  assigneeItems: MenuItem[];
  onToggleSelect: () => void;
}) {
  const menu = useIssueMenuTrigger(child);
  const assignee = child.assignee;
  const visibleLabels = (child.labels ?? []).slice(0, 2);
  const extraLabels = (child.labels?.length ?? 0) - visibleLabels.length;

  return (
    <li
      data-issue-id={child.id}
      {...menu.events}
      className={`group group/sub flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1.5 px-3 py-2 transition-colors hover:bg-surface-subtle/50 ${
        checked ? "bg-info-surface/35" : ""
      }`}
    >
      <div className="flex min-w-0 flex-1 items-center gap-2">
        {!guest && <input
          type="checkbox"
          aria-label={t("subIssueSelect", { identifier: child.identifier })}
          checked={checked}
          onChange={onToggleSelect}
          className={`size-3.5 shrink-0 cursor-pointer accent-action transition-opacity ${
            anySelected || checked ? "opacity-100" : "opacity-0 group-hover/sub:opacity-100 focus-visible:opacity-100"
          }`}
        />}
        {isRunning && (
          <span
            data-sub-issue-running="true"
            title={t("issueSubIssueRunning")}
            aria-label={t("issueSubIssueRunning")}
            className="relative inline-flex size-2 shrink-0"
          >
            <span aria-hidden="true" className="absolute inline-flex h-full w-full animate-ping rounded-full bg-info-ink opacity-75" />
            <span aria-hidden="true" className="relative inline-flex size-2 rounded-full bg-info-ink" />
          </span>
        )}
        <NavigationLink variant="title" href={paths.issue(slug, child.identifier)} className="min-w-0 text-[13.5px]">
          <span className="me-2 font-mono text-caption font-normal tabular-nums text-muted">{child.identifier}</span>
          <span className="wrap-anywhere">{child.title}</span>
        </NavigationLink>
      </div>

      <div className="flex flex-wrap items-center gap-1.5 text-caption text-muted">
        {child.priority !== "none" && (
          <Badge tone={child.priority === "urgent" ? "danger" : child.priority === "high" ? "warning" : "neutral"}>
            {projectPriorityLabel(child.priority)}
          </Badge>
        )}
        {visibleLabels.map(label => (
          <span
            key={label.id}
            className="inline-flex max-w-24 items-center gap-1 rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-ink ring-1 ring-inset ring-divider"
          >
            <LabelDot color={label.color} />
            <span className="truncate">{label.name}</span>
          </span>
        ))}
        {extraLabels > 0 && (
          <span className="text-dense tabular-nums text-muted">+{extraLabels}</span>
        )}
        {child.dueDate && (
          <span className={`text-dense tabular-nums ${overdue ? "font-medium text-danger-ink" : "text-muted"}`}>
            {formatCalendarDate(child.dueDate)}
          </span>
        )}
        <Menu
          label={t("subIssueStatusAria", { identifier: child.identifier })}
          align="end"
          disabled={isPending || statusItems.length === 0}
          loading={isPending}
          triggerClassName="min-h-6! h-auto! px-1! py-0!"
          items={statusItems}
          icon={
            <Badge tone={categoryTones[status?.category ?? "unknown"]}>
              {status?.color && <ColorSwatch color={status.color} className="size-1.5! shrink-0 border-0!" />}
              {statusLabel(status ?? child.statusKey)}
            </Badge>
          }
        />
        <Menu
          label={t("subIssueAssigneeAria", { identifier: child.identifier })}
          align="end"
          disabled={isPending}
          search={{ label: t("issuePropertySearch", { property: t("issueAssignee") }), empty: t("issuePropertyNoMatches") }}
          triggerClassName="min-h-6! h-auto! px-1.5! py-0.5! text-caption text-muted hover:text-ink"
          items={assigneeItems}
          icon={
            <span className="inline-flex min-w-0 items-center gap-1.5">
              {assignee && assigneeLabel !== t("issueMemberUnavailable") && (
                <Avatar
                  name={assigneeLabel}
                  size="xs"
                  kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
                  avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
                  seed={assignee.id}
                  isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
                />
              )}
              <span className="max-w-28 truncate">{assigneeLabel}</span>
            </span>
          }
        />
        {menu.button}
      </div>
    </li>
  );
}
