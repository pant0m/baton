"use client";

import {
  ApiError, issueQueryOptions, membersQueryOptions,
  paths, pinsQueryOptions, projectsQueryOptions, statusesQueryOptions,
  useCreatePinMutation, useDeleteIssueMutation, useDeletePinMutation, useMarkIssueDuplicateMutation,
  useMarkIssueReadMutation, useUpdateIssueMutation,
  adoptIssueText, invalidateIssueActivities, primeIssueDetail,
  type IssueDetail, type Status, type UpdateIssueInput,
} from "@baton/core";
import {
  Badge, Button, Callout, CollapseSidebarIcon, ColorSwatch, ConfirmDialog, Drawer,
  ExpandSidebarIcon, IconButton, Menu, MoreHorizontalIcon, useCopy, type MenuItem,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { useOptionalIssueView } from "../shared/issue-view-provider";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { CommentAnnotationTrayProvider, useAnnotationTrayState } from "./comment-annotations";
import { DescriptionEditor } from "./description-editor";
import { IssueAssigneeProperty } from "./issue-assignee-property";
import { IssueOutlineToggle } from "./issue-outline-toggle";
import { useIssueReviewActivity } from "./issue-review-activity";
import { RememberedIssueSection } from "./issue-section";
import { IssueSidebar } from "./issue-sidebar";
import { IssueStatusProperty } from "./issue-status-property";
import { IssueTitle } from "./issue-title";
import { IssueSubscriptionToggle } from "./issue-wakeups-section";
import { SubIssues } from "./sub-issues";
import { Timeline } from "./timeline";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const IssueRunHeader = lazy(() => import("./issue-run-header"));
const IssueSummonSection = lazy(() => import("./issue-summon-section").then(module => ({ default: module.IssueSummonSection })));
const IssueHandoffSection = lazy(() => import("./issue-handoff-section"));
const IssueDeliverablesSection = lazy(() => import("./issue-deliverables-section").then(module => ({ default: module.IssueDeliverablesSection })));

function IssueDuplicateBanner({ issue, statuses }: { issue: IssueDetail; statuses: readonly Status[] }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const canonicalRef = issue.duplicateOfId ?? "";
  const canonicalQuery = useQuery({
    ...issueQueryOptions(api, id, canonicalRef),
    enabled: Boolean(canonicalRef),
  });
  const markDuplicate = useMarkIssueDuplicateMutation(api, id);
  const canonical = canonicalQuery.data?.identifier ?? issue.duplicateOfIdentifier ?? issue.duplicateOfId;
  if (!issue.duplicateOfId || !canonical) return null;
  const canonicalStatus = canonicalQuery.data
    ? statuses.find(item => item.key === canonicalQuery.data.statusKey) ?? canonicalQuery.data.statusKey
    : undefined;

  return (
    <div
      data-testid="issue-duplicate-banner"
      className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-warning-ink/25 bg-warning-surface/70 px-3 py-2 text-caption"
    >
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <IssueHoverCard identifier={canonical} slug={slug} statuses={statuses}>
          <NavigationLink
            variant="title"
            href={paths.issue(slug, canonical)}
            className="inline-flex min-w-0 flex-wrap items-baseline gap-1.5 font-medium text-warning-ink!"
          >
            <span>{t("issueDuplicateBanner", { identifier: canonical })}</span>
            {canonicalQuery.data?.title && (
              <span className="truncate font-normal text-ink/85">{canonicalQuery.data.title}</span>
            )}
          </NavigationLink>
        </IssueHoverCard>
        {canonicalStatus && <Badge tone="neutral">{statusLabel(canonicalStatus)}</Badge>}
      </div>
      <Button
        variant="ghost"
        size="sm"
        className="min-h-7 px-2 text-caption"
        loading={markDuplicate.isPending}
        onClick={() => { void markDuplicate.mutateAsync({ id: issue.id, duplicateOf: null }).catch(() => undefined); }}
      >
        {t("issueDuplicateClear")}
      </Button>
      {markDuplicate.isError && (
        <p role="alert" className="w-full text-caption text-error">{errorMessage(markDuplicate.error)}</p>
      )}
    </div>
  );
}

function IssueActionsMenu({
  issue,
  onRename,
  onCreateSubtask,
  onCopied,
  onPinError,
  onDeleting,
  onDeleted,
}: {
  issue: IssueDetail;
  onRename: () => void;
  onCreateSubtask: () => void;
  onCopied: (message: string) => void;
  onPinError: (error: unknown) => void;
  onDeleting: (value: boolean) => void;
  onDeleted: () => void;
}) {
  const api = useApi();
  const { id, slug, role } = useWorkspace();
  const { me } = useAuth();
  const pins = useQuery(pinsQueryOptions(api, id));
  const createPin = useCreatePinMutation(api, id);
  const deletePin = useDeletePinMutation(api, id);
  const remove = useDeleteIssueMutation(api, id);
  const [confirm, setConfirm] = useState(false);
  const { copy: writeClipboard } = useCopy();
  const pinned = pins.data?.pins.some(pin => pin.itemType === "issue" && pin.itemId === issue.id);
  const canDelete = role === "owner" || role === "admin" ||
    (issue.creator.type === "member" && issue.creator.id === me.user.id);

  function copy(value: string, label: string) {
    void writeClipboard(value).then(ok => {
      if (ok) onCopied(label);
    });
  }

  function fullIssueUrl() {
    const href = paths.issue(slug, issue.identifier);
    return typeof window === "undefined" ? href : `${window.location.origin}${href}`;
  }

  const items: MenuItem[] = [
    { id: "rename", label: t("issueActionRename"), onSelect: () => onRename() },
    { id: "subtask", label: t("issueActionCreateSubtask"), onSelect: () => onCreateSubtask() },
    {
      id: "new-tab",
      label: t("issueActionOpenInNewTab"),
      onSelect: () => {
        if (typeof window !== "undefined") {
          window.open(paths.issue(slug, issue.identifier), "_blank", "noopener,noreferrer");
        }
      },
    },
    {
      id: "pin",
      label: t(pinned ? "issueActionUnpinFromSidebar" : "issueActionPinToSidebar"),
      separatorBefore: true,
      disabled: !pins.data || createPin.isPending || deletePin.isPending,
      onSelect: () => {
        onPinError(undefined);
        createPin.reset();
        deletePin.reset();
        const mutation = pinned ? deletePin : createPin;
        void mutation.mutateAsync({ itemType: "issue", itemId: issue.id }).catch(cause => onPinError(cause));
      },
    },
    {
      id: "copy-link",
      label: t("issueActionCopyLink"),
      onSelect: () => copy(fullIssueUrl(), t("issueCardLinkCopied", { identifier: issue.identifier })),
    },
    {
      id: "copy-title-link",
      label: t("issueActionCopyTitleLink"),
      onSelect: () => copy(`${issue.identifier} ${issue.title}\n${fullIssueUrl()}`, t("issueCardTitleLinkCopied", { identifier: issue.identifier })),
    },
    {
      id: "copy-id",
      label: t("issueActionCopyId"),
      onSelect: () => copy(issue.identifier, t("issueIdCopied", { identifier: issue.identifier })),
    },
    ...(canDelete ? [{
      id: "delete",
      label: t("issueDelete"),
      separatorBefore: true,
      danger: true,
      onSelect: () => {
        remove.reset();
        setConfirm(true);
      },
    }] : []),
  ];

  return (
    <>
      <Menu
        label={t("issueMoreActions")}
        align="end"
        items={items}
        triggerClassName="min-h-8 px-2"
        icon={<MoreHorizontalIcon />}
      />
      {canDelete && confirm && (
        <ConfirmDialog
          title={t("issueConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error) : undefined}
          onClose={() => setConfirm(false)}
          onConfirm={() => {
            onDeleting(true);
            void remove.mutateAsync(issue.id).then(onDeleted, () => onDeleting(false));
          }}
        >
          <p className="text-muted">{t("issueDeleteWarning")}</p>
        </ConfirmDialog>
      )}
    </>
  );
}

function IssueDetailView({ issue, routeRef, apiBase, onDeleting, onDeleted }: {
  issue: IssueDetail; routeRef: string; apiBase: string;
  onDeleting: (value: boolean) => void; onDeleted: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const cache = useQueryClient();
  const view = useOptionalIssueView(id);
  const [localSidebarOpen, setLocalSidebarOpen] = useState(true);
  const sidebarOpen = view ? view.issueDetailSidebarOpen : localSidebarOpen;
  const toggleSidebar = () => {
    if (view) view.toggleIssueDetailSidebar();
    else setLocalSidebarOpen(prev => !prev);
  };
  const [mobileSidebarOpen, setMobileSidebarOpen] = useState(false);
  const [renameSeq, setRenameSeq] = useState(0);
  const [createChildSeq, setCreateChildSeq] = useState(0);
  const [copiedNotice, setCopiedNotice] = useState<string>();
  const [pinError, setPinError] = useState<unknown>();

  useEffect(() => {
    if (!copiedNotice) return;
    const timer = window.setTimeout(() => setCopiedNotice(undefined), 2000);
    return () => window.clearTimeout(timer);
  }, [copiedNotice]);

  const annotationTray = useAnnotationTrayState();
  const statuses = useQuery(statusesQueryOptions(api, id));
  const members = useQuery(membersQueryOptions(api, id));
  const agentQuery = useWorkspaceAgents();
  const agents = agentQuery.data?.agents;
  const projects = useQuery(projectsQueryOptions(api, id));
  const parentIssue = useQuery({ ...issueQueryOptions(api, id, issue.parentId ?? ""), enabled: !!issue.parentId });
  const squadsQuery = useWorkspaceSquads(!sidebarOpen);
  const workload = useAgentWorkload(!sidebarOpen);
  const issueTypesQuery = useWorkspaceIssueTypes(!sidebarOpen);

  const references = {
    statuses: statuses.data?.statuses ?? [],
    members: members.data?.members ?? [],
    membersTruncated: members.data?.truncated,
    agents,
    projects: projects.data?.projects ?? [],
  };
  const projectRecord = !parentIssue.data && issue.projectId
    ? references.projects.find(project => project.id === issue.projectId)
    : undefined;
  const parentStatusColor = parentIssue.data
    ? references.statuses.find(item => item.key === parentIssue.data.statusKey)?.color
    : undefined;

  const review = useIssueReviewActivity(issue, references, apiBase);
  const update = useUpdateIssueMutation(api, id);
  const queue = useRef<Promise<unknown>>(Promise.resolve());

  const issueQuery = issueQueryOptions(api, id, routeRef);
  const refetch = () => cache.fetchQuery({ ...issueQuery, staleTime: 0 });
  const currentIssue = () => cache.getQueryData(issueQuery.queryKey) ?? issue;

  function save(input: UpdateIssueInput | ((current: IssueDetail) => UpdateIssueInput | Promise<UpdateIssueInput>)) {
    // The API returns a full issue snapshot for each patch. Apply responses in the same order as writes.
    const saved = queue.current.then(async () => update.mutateAsync({ id: issue.id, input: typeof input === "function" ? await input(currentIssue()) : input }));
    queue.current = saved.catch(() => undefined);
    void saved.then(() => invalidateIssueActivities(cache, id, issue.id), () => undefined);
    return saved;
  }

  function discard(current: { title: string; description: string; revision: number }) {
    adoptIssueText(cache, id, [routeRef, issue.id, issue.identifier], current);
  }

  const sidebarLookupFeedback = (
    <LoadFeedback queries={[statuses, members, projects, ...(agentQuery.isError ? [agentQuery] : [])]} />
  );

  return (
    <CommentAnnotationTrayProvider value={annotationTray}>
      <div className="@container mx-auto grid max-w-7xl gap-5">
        <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-divider/70 pb-3">
          <div className="flex min-w-0 flex-wrap items-center gap-2 text-control">
            <NavigationLink variant="title" href={paths.issues(slug)} className="text-muted! hover:text-ink!">{t("issues")}</NavigationLink>
            {parentIssue.data ? (
              <>
                <span aria-hidden="true" className="text-border-strong">/</span>
                <NavigationLink
                  variant="title"
                  href={paths.issue(slug, parentIssue.data.identifier)}
                  title={parentIssue.data.title}
                  className="rounded-control bg-surface px-2 py-0.5 font-mono text-caption font-medium tabular-nums text-muted! ring-1 ring-inset ring-divider hover:text-ink!"
                >
                  {parentIssue.data.identifier}
                </NavigationLink>
              </>
            ) : projectRecord ? (
              <>
                <span aria-hidden="true" className="text-border-strong">/</span>
                <NavigationLink
                  variant="title"
                  href={paths.project(slug, projectRecord.id)}
                  className="max-w-44 truncate text-muted! hover:text-ink!"
                >
                  {projectRecord.name}
                </NavigationLink>
              </>
            ) : null}
            <span aria-hidden="true" className="text-border-strong">/</span>
            <span className="rounded-control bg-surface px-2 py-0.5 font-mono text-caption font-medium tabular-nums text-muted ring-1 ring-inset ring-divider">
              {issue.identifier}
            </span>
          </div>

          <div className="flex flex-wrap items-center justify-end gap-1.5">
            {copiedNotice && (
              <span role="status" aria-live="polite" className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-muted">
                {copiedNotice}
              </span>
            )}
            <Suspense fallback={null}><IssueRunHeader issue={issue} agents={agents} /></Suspense>
            <IssueOutlineToggle
              issue={issue}
              members={references.members}
              membersReady={!!members.data}
              membersTruncated={references.membersTruncated}
              agents={agents}
            />
            {!sidebarOpen && (
              <div className="hidden @4xl:flex items-center gap-1.5">
                <IssueStatusProperty
                  issue={issue}
                  issueTypes={issueTypesQuery.data?.issueTypes}
                  statuses={references.statuses}
                  agents={agents}
                  squads={squadsQuery.data?.squads}
                  members={members.data ? references.members : undefined}
                  membersTruncated={references.membersTruncated}
                  save={save}
                  projectPending={false}
                  variant="chip"
                  align="end"
                />
                <IssueAssigneeProperty
                  issue={issue}
                  statuses={references.statuses}
                  members={members.data ? references.members : undefined}
                  membersTruncated={references.membersTruncated}
                  agents={agents}
                  squads={squadsQuery.data?.squads}
                  workload={workload}
                  save={save}
                  variant="chip"
                  align="end"
                />
              </div>
            )}
            <Button
              variant="ghost"
              size="sm"
              className="@4xl:hidden"
              onClick={() => setMobileSidebarOpen(true)}
            >
              {t("issueFields")}
            </Button>
            <IssueActionsMenu
              issue={issue}
              onRename={() => setRenameSeq(seq => seq + 1)}
              onCreateSubtask={() => setCreateChildSeq(seq => seq + 1)}
              onCopied={setCopiedNotice}
              onPinError={setPinError}
              onDeleting={onDeleting}
              onDeleted={onDeleted}
            />
            <IconButton
              size="sm"
              aria-label={t(sidebarOpen ? "issueHideSidebar" : "issueShowSidebar")}
              title={t("issueToggleSidebar")}
              aria-pressed={sidebarOpen}
              className="hidden @4xl:inline-flex"
              onClick={toggleSidebar}
            >
              <span className="-scale-x-100 inline-flex">
                {sidebarOpen ? <CollapseSidebarIcon /> : <ExpandSidebarIcon />}
              </span>
            </IconButton>
          </div>
        </header>

        {Boolean(pinError) && (
          <Callout tone="warning" role="alert">{errorMessage(pinError)}</Callout>
        )}

        <div className={`grid gap-7 ${sidebarOpen ? "@4xl:grid-cols-[minmax(0,1fr)_18.5rem]" : "mx-auto w-full max-w-4xl"}`}>
          <div className="grid min-w-0 content-start gap-6">
            <div className="grid min-w-0 content-start gap-5 rounded-panel border border-divider/80 bg-surface p-5 sm:p-6">
              <IssueDuplicateBanner issue={issue} statuses={references.statuses} />
              <div className="grid gap-1.5">
                <IssueTitle issue={issue} save={save} discard={discard} editTrigger={renameSeq} />
                {parentIssue.data && (
                  <div data-testid="issue-parent-lineage" className="flex flex-wrap items-center gap-1.5 text-caption text-muted">
                    <NavigationLink
                      variant="title"
                      href={paths.issue(slug, parentIssue.data.identifier)}
                      className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-control px-1.5 py-0.5 text-caption text-muted! transition-colors hover:bg-surface-subtle hover:text-ink!"
                    >
                      <span className="shrink-0">{t("issueSubtaskOf")}</span>
                      {parentStatusColor && <ColorSwatch color={parentStatusColor} className="size-2! shrink-0 border-0!" />}
                      <span className="shrink-0 font-mono tabular-nums">{parentIssue.data.identifier}</span>
                      <span className="min-w-0 truncate text-ink">{parentIssue.data.title}</span>
                      {parentIssue.data.subIssueCount > 0 && (
                        <span className="shrink-0 rounded-full bg-surface-subtle px-1.5 py-0.5 text-dense leading-none tabular-nums text-muted ring-1 ring-inset ring-divider">
                          {parentIssue.data.subIssueDoneCount}/{parentIssue.data.subIssueCount}
                        </span>
                      )}
                    </NavigationLink>
                  </div>
                )}
              </div>
              <DescriptionEditor
                issue={issue}
                members={references.members}
                membersTruncated={references.membersTruncated}
                membersReady={!!members.data}
                apiBase={apiBase}
                refetch={refetch}
                save={({ description, revision, removed, uploaded, overwrite }) => save(async cached => {
                  const current = overwrite ? await refetch() : cached;
                  const retained = current.attachments.filter(file => !removed.includes(file.id)).map(file => file.id);
                  return {
                    description,
                    revision: overwrite ? current.revision : revision,
                    descriptionAttachmentIds: [...new Set([...retained, ...uploaded])],
                  };
                })}
              />
              <SubIssues issue={issue} createTrigger={createChildSeq} {...references} />
            </div>
            <Timeline
              issueId={issue.id}
              issueIdentifier={issue.identifier}
              projectId={issue.projectId}
              assignee={issue.assignee}
              waitReason={issue.waitReason}
              apiBase={apiBase}
              membersReady={!!members.data}
              review={review}
              subscription={
                <IssueSubscriptionToggle
                  issue={issue}
                  members={references.members}
                  membersReady={!!members.data}
                  membersTruncated={references.membersTruncated}
                />
              }
              {...references}
            />
            <div className="grid divide-y divide-divider border-y border-divider">
              <RememberedIssueSection name="summon" label={t("summonSectionHeading")}>
                <IssueSummonSection issue={issue} members={references.members} membersTruncated={references.membersTruncated} agents={agents} />
              </RememberedIssueSection>
              <RememberedIssueSection name="handoff" label={t("handoffSwimlaneHeading")}>
                <IssueHandoffSection issue={issue} {...references} />
              </RememberedIssueSection>
              <RememberedIssueSection name="deliverables" label={t("deliverablesHeading")}>
                <IssueDeliverablesSection issue={issue} apiBase={apiBase} members={references.members} membersTruncated={references.membersTruncated} agents={agents} />
              </RememberedIssueSection>
            </div>
          </div>

          {sidebarOpen && (
            <IssueSidebar
              issue={issue}
              {...references}
              save={save}
              apiBase={apiBase}
              membersReady={!!members.data}
              projectsReady={!!projects.data}
              lookupFeedback={sidebarLookupFeedback}
              className="hidden @4xl:grid"
            />
          )}
        </div>

        {mobileSidebarOpen && (
          <Drawer
            id="issue-properties-drawer-dialog"
            side="right"
            label={t("issueFields")}
            closeLabel={t("close")}
            onClose={() => setMobileSidebarOpen(false)}
          >
            <IssueSidebar
              id="issue-properties-drawer"
              issue={issue}
              {...references}
              save={save}
              apiBase={apiBase}
              membersReady={!!members.data}
              projectsReady={!!projects.data}
              lookupFeedback={sidebarLookupFeedback}
              className="border-0 bg-transparent p-0"
            />
          </Drawer>
        )}
      </div>
    </CommentAnnotationTrayProvider>
  );
}

export function IssuePage({ issue, apiBase = "" }: { issue: string; apiBase?: string }) {
  useLanguage();
  const api = useApi();
  const { id, slug } = useWorkspace();
  const cache = useQueryClient();
  const { replace, push } = useNavigation();
  const [removal, setRemoval] = useState<{ issue: string; state: "pending" | "done" }>();
  const deleting = removal?.issue === issue;
  const query = useQuery({ ...issueQueryOptions(api, id, issue), enabled: !deleting });
  const details = query.data;
  const notFound = query.error instanceof ApiError && query.error.status === 404;
  const markRead = useMarkIssueReadMutation(api, id);
  const markedReadRef = useRef<string | null>(null);

  useEffect(() => {
    if (!details || deleting || !details.unread) return;
    if (markedReadRef.current === details.id) return;
    if (typeof (api as { markIssueRead?: unknown }).markIssueRead !== "function") return;
    markedReadRef.current = details.id;
    markRead.mutate(details.id);
  }, [api, deleting, details, markRead]);

  useEffect(() => {
    if (!details || deleting || details.identifier === issue) return;
    primeIssueDetail(cache, id, details.identifier, details);
    replace(paths.issue(slug, details.identifier));
  }, [cache, deleting, details, id, issue, replace, slug]);

  if (deleting && removal.state === "done") return null;
  if (notFound && !deleting) return <div className="grid justify-items-start gap-3">
    <h1 className="text-title font-semibold tracking-tight">{t("issueNotFound")}</h1>
    <NavigationLink href={paths.issues(slug)}>{t("issueBackToList")}</NavigationLink>
  </div>;
  if (!details) return <LoadFeedback queries={[query]} />;
  return <IssueDetailView key={details.id} issue={details} routeRef={issue} apiBase={apiBase}
    onDeleting={pending => setRemoval(pending ? { issue, state: "pending" } : undefined)} onDeleted={() => {
      setRemoval({ issue, state: "done" });
      push(paths.issues(slug));
    }} />;
}
