"use client";

import {
  decodeActorKey, DEFAULT_WAKEUP_FIRES, MAX_WAKEUP_FIRES, labelsQueryOptions, statusesQueryOptions, useSquads,
  type Agent, type CreateIssueWakeupInput, type IssueDetail, type Member, type Squad, type Status, type WakeupConditionInput,
} from "@baton/core";
import { Button, Field, Input, Select, Textarea } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useQuery } from "@tanstack/react-query";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { ActorOptions } from "./actor-options";
import { errorMessage } from "./error-message";
import { statusLabel } from "./status-label";
import { toDatetimeLocalValue, WAKEUP_PRESETS } from "./wakeup-item-card";

// Allow for client clock skew at the server's seven-day limit.
const DEFAULT_PERIODIC_END_MINUTES = 7 * 24 * 60 - 15;

const eventOptions = [
  ["member_comment", "issueWakeupComment"],
  ["issue_status", "issueWakeupStatus"],
  ["issue_assignee", "issueWakeupAssignee"],
  ["issue_label", "issueWakeupLabel"],
  ["run_finished", "issueWakeupRun"],
  ["children_done", "issueWakeupChildren"],
  ["pull_request", "issueWakeupPR"],
  ["other_status", "issueWakeupOtherIssue"],
  ["review_decided", "wakeupReviewDecided"],
] as const;

function conditionInput(kind: string, read: (name: string) => string): WakeupConditionInput | undefined {
  switch (kind) {
    case "periodic":
      return read("cadence") === "daily"
        ? { type: kind, dailyTime: read("daily"), timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone }
        : { type: kind, intervalMinutes: Number(read("interval") || 60) };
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
    case "review_decided":
      return { type: kind };
    case "pull_request": {
      const state = read("pr");
      return { type: kind, prStates: state === "closed" || state === "checks_finished" ? [state] : ["merged"] };
    }
    default:
      return undefined;
  }
}

