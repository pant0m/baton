"use client";

import {
  ApiError, useCreateSquadMutation, useUpdateSquadMutation,
  type Agent, type Member, type Squad, type SquadMemberInput, type SquadMode,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select, Textarea } from "@baton/ui";
import { useId, useState, type FormEvent } from "react";
import { agentName } from "../agents/actor-options";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { formatSquads, tSquads } from "../i18n/zh-squads";
import { memberName } from "../issues/issue-display";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { SquadModeDiagram } from "./squad-mode-diagram";

type RosterRow = {
  memberType: "agent" | "member";
  memberId: string;
  role: string;
};

const squadModes: readonly SquadMode[] = ["leader_dispatch", "direct_handoff"];

export function canManageSquads(role: string) {
  return role === "owner" || role === "admin";
}

export function squadModeLabel(mode: Squad["mode"]) {
  if (mode === "leader_dispatch") return tSquads("squadModeLeaderDispatch");
  if (mode === "direct_handoff") return tSquads("squadModeDirectHandoff");
  return tSquads("squadModeUnknown");
}

export function squadModeDescription(mode: Squad["mode"]) {
  if (mode === "leader_dispatch") return tSquads("squadModeLeaderDispatchDesc");
  if (mode === "direct_handoff") return tSquads("squadModeDirectHandoffDesc");
  return "";
}

export function squadErrorMessage(cause: unknown): string {
  if (cause instanceof ApiError) {
    if (cause.code === "squad_name_conflict") return tSquads("errorSquadNameConflict");
    if (cause.code === "squad_already_archived") return tSquads("errorSquadAlreadyArchived");
    if ((cause.code === "validation_error" || cause.code === "validation") && cause.field === "members" &&
      /leader/iu.test(cause.message)) {
      return tSquads("errorSquadLeaderProtected");
    }
  }
  return errorMessage(cause);
}

function memberKey(memberType: "agent" | "member", memberId: string) {
  return `${memberType}:${memberId}`;
}

function parseCandidate(value: string): { memberType: "agent" | "member"; memberId: string } | null {
  const separator = value.indexOf(":");
  if (separator === -1) return null;
  const type = value.slice(0, separator);
  const memberId = value.slice(separator + 1);
  return memberId && (type === "agent" || type === "member") ? { memberType: type, memberId } : null;
}

function initialRoster(squad?: Squad): RosterRow[] {
  if (!squad) return [];
  const rows: RosterRow[] = [];
  for (const item of squad.members) {
    if (item.memberType === "agent" || item.memberType === "member") {
      rows.push({ memberType: item.memberType, memberId: item.memberId, role: item.role });
    }
  }
  if (squad.leaderAgentId && !rows.some(row => row.memberType === "agent" && row.memberId === squad.leaderAgentId)) {
    rows.unshift({ memberType: "agent", memberId: squad.leaderAgentId, role: "" });
  }
  return rows;
}

