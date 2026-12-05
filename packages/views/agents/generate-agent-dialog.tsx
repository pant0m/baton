import {
  ApiError, cacheSavedAgent, skillsQueryOptions, useGenerateAgentDraftMutation,
  type Agent, type AgentBuilderDraft, type AgentBuilderRole, type AgentBuilderSession, type AgentBuilderSessionTurn,
  type AgentBuilderTurn, type AgentConversationStarter, type CreateAgentInput, type GenerateAgentDraft, type Runtime,
} from "@baton/core";
import { Button, Callout, Dialog, DialogBody, DialogFooter, Field, Input, Select, Textarea } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { formatDateTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { errorMessage } from "../shared/error-message";
import { runtimeOptionLabel } from "../shared/runtime-display";
import { useAgentBuilderStorage } from "./agent-builder-storage";
import {
  AgentConversationStarterFields, AgentSkillChecklist, maxDraftConversationStarters, splitConversationStarters,
} from "./agent-draft-fields";
import { AgentVisibilityField } from "./agent-fields";
import { AgentModelField } from "./agent-model-field";
import { useBindAgentSkills, useSaveScope, type SkillBindingFailure } from "./agent-save";

// The server accepts up to 12 earlier messages of up to 4,000 characters each.
const maxHistoryTurns = 12;
const maxHistoryCharacters = 4000;

const rolePresets = [
  ["agentBuilderRoleFrontend", "agentBuilderRoleFrontendPrompt"],
  ["agentBuilderRoleReviewer", "agentBuilderRoleReviewerPrompt"],
  ["agentBuilderRoleQa", "agentBuilderRoleQaPrompt"],
  ["agentBuilderRoleDocs", "agentBuilderRoleDocsPrompt"],
] as const;

type Turn = AgentBuilderSessionTurn & { id: number };

type Builder = {
  runtimeId: string;
  turns: Turn[];
  draft: AgentBuilderDraft | null;
  /** Skills to bind when the agent is created. */
  skillIds: string[];
  skillDefaultsApplied: boolean;
};

export type AgentBuilderHandoff = { draft: AgentBuilderDraft; runtimeId: string; skillIds: string[] };

function savedSession(builder: Builder): AgentBuilderSession {
  return {
    runtimeId: builder.runtimeId,
    turns: builder.turns.map(({ role, text, name }) => ({ role, text, ...(name !== undefined && { name }) })),
    draft: builder.draft,
    skillIds: builder.skillIds,
    skillDefaultsApplied: builder.skillDefaultsApplied,
    savedAt: new Date().toISOString(),
  };
}

function builderHistory(turns: readonly Turn[]): AgentBuilderTurn[] {
  return turns.filter(turn => turn.text.trim()).slice(-maxHistoryTurns)
    .map(({ role, text }) => ({ role, text: Array.from(text.trim()).slice(0, maxHistoryCharacters).join("") }));
}

/** Applies a generated draft. Starter rows still being written stay after the generated starters. */
function withGeneratedDraft(builder: Builder, generated: GenerateAgentDraft, turns: readonly Turn[],
  unfinishedStarters: readonly AgentConversationStarter[]): Builder {
  const room = Math.max(0, maxDraftConversationStarters - unfinishedStarters.length);
  return {
    ...builder,
    turns: [...builder.turns, ...turns],
    draft: {
      name: generated.name,
      description: generated.description,
      instructions: generated.instructions,
      model: generated.model,
      visibility: generated.visibility === "unknown" ? builder.draft?.visibility ?? "private" : generated.visibility,
      ...(builder.draft?.sharedUserIds && { sharedUserIds: builder.draft.sharedUserIds }),
      conversationStarters: [...generated.conversationStarters.slice(0, room), ...unfinishedStarters],
      suggestedSkillIds: generated.suggestedSkillIds,
    },
    skillIds: generated.suggestedSkillIds,
  };
}

/**
 * Conversational agent builder. Each message creates or revises the draft on the right, and later messages
 * send the draft as it stands there, so manual edits are kept. An unfinished session is saved locally per
 * member and workspace until the agent is created or the member discards it.
 */
export function GenerateAgentDialog({ runtimes, onClose, onCreated, onMoreSettings }: {
  runtimes: readonly Runtime[];
  onClose: () => void;
  /** Called once the agent exists and its skills are bound. */
  onCreated: (agent: Agent) => void;
  onMoreSettings: (handoff: AgentBuilderHandoff) => void;
}) {
  const api = useApi();
  const client = useQueryClient();
  const { id: workspaceId } = useWorkspace();
  const storage = useAgentBuilderStorage();
  const generation = useGenerateAgentDraftMutation(api);
  const skills = useQuery(skillsQueryOptions(api, workspaceId));
  const workspaceSkills = skills.data?.skills;
  const [builder, setBuilder] = useState<Builder>(() => ({
    runtimeId: runtimes[0]?.id ?? "", turns: [], draft: null, skillIds: [], skillDefaultsApplied: false,
  }));
  const [offer, setOffer] = useState(() => {
    const saved = storage.read();
    return saved?.draft ? saved : null;
  });
  const [prompt, setPrompt] = useState("");
  const [sending, setSending] = useState<string>();
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState<string>();
  const [created, setCreated] = useState<{ agent: Agent; failures: SkillBindingFailure[] }>();
  const turnIds = useRef(0);
  const promptRef = useRef<HTMLTextAreaElement>(null);
  const threadRef = useRef<HTMLDivElement>(null);
  const composing = useRef(false);
  const mounted = useRef(true);
  const wasSending = useRef(false);
  // Set once the agent exists, so later renders do not save the session again.
  const finished = useRef(false);
  const { current, isCurrent } = useSaveScope(workspaceId);
  const bindSkills = useBindAgentSkills(isCurrent);
  const draftHeading = useId();
  const presetsHeading = useId();
  const busy = sending !== undefined || creating;
  const draft = builder.draft;
  const canSend = !busy && runtimes.some(runtime => runtime.id === builder.runtimeId) && Boolean(prompt.trim());
  const skillName = (id: string) => workspaceSkills?.find(skill => skill.id === id)?.name ?? id;

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  useEffect(() => {
    if (finished.current || (builder.turns.length === 0 && !builder.draft)) return;
    storage.write(savedSession(builder));
  }, [builder, storage]);

  // The workspace's default skills join the selection once, when the first draft arrives.
  const hasDraft = draft !== null;
  useEffect(() => {
    if (!workspaceSkills || !hasDraft) return;
    setBuilder(state => {
      if (state.skillDefaultsApplied) return state;
      const defaults = workspaceSkills.filter(skill => skill.autoBind).map(skill => skill.id);
      return { ...state, skillIds: [...new Set([...state.skillIds, ...defaults])], skillDefaultsApplied: true };
    });
  }, [workspaceSkills, hasDraft]);

  useEffect(() => {
    const thread = threadRef.current;
    if (thread) thread.scrollTop = thread.scrollHeight;
  }, [builder.turns.length, sending]);

  useEffect(() => {
    if (sending !== undefined) {
      wasSending.current = true;
    } else if (wasSending.current) {
      wasSending.current = false;
      promptRef.current?.focus();
    }
  }, [sending]);

  function send(event?: FormEvent) {
    event?.preventDefault();
    if (!canSend) return;
    const text = prompt.trim();
    const snapshot = builder;
    const savedTo = storage;
    const starters = splitConversationStarters(snapshot.draft?.conversationStarters ?? []);
    setSending(text);
    setPrompt("");
    setError(undefined);
    generation.mutateAsync({
      runtimeId: snapshot.runtimeId,
      prompt: text,
      ...(snapshot.draft && {
        currentDraft: { ...snapshot.draft, suggestedSkillIds: snapshot.skillIds, conversationStarters: starters.complete },
      }),
      ...(snapshot.turns.length > 0 && { history: builderHistory(snapshot.turns) }),
    }).then(generated => {
      const turns: Turn[] = [
        { id: turnIds.current++, role: "user", text },
        { id: turnIds.current++, role: "assistant", text: generated.reply, name: generated.name },
      ];
      if (mounted.current) {
        setBuilder(state => withGeneratedDraft(state, generated, turns, starters.incomplete));
        setOffer(null);
      } else {
        // Keep a draft that finished after the builder closed for the next visit.
        savedTo.write(savedSession(withGeneratedDraft(snapshot, generated, turns, starters.incomplete)));
      }
    }, (cause: unknown) => {
      if (!mounted.current) return;
      setPrompt(value => value || text);
      setError(cause instanceof ApiError && cause.status === 504 ? t("agentGenerateTimeout") : errorMessage(cause));
    }).finally(() => {
      if (mounted.current) setSending(undefined);
    });
  }

  function sendOnEnter(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key !== "Enter" || event.shiftKey || event.altKey) return;
    if (composing.current || event.nativeEvent.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    send();
  }

  function edit(patch: Partial<AgentBuilderDraft>) {
    setBuilder(state => state.draft ? { ...state, draft: { ...state.draft, ...patch } } : state);
  }

  function resume() {
    if (!offer || busy) return;
    setBuilder({
      runtimeId: offer.runtimeId,
      turns: offer.turns.map(turn => ({ ...turn, id: turnIds.current++ })),
      draft: offer.draft,
      skillIds: offer.skillIds,
      skillDefaultsApplied: offer.skillDefaultsApplied,
    });
    setOffer(null);
  }

  function discard() {
    if (busy) return;
    storage.clear();
    setOffer(null);
  }

  async function create() {
    const scope = current();
    if (!draft || busy || !isCurrent(scope)) return;
    const name = draft.name.trim();
    const starters = splitConversationStarters(draft.conversationStarters);
    if (!name) {
      setError(t("agentNameRequired"));
      return;
    }
    if (starters.invalid) {
      setError(t("agentConversationStarterInvalid"));
      return;
    }
    const skillIds = workspaceSkills
      ? builder.skillIds.filter(id => workspaceSkills.some(skill => skill.id === id))
      : builder.skillIds;
    const input: CreateAgentInput = {
      name,
      description: draft.description,
      instructions: draft.instructions,
      runtimeId: builder.runtimeId || null,
      model: draft.model.trim(),
      visibility: draft.visibility,
      ...(draft.visibility === "members" && { sharedUserIds: draft.sharedUserIds ?? [] }),
      ...(starters.complete.length > 0 && { conversationStarters: starters.complete }),
      // The selected skills are bound below, including the defaults the member kept.
      ...(workspaceSkills && workspaceSkills.length > 0 && { autoBindDefaults: false }),
    };
    setError(undefined);
    setCreating(true);
    try {
      const saved = await api.createAgent(input);
      finished.current = true;
      storage.clear();
      await cacheSavedAgent(client, workspaceId, saved, () => isCurrent(scope));
      if (!isCurrent(scope)) return;
      const failures = skillIds.length > 0 ? await bindSkills(scope, saved.id, skillIds) : [];
      if (!failures) return;
      if (failures.length === 0) onCreated(saved);
      else setCreated({ agent: saved, failures });
    } catch (cause) {
      if (isCurrent(scope)) setError(errorMessage(cause));
    } finally {
      if (isCurrent(scope)) setCreating(false);
    }
  }

  async function retryBindings() {
    const scope = current();
    if (!created || creating || !isCurrent(scope)) return;
    setCreating(true);
    try {
      const failures = await bindSkills(scope, created.agent.id, created.failures.map(failure => failure.skillId));
      if (failures) setCreated({ ...created, failures });
    } finally {
      if (isCurrent(scope)) setCreating(false);
    }
  }

  if (created) {
    return (
      <Dialog title={t("agentCreated")} size="lg" busy={creating} onClose={onClose}>
        <DialogBody>
          <div className="grid gap-4">
            <p className="wrap-anywhere">{t("agentCreatedNamed", { name: created.agent.name })}</p>
            {created.failures.length > 0 && (
              <Callout tone="warning" role="alert">
                <p>{t("agentBindingsFailed")}</p>
                <ul className="mt-2 grid gap-1">
                  {created.failures.map(({ skillId, message }) => (
                    <li key={skillId} className="wrap-anywhere">{t("agentBindingFailure", { name: skillName(skillId), message })}</li>
                  ))}
                </ul>
                <Button className="mt-3" loading={creating} onClick={() => { void retryBindings(); }}>{t("agentRetryBindings")}</Button>
              </Callout>
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="secondary" disabled={creating} onClick={() => onCreated(created.agent)}>{t("agentOpenCreated")}</Button>
          <Button variant="ghost" disabled={creating} onClick={onClose}>{t("close")}</Button>
        </DialogFooter>
      </Dialog>
    );
  }

  return (
    <Dialog title={t("agentGenerate")} size="xl" busy={busy} onClose={onClose}>
      <DialogBody>
        <div className="flex flex-col gap-4 md:h-full">
          {offer && (
            <Callout tone="info">
              <p className="wrap-anywhere">
                {t("agentBuilderResumePrompt", { name: offer.draft?.name ?? "", time: formatDateTime(offer.savedAt) })}
              </p>
              <div className="mt-2 flex flex-wrap gap-2">
                <Button size="sm" variant="secondary" disabled={busy} onClick={resume}>{t("agentBuilderResume")}</Button>
                <Button size="sm" variant="secondary" disabled={busy} onClick={discard}>{t("agentBuilderDiscard")}</Button>
              </div>
            </Callout>
          )}
          <div className="grid gap-4 md:min-h-0 md:flex-1 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] md:grid-rows-[minmax(0,1fr)]">
            <div className="flex min-w-0 flex-col gap-3 md:min-h-0">
              <Field label={t("agentRuntime")}>
                {control => <Select {...control} disabled={busy} value={builder.runtimeId}
                  onChange={event => setBuilder(state => ({ ...state, runtimeId: event.target.value }))}>
                  {!runtimes.some(runtime => runtime.id === builder.runtimeId) && (
                    <option value={builder.runtimeId}>{t("agentRuntimeUnavailable")}</option>
                  )}
                  {runtimes.map(runtime => <option key={runtime.id} value={runtime.id}>{runtimeOptionLabel(runtime)}</option>)}
                </Select>}
              </Field>
              <div ref={threadRef} className="grid min-h-0 flex-1 content-start gap-3 p-1 md:overflow-y-auto">
                {builder.turns.length === 0 && sending === undefined ? (
                  <section aria-labelledby={presetsHeading} className="grid content-start gap-2">
                    <h3 id={presetsHeading} className="text-caption text-muted">{t("agentBuilderRolePresets")}</h3>
                    <div className="flex flex-wrap gap-2">
                      {rolePresets.map(([label, presetPrompt]) => (
                        <Button key={label} variant="secondary" size="sm" disabled={busy}
                          onClick={() => { setPrompt(t(presetPrompt)); promptRef.current?.focus(); }}>
                          {t(label)}
                        </Button>
                      ))}
                    </div>
                  </section>
                ) : (
                  <ol aria-label={t("agentBuilderConversation")} className="grid content-start gap-3">
                    {builder.turns.map(turn => (
                      <BuilderMessage key={turn.id} role={turn.role}
                        text={turn.role === "assistant" && !turn.text.trim()
                          ? t("agentBuilderReplyFallback", { name: turn.name ?? "" })
                          : turn.text} />
                    ))}
                    {sending !== undefined && <BuilderMessage role="user" text={sending} />}
                  </ol>
                )}
                {sending !== undefined && <p role="status" className="text-caption text-muted">{t("agentGenerating")}</p>}
              </div>
              <form onSubmit={send} className="grid shrink-0 gap-2">
                <Field label={t("agentGeneratePrompt")}>
                  {control => <Textarea {...control} ref={promptRef} autoFocus rows={3} disabled={busy} value={prompt}
                    onChange={event => setPrompt(event.target.value)}
                    onCompositionStart={() => { composing.current = true; }}
                    onCompositionEnd={() => { composing.current = false; }}
                    onKeyDown={sendOnEnter} />}
                </Field>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  {runtimes.length === 0 && <p className="text-caption text-muted">{t("agentGenerateOfflineHint")}</p>}
                  <Button type="submit" variant="secondary" className="ml-auto" disabled={!canSend}
                    loading={sending !== undefined} title={t("chatSendShortcutHint")}>
                    {t(draft ? "agentGenerateRevise" : "agentGenerateDraft")}
                  </Button>
                </div>
              </form>
            </div>
            <section aria-labelledby={draftHeading}
              className="grid min-w-0 content-start gap-4 border-divider max-md:border-t max-md:pt-4 md:min-h-0 md:overflow-y-auto md:border-l md:py-1 md:pr-1 md:pl-4">
              <h3 id={draftHeading} className="font-medium">{t("agentDraft")}</h3>
              {!draft ? <p className="text-muted">{t("agentDraftEmpty")}</p> : (
                <fieldset disabled={busy} className="grid min-w-0 gap-4">
                  <Field label={t("agentName")}>
                    {control => <Input {...control} value={draft.name} onChange={event => edit({ name: event.target.value })} />}
                  </Field>
                  <Field label={t("agentDescription")}>
                    {control => <Textarea {...control} value={draft.description} onChange={event => edit({ description: event.target.value })} />}
                  </Field>
                  <AgentModelField workspaceId={workspaceId} runtime={findById(runtimes, builder.runtimeId)}
                    value={draft.model} onChange={model => edit({ model })} />
                  <AgentVisibilityField value={draft.visibility} selected={draft.sharedUserIds ?? []} change={({ visibility, sharedUserIds }) => {
                    if (visibility && visibility !== "unknown") edit({ visibility });
                    if (sharedUserIds) edit({ sharedUserIds });
                  }} />
                  <Field label={t("agentInstructions")}>
                    {control => <Textarea {...control} rows={10} value={draft.instructions}
                      onChange={event => edit({ instructions: event.target.value })} />}
                  </Field>
                  <AgentConversationStarterFields starters={draft.conversationStarters} max={maxDraftConversationStarters}
                    onChange={conversationStarters => edit({ conversationStarters })} />
                  {(!workspaceSkills || workspaceSkills.length > 0 || draft.suggestedSkillIds.length > 0) && (
                    <AgentSkillChecklist legend={t("agentWizardSkills")} skills={workspaceSkills} query={skills}
                      suggestedIds={draft.suggestedSkillIds} selectedIds={builder.skillIds}
                      onChange={skillIds => setBuilder(state => ({ ...state, skillIds }))} />
                  )}
                </fieldset>
              )}
            </section>
          </div>
        </div>
      </DialogBody>
      {error && <Callout tone="warning" role="alert">{error}</Callout>}
      <DialogFooter>
        <Button disabled={!draft || busy} loading={creating} onClick={() => { void create(); }}>{t("agentCreateSubmit")}</Button>
        <Button variant="secondary" disabled={!draft || busy}
          onClick={() => { if (draft) onMoreSettings({ draft, runtimeId: builder.runtimeId, skillIds: builder.skillIds }); }}>
          {t("agentBuilderMoreSettings")}
        </Button>
        <Button variant="ghost" disabled={busy} onClick={onClose}>{t("cancel")}</Button>
      </DialogFooter>
    </Dialog>
  );
}

function BuilderMessage({ role, text }: { role: AgentBuilderRole; text: string }) {
  return (
    // relative keeps the visually hidden speaker inside the scrolling thread instead of the dialog's scroll area.
    <li className={`relative max-w-[85%] rounded-panel px-3 py-2 text-body whitespace-pre-wrap wrap-anywhere ${
      role === "user" ? "justify-self-end bg-info-surface" : "justify-self-start bg-surface-subtle"}`}>
      <span className="sr-only">{t(role === "user" ? "agentBuilderSpeakerYou" : "agentBuilderSpeakerAssistant")}</span>
      <p>{text}</p>
    </li>
  );
}
