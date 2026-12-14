"use client";

import {
  ApiError, decodeActorKey, encodeActorKey, squadModes, useCreateSquadMutation, useUpdateSquadMutation,
  type Agent, type Member, type Squad, type SquadMemberInput, type SquadMode,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select, Textarea, type BadgeTone } from "@baton/ui";
import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { agentName } from "../shared/actor-options";
import { describeError, validationField } from "../shared/error-message";
import { t } from "../i18n";
import { memberName } from "../issues/issue-display";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { SquadModeDiagram } from "./squad-mode-diagram";
import { findById, findMember } from "../shared/actor-directory";

type RosterRow = {
  memberType: "agent" | "member";
  memberId: string;
  role: string;
};

export function canManageSquads(role: string) {
  return role === "owner" || role === "admin";
}

export function squadModeLabel(mode: Squad["mode"]) {
  switch (mode) {
    case "leader_dispatch": return t("squadModeLeaderDispatch");
    case "direct_handoff": return t("squadModeDirectHandoff");
    case "parallel_review": return t("squadModeParallelReview");
    case "maker_checker": return t("squadModeMakerChecker");
    case "unknown": return t("squadModeUnknown");
  }
}

export function squadModeTone(mode: Squad["mode"]): BadgeTone {
  switch (mode) {
    case "direct_handoff": return "success";
    case "maker_checker": return "warning";
    case "leader_dispatch":
    case "parallel_review": return "info";
    case "unknown": return "neutral";
  }
}

export function squadModeDescription(mode: Squad["mode"]) {
  switch (mode) {
    case "leader_dispatch": return t("squadModeLeaderDispatchDesc");
    case "direct_handoff": return t("squadModeDirectHandoffDesc");
    case "parallel_review": return t("squadModeParallelReviewDesc");
    case "maker_checker": return t("squadModeMakerCheckerDesc");
    case "unknown": return "";
  }
}

const squadErrorCodes = {
  squad_name_conflict: "errorSquadNameConflict",
  squad_already_archived: "errorSquadAlreadyArchived",
} as const;

export function squadErrorMessage(cause: unknown): string {
  if (cause instanceof ApiError && validationField(cause) === "members" && /leader/iu.test(cause.message)) {
    return t("errorSquadLeaderProtected");
  }
  return describeError(cause, squadErrorCodes);
}

const memberKey = (memberType: "agent" | "member", memberId: string) => encodeActorKey(memberType, memberId);

