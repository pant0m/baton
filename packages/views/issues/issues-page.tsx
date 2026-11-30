"use client";

import {
  applicableSteps, boardColumnQueryOptions, handoffTarget, membersQueryOptions, projectQueryOptions,
  projectsQueryOptions, statusesQueryOptions, useMoveIssueMutation, useUpdateIssueMutation, workflowsQueryOptions,
  type BoardColumnFilters, type CreateIssueInput, type Issue, type IssueList as IssuePage, type ReviewDeliveryInput,
  type WorkflowStep,
} from "@baton/core";
import { Button, Callout, Menu, SegmentedControl, SplitPaneIcon } from "@baton/ui";
import { useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useWorkspaceAgents } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useOnboardingGuide, useWorkspaceSetupGuideRenderer } from "../platform/onboarding-guide";
import { useChiefSplitRenderer } from "../platform/quick-chat";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { Board } from "./board";
import { BoardColumn } from "./board-column";
import { CreateIssueDialog } from "./create-issue-dialog";
import { acceptsIssue, planDrop, plannedPosition } from "./drop-plan";
import { HandoffConfirm } from "./handoff-confirm";
import type { MoveTarget } from "./issue-card";
import { memberName } from "./issue-display";
import { IssueFilters } from "./issue-filters";
import { useIssueViewMenu } from "./issue-view-menu";
import { IssueList } from "./issue-list";
import { useIssueView } from "./issue-view-provider";

type MenuFocus = {
  issueId: string;
  source: string;
  destination: string;
  neighbours: readonly (string | undefined)[];
  button: HTMLButtonElement;
  focused: Element;
  settled: boolean;
};

type PendingMove = { issue: Issue; target: MoveTarget; memberId: string; requiresReview: boolean };
type CreateDialogPreset = {
  initialAssignee?: NonNullable<CreateIssueInput["assignee"]>;
  initialTitle?: string;
  initialDescription?: string;
};

