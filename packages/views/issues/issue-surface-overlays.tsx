import type {
  ActorInput,
  Agent,
  Issue,
  IssueType,
  Member,
  Project,
  ProjectListItem,
  QuickAction,
  ReviewDeliveryInput,
  Squad,
  Status,
  UpdateIssueInput,
  Workflow,
  WorkflowStep,
} from "@baton/core";
import { ConfirmDialog } from "@baton/ui";
import { lazy, Suspense, type ReactNode } from "react";
import { t } from "../i18n";
import { OverlayLoading } from "../shared/load-feedback";
import { HandoffConfirm } from "./handoff-confirm";
import type { CreateDialogPreset } from "./issue-board-columns";
import type { MoveTarget } from "./issue-card";
import type { IssueMenuDialog } from "./issue-context-menu";
import type { IssueMenuRequest } from "./issue-context-menu-trigger";
import { memberName } from "./issue-display";
import type { IssueQuickTriageMode } from "./issue-quick-triage-dialog";

const CreateIssueDialog = lazy(() =>
  import("./create-issue-dialog").then(({ CreateIssueDialog }) => ({ default: CreateIssueDialog })),
);
const IssuePeekDrawer = lazy(() =>
  import("./issue-peek-drawer").then(({ IssuePeekDrawer }) => ({ default: IssuePeekDrawer })),
);
const IssueQuickTriageDialog = lazy(() =>
  import("./issue-quick-triage-dialog").then(({ IssueQuickTriageDialog }) => ({ default: IssueQuickTriageDialog })),
);
const IssueContextMenuHost = lazy(() =>
  import("./issue-context-menu").then(({ IssueContextMenuHost }) => ({ default: IssueContextMenuHost })),
);

export type PendingMove = { issue: Issue; target: MoveTarget; memberId: string; requiresReview: boolean };

