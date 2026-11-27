import { ApiError, useGenerateAgentDraftMutation, type GenerateAgentDraft, type Runtime } from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, DialogForm, Field, Select, Textarea } from "@baton/ui";
import { useState, type FormEvent } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";

export function GenerateAgentDialog({ runtimes, onDraft, onClose }: {
  runtimes: readonly Runtime[];
  onDraft: (draft: GenerateAgentDraft, runtimeId: string) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const generation = useGenerateAgentDraftMutation(api);
  const [runtimeId, setRuntimeId] = useState(runtimes[0]?.id ?? "");
  const [prompt, setPrompt] = useState("");
  const canGenerate = runtimes.some(runtime => runtime.id === runtimeId) && !!prompt.trim();

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!canGenerate || generation.isPending) return;
    generation.mutate({ runtimeId, prompt: prompt.trim() }, { onSuccess: draft => onDraft(draft, runtimeId) });
  }

  return (
    <Dialog title={t("agentGenerate")} size="lg" busy={generation.isPending} onClose={onClose}>
      <DialogForm onSubmit={submit}>
        <DialogBody>
          <div className="grid gap-4">
            <Field label={t("agentRuntime")}>
              {control => <Select {...control} required disabled={generation.isPending} value={runtimeId}
                onChange={event => setRuntimeId(event.target.value)}>
                {!runtimes.some(runtime => runtime.id === runtimeId) && <option value={runtimeId}>{t("agentRuntimeUnavailable")}</option>}
                {runtimes.map(runtime => <option key={runtime.id} value={runtime.id}>{runtime.machineName}</option>)}
              </Select>}
            </Field>
            <Field label={t("agentGeneratePrompt")}>
              {control => <Textarea {...control} autoFocus required disabled={generation.isPending} value={prompt}
                onChange={event => setPrompt(event.target.value)} />}
            </Field>
            {runtimes.length === 0 && <p className="text-caption text-muted">{t("agentGenerateOfflineHint")}</p>}
            {generation.isPending && <p role="status" className="text-caption text-muted">{t("agentGenerating")}</p>}
          </div>
        </DialogBody>
        {generation.isError && <Callout tone="warning" role="alert">
          {generation.error instanceof ApiError && generation.error.status === 504
            ? t("agentGenerateTimeout") : errorMessage(generation.error)}
        </Callout>}
        <DialogFooter>
          <Button type="submit" disabled={!canGenerate} loading={generation.isPending}>{t("agentGenerateDraft")}</Button>
          <Button variant="ghost" disabled={generation.isPending} onClick={onClose}>{t("cancel")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
