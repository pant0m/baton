"use client";

import {
  ApiError, issueQueryOptions, membersQueryOptions,
  paths, projectsQueryOptions, statusesQueryOptions,
  useMarkIssueReadMutation, useUpdateIssueMutation,
  adoptIssueText, invalidateIssueActivities, primeIssueDetail,
  type IssueDetail, type UpdateIssueInput,
} from "@baton/core";
import {
  Badge, Button, Callout, CollapseSidebarIcon, ColorSwatch, CopyButton, Drawer, Textarea,
  ExpandSidebarIcon, IconButton, prefersReducedMotion,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from "react";
import { t, useLanguage } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { useIssueDescriptionDrafts, useOptionalIssueView } from "../shared/issue-view-provider";
import { LoadFeedback } from "../shared/load-feedback";
import { CommentAnnotationTrayProvider, useAnnotationTrayState } from "./comment-annotations";
import { DescriptionEditor } from "./description-editor";
import { IssueAssigneeProperty } from "./issue-assignee-property";
import { IssueActionsMenu, IssueDuplicateBanner } from "./issue-detail-chrome";
import { IssueReactionsBar } from "./reaction-bar";
import { IssueOutlineToggle } from "./issue-outline-toggle";
import { IssuePresenceChip } from "./issue-presence-chip";
import { IssueWaitingBadge } from "./issue-dependencies";
import { IssueQuickActionsMenu } from "./issue-quick-actions-section";
import { useIssueReviewActivity } from "./issue-review-activity";
import { RememberedIssueSection } from "./issue-section";
import { IssueSidebar } from "./issue-sidebar";
import { IssueStatusProperty } from "./issue-status-property";
import { IssueTitle } from "./issue-title";
import { IssueSubscriptionToggle } from "./issue-wakeups-section";
import { SubIssues } from "./sub-issues";
import { Timeline } from "./timeline";
import { useIssueDetailShortcuts, type IssueDetailDialogMode } from "./use-issue-detail-shortcuts";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const IssueRunHeader = lazy(() => import("./issue-run-header"));
const IssueSummonSection = lazy(() => import("./issue-summon-section").then(module => ({ default: module.IssueSummonSection })));
const IssueHandoffSection = lazy(() => import("./issue-handoff-section"));
const IssueDeliverablesSection = lazy(() => import("./issue-deliverables-section").then(module => ({ default: module.IssueDeliverablesSection })));
const IssueDetailQuickDialogs = lazy(() => import("./issue-detail-quick-dialogs").then(module => ({ default: module.IssueDetailQuickDialogs })));

/** Lets another page show the issue inside its own layout. */
export type IssueDetailFrame = {
  /** Takes the breadcrumb's place. */
  header: ReactNode;
  /** Floats over the bottom of the view with the issue's status, assignee and quick actions. */
  bar?: (fields: ReactNode) => ReactNode;
  focusCommentId?: string;
};

function IssueDetailView({ issue, routeRef, apiBase, frame, onDeleting, onDeleted }: {
  issue: IssueDetail; routeRef: string; apiBase: string; frame?: IssueDetailFrame;
  onDeleting: (value: boolean) => void; onDeleted: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const guest = useIsGuest();
  const cache = useQueryClient();
  const rootRef = useRef<HTMLDivElement>(null);
  const view = useOptionalIssueView(id);
  const [localSidebarOpen, setLocalSidebarOpen] = useState(true);
  const sidebarOpen = view ? view.issueDetailSidebarOpen : localSidebarOpen;
  const toggleSidebar = () => {
    if (view) view.toggleIssueDetailSidebar();
    else setLocalSidebarOpen(prev => !prev);
  };
  const [mobileSidebarOpen, setMobileSidebarOpen] = useState(false);
  const [quickDialog, setQuickDialog] = useState<IssueDetailDialogMode | null>(null);
  const [renameSeq, setRenameSeq] = useState(0);
  const [createChildSeq, setCreateChildSeq] = useState(0);
  const [copiedNotice, setCopiedNotice] = useState<string>();
  const [pinError, setPinError] = useState<unknown>();
  const [quickActionError, setQuickActionError] = useState<unknown>();

  useEffect(() => {
    if (!copiedNotice) return;
    const timer = window.setTimeout(() => setCopiedNotice(undefined), 2000);
    return () => window.clearTimeout(timer);
  }, [copiedNotice]);

  useIssueDetailShortcuts({
    // Quick actions start agent work, which a guest never does.
    onOpenDialog: mode => { if (!guest || mode !== "quick-actions") setQuickDialog(mode); },
    onFocusComposer: () => {
      const box = rootRef.current?.querySelector<HTMLTextAreaElement>('[data-main-composer="true"] textarea');
      if (!box) return;
      box.scrollIntoView?.({ behavior: prefersReducedMotion() ? "auto" : "smooth", block: "center" });
      box.focus();
    },
    onToggleSidebar: toggleSidebar,
  });

  const annotationTray = useAnnotationTrayState();
  const statuses = useQuery(statusesQueryOptions(api, id));
  const members = useQuery(membersQueryOptions(api, id));
  const agentQuery = useWorkspaceAgents();
  const agents = agentQuery.data?.agents;
  const projects = useQuery(projectsQueryOptions(api, id));
  const parentIssue = useQuery({ ...issueQueryOptions(api, id, issue.parentId ?? ""), enabled: !!issue.parentId });
  const chipsShown = !sidebarOpen || Boolean(frame?.bar);
  const squadsQuery = useWorkspaceSquads(chipsShown);
  const workload = useAgentWorkload(chipsShown);
  const issueTypesQuery = useWorkspaceIssueTypes(chipsShown);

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

  const fieldChips = <>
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
    {!guest && <IssueQuickActionsMenu
      issue={issue}
      issueTypes={issueTypesQuery.data?.issueTypes}
      statuses={references.statuses}
      agents={agents}
      squads={squadsQuery.data?.squads}
      onDone={message => {
        setQuickActionError(undefined);
        setCopiedNotice(message);
      }}
      onError={setQuickActionError}
    />}
  </>;

  const sidebarLookupFeedback = (
    <LoadFeedback queries={[statuses, members, projects, ...(agentQuery.isError ? [agentQuery] : [])]} />
  );

  return (
    <CommentAnnotationTrayProvider value={annotationTray}>
      <div ref={rootRef} className="@container mx-auto grid max-w-7xl gap-5">
        <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-divider/70 pb-3">
          {frame ? <div className="flex min-w-0 flex-wrap items-center gap-2 text-control">{frame.header}</div> : (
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
          )}

          <div className="flex flex-wrap items-center justify-end gap-1.5">
            {copiedNotice && (
              <span role="status" aria-live="polite" className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-muted">
                {copiedNotice}
              </span>
            )}
            <IssuePresenceChip issueId={issue.id} />
            <Suspense fallback={null}><IssueRunHeader issue={issue} agents={agents} /></Suspense>
            <IssueOutlineToggle
              issue={issue}
              members={references.members}
              membersReady={!!members.data}
              membersTruncated={references.membersTruncated}
              agents={agents}
            />
            {!sidebarOpen && !frame?.bar && (
              <div className="hidden @4xl:flex items-center gap-1.5 transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">
                <IssueWaitingBadge issue={issue} align="end" />
                {fieldChips}
              </div>
            )}
            <Button
              variant="secondary"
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
        {quickActionError !== undefined && (!sidebarOpen || frame?.bar) && (
          <Callout tone="warning" role="alert">{errorMessage(quickActionError)}</Callout>
        )}

        <div className={`grid gap-7 ${sidebarOpen ? "@4xl:grid-cols-[minmax(0,1fr)_18.5rem]" : "mx-auto w-full max-w-4xl"}`}>
          <div className="grid min-w-0 content-start gap-6">
            <div className="grid min-w-0 content-start gap-5 rounded-panel border border-divider/80 bg-surface p-5 sm:p-6">
              <IssueDuplicateBanner issue={issue} statuses={references.statuses} />
              <div className="grid gap-1.5">
                <IssueTitle issue={issue} save={save} discard={discard} editTrigger={renameSeq} />
                {issue.selfCompleted && (
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone="neutral">{t("issueSelfCompletedBadge")}</Badge>
                  </div>
                )}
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
                    descriptionRevision: overwrite ? current.descriptionRevision : revision,
                    descriptionAttachmentIds: [...new Set([...retained, ...uploaded])],
                  };
                })}
              />
              <IssueReactionsBar issue={issue} />
              <SubIssues issue={issue} createTrigger={createChildSeq} {...references} />
            </div>
            <Timeline
              issueId={issue.id}
              focusCommentId={frame?.focusCommentId}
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
              {!guest && <RememberedIssueSection name="summon" label={t("summonSectionHeading")}>
                <IssueSummonSection issue={issue} members={references.members} membersTruncated={references.membersTruncated} agents={agents} />
              </RememberedIssueSection>}
              {!guest && <RememberedIssueSection name="handoff" label={t("handoffSwimlaneHeading")}>
                <IssueHandoffSection issue={issue} {...references} />
              </RememberedIssueSection>}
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
              className="hidden @4xl:grid transition-[opacity,transform,translate] duration-(--duration-sheet) ease-(--ease-sheet) starting:translate-x-2 starting:opacity-0 motion-reduce:transition-none"
            />
          )}
        </div>

        {frame?.bar?.(fieldChips)}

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

        {quickDialog && (
          <Suspense fallback={null}>
            <IssueDetailQuickDialogs
              key={`${quickDialog}:${issue.id}`}
              mode={quickDialog}
              issue={issue}
              statuses={references.statuses}
              members={references.members}
              membersTruncated={references.membersTruncated}
              agents={agents}
              projects={references.projects}
              save={save}
              onClose={() => setQuickDialog(null)}
            />
          </Suspense>
        )}
      </div>
    </CommentAnnotationTrayProvider>
  );
}

