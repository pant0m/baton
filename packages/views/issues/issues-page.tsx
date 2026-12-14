"use client";

import {
  boardColumnQueryOptions, handoffTarget, issueQueryOptions, membersQueryOptions, paths, projectQueryOptions,
  projectsQueryOptions, resolveIssueWorkflow, statusesQueryOptions, useDeleteIssueMutation, useMoveIssueMutation,
  useUpdateIssueMutation, workflowsQueryOptions, type ActorInput, type BoardColumnFilters, type Issue,
  type IssueList as IssuePage, type QuickAction, type ReviewDeliveryInput, type UpdateIssueInput, type WorkflowStep,
} from "@baton/core";
import { Button, Callout, useCopy } from "@baton/ui";
import { useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useOnboardingGuide, useWorkspaceSetupGuideRenderer } from "../platform/onboarding-guide";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents, useWorkspaceSquads } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { useWorkspaceIssueProperties } from "../shared/issue-properties";
import { useIssueView, useWorkspaceAssigneePicks } from "../shared/issue-view-provider";
import { purgeLive } from "../shared/live-tickets";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { TasksShell } from "../shared/tasks-shell";
import { Board } from "./board";
import { BoardColumn } from "./board-column";
import { BoardScrollContainer } from "./board-scroll-container";
import { acceptsIssue, planDrop, plannedPosition } from "./drop-plan";
import { computeWorkflowKeys, parsePreset, type CreateDialogPreset } from "./issue-board-columns";
import type { MoveTarget } from "./issue-card";
import type { IssueMenuDialog } from "./issue-context-menu";
import { IssueMenuContext, type IssueMenuRequest } from "./issue-context-menu-trigger";
import { IssueFamilyProvider } from "./issue-family-context";
import { useIssueFilters } from "./issue-filters";
import { CustomGroupedView, OtherColumns } from "./issue-grouped-views";
import { IssueList } from "./issue-list";
import { IssuePeekContext } from "./issue-peek-context";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { IssueSurfaceOverlays, type PendingMove } from "./issue-surface-overlays";
import { useIssueViewMenu } from "./issue-view-menu";
import { useDeliveryMoveConfirmation } from "./use-delivery-move-confirmation";
import { IssueKeyboardFocusContext, useIssueKeyboardTriage } from "./use-issue-keyboard-triage";
import { useWorkspaceIssueTypes } from "./use-issue-types";
import { useQuickActionRunner } from "./use-quick-action-runner";

const BoardSwimlanes = lazy(() =>
  import("./board-swimlanes").then(({ BoardSwimlanes }) => ({ default: BoardSwimlanes })),
);
const GanttView = lazy(() =>
  import("./gantt-view").then(({ GanttView }) => ({ default: GanttView })),
);
const IssueTableView = lazy(() =>
  import("./issue-table-view").then(({ IssueTableView }) => ({ default: IssueTableView })),
);
const IssueDisplayPopover = lazy(() =>
  import("./issue-display-popover").then(({ IssueDisplayPopover }) => ({ default: IssueDisplayPopover })),
);

type MenuFocus = {
  issueId: string;
  source: string;
  destination: string;
  neighbours: readonly (string | undefined)[];
  button: HTMLButtonElement;
  focused: Element;
  settled: boolean;
};

// Mirrors the compact secondary button so view, filter, and display controls share one bar height.
const toolbarTrigger = "min-h-7! border border-divider bg-surface! px-2.5! py-0.5! text-caption text-ink! shadow-xs hover:border-border-strong hover:bg-surface-subtle!";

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

export function IssuesPage() {
  return <IssueBoard />;
}

export function IssueBoard({ projectId }: { projectId?: string }) {
  useLanguage();
  const workspace = useWorkspace();
  return <IssueSurface key={`${workspace.id}:${projectId ?? ""}`} projectId={projectId} />;
}