// Mirrors the secondary button so the column menu sits flush beside the view switch and primary action.
const toolbarTrigger = "border border-divider bg-surface! px-2.5! text-ink! shadow-xs hover:border-border-strong hover:bg-surface-subtle!";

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
    {hasCards && <h3 className="mb-2.5 px-0.5 text-caption font-semibold tracking-wide text-muted">{t("issueOtherStatuses")}</h3>}
    <div className={list ? "grid gap-2.5" : "flex items-stretch gap-3"}>{children}</div>
    {noWorkflowColumns && state === "empty" && <p className="text-control text-muted">{t("issueNoColumns")}</p>}
    {noWorkflowColumns && state === "loading" && <p role="status" className="text-control text-muted">{t("loading")}</p>}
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
  const {
    view, hiddenColumns, collapsedColumns, collapsedColumnsConfigured, chiefSplitOpen, filters: scopedFilters,
    setView, setFilters, toggleColumn, toggleCollapsedColumn, setCollapsedColumns, setChiefSplitOpen, toggleChiefSplitOpen,
  } = useIssueView(wsId);
  const savedViews = useIssueViewMenu(projectId, toolbarTrigger);
  const filters = projectId === undefined ? scopedFilters.workspace :
    (Object.hasOwn(scopedFilters.projects, projectId) ? scopedFilters.projects[projectId] : undefined) ?? {};
  const { statusKey: selected = [], ...columnFilters } = filters;
  const search = useSearchTerm(filters.q ?? "");
  const effectiveProject = projectId ?? filters.projectId;
  const selectedProjectId = effectiveProject && effectiveProject !== "none" ? effectiveProject : null;
  const apiFilters: BoardColumnFilters = { ...columnFilters, projectId: effectiveProject, q: search };
  const list = view === "list";
  const statusesQuery = useQuery(statusesQueryOptions(api, wsId));
  const projectsQuery = useQuery(projectsQueryOptions(api, wsId));
  const fixedQuery = useQuery({ ...projectQueryOptions(api, wsId, projectId ?? ""), enabled: !!projectId });
  const workflowsQuery = useQuery(workflowsQueryOptions(api, wsId));
  const membersQuery = useQuery(membersQueryOptions(api, wsId));
  const agentQuery = useWorkspaceAgents();
  const agents = agentQuery.data?.agents;
  const move = useMoveIssueMutation(api, wsId);
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const { dismissed } = useOnboardingGuide();
  const SetupGuide = useWorkspaceSetupGuideRenderer();
  const ChiefSplit = useChiefSplitRenderer();
  const showSetupGuide = projectId === undefined && !dismissed[wsId] && SetupGuide !== null;
  const canUseChiefSplit = projectId === undefined && ChiefSplit !== null;
  const showChiefSplit = canUseChiefSplit && chiefSplitOpen;
  const [creating, setCreating] = useState<CreateDialogPreset | null>(null);
  const [assignError, setAssignError] = useState<string>();
  const [pendingMove, setPendingMove] = useState<PendingMove>();
  const [refusal, setRefusal] = useState<string>();
  const [announcement, setAnnouncement] = useState({ text: "", sequence: 0 });
  const root = useRef<HTMLElement>(null);
  const menuFocus = useRef<MenuFocus | null>(null);
  useEffect(() => {
    const document = root.current?.ownerDocument;
    function releaseFocus(event: FocusEvent) {
      const request = menuFocus.current;
      if (request && event.target !== request.focused && event.target !== request.button) menuFocus.current = null;
    }
    document?.addEventListener("focusin", releaseFocus);
    return () => document?.removeEventListener("focusin", releaseFocus);
  }, []);
  useLayoutEffect(() => restoreMenuFocus());

  const statuses = statusesQuery.data?.statuses ?? [];
  const workflows = workflowsQuery.data?.workflows;
  const members = membersQuery.data?.members;
  const membersTruncated = membersQuery.data?.truncated;
  const memberIds = members && !membersTruncated ? new Set(members.map(member => member.userId)) : undefined;
  const pendingMemberDeparted = !!pendingMove && memberIds?.has(pendingMove.memberId) === false;
  const projects = projectsQuery.data?.projects ?? [];
  const getProject = (id: string | null) => id && id === fixedQuery.data?.id
    ? fixedQuery.data : projects.find(project => project.id === id);
  const steps = applicableSteps({ projectId: selectedProjectId, project: getProject(selectedProjectId) }, workflows);
  const stepsFor = (issue: Issue) => applicableSteps({ ...issue, project: getProject(issue.projectId) }, workflows);
  const statusName = (key: string) => statusLabel(statuses.find(status => status.key === key) ?? key);
  const statusColor = (key: string) => statuses.find(status => status.key === key)?.color;
  const workflowKeys = steps?.map(step => step.statusKey) ?? [];
  const otherKeys = steps ? statuses.map(status => status.key)
    .filter(key => !workflowKeys.includes(key)) : [];
  const keys = [...workflowKeys, ...otherKeys];
  const visible = (key: string) => !hiddenColumns.includes(key) && (!selected.length || selected.includes(key));
  const visibleWorkflow = workflowKeys.filter(visible);
  const visibleOther = otherKeys.filter(visible);

  const columnKey = (statusKey: string) => boardColumnQueryOptions(api, wsId, statusKey, apiFilters).queryKey;
  const cardsIn = (statusKey: string) =>
    client.getQueryData<InfiniteData<IssuePage>>(columnKey(statusKey))?.pages.flatMap(page => page.issues);

  const cache = client.getQueryCache();
  const guideSnapshot = useSyncExternalStore(
    cache.subscribe.bind(cache),
    () => {
      if (!showSetupGuide) return "0|0|";
      const seen = new Set<string>();
      const loadedCards: Issue[] = [];
      for (const key of keys) {
        const unfiltered = client.getQueryData<InfiniteData<IssuePage>>(
          boardColumnQueryOptions(api, wsId, key, {}).queryKey,
        )?.pages.flatMap(page => page.issues) ?? [];
        const current = cardsIn(key) ?? [];
        for (const card of [...unfiltered, ...current]) {
          if (!seen.has(card.id)) {
            seen.add(card.id);
            loadedCards.push(card);
          }
        }
      }
      const hasAgent = loadedCards.some(card => card.assignee?.type === "agent" || card.assignee?.type === "squad");
      const unassignedTodo = loadedCards.filter(card => card.statusKey === "todo" && card.assignee === null);
      const starter = unassignedTodo.find(card => card.title === t("starterIssueAssignTitle")) ?? unassignedTodo[0];
      return `${hasAgent ? "1" : "0"}|${starter ? `${starter.id}\t${starter.identifier}\t${starter.title}` : ""}`;
    },
    () => "0|",
  );
  const [hasAgentFlag, starterRaw = ""] = guideSnapshot.split("|");
  const hasAgentTask = hasAgentFlag === "1";
  const starterParts = starterRaw ? starterRaw.split("\t") : [];
  const starterTodoIssue = starterParts.length >= 3
    ? { id: starterParts[0]!, identifier: starterParts[1]!, title: starterParts.slice(2).join("\t") }
    : null;

  const backlogLoadedEmpty = useSyncExternalStore(
    cache.subscribe.bind(cache),
    () => {
      if (!showChiefSplit || collapsedColumnsConfigured || !visibleWorkflow.includes("backlog")) return false;
      const data = client.getQueryData<InfiniteData<IssuePage>>(columnKey("backlog"));
      return data !== undefined && data.pages.every(page => page.issues.length === 0);
    },
    () => false,
  );

  useEffect(() => {
    if (showChiefSplit && !collapsedColumnsConfigured && backlogLoadedEmpty && !collapsedColumns.includes("backlog")) {
      setCollapsedColumns([...collapsedColumns, "backlog"], { configured: false });
    }
  }, [showChiefSplit, collapsedColumnsConfigured, backlogLoadedEmpty, collapsedColumns, setCollapsedColumns]);

  function handleToggleChiefSplit() {
    const nextOpen = !chiefSplitOpen;
    toggleChiefSplitOpen();
    if (nextOpen && !collapsedColumnsConfigured && visibleWorkflow.includes("backlog") && !collapsedColumns.includes("backlog")) {
      const backlogData = client.getQueryData<InfiniteData<IssuePage>>(columnKey("backlog"));
      if (backlogData && backlogData.pages.every(page => page.issues.length === 0)) {
        setCollapsedColumns([...collapsedColumns, "backlog"], { configured: false });
      }
    }
  }

  async function assignStarterIssue(issueId: string, agentId: string) {
    setAssignError(undefined);
    try {
      await updateIssue.mutateAsync({ id: issueId, input: { assignee: { type: "agent", id: agentId } } });
    } catch (cause) {
      setAssignError(errorMessage(cause));
    }
  }

  function restoreMenuFocus() {
    const request = menuFocus.current;
    const surface = root.current;
    if (!request || !surface) return;
    const { ownerDocument } = surface;
    const active = ownerDocument.activeElement;
    if (active !== request.focused && active !== request.button && active !== ownerDocument.body) {
      menuFocus.current = null;
      return;
    }
    const cardFor = (id: string | undefined) => id ? surface.querySelector<HTMLElement>(
      `[data-issue-id="${CSS.escape(id)}"]`,
    ) : null;
    const buttonFor = (id: string | undefined) => cardFor(id)?.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]');
    if (request.settled) {
      // The mutation and the column queries can render separately during rollback.
      const expected = [request.source, request.destination].find(key => visible(key) &&
        cardsIn(key)?.some(card => card.id === request.issueId));
      const card = cardFor(request.issueId);
      if (card?.closest<HTMLElement>("[data-issue-column]")?.dataset.issueColumn !== expected) return;
      const index = card && Array.from(card.parentElement?.children ?? []).indexOf(card);
      if (expected && index !== null && cardsIn(expected)?.[index]?.id !== request.issueId) return;
    }
    const node = buttonFor(request.issueId) ?? request.neighbours.map(buttonFor).find(Boolean) ??
      surface.querySelector<HTMLElement>(`[data-issue-column="${CSS.escape(request.source)}"] h3`) ??
      surface.querySelector<HTMLButtonElement>("[data-column-menu] button");
    if (node) {
      request.focused = node;
      node.focus();
    }
    // Keep following the same issue through a possible rollback while focus stays here.
    if (request.settled) menuFocus.current = null;
  }

  function announce(text: string) {
    setAnnouncement(previous => ({ text, sequence: previous.sequence + 1 }));
  }

  const dropPosition = (issue: Issue, target: MoveTarget) => {
    const cards = cardsIn(target.statusKey) ?? [];
    const input = planDrop(issue, { ...target, cards }, target.slot, stepsFor(issue));
    return input && plannedPosition(cards, issue.id, input);
  };

  async function send(issue: Issue, target: MoveTarget, confirmedMember?: string, delivery?: ReviewDeliveryInput) {
    // Re-read both columns. Earlier optimistic moves may have changed their displayed order.
    const current = cardsIn(issue.statusKey)?.find(card => card.id === issue.id);
    const displayed = visibleWorkflow.includes(target.statusKey);
    const known = workflowKeys.includes(target.statusKey);
    const cards = displayed ? cardsIn(target.statusKey) : undefined;
    const menuTop = target.menuTrigger && target.slot.kind === "top";
    const unchanged = () => {
      if (!target.menuTrigger) announce(t("issueDropUnchanged", { name: issue.identifier }));
    };
    if (!current || !known || (!cards && !menuTop)) return unchanged();
    const issueSteps = stepsFor(current);
    const input = planDrop(current, { ...target, cards: cards ?? [] }, target.slot, issueSteps);
    if (!input) return unchanged();
    const handler = handoffTarget(current, target.statusKey, issueSteps, { memberIds });
    const requiresReview = !!issueSteps?.find((step) => step.statusKey === target.statusKey)?.requiresReview;
    if (handler && (handler.id !== confirmedMember || (requiresReview && !delivery))) {
      setPendingMove({ issue: current, target, memberId: handler.id, requiresReview });
      return;
    }
    const button = target.menuTrigger;
    const source = cardsIn(current.statusKey) ?? [];
    const sourceIndex = source.findIndex(card => card.id === current.id);
    const focus = button ? {
      issueId: current.id, source: current.statusKey, destination: target.statusKey, button, settled: false,
      focused: button.ownerDocument.activeElement ?? button,
      neighbours: [source[sourceIndex + 1]?.id, source[sourceIndex - 1]?.id],
    } : null;
    if (focus) menuFocus.current = focus;
    try {
      await move.mutateAsync({ id: current.id, input: { ...input, ...delivery } });
      setRefusal(undefined);
      const status = statusName(target.statusKey);
      if (!button) {
        announce(t("issueDropCompleted", { name: current.identifier, status, ...plannedPosition(cards ?? [], current.id, input) }));
      } else if (!displayed || !cardsIn(target.statusKey)?.some(card => card.id === current.id)) {
        announce(t("issueMoved", { name: current.identifier, status }));
      } else {
        announce("");
      }
    } catch (cause) {
      setRefusal(errorMessage(cause));
      announce(button ? "" : t("issueDropRefused", { name: current.identifier }));
    } finally {
      if (focus && menuFocus.current === focus) focus.settled = true;
    }
  }

  useEffect(() => {
    if (pendingMove && pendingMemberDeparted) {
      setPendingMove(undefined);
      void send(pendingMove.issue, pendingMove.target);
    }
  }, [pendingMemberDeparted, pendingMove, send]);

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
        collapsed={!list && collapsedColumns.includes(statusKey)}
        onToggleCollapse={!list ? () => toggleCollapsedColumn(statusKey) : undefined}
        color={statusColor(statusKey)}
        members={members} membersTruncated={membersTruncated} agents={agents} statusName={statusName} destinations={destinations} onMove={onMove} restoreMenuFocus={restoreMenuFocus} />
    );
    return <>
      <div className={list ? "grid gap-2.5" : "flex items-stretch gap-3"}>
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
  const referenceQueries = [statusesQuery, workflowsQuery, projectsQuery, membersQuery, ...(agentQuery.isError ? [agentQuery] : []), ...(projectId ? [fixedQuery] : [])];

  return <section ref={root} className="grid min-w-0 gap-4">
    {showSetupGuide && SetupGuide && (
      <SetupGuide
        hasAgentTask={hasAgentTask}
        autoCollapsed={true}
        starterTodoIssue={starterTodoIssue}
        assigningIssue={updateIssue.isPending}
        assignError={assignError}
        onAssignIssue={assignStarterIssue}
        onOpenSampleTask={(agentId) => setCreating({
          initialAssignee: { type: "agent", id: agentId },
          initialTitle: t("guideSampleTaskTitle"),
          initialDescription: t("guideSampleTaskBody"),
        })}
      />
    )}
    <header role="group" aria-label={t("issueToolbar")} className="grid min-w-0 gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Heading className={`min-w-0 font-semibold tracking-tight text-ink ${projectId ? "text-heading" : "text-title"}`}>
          {t("issues")}
        </Heading>
        <div className="flex flex-wrap items-center gap-2">
          {savedViews.menu}
          {canUseChiefSplit && (
            <Button
              variant={chiefSplitOpen ? "primary" : "secondary"}
              aria-pressed={chiefSplitOpen}
              onClick={handleToggleChiefSplit}
            >
              <SplitPaneIcon />
              {t("issueChiefSplitToggle")}
            </Button>
          )}
          {keys.length > 0 && <div data-column-menu>
            <Menu label={t("issueColumns")} triggerClassName={toolbarTrigger} panelClassName="end-0 w-48"
              items={keys.map(key => ({
                id: key, label: statusName(key), checked: !hiddenColumns.includes(key), onSelect: () => toggleColumn(key),
              }))} />
          </div>}
          <SegmentedControl label={t("issueViewChoice")} value={view} onChange={setView} options={[
            { value: "board", label: t("issueBoardView") },
            { value: "list", label: t("issueListView") },
          ]} />
          <Button onClick={() => setCreating({})}>{t("issueNew")}</Button>
        </div>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2 rounded-panel border border-divider/80 bg-surface p-2 shadow-(--shadow-card)">
        <IssueFilters filters={filters} projectId={projectId} projects={projects} members={members ?? []} agents={agents}
          statusKeys={statuses.map(status => status.key)} statusName={statusName} onChange={next => setFilters(projectId, next)} />
      </div>
    </header>
    <LoadFeedback queries={referenceQueries} />
    {savedViews.feedback}
    <div aria-live="polite">
      <span className="sr-only" key={announcement.sequence}>{announcement.text}</span>
      {refusal && <Callout tone="warning"><div className="flex flex-wrap items-center justify-between gap-2">
        <p>{refusal}</p>
        <Button variant="ghost" size="sm" onClick={() => setRefusal(undefined)}>{t("close")}</Button>
      </div></Callout>}
    </div>
    <div className={showChiefSplit ? "flex min-w-0 flex-col gap-4 lg:flex-row lg:items-start" : "grid min-w-0"}>
      {showChiefSplit && ChiefSplit && (
        <div className="h-[min(42rem,calc(100dvh-11rem))] w-full shrink-0 lg:sticky lg:top-4 lg:w-[25rem] xl:w-[27rem]">
          <ChiefSplit onClose={() => setChiefSplitOpen(false)} />
        </div>
      )}
      <div className="min-w-0 flex-1">
        {steps && visibleWorkflow.length === 0 && visibleOther.length === 0 &&
          <p className="rounded-panel border border-dashed border-divider px-4 py-6 text-center text-control text-muted">{t("issueNoColumns")}</p>}
        {steps && (list ? <IssueList>{showColumns(null)}</IssueList> : (
          <Board statusName={statusName} onMove={onMove} dropPosition={dropPosition}>
            {dragged => <div className="grid min-w-0 content-start gap-4 overflow-x-auto pb-2">{showColumns(dragged)}</div>}
          </Board>
        ))}
      </div>
    </div>
    {creating && <CreateIssueDialog
      initialProjectId={projectId}
      fixedProject={projectId ? getProject(projectId) : undefined}
      initialAssignee={creating.initialAssignee}
      initialTitle={creating.initialTitle}
      initialDescription={creating.initialDescription}
      workflows={workflows} projects={projects} members={members} membersTruncated={membersTruncated}
      statusName={statusName} onClose={() => setCreating(null)} />}
    {pendingMove && !pendingMemberDeparted && <HandoffConfirm
      member={members ? memberName(pendingMove.memberId, members, membersTruncated) : t("issueConfiguredHandler")} status={statusName(pendingMove.target.statusKey)}
      reviewIssueId={pendingMove.requiresReview ? pendingMove.issue.id : undefined}
      onClose={() => setPendingMove(undefined)} onConfirm={(delivery) => {
        setPendingMove(undefined);
        void send(pendingMove.issue, pendingMove.target, pendingMove.memberId, delivery);
      }} />}
  </section>;
}
