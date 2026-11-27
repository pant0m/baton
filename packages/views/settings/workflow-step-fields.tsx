import { canSetWorkflowHandoff, type Agent, type Member, type WorkflowStepInput } from "@baton/core";
import { Callout, Field, Select, Textarea } from "@baton/ui";
import { useId } from "react";
import { ActorOptions, actorOption, agentName, selectableActor } from "../agents/actor-options";
import { format, t } from "../i18n";

type Step = Required<WorkflowStepInput>;
type Option = { value: string; label: string };

export type StepErrors = Partial<Record<string, string>>;

const handlerLabels = {
  squad: "workflowSquadHandler",
  unknown: "workflowUnknownHandler",
} as const;

export function archivedNewHandler(step: { handler?: Step["handler"] }, persisted: Step["handler"] | undefined, agents?: readonly Agent[]) {
  const { type, id } = step.handler ?? {};
  return type === "agent" && (persisted?.type !== type || persisted.id !== id) &&
    agents?.some(agent => agent.id === id && agent.archivedAt !== null);
}

export function WorkflowStepFields({ step, persistedHandler, name, fixed, members, membersTruncated, agents, targets, statusName, defaultNextLabel, error, change }: {
  step: Step;
  persistedHandler?: Step["handler"];
  name: string;
  fixed: "head" | "tail" | undefined;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  targets: readonly Option[];
  statusName: (key: string) => string;
  defaultNextLabel: string;
  error: StepErrors;
  change: (patch: Partial<Step>) => void;
}) {
  const heading = useId();
  const handlerError = archivedNewHandler(step, persistedHandler, agents) ? t("workflowArchivedNewHandler") :
    error.handler_type ?? error.handler_id;
  const { type, id } = step.handler;
  const editable = type !== "squad" && type !== "unknown" && canSetWorkflowHandoff(step.statusKey);
  const activeAgent = type === "agent" && agents?.some(agent => agent.id === id && agent.archivedAt === null);

  function targetField(field: "next_status_key" | "back_status_key", key: "nextStatusKey" | "backStatusKey",
    label: string, empty: string) {
    const value = step[key];
    return (
      <Field label={label} error={error[field]}>
        {props => <Select {...props} value={value ?? ""} onChange={event => change({ [key]: event.target.value || null })}>
          <option value="">{empty}</option>
          {value && !targets.some(option => option.value === value) &&
            <option value={value} disabled>{format(t("workflowMissingTarget"), { name: statusName(value) })}</option>}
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
            {props => <Select {...props} value={actorOption(step.handler)} onChange={event => {
              const handler = selectableActor(event.target.value);
              change(handler ? { handler } :
                { handler: { type: "none", id: null }, instructions: "" });
            }}>
              <option value="">{t("workflowNoHandoff")}</option>
              {type === "member" && id && !members.some(member => member.userId === id) &&
                <option value={actorOption(step.handler)}>{handlerLabel(step.handler, members, membersTruncated)}</option>}
              {type === "agent" && id && !activeAgent &&
                <option value={actorOption(step.handler)} disabled>{agentName(id, agents)}</option>}
              <ActorOptions members={members} agents={agents} showEmail />
            </Select>}
          </Field>
          {type !== "none" && <Field label={t("workflowInstructions")} error={error.instructions}>
            {props => <Textarea {...props} value={step.instructions} onChange={event => change({ instructions: event.target.value })} />}
          </Field>}
        </>
      ) : type !== "none" && <HandlerText label={handlerLabel(step.handler, members, membersTruncated, agents)}
        instructions={step.instructions} />}
      {handlerError && !editable &&
        <Callout role="alert" tone="warning">{handlerError}</Callout>}
      {error.instructions && (!editable || type === "none") &&
        <Callout role="alert" tone="warning">{error.instructions}</Callout>}
      <div className="grid gap-3 sm:grid-cols-2">
        {targetField("next_status_key", "nextStatusKey", t("workflowNext"), defaultNextLabel)}
        {targetField("back_status_key", "backStatusKey", t("workflowBack"), t("workflowNoBack"))}
      </div>
    </div>
  );
}

export function HandlerText({ label, instructions }: { label: string; instructions: string }) {
  return <dl className="grid gap-1 text-caption">
    <div className="flex flex-wrap gap-2"><dt className="text-muted">{t("workflowHandoff")}</dt><dd>{label}</dd></div>
    {instructions && <div className="grid gap-1">
      <dt className="text-muted">{t("workflowInstructions")}</dt>
      <dd className="whitespace-pre-wrap wrap-anywhere">{instructions}</dd>
    </div>}
  </dl>;
}

export function handlerLabel({ type, id }: Step["handler"], members: readonly Member[], membersTruncated = false, agents?: readonly Agent[]) {
  if (type === "none") return t("workflowNoHandoff");
  if (type === "member") return members.find(member => member.userId === id)?.name ?? t(membersTruncated ? "issueMemberUnavailable" : "workflowFormerMember");
  if (type === "agent") return agentName(id, agents);
  return t(handlerLabels[type]);
}