export function SquadForm({ squad, agents, members, membersTruncated, inline = false, onSaved, onClose }: {
  squad?: Squad;
  agents: readonly Agent[];
  members: readonly Member[];
  membersTruncated?: boolean;
  inline?: boolean;
  onSaved?: (saved: Squad) => void;
  onClose?: () => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const create = useCreateSquadMutation(api, workspaceId);
  const update = useUpdateSquadMutation(api, workspaceId);
  const modeGroup = useId();

  const [name, setName] = useState(squad?.name ?? "");
  const [description, setDescription] = useState(squad?.description ?? "");
  const [instructions, setInstructions] = useState(squad?.instructions ?? "");
  const [mode, setMode] = useState<SquadMode>(squad?.mode === "direct_handoff" ? "direct_handoff" : "leader_dispatch");
  const [leaderAgentId, setLeaderAgentId] = useState(squad?.leaderAgentId ?? "");
  const [roster, setRoster] = useState<RosterRow[]>(() => initialRoster(squad));
  const [candidate, setCandidate] = useState("");
  const [error, setError] = useState<string>();
  const [savedNotice, setSavedNotice] = useState(false);

  const pending = create.isPending || update.isPending;
  const activeAgents = agents.filter(agent => agent.archivedAt === null);
  const currentLeader = agents.find(agent => agent.id === leaderAgentId);
  const leaderArchived = Boolean(leaderAgentId && currentLeader && currentLeader.archivedAt !== null);

  const rosterKeys = new Set(roster.map(row => memberKey(row.memberType, row.memberId)));
  const availableAgents = activeAgents.filter(agent => !rosterKeys.has(memberKey("agent", agent.id)));
  const availableMembers = members.filter(member => !rosterKeys.has(memberKey("member", member.userId)));
  const hasCandidates = availableAgents.length > 0 || availableMembers.length > 0;

  function markEdited() {
    setError(undefined);
    setSavedNotice(false);
  }

  function selectLeader(nextLeaderId: string) {
    markEdited();
    setLeaderAgentId(nextLeaderId);
    if (!nextLeaderId) return;
    setRoster(previous => {
      if (previous.some(row => row.memberType === "agent" && row.memberId === nextLeaderId)) return previous;
      return [{ memberType: "agent", memberId: nextLeaderId, role: "" }, ...previous];
    });
  }

  function addMember() {
    const parsed = parseCandidate(candidate);
    if (!parsed) return;
    const key = memberKey(parsed.memberType, parsed.memberId);
    if (rosterKeys.has(key)) return;
    markEdited();
    setRoster(previous => [...previous, { ...parsed, role: "" }]);
    setCandidate("");
  }

  function updateRole(target: RosterRow, role: string) {
    markEdited();
    setRoster(previous => previous.map(row =>
      row.memberType === target.memberType && row.memberId === target.memberId ? { ...row, role } : row));
  }

  function removeMember(target: RosterRow) {
    if (target.memberType === "agent" && target.memberId === leaderAgentId) {
      setError(tSquads("errorSquadLeaderProtected"));
      return;
    }
    markEdited();
    setRoster(previous => previous.filter(row =>
      !(row.memberType === target.memberType && row.memberId === target.memberId)));
  }

  function displayName(row: RosterRow) {
    return row.memberType === "agent"
      ? agentName(row.memberId, agents)
      : memberName(row.memberId, members, membersTruncated);
  }

  function validate(): { trimmedName: string; memberInputs: SquadMemberInput[] } | undefined {
    const trimmedName = name.trim();
    if (!trimmedName) {
      setError(tSquads("squadNameRequired"));
      return undefined;
    }
    if (/\p{Cc}/u.test(name)) {
      setError(tSquads("squadNameControl"));
      return undefined;
    }
    if ([...trimmedName].length > 64) {
      setError(tSquads("squadNameTooLong"));
      return undefined;
    }
    if ([...description].length > 500 || description.includes("\0")) {
      setError(tSquads("squadDescriptionTooLong"));
      return undefined;
    }
    if ([...instructions].length > 32000 || instructions.includes("\0")) {
      setError(tSquads("squadInstructionsTooLong"));
      return undefined;
    }
    if (!leaderAgentId || !activeAgents.some(agent => agent.id === leaderAgentId)) {
      setError(tSquads("squadLeaderRequired"));
      return undefined;
    }
    for (const row of roster) {
      if ([...row.role].length > 500 || row.role.includes("\0")) {
        setError(tSquads("squadMemberRoleTooLong"));
        return undefined;
      }
    }
    const normalizedRoster = roster.some(row => row.memberType === "agent" && row.memberId === leaderAgentId)
      ? roster
      : [{ memberType: "agent" as const, memberId: leaderAgentId, role: "" }, ...roster];
    return {
      trimmedName,
      memberInputs: normalizedRoster.map(({ memberType, memberId, role }) => ({ memberType, memberId, role })),
    };
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (pending) return;
    setError(undefined);
    setSavedNotice(false);
    const validated = validate();
    if (!validated) return;
    const { trimmedName, memberInputs } = validated;
    try {
      const saved = squad
        ? await update.mutateAsync({
          id: squad.id,
          input: {
            name: trimmedName,
            description,
            instructions,
            mode,
            leaderAgentId,
            members: memberInputs,
          },
        })
        : await create.mutateAsync({
          name: trimmedName,
          description,
          instructions,
          mode,
          leaderAgentId,
          members: memberInputs,
        });
      if (inline) setSavedNotice(true);
      onClose?.();
      onSaved?.(saved);
    } catch (cause) {
      setError(squadErrorMessage(cause));
    }
  }

  const fields = (
      <>
        <Field label={tSquads("squadName")}>
          {control => <Input {...control} autoFocus={!inline} required value={name}
            onChange={event => { markEdited(); setName(event.target.value); }} />}
        </Field>
        <Field label={tSquads("squadDescription")}>
          {control => <Textarea {...control} rows={2} value={description}
            onChange={event => { markEdited(); setDescription(event.target.value); }} />}
        </Field>
        <Field label={tSquads("squadInstructions")}>
          {control => <Textarea {...control} rows={4} placeholder={tSquads("squadInstructionsPlaceholder")}
            value={instructions} onChange={event => { markEdited(); setInstructions(event.target.value); }} />}
        </Field>
        <fieldset className="grid gap-2">
          <legend className="mb-1 text-body font-medium">{tSquads("squadMode")}</legend>
          <div className="grid gap-2 sm:grid-cols-2">
            {squadModes.map(option => {
              const checked = mode === option;
              return (
                <label key={option}
                  className={`grid cursor-pointer gap-2 rounded-control border p-3 transition-colors ${checked ? "border-action bg-info-surface" : "border-divider bg-surface hover:border-border-strong"}`}>
                  <span className="flex items-start gap-2.5">
                    <input type="radio" name={modeGroup} value={option} checked={checked} className="mt-1 shrink-0"
                      onChange={() => { markEdited(); setMode(option); }} />
                    <span className="grid gap-1">
                      <span className="font-medium text-ink">{squadModeLabel(option)}</span>
                      <span className="text-caption text-muted">{squadModeDescription(option)}</span>
                    </span>
                  </span>
                  <SquadModeDiagram mode={option} compact />
                </label>
              );
            })}
          </div>
          {mode === "direct_handoff" && <p className="text-caption text-muted">{tSquads("squadCapRulesHint")}</p>}
        </fieldset>
        <Field label={tSquads("squadLeader")} hint={activeAgents.length === 0 ? tSquads("squadLeaderNoAgents") : undefined}>
          {control => <Select {...control} value={leaderAgentId} onChange={event => selectLeader(event.target.value)}>
            <option value="">{tSquads("squadLeaderSelect")}</option>
            {leaderAgentId && !activeAgents.some(agent => agent.id === leaderAgentId) && (
              <option value={leaderAgentId} disabled>{agentName(leaderAgentId, agents)}</option>
            )}
            {activeAgents.map(agent => (
              <option key={agent.id} value={agent.id}>{agent.name}</option>
            ))}
          </Select>}
        </Field>
        {leaderArchived && <Callout tone="warning">{tSquads("squadLeaderArchivedWarning")}</Callout>}
        <fieldset className="grid gap-3 border-t border-divider pt-3">
          <legend className="pr-2 font-medium">{tSquads("squadMembers")}</legend>
          {roster.length === 0 ? (
            <p className="text-caption text-muted">{tSquads("squadMemberEmpty")}</p>
          ) : (
            <ul className="grid gap-3">
              {roster.map(row => {
                const isLeader = row.memberType === "agent" && row.memberId === leaderAgentId;
                const rowName = displayName(row);
                return (
                  <li key={memberKey(row.memberType, row.memberId)}
                    className="grid gap-2 rounded-control border border-divider bg-canvas p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2">
                        <Avatar name={rowName} kind={row.memberType} size="xs" />
                        <span className="font-medium wrap-anywhere">{rowName}</span>
                        <Badge tone={row.memberType === "agent" ? "info" : "neutral"}>{tSquads(row.memberType === "agent" ? "squadMemberTypeAgent" : "squadMemberTypeMember")}</Badge>
                        {isLeader && <Badge tone="info">{tSquads("squadLeaderBadge")}</Badge>}
                      </div>
                      <Button variant="ghost" disabled={isLeader}
                        aria-label={formatSquads("squadMemberRemoveNamed", { name: rowName })}
                        title={isLeader ? tSquads("squadLeaderProtectedHint") : undefined}
                        onClick={() => removeMember(row)}>
                        {tSquads("squadMemberRemove")}
                      </Button>
                    </div>
                    {isLeader && <p className="text-caption text-muted">{tSquads("squadLeaderProtectedHint")}</p>}
                    <Field label={formatSquads("squadMemberRoleNamed", { name: rowName })}>
                      {control => <Input {...control} value={row.role} placeholder={tSquads("squadMemberRolePlaceholder")}
                        onChange={event => updateRole(row, event.target.value)} />}
                    </Field>
                  </li>
                );
              })}
            </ul>
          )}
          <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
            <Field label={tSquads("squadMemberSelect")}>
              {control => <Select {...control} value={candidate} disabled={!hasCandidates}
                onChange={event => setCandidate(event.target.value)}>
                <option value="">{tSquads(hasCandidates ? "squadMemberChoose" : "squadMemberNoneAvailable")}</option>
                {availableAgents.length > 0 && (
                  <optgroup label={tSquads("squadMemberTypeAgent")}>
                    {availableAgents.map(agent => (
                      <option key={agent.id} value={memberKey("agent", agent.id)}>{agent.name}</option>
                    ))}
                  </optgroup>
                )}
                {availableMembers.length > 0 && (
                  <optgroup label={tSquads("squadMemberTypeMember")}>
                    {availableMembers.map(member => (
                      <option key={member.userId} value={memberKey("member", member.userId)}>{member.name}</option>
                    ))}
                  </optgroup>
                )}
              </Select>}
            </Field>
            <Button variant="ghost" disabled={!candidate} onClick={addMember}>{tSquads("squadMemberAdd")}</Button>
          </div>
        </fieldset>
      </>
  );
  const errorCallout = error && <Callout tone="warning" role="alert">{error}</Callout>;

  if (inline) {
    return (
      <section className="grid gap-4 rounded-panel border border-divider bg-surface p-4">
        <h2 className="text-heading font-semibold">{tSquads("squadEdit")}</h2>
        <form noValidate className="grid gap-5" onSubmit={event => { void submit(event); }}>
          <fieldset disabled={pending} className="grid min-w-0 gap-4">
            {fields}
            {errorCallout}
          </fieldset>
          <div className="flex flex-wrap items-center gap-3">
            <Button type="submit" loading={pending}>{t("save")}</Button>
            {savedNotice && <p role="status" className="text-muted">{t("saved")}</p>}
          </div>
        </form>
      </section>
    );
  }

  return (
    <Dialog title={tSquads(squad ? "squadEdit" : "squadCreate")} size="lg" busy={pending} onClose={onClose ?? (() => undefined)}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={pending} className="grid min-w-0 gap-4">{fields}</fieldset>
        </DialogBody>
        {errorCallout}
        <DialogFooter>
          <Button type="submit" loading={pending}>{t("save")}</Button>
          {onClose && <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>}
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
