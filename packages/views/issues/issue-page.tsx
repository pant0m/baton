"use client";

import {
  ApiError, issueQueryOptions, membersQueryOptions,
  paths, pinsQueryOptions, projectsQueryOptions, statusesQueryOptions,
  useCreatePinMutation, useDeleteIssueMutation, useDeletePinMutation, useMarkIssueReadMutation, useUpdateIssueMutation,
  adoptIssueText, invalidateIssueActivities, primeIssueDetail,
  type IssueDetail, type UpdateIssueInput,
} from "@baton/core";
import { Button, Callout, ConfirmDialog, buttonClassName } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useWorkspaceAgents } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { t, useLanguage } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import { DescriptionEditor } from "./description-editor";
import { IssueTime, issueCreationText } from "./issue-display";
import { useIssueReviewActivity } from "./issue-review-activity";
import { RememberedIssueSection } from "./issue-section";
import { IssueSidebar } from "./issue-sidebar";
import { IssueTitle } from "./issue-title";
import { IssueSubscriptionToggle } from "./issue-wakeups-section";
import { SubIssues } from "./sub-issues";
import { Timeline } from "./timeline";

const IssueRunHeader = lazy(() => import("./issue-run-header"));
const IssueSummonSection = lazy(() => import("./issue-summon-section").then(module => ({ default: module.IssueSummonSection })));
const IssueHandoffSection = lazy(() => import("./issue-handoff-section"));
const IssueDeliverablesSection = lazy(() => import("./issue-deliverables-section").then(module => ({ default: module.IssueDeliverablesSection })));

function IssueActions({ issue, onDeleting, onDeleted }: {
  issue: IssueDetail; onDeleting: (value: boolean) => void; onDeleted: () => void;
}) {
  const api = useApi();
  const { id, role } = useWorkspace();
  const { me } = useAuth();
  const pins = useQuery(pinsQueryOptions(api, id));
  const createPin = useCreatePinMutation(api, id);
  const deletePin = useDeletePinMutation(api, id);
  const remove = useDeleteIssueMutation(api, id);
  const [confirm, setConfirm] = useState(false);
  const pinned = pins.data?.pins.some(pin => pin.itemType === "issue" && pin.itemId === issue.id);
  const pinError = createPin.error ?? deletePin.error;
  const canDelete = role === "owner" || role === "admin" ||
    (issue.creator.type === "member" && issue.creator.id === me.user.id);
  return <div className="grid justify-items-end gap-2">
    <div className="flex flex-wrap justify-end gap-2">
      <a href="#issue-properties" className={`${buttonClassName({ variant: "ghost", size: "sm" })} @4xl:hidden`}>
        {t("issueFields")}
      </a>
      <Button variant="secondary" size="sm" disabled={!pins.data} loading={createPin.isPending || deletePin.isPending}
        onClick={() => {
          createPin.reset();
          deletePin.reset();
          const mutation = pinned ? deletePin : createPin;
          mutation.mutate({ itemType: "issue", itemId: issue.id });
        }}>{t(pinned ? "issueUnpin" : "issuePin")}</Button>
      {canDelete && <Button variant="ghost" size="sm" className="text-danger-ink! hover:bg-danger-surface!" onClick={() => {
        remove.reset();
        setConfirm(true);
      }}>{t("issueDelete")}</Button>}
    </div>
    <LoadFeedback queries={[pins]} />
    {pinError && <Callout tone="warning" role="alert">
      {errorMessage(pinError)}
    </Callout>}
    {canDelete && confirm && <ConfirmDialog title={t("issueConfirmDelete")} cancelLabel={t("cancel")} pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined} onClose={() => setConfirm(false)} onConfirm={() => {
        onDeleting(true);
        remove.mutate(issue.id, {
          onError: () => onDeleting(false),
          onSuccess: () => {
            onDeleted();
          },
        });
      }}>
      <p className="text-muted">{t("issueDeleteWarning")}</p>
    </ConfirmDialog>}
  </div>;
}

function IssueDetailView({ issue, routeRef, apiBase, onDeleting, onDeleted }: {
  issue: IssueDetail; routeRef: string; apiBase: string;
  onDeleting: (value: boolean) => void; onDeleted: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const cache = useQueryClient();
  const statuses = useQuery(statusesQueryOptions(api, id));
  const members = useQuery(membersQueryOptions(api, id));
  const agentQuery = useWorkspaceAgents();
  const agents = agentQuery.data?.agents;
  const projects = useQuery(projectsQueryOptions(api, id));
  const parentIssue = useQuery({ ...issueQueryOptions(api, id, issue.parentId ?? ""), enabled: !!issue.parentId });
  const references = {
    statuses: statuses.data?.statuses ?? [],
    members: members.data?.members ?? [],
    membersTruncated: members.data?.truncated,
    agents,
    projects: projects.data?.projects ?? [],
  };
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

  return <div className="@container mx-auto grid max-w-7xl gap-6">
    <header className="flex flex-wrap items-center justify-between gap-x-5 gap-y-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-control">
        <NavigationLink variant="title" href={paths.issues(slug)} className="text-muted! hover:text-ink!">{t("issues")}</NavigationLink>
        {parentIssue.data && (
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
        )}
        <span aria-hidden="true" className="text-border-strong">/</span>
        <span className="rounded-control bg-surface px-2 py-0.5 font-mono text-caption font-medium tabular-nums text-muted ring-1 ring-inset ring-divider">{issue.identifier}</span>
        <Suspense fallback={null}><IssueRunHeader issue={issue} agents={agents} /></Suspense>
      </div>
      <IssueActions issue={issue} onDeleting={onDeleting} onDeleted={onDeleted} />
    </header>
    <div className="grid gap-7 @4xl:grid-cols-[minmax(0,1fr)_18.5rem]">
      <div className="grid min-w-0 content-start gap-6">
        <div className="grid min-w-0 content-start gap-6 rounded-panel border border-divider/80 bg-surface p-5 sm:p-6">
          <div className="grid gap-1">
            <IssueTitle issue={issue} save={save} discard={discard} />
            <p className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-caption text-muted wrap-anywhere">
              <span>{issueCreationText(issue, members.data?.members, references.membersTruncated, agents)}</span>
              <span className="inline-flex items-baseline gap-1">
                <span aria-hidden="true">·</span> {t("issueCreatedAt")} <IssueTime value={issue.createdAt} />
              </span>
            </p>
          </div>
          <DescriptionEditor issue={issue} members={references.members} membersTruncated={references.membersTruncated} membersReady={!!members.data} apiBase={apiBase} refetch={refetch}
            save={({ description, revision, removed, uploaded, overwrite }) => save(async cached => {
              const current = overwrite ? await refetch() : cached;
              const retained = current.attachments.filter(file => !removed.includes(file.id)).map(file => file.id);
              return { description, revision: overwrite ? current.revision : revision,
                descriptionAttachmentIds: [...new Set([...retained, ...uploaded])] };
            })} />
          <SubIssues issue={issue} {...references} />
        </div>
        <Timeline issueId={issue.id} assignee={issue.assignee} waitReason={issue.waitReason} apiBase={apiBase} membersReady={!!members.data}
          review={review} subscription={<IssueSubscriptionToggle issue={issue} />} {...references} />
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
      <IssueSidebar issue={issue} {...references} save={save} apiBase={apiBase}
        membersReady={!!members.data} projectsReady={!!projects.data}
        lookupFeedback={<LoadFeedback queries={[statuses, members, projects, ...(agentQuery.isError ? [agentQuery] : [])]} />} />
    </div>
  </div>;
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