export function WakeupForm({ issue, agents, members, squads, statuses, onCreate, busy, onClose }: {
  onCreate: (input: CreateIssueWakeupInput) => Promise<unknown>;
  busy: boolean;
  issue?: IssueDetail;
  agents?: readonly Agent[];
  members: readonly Member[];
  squads?: readonly Squad[];
  statuses?: readonly Status[];
  onClose: () => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const [kind, setKind] = useState("time");
  const [preset, setPreset] = useState("30m");
  const [cadence, setCadence] = useState("hourly");
  const [repeat, setRepeat] = useState(false);
  const [error, setError] = useState<string>();
  const labels = useQuery({ ...labelsQueryOptions(api, id), enabled: kind === "issue_label" }).data?.labels ?? [];
  const statusQuery = useQuery({ ...statusesQueryOptions(api, id), enabled: !statuses && kind === "issue_status" });
  const squadQuery = useSquads(api, id, { enabled: !squads && kind === "issue_assignee" });
  const [defaultEnd] = useState(() => toDatetimeLocalValue(new Date(Date.now() + DEFAULT_PERIODIC_END_MINUTES * 60_000).toISOString()));
  const activeAgents = agents?.filter(agent => agent.archivedAt === null) ?? [];
  const assigneeAgent = issue?.assignee?.type === "agent" ? issue.assignee.id
    : issue?.assignee?.type === "squad" ? squads?.find(squad => squad.id === issue.assignee?.id && squad.archivedAt === null)?.leaderAgentId
      : undefined;
  const defaultAgentId = activeAgents.find(agent => agent.id === assigneeAgent)?.id ?? activeAgents[0]?.id ?? "";
  const [selectedAgent, setSelectedAgent] = useState<string>();
  const agentId = selectedAgent ?? defaultAgentId;
  const redundant = issue && kind === "member_comment" && issue.statusKey !== "backlog" && agentId === assigneeAgent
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
    const input: CreateIssueWakeupInput = { prompt, condition: conditionInput(kind, read) };
    if (issue) input.agentId = agentId || undefined;
    if (!issue && eventRule && input.condition) input.condition.issue = read("issue").trim();
    if (eventRule) {
      input.delayMinutes = Number(read("deadline")) * 24 * 60;
      input.mode = repeat ? "repeat" : "once";
      input.deadlineAction = read("deadlineAction") === "end" ? "end" : "wake";
    }
    if (periodic || eventRule && repeat) input.maxFires = Number(read("cap"));
    if (periodic || kind === "time" && preset === "custom") {
      const deadline = Date.parse(read("time"));
      if (!Number.isFinite(deadline)) {
        setError(t(!issue && !periodic ? "wakeupTimeRequired" : "issueWakeupDateRequired"));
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
      await onCreate(input);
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
          {eventOptions.filter(([value]) => value !== (issue ? "review_decided" : "other_status")).map(([value, label]) => <option key={value} value={value}>{t(label)}</option>)}
        </optgroup>
      </Select>}
    </Field>
    {kind === "time" && issue && <Field label={t("wakeupCustomTimeLabel")}>
      {props => <Select {...props} value={preset} onChange={event => setPreset(event.currentTarget.value)}>
        {WAKEUP_PRESETS.filter(item => item.value !== "custom").map(item => <option key={item.value} value={item.value}>{t(item.label)}</option>)}
        <option value="tomorrow">{t("issueWakeupTomorrow")}</option>
        <option value="custom">{t("wakeupCustomTime")}</option>
      </Select>}
    </Field>}
    {kind === "time" && !issue && <div className="flex flex-wrap gap-1">
      {WAKEUP_PRESETS.map(option => <Button key={option.value} size="sm" variant={preset === option.value ? "secondary" : "ghost"}
        aria-pressed={preset === option.value} onClick={() => setPreset(option.value)}>{t(option.label)}</Button>)}
    </div>}
    {periodic && <>
      <Field label={t("issueWakeupSchedule")}>
        {props => <Select {...props} name="cadence" value={cadence} onChange={event => setCadence(event.currentTarget.value)}>
          <option value="hourly">{t(issue ? "issueWakeupScheduleHourly" : "wakeupScheduleInterval")}</option>
          <option value="daily">{t("issueWakeupScheduleDaily")}</option>
        </Select>}
      </Field>
      {!issue && cadence !== "daily" && <Field label={t("wakeupIntervalMinutes")}>
        {props => <Input {...props} name="interval" type="number" min={1} max={DEFAULT_PERIODIC_END_MINUTES - 1} defaultValue={60} required />}
      </Field>}
      {cadence === "daily" && <Field label={t("issueWakeupDailyTime")}>
        {props => <Input {...props} name="daily" type="time" defaultValue="09:00" required />}
      </Field>}
    </>}
    {(periodic || kind === "time" && preset === "custom") && <Field label={t(periodic ? "issueWakeupPeriodicEnd" : issue ? "wakeupCustomTime" : "wakeupCustomTimeLabel")}>
      {props => <Input {...props} key={kind} name="time" type="datetime-local" defaultValue={!issue && periodic ? defaultEnd : undefined} required />}
    </Field>}
    {kind === "member_comment" && <Field label={t("issueWakeupCommenter")}>
      {props => <Select {...props} name="commenter">
        <option value="">{t("issueWakeupEveryone")}</option>
        {members.map(member => <option key={member.userId} value={member.userId}>{member.name}</option>)}
      </Select>}
    </Field>}
    {(kind === "other_status" || !issue && eventRule) && <Field label={t("issueWakeupOtherIssueLabel")}>
      {props => <Input {...props} name="issue" placeholder={t("issueWakeupOtherIssuePlaceholder")} required />}
    </Field>}
    {(kind === "issue_status" || kind === "other_status") && <Field label={t("issueWakeupStatus")}>
      {props => <Select {...props} name="status" defaultValue="" required>
        <option value="" disabled>{t("issueWakeupStatus")}</option>
        {(statuses ?? statusQuery.data?.statuses ?? []).map(status => <option key={status.key} value={status.key}>{statusLabel(status)}</option>)}
      </Select>}
    </Field>}
    {kind === "issue_assignee" && <Field label={t("issueWakeupAssignee")}>
      {props => <Select {...props} name="assignee" defaultValue="" required>
        <option value="" disabled>{t("wakeupSpecifiedAssignee")}</option>
        <ActorOptions members={members} agents={activeAgents} squads={squads ?? squadQuery.data?.squads} />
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
    {issue && <Field label={t("issueWakeupAgent")} hint={redundant && t("issueWakeupRedundant", { name: redundant.name })}>
      {props => <Select {...props} value={agentId} onChange={event => setSelectedAgent(event.currentTarget.value)} required>
        <option value="" disabled>{t("issueWakeupAgent")}</option>
        {activeAgents.map(agent => <option key={agent.id} value={agent.id}>{agent.name}</option>)}
      </Select>}
    </Field>}
    <Field label={t(issue ? "issueWakeupInstruction" : "wakeupPromptLabel")} error={error}>
      {props => <Textarea {...props} name="prompt" rows={issue ? 3 : 2} placeholder={issue ? undefined : t("wakeupPromptPlaceholder")} required maxLength={10000} />}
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
    {(issue || kind !== "time") && <p className="text-caption text-muted">{t("issueWakeupCreatorFooter")}</p>}
    <div className="flex flex-wrap gap-1.5">
      <Button type="submit" size="sm" loading={busy}>{t("wakeupSubmit")}</Button>
      <Button variant="ghost" size="sm" onClick={onClose} disabled={busy}>{t("cancel")}</Button>
    </div>
  </form>;
}