function parseCandidate(value: string): { memberType: "agent" | "member"; memberId: string } | null {
  const actor = decodeActorKey(value, ["agent", "member"]);
  return actor && { memberType: actor.type, memberId: actor.id };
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

  const activeAgents = agents.filter(agent => agent.archivedAt === null && agent.visibility === "workspace");
  const soleActiveAgentId = !squad && activeAgents.length === 1 ? activeAgents[0]!.id : "";
  const [name, setName] = useState(squad?.name ?? "");
  const [description, setDescription] = useState(squad?.description ?? "");
  const [instructions, setInstructions] = useState(squad?.instructions ?? "");
  const [mode, setMode] = useState<SquadMode>(() => squad && squad.mode !== "unknown" ? squad.mode : "leader_dispatch");
  const [leaderAgentId, setLeaderAgentId] = useState(squad?.leaderAgentId ?? soleActiveAgentId);
  const [roster, setRoster] = useState<RosterRow[]>(() =>
    squad ? initialRoster(squad) : soleActiveAgentId ? [{ memberType: "agent", memberId: soleActiveAgentId, role: "" }] : [],
  );
  const leaderTouchedRef = useRef(false);

  useEffect(() => {
    if (squad || leaderTouchedRef.current || leaderAgentId || !soleActiveAgentId) return;
    setLeaderAgentId(soleActiveAgentId);
    setRoster(previous => (
      previous.some(row => row.memberType === "agent" && row.memberId === soleActiveAgentId)
        ? previous
        : [{ memberType: "agent", memberId: soleActiveAgentId, role: "" }, ...previous]
    ));
  }, [squad, leaderAgentId, soleActiveAgentId]);
  const [error, setError] = useState<string>();
  const [savedNotice, setSavedNotice] = useState(false);

  const pending = create.isPending || update.isPending;
  const currentLeader = findById(agents, leaderAgentId);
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
    leaderTouchedRef.current = true;
    markEdited();
    setLeaderAgentId(nextLeaderId);
    if (!nextLeaderId) return;
    setRoster(previous => {
      if (previous.some(row => row.memberType === "agent" && row.memberId === nextLeaderId)) return previous;
      return [{ memberType: "agent", memberId: nextLeaderId, role: "" }, ...previous];
    });
  }

  function addCandidate(raw: string) {
    const parsed = parseCandidate(raw);
    if (!parsed) return;
    const key = memberKey(parsed.memberType, parsed.memberId);
    if (rosterKeys.has(key)) return;
    markEdited();
    setRoster(previous => [...previous, { ...parsed, role: "" }]);
  }

  function updateRole(target: RosterRow, role: string) {
    markEdited();
    setRoster(previous => previous.map(row =>
      row.memberType === target.memberType && row.memberId === target.memberId ? { ...row, role } : row));
  }

  function removeMember(target: RosterRow) {
    if (target.memberType === "agent" && target.memberId === leaderAgentId) {
      setError(t("errorSquadLeaderProtected"));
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
      setError(t("squadNameRequired"));
      return undefined;
    }
    if (/\p{Cc}/u.test(name)) {
      setError(t("squadNameControl"));
      return undefined;
    }
    if ([...trimmedName].length > 64) {
      setError(t("squadNameTooLong"));
      return undefined;
    }
    if ([...description].length > 500 || description.includes("\0")) {
      setError(t("squadDescriptionTooLong"));
      return undefined;
    }
    if ([...instructions].length > 32000 || instructions.includes("\0")) {
      setError(t("squadInstructionsTooLong"));
      return undefined;
    }
    if (!leaderAgentId || !activeAgents.some(agent => agent.id === leaderAgentId)) {
      setError(t("squadLeaderRequired"));
      return undefined;
    }
    for (const row of roster) {
      if ([...row.role].length > 500 || row.role.includes("\0")) {
        setError(t("squadMemberRoleTooLong"));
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
        <Field label={t("squadName")}>
          {control => <Input {...control} autoFocus={!inline} required value={name}
            onChange={event => { markEdited(); setName(event.target.value); }} />}
        </Field>
        <Field label={t("squadDescription")}>
          {control => <Textarea {...control} rows={2} value={description}
            onChange={event => { markEdited(); setDescription(event.target.value); }} />}
        </Field>
        <Field label={t("squadInstructions")}>
          {control => <Textarea {...control} rows={4} placeholder={t("squadInstructionsPlaceholder")}
            value={instructions} onChange={event => { markEdited(); setInstructions(event.target.value); }} />}
        </Field>
        <fieldset className="grid gap-2">
          <legend className="mb-1 text-body font-medium">{t("squadMode")}</legend>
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
          {mode === "direct_handoff" && <p className="text-caption text-muted">{t("squadCapRulesHint")}</p>}
        </fieldset>
        <Field label={t("squadLeader")} hint={activeAgents.length === 0 ? t("squadLeaderNoAgents") : undefined}>
          {control => <Select {...control} value={leaderAgentId} onChange={event => selectLeader(event.target.value)}>
            <option value="">{t("squadLeaderSelect")}</option>
            {leaderAgentId && !activeAgents.some(agent => agent.id === leaderAgentId) && (
              <option value={leaderAgentId} disabled>{agentName(leaderAgentId, agents)}</option>
            )}
            {activeAgents.map(agent => (
              <option key={agent.id} value={agent.id}>{agent.name}</option>
            ))}
          </Select>}
        </Field>
        {leaderArchived && <Callout tone="warning">{t("squadLeaderArchivedWarning")}</Callout>}
        <fieldset className="grid gap-3 border-t border-divider pt-3">
          <legend className="pr-2 font-medium">{t("squadMembers")}</legend>
          {roster.length === 0 ? (
            <p className="text-caption text-muted">{t("squadMemberEmpty")}</p>
          ) : (
            <ul className="grid gap-3">
              {roster.map(row => {
                const isLeader = row.memberType === "agent" && row.memberId === leaderAgentId;
                const rowName = displayName(row);
                const rowAgent = row.memberType === "agent" ? findById(agents, row.memberId) : undefined;
                const rowMember = row.memberType === "member" ? findMember(members, row.memberId) : undefined;
                return (
                  <li key={memberKey(row.memberType, row.memberId)}
                    className="grid gap-2 rounded-control border border-divider bg-canvas p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2">
                        <Avatar name={rowName} kind={row.memberType} size="xs"
                          avatar={rowAgent?.avatar ?? rowMember?.avatar}
                          seed={row.memberId}
                          isChiefOfStaff={rowAgent?.isChiefOfStaff} />
                        <span className="font-medium wrap-anywhere">{rowName}</span>
                        <Badge tone={row.memberType === "agent" ? "info" : "neutral"}>{t(row.memberType === "agent" ? "squadMemberTypeAgent" : "squadMemberTypeMember")}</Badge>
                        {isLeader && <Badge tone="info">{t("squadLeaderBadge")}</Badge>}
                      </div>
                      {!isLeader && (
                        <Button variant="ghost"
                          aria-label={t("squadMemberRemoveNamed", { name: rowName })}
                          onClick={() => removeMember(row)}>
                          {t("remove")}
                        </Button>
                      )}
                    </div>
                    <Field label={t("squadMemberRoleNamed", { name: rowName })}>
                      {control => <Input {...control} value={row.role} placeholder={t("squadMemberRolePlaceholder")}
                        onChange={event => updateRole(row, event.target.value)} />}
                    </Field>
                  </li>
                );
              })}
            </ul>
          )}
          <Field label={t("squadMemberSelect")}>
            {control => <Select {...control} value="" disabled={!hasCandidates}
              onChange={event => addCandidate(event.target.value)}>
              <option value="">{t(hasCandidates ? "squadMemberChoose" : "squadMemberNoneAvailable")}</option>
              {availableAgents.length > 0 && (
                <optgroup label={t("squadMemberTypeAgent")}>
                  {availableAgents.map(agent => (
                    <option key={agent.id} value={memberKey("agent", agent.id)}>{agent.name}</option>
                  ))}
                </optgroup>
              )}
              {availableMembers.length > 0 && (
                <optgroup label={t("squadMemberTypeMember")}>
                  {availableMembers.map(member => (
                    <option key={member.userId} value={memberKey("member", member.userId)}>{member.name}</option>
                  ))}
                </optgroup>
              )}
            </Select>}
          </Field>
        </fieldset>
      </>
  );
  const errorCallout = error && <Callout tone="warning" role="alert">{error}</Callout>;

  if (inline) {
    return (
      <section className="grid gap-4 rounded-panel border border-divider bg-surface p-4">
        <h2 className="text-heading font-semibold">{t("squadEdit")}</h2>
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
    <Dialog title={t(squad ? "squadEdit" : "squadCreate")} size="lg" busy={pending} onClose={onClose ?? (() => undefined)}>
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
