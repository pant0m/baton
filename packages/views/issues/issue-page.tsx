"use client";

import {
  ApiError, issueQueryOptions, issueRunsQueryOptions, membersQueryOptions, paths, pinsQueryOptions, projectsQueryOptions, statusesQueryOptions,
  useCreatePinMutation, useDeleteIssueMutation, useDeletePinMutation, useUpdateIssueMutation, workKeys,
  type IssueDetail, type Run, type RunList, type UpdateIssueInput,
} from "@baton/core";
import { Button, Callout, ConfirmDialog } from "@baton/ui";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useWorkspaceAgents } from "../agents/actor-options";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useAuth } from "../layout/auth-guard";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { RunListSection } from "../runs/run-list-section";
import { LoadFeedback } from "../settings/settings-controls";
import { DescriptionEditor } from "./description-editor";
import { actorLabel } from "./issue-display";
import { IssueSidebar } from "./issue-sidebar";
import { IssueTitle } from "./issue-title";
import { SubIssues } from "./sub-issues";
import { Timeline } from "./timeline";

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
      <Button variant="ghost" disabled={!pins.data} loading={createPin.isPending || deletePin.isPending}
        onClick={() => {
          createPin.reset();
          deletePin.reset();
          const mutation = pinned ? deletePin : createPin;
          mutation.mutate({ itemType: "issue", itemId: issue.id });
        }}>{t(pinned ? "issueUnpin" : "issuePin")}</Button>
      {canDelete && <Button variant="ghost" onClick={() => {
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

function useIssueRunHistory(issueId: string) {
  const api = useApi();
  const { id } = useWorkspace();
  const first = useQuery(issueRunsQueryOptions(api, id, issueId));
  const [cursors, setCursors] = useState<string[]>([]);
  const pages = useQueries({ queries: cursors.map(cursor => issueRunsQueryOptions(api, id, issueId, { cursor })) });
  const rows = new Map<string, Run>(first.data?.runs.map(run => [run.id, run]));
  let nextCursor = first.data?.nextCursor;
  let loaded = 0;
  for (const [index, page] of pages.entries()) {
    if (cursors[index] !== nextCursor || !page.data) break;
    for (const run of page.data.runs) {
      if (!rows.has(run.id)) rows.set(run.id, run);
    }
    nextCursor = page.data.nextCursor;
    loaded++;
  }
  // If a refresh changes the cursor, continue from the new chain.
  const next = nextCursor && cursors[loaded] === nextCursor ? pages[loaded] : undefined;
  const runs: RunList | undefined = first.data && { runs: [...rows.values()], nextCursor };
  return {
    runs, first, next,
    loadMore: nextCursor && !next ? () => setCursors([...cursors.slice(0, loaded), nextCursor]) : undefined,
  };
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
  const history = useIssueRunHistory(issue.id);
  const references = {
    statuses: statuses.data?.statuses ?? [],
    members: members.data?.members ?? [],
    membersTruncated: members.data?.truncated,
    agents,
    projects: projects.data?.projects ?? [],
  };
  const update = useUpdateIssueMutation(api, id);
  const queue = useRef<Promise<unknown>>(Promise.resolve());

  const issueQuery = issueQueryOptions(api, id, routeRef);
  const refetch = () => cache.fetchQuery({ ...issueQuery, staleTime: 0 });

  const currentIssue = () => cache.getQueryData(issueQuery.queryKey) ?? issue;

  function save(input: UpdateIssueInput | ((current: IssueDetail) => UpdateIssueInput | Promise<UpdateIssueInput>)) {
    // The API returns a full issue snapshot for each patch. Apply responses in the same order as writes.
    const saved = queue.current.then(async () => update.mutateAsync({ id: issue.id, input: typeof input === "function" ? await input(currentIssue()) : input }));
    queue.current = saved.catch(() => undefined);
    void saved.then(() => cache.invalidateQueries({ queryKey: workKeys.activities(id, issue.id), exact: true }), () => undefined);
    return saved;
  }

  function discard(current: { title: string; description: string; revision: number }) {
    for (const ref of new Set([routeRef, issue.id, issue.identifier])) {
      const key = workKeys.issue(id, ref);
      void cache.cancelQueries({ queryKey: key, exact: true });
      cache.setQueryData<IssueDetail>(key, previous => previous && previous.revision <= current.revision
        ? { ...previous, title: current.title, description: current.description }
        : previous);
      // The conflict response has no attachment set. Fetch a complete snapshot before adopting its revision.
      void cache.invalidateQueries({ queryKey: key, exact: true });
    }
  }

  return <div className="mx-auto grid max-w-6xl gap-6">
    <header className="flex flex-wrap items-start justify-between gap-x-5 gap-y-2">
      <div className="flex flex-wrap items-baseline gap-3">
        <NavigationLink href={paths.issues(slug)}>{t("issues")}</NavigationLink>
        <span className="text-caption tabular-nums text-muted">{issue.identifier}</span>
      </div>
      <IssueActions issue={issue} onDeleting={onDeleting} onDeleted={onDeleted} />
    </header>
    <div className="grid gap-7 xl:grid-cols-[minmax(0,1fr)_17rem]">
      <div className="grid min-w-0 content-start gap-6">
        <div className="grid gap-1">
          <IssueTitle issue={issue} save={save} discard={discard} />
          <p className="text-caption text-muted wrap-anywhere">{format(t("issueCreatedBy"), {
            name: actorLabel(issue.creator, members.data?.members, references.membersTruncated, agents),
          })}</p>
        </div>
        <DescriptionEditor issue={issue} members={references.members} membersTruncated={references.membersTruncated} membersReady={!!members.data} apiBase={apiBase} refetch={refetch}
          save={({ description, revision, removed, uploaded, overwrite }) => save(async cached => {
            const current = overwrite ? await refetch() : cached;
            const retained = current.attachments.filter(file => !removed.includes(file.id)).map(file => file.id);
            return { description, revision: overwrite ? current.revision : revision,
              descriptionAttachmentIds: [...new Set([...retained, ...uploaded])] };
          })} />
        <SubIssues issue={issue} {...references} />
        <RunListSection slug={slug} runs={history.runs} agents={agents} loadMore={history.loadMore}
          feedback={<LoadFeedback queries={[history.first, ...(history.next ? [history.next] : [])]} />} />
        <Timeline issueId={issue.id} apiBase={apiBase} membersReady={!!members.data} runs={history.runs} {...references} />
      </div>
      <IssueSidebar issue={issue} {...references} save={save} apiBase={apiBase}
        membersReady={!!members.data} projectsReady={!!projects.data}
        lookupFeedback={<LoadFeedback queries={[statuses, members, projects, ...(agentQuery.isError ? [agentQuery] : [])]} />} />
    </div>
  </div>;
}

export function IssuePage({ issue, apiBase = "" }: { issue: string; apiBase?: string }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const cache = useQueryClient();
  const { replace, push } = useNavigation();
  const [removal, setRemoval] = useState<{ issue: string; state: "pending" | "done" }>();
  const deleting = removal?.issue === issue;
  const query = useQuery({ ...issueQueryOptions(api, id, issue), enabled: !deleting });
  const details = query.data;
  const notFound = query.error instanceof ApiError && query.error.status === 404;

  useEffect(() => {
    if (!details || deleting || details.identifier === issue) return;
    const key = workKeys.issue(id, details.identifier);
    if (!cache.getQueryData(key)) cache.setQueryData(key, details);
    replace(paths.issue(slug, details.identifier));
  }, [cache, deleting, details, id, issue, replace, slug]);

  if (deleting && removal.state === "done") return null;
  if (notFound && !deleting) return <div className="grid justify-items-start gap-3">
    <h1 className="text-title font-semibold">{t("issueNotFound")}</h1>
    <NavigationLink href={paths.issues(slug)}>{t("issueBackToList")}</NavigationLink>
  </div>;
  if (!details) return <LoadFeedback queries={[query]} />;
  return <IssueDetailView key={details.id} issue={details} routeRef={issue} apiBase={apiBase}
    onDeleting={pending => setRemoval(pending ? { issue, state: "pending" } : undefined)} onDeleted={() => {
      setRemoval({ issue, state: "done" });
      push(paths.issues(slug));
    }} />;
}
