"use client";

import {
  applicableSteps, boardColumnQueryOptions, handoffTarget, membersQueryOptions, projectQueryOptions,
  projectsQueryOptions, statusesQueryOptions, useMoveIssueMutation, workflowsQueryOptions,
  type BoardColumnFilters, type Issue, type IssueList as IssuePage, type WorkflowStep,
} from "@baton/core";
import { Button, Callout, Checkbox } from "@baton/ui";
import { useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../settings/settings-controls";
import { statusLabel } from "../status-label";
import { Board } from "./board";
import { BoardColumn } from "./board-column";
import { CreateIssueDialog } from "./create-issue-dialog";
import { acceptsIssue, planDrop } from "./drop-plan";
import { HandoffConfirm } from "./handoff-confirm";
import { memberName, type MoveTarget } from "./issue-card";
import { IssueFilters } from "./issue-filters";
import { IssueList } from "./issue-list";
import { useIssueView } from "./issue-view-provider";

type PendingMove = { issue: Issue; target: MoveTarget; memberId: string };

function useSearchTerm(value: string) {
  const term = value.trim();
  const [debounced, setDebounced] = useState("");
  useEffect(() => {
    if (!term) {
      setDebounced("");
      return;
    }
    const timer = setTimeout(() => setDebounced(term), 300);
    return () => clearTimeout(timer);
  }, [term]);
  return term ? debounced || undefined : undefined;
}

function OtherColumns({ keys, cardsIn, discoveryComplete, noWorkflowColumns, list, children }: {
  keys: readonly string[];
  cardsIn: (statusKey: string) => readonly Issue[] | undefined;
  discoveryComplete: () => boolean;
  noWorkflowColumns: boolean;
  list: boolean;
  children: ReactNode;
}) {
  const cache = useQueryClient().getQueryCache();
  const state = useSyncExternalStore(cache.subscribe.bind(cache),
    () => keys.some(key => !!cardsIn(key)?.length) ? "populated" : discoveryComplete() ? "empty" : "loading",
    () => "loading");
  const hasCards = state === "populated";
  return <div role={hasCards ? "region" : undefined} aria-label={hasCards ? t("issueOtherStatuses") : undefined}>
    {hasCards && <h3 className="mb-2 font-semibold text-muted">{t("issueOtherStatuses")}</h3>}
    <div className={list ? "grid gap-3" : "flex items-stretch gap-3"}>{children}</div>
    {noWorkflowColumns && state === "empty" && <p className="text-muted">{t("issueNoColumns")}</p>}
    {noWorkflowColumns && state === "loading" && <p role="status" className="text-muted">{t("loading")}</p>}
  </div>;
}

export function IssuesPage() {
  return <IssueBoard />;
}

export function IssueBoard({ projectId }: { projectId?: string }) {
  const workspace = useWorkspace();
  return <IssueSurface key={`${workspace.id}:${projectId ?? ""}`} projectId={projectId} />;
}

function IssueSurface({ projectId }: { projectId?: string }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const client = useQueryClient();
  const { view, hiddenColumns, filters, setView, setFilters, toggleColumn } = useIssueView(wsId);
  const { statusKey: selected = [], ...columnFilters } = filters;
  const search = useSearchTerm(filters.q ?? "");
  const effectiveProject = projectId ?? filters.projectId;
  const selectedProjectId = effectiveProject && effectiveProject !== "none" ? effectiveProject : null;
  const apiFilters: BoardColumnFilters = { ...columnFilters, projectId: effectiveProject, q: search };
  const list = !projectId && view === "list";
  const statusesQuery = useQuery(statusesQueryOptions(api, wsId));
  const projectsQuery = useQuery(projectsQueryOptions(api, wsId));
  const fixedQuery = useQuery({ ...projectQueryOptions(api, wsId, projectId ?? ""), enabled: !!projectId });
  const workflowsQuery = useQuery(workflowsQueryOptions(api, wsId));
  const membersQuery = useQuery(membersQueryOptions(api, wsId));
  const move = useMoveIssueMutation(api, wsId);
  const [creating, setCreating] = useState(false);
  const [pendingMove, setPendingMove] = useState<PendingMove>();
  const [refusal, setRefusal] = useState<string>();
  const menuFocus = useRef<{ id: string; statusKey: string } | null>(null);

  const statuses = statusesQuery.data?.statuses ?? [];
  const workflows = workflowsQuery.data?.workflows;
  const members = membersQuery.data?.members ?? [];
  const projects = projectsQuery.data?.projects ?? [];
  const getProject = (id: string | null) => id && id === fixedQuery.data?.id
    ? fixedQuery.data : projects.find(project => project.id === id);
  const steps = applicableSteps({ projectId: selectedProjectId, project: getProject(selectedProjectId) }, workflows);
  const stepsFor = (issue: Issue) => applicableSteps({ ...issue, project: getProject(issue.projectId) }, workflows);
  const statusName = (key: string) => statusLabel(statuses.find(status => status.key === key) ?? key);
  const workflowKeys = steps?.map(step => step.statusKey) ?? [];
  const otherKeys = selectedProjectId && steps ? statuses.map(status => status.key)
    .filter(key => !workflowKeys.includes(key)) : [];
  const keys = [...workflowKeys, ...otherKeys];
  const visible = (key: string) => !hiddenColumns.includes(key) && (!selected.length || selected.includes(key));
  const visibleWorkflow = workflowKeys.filter(visible);
  const visibleOther = otherKeys.filter(visible);

  const columnKey = (statusKey: string) => boardColumnQueryOptions(api, wsId, statusKey, apiFilters).queryKey;
  const cardsIn = (statusKey: string) =>
    client.getQueryData<InfiniteData<IssuePage>>(columnKey(statusKey))?.pages.flatMap(page => page.issues);

  function restoreMenuFocus(issue: Issue, node: HTMLElement) {
    const request = menuFocus.current;
    if (request?.id === issue.id && request.statusKey === issue.statusKey) {
      menuFocus.current = null;
      const document = node.ownerDocument;
      if (document.activeElement === document.body) node.focus();
    }
  }

  async function send(issue: Issue, target: MoveTarget, confirmedMember?: string) {
    // Re-read both columns. Earlier optimistic moves may have changed their displayed order.
    const current = cardsIn(issue.statusKey)?.find(card => card.id === issue.id);
    const displayed = visibleWorkflow.includes(target.statusKey);
    const known = workflowKeys.includes(target.statusKey);
    const cards = displayed ? cardsIn(target.statusKey) : undefined;
    const menuTop = target.fromMenu && target.slot.kind === "top";
    if (!current || !known || (!cards && !menuTop)) return;
    const issueSteps = stepsFor(current);
    const input = planDrop(current, { ...target, cards: cards ?? [] }, target.slot, issueSteps);
    if (!input) return;
    const handler = handoffTarget(current, target.statusKey, issueSteps, {});
    if (handler && handler.id !== confirmedMember) {
      setPendingMove({ issue: current, target, memberId: handler.id });
      return;
    }
    const focus = target.fromMenu && displayed && current.statusKey !== target.statusKey
      ? { id: current.id, statusKey: target.statusKey } : null;
    if (focus) menuFocus.current = focus;
    try {
      await move.mutateAsync({ id: current.id, input });
      setRefusal(undefined);
    } catch (cause) {
      setRefusal(errorMessage(cause));
    } finally {
      if (menuFocus.current === focus) menuFocus.current = null;
    }
  }

  const onMove = (issue: Issue, target: MoveTarget) => { void send(issue, target); };
  const destinations = (issue: Issue) => {
    const issueSteps = stepsFor(issue);
    return workflowKeys.filter(statusKey => statusKey !== issue.statusKey && acceptsIssue(issue, { statusKey }, issueSteps));
  };
  const showColumns = (dragged: Issue | null) => {
    const draggedSteps: readonly WorkflowStep[] | null = dragged ? stepsFor(dragged) : null;
    const column = (statusKey: string, other = false) => (
      <BoardColumn key={statusKey} statusKey={statusKey} filters={apiFilters} other={other}
        list={list} blocked={!!dragged && !acceptsIssue(dragged, { statusKey, other }, draggedSteps)}
        members={members} statusName={statusName} destinations={destinations} onMove={onMove} restoreMenuFocus={restoreMenuFocus} />
    );
    return <>
      <div className={list ? "grid gap-3" : "flex items-stretch gap-3"}>
        {visibleWorkflow.map(key => column(key))}
      </div>
      {visibleOther.length > 0 && <OtherColumns keys={visibleOther} cardsIn={cardsIn} list={list}
        noWorkflowColumns={visibleWorkflow.length === 0}
        discoveryComplete={() => visibleOther.every(key => {
          const state = client.getQueryState(columnKey(key));
          return state?.status === "success" || state?.status === "error";
        })}>
        {visibleOther.map(key => column(key, true))}
      </OtherColumns>}
    </>;
  };
  const Heading = projectId ? "h2" : "h1";
  const referenceQueries = [statusesQuery, workflowsQuery, projectsQuery, membersQuery, ...(projectId ? [fixedQuery] : [])];

  return <section className="grid min-w-0 gap-4">
    <header className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex flex-wrap items-center gap-3">
        <Heading className={projectId ? "text-heading font-semibold" : "text-title font-semibold tracking-tight"}>
          {t("issues")}
        </Heading>
        {!projectId && <div role="group" aria-label={t("issueViewChoice")}
          className="flex gap-1 rounded-panel border border-divider bg-surface p-1">
          <Button variant="ghost" className="aria-pressed:bg-info-surface"
            aria-pressed={view === "board"} onClick={() => setView("board")}>{t("issueBoardView")}</Button>
          <Button variant="ghost" className="aria-pressed:bg-info-surface"
            aria-pressed={view === "list"} onClick={() => setView("list")}>{t("issueListView")}</Button>
        </div>}
      </div>
      <Button onClick={() => setCreating(true)}>{t("issueNew")}</Button>
    </header>
    <IssueFilters filters={filters} projectId={projectId} projects={projects} members={members}
      statusKeys={statuses.map(status => status.key)} statusName={statusName} onChange={setFilters} />
    <LoadFeedback queries={referenceQueries} />
    {keys.length > 0 && <details className="relative justify-self-start">
      <summary className="min-h-10 cursor-pointer rounded-control border border-divider bg-surface px-3 py-2 font-medium">
        {t("issueColumns")}
      </summary>
      <div className="absolute z-20 mt-1 grid max-h-64 w-48 gap-2 overflow-auto rounded-control border border-divider bg-surface p-3 shadow-md">
        {keys.map(key => <label key={key} className="flex items-center gap-2">
          <Checkbox checked={!hiddenColumns.includes(key)} onChange={() => toggleColumn(key)} />
          {statusName(key)}
        </label>)}
      </div>
    </details>}
    <div aria-live="polite">
      {refusal && <Callout tone="warning"><div className="flex flex-wrap items-center justify-between gap-2">
        <p>{refusal}</p>
        <Button variant="ghost" onClick={() => setRefusal(undefined)}>{t("close")}</Button>
      </div></Callout>}
    </div>
    {steps && visibleWorkflow.length === 0 && visibleOther.length === 0 &&
      <p className="text-muted">{t("issueNoColumns")}</p>}
    {steps && (list ? <IssueList>{showColumns(null)}</IssueList> : (
      <Board statusName={statusName} onMove={onMove}>
        {dragged => <div className="grid min-w-0 content-start gap-4 overflow-x-auto pb-2">{showColumns(dragged)}</div>}
      </Board>
    ))}
    {creating && <CreateIssueDialog initialProjectId={projectId} fixedProject={projectId ? getProject(projectId) : undefined}
      workflows={workflows} projects={projects} members={members} statusName={statusName} onClose={() => setCreating(false)} />}
    {pendingMove && <HandoffConfirm member={memberName(pendingMove.memberId, members)} status={statusName(pendingMove.target.statusKey)}
      onClose={() => setPendingMove(undefined)} onConfirm={() => {
        setPendingMove(undefined);
        void send(pendingMove.issue, pendingMove.target, pendingMove.memberId);
      }} />}
  </section>;
}
