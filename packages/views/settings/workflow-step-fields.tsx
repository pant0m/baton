import { actorKeyOf, canSetWorkflowHandoff, decodeActorKey, type Agent, type Member, type Squad, type WorkflowStepInput } from "@baton/core";
import { Callout, Field, Select, Textarea } from "@baton/ui";
import { useId } from "react";
import { ActorOptions, agentName, isSquadSelectable, squadName } from "../shared/actor-options";
import { t } from "../i18n";
import { findById, findMember } from "../shared/actor-directory";

type Step = Required<Omit<WorkflowStepInput,"requiresReview">> & Pick<WorkflowStepInput,"requiresReview">;
type Option = { value: string; label: string };

export type StepErrors = Partial<Record<string, string>>;

export function archivedNewHandler(
  step: { handler?: Step["handler"] },
  persisted: Step["handler"] | undefined,
  agents?: readonly Agent[],
  squads?: readonly Squad[],
) {
  const { type, id } = step.handler ?? {};
  if (persisted && persisted.type === type && persisted.id === id) return false;
  if (type === "agent") {
    return Boolean(agents?.some(agent => agent.id === id && agent.archivedAt !== null));
  }
  if (type === "squad") {
    const squad = findById(squads, id);
    return Boolean(squad && !isSquadSelectable(squad, agents));
  }
  return false;
}

export function WorkflowStepFields({ step, persistedHandler, name, fixed, members, membersTruncated, agents, squads, targets, statusName, defaultNextLabel, error, change }: {
  step: Step;
  persistedHandler?: Step["handler"];
  name: string;
  fixed: "head" | "tail" | undefined;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  targets: readonly Option[];
  statusName: (key: string) => string;
  defaultNextLabel: string;
  error: StepErrors;
  change: (patch: Partial<Step>) => void;
}) {
  const heading = useId();
  const { type, id } = step.handler;
  const handlerError = archivedNewHandler(step, persistedHandler, agents, squads)
    ? (type === "squad" ? t("workflowArchivedNewSquadHandler") : t("workflowArchivedNewHandler"))
    : error.handler_type ?? error.handler_id;
  const editable = type !== "unknown" && canSetWorkflowHandoff(step.statusKey);
  const terminal = fixed === "tail" && !canSetWorkflowHandoff(step.statusKey);
  const hideTargets = terminal &&
    step.nextStatusKey == null &&
    step.backStatusKey == null &&
    !error.next_status_key &&
    !error.back_status_key;
  const activeAgent = type === "agent" && agents?.some(agent => agent.id === id && agent.archivedAt === null);
  const activeSquad = type === "squad" && squads?.some(squad => squad.id === id && isSquadSelectable(squad, agents));

  function targetField(field: "next_status_key" | "back_status_key", key: "nextStatusKey" | "backStatusKey",
    label: string, empty: string) {
    const value = step[key];
    return (
      <Field label={label} error={error[field]}>
        {props => <Select {...props} value={value ?? ""} onChange={event => change({ [key]: event.target.value || null })}>
          <option value="">{empty}</option>
          {value && !targets.some(option => option.value === value) &&
            <option value={value} disabled>{t("workflowMissingTarget", { name: statusName(value) })}</option>}
          {targets.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
        </Select>}
      </Field>
    );
  }

  return (
    <div role="group" aria-labelledby={heading} className="grid gap-3">
      <div className="grid gap-0.5">
        <h3 id={heading} className="font-semibold wrap-anywhere">{name}</h3>
        {fixed && <p className="text-caption text-muted">{t(fixed === "head" ? "workflowFixedHead" : "workflowFixedTail")}</p>}
      </div>
      {error.status_key && <Callout role="alert" tone="warning">{error.status_key}</Callout>}
      {editable ? (
        <>
          <Field label={t("workflowHandoff")} error={handlerError}>
            {props => <Select {...props} value={actorKeyOf(step.handler)} onChange={event => {
              const handler = decodeActorKey(event.target.value);
              change(handler ? { handler, requiresReview: handler.type === "member" && step.requiresReview } :
                { handler: { type: "none", id: null }, instructions: "", requiresReview: false });
            }}>
              <option value="">{t("workflowNoHandoff")}</option>
              {type === "member" && id && !members.some(member => member.userId === id) &&
                <option value={actorKeyOf(step.handler)}>{handlerLabel(step.handler, members, membersTruncated, agents, squads)}</option>}
              {type === "agent" && id && !activeAgent &&
                <option value={actorKeyOf(step.handler)} disabled>{agentName(id, agents)}</option>}
              {type === "squad" && id && !activeSquad &&
                <option value={actorKeyOf(step.handler)} disabled>{squadName(id, squads, agents)}</option>}
              <ActorOptions members={members} agents={agents?.filter(agent => agent.visibility === "workspace")} squads={squads} showEmail />
            </Select>}
          </Field>
          {type === "member" && !fixed && step.statusKey !== "blocked" && <label className="flex items-center gap-2">
            <input type="checkbox" checked={!!step.requiresReview} onChange={event=>change({requiresReview:event.target.checked})}/>
            {t("reviewRequiredStep")}
          </label>}
          {type !== "none" && <Field label={t(step.requiresReview ? "reviewStepCriteria" : "workflowInstructions")} error={error.instructions}>
            {props => <Textarea {...props} value={step.instructions} onChange={event => change({ instructions: event.target.value })} />}
          </Field>}
        </>
      ) : type !== "none" && <HandlerText label={handlerLabel(step.handler, members, membersTruncated, agents, squads)}
        instructions={step.instructions} />}
      {handlerError && !editable &&
        <Callout role="alert" tone="warning">{handlerError}</Callout>}
      {error.instructions && (!editable || type === "none") &&
        <Callout role="alert" tone="warning">{error.instructions}</Callout>}
      {error.requires_review && <Callout role="alert" tone="warning">{error.requires_review}</Callout>}
      {!hideTargets && (
        <div className="grid gap-3 sm:grid-cols-2">
          {targetField("next_status_key", "nextStatusKey", t("workflowNext"), defaultNextLabel)}
          {targetField("back_status_key", "backStatusKey", t("workflowBack"), t("workflowNoBack"))}
        </div>
      )}
    </div>
  );
}

export function HandlerText({ label, instructions, requiresReview = false }: { label: string; instructions: string; requiresReview?: boolean }) {
  return <dl className="grid gap-1 text-caption">
    <div className="flex flex-wrap gap-2"><dt className="text-muted">{t("workflowHandoff")}</dt><dd>{label}</dd></div>
    {instructions && <div className="grid gap-1">
      <dt className="text-muted">{t(requiresReview ? "reviewStepCriteria" : "workflowInstructions")}</dt>
      <dd className="whitespace-pre-wrap wrap-anywhere">{instructions}</dd>
    </div>}
  </dl>;
}

export function handlerLabel(
  { type, id }: Step["handler"],
  members: readonly Member[],
  membersTruncated = false,
  agents?: readonly Agent[],
  squads?: readonly Squad[],
) {
  if (type === "none") return t("workflowNoHandoff");
  if (type === "member") return findMember(members, id)?.name ?? t(membersTruncated ? "issueMemberUnavailable" : "workflowFormerMember");
  if (type === "agent") return agentName(id, agents);
  if (type === "squad") return squadName(id, squads, agents);
  return t("workflowUnknownHandler");
}