function useMarkIssueViewed(details: IssueDetail | undefined, skip: boolean) {
  const api = useApi();
  const { id } = useWorkspace();
  const markRead = useMarkIssueReadMutation(api, id);
  const markedReadRef = useRef<string | null>(null);
  useEffect(() => {
    if (!details || skip || !details.unread) return;
    if (markedReadRef.current === details.id) return;
    if (typeof (api as { markIssueRead?: unknown }).markIssueRead !== "function") return;
    markedReadRef.current = details.id;
    markRead.mutate(details.id);
  }, [api, skip, details, markRead]);
}

/** The issue detail inside another page, such as the inbox. */
export function EmbeddedIssueDetail({ issueRef, apiBase = "", frame, onDeleted }: {
  issueRef: string; apiBase?: string; frame: IssueDetailFrame; onDeleted: () => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const { me } = useAuth();
  const [deleting, setDeleting] = useState(false);
  const query = useQuery({ ...issueQueryOptions(api, id, issueRef), enabled: !deleting });
  useMarkIssueViewed(query.data, deleting);
  if (!query.data) return <LoadFeedback queries={[query]} />;
  return <IssueDetailView key={`${me.user.id}/${id}/${query.data.id}`} issue={query.data} routeRef={issueRef} apiBase={apiBase}
    frame={frame} onDeleting={setDeleting} onDeleted={onDeleted} />;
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
  const drafts = useIssueDescriptionDrafts();
  const unavailable = query.error instanceof ApiError && [401, 403, 404].includes(query.error.status);
  const recovery = unavailable && !deleting ? drafts.find(issue) : undefined;
  const { me } = useAuth();
  const notFound = query.error instanceof ApiError && query.error.status === 404;
  useMarkIssueViewed(details, deleting);

  useEffect(() => {
    if (!details || unavailable || deleting || details.identifier === issue) return;
    primeIssueDetail(cache, id, details.identifier, details);
    replace(paths.issue(slug, details.identifier));
  }, [cache, deleting, details, id, issue, replace, slug, unavailable]);

  if (deleting && removal.state === "done") return null;
  if (recovery) return <div className="grid justify-items-start gap-3">
    <h1 className="text-title font-semibold tracking-tight">{t("issueUnavailable")}</h1>
    <Textarea aria-label={t("issueDescriptionDraft")} readOnly value={recovery.markdown} />
    <CopyButton value={recovery.markdown} copyLabel={t("copyLocalDraft")} copiedLabel={t("copied")} failedLabel={t("copyError")} />
    <NavigationLink href={paths.issues(slug)}>{t("issueBackToList")}</NavigationLink>
  </div>;
  if (notFound && !deleting) return <div className="grid justify-items-start gap-3">
    <h1 className="text-title font-semibold tracking-tight">{t("issueNotFound")}</h1>
    <NavigationLink href={paths.issues(slug)}>{t("issueBackToList")}</NavigationLink>
  </div>;
  if (!details || (unavailable && !deleting)) return <LoadFeedback queries={[query]} back={{ href: paths.issues(slug), label: t("issueBackToList") }} />;
  return <IssueDetailView key={`${me.user.id}/${id}/${details.id}`} issue={details} routeRef={issue} apiBase={apiBase}
    onDeleting={pending => setRemoval(pending ? { issue, state: "pending" } : undefined)} onDeleted={() => {
      drafts.clear(details.id);
      setRemoval({ issue, state: "done" });
      push(paths.issues(slug));
    }} />;
}
