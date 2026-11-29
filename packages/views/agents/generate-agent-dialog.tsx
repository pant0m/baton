import {
  ApiError, skillsQueryOptions, useGenerateAgentDraftMutation, type GenerateAgentDraft, type Runtime,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Select, Textarea } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";
import { runtimeOptionLabel } from "../shared/runtime-display";

/**
 * Conversational draft generation: the first request creates a draft, later requests revise the draft as
 * it stands in the right pane, so manual edits made there are kept.
 */
export function GenerateAgentDialog({ runtimes, onDraft, onClose }: {
  runtimes: readonly Runtime[];
  onDraft: (draft: GenerateAgentDraft, runtimeId: string) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const { id: workspaceId } = useWorkspace();
  const generation = useGenerateAgentDraftMutation(api);
  const [runtimeId, setRuntimeId] = useState(runtimes[0]?.id ?? "");
  const [prompt, setPrompt] = useState("");
  const [requests, setRequests] = useState<{ id: number; text: string }[]>([]);
  const requestId = useRef(0);
  const [draft, setDraft] = useState<GenerateAgentDraft>();
  const skills = useQuery({ ...skillsQueryOptions(api, workspaceId), enabled: !!draft?.suggestedSkillIds.length });
  const skillName = (id: string) => skills.data?.skills.find(skill => skill.id === id)?.name ?? id;
  const requestsLabel = useId();
  const draftHeading = useId();
  const pending = generation.isPending;
  const canGenerate = runtimes.some(runtime => runtime.id === runtimeId) && !!prompt.trim();

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!canGenerate || pending) return;
    const text = prompt.trim();
    generation.mutate({ runtimeId, prompt: text, ...(draft && { currentDraft: draft }) }, {
      onSuccess: next => {
        setDraft(next);
        setRequests(items => [...items, { id: requestId.current++, text }]);
        setPrompt("");
      },
    });
  }

  const edit = (patch: Partial<GenerateAgentDraft>) => setDraft(current => current && { ...current, ...patch });

  return (
    <Dialog title={t("agentGenerate")} size="lg" busy={pending} onClose={onClose}>
      <DialogForm onSubmit={submit}>
        <DialogBody>
          <div className="grid gap-6 sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
            <div className="grid content-start gap-4">
              <Field label={t("agentRuntime")}>
                {control => <Select {...control} required disabled={pending} value={runtimeId}
                  onChange={event => setRuntimeId(event.target.value)}>
                  {!runtimes.some(runtime => runtime.id === runtimeId) && <option value={runtimeId}>{t("agentRuntimeUnavailable")}</option>}
                  {runtimes.map(runtime => <option key={runtime.id} value={runtime.id}>{runtimeOptionLabel(runtime)}</option>)}
                </Select>}
              </Field>
              {requests.length > 0 && <section className="grid gap-2">
                <h3 id={requestsLabel} className="text-caption text-muted">{t("agentGenerateRequests")}</h3>
                <ol aria-labelledby={requestsLabel} className="grid gap-2">
                  {requests.map(request => <li key={request.id}
                    className="rounded-control bg-info-surface px-3 py-2 whitespace-pre-wrap wrap-anywhere">{request.text}</li>)}
                </ol>
              </section>}
              <Field label={t("agentGeneratePrompt")}>
                {control => <Textarea {...control} autoFocus required disabled={pending} value={prompt}
                  onChange={event => setPrompt(event.target.value)} />}
              </Field>
              {draft && <p className="text-caption text-muted">{t("agentGenerateReviseHint")}</p>}
              {runtimes.length === 0 && <p className="text-caption text-muted">{t("agentGenerateOfflineHint")}</p>}
              <Button type="submit" className="justify-self-start" disabled={!canGenerate} loading={pending}>
                {t(draft ? "agentGenerateRevise" : "agentGenerateDraft")}
              </Button>
              {pending && <p role="status" className="text-caption text-muted">{t("agentGenerating")}</p>}
            </div>
            <section aria-labelledby={draftHeading} className="grid content-start gap-4 border-divider max-sm:border-t max-sm:pt-4 sm:border-l sm:pl-6">
              <h3 id={draftHeading} className="font-medium">{t("agentDraft")}</h3>
              {!draft ? <p className="text-muted">{t("agentDraftEmpty")}</p> : (
                <fieldset disabled={pending} className="grid min-w-0 gap-4">
                  <Field label={t("agentName")}>
                    {control => <Input {...control} value={draft.name} onChange={event => edit({ name: event.target.value })} />}
                  </Field>
                  <Field label={t("agentDescription")}>
                    {control => <Textarea {...control} value={draft.description} onChange={event => edit({ description: event.target.value })} />}
                  </Field>
                  <Field label={t("agentInstructions")}>
                    {control => <Textarea {...control} rows={8} value={draft.instructions}
                      onChange={event => edit({ instructions: event.target.value })} />}
                  </Field>
                  {draft.suggestedSkillIds.length > 0 && <div className="grid gap-2">
                    <p className="font-medium">{t("agentDraftSkills")}</p>
                    <LoadFeedback queries={[skills]} />
                    <ul className="grid gap-1">
                      {draft.suggestedSkillIds.map(id => (
                        <li key={id} className="flex items-center justify-between gap-2">
                          <span className="wrap-anywhere">{skillName(id)}</span>
                          <Button variant="ghost" aria-label={t("agentDraftSkillRemove", { name: skillName(id) })}
                            onClick={() => edit({ suggestedSkillIds: draft.suggestedSkillIds.filter(item => item !== id) })}>
                            {t("agentArgRemove")}
                          </Button>
                        </li>
                      ))}
                    </ul>
                  </div>}
                </fieldset>
              )}
            </section>
          </div>
        </DialogBody>
        {generation.isError && <Callout tone="warning" role="alert">
          {generation.error instanceof ApiError && generation.error.status === 504
            ? t("agentGenerateTimeout") : errorMessage(generation.error)}
        </Callout>}
        <DialogFooter>
          <Button disabled={!draft || pending} onClick={() => { if (draft) onDraft(draft, runtimeId); }}>{t("agentUseDraft")}</Button>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
