"use client";

import {
  decodeActorKey, DEFAULT_WAKEUP_FIRES, MAX_WAKEUP_FIRES, useCreateIssueWakeupMutation,
  type Agent, type CreateIssueWakeupInput, type IssueDetail, type Member, type Squad, type Status, type WakeupConditionInput,
} from "@baton/core";
import { Button, Field, Input, Select, Textarea } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useWorkspaceLabels } from "../labels/use-labels";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { statusLabel } from "../shared/status-label";
import { WAKEUP_PRESETS } from "../shared/wakeup-item-card";

const eventOptions = [
  ["member_comment", "issueWakeupComment"],
  ["issue_status", "issueWakeupStatus"],
  ["issue_assignee", "issueWakeupAssignee"],
  ["issue_label", "issueWakeupLabel"],
  ["run_finished", "issueWakeupRun"],
  ["children_done", "issueWakeupChildren"],
  ["pull_request", "issueWakeupPR"],
  ["other_status", "issueWakeupOtherIssue"],
] as const;

function conditionInput(kind: string, read: (name: string) => string): WakeupConditionInput | undefined {
  switch (kind) {
    case "periodic":
      return read("cadence") === "daily"
        ? { type: kind, dailyTime: read("daily"), timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone }
        : { type: kind, intervalMinutes: 60 };
    case "member_comment":
      return { type: kind, memberId: read("commenter") || undefined };
    case "issue_status":
    case "other_status":
      return { type: "issue_status", issue: read("issue").trim() || undefined, statuses: [read("status")] };
    case "issue_assignee": {
      const actor = decodeActorKey(read("assignee"));
      return actor ? { type: kind, assigneeType: actor.type, assigneeId: actor.id } : undefined;
    }
    case "issue_label":
      return { type: kind, labelId: read("label") };
    case "run_finished": {
      const outcome = read("outcome");
      return {
        type: kind, agentId: read("runAgent") || undefined,
        outcomes: outcome === "completed" || outcome === "failed" || outcome === "cancelled" ? [outcome] : undefined,
      };
    }
    case "children_done":
      return { type: kind };
    case "pull_request": {
      const state = read("pr");
      return { type: kind, prStates: state === "closed" || state === "checks_finished" ? [state] : ["merged"] };
    }
    default:
      return undefined;
  }
}

