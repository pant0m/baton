import {
  actorKeyOf, decodeActorKey, useUpdateIssueMutation,
  type Agent, type Issue, type Member, type Status,
} from "@baton/core";
import {
  Badge, Button, Callout, CheckIcon, Dialog, DialogBody, DialogFooter, DialogForm, Field, Select,
} from "@baton/ui";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { LabelPicker } from "../labels/label-picker";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions, isSquadSelectable, useWorkspaceSquads } from "../shared/actor-options";
import { useAgentWorkload } from "../shared/agent-workload";
import { errorMessage } from "../shared/error-message";
import { RecentAssigneeChips } from "../shared/recent-assignee-chips";
import { useIssueStartConfirmation } from "./issue-start-confirm";
import { priorityTones, type MoveTarget } from "./issue-card";
import { actorLabel } from "./issue-display";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";
import { useWorkspaceAssigneePicks } from "../shared/issue-view-provider";
import type { IssueQuickTriageMode } from "./use-issue-keyboard-triage";

export type { IssueQuickTriageMode };

export function IssueQuickTriageDialog({
  mode,
  issue,
  statusOptions,
  statusName,
  statusColor,
  statuses,
  members,
  membersTruncated,
  agents,
  closeOnMove = true,
  statusBusy = false,
  statusError,
  onMove,
  onClose,
}: {
  mode: IssueQuickTriageMode;
  issue: Issue;
  statusOptions: readonly string[];
  statusName: (key: string) => string;
  statusColor: (key: string) => string | undefined;
  statuses: readonly Status[];
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  closeOnMove?: boolean;
  statusBusy?: boolean;
  statusError?: string;
  onMove: (issue: Issue, target: MoveTarget) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const updateIssue = useUpdateIssueMutation(api, wsId);
  const squadQuery = useWorkspaceSquads(mode === "assignee");
  const squads = squadQuery.data?.squads;
  const assignment = useIssueStartConfirmation(statuses, agents, squads);
  const workload = useAgentWorkload();
  const { recentPicks, recordPick } = useWorkspaceAssigneePicks();
  const labelsQuery = useWorkspaceLabels(mode === "labels");
  const workspaceLabels = labelsQuery.data?.labels;
  const orphanedLabels = issue.labels.filter(
    label => workspaceLabels && !workspaceLabels.some(item => item.id === label.id),
  );
  const availableLabels = workspaceLabels ? [...workspaceLabels, ...orphanedLabels] : issue.labels;

  const currentAssigneeValue = actorKeyOf(issue.assignee);
  const [assigneeValue, setAssigneeValue] = useState(currentAssigneeValue);
  const [selectedLabelIds, setSelectedLabelIds] = useState<readonly string[]>(() =>
    issue.labels.map(label => label.id),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const initialStatusRef = useRef<HTMLButtonElement>(null);
  const focusedInitialStatusRef = useRef(false);
  const hasCurrentStatus = statusOptions.includes(issue.statusKey);
  const effectiveBusy = busy || (mode === "status" && statusBusy);
  const effectiveError = error ?? (mode === "status" ? statusError : undefined);

  // Native <dialog>.showModal() runs in a layout effect and defaults focus to the first
  // focusable control, overriding React autoFocus when the current status is not first.
  useEffect(() => {
    if (mode !== "status" || statusOptions.length === 0 || focusedInitialStatusRef.current) return;
    if (initialStatusRef.current) {
      initialStatusRef.current.focus();
      focusedInitialStatusRef.current = true;
    }
  }, [mode, statusOptions.length]);

  const selectableAssignee = issue.assignee?.type === "agent"
    ? agents?.some(agent => agent.id === issue.assignee?.id && agent.archivedAt === null)
    : issue.assignee?.type === "squad"
      ? squads?.some(squad => squad.id === issue.assignee?.id && isSquadSelectable(squad, agents))
      : issue.assignee?.type === "member" && members?.some(member => member.userId === issue.assignee?.id);

  const title = mode === "status"
    ? t("triageStatusTitle", { identifier: issue.identifier })
    : mode === "assignee"
      ? t("triageAssigneeTitle", { identifier: issue.identifier })
      : mode === "priority"
        ? t("triagePriorityTitle", { identifier: issue.identifier })
        : t("triageLabelsTitle", { identifier: issue.identifier });

  function chooseAssignee(nextValue: string) {
    if (busy) return;
    if (nextValue === currentAssigneeValue) {
      onClose();
      return;
    }
    const decoded = decodeActorKey(nextValue);
    assignment.confirmAssignment([issue], decoded, statusKey => {
      if (decoded) recordPick(decoded);
      setAssigneeValue(nextValue);
      setError(undefined);
      setBusy(true);
      void updateIssue.mutateAsync({
        id: issue.id, input: { assignee: decoded, ...(statusKey && { statusKey }) },
      }).then(onClose, cause => {
        setError(errorMessage(cause));
      }).finally(() => setBusy(false));
    });
  }

  async function applyPriority(nextPriority: (typeof priorities)[number]) {
    if (busy) return;
    if (nextPriority === issue.priority) {
      onClose();
      return;
    }
    setError(undefined);
    setBusy(true);
    try {
      await updateIssue.mutateAsync({ id: issue.id, input: { priority: nextPriority } });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  async function submitLabels(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setError(undefined);
    setBusy(true);
    try {
      await updateIssue.mutateAsync({ id: issue.id, input: { labelIds: selectedLabelIds } });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  if (mode === "labels") {
    return (
      <Dialog title={title} busy={busy} onClose={onClose}>
        <DialogForm onSubmit={event => { void submitLabels(event); }}>
          <DialogBody>
            <div className="grid gap-3">
              <p className="truncate text-caption text-muted">{issue.title}</p>
              {availableLabels.length > 0 ? (
                <LabelPicker
                  label={t("labelPicker")}
                  labels={availableLabels}
                  selected={selectedLabelIds}
                  disabled={busy}
                  onToggle={id => {
                    setSelectedLabelIds(current =>
                      current.includes(id) ? current.filter(item => item !== id) : [...current, id],
                    );
                  }}
                />
              ) : (
                <p className="text-caption text-muted">
                  {t(labelsQuery.isError ? "labelsUnavailable" : labelsQuery.isPending ? "loading" : "labelsNoneDefined")}
                </p>
              )}
              {error && <Callout tone="warning" role="alert">{error}</Callout>}
            </div>
          </DialogBody>
          <DialogFooter>
            <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
            <Button type="submit" loading={busy}>{t("save")}</Button>
          </DialogFooter>
        </DialogForm>
      </Dialog>
    );
  }

  return (<>
    <Dialog title={title} busy={effectiveBusy} onClose={onClose}>
      <DialogBody>
        <div className="grid gap-3">
          <p className="truncate text-caption text-muted">{issue.title}</p>

          {mode === "status" && (
            statusOptions.length > 0 ? (
              <div className="grid gap-1.5">
                {statusOptions.map((statusKey, index) => {
                  const color = statusColor(statusKey);
                  const selected = statusKey === issue.statusKey;
                  const isInitialFocus = selected || (!hasCurrentStatus && index === 0);
                  return (
                    <button
                      key={statusKey}
                      ref={isInitialFocus ? initialStatusRef : undefined}
                      type="button"
                      autoFocus={isInitialFocus}
                      aria-current={selected ? "true" : undefined}
                      disabled={effectiveBusy}
                      onClick={() => {
                        if (selected) {
                          onClose();
                          return;
                        }
                        if (closeOnMove) onClose();
                        onMove(issue, { statusKey, slot: { kind: "top" } });
                      }}
                      className={`flex min-h-9 w-full cursor-pointer items-center justify-between gap-2 rounded-control border px-3 py-1.5 text-left text-control font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:opacity-60 ${
                        selected
                          ? "border-action/50 bg-info-surface text-info-ink"
                          : "border-divider bg-surface text-ink hover:border-border-strong hover:bg-surface-subtle"
                      }`}
                    >
                      <span className="inline-flex min-w-0 items-center gap-2.5">
                        <span
                          aria-hidden="true"
                          className={`inline-block size-2 shrink-0 rounded-full ${color ? "" : "bg-control-border"}`}
                          style={color ? { backgroundColor: color } : undefined}
                        />
                        <span className="truncate">{statusName(statusKey)}</span>
                      </span>
                      {selected && (
                        <span aria-hidden="true" className="shrink-0 [&_svg]:size-3.5">
                          <CheckIcon />
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>
            ) : (
              <p className="text-caption text-muted">{t("triageNoStatusDestinations")}</p>
            )
          )}

          {mode === "assignee" && (
            <div className="grid gap-2.5">
              <RecentAssigneeChips
                recentPicks={recentPicks}
                selectedValue={assigneeValue}
                members={members}
                agents={agents}
                squads={squads}
                disabled={busy}
                onSelect={chooseAssignee}
              />
              <Field label={t("issueAssignee")}>
                {props => (
                  <Select
                    {...props}
                    autoFocus
                    disabled={busy}
                    value={assigneeValue}
                    onChange={event => chooseAssignee(event.currentTarget.value)}
                  >
                    <option value="">{t("issueUnassigned")}</option>
                    {issue.assignee && !selectableAssignee && (
                      <option value={currentAssigneeValue} disabled>
                        {actorLabel(issue.assignee, members, membersTruncated, agents, squads)}
                      </option>
                    )}
                    <ActorOptions
                      members={members}
                      agents={agents}
                      squads={squads}
                      workload={workload}
                      recentPicks={recentPicks}
                    />
                  </Select>
                )}
              </Field>
            </div>
          )}

          {mode === "priority" && (
            <div className="grid gap-1.5">
              {priorities.map((value, index) => {
                const selected = issue.priority === value;
                return (
                  <button
                    key={value}
                    type="button"
                    autoFocus={selected || (issue.priority === "unknown" && index === 0)}
                    aria-pressed={selected}
                    disabled={busy}
                    onClick={() => { void applyPriority(value); }}
                    className={`flex min-h-9 w-full cursor-pointer items-center justify-between gap-2 rounded-control border px-3 py-1.5 text-left text-control font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:opacity-60 ${
                      selected
                        ? "border-action/50 bg-info-surface text-info-ink"
                        : "border-divider bg-surface text-ink hover:border-border-strong hover:bg-surface-subtle"
                    }`}
                  >
                    <span className="inline-flex items-center gap-2">
                      <Badge tone={priorityTones[value]}>{issuePriorityLabel(value)}</Badge>
                    </span>
                    {selected && <span className="shrink-0 [&_svg]:size-3.5"><CheckIcon /></span>}
                  </button>
                );
              })}
            </div>
          )}

          {effectiveError && <Callout tone="warning" role="alert">{effectiveError}</Callout>}
        </div>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost" disabled={effectiveBusy} onClick={onClose}>{t("close")}</Button>
      </DialogFooter>
    </Dialog>
    {assignment.dialog}
  </>);
}