export function IssueSurfaceOverlays({
  projectId,
  fixedProject,
  statuses,
  statusName,
  statusColor,
  workflows,
  issueTypes,
  projects,
  members,
  membersTruncated,
  agents,
  squads,
  visibleIssueIds,
  stepsFor,
  destinations,
  triageStatuses,
  menuRequest,
  menuIssue,
  menuDialog,
  onDismissMenu,
  onOpenDialog,
  onCloseDialog,
  onCreateSubtask,
  onMove,
  onUpdateField,
  onAssign,
  onCopyLink,
  onDelete,
  onRefusal,
  onRunQuickAction,
  peekIssueId,
  onSelectPeekIssue,
  onClosePeek,
  issueStartDialog,
  quickActionDialog,
  triageMode,
  focusedIssue,
  onCloseTriage,
  creating,
  onCloseCreate,
  deletingTarget,
  deletePending,
  deleteError,
  onCancelDelete,
  onConfirmDelete,
  pendingMove,
  pendingMemberDeparted,
  onClosePendingMove,
  onConfirmPendingMove,
}: {
  projectId?: string;
  fixedProject?: Project | ProjectListItem;
  statuses: readonly Status[];
  statusName: (key: string) => string;
  statusColor: (key: string) => string | undefined;
  workflows?: readonly Workflow[];
  issueTypes?: readonly IssueType[];
  projects: readonly ProjectListItem[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  visibleIssueIds: readonly string[];
  stepsFor: (issue: Issue) => readonly WorkflowStep[] | null;
  destinations: (issue: Issue) => string[];
  triageStatuses: (issue: Issue) => string[];
  menuRequest: (IssueMenuRequest & { seq: number }) | null;
  menuIssue?: Issue;
  menuDialog: IssueMenuDialog | null;
  onDismissMenu: () => void;
  onOpenDialog: (dialog: IssueMenuDialog) => void;
  onCloseDialog: () => void;
  onCreateSubtask: (issue: Issue) => void;
  onMove: (issue: Issue, target: MoveTarget) => void;
  onUpdateField: (issue: Issue, input: UpdateIssueInput) => void;
  onAssign: (issue: Issue, assignee: ActorInput | null) => void;
  onCopyLink: (issue: Issue, withTitle?: boolean) => void;
  onDelete: (issue: Issue) => void;
  onRefusal: (message: string | undefined) => void;
  onRunQuickAction: (issue: Issue, action: QuickAction) => void;
  peekIssueId: string | null;
  onSelectPeekIssue: (id: string) => void;
  onClosePeek: () => void;
  issueStartDialog: ReactNode;
  quickActionDialog: ReactNode;
  triageMode: IssueQuickTriageMode | null;
  focusedIssue?: Issue;
  onCloseTriage: () => void;
  creating: CreateDialogPreset | null;
  onCloseCreate: () => void;
  deletingTarget: Issue | null;
  deletePending: boolean;
  deleteError?: string;
  onCancelDelete: () => void;
  onConfirmDelete: (issue: Issue) => void;
  pendingMove?: PendingMove;
  pendingMemberDeparted: boolean;
  onClosePendingMove: () => void;
  onConfirmPendingMove: (move: PendingMove, delivery?: ReviewDeliveryInput) => void;
}) {
  return (
    <>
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
            onDismissMenu={onDismissMenu}
            onOpenDialog={onOpenDialog}
            onCloseDialog={onCloseDialog}
            onCreateSubtask={onCreateSubtask}
            onMove={onMove}
            onUpdateField={onUpdateField}
            onAssign={onAssign}
            onCopyLink={onCopyLink}
            onDelete={onDelete}
            onRefusal={onRefusal}
            onRunQuickAction={onRunQuickAction}
          />
        </Suspense>
      )}
      {peekIssueId && (
        <Suspense fallback={<OverlayLoading />}>
          <IssuePeekDrawer
            issueRef={peekIssueId}
            issueIds={visibleIssueIds}
            onSelectIssue={onSelectPeekIssue}
            statuses={statuses}
            statusName={statusName}
            workflows={workflows}
            issueTypes={issueTypes}
            projects={projects}
            members={members}
            membersTruncated={membersTruncated}
            agents={agents}
            onClose={onClosePeek}
          />
        </Suspense>
      )}
      {issueStartDialog}
      {quickActionDialog}
      {triageMode && focusedIssue && (
        <Suspense fallback={<OverlayLoading />}>
          <IssueQuickTriageDialog
            key={`${triageMode}:${focusedIssue.id}`}
            mode={triageMode}
            issue={focusedIssue}
            statusOptions={triageStatuses(focusedIssue)}
            statuses={statuses}
            statusName={statusName}
            statusColor={statusColor}
            members={members}
            membersTruncated={membersTruncated}
            agents={agents}
            onMove={onMove}
            onClose={onCloseTriage}
          />
        </Suspense>
      )}
      {creating && (
        <Suspense fallback={<OverlayLoading />}>
          <CreateIssueDialog
            initialProjectId={creating.initialProjectId ?? projectId}
            fixedProject={fixedProject}
            initialStatusKey={creating.initialStatusKey}
            initialPriority={creating.initialPriority}
            initialParent={creating.initialParent}
            initialAssignee={creating.initialAssignee}
            initialTitle={creating.initialTitle}
            initialDescription={creating.initialDescription}
            workflows={workflows}
            projects={projects}
            members={members}
            membersTruncated={membersTruncated}
            statusName={statusName}
            onClose={onCloseCreate}
          />
        </Suspense>
      )}
      {deletingTarget && (
        <ConfirmDialog
          title={t("issueConfirmDelete")}
          cancelLabel={t("cancel")}
          pending={deletePending}
          error={deleteError}
          onClose={onCancelDelete}
          onConfirm={() => onConfirmDelete(deletingTarget)}
        >
          <p>{t("issueDeleteWarning")}</p>
        </ConfirmDialog>
      )}
      {pendingMove && !pendingMemberDeparted && (
        <HandoffConfirm
          member={members ? memberName(pendingMove.memberId, members, membersTruncated) : t("issueConfiguredHandler")}
          status={statusName(pendingMove.target.statusKey)}
          reviewIssueId={pendingMove.requiresReview ? pendingMove.issue.id : undefined}
          onClose={onClosePendingMove}
          onConfirm={delivery => onConfirmPendingMove(pendingMove, delivery)}
        />
      )}
    </>
  );
}