export function IssueWakeupForm({ issue, agents, members, squads, statuses, onClose }: {
  issue: IssueDetail;
  agents?: readonly Agent[];
  members: readonly Member[];
  squads?: readonly Squad[];
  statuses: readonly Status[];
  onClose: () => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const create = useCreateIssueWakeupMutation(api, id);
  const [kind, setKind] = useState("time");
  const [preset, setPreset] = useState("30m");
  const [cadence, setCadence] = useState("hourly");
  const [repeat, setRepeat] = useState(false);
  const [error, setError] = useState<string>();
  const labels = useWorkspaceLabels(kind === "issue_label").data?.labels ?? [];
  const activeAgents = agents?.filter(agent => agent.archivedAt === null) ?? [];
  const assigneeAgent = issue.assignee?.type === "agent" ? issue.assignee.id
    : issue.assignee?.type === "squad" ? squads?.find(squad => squad.id === issue.assignee?.id && squad.archivedAt === null)?.leaderAgentId
      : undefined;
  const defaultAgentId = activeAgents.find(agent => agent.id === assigneeAgent)?.id ?? activeAgents[0]?.id ?? "";
  const [selectedAgent, setSelectedAgent] = useState<string>();
  const agentId = selectedAgent ?? defaultAgentId;
  const redundant = kind === "member_comment" && issue.statusKey !== "backlog" && agentId === assigneeAgent
    ? activeAgents.find(agent => agent.id === agentId) : undefined;
  const periodic = kind === "periodic";
  const eventRule = kind !== "time" && !periodic;

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    const read = (name: string) => String(fields.get(name) ?? "");
    const prompt = read("prompt").trim();
    if (!prompt) {
      setError(t("wakeupPromptRequired"));
      return;
    }
    const input: CreateIssueWakeupInput = { prompt, agentId: agentId || undefined, condition: conditionInput(kind, read) };
    if (eventRule) {
      input.delayMinutes = Number(read("deadline")) * 24 * 60;
      input.mode = repeat ? "repeat" : "once";
      input.deadlineAction = read("deadlineAction") === "end" ? "end" : "wake";
    }
    if (periodic || eventRule && repeat) input.maxFires = Number(read("cap"));
    if (periodic || kind === "time" && preset === "custom") {
      const deadline = Date.parse(read("time"));
      if (!Number.isFinite(deadline)) {
        setError(t("issueWakeupDateRequired"));
        return;
      }
      input.fireAt = new Date(deadline).toISOString();
    } else if (kind === "time") {
      if (preset === "tomorrow") {
        const tomorrow = new Date();
        tomorrow.setDate(tomorrow.getDate() + 1);
        tomorrow.setHours(9, 0, 0, 0);
        input.fireAt = tomorrow.toISOString();
      } else {
        input.delayMinutes = WAKEUP_PRESETS.find(item => item.value === preset)?.minutes;
      }
    }
    setError(undefined);
    try {
      await create.mutateAsync({ issueId: issue.id, input });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    }
  }

  return <form onSubmit={event => void submit(event)} className="grid gap-3 rounded-control border border-divider bg-surface-subtle/40 p-3">
    <Field label={t("issueWakeupWhen")}>
      {props => <Select {...props} value={kind} onChange={event => setKind(event.currentTarget.value)}>
        <optgroup label={t("issueWakeupTimeGroup")}>
          <option value="time">{t("issueWakeupTime")}</option>
          <option value="periodic">{t("issueWakeupPeriodic")}</option>
        </optgroup>
        <optgroup label={t("issueWakeupEventGroup")}>
          {eventOptions.map(([value, label]) => <option key={value} value={value}>{t(label)}</option>)}
        </optgroup>
      </Select>}
    </Field>
    {kind === "time" && <Field label={t("wakeupCustomTimeLabel")}>
      {props => <Select {...props} value={preset} onChange={event => setPreset(event.currentTarget.value)}>
        {WAKEUP_PRESETS.filter(item => item.value !== "custom").map(item => <option key={item.value} value={item.value}>{t(item.label)}</option>)}
        <option value="tomorrow">{t("issueWakeupTomorrow")}</option>
        <option value="custom">{t("wakeupCustomTime")}</option>
      </Select>}
    </Field>}
    {periodic && <>
      <Field label={t("issueWakeupSchedule")}>
        {props => <Select {...props} name="cadence" value={cadence} onChange={event => setCadence(event.currentTarget.value)}>
          <option value="hourly">{t("issueWakeupScheduleHourly")}</option>
          <option value="daily">{t("issueWakeupScheduleDaily")}</option>
        </Select>}
      </Field>
      {cadence === "daily" && <Field label={t("issueWakeupDailyTime")}>
        {props => <Input {...props} name="daily" type="time" defaultValue="09:00" required />}
      </Field>}
    </>}
    {(periodic || kind === "time" && preset === "custom") && <Field label={periodic ? t("issueWakeupPeriodicEnd") : t("wakeupCustomTime")}>
      {props => <Input {...props} name="time" type="datetime-local" required />}
    </Field>}
    {kind === "member_comment" && <Field label={t("issueWakeupCommenter")}>
      {props => <Select {...props} name="commenter">
        <option value="">{t("issueWakeupEveryone")}</option>
        {members.map(member => <option key={member.userId} value={member.userId}>{member.name}</option>)}
      </Select>}
    </Field>}
    {kind === "other_status" && <Field label={t("issueWakeupOtherIssueLabel")}>
      {props => <Input {...props} name="issue" placeholder={t("issueWakeupOtherIssuePlaceholder")} required />}
    </Field>}
    {(kind === "issue_status" || kind === "other_status") && <Field label={t("issueWakeupStatus")}>
      {props => <Select {...props} name="status" defaultValue="" required>
        <option value="" disabled>{t("issueWakeupStatus")}</option>
        {statuses.map(status => <option key={status.key} value={status.key}>{statusLabel(status)}</option>)}
      </Select>}
    </Field>}
    {kind === "issue_assignee" && <Field label={t("issueWakeupAssignee")}>
      {props => <Select {...props} name="assignee" defaultValue="" required>
        <option value="" disabled>{t("wakeupSpecifiedAssignee")}</option>
        <ActorOptions members={members} agents={activeAgents} squads={squads} />
      </Select>}
    </Field>}
    {kind === "issue_label" && <Field label={t("issueWakeupLabel")}>
      {props => <Select {...props} name="label" defaultValue="" required>
        <option value="" disabled>{t("wakeupSpecifiedLabel")}</option>
        {labels.map(label => <option key={label.id} value={label.id}>{label.name}</option>)}
      </Select>}
    </Field>}
    {kind === "run_finished" && <>
      <Field label={t("issueWakeupRunAgent")}>
        {props => <Select {...props} name="runAgent">
          <option value="">{t("wakeupAnyAgent")}</option>
          {activeAgents.map(agent => <option key={agent.id} value={agent.id}>{agent.name}</option>)}
        </Select>}
      </Field>
      <Field label={t("issueWakeupRunOutcome")}>
        {props => <Select {...props} name="outcome">
          <option value="">{t("wakeupOutcomeAny")}</option>
          <option value="completed">{t("wakeupOutcomeCompleted")}</option>
          <option value="failed">{t("wakeupOutcomeFailed")}</option>
          <option value="cancelled">{t("wakeupOutcomeCancelled")}</option>
        </Select>}
      </Field>
    </>}
    {kind === "pull_request" && <Field label={t("issueWakeupPR")}>
      {props => <Select {...props} name="pr">
        <option value="merged">{t("wakeupPRMerged")}</option>
        <option value="closed">{t("wakeupPRClosed")}</option>
        <option value="checks_finished">{t("wakeupPRChecksFinished")}</option>
      </Select>}
    </Field>}
    <Field label={t("issueWakeupAgent")} hint={redundant && t("issueWakeupRedundant", { name: redundant.name })}>
      {props => <Select {...props} value={agentId} onChange={event => setSelectedAgent(event.currentTarget.value)} required>
        <option value="" disabled>{t("issueWakeupAgent")}</option>
        {activeAgents.map(agent => <option key={agent.id} value={agent.id}>{agent.name}</option>)}
      </Select>}
    </Field>
    <Field label={t("issueWakeupInstruction")} error={error}>
      {props => <Textarea {...props} name="prompt" rows={3} required maxLength={10000} />}
    </Field>
    {eventRule && <>
      <Field label={t("issueWakeupMode")}>
        {props => <Select {...props} value={repeat ? "repeat" : "once"} onChange={event => setRepeat(event.currentTarget.value === "repeat")}>
          <option value="once">{t("issueWakeupOnce")}</option>
          <option value="repeat">{t("issueWakeupRepeat")}</option>
        </Select>}
      </Field>
      <Field label={t("issueWakeupMaxWait")}>
        {props => <Select {...props} name="deadline">
          <option value="1">{t("issueWakeupWait1d")}</option>
          <option value="3">{t("issueWakeupWait3d")}</option>
          <option value="7">{t("issueWakeupWait7d")}</option>
        </Select>}
      </Field>
      <Field label={t("issueWakeupDeadlineAction")}>
        {props => <Select {...props} name="deadlineAction">
          <option value="wake">{t("issueWakeupDeadlineWake")}</option>
          <option value="end">{t("issueWakeupDeadlineEnd")}</option>
        </Select>}
      </Field>
    </>}
    {(periodic || eventRule && repeat) && <Field label={t("issueWakeupFireCap")}>
      {props => <Input {...props} name="cap" type="number" min={1} max={MAX_WAKEUP_FIRES} defaultValue={DEFAULT_WAKEUP_FIRES} required />}
    </Field>}
    <p className="text-caption text-muted">{t("issueWakeupCreatorFooter")}</p>
    <div className="flex flex-wrap gap-1.5">
      <Button type="submit" size="sm" loading={create.isPending}>{t("wakeupSubmit")}</Button>
      <Button variant="ghost" size="sm" onClick={onClose} disabled={create.isPending}>{t("cancel")}</Button>
    </div>
  </form>;
}
