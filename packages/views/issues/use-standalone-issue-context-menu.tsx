import {
  handoffTarget,
  paths,
  resolveIssueWorkflow,
  useDeleteIssueMutation,
  useMoveIssueMutation,
  useUpdateIssueMutation,
  type ActorInput,
  type Agent,
  type Issue,
  type Member,
  type ProjectListItem,
  type QuickAction,
  type ReviewDeliveryInput,
  type Squad,
  type Status,
  type UpdateIssueInput,
  type Workflow,
} from "@baton/core";
import { Button, Callout, ConfirmDialog, useCopy } from "@baton/ui";
import { lazy, Suspense, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { useWorkspaceAssigneePicks } from "../shared/issue-view-provider";
import { CreateIssueDialog } from "./create-issue-dialog";
import { acceptsIssue } from "./drop-plan";
import { HandoffConfirm } from "./handoff-confirm";
import type { MoveTarget } from "./issue-card";
import type { IssueMenuDialog } from "./issue-context-menu";
import type { IssueMenuRequest } from "./issue-context-menu-trigger";
import { memberName } from "./issue-display";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { useDeliveryMoveConfirmation } from "./use-delivery-move-confirmation";
import { useWorkspaceIssueTypes } from "./use-issue-types";
import { useQuickActionRunner } from "./use-quick-action-runner";

const IssueContextMenuHost = lazy(() =>
  import("./issue-context-menu").then(({ IssueContextMenuHost }) => ({ default: IssueContextMenuHost })),
);

/**
 * Provides full right-click / button IssueContextMenu support for issue lists outside
 * `IssuesPage` (such as My Issues and Sub-Issues) without duplicating menu wiring.
 */
export function useStandaloneIssueContextMenu({
  issues,
  statuses,
  statusName,
  workflows,
  projects = [],
  members,
  membersTruncated,
  agents,
  squads,
  onOpen,
}: {
  issues: readonly Issue[];
  statuses: readonly Status[];
  statusName: (key: string) => string;
  workflows?: readonly Workflow[];
  projects?: readonly ProjectListItem[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  onOpen?: () => void;
}) {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const { recordPick } = useWorkspaceAssigneePicks();
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const moveIssue = useMoveIssueMutation(api, wsId);
  const removeIssue = useDeleteIssueMutation(api, wsId);

  const menuSeq = useRef(0);
  const [menuRequest, setMenuRequest] = useState<(IssueMenuRequest & { seq: number }) | null>(null);
  const [menuDialog, setMenuDialog] = useState<IssueMenuDialog | null>(null);
  const [subtaskParent, setSubtaskParent] = useState<Issue | null>(null);
  const [deletingTarget, setDeletingTarget] = useState<Issue | null>(null);
  const [pendingMove, setPendingMove] = useState<{ issue: Issue; statusKey: string; memberId: string; requiresReview: boolean }>();
  const [refusal, setRefusal] = useState<string>();
  const [toastNotice, setToastNotice] = useState<string>();

  const issueTypes = useWorkspaceIssueTypes(Boolean(menuRequest || menuDialog || subtaskParent)).data?.issueTypes;

  const issueStart = useIssueStartConfirmation(statuses, agents, squads);
  const quickActionRunner = useQuickActionRunner(statuses, agents, squads);
  const reviewMove = useDeliveryMoveConfirmation(setRefusal);

  const memberIds = useMemo(
    () => (members && !membersTruncated ? new Set(members.map(item => item.userId)) : undefined),
    [members, membersTruncated],
  );
  const pendingMemberDeparted = Boolean(pendingMove && memberIds?.has(pendingMove.memberId) === false);

  const getProject = (id: string | null) => (id ? projects.find(project => project.id === id) : undefined);
  const resolveFor = (issue: Issue) => resolveIssueWorkflow({ ...issue, project: getProject(issue.projectId) }, workflows, issueTypes);
  const stepsFor = (issue: Issue) => resolveFor(issue).steps;

  const destinations = (issue: Issue) => {
    const issueSteps = stepsFor(issue);
    const candidates = issueSteps?.length
      ? [...new Set(issueSteps.map(step => step.statusKey))]
      : statuses.map(status => status.key);
    return candidates.filter(statusKey => statusKey !== issue.statusKey && acceptsIssue(issue, { statusKey }, issueSteps));
  };

  async function commitMove(issue: Issue, statusKey: string, confirmed: {
    memberId?: string;
    delivery?: ReviewDeliveryInput;
    backlog?: { deferStart?: true };
  } = {}) {
    setRefusal(undefined);
    const resolved = resolveFor(issue);
    const issueSteps = resolved.steps;
    const confirmation = reviewMove.checkMove(issue, statusKey, issueSteps);
    if (confirmation && await confirmation) return;
    const requiresReview = Boolean(issueSteps?.find(step => step.statusKey === statusKey)?.requiresReview);
    const targetHandler = handoffTarget(issue, statusKey, issueSteps, {
      memberIds,
      hasScopedWorkflow: resolved.isScoped || requiresReview,
    });
    if (targetHandler && (targetHandler.id !== confirmed.memberId || (requiresReview && !confirmed.delivery))) {
      setPendingMove({
        issue,
        statusKey,
        memberId: targetHandler.id,
        requiresReview,
      });
      return;
    }
    if (!targetHandler && !confirmed.memberId && !confirmed.backlog &&
      issueStart.confirmBacklogExit([{ issue, workflow: resolved }], statusKey,
        deferStart => { void commitMove(issue, statusKey, { backlog: { deferStart } }); })) return;
    try {
      await moveIssue.mutateAsync({
        id: issue.id,
        input: { statusKey, beforeId: null, afterId: null, ...confirmed.delivery, ...confirmed.backlog },
      });
    } catch (cause) {
      setRefusal(errorMessage(cause));
    }
  }

  function onMove(issue: Issue, target: MoveTarget) {
    if (target.statusKey === issue.statusKey) return;
    const resolved = resolveFor(issue);
    if (!acceptsIssue(issue, target, resolved.steps)) return;
    void commitMove(issue, target.statusKey);
  }

  function onUpdateField(issue: Issue, input: UpdateIssueInput) {
    setRefusal(undefined);
    void updateIssue.mutateAsync({ id: issue.id, input }).catch(cause => setRefusal(errorMessage(cause)));
  }

  function onAssign(issue: Issue, assignee: ActorInput | null) {
    setRefusal(undefined);
    issueStart.confirmAssignment([issue], assignee, statusKey => {
      if (assignee) recordPick(assignee);
      void updateIssue.mutateAsync({
        id: issue.id,
        input: { assignee, ...(statusKey && { statusKey }) },
      }).catch(cause => setRefusal(errorMessage(cause)));
    });
  }

  function onCopyLink(issue: Issue, withTitle = false) {
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    const url = `${base}${paths.issue(slug, issue.identifier)}`;
    const text = withTitle ? `[${issue.identifier} ${issue.title}](${url})` : url;
    void copy(text).then(ok => {
      if (ok) setToastNotice(t(withTitle ? "issueCardTitleLinkCopied" : "issueCardLinkCopied", { identifier: issue.identifier }));
    });
  }

  function onRunQuickAction(issue: Issue, action: QuickAction) {
    quickActionRunner.run(issue, resolveFor(issue), action, {
      onDone: message => {
        setRefusal(undefined);
        setToastNotice(message);
      },
      onError: cause => setRefusal(errorMessage(cause)),
    });
  }

  const onOpenRef = useRef(onOpen);
  onOpenRef.current = onOpen;

  const contextValue = useMemo(() => ({
    activeId: menuRequest?.anchor.menuId,
    open: (request: IssueMenuRequest) => {
      onOpenRef.current?.();
      menuSeq.current += 1;
      setMenuRequest({ ...request, seq: menuSeq.current });
    },
    close: () => setMenuRequest(null),
  }), [menuRequest?.anchor.menuId]);

  const menuIssue = menuRequest ? issues.find(item => item.id === menuRequest.issueId) : undefined;

  const notices = (
    <>
      {toastNotice && (
        <Callout tone="info" role="status">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p>{toastNotice}</p>
            <Button variant="ghost" size="sm" onClick={() => setToastNotice(undefined)}>{t("close")}</Button>
          </div>
        </Callout>
      )}
      {refusal && (
        <Callout tone="warning" role="alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p>{refusal}</p>
            <Button variant="ghost" size="sm" onClick={() => setRefusal(undefined)}>{t("close")}</Button>
          </div>
        </Callout>
      )}
    </>
  );

  const overlays = (
    <>
      {reviewMove.dialog}
      {issueStart.dialog}
      {quickActionRunner.dialog}
      {(menuRequest || menuDialog) && (
        <Suspense fallback={null}>
          <IssueContextMenuHost
            request={menuRequest}
            issue={menuIssue}
            dialog={menuDialog}
            steps={menuIssue ? stepsFor(menuIssue) : null}
            destinations={menuIssue ? destinations(menuIssue) : []}
            members={members}
            membersTruncated={membersTruncated}
            agents={agents}
            squads={squads}
            statusName={statusName}
            onDismissMenu={() => setMenuRequest(null)}
            onOpenDialog={next => setMenuDialog(next)}
            onCloseDialog={() => setMenuDialog(null)}
            onCreateSubtask={issue => setSubtaskParent(issue)}
            onMove={onMove}
            onUpdateField={onUpdateField}
            onAssign={onAssign}
            onCopyLink={onCopyLink}
            onDelete={issue => setDeletingTarget(issue)}
            onRefusal={message => setRefusal(message)}
            onRunQuickAction={onRunQuickAction}
          />
        </Suspense>
      )}
      {subtaskParent && (
        <CreateIssueDialog
          initialParent={subtaskParent.identifier}
          initialProjectId={subtaskParent.projectId ?? undefined}
          fixedProject={subtaskParent.projectId ? getProject(subtaskParent.projectId) : undefined}
          projects={projects}
          workflows={workflows}
          members={members}
          membersTruncated={membersTruncated}
          statusName={statusName}
          onClose={() => setSubtaskParent(null)}
        />
      )}
      {deletingTarget && (
        <ConfirmDialog
          title={t("issueConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={removeIssue.isPending}
          error={removeIssue.error ? errorMessage(removeIssue.error) : undefined}
          onClose={() => {
            removeIssue.reset();
            setDeletingTarget(null);
          }}
          onConfirm={() => {
            const target = deletingTarget;
            void removeIssue.mutateAsync(target.id).then(() => {
              setDeletingTarget(null);
            }).catch(() => undefined);
          }}
        >
          <p>{t("issueDeleteWarning")}</p>
        </ConfirmDialog>
      )}
      {pendingMove && !pendingMemberDeparted && (
        <HandoffConfirm
          member={members ? memberName(pendingMove.memberId, members, membersTruncated) : t("issueConfiguredHandler")}
          status={statusName(pendingMove.statusKey)}
          reviewIssueId={pendingMove.requiresReview ? pendingMove.issue.id : undefined}
          onClose={() => setPendingMove(undefined)}
          onConfirm={delivery => {
            const move = pendingMove;
            setPendingMove(undefined);
            void commitMove(move.issue, move.statusKey, { memberId: move.memberId, delivery });
          }}
        />
      )}
    </>
  );

  return { contextValue, notices, overlays };
}
