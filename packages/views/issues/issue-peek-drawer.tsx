"use client";

import {
  adoptIssueText,
  ApiError,
  invalidateIssueActivities,
  issueQueryOptions,
  paths,
  useMarkIssueReadMutation,
  useUpdateIssueMutation,
  type Agent,
  type IssueDetail,
  type IssueType,
  type Member,
  type ProjectListItem,
  type ReviewDeliveryInput,
  type Status,
  type UpdateIssueInput,
  type Workflow,
} from "@baton/core";
import { Button, Callout, CloseIcon, ColorSwatch, Field, Icon, IconButton, Input } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { formatCalendarDate, t } from "../i18n";
import { LabelDot } from "../labels/label-chip";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useIssueDescriptionDrafts } from "../shared/issue-view-provider";
import { useAuth } from "../platform/auth-context";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceSquads } from "../shared/actor-options";
import { useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { shouldIgnorePageShortcut } from "../shared/shortcut-guard";
import { CommentAnnotationTrayProvider, useAnnotationTrayState } from "./comment-annotations";
import { DescriptionEditor } from "./description-editor";
import { ReviewDeliveryConfirm } from "./handoff-confirm";
import { IssueAssigneeProperty } from "./issue-assignee-property";
import { IssueActionsMenu, IssueDuplicateBanner } from "./issue-detail-chrome";
import { IssueReactionsBar } from "./reaction-bar";
import { issueCreationText, IssueTime } from "./issue-display";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";
import { IssuePropertyChip, useFieldSave } from "./issue-property-field";
import { IssueStatusProperty } from "./issue-status-property";
import { IssueTitle } from "./issue-title";
import { IssueSubscriptionToggle } from "./issue-wakeups-section";
import { SubIssues } from "./sub-issues";
import { Timeline } from "./timeline";

const IssueRunHeader = lazy(() => import("./issue-run-header"));

function ChevronUpIcon() {
  return <Icon className="size-3.5 shrink-0"><path d="m18 15-6-6-6 6" /></Icon>;
}

function ChevronDownIcon() {
  return <Icon className="size-3.5 shrink-0"><path d="m6 9 6 6 6-6" /></Icon>;
}

export function IssuePeekDrawer({
  issueRef,
  issueIds = [],
  onSelectIssue,
  statuses,
  issueTypes,
  projects,
  members,
  membersTruncated,
  agents,
  apiBase = "",
  onClose,
}: {
  issueRef: string;
  issueIds?: readonly string[];
  onSelectIssue?: (issueId: string) => void;
  statuses: readonly Status[];
  statusName: (key: string) => string;
  workflows?: readonly Workflow[];
  issueTypes?: readonly IssueType[];
  projects: readonly ProjectListItem[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  apiBase?: string;
  onClose: () => void;
}) {
  const api = useApi();
  const drafts = useIssueDescriptionDrafts();
  const { me } = useAuth();
  const { id: wsId, slug } = useWorkspace();
  const cache = useQueryClient();
  const panelRef = useRef<HTMLElement>(null);
  const query = useQuery(issueQueryOptions(api, wsId, issueRef));
  const detail = query.data;
  const parentIssue = useQuery({
    ...issueQueryOptions(api, wsId, detail?.parentId ?? ""),
    enabled: Boolean(detail?.parentId),
  });
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const markRead = useMarkIssueReadMutation(api, wsId);
  const markedReadRef = useRef<string | null>(null);
  const queue = useRef<Promise<unknown>>(Promise.resolve());

  const squadQuery = useWorkspaceSquads();
  const squads = squadQuery.data?.squads;
  // A guest's issues stay in one of their projects.
  const guest = useIsGuest();
  const workload = useAgentWorkload();
  const labelsQuery = useWorkspaceLabels();
  const annotationTray = useAnnotationTrayState();

  const [fieldError, setFieldError] = useState<string>();
  const [pinError, setPinError] = useState<unknown>();
  const [copiedNotice, setCopiedNotice] = useState<string>();
  const [renameSeq, setRenameSeq] = useState(0);
  const [createChildSeq, setCreateChildSeq] = useState(0);
  const [datesOpen, setDatesOpen] = useState(false);
  const [deliveryProjectId, setDeliveryProjectId] = useState<string>();
  const projectField = useFieldSave();
  const priorityField = useFieldSave();
  const labelsField = useFieldSave();

  const currentIndex = issueIds.indexOf(detail?.id ?? issueRef);
  const hasPrev = currentIndex > 0 && Boolean(onSelectIssue);
  const hasNext = currentIndex >= 0 && currentIndex < issueIds.length - 1 && Boolean(onSelectIssue);

  useLayoutEffect(() => {
    panelRef.current?.focus();
  }, [issueRef]);

  useEffect(() => {
    setDatesOpen(false);
    setFieldError(undefined);
    setPinError(undefined);
    setDeliveryProjectId(undefined);
  }, [issueRef]);

  useEffect(() => {
    if (!copiedNotice) return;
    const timer = window.setTimeout(() => setCopiedNotice(undefined), 2000);
    return () => window.clearTimeout(timer);
  }, [copiedNotice]);

  useEffect(() => {
    if (!detail || !detail.unread) return;
    if (markedReadRef.current === detail.id) return;
    if (typeof (api as { markIssueRead?: unknown }).markIssueRead !== "function") return;
    markedReadRef.current = detail.id;
    markRead.mutate(detail.id);
  }, [api, detail, markRead]);

  const issueQuery = issueQueryOptions(api, wsId, issueRef);
  const refetch = () => cache.fetchQuery({ ...issueQuery, staleTime: 0 });
  const currentIssue = () => cache.getQueryData(issueQuery.queryKey) ?? detail;

  function save(input: UpdateIssueInput | ((current: IssueDetail) => UpdateIssueInput | Promise<UpdateIssueInput>)) {
    if (!detail) return Promise.resolve();
    setFieldError(undefined);
    const saved = queue.current.then(async () => {
      const current = currentIssue();
      if (!current) return;
      return updateIssue.mutateAsync({
        id: detail.id,
        input: typeof input === "function" ? await input(current) : input,
      });
    });
    queue.current = saved.catch(() => undefined);
    void saved.then(() => invalidateIssueActivities(cache, wsId, detail.id), cause => setFieldError(errorMessage(cause)));
    return saved;
  }

  function discard(current: { title: string; description: string; revision: number }) {
    if (!detail) return;
    adoptIssueText(cache, wsId, [issueRef, detail.id, detail.identifier], current);
  }

  function stepBy(delta: -1 | 1) {
    if (!onSelectIssue || currentIndex < 0) return;
    const targetId = issueIds[currentIndex + delta];
    if (targetId) onSelectIssue(targetId);
  }

  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.defaultPrevented || event.nativeEvent.isComposing) return;
    if (event.target instanceof Element && event.target.closest("dialog")) return;
    if (event.key === "Escape") {
      if (event.target instanceof HTMLElement && shouldIgnorePageShortcut(event.nativeEvent)) {
        event.preventDefault();
        event.stopPropagation();
        event.target.blur();
        panelRef.current?.focus();
        return;
      }
      event.preventDefault();
      event.stopPropagation();
      onClose();
      return;
    }
    if (shouldIgnorePageShortcut(event.nativeEvent)) return;
    const lower = event.key.toLowerCase();
    if (event.key === "ArrowDown" || lower === "j") {
      if (hasNext) {
        event.preventDefault();
        event.stopPropagation();
        stepBy(1);
      }
    } else if (event.key === "ArrowUp" || lower === "k") {
      if (hasPrev) {
        event.preventDefault();
        event.stopPropagation();
        stepBy(-1);
      }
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
    void save(kind === "start" ? { startDate: next } : { dueDate: next });
  }

  async function changeProject(projectId: string, delivery?: ReviewDeliveryInput) {
    if (!detail) return;
    await projectField.run(async () => {
      try {
        await save({ projectId: projectId || null, ...delivery });
        setDeliveryProjectId(undefined);
      } catch (cause) {
        if (projectId && !delivery && cause instanceof ApiError && cause.field === "review_delivery") {
          setDeliveryProjectId(projectId);
          return;
        }
        throw cause;
      }
    });
  }

  function handleDeleted() {
    if (detail) drafts.clear(detail.id);
    if (onSelectIssue && currentIndex >= 0) {
      const next = issueIds[currentIndex + 1] ?? issueIds[currentIndex - 1];
      if (next) {
        onSelectIssue(next);
        return;
      }
    }
    onClose();
  }

  const workspaceLabels = labelsQuery.data?.labels ?? [];
  const detailLabels = detail?.labels ?? [];
  const orphanedLabels = detailLabels.filter(label => !workspaceLabels.some(item => item.id === label.id));
  const availableLabels = [...workspaceLabels, ...orphanedLabels];
  const selectedLabelIds = detailLabels.map(label => label.id);
  const parentStatusColor = parentIssue.data
    ? statuses.find(item => item.key === parentIssue.data.statusKey)?.color
    : undefined;
  const dateSummary = detail && (detail.startDate || detail.dueDate)
    ? [detail.startDate ? formatCalendarDate(detail.startDate) : "…", detail.dueDate ? formatCalendarDate(detail.dueDate) : "…"].join(" → ")
    : t("issueDates");

  return (
    <CommentAnnotationTrayProvider value={annotationTray}>
      <aside
        ref={panelRef}
        role="complementary"
        aria-label={t("issuePeekDrawerLabel")}
        data-issue-peek-drawer={issueRef}
        tabIndex={-1}
        onKeyDown={onKeyDown}
        className="fixed inset-y-0 end-0 z-40 flex w-[min(42rem,100vw)] flex-col overflow-hidden border-s border-divider bg-surface text-ink shadow-(--shadow-popover) outline-none transition-transform duration-(--duration-sheet) ease-(--ease-sheet) starting:translate-x-full rtl:starting:-translate-x-full motion-reduce:transition-none"
      >
        <header className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-divider bg-surface-subtle/40 px-4 py-2.5">
          <div className="flex min-w-0 items-center gap-1.5">
            {issueIds.length > 1 && onSelectIssue && (
              <div className="inline-flex items-center gap-0.5">
                <IconButton size="sm" aria-label={t("issuePeekPrev")} title={t("issuePeekPrev")} disabled={!hasPrev} onClick={() => stepBy(-1)}>
                  <ChevronUpIcon />
                </IconButton>
                <IconButton size="sm" aria-label={t("issuePeekNext")} title={t("issuePeekNext")} disabled={!hasNext} onClick={() => stepBy(1)}>
                  <ChevronDownIcon />
                </IconButton>
                {currentIndex >= 0 && (
                  <span className="px-1 text-dense tabular-nums text-muted">
                    {currentIndex + 1} / {issueIds.length}
                  </span>
                )}
              </div>
            )}
            <span className="rounded-control bg-surface px-2 py-0.5 font-mono text-caption font-semibold tabular-nums text-muted ring-1 ring-inset ring-divider">
              {detail?.identifier ?? issueRef}
            </span>
          </div>

          <div className="flex flex-wrap items-center gap-1">
            {copiedNotice && (
              <span role="status" className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-muted">
                {copiedNotice}
              </span>
            )}
            {detail && (
              <Suspense fallback={null}><IssueRunHeader issue={detail} agents={agents} /></Suspense>
            )}
            {detail && (
              <IssueActionsMenu
                issue={detail}
                onRename={() => setRenameSeq(seq => seq + 1)}
                onCreateSubtask={() => setCreateChildSeq(seq => seq + 1)}
                onCopied={setCopiedNotice}
                onPinError={setPinError}
                onDeleted={handleDeleted}
              />
            )}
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
            <IconButton size="sm" aria-label={t("close")} title={t("close")} onClick={onClose}>
              <CloseIcon />
            </IconButton>
          </div>
        </header>

        <div className="grid min-h-0 flex-1 content-start gap-4 overflow-y-auto p-5">
          <LoadFeedback queries={[query]} />
          {Boolean(pinError) && <Callout tone="warning" role="alert">{errorMessage(pinError)}</Callout>}
          {fieldError && <Callout tone="warning" role="alert">{fieldError}</Callout>}

          {detail && (
            <>
              <IssueDuplicateBanner issue={detail} statuses={statuses} />

              <div className="grid gap-1">
                <IssueTitle issue={detail} compact editTrigger={renameSeq} save={save} discard={discard} />
                {parentIssue.data && (
                  <div data-testid="issue-parent-lineage" className="flex flex-wrap items-center gap-1 text-caption text-muted">
                    {onSelectIssue ? (
                      <button
                        type="button"
                        onClick={() => onSelectIssue(parentIssue.data.id)}
                        className="inline-flex min-w-0 max-w-full cursor-pointer items-center gap-1.5 rounded-control px-1.5 py-0.5 text-caption text-muted transition-colors hover:bg-surface-subtle hover:text-ink"
                      >
                        <span className="shrink-0">{t("issueSubtaskOf")}</span>
                        {parentStatusColor && <ColorSwatch color={parentStatusColor} className="size-2! shrink-0 border-0!" />}
                        <span className="shrink-0 font-mono tabular-nums">{parentIssue.data.identifier}</span>
                        <span className="min-w-0 truncate text-ink">{parentIssue.data.title}</span>
                      </button>
                    ) : (
                      <NavigationLink
                        variant="title"
                        href={paths.issue(slug, parentIssue.data.identifier)}
                        onClick={onClose}
                        className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-control px-1.5 py-0.5 text-caption text-muted!"
                      >
                        <span className="shrink-0">{t("issueSubtaskOf")}</span>
                        {parentStatusColor && <ColorSwatch color={parentStatusColor} className="size-2! shrink-0 border-0!" />}
                        <span className="shrink-0 font-mono tabular-nums">{parentIssue.data.identifier}</span>
                        <span className="min-w-0 truncate text-ink">{parentIssue.data.title}</span>
                      </NavigationLink>
                    )}
                  </div>
                )}
                <p className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-caption text-muted">
                  <span>{issueCreationText(detail, members, membersTruncated, agents)}</span>
                  <span>· {t("issueCreatedAt")} <IssueTime value={detail.createdAt} /></span>
                </p>
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                <IssueStatusProperty
                  issue={detail}
                  issueTypes={issueTypes}
                  statuses={statuses}
                  agents={agents}
                  squads={squads}
                  members={members}
                  membersTruncated={membersTruncated}
                  save={save}
                  projectPending={projectField.pending || Boolean(deliveryProjectId)}
                  variant="chip"
                />
                <IssuePropertyChip
                  label={t("issuePriority")}
                  value={detail.priority === "unknown" ? "none" : detail.priority}
                  display={issuePriorityLabel(detail.priority)}
                  loading={priorityField.pending}
                  options={priorities.map(value => ({ id: value, label: issuePriorityLabel(value) }))}
                  onSelect={next => {
                    const valid = priorities.find(item => item === next);
                    if (valid && valid !== detail.priority) {
                      void priorityField.run(() => save({ priority: valid }));
                    }
                  }}
                />
                <IssueAssigneeProperty
                  issue={detail}
                  statuses={statuses}
                  members={members}
                  membersTruncated={membersTruncated}
                  agents={agents}
                  squads={squads}
                  workload={workload}
                  save={save}
                  variant="chip"
                />
                <IssuePropertyChip
                  label={t("projects")}
                  value={detail.projectId ?? ""}
                  display={detail.projectId ? projects.find(p => p.id === detail.projectId)?.name ?? t("issueUnknownProject") : t("issueNoProject")}
                  loading={projectField.pending}
                  disabled={Boolean(deliveryProjectId)}
                  options={[...guest ? [] : [{ id: "", label: t("issueNoProject") }], ...projects.filter(project => !project.archivedAt || project.id === detail.projectId).map(project => ({ id: project.id, label: project.name }))]}
                  onSelect={next => {
                    if (next !== (detail.projectId ?? "")) void changeProject(next);
                  }}
                />
                {availableLabels.length > 0 && (
                  <IssuePropertyChip
                    label={t("labels")}
                    value={selectedLabelIds}
                    display={detailLabels.map(label => label.name).join("、") || t("labels")}
                    decoration={detailLabels[0] && <LabelDot color={detailLabels[0].color} />}
                    loading={labelsField.pending}
                    options={availableLabels.map(label => ({ id: label.id, label: label.name }))}
                    onSelect={labelId => {
                      const next = selectedLabelIds.includes(labelId)
                        ? selectedLabelIds.filter(item => item !== labelId)
                        : [...selectedLabelIds, labelId];
                      void labelsField.run(() => save({ labelIds: next }));
                    }}
                  />
                )}
                <Button
                  variant="secondary"
                  size="sm"
                  aria-expanded={datesOpen}
                  className="min-h-7! px-2! py-0.5! text-caption font-normal"
                  onClick={() => setDatesOpen(prev => !prev)}
                >
                  {dateSummary}
                </Button>
              </div>

              {datesOpen && (
                <div className="grid gap-2.5 rounded-control border border-divider/80 bg-surface-subtle/40 p-2.5 sm:grid-cols-2">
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
              )}

              <DescriptionEditor
                key={`${me.user.id}/${wsId}/${detail.id}`}
                issue={detail}
                members={members ?? []}
                membersReady={Boolean(members)}
                membersTruncated={membersTruncated}
                apiBase={apiBase}
                refetch={refetch}
                save={({ description, revision, removed, uploaded, overwrite }) => save(async cached => {
                  const current = overwrite ? await refetch() : cached;
                  const retained = current.attachments.filter(file => !removed.includes(file.id)).map(file => file.id);
                  return {
                    description,
                    descriptionRevision: overwrite ? current.descriptionRevision : revision,
                    descriptionAttachmentIds: [...new Set([...retained, ...uploaded])],
                  };
                })}
              />

              <IssueReactionsBar issue={detail} />

              <SubIssues
                issue={detail}
                statuses={statuses}
                members={members ?? []}
                membersTruncated={membersTruncated}
                agents={agents}
                projects={projects}
                createTrigger={createChildSeq}
              />

              <Timeline
                issueId={detail.id}
                issueIdentifier={detail.identifier}
                projectId={detail.projectId}
                assignee={detail.assignee}
                waitReason={detail.waitReason}
                apiBase={apiBase}
                statuses={statuses}
                projects={projects}
                members={members ?? []}
                membersReady={Boolean(members)}
                membersTruncated={membersTruncated}
                agents={agents}
                subscription={
                  <IssueSubscriptionToggle
                    issue={detail}
                    members={members}
                    membersReady={Boolean(members)}
                    membersTruncated={membersTruncated}
                  />
                }
              />
            </>
          )}
        </div>

        {detail && deliveryProjectId && (
          <ReviewDeliveryConfirm
            issueId={detail.id}
            explanation={t("reviewProjectTransfer", {
              project: projects.find(p => p.id === deliveryProjectId)?.name ?? t("issueUnknownProject"),
            })}
            pending={projectField.pending}
            error={projectField.error}
            onClose={() => {
              setDeliveryProjectId(undefined);
              projectField.setError(undefined);
            }}
            onConfirm={delivery => { void changeProject(deliveryProjectId, delivery); }}
          />
        )}
      </aside>
    </CommentAnnotationTrayProvider>
  );
}
