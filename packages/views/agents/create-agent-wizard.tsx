import {
  cacheSavedAgent, refreshAgentSkills, skillsQueryOptions, type Agent, type GenerateAgentDraft, type Runtime,
} from "@baton/core";
import { Badge, Button, Callout, Checkbox, Dialog, DialogBody, DialogFooter, DialogForm } from "@baton/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { NewChatDialog } from "../chats/new-chat-dialog";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { RuntimeCLIBadge, RuntimeStatus } from "../shared/runtime-display";
import { LoadFeedback } from "../shared/load-feedback";
import { AgentExecutionFields, AgentIdentityFields, agentInput, useAgentFields } from "./agent-fields";
import { useSaveScope, type SaveScope } from "./agent-save";
import { AssignIssueDialog } from "./assign-issue-dialog";

type Step = "runtime" | "details" | "done";
type BindingFailure = { skillId: string; message: string };

const steps = [
  { key: "runtime", label: "agentStepRuntime" },
  { key: "details", label: "agentStepDetails" },
  { key: "done", label: "agentStepDone" },
] as const;

/**
 * Creates an agent in three steps: runtime, identity and execution settings, then follow-up actions.
 * A generated draft starts on the details step with its runtime already chosen.
 */
export function CreateAgentWizard({ runtimes, draft, draftRuntimeId, onOpen, onClose }: {
  runtimes: readonly Runtime[];
  draft?: GenerateAgentDraft;
  draftRuntimeId?: string;
  onOpen: (id: string) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const client = useQueryClient();
  const { values, change, nextId } = useAgentFields({ draft, draftRuntimeId, runtimes });
  const [step, setStep] = useState<Step>(draft ? "details" : "runtime");
  const [suggestions] = useState(() => [...new Set(draft?.suggestedSkillIds)]);
  const suggestionSet = new Set(suggestions);
  const skills = useQuery(skillsQueryOptions(api, workspaceId));
  const workspaceSkills = skills.data?.skills;
  const [selected, setSelected] = useState<string[]>(() => {
    const defaults = skills.data?.skills.filter(skill => skill.autoBind).map(skill => skill.id) ?? [];
    return [...new Set([...suggestions, ...defaults])];
  });
  const initializedDefaults = useRef(Boolean(skills.data));
  useEffect(() => {
    if (!skills.data || initializedDefaults.current) return;
    initializedDefaults.current = true;
    const defaultIds = skills.data.skills.filter(skill => skill.autoBind).map(skill => skill.id);
    if (defaultIds.length === 0) return;
    setSelected(current => [...new Set([...current, ...defaultIds])]);
  }, [skills.data]);
  const skillName = (id: string) => workspaceSkills?.find(skill => skill.id === id)?.name ?? id;
  const extraSuggestedIds = suggestions.filter(id => !workspaceSkills?.some(skill => skill.id === id));
  const hasWorkspaceSkills = Boolean(workspaceSkills && workspaceSkills.length > 0);
  const showSkillChecklist = hasWorkspaceSkills || suggestions.length > 0;
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<Agent>();
  const [bindingFailures, setBindingFailures] = useState<BindingFailure[]>([]);
  const [followUp, setFollowUp] = useState<"chat" | "assign">();
  const { current, isCurrent } = useSaveScope(workspaceId);

  const bindSkill = useMutation({
    networkMode: "always",
    mutationFn: ({ scope, id, skillId }: { scope: SaveScope; id: string; skillId: string }) =>
      isCurrent(scope) ? api.bindAgentSkill(id, skillId, true) : Promise.resolve(undefined),
    onSuccess: async (saved, { scope, id }) => {
      if (!saved) return;
      await refreshAgentSkills(client, scope.workspaceId, id);
    },
  });

  async function bindSelected(scope: SaveScope, id: string, skillIds: readonly string[]) {
    const failures: BindingFailure[] = [];
    for (const skillId of skillIds) {
      if (!isCurrent(scope)) return;
      try {
        await bindSkill.mutateAsync({ scope, id, skillId });
      } catch (cause) {
        failures.push({ skillId, message: errorMessage(cause) });
      }
    }
    if (isCurrent(scope)) setBindingFailures(failures);
  }

  async function retryBindings(id: string) {
    const scope = current();
    if (pending || !isCurrent(scope)) return;
    setPending(true);
    try {
      await bindSelected(scope, id, bindingFailures.map(failure => failure.skillId));
    } finally {
      if (isCurrent(scope)) setPending(false);
    }
  }

  function next(event: FormEvent) {
    event.preventDefault();
    if (values.runtimeId && !runtimes.some(runtime => runtime.id === values.runtimeId)) {
      setError(t("agentRuntimeChooseAgain"));
      return;
    }
    setError(undefined);
    setStep("details");
  }

  function back() {
    setError(undefined);
    setStep("runtime");
  }

  async function create(event: FormEvent) {
    event.preventDefault();
    const scope = current();
    if (pending || created || !isCurrent(scope)) return;
    const result = agentInput(values);
    if ("error" in result) {
      setError(result.error);
      return;
    }
    setError(undefined);
    setPending(true);
    try {
      // Send secret values directly so they never enter TanStack's mutation cache.
      const createInput = hasWorkspaceSkills ? { ...result.input, autoBindDefaults: false } : result.input;
      const saved = await api.createAgent(createInput);
      await cacheSavedAgent(client, workspaceId, saved, () => isCurrent(scope));
      if (!isCurrent(scope)) return;
      change({ envRows: [] });
      setCreated(saved);
      setStep("done");
      if (selected.length > 0) await bindSelected(scope, saved.id, selected);
    } catch (cause) {
      if (isCurrent(scope)) setError(errorMessage(cause));
    } finally {
      if (isCurrent(scope)) setPending(false);
    }
  }

  if (created && followUp === "chat") return <NewChatDialog initialAgentId={created.id} onClose={onClose} />;
  if (created && followUp === "assign") return <AssignIssueDialog agentId={created.id} onClose={onClose} />;

  if (created) {
    const open = () => {
      if (!isCurrent(current())) return;
      onClose();
      onOpen(created.id);
    };
    return (
      <Dialog title={t("agentCreated")} size="lg" busy={pending} onClose={onClose}>
        <WizardSteps step={step} />
        <div className="flex min-h-0 flex-1 flex-col gap-3">
          <DialogBody>
            <div className="grid gap-4">
              <p className="wrap-anywhere">{t("agentCreatedNamed", { name: created.name })}</p>
              {pending && <p role="status" className="text-muted">{t("agentBindingSkills")}</p>}
              {bindingFailures.length > 0 && (
                <Callout tone="warning" role="alert">
                  <p>{t("agentBindingsFailed")}</p>
                  <ul className="mt-2 grid gap-1">
                    {bindingFailures.map(({ skillId, message }) => (
                      <li key={skillId} className="wrap-anywhere">{t("agentBindingFailure", { name: skillName(skillId), message })}</li>
                    ))}
                  </ul>
                  <Button className="mt-3" loading={pending} onClick={() => { void retryBindings(created.id); }}>
                    {t("agentRetryBindings")}
                  </Button>
                </Callout>
              )}
              <div className="flex flex-wrap gap-2">
                <Button disabled={pending} onClick={() => setFollowUp("chat")}>{t("agentStartChat")}</Button>
                <Button variant="ghost" disabled={pending} onClick={() => setFollowUp("assign")}>{t("agentAssignIssue")}</Button>
                <Button variant="ghost" disabled={pending} onClick={open}>{t("agentOpenCreated")}</Button>
              </div>
            </div>
          </DialogBody>
          <DialogFooter>
            <Button variant="ghost" disabled={pending} onClick={onClose}>{t("close")}</Button>
          </DialogFooter>
        </div>
      </Dialog>
    );
  }

  return (
    <Dialog title={t(draft ? "agentReviewDraft" : "agentCreate")} size="lg" busy={pending} onClose={onClose}>
      <WizardSteps step={step} />
      <DialogForm onSubmit={event => { void (step === "runtime" ? next(event) : create(event)); }}>
        <DialogBody>
          {step === "runtime"
            ? <RuntimeStep runtimes={runtimes} value={values.runtimeId} onChange={runtimeId => change({ runtimeId })} />
            : <fieldset disabled={pending} className="grid min-w-0 gap-4">
              <AgentIdentityFields values={values} change={change} />
              <AgentExecutionFields values={values} change={change} nextId={nextId} workspaceId={workspaceId} runtimes={runtimes} />
              {showSkillChecklist && (
                <fieldset className="grid gap-2 border-t border-divider pt-3">
                  <legend className="pr-2 font-medium">{t(suggestions.length > 0 ? "agentSuggestedSkills" : "agentWizardSkills")}</legend>
                  <LoadFeedback queries={[skills]} />
                  {workspaceSkills?.map(skill => (
                    <label key={skill.id} className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-2.5">
                      <span className="mt-0.5 flex">
                        <Checkbox checked={selected.includes(skill.id)} onChange={event => setSelected(current =>
                          event.target.checked ? [...new Set([...current, skill.id])] : current.filter(item => item !== skill.id))} />
                      </span>
                      <span className="grid min-w-0 gap-0.5 wrap-anywhere">
                        <span className="flex flex-wrap items-center gap-1.5">
                          <span className="font-medium text-ink">{skill.name}</span>
                          {skill.autoBind && <Badge tone="info">{t("skillAutoBindBadge")}</Badge>}
                          {suggestionSet.has(skill.id) && <Badge tone="accent">{t("agentSkillSuggestedBadge")}</Badge>}
                        </span>
                        {skill.description && <span className="text-caption text-muted">{skill.description}</span>}
                      </span>
                    </label>
                  ))}
                  {extraSuggestedIds.map(id => (
                    <label key={id} className="flex cursor-pointer items-start gap-2.5 rounded-control border border-divider bg-canvas p-2.5">
                      <span className="mt-0.5 flex">
                        <Checkbox checked={selected.includes(id)} onChange={event => setSelected(current =>
                          event.target.checked ? [...new Set([...current, id])] : current.filter(item => item !== id))} />
                      </span>
                      <span className="flex flex-wrap items-center gap-1.5 wrap-anywhere">
                        <span className="font-medium text-ink">{skillName(id)}</span>
                        <Badge tone="accent">{t("agentSkillSuggestedBadge")}</Badge>
                      </span>
                    </label>
                  ))}
                </fieldset>
              )}
            </fieldset>}
        </DialogBody>
        {error && <Callout tone="warning" role="alert">{error}</Callout>}
        <DialogFooter>
          {step === "runtime"
            ? <Button type="submit">{t("agentNext")}</Button>
            : <>
              <Button type="submit" loading={pending}>{t("agentCreateSubmit")}</Button>
              <Button variant="ghost" disabled={pending} onClick={back}>{t("agentBack")}</Button>
            </>}
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function WizardSteps({ step }: { step: Step }) {
  return (
    <ol aria-label={t("agentWizardSteps")} className="mb-4 flex shrink-0 flex-wrap gap-x-4 gap-y-1 text-caption">
      {steps.map(item => (
        <li key={item.key} aria-current={item.key === step ? "step" : undefined}
          className={item.key === step ? "border-b-2 border-action font-medium text-ink" : "border-b-2 border-transparent text-muted"}>
          {t(item.label)}
        </li>
      ))}
    </ol>
  );
}

function RuntimeStep({ runtimes, value, onChange }: {
  runtimes: readonly Runtime[];
  value: string;
  onChange: (runtimeId: string) => void;
}) {
  const laterHint = useId();
  const unavailable = value !== "" && !runtimes.some(runtime => runtime.id === value);
  return (
    <fieldset className="grid gap-2">
      <legend className="mb-2 font-medium">{t("agentRuntime")}</legend>
      {runtimes.length === 0 && <p className="text-caption text-muted">{t("agentRuntimeEmpty")}</p>}
      {unavailable && <RuntimeChoice value={value} checked onChange={onChange}>{t("agentRuntimeUnavailable")}</RuntimeChoice>}
      {runtimes.map(runtime => (
        <RuntimeChoice key={runtime.id} value={runtime.id} checked={runtime.id === value} onChange={onChange}>
          <span className="font-medium wrap-anywhere">{runtime.machineName}</span>
          <RuntimeStatus online={runtime.online} />
          <RuntimeCLIBadge cliKind={runtime.cliKind} version={runtime.cliVersion} />
        </RuntimeChoice>
      ))}
      <RuntimeChoice value="" checked={value === ""} onChange={onChange} describedBy={laterHint}>{t("agentRuntimeLater")}</RuntimeChoice>
      <p id={laterHint} className="text-caption text-muted">{t("agentRuntimeLaterHint")}</p>
    </fieldset>
  );
}

function RuntimeChoice({ value, checked, onChange, describedBy, children }: {
  value: string;
  checked: boolean;
  onChange: (value: string) => void;
  describedBy?: string;
  children: ReactNode;
}) {
  return (
    <label className={`flex cursor-pointer flex-wrap items-center gap-2 rounded-control border p-3 ${checked ? "border-action bg-info-surface" : "border-divider bg-surface"}`}>
      <input type="radio" name="agent-runtime" value={value} checked={checked} autoFocus={checked}
        aria-describedby={describedBy} onChange={() => onChange(value)} />
      {children}
    </label>
  );
}
