"use client";

import {
  invalidateIssueReviewState, type IssueReview,
  boardColumnQueryOptions, handoffTarget, membersQueryOptions, projectQueryOptions,
  projectsQueryOptions, resolveIssueWorkflow, statusesQueryOptions, useMoveIssueMutation, useUpdateIssueMutation,
  workflowsQueryOptions, type BoardColumnFilters, type CreateIssueInput, type Issue, type IssueList as IssuePage,
  type ReviewDeliveryInput, type WorkflowStep,
} from "@baton/core";
import { Button, Callout, ConfirmDialog, Field, Textarea, Icon, IconButton, Menu, SegmentedControl } from "@baton/ui";
import { useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useWorkspaceAgents } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useOnboardingGuide, useWorkspaceSetupGuideRenderer } from "../platform/onboarding-guide";
import { useWorkspace } from "../platform/workspace-guard";
import { useAuth } from "../platform/auth-context";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { Board } from "./board";
import { BoardColumn } from "./board-column";
import { BoardSwimlanes } from "./board-swimlanes";
import { CreateIssueDialog } from "./create-issue-dialog";
import { acceptsIssue, planDrop, plannedPosition } from "./drop-plan";
import { GanttView } from "./gantt-view";
import { HandoffConfirm } from "./handoff-confirm";
import type { MoveTarget } from "./issue-card";
import { memberName } from "./issue-display";
import { IssueFamilyProvider } from "./issue-family-context";
import { IssueFilters } from "./issue-filters";
import { IssuePeekContext, IssuePeekDrawer } from "./issue-peek-drawer";
import { IssueQuickTriageDialog } from "./issue-quick-triage-dialog";
import { useIssueViewMenu } from "./issue-view-menu";
import { IssueList } from "./issue-list";
import { useIssueView } from "./issue-view-provider";
import { IssueKeyboardFocusContext, useIssueKeyboardTriage } from "./use-issue-keyboard-triage";
import { useWorkspaceIssueTypes } from "./use-issue-types";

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

