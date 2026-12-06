import { ApiError, type Agent, type IssueDetail, type Member, type ProjectListItem, type ReviewDeliveryInput, type Squad, type Status } from "@baton/core";
import { Menu, PlusIcon } from "@baton/ui";
import { lazy, Suspense, useRef, useState, type ReactNode } from "react";
import { useIsGuest } from "../platform/workspace-guard";
import { t } from "../i18n";
import { LabelDot } from "../labels/label-chip";
import { useWorkspaceLabels } from "../labels/use-labels";
import { projectPriorities, projectPriorityLabel } from "../projects/project-display";
import { useWorkspaceSquads } from "../shared/actor-options";
import { AgentDispatchHealthHint, useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { AttachmentList } from "./attachment-list";
import { ReviewDeliveryConfirm } from "./handoff-confirm";
import { IssueAssigneeProperty } from "./issue-assignee-property";
import { IssueCustomProperties } from "./issue-custom-properties";
import { issueCreationText, IssueTime, memberName, SquadAssigneeBadge } from "./issue-display";
import { IssuePeerAsksSection } from "./issue-peer-asks-section";
import { IssueProperty, SavedIssueProperty, useFieldSave, type IssueSave } from "./issue-property-field";
import { IssueQuickActionsSection } from "./issue-quick-actions-section";
import { IssueRelations } from "./issue-relations";
import { SidebarSection } from "./issue-section";
import { IssueStatusProperty } from "./issue-status-property";
import { IssueWakeupsSection } from "./issue-wakeups-section";
import { useWorkspaceIssueTypes } from "./use-issue-types";

const IssueRunList = lazy(() => import("./issue-run-list"));
const IssueDateProperty = lazy(() => import("./issue-date-property").then(module => ({ default: module.IssueDateProperty })));
const IssueTypeFields = lazy(() => import("./issue-type-property").then(module => ({ default: module.IssueTypeFields })));
const IssueEnvironmentsSection = lazy(() => import("./issue-environments-section").then(module => ({ default: module.IssueEnvironmentsSection })));
const IssueDoneChecksSection = lazy(() => import("./issue-done-checks-section"));

const optionalProperties = ["priority", "type", "project", "labels", "dates"] as const;
type OptionalProperty = typeof optionalProperties[number];

function LabelsProperty({ issue, save, initialOpen, onDismiss }: {
  issue: IssueDetail; save: IssueSave; initialOpen: boolean; onDismiss?: (restoreFocus: boolean) => void;
}) {
  const query = useWorkspaceLabels();
  const field = useFieldSave();
  const [selected, setSelected] = useState<readonly string[]>();
  const current = selected ?? issue.labels.map(label => label.id);
  const workspaceLabels = query.data?.labels ?? [];
  // Keep labels the workspace list no longer has visible until the server drops them.
  const orphaned = issue.labels.filter(label => !workspaceLabels.some(item => item.id === label.id));
  const available = [...workspaceLabels, ...orphaned];
  const names = current.flatMap(id => {
    const label = available.find(item => item.id === id);
    return label ? [label.name] : [];
  });
  return <div className="grid gap-1"><IssueProperty label={t("labels")} value={current}
    display={names.join("、") || t("issueTypeFieldUnset")}
    decoration={issue.labels[0] && <LabelDot color={issue.labels[0].color} />}
    initialOpen={initialOpen} onDismiss={onDismiss} error={field.error}
    options={available.map(label => ({ id: label.id, label: label.name, disabled: field.pending }))}
    onSelect={id => {
      if (field.pending) return;
      const next = current.includes(id) ? current.filter(item => item !== id) : [...current, id];
      setSelected(next);
      void field.run(() => save({ labelIds: next })).finally(() => setSelected(undefined));
    }} />
    {query.isError && <LoadFeedback queries={[query]} />}
  </div>;
}

export function IssueSidebar({ issue, statuses, members, agents, squads: squadsProp, projects, membersReady, membersTruncated, projectsReady, lookupFeedback, apiBase, save, id = "issue-properties", className }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  projects: readonly ProjectListItem[];
  membersReady: boolean;
  membersTruncated?: boolean;
  projectsReady: boolean;
  lookupFeedback: ReactNode;
  apiBase: string;
  save: IssueSave;
  id?: string;
  className?: string;
}) {
  const [selectedProject, setSelectedProject] = useState("");
  const [needsDelivery, setNeedsDelivery] = useState(false);
  const projectField = useFieldSave(cause => {
    if (cause instanceof ApiError && cause.code === "review_required" &&
      (issue.statusKey === "done" || statuses.some(status => status.key === issue.statusKey && status.category === "done"))) {
      return t("reviewFinishedTransfer");
    }
    return errorMessage(cause);
  });
  const projectPending = projectField.pending || needsDelivery;
  function changeProject(id: string, delivery?: ReviewDeliveryInput) {
    setSelectedProject(id);
    void projectField.run(async () => {
      try {
        await save({ projectId: id || null, ...delivery });
        setNeedsDelivery(false);
      } catch (cause) {
        // The server resolves the destination step and rolls back a transfer that needs delivery.
        if (id && !delivery && cause instanceof ApiError && cause.field === "review_delivery") {
          setNeedsDelivery(true);
          return;
        }
        throw cause;
      }
    });
  }

  const squadQuery = useWorkspaceSquads(squadsProp === undefined);
  const squads = squadsProp ?? squadQuery.data?.squads;
  const workload = useAgentWorkload();
  const issueTypesQuery = useWorkspaceIssueTypes();
  const issueTypes = issueTypesQuery.data?.issueTypes;
  const defaultType = issueTypes?.find(type => type.key === "task");
  const showType = (issue.issueTypeKey ?? "task") !== "task" || Boolean(defaultType?.fields.length);
  const [requested, setRequested] = useState<OptionalProperty>();
  const addTrigger = useRef<HTMLButtonElement>(null);
  const [datesOpen, setDatesOpen] = useState(false);
  const properties = {
    priority: { label: t("projectPriority"), present: issue.priority !== "none", available: true },
    type: { label: t("issueTypeFieldLabel"), present: showType, available: !!issueTypes?.length },
    project: { label: t("projects"), present: !!issue.projectId, available: projectsReady },
    labels: { label: t("labels"), present: issue.labels.length > 0, available: true },
    dates: { label: t("issueDates"), present: !!(issue.startDate || issue.dueDate), available: true },
  } satisfies Record<OptionalProperty, { label: string; present: boolean; available: boolean }>;
  if (requested && properties[requested].present) setRequested(undefined);
  const show = (key: OptionalProperty) => properties[key].present || requested === key;
  const missing = optionalProperties.filter(key => !properties[key].present && (key !== "dates" || !datesOpen));
  function dismiss(key: OptionalProperty) {
    if (requested !== key) return undefined;
    return (restoreFocus: boolean) => {
      setRequested(current => current === key ? undefined : current);
      if (restoreFocus) addTrigger.current?.focus();
    };
  }
  const addItems = missing.map(key => ({
    id: key, label: properties[key].label, disabled: !properties[key].available,
    onSelect: (trigger: HTMLButtonElement) => {
      addTrigger.current = trigger;
      if (key === "dates") {
        setDatesOpen(true);
        setRequested(undefined);
      } else {
        setRequested(key);
      }
    },
  }));
  const projectValue = projectPending ? selectedProject : issue.projectId ?? "";
  // A guest's issues stay in their projects, and agents' tools stay with members.
  const guest = useIsGuest();
  const assigneeHealth = issue.assignee?.type === "agent" ? workload.get(issue.assignee.id) : undefined;
  const hasHealth = assigneeHealth && (assigneeHealth.machineName || assigneeHealth.cliKind ||
    assigneeHealth.configuredModel || assigneeHealth.lastRunStatus);
  return <aside id={id} tabIndex={-1} aria-label={t("issueFields")}
    className={`grid min-w-0 content-start gap-3 self-start rounded-panel border border-divider/80 bg-surface p-4 ${className ?? ""}`}>
    {lookupFeedback}
    <SidebarSection title={t("issueSidebarProperties")} borderTop={false}>
      <div className="grid gap-1">
        <IssueStatusProperty issue={issue} issueTypes={issueTypes} statuses={statuses} agents={agents} squads={squads}
          members={membersReady ? members : undefined} membersTruncated={membersTruncated} save={save} projectPending={projectPending} />
        <IssueAssigneeProperty issue={issue} statuses={statuses} members={membersReady ? members : undefined} membersTruncated={membersTruncated}
          agents={agents} squads={squads} workload={workload} save={save} />
        {issue.assignee?.type === "squad" && <SquadAssigneeBadge squadId={issue.assignee.id} squads={squads} agents={agents} />}
        <SavedIssueProperty label={t("issueOwnerLabel")} hint={t("issueOwnerHint")} value={issue.ownerId ?? ""} disabled={!membersReady}
          display={issue.ownerId ? memberName(issue.ownerId, membersReady ? members : undefined, membersTruncated) : t("issueOwnerUnset")}
          options={[{ id: "", label: t("issueOwnerUnset") }, ...members.map(member => ({
            id: member.userId, label: member.name, description: member.email,
          }))]} onSave={value => save({ ownerId: value || null })} />
        {show("priority") && <SavedIssueProperty label={properties.priority.label} value={issue.priority} display={projectPriorityLabel(issue.priority)}
          initialOpen={requested === "priority"} onDismiss={dismiss("priority")}
          options={Object.entries(projectPriorities).map(([value, label]) => ({ id: value, label: t(label) }))}
          onSave={async priority => {
            if (priority === "none" || priority === "urgent" || priority === "high" || priority === "medium" || priority === "low") {
              await save({ priority });
            }
          }} />}
        {issueTypes && show("type") && <Suspense fallback={null}>
          <IssueTypeFields issue={issue} issueTypes={issueTypes} save={save} initialOpen={requested === "type"} onDismiss={dismiss("type")} />
        </Suspense>}
        {show("project") && <IssueProperty label={properties.project.label} value={projectValue}
          display={projectValue ? projects.find(project => project.id === projectValue)?.name ?? t("issueUnknownProject") : t("issueNoProject")}
          disabled={!projectsReady || needsDelivery} loading={projectField.pending} error={needsDelivery ? undefined : projectField.error}
          initialOpen={requested === "project"} onDismiss={dismiss("project")}
          options={[...guest ? [] : [{ id: "", label: t("issueNoProject") }], ...projects.filter(project => !project.archivedAt || project.id === issue.projectId).map(project => ({ id: project.id, label: project.name }))]}
          onSelect={id => { if (id !== (issue.projectId ?? "")) changeProject(id); }} />}
        {show("labels") && <LabelsProperty issue={issue} save={save} initialOpen={requested === "labels"} onDismiss={dismiss("labels")} />}
        {(properties.dates.present || datesOpen) && <Suspense fallback={null}>
          <IssueDateProperty issue={issue} save={save} open={datesOpen} onOpenChange={setDatesOpen} />
        </Suspense>}
        {addItems.length > 0 && <Menu label={t("issueAddProperty")} align="end" items={addItems} triggerClassName="min-h-7 px-1.5 text-caption"
          icon={<span className="flex items-center gap-1.5"><PlusIcon />{t("issueAddProperty")}</span>} />}
        <IssueCustomProperties issue={issue} members={membersReady ? members : undefined} membersTruncated={membersTruncated} agents={agents} />
      </div>
    </SidebarSection>
    {needsDelivery && <ReviewDeliveryConfirm issueId={issue.id}
      explanation={t("reviewProjectTransfer", { project: projects.find(p => p.id === selectedProject)?.name ?? t("issueUnknownProject") })}
      pending={projectField.pending} error={projectField.error}
      onClose={() => {
        setNeedsDelivery(false);
        projectField.setError(undefined);
        dismiss("project")?.(false);
      }}
      onConfirm={delivery => changeProject(selectedProject, delivery)} />}
    {(!guest || issue.doneChecks.length > 0) && <Suspense fallback={null}>
      <IssueDoneChecksSection issue={issue} save={save} editable={!guest} />
    </Suspense>}
    {!guest && <IssueWakeupsSection issue={issue} agents={agents} members={members} squads={squads} statuses={statuses} />}
    {!guest && <Suspense fallback={<h3 className="border-t border-divider pt-3 text-control font-semibold text-muted">{t("runLogs")}</h3>}>
      <IssueRunList issueId={issue.id} issueIdentifier={issue.identifier} hasSubIssues={issue.subIssueCount > 0} agents={agents}>
        {hasHealth && <AgentDispatchHealthHint workload={assigneeHealth} showRunLink />}
      </IssueRunList>
    </Suspense>}
    <IssueRelations issue={issue} statuses={statuses} save={save} />
    {!guest && <IssueQuickActionsSection issue={issue} issueTypes={issueTypes} statuses={statuses} agents={agents} squads={squads} />}
    {!guest && <Suspense fallback={null}><IssueEnvironmentsSection issueId={issue.id} projectId={issue.projectId} /></Suspense>}
    {!guest && <IssuePeerAsksSection issueId={issue.id} agents={agents} />}
    <AttachmentList issueId={issue.id} apiBase={apiBase} />
    <footer className="grid gap-1 border-t border-divider pt-3 text-caption text-muted wrap-anywhere">
      <span>{issueCreationText(issue, membersReady ? members : undefined, membersTruncated, agents)}</span>
      <span className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
        <span className="inline-flex items-baseline gap-1">
          {t("issueCreatedAt")} <IssueTime value={issue.createdAt} />
        </span>
        {issue.updatedAt && issue.updatedAt !== issue.createdAt && (
          <span className="inline-flex items-baseline gap-1">
            <span aria-hidden="true">·</span> {t("issueUpdatedAt")} <IssueTime value={issue.updatedAt} />
          </span>
        )}
      </span>
    </footer>
  </aside>;
}