function IssueSurface({ projectId }: { projectId?: string }) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const navigation = useNavigation();
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const client = useQueryClient();
  const {
    view, hiddenColumns, collapsedColumns, filters: scopedFilters,
    groupBy, swimlaneBy, sortBy, sortDir, includeSubtasks, cardProperties, propertyColumns,
    setView, setFilters, setGroupBy, setSwimlaneBy, setSort, setIncludeSubtasks, toggleCardProperty,
    toggleColumn, toggleCollapsedColumn, togglePropertyColumn,
  } = useIssueView(wsId);
  const savedViews = useIssueViewMenu(projectId, toolbarTrigger);
  const preset = projectId === undefined ? parsePreset(navigation.search) : null;
  const filters = projectId === undefined ? scopedFilters.workspace :
    (Object.hasOwn(scopedFilters.projects, projectId) ? scopedFilters.projects[projectId] : undefined) ?? {};
  const { statusKey: selected = [], ...columnFilters } = filters;
  const search = useSearchTerm(filters.q ?? "");
  const effectiveProject = projectId ?? (preset === "unassigned_project" ? "none" : filters.projectId);
  const selectedProjectId = effectiveProject && effectiveProject !== "none" ? effectiveProject : null;
  const apiFilters: BoardColumnFilters = {
    ...columnFilters,
    projectId: effectiveProject,
    q: search,
    ...(preset === "running" ? { agentStatus: "running" as const } : {}),
    ...(preset === "subscribed" ? { subscribed: true } : {}),
    ...(includeSubtasks === false ? { includeSubtasks: false } : {}),
    ...(sortBy !== "position" ? { sort: sortBy, order: sortDir } : {}),
  };
  const list = view === "list";
  const swimlane = view === "swimlane";
  const table = view === "table";
  const gantt = view === "gantt";
  const tableProperties = (useWorkspaceIssueProperties(table).data?.issueProperties ?? [])
    .filter(property => !property.archivedAt).sort((a, b) => a.position - b.position);
  const statusesQuery = useQuery(statusesQueryOptions(api, wsId));
  const projectsQuery = useQuery(projectsQueryOptions(api, wsId));
  const fixedQuery = useQuery({ ...projectQueryOptions(api, wsId, projectId ?? ""), enabled: !!projectId });
  // The server refuses new issues in an archived project, so the board offers no way to start one.
  const projectArchived = !!projectId && !!fixedQuery.data?.archivedAt;
  const workflowsQuery = useQuery(workflowsQueryOptions(api, wsId));
  const issueTypesQuery = useWorkspaceIssueTypes();
  const issueTypes = issueTypesQuery.data?.issueTypes;
  const membersQuery = useQuery(membersQueryOptions(api, wsId));
  const agentQuery = useWorkspaceAgents();
  const agents = agentQuery.data?.agents;
  const squads = useWorkspaceSquads().data?.squads;
  const move = useMoveIssueMutation(api, wsId);
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const deleteIssue = useDeleteIssueMutation(api, wsId);
  const { dismissed } = useOnboardingGuide();
  const SetupGuide = useWorkspaceSetupGuideRenderer();
  // The setup guide connects machines and agents, which is members' work.
  const guest = useIsGuest();
  const showSetupGuide = projectId === undefined && !preset && !dismissed[wsId] && SetupGuide !== null && !guest;
  const displayTrigger = useRef<HTMLButtonElement>(null);
  const [displayOpen, setDisplayOpen] = useState(false);
  const [creating, setCreating] = useState<CreateDialogPreset | null>(null);
  const [deletingTarget, setDeletingTarget] = useState<Issue | null>(null);
  const [peekIssueId, setPeekIssueId] = useState<string | null>(null);
  const menuSeq = useRef(0);
  const [menuRequest, setMenuRequest] = useState<(IssueMenuRequest & { seq: number }) | null>(null);
  const [menuDialog, setMenuDialog] = useState<IssueMenuDialog | null>(null);
  const { recordPick } = useWorkspaceAssigneePicks();
  const [assignError, setAssignError] = useState<string>();
  const [pendingMove, setPendingMove] = useState<PendingMove>();
  const [refusal, setRefusal] = useState<string>();
  const [toastNotice, setToastNotice] = useState<string>();
  const reviewMove = useDeliveryMoveConfirmation(setRefusal);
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
  const issueStart = useIssueStartConfirmation(statuses, agents, squads);
  const quickActionRunner = useQuickActionRunner(statuses, agents, squads);
  const workflows = workflowsQuery.data?.workflows;
  const members = membersQuery.data?.members;
  const membersTruncated = membersQuery.data?.truncated;
  const memberIds = members && !membersTruncated ? new Set(members.map(member => member.userId)) : undefined;
  const pendingMemberDeparted = !!pendingMove && memberIds?.has(pendingMove.memberId) === false;
  const projects = projectsQuery.data?.projects ?? [];
  const getProject = (id: string | null) => id && id === fixedQuery.data?.id
    ? fixedQuery.data : projects.find(project => project.id === id);
  const resolvedBoard = resolveIssueWorkflow(
    { projectId: selectedProjectId, project: getProject(selectedProjectId), issueTypeKey: filters.typeKey },
    workflows,
    issueTypes,
  );
  const steps = resolvedBoard.steps;
  const resolveFor = (issue: Issue) => resolveIssueWorkflow({ ...issue, project: getProject(issue.projectId) }, workflows, issueTypes);
  const stepsFor = (issue: Issue) => resolveFor(issue).steps;
  const statusName = (key: string) => statusLabel(statuses.find(status => status.key === key) ?? key);
  const statusColor = (key: string) => statuses.find(status => status.key === key)?.color;
  const workflowKeys = computeWorkflowKeys({
    steps,
    filterTypeKey: filters.typeKey,
    workflows,
    issueTypes,
    statuses,
  });
  const otherKeys = steps ? statuses.map(status => status.key)
    .filter(key => !workflowKeys.includes(key)) : [];
  const keys = [...workflowKeys, ...otherKeys];
  const visible = (key: string) => !hiddenColumns.includes(key) && (!selected.length || selected.includes(key));
  const visibleWorkflow = workflowKeys.filter(visible);
  const visibleOther = otherKeys.filter(visible);

  const columnKey = (statusKey: string) => boardColumnQueryOptions(api, wsId, statusKey, apiFilters).queryKey;
  const cardsIn = (statusKey: string) => {
    const data = client.getQueryData<InfiniteData<IssuePage> | IssuePage>(columnKey(statusKey));
    if (!data) return undefined;
    if ("pages" in data) return data.pages.flatMap(page => page.issues);
    return data.issues;
  };

  const cache = client.getQueryCache();
  const findIssueById = (id: string): Issue | undefined => {
    for (const key of keys) {
      const found = cardsIn(key)?.find(card => card.id === id);
      if (found) return found;
    }
    return undefined;
  };
  const { focusStore, setFocusedIssueId, focusedIssue, triageMode, closeTriage } = useIssueKeyboardTriage({
    rootRef: root,
    findIssueById,
    onOpenCreate: () => { if (!projectArchived) setCreating({}); },
    onTogglePeek: issue => setPeekIssueId(current => (current !== null ? null : issue.id)),
  });
  const selectPeekIssue = useCallback((id: string | null) => {
    setPeekIssueId(id);
    if (id !== null) setFocusedIssueId(id);
  }, [setFocusedIssueId]);
  const peekContextValue = useMemo(
    () => ({
      peekIssueId,
      openPeek: (id: string) => selectPeekIssue(id),
      closePeek: () => setPeekIssueId(null),
    }),
    [peekIssueId, selectPeekIssue],
  );
  const triageTarget = (peekIssueId ? findIssueById(peekIssueId) : undefined) ?? focusedIssue;
  const visibleIssueIdsRaw = useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => {
      if (gantt) return "";
      const seen = new Set<string>();
      const ids: string[] = [];
      for (const key of [...visibleWorkflow, ...visibleOther]) {
        for (const item of cardsIn(key) ?? []) {
          if (!seen.has(item.id)) {
            seen.add(item.id);
            ids.push(item.id);
          }
        }
      }
      return ids.join("\t");
    },
    () => "",
  );
  const visibleIssueIds = useMemo(
    () => (visibleIssueIdsRaw ? visibleIssueIdsRaw.split("\t") : []),
    [visibleIssueIdsRaw],
  );
  const filterResetKey = JSON.stringify({
    projectId: effectiveProject ?? "",
    preset: preset ?? "",
    selected,
    columnFilters,
    search: search ?? "",
    hiddenColumns,
    includeSubtasks,
    sortBy,
    sortDir,
  });
  useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => {
      const activeTriageId = peekIssueId ?? (triageMode !== null ? focusStore.get() : null);
      if (!activeTriageId) return "";
      const current = findIssueById(activeTriageId);
      if (!current) return "";
      return `${current.id}:${current.revision}:${current.statusKey}:${current.priority}:${current.assignee ? `${current.assignee.type}:${current.assignee.id}` : ""}:${current.labels.map(l => l.id).join(",")}`;
    },
    () => "",
  );
  const guideSnapshot = useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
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

  async function assignStarterIssue(issueId: string, agentId: string) {
    setAssignError(undefined);
    try {
      const issue = findIssueById(issueId) ?? await client.fetchQuery(issueQueryOptions(api, wsId, issueId));
      const assignee = { type: "agent", id: agentId } as const;
      issueStart.confirmAssignment([issue], assignee, statusKey => {
        void updateIssue.mutateAsync({
          id: issueId, input: { assignee, ...(statusKey && { statusKey }) },
        }).catch(cause => setAssignError(errorMessage(cause)));
      });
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
      const expected = [request.source, request.destination].find(key => visible(key) &&
        cardsIn(key)?.some(card => card.id === request.issueId));
      const card = cardFor(request.issueId);
      if (card?.closest<HTMLElement>("[data-issue-column]")?.dataset.issueColumn !== expected) return;
      if (!swimlane) {
        const index = card && Array.from(card.parentElement?.children ?? []).indexOf(card);
        if (expected && index !== null && cardsIn(expected)?.[index]?.id !== request.issueId) return;
      }
    }
    const node = buttonFor(request.issueId) ?? request.neighbours.map(buttonFor).find(Boolean) ??
      surface.querySelector<HTMLElement>(`[data-issue-column="${CSS.escape(request.source)}"] h3`) ??
      displayTrigger.current;
    if (node) {
      request.focused = node;
      node.focus();
    }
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

  async function send(issue: Issue, target: MoveTarget, confirmed: {
    memberId?: string; delivery?: ReviewDeliveryInput; backlog?: { deferStart?: true };
  } = {}) {
    const current = cardsIn(issue.statusKey)?.find(card => card.id === issue.id);
    const unchanged = () => {
      if (!target.menuTrigger) announce(t("issueDropUnchanged", { name: issue.identifier }));
    };
    if (!current) return unchanged();
    const issueResolved = resolveFor(current);
    const issueSteps = issueResolved.steps;
    const targetCards = cardsIn(target.statusKey);
    const displayed = visibleWorkflow.includes(target.statusKey) ||
      (visibleOther.includes(target.statusKey) && Boolean(targetCards?.length));
    const known = workflowKeys.includes(target.statusKey) ||
      (issueSteps?.some(step => step.statusKey === target.statusKey) ?? false);
    const cards = displayed ? targetCards : undefined;
    const menuTop = target.menuTrigger && target.slot.kind === "top";
    if (!known || (!cards && !menuTop)) return unchanged();
    const input = planDrop(current, { ...target, cards: cards ?? [] }, target.slot, issueSteps);
    if (!input) return unchanged();
    const confirmation = reviewMove.checkMove(current, target.statusKey, issueSteps);
    if (confirmation && await confirmation) return;
    const requiresReview = !!issueSteps?.find(step => step.statusKey === target.statusKey)?.requiresReview;
    const handler = handoffTarget(current, target.statusKey, issueSteps, {
      memberIds,
      hasScopedWorkflow: issueResolved.isScoped || requiresReview,
    });
    if (handler && (handler.id !== confirmed.memberId || (requiresReview && !confirmed.delivery))) {
      setPendingMove({ issue: current, target, memberId: handler.id, requiresReview });
      return;
    }
    if (!handler && !confirmed.memberId && !confirmed.backlog &&
      issueStart.confirmBacklogExit([{ issue: current, workflow: issueResolved }], target.statusKey,
        deferStart => { void send(current, target, { backlog: { deferStart } }); })) return;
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
      await move.mutateAsync({ id: current.id, input: { ...input, ...confirmed.delivery, ...confirmed.backlog } });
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
  const onUpdateField = (issue: Issue, input: UpdateIssueInput) => {
    void updateIssue.mutateAsync({ id: issue.id, input }).catch(cause => setRefusal(errorMessage(cause)));
  };
  const onAssign = (issue: Issue, assignee: ActorInput | null) => {
    issueStart.confirmAssignment([issue], assignee, statusKey => {
      if (assignee) recordPick(assignee);
      void updateIssue.mutateAsync({
        id: issue.id,
        input: { assignee, ...(statusKey && { statusKey }) },
      }).catch(cause => setRefusal(errorMessage(cause)));
    });
  };
  const onCreateSubtask = (issue: Issue) => {
    setCreating({
      initialParent: issue.identifier,
      ...(issue.projectId ? { initialProjectId: issue.projectId } : {}),
    });
  };
  const onCopyLink = (issue: Issue, withTitle = false) => {
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    const url = `${base}${paths.issue(slug, issue.identifier)}`;
    const text = withTitle ? `[${issue.identifier} ${issue.title}](${url})` : url;
    void copy(text).then(ok => {
      if (ok) setToastNotice(t(withTitle ? "issueCardTitleLinkCopied" : "issueCardLinkCopied", { identifier: issue.identifier }));
    });
  };
  const onQuickDelete = (issue: Issue) => setDeletingTarget(issue);
  const onRunQuickAction = (issue: Issue, action: QuickAction) => {
    quickActionRunner.run(issue, resolveFor(issue), action, {
      onDone: message => {
        setRefusal(undefined);
        setToastNotice(message);
      },
      onError: cause => setRefusal(errorMessage(cause)),
    });
  };
  const issueMenuContext = useMemo(() => ({
    activeId: menuRequest?.anchor.menuId,
    open: (request: IssueMenuRequest) => {
      menuSeq.current += 1;
      setMenuRequest({ ...request, seq: menuSeq.current });
    },
    close: () => setMenuRequest(null),
  }), [menuRequest?.anchor.menuId]);
  const menuIssue = menuRequest ? findIssueById(menuRequest.issueId) : undefined;

  const destinations = (issue: Issue) => {
    const issueSteps = stepsFor(issue);
    const candidates = [...new Set([...workflowKeys, ...(issueSteps?.map(step => step.statusKey) ?? [])])];
    return candidates.filter(statusKey => statusKey !== issue.statusKey && acceptsIssue(issue, { statusKey }, issueSteps));
  };
  const triageStatuses = (issue: Issue) => {
    const issueSteps = stepsFor(issue);
    if (!issueSteps) return [];
    return [...new Set(issueSteps.map(step => step.statusKey))].filter(statusKey => acceptsIssue(issue, { statusKey }, issueSteps));
  };

  const showColumns = (dragged: Issue | null) => {
    if (groupBy !== "status" && !dragged) {
      return (
        <CustomGroupedView
          groupBy={groupBy}
          list={list}
          statusKeys={[...visibleWorkflow, ...visibleOther]}
          filters={apiFilters}
          cardsIn={cardsIn}
          members={members}
          membersTruncated={membersTruncated}
          agents={agents}
          projects={projects}
          cardProperties={cardProperties}
        />
      );
    }
    const draggedSteps: readonly WorkflowStep[] | null = dragged ? stepsFor(dragged) : null;
    const column = (statusKey: string, other = false) => (
      <BoardColumn
        key={statusKey}
        statusKey={statusKey}
        filters={apiFilters}
        other={other}
        list={list}
        blocked={!!dragged && !acceptsIssue(dragged, { statusKey, other }, draggedSteps)}
        collapsed={!list && collapsedColumns.includes(statusKey)}
        onToggleCollapse={!list ? () => toggleCollapsedColumn(statusKey) : undefined}
        onQuickCreate={!list && !projectArchived ? key => setCreating({ initialStatusKey: key }) : undefined}
        onHideColumn={!list ? key => toggleColumn(key) : undefined}
        color={statusColor(statusKey)}
        members={members}
        membersTruncated={membersTruncated}
        agents={agents}
        projects={projects}
        cardProperties={cardProperties}
        statusName={statusName}
        restoreMenuFocus={restoreMenuFocus}
      />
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
  const activeSavedView = projectId === undefined && !preset ? savedViews.activeView : undefined;
  const headingText = preset === "running"
    ? t("issuePresetRunning")
    : preset === "subscribed"
      ? t("issuePresetSubscribed")
      : preset === "unassigned_project"
        ? t("issuePresetUnassignedProject")
        : activeSavedView
          ? activeSavedView.name
          : t("issues");
  const issueFilters = useIssueFilters({
    filters,
    projectId,
    projects,
    members: members ?? [],
    agents,
    squads,
    statusKeys: statuses.map(status => status.key),
    statusName,
    onChange: next => setFilters(projectId, next),
  });
  const referenceQueries = [statusesQuery, workflowsQuery, projectsQuery, membersQuery, ...(agentQuery.isError ? [agentQuery] : []), ...(projectId ? [fixedQuery] : [])];

  const surface = <section ref={root} className="grid min-w-0 gap-3.5">
    {reviewMove.dialog}
    {showSetupGuide && SetupGuide && (
      <Suspense fallback={<LoadFeedback queries={[]} pending />}>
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
      </Suspense>
    )}
    <header role="group" aria-label={t("issueToolbar")} className="grid min-w-0 gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Heading className={`min-w-0 font-semibold tracking-tight text-ink ${projectId ? "text-heading" : "text-title"}`}>
            {headingText}
          </Heading>
          {preset && (
            <NavigationLink
              href={paths.issues(slug)}
              className="rounded-full border border-divider bg-surface-subtle px-2.5 py-0.5 text-caption text-muted! no-underline! hover:border-border-strong hover:text-ink!"
            >
              {t("issuePresetExit")}
            </NavigationLink>
          )}
          {activeSavedView && (
            <button
              type="button"
              onClick={() => {
                savedViews.leaveView();
                setFilters(undefined, {});
              }}
              className="cursor-pointer rounded-full border border-divider bg-surface-subtle px-2.5 py-0.5 text-caption text-muted hover:border-border-strong hover:text-ink"
            >
              {t("issuePresetExit")}
            </button>
          )}
          {savedViews.menu}
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          {issueFilters.searchInput}
          {issueFilters.filterTrigger}
          <div className="relative">
            <Button
              variant="secondary"
              size="sm"
              ref={displayTrigger}
              aria-expanded={displayOpen}
              aria-haspopup="dialog"
              className={toolbarTrigger}
              onClick={() => setDisplayOpen(open => !open)}
            >
              {t("issueDisplayButton")}
            </Button>
            {displayOpen && (
              <Suspense fallback={null}>
                <IssueDisplayPopover
                  triggerRef={displayTrigger}
                  view={view}
                  groupBy={groupBy}
                  swimlaneBy={swimlaneBy}
                  sortBy={sortBy}
                  sortDir={sortDir}
                  includeSubtasks={includeSubtasks}
                  statusKeys={keys}
                  hiddenColumns={hiddenColumns}
                  cardProperties={cardProperties}
                  issueProperties={tableProperties}
                  propertyColumns={propertyColumns}
                  statusName={statusName}
                  onSetView={setView}
                  onSetGroupBy={setGroupBy}
                  onSetSwimlaneBy={setSwimlaneBy}
                  onSetSort={setSort}
                  onSetIncludeSubtasks={setIncludeSubtasks}
                  onToggleColumn={toggleColumn}
                  onToggleCardProperty={toggleCardProperty}
                  onTogglePropertyColumn={togglePropertyColumn}
                  onClose={() => setDisplayOpen(false)}
                />
              </Suspense>
            )}
          </div>
          <Button size="sm" disabled={projectArchived} onClick={() => setCreating({})}>{t("issueNew")}</Button>
        </div>
      </div>
      {issueFilters.activeBar}
    </header>
    <LoadFeedback queries={referenceQueries} />
    {savedViews.feedback}
    {toastNotice && (
      <Callout tone="info" role="status">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p>{toastNotice}</p>
          <Button variant="ghost" size="sm" onClick={() => setToastNotice(undefined)}>{t("close")}</Button>
        </div>
      </Callout>
    )}
    <div aria-live="polite">
      <span className="sr-only" key={announcement.sequence}>{announcement.text}</span>
      {refusal && <Callout tone="warning"><div className="flex flex-wrap items-center justify-between gap-2">
        <p>{refusal}</p>
        <Button variant="ghost" size="sm" onClick={() => setRefusal(undefined)}>{t("close")}</Button>
      </div></Callout>}
    </div>
    {steps && visibleWorkflow.length === 0 && visibleOther.length === 0 &&
      <p className="rounded-panel border border-dashed border-divider px-4 py-6 text-center text-control text-muted">{t("issueNoColumns")}</p>}
    {steps && (
      <IssueMenuContext.Provider value={issueMenuContext}>
      <IssuePeekContext.Provider value={peekContextValue}>
        <IssueKeyboardFocusContext.Provider value={focusStore}>
          <IssueFamilyProvider statusKeys={keys} columnQueryKey={columnKey}>
            {gantt ? (
              <Suspense fallback={<LoadFeedback queries={[]} pending />}>
                <GanttView
                  statusKeys={[...visibleWorkflow, ...visibleOther]}
                  filters={apiFilters}
                  statuses={statuses}
                  statusName={statusName}
                  members={members}
                  membersTruncated={membersTruncated}
                  agents={agents}
                />
              </Suspense>
            ) : (
              <IssueList
                filterResetKey={filterResetKey}
                visibleIssueIds={visibleIssueIds}
                showSelectAllBar={list}
                findIssueById={findIssueById}
                resolveWorkflow={resolveFor}
                statuses={statuses}
                statusName={statusName}
                members={members ?? []}
                agents={agents}
                projects={projects}
              >
                {list ? (
                  showColumns(null)
                ) : table ? (
                  <Suspense fallback={<LoadFeedback queries={[]} pending />}>
                    <IssueTableView
                      statusKeys={[...visibleWorkflow, ...visibleOther]}
                      propertyColumns={tableProperties.filter(property => propertyColumns.includes(property.id))}
                      filters={apiFilters}
                      statuses={statuses}
                      statusName={statusName}
                      members={members}
                      membersTruncated={membersTruncated}
                      agents={agents}
                      projects={projects}
                    />
                  </Suspense>
                ) : (
                  <Board statusName={statusName} onMove={onMove} dropPosition={dropPosition}>
                    {dragged => {
                      const draggedSteps: readonly WorkflowStep[] | null = dragged ? stepsFor(dragged) : null;
                      return (
                        <BoardScrollContainer layoutKey={`${view}|${groupBy}|${swimlaneBy}|${visibleWorkflow.join(",")}|${visibleOther.join(",")}|${collapsedColumns.join(",")}`}>
                          {swimlane ? (
                            <Suspense fallback={<LoadFeedback queries={[]} pending />}>
                              <BoardSwimlanes
                                workflowKeys={visibleWorkflow}
                                otherKeys={visibleOther}
                                filters={apiFilters}
                                swimlaneBy={swimlaneBy}
                                onSwimlaneByChange={setSwimlaneBy}
                                blockedStatus={(statusKey, other) => !!dragged && !acceptsIssue(dragged, { statusKey, other }, draggedSteps)}
                                members={members}
                                membersTruncated={membersTruncated}
                                agents={agents}
                                projects={projects}
                                cardProperties={cardProperties}
                                statusName={statusName}
                                statusColor={statusColor}
                                onQuickCreate={projectArchived ? undefined : preset => setCreating(preset)}
                                restoreMenuFocus={restoreMenuFocus}
                              />
                            </Suspense>
                          ) : (
                            showColumns(dragged)
                          )}
                        </BoardScrollContainer>
                      );
                    }}
                  </Board>
                )}
              </IssueList>
            )}
          </IssueFamilyProvider>
        </IssueKeyboardFocusContext.Provider>
      </IssuePeekContext.Provider>
      </IssueMenuContext.Provider>
    )}
    <IssueSurfaceOverlays
      projectId={projectId}
      fixedProject={projectId ? getProject(projectId) : undefined}
      statuses={statuses}
      statusName={statusName}
      statusColor={statusColor}
      workflows={workflows}
      issueTypes={issueTypes}
      projects={projects}
      members={members}
      membersTruncated={membersTruncated}
      agents={agents}
      squads={squads}
      visibleIssueIds={visibleIssueIds}
      stepsFor={stepsFor}
      destinations={destinations}
      triageStatuses={triageStatuses}
      menuRequest={menuRequest}
      menuIssue={menuIssue}
      menuDialog={menuDialog}
      onDismissMenu={() => setMenuRequest(null)}
      onOpenDialog={next => setMenuDialog(next)}
      onCloseDialog={() => setMenuDialog(null)}
      onCreateSubtask={onCreateSubtask}
      onMove={onMove}
      onUpdateField={onUpdateField}
      onAssign={onAssign}
      onCopyLink={onCopyLink}
      onDelete={onQuickDelete}
      onRefusal={setRefusal}
      onRunQuickAction={onRunQuickAction}
      peekIssueId={peekIssueId}
      onSelectPeekIssue={selectPeekIssue}
      onClosePeek={() => setPeekIssueId(null)}
      issueStartDialog={issueStart.dialog}
      quickActionDialog={quickActionRunner.dialog}
      triageMode={triageMode}
      focusedIssue={triageTarget}
      onCloseTriage={closeTriage}
      creating={creating}
      onCloseCreate={() => setCreating(null)}
      deletingTarget={deletingTarget}
      deletePending={deleteIssue.isPending}
      deleteError={deleteIssue.isError ? errorMessage(deleteIssue.error) : undefined}
      onCancelDelete={() => { deleteIssue.reset(); setDeletingTarget(null); }}
      onConfirmDelete={target => {
        void deleteIssue.mutateAsync(target.id).then(() => {
          purgeLive(scope => scope.kind === "issue" && scope.id === target.id);
          setDeletingTarget(null);
        }, () => undefined);
      }}
      pendingMove={pendingMove}
      pendingMemberDeparted={pendingMemberDeparted}
      onClosePendingMove={() => setPendingMove(undefined)}
      onConfirmPendingMove={(moveToConfirm, delivery) => {
        setPendingMove(undefined);
        void send(moveToConfirm.issue, moveToConfirm.target, { memberId: moveToConfirm.memberId, delivery });
      }}
    />
  </section>;
  return projectId === undefined
    ? <TasksShell activeSection={preset ?? "all"} activeViewId={activeSavedView?.id}>{surface}</TasksShell>
    : surface;
}