function BoardScrollContainer({ layoutKey, children }: { layoutKey: string; children: ReactNode }) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  const [scrollState, setScrollState] = useState({ left: false, right: false });

  useEffect(() => {
    const el = scrollerRef.current;
    if (!el) return;
    const update = () => {
      const left = el.scrollLeft > 2;
      const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 2;
      setScrollState(previous => (previous.left === left && previous.right === right ? previous : { left, right }));
    };
    update();
    el.addEventListener("scroll", update, { passive: true });
    window.addEventListener("resize", update);
    const observer = typeof ResizeObserver !== "undefined" ? new ResizeObserver(update) : null;
    observer?.observe(el);
    for (const child of Array.from(el.children)) observer?.observe(child);
    return () => {
      el.removeEventListener("scroll", update);
      window.removeEventListener("resize", update);
      observer?.disconnect();
    };
  }, [layoutKey]);

  function scrollByDirection(direction: -1 | 1) {
    const el = scrollerRef.current;
    if (!el) return;
    const step = Math.max(280, Math.round(el.clientWidth * 0.65));
    if (typeof el.scrollBy === "function") {
      el.scrollBy({ left: direction * step, behavior: "smooth" });
    } else {
      el.scrollLeft += direction * step;
    }
  }

  return (
    <div className="relative min-w-0">
      <div ref={scrollerRef} data-board-scroller className="grid min-w-0 content-start gap-4 overflow-x-auto pb-2">
        {children}
      </div>
      {scrollState.left && (
        <>
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 left-0 z-10 w-10 bg-linear-to-r from-canvas via-canvas/75 to-transparent"
          />
          <IconButton
            variant="secondary"
            size="sm"
            aria-label={t("issueBoardScrollLeft")}
            title={t("issueBoardScrollLeft")}
            onClick={() => scrollByDirection(-1)}
            className="absolute top-3 left-1.5 z-20 rounded-full! shadow-(--shadow-popover)"
          >
            <Icon className="size-3.5 shrink-0"><path d="m15 18-6-6 6-6" /></Icon>
          </IconButton>
        </>
      )}
      {scrollState.right && (
        <>
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 right-0 z-10 w-10 bg-linear-to-l from-canvas via-canvas/75 to-transparent"
          />
          <IconButton
            variant="secondary"
            size="sm"
            aria-label={t("issueBoardScrollRight")}
            title={t("issueBoardScrollRight")}
            onClick={() => scrollByDirection(1)}
            className="absolute top-3 right-1.5 z-20 rounded-full! shadow-(--shadow-popover)"
          >
            <Icon className="size-3.5 shrink-0"><path d="m9 18 6-6-6-6" /></Icon>
          </IconButton>
        </>
      )}
    </div>
  );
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
  const state = useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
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
  const { id: wsId, role } = useWorkspace();
  const {me}=useAuth();
  const [decision,setDecision]=useState<{round:IssueReview; forward:boolean; back:string}>();
  const [reason,setReason]=useState("");
  const [signing,setSigning]=useState(false);
  const client = useQueryClient();
  const {
    view, hiddenColumns, collapsedColumns, filters: scopedFilters,
    setView, setFilters, toggleColumn, toggleCollapsedColumn,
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
  const swimlane = view === "swimlane";
  const gantt = view === "gantt";
  const statusesQuery = useQuery(statusesQueryOptions(api, wsId));
  const projectsQuery = useQuery(projectsQueryOptions(api, wsId));
  const fixedQuery = useQuery({ ...projectQueryOptions(api, wsId, projectId ?? ""), enabled: !!projectId });
  const workflowsQuery = useQuery(workflowsQueryOptions(api, wsId));
  const issueTypesQuery = useWorkspaceIssueTypes();
  const issueTypes = issueTypesQuery.data?.issueTypes;
  const membersQuery = useQuery(membersQueryOptions(api, wsId));
  const agentQuery = useWorkspaceAgents();
  const agents = agentQuery.data?.agents;
  const move = useMoveIssueMutation(api, wsId);
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const { dismissed } = useOnboardingGuide();
  const SetupGuide = useWorkspaceSetupGuideRenderer();
  const showSetupGuide = projectId === undefined && !dismissed[wsId] && SetupGuide !== null;
  const [creating, setCreating] = useState<CreateDialogPreset | null>(null);
  const [peekIssueId, setPeekIssueId] = useState<string | null>(null);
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
  const workflowKeys = (() => {
    if (!steps) return [];
    const baseKeys = steps.map(step => step.statusKey);
    if (filters.typeKey || !workflows || !issueTypes) return baseKeys;
    const baseSet = new Set(baseKeys);
    const extraList: string[] = [];
    const extraSeen = new Set<string>();
    for (const issueType of issueTypes) {
      if (issueType.workflowId === null) continue;
      const bound = workflows.find(workflow => workflow.id === issueType.workflowId);
      if (!bound) continue;
      const sortedSteps = [...bound.steps].sort((a, b) => a.position - b.position);
      for (const step of sortedSteps) {
        if (!baseSet.has(step.statusKey) && !extraSeen.has(step.statusKey)) {
          extraSeen.add(step.statusKey);
          extraList.push(step.statusKey);
        }
      }
    }
    if (extraList.length === 0) return baseKeys;
    const statusOrder = new Map(statuses.map((status, idx) => [status.key, idx]));
    extraList.sort((left, right) => {
      const leftIdx = statusOrder.get(left);
      const rightIdx = statusOrder.get(right);
      if (leftIdx !== undefined && rightIdx !== undefined) return leftIdx - rightIdx;
      return 0;
    });
    const headExtras = extraList.filter(key => key === "backlog");
    const middleExtras = extraList.filter(key => key !== "backlog");
    const tailIndex = baseKeys.findIndex(key => {
      if (key === "blocked" || key === "done" || key === "cancelled") return true;
      const category = statuses.find(status => status.key === key)?.category;
      return category === "done" || category === "closed";
    });
    if (tailIndex < 0) return [...headExtras, ...baseKeys, ...middleExtras];
    return [...headExtras, ...baseKeys.slice(0, tailIndex), ...middleExtras, ...baseKeys.slice(tailIndex)];
  })();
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
  const findIssueById = (id: string): Issue | undefined => {
    for (const key of keys) {
      const found = cardsIn(key)?.find(card => card.id === id);
      if (found) return found;
    }
    return undefined;
  };
  const { focusedIssueId, focusedIssue, triageMode, closeTriage } = useIssueKeyboardTriage({
    rootRef: root,
    findIssueById,
    onOpenCreate: () => setCreating({}),
    onTogglePeek: issue => setPeekIssueId(current => (current === issue.id ? null : issue.id)),
  });
  const peekContextValue = useMemo(
    () => ({
      peekIssueId,
      openPeek: (id: string) => setPeekIssueId(id),
      closePeek: () => setPeekIssueId(null),
    }),
    [peekIssueId],
  );
  const visibleListIdsRaw = useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => {
      if (!list) return "";
      const ids: string[] = [];
      for (const key of [...visibleWorkflow, ...visibleOther]) {
        for (const item of cardsIn(key) ?? []) ids.push(item.id);
      }
      return ids.join("\t");
    },
    () => "",
  );
  const visibleListIds = useMemo(
    () => (visibleListIdsRaw ? visibleListIdsRaw.split("\t") : []),
    [visibleListIdsRaw],
  );
  const filterResetKey = JSON.stringify({
    projectId: effectiveProject ?? "",
    selected,
    columnFilters,
    search: search ?? "",
    hiddenColumns,
  });
  useSyncExternalStore(
    onChange => cache.subscribe(event => {
      if (event.type === "updated" || event.type === "removed") onChange();
    }),
    () => {
      if (!focusedIssueId) return "";
      const current = findIssueById(focusedIssueId);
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
      if (!swimlane) {
        const index = card && Array.from(card.parentElement?.children ?? []).indexOf(card);
        if (expected && index !== null && cardsIn(expected)?.[index]?.id !== request.issueId) return;
      }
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
    if (current.statusKey === "in_review" && target.statusKey !== current.statusKey &&
        !issueSteps?.find(step => step.statusKey === current.statusKey)?.requiresReview) {
      try {
        const history = await api.listIssueReviews(current.id);
        const round = history.reviews.find(r => r.automatic && r.state === "pending");
        if (round) {
          if (round.reviewerId !== me.user.id && role !== "admin" && role !== "owner") {
            setRefusal(t("reviewRequiredError"));
            return;
          }
          const from = issueSteps?.find(step => step.statusKey === current.statusKey);
          const to = issueSteps?.find(step => step.statusKey === target.statusKey);
          const forward = from && to ? to.position > from.position : target.statusKey === round.nextStatusKey;
          setRefusal(undefined);
          setReason("");
          setDecision({round, forward, back:round.backStatusKey ?? target.statusKey});
          return;
        }
      } catch (cause) {
        setRefusal(errorMessage(cause));
        return;
      }
    }
    const handler = handoffTarget(current, target.statusKey, issueSteps, {
      memberIds,
      hasScopedWorkflow: issueResolved.isScoped,
    });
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
    const candidates = [...new Set([...workflowKeys, ...(issueSteps?.map(step => step.statusKey) ?? [])])];
    return candidates.filter(statusKey => statusKey !== issue.statusKey && acceptsIssue(issue, { statusKey }, issueSteps));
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
    {decision && <ConfirmDialog title={t(decision.forward ? "reviewApprove" : "reviewReturn")} cancelLabel={t("cancel")}
      pending={signing} confirmDisabled={!decision.forward && !reason.trim()} error={refusal}
      onClose={() => setDecision(undefined)} onConfirm={async () => {
        setSigning(true);
        try {
          await api.decideIssueReview(decision.round.issueId,decision.round.id,{
            state:decision.forward ? "approved" : "returned", reason,
            backStatusKey:decision.forward ? undefined : decision.back,
          });
          await invalidateIssueReviewState(client,wsId,decision.round.issueId);
          setDecision(undefined);
        } catch (cause) {setRefusal(errorMessage(cause));}
        finally {setSigning(false);}
      }}>
      <p>{t("reviewVersion",{round:decision.round.round})} · {decision.round.delivery}</p>
      {!decision.forward && <Field label={t("reviewReason")}>{props => <Textarea {...props} value={reason} onChange={e => setReason(e.target.value)} />}</Field>}
    </ConfirmDialog>}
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
          {keys.length > 0 && <div data-column-menu>
            <Menu label={t("issueColumns")} triggerClassName={toolbarTrigger} panelClassName="end-0 w-48"
              items={keys.map(key => ({
                id: key, label: statusName(key), checked: !hiddenColumns.includes(key), onSelect: () => toggleColumn(key),
              }))} />
          </div>}
          <SegmentedControl label={t("issueViewChoice")} value={view} onChange={setView} options={[
            { value: "board", label: t("issueBoardView") },
            { value: "swimlane", label: t("issueSwimlaneView") },
            { value: "list", label: t("issueListView") },
            { value: "gantt", label: t("issueGanttView") },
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
    {steps && visibleWorkflow.length === 0 && visibleOther.length === 0 &&
      <p className="rounded-panel border border-dashed border-divider px-4 py-6 text-center text-control text-muted">{t("issueNoColumns")}</p>}
    {steps && (
      <IssuePeekContext.Provider value={peekContextValue}>
        <IssueKeyboardFocusContext.Provider value={focusedIssueId}>
          <IssueFamilyProvider statusKeys={keys} columnQueryKey={columnKey}>
            {list ? (
              <IssueList
                filterResetKey={filterResetKey}
                visibleIssueIds={visibleListIds}
                statuses={statuses}
                statusName={statusName}
                members={members ?? []}
                agents={agents}
                projects={projects}
              >
                {showColumns(null)}
              </IssueList>
            ) : gantt ? (
              <GanttView
                statusKeys={[...visibleWorkflow, ...visibleOther]}
                filters={apiFilters}
                statuses={statuses}
                statusName={statusName}
                members={members}
                membersTruncated={membersTruncated}
                agents={agents}
              />
            ) : (
              <Board statusName={statusName} onMove={onMove} dropPosition={dropPosition}>
                {dragged => {
                  const draggedSteps: readonly WorkflowStep[] | null = dragged ? stepsFor(dragged) : null;
                  return (
                    <BoardScrollContainer layoutKey={`${view}|${visibleWorkflow.join(",")}|${visibleOther.join(",")}|${collapsedColumns.join(",")}`}>
                      {swimlane ? (
                        <BoardSwimlanes
                          workflowKeys={visibleWorkflow}
                          otherKeys={visibleOther}
                          filters={apiFilters}
                          blockedStatus={(statusKey, other) => !!dragged && !acceptsIssue(dragged, { statusKey, other }, draggedSteps)}
                          members={members}
                          membersTruncated={membersTruncated}
                          agents={agents}
                          statusName={statusName}
                          statusColor={statusColor}
                          destinations={destinations}
                          onMove={onMove}
                          restoreMenuFocus={restoreMenuFocus}
                        />
                      ) : (
                        showColumns(dragged)
                      )}
                    </BoardScrollContainer>
                  );
                }}
              </Board>
            )}
          </IssueFamilyProvider>
        </IssueKeyboardFocusContext.Provider>
      </IssuePeekContext.Provider>
    )}
    {peekIssueId && (
      <IssuePeekDrawer
        issueRef={peekIssueId}
        statuses={statuses}
        statusName={statusName}
        workflows={workflows}
        issueTypes={issueTypes}
        projects={projects}
        members={members}
        membersTruncated={membersTruncated}
        agents={agents}
        onClose={() => setPeekIssueId(null)}
      />
    )}
    {triageMode && focusedIssue && (
      <IssueQuickTriageDialog
        key={`${triageMode}:${focusedIssue.id}`}
        mode={triageMode}
        issue={focusedIssue}
        destinations={destinations(focusedIssue)}
        statusName={statusName}
        statusColor={statusColor}
        members={members}
        membersTruncated={membersTruncated}
        agents={agents}
        onMove={onMove}
        onClose={closeTriage}
      />
    )}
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
